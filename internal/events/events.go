// Package events turns classified items into events, merging reports about the same event
package events

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"

	"github.com/sbroekhoven/brandhaardjes/internal/classify"
	"github.com/sbroekhoven/brandhaardjes/internal/geocode"
	"github.com/sbroekhoven/brandhaardjes/internal/model"
	"github.com/sbroekhoven/brandhaardjes/internal/sources"
	"github.com/sbroekhoven/brandhaardjes/internal/store"
)

// Geocoder finds coordinates for a place
type Geocoder interface {
	Lookup(ctx context.Context, place, location string) (*store.GeoResult, error)
	Reverse(ctx context.Context, lat, lon float64) (*store.GeoResult, error)
}

// Builder creates and merges events
type Builder struct {
	Store *store.Store
	Geo   Geocoder
	Now   func() time.Time
}

// FromAgenda turns an agenda item into a result without asking a classifier
func FromAgenda(it *model.RawItem) classify.Result {
	ag := it.Agenda
	r := classify.Result{IsEvent: true, Type: model.TypeDemonstratie, TitleNL: it.Title, TitleEN: it.Title,
		SummaryNL: sources.Truncate(it.Summary, 300), Place: ag.Place, Location: ag.Location, Confidence: 0.7}
	if ag.AllDay {
		r.Start = ag.Start.In(sources.Amsterdam).Format("2006-01-02")
	} else {
		r.Start = ag.Start.In(sources.Amsterdam).Format("2006-01-02T15:04")
	}
	if !ag.End.IsZero() {
		r.End = ag.End.In(sources.Amsterdam).Format("2006-01-02T15:04")
	}
	lower := strings.ToLower(it.Title + " " + ag.Category)
	switch {
	case strings.Contains(lower, "blokkade"):
		r.Type = model.TypeBlokkade
	case containsAny(lower, "herdenking", "wake ", "wake|", "vigil"), strings.HasPrefix(lower, "wake"):
		r.Type = model.TypeHerdenking
	case strings.Contains(lower, "bezetting") && !strings.Contains(lower, "tegen"), sitInRe.MatchString(lower):
		r.Type = model.TypeBezetting
	case containsAny(lower, "optocht", "protestmars", "stille tocht", "mars ", "mars:", "march"):
		r.Type = model.TypeOptocht
	case containsAny(lower, "lezing", "cursus", "film", "cinema", "conferentie", "bijeenkomst", "workshop", "training", "debat", "vergadering"):
		r.Type = model.TypeOverig
	}
	return r
}

// sitInRe matches "sit-in", also when the agenda mangled it into "Sit | in-" or "Sit – in"
var sitInRe = regexp.MustCompile(`\bsit\W{0,4}in\b`)

func containsAny(s string, words ...string) bool {
	for _, w := range words {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}

// ParseWhen reads "2026-11-24" or "2026-11-24T13:00" in Dutch time; allDay is true without a time
func ParseWhen(s string) (t time.Time, allDay bool, ok bool) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{"2006-01-02T15:04", "2006-01-02T15:04:05", "2006-01-02 15:04"} {
		if t, err := time.ParseInLocation(layout, s, sources.Amsterdam); err == nil {
			return t, false, true
		}
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, false, true
	}
	if t, err := time.ParseInLocation("2006-01-02", s, sources.Amsterdam); err == nil {
		return t, true, true
	}
	return time.Time{}, false, false
}

