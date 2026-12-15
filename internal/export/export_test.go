package export

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/sbroekhoven/brandhaardjes/internal/assess"
	"github.com/sbroekhoven/brandhaardjes/internal/config"
	"github.com/sbroekhoven/brandhaardjes/internal/model"
	"github.com/sbroekhoven/brandhaardjes/internal/sources"
)

func rater() *assess.Rater {
	return assess.NewRater(&config.Config{
		Sources: []config.Source{{Name: "wkid", Reliability: "C", Evidence: "agenda"}, {Name: "alerts", Reliability: "C", Evidence: "news"}},
		Domains: map[string]config.Rating{"nos.nl": {Reliability: "B", Evidence: "news"}},
	})
}

// validate checks events.json against the schema (published on the site as /data/schema/v1.json)
func validate(t *testing.T, data []byte) {
	t.Helper()
	f, err := os.Open("../../schema/v1.json")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	doc, err := jsonschema.UnmarshalJSON(f)
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	if err := c.AddResource(Schema, doc); err != nil {
		t.Fatal(err)
	}
	sch, err := c.Compile(Schema)
	if err != nil {
		t.Fatal(err)
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if err := sch.Validate(inst); err != nil {
		t.Errorf("events.json does not match the schema: %v", err)
	}
}

func TestWrite(t *testing.T) {
	dir := t.TempDir()
	start := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	events := []*model.Event{
		{ID: 1, Slug: "2026-11-07-utrecht-klimaatmars", TitleNL: "Klimaatmars", TitleEN: "Climate march", SummaryNL: "Een mars: met dubbele punt.",
			Type: "demonstratie", Start: start, Place: "Utrecht", Provincie: "Utrecht", Lat: 52.0907374, Lon: 5.1214201, Created: start, Updated: start,
			Sources: []model.SourceRef{{Name: "wkid", URL: "https://example.nl/a", Title: "Klimaatmars"}}},
		{ID: 2, Slug: "verborgen", TitleNL: "Verborgen", TitleEN: "Hidden", Type: "overig", Start: start, Hidden: true, Created: start, Updated: start},
	}
	os.MkdirAll(filepath.Join(dir, ContentDir), 0o755)
	stale := filepath.Join(dir, ContentDir, "oud.md")
	os.WriteFile(stale, []byte("old"), 0o644)

	res, err := Write(dir, events, rater())
	if err != nil {
		t.Fatal(err)
	}
	if res.Events != 1 || res.Removed != 1 || res.Written != 5 { // 2 pages, 2 section indexes, events.json
		t.Errorf("result %+v", res)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Error("stale page not removed")
	}
	if _, err := os.Stat(filepath.Join(dir, ContentDir, "verborgen.md")); !os.IsNotExist(err) {
		t.Error("hidden event exported")
	}

	nl, _ := os.ReadFile(filepath.Join(dir, ContentDir, "2026-11-07-utrecht-klimaatmars.md"))
	for _, want := range []string{"title: Klimaatmars\n", "date: \"2026-11-07T13:00:00+01:00\"", "soorten:\n  - demonstratie", "lat: 52.09074", "Een mars: met dubbele punt.\n", "aliases:\n  - /id/BH-2026-000001/\n"} {
		if !strings.Contains(string(nl), want) {
			t.Errorf("page misses %q:\n%s", want, nl)
		}
	}
	en, _ := os.ReadFile(filepath.Join(dir, ContentDir, "2026-11-07-utrecht-klimaatmars.en.md"))
	if !strings.Contains(string(en), "title: Climate march") || !strings.Contains(string(en), "Een mars") || !strings.Contains(string(en), "aliases:\n  - /id/BH-2026-000001/\n") {
		t.Errorf("English page should fall back to the Dutch summary:\n%s", en)
	}

	var data Data
	b, _ := os.ReadFile(filepath.Join(dir, DataFile))
	if err := json.Unmarshal(b, &data); err != nil || data.Version != 1 || len(data.Events) != 1 || data.Events[0].Title["en"] != "Climate march" || data.Events[0].Sources != 1 {
		t.Errorf("events.json: %v %s", err, b)
	}
	if e := data.Events[0]; e.Code != "C3" || e.ID != "BH-2026-000001" || e.StartUTC != "2026-11-07T12:00:00Z" {
		t.Errorf("assessment in events.json: %+v", e)
	}
	validate(t, b)

	// Same input, same output: nothing to commit
	res, err = Write(dir, events, rater())
	if err != nil || res.Changed() {
		t.Errorf("second write changed files: %v %+v", err, res)
	}
}

func TestWriteSeriesAndRelated(t *testing.T) {
	dir := t.TempDir()
	at := func(day int) time.Time { return time.Date(2026, 11, day, 17, 0, 0, 0, sources.Amsterdam) }
	vigil := func(id int64, day int) *model.Event {
		return &model.Event{ID: id, Slug: "wake-" + at(day).Format("02"), TitleNL: "Wake", TitleEN: "Vigil", Type: model.TypeHerdenking, Start: at(day),
			Place: "Apeldoorn", Gemeente: "Apeldoorn", Location: "Marktplein", Precision: model.PrecisionAdres, Lat: 52.2, Lon: 5.9,
			Created: at(1), Updated: at(1), Sources: []model.SourceRef{{Name: "wkid", URL: "https://watkanikdoen.nl/x", Fetched: at(1)}}}
	}
	riot := &model.Event{ID: 9, Slug: "rellen", TitleNL: "Rellen", TitleEN: "Riots", Type: model.TypeRellen, Start: at(9).Add(3 * time.Hour),
		Place: "Apeldoorn", Gemeente: "Apeldoorn", Created: at(9), Updated: at(9), Signals: []string{model.SignalGeweld},
		Sources: []model.SourceRef{{Name: "alerts", URL: "https://nos.nl/artikel/1", Published: at(10)}}}
	events := []*model.Event{vigil(1, 2), vigil(2, 9), vigil(3, 16), vigil(4, 23), riot}
	for _, e := range events[1:4] {
		e.Links = []model.Link{{EventID: 1, Kind: model.LinkSeries}}
	}
	events[1].Links = append(events[1].Links, model.Link{EventID: 9, Kind: model.LinkEscalate})

	if _, err := Write(dir, events, rater()); err != nil {
		t.Fatal(err)
	}
	page, _ := os.ReadFile(filepath.Join(dir, ContentDir, "wake-09.md"))
	for _, want := range []string{"reeksen:\n  - BH-S-2026-0001", "series:\n    id: BH-S-2026-0001\n    count: 4", "kind: escalatie", "slug: wake-02\n      kind: plek", "precision: adres", "disruption: laag"} {
		if strings.Contains(want, "slug: wake-02") {
			// the earlier vigil at the same spot is in the same series, so it is not listed again
			if strings.Contains(string(page), want) {
				t.Errorf("series member listed as same place:\n%s", page)
			}
			continue
		}
		if !strings.Contains(string(page), want) {
			t.Errorf("page misses %q:\n%s", want, page)
		}
	}
	riotPage, _ := os.ReadFile(filepath.Join(dir, ContentDir, "rellen.md"))
	for _, want := range []string{"code: B2", "disruption: hoog", "disruptionBasis: gemeld", "reliability: B\n      evidence: news"} {
		if !strings.Contains(string(riotPage), want) {
			t.Errorf("riot page misses %q:\n%s", want, riotPage)
		}
	}
	b, _ := os.ReadFile(filepath.Join(dir, DataFile))
	validate(t, b)
}
