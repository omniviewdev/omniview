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

// What is looked at again is counted and bounded.
func TestSpansStopsAtItsLimit(t *testing.T) {
	_, rescanned, complete := Spans(strings.Repeat("bearer ", 100), 10)
	require.False(t, complete)
	require.Greater(t, rescanned, 10)
}
