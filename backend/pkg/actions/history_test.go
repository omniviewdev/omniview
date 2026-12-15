package actions

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/appstate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type testRunHistoryFunc func(context.Context, RunStart) RunObserver

func (f testRunHistoryFunc) BindActionRun(ctx context.Context, start RunStart) RunObserver {
	return f(ctx, start)
}

type testRunObserver struct {
	affected func(*sdkaction.AffectedFrame)
	finish   func(sdkaction.Outcome)
}

func (o testRunObserver) Affected(frame *sdkaction.AffectedFrame) {
	if o.affected != nil {
		o.affected(frame)
	}
}

func (o testRunObserver) Finish(outcome sdkaction.Outcome) { o.finish(outcome) }

type testReservingRunObserver struct {
	testRunObserver
	reserve func(sdkaction.Outcome)
}

func (o testReservingRunObserver) ReserveFinish(outcome sdkaction.Outcome) { o.reserve(outcome) }

type testFinishedRun struct {
	id      string
	outcome sdkaction.Outcome
}

type testRunHistory struct {
	starts chan RunStart
	ends   chan testFinishedRun
}

func newTestRunHistory() *testRunHistory {
	return &testRunHistory{starts: make(chan RunStart, 8), ends: make(chan testFinishedRun, 8)}
}

func (h *testRunHistory) BindActionRun(_ context.Context, start RunStart) RunObserver {
	h.starts <- start
	return testRunObserver{finish: func(outcome sdkaction.Outcome) {
		h.ends <- testFinishedRun{id: start.RunID, outcome: outcome}
	}}
}

func (h *testRunHistory) requireEnd(t *testing.T, id string, outcome sdkaction.Outcome) {
	t.Helper()
	require.Equal(t, testFinishedRun{id: id, outcome: outcome}, receiveConsentTest(t, h.ends))
}

func TestRunHistoryHashesOnlyClosedSafeParameters(t *testing.T) {
	schema := &sdkaction.Schema{AdditionalProperties: new(false), Properties: map[string]sdkaction.SchemaProperty{
		"dryRun":         {Type: sdkaction.SchemaBoolean},
		"replicas":       {Type: sdkaction.SchemaInteger},
		"timeoutSeconds": {Type: sdkaction.SchemaNumber},
		"force":          {Type: sdkaction.SchemaString, Enum: []string{"private-a", "private-b"}},
		"name":           {Type: sdkaction.SchemaString},
		"accessToken":    {Type: sdkaction.SchemaBoolean},
		"password":       {Type: sdkaction.SchemaInteger},
		"key":            {Type: sdkaction.SchemaInteger},
		"customFlag":     {Type: sdkaction.SchemaBoolean},
		"options": {Type: sdkaction.SchemaObject, AdditionalProperties: new(false), Properties: map[string]sdkaction.SchemaProperty{
			"force": {Type: sdkaction.SchemaBoolean},
		}},
	}}
	input := resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
		"name":           {Kind: "string", String: "private-namespace"},
		"force":          {Kind: "string", String: "private-a"},
		"password":       {Kind: "int64", Int: "12345"},
		"key":            {Kind: "uint64", Uint: "11223344"},
		"accessToken":    {Kind: "bool", Bool: true},
		"customFlag":     {Kind: "bool", Bool: true},
		"options":        {Kind: "map", Map: map[string]resourcev2.Value{"force": {Kind: "bool", Bool: true}}},
		"dryRun":         {Kind: "bool", Bool: false},
		"replicas":       {Kind: "uint64", Uint: "18446744073709551615"},
		"timeoutSeconds": {Kind: "double", Double: 1.25},
	}}
	hasher := newRunParamsHasher()
	expectedHMAC := func(canonical string) string {
		mac := hmac.New(sha256.New, hasher.key[:])
		_, _ = mac.Write([]byte(canonical))
		return hex.EncodeToString(mac.Sum(nil))
	}
	const canonical = `{"dryRun":{"kind":"bool","value":false},"replicas":{"kind":"uint64","value":"18446744073709551615"},"timeoutSeconds":{"kind":"double","value":1.25}}`
	want := expectedHMAC(canonical)
	require.Equal(t, want, hasher.paramsHash(schema, input))

	input.Map = map[string]resourcev2.Value{
		"timeoutSeconds": {Kind: "double", Double: 1.25},
		"replicas":       {Kind: "uint64", Uint: "18446744073709551615"},
		"dryRun":         {Kind: "bool", Bool: false},
		"force":          {Kind: "string", String: "private-b"},
		"password":       {Kind: "int64", Int: "54321"},
		"key":            {Kind: "uint64", Uint: "99887766"},
		"accessToken":    {Kind: "bool", Bool: false},
		"customFlag":     {Kind: "bool", Bool: false},
		"options":        {Kind: "map", Map: map[string]resourcev2.Value{"force": {Kind: "bool", Bool: false}}},
		"count":          {Kind: "int64", Int: "19"}, // Undeclared even though the name itself can qualify.
	}
	require.Equal(t, want, hasher.paramsHash(schema, input))
	input.Map["dryRun"] = resourcev2.Value{Kind: "bool", Bool: true}
	require.NotEqual(t, want, hasher.paramsHash(schema, input))
	input.Map["dryRun"] = resourcev2.Value{Kind: "bool", Bool: false}
	input.Map["replicas"] = resourcev2.Value{Kind: "uint64", Uint: "18446744073709551614"}
	require.NotEqual(t, want, hasher.paramsHash(schema, input), "adjacent uint64s must not collapse through float64")
	for _, open := range []*bool{nil, new(true)} {
		schema.AdditionalProperties = open
		require.Equal(t, expectedHMAC("{}"), hasher.paramsHash(schema, input))
	}
	require.Equal(t, expectedHMAC("{}"), hasher.paramsHash(nil, input))
}

