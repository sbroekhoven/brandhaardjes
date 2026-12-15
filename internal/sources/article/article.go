// Package article reads one news article that someone adds by hand: its title, description,
// publication time and the first paragraphs, as input for the classifier
package article

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/publicsuffix"

	"github.com/sbroekhoven/brandhaardjes/internal/model"
	"github.com/sbroekhoven/brandhaardjes/internal/sources"
	"github.com/sbroekhoven/brandhaardjes/internal/sources/rss"
)

// MaxText is how much text, in runes, the classifier gets to read; it is never published
const MaxText = 2500

// ErrNoContent means the page has no readable article, e.g. a cookie wall or a paywall
var ErrNoContent = errors.New("no article title or text found on the page (cookie wall or paywall?); pass -title and -text")

// Normalize unwraps Google redirect links and removes tracking parameters, so the same article added
// twice, or also found by a feed, is stored once
func Normalize(raw string) (string, error) {
	raw = rss.UnwrapGoogle(strings.TrimSpace(raw))
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("%q is not an absolute http(s) address", raw)
	}
	q := u.Query()
	for k := range q {
		if strings.HasPrefix(strings.ToLower(k), "utm_") || k == "fbclid" || k == "gclid" {
			q.Del(k)
		}
	}
	u.RawQuery = q.Encode()
	u.Fragment = ""
	return u.String(), nil
}

// Fetch downloads the article at link and returns it as a raw item of model.SourceManual
func Fetch(ctx context.Context, h *sources.HTTP, link string) (*model.RawItem, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", h.UserAgent)
	req.Header.Set("Accept-Language", "nl,en;q=0.5")
	resp, err := h.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", link, resp.Status)
	}
	// A consent or login page on another site is not the article
	if site(resp.Request.URL.Hostname()) != site(req.URL.Hostname()) {
		return nil, fmt.Errorf("GET %s: redirected to %s: %w", link, resp.Request.URL.Hostname(), ErrNoContent)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, h.MaxBytes))
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", link, err)
	}
	return Parse(link, body)
}

func site(host string) string {
	host = strings.ToLower(host)
	if d, err := publicsuffix.EffectiveTLDPlusOne(host); err == nil {
		return d
	}
	return host
}

var datePublishedRe = regexp.MustCompile(`"datePublished"\s*:\s*"([^"]+)"`)

// Parse reads an article page
func Parse(link string, page []byte) (*model.RawItem, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(page))
	if err != nil {
		return nil, err
	}
	meta := func(keys ...string) string {
		for _, k := range keys {
			for _, attr := range []string{"property", "name", "itemprop"} {
				if v := strings.TrimSpace(doc.Find(`meta[`+attr+`="`+k+`"]`).First().AttrOr("content", "")); v != "" {
					return sources.PlainText(v)
				}
			}
		}
		return ""
	}
	it := &model.RawItem{Source: model.SourceManual, URL: link, State: model.StatePending}
	it.Title = meta("og:title", "twitter:title")
	if it.Title == "" {
		it.Title = sources.PlainText(doc.Find("h1").First().Text())
	}
	if it.Title == "" {
		it.Title = sources.PlainText(doc.Find("title").First().Text())
	}

	var parts []string
	if d := meta("og:description", "description", "twitter:description"); d != "" {
		parts = append(parts, d)
	}
	n := len([]rune(strings.Join(parts, " ")))
	for _, scope := range []string{"article p", "main p", "p"} {
		if doc.Find(scope).Length() == 0 {
			continue
		}
		doc.Find(scope).EachWithBreak(func(_ int, s *goquery.Selection) bool {
			p := sources.PlainText(s.Text())
			if len([]rune(p)) < 40 || contains(parts, p) {
				return true // captions, bylines, share buttons
			}
			parts = append(parts, p)
			n += len([]rune(p))
			return n < MaxText
		})
		break
	}
	it.Summary = sources.Truncate(strings.Join(parts, "\n"), MaxText)

	stamp := meta("article:published_time", "og:article:published_time", "datePublished", "pubdate", "date")
	if stamp == "" {
		doc.Find(`script[type="application/ld+json"]`).EachWithBreak(func(_ int, s *goquery.Selection) bool {
			if m := datePublishedRe.FindStringSubmatch(s.Text()); m != nil {
				stamp = m[1]
				return false
			}
			return true
		})
	}
	if stamp == "" {
		stamp = doc.Find("time[datetime]").First().AttrOr("datetime", "")
	}
	it.Published, _ = ParseTime(stamp)

	if it.Title == "" || it.Summary == "" {
		return it, ErrNoContent
	}
	return it, nil
}

// ParseTime reads the date formats articles use; times without a zone are Dutch time
func ParseTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05Z0700", "2006-01-02T15:04Z07:00", "2006-01-02T15:04:05.000Z0700"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, sources.Amsterdam); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s || strings.HasPrefix(x, s) {
			return true
		}
	}
	return false
}
