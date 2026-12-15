// Package config loads and validates the brandhaardjes YAML configuration
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// SearchPaths are tried in order when no -config is given
var SearchPaths = []string{"brandhaardjes.yaml", "/etc/brandhaardjes/brandhaardjes.yaml"}

// Config is the brandhaardjes configuration
type Config struct {
	Database  string            `yaml:"database"`
	EventsDir string            `yaml:"events_dir"` // where content/events and static/data are written
	UserAgent string            `yaml:"user_agent"`
	Timeout   time.Duration     `yaml:"timeout"` // per HTTP request
	Publish   Publish           `yaml:"publish"`
	Claude    Claude            `yaml:"claude"`
	Brave     Brave             `yaml:"brave"`
	Keywords  []string          `yaml:"keywords"` // news items must mention one of these to be classified
	Sources   []Source          `yaml:"sources"`
	Domains   map[string]Rating `yaml:"domains"` // ratings of news sites, for sources that link to many sites
	// BlockedDomains are sites whose articles are never used, with all their subdomains
	BlockedDomains []string  `yaml:"blocked_domains"`
	Archive        Archive   `yaml:"archive"`
	Retention      Retention `yaml:"retention"`
}

// Archive asks the Wayback Machine to keep a copy of the news articles events are based on
type Archive struct {
	Enabled bool `yaml:"enabled"`
	PerRun  int  `yaml:"per_run"` // requests per run; the Wayback Machine allows only a few per minute
}

// Rating is how far a source can be trusted, in the Admiralty system
type Rating struct {
	Reliability string `yaml:"reliability"` // A (completely reliable) to F (cannot be judged)
	Evidence    string `yaml:"evidence"`    // official, news, agenda or search
}

// UnmarshalYAML also accepts a bare grade: "nos.nl: B"
func (r *Rating) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		r.Reliability = n.Value
		return nil
	}
	type plain Rating
	return n.Decode((*plain)(r))
}

// Grades and evidence types for Rating
var (
	Grades        = []string{"A", "B", "C", "D", "E", "F"}
	EvidenceTypes = []string{"official", "news", "agenda", "search"}
)

// DefaultRating is the rating of a source type when the configuration gives none
func DefaultRating(sourceType string) Rating {
	switch sourceType {
	case "bekendmakingen":
		return Rating{"A", "official"}
	case "rss":
		return Rating{"C", "news"}
	case "brave":
		return Rating{"F", "search"}
	}
	return Rating{"C", "agenda"}
}

