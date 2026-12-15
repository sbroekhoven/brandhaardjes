package rss

import "testing"

const googleAlert = `<?xml version="1.0" encoding="utf-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <title>Google Alert - demonstratie</title>
  <entry>
    <id>tag:google.com,2013:googlealerts/feed:1</id>
    <title type="html">&lt;b&gt;Demonstratie&lt;/b&gt; op het Malieveld</title>
    <link href="https://www.google.com/url?rct=j&amp;sa=t&amp;url=https://example.nl/nieuws/demo&amp;ct=ga&amp;cd=x"/>
    <published>2026-10-30T10:00:00Z</published>
    <content type="html">Honderden mensen &lt;b&gt;demonstreerden&lt;/b&gt; zaterdag.</content>
  </entry>
</feed>`

const newsRSS = `<?xml version="1.0"?>
<rss version="2.0"><channel><title>Nieuws</title>
<item><title>Rellen in Rotterdam</title><link>https://example.nl/rellen</link>
<description><![CDATA[<p>De ME greep in.</p>]]></description><pubDate>Fri, 30 Oct 2026 21:00:00 +0100</pubDate></item>
<item><title>Zonder link</title></item>
</channel></rss>`

func TestParseGoogleAlert(t *testing.T) {
	items, err := Parse("alert", googleAlert)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("got %d items", len(items))
	}
	it := items[0]
	if it.URL != "https://example.nl/nieuws/demo" {
		t.Errorf("url = %s", it.URL)
	}
	if it.Title != "Demonstratie op het Malieveld" || it.Summary != "Honderden mensen demonstreerden zaterdag." {
		t.Errorf("title %q summary %q", it.Title, it.Summary)
	}
	if it.Published.IsZero() {
		t.Error("no published date")
	}
}

func TestParseRSS(t *testing.T) {
	items, err := Parse("nos", newsRSS)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("got %d items, want 1 (items without a link are dropped)", len(items))
	}
	if items[0].Summary != "De ME greep in." {
		t.Errorf("summary = %q", items[0].Summary)
	}
}

func TestUnwrapGoogle(t *testing.T) {
	for in, want := range map[string]string{
		"https://www.google.com/url?url=https://a.nl/x&ct=ga": "https://a.nl/x",
		"https://a.nl/y":                       "https://a.nl/y",
		"https://www.google.com/search?q=demo": "https://www.google.com/search?q=demo",
	} {
		if got := UnwrapGoogle(in); got != want {
			t.Errorf("UnwrapGoogle(%q) = %q, want %q", in, got, want)
		}
	}
}
