// Package export writes the events as Hugo content and as JSON for the map
package export

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/sbroekhoven/brandhaardjes/internal/assess"
	"github.com/sbroekhoven/brandhaardjes/internal/model"
	"github.com/sbroekhoven/brandhaardjes/internal/sources"
)

// Paths inside the events directory; the GitHub workflow copies them over the Hugo site
const (
	ContentDir = "content/events"
	DataFile   = "static/data/events.json"
)

// Schema is the JSON Schema events.json follows; SchemaVersion changes when a field changes meaning or goes away
const (
	Schema        = "https://brandhaardjes.nl/data/schema/v1.json"
	SchemaVersion = 1
)

// MaxRelated is the number of related events of one kind listed with an event
const MaxRelated = 10

// MinSeries is the number of events a series needs to get its own page
const MinSeries = 3

// SamePlaceWindow is how far back the event page looks for earlier events at the same spot
const SamePlaceWindow = 90 * 24 * time.Hour

// Result counts what changed
type Result struct {
	Events  int `json:"events"`
	Written int `json:"written"`
	Removed int `json:"removed"`
}

// Changed reports whether any file was written or removed
func (r Result) Changed() bool { return r.Written+r.Removed > 0 }

type frontMatter struct {
	Title          string    `yaml:"title"`
	Description    string    `yaml:"description,omitempty"`
	Date           string    `yaml:"date"`
	PublishDate    string    `yaml:"publishDate"` // when it was first reported: the date feeds sort on
	Lastmod        string    `yaml:"lastmod"`
	TranslationKey string    `yaml:"translationKey"`
	Aliases        []string  `yaml:"aliases"` // the short link to cite: /id/BH-2026-000123/
	Soorten        []string  `yaml:"soorten"`
	Provincies     []string  `yaml:"provincies,omitempty"`
	Plaatsen       []string  `yaml:"plaatsen,omitempty"`
	Reeksen        []string  `yaml:"reeksen,omitempty"`
	Params         pageParam `yaml:"params"`
}

type pageParam struct {
	Type      string      `yaml:"eventType"`
	Start     string      `yaml:"start"`
	End       string      `yaml:"end,omitempty"`
	AllDay    bool        `yaml:"allDay,omitempty"`
	Place     string      `yaml:"place,omitempty"`
	Location  string      `yaml:"location,omitempty"`
	Gemeente  string      `yaml:"gemeente,omitempty"`
	Provincie string      `yaml:"provincie,omitempty"`
	Lat       float64     `yaml:"lat,omitempty"`
	Lon       float64     `yaml:"lon,omitempty"`
	Visitor   string      `yaml:"visitor,omitempty"`
	Sources   []sourceRef `yaml:"sources,omitempty"`

	PublicID    string    `yaml:"publicId"`
	Reliability string    `yaml:"reliability"`
	Credibility int       `yaml:"credibility"`
	Code        string    `yaml:"code"`
	Independent int       `yaml:"independentSources"`
	Disruption  string    `yaml:"disruption"`
	Basis       string    `yaml:"disruptionBasis"`
	Signals     []string  `yaml:"signals,omitempty"`
	Precision   string    `yaml:"precision,omitempty"`
	Cancelled   bool      `yaml:"cancelled,omitempty"`
	Disputed    bool      `yaml:"disputed,omitempty"`
	Campaign    string    `yaml:"campaign,omitempty"`
	Series      *series   `yaml:"series,omitempty"`
	Related     []related `yaml:"related,omitempty"`
}

type sourceRef struct {
	Name        string `yaml:"name" json:"name"`
	URL         string `yaml:"url" json:"url"`
	Title       string `yaml:"title" json:"title"`
	Published   string `yaml:"published,omitempty" json:"published,omitempty"`
	Fetched     string `yaml:"fetched,omitempty" json:"fetched,omitempty"`
	Archive     string `yaml:"archive,omitempty" json:"archive,omitempty"`
	Reliability string `yaml:"reliability" json:"reliability"`
	Evidence    string `yaml:"evidence" json:"evidence"`
}