func TestRunHistoryNativeBindsAndFinishesOnce(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	descriptor := &fixture.list[0]
	descriptor.Scope, descriptor.Effect = sdkaction.ScopeInstance, sdkaction.EffectWrite
	request := recorderInstanceRequest(fixture, "object", new("incarnation"))
	request.ExpectedDescriptor = descriptor
	service := newRecorderTestService(t)
	history := newTestRunHistory()
	notices := make(chan recorderNotice, 8)
	recorder := NewRecorder(service, func(plugin, id string, err error, unavailable bool) {
		notices <- recorderNotice{plugin: plugin, id: id, err: err, unavailable: unavailable}
	}, history)
	for _, tc := range []struct {
		outcome sdkaction.Outcome
		event   sdkaction.EventType
	}{
		{sdkaction.OutcomeSucceeded, sdkaction.EventComplete},
		{sdkaction.OutcomeFailed, sdkaction.EventError},
		{sdkaction.OutcomeCancelled, sdkaction.EventCancelled},
		{sdkaction.OutcomeUnknown, sdkaction.EventUnknown},
		{sdkaction.OutcomeDenied, ""},
	} {
		t.Run(string(tc.outcome), func(t *testing.T) {
			ctx := batchRecorderTestContext(t, request)
			recording, err := recorder.Begin(ctx, pipelineGuardPlugin, request, nil, "")
			require.NoError(t, err)
			start := receiveConsentTest(t, history.starts)
			row := recording.Current()
			created, err := time.Parse(time.RFC3339Nano, row.CreatedAt)
			require.NoError(t, err)
			require.Equal(t, row.ID, start.RunID)
			require.Equal(t, row.Action.Digest, start.DescriptorDigest)
			require.Equal(t, created, start.Started)
			require.Equal(t, "person", start.ActorKind)
			require.Empty(t, start.SessionLabel)
			require.Empty(t, start.RetryOf)
			require.Empty(t, start.ParentID)
			require.Equal(t, pipelineGuardPlugin, start.PluginID)
			wantRequest := request
			wantRequest.Input = resourcev2.Value{}
			require.Equal(t, wantRequest, start.Request)

			if tc.outcome == sdkaction.OutcomeDenied {
				denyRecording(recording, nil)
			} else {
				event := ActionEventDTO{Type: tc.event}
				if tc.outcome == sdkaction.OutcomeSucceeded {
					event.Activity = &sdkactivity.Presentation{} // Force the activity fallback.
				}
				recording.Observe(ActionSnapshot{Sequence: 1, Terminal: true, Event: event})
			}
			recording.Observe(ActionSnapshot{Sequence: 2, Terminal: true, Event: ActionEventDTO{Type: sdkaction.EventComplete}})
			denyRecording(recording, nil)
			history.requireEnd(t, row.ID, tc.outcome)
			require.Empty(t, history.ends)
			require.Equal(t, string(tc.outcome), recording.Current().Task.State)
			if tc.outcome == sdkaction.OutcomeSucceeded {
				notice := receiveConsentTest(t, notices)
				require.ErrorIs(t, notice.err, hostactivity.ErrTaskPresentation)
				require.False(t, notice.unavailable)
			}
		})
	}
}

