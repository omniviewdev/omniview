package activity

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
)

const actorTestSession = "22222222-2222-4222-8222-222222222222"

// hostRealm is a realm that has seen the host create one window, and what a test needs of it: the realm, the window, and the principal the realm issued for it.
func hostRealm(t *testing.T, id uint) (*invocation.WindowRealm, application.Window, invocation.Principal) {
	t.Helper()
	var create func(application.Window)
	realm := invocation.NewWindowRealm(nil, invocation.WithNativeWindowCreation(func(fn func(application.Window)) { create = fn }))
	window := batchTestWindow{activityTestWindow: activityTestWindow{Window: nil, id: id}}
	create(window)
	scope := realm.ScopeForWindow(window)
	require.NotNil(t, scope)
	return realm, window, scope.Principal()
}

func TestFrontendActivityActorCannotBeForgedByPresentation(t *testing.T) {
	s, root := testService(t)
	realm, _, host := hostRealm(t, 1)
	s.hostWindows = realm
	frontend := &FrontendService{Service: s, Realm: realm}
	caller := invocation.WithNativeWindowID(batchTestCaller(1), 1)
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
	agent, err := s.BeginAgentTask(owner, sdk.Source{PluginID: "alpha", ConnectionID: "", Resource: nil}, "Restart", actorTestSession, nil)
	require.NoError(t, err)
	user, err := s.BeginUserActionTask(owner, taskSpec("Update"), nil)
	require.NoError(t, err)

	// An event is heard by every window and socket, whichever subscription it was built for: it names the kind of the actor and no session label. The replies to the host's
	// own window (the record that a presentation control returns, a snapshot, the end of an attachment and a subscription) name the label besides.
	events := map[string]*Actor{
		renderer.ID: nil,
		plugin.ID:   nil,
		native.ID:   nil,
		agent.ID:    {Kind: "agent", SessionLabel: ""},
		user.ID:     {Kind: "you", SessionLabel: ""},
	}
	want := maps.Clone(events)
	want[agent.ID] = &Actor{Kind: "agent", SessionLabel: "22222222"}
	require.Len(t, emitted, len(events))
	for id, actor := range events {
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

	reopened, err := NewService(root, nil, WithHostWindows(realm))
	require.NoError(t, err)
	require.Nil(t, reopened.LoadFailure())
	assertFrontendActors(t, want, reopened.snapshotFor(host))
	require.Equal(t, actorTestSession, reopened.state.Records[agent.ID].Actor.SessionID)
}

// The label of an agent session is shown to a window the host created itself, in what it is answered, and to no other viewer: a page of a browser and a session of the audit
// gateway read the same records, and with the label and the identifier of a run of an action they could tell which session acted on which resource. A window that another realm
// marked is not the host's, and a viewer that no window made is shown none. The kind of the actor is shown to every viewer, in a snapshot and in a change alike. A change is an
// event, which the application's emit delivers to every window and every socket whichever subscription it was built for, and no event carries the label, not even the one that
// is built for a window of the host: a window of the host reads it in a snapshot.
func TestOnlyAHostWindowIsShownTheSessionLabelOfAnAgent(t *testing.T) {
	s, root := testService(t)
	realm, _, host := hostRealm(t, 1)
	_, _, elsewhere := hostRealm(t, 1)
	s.hostWindows = realm
	gone := func(string) application.Window { return nil }
	viewers := map[string]struct {
		principal invocation.Principal
		label     string
	}{
		"a window the host created":      {host, "22222222"},
		"a page of a browser":            {invocation.ForWindow(gone, "page-1", nil).Principal(), ""},
		"a session of the audit gateway": {invocation.ForWindow(gone, "audit-session-1", nil).Principal(), ""},
		"a window another realm marked":  {elsewhere, ""},
		"an agent":                       {invocation.ForAgent(actorTestSession).Principal(), ""},
		"no principal":                   {invocation.Principal{}, ""},
	}
	topics := make(map[string]string)
	changes := make(map[string]Change)
	s.emit = func(topic string, change Change) { changes[topic] = change }
	for name, viewer := range viewers {
		sub, err := s.subscribeFor("view:"+name, viewer.principal)
		require.NoError(t, err)
		_, err = s.attachFor("view:"+name, sub.ID, viewer.principal, nil, false)
		require.NoError(t, err)
		topics[name] = "activity/change/" + sub.ID
	}

	agent, err := s.BeginAgentTask("native:alpha", sdk.Source{PluginID: "alpha", ConnectionID: "", Resource: nil}, "Restart", actorTestSession, nil)
	require.NoError(t, err)

	for name, viewer := range viewers {
		snapshot := nativeActionView(t, s.snapshotFor(viewer.principal), agent.ID)
		require.NotNil(t, snapshot.Actor, name)
		require.Equal(t, "agent", snapshot.Actor.Kind, name)
		require.Equal(t, viewer.label, snapshot.Actor.SessionLabel, "%s: what a snapshot shows", name)
		require.Contains(t, changes, topics[name], name)
		changed := changes[topics[name]]
		require.Len(t, changed.Records, 1, name)
		require.Equal(t, "agent", changed.Records[0].Actor.Kind, name)
		require.Empty(t, changed.Records[0].Actor.SessionLabel, "%s: a change shows the label to no viewer", name)
		wire, marshalErr := json.Marshal(changed)
		require.NoError(t, marshalErr)
		require.NotContains(t, string(wire), actorTestSession[:8], "%s: the session is named nowhere in what the emit delivers", name)
		require.NotContains(t, string(wire), "sessionLabel", name)
	}

	bare, err := NewService(root, nil)
	require.NoError(t, err)
	require.Empty(t, nativeActionView(t, bare.snapshotFor(host), agent.ID).Actor.SessionLabel, "a service that was told no realm shows no viewer a label, a window of the host included")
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

func TestRunOriginPersistsGrantAndHashWithoutBroadcastingThem(t *testing.T) {
	s, root := testService(t)
	realm, _, host := hostRealm(t, 1)
	s.hostWindows = realm
	sub, err := s.subscribeFor("view", host)
	require.NoError(t, err)
	_, err = s.attachFor("view", sub.ID, host, nil, false)
	require.NoError(t, err)
	var change Change
	s.emit = func(_ string, emitted Change) { change = emitted }

	const grant = "grant-0055:opaque/suffix"
	const owner = "native:fixture-plugin"
	origin := access.Origin{
		Kind: "rollback", CheckID: "fixture-check", CheckVersion: "2", FindingID: "finding-1", FixID: "repair",
		EvidenceHash: strings.Repeat("a", 64), OfRun: "original",
	}
	supplied := origin
	spec := taskSpec("Repair")
	spec.Source = &sdk.Source{PluginID: "fixture-plugin"}
	started, err := s.BeginAutomationTask(owner, spec, grant, &supplied)
	require.NoError(t, err)
	supplied.CheckID = "changed after begin"
	_, err = s.FinishOwnedTask(owner, sdk.FinishTaskRequest{ID: started.ID, State: stateSucceeded})
	require.NoError(t, err)
	require.Len(t, change.Records, 1)
	event := change.Records[0]
	require.Equal(t, &Actor{Kind: "automation"}, event.Actor)
	public := origin
	public.EvidenceHash = ""
	require.Equal(t, &public, event.Origin)
	wire, err := json.Marshal(change)
	require.NoError(t, err)
	require.NotContains(t, string(wire), grant[:8])
	require.NotContains(t, string(wire), "evidenceHash")
	event.Origin.FixID = "changed by a viewer"
	require.Equal(t, &public, s.Snapshot().Records[0].Origin)
	require.Empty(t, s.Snapshot().Records[0].Actor.SessionLabel)

	loaded, err := NewService(root, nil, WithHostWindows(realm))
	require.NoError(t, err)
	require.Nil(t, loaded.LoadFailure())
	stored := loaded.state.Records[started.ID]
	require.Equal(t, &storedActor{Kind: "automation", SessionID: grant}, stored.Actor)
	require.Equal(t, &origin, stored.Origin)
	shown := nativeActionView(t, loaded.snapshotFor(host), started.ID)
	require.Equal(t, &Actor{Kind: "automation", SessionLabel: grant[:8]}, shown.Actor)
	require.Equal(t, &public, shown.Origin)
	shown.Origin.OfRun = "changed in a reply"
	require.Equal(t, &origin, loaded.state.Records[started.ID].Origin)

	for _, tc := range []struct {
		name   string
		mutate func(*storedRecord)
		want   string
	}{
		{"no actor", func(r *storedRecord) { r.Actor = nil }, "activity origin requires an attributed individual run"},
		{"bad grant", func(r *storedRecord) { r.Actor.SessionID = "short" }, "invalid automation activity grant"},
		{"no reference", func(r *storedRecord) { r.Origin.OfRun = "" }, "invalid activity origin"},
		{"no evidence", func(r *storedRecord) { r.Origin.EvidenceHash = "" }, "invalid activity origin"},
		{"forged owner", func(r *storedRecord) { r.Owner = "plugin:fixture-plugin:generation" }, "activity actor requires a host-owned task"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := stored
			bad.Actor, bad.Origin = new(*stored.Actor), new(*stored.Origin)
			tc.mutate(&bad)
			data, marshalErr := json.Marshal(diskState{
				Version: activityDiskVersion, Revision: bad.Record.Revision, Records: map[string]storedRecord{started.ID: bad},
			})
			require.NoError(t, marshalErr)
			_, _, decodeErr := decodePersistedState(data)
			require.ErrorContains(t, decodeErr, tc.want)
		})
	}
}

func TestRunOriginRejectsInvalidActivityProvenance(t *testing.T) {
	s, _ := testService(t)
	const owner = "native:fixture-plugin"
	for _, grant := range []string{"", "short", "<unsafe>", "grant.01", "grant-00\xff", "grant-00\n"} {
		_, err := s.BeginAutomationTask(owner, taskSpec("Repair"), grant, nil)
		require.ErrorContains(t, err, "invalid automation activity grant")
	}
	_, err := s.BeginAutomationTask(owner, taskSpec("Repair"), "grant-01", &access.Origin{Kind: "fix"})
	require.ErrorContains(t, err, "invalid activity origin")
	require.Empty(t, s.Snapshot().Records)
}

func TestAgentActorIsDurableAndRequiresNativeHostProvenance(t *testing.T) {
	s, root := testService(t)
	const owner = "native:alpha"
	source := sdk.Source{PluginID: "alpha", ConnectionID: "cluster", Resource: nil}
	started, err := s.BeginAgentTask(owner, source, "Restart", actorTestSession, nil)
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
			_, _, decodeErr := decodePersistedState(data)
			require.ErrorContains(t, decodeErr, tc.want)
		})
	}
}