type series struct {
	ID    string `yaml:"id" json:"id"`
	Count int    `yaml:"count" json:"count"` // events in the series, this one included
	Page  bool   `yaml:"page" json:"-"`      // whether the series has its own page
}

type related struct {
	ID   string `yaml:"id" json:"id"`
	Slug string `yaml:"slug" json:"slug"`
	Kind string `yaml:"kind" json:"kind"` // a model.Link kind, or "plek" for an earlier event at the same spot
}

// Data is events.json
type Data struct {
	Schema  string     `json:"schema"`
	Version int        `json:"version"`
	Events  []MapEvent `json:"events"`
}

// MapEvent is one entry of events.json
type MapEvent struct {
	ID        string            `json:"id"`
	Slug      string            `json:"slug"`
	Title     map[string]string `json:"title"`
	Summary   map[string]string `json:"summary"`
	Type      string            `json:"type"`
	Start     string            `json:"start"`
	StartUTC  string            `json:"startUtc"`
	End       string            `json:"end,omitempty"`
	AllDay    bool              `json:"allDay,omitempty"`
	Place     string            `json:"place,omitempty"`
	Gemeente  string            `json:"gemeente,omitempty"`
	Provincie string            `json:"provincie,omitempty"`
	Lat       float64           `json:"lat,omitempty"`
	Lon       float64           `json:"lon,omitempty"`
	Precision string            `json:"precision,omitempty"`
	Sources   int               `json:"sources"`
	// Assessment, see /methode/
	Code        string    `json:"code"`
	Reliability string    `json:"reliability"`
	Credibility int       `json:"credibility"`
	Independent int       `json:"independentSources"`
	Disruption  string    `json:"disruption"`
	Basis       string    `json:"disruptionBasis"`
	Signals     []string  `json:"signals,omitempty"`
	Cancelled   bool      `json:"cancelled,omitempty"`
	Disputed    bool      `json:"disputed,omitempty"`
	Campaign    string    `json:"campaign,omitempty"`
	Series      *series   `json:"series,omitempty"`
	Related     []related `json:"related,omitempty"`
}

// PublicID is the identifier analysts can cite, e.g. BH-2026-000123
func PublicID(e *model.Event) string {
	return fmt.Sprintf("BH-%d-%06d", e.Created.In(sources.Amsterdam).Year(), e.ID)
}

// IDPath is the short, permanent path of an event, /id/BH-2026-000123/, which redirects to its page. Hugo
// puts it under the language, so the English one is /en/id/…. It keeps working when the title, and with
// it the slug, would ever change.
func IDPath(e *model.Event) string {
	return "/id/" + PublicID(e) + "/"
}

func seriesID(root *model.Event) string {
	return fmt.Sprintf("BH-S-%d-%04d", root.Created.In(sources.Amsterdam).Year(), root.ID)
}

// extra is what the export works out about each event from the others
type extra struct {
	a       assess.Assessment
	series  *series
	related []related
}

