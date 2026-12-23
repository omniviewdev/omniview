package viewdata

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func observed() time.Time { return time.Date(2026, time.December, 15, 10, 30, 0, 0, time.UTC) }

func exhausted() *resourcev2.SourceCoverage {
	return &resourcev2.SourceCoverage{Enumeration: resourcev2.EnumerationExhausted, Consistency: resourcev2.ConsistencyPointInTime, Limitations: nil}
}

func coverageOfKind(enumeration string) *resourcev2.SourceCoverage {
	return &resourcev2.SourceCoverage{Enumeration: enumeration, Consistency: resourcev2.ConsistencyBestEffort, Limitations: []string{"SENTINEL"}}
}

func failure(code string) *resourcev2.ResourceOperationError {
	return &resourcev2.ResourceOperationError{Err: errors.New("SENTINEL native cause"), Code: code, Title: "SENTINEL title", Message: "SENTINEL message", Suggestions: []string{"SENTINEL"}}
}

func sessionKey(t *testing.T) Key { return keyOf(t, windowAudience(), mustDecode(t, resourcesJSON)) }

// The table of the source sessions, row by row: every word a session says of its state, and what a reader is told for it.
func TestTheSessionTableMapsEveryWordOfASession(t *testing.T) {
	cases := []struct {
		name      string
		status    HostSourceStatus
		phase     Phase
		freshness Freshness
		coverage  Coverage
		errorCode string
	}{
		{"opening", HostSourceStatus{State: "opening"}, PhaseLoading, FreshnessStale, CoverageUnknown, ""},
		{"snapshotting", HostSourceStatus{State: "snapshotting"}, PhaseLoading, FreshnessStale, CoverageUnknown, ""},
		{"following, exhausted", HostSourceStatus{State: "following", Coverage: exhausted()}, PhaseReady, FreshnessLive, CoverageComplete, ""},
		{"following, partial", HostSourceStatus{State: "following", Coverage: coverageOfKind(resourcev2.EnumerationPartial)}, PhaseReady, FreshnessLive, CoveragePartial, ""},
		{"following, unknown", HostSourceStatus{State: "following", Coverage: coverageOfKind(resourcev2.EnumerationUnknown)}, PhaseReady, FreshnessLive, CoverageUnknown, ""},
		{"following, no coverage yet", HostSourceStatus{State: "following"}, PhaseReady, FreshnessLive, CoverageUnknown, ""},
		{"following, a coverage word that is not one", HostSourceStatus{State: "following", Coverage: coverageOfKind("SENTINEL")}, PhaseReady, FreshnessLive, CoverageUnknown, ""},
		{"following, over the byte budget", HostSourceStatus{State: "following", Coverage: exhausted(), Degraded: true}, PhaseReady, FreshnessStale, CoverageComplete, ""},
		{"finished, exhausted", HostSourceStatus{State: "finished", Coverage: exhausted()}, PhaseReady, FreshnessStale, CoverageComplete, ""},
		{"finished, partial", HostSourceStatus{State: "finished", Coverage: coverageOfKind(resourcev2.EnumerationPartial)}, PhaseReady, FreshnessStale, CoveragePartial, ""},
		{"finished, no coverage", HostSourceStatus{State: "finished"}, PhaseReady, FreshnessStale, CoverageUnknown, ""},
		{"reset required", HostSourceStatus{State: "resetRequired", Coverage: exhausted()}, PhaseLoading, FreshnessStale, CoverageUnknown, ""},
		{"closed", HostSourceStatus{State: "closed", Coverage: exhausted()}, PhaseIdle, FreshnessStale, CoverageUnknown, ""},
		{"failed, forbidden", HostSourceStatus{State: "failed", Error: failure("FORBIDDEN")}, PhaseDenied, FreshnessStale, CoverageUnknown, "FORBIDDEN"},
		{"failed, permission denied", HostSourceStatus{State: "failed", Error: failure("PERMISSION_DENIED")}, PhaseDenied, FreshnessStale, CoverageUnknown, "PERMISSION_DENIED"},
		{"failed, unauthorized", HostSourceStatus{State: "failed", Error: failure("UNAUTHORIZED")}, PhaseDenied, FreshnessStale, CoverageUnknown, "UNAUTHORIZED"},
		{"failed, grant denied", HostSourceStatus{State: "failed", Error: failure("GRANT_DENIED")}, PhaseDenied, FreshnessStale, CoverageUnknown, "GRANT_DENIED"},
		{"failed, delegation not active", HostSourceStatus{State: "failed", Error: failure("DELEGATION_NOT_ACTIVE")}, PhaseDenied, FreshnessStale, CoverageUnknown, "DELEGATION_NOT_ACTIVE"},
		{"failed, unavailable", HostSourceStatus{State: "failed", Error: failure("UNAVAILABLE")}, PhaseUnavailable, FreshnessStale, CoverageUnknown, "UNAVAILABLE"},
		{"failed, connection error", HostSourceStatus{State: "failed", Error: failure("CONNECTION_ERROR")}, PhaseUnavailable, FreshnessStale, CoverageUnknown, "CONNECTION_ERROR"},
		{"failed, connection not started", HostSourceStatus{State: "failed", Error: failure("CONNECTION_NOT_STARTED")}, PhaseUnavailable, FreshnessStale, CoverageUnknown, "CONNECTION_NOT_STARTED"},
		{"failed, owner unavailable", HostSourceStatus{State: "failed", Error: failure("OWNER_UNAVAILABLE")}, PhaseUnavailable, FreshnessStale, CoverageUnknown, "OWNER_UNAVAILABLE"},
		{"failed, timeout", HostSourceStatus{State: "failed", Error: failure("TIMEOUT")}, PhaseUnavailable, FreshnessStale, CoverageUnknown, "TIMEOUT"},
		{"failed, certificate", HostSourceStatus{State: "failed", Error: failure("CERTIFICATE_ERROR")}, PhaseUnavailable, FreshnessStale, CoverageUnknown, "CERTIFICATE_ERROR"},
		{"failed, resource limit", HostSourceStatus{State: "failed", Error: failure("RESOURCE_LIMIT")}, PhaseFailed, FreshnessStale, CoverageUnknown, "RESOURCE_LIMIT"},
		{"failed, reset required", HostSourceStatus{State: "failed", Error: failure("RESET_REQUIRED")}, PhaseFailed, FreshnessStale, CoverageUnknown, "RESET_REQUIRED"},
		{"failed, internal", HostSourceStatus{State: "failed", Error: failure("INTERNAL")}, PhaseFailed, FreshnessStale, CoverageUnknown, "INTERNAL"},
		{"failed, a code that is not the host's", HostSourceStatus{State: "failed", Error: failure("SENTINEL")}, PhaseFailed, FreshnessStale, CoverageUnknown, "INTERNAL"},
		{"failed, no error said", HostSourceStatus{State: "failed"}, PhaseFailed, FreshnessStale, CoverageUnknown, "INTERNAL"},
		{"failed, with a coverage", HostSourceStatus{State: "failed", Coverage: exhausted(), Error: failure("TIMEOUT")}, PhaseUnavailable, FreshnessStale, CoverageUnknown, "TIMEOUT"},
		{"a state that is not one", HostSourceStatus{State: "SENTINEL", Coverage: exhausted()}, PhaseFailed, FreshnessStale, CoverageUnknown, "INTERNAL"},
		{"no state", HostSourceStatus{Coverage: exhausted()}, PhaseFailed, FreshnessStale, CoverageUnknown, "INTERNAL"},
	}
	key := sessionKey(t)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := StateOfSession(key, c.status, observed())
			require.Equal(t, c.phase, got.Phase)
			require.Equal(t, c.freshness, got.Freshness)
			require.Equal(t, c.coverage, got.Coverage)
			require.Equal(t, TruncationNone, got.Truncated, "a session says no truncation")
			require.Equal(t, observed(), got.AsOf)
			require.Equal(t, StateSource{Owner: OwnerSessions, Key: key.String()}, got.Source)
			if c.errorCode == "" {
				require.Nil(t, got.Error)
				return
			}
			require.NotNil(t, got.Error)
			require.Equal(t, c.errorCode, got.Error.Code)
		})
	}
}

