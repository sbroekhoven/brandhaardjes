// Package classify decides which items are events and extracts what, where and when
package classify

import (
	"strings"
	"unicode"
)

// Matcher finds keywords at the start of a word, case-insensitively
type Matcher struct {
	keywords []string
}

// NewMatcher returns a matcher for lower-case keywords
func NewMatcher(keywords []string) *Matcher {
	return &Matcher{keywords: keywords}
}

// Match returns the first keyword found in the texts, or ""
func (m *Matcher) Match(texts ...string) string {
	for _, t := range texts {
		t = " " + strings.ToLower(t) + " "
		for _, k := range m.keywords {
			for from := 0; ; {
				i := strings.Index(t[from:], k)
				if i < 0 {
					break
				}
				i += from
				if prev := rune(t[i-1]); !unicode.IsLetter(prev) && !unicode.IsDigit(prev) {
					return strings.TrimSpace(k)
				}
				from = i + 1
			}
		}
	}
	return ""
}
