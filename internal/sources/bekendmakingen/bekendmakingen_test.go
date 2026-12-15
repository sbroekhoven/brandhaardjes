package bekendmakingen

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sbroekhoven/brandhaardjes/internal/sources"
)

func TestFetch(t *testing.T) {
	body, err := os.ReadFile("testdata/sru.xml")
	if err != nil {
		t.Fatal(err)
	}
	var query string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.Query().Get("query")
		w.Write(body)
	}))
	defer srv.Close()
	Endpoint = srv.URL

	s := New("gemeenteblad", "", sources.NewHTTP("test", 5*time.Second))
	s.now = func() time.Time { return time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC) }
	items, err := s.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`dt.title any "noodverordening noodbevel veiligheidsrisicogebied"`, "dt.modified>=2026-10-23", "sortBy dt.modified/sort.descending"} {
		if !strings.Contains(query, want) {
			t.Errorf("query %q misses %q", query, want)
		}
	}
	if len(items) != 2 {
		t.Fatalf("got %d items", len(items))
	}
	it := items[0]
	if it.URL != "https://zoek.officielebekendmakingen.nl/gmb-2026-508132.html" {
		t.Errorf("url %s", it.URL)
	}
	if it.Title != "Aanwijzingsbesluit veiligheidsrisicogebied Penitentiaire Inrichting Vught e.o. (gemeente Vught)" {
		t.Errorf("title %q", it.Title)
	}
	if !strings.Contains(it.Summary, "gemeente Vught") || !strings.Contains(it.Summary, "Geldig van 2026-11-01 tot 2027-11-01") {
		t.Errorf("summary %q", it.Summary)
	}
	if it.Published.Format("2006-01-02") != "2026-10-30" {
		t.Errorf("published %v", it.Published)
	}
}

func TestDiagnostics(t *testing.T) {
	body := []byte(`<sru:searchRetrieveResponse xmlns:sru="http://docs.oasis-open.org/ns/search-ws/sruResponse" xmlns:diag="http://docs.oasis-open.org/ns/search-ws/diagnostic">
		<sru:diagnostics><diag:diagnostic><diag:message>Query syntax error</diag:message></diag:diagnostic></sru:diagnostics></sru:searchRetrieveResponse>`)
	if _, err := Parse("x", body); err == nil || !strings.Contains(err.Error(), "Query syntax error") {
		t.Errorf("got %v", err)
	}
}
