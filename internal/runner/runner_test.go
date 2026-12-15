package runner

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sbroekhoven/brandhaardjes/internal/assess"
	"github.com/sbroekhoven/brandhaardjes/internal/classify"
	"github.com/sbroekhoven/brandhaardjes/internal/config"
	"github.com/sbroekhoven/brandhaardjes/internal/events"
	"github.com/sbroekhoven/brandhaardjes/internal/export"
	"github.com/sbroekhoven/brandhaardjes/internal/model"
	"github.com/sbroekhoven/brandhaardjes/internal/publish"
	"github.com/sbroekhoven/brandhaardjes/internal/sources"
	"github.com/sbroekhoven/brandhaardjes/internal/store"
)

type fakeSource struct {
	name  string
	items []*model.RawItem
}

func (f *fakeSource) Name() string { return f.name }
func (f *fakeSource) Fetch(context.Context) ([]*model.RawItem, error) {
	var out []*model.RawItem
	for _, it := range f.items {
		c := *it
		out = append(out, &c)
	}
	return out, nil
}

// fakeClassifier says items whose title mentions "rellen" are riots in Rotterdam
type fakeClassifier struct {
	calls int
	err   error
}

func (f *fakeClassifier) Classify(_ context.Context, items []*model.RawItem, _ time.Time) ([]classify.Result, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	var res []classify.Result
	for i, it := range items {
		r := classify.Result{Index: i}
		switch {
		case it.Agenda != nil:
			r = events.FromAgenda(it)
			r.Index, r.TitleEN = i, "EN "+it.Title
		case strings.Contains(strings.ToLower(it.Title), "rellen"):
			r = classify.Result{Index: i, IsEvent: true, Type: "rellen", TitleNL: it.Title, TitleEN: "Riots", Place: "Rotterdam", Start: "2026-10-29T22:00"}
		}
		res = append(res, r)
	}
	return res, nil
}

type fakeGeo struct{}

func (fakeGeo) Lookup(context.Context, string, string) (*store.GeoResult, error) {
	return &store.GeoResult{Found: true, Lat: 51.92, Lon: 4.48, Place: "Rotterdam", Gemeente: "Rotterdam", Provincie: "Zuid-Holland"}, nil
}
func (fakeGeo) Reverse(_ context.Context, lat, lon float64) (*store.GeoResult, error) {
	return &store.GeoResult{Found: true, Lat: lat, Lon: lon, Place: "Utrecht", Gemeente: "Utrecht", Provincie: "Utrecht"}, nil
}

func newRunner(t *testing.T, cl classify.Classifier) *Runner {
	dir := t.TempDir()
	cfg, err := config.Parse("test", []byte("database: "+filepath.Join(dir, "db")+"\nevents_dir: "+filepath.Join(dir, "events")+"\n"))
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(cfg.Database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	now := func() time.Time { return time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC) }
	news := &fakeSource{name: "nos", items: []*model.RawItem{
		{URL: "https://nos.nl/1", Title: "Rellen in Rotterdam-Zuid", Published: now().Add(-time.Hour)},
		{URL: "https://nos.nl/2", Title: "Het weer wordt zonnig", Published: now().Add(-time.Hour)},
		{URL: "https://nos.nl/3", Title: "Oude rellen", Published: now().AddDate(0, 0, -30)},
	}}
	agenda := &fakeSource{name: "wkid", items: []*model.RawItem{
		{URL: "https://wkid/1", Title: "Klimaatmars", Agenda: &model.Agenda{Start: time.Date(2026, 11, 7, 13, 0, 0, 0, sources.Amsterdam), Place: "Utrecht", Lat: 52.09, Lon: 5.12}},
	}}
	if cl == nil {
		cl = &fakeClassifier{}
	}
	return &Runner{
		Cfg: cfg, Store: st, Sources: []sources.Source{news, agenda}, Classifier: cl,
		Builder: &events.Builder{Store: st, Geo: fakeGeo{}, Now: now}, Rater: assess.NewRater(cfg),
		Log: slog.New(slog.NewJSONHandler(io.Discard, nil)), Now: now,
	}
}