// Every state that a session has a constant for is a row of the table, and none of them is the row of a word that is not known.
func TestEverySessionStateHasARowAndNoneIsTheRowOfAnUnknownWord(t *testing.T) {
	rows := map[SessionState]Phase{
		SessionOpening:       PhaseLoading,
		SessionSnapshotting:  PhaseLoading,
		SessionFollowing:     PhaseReady,
		SessionFinished:      PhaseReady,
		SessionResetRequired: PhaseLoading,
		SessionFailed:        PhaseFailed,
		SessionClosed:        PhaseIdle,
	}
	require.Len(t, rows, 7)
	for state, phase := range rows {
		got := StateOfSession(sessionKey(t), HostSourceStatus{State: string(state), Error: failure("INTERNAL")}, time.Time{})
		require.Equal(t, phase, got.Phase, state)
	}
	unknown := StateOfSession(sessionKey(t), HostSourceStatus{State: "Following", Coverage: exhausted()}, time.Time{})
	require.Equal(t, PhaseFailed, unknown.Phase, "a word is read exactly as the session writes it")
}

// Unknown coverage is never a healthy look, whatever else the session says: a reader is told complete coverage only by a session that has read its snapshot,
// follows it or is finished, and reported an exhausted enumeration, and it is told live and ready only by one that also is not over its budget.
func TestUnknownCoverageNeverMapsToAHealthyLook(t *testing.T) {
	states := []string{"opening", "snapshotting", "following", "finished", "resetRequired", "failed", "closed", "SENTINEL", ""}
	coverages := map[string]*resourcev2.SourceCoverage{
		"none": nil, "exhausted": exhausted(), "partial": coverageOfKind(resourcev2.EnumerationPartial),
		"unknown": coverageOfKind(resourcev2.EnumerationUnknown), "odd": coverageOfKind("SENTINEL"), "empty": {},
	}
	errs := map[string]*resourcev2.ResourceOperationError{"none": nil, "timeout": failure("TIMEOUT"), "denied": failure("FORBIDDEN")}
	healthy := func(s DataState) bool {
		return s.Phase == PhaseReady && s.Freshness == FreshnessLive && s.Coverage == CoverageComplete && s.Truncated == TruncationNone && s.Error == nil
	}
	for _, state := range states {
		for coverageName, coverage := range coverages {
			for errName, failed := range errs {
				for _, degraded := range []bool{false, true} {
					status := HostSourceStatus{State: state, Coverage: coverage, Error: failed, Degraded: degraded}
					got := StateOfSession(sessionKey(t), status, observed())
					label := state + "/" + coverageName + "/" + errName
					reads := state == "following" || state == "finished"
					exhaustedEnumeration := coverageName == "exhausted"
					says := reads && (exhaustedEnumeration || coverageName == "partial")
					require.Equal(t, reads && exhaustedEnumeration, got.Coverage == CoverageComplete, label)
					require.Equal(t, reads && coverageName == "partial", got.Coverage == CoveragePartial, label)
					require.Equal(t, says, got.Coverage != CoverageUnknown, label)
					require.Equal(t, state == "following" && exhaustedEnumeration && !degraded, healthy(got), label)
					require.Equal(t, got.Phase == PhaseReady, reads, label)
					require.Equal(t, got.Phase == PhaseFailed || got.Phase == PhaseDenied || got.Phase == PhaseUnavailable, got.Error != nil, label)
					require.Equal(t, got.Freshness == FreshnessLive, state == "following" && !degraded, label)
				}
			}
		}
	}
}