func relations(events []*model.Event, rater *assess.Rater) map[int64]*extra {
	byID := map[int64]*model.Event{}
	for _, e := range events {
		if !e.Hidden {
			byID[e.ID] = e
		}
	}
	out := map[int64]*extra{}
	members := map[int64][]int64{} // series root -> members, the root included
	for _, e := range byID {
		out[e.ID] = &extra{a: rater.Assess(e)}
		for _, l := range e.Links {
			if l.Kind == model.LinkSeries && byID[l.EventID] != nil {
				members[l.EventID] = append(members[l.EventID], e.ID)
			}
		}
	}
	for root, ms := range members {
		s := &series{ID: seriesID(byID[root]), Count: len(ms) + 1}
		s.Page = s.Count >= MinSeries
		out[root].series = s
		for _, id := range ms {
			out[id].series = s
		}
	}
	for _, e := range byID {
		x := out[e.ID]
		perKind := map[string]int{}
		for _, l := range e.Links {
			if o := byID[l.EventID]; o != nil && l.Kind != model.LinkSeries && perKind[l.Kind] < MaxRelated {
				perKind[l.Kind]++
				x.related = append(x.related, related{ID: PublicID(o), Slug: o.Slug, Kind: l.Kind})
			}
		}
		// Earlier events at the same exact spot, apart from the series it belongs to
		if e.Location != "" && model.PrecisionRank(e.Precision) <= model.PrecisionRank(model.PrecisionAdres) {
			var earlier []*model.Event
			for _, o := range byID {
				if o.ID != e.ID && o.Gemeente == e.Gemeente && strings.EqualFold(o.Location, e.Location) && o.Start.Before(e.Start) &&
					e.Start.Sub(o.Start) <= SamePlaceWindow && (x.series == nil || out[o.ID].series != x.series) {
					earlier = append(earlier, o)
				}
			}
			sort.Slice(earlier, func(i, j int) bool { return earlier[i].Start.After(earlier[j].Start) })
			for i, o := range earlier {
				if i == 5 {
					break
				}
				x.related = append(x.related, related{ID: PublicID(o), Slug: o.Slug, Kind: "plek"})
			}
		}
	}
	return out
}

func localTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.In(sources.Amsterdam).Format(time.RFC3339)
}

// Write exports all visible events to dir. Output only depends on the events, so an unchanged
// database gives unchanged files and no git commit.
func Write(dir string, events []*model.Event, rater *assess.Rater) (Result, error) {
	var res Result
	rel := relations(events, rater)
	contentDir := filepath.Join(dir, ContentDir)
	if err := os.MkdirAll(contentDir, 0o755); err != nil {
		return res, err
	}
	keep := map[string]bool{"_index.md": true, "_index.en.md": true}
	mapEvents := []MapEvent{}
	for _, e := range events {
		if e.Hidden {
			continue
		}
		res.Events++
		for _, lang := range []string{"nl", "en"} {
			name := e.Slug + ".md"
			if lang != "nl" {
				name = e.Slug + "." + lang + ".md"
			}
			keep[name] = true
			data, err := page(e, rel[e.ID], rater, lang)
			if err != nil {
				return res, fmt.Errorf("%s: %w", e.Slug, err)
			}
			changed, err := writeIfChanged(filepath.Join(contentDir, name), data)
			if err != nil {
				return res, err
			}
			if changed {
				res.Written++
			}
		}
		x := rel[e.ID]
		mapEvents = append(mapEvents, MapEvent{
			ID: PublicID(e), Slug: e.Slug, Type: e.Type, Start: localTime(e.Start), StartUTC: e.Start.UTC().Format(time.RFC3339),
			End: localTime(e.End), AllDay: e.AllDay,
			Title:   map[string]string{"nl": e.TitleNL, "en": e.TitleEN},
			Summary: map[string]string{"nl": e.SummaryNL, "en": orElse(e.SummaryEN, e.SummaryNL)},
			Place:   e.Place, Gemeente: e.Gemeente, Provincie: e.Provincie, Lat: round(e.Lat), Lon: round(e.Lon), Precision: e.Precision,
			Sources: len(e.Sources), Code: x.a.Code(), Reliability: x.a.Reliability, Credibility: x.a.Credibility, Independent: x.a.Independent,
			Disruption: x.a.Disruption, Basis: x.a.Basis, Signals: e.Signals, Cancelled: e.Cancelled, Disputed: e.Disputed,
			Campaign: e.Campaign, Series: x.series, Related: x.related,
		})
	}
	for _, f := range []string{"_index.md", "_index.en.md"} {
		if changed, err := writeIfChanged(filepath.Join(contentDir, f), sectionIndex(f)); err != nil {
			return res, err
		} else if changed {
			res.Written++
		}
	}

	entries, err := os.ReadDir(contentDir)
	if err != nil {
		return res, err
	}
	for _, de := range entries {
		if !de.IsDir() && strings.HasSuffix(de.Name(), ".md") && !keep[de.Name()] {
			if err := os.Remove(filepath.Join(contentDir, de.Name())); err != nil {
				return res, err
			}
			res.Removed++
		}
	}

	sort.SliceStable(mapEvents, func(i, j int) bool { return mapEvents[i].StartUTC < mapEvents[j].StartUTC })
	data, err := json.Marshal(Data{Schema: Schema, Version: SchemaVersion, Events: mapEvents})
	if err != nil {
		return res, err
	}
	dataPath := filepath.Join(dir, DataFile)
	if err := os.MkdirAll(filepath.Dir(dataPath), 0o755); err != nil {
		return res, err
	}
	if changed, err := writeIfChanged(dataPath, append(data, '\n')); err != nil {
		return res, err
	} else if changed {
		res.Written++
	}
	return res, nil
}

