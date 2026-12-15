// Package correlate links distinct events that belong together: the same action repeated at the same
// place (a series), the same action around the same day in several places (a campaign), a counter-protest
// and riots that follow a demonstration. The rules only look at type, time, place, title and what the
// sources state; a link means "similar", not "organised by the same people".
package correlate

import (
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/sbroekhoven/brandhaardjes/internal/events"
	"github.com/sbroekhoven/brandhaardjes/internal/model"
	"github.com/sbroekhoven/brandhaardjes/internal/sources"
)

// Thresholds for the title similarity (Jaccard index of the title words without place names)
const (
	SeriesSimilarity   = 0.6
	CampaignSimilarity = 0.8
)

// Links works out all links between the visible events. Members of a series link to its first event
// (the lowest ID), the root; the other kinds link both ways.
func Links(evs []*model.Event) map[int64][]model.Link {
	var visible []*model.Event
	for _, e := range evs {
		if !e.Hidden {
			visible = append(visible, e)
		}
	}
	sort.Slice(visible, func(i, j int) bool { return visible[i].ID < visible[j].ID })

	links := map[int64][]model.Link{}
	add := func(a, b *model.Event, kind string) {
		links[a.ID] = append(links[a.ID], model.Link{EventID: b.ID, Kind: kind})
	}
	both := func(a, b *model.Event, kind string) {
		add(a, b, kind)
		add(b, a, kind)
	}

	// Series: union-find over pairs in the same municipality on different days
	root := map[int64]int64{}
	var find func(int64) int64
	find = func(id int64) int64 {
		if r, ok := root[id]; ok && r != id {
			root[id] = find(r)
			return root[id]
		}
		return id
	}
	byArea := map[string][]*model.Event{}
	for _, e := range visible {
		if a := area(e); a != "" {
			byArea[a] = append(byArea[a], e)
		}
	}
	for _, group := range byArea {
		for i, a := range group {
			for _, b := range group[i+1:] {
				switch {
				case sameSeries(a, b):
					ra, rb := find(a.ID), find(b.ID)
					if ra != rb {
						root[max(ra, rb)] = min(ra, rb)
					}
				case sameDay(a, b) && (has(a, model.SignalTegendemonstratie) || has(b, model.SignalTegendemonstratie)) && a.Type != model.TypeRellen && b.Type != model.TypeRellen:
					both(a, b, model.LinkCounter)
				case escalates(a, b):
					both(a, b, model.LinkEscalate)
				case escalates(b, a):
					both(b, a, model.LinkEscalate)
				}
			}
		}
	}
	for _, e := range visible {
		if r := find(e.ID); r != e.ID {
			add(e, &model.Event{ID: r}, model.LinkSeries)
		}
	}

	// Campaigns: around the same day in other municipalities
	for i, a := range visible {
		for _, b := range visible[i+1:] {
			if area(a) == "" || area(a) == area(b) || absDays(a, b) > 1 {
				continue
			}
			if (a.Campaign != "" && strings.EqualFold(a.Campaign, b.Campaign)) ||
				(a.Type == b.Type && shared(a, b) >= 2 && events.Similarity(a.TitleNL, b.TitleNL, a.Place, b.Place) >= CampaignSimilarity) {
				both(a, b, model.LinkCampaign)
			}
		}
	}
	for id := range links {
		sort.Slice(links[id], func(i, j int) bool {
			if links[id][i].Kind != links[id][j].Kind {
				return links[id][i].Kind < links[id][j].Kind
			}
			return links[id][i].EventID < links[id][j].EventID
		})
	}
	return links
}

func area(e *model.Event) string {
	if e.Gemeente != "" {
		return e.Gemeente
	}
	return strings.ToLower(e.Place)
}

func day(e *model.Event) time.Time {
	d := e.Start.In(sources.Amsterdam)
	return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, sources.Amsterdam)
}

func sameDay(a, b *model.Event) bool { return day(a).Equal(day(b)) }

func absDays(a, b *model.Event) int {
	d := int(day(a).Sub(day(b)).Hours()/24 + 0.5)
	if d < 0 {
		d = -d
	}
	return d
}

func has(e *model.Event, signal string) bool {
	for _, s := range e.Signals {
		if s == signal {
			return true
		}
	}
	return false
}

// sameSeries: the same kind of action with (almost) the same title at the same spot on another day
func sameSeries(a, b *model.Event) bool {
	if sameDay(a, b) || a.Type != b.Type {
		return false
	}
	if a.Location != "" && b.Location != "" && !strings.EqualFold(a.Location, b.Location) {
		return false
	}
	return events.Similarity(a.TitleNL, b.TitleNL, a.Place, b.Place) >= SeriesSimilarity
}

// escalates: riots in the same municipality within a day after a demonstration or march started
func escalates(demo, riot *model.Event) bool {
	if riot.Type != model.TypeRellen || (demo.Type != model.TypeDemonstratie && demo.Type != model.TypeOptocht) {
		return false
	}
	d := riot.Start.Sub(demo.Start)
	return d >= 0 && d <= 24*time.Hour
}

// shared counts the title words two events have in common, leaving out place names and words that
// say nothing about the action: "Sit-in Station Zaandam" and "Sit-in Station Assen" share none
func shared(a, b *model.Event) int {
	skip := map[string]bool{"demonstratie": true, "protest": true, "betoging": true, "actie": true, "manifestatie": true,
		"wake": true, "station": true, "stilte": true, "tegen": true, "voor": true}
	for _, w := range titleWords(a.Place + " " + b.Place + " " + a.Gemeente + " " + b.Gemeente) {
		skip[w] = true
	}
	inA := map[string]bool{}
	for _, w := range titleWords(a.TitleNL) {
		if !skip[w] {
			inA[w] = true
		}
	}
	n := 0
	for w := range set(titleWords(b.TitleNL)) {
		if inA[w] {
			n++
		}
	}
	return n
}

func titleWords(s string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if len(w) > 3 {
			out = append(out, w)
		}
	}
	return out
}

func set(words []string) map[string]bool {
	m := map[string]bool{}
	for _, w := range words {
		m[w] = true
	}
	return m
}
