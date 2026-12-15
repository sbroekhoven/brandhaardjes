package events

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/sbroekhoven/brandhaardjes/internal/classify"
	"github.com/sbroekhoven/brandhaardjes/internal/model"
	"github.com/sbroekhoven/brandhaardjes/internal/sources"
	"github.com/sbroekhoven/brandhaardjes/internal/store"
)

type fakeGeo struct{}

func (fakeGeo) Lookup(_ context.Context, place, _ string) (*store.GeoResult, error) {
	switch place {
	case "Den Haag":
		return &store.GeoResult{Found: true, Lat: 52.08, Lon: 4.31, Place: "'s-Gravenhage", Gemeente: "'s-Gravenhage", Provincie: "Zuid-Holland", Precision: model.PrecisionPlaats}, nil
	case "Rotterdam":
		return &store.GeoResult{Found: true, Lat: 51.92, Lon: 4.48, Place: "Rotterdam", Gemeente: "Rotterdam", Provincie: "Zuid-Holland"}, nil
	}
	return &store.GeoResult{}, nil
}

func (fakeGeo) Reverse(_ context.Context, lat, lon float64) (*store.GeoResult, error) {
	return &store.GeoResult{Found: true, Lat: lat, Lon: lon, Place: "Amsterdam", Gemeente: "Amsterdam", Provincie: "Noord-Holland", Precision: model.PrecisionExact}, nil
}

func newBuilder(t *testing.T) *Builder {
	st, err := store.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return &Builder{Store: st, Geo: fakeGeo{}, Now: func() time.Time { return time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC) }}
}

func addItem(t *testing.T, b *Builder, url string) *model.RawItem {
	it := &model.RawItem{Source: "test", URL: url, Title: url, State: model.StatePending}
	if _, err := b.Store.AddItem(it, b.Now()); err != nil {
		t.Fatal(err)
	}
	return it
}

func TestApplyMerges(t *testing.T) {
	b := newBuilder(t)
	ctx := context.Background()
	announced := classify.Result{IsEvent: true, Type: "demonstratie", TitleNL: "Boerenprotest op het Malieveld in Den Haag",
		TitleEN: "Farmers' protest in The Hague", Place: "Den Haag", Location: "Malieveld", Start: "2026-11-07", Confidence: 0.7}
	id1, err := b.Apply(ctx, addItem(t, b, "a"), announced)
	if err != nil {
		t.Fatal(err)
	}
	report := classify.Result{IsEvent: true, Type: "rellen", TitleNL: "Rellen bij boerenprotest Malieveld", TitleEN: "Riots at farmers' protest",
		SummaryNL: "De ME greep in.", Place: "Den Haag", Start: "2026-11-07T15:30", Confidence: 0.9}
	id2, err := b.Apply(ctx, addItem(t, b, "b"), report)
	if err != nil {
		t.Fatal(err)
	}
	if id1 != id2 {
		t.Fatalf("reports about the same protest were not merged: %d, %d", id1, id2)
	}
	ev, err := b.Store.EventBySlug("2026-11-07-boerenprotest-op-het-malieveld-in-den-haag")
	if err != nil {
		t.Fatal(err)
	}
	if ev.ID != id1 {
		t.Fatalf("slug belongs to event %d, not %d", ev.ID, id1)
	}
	if ev.Type != model.TypeRellen || ev.AllDay || ev.Start.In(sources.Amsterdam).Hour() != 15 || ev.SummaryNL != "De ME greep in." {
		t.Errorf("merged event %+v", ev)
	}
	if ev.Place != "Den Haag" || ev.Provincie != "Zuid-Holland" {
		t.Errorf("place %q provincie %q", ev.Place, ev.Provincie)
	}

	// Another town on the same day is another event
	other := classify.Result{IsEvent: true, Type: "demonstratie", TitleNL: "Boerenprotest in Rotterdam", Place: "Rotterdam", Start: "2026-11-07"}
	id3, err := b.Apply(ctx, addItem(t, b, "c"), other)
	if err != nil || id3 == id1 {
		t.Errorf("separate event merged: %v %d", err, id3)
	}
}

