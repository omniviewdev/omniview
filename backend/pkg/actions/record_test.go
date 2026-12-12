package actions

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/internal/appstate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func newRecorderTestService(t *testing.T) *hostactivity.Service {
	t.Helper()
	service, err := hostactivity.NewService(appstate.NewTestService(t).RootDir(), nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, service.Shutdown()) })
	return service
}

func recorderTestPresentation(plugin string) sdkactivity.Presentation {
	return sdkactivity.Presentation{
		Title: "Work",
		Actions: []resourcev2.ActivityAction{{
			ID: "view", Kind: "navigate-resource", Label: "View resource",
			Target: &resourcev2.ResourceNavigationIntent{
				PluginID: plugin, TargetID: "target", Representation: "default",
				Route: resourcev2.AccessRoute{Connection: "connection"},
				Reference: resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
					Provider: plugin, Authority: "authority", Type: "resource", ID: "object",
					Scope: []resourcev2.ScopeEntry{},
				}},
			},
		}},
	}
}

func TestProviderUpdatesPreserveContextualNavigationThroughCompletion(t *testing.T) {
	service := newRecorderTestService(t)
	initial := recorderTestPresentation("alpha")
	recording, err := NewRecorder(service, nil).Begin(t.Context(), "alpha", resourcev2.ActionRequest{}, &initial, "")
	require.NoError(t, err)
	result := &resourcev2.Value{Kind: "string", String: "private business result"}
	recording.Observe(ActionSnapshot{Sequence: 1, Event: ActionEventDTO{
		Type: sdkaction.EventProgress, Activity: &sdkactivity.Presentation{Title: "Provider phase"}, Data: result,
	}})
	recording.Observe(ActionSnapshot{Sequence: 2, Terminal: true, Event: ActionEventDTO{
		Type: sdkaction.EventComplete, Data: result,
	}})
	finished := recording.Current()
	require.Equal(t, "Provider phase", finished.Presentation.Title, "completion must fold in queued progress")
	require.Equal(t, initial.Actions, finished.Presentation.Actions)
	require.Nil(t, finished.Data, "activity must not retain business output")
	require.Equal(t, "succeeded", finished.Task.State)
	require.Equal(t, "unsupported", finished.Task.Cancellation)
}

type recorderNotice struct {
	plugin, id  string
	err         error
	unavailable bool
}

func TestForeignProviderPresentationCannotPoisonTerminalOutcome(t *testing.T) {
	service := newRecorderTestService(t)
	notices := make(chan recorderNotice, 4)
	recorder := NewRecorder(service, func(plugin, id string, err error, unavailable bool) {
		notices <- recorderNotice{plugin, id, err, unavailable}
	})
	initial := recorderTestPresentation("alpha")
	recording, err := recorder.Begin(t.Context(), "alpha", resourcev2.ActionRequest{}, &initial, "")
	require.NoError(t, err)
	foreign := recorderTestPresentation("beta")
	recording.Observe(ActionSnapshot{Sequence: 1, Event: ActionEventDTO{Type: sdkaction.EventReady, Activity: &foreign}})
	recording.Observe(ActionSnapshot{Sequence: 2, Event: ActionEventDTO{
		Type: sdkaction.EventProgress, Activity: &sdkactivity.Presentation{Title: "Accepted phase"},
	}})
	recording.Observe(ActionSnapshot{Sequence: 3, Event: ActionEventDTO{Type: sdkaction.EventProgress, Activity: &foreign}})
	recording.Observe(ActionSnapshot{Sequence: 4, Terminal: true, Event: ActionEventDTO{Type: sdkaction.EventComplete, Activity: &foreign}})
	finished := recording.Current()
	require.Len(t, notices, 3, "each rejected update must be reported")
	for range 3 {
		n := <-notices
		require.Equal(t, "alpha", n.plugin)
		require.Equal(t, recording.ID(), n.id)
		require.ErrorIs(t, n.err, hostactivity.ErrTaskPresentation)
		require.False(t, n.unavailable, "rejected metadata does not imply observation loss")
	}
	require.Equal(t, "succeeded", finished.Task.State)
	require.Equal(t, "Accepted phase", finished.Presentation.Title)
	require.Equal(t, initial.Actions, finished.Presentation.Actions)
}

func TestRecorderReportsUndurableProgressAndKeepsCommittedRecord(t *testing.T) {
	root := appstate.NewTestService(t).RootDir()
	service, err := hostactivity.NewService(root, nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, service.Shutdown()) })

	notices := make(chan recorderNotice, 2)
	recorder := NewRecorder(service, func(plugin, id string, err error, unavailable bool) {
		notices <- recorderNotice{plugin, id, err, unavailable}
	})
	recording, err := recorder.Begin(t.Context(), "alpha", resourcev2.ActionRequest{Action: "restart"}, nil, "")
	require.NoError(t, err)
	before := recording.Current()

	require.NoError(t, root.Remove("activities.json"))
	require.NoError(t, root.MkdirAll("activities.json", 0700))
	blocked := true
	t.Cleanup(func() {
		if blocked {
			require.NoError(t, root.Remove("activities.json"))
		}
	})
	recording.Observe(ActionSnapshot{Sequence: 1, Event: ActionEventDTO{
		Type: sdkaction.EventProgress, Activity: &sdkactivity.Presentation{Title: "Waiting for completion"},
	}})
	select {
	case n := <-notices:
		require.Equal(t, "alpha", n.plugin)
		require.Equal(t, recording.ID(), n.id)
		require.Error(t, n.err)
		require.True(t, n.unavailable)
	case <-time.After(2 * time.Second):
		t.Fatal("progress storage failure was not reported")
	}
	require.Equal(t, before, recording.Current(), "an undurable update cannot replace the current observation")

	require.NoError(t, root.Remove("activities.json"))
	blocked = false
	recording.Observe(ActionSnapshot{Sequence: 2, Terminal: true, Event: ActionEventDTO{Type: sdkaction.EventComplete}})
	finished := recording.Current()
	require.Equal(t, "succeeded", finished.Task.State)
	require.Equal(t, "Waiting for completion", finished.Presentation.Title)
}

