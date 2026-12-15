// Package store keeps raw items, events and the geocoding cache in SQLite
package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/sbroekhoven/brandhaardjes/internal/model"
)

// ErrNotFound is returned when an event does not exist
var ErrNotFound = errors.New("not found")

// Store is the SQLite database
type Store struct {
	db *sql.DB
}

// migrations are applied in order; the index + 1 is the schema version
var migrations = []string{
	`CREATE TABLE raw_items (
		id         INTEGER PRIMARY KEY,
		source     TEXT NOT NULL,
		url        TEXT NOT NULL UNIQUE,
		title      TEXT NOT NULL,
		summary    TEXT NOT NULL DEFAULT '',
		published  TEXT NOT NULL DEFAULT '',
		fetched    TEXT NOT NULL,
		agenda     TEXT NOT NULL DEFAULT '',
		state      TEXT NOT NULL,
		attempts   INTEGER NOT NULL DEFAULT 0,
		event_id   INTEGER REFERENCES events(id) ON DELETE SET NULL
	);
	CREATE INDEX raw_items_state ON raw_items(state);
	CREATE INDEX raw_items_event ON raw_items(event_id);
	CREATE TABLE events (
		id         INTEGER PRIMARY KEY,
		slug       TEXT NOT NULL UNIQUE,
		title_nl   TEXT NOT NULL,
		title_en   TEXT NOT NULL,
		summary_nl TEXT NOT NULL DEFAULT '',
		summary_en TEXT NOT NULL DEFAULT '',
		type       TEXT NOT NULL,
		starts     TEXT NOT NULL,
		ends       TEXT NOT NULL DEFAULT '',
		all_day    INTEGER NOT NULL DEFAULT 0,
		place      TEXT NOT NULL DEFAULT '',
		location   TEXT NOT NULL DEFAULT '',
		gemeente   TEXT NOT NULL DEFAULT '',
		provincie  TEXT NOT NULL DEFAULT '',
		lat        REAL NOT NULL DEFAULT 0,
		lon        REAL NOT NULL DEFAULT 0,
		visitor    TEXT NOT NULL DEFAULT '',
		confidence REAL NOT NULL DEFAULT 0,
		hidden     INTEGER NOT NULL DEFAULT 0,
		created    TEXT NOT NULL,
		updated    TEXT NOT NULL
	);
	CREATE INDEX events_starts ON events(starts);
	CREATE TABLE geocache (
		query      TEXT PRIMARY KEY,
		found      INTEGER NOT NULL,
		lat        REAL NOT NULL DEFAULT 0,
		lon        REAL NOT NULL DEFAULT 0,
		place      TEXT NOT NULL DEFAULT '',
		gemeente   TEXT NOT NULL DEFAULT '',
		provincie  TEXT NOT NULL DEFAULT '',
		fetched    TEXT NOT NULL
	);
	CREATE TABLE runs (
		id         INTEGER PRIMARY KEY,
		started    TEXT NOT NULL,
		finished   TEXT NOT NULL DEFAULT '',
		summary    TEXT NOT NULL DEFAULT ''
	);`,
	`CREATE TABLE source_fetches (
		source     TEXT PRIMARY KEY,
		fetched    TEXT NOT NULL
	);`,
	// v0.2: assessment fields, location precision, archive links and links between events
	`ALTER TABLE events ADD COLUMN precision TEXT NOT NULL DEFAULT '';
	ALTER TABLE events ADD COLUMN signals TEXT NOT NULL DEFAULT '';
	ALTER TABLE events ADD COLUMN cancelled INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE events ADD COLUMN disputed INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE events ADD COLUMN campaign TEXT NOT NULL DEFAULT '';
	ALTER TABLE geocache ADD COLUMN precision TEXT NOT NULL DEFAULT '';
	ALTER TABLE raw_items ADD COLUMN archive TEXT NOT NULL DEFAULT '';
	ALTER TABLE raw_items ADD COLUMN archive_tried INTEGER NOT NULL DEFAULT 0;
	CREATE TABLE event_links (
		event_id   INTEGER NOT NULL REFERENCES events(id) ON DELETE CASCADE,
		related_id INTEGER NOT NULL REFERENCES events(id) ON DELETE CASCADE,
		kind       TEXT NOT NULL,
		PRIMARY KEY (event_id, related_id, kind)
	);
	CREATE INDEX event_links_related ON event_links(related_id);`,
}

