// Package geocode turns Dutch place names and addresses into coordinates with the PDOK Locatieserver
package geocode

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/sbroekhoven/brandhaardjes/internal/model"
	"github.com/sbroekhoven/brandhaardjes/internal/sources"
	"github.com/sbroekhoven/brandhaardjes/internal/store"
)

// Endpoints of the PDOK Locatieserver: free-text search and reverse lookup
var (
	Endpoint        = "https://api.pdok.nl/bzk/locatieserver/search/v3_1/free"
	ReverseEndpoint = "https://api.pdok.nl/bzk/locatieserver/search/v3_1/reverse"
)

// Geocoder looks places up, with a cache in the store
type Geocoder struct {
	http  *sources.HTTP
	store *store.Store
	now   func() time.Time
}

// New returns a geocoder
func New(h *sources.HTTP, s *store.Store, now func() time.Time) *Geocoder {
	return &Geocoder{http: h, store: s, now: now}
}

// aliases maps common names to the names PDOK uses
var aliases = map[string]string{"den haag": "'s-Gravenhage", "the hague": "'s-Gravenhage", "den bosch": "'s-Hertogenbosch"}

// displayNames maps official names back to the names people use
var displayNames = map[string]string{"'s-Gravenhage": "Den Haag"}

// DisplayName returns the everyday name of a place
func DisplayName(official string) string {
	if n, ok := displayNames[official]; ok {
		return n
	}
	return official
}

// Lookup finds location (street, square, building) in place. A location match in another town than
// place is rejected: street names repeat all over the country. Without a match it falls back to the place,
// and when place is not a town (e.g. "Theater Utrecht") it searches the location text for one.
func (g *Geocoder) Lookup(ctx context.Context, place, location string) (*store.GeoResult, error) {
	place = strings.TrimSpace(place)
	if a, ok := aliases[strings.ToLower(place)]; ok {
		place = a
	}
	if i := strings.Index(location, ". "); i > 0 {
		location = location[:i] // "Neude, Utrecht. Langs het fietspad"
	}
	location = strings.TrimSpace(strings.TrimSuffix(location, "."))

	town := &store.GeoResult{}
	if place != "" {
		var err error
		if town, err = g.query(ctx, place, "type:woonplaats"); err != nil {
			return nil, err
		}
		if !town.Found {
			if town, err = g.query(ctx, place, "type:gemeente"); err != nil {
				return nil, err
			}
		}
	}
	if location != "" {
		q := location
		if town.Found && !strings.Contains(strings.ToLower(location), strings.ToLower(town.Place)) {
			q += ", " + town.Place
		}
		r, err := g.query(ctx, q, "type:(adres OR weg OR postcode)")
		if err != nil {
			return nil, err
		}
		if r.Found && (!town.Found || r.Gemeente == town.Gemeente) {
			return r, nil
		}
	}
	if town.Found {
		return town, nil
	}
	for _, text := range []string{location, place} {
		if text == "" {
			continue
		}
		if r, err := g.query(ctx, text, "type:woonplaats"); err != nil || r.Found {
			return r, err
		}
	}
	return &store.GeoResult{}, nil
}

// Reverse finds the town at a coordinate; the result keeps the given coordinate
func (g *Geocoder) Reverse(ctx context.Context, lat, lon float64) (*store.GeoResult, error) {
	key := fmt.Sprintf("reverse|%.4f,%.4f", lat, lon)
	r, ok, err := g.store.Geo(key)
	if err != nil {
		return nil, err
	}
	if !ok {
		v := url.Values{"lat": {strconv.FormatFloat(lat, 'f', 6, 64)}, "lon": {strconv.FormatFloat(lon, 'f', 6, 64)},
			"type": {"woonplaats"}, "rows": {"1"}, "fl": {"type,woonplaatsnaam,gemeentenaam,provincienaam,centroide_ll"}}
		body, err := g.http.Get(ctx, ReverseEndpoint+"?"+v.Encode(), map[string]string{"Accept": "application/json"})
		if err != nil {
			return nil, err
		}
		if r, err = Parse(body); err != nil {
			return nil, fmt.Errorf("reverse geocode: %w", err)
		}
		if err := g.store.PutGeo(key, r, g.now()); err != nil {
			return nil, err
		}
	}
	if r.Found {
		r.Lat, r.Lon, r.Precision = lat, lon, model.PrecisionExact
	}
	return r, nil
}

type response struct {
	Response struct {
		Docs []struct {
			Type       string  `json:"type"`
			Woonplaats string  `json:"woonplaatsnaam"`
			Gemeente   string  `json:"gemeentenaam"`
			Provincie  string  `json:"provincienaam"`
			Centroide  string  `json:"centroide_ll"`
			Score      float64 `json:"score"`
		} `json:"docs"`
	} `json:"response"`
}

var pointRe = regexp.MustCompile(`POINT\(([-\d.]+) ([-\d.]+)\)`)

func (g *Geocoder) query(ctx context.Context, q, fq string) (*store.GeoResult, error) {
	key := fq + "|" + q
	if r, ok, err := g.store.Geo(key); err != nil || ok {
		return r, err
	}
	v := url.Values{"q": {q}, "fq": {fq}, "rows": {"1"}, "fl": {"type,woonplaatsnaam,gemeentenaam,provincienaam,centroide_ll,score"}}
	body, err := g.http.Get(ctx, Endpoint+"?"+v.Encode(), map[string]string{"Accept": "application/json"})
	if err != nil {
		return nil, err
	}
	r, err := Parse(body)
	if err != nil {
		return nil, fmt.Errorf("geocode %q: %w", q, err)
	}
	if r.Found && !Plausible(q, r) {
		r = &store.GeoResult{} // the search is fuzzy and always returns something
	}
	return r, g.store.PutGeo(key, r, g.now())
}

// Plausible reports whether the query names the town or municipality of the result
func Plausible(query string, r *store.GeoResult) bool {
	q := fold(query)
	for _, name := range []string{r.Place, r.Gemeente, DisplayName(r.Place), DisplayName(r.Gemeente)} {
		if name != "" && strings.Contains(q, fold(name)) {
			return true
		}
	}
	return false
}

func fold(s string) string {
	return strings.NewReplacer("'", "", "’", "", "-", " ").Replace(strings.ToLower(s))
}

// precision maps a Locatieserver result type to a model precision
func precision(typ string) string {
	switch typ {
	case "adres", "weg", "postcode":
		return model.PrecisionAdres
	case "gemeente":
		return model.PrecisionGemeente
	}
	return model.PrecisionPlaats
}

// Parse reads a Locatieserver response
func Parse(body []byte) (*store.GeoResult, error) {
	var resp response
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, err
	}
	if len(resp.Response.Docs) == 0 {
		return &store.GeoResult{}, nil
	}
	d := resp.Response.Docs[0]
	m := pointRe.FindStringSubmatch(d.Centroide)
	if m == nil {
		return &store.GeoResult{}, nil
	}
	lon, _ := strconv.ParseFloat(m[1], 64)
	lat, _ := strconv.ParseFloat(m[2], 64)
	place := d.Woonplaats
	if place == "" {
		place = d.Gemeente
	}
	return &store.GeoResult{Found: true, Lat: lat, Lon: lon, Place: place, Gemeente: d.Gemeente, Provincie: d.Provincie, Precision: precision(d.Type)}, nil
}
