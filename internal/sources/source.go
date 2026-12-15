// Package sources collects raw items from news feeds, search APIs and protest agendas
package sources

import (
	"context"
	"fmt"
	"html"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/sbroekhoven/brandhaardjes/internal/model"
)

// Source delivers raw items
type Source interface {
	Name() string
	Fetch(ctx context.Context) ([]*model.RawItem, error)
}

// HTTP is the client every source uses: a fixed user agent and a response size limit
type HTTP struct {
	Client    *http.Client
	UserAgent string
	MaxBytes  int64
}

// NewHTTP returns an HTTP client with the given timeout per request
func NewHTTP(userAgent string, timeout time.Duration) *HTTP {
	return &HTTP{Client: &http.Client{Timeout: timeout}, UserAgent: userAgent, MaxBytes: 10 << 20}
}

// Get fetches url and returns the body; headers are added to the request
func (h *HTTP) Get(ctx context.Context, url string, headers map[string]string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", h.UserAgent)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := h.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, h.MaxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", url, err)
	}
	if int64(len(body)) > h.MaxBytes {
		return nil, fmt.Errorf("GET %s: response larger than %d bytes", url, h.MaxBytes)
	}
	return body, nil
}

var (
	tagRe   = regexp.MustCompile(`(?s)<[^>]*>`)
	spaceRe = regexp.MustCompile(`\s+`)
)

// PlainText strips HTML tags and entities and collapses white space
func PlainText(s string) string {
	s = tagRe.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	return strings.TrimSpace(spaceRe.ReplaceAllString(s, " "))
}

// Truncate shortens s to at most n runes, at a word boundary when possible
func Truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	cut := string(r[:n])
	if i := strings.LastIndex(cut, " "); i > n/2 {
		cut = cut[:i]
	}
	return cut + "…"
}

// Amsterdam is the time zone of every local date and time the sources publish
var Amsterdam = mustLoad("Europe/Amsterdam")

func mustLoad(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}
