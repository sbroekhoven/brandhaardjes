package assess

import (
	"testing"
	"time"

	"github.com/sbroekhoven/brandhaardjes/internal/config"
	"github.com/sbroekhoven/brandhaardjes/internal/model"
)

func rater() *Rater {
	cfg := &config.Config{
		Sources: []config.Source{
			{Name: "alerts", Type: "rss", Reliability: "C", Evidence: "news"},
			{Name: "brave", Type: "brave", Reliability: "F", Evidence: "search"},
			{Name: "agenda", Type: "watkanikdoen", Reliability: "C", Evidence: "agenda"},
			{Name: "gemeenteblad", Type: "bekendmakingen", Reliability: "A", Evidence: "official"},
		},
		Domains: map[string]config.Rating{"nos.nl": {Reliability: "B", Evidence: "news"}, "politie.nl": {Reliability: "A", Evidence: "official"}},
	}
	return NewRater(cfg)
}

func TestRate(t *testing.T) {
	r := rater()
	for _, tc := range []struct {
		ref  model.SourceRef
		want string
	}{
		{model.SourceRef{Name: "brave", URL: "https://nos.nl/artikel/1"}, "B"},
		{model.SourceRef{Name: "brave", URL: "https://app.nos.nl/artikel/1"}, "B"},
		{model.SourceRef{Name: "brave", URL: "https://www.example.com/x"}, "F"},
		{model.SourceRef{Name: "alerts", URL: "https://www.politie.nl/nieuws/x"}, "A"},
		{model.SourceRef{Name: "agenda", URL: "https://watkanikdoen.nl/acties/x"}, "C"},
		{model.SourceRef{Name: "gone", URL: "https://example.org/"}, "F"},
	} {
		if got := r.Rate(tc.ref).Reliability; got != tc.want {
			t.Errorf("Rate(%v) = %s, want %s", tc.ref, got, tc.want)
		}
	}
}

func TestIndependent(t *testing.T) {
	refs := []model.SourceRef{
		{URL: "https://nos.nl/a"}, {URL: "https://app.nos.nl/b"}, {URL: "https://www.omroepwest.nl/c"}, {URL: "https://www.bbc.co.uk/d"}, {URL: "https://bbc.co.uk/e"},
	}
	if got := Independent(refs); got != 3 {
		t.Errorf("Independent = %d, want 3", got)
	}
}

func TestCredibility(t *testing.T) {
	A := config.Rating{Reliability: "A", Evidence: "official"}
	B := config.Rating{Reliability: "B", Evidence: "news"}
	C := config.Rating{Reliability: "C", Evidence: "agenda"}
	Cn := config.Rating{Reliability: "C", Evidence: "news"}
	D := config.Rating{Reliability: "D", Evidence: "news"}
	F := config.Rating{Reliability: "F", Evidence: "search"}
	for _, tc := range []struct {
		name        string
		ratings     []config.Rating
		independent int
		confidence  float64
		disputed    bool
		want        int
	}{
		{"none", nil, 0, 0, false, Unknown},
		{"official and news", []config.Rating{A, Cn}, 2, 0.9, false, Confirmed},
		{"three with a B", []config.Rating{B, Cn, Cn}, 3, 0.9, false, Confirmed},
		{"three without A or B", []config.Rating{Cn, Cn, C}, 3, 0.9, false, Probable},
		{"two independent", []config.Rating{Cn, C}, 2, 0.9, false, Probable},
		{"one B news", []config.Rating{B}, 1, 0.9, false, Probable},
		{"one agenda", []config.Rating{C}, 1, 0.7, false, Possible},
		{"one D", []config.Rating{D}, 1, 0.9, false, Doubtful},
		{"unsure classifier", []config.Rating{B}, 1, 0.3, false, Doubtful},
		{"only search", []config.Rating{F}, 1, 0.9, false, Unknown},
		{"disputed", []config.Rating{A, B}, 2, 0.9, true, Improbable},
	} {
		if got := Credibility(tc.ratings, tc.independent, tc.confidence, tc.disputed); got != tc.want {
			t.Errorf("%s: Credibility = %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestDisruption(t *testing.T) {
	for _, tc := range []struct {
		typ     string
		signals []string
		want    string
	}{
		{model.TypeDemonstratie, nil, Low},
		{model.TypeHerdenking, []string{model.SignalTegendemonstratie, model.SignalVerkeershinder}, Low},
		{model.TypeDemonstratie, []string{model.SignalArrestaties}, Medium},
		{model.TypeOptocht, nil, Medium},
		{model.TypeBlokkade, []string{model.SignalWegblokkade}, Medium},
		{model.TypeDemonstratie, []string{model.SignalNoodverordening}, High},
		{model.TypeRellen, nil, High},
	} {
		if got := Disruption(tc.typ, tc.signals); got != tc.want {
			t.Errorf("Disruption(%s, %v) = %s, want %s", tc.typ, tc.signals, got, tc.want)
		}
	}
}

func TestAssess(t *testing.T) {
	start := time.Date(2026, 11, 8, 13, 0, 0, 0, time.UTC)
	e := &model.Event{Type: model.TypeDemonstratie, Start: start, Confidence: 0.9, Signals: []string{model.SignalArrestaties}, Sources: []model.SourceRef{
		{Name: "agenda", URL: "https://watkanikdoen.nl/acties/x", Published: start.AddDate(0, 0, -10)},
		{Name: "brave", URL: "https://nos.nl/artikel/1", Published: start.Add(5 * time.Hour)},
	}}
	a := rater().Assess(e)
	if a.Code() != "B2" || a.Independent != 2 || a.Disruption != Medium || a.Basis != Reported {
		t.Errorf("Assess = %+v (%s)", a, a.Code())
	}
	e.Sources = e.Sources[:1]
	if a := rater().Assess(e); a.Code() != "C3" || a.Basis != Expected {
		t.Errorf("agenda only: %+v (%s)", a, a.Code())
	}
}
