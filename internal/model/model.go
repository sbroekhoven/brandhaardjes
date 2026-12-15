// Package model holds the types shared by the collector, the store and the export
package model

import "time"

// Event types, also used as taxonomy terms on the site
const (
	TypeDemonstratie = "demonstratie"
	TypeOptocht      = "optocht" // a moving demonstration, a march
	TypeRellen       = "rellen"
	TypeBlokkade     = "blokkade"
	TypeBezetting    = "bezetting"
	TypeStaking      = "staking"
	TypeBezoek       = "bezoek" // visit by a prominent foreign person
	TypeHerdenking   = "herdenking"
	TypeOverig       = "overig"
)

// Types lists every event type in display order
var Types = []string{TypeDemonstratie, TypeOptocht, TypeRellen, TypeBlokkade, TypeBezetting, TypeStaking, TypeBezoek, TypeHerdenking, TypeOverig}

// ValidType reports whether t is one of Types
func ValidType(t string) bool {
	for _, x := range Types {
		if x == t {
			return true
		}
	}
	return false
}

// Raw item states
const (
	StateSkipped = "skipped" // no keyword matched, or the classifier said it is not an event
	StatePending = "pending" // waiting for classification
	StateDone    = "done"    // turned into (or merged with) an event
	StateFailed  = "failed"  // gave up after too many attempts
)

// SourceManual is the source name of items someone added by hand with the add command
const SourceManual = "handmatig"

// Agenda is the structured data an agenda source already knows about an item
type Agenda struct {
	Start     time.Time `json:"start"`
	End       time.Time `json:"end,omitzero"`
	AllDay    bool      `json:"all_day,omitempty"` // no time known
	Place     string    `json:"place,omitempty"`   // town
	Location  string    `json:"location,omitempty"`
	Organizer string    `json:"organizer,omitempty"`
	Lat       float64   `json:"lat,omitempty"`
	Lon       float64   `json:"lon,omitempty"`
	Category  string    `json:"category,omitempty"` // the source's own category, a hint for the type
}

// RawItem is one item as a source delivered it
type RawItem struct {
	ID        int64
	Source    string // configured source name
	URL       string // unique key
	Title     string
	Summary   string // plain text
	Published time.Time
	Agenda    *Agenda // set by agenda sources
	State     string
	Attempts  int
	EventID   int64
}

// Event is one thing that happened or will happen somewhere in the Netherlands
type Event struct {
	ID         int64
	Slug       string
	TitleNL    string
	TitleEN    string
	SummaryNL  string
	SummaryEN  string
	Type       string
	Start      time.Time
	End        time.Time // zero when unknown
	AllDay     bool
	Place      string // as written in the source
	Location   string // address or spot, when known
	Gemeente   string
	Provincie  string
	Lat, Lon   float64
	Visitor    string // for TypeBezoek: who visits
	Precision  string // how exact Lat/Lon are, one of the Precision constants; "" for old events
	Signals    []string
	Cancelled  bool
	Disputed   bool   // reports contradict each other, e.g. cancelled and also reported as happening
	Campaign   string // campaign name or hashtag as written in a source
	Confidence float64
	Hidden     bool
	Created    time.Time
	Updated    time.Time
	Sources    []SourceRef
	Links      []Link // to distinct but related events
}

// Kinds of links between events
const (
	LinkSeries   = "reeks"             // the same event repeated at the same place on other days
	LinkCampaign = "campagne"          // the same action around the same day in other places
	LinkCounter  = "tegendemonstratie" // a counter-protest the same day in the same municipality
	LinkEscalate = "escalatie"         // riots within a day after a demonstration in the same municipality
)

// Link points from one event to a related one
type Link struct {
	EventID int64  `json:"event_id"`
	Kind    string `json:"kind"`
}

// SourceRef is a link to an item an event was built from
type SourceRef struct {
	Name      string    `json:"name"`
	URL       string    `json:"url"`
	Title     string    `json:"title"`
	Published time.Time `json:"published"`
	Fetched   time.Time `json:"fetched"`
	Archive   string    `json:"archive,omitempty"` // Wayback Machine snapshot
}

// Location precision, from most to least exact
const (
	PrecisionExact    = "exact"    // coordinates given by the source
	PrecisionAdres    = "adres"    // geocoded address, street or postcode
	PrecisionPlaats   = "plaats"   // centre of the town
	PrecisionGemeente = "gemeente" // centre of the municipality
)

// PrecisionRank orders precisions; a lower rank is more exact, unknown is last
func PrecisionRank(p string) int {
	switch p {
	case PrecisionExact:
		return 0
	case PrecisionAdres:
		return 1
	case PrecisionPlaats:
		return 2
	case PrecisionGemeente:
		return 3
	}
	return 4
}

// Disruption signals: things a source states about an event, never inferred from its cause
const (
	SignalGeweld            = "geweld"
	SignalVernieling        = "vernieling"
	SignalArrestaties       = "arrestaties"
	SignalMEInzet           = "me_inzet"
	SignalNoodverordening   = "noodverordening" // also noodbevel and veiligheidsrisicogebied
	SignalWegblokkade       = "wegblokkade"
	SignalVerkeershinder    = "verkeershinder"
	SignalOntruiming        = "ontruiming"
	SignalGroteOpkomst      = "grote_opkomst" // more than about 1000 people
	SignalTegendemonstratie = "tegendemonstratie"
)

// Signals lists every disruption signal
var Signals = []string{SignalGeweld, SignalVernieling, SignalArrestaties, SignalMEInzet, SignalNoodverordening, SignalWegblokkade,
	SignalVerkeershinder, SignalOntruiming, SignalGroteOpkomst, SignalTegendemonstratie}

// ValidSignal reports whether s is one of Signals
func ValidSignal(s string) bool {
	for _, x := range Signals {
		if x == s {
			return true
		}
	}
	return false
}

// Located reports whether the event has coordinates
func (e *Event) Located() bool { return e.Lat != 0 || e.Lon != 0 }
