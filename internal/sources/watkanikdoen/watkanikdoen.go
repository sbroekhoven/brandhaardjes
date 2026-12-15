// Package watkanikdoen reads the action agenda of watkanikdoen.nl through its public JSON API
package watkanikdoen

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/sbroekhoven/brandhaardjes/internal/model"
	"github.com/sbroekhoven/brandhaardjes/internal/sources"
)

// DefaultURL is the site; the API lives under /api/v1
const DefaultURL = "https://watkanikdoen.nl/"

// Settings that limit the load on the site
var (
	MaxPages  = 6                   // list pages read per run, newest first (15 actions each)
	Lookback  = 14 * 24 * time.Hour // stop paging at actions that started this long ago
	MaxDetail = 40                  // detail requests per run, for actions not seen before
)

// Agenda is the watkanikdoen.nl agenda
type Agenda struct {
	name string
	base string
	http *sources.HTTP
	now  func() time.Time
	// Known reports whether an item URL is already stored, so its details are not fetched again
	Known func(url string) bool
}

// New returns the agenda source; an empty url means DefaultURL
func New(name, base string, h *sources.HTTP) *Agenda {
	if base == "" {
		base = DefaultURL
	}
	return &Agenda{name: name, base: strings.TrimSuffix(base, "/"), http: h, now: time.Now, Known: func(string) bool { return false }}
}

// Name returns the configured source name
func (a *Agenda) Name() string { return a.name }

type action struct {
	ID        int    `json:"id"`
	Title     string `json:"title"`
	Slug      string `json:"slug"`
	StartDate string `json:"start_date"`
	StartTime string `json:"start_time"`
	EndDate   string `json:"end_date"`
	EndTime   string `json:"end_time"`
	Link      string `json:"link"`
}

type listResponse struct {
	Data []action `json:"data"`
	Meta struct {
		LastPage int `json:"last_page"`
	} `json:"meta"`
}

type detailResponse struct {
	Data struct {
		action
		Body          string   `json:"body"`
		LocationHuman string   `json:"location_human"`
		Categories    []string `json:"categories"`
		Themes        []string `json:"themes"`
		Organizers    []string `json:"organizers"`
	} `json:"data"`
}

type mapResponse struct {
	Data []struct {
		Slug string  `json:"slug"`
		Lat  float64 `json:"lat"`
		Lng  float64 `json:"lng"`
	} `json:"data"`
}

func (a *Agenda) getJSON(ctx context.Context, path string, v any) error {
	body, err := a.http.Get(ctx, a.base+path, map[string]string{"Accept": "application/json"})
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// Fetch reads the newest actions. The list is sorted by start date, oldest first, so it pages back from the last page.
func (a *Agenda) Fetch(ctx context.Context) ([]*model.RawItem, error) {
	var first listResponse
	if err := a.getJSON(ctx, "/api/v1/acties", &first); err != nil {
		return nil, err
	}
	cutoff := a.now().Add(-Lookback)
	var actions []action
	for page, read := first.Meta.LastPage, 0; page >= 1 && read < MaxPages; page, read = page-1, read+1 {
		lr := first
		if page != 1 {
			lr = listResponse{}
			if err := a.getJSON(ctx, fmt.Sprintf("/api/v1/acties?page=%d", page), &lr); err != nil {
				return nil, err
			}
		}
		old := false
		for _, act := range lr.Data {
			start, err := localTime(act.StartDate, act.StartTime)
			if err != nil {
				continue
			}
			if start.Before(cutoff) {
				old = true
				continue
			}
			actions = append(actions, act)
		}
		if old {
			break
		}
	}

	coords := map[string][2]float64{}
	var mr mapResponse
	if err := a.getJSON(ctx, "/api/v1/acties/map", &mr); err == nil {
		for _, m := range mr.Data {
			coords[m.Slug] = [2]float64{m.Lat, m.Lng}
		}
	}

	var items []*model.RawItem
	details := 0
	for _, act := range actions {
		link := act.Link
		if link == "" {
			link = a.base + "/actie/" + url.PathEscape(act.Slug)
		}
		if a.Known(link) {
			continue
		}
		if details >= MaxDetail {
			break // the rest comes next run
		}
		details++
		var dr detailResponse
		if err := a.getJSON(ctx, "/api/v1/acties/"+url.PathEscape(act.Slug), &dr); err != nil {
			return items, err
		}
		it := toItem(a.name, link, act, dr)
		if c, ok := coords[act.Slug]; ok {
			it.Agenda.Lat, it.Agenda.Lon = c[0], c[1]
		}
		items = append(items, it)
	}
	return items, nil
}

func toItem(name, link string, act action, dr detailResponse) *model.RawItem {
	d := dr.Data
	start, _ := localTime(act.StartDate, act.StartTime)
	ag := &model.Agenda{Start: start, AllDay: act.StartTime == "", Location: d.LocationHuman, Organizer: strings.Join(d.Organizers, ", ")}
	if end, err := localTime(act.EndDate, act.EndTime); err == nil && end.After(start) {
		ag.End = end
	}
	if i := strings.LastIndex(d.LocationHuman, ","); i >= 0 {
		ag.Place = strings.TrimSpace(d.LocationHuman[i+1:])
	} else {
		ag.Place = strings.TrimSpace(d.LocationHuman)
	}
	if len(d.Categories) > 0 {
		ag.Category = d.Categories[0]
	}
	summary := sources.PlainText(d.Body)
	if len(d.Themes) > 0 {
		summary = "Thema: " + strings.Join(d.Themes, ", ") + ". " + summary
	}
	return &model.RawItem{
		Source:  name,
		URL:     link,
		Title:   sources.PlainText(act.Title),
		Summary: sources.Truncate(summary, 1500),
		Agenda:  ag,
	}
}

// localTime combines "2026-11-24" and "13:00:00" in Dutch time; without a time it is midnight
func localTime(date, clock string) (time.Time, error) {
	if clock == "" {
		return time.ParseInLocation("2006-01-02", date, sources.Amsterdam)
	}
	return time.ParseInLocation("2006-01-02 15:04:05", date+" "+clock, sources.Amsterdam)
}
