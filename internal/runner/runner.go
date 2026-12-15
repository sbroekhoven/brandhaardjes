// Package runner runs the update pipeline: collect, classify, export, publish
package runner

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/sbroekhoven/brandhaardjes/internal/archive"
	"github.com/sbroekhoven/brandhaardjes/internal/assess"
	"github.com/sbroekhoven/brandhaardjes/internal/classify"
	"github.com/sbroekhoven/brandhaardjes/internal/config"
	"github.com/sbroekhoven/brandhaardjes/internal/correlate"
	"github.com/sbroekhoven/brandhaardjes/internal/events"
	"github.com/sbroekhoven/brandhaardjes/internal/export"
	"github.com/sbroekhoven/brandhaardjes/internal/model"
	"github.com/sbroekhoven/brandhaardjes/internal/publish"
	"github.com/sbroekhoven/brandhaardjes/internal/sources"
	"github.com/sbroekhoven/brandhaardjes/internal/sources/activismeagenda"
	"github.com/sbroekhoven/brandhaardjes/internal/sources/bekendmakingen"
	"github.com/sbroekhoven/brandhaardjes/internal/sources/brave"
	"github.com/sbroekhoven/brandhaardjes/internal/sources/rightsforum"
	"github.com/sbroekhoven/brandhaardjes/internal/sources/rss"
	"github.com/sbroekhoven/brandhaardjes/internal/sources/watkanikdoen"
	"github.com/sbroekhoven/brandhaardjes/internal/store"
)

// MaxNewsAge is how old a news item may be when it is first seen; older items are not classified
var MaxNewsAge = 7 * 24 * time.Hour

// Runner holds what the pipeline steps need
type Runner struct {
	Cfg        *config.Config
	Store      *store.Store
	Sources    []sources.Source
	Intervals  map[string]time.Duration // per source name; missing means every run
	Classifier classify.Classifier      // nil when Claude is disabled
	Builder    *events.Builder
	Rater      *assess.Rater
	Archiver   *archive.Wayback                // nil when archiving is disabled
	Git        *publish.Git                    // nil when publishing is disabled
	Dispatch   func(ctx context.Context) error // starts the site build after a push; nil to rely on the schedule
	Log        *slog.Logger
	Now        func() time.Time
}

// Intervals returns the fetch interval per source name
func Intervals(cfg *config.Config) map[string]time.Duration {
	m := map[string]time.Duration{}
	for _, s := range cfg.Sources {
		m[s.Name] = s.Interval
	}
	return m
}

// BuildSources creates the enabled sources from the configuration
func BuildSources(cfg *config.Config, h *sources.HTTP, st *store.Store) []sources.Source {
	var list []sources.Source
	for _, s := range cfg.Sources {
		if s.Disabled {
			continue
		}
		switch s.Type {
		case "rss":
			list = append(list, rss.New(s.Name, s.URL, h))
		case "brave":
			list = append(list, brave.New(s.Name, s.Query, s.Freshness, os.Getenv(cfg.Brave.APIKeyEnv), h))
		case "rightsforum":
			list = append(list, rightsforum.New(s.Name, s.URL, h))
		case "bekendmakingen":
			list = append(list, bekendmakingen.New(s.Name, s.Query, h))
		case "activismeagenda":
			list = append(list, activismeagenda.New(s.Name, s.URL, h))
		case "watkanikdoen":
			a := watkanikdoen.New(s.Name, s.URL, h)
			a.Known = func(url string) bool {
				known, err := st.HasItem(url)
				return err == nil && known
			}
			list = append(list, a)
		}
	}
	return list
}

// CollectSummary counts collected items
type CollectSummary struct {
	Fetched int `json:"fetched"`
	New     int `json:"new"`
	Pending int `json:"pending"`
	Errors  int `json:"errors"`
	Blocked int `json:"blocked"` // items on blocked domains, dropped
}

// Collect fetches every source and stores the new items
func (r *Runner) Collect(ctx context.Context) CollectSummary {
	var sum CollectSummary
	m := classify.NewMatcher(r.Cfg.Keywords)
	now := r.Now()
	for _, src := range r.Sources {
		if ctx.Err() != nil {
			break
		}
		if iv := r.Intervals[src.Name()]; iv > 0 {
			// a little slack, so a 1h interval with a cron job every 30 minutes doesn't skip every other hour
			if last, err := r.Store.LastFetch(src.Name()); err == nil && now.Sub(last) < iv-5*time.Minute {
				continue
			}
		}
		start := time.Now()
		items, err := src.Fetch(ctx)
		if err == nil {
			if err := r.Store.SetLastFetch(src.Name(), now); err != nil {
				r.Log.Error("collect", "source", src.Name(), "error", err.Error())
			}
		}
		if err != nil {
			sum.Errors++
			r.Log.Error("collect", "source", src.Name(), "error", err.Error())
			if len(items) == 0 {
				continue
			}
		}
		added, pending, blocked := 0, 0, 0
		for _, it := range items {
			if r.Cfg.Blocked(it.URL) {
				blocked++
				continue
			}
			it.State = model.StateSkipped
			switch {
			case it.Agenda != nil:
				it.State = model.StatePending
			case !it.Published.IsZero() && now.Sub(it.Published) > MaxNewsAge:
			case m.Match(it.Title, it.Summary) != "":
				it.State = model.StatePending
			}
			ok, err := r.Store.AddItem(it, now)
			if err != nil {
				r.Log.Error("collect", "source", src.Name(), "url", it.URL, "error", err.Error())
				continue
			}
			if ok {
				added++
				if it.State == model.StatePending {
					pending++
				}
			}
		}
		sum.Fetched += len(items)
		sum.New += added
		sum.Pending += pending
		sum.Blocked += blocked
		r.Log.Info("collect", "source", src.Name(), "fetched", len(items), "new", added, "pending", pending, "blocked", blocked, "ms", time.Since(start).Milliseconds())
	}
	return sum
}

