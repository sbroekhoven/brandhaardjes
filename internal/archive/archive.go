// Package archive asks the Wayback Machine to keep a copy of a web page, so a source of an event can
// still be checked when the article is changed or taken offline
package archive

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/sbroekhoven/brandhaardjes/internal/sources"
)

// SaveURL is the Wayback Machine's Save Page Now endpoint
var SaveURL = "https://web.archive.org/save/"

// Wayback saves pages in the Wayback Machine
type Wayback struct {
	HTTP *sources.HTTP
}

// Archivable reports whether u is a public web page worth saving: agenda items with a made-up
// fragment and non-http addresses are not
func Archivable(u string) bool {
	p, err := url.Parse(u)
	return err == nil && (p.Scheme == "https" || p.Scheme == "http") && p.Host != "" && p.Fragment == ""
}

// Save asks for a snapshot of u and returns the snapshot's address
func (w *Wayback) Save(ctx context.Context, u string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, SaveURL+u, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", w.HTTP.UserAgent)
	resp, err := w.HTTP.Client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("wayback %s: %s", u, resp.Status)
	}
	// Save Page Now redirects to the snapshot, or names it in Content-Location
	if loc := resp.Header.Get("Content-Location"); strings.HasPrefix(loc, "/web/") {
		return "https://web.archive.org" + loc, nil
	}
	if final := resp.Request.URL; final != nil && strings.Contains(final.Path, "/web/") {
		return final.String(), nil
	}
	return "", fmt.Errorf("wayback %s: no snapshot address in the answer", u)
}
