// Package rss reads RSS and Atom feeds: news sites and Google Alerts
package rss

import (
	"context"
	"net/url"
	"strings"
	"time"

	"github.com/mmcdole/gofeed"

	"github.com/sbroekhoven/brandhaardjes/internal/model"
	"github.com/sbroekhoven/brandhaardjes/internal/sources"
)

// Feed is one RSS or Atom feed
type Feed struct {
	name string
	url  string
	http *sources.HTTP
}

// New returns a feed source
func New(name, url string, h *sources.HTTP) *Feed {
	return &Feed{name: name, url: url, http: h}
}

// Name returns the configured source name
func (f *Feed) Name() string { return f.name }

// Fetch reads the feed
func (f *Feed) Fetch(ctx context.Context) ([]*model.RawItem, error) {
	body, err := f.http.Get(ctx, f.url, map[string]string{"Accept": "application/rss+xml, application/atom+xml, application/xml;q=0.9, */*;q=0.5"})
	if err != nil {
		return nil, err
	}
	return Parse(f.name, string(body))
}

// Parse turns feed XML into raw items
func Parse(name, data string) ([]*model.RawItem, error) {
	feed, err := gofeed.NewParser().ParseString(data)
	if err != nil {
		return nil, err
	}
	var items []*model.RawItem
	for _, it := range feed.Items {
		link := UnwrapGoogle(strings.TrimSpace(it.Link))
		if link == "" {
			continue
		}
		summary := it.Description
		if summary == "" {
			summary = it.Content
		}
		var published time.Time
		switch {
		case it.PublishedParsed != nil:
			published = *it.PublishedParsed
		case it.UpdatedParsed != nil:
			published = *it.UpdatedParsed
		}
		items = append(items, &model.RawItem{
			Source:    name,
			URL:       link,
			Title:     sources.PlainText(it.Title),
			Summary:   sources.Truncate(sources.PlainText(summary), 1500),
			Published: published,
		})
	}
	return items, nil
}

// UnwrapGoogle returns the article address from a Google Alerts redirect link, or link unchanged
func UnwrapGoogle(link string) string {
	u, err := url.Parse(link)
	if err != nil || !strings.HasSuffix(u.Host, "google.com") || u.Path != "/url" {
		return link
	}
	if target := u.Query().Get("url"); target != "" {
		return target
	}
	return link
}