func TestActivityStoresCancelledAndUnknownOutcomes(t *testing.T) {
	service := newRecorderTestService(t)
	recorder := NewRecorder(service, nil)
	for _, tc := range []struct {
		event sdkaction.EventType
		state string
	}{
		{sdkaction.EventCancelled, "cancelled"},
		{sdkaction.EventUnknown, "unknown"},
	} {
		t.Run(tc.state, func(t *testing.T) {
			recording, err := recorder.Begin(t.Context(), "alpha", resourcev2.ActionRequest{}, nil, "")
			require.NoError(t, err)
			snapshot := ActionSnapshot{Sequence: 1, Terminal: true, Event: ActionEventDTO{Type: tc.event}}
			if tc.event == sdkaction.EventUnknown {
				snapshot.Event.Error = apperror.ForResource(resourcev2.NewError("NOT_FOUND", ""), "request")
			}
			recording.Observe(snapshot)
			finished := recording.Current()
			require.Equal(t, tc.state, finished.Task.State)
			if tc.event == sdkaction.EventUnknown {
				require.Equal(t, "observation-lost", finished.Task.UnknownReason)
				require.Equal(t, snapshot.Event.Error.Detail, finished.Presentation.Details)
			}
		})
	}
}

func TestRecorderLogsDelayedProgressFailureWithoutWarningAfterHistoryClear(t *testing.T) {
	service := newRecorderTestService(t)
	var notice recorderNotice
	recorder := &nativeRecorder{
		service: service,
		onError: func(plugin, id string, err error, unavailable bool) {
			notice = recorderNotice{plugin, id, err, unavailable}
		},
	}
	recording, err := recorder.Begin(t.Context(), "alpha", resourcev2.ActionRequest{Action: "restart"}, nil, "")
	require.NoError(t, err)
	recording.Observe(ActionSnapshot{Sequence: 1, Terminal: true, Event: ActionEventDTO{Type: sdkaction.EventComplete}})
	require.NoError(t, service.ClearHistory())
	require.Empty(t, service.Snapshot().Records)

	// The timer can finish a failed write before terminal commit but deliver its
	// error after history is cleared.
	writeErr := errors.New("progress write failed")
	recorder.reportProgressError("native:alpha", recording.ID(), writeErr)
	require.ErrorIs(t, notice.err, writeErr)
	require.Equal(t, "alpha", notice.plugin)
	require.Equal(t, recording.ID(), notice.id)
	require.False(t, notice.unavailable, "a missing task is not evidence of unfinished work")
}

func TestRecorderCurrentReturnsDetachedTerminalAfterHistoryClear(t *testing.T) {
	service := newRecorderTestService(t)
	initial := recorderTestPresentation("alpha")
	recording, err := NewRecorder(service, nil).Begin(t.Context(), "alpha", resourcev2.ActionRequest{}, &initial, "")
	require.NoError(t, err)
	recording.Observe(ActionSnapshot{Sequence: 1, Terminal: true, Event: ActionEventDTO{Type: sdkaction.EventComplete}})
	records := service.Snapshot().Records
	require.Len(t, records, 1)
	durable := records[0].Record
	require.Equal(t, "succeeded", durable.Task.State)
	require.NoError(t, service.ClearHistory())
	require.Empty(t, service.Snapshot().Records)

	acknowledged := recording.Current()
	require.Equal(t, durable, acknowledged)
	acknowledged.Task.State = "failed"
	acknowledged.Presentation.Actions[0].Target.PluginID = "foreign"
	require.Equal(t, durable, recording.Current(), "callers must not mutate the retained acknowledgment")
	require.Empty(t, service.Snapshot().Records, "reading the acknowledgment must not restore cleared history")
}

func TestActivitySeparatesUnavailableResultFromKnownSuccess(t *testing.T) {
	service := newRecorderTestService(t)
	rejected := make(chan error, 2)
	recorder := NewRecorder(service, func(_ string, _ string, err error, _ bool) { rejected <- err })
	recording, err := recorder.Begin(t.Context(), "alpha", resourcev2.ActionRequest{}, nil, "")
	require.NoError(t, err)
	recording.Observe(ActionSnapshot{
		Sequence:          1,
		Event:             ActionEventDTO{Type: sdkaction.EventComplete},
		Terminal:          true,
		ResultUnavailable: true,
	})
	finished := recording.Current()
	require.Equal(t, "succeeded", finished.Task.State)
	require.Contains(t, finished.Presentation.Details, "result could not be included")
	recording.Observe(ActionSnapshot{Sequence: 2, Event: ActionEventDTO{Type: sdkaction.EventProgress}})
	recording.Observe(ActionSnapshot{Sequence: 3, Terminal: true, Event: ActionEventDTO{Type: sdkaction.EventError}})
	require.Empty(t, rejected, "late observations must not reach the store or emit a warning")
	require.Equal(t, finished, recording.Current())
}
