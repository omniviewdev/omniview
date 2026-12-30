package viewdata

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
)

// The table that maps what the runs of a read binding's action say onto the one state a reader is told (StateOfRun), by each state the runs can be in and each kind of failure.
func TestStateOfRunMapsEveryStateOfTheRunsAndUnknownCoverageNeverReadsHealthy(t *testing.T) {
	key := keyOf(t, windowAudience(), inspectBinding(instanceTarget()))
	asOf := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	refused := &StateError{Code: "PROVIDER_ERROR", Class: apperror.ClassInternal, Message: "The read action was refused."}
	unavailable := &StateError{Code: "UNAVAILABLE", Class: apperror.ClassOffline, Message: "This data cannot be reached right now."}
	for name, test := range map[string]struct {
		run       RunStatus
		phase     Phase
		freshness Freshness
		coverage  Coverage
		err       *StateError
	}{
		"no run has ended":                         {RunStatus{State: RunLoading, Following: false, Code: ""}, PhaseLoading, FreshnessStale, CoverageUnknown, nil},
		"no run has ended, and the action follows": {RunStatus{State: RunLoading, Following: true, Code: ""}, PhaseLoading, FreshnessStale, CoverageUnknown, nil},
		"an answer that is followed":               {RunStatus{State: RunAnswered, Following: true, Code: ""}, PhaseReady, FreshnessLive, CoverageComplete, nil},
		"an answer that nothing follows":           {RunStatus{State: RunAnswered, Following: false, Code: ""}, PhaseReady, FreshnessStale, CoverageComplete, nil},
		"a run that was refused":                   {RunStatus{State: RunFailed, Following: true, Code: "FORBIDDEN"}, PhaseFailed, FreshnessStale, CoverageUnknown, refused},
		"a grant that was denied":                  {RunStatus{State: RunFailed, Following: false, Code: "GRANT_DENIED"}, PhaseFailed, FreshnessStale, CoverageUnknown, refused},
		"a plugin that cannot be reached":          {RunStatus{State: RunFailed, Following: true, Code: "UNAVAILABLE"}, PhaseUnavailable, FreshnessStale, CoverageUnknown, unavailable},
		"a run that timed out":                     {RunStatus{State: RunFailed, Following: false, Code: "TIMEOUT"}, PhaseUnavailable, FreshnessStale, CoverageUnknown, &StateError{Code: "TIMEOUT", Class: apperror.ClassOffline, Message: unavailable.Message}},
		"an object that the action says is gone":   {RunStatus{State: RunFailed, Following: true, Code: "NOT_FOUND"}, PhaseNotFound, FreshnessStale, CoverageUnknown, nil},
		"an answer that is over the bound":         {RunStatus{State: RunFailed, Following: false, Code: "RESOURCE_LIMIT"}, PhaseFailed, FreshnessStale, CoverageUnknown, &StateError{Code: "RESOURCE_LIMIT", Class: apperror.ClassInvalid, Message: "This data could not be read."}},
		"a failure of another kind":                {RunStatus{State: RunFailed, Following: false, Code: "PROVIDER_ERROR"}, PhaseFailed, FreshnessStale, CoverageUnknown, &StateError{Code: "PROVIDER_ERROR", Class: apperror.ClassInternal, Message: "This data could not be read."}},
		"a failure with no code":                   {RunStatus{State: RunFailed, Following: false, Code: ""}, PhaseFailed, FreshnessStale, CoverageUnknown, &StateError{Code: "INTERNAL", Class: apperror.ClassInternal, Message: "This data could not be read."}},
		"a closed upstream":                        {RunStatus{State: RunClosed, Following: false, Code: ""}, PhaseIdle, FreshnessStale, CoverageUnknown, nil},
		"a state that the host does not know":      {RunStatus{State: "paused", Following: true, Code: ""}, PhaseFailed, FreshnessStale, CoverageUnknown, &StateError{Code: "INTERNAL", Class: apperror.ClassInternal, Message: "The owner of this data reported a state that the host does not know."}},
	} {
		state := StateOfRun(key, test.run, asOf)
		assert.Equal(t, test.phase, state.Phase, name)
		assert.Equal(t, test.freshness, state.Freshness, name)
		assert.Equal(t, test.coverage, state.Coverage, name)
		assert.Equal(t, test.err, state.Error, name)
		assert.Equal(t, TruncationNone, state.Truncated, name, "an answer is whole, or the run failed: no bound cuts it short")
		assert.Equal(t, asOf, state.AsOf, name)
		assert.Equal(t, StateSource{Owner: OwnerActions, Key: key.String()}, state.Source, name)
		if state.Coverage == CoverageUnknown {
			assert.NotEqual(t, FreshnessLive, state.Freshness, name+": unknown coverage is never a live and healthy answer")
			assert.NotEqual(t, PhaseReady, state.Phase, name)
		}
	}
}

func TestStateOfRunNeverCarriesWhatAPluginWroteOfAFailure(t *testing.T) {
	key := keyOf(t, windowAudience(), inspectBinding(instanceTarget()))
	for _, code := range []string{"FORBIDDEN", "UNAVAILABLE", "PROVIDER_ERROR", "NOT_FOUND", "anything a plugin could write: /etc/shadow", ""} {
		state := StateOfRun(key, RunStatus{State: RunFailed, Following: false, Code: code}, time.Time{})
		if state.Error != nil {
			assert.NotContains(t, state.Error.Message, "/etc/shadow")
			assert.NotEqual(t, code, state.Error.Message)
		}
	}
}

func TestSameStateSaysWhetherAReaderIsToldTheNextState(t *testing.T) {
	asOf := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	live := DataState{Phase: PhaseReady, Freshness: FreshnessLive, Coverage: CoverageComplete, AsOf: asOf, Source: StateSource{Owner: OwnerActions, Key: "k"}}
	stale := live
	stale.Freshness = FreshnessStale

	later := live
	later.AsOf = asOf.Add(time.Minute)
	assert.True(t, sameState(live, later), "a run that confirms what a followed binding holds tells its readers nothing")
	laterStale := stale
	laterStale.AsOf = asOf.Add(time.Minute)
	assert.False(t, sameState(stale, laterStale), "a binding that is not followed is dated by the run, and a reader that asked for one is told it moved")
	assert.False(t, sameState(live, stale))

	failed := live
	failed.Phase, failed.Error = PhaseFailed, &StateError{Code: "INTERNAL", Class: apperror.ClassInternal, Message: "m"}
	again := failed
	again.Error = &StateError{Code: "INTERNAL", Class: apperror.ClassInternal, Message: "m"}
	assert.True(t, sameState(failed, again), "the same failure is told once, whatever the pointer")
	other := failed
	other.Error = &StateError{Code: "UNAVAILABLE", Class: apperror.ClassOffline, Message: "m"}
	assert.False(t, sameState(failed, other))
	assert.False(t, sameState(live, failed))
	partial := live
	partial.Coverage = CoveragePartial
	assert.False(t, sameState(live, partial))
	cut := live
	cut.Truncated = TruncationLimit
	assert.False(t, sameState(live, cut))
}
