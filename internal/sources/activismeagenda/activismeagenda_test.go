package activismeagenda

import (
	"os"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	body, err := os.ReadFile("testdata/events.json")
	if err != nil {
		t.Fatal(err)
	}
	items, pages, err := Parse(body, "activismeagenda")
	if err != nil {
		t.Fatal(err)
	}
	if pages != 1 {
		t.Errorf("pages = %d", pages)
	}
	// 8 in the fixture, one of them in Belgium
	if len(items) != 7 {
		t.Fatalf("got %d items, want 7", len(items))
	}
	byURL := map[string]int{}
	for i, it := range items {
		byURL[it.URL] = i
		if it.Agenda == nil || it.Agenda.Start.IsZero() {
			t.Errorf("%s: no start", it.URL)
		}
	}
	it := items[byURL["https://activismeagenda.nl/event/protest-in-stilte-apeldoorn-2026-11-02/"]]
	if it.Title != "Protest in stilte | Apeldoorn" || it.Agenda.Place != "Apeldoorn" || it.Agenda.Location != "Marktplein" {
		t.Errorf("apeldoorn: %q %+v", it.Title, it.Agenda)
	}
	if it.Agenda.Start.Format("2006-01-02 15:04") != "2026-11-02 17:00" {
		t.Errorf("start = %s", it.Agenda.Start)
	}
	if it.Agenda.Organizer == "" {
		t.Error("no organizer link")
	}
	if strings.Contains(it.Summary, "Marktplein") {
		t.Errorf("summary repeats the location: %q", it.Summary)
	}
}

func TestParseWhere(t *testing.T) {
	for _, tc := range []struct {
		desc string
		want Where
	}{
		{`<p><strong>Marktplein, Apeldoorn NL</strong> Apeldoorn</p>`, Where{Place: "Apeldoorn", Location: "Marktplein"}},
		{`<p><strong>Rijnstraat 8, Den Haag NL</strong> Den Haag</p>`, Where{Place: "Den Haag", Location: "Rijnstraat 8"}},
		{`<p><strong>Johan de Witlaan 5 Den Haag NL</strong> Johan de Witlaan 5 Den Haag</p>`, Where{Place: "Johan de Witlaan 5 Den Haag"}},
		{`<p><strong>Tilburg NL</strong> Tilburg</p>`, Where{Place: "Tilburg"}},
		{`<p><strong>in- Station Hilversum NL</strong> in- Station Hilversum</p>`, Where{Place: "Station Hilversum"}},
		{`<p><strong>Overal</strong> Overal</p>`, Where{}},
		{`<p><strong>info: www.nijmegen4palestine.nl</strong> info</p>`, Where{}},
		{`<p><strong>Gemeentehuis Essen BE</strong> Gemeentehuis Essen</p>`, Where{Abroad: true}},
		{`<p><strong>in- Station Regensburg DE*</strong> x</p>`, Where{Abroad: true}},
		{`<p>no location</p>`, Where{}},
	} {
		if got := ParseWhere(tc.desc); got != tc.want {
			t.Errorf("ParseWhere(%q) = %+v, want %+v", tc.desc, got, tc.want)
		}
	}
}

func TestCleanTitle(t *testing.T) {
	for in, want := range map[string]string{
		"Sit | in- Station Hilversum":        "Sit-in Station Hilversum",
		"Sit – in- rijksambtenaren Den Haag": "Sit-in rijksambtenaren Den Haag",
		"Protest in stilte | Apeldoorn":      "Protest in stilte | Apeldoorn",
	} {
		if got := CleanTitle(in); got != want {
			t.Errorf("CleanTitle(%q) = %q", in, got)
		}
	}
}
