package correlate

import (
	"testing"
	"time"

	"github.com/sbroekhoven/brandhaardjes/internal/model"
	"github.com/sbroekhoven/brandhaardjes/internal/sources"
)

func at(day, hour int) time.Time { return time.Date(2026, 11, day, hour, 0, 0, 0, sources.Amsterdam) }

func kinds(links []model.Link) map[string][]int64 {
	m := map[string][]int64{}
	for _, l := range links {
		m[l.Kind] = append(m[l.Kind], l.EventID)
	}
	return m
}

func TestLinks(t *testing.T) {
	evs := []*model.Event{
		// a weekly vigil in Apeldoorn
		{ID: 1, TitleNL: "Protest in stilte | Apeldoorn", Type: model.TypeHerdenking, Place: "Apeldoorn", Gemeente: "Apeldoorn", Location: "Marktplein", Start: at(2, 17)},
		{ID: 2, TitleNL: "Protest in stilte | Apeldoorn", Type: model.TypeHerdenking, Place: "Apeldoorn", Gemeente: "Apeldoorn", Location: "Marktplein", Start: at(9, 17)},
		{ID: 3, TitleNL: "Protest in stilte Apeldoorn", Type: model.TypeHerdenking, Place: "Apeldoorn", Gemeente: "Apeldoorn", Location: "marktplein", Start: at(16, 17)},
		// another vigil elsewhere in town is not the same series
		{ID: 4, TitleNL: "Protest in stilte | Apeldoorn", Type: model.TypeHerdenking, Place: "Apeldoorn", Gemeente: "Apeldoorn", Location: "Station", Start: at(23, 17)},
		// a demonstration, a counter-protest and riots afterwards in Den Haag
		{ID: 5, TitleNL: "Demonstratie tegen azc in Den Haag", Type: model.TypeDemonstratie, Place: "Den Haag", Gemeente: "'s-Gravenhage", Start: at(7, 13)},
		{ID: 6, TitleNL: "Tegendemonstratie Malieveld", Type: model.TypeDemonstratie, Place: "Den Haag", Gemeente: "'s-Gravenhage", Start: at(7, 12), Signals: []string{model.SignalTegendemonstratie}},
		{ID: 7, TitleNL: "Rellen in Den Haag na demonstratie", Type: model.TypeRellen, Place: "Den Haag", Gemeente: "'s-Gravenhage", Start: at(7, 21)},
		// a national action day: same campaign name in two cities
		{ID: 8, TitleNL: "Boeren blokkeren snelweg bij Zwolle", Type: model.TypeBlokkade, Place: "Zwolle", Gemeente: "Zwolle", Start: at(12, 8), Campaign: "Boerenactiedag"},
		{ID: 9, TitleNL: "Trekkers op de A28 bij Groningen", Type: model.TypeBlokkade, Place: "Groningen", Gemeente: "Groningen", Start: at(12, 9), Campaign: "boerenactiedag"},
		// generic titles in two cities on the same day are not a campaign
		{ID: 10, TitleNL: "Demonstratie in Utrecht", Type: model.TypeDemonstratie, Place: "Utrecht", Gemeente: "Utrecht", Start: at(14, 13)},
		{ID: 11, TitleNL: "Demonstratie in Arnhem", Type: model.TypeDemonstratie, Place: "Arnhem", Gemeente: "Arnhem", Start: at(14, 13)},
		// the same spot name in other towns is not a campaign
		{ID: 13, TitleNL: "Station Zaandam*", Type: model.TypeBezetting, Place: "Zaandam", Gemeente: "Zaanstad", Start: at(13, 17)},
		{ID: 14, TitleNL: "Station Assen*", Type: model.TypeBezetting, Place: "Assen", Gemeente: "Assen", Start: at(13, 17)},
		// hidden events are left out
		{ID: 12, TitleNL: "Protest in stilte | Apeldoorn", Type: model.TypeHerdenking, Place: "Apeldoorn", Gemeente: "Apeldoorn", Location: "Marktplein", Start: at(30, 17), Hidden: true},
	}
	links := Links(evs)

	for _, id := range []int64{2, 3} {
		if got := kinds(links[id])[model.LinkSeries]; len(got) != 1 || got[0] != 1 {
			t.Errorf("event %d series links %v, want root 1", id, got)
		}
	}
	if len(links[1]) != 0 || len(links[4]) != 0 || len(links[12]) != 0 {
		t.Errorf("root, other spot or hidden event has links: %v %v %v", links[1], links[4], links[12])
	}
	if got := kinds(links[5]); len(got[model.LinkCounter]) != 1 || got[model.LinkCounter][0] != 6 || len(got[model.LinkEscalate]) != 1 || got[model.LinkEscalate][0] != 7 {
		t.Errorf("event 5 links %v", got)
	}
	if got := kinds(links[7])[model.LinkEscalate]; len(got) != 2 {
		t.Errorf("riots should follow both demonstrations, got %v", got)
	}
	if got := kinds(links[8])[model.LinkCampaign]; len(got) != 1 || got[0] != 9 {
		t.Errorf("campaign links %v", got)
	}
	if len(links[10]) != 0 || len(links[11]) != 0 || len(links[13]) != 0 {
		t.Errorf("generic titles linked: %v %v", links[10], links[11])
	}
}