func round(f float64) float64 {
	return float64(int64(f*1e5+sign(f)*0.5)) / 1e5
}

func sign(f float64) float64 {
	if f < 0 {
		return -1
	}
	return 1
}

func orElse(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func sectionIndex(name string) []byte {
	if name == "_index.en.md" {
		return []byte("---\ntitle: Events\ndescription: All protests, riots, blockades and notable visits in the Netherlands, newest first.\n---\n")
	}
	return []byte("---\ntitle: Gebeurtenissen\ndescription: Alle demonstraties, rellen, blokkades en opvallende bezoeken in Nederland, nieuwste eerst.\n---\n")
}

func page(e *model.Event, x *extra, rater *assess.Rater, lang string) ([]byte, error) {
	title, summary := e.TitleNL, e.SummaryNL
	if lang == "en" {
		title, summary = e.TitleEN, orElse(e.SummaryEN, e.SummaryNL)
	}
	fm := frontMatter{
		Title: title, Description: summary, Date: localTime(e.Start), PublishDate: localTime(e.Created), Lastmod: localTime(e.Updated), TranslationKey: e.Slug,
		Soorten: []string{e.Type},
		Params: pageParam{Type: e.Type, Start: localTime(e.Start), End: localTime(e.End), AllDay: e.AllDay, Place: e.Place,
			Location: e.Location, Gemeente: e.Gemeente, Provincie: e.Provincie, Lat: round(e.Lat), Lon: round(e.Lon), Visitor: e.Visitor,
			PublicID: PublicID(e), Reliability: x.a.Reliability, Credibility: x.a.Credibility, Code: x.a.Code(), Independent: x.a.Independent,
			Disruption: x.a.Disruption, Basis: x.a.Basis, Signals: e.Signals, Precision: e.Precision, Cancelled: e.Cancelled,
			Disputed: e.Disputed, Campaign: e.Campaign, Series: x.series, Related: x.related},
	}
	if x.series != nil && x.series.Page {
		fm.Reeksen = []string{x.series.ID}
	}
	fm.Aliases = []string{IDPath(e)}
	if e.Provincie != "" {
		fm.Provincies = []string{e.Provincie}
	}
	if e.Place != "" {
		fm.Plaatsen = []string{e.Place}
	}
	for _, s := range e.Sources {
		r := rater.Rate(s)
		ref := sourceRef{Name: s.Name, URL: s.URL, Title: s.Title, Archive: s.Archive, Reliability: r.Reliability, Evidence: r.Evidence,
			Published: localTime(s.Published), Fetched: localTime(s.Fetched)}
		fm.Params.Sources = append(fm.Params.Sources, ref)
	}
	var b bytes.Buffer
	b.WriteString("---\n")
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(fm); err != nil {
		return nil, err
	}
	enc.Close()
	b.WriteString("---\n")
	if summary != "" {
		b.WriteString(summary + "\n")
	}
	return b.Bytes(), nil
}

// writeIfChanged writes data to path unless the file already holds exactly that
func writeIfChanged(path string, data []byte) (bool, error) {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		return false, nil
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return false, err
	}
	return true, os.Rename(tmp, path)
}
