package store

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/sbroekhoven/brandhaardjes/internal/model"
)

// A database from v0.1 keeps its events when it is opened by this version
func TestMigrateFromV01(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	for i, m := range migrations[:2] {
		if _, err := db.Exec(m); err != nil {
			t.Fatalf("migration %d: %v", i+1, err)
		}
	}
	if _, err := db.Exec(`PRAGMA user_version = 2`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO events (slug, title_nl, title_en, type, starts, created, updated) VALUES ('oud', 'Oud', 'Old', 'demonstratie', '2026-10-01T10:00:00Z', '2026-10-01T10:00:00Z', '2026-10-01T10:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO geocache (query, found, lat, lon, place, fetched) VALUES ('type:woonplaats|utrecht', 1, 52.09, 5.12, 'Utrecht', '2026-10-01T10:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ev, err := st.EventBySlug("oud")
	if err != nil || ev.TitleNL != "Oud" || ev.Precision != "" || ev.Signals != nil {
		t.Fatalf("old event after migration: %+v %v", ev, err)
	}
	if _, ok, err := st.Geo("type:woonplaats|utrecht"); ok || err != nil {
		t.Errorf("a cached result without precision should be looked up again: %v %v", ok, err)
	}
}

func TestEventRoundTrip(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	var ids []int64
	for i := range 2 {
		e := &model.Event{Slug: fmt.Sprint("e", i), TitleNL: "x", TitleEN: "x", Type: model.TypeBlokkade, Start: now, Created: now, Updated: now,
			Precision: model.PrecisionAdres, Signals: []string{model.SignalArrestaties, model.SignalWegblokkade}, Cancelled: true, Disputed: true, Campaign: "A12"}
		if err := st.SaveEvent(e); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, e.ID)
	}
	it := &model.RawItem{Source: "s", URL: "https://nos.nl/1", Title: "t", State: model.StateDone}
	if _, err := st.AddItem(it, now); err != nil {
		t.Fatal(err)
	}
	st.SetItemState(it.ID, model.StateDone, ids[0])
	cands, _ := st.ArchiveCandidates(5)
	if len(cands) != 1 {
		t.Fatalf("archive candidates %v", cands)
	}
	if err := st.SetArchive(it.ID, "https://web.archive.org/web/1/https://nos.nl/1"); err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceLinks(map[int64][]model.Link{ids[1]: {{EventID: ids[0], Kind: model.LinkSeries}}}); err != nil {
		t.Fatal(err)
	}
	evs, err := st.AllEvents()
	if err != nil || len(evs) != 2 {
		t.Fatal(err, len(evs))
	}
	a, b := evs[0], evs[1]
	if a.Precision != model.PrecisionAdres || len(a.Signals) != 2 || !a.Cancelled || !a.Disputed || a.Campaign != "A12" {
		t.Errorf("fields lost: %+v", a)
	}
	if len(a.Sources) != 1 || a.Sources[0].Archive == "" || a.Sources[0].Fetched.IsZero() {
		t.Errorf("sources %+v", a.Sources)
	}
	if len(b.Links) != 1 || b.Links[0].EventID != ids[0] {
		t.Errorf("links %+v", b.Links)
	}
	if cands, _ := st.ArchiveCandidates(5); len(cands) != 0 {
		t.Errorf("archived item offered again")
	}
}