// ClassifySummary counts classification outcomes
type ClassifySummary struct {
	Calls   int `json:"calls"`
	Events  int `json:"events"`
	Skipped int `json:"skipped"`
	Failed  int `json:"failed"`
}

// Classify turns pending items into events
func (r *Runner) Classify(ctx context.Context) ClassifySummary {
	var sum ClassifySummary
	if r.Classifier == nil {
		r.agendaWithoutClassifier(ctx, &sum)
		return sum
	}
	for sum.Calls < r.Cfg.Claude.MaxCalls && ctx.Err() == nil {
		items, err := r.Store.PendingItems(r.Cfg.Claude.Batch)
		if err != nil {
			r.Log.Error("classify", "error", err.Error())
			return sum
		}
		if len(items) == 0 {
			break
		}
		var ok bool
		if items, ok = r.dropBlocked(items, &sum); !ok {
			return sum
		}
		if len(items) == 0 {
			continue // the batch was all blocked items; fetch the next one
		}
		if !r.classifyBatch(ctx, items, &sum) {
			break // Claude is not working; try again next run
		}
	}
	return sum
}

// classifyBatch sends one batch to Claude and stores the outcome per item; it returns false when the
// call failed
func (r *Runner) classifyBatch(ctx context.Context, items []*model.RawItem, sum *ClassifySummary) bool {
	sum.Calls++
	start := time.Now()
	results, err := r.Classifier.Classify(ctx, items, r.Now().In(sources.Amsterdam))
	if err != nil {
		r.Log.Error("classify", "items", len(items), "error", err.Error())
		for _, it := range items {
			if it.Agenda != nil && it.Attempts+1 >= r.Cfg.Retention.MaxAttempts {
				r.apply(ctx, it, events.FromAgenda(it), sum) // agenda data is good enough on its own
				continue
			}
			r.fail(it, sum)
		}
		return false
	}
	byIndex := map[int]classify.Result{}
	for _, res := range results {
		byIndex[res.Index] = res
	}
	for i, it := range items {
		res, ok := byIndex[i]
		switch {
		case !ok:
			r.fail(it, sum)
		case !res.IsEvent:
			sum.Skipped++
			if err := r.Store.SetItemState(it.ID, model.StateSkipped, 0); err != nil {
				r.Log.Error("classify", "item", it.ID, "error", err.Error())
			}
		default:
			r.apply(ctx, it, res, sum)
		}
	}
	r.Log.Info("classify", "items", len(items), "results", len(results), "ms", time.Since(start).Milliseconds())
	return true
}

// agendaWithoutClassifier turns agenda items into events directly; news items wait for Claude
func (r *Runner) agendaWithoutClassifier(ctx context.Context, sum *ClassifySummary) {
	items, err := r.Store.PendingItems(1000)
	if err != nil {
		r.Log.Error("classify", "error", err.Error())
		return
	}
	items, _ = r.dropBlocked(items, sum)
	for _, it := range items {
		if it.Agenda != nil && ctx.Err() == nil {
			r.apply(ctx, it, events.FromAgenda(it), sum)
		}
	}
}

// dropBlocked skips pending items on blocked domains, stored before the domain was blocked; ok is
// false when one could not be marked
func (r *Runner) dropBlocked(items []*model.RawItem, sum *ClassifySummary) (keep []*model.RawItem, ok bool) {
	ok = true
	for _, it := range items {
		if !r.Cfg.Blocked(it.URL) {
			keep = append(keep, it)
			continue
		}
		sum.Skipped++
		if err := r.Store.SetItemState(it.ID, model.StateSkipped, 0); err != nil {
			r.Log.Error("classify", "item", it.ID, "error", err.Error())
			ok = false
		}
	}
	return keep, ok
}

func (r *Runner) apply(ctx context.Context, it *model.RawItem, res classify.Result, sum *ClassifySummary) {
	id, err := r.Builder.Apply(ctx, it, res)
	if err != nil {
		r.Log.Error("classify", "item", it.ID, "url", it.URL, "error", err.Error())
		r.fail(it, sum)
		return
	}
	sum.Events++
	if err := r.Store.SetItemState(it.ID, model.StateDone, id); err != nil {
		r.Log.Error("classify", "item", it.ID, "error", err.Error())
	}
}