// Text that a plugin wrote never reaches a page: not through the error of a failed session, and not through its coverage.
func TestAFailureIsToldInTheHostsOwnWords(t *testing.T) {
	for _, code := range []string{"FORBIDDEN", "TIMEOUT", "RESOURCE_LIMIT", "SENTINEL"} {
		got := StateOfSession(sessionKey(t), HostSourceStatus{State: "failed", Coverage: coverageOfKind(resourcev2.EnumerationPartial), Error: failure(code)}, observed())
		encoded, err := json.Marshal(got)
		require.NoError(t, err)
		require.NotContains(t, string(encoded), "SENTINEL title")
		require.NotContains(t, string(encoded), "SENTINEL message")
		require.NotContains(t, string(encoded), "SENTINEL native cause")
		require.NotEmpty(t, got.Error.Message)
	}
	for code, word := range map[string]string{
		"FORBIDDEN":      "Access to this data was refused.",
		"TIMEOUT":        "This data cannot be reached right now.",
		"PROVIDER_ERROR": "This data could not be read.",
	} {
		got := StateOfSession(sessionKey(t), HostSourceStatus{State: "failed", Error: failure(code)}, observed())
		require.Equal(t, word, got.Error.Message, code)
	}
}

// A page reads these names, and a member that has nothing to say is left out.
func TestADataStateIsWrittenWithTheNamesOfThePlan(t *testing.T) {
	following := StateOfSession(sessionKey(t), HostSourceStatus{State: "following", Coverage: exhausted()}, observed())
	encoded, err := json.Marshal(following)
	require.NoError(t, err)
	var fields map[string]any
	require.NoError(t, json.Unmarshal(encoded, &fields))
	require.Equal(t, map[string]any{
		"phase": "ready", "freshness": "live", "coverage": "complete", "asOf": "2026-12-15T10:30:00Z",
		"source": map[string]any{"owner": "sessions", "key": sessionKey(t).String()},
	}, fields)

	loading := StateOfSession(sessionKey(t), HostSourceStatus{State: "opening"}, time.Time{})
	encoded, err = json.Marshal(loading)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "asOf")
	require.NotContains(t, string(encoded), "truncated")
	require.NotContains(t, string(encoded), "error")

	failed := StateOfSession(sessionKey(t), HostSourceStatus{State: "failed", Error: failure("TIMEOUT")}, observed())
	encoded, err = json.Marshal(failed)
	require.NoError(t, err)
	require.Contains(t, string(encoded), `"error":{"code":"TIMEOUT","class":"offline","message":"This data cannot be reached right now."}`)
}