func TestRunHistoryBatchLinksOnlyChildrenAndPreservesSkipped(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	descriptor := &fixture.list[0]
	descriptor.Scope, descriptor.Effect = sdkaction.ScopeInstance, sdkaction.EffectWrite
	first := recorderInstanceRequest(fixture, "first", new("first-uid"))
	second := recorderInstanceRequest(fixture, "second", new("second-uid"))
	first.ExpectedDescriptor, second.ExpectedDescriptor = descriptor, descriptor
	requests := []resourcev2.ActionRequest{first, second}
	history := newTestRunHistory()
	recorder, ok := NewRecorder(newRecorderTestService(t), nil, history).(*nativeRecorder)
	require.True(t, ok)
	parent, children, err := recorder.beginBatch(batchRecorderTestContext(t, first), pipelineGuardPlugin, "Change resources", requests, nil)
	require.NoError(t, err)
	for i, request := range requests {
		start := receiveConsentTest(t, history.starts)
		require.Equal(t, parent.ID(), start.ParentID)
		require.Equal(t, children[i].ID(), start.RunID)
		require.Equal(t, request.Reference, start.Request.Reference)
		require.Empty(t, start.RetryOf)
	}
	require.Empty(t, history.starts)

	skipBatchRecording(children[0], sdkactivity.Presentation{})
	children[0].Observe(ActionSnapshot{Sequence: 2, Terminal: true, Event: ActionEventDTO{Type: sdkaction.EventComplete}})
	children[1].Observe(ActionSnapshot{Sequence: 1, Terminal: true, Event: cancelledActionEvent()})
	denyRecording(parent, nil)
	history.requireEnd(t, children[0].ID(), "skipped")
	history.requireEnd(t, children[1].ID(), sdkaction.OutcomeCancelled)
	require.Empty(t, history.ends)
}

func TestRunHistoryRetryLinksFirstAttemptWithoutReplay(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	descriptor := &fixture.list[0]
	descriptor.Effect = sdkaction.EffectWrite
	descriptor.ParamsSchema = &sdkaction.Schema{AdditionalProperties: new(false), Properties: map[string]sdkaction.SchemaProperty{
		"replicas": {Type: sdkaction.SchemaInteger},
	}}
	hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
	history := newTestRunHistory()
	hub.SetRecorder(NewRecorder(newRecorderTestService(t), nil, history))
	hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) { return false, nil })))
	request := pipelineGuardRequest(fixture)
	request.Input.Map = map[string]resourcev2.Value{"replicas": {Kind: "int64", Int: "1"}}
	provider.replyErr = resourcev2.NewError("CONFLICT", "provider refused the request")
	_, err := hub.Action(ctx, pipelineGuardPlugin, request)
	requirePipelineCode(t, err, "CONFLICT")
	root := receiveConsentTest(t, history.starts)
	history.requireEnd(t, root.RunID, sdkaction.OutcomeFailed)

	previous := root
	for _, replicas := range []string{"2", "3"} {
		request.Input.Map["replicas"] = resourcev2.Value{Kind: "int64", Int: replicas}
		retry, retryErr := hub.RetryAction(ctx, pipelineGuardPlugin, RetryRequest{Request: request, RetryOf: previous.RunID})
		requirePipelineCode(t, retryErr, "DECLINED")
		start := receiveConsentTest(t, history.starts)
		require.Equal(t, retry.ID, start.RunID)
		require.NotEqual(t, previous.RunID, start.RunID)
		require.Equal(t, root.RunID, start.RetryOf)
		require.Empty(t, start.ParentID)
		require.Equal(t, root.DescriptorDigest, start.DescriptorDigest)
		require.NotEqual(t, previous.ParamsHash, start.ParamsHash)
		history.requireEnd(t, start.RunID, sdkaction.OutcomeDenied)
		previous = start
	}
	_, err = hub.RetryAction(ctx, pipelineGuardPlugin, RetryRequest{Request: request, RetryOf: root.RunID})
	requirePipelineCode(t, err, "CONFLICT")
	require.EqualValues(t, 1, provider.dispatches.Load())
	require.Empty(t, history.starts)
	require.Empty(t, history.ends)
}