func (r Rating) validate(where string) error {
	if !contains(Grades, r.Reliability) {
		return fmt.Errorf("%s: reliability %q must be one of %s", where, r.Reliability, strings.Join(Grades, ", "))
	}
	if !contains(EvidenceTypes, r.Evidence) {
		return fmt.Errorf("%s: evidence %q must be one of %s", where, r.Evidence, strings.Join(EvidenceTypes, ", "))
	}
	return nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// Publish commits the export to a branch of the site repository and pushes it, so the site is rebuilt
type Publish struct {
	Enabled  bool     `yaml:"enabled"`
	Remote   string   `yaml:"remote"`
	Branch   string   `yaml:"branch"`
	Author   string   `yaml:"author"` // "Name <email>"
	Dispatch Dispatch `yaml:"dispatch"`
}

// Dispatch optionally starts a GitHub Actions workflow after a push. It is only needed when a push
// does not start the site build by itself, for example when the export goes to a branch without the
// workflow. Leave repo empty to switch it off.
type Dispatch struct {
	Repo     string `yaml:"repo"`      // owner/name
	Workflow string `yaml:"workflow"`  // file name in .github/workflows
	Ref      string `yaml:"ref"`       // branch with the workflow
	TokenEnv string `yaml:"token_env"` // environment variable with a token that may run workflows
}

// Claude configures the headless Claude Code call that reads news items
type Claude struct {
	Enabled  bool          `yaml:"enabled"`
	Path     string        `yaml:"path"`
	Model    string        `yaml:"model"`
	Timeout  time.Duration `yaml:"timeout"`   // per call
	Batch    int           `yaml:"batch"`     // items per call
	MaxCalls int           `yaml:"max_calls"` // calls per run
}

// Brave configures the Brave Search API
type Brave struct {
	APIKeyEnv string `yaml:"api_key_env"` // name of the environment variable holding the key
}

// Source is one place items are collected from
type Source struct {
	Name      string        `yaml:"name"`
	Type      string        `yaml:"type"` // rss, brave, rightsforum, watkanikdoen
	URL       string        `yaml:"url"`
	Query     string        `yaml:"query"`     // brave only
	Freshness string        `yaml:"freshness"` // brave only: pd, pw, pm
	Interval  time.Duration `yaml:"interval"`  // fetch at most this often, e.g. 3h for a paid API; 0 means every run
	Disabled  bool          `yaml:"disabled"`
	// Reliability and Evidence rate the source; left out, they follow the type (see DefaultRating).
	// For feeds that link to many sites, such as Google Alerts, the domains list rates per site.
	Reliability string `yaml:"reliability"`
	Evidence    string `yaml:"evidence"`
}

// Rating returns the source's rating
func (s Source) Rating() Rating { return Rating{s.Reliability, s.Evidence} }

// Retention controls what is cleaned up
type Retention struct {
	SkippedItems time.Duration `yaml:"skipped_items"` // raw items that were not events
	MaxAttempts  int           `yaml:"max_attempts"`  // classification attempts before an item is given up
}

// SourceTypes are the supported source types
var SourceTypes = []string{"rss", "brave", "rightsforum", "watkanikdoen", "activismeagenda", "bekendmakingen"}

// DefaultKeywords are used when keywords is left out. Matching is case-insensitive at the start of a word.
var DefaultKeywords = []string{
	"demonstr", "betoging", "protest", "manifestatie", "mars ", "optocht", "wake ", "stille tocht",
	"rellen", "relschop", "ongeregeldhed", "onrust", "mobiele eenheid", "me ingezet", "me-", "noodbevel", "noodverordening",
	"veiligheidsrisicogebied", "blokkade", "blokkeer", "blokkeren", "bezetting", "bezet ", "bezetten", "sit-in", "kraakpand",
	"staking", "staken", "actiegroep", "actievoerder", "activist", "extinction rebellion", "boerenprotest", "trekkers",
	"staatsbezoek", "officieel bezoek", "werkbezoek", "bezoekt nederland", "bezoek aan nederland", "president",
	"premier van", "koning van", "koningin van", "kroonprins", "minister-president van",
	"aanhoudingen", "aangehouden demonstranten", "arrestaties", "opgepakt",
	// English, for DutchNews.nl and NL Times ("demonstr", "protest" and "activist" already match)
	"riot", "unrest", "clashes", "blockade", "state visit", "squatters", "riot police",
}

// Defaults are used for settings that are left out
var Defaults = Config{
	UserAgent: "brandhaardjes/1.0 (+https://brandhaardjes.nl/over/)",
	Timeout:   30 * time.Second,
	Publish: Publish{Remote: "origin", Branch: "main", Author: "brandhaardjes <noreply@brandhaardjes.nl>",
		Dispatch: Dispatch{Workflow: "pages.yml", Ref: "main", TokenEnv: "GITHUB_TOKEN"}},
	Claude:    Claude{Enabled: true, Path: "claude", Model: "haiku", Timeout: 5 * time.Minute, Batch: 10, MaxCalls: 6},
	Brave:     Brave{APIKeyEnv: "BRAVE_API_KEY"},
	Archive:   Archive{PerRun: 5},
	Retention: Retention{SkippedItems: 30 * 24 * time.Hour, MaxAttempts: 3},
}

// Find returns the config file to use: the given path, or the first of SearchPaths that exists
func Find(path string) (string, error) {
	if path != "" {
		return path, nil
	}
	for _, p := range SearchPaths {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("no configuration file found; use -config or create one of %s", strings.Join(SearchPaths, ", "))
}

// Load reads, completes and validates a configuration file
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(path, data)
}

// Parse decodes and validates configuration data; name is used in error messages
func Parse(name string, data []byte) (*Config, error) {
	cfg := Defaults
	dec := yaml.NewDecoder(strings.NewReader(string(data)))
	dec.KnownFields(true) // a typo in a setting name is an error, not silently ignored
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return &cfg, nil
}

// Validate checks the settings and makes paths absolute
func (c *Config) Validate() error {
	var errs []error
	for name, p := range map[string]*string{"database": &c.Database, "events_dir": &c.EventsDir} {
		if *p == "" {
			errs = append(errs, fmt.Errorf("%s is required", name))
			continue
		}
		abs, err := filepath.Abs(*p)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
			continue
		}
		*p = abs
	}
	if c.Timeout <= 0 || c.Claude.Timeout <= 0 {
		errs = append(errs, errors.New("timeout and claude.timeout must be positive, e.g. 30s"))
	}
	if c.Claude.Batch < 1 || c.Claude.MaxCalls < 0 || c.Retention.MaxAttempts < 1 {
		errs = append(errs, errors.New("claude.batch and retention.max_attempts must be at least 1, claude.max_calls at least 0"))
	}
	if c.Publish.Enabled && (c.Publish.Remote == "" || c.Publish.Branch == "") {
		errs = append(errs, errors.New("publish.remote and publish.branch are required when publish is enabled"))
	}
	if d := c.Publish.Dispatch; d.Repo != "" && (strings.Count(d.Repo, "/") != 1 || d.Workflow == "" || d.Ref == "" || d.TokenEnv == "") {
		errs = append(errs, errors.New("publish.dispatch needs repo (owner/name), workflow, ref and token_env"))
	}
	if len(c.Keywords) == 0 {
		c.Keywords = DefaultKeywords
	}
	for i := range c.Keywords {
		c.Keywords[i] = strings.ToLower(c.Keywords[i])
	}
	names := map[string]bool{}
	for i := range c.Sources {
		s := &c.Sources[i]
		where := fmt.Sprintf("sources[%d]", i)
		def := DefaultRating(s.Type)
		if s.Reliability == "" {
			s.Reliability = def.Reliability
		}
		if s.Evidence == "" {
			s.Evidence = def.Evidence
		}
		if err := s.Rating().validate(fmt.Sprintf("%s (%s)", where, s.Name)); err != nil {
			errs = append(errs, err)
		}
		if s.Name == "" {
			errs = append(errs, fmt.Errorf("%s: name is required", where))
		} else if names[s.Name] {
			errs = append(errs, fmt.Errorf("%s: duplicate name %q", where, s.Name))
		}
		names[s.Name] = true
		switch s.Type {
		case "rss":
			if !validURL(s.URL) {
				errs = append(errs, fmt.Errorf("%s (%s): url must be an absolute http(s) address", where, s.Name))
			}
		case "brave":
			if s.Query == "" {
				errs = append(errs, fmt.Errorf("%s (%s): query is required", where, s.Name))
			}
		case "bekendmakingen":
		case "rightsforum", "watkanikdoen", "activismeagenda":
			if s.URL != "" && !validURL(s.URL) {
				errs = append(errs, fmt.Errorf("%s (%s): url must be an absolute http(s) address", where, s.Name))
			}
		default:
			errs = append(errs, fmt.Errorf("%s (%s): type %q must be one of %s", where, s.Name, s.Type, strings.Join(SourceTypes, ", ")))
		}
	}
	domains := make(map[string]Rating, len(c.Domains))
	for host, r := range c.Domains {
		host = strings.TrimPrefix(strings.ToLower(host), "www.")
		if r.Evidence == "" {
			r.Evidence = "news"
		}
		if err := r.validate("domains." + host); err != nil {
			errs = append(errs, err)
		}
		domains[host] = r
	}
	c.Domains = domains
	for i, d := range c.BlockedDomains {
		d = strings.TrimSuffix(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(d)), "www."), ".")
		if d == "" || strings.ContainsAny(d, "/: ") {
			errs = append(errs, fmt.Errorf("blocked_domains[%d]: give a bare domain like news-pravda.com", i))
		}
		c.BlockedDomains[i] = d
	}
	if c.Archive.PerRun < 0 {
		errs = append(errs, errors.New("archive.per_run must be at least 0"))
	}
	return errors.Join(errs...)
}

// Blocked reports whether rawURL is on one of the blocked domains or a subdomain of one
func (c *Config) Blocked(rawURL string) bool {
	if len(c.BlockedDomains) == 0 {
		return false
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	for _, d := range c.BlockedDomains {
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}

func validURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}
