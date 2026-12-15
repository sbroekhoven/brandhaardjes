package config

import (
	"os"
	"strings"
	"testing"
)

func TestExampleConfig(t *testing.T) {
	for _, f := range []string{"../../deploy/brandhaardjes.example.yaml", "../../deploy/brandhaardjes.dev.yaml"} {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := Parse(f, data)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if len(cfg.Sources) == 0 || len(cfg.Keywords) == 0 {
			t.Errorf("%s: no sources or keywords", f)
		}
	}
}

func TestValidate(t *testing.T) {
	for name, tc := range map[string]struct{ yaml, want string }{
		"typo":        {"database: x\nevents_dir: y\ndatabse: z\n", "field databse not found"},
		"required":    {"events_dir: y\n", "database is required"},
		"source type": {"database: x\nevents_dir: y\nsources:\n  - {name: a, type: ftp}\n", `type "ftp" must be one of`},
		"rss url":     {"database: x\nevents_dir: y\nsources:\n  - {name: a, type: rss, url: feed.xml}\n", "url must be an absolute"},
		"brave query": {"database: x\nevents_dir: y\nsources:\n  - {name: a, type: brave}\n", "query is required"},
		"duplicate":   {"database: x\nevents_dir: y\nsources:\n  - {name: a, type: rightsforum}\n  - {name: a, type: watkanikdoen}\n", "duplicate name"},
		"publish":     {"database: x\nevents_dir: y\npublish: {enabled: true, branch: \"\"}\n", "publish.remote and publish.branch"},
		"blocked url": {"database: x\nevents_dir: y\nblocked_domains: [\"https://x.com/\"]\n", "blocked_domains[0]: give a bare domain"},
	} {
		_, err := Parse(name, []byte(tc.yaml))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want an error containing %q", name, err, tc.want)
		}
	}
}

func TestBlocked(t *testing.T) {
	cfg, err := Parse("test", []byte("database: x\nevents_dir: y\nblocked_domains: [WWW.News-Pravda.com, evil.example.]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BlockedDomains[0] != "news-pravda.com" || cfg.BlockedDomains[1] != "evil.example" {
		t.Errorf("normalised: %q", cfg.BlockedDomains)
	}
	for u, want := range map[string]bool{
		"https://news-pravda.com/a":            true,
		"https://dutch.news-pravda.com/x/2026": true,
		"https://www.news-pravda.com/":         true,
		"http://DUTCH.News-Pravda.com:8080/":   true,
		"https://evil.example/":                true,
		"https://notnews-pravda.com/":          false,
		"https://news-pravda.com.nl/":          false,
		"https://nos.nl/artikel/1":             false,
		"not a url":                            false,
	} {
		if got := cfg.Blocked(u); got != want {
			t.Errorf("Blocked(%q) = %v, want %v", u, got, want)
		}
	}
}