func TestUpdate(t *testing.T) {
	r := newRunner(t, nil)
	sum, err := r.Update(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if sum.Collect.New != 4 || sum.Collect.Pending != 2 {
		t.Errorf("collect %+v (the weather and the month-old report must be skipped)", sum.Collect)
	}
	if sum.Classify.Events != 2 || sum.Export.Events != 2 {
		t.Errorf("classify %+v export %+v", sum.Classify, sum.Export)
	}
	if _, err := os.Stat(filepath.Join(r.Cfg.EventsDir, export.ContentDir, "2026-11-07-utrecht-klimaatmars.en.md")); err != nil {
		t.Error(err)
	}

	// A second run finds nothing new and changes no files
	sum, err = r.Update(context.Background())
	if err != nil || sum.Collect.New != 0 || sum.Export.Changed() {
		t.Errorf("second run: %v %+v", err, sum)
	}
}

func TestClassifierDown(t *testing.T) {
	cl := &fakeClassifier{err: errors.New("Not logged in")}
	r := newRunner(t, cl)
	r.Cfg.Retention.MaxAttempts = 2
	ctx := context.Background()
	r.Collect(ctx)
	sum := r.Classify(ctx)
	if cl.calls != 1 || sum.Events != 0 || sum.Failed != 2 {
		t.Errorf("first: calls %d, %+v (one failing call is enough per run)", cl.calls, sum)
	}
	// On the last attempt agenda items are published from their own data; news is given up
	sum = r.Classify(ctx)
	if sum.Events != 1 || sum.Failed != 1 {
		t.Errorf("second: %+v", sum)
	}
	if items, _ := r.Store.PendingItems(10); len(items) != 0 {
		t.Errorf("%d items still pending", len(items))
	}
}

func TestPublish(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	r := newRunner(t, nil)
	remote := filepath.Join(t.TempDir(), "remote.git")
	gitRun(t, "", "init", "--quiet", "--bare", remote)
	gitRun(t, "", "clone", "--quiet", remote, r.Cfg.EventsDir)
	gitRun(t, r.Cfg.EventsDir, "checkout", "--quiet", "--orphan", "events")
	r.Git = &publish.Git{Dir: r.Cfg.EventsDir, Remote: "origin", Branch: "events", Author: "bot <bot@example.nl>"}

	sum, err := r.Update(context.Background())
	if err != nil || !sum.Published {
		t.Fatalf("%v %+v", err, sum)
	}
	out := gitRun(t, "", "--git-dir", remote, "log", "--format=%an %s", "events")
	if !strings.HasPrefix(out, "bot Update: 2 events") {
		t.Errorf("remote log %q", out)
	}
	sum, err = r.Update(context.Background())
	if err != nil || sum.Published {
		t.Errorf("second run published again: %v %+v", err, sum)
	}
}

func gitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return string(out)
}

