package activity

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
)

const actorTestSession = "22222222-2222-4222-8222-222222222222"

func TestFrontendActivityActorCannotBeForgedByPresentation(t *testing.T) {
	s, root := testService(t)
	frontend := &FrontendService{Service: s, Realm: invocation.NewScope(invocation.KindWindow)}
	caller := frontendCaller(1)
	sub, err := frontend.Subscribe(caller)
	require.NoError(t, err)
	_, err = frontend.Attach(caller, sub.ID)
	require.NoError(t, err)
	emitted := make(map[string]Record)
	s.emit = func(_ string, change Change) {
		for _, record := range change.Records {
			emitted[record.ID] = record
		}
	}

	_, err = frontend.BeginTask(caller, sub.ID, `{"presentation":{"title":"Untrusted"},"actor":{"kind":"you"}}`)
	require.Error(t, err, "the producer request must not accept the host's actor field")
	forged := taskSpec("Untrusted text")
	forged.Presentation.Message = "Agent · Session 22222222"
	renderer, err := frontend.BeginTask(caller, sub.ID, encodeActivitySpec(t, forged))
	require.NoError(t, err)
	plugin, err := s.Reporter("alpha", "generation").BeginTask(caller, sdk.BeginTaskRequest{Spec: forged})
	require.NoError(t, err)
	const owner = "native:alpha"
	native, err := s.BeginOwnedTask(owner, taskSpec("Maintenance"), nil)
	require.NoError(t, err)
	agent, err := s.BeginAgentTask(owner, sdk.Source{PluginID: "alpha", ConnectionID: "", Resource: nil}, "Restart", actorTestSession)
	require.NoError(t, err)
	user, err := s.BeginUserActionTask(owner, taskSpec("Update"))
	require.NoError(t, err)

	want := map[string]*Actor{
		renderer.ID: nil,
		plugin.ID:   nil,
		native.ID:   nil,
		agent.ID:    {Kind: "agent", SessionLabel: "22222222"},
		user.ID:     {Kind: "you", SessionLabel: ""},
	}
	require.Len(t, emitted, len(want))
	for id, actor := range want {
		require.Contains(t, emitted, id)
		require.Equal(t, actor, emitted[id].Actor)
	}
	require.Equal(t, forged.Presentation.Message, emitted[renderer.ID].Presentation.Message)
	require.Equal(t, forged.Presentation.Message, emitted[plugin.ID].Presentation.Message)
	require.Empty(t, emitted[agent.ID].Presentation.Message)
	updated, err := frontend.SetPresentation(caller, sdk.SetPresentationRequest{ID: agent.ID, Read: new(true)})
	require.NoError(t, err)
	require.Equal(t, want[agent.ID], updated.Actor)

	view, err := frontend.Snapshot(caller)
	require.NoError(t, err)
	assertFrontendActors(t, want, view)
	attached, err := frontend.Attach(caller, sub.ID)
	require.NoError(t, err)
	assertFrontendActors(t, want, attached)
	next, err := frontend.Subscribe(caller)
	require.NoError(t, err)
	assertFrontendActors(t, want, next.Snapshot)

	reopened, err := NewService(root, nil)
	require.NoError(t, err)
	require.Nil(t, reopened.LoadFailure())
	assertFrontendActors(t, want, reopened.Snapshot())
	require.Equal(t, actorTestSession, reopened.state.Records[agent.ID].Actor.SessionID)
}

func assertFrontendActors(t *testing.T, want map[string]*Actor, snapshot Snapshot) {
	t.Helper()
	data, err := json.Marshal(snapshot)
	require.NoError(t, err)
	require.NotContains(t, string(data), actorTestSession)
	var wire struct {
		Records []struct {
			ID    string          `json:"id"`
			Actor json.RawMessage `json:"actor"`
		} `json:"records"`
	}
	require.NoError(t, json.Unmarshal(data, &wire))
	require.Len(t, wire.Records, len(want))
	for _, record := range wire.Records {
		actor, ok := want[record.ID]
		require.True(t, ok, "unexpected activity ID %s", record.ID)
		if actor == nil {
			require.Empty(t, record.Actor)
			continue
		}
		if actor.Kind == "agent" {
			require.JSONEq(t, `{"kind":"agent","sessionLabel":"22222222"}`, string(record.Actor))
		} else {
			require.JSONEq(t, `{"kind":"you"}`, string(record.Actor))
		}
	}
}

