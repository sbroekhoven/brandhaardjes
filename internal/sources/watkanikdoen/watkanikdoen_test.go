package watkanikdoen

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sbroekhoven/brandhaardjes/internal/sources"
)

func TestFetch(t *testing.T) {
	requests := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests[r.URL.RequestURI()]++
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.RequestURI() {
		case "/api/v1/acties":
			fmt.Fprint(w, `{"data":[{"title":"Oud","slug":"oud","start_date":"2020-01-01","start_time":"12:00:00"}],"meta":{"last_page":2}}`)
		case "/api/v1/acties?page=2":
			fmt.Fprint(w, `{"data":[
				{"title":"Vorige maand","slug":"vorig","start_date":"2026-09-01","start_time":"12:00:00","end_date":"2026-09-01","end_time":"14:00:00"},
				{"title":"Klimaatmars","slug":"klimaatmars","start_date":"2026-11-07","start_time":"13:00:00","end_date":"2026-11-07","end_time":"16:00:00","link":"https://watkanikdoen.nl/actie/klimaatmars"},
				{"title":"Al bekend","slug":"bekend","start_date":"2026-11-08","start_time":"","end_date":"2026-11-08","end_time":"","link":"https://watkanikdoen.nl/actie/bekend"}
			],"meta":{"last_page":2}}`)
		case "/api/v1/acties/map":
			fmt.Fprint(w, `{"data":[{"slug":"klimaatmars","lat":52.37,"lng":4.89}]}`)
		case "/api/v1/acties/klimaatmars":
			fmt.Fprint(w, `{"data":{"title":"Klimaatmars","slug":"klimaatmars","start_date":"2026-11-07","start_time":"13:00:00",
				"body":"<p>Loop mee <b>voor</b> het klimaat.</p>","location_human":"Museumplein, Amsterdam","categories":["protest"],
				"themes":["klimaat"],"organizers":["xr"]}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	a := New("wkid", srv.URL, sources.NewHTTP("test", 5*time.Second))
	a.now = func() time.Time { return time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC) }
	a.Known = func(url string) bool { return strings.HasSuffix(url, "/bekend") }
	items, err := a.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("got %d items, want 1", len(items))
	}
	it := items[0]
	ag := it.Agenda
	if it.URL != "https://watkanikdoen.nl/actie/klimaatmars" || it.Title != "Klimaatmars" {
		t.Errorf("item %+v", it)
	}
	if ag.Place != "Amsterdam" || ag.Location != "Museumplein, Amsterdam" || ag.Lat != 52.37 || ag.Lon != 4.89 {
		t.Errorf("agenda %+v", ag)
	}
	if got := ag.Start.Format("2006-01-02 15:04 -0700"); got != "2026-11-07 13:00 +0100" {
		t.Errorf("start = %s", got)
	}
	if !strings.Contains(it.Summary, "Loop mee voor het klimaat.") || !strings.HasPrefix(it.Summary, "Thema: klimaat.") {
		t.Errorf("summary = %q", it.Summary)
	}
	if requests["/api/v1/acties/bekend"] != 0 {
		t.Error("details fetched for a known item")
	}
	if requests["/api/v1/acties?page=1"] != 0 {
		t.Error("paged past the lookback")
	}
}