// Open opens (and creates or migrates) the database at path
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return s, nil
}

// Close closes the database
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	var version int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if version > len(migrations) {
		return fmt.Errorf("database schema version %d is newer than this program (%d)", version, len(migrations))
	}
	for i := version; i < len(migrations); i++ {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func fmtTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func parseTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// AddItem stores a new raw item; it returns false when an item with the same URL already exists
func (s *Store) AddItem(it *model.RawItem, now time.Time) (bool, error) {
	agenda := ""
	if it.Agenda != nil {
		b, err := json.Marshal(it.Agenda)
		if err != nil {
			return false, err
		}
		agenda = string(b)
	}
	res, err := s.db.Exec(`INSERT INTO raw_items (source, url, title, summary, published, fetched, agenda, state)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(url) DO NOTHING`,
		it.Source, it.URL, it.Title, it.Summary, fmtTime(it.Published), fmtTime(now), agenda, it.State)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return false, nil
	}
	it.ID, _ = res.LastInsertId()
	return true, nil
}

// HasItem reports whether an item with url is stored
func (s *Store) HasItem(url string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM raw_items WHERE url = ?`, url).Scan(&n)
	return n > 0, err
}

// ItemByURL returns the stored item with url, or ErrNotFound
func (s *Store) ItemByURL(url string) (*model.RawItem, error) {
	it, err := scanItem(s.db.QueryRow(`SELECT `+itemColumns+` FROM raw_items WHERE url = ?`, url))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return it, err
}

// RequeueItem puts a skipped or failed item back in the queue for classification, with a fresh title
// and text; the source becomes source, since someone chose to add it
func (s *Store) RequeueItem(it *model.RawItem) error {
	_, err := s.db.Exec(`UPDATE raw_items SET source = ?, title = ?, summary = ?, published = ?, state = ?, attempts = 0, event_id = NULL
		WHERE id = ?`, it.Source, it.Title, it.Summary, fmtTime(it.Published), model.StatePending, it.ID)
	return err
}

const itemColumns = `id, source, url, title, summary, published, agenda, state, attempts, COALESCE(event_id, 0)`

func scanItem(sc interface{ Scan(...any) error }) (*model.RawItem, error) {
	var it model.RawItem
	var published, agenda string
	if err := sc.Scan(&it.ID, &it.Source, &it.URL, &it.Title, &it.Summary, &published, &agenda, &it.State, &it.Attempts, &it.EventID); err != nil {
		return nil, err
	}
	it.Published = parseTime(published)
	if agenda != "" {
		it.Agenda = &model.Agenda{}
		if err := json.Unmarshal([]byte(agenda), it.Agenda); err != nil {
			return nil, fmt.Errorf("item %d: agenda: %w", it.ID, err)
		}
	}
	return &it, nil
}

// PendingItems returns up to limit items waiting for classification, oldest first
func (s *Store) PendingItems(limit int) ([]*model.RawItem, error) {
	rows, err := s.db.Query(`SELECT `+itemColumns+` FROM raw_items WHERE state = ? ORDER BY attempts, id LIMIT ?`, model.StatePending, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []*model.RawItem
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

// SetItemState records the outcome for an item
func (s *Store) SetItemState(id int64, state string, eventID int64) error {
	var ev any
	if eventID != 0 {
		ev = eventID
	}
	_, err := s.db.Exec(`UPDATE raw_items SET state = ?, event_id = ? WHERE id = ?`, state, ev, id)
	return err
}

// FailItem counts a failed classification attempt and gives the item up after maxAttempts
func (s *Store) FailItem(id int64, maxAttempts int) error {
	_, err := s.db.Exec(`UPDATE raw_items SET attempts = attempts + 1,
		state = CASE WHEN attempts + 1 >= ? THEN ? ELSE state END WHERE id = ?`, maxAttempts, model.StateFailed, id)
	return err
}

// PruneSkipped removes skipped and failed items fetched before cutoff; they only exist to prevent re-classification
func (s *Store) PruneSkipped(cutoff time.Time) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM raw_items WHERE state IN (?, ?) AND fetched < ?`, model.StateSkipped, model.StateFailed, fmtTime(cutoff))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