func TestApplyAgendaCoordinates(t *testing.T) {
	b := newBuilder(t)
	it := addItem(t, b, "wkid")
	it.Title = "Klimaatmars"
	it.Agenda = &model.Agenda{Start: time.Date(2026, 11, 7, 13, 0, 0, 0, sources.Amsterdam), Place: "Nog onbekend", Lat: 52.37, Lon: 4.89}
	id, err := b.Apply(context.Background(), it, FromAgenda(it))
	if err != nil {
		t.Fatal(err)
	}
	evs, _ := b.Store.AllEvents()
	if len(evs) != 1 || evs[0].ID != id || evs[0].Lat != 52.37 || evs[0].Place != "Amsterdam" {
		t.Errorf("events %+v", evs[0])
	}
}

func TestSlug(t *testing.T) {
	ev := &model.Event{TitleNL: "Demonstratie tegen ‘woningnood’ in Utrecht!", Place: "Utrecht", Start: time.Date(2026, 11, 7, 12, 0, 0, 0, sources.Amsterdam)}
	if got := Slug(ev); got != "2026-11-07-demonstratie-tegen-woningnood-in-utrecht" {
		t.Errorf("Slug = %q", got)
	}
	ev = &model.Event{TitleNL: "Wake bij het ziekenhuis", Place: "'s-Hertogenbosch", Start: ev.Start}
	if got := Slug(ev); got != "2026-11-07-s-hertogenbosch-wake-bij-het-ziekenhuis" {
		t.Errorf("Slug = %q", got)
	}
}

func TestParseWhen(t *testing.T) {
	if tm, allDay, ok := ParseWhen("2026-11-07"); !ok || !allDay || tm.Day() != 7 {
		t.Errorf("date only: %v %v %v", tm, allDay, ok)
	}
	if tm, allDay, ok := ParseWhen("2026-11-07T13:05"); !ok || allDay || tm.Format("15:04 -0700") != "13:05 +0100" {
		t.Errorf("date and time: %v %v %v", tm, allDay, ok)
	}
	if _, _, ok := ParseWhen("volgende week"); ok {
		t.Error("parsed text")
	}
}

func TestMergeSignalsAndCancellation(t *testing.T) {
	b := newBuilder(t)
	ctx := context.Background()
	base := classify.Result{IsEvent: true, Type: "demonstratie", TitleNL: "Klimaatprotest in Den Haag", Place: "Den Haag", Start: "2026-11-07", Confidence: 0.8}
	first := base
	first.Signals = []string{"wegblokkade", "made-up"}
	id, err := b.Apply(ctx, addItem(t, b, "a"), first)
	if err != nil {
		t.Fatal(err)
	}
	second := base
	second.Signals = []string{"arrestaties", "wegblokkade"}
	if _, err := b.Apply(ctx, addItem(t, b, "b"), second); err != nil {
		t.Fatal(err)
	}
	cancelled := base
	cancelled.Cancelled = true
	if _, err := b.Apply(ctx, addItem(t, b, "c"), cancelled); err != nil {
		t.Fatal(err)
	}
	evs, _ := b.Store.AllEvents()
	if len(evs) != 1 || evs[0].ID != id {
		t.Fatalf("got %d events", len(evs))
	}
	ev := evs[0]
	if !slices.Equal(ev.Signals, []string{"arrestaties", "wegblokkade"}) {
		t.Errorf("signals %v", ev.Signals)
	}
	if !ev.Cancelled || !ev.Disputed {
		t.Errorf("cancelled %v disputed %v: a cancellation after reports of arrests is a contradiction", ev.Cancelled, ev.Disputed)
	}
	if ev.Precision != model.PrecisionPlaats {
		t.Errorf("precision %q", ev.Precision)
	}
}

func TestFromAgendaTypes(t *testing.T) {
	for title, want := range map[string]string{
		"Sit | in- Station Hilversum":             model.TypeBezetting,
		"Wake van Vrouwen in het Zwart | Utrecht": model.TypeHerdenking,
		"Stille tocht voor vrede":                 model.TypeOptocht,
		"Klimaatmars Amsterdam":                   model.TypeOptocht,
		"Grote mars voor Gaza":                    model.TypeOptocht,
		"A12-blokkade":                            model.TypeBlokkade,
		"Lezing over activisme":                   model.TypeOverig,
	} {
		it := &model.RawItem{Title: title, Agenda: &model.Agenda{Start: time.Date(2026, 11, 7, 13, 0, 0, 0, sources.Amsterdam)}}
		if got := FromAgenda(it).Type; got != want {
			t.Errorf("FromAgenda(%q) = %s, want %s", title, got, want)
		}
	}
}
