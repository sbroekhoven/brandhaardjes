// Package bekendmakingen searches the official municipal notices (Gemeenteblad) for emergency orders
// and security risk areas, through the SRU API of officielebekendmakingen.nl
package bekendmakingen

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/sbroekhoven/brandhaardjes/internal/model"
	"github.com/sbroekhoven/brandhaardjes/internal/sources"
)

// Endpoint is the SRU search service of the government publication repository
var Endpoint = "https://repository.overheid.nl/sru"

// DefaultTerms are searched for in the titles when the source sets no query
const DefaultTerms = "noodverordening noodbevel veiligheidsrisicogebied"

// Settings that limit what is fetched per run
var (
	Lookback   = 7 * 24 * time.Hour // notices modified this long ago or later
	MaxRecords = 50
)

// Search finds notices in the Gemeenteblad
type Search struct {
	name  string
	terms string
	http  *sources.HTTP
	now   func() time.Time
}

// New returns the source; terms are words that must appear in the title (any of them)
func New(name, terms string, h *sources.HTTP) *Search {
	if terms == "" {
		terms = DefaultTerms
	}
	return &Search{name: name, terms: terms, http: h, now: time.Now}
}

// Name returns the configured source name
func (s *Search) Name() string { return s.name }

type response struct {
	Diagnostics []string `xml:"diagnostics>diagnostic>message"`
	Records     []record `xml:"records>record"`
}

type record struct {
	Identifier  string `xml:"recordData>gzd>originalData>meta>owmskern>identifier"`
	Title       string `xml:"recordData>gzd>originalData>meta>owmskern>title"`
	Kind        string `xml:"recordData>gzd>originalData>meta>owmskern>type"`
	Creator     string `xml:"recordData>gzd>originalData>meta>owmskern>creator"`
	Available   string `xml:"recordData>gzd>originalData>meta>owmsmantel>available"`
	Publication string `xml:"recordData>gzd>originalData>meta>tpmeta>publicatienaam"`
	Start       string `xml:"recordData>gzd>originalData>meta>tpmeta>startdatum"`
	End         string `xml:"recordData>gzd>originalData>meta>tpmeta>einddatum"`
	URL         string `xml:"recordData>gzd>enrichedData>preferredUrl"`
}

// Fetch searches the notices of the last Lookback, newest first
func (s *Search) Fetch(ctx context.Context) ([]*model.RawItem, error) {
	since := s.now().Add(-Lookback).Format("2006-01-02")
	terms := strings.ReplaceAll(s.terms, `"`, "")
	query := fmt.Sprintf(`c.product-area==officielepublicaties AND dt.title any "%s" AND dt.modified>=%s sortBy dt.modified/sort.descending`, terms, since)
	v := url.Values{"query": {query}, "maximumRecords": {fmt.Sprint(MaxRecords)}}
	body, err := s.http.Get(ctx, Endpoint+"?"+v.Encode(), map[string]string{"Accept": "application/xml"})
	if err != nil {
		return nil, err
	}
	return Parse(s.name, body)
}

// Parse turns an SRU response into raw items; only Gemeenteblad notices are kept
func Parse(name string, body []byte) ([]*model.RawItem, error) {
	var r response
	if err := xml.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	if len(r.Diagnostics) > 0 {
		return nil, fmt.Errorf("sru: %s", strings.Join(r.Diagnostics, "; "))
	}
	var items []*model.RawItem
	for _, rec := range r.Records {
		if rec.Publication != "Gemeenteblad" || rec.URL == "" {
			continue
		}
		published, _ := time.ParseInLocation("2006-01-02", rec.Available, sources.Amsterdam)
		// The validity period tells the classifier whether this is about one event or a standing measure
		summary := fmt.Sprintf("Officiële bekendmaking in het Gemeenteblad van de gemeente %s (%s).", rec.Creator, strings.TrimSpace(rec.Kind))
		switch {
		case rec.Start != "" && rec.End != "":
			summary += fmt.Sprintf(" Geldig van %s tot %s.", rec.Start, rec.End)
		case rec.Start != "":
			summary += fmt.Sprintf(" Geldig vanaf %s.", rec.Start)
		}
		items = append(items, &model.RawItem{
			Source:    name,
			URL:       rec.URL,
			Title:     strings.TrimSpace(rec.Title) + " (gemeente " + rec.Creator + ")",
			Summary:   summary,
			Published: published,
		})
	}
	return items, nil
}
