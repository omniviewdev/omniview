package activity

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
)

func TestAPersonStopsTheRunningWriteOfAnAgent(t *testing.T) {
	for _, state := range []string{stateUnknown, stateCancelled, stateSucceeded} {
		t.Run(state, func(t *testing.T) {
			f := newHostWindowsFixture(t)
			var judged []StopCaller
			f.frontend.Stops = judge(func(_ *Record, by StopCaller) { judged = append(judged, by) })
			agent, err := f.service.BeginAgentTask("native:alpha", sdk.Source{PluginID: "alpha", ConnectionID: "", Resource: nil}, "Restart", actorTestSession, nil)
			require.NoError(t, err)
			require.Equal(t, cancellationUnsupported, f.cancellation(f.starter, t, agent.ID), "nothing runs yet")

			stops := 0
			require.NoError(t, f.service.AgentWriteBegan("native:alpha", agent.ID, func() error { stops++; return nil }))
			require.Equal(t, cancellationAvailable, f.cancellation(f.other, t, agent.ID))
			require.Equal(t, stateRunning, f.service.Snapshot().Records[0].Task.State)
			stored := f.service.state.Records[agent.ID]
			require.Equal(t, cancellationUnsupported, f.service.viewRecordLocked(stored, invocation.Principal{}, asEvent).Task.Cancellation, "a viewer that is no window of the host")

			_, err = f.frontend.RequestCancellation(f.starter, agent.ID)
			require.Error(t, err, "a plugin's page reaches this one, and nobody is asked by it")
			_, err = f.service.RequestCancellation(agent.ID)
			require.Error(t, err)
			require.Zero(t, stops)

			_, err = f.frontend.AskStop(f.starter, agent.ID)
			require.NoError(t, err)
			require.Equal(t, []StopCaller{{OfHost: true, Elsewhere: true}}, judged, "no window started it: the host asks itself")
			for range 2 {
				record, stopErr := f.stop(f.starter, agent.ID)
				require.NoError(t, stopErr)
				require.Equal(t, cancellationRequested, record.Task.Cancellation)
			}
			require.Equal(t, 1, stops)

			_, err = f.service.FinishOwnedTask("native:alpha", sdk.FinishTaskRequest{ID: agent.ID, State: state, Presentation: nil, Data: nil})
			require.NoError(t, err)
			ended := f.service.Snapshot().Records[0]
			require.Equal(t, state, ended.Task.State)
			if state == stateSucceeded {
				require.Empty(t, ended.Presentation.Details)
				return
			}
			require.Equal(t, StoppedByPerson, ended.Presentation.Details)
		})
	}
}
