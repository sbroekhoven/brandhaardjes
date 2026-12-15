package geocode

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sbroekhoven/brandhaardjes/internal/sources"
	"github.com/sbroekhoven/brandhaardjes/internal/store"
)

func doc(typ, woonplaats, gemeente, provincie, point string) string {
	return fmt.Sprintf(`{"response":{"docs":[{"type":%q,"woonplaatsnaam":%q,"gemeentenaam":%q,"provincienaam":%q,"centroide_ll":%q}]}}`,
		typ, woonplaats, gemeente, provincie, point)
}

func TestLookup(t *testing.T) {
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q, fq := r.URL.Query().Get("q"), r.URL.Query().Get("fq")
		queries = append(queries, fq+"|"+q)
		switch {
		case fq == "type:woonplaats" && q == "Utrecht":
			fmt.Fprint(w, doc("woonplaats", "Utrecht", "Utrecht", "Utrecht", "POINT(5.1 52.09)"))
		case strings.HasPrefix(fq, "type:(adres") && q == "Neude, Utrecht":
			fmt.Fprint(w, doc("weg", "Utrecht", "Utrecht", "Utrecht", "POINT(5.118 52.093)"))
		case strings.HasPrefix(fq, "type:(adres") && q == "Neude, Maastricht":
			// fuzzy search returns a street of that name in another town
			fmt.Fprint(w, doc("weg", "Thorn", "Maasgouw", "Limburg", "POINT(5.88 51.16)"))
		case fq == "type:woonplaats" && q == "Maastricht":
			fmt.Fprint(w, doc("woonplaats", "Maastricht", "Maastricht", "Limburg", "POINT(5.69 50.85)"))
		default:
			fmt.Fprint(w, doc("woonplaats", "Breedenbroek", "Oude IJsselstreek", "Gelderland", "POINT(6.45 51.88)"))
		}
	}))
	defer srv.Close()
	Endpoint = srv.URL

	st, err := store.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	g := New(sources.NewHTTP("test", 5*time.Second), st, time.Now)
	ctx := context.Background()

	r, err := g.Lookup(ctx, "Utrecht", "Neude, Utrecht. Langs het fietspad")
	if err != nil || !r.Found || r.Lat != 52.093 || r.Gemeente != "Utrecht" {
		t.Fatalf("Neude: %v %+v", err, r)
	}
	r, err = g.Lookup(ctx, "Maastricht", "Neude")
	if err != nil || !r.Found || r.Gemeente != "Maastricht" {
		t.Fatalf("street in the wrong town must fall back to the town: %v %+v", err, r)
	}
	r, err = g.Lookup(ctx, "Nergenshuizen", "")
	if err != nil || r.Found {
		t.Fatalf("implausible fuzzy match accepted: %v %+v", err, r)
	}

	n := len(queries)
	if _, err := g.Lookup(ctx, "Utrecht", "Neude, Utrecht"); err != nil {
		t.Fatal(err)
	}
	if len(queries) != n {
		t.Errorf("cached lookup made %d new requests", len(queries)-n)
	}
}

func TestParse(t *testing.T) {
	r, err := Parse([]byte(doc("woonplaats", "'s-Gravenhage", "'s-Gravenhage", "Zuid-Holland", "POINT(4.293 52.072)")))
	if err != nil || !r.Found || r.Lon != 4.293 || r.Lat != 52.072 {
		t.Fatalf("%v %+v", err, r)
	}
	if DisplayName(r.Place) != "Den Haag" {
		t.Errorf("display name %q", DisplayName(r.Place))
	}
	if !Plausible("den haag centrum", &store.GeoResult{Place: "'s-Gravenhage"}) {
		t.Error("Den Haag not recognised as 's-Gravenhage")
	}
}
