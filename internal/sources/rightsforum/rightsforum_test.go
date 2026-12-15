package rightsforum

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	body, err := os.ReadFile("testdata/agenda.html")
	if err != nil {
		t.Fatal(err)
	}
	items, err := Parse("rightsforum", DefaultURL, body)
	if err != nil {
		t.Fatal(err)
	}
	// The "today" box repeats the first item and must not be counted
	if len(items) != 3 {
		t.Fatalf("got %d items, want 3", len(items))
	}
	first := items[0]
	if first.Title != "Stilteprotest voor Palestina, tegen genocide en bezetting, Utrecht" {
		t.Errorf("title = %q", first.Title)
	}
	ag := first.Agenda
	if ag == nil {
		t.Fatal("no agenda data")
	}
	if got := ag.Start.Format("2006-01-02 15:04 MST"); got != "2026-10-30 08:30 CET" {
		t.Errorf("start = %s", got)
	}
	if got := ag.End.Format("15:04"); got != "09:30" {
		t.Errorf("end = %s", got)
	}
	if ag.Place != "Utrecht" || !strings.HasPrefix(ag.Location, "Neude, Utrecht") {
		t.Errorf("place %q, location %q", ag.Place, ag.Location)
	}
	if !strings.Contains(first.Summary, "Silent Street Protest") {
		t.Errorf("summary misses the organiser: %q", first.Summary)
	}
	if !strings.HasPrefix(first.URL, DefaultURL+"?van=2026-10-30#") {
		t.Errorf("url = %s", first.URL)
	}
	if items[1].Agenda.Place != "Nijmegen" {
		t.Errorf("second place = %q", items[1].Agenda.Place)
	}
	if items[0].URL == items[1].URL {
		t.Error("items share a URL")
	}
}

func TestParseDate(t *testing.T) {
	d, ok := ParseDate("zaterdag 7 november 2026")
	if !ok || d.Format("2006-01-02") != "2026-11-07" {
		t.Errorf("got %v %v", d, ok)
	}
	if _, ok := ParseDate("binnenkort"); ok {
		t.Error("parsed a non-date")
	}
}

func TestParseTimes(t *testing.T) {
	s, e, ok := ParseTimes("14.00 - 16:30 uur")
	if !ok || s != 14*time.Hour || e != 16*time.Hour+30*time.Minute {
		t.Errorf("got %v %v %v", s, e, ok)
	}
	if _, _, ok := ParseTimes("hele dag"); ok {
		t.Error("parsed a time from text without one")
	}
}