func TestRunHistoryRawDeleteBindsExactTargetWithHostDigest(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	hub, _, _ := newPipelineGuardHub(t, fixture, nil)
	native := recorderInstanceRequest(fixture, "object", new("delete-uid"))
	history := newTestRunHistory()
	hub.SetRecorder(NewRecorder(newRecorderTestService(t), nil, history))
	startsAtConsent := make(chan int, 2)
	hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
		startsAtConsent <- len(history.starts)
		return false, nil
	})))
	target := referenceTarget(pipelineGuardPlugin, native.Route, native.Reference)
	target.Action = "delete"
	ctx, err := invocation.NewBoundary(nil).Admit(invocation.NewScope(invocation.KindWindow).Context(t.Context()), "resource.Mutate", target)
	require.NoError(t, err)
	var previous RunStart
	for _, consentDigest := range []string{"old-catalog", "new-catalog"} {
		input := resourcev2.MutationRequest{Route: native.Route, Reference: native.Reference, Operation: "delete",
			Input: resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"force": {Kind: "bool", Bool: previous.RunID != ""}}},
		}
		_, attempt, deleteErr := hub.ConfirmDelete(ctx, t.Context(), "generation", consentDigest, 1, input)
		require.Error(t, deleteErr)
		require.Nil(t, attempt)
		require.Equal(t, 1, receiveConsentTest(t, startsAtConsent))
		start := receiveConsentTest(t, history.starts)
		require.Equal(t, DeleteActionID, start.Request.Action)
		require.Equal(t, native.Reference, start.Request.Reference)
		require.Equal(t, native.Route, start.Request.Route)
		require.Empty(t, start.Request.Input)
		require.Regexp(t, `^[a-f0-9]{64}$`, start.DescriptorDigest)
		require.Regexp(t, `^[a-f0-9]{64}$`, start.ParamsHash)
		if previous.RunID != "" {
			require.Equal(t, previous.DescriptorDigest, start.DescriptorDigest)
			require.Equal(t, previous.ParamsHash, start.ParamsHash)
		}
		history.requireEnd(t, start.RunID, sdkaction.OutcomeDenied)
		previous = start
	}
}

func TestRunHistoryFinishSurvivesActivityStoreFailureWithoutReplay(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	fixture.list[0].Effect = sdkaction.EffectWrite
	hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
	root := appstate.NewTestService(t).RootDir()
	service, err := hostactivity.NewService(root, nil)
	require.NoError(t, err)
	blocked := false
	t.Cleanup(func() {
		if blocked {
			require.NoError(t, root.Remove("activities.json"))
		}
		require.NoError(t, service.Shutdown())
	})
	history := newTestRunHistory()
	notices := make(chan recorderNotice, 2)
	hub.SetRecorder(NewRecorder(service, func(plugin, id string, err error, unavailable bool) {
		notices <- recorderNotice{plugin: plugin, id: id, err: err, unavailable: unavailable}
	}, testRunHistoryFunc(func(ctx context.Context, start RunStart) RunObserver {
		require.NoError(t, root.Remove("activities.json"))
		require.NoError(t, root.MkdirAll("activities.json", 0700))
		blocked = true
		return history.BindActionRun(ctx, start)
	})))
	request := pipelineGuardRequest(fixture)
	require.NoError(t, root.Remove("activities.json"))
	require.NoError(t, root.MkdirAll("activities.json", 0700))
	blocked = true
	_, err = hub.Action(ctx, pipelineGuardPlugin, request)
	require.Error(t, err)
	require.Zero(t, provider.dispatches.Load())
	require.Empty(t, history.starts, "failed activity admission must not bind history")
	require.NoError(t, root.Remove("activities.json"))
	blocked = false

	_, err = hub.Action(ctx, pipelineGuardPlugin, request)
	require.NoError(t, err)
	start := receiveConsentTest(t, history.starts)
	history.requireEnd(t, start.RunID, sdkaction.OutcomeSucceeded)
	notice := receiveConsentTest(t, notices)
	require.Equal(t, start.RunID, notice.id)
	require.Error(t, notice.err)
	require.True(t, notice.unavailable)
	require.NoError(t, root.Remove("activities.json"))
	blocked = false
	require.EqualValues(t, 1, provider.dispatches.Load())
	require.Empty(t, history.starts)
	require.Empty(t, history.ends)
}

