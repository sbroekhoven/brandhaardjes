package article

import (
	"errors"
	"strings"
	"testing"
	"time"
)

const page = `<!doctype html><html><head>
<title>Demonstratie op de Dam | Nieuws</title>
<meta property="og:title" content="Honderden demonstranten op de Dam">
<meta property="og:description" content="Op de Dam in Amsterdam demonstreerden zaterdag honderden mensen.">
<meta property="article:published_time" content="2026-11-08T17:45:00+01:00">
</head><body>
<nav><p>Menu met een heel lange regel die geen artikeltekst is maar wel lang genoeg</p></nav>
<article><h1>Honderden demonstranten</h1>
<p>Foto: ANP</p>
<p>Op de Dam in Amsterdam demonstreerden zaterdag honderden mensen.</p>
<p>De politie hield twee mensen aan nadat er vuurwerk werd afgestoken bij het Paleis.</p>
</article></body></html>`

func TestParse(t *testing.T) {
	it, err := Parse("https://example.nl/a", []byte(page))
	if err != nil {
		t.Fatal(err)
	}
	if it.Title != "Honderden demonstranten op de Dam" {
		t.Errorf("title %q", it.Title)
	}
	if !strings.Contains(it.Summary, "twee mensen aan") || strings.Contains(it.Summary, "Menu") || strings.Contains(it.Summary, "ANP") {
		t.Errorf("summary %q (article paragraphs only, no captions)", it.Summary)
	}
	if strings.Count(it.Summary, "honderden mensen") != 1 {
		t.Errorf("summary %q repeats the description", it.Summary)
	}
	if want := time.Date(2026, 11, 8, 16, 45, 0, 0, time.UTC); !it.Published.Equal(want) {
		t.Errorf("published %v", it.Published)
	}
}

func TestParseJSONLD(t *testing.T) {
	it, err := Parse("https://example.nl/b", []byte(`<html><head><title>Blokkade A12</title>
<script type="application/ld+json">{"@type":"NewsArticle","datePublished": "2026-11-09T10:00:00Z"}</script></head>
<body><main><p>Klimaatactivisten blokkeerden zaterdag opnieuw de A12 bij Den Haag.</p></main></body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	if it.Title != "Blokkade A12" || it.Published.IsZero() {
		t.Errorf("%+v", it)
	}
}

func TestParseCookieWall(t *testing.T) {
	_, err := Parse("https://example.nl/c", []byte(`<html><head><title>Privacy</title></head><body><button>Akkoord</button></body></html>`))
	if !errors.Is(err, ErrNoContent) {
		t.Errorf("err %v", err)
	}
}

func TestNormalize(t *testing.T) {
	for in, want := range map[string]string{
		" https://nos.nl/l/123?utm_source=x&utm_medium=y#top ":                 "https://nos.nl/l/123",
		"https://www.google.com/url?rct=j&url=https://www.at5.nl/a?id=1&ct=ga": "https://www.at5.nl/a?id=1",
	} {
		if got, err := Normalize(in); err != nil || got != want {
			t.Errorf("Normalize(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := Normalize("nos.nl/x"); err == nil {
		t.Error("a relative address must be refused")
	}
}