const eventColumns = `id, slug, title_nl, title_en, summary_nl, summary_en, type, starts, ends, all_day, place, location,
	gemeente, provincie, lat, lon, visitor, confidence, hidden, created, updated, precision, signals, cancelled, disputed, campaign`

func scanEvent(sc interface{ Scan(...any) error }) (*model.Event, error) {
	var e model.Event
	var start, end, created, updated string
	var signals string
	var allDay, hidden, cancelled, disputed int
	if err := sc.Scan(&e.ID, &e.Slug, &e.TitleNL, &e.TitleEN, &e.SummaryNL, &e.SummaryEN, &e.Type, &start, &end, &allDay,
		&e.Place, &e.Location, &e.Gemeente, &e.Provincie, &e.Lat, &e.Lon, &e.Visitor, &e.Confidence, &hidden, &created, &updated,
		&e.Precision, &signals, &cancelled, &disputed, &e.Campaign); err != nil {
		return nil, err
	}
	e.Start, e.End, e.Created, e.Updated = parseTime(start), parseTime(end), parseTime(created), parseTime(updated)
	e.AllDay, e.Hidden, e.Cancelled, e.Disputed = allDay == 1, hidden == 1, cancelled == 1, disputed == 1
	if signals != "" {
		e.Signals = strings.Split(signals, ",")
	}
	return &e, nil
}

