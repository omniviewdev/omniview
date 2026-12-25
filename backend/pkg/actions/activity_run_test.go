package actions

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func blockedRun() *resourcev2.ActivityRun {
	return &resourcev2.ActivityRun{
		Phases: []resourcev2.ActivityPhase{{ID: "evict", Title: "Evict", State: resourcev2.ActivityBlocked}},
		Log:    []string{"password=hunter2"},
	}
}

// Windows and agents are sent the JSON of a snapshot. The run is only for the activity of the action.
func TestTheRunOfAnEventIsInNoSnapshotThatIsSent(t *testing.T) {
	event, err := actionEvent(actionStreamEvent{Type: sdkaction.EventProgress, Activity: &resourcev2.ActivityPresentation{Title: "Drain", Run: blockedRun()}}, actionEventValidators{}, "request")
	require.NoError(t, err)
	require.Nil(t, event.Activity.Run)
	require.Equal(t, blockedRun(), event.Run)
	sent, err := json.Marshal(ActionSnapshot{Sequence: 1, Event: event})
	require.NoError(t, err)
	require.NotContains(t, string(sent), "hunter2")

	var recorded, observed ActionSnapshot
	handle := &actionHandle{record: func(s ActionSnapshot) { recorded = s }, observer: func(s ActionSnapshot) { observed = s }}
	handle.observe(ActionSnapshot{Sequence: 1, Event: event})
	require.Equal(t, blockedRun(), recorded.Event.Run)
	require.Nil(t, observed.Event.Run)
}

// A result that is too large for a snapshot costs the result, and not how the run ended.
func TestARunTakesNoPartInTheBudgetOfASnapshot(t *testing.T) {
	large := resourcev2.Value{Kind: "string", String: strings.Repeat("x", actionSnapshotBudget)}
	event, err := actionEvent(actionStreamEvent{Type: sdkaction.EventComplete, Data: &large, Activity: &resourcev2.ActivityPresentation{Title: "Drain", Run: blockedRun()}}, actionEventValidators{}, "request")
	require.Error(t, err)
	require.Equal(t, blockedRun(), event.Run)
}

func TestTheActivityOfAnActionKeepsItsRunToTheEnd(t *testing.T) {
	last := &resourcev2.ActivityRun{Phases: []resourcev2.ActivityPhase{{ID: "evict", Title: "Evict", State: resourcev2.ActivityDone}}}
	for name, terminal := range map[string]ActionEventDTO{
		"a bare end":    {Type: sdkaction.EventComplete},
		"a failure":     {Type: sdkaction.EventError},
		"a lost stream": unobservedActionEvent(errors.New("transport"), "request"),
		"its last run":  {Type: sdkaction.EventComplete, Activity: &resourcev2.ActivityPresentation{Title: "Drained"}, Run: last},
	} {
		t.Run(name, func(t *testing.T) {
			service := newRecorderTestService(t)
			initial := recorderTestPresentation("alpha")
			recording, err := NewRecorder(service, nil, nil).Begin(t.Context(), "alpha", resourcev2.ActionRequest{}, &initial, "")
			require.NoError(t, err)
			recording.Observe(ActionSnapshot{Sequence: 1, Event: ActionEventDTO{Type: sdkaction.EventReady}})
			recording.Observe(ActionSnapshot{Sequence: 2, Event: ActionEventDTO{Type: sdkaction.EventProgress, Activity: &resourcev2.ActivityPresentation{Title: "Drain"}, Run: blockedRun()}})
			recording.Observe(ActionSnapshot{Sequence: 3, Terminal: true, Event: terminal})
			got, ok := service.Run(recording.Current().ID)
			require.True(t, ok)
			want := blockedRun()
			want.Log = []string{"password=[REDACTED]"}
			if name == "a lost stream" {
				want.Log, want.Phases[0].State = nil, resourcev2.ActivityUnknown
			}
			if terminal.Run != nil {
				want = terminal.Run
			}
			require.Equal(t, want, got.Run)
			require.Nil(t, recording.Current().Presentation.Run)
		})
	}
}