// Apply stores what r says about it: a new event, or a merge into an existing one. It returns the event ID.
func (b *Builder) Apply(ctx context.Context, it *model.RawItem, r classify.Result) (int64, error) {
	start, allDay, ok := ParseWhen(r.Start)
	if !ok {
		if it.Published.IsZero() {
			return 0, fmt.Errorf("no date")
		}
		start, allDay = it.Published.In(sources.Amsterdam), false
	}
	typ := r.Type
	if !model.ValidType(typ) {
		typ = model.TypeOverig
	}
	ev := &model.Event{
		TitleNL: strings.TrimSpace(r.TitleNL), TitleEN: strings.TrimSpace(r.TitleEN),
		SummaryNL: strings.TrimSpace(r.SummaryNL), SummaryEN: strings.TrimSpace(r.SummaryEN),
		Type: typ, Start: start, AllDay: allDay, Place: strings.TrimSpace(r.Place), Location: strings.TrimSpace(r.Location),
		Visitor: strings.TrimSpace(r.Visitor), Confidence: r.Confidence, Cancelled: r.Cancelled, Campaign: strings.TrimSpace(r.Campaign),
	}
	for _, s := range r.Signals {
		if model.ValidSignal(s) && !slices.Contains(ev.Signals, s) {
			ev.Signals = append(ev.Signals, s)
		}
	}
	slices.Sort(ev.Signals)
	if ev.TitleNL == "" {
		ev.TitleNL = it.Title
	}
	if ev.TitleEN == "" {
		ev.TitleEN = ev.TitleNL
	}
	if end, _, ok := ParseWhen(r.End); ok && end.After(start) {
		ev.End = end
	}
	if err := b.locate(ctx, ev, it.Agenda); err != nil {
		return 0, err
	}

	if existing, err := b.findSame(ev); err != nil {
		return 0, err
	} else if existing != nil {
		mergeInto(existing, ev)
		existing.Updated = b.Now()
		return existing.ID, b.Store.SaveEvent(existing)
	}

	ev.Created, ev.Updated = b.Now(), b.Now()
	slug, err := b.uniqueSlug(Slug(ev))
	if err != nil {
		return 0, err
	}
	ev.Slug = slug
	if err := b.Store.SaveEvent(ev); err != nil {
		return 0, err
	}
	return ev.ID, nil
}

// locate fills in coordinates, municipality and province
func (b *Builder) locate(ctx context.Context, ev *model.Event, ag *model.Agenda) error {
	var g *store.GeoResult
	var err error
	if ag != nil && (ag.Lat != 0 || ag.Lon != 0) {
		// The agenda knows the exact spot; only the town is needed
		if g, err = b.Geo.Reverse(ctx, ag.Lat, ag.Lon); err != nil {
			return err
		}
	}
	if (g == nil || !g.Found) && (ev.Place != "" || ev.Location != "") {
		if g, err = b.Geo.Lookup(ctx, ev.Place, ev.Location); err != nil {
			return err
		}
	}
	if g != nil && g.Found {
		ev.Lat, ev.Lon, ev.Gemeente, ev.Provincie, ev.Precision = g.Lat, g.Lon, g.Gemeente, g.Provincie, g.Precision
		ev.Place = geocode.DisplayName(g.Place) // the town, also when the source named a building
	}
	return nil
}

// findSame returns an existing event on the same day in the same municipality that looks like ev
func (b *Builder) findSame(ev *model.Event) (*model.Event, error) {
	day := ev.Start.In(sources.Amsterdam)
	from := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, sources.Amsterdam)
	cands, err := b.Store.EventsBetween(from, from.AddDate(0, 0, 1))
	if err != nil {
		return nil, err
	}
	var best *model.Event
	bestScore := 0.0
	for _, c := range cands {
		if !samePlace(c, ev) {
			continue
		}
		sim := Similarity(c.TitleNL, ev.TitleNL, c.Place, ev.Place)
		if (c.Type == ev.Type && sim >= 0.2) || sim >= 0.5 || (c.Type == ev.Type && ev.Type == model.TypeBezoek) {
			if sim >= bestScore {
				best, bestScore = c, sim
			}
		}
	}
	return best, nil
}

func samePlace(a, b *model.Event) bool {
	if a.Gemeente != "" && b.Gemeente != "" {
		return a.Gemeente == b.Gemeente
	}
	return strings.EqualFold(a.Place, b.Place) && a.Place != ""
}