func (r *Runner) fail(it *model.RawItem, sum *ClassifySummary) {
	sum.Failed++
	if err := r.Store.FailItem(it.ID, r.Cfg.Retention.MaxAttempts); err != nil {
		r.Log.Error("classify", "item", it.ID, "error", err.Error())
	}
}

// Correlate recomputes the links between events and returns how many events have one
func (r *Runner) Correlate() (int, error) {
	evs, err := r.Store.AllEvents()
	if err != nil {
		return 0, err
	}
	links := correlate.Links(evs)
	return len(links), r.Store.ReplaceLinks(links)
}

// Archive asks the Wayback Machine for snapshots of the newest sources that have none yet
func (r *Runner) Archive(ctx context.Context) int {
	if r.Archiver == nil || r.Cfg.Archive.PerRun == 0 {
		return 0
	}
	cands, err := r.Store.ArchiveCandidates(r.Cfg.Archive.PerRun)
	if err != nil {
		r.Log.Error("archive", "error", err.Error())
		return 0
	}
	n := 0
	for _, c := range cands {
		if ctx.Err() != nil {
			break
		}
		snapshot := ""
		if archive.Archivable(c.URL) {
			if snapshot, err = r.Archiver.Save(ctx, c.URL); err != nil {
				r.Log.Warn("archive", "url", c.URL, "error", err.Error())
			}
		}
		if err := r.Store.SetArchive(c.ItemID, snapshot); err != nil {
			r.Log.Error("archive", "item", c.ItemID, "error", err.Error())
		}
		if snapshot != "" {
			n++
		}
	}
	return n
}

// Export writes the content and data files
func (r *Runner) Export() (export.Result, error) {
	evs, err := r.Store.AllEvents()
	if err != nil {
		return export.Result{}, err
	}
	return export.Write(r.Cfg.EventsDir, filterBlocked(r.Cfg, evs), r.Rater)
}

// filterBlocked removes sources on blocked domains from events, and events that have no other source,
// so an event built from a site that was blocked later disappears from the site
func filterBlocked(cfg *config.Config, evs []*model.Event) []*model.Event {
	if len(cfg.BlockedDomains) == 0 {
		return evs
	}
	out := evs[:0:0]
	for _, e := range evs {
		var refs []model.SourceRef
		for _, s := range e.Sources {
			if !cfg.Blocked(s.URL) {
				refs = append(refs, s)
			}
		}
		if len(refs) == 0 && len(e.Sources) > 0 {
			continue
		}
		if len(refs) != len(e.Sources) {
			c := *e
			c.Sources = refs
			e = &c
		}
		out = append(out, e)
	}
	return out
}

// Summary describes one update run
type Summary struct {
	Collect   CollectSummary  `json:"collect"`
	Classify  ClassifySummary `json:"classify"`
	Linked    int             `json:"linked"`
	Archived  int             `json:"archived"`
	Export    export.Result   `json:"export"`
	Pruned    int64           `json:"pruned"`
	Published bool            `json:"published"`
	Error     string          `json:"error,omitempty"`
}

// Update runs the whole pipeline
func (r *Runner) Update(ctx context.Context) (Summary, error) {
	var sum Summary
	runID, err := r.Store.StartRun(r.Now())
	if err != nil {
		return sum, err
	}
	err = r.update(ctx, &sum)
	if err != nil {
		sum.Error = err.Error()
	}
	if ferr := r.Store.FinishRun(runID, r.Now(), sum); ferr != nil && err == nil {
		err = ferr
	}
	return sum, err
}

func (r *Runner) update(ctx context.Context, sum *Summary) error {
	if r.Git != nil {
		if err := r.Git.Check(ctx); err != nil {
			return fmt.Errorf("publish: %w", err)
		}
		if err := r.Git.Pull(ctx); err != nil {
			r.Log.Warn("publish", "step", "pull", "error", err.Error())
		}
	}
	sum.Collect = r.Collect(ctx)
	sum.Classify = r.Classify(ctx)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var err error
	if sum.Pruned, err = r.Store.PruneSkipped(r.Now().Add(-r.Cfg.Retention.SkippedItems)); err != nil {
		return err
	}
	if sum.Linked, err = r.Correlate(); err != nil {
		return fmt.Errorf("correlate: %w", err)
	}
	sum.Archived = r.Archive(ctx)
	if sum.Export, err = r.Export(); err != nil {
		return fmt.Errorf("export: %w", err)
	}
	r.Log.Info("export", "events", sum.Export.Events, "written", sum.Export.Written, "removed", sum.Export.Removed)
	if r.Git == nil {
		return nil
	}
	msg := fmt.Sprintf("Update: %d events (%d files written, %d removed)", sum.Export.Events, sum.Export.Written, sum.Export.Removed)
	pushed, err := r.Git.Push(ctx, msg, r.Now())
	sum.Published = pushed && err == nil
	if err != nil {
		return fmt.Errorf("publish: %w", err)
	}
	if pushed && r.Dispatch != nil {
		if err := r.Dispatch(ctx); err != nil {
			// The scheduled build picks the push up later
			r.Log.Warn("publish", "step", "dispatch", "error", err.Error())
		}
	}
	return nil
}
