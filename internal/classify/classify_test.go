package classify

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sbroekhoven/brandhaardjes/internal/model"
)

func TestMatcher(t *testing.T) {
	m := NewMatcher([]string{"demonstr", "rellen", "me-"})
	for text, want := range map[string]string{
		"Demonstranten bij het provinciehuis": "demonstr",
		"Grote ME-inzet in Den Haag":          "me-",
		"Rellen na voetbalwedstrijd":          "rellen",
		"Kinderen spelen buiten":              "", // "rellen" inside a word does not count
		"Thuisdemonstratie":                   "", // nor does a match in the middle of a word
		"Weer: zonnig":                        "",
	} {
		if got := m.Match(text); got != want {
			t.Errorf("Match(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestParseOutput(t *testing.T) {
	structured := `{"type":"result","is_error":false,"result":"","structured_output":{"items":[{"index":0,"is_event":true,"type":"rellen","place":"Rotterdam"}]}}`
	res, err := ParseOutput([]byte(structured))
	if err != nil || len(res) != 1 || res[0].Type != "rellen" || res[0].Place != "Rotterdam" {
		t.Fatalf("structured: %v %+v", err, res)
	}

	fenced := `{"type":"result","is_error":false,"result":"` + "```json\\n{\\\"items\\\":[{\\\"index\\\":1,\\\"is_event\\\":false}]}\\n```" + `"}`
	res, err = ParseOutput([]byte(fenced))
	if err != nil || len(res) != 1 || res[0].Index != 1 || res[0].IsEvent {
		t.Fatalf("fenced: %v %+v", err, res)
	}

	if _, err := ParseOutput([]byte(`{"type":"result","is_error":true,"result":"Not logged in · Please run /login"}`)); err == nil || !strings.Contains(err.Error(), "Not logged in") {
		t.Errorf("error result: %v", err)
	}
	if _, err := ParseOutput([]byte(`not json`)); err == nil {
		t.Error("accepted garbage")
	}
}

// TestClaudeCommand runs a fake claude script that checks its arguments and echoes a fixed answer
func TestClaudeCommand(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "claude")
	os.WriteFile(script, []byte(`#!/bin/sh
case "$*" in *"--tools  "*|*"--json-schema"*) ;; *) echo "missing flags: $*" >&2; exit 2;; esac
input=$(cat)
case "$input" in *"Bericht 0"*"Rellen in Rotterdam"*) ;; *) echo "bad prompt" >&2; exit 3;; esac
echo '{"type":"result","is_error":false,"structured_output":{"items":[{"index":0,"is_event":true,"type":"rellen","title_nl":"Rellen in Rotterdam","place":"Rotterdam","start":"2026-10-30T21:00"}]}}'
`), 0o755)
	c := &Claude{Path: script, Model: "haiku", Timeout: 10 * time.Second}
	items := []*model.RawItem{{Source: "nos", Title: "Rellen in Rotterdam", Summary: "De ME greep in."}}
	res, err := c.Classify(context.Background(), items, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || !res[0].IsEvent || res[0].Start != "2026-10-30T21:00" {
		t.Errorf("got %+v", res)
	}
}

func TestPromptIncludesAgenda(t *testing.T) {
	start := time.Date(2026, 11, 7, 13, 0, 0, 0, time.UTC)
	p := Prompt([]*model.RawItem{{Source: "wkid", Title: "Klimaatmars", Agenda: &model.Agenda{Start: start, Place: "Amsterdam"}}}, start)
	for _, want := range []string{"Bericht 0", "Agenda-item", "2026-11-07T13:00", "Plaats: Amsterdam", "Titel: Klimaatmars"} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt misses %q:\n%s", want, p)
		}
	}
}