func TestRunHistoryReservesOutcomeBeforeActivityPublication(t *testing.T) {
	for _, actor := range []string{"person", "agent"} {
		t.Run(actor, func(t *testing.T) {
			publishing, release := make(chan struct{}), make(chan struct{})
			releasePublication := sync.OnceFunc(func() { close(release) })
			defer releasePublication()
			service, err := hostactivity.NewService(appstate.NewTestService(t).RootDir(), func(_ string, change hostactivity.Change) {
				for _, record := range change.Records {
					if record.Task != nil && record.Task.State == "succeeded" {
						close(publishing)
						<-release
					}
				}
			})
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, service.Shutdown()) })
			sub, err := service.Subscribe("history-reservation")
			require.NoError(t, err)
			_, err = service.Attach("history-reservation", sub.ID)
			require.NoError(t, err)

			var run Recording
			type reservation struct {
				outcome sdkaction.Outcome
				state   string
			}
			reserved := make(chan reservation, 2)
			ends := make(chan sdkaction.Outcome, 2)
			history := testRunHistoryFunc(func(context.Context, RunStart) RunObserver {
				return testReservingRunObserver{
					testRunObserver: testRunObserver{finish: func(outcome sdkaction.Outcome) { ends <- outcome }},
					reserve: func(outcome sdkaction.Outcome) {
						reserved <- reservation{outcome: outcome, state: run.Current().Task.State}
					},
				}
			})
			fixture := newRegistryFixture(t, 1, 1)
			fixture.list[0].Effect = sdkaction.EffectWrite
			request := pipelineGuardRequest(fixture)
			request.ExpectedDescriptor = &fixture.list[0]
			if actor == "agent" {
				agentCtx, agent, beginErr := NewAgentRecorder(service, history).Begin(t.Context(), access.Confirmation{
					PluginID: pipelineGuardPlugin, SessionID: agentTestSession,
				})
				require.NoError(t, beginErr)
				run = agent
				agent.BindEvidence(agentCtx, pipelineGuardPlugin, request)
			} else {
				run, err = NewRecorder(service, nil, history).Begin(batchRecorderTestContext(t, request), pipelineGuardPlugin, request, nil, "")
				require.NoError(t, err)
			}

			done := make(chan struct{})
			go func() {
				run.Observe(ActionSnapshot{Sequence: 1, Terminal: true, Event: ActionEventDTO{Type: sdkaction.EventComplete}})
				close(done)
			}()
			receiveConsentTest(t, publishing)
			select {
			case observed := <-reserved:
				require.Equal(t, reservation{outcome: sdkaction.OutcomeSucceeded, state: "starting"}, observed)
			default:
				t.Fatal("history could lose the known outcome while activity publication is blocked")
			}
			require.Empty(t, ends)
			releasePublication()
			receiveConsentTest(t, done)
			require.Equal(t, sdkaction.OutcomeSucceeded, receiveConsentTest(t, ends))
		})
	}
}

func TestRunHistoryDoesNotAttributeHostLifecycleToPerson(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	fixture.list[0].Effect = sdkaction.EffectWrite
	hub, provider, _ := newPipelineGuardHub(t, fixture, nil)
	history := newTestRunHistory()
	service := newRecorderTestService(t)
	hub.SetRecorder(NewRecorder(service, nil, history))
	_, err := hub.Action(invocation.HostContext(t.Context()), pipelineGuardPlugin, pipelineGuardRequest(fixture))
	require.NoError(t, err)
	require.EqualValues(t, 1, provider.dispatches.Load())
	records := service.Snapshot().Records
	require.Len(t, records, 1)
	require.Equal(t, "succeeded", records[0].Task.State)
	require.Nil(t, records[0].Actor)
	require.Empty(t, history.starts)
	require.Empty(t, history.ends)
}

