// Package rightsforum scrapes the protest agenda of The Rights Forum
package rightsforum

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/sbroekhoven/brandhaardjes/internal/model"
	"github.com/sbroekhoven/brandhaardjes/internal/sources"
)

// DefaultURL is the first agenda page
const DefaultURL = "https://rightsforum.org/agenda/"

// Pages is how many agenda pages are read per run (15 items each)
var Pages = 3

// Agenda is the Rights Forum agenda
type Agenda struct {
	name string
	url  string
	http *sources.HTTP
}

// New returns the agenda source; an empty url means DefaultURL
func New(name, url string, h *sources.HTTP) *Agenda {
	if url == "" {
		url = DefaultURL
	}
	return &Agenda{name: name, url: strings.TrimSuffix(url, "/") + "/", http: h}
}

// Name returns the configured source name
func (a *Agenda) Name() string { return a.name }

// Fetch reads the first Pages agenda pages
func (a *Agenda) Fetch(ctx context.Context) ([]*model.RawItem, error) {
	var all []*model.RawItem
	for page := 1; page <= Pages; page++ {
		u := a.url
		if page > 1 {
			u = fmt.Sprintf("%spage/%d/", a.url, page)
		}
		body, err := a.http.Get(ctx, u, nil)
		if err != nil {
			if page > 1 && len(all) > 0 {
				break // fewer pages than expected
			}
			return nil, err
		}
		items, err := Parse(a.name, a.url, body)
		if err != nil {
			return nil, err
		}
		if len(items) == 0 {
			break
		}
		all = append(all, items...)
	}
	return all, nil
}

var (
	months = map[string]time.Month{"januari": 1, "februari": 2, "maart": 3, "april": 4, "mei": 5, "juni": 6,
		"juli": 7, "augustus": 8, "september": 9, "oktober": 10, "november": 11, "december": 12}
	dateRe = regexp.MustCompile(`(\d{1,2})\s+([a-z]+)\s+(\d{4})`)
	timeRe = regexp.MustCompile(`(\d{1,2})[:.](\d{2})`)
)

// ParseDate reads a Dutch date like "vrijdag 30 oktober 2026"
func ParseDate(s string) (time.Time, bool) {
	m := dateRe.FindStringSubmatch(strings.ToLower(s))
	if m == nil {
		return time.Time{}, false
	}
	month, ok := months[m[2]]
	if !ok {
		return time.Time{}, false
	}
	day, _ := strconv.Atoi(m[1])
	year, _ := strconv.Atoi(m[3])
	return time.Date(year, month, day, 0, 0, 0, 0, sources.Amsterdam), true
}

// ParseTimes reads "08:30 - 09:30 uur" into offsets from midnight; ok is false without a start time
func ParseTimes(s string) (start, end time.Duration, ok bool) {
	m := timeRe.FindAllStringSubmatch(s, 2)
	if len(m) == 0 {
		return 0, 0, false
	}
	at := func(x []string) time.Duration {
		h, _ := strconv.Atoi(x[1])
		mi, _ := strconv.Atoi(x[2])
		return time.Duration(h)*time.Hour + time.Duration(mi)*time.Minute
	}
	start = at(m[0])
	if len(m) > 1 {
		end = at(m[1])
	}
	return start, end, true
}

// Parse reads the items on one agenda page; base is used to build a unique address per item
func Parse(name, base string, body []byte) ([]*model.RawItem, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	var items []*model.RawItem
	doc.Find("article.agenda__item").Each(func(_ int, art *goquery.Selection) {
		heading := sources.PlainText(art.Find("h3").Text())
		title := heading
		if i := strings.Index(heading, " / "); i >= 0 {
			title = strings.TrimSpace(heading[i+3:])
		}
		fields := map[string]string{}
		art.Find("li").Each(func(_ int, li *goquery.Selection) {
			label := strings.TrimSuffix(strings.TrimSpace(li.Find("strong").First().Text()), ":")
			if label == "" {
				return
			}
			value := strings.TrimSpace(strings.TrimPrefix(sources.PlainText(li.Text()), label+":"))
			fields[strings.ToLower(label)] = value
		})
		more, _ := art.Find("a.agenda__meer").Attr("href")

		day, ok := ParseDate(fields["wanneer"])
		if !ok {
			day, ok = ParseDate(heading)
		}
		if !ok || title == "" {
			return
		}
		ag := &model.Agenda{Start: day, AllDay: true, Location: fields["waar"], Organizer: fields["door"]}
		if s, e, ok := ParseTimes(fields["tijd"]); ok {
			ag.Start, ag.AllDay = day.Add(s), false
			if e > s {
				ag.End = day.Add(e)
			}
		}
		// The heading usually ends in the town ("Wake van Mensen in het Zwart, Nijmegen"); "Waar" may end in a building
		if strings.Contains(title, ",") {
			ag.Place = lastPart(title)
		} else {
			ag.Place = lastPart(fields["waar"])
		}

		summary := fields["wat"]
		if fields["door"] != "" {
			summary = strings.TrimSpace(summary + " Door: " + fields["door"] + ".")
		}
		if more != "" {
			summary = strings.TrimSpace(summary + " Meer informatie: " + more)
		}
		// Items have no page of their own and repeat (daily protests), so date + title make the key
		sum := sha1.Sum([]byte(day.Format("2006-01-02") + "|" + title + "|" + fields["waar"]))
		items = append(items, &model.RawItem{
			Source:  name,
			URL:     fmt.Sprintf("%s?van=%s#%s", base, day.Format("2006-01-02"), hex.EncodeToString(sum[:6])),
			Title:   title,
			Summary: sources.Truncate(summary, 1500),
			Agenda:  ag,
		})
	})
	return items, nil
}

// lastPart returns the text after the last comma, without a trailing period: usually the town
func lastPart(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, ","); i >= 0 {
		s = s[i+1:]
	}
	if i := strings.Index(s, "."); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}
