package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/sbroekhoven/brandhaardjes/internal/archive"
	"github.com/sbroekhoven/brandhaardjes/internal/assess"
	"github.com/sbroekhoven/brandhaardjes/internal/classify"
	"github.com/sbroekhoven/brandhaardjes/internal/config"
	"github.com/sbroekhoven/brandhaardjes/internal/events"
	"github.com/sbroekhoven/brandhaardjes/internal/export"
	"github.com/sbroekhoven/brandhaardjes/internal/geocode"
	"github.com/sbroekhoven/brandhaardjes/internal/model"
	"github.com/sbroekhoven/brandhaardjes/internal/publish"
	"github.com/sbroekhoven/brandhaardjes/internal/runner"
	"github.com/sbroekhoven/brandhaardjes/internal/sources"
	"github.com/sbroekhoven/brandhaardjes/internal/sources/article"
	"github.com/sbroekhoven/brandhaardjes/internal/store"
)

// Set by goreleaser through -ldflags
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

const toolName = "brandhaardjes"

const usage = `usage: brandhaardjes [-config file] <command> [arguments]

Commands:
  update [-no-publish]   collect, classify, export and publish (the cron job, every half hour)
  collect                only fetch the sources and store new items
  classify               only classify pending items into events
  export                 only link related events and write the Hugo content and events.json
  add [flags] <url>...   add news articles by hand; Claude decides whether each one is an event
  sources                fetch every source and show what it delivers, without storing anything
  list [-n N] [-all]     show upcoming events (or the most recent N with -all)
  hide <slug>            remove an event from the site (it stays in the database)
  unhide <slug>          show a hidden event again
  status                 show totals and the last run

Flags:
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet(toolName, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprint(stderr, usage)
		fs.PrintDefaults()
	}
	configPath := fs.String("config", "", "configuration file (default: ./brandhaardjes.yaml, then /etc/brandhaardjes/brandhaardjes.yaml)")
	showVersion := fs.Bool("version", false, "print version and exit")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *showVersion {
		fmt.Fprintf(stdout, "%s %s (commit %s, built %s)\n", toolName, version, commit, date)
		return 0
	}
	if fs.NArg() == 0 {
		fs.Usage()
		return 2
	}
	path, err := config.Find(*configPath)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	cfg, err := config.Load(path)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if err := commandRun(ctx, cfg, fs.Arg(0), fs.Args()[1:], stdout, stderr); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

func commandRun(ctx context.Context, cfg *config.Config, cmd string, args []string, stdout, stderr io.Writer) error {
	st, err := store.Open(cfg.Database)
	if err != nil {
		return err
	}
	defer st.Close()

	h := sources.NewHTTP(cfg.UserAgent, cfg.Timeout)
	r := &runner.Runner{
		Cfg:       cfg,
		Store:     st,
		Sources:   runner.BuildSources(cfg, h, st),
		Intervals: runner.Intervals(cfg),
		Builder:   &events.Builder{Store: st, Geo: geocode.New(h, st, time.Now), Now: time.Now},
		Rater:     assess.NewRater(cfg),
		Log:       slog.New(slog.NewJSONHandler(stderr, nil)),
		Now:       time.Now,
	}
	if cfg.Archive.Enabled {
		// Save Page Now is slow: it fetches the page itself before it answers
		r.Archiver = &archive.Wayback{HTTP: sources.NewHTTP(cfg.UserAgent, 2*time.Minute)}
	}
	if cfg.Claude.Enabled {
		r.Classifier = &classify.Claude{Path: cfg.Claude.Path, Model: cfg.Claude.Model, Timeout: cfg.Claude.Timeout}
	}

	switch cmd {
	case "update":
		fs := flag.NewFlagSet("update", flag.ContinueOnError)
		noPublish := fs.Bool("no-publish", false, "do not commit and push, even when publish is enabled")
		if err := fs.Parse(args); err != nil {
			return err
		}
		if cfg.Publish.Enabled && !*noPublish {
			r.Git = &publish.Git{Dir: cfg.EventsDir, Remote: cfg.Publish.Remote, Branch: cfg.Publish.Branch, Author: cfg.Publish.Author,
				Paths: []string{export.ContentDir, export.DataFile}}
			if d := cfg.Publish.Dispatch; d.Repo != "" {
				token := os.Getenv(d.TokenEnv)
				if token == "" {
					r.Log.Warn("publish", "dispatch", "no token in $"+d.TokenEnv+"; the workflow is not started")
				} else {
					r.Dispatch = func(ctx context.Context) error {
						return publish.Dispatch(ctx, h.Client, d.Repo, d.Workflow, d.Ref, token)
					}
				}
			}
		}
		lock, err := runner.TryLock(cfg.Database + ".lock")
		if errors.Is(err, runner.ErrLocked) {
			r.Log.Info("update", "skipped", "previous run is still busy")
			return nil
		}
		if err != nil {
			return err
		}
		defer lock.Unlock()
		start := time.Now()
		sum, err := r.Update(ctx)
		r.Log.Info("update", "summary", sum, "ms", time.Since(start).Milliseconds())
		return err
	case "collect":
		sum := r.Collect(ctx)
		return printJSON(stdout, sum)
	case "classify":
		sum := r.Classify(ctx)
		return printJSON(stdout, sum)
	case "export":
		if _, err := r.Correlate(); err != nil {
			return err
		}
		res, err := r.Export()
		if err != nil {
			return err
		}
		return printJSON(stdout, res)
	case "add":
		return add(ctx, r, h, args, stdout)
	case "sources":
		return showSources(ctx, r, stdout)
	case "list":
		return list(st, args, stdout)
	case "hide", "unhide":
		if len(args) != 1 {
			return fmt.Errorf("usage: %s %s <slug>", toolName, cmd)
		}
		if err := st.SetHidden(filepath.Base(args[0]), cmd == "hide", time.Now()); err != nil {
			return fmt.Errorf("%s: %w", args[0], err)
		}
		fmt.Fprintf(stdout, "%s: %sd; the site changes with the next update (or run export)\n", args[0], cmd)
		return nil
	case "status":
		return status(st, stdout)
	default:
		return fmt.Errorf("unknown command %q; run %s -h", cmd, toolName)
	}
}

func printJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func add(ctx context.Context, r *runner.Runner, h *sources.HTTP, args []string, w io.Writer) error {
	fs := flag.NewFlagSet("add", flag.ContinueOnError)
	title := fs.String("title", "", "article title, instead of the one on the page")
	text := fs.String("text", "", "article text for Claude, instead of the page; with -title the page is not fetched (paywalls, cookie walls)")
	published := fs.String("published", "", "publication date or time, e.g. 2026-11-09 or 2026-11-09T14:30, instead of the one on the page")
	noClassify := fs.Bool("no-classify", false, "only store the articles; the next update classifies them")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "usage: brandhaardjes add [flags] <url>...")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		fs.Usage()
		return errors.New("give at least one URL")
	}
	if (*title != "" || *text != "" || *published != "") && fs.NArg() > 1 {
		return errors.New("-title, -text and -published apply to one URL at a time")
	}
	var pubTime time.Time
	if *published != "" {
		var ok bool
		if pubTime, ok = article.ParseTime(*published); !ok {
			return fmt.Errorf("-published %q: use 2026-11-09 or 2026-11-09T14:30", *published)
		}
	}
	classifyNow := !*noClassify
	if classifyNow && r.Classifier == nil {
		fmt.Fprintln(w, "Claude is disabled in the configuration; the articles are only stored")
		classifyNow = false
	}
	// An update writes the same database; don't classify alongside it, let it pick the articles up
	if classifyNow {
		lock, err := runner.TryLock(r.Cfg.Database + ".lock")
		switch {
		case errors.Is(err, runner.ErrLocked):
			fmt.Fprintln(w, "an update is running; the articles are stored and classified by the next update")
			classifyNow = false
		case err != nil:
			return err
		default:
			defer lock.Unlock()
		}
	}

	failed := 0
	for _, raw := range fs.Args() {
		link, err := article.Normalize(raw)
		if err != nil {
			fmt.Fprintf(w, "%s\n  error: %v\n", raw, err)
			failed++
			continue
		}
		fmt.Fprintln(w, link)
		var it *model.RawItem
		if *title != "" && *text != "" {
			it = &model.RawItem{URL: link}
		} else if it, err = article.Fetch(ctx, h, link); err != nil && !(errors.Is(err, article.ErrNoContent) && it != nil && (*title != "" || *text != "")) {
			fmt.Fprintf(w, "  error: %v\n", err)
			failed++
			continue
		}
		if *title != "" {
			it.Title = *title
		}
		if *text != "" {
			it.Summary = sources.Truncate(*text, article.MaxText)
		}
		if !pubTime.IsZero() {
			it.Published = pubTime
		}
		if it.Title == "" {
			fmt.Fprintln(w, "  error: no title; pass -title")
			failed++
			continue
		}
		fmt.Fprintf(w, "  title: %s\n", it.Title)
		if it.Published.IsZero() {
			fmt.Fprintln(w, "  published: unknown (relative dates like \"zaterdag\" count from today; pass -published to fix)")
		} else {
			fmt.Fprintf(w, "  published: %s\n", it.Published.In(sources.Amsterdam).Format("2006-01-02 15:04"))
		}
		res, err := r.Add(ctx, it, classifyNow)
		if err != nil {
			fmt.Fprintf(w, "  error: %v\n", err)
			failed++
			continue
		}
		switch res.Outcome {
		case runner.AddEvent:
			when := res.Event.Start.In(sources.Amsterdam).Format("2006-01-02 15:04")
			if res.Event.AllDay {
				when = when[:10]
			}
			fmt.Fprintf(w, "  event: %s (%s, %s, %s)\n  slug: %s\n", res.Event.TitleNL, res.Event.Type, res.Event.Place, when, res.Event.Slug)
		case runner.AddKnown:
			fmt.Fprintf(w, "  already a source of: %s\n  slug: %s\n", res.Event.TitleNL, res.Event.Slug)
		case runner.AddSkipped:
			fmt.Fprintln(w, "  not added: Claude says this is not a protest, riot or other event for the map")
		case runner.AddPending:
			fmt.Fprintln(w, "  stored; the next update classifies it")
		}
	}
	fmt.Fprintln(w, "The site changes with the next update (or run export).")
	if failed > 0 {
		return fmt.Errorf("%d of %d articles not added", failed, fs.NArg())
	}
	return nil
}

func showSources(ctx context.Context, r *runner.Runner, w io.Writer) error {
	m := classify.NewMatcher(r.Cfg.Keywords)
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "SOURCE\tITEMS\tKEYWORD MATCH\tAGENDA\tERROR")
	for _, src := range r.Sources {
		items, err := src.Fetch(ctx)
		match, agenda := 0, 0
		for _, it := range items {
			if it.Agenda != nil {
				agenda++
			} else if m.Match(it.Title, it.Summary) != "" {
				match++
			}
		}
		msg := ""
		if err != nil {
			msg = err.Error()
		}
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%s\n", src.Name(), len(items), match, agenda, msg)
	}
	return tw.Flush()
}

func list(st *store.Store, args []string, w io.Writer) error {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	n := fs.Int("n", 50, "maximum number of events")
	all := fs.Bool("all", false, "most recent events instead of upcoming ones")
	if err := fs.Parse(args); err != nil {
		return err
	}
	evs, err := st.AllEvents()
	if err != nil {
		return err
	}
	now := time.Now()
	if *all {
		sort.SliceStable(evs, func(i, j int) bool { return evs[i].Start.After(evs[j].Start) })
	} else {
		var upcoming = evs[:0]
		for _, e := range evs {
			if !e.Start.Before(now.Add(-12 * time.Hour)) {
				upcoming = append(upcoming, e)
			}
		}
		evs = upcoming
	}
	if len(evs) > *n {
		evs = evs[:*n]
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "START\tTYPE\tPLACE\tSRC\tSLUG\tTITLE")
	for _, e := range evs {
		title := e.TitleNL
		if e.Hidden {
			title = "[hidden] " + title
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%s\t%s\n", e.Start.In(sources.Amsterdam).Format("2006-01-02 15:04"), e.Type, e.Place, len(e.Sources), e.Slug, title)
	}
	return tw.Flush()
}

func status(st *store.Store, w io.Writer) error {
	s, err := st.Status(time.Now())
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "Events: %d (%d upcoming, %d hidden)\n", s.Events, s.Upcoming, s.Hidden)
	var states []string
	for k, v := range s.Items {
		states = append(states, fmt.Sprintf("%s %d", k, v))
	}
	sort.Strings(states)
	fmt.Fprintf(w, "Items: %s\n", strings.Join(states, ", "))
	var srcs []string
	for k := range s.Sources {
		srcs = append(srcs, k)
	}
	sort.Strings(srcs)
	for _, k := range srcs {
		fmt.Fprintf(w, "  %-28s %d\n", k, s.Sources[k])
	}
	if s.LastRun.IsZero() {
		fmt.Fprintln(w, "Last run: never")
	} else {
		fmt.Fprintf(w, "Last run: %s %s\n", s.LastRun.In(sources.Amsterdam).Format("2006-01-02 15:04"), s.LastRunOK)
	}
	return nil
}