// SaveEvent inserts (ID 0) or updates an event
func (s *Store) SaveEvent(e *model.Event) error {
	args := []any{e.Slug, e.TitleNL, e.TitleEN, e.SummaryNL, e.SummaryEN, e.Type, fmtTime(e.Start), fmtTime(e.End), boolInt(e.AllDay),
		e.Place, e.Location, e.Gemeente, e.Provincie, e.Lat, e.Lon, e.Visitor, e.Confidence, boolInt(e.Hidden), fmtTime(e.Created), fmtTime(e.Updated),
		e.Precision, strings.Join(e.Signals, ","), boolInt(e.Cancelled), boolInt(e.Disputed), e.Campaign}
	if e.ID == 0 {
		res, err := s.db.Exec(`INSERT INTO events (slug, title_nl, title_en, summary_nl, summary_en, type, starts, ends, all_day, place, location,
			gemeente, provincie, lat, lon, visitor, confidence, hidden, created, updated, precision, signals, cancelled, disputed, campaign)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, args...)
		if err != nil {
			return err
		}
		e.ID, err = res.LastInsertId()
		return err
	}
	_, err := s.db.Exec(`UPDATE events SET slug = ?, title_nl = ?, title_en = ?, summary_nl = ?, summary_en = ?, type = ?, starts = ?, ends = ?,
		all_day = ?, place = ?, location = ?, gemeente = ?, provincie = ?, lat = ?, lon = ?, visitor = ?, confidence = ?, hidden = ?,
		created = ?, updated = ?, precision = ?, signals = ?, cancelled = ?, disputed = ?, campaign = ? WHERE id = ?`, append(args, e.ID)...)
	return err
}

// SlugExists reports whether an event already uses slug
func (s *Store) SlugExists(slug string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM events WHERE slug = ?`, slug).Scan(&n)
	return n > 0, err
}

// EventBySlug returns one event, without sources
func (s *Store) EventBySlug(slug string) (*model.Event, error) {
	e, err := scanEvent(s.db.QueryRow(`SELECT `+eventColumns+` FROM events WHERE slug = ?`, slug))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return e, err
}

// EventByID returns one event, without sources
func (s *Store) EventByID(id int64) (*model.Event, error) {
	e, err := scanEvent(s.db.QueryRow(`SELECT `+eventColumns+` FROM events WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return e, err
}

// EventsBetween returns the visible and hidden events starting in [from, to), without sources
func (s *Store) EventsBetween(from, to time.Time) ([]*model.Event, error) {
	return s.queryEvents(`SELECT `+eventColumns+` FROM events WHERE starts >= ? AND starts < ? ORDER BY starts, id`, fmtTime(from), fmtTime(to))
}

// AllEvents returns every event with its sources, ordered by start
func (s *Store) AllEvents() ([]*model.Event, error) {
	events, err := s.queryEvents(`SELECT ` + eventColumns + ` FROM events ORDER BY starts, id`)
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]*model.Event, len(events))
	for _, e := range events {
		byID[e.ID] = e
	}
	rows, err := s.db.Query(`SELECT event_id, source, url, title, published, fetched, archive FROM raw_items WHERE event_id IS NOT NULL ORDER BY published, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var ref model.SourceRef
		var published, fetched string
		if err := rows.Scan(&id, &ref.Name, &ref.URL, &ref.Title, &published, &fetched, &ref.Archive); err != nil {
			return nil, err
		}
		ref.Published, ref.Fetched = parseTime(published), parseTime(fetched)
		if e := byID[id]; e != nil {
			e.Sources = append(e.Sources, ref)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	links, err := s.db.Query(`SELECT event_id, related_id, kind FROM event_links ORDER BY event_id, kind, related_id`)
	if err != nil {
		return nil, err
	}
	defer links.Close()
	for links.Next() {
		var id int64
		var l model.Link
		if err := links.Scan(&id, &l.EventID, &l.Kind); err != nil {
			return nil, err
		}
		if e := byID[id]; e != nil {
			e.Links = append(e.Links, l)
		}
	}
	return events, links.Err()
}

func (s *Store) queryEvents(query string, args ...any) ([]*model.Event, error) {
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []*model.Event
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, rows.Err()
}

// SetHidden hides or shows an event on the site
func (s *Store) SetHidden(slug string, hidden bool, now time.Time) error {
	res, err := s.db.Exec(`UPDATE events SET hidden = ?, updated = ? WHERE slug = ?`, boolInt(hidden), fmtTime(now), slug)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// GeoResult is a cached geocoding answer
type GeoResult struct {
	Found     bool
	Lat, Lon  float64
	Place     string // woonplaats
	Gemeente  string
	Provincie string
	Precision string // model.Precision*
}

// Geo returns a cached geocoding result for query
func (s *Store) Geo(query string) (*GeoResult, bool, error) {
	var g GeoResult
	var found int
	err := s.db.QueryRow(`SELECT found, lat, lon, place, gemeente, provincie, precision FROM geocache WHERE query = ?`, strings.ToLower(query)).
		Scan(&found, &g.Lat, &g.Lon, &g.Place, &g.Gemeente, &g.Provincie, &g.Precision)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	g.Found = found == 1
	if g.Found && g.Precision == "" {
		return nil, false, nil // cached before v0.2: look it up again to learn the precision
	}
	return &g, true, nil
}

// PutGeo caches a geocoding result
func (s *Store) PutGeo(query string, g *GeoResult, now time.Time) error {
	_, err := s.db.Exec(`INSERT OR REPLACE INTO geocache (query, found, lat, lon, place, gemeente, provincie, precision, fetched) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		strings.ToLower(query), boolInt(g.Found), g.Lat, g.Lon, g.Place, g.Gemeente, g.Provincie, g.Precision, fmtTime(now))
	return err
}

// ReplaceLinks stores the complete set of links between events, replacing what was there
func (s *Store) ReplaceLinks(links map[int64][]model.Link) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM event_links`); err != nil {
		return err
	}
	for id, ls := range links {
		for _, l := range ls {
			if _, err := tx.Exec(`INSERT OR IGNORE INTO event_links (event_id, related_id, kind) VALUES (?, ?, ?)`, id, l.EventID, l.Kind); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// ArchiveCandidate is a source of an event that has no archive snapshot yet
type ArchiveCandidate struct {
	ItemID int64
	URL    string
}

// ArchiveCandidates returns up to limit items of events that were never sent to the archive, newest first
func (s *Store) ArchiveCandidates(limit int) ([]ArchiveCandidate, error) {
	rows, err := s.db.Query(`SELECT id, url FROM raw_items WHERE event_id IS NOT NULL AND archive = '' AND archive_tried = 0
		ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ArchiveCandidate
	for rows.Next() {
		var c ArchiveCandidate
		if err := rows.Scan(&c.ItemID, &c.URL); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SetArchive records the outcome of an archive request; archive is "" when it failed
func (s *Store) SetArchive(itemID int64, archive string) error {
	_, err := s.db.Exec(`UPDATE raw_items SET archive = ?, archive_tried = 1 WHERE id = ?`, archive, itemID)
	return err
}

// LastFetch returns when a source was last fetched successfully
func (s *Store) LastFetch(source string) (time.Time, error) {
	var t string
	err := s.db.QueryRow(`SELECT fetched FROM source_fetches WHERE source = ?`, source).Scan(&t)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil
	}
	return parseTime(t), err
}

// SetLastFetch records a successful fetch of a source
func (s *Store) SetLastFetch(source string, now time.Time) error {
	_, err := s.db.Exec(`INSERT OR REPLACE INTO source_fetches (source, fetched) VALUES (?, ?)`, source, fmtTime(now))
	return err
}

// StartRun records the start of a run
func (s *Store) StartRun(now time.Time) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO runs (started) VALUES (?)`, fmtTime(now))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// FinishRun records the end and summary of a run
func (s *Store) FinishRun(id int64, now time.Time, summary any) error {
	b, err := json.Marshal(summary)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`UPDATE runs SET finished = ?, summary = ? WHERE id = ?`, fmtTime(now), string(b), id)
	return err
}

// Status are totals for the status command
type Status struct {
	Items     map[string]int // per state
	Sources   map[string]int // items per source
	Events    int
	Hidden    int
	Upcoming  int
	LastRun   time.Time
	LastRunOK string // summary JSON of the last finished run
}

// Status returns totals
func (s *Store) Status(now time.Time) (*Status, error) {
	st := &Status{Items: map[string]int{}, Sources: map[string]int{}}
	for query, m := range map[string]map[string]int{
		`SELECT state, COUNT(*) FROM raw_items GROUP BY state`:   st.Items,
		`SELECT source, COUNT(*) FROM raw_items GROUP BY source`: st.Sources,
	} {
		rows, err := s.db.Query(query)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var k string
			var n int
			if err := rows.Scan(&k, &n); err != nil {
				rows.Close()
				return nil, err
			}
			m[k] = n
		}
		rows.Close()
	}
	if err := s.db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(hidden), 0), COALESCE(SUM(CASE WHEN starts >= ? AND hidden = 0 THEN 1 ELSE 0 END), 0) FROM events`,
		fmtTime(now)).Scan(&st.Events, &st.Hidden, &st.Upcoming); err != nil {
		return nil, err
	}
	var started string
	err := s.db.QueryRow(`SELECT started, summary FROM runs WHERE finished != '' ORDER BY id DESC LIMIT 1`).Scan(&started, &st.LastRunOK)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	st.LastRun = parseTime(started)
	return st, nil
}