func TestRunHistoryDoesNotReplayActivityOrRecordReads(t *testing.T) {
	root := appstate.NewTestService(t).RootDir()
	service, err := hostactivity.NewService(root, nil)
	require.NoError(t, err)
	fixture := newRegistryFixture(t, 1, 1)
	descriptor := &fixture.list[0]
	descriptor.Effect = sdkaction.EffectWrite
	request := pipelineGuardRequest(fixture)
	request.ExpectedDescriptor = descriptor
	recording, err := NewRecorder(service, nil, nil).Begin(batchRecorderTestContext(t, request), pipelineGuardPlugin, request, nil, "")
	require.NoError(t, err)
	recording.Observe(ActionSnapshot{Sequence: 1, Terminal: true, Event: ActionEventDTO{Type: sdkaction.EventUnknown}})
	require.NoError(t, service.Shutdown())

	reopened, err := hostactivity.NewService(root, nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, reopened.Shutdown()) })
	descriptor.Effect = sdkaction.EffectRead
	hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
	history := newTestRunHistory()
	hub.SetRecorder(NewRecorder(reopened, nil, history))
	request.ExpectedDescriptor = nil
	_, err = hub.Action(ctx, pipelineGuardPlugin, request)
	require.NoError(t, err)
	require.EqualValues(t, 1, provider.dispatches.Load())
	records := reopened.Snapshot().Records
	require.Len(t, records, 1)
	require.Equal(t, recording.ID(), records[0].ID)
	require.Equal(t, "unknown", records[0].Task.State)
	require.Empty(t, history.starts)
	require.Empty(t, history.ends)
}

func TestRunHistoryAgentBindsOnlyExactEvidenceOnReusedGroup(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	descriptor := &fixture.list[0]
	descriptor.Scope, descriptor.Effect = sdkaction.ScopeInstance, sdkaction.EffectWrite
	descriptor.ParamsSchema = &sdkaction.Schema{AdditionalProperties: new(false), Properties: map[string]sdkaction.SchemaProperty{
		"force": {Type: sdkaction.SchemaBoolean},
	}}
	request := recorderInstanceRequest(fixture, "object", new("agent-uid"))
	request.ExpectedDescriptor = descriptor
	request.Input.Map = map[string]resourcev2.Value{"force": {Kind: "bool", Bool: false}}
	service := newRecorderTestService(t)
	history := newTestRunHistory()
	shared := WithRunParamsKey(history)
	recorder := NewAgentRecorder(service, shared)
	group := access.Confirmation{PluginID: pipelineGuardPlugin, SessionID: agentTestSession, ArgumentsJSON: `{"force":true}`, CredentialID: "credential"}
	_, read, err := recorder.Begin(t.Context(), access.Confirmation{Effect: string(sdkaction.EffectRead)})
	require.NoError(t, err)
	require.Nil(t, read)
	_, unresolved, err := recorder.Begin(t.Context(), group)
	require.NoError(t, err)
	require.NoError(t, unresolved.Finish(sdkaction.OutcomeDenied))
	unresolved.BindEvidence(t.Context(), pipelineGuardPlugin, request) // Do not resurrect a group already ended.
	require.Empty(t, history.starts)
	require.Empty(t, history.ends)

	ctx, run, err := recorder.Begin(t.Context(), group)
	require.NoError(t, err)
	ctx, exact, err := recorder.Begin(ctx, access.Confirmation{PluginID: pipelineGuardPlugin, Effect: string(sdkaction.EffectWrite)})
	require.NoError(t, err)
	exact.BindEvidence(ctx, pipelineGuardPlugin, request)
	start := receiveConsentTest(t, history.starts)
	require.Equal(t, run.ID(), start.RunID)
	require.Equal(t, "agent", start.ActorKind)
	require.Equal(t, "11111111", start.SessionLabel)
	require.Equal(t, request.Reference, start.Request.Reference)
	require.Empty(t, start.Request.Input)
	require.Equal(t, recorder.history.params().paramsHash(descriptor.ParamsSchema, request.Input), start.ParamsHash, "hash the exact arguments, not the group consent")
	changed := request
	changed.Reference.Address.ID = "another-object"
	run.BindEvidence(ctx, pipelineGuardPlugin, changed)
	exact.Observe(ActionSnapshot{Sequence: 1, Terminal: true, Event: ActionEventDTO{Type: sdkaction.EventError}})
	require.NoError(t, run.Finish(sdkaction.OutcomeDenied))
	history.requireEnd(t, run.ID(), sdkaction.OutcomeFailed)
	require.Empty(t, history.starts)
	require.Empty(t, history.ends)

	native, err := NewRecorder(service, nil, shared).Begin(batchRecorderTestContext(t, request), pipelineGuardPlugin, request, nil, "")
	require.NoError(t, err)
	nativeStart := receiveConsentTest(t, history.starts)
	require.Equal(t, start.ParamsHash, nativeStart.ParamsHash, "both recorders use the same process key")
	denyRecording(native, nil)
	history.requireEnd(t, native.ID(), sdkaction.OutcomeDenied)
}

