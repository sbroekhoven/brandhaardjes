// Package brave searches Dutch news through the Brave Search API
package brave

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"time"

	"github.com/sbroekhoven/brandhaardjes/internal/model"
	"github.com/sbroekhoven/brandhaardjes/internal/sources"
)

// Endpoint is the Brave News Search API
var Endpoint = "https://api.search.brave.com/res/v1/news/search"

// Search is one news query
type Search struct {
	name      string
	query     string
	freshness string
	apiKey    string
	http      *sources.HTTP
}

// New returns a Brave news search; freshness is pd (day), pw (week) or pm (month)
func New(name, query, freshness, apiKey string, h *sources.HTTP) *Search {
	if freshness == "" {
		freshness = "pd"
	}
	return &Search{name: name, query: query, freshness: freshness, apiKey: apiKey, http: h}
}

// Name returns the configured source name
func (s *Search) Name() string { return s.name }

type response struct {
	Results []struct {
		Title       string `json:"title"`
		URL         string `json:"url"`
		Description string `json:"description"`
		PageAge     string `json:"page_age"`
	} `json:"results"`
}

// Fetch runs the query
func (s *Search) Fetch(ctx context.Context) ([]*model.RawItem, error) {
	if s.apiKey == "" {
		return nil, errors.New("no Brave API key: set the environment variable named in brave.api_key_env")
	}
	q := url.Values{"q": {s.query}, "country": {"NL"}, "search_lang": {"nl"}, "count": {"20"}, "freshness": {s.freshness}}
	body, err := s.http.Get(ctx, Endpoint+"?"+q.Encode(), map[string]string{"Accept": "application/json", "X-Subscription-Token": s.apiKey})
	if err != nil {
		return nil, err
	}
	return Parse(s.name, body)
}

// Parse turns an API response into raw items
func Parse(name string, body []byte) ([]*model.RawItem, error) {
	var r response
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	var items []*model.RawItem
	for _, res := range r.Results {
		if res.URL == "" {
			continue
		}
		published, _ := time.Parse("2006-01-02T15:04:05", res.PageAge)
		items = append(items, &model.RawItem{
			Source:    name,
			URL:       res.URL,
			Title:     sources.PlainText(res.Title),
			Summary:   sources.Truncate(sources.PlainText(res.Description), 1500),
			Published: published,
		})
	}
	return items, nil
}