func TestBlockedDomains(t *testing.T) {
	r := newRunner(t, nil)
	r.Cfg.BlockedDomains = []string{"news-pravda.com"}
	pravda := &fakeSource{name: "brave", items: []*model.RawItem{
		{URL: "https://dutch.news-pravda.com/1", Title: "Rellen in Rotterdam", Published: r.Now().Add(-time.Hour)},
	}}
	r.Sources = append(r.Sources, pravda)
	sum, err := r.Update(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if sum.Collect.Blocked != 1 || sum.Collect.New != 4 {
		t.Errorf("collect %+v", sum.Collect)
	}
	if known, _ := r.Store.HasItem("https://dutch.news-pravda.com/1"); known {
		t.Error("blocked item was stored")
	}
}

func TestBlockedPending(t *testing.T) {
	// An item stored before its domain was blocked is skipped, not classified
	r := newRunner(t, nil)
	r.Sources = []sources.Source{&fakeSource{name: "brave", items: []*model.RawItem{
		{URL: "https://dutch.news-pravda.com/1", Title: "Rellen in Rotterdam", Published: r.Now().Add(-time.Hour)},
	}}}
	if sum := r.Collect(context.Background()); sum.Pending != 1 {
		t.Fatalf("collect %+v", sum)
	}
	r.Cfg.BlockedDomains = []string{"news-pravda.com"}
	if sum := r.Classify(context.Background()); sum.Events != 0 || sum.Skipped != 1 || sum.Calls != 0 {
		t.Errorf("classify %+v", sum)
	}
}

func TestFilterBlocked(t *testing.T) {
	cfg := &config.Config{BlockedDomains: []string{"news-pravda.com"}}
	only := &model.Event{Slug: "only", Sources: []model.SourceRef{{URL: "https://dutch.news-pravda.com/1"}}}
	mixed := &model.Event{Slug: "mixed", Sources: []model.SourceRef{{URL: "https://nos.nl/1"}, {URL: "https://news-pravda.com/2"}}}
	clean := &model.Event{Slug: "clean", Sources: []model.SourceRef{{URL: "https://nos.nl/3"}}}
	out := filterBlocked(cfg, []*model.Event{only, mixed, clean})
	if len(out) != 2 || out[0].Slug != "mixed" || out[1] != clean {
		t.Fatalf("got %d events", len(out))
	}
	if len(out[0].Sources) != 1 || out[0].Sources[0].URL != "https://nos.nl/1" {
		t.Errorf("mixed sources: %+v", out[0].Sources)
	}
	if len(mixed.Sources) != 2 {
		t.Error("the original event was changed")
	}
}

func TestAdd(t *testing.T) {
	cl := &fakeClassifier{}
	r := newRunner(t, cl)
	ctx := context.Background()
	r.Cfg.BlockedDomains = []string{"blocked.example"}

	// An old article without any keyword still goes to Claude
	res, err := r.Add(ctx, &model.RawItem{URL: "https://at5.nl/1", Title: "Onrust in Rotterdam: rellen na wedstrijd", Published: r.Now().AddDate(0, -1, 0)}, true)
	if err != nil || res.Outcome != AddEvent || res.Event == nil || res.Event.Type != model.TypeRellen {
		t.Fatalf("event: %+v %v", res, err)
	}
	if it, _ := r.Store.ItemByURL("https://at5.nl/1"); it.Source != model.SourceManual {
		t.Errorf("source %q", it.Source)
	}
	if res, err = r.Add(ctx, &model.RawItem{URL: "https://at5.nl/1", Title: "x"}, true); err != nil || res.Outcome != AddKnown || cl.calls != 1 {
		t.Errorf("again: %+v %v, calls %d", res, err, cl.calls)
	}

	// Claude says no
	if res, err = r.Add(ctx, &model.RawItem{URL: "https://at5.nl/2", Title: "Het weer"}, true); err != nil || res.Outcome != AddSkipped {
		t.Errorf("skipped: %+v %v", res, err)
	}
	// A skipped feed item added by hand is classified again
	r.Collect(ctx)
	if res, err = r.Add(ctx, &model.RawItem{URL: "https://nos.nl/2", Title: "Toch rellen"}, true); err != nil || res.Outcome != AddEvent {
		t.Errorf("requeued: %+v %v", res, err)
	}

	if res, err = r.Add(ctx, &model.RawItem{URL: "https://at5.nl/3", Title: "Rellen"}, false); err != nil || res.Outcome != AddPending {
		t.Errorf("no classify: %+v %v", res, err)
	}
	if _, err = r.Add(ctx, &model.RawItem{URL: "https://news.blocked.example/1", Title: "Rellen"}, true); err == nil {
		t.Error("a blocked domain must be refused")
	}
}