func TestNativeDeniedOutcomeSurvivesReloadAndCannotBeReportedByProducers(t *testing.T) {
	s, root := testService(t)
	for _, owner := range []string{"ui", "plugin:alpha:generation"} {
		require.NoError(t, s.ActivateProducer(owner))
		spec := taskSpec("Producer task")
		if owner != "ui" {
			spec.Source = &sdk.Source{PluginID: "alpha", ConnectionID: "", Resource: nil}
		}
		task, err := s.BeginOwnedTask(owner, spec, nil)
		require.NoError(t, err)
		_, err = s.FinishOwnedTask(owner, sdk.FinishTaskRequest{ID: task.ID, State: "denied"})
		require.ErrorContains(t, err, "invalid terminal state")
		_, err = s.FinishOwnedTask(owner, sdk.FinishTaskRequest{ID: task.ID, State: "succeeded"})
		require.NoError(t, err)
	}

	const owner = "native:alpha"
	task, err := s.BeginOwnedTask(owner, taskSpec("Native task"), nil)
	require.NoError(t, err)
	finished, err := s.FinishOwnedTask(owner, sdk.FinishTaskRequest{ID: task.ID, State: "denied"})
	require.NoError(t, err)
	require.NotEmpty(t, finished.FinishedAt)
	loaded, err := NewService(root, nil)
	require.NoError(t, err)
	require.Nil(t, loaded.LoadFailure())
	recovered, err := loaded.CurrentOwnedTask(owner, task.ID)
	require.NoError(t, err)
	require.Equal(t, "denied", recovered.Task.State)
	require.Equal(t, finished.FinishedAt, recovered.FinishedAt)
}

func TestAgentActorIsDurableAndRequiresNativeHostProvenance(t *testing.T) {
	s, root := testService(t)
	const owner = "native:alpha"
	source := sdk.Source{PluginID: "alpha", ConnectionID: "cluster", Resource: nil}
	started, err := s.BeginAgentTask(owner, source, "Restart", actorTestSession)
	require.NoError(t, err)
	_, err = s.FinishOwnedTask(owner, sdk.FinishTaskRequest{ID: started.ID, State: "denied"})
	require.NoError(t, err)
	loaded, err := NewService(root, nil)
	require.NoError(t, err)
	require.Nil(t, loaded.LoadFailure())
	stored := loaded.state.Records[started.ID]
	require.Equal(t, &storedActor{Kind: "agent", SessionID: actorTestSession}, stored.Actor)

	for _, tc := range []struct {
		name   string
		mutate func(*storedRecord)
		want   string
	}{
		{"plugin owner", func(v *storedRecord) { v.Owner = "plugin:alpha:generation" }, "host-owned"},
		{"invalid session", func(v *storedRecord) { v.Actor.SessionID = "client-asserted identity" }, "invalid agent activity session"},
		{"human with session", func(v *storedRecord) { v.Actor.Kind = "you" }, "must not include a session"},
		{"invalid display", func(v *storedRecord) { v.Record.Presentation.Message = "You" }, "invalid agent activity projection"},
		{"plugin denial", func(v *storedRecord) { v.Owner, v.Actor = "plugin:alpha:generation", nil }, "invalid task state"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := stored
			actor := *bad.Actor
			bad.Actor = &actor
			tc.mutate(&bad)
			data, marshalErr := json.Marshal(diskState{
				Version: activityDiskVersion, Revision: bad.Record.Revision, Records: map[string]storedRecord{started.ID: bad},
			})
			require.NoError(t, marshalErr)
			_, decodeErr := decodePersistedState(data)
			require.ErrorContains(t, decodeErr, tc.want)
		})
	}
}