// mergeInto updates an existing event with a new report about it
func mergeInto(old, nw *model.Event) {
	if nw.Type == model.TypeRellen && old.Type != model.TypeRellen {
		// A protest that got out of hand: the news report says more than the announcement
		old.Type, old.TitleNL, old.TitleEN, old.SummaryNL, old.SummaryEN = nw.Type, nw.TitleNL, nw.TitleEN, nw.SummaryNL, nw.SummaryEN
	}
	if nw.Confidence > old.Confidence {
		old.Confidence = nw.Confidence
		if nw.SummaryNL != "" && old.Type == nw.Type {
			old.SummaryNL, old.SummaryEN = nw.SummaryNL, nw.SummaryEN
		}
	}
	if old.AllDay && !nw.AllDay {
		old.Start, old.AllDay = nw.Start, false
	}
	if old.End.IsZero() && !nw.End.IsZero() {
		old.End = nw.End
	}
	if !old.Located() && nw.Located() {
		old.Lat, old.Lon, old.Gemeente, old.Provincie, old.Precision = nw.Lat, nw.Lon, nw.Gemeente, nw.Provincie, nw.Precision
	} else if nw.Located() && model.PrecisionRank(nw.Precision) < model.PrecisionRank(old.Precision) {
		// a more exact spot, e.g. a news report naming the square where the agenda only knew the town
		old.Lat, old.Lon, old.Precision = nw.Lat, nw.Lon, nw.Precision
		if nw.Location != "" {
			old.Location = nw.Location
		}
	}
	if old.Location == "" && nw.Location != "" {
		old.Location = nw.Location
	}
	if old.Visitor == "" {
		old.Visitor = nw.Visitor
	}
	if old.Campaign == "" {
		old.Campaign = nw.Campaign
	}
	// A report that it took place contradicts one that it was cancelled: keep the cancellation but mark the
	// event disputed, which shows as credibility 5 until someone looks at it
	happened := func(e *model.Event) bool { return len(e.Signals) > 0 || e.Type == model.TypeRellen }
	if (nw.Cancelled && !old.Cancelled && happened(old)) || (old.Cancelled && !nw.Cancelled && happened(nw)) {
		old.Disputed = true
	}
	old.Cancelled = old.Cancelled || nw.Cancelled
	for _, s := range nw.Signals {
		if !slices.Contains(old.Signals, s) {
			old.Signals = append(old.Signals, s)
		}
	}
	slices.Sort(old.Signals)
}

var stopwords = map[string]bool{"de": true, "het": true, "een": true, "in": true, "op": true, "van": true, "voor": true, "tegen": true,
	"bij": true, "en": true, "met": true, "aan": true, "naar": true, "om": true, "te": true, "the": true, "of": true, "at": true}

func words(s string, skip map[string]bool) map[string]bool {
	set := map[string]bool{}
	for _, w := range strings.FieldsFunc(fold(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if len(w) > 2 && !stopwords[w] && !skip[w] {
			set[w] = true
		}
	}
	return set
}

// Similarity is the Jaccard index of the title words, ignoring stop words and the place names
func Similarity(a, b, placeA, placeB string) float64 {
	skip := words(placeA+" "+placeB, nil)
	wa, wb := words(a, skip), words(b, skip)
	if len(wa) == 0 || len(wb) == 0 {
		return 0
	}
	inter := 0
	for w := range wa {
		if wb[w] {
			inter++
		}
	}
	return float64(inter) / float64(len(wa)+len(wb)-inter)
}

// fold lower-cases and removes accents
func fold(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	out, _, err := transform.String(t, strings.ToLower(s))
	if err != nil {
		return strings.ToLower(s)
	}
	return out
}

// Slug builds a readable address: date, place and title words
func Slug(ev *model.Event) string {
	parts := []string{ev.Start.In(sources.Amsterdam).Format("2006-01-02")}
	var b strings.Builder
	dash := false
	add := func(s string) {
		for _, r := range fold(s) {
			if r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
				b.WriteRune(r)
				dash = false
			} else if !dash && b.Len() > 0 {
				b.WriteByte('-')
				dash = true
			}
		}
		if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	title := ev.TitleNL
	if ev.Place != "" && !strings.Contains(strings.ToLower(title), strings.ToLower(ev.Place)) {
		add(ev.Place)
	}
	add(title)
	s := strings.Trim(b.String(), "-")
	if len(s) > 70 {
		s = s[:70]
		if i := strings.LastIndexByte(s, '-'); i > 30 {
			s = s[:i]
		}
	}
	if s != "" {
		parts = append(parts, s)
	}
	return strings.Join(parts, "-")
}

func (b *Builder) uniqueSlug(base string) (string, error) {
	slug := base
	for i := 2; ; i++ {
		exists, err := b.Store.SlugExists(slug)
		if err != nil || !exists {
			return slug, err
		}
		slug = fmt.Sprintf("%s-%d", base, i)
	}
}
