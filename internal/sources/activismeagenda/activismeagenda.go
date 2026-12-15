// Package activismeagenda reads activismeagenda.nl through the REST API of The Events Calendar
package activismeagenda

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/sbroekhoven/brandhaardjes/internal/model"
	"github.com/sbroekhoven/brandhaardjes/internal/sources"
)

// DefaultURL is the site; the API lives under /wp-json/tribe/events/v1
const DefaultURL = "https://activismeagenda.nl/"

// Settings that limit the load on the site
var (
	Ahead    = 21 * 24 * time.Hour // read events starting up to this far ahead; many are repeated weekly
	PerPage  = 50
	MaxPages = 6
)

// Agenda is the activismeagenda.nl agenda
type Agenda struct {
	name string
	base string
	http *sources.HTTP
	now  func() time.Time
}

// New returns the agenda source; an empty url means DefaultURL
func New(name, base string, h *sources.HTTP) *Agenda {
	if base == "" {
		base = DefaultURL
	}
	return &Agenda{name: name, base: strings.TrimSuffix(base, "/"), http: h, now: time.Now}
}

// Name returns the configured source name
func (a *Agenda) Name() string { return a.name }

type event struct {
	ID          int    `json:"id"`
	URL         string `json:"url"`
	Title       string `json:"title"`
	Description string `json:"description"`
	StartDate   string `json:"start_date"`
	EndDate     string `json:"end_date"`
	AllDay      bool   `json:"all_day"`
	Website     string `json:"website"`
	Status      string `json:"status"`
	Categories  []struct {
		Name string `json:"name"`
	} `json:"categories"`
}

type response struct {
	Events     []event `json:"events"`
	TotalPages int     `json:"total_pages"`
}

// Fetch reads the events of the coming weeks
func (a *Agenda) Fetch(ctx context.Context) ([]*model.RawItem, error) {
	now := a.now().In(sources.Amsterdam)
	var items []*model.RawItem
	for page := 1; page <= MaxPages; page++ {
		v := url.Values{
			"per_page":   {fmt.Sprint(PerPage)},
			"page":       {fmt.Sprint(page)},
			"start_date": {now.Format("2006-01-02")},
			"end_date":   {now.Add(Ahead).Format("2006-01-02")},
		}
		body, err := a.http.Get(ctx, a.base+"/wp-json/tribe/events/v1/events?"+v.Encode(), map[string]string{"Accept": "application/json"})
		if err != nil {
			return items, err
		}
		got, pages, err := Parse(body, a.name)
		if err != nil {
			return items, err
		}
		items = append(items, got...)
		if page >= pages {
			break
		}
	}
	return items, nil
}

// Parse reads one page of the events API; it returns the items and the number of pages
func Parse(body []byte, source string) ([]*model.RawItem, int, error) {
	var resp response
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, 0, fmt.Errorf("activismeagenda: %w", err)
	}
	var items []*model.RawItem
	for _, e := range resp.Events {
		if e.URL == "" || (e.Status != "" && e.Status != "publish") {
			continue
		}
		start, err := time.ParseInLocation("2006-01-02 15:04:05", e.StartDate, sources.Amsterdam)
		if err != nil {
			continue
		}
		where := ParseWhere(e.Description)
		if where.Abroad {
			continue // the agenda also lists actions in Belgium and Germany
		}
		ag := &model.Agenda{Start: start, AllDay: e.AllDay, Place: where.Place, Location: where.Location}
		if end, err := time.ParseInLocation("2006-01-02 15:04:05", e.EndDate, sources.Amsterdam); err == nil && end.After(start) {
			ag.End = end
		}
		if ag.AllDay {
			ag.End = time.Time{}
		}
		var cats []string
		for _, c := range e.Categories {
			cats = append(cats, c.Name)
		}
		ag.Category = strings.Join(cats, ", ")
		// The first paragraph is the location, already in the agenda fields
		summary := sources.PlainText(strongRe.ReplaceAllString(e.Description, ""))
		if site := strings.TrimSpace(html.UnescapeString(e.Website)); strings.HasPrefix(site, "http") {
			ag.Organizer = site
			summary = strings.TrimSpace(summary + " Organisator: " + site)
		}
		items = append(items, &model.RawItem{
			Source:    source,
			URL:       e.URL,
			Title:     CleanTitle(sources.PlainText(e.Title)),
			Summary:   sources.Truncate(summary, 600),
			Published: start,
			Agenda:    ag,
		})
	}
	return items, resp.TotalPages, nil
}

var sitInRe = regexp.MustCompile(`(?i)\bsit\s*[|–-]\s*in-?\s*`)

// CleanTitle repairs titles the agenda's importer mangled: "Sit | in- Station Hilversum"
func CleanTitle(t string) string {
	return strings.TrimSpace(sitInRe.ReplaceAllString(t, "Sit-in "))
}

// Where is the location as the description gives it
type Where struct {
	Place    string // town
	Location string // address or spot
	Abroad   bool   // not in the Netherlands
}

var (
	strongRe  = regexp.MustCompile(`(?s)<strong>(.*?)</strong>(.*?)</p>`)
	countryRe = regexp.MustCompile(`\s+(NL|BE|DE)[*.]*$`)
	infoRe    = regexp.MustCompile(`(?i)^(info|www\.|http)`)
)

// ParseWhere reads "<p><strong>Marktplein, Apeldoorn NL</strong> Apeldoorn</p>" from a description
func ParseWhere(desc string) Where {
	m := strongRe.FindStringSubmatch(desc)
	if m == nil {
		return Where{}
	}
	addr := strings.TrimSpace(sources.PlainText(m[1]))
	after := strings.TrimSpace(sources.PlainText(m[2]))
	if c := countryRe.FindStringSubmatch(addr); c != nil {
		if c[1] != "NL" {
			return Where{Abroad: true}
		}
		addr = strings.TrimSpace(countryRe.ReplaceAllString(addr, ""))
	}
	addr = strings.TrimPrefix(addr, "in- ") // remains of a mangled "Sit-in" title
	if addr == "" || strings.EqualFold(addr, "overal") || infoRe.MatchString(addr) {
		return Where{}
	}
	if i := strings.LastIndex(addr, ","); i >= 0 {
		return Where{Location: strings.TrimSpace(addr[:i]), Place: strings.TrimSpace(addr[i+1:])}
	}
	after = strings.TrimSpace(countryRe.ReplaceAllString(strings.TrimPrefix(after, "in- "), ""))
	if after != "" && after != addr && strings.Contains(addr, after) {
		// "Johan de Witlaan 5 Den Haag" with "Den Haag" after it
		return Where{Location: strings.TrimSpace(strings.TrimSuffix(addr, after)), Place: after}
	}
	// One name: a town, or a spot with the town in it ("Station Hilversum"); the geocoder sorts it out
	return Where{Place: addr}
}
