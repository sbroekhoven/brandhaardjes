// Package assess grades events the way intelligence analysts do: how reliable the sources are, how well
// the event is corroborated (the Admiralty code, e.g. "B2") and how much public disruption it brings.
// Every grade follows from fixed rules on the sources and on facts the sources state; the methode page
// on the site explains the same rules.
package assess

import (
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"

	"github.com/sbroekhoven/brandhaardjes/internal/config"
	"github.com/sbroekhoven/brandhaardjes/internal/model"
)

// Credibility grades, 1 (confirmed) to 6 (cannot be judged)
const (
	Confirmed  = 1
	Probable   = 2
	Possible   = 3
	Doubtful   = 4
	Improbable = 5
	Unknown    = 6
)

// Disruption levels
const (
	Low    = "laag"
	Medium = "midden"
	High   = "hoog"
)

// Basis of the disruption level
const (
	Expected = "verwacht" // only announcements: what is planned
	Reported = "gemeld"   // a source reported on it after it started
)

// Rater knows the rating of every configured source and news site
type Rater struct {
	sources map[string]config.Rating
	domains map[string]config.Rating
}

// NewRater returns a rater for the configured sources and domains
func NewRater(cfg *config.Config) *Rater {
	r := &Rater{sources: map[string]config.Rating{}, domains: cfg.Domains}
	for _, s := range cfg.Sources {
		r.sources[s.Name] = s.Rating()
	}
	if _, ok := r.sources[model.SourceManual]; !ok {
		// An article added by hand counts for its site when the site is rated in domains; otherwise
		// nothing is known about how reliable it is
		r.sources[model.SourceManual] = config.Rating{Reliability: "F", Evidence: "news"}
	}
	return r
}

// Rate returns the rating of one source of an event. A rated news site wins over the rating of the
// feed it came through, so a NOS article found by Brave counts as NOS.
func (r *Rater) Rate(ref model.SourceRef) config.Rating {
	if host := Host(ref.URL); host != "" {
		for h := host; h != ""; h = parent(h) {
			if d, ok := r.domains[h]; ok {
				return d
			}
		}
	}
	if s, ok := r.sources[ref.Name]; ok {
		return s
	}
	return config.Rating{Reliability: "F", Evidence: "search"} // a source that is no longer configured
}

// Host returns the host of u without "www."
func Host(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(p.Hostname()), "www.")
}

func parent(host string) string {
	if i := strings.IndexByte(host, '.'); i >= 0 && strings.Contains(host[i+1:], ".") {
		return host[i+1:]
	}
	return ""
}

// Organisation returns the registrable domain of u, e.g. "nos.nl" for "https://app.nos.nl/x": reports on
// one domain come from one organisation and corroborate nothing
func Organisation(u string) string {
	host := Host(u)
	if host == "" {
		return ""
	}
	if d, err := publicsuffix.EffectiveTLDPlusOne(host); err == nil {
		return d
	}
	return host
}

// Independent counts the sources from different organisations
func Independent(refs []model.SourceRef) int {
	seen := map[string]bool{}
	for _, s := range refs {
		if o := Organisation(s.URL); o != "" {
			seen[o] = true
		}
	}
	return len(seen)
}

// Assessment is the grading of one event
type Assessment struct {
	Reliability string // best grade among the sources, A to F
	Credibility int    // 1 to 6
	Independent int    // sources from different organisations
	Disruption  string // laag, midden, hoog
	Basis       string // verwacht or gemeld
}

// Code is the Admiralty code, e.g. "B2"
func (a Assessment) Code() string { return a.Reliability + string(rune('0'+a.Credibility)) }

// Assess grades an event. The result only depends on the event and the ratings, not on the time, so an
// unchanged database exports unchanged files; the site works out whether an event is upcoming or over.
func (r *Rater) Assess(e *model.Event) Assessment {
	a := Assessment{Reliability: "F", Independent: Independent(e.Sources), Disruption: Disruption(e.Type, e.Signals)}
	ratings := make([]config.Rating, len(e.Sources))
	for i, s := range e.Sources {
		ratings[i] = r.Rate(s)
		if ratings[i].Reliability < a.Reliability {
			a.Reliability = ratings[i].Reliability
		}
	}
	a.Credibility = Credibility(ratings, a.Independent, e.Confidence, e.Disputed)
	a.Basis = Expected
	for i, s := range e.Sources {
		// An agenda only announces; a report needs a news, official or search source dated after the start
		if ratings[i].Evidence == "agenda" {
			continue
		}
		if when := orZero(s.Published, s.Fetched); !when.IsZero() && !when.Before(e.Start) {
			a.Basis = Reported
		}
	}
	return a
}

func orZero(a, b time.Time) time.Time {
	if !a.IsZero() {
		return a
	}
	return b
}

// Credibility grades how well an event is confirmed by its sources:
//
//	1 confirmed      an official source and another independent one, or three independent sources with one rated A or B
//	2 probably true  two independent sources, or one news or official source rated A or B
//	3 possibly true  one source rated C, such as a protest agenda
//	4 doubtful       only sources rated D or E, or a single source the classifier was unsure about
//	5 improbable     the sources contradict each other
//	6 cannot judge   only sources that cannot be rated
func Credibility(ratings []config.Rating, independent int, confidence float64, disputed bool) int {
	if len(ratings) == 0 {
		return Unknown
	}
	if disputed {
		return Improbable
	}
	var official, strong bool
	best := "F"
	for _, r := range ratings {
		if r.Reliability < best {
			best = r.Reliability
		}
		official = official || r.Evidence == "official"
		strong = strong || ((r.Reliability == "A" || r.Reliability == "B") && (r.Evidence == "news" || r.Evidence == "official"))
	}
	var c int
	switch {
	case official && independent >= 2, independent >= 3 && best <= "B":
		c = Confirmed
	case independent >= 2, strong:
		c = Probable
	case best <= "C":
		c = Possible
	case best <= "E":
		c = Doubtful
	default:
		c = Unknown
	}
	if independent < 2 && confidence > 0 && confidence < 0.5 && c < Doubtful {
		c = Doubtful
	}
	return c
}

// Disruption is the public disruption level: a base per event type, raised by what the sources state.
// It never depends on the cause of a protest or on who organises it.
func Disruption(eventType string, signals []string) string {
	level := Low
	switch eventType {
	case model.TypeOptocht, model.TypeBlokkade, model.TypeBezetting, model.TypeStaking:
		level = Medium
	case model.TypeRellen:
		level = High
	}
	for _, s := range signals {
		switch s {
		case model.SignalGeweld, model.SignalVernieling, model.SignalNoodverordening:
			level = High
		case model.SignalArrestaties, model.SignalMEInzet, model.SignalWegblokkade, model.SignalOntruiming, model.SignalGroteOpkomst:
			if level == Low {
				level = Medium
			}
		}
	}
	return level
}