// The row of the early first page: a page is loading, stale and partial whatever the source says of the whole, it says a bound cut it only when the source offered more, and it is never taken for a
// healthy answer. It tells nothing of the owner's own words, of a count or of an error, so a row of the session table that a page could be mistaken for is not one.
func TestTheEarlyFirstPageIsLoadingStalePartialAndNeverHealthy(t *testing.T) {
	key := sessionKey(t)
	whole := StateOfPage(key, observed(), false)
	require.Equal(t, DataState{
		Phase: PhaseLoading, Freshness: FreshnessStale, Coverage: CoveragePartial, Truncated: TruncationNone, AsOf: observed(),
		Source: StateSource{Owner: OwnerSessions, Key: key.String()},
	}, whole)
	cut := StateOfPage(key, observed(), true)
	require.Equal(t, TruncationLimit, cut.Truncated, "a page that the source offered more than is cut by a limit")
	cut.Truncated = TruncationNone
	require.Equal(t, whole, cut, "and says nothing else differently")

	for _, state := range []DataState{whole, StateOfPage(key, time.Time{}, true)} {
		require.NotEqual(t, PhaseReady, state.Phase, "a page is never a ready answer")
		require.NotEqual(t, CoverageComplete, state.Coverage, "and never says it is all of the rows")
		require.NotEqual(t, FreshnessLive, state.Freshness, "and is never kept current")
		require.Nil(t, state.Error)
	}
	encoded, err := json.Marshal(StateOfPage(key, time.Time{}, false))
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "asOf", "a page read at no known time says none")
}

// The words of the plan are the words of the constants, and a word is written once.
func TestTheWordsOfAStateAreThePlansWords(t *testing.T) {
	phases := []Phase{PhaseIdle, PhaseLoading, PhaseReady, PhaseFailed, PhaseDenied, PhaseUnavailable, PhaseNotFound, PhaseReplaced}
	require.Equal(t, []string{"idle", "loading", "ready", "failed", "denied", "unavailable", "not-found", "replaced"}, texts(phases))
	require.Equal(t, []string{"live", "stale", "paused"}, texts([]Freshness{FreshnessLive, FreshnessStale, FreshnessPaused}))
	require.Equal(t, []string{"complete", "partial", "unknown"}, texts([]Coverage{CoverageComplete, CoveragePartial, CoverageUnknown}))
	require.Equal(t, []string{"", "limit", "budget", "reach", "time"}, texts([]Truncation{TruncationNone, TruncationLimit, TruncationBudget, TruncationReach, TruncationTime}))
}

func texts[T ~string](words []T) []string {
	out := make([]string, len(words))
	for i, word := range words {
		out[i] = string(word)
	}
	return out
}
