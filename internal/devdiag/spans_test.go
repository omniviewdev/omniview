package devdiag

import (
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// A match that begins within another is found, so that the union of what is found leaves no credential behind.
func TestSpansFindsMatchesThatBeginWithinOneAnother(t *testing.T) {
	for _, text := range []string{
		"Bearer token: opaque",
		"token: token: opaque",
		"bearer bearer opaque",
		"token=password= opaque",
		"token: a.password = opaque",
	} {
		spans, _, complete := Spans(text, math.MaxInt)
		require.True(t, complete)
		at := strings.Index(text, "opaque")
		require.Condition(t, func() bool {
			for _, s := range spans {
				if s.Secret <= at && at+len("opaque") <= s.To {
					return true
				}
			}
			return false
		}, "%q: %v", text, spans)
	}
}

// Each pattern finds a credential that no other does, and Redact removes what Spans finds: the two apply one list.
func TestEveryPatternOfRedactIsInSpans(t *testing.T) {
	for name, text := range map[string]string{
		"userinfo":            "https://user:opaque@example.test",
		"query":               "https://example.test/a?x=opaque",
		"bearer":              "Bearer opaque",
		"double-quoted value": `password: "first opaque"`,
		"single-quoted value": `password: 'first opaque'`,
		"key and value":       "password=opaque",
		"refused value":       `password: Invalid value: "opaque"`,
		"cookie":              "Cookie: sid=opaque",
		"escaped JSON":        `{\"password\":\"opaque\"}`,
		"flag":                "--password opaque",
		"quoted flag":         `--password "first opaque"`,
		"private key":         "-----BEGIN PRIVATE KEY----- opaqueopaqueopaque",
		"token shape":         "ghp_0123456789abcdefghijopaque",
	} {
		t.Run(name, func(t *testing.T) {
			spans, _, complete := Spans(text, math.MaxInt)
			require.True(t, complete)
			at := strings.Index(text, "opaque")
			require.Condition(t, func() bool {
				for _, s := range spans {
					if s.Secret <= at && at+len("opaque") <= s.To {
						return true
					}
				}
				return false
			}, "%v", spans)
			require.NotContains(t, Redact(text), "opaque")
		})
	}
}

// What is looked at again is counted and bounded.
func TestSpansStopsAtItsLimit(t *testing.T) {
	_, rescanned, complete := Spans(strings.Repeat("bearer ", 100), 10)
	require.False(t, complete)
	require.Greater(t, rescanned, 10)
}
