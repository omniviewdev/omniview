package viewdata

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// A status outlives its view only when it carries no rows, count or coverage. The state of the binding is told with the status, so it may carry none of them either.
func TestAControlThatOutlivesItsViewCarriesNoCoverageNoCutAndNoTimeInItsState(t *testing.T) {
	denied := Item{Retained: true, Event: Event{
		Kind: "status", Status: &HostSourceStatus{State: string(SessionFailed)},
		State: &DataState{Phase: PhaseDenied, Freshness: FreshnessStale, Coverage: CoverageUnknown},
	}}
	require.True(t, denied.retainedControl(), "a denial that says nothing of what was read outlives its view")

	for name, state := range map[string]DataState{
		"coverage": {Phase: PhaseDenied, Coverage: CoverageComplete},
		"a cut":    {Phase: PhaseDenied, Coverage: CoverageUnknown, Truncated: TruncationLimit},
		"a time":   {Phase: PhaseDenied, Coverage: CoverageUnknown, AsOf: time.Unix(1, 0)},
	} {
		item := denied
		item.Event.State = &state
		require.False(t, item.retainedControl(), "a state that says %s is the data of its view and does not outlive it", name)
	}

	reset := Item{Event: Event{Kind: KindReset, State: &DataState{Coverage: CoverageComplete}}}
	require.False(t, reset.retainedControl(), "a reset does not carry coverage past its view through the state")
}