func TestRunHistoryAgentFinishDuringBindPreservesFirstOutcome(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	descriptor := &fixture.list[0]
	descriptor.Effect = sdkaction.EffectWrite
	request := pipelineGuardRequest(fixture)
	request.ExpectedDescriptor = descriptor
	binding, release := make(chan struct{}), make(chan struct{})
	releaseBinding := sync.OnceFunc(func() { close(release) })
	defer releaseBinding()
	ends := make(chan sdkaction.Outcome, 2)
	outcomes := make(chan sdkaction.Outcome, 2)
	var run *AgentRun
	recorder := NewAgentRecorder(newRecorderTestService(t), testRunHistoryFunc(func(context.Context, RunStart) RunObserver {
		close(binding)
		<-release
		return testRunObserver{finish: func(outcome sdkaction.Outcome) {
			observed, _ := run.Outcome()
			outcomes <- observed
			ends <- outcome
		}}
	}))
	ctx, run, err := recorder.Begin(t.Context(), access.Confirmation{PluginID: pipelineGuardPlugin, SessionID: agentTestSession})
	require.NoError(t, err)
	bound := make(chan struct{})
	go func() {
		run.BindEvidence(ctx, pipelineGuardPlugin, request)
		close(bound)
	}()
	receiveConsentTest(t, binding)
	finished := make(chan error, 1)
	go func() { finished <- run.Finish(sdkaction.OutcomeCancelled) }()
	require.NoError(t, receiveConsentTest(t, finished))
	releaseBinding()
	receiveConsentTest(t, bound)
	require.Equal(t, sdkaction.OutcomeCancelled, receiveConsentTest(t, outcomes))
	require.Equal(t, sdkaction.OutcomeCancelled, receiveConsentTest(t, ends))
	require.NoError(t, run.Finish(sdkaction.OutcomeSucceeded))
	require.Empty(t, ends)
}

func TestRunHistoryAffectedFramesReachOnlyActiveObserver(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	descriptor := &fixture.list[0]
	descriptor.Scope, descriptor.Effect, descriptor.Streaming = sdkaction.ScopeInstance, sdkaction.EffectWrite, true
	request := recorderInstanceRequest(fixture, "object", new("target-uid"))
	request.ExpectedDescriptor = descriptor
	ctx := batchRecorderTestContext(t, request)
	frames := make(chan sdkaction.AffectedFrame, 3)
	states := make(chan string, 4)
	var run Recording
	recorder := NewRecorder(newRecorderTestService(t), nil, testRunHistoryFunc(func(context.Context, RunStart) RunObserver {
		return testRunObserver{
			affected: func(frame *sdkaction.AffectedFrame) {
				states <- run.Current().Task.State
				frames <- *frame
			},
			finish: func(sdkaction.Outcome) { states <- run.Current().Task.State },
		}
	}))
	run, err := recorder.Begin(ctx, pipelineGuardPlugin, request, nil, "")
	require.NoError(t, err)
	native, ok := run.(*nativeRecording)
	require.True(t, ok)
	frame := sdkaction.AffectedFrame{Sequence: 1, Resources: []sdkaction.AffectedResource{{
		Type: "pods", ID: "evicted", Incarnation: "evicted-uid", Disposition: sdkaction.DispositionAccepted,
		Scope: []sdkaction.AffectedScope{{Dimension: "namespace", Value: "default"}},
	}}}
	final := sdkaction.AffectedFrame{Sequence: 2, Final: true}
	done := make(chan struct{})
	go func() {
		native.observeAffected(&frame)
		native.observeAffected(&final)
		run.Observe(ActionSnapshot{Sequence: 1, Terminal: true, Event: cancelledActionEvent()})
		native.observeAffected(&frame)
		close(done)
	}()
	receiveConsentTest(t, done)
	require.Equal(t, "starting", receiveConsentTest(t, states))
	require.Equal(t, frame, receiveConsentTest(t, frames))
	require.Equal(t, "starting", receiveConsentTest(t, states))
	require.Equal(t, final, receiveConsentTest(t, frames))
	require.Equal(t, "cancelled", receiveConsentTest(t, states))
	require.Empty(t, frames)
}
