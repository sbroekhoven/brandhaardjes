package archive

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/sbroekhoven/brandhaardjes/internal/sources"
)

func TestArchivable(t *testing.T) {
	for u, want := range map[string]bool{
		"https://nos.nl/artikel/1":                          true,
		"https://rightsforum.org/agenda/?van=2026-11-07#a1": false,
		"mailto:x@example.org":                              false,
	} {
		if got := Archivable(u); got != want {
			t.Errorf("Archivable(%q) = %v", u, got)
		}
	}
}

func TestSave(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Location", "/web/20261102120000/https://nos.nl/artikel/1")
	}))
	defer srv.Close()
	old := SaveURL
	SaveURL = srv.URL + "/save/"
	defer func() { SaveURL = old }()
	w := &Wayback{HTTP: sources.NewHTTP("test", 5*time.Second)}
	got, err := w.Save(context.Background(), "https://nos.nl/artikel/1")
	if err != nil || got != "https://web.archive.org/web/20261102120000/https://nos.nl/artikel/1" {
		t.Errorf("Save = %q, %v", got, err)
	}
}
