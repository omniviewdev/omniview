package viewdata

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// An answer whose every type has a number is complete. One that lacks a number is an answer too, and partial, and its owner is the sessions whichever way it goes.
func TestTheStateOfCountsSaysWhetherEveryTypeHasANumber(t *testing.T) {
	key := keyOf(t, windowAudience(), mustDecode(t, countsJSON))
	asOf := time.Date(2026, time.December, 22, 1, 0, 0, 0, time.UTC)
	zero := int64(0)
	whole := CountsPayload{Rows: []TypeCount{{Type: "gadgets", Count: &zero, Approximate: false, Reason: ""}}}
	missing := CountsPayload{Rows: append(whole.Rows[:1:1], TypeCount{Type: "widgets", Count: nil, Approximate: false, Reason: CountNoAccess})}
	for name, test := range map[string]struct {
		finding   AnswerFinding
		phase     Phase
		freshness Freshness
		coverage  Coverage
	}{
		"every number":  {findingOfCounts(whole), PhaseReady, FreshnessLive, CoverageComplete},
		"one is not":    {findingOfCounts(missing), PhaseReady, FreshnessLive, CoveragePartial},
		"nothing read":  {AnswerFinding{Pending: true, Status: "", Code: "", Truncation: ""}, PhaseLoading, FreshnessStale, CoverageUnknown},
		"read refused":  {AnswerFinding{Pending: false, Status: "", Code: "FORBIDDEN", Truncation: ""}, PhaseDenied, FreshnessStale, CoverageUnknown},
		"no connection": {AnswerFinding{Pending: false, Status: "", Code: "UNAVAILABLE", Truncation: ""}, PhaseUnavailable, FreshnessStale, CoverageUnknown},
	} {
		state := StateOfCounts(key, test.finding, asOf, false)
		require.Equal(t, test.phase, state.Phase, name)
		require.Equal(t, test.freshness, state.Freshness, name)
		require.Equal(t, test.coverage, state.Coverage, name)
		require.Equal(t, StateSource{Owner: OwnerSessions, Key: key.String()}, state.Source, name)
		require.Empty(t, state.Truncated, name)
	}
}
