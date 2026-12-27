package actions

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// scriptedApprover is the person: it is shown each question once, in the order the broker offers them, and answers when the test says so.
type scriptedApprover struct {
	asked  chan access.Confirmation
	answer chan bool
	// grant is the approver of the grant of an automation, when the test gives the person one beside it. It is never the person's to answer for, and
	// nothing of the person's is its to answer.
	grant *scriptedApprover
}

func newScriptedApprover() *scriptedApprover {
	return &scriptedApprover{asked: make(chan access.Confirmation, 4), answer: make(chan bool, 1), grant: nil}
}

// rigBroker is the broker of a rig: it asks the person's approver, and the approver of an automation's grant when the test gave the person one. A person given none
// has the broker that the host had before an automation could ask.
func rigBroker(person *scriptedApprover) *Broker {
	if person.grant == nil {
		return NewBroker(person)
	}
	return NewBroker(person, WithAutomation(person.grant))
}

// automationCaller is a call of an automation whose grant is for the connection conn-1 of the plugin p1, which the paths of the table run against, made in no window as
// the host makes it.
func automationCaller(t *testing.T) context.Context {
	t.Helper()
	return invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", pipelineGuardPlugin, "conn-1")).Context(t.Context())
}

func (s *scriptedApprover) Approve(ctx context.Context, req access.Confirmation) (bool, error) {
	select {
	case s.asked <- req:
	case <-ctx.Done():
		return false, ctx.Err()
	}
	select {
	case approved := <-s.answer:
		return approved, nil
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

// testWindows issues the calls of windows the way the host does: each window is admitted by a window realm, so the principal of one of its
// calls ends with the window, and the hub's watch on that ends every question the window asked.
type testWindows struct {
	t        *testing.T
	windows  invocation.AuthenticatedWindows
	scopes   map[uint]*invocation.Scope
	contexts map[uint]context.Context
	opened   map[uint]*commandTestWindow
}

func newTestWindows(t *testing.T) *testWindows {
	return &testWindows{
		t: t, windows: invocation.NewAuthenticatedWindows(invocation.NewWindowRealm(nil)),
		scopes: map[uint]*invocation.Scope{}, contexts: map[uint]context.Context{}, opened: map[uint]*commandTestWindow{},
	}
}

// caller is a call made from window id, which the realm admits when the window first calls.
func (w *testWindows) caller(id uint) context.Context {
	if ctx, ok := w.contexts[id]; ok {
		return ctx
	}
	window := &commandTestWindow{Window: nil, id: id, closing: nil, mu: sync.Mutex{}, events: nil}
	ctx := invocation.WithNativeWindowID(context.WithValue(w.t.Context(), application.WindowKey, window), id)
	_, scope, err := w.windows.AdmitCaller(ctx)
	require.NoError(w.t, err)
	w.contexts[id], w.scopes[id], w.opened[id] = scope.Context(ctx), scope, window
	return w.contexts[id]
}

func (w *testWindows) owner(id uint) string {
	w.caller(id)
	return w.scopes[id].Principal().Owner()
}

// closeWindow closes window id as its user does: the realm retires its principal, and every question its calls asked ends.
func (w *testWindows) closeWindow(id uint) {
	w.caller(id)
	w.opened[id].closing(nil)
}

// pluginUI is a call of the UI of the plugin the request is for, which is mounted in window id and shares its lifetime.
func (w *testWindows) pluginUI(id uint) context.Context {
	w.caller(id)
	return invocation.ForPluginUI(pipelineGuardPlugin, w.scopes[id].Principal()).Context(w.t.Context())
}

// lastRequest gives each request its own context, a child of the call of its window, so that one request alone can stop waiting.
type lastRequest struct {
	t   *testing.T
	end context.CancelFunc
	// unheard has the calls made from now on end without what follows them having heard of it, until it does.
	unheard bool
}

// context is a call of a window as the window's binding follows it.
func (l *lastRequest) context(parent context.Context) context.Context {
	var call context.Context
	if l.unheard {
		late := &unheardCall{Context: parent, ended: new(atomic.Bool), done: make(chan struct{})}
		l.end = func() { late.ended.Store(true) }
		l.t.Cleanup(func() { close(late.done) })
		call = late
	} else {
		ctx, end := context.WithCancel(parent)
		l.t.Cleanup(end)
		l.end = end
		call = ctx
	}
	followed, release := FollowCaller(call)
	l.t.Cleanup(release)
	return followed
}

// unheardCall is a call that has ended and whose followers have not been told: its error says so at once, and what context.AfterFunc was set to do on it
// runs later, as it may with any call. Here it is later than everything the test does.
type unheardCall struct {
	context.Context
	ended *atomic.Bool
	done  chan struct{}
}

func (c *unheardCall) Done() <-chan struct{} { return c.done }

func (c *unheardCall) Err() error {
	if c.ended.Load() {
		return context.Canceled
	}
	return c.Context.Err()
}

func (l *lastRequest) giveUp() { l.end() }

// approverRig drives one path that asks a person before the hub acts, through that path's own entry point.
type approverRig struct {
	// ask starts one request of the path from window id, as that window's person made it, and yields how it ended.
	ask func(window uint) <-chan string
	// giveUp ends the context of the request made last, as a caller does that stops waiting.
	giveUp func()
	// last holds the call of the request made last.
	last *lastRequest
	// closeWindow closes window id, as its user does.
	closeWindow func(window uint)
	// quit is the application ending: the hub revokes every question that stands.
	quit func()
	// foreign makes one request from each kind of caller that is not a window of the person's, and says how it ended.
	foreign map[string]func() string
	// question is the whole question the person must be shown for a request made from window id: written out from the request, not built by
	// the code that builds it. Its id, its instant and its invocation are the broker's and the host's own, and are checked for what they must be.
	question func(window uint) access.Confirmation
	// effects is how many times a request got through to its effect: a call of the provider, or the commit that lets one be made.
	effects func() int
	// perRequest is how many effects one approved request has: a batch of two targets has two.
	perRequest int
	// records is how many runs the host has recorded.
	records func() int
}

// requireQuestion holds the whole question the person was shown to the one the request must produce.
func (r approverRig) requireQuestion(t *testing.T, got access.Confirmation, window uint) {
	t.Helper()
	_, err := uuid.Parse(got.ID)
	require.NoError(t, err, "the broker names each question")
	require.False(t, got.RequestedAt.IsZero(), "the broker stamps the instant it asked")
	require.NotEmpty(t, got.InvocationID)
	want := r.question(window)
	want.ID, want.RequestedAt, want.InvocationID = got.ID, got.RequestedAt, got.InvocationID
	if want.SessionID == "" {
		require.NotEmpty(t, got.SessionID)
		want.SessionID = got.SessionID
	}
	require.Equal(t, want, got)
}

// approverOutcomes is what a path ends with in each case, in the code the host reports it with. A refusal of the person is DECLINED; "ran"
// is a request that was approved and carried out.
type approverOutcomes struct {
	approved, refused, gaveUp, windowClosed, quit string
	// timedOut lists every way the two minutes end. A path that also bounds its own wait by two minutes (bulk, deletion batch, extension command)
	// holds two deadlines of the same instant under a fake clock, and which of them is seen first decides between TIMEOUT and CANCELLED; the
	// request is refused either way.
	timedOut []string
	// first and second are how two requests of one window end when the second is made while the first stands unanswered and the person approves
	// each one that is shown. secondShown says whether the second was put to the person at all: a path that refuses it at once never is.
	first, second string
	secondShown   bool
	// foreign is how a request of each kind of caller that is not a window ends.
	foreign map[string]string
}

func goOutcome(run func() string) <-chan string {
	done := make(chan string, 1)
	go func() { done <- run() }()
	return done
}

func outcomeOf(err error) string {
	var problem *apperror.AppError
	var refusal *resourcev2.ResourceOperationError
	switch {
	case err == nil:
		return "ran"
	case errors.As(err, &problem):
		return problem.Code
	case errors.As(err, &refusal):
		return refusal.Code
	case errors.Is(err, context.Canceled):
		return "CANCELLED"
	case errors.Is(err, context.DeadlineExceeded):
		return "TIMEOUT"
	default:
		return resourcev2.ErrorCode(err)
	}
}

func openActionRig(t *testing.T, person *scriptedApprover) approverRig {
	fixture := newRegistryFixture(t, 1, 1)
	requireActionConsent(fixture, false, sdkaction.EffectWrite)
	named := &fixture.catalog.Resource.Types[0]
	named.DisplayName = "Widget"
	anyObject := resourcev2.ScopeConstraint{Dimension: "name", Match: resourcev2.ScopeAny, Values: nil}
	named.Capabilities[0].Scope = append(named.Capabilities[0].Scope, anyObject)
	named.QueryDimensions = append(named.QueryDimensions, resourcev2.Dimension{Name: "name", AllowEmpty: false, SelectsID: true})
	windows := newTestWindows(t)
	provider := &pipelineGuardProvider{registryTestProvider: &fixture.p}
	source := fixture.source(windows.caller(1))
	source.Provider = provider
	hub := New(diagnosticHost{boundary: invocation.NewBoundary(nil), source: source}, nil)
	t.Cleanup(hub.Runs().StopAll)
	activity := usePipelineGuardRecorder(t, hub)
	hub.SetBroker(rigBroker(person))
	request := pipelineGuardRequest(fixture)
	request.TypeTarget.Scope = append(request.TypeTarget.Scope, anyObject)
	digest, err := sdkaction.DescriptorDigest(fixture.list[0])
	require.NoError(t, err)
	arguments, err := json.Marshal(struct {
		TypeTarget *resourcev2.TypeActionTarget `json:"typeTarget"`
		Input      resourcev2.Value             `json:"input"`
	}{TypeTarget: request.TypeTarget, Input: request.Input})
	require.NoError(t, err)
	last := &lastRequest{t: t, end: nil, unheard: false}
	run := func(ctx context.Context) string {
		_, runErr := hub.Action(ctx, pipelineGuardPlugin, request)
		return outcomeOf(runErr)
	}
	return approverRig{
		ask: func(window uint) <-chan string {
			ctx := last.context(windows.caller(window))
			return goOutcome(func() string { return run(ctx) })
		},
		giveUp:      last.giveUp,
		last:        last,
		closeWindow: windows.closeWindow,
		quit:        hub.StopConsent,
		foreign: map[string]func() string{
			"automation": func() string { return run(automationCaller(t)) },
			"plugin":     func() string { return run(invocation.ForPlugin(pipelineGuardPlugin).Context(t.Context())) },
			"plugin UI":  func() string { return run(windows.pluginUI(1)) },
		},
		question: func(window uint) access.Confirmation {
			return access.Confirmation{
				ShowConnectionID: true, // The host of the fixture has no list of names.
				PluginID:         pipelineGuardPlugin, ConnectionID: request.Route.Connection, ArgumentsJSON: string(arguments),
				Kind: string(invocation.KindWindow), SessionID: windows.owner(window), Target: TargetOfRequest(pipelineGuardPlugin, request).Invocation(request.Action),
				CatalogRevision: fixture.catalog.Stamp.Changes, Stage: "exact",
				Subject:    &access.Subject{Name: "Widget", Kind: "Type", Meta: request.Route.Connection},
				TypeTarget: &access.TypeTarget{Name: "Widget", IDDimension: "name"},
				Title:      "Confirm action", Message: "Check the selected scope.", Label: "Continue", Effect: string(sdkaction.EffectWrite),
				ProviderDeclared: true, DescriptorDigest: digest, Parameters: []access.Given{{Name: "name", Value: "example"}},
			}
		},
		effects:    func() int { synctest.Wait(); return int(provider.dispatches.Load()) },
		perRequest: 1,
		records:    func() int { return len(activity.Snapshot().Records) },
	}
}

func openBulkRig(t *testing.T, person *scriptedApprover) approverRig {
	f := newBulkTestFixture(t, 2, false, nil)
	descriptor := &f.catalog.list[0]
	descriptor.Confirmation = &sdkaction.Confirmation{Title: "Restart {name}?", Message: "This restarts {name}.", Label: "Restart"}
	for i := range f.input.Requests {
		f.input.Requests[i].ExpectedDescriptor = new(descriptor.Clone())
	}
	f.hub.SetBroker(rigBroker(person))
	var sent atomic.Int32
	f.provider.unary = func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
		sent.Add(1)
		return resourcev2.Value{Kind: "null"}, nil
	}
	windows := newTestWindows(t)
	first := f.input.Requests[0]
	digest, err := sdkaction.DescriptorDigest(*first.ExpectedDescriptor)
	require.NoError(t, err)
	type target struct {
		Reference resourcev2.ResourceReference `json:"reference"`
	}
	targets := make([]target, len(f.input.Requests))
	for i, request := range f.input.Requests {
		targets[i] = target{Reference: request.Reference}
	}
	arguments, err := json.Marshal(struct {
		Route   resourcev2.AccessRoute `json:"route"`
		Input   resourcev2.Value       `json:"input"`
		Targets []target               `json:"targets"`
	}{Route: first.Route, Input: first.Input, Targets: targets})
	require.NoError(t, err)
	last := &lastRequest{t: t, end: nil, unheard: false}
	run := func(ctx context.Context) string {
		_, runErr := f.hub.RunBulk(ctx, pipelineGuardPlugin, f.input)
		return outcomeOf(runErr)
	}
	return approverRig{
		ask: func(window uint) <-chan string {
			ctx := last.context(windows.caller(window))
			return goOutcome(func() string { return run(ctx) })
		},
		giveUp:      last.giveUp,
		last:        last,
		closeWindow: windows.closeWindow,
		quit:        f.hub.StopConsent,
		foreign: map[string]func() string{
			"automation": func() string { return run(automationCaller(t)) },
			"host":       func() string { return run(invocation.HostContext(t.Context())) },
			"plugin":     func() string { return run(invocation.ForPlugin(pipelineGuardPlugin).Context(t.Context())) },
			"plugin UI":  func() string { return run(windows.pluginUI(1)) },
		},
		question: func(window uint) access.Confirmation {
			return access.Confirmation{
				ShowConnectionID: true, // The host of the fixture has no list of names.
				PluginID:         pipelineGuardPlugin, ConnectionID: first.Route.Connection, ArgumentsJSON: string(arguments),
				Kind: string(invocation.KindWindow), SessionID: windows.owner(window),
				Target: invocation.Target{
					Provider: pipelineGuardPlugin, Connection: first.Route.Connection, ResourceType: first.Reference.Address.Type,
					Object: "", Action: first.Action, Scope: nil,
				},
				CatalogRevision: f.catalog.catalog.Stamp.Changes, Stage: "action-batch",
				Subject: &access.Subject{Name: counted("2", f.catalog.catalog.Resource.Types[0].DisplayName), Kind: f.catalog.catalog.Resource.Types[0].DisplayName, Meta: first.Route.Connection},
				Title:   "Restart (2 selected)?", Message: "This restarts (2 selected).", Label: "Restart", Effect: string(sdkaction.EffectWrite),
				ProviderDeclared: true, DescriptorDigest: digest, Generation: "test-generation", Parameters: []access.Given{{Name: "replicas", Value: "18446744073709551615"}},
			}
		},
		effects:    func() int { synctest.Wait(); return int(sent.Load()) },
		perRequest: len(f.input.Requests),
		records:    func() int { return len(f.activity.Snapshot().Records) },
	}
}

// laneRequestJSON is the request of the window's deletion lane for one exact resource.
func laneRequestJSON(token string) string {
	const reference = `{"address":{"provider":"native","authority":"bound","type":"objects","scope":[],"id":"opaque"},"incarnation":"uid"}`
	return `{"route":{"connection":"conn-1"},"targets":[{"reference":` + reference + `}],"token":"` + token + `"}`
}

func openDeleteLaneRig(t *testing.T, person *scriptedApprover) approverRig {
	f := newWailsDeleteFixture(t)
	controller, ok := f.service.controller.(*wailsLaneController)
	require.True(t, ok)
	controller.SetBroker(rigBroker(person))
	callers := map[uint]context.Context{1: f.caller, 2: f.otherCaller}
	closers := map[uint]func() context.Context{1: f.replaceCaller, 2: f.replaceOther}
	last := &lastRequest{t: t, end: nil, unheard: false}
	reference := resourcev2.ResourceReference{
		Address: resourcev2.ResourceAddress{
			Provider: "native", Authority: "bound", Type: "objects", Scope: []resourcev2.ScopeEntry{}, ID: "opaque",
		},
		Incarnation: new("uid"),
	}
	type target struct {
		Reference resourcev2.ResourceReference `json:"reference"`
	}
	arguments, err := json.Marshal(struct {
		Route   resourcev2.AccessRoute `json:"route"`
		Input   resourcev2.Value       `json:"input"`
		Targets []target               `json:"targets"`
	}{
		Route: resourcev2.AccessRoute{Connection: "conn-1"}, Input: resourcev2.Value{Kind: "null"},
		Targets: []target{{Reference: reference}},
	})
	require.NoError(t, err)
	// The hub's own entry for a caller that is not one of the lane's windows: the lane admits only a window before it reaches it.
	hubCall := func(ctx context.Context) string {
		var input DeleteBatchRequest
		require.NoError(t, json.Unmarshal([]byte(laneRequestJSON(wailsTestDeleteToken())), &input))
		_, runErr := controller.RunDeleteBatch(ctx, wailsTestDeletePlugin, input)
		return outcomeOf(runErr)
	}
	_, scope, err := f.service.windows.AdmitCaller(f.caller)
	require.NoError(t, err)
	return approverRig{
		ask: func(window uint) <-chan string {
			token := wailsTestDeleteToken()
			ctx := last.context(callers[window])
			return goOutcome(func() string {
				result, runErr := f.service.Run(ctx, wailsTestDeletePlugin, laneDelete, laneRequestJSON(token))
				if runErr != nil {
					return outcomeOf(runErr)
				}
				if result.Delete == nil || len(result.Delete.Outcomes) != 1 || result.Delete.Outcomes[0].Status != "accepted" {
					return "not accepted"
				}
				return "ran"
			})
		},
		giveUp: last.giveUp,
		last:   last,
		closeWindow: func(window uint) {
			closers[window]()
		},
		quit: controller.StopConsent,
		foreign: map[string]func() string{
			"host": func() string {
				_, runErr := f.service.Run(invocation.HostContext(t.Context()), wailsTestDeletePlugin, laneDelete, laneRequestJSON(wailsTestDeleteToken()))
				return outcomeOf(runErr)
			},
			"automation": func() string { return hubCall(automationCaller(t)) },
			"plugin":     func() string { return hubCall(invocation.ForPlugin(wailsTestDeletePlugin).Context(t.Context())) },
			"plugin UI": func() string {
				return hubCall(invocation.ForPluginUI(wailsTestDeletePlugin, scope.Principal()).Context(t.Context()))
			},
		},
		question: func(uint) access.Confirmation {
			return access.Confirmation{
				ShowConnectionID: true, // The host of the fixture has no list of names.
				PluginID:         wailsTestDeletePlugin, ConnectionID: "conn-1", ArgumentsJSON: string(arguments), Kind: string(invocation.KindWindow),
				Target: invocation.Target{
					Provider: wailsTestDeletePlugin, Connection: "conn-1", ResourceType: "objects", Object: "opaque", Action: DeleteActionID,
					Scope: map[string]string{"resource-scope": "[]", invocationAuthority: "bound"},
				},
				CatalogRevision: 1, Stage: "resource-delete", Title: "Delete objects opaque?",
				TitleParts: []access.TitlePart{{Text: "Delete objects ", Value: false, Name: ""}, {Text: "opaque", Value: true, Name: ""}, {Text: "?", Value: false, Name: ""}},
				Subject:    &access.Subject{Name: "opaque", Kind: "objects", Meta: "conn-1"},
				Message:    "This cannot be undone.", Label: "Delete",
				Effect: string(sdkaction.EffectDestructive), ProviderDeclared: false, DescriptorDigest: "descriptor", Generation: "generation",
				Incarnation: "uid",
			}
		},
		effects:    func() int { synctest.Wait(); return int(f.dispatched.Load()) },
		perRequest: 1,
		records:    func() int { return len(f.activity.Snapshot().Records) },
	}
}

func openRawDeleteRig(t *testing.T, person *scriptedApprover) approverRig {
	fixture := newRegistryFixture(t, 1, 1)
	windows := newTestWindows(t)
	provider := &pipelineGuardProvider{registryTestProvider: &fixture.p}
	source := fixture.source(windows.caller(1))
	source.Provider = provider
	hub := New(diagnosticHost{boundary: invocation.NewBoundary(nil), source: source}, nil)
	t.Cleanup(hub.Runs().StopAll)
	native := recorderInstanceRequest(fixture, "object", new("delete-uid"))
	activity := newRecorderTestService(t)
	hub.SetRecorder(NewRecorder(activity, nil, nil))
	hub.SetBroker(rigBroker(person))
	target := referenceInvocation(pipelineGuardPlugin, native.Route, native.Reference)
	target.Action = "delete"
	input := resourcev2.MutationRequest{
		Route: native.Route, Reference: native.Reference, Operation: "delete", Input: resourcev2.Value{Kind: "null"},
	}
	arguments, err := json.Marshal(input)
	require.NoError(t, err)
	var committed atomic.Int32
	// The controller admits a mutation before it asks: a plugin's call, or the UI of one, is refused there, ahead of the hub.
	run := func(ctx context.Context) <-chan string {
		admitted, admitErr := invocation.NewBoundary(nil).Admit(ctx, "resource.Mutate", target)
		if admitErr != nil {
			return goOutcome(func() string { return outcomeOf(admitErr) })
		}
		return goOutcome(func() string {
			_, attempt, confirmErr := hub.ConfirmDelete(admitted, t.Context(), "generation", "digest", "Object", false, 1, input)
			if confirmErr != nil {
				return outcomeOf(confirmErr)
			}
			defer attempt.Finish(nil, true)
			commitErr := attempt.Commit()
			if commitErr == nil {
				committed.Add(1)
			}
			return outcomeOf(commitErr)
		})
	}
	last := &lastRequest{t: t, end: nil, unheard: false}
	return approverRig{
		ask: func(window uint) <-chan string {
			return run(last.context(windows.caller(window)))
		},
		giveUp:      last.giveUp,
		last:        last,
		closeWindow: windows.closeWindow,
		quit:        hub.StopConsent,
		foreign: map[string]func() string{
			"host":       func() string { return <-run(invocation.HostContext(t.Context())) },
			"automation": func() string { return <-run(automationCaller(t)) },
			"plugin":     func() string { return <-run(invocation.ForPlugin(pipelineGuardPlugin).Context(t.Context())) },
			"plugin UI":  func() string { return <-run(windows.pluginUI(1)) },
		},
		question: func(window uint) access.Confirmation {
			return access.Confirmation{
				ShowConnectionID: true, // The host of the fixture has no list of names.
				PluginID:         target.Provider, ConnectionID: target.Connection, ArgumentsJSON: string(arguments), Kind: string(invocation.KindWindow),
				SessionID: windows.owner(window), Target: target, CatalogRevision: 1, Stage: "exact", Title: "Delete Object object?",
				TitleParts: []access.TitlePart{{Text: "Delete Object ", Value: false, Name: ""}, {Text: "object", Value: true, Name: ""}, {Text: "?", Value: false, Name: ""}},
				Message:    "This cannot be undone.", Label: "Delete", Effect: string(sdkaction.EffectDestructive),
				DescriptorDigest: "digest", Generation: "generation", Incarnation: "delete-uid",
				Subject: &access.Subject{Name: "object", Kind: "Object", Meta: target.Connection},
				// A hub with no graph says so: a person who deletes is asked with the word that nothing was counted.
				DependentCounts: new(access.NotCounted()),
			}
		},
		effects:    func() int { synctest.Wait(); return int(committed.Load()) },
		perRequest: 1,
		records:    func() int { return len(activity.Snapshot().Records) },
	}
}

func openCommandRig(t *testing.T, person *scriptedApprover) approverRig {
	hub := newDiagnosticHub(t, nil)
	windows := newTestWindows(t)
	request := testCommandRequest()
	contract := testCommandContract(t.Context(), t.Context())
	resolver := commandResolverFunc(func(CommandRequest) (CommandContract, bool) { return contract, true })
	hub.SetBroker(rigBroker(person))
	arguments, err := json.Marshal(struct {
		Point  string                     `json:"point"`
		Offer  string                     `json:"offer"`
		Label  string                     `json:"label"`
		Target CommandTarget              `json:"target"`
		Input  map[string]json.RawMessage `json:"input"`
	}{Point: request.Point, Offer: request.Offer, Label: contract.Label, Target: request.Target, Input: request.Input})
	require.NoError(t, err)
	// The digest binds the question to the manifests of both plugins, their generations and the facts shown, each length-prefixed.
	digest := sha256.New()
	digest.Write(contract.ManifestDigest[0][:])
	digest.Write(contract.ManifestDigest[1][:])
	var length [binary.MaxVarintLen64]byte
	digest.Write(binary.AppendVarint(length[:0], int64(len(request.OwnerGeneration))))
	digest.Write(binary.AppendVarint(length[:0], int64(len(request.ContributorGeneration))))
	digest.Write([]byte(request.OwnerGeneration))
	digest.Write([]byte(request.ContributorGeneration))
	digest.Write(arguments)
	var approved atomic.Int32
	run := func(ctx context.Context) string {
		ok, commandErr := hub.ConfirmExtensionCommand(ctx, windows.windows, resolver, "peer", request)
		switch {
		case commandErr != nil:
			return outcomeOf(commandErr)
		case ok:
			approved.Add(1)
			return "ran"
		default:
			return "refused"
		}
	}
	last := &lastRequest{t: t, end: nil, unheard: false}
	return approverRig{
		ask: func(window uint) <-chan string {
			ctx := last.context(windows.caller(window))
			return goOutcome(func() string { return run(ctx) })
		},
		giveUp:      last.giveUp,
		last:        last,
		closeWindow: windows.closeWindow,
		quit:        hub.StopConsent,
		foreign: map[string]func() string{
			"host":       func() string { return run(invocation.HostContext(t.Context())) },
			"automation": func() string { return run(automationCaller(t)) },
			"plugin":     func() string { return run(invocation.ForPlugin("peer").Context(t.Context())) },
			"plugin UI":  func() string { return run(windows.pluginUI(1)) },
		},
		question: func(window uint) access.Confirmation {
			return access.Confirmation{
				ShowConnectionID: true, // The host of the fixture has no list of names.
				PluginID:         "peer", PluginName: contract.ContributorName, ConnectionID: request.Target.Connection,
				ArgumentsJSON: string(arguments), Kind: string(invocation.KindWindow), SessionID: windows.owner(window),
				Target: invocation.Target{
					Provider: "peer", Connection: request.Target.Connection, ResourceType: "", Object: "", Action: request.Offer, Scope: nil,
				},
				Stage: "command", Title: contract.Title, Message: contract.Body, Label: contract.Verb,
				Subject: &access.Subject{Name: request.Offer, Kind: "Extension command", Meta: request.Target.Connection},
				Effect:  string(sdkaction.EffectDestructive), ProviderDeclared: true, DescriptorDigest: hex.EncodeToString(digest.Sum(nil)),
				Generation: request.ContributorGeneration,
			}
		},
		effects:    func() int { synctest.Wait(); return int(approved.Load()) },
		perRequest: 1,
		records:    func() int { return 0 },
	}
}

type approverScenario struct {
	name string
	run  func(t *testing.T, person *scriptedApprover, rig approverRig, want approverOutcomes)
}

func approverScenarios() []approverScenario {
	return []approverScenario{
		{"approved", scenarioApproved},
		{"refused", scenarioRefused},
		{"timed out", scenarioTimedOut},
		{"the caller gives up", scenarioGaveUp},
		{"the caller has given up when the person says yes", scenarioGaveUpUnheard},
		{"the window is closed", scenarioWindowClosed},
		{"the application quits", scenarioQuit},
		{"second request while one is pending", scenarioSecondRequest},
		{"a different window asks while one is pending", scenarioOtherWindowAsks},
		{"a different window closes while one is pending", scenarioOtherWindowCloses},
		{"callers that are not the person's window", scenarioForeignCallers},
	}
}

func scenarioApproved(t *testing.T, person *scriptedApprover, rig approverRig, want approverOutcomes) {
	done := rig.ask(1)
	rig.requireQuestion(t, <-person.asked, 1)
	person.answer <- true
	require.Equal(t, want.approved, <-done)
	require.Equal(t, rig.perRequest, rig.effects())
}

func scenarioRefused(t *testing.T, person *scriptedApprover, rig approverRig, want approverOutcomes) {
	done := rig.ask(1)
	<-person.asked
	person.answer <- false
	require.Equal(t, want.refused, <-done)
	require.Zero(t, rig.effects(), "a refused request got through")
}

func scenarioTimedOut(t *testing.T, person *scriptedApprover, rig approverRig, want approverOutcomes) {
	done := rig.ask(1)
	<-person.asked
	time.Sleep(confirmationTimeout)
	require.Contains(t, want.timedOut, <-done)
	require.Zero(t, rig.effects(), "a request nobody answered got through")
}

func scenarioGaveUp(t *testing.T, person *scriptedApprover, rig approverRig, want approverOutcomes) {
	done := rig.ask(1)
	<-person.asked
	rig.giveUp()
	require.Equal(t, want.gaveUp, <-done)
	require.Zero(t, rig.effects(), "a request whose caller gave up got through")
}

// scenarioGaveUpUnheard ends the call just before the yes, too late for anything that follows the call to have heard of it: nothing is done.
func scenarioGaveUpUnheard(t *testing.T, person *scriptedApprover, rig approverRig, want approverOutcomes) {
	rig.last.unheard = true
	done := rig.ask(1)
	<-person.asked
	rig.giveUp()
	person.answer <- true
	require.Equal(t, want.gaveUp, <-done)
	require.Zero(t, rig.effects(), "a request whose caller gave up got through")
}

// scenarioWindowClosed closes the window through the realm that issued the caller's principal, which is what the hub watches: ending the
// context of the call is another thing (scenarioGaveUp).
func scenarioWindowClosed(t *testing.T, person *scriptedApprover, rig approverRig, want approverOutcomes) {
	done := rig.ask(1)
	<-person.asked
	rig.closeWindow(1)
	require.Equal(t, want.windowClosed, <-done)
	require.Zero(t, rig.effects(), "a request whose window closed got through")
}

func scenarioQuit(t *testing.T, person *scriptedApprover, rig approverRig, want approverOutcomes) {
	done := rig.ask(1)
	<-person.asked
	rig.quit()
	require.Equal(t, want.quit, <-done)
	require.Zero(t, rig.effects(), "a request that stood when the application quit got through")
	// An application that is quitting puts nothing more to the person.
	require.Equal(t, want.quit, <-rig.ask(1))
	synctest.Wait()
	require.Empty(t, person.asked, "a question was put to the person after the application quit")
	require.Zero(t, rig.effects(), "a request made after the application quit got through")
}

func scenarioSecondRequest(t *testing.T, person *scriptedApprover, rig approverRig, want approverOutcomes) {
	first := rig.ask(1)
	firstQuestion := <-person.asked
	recorded := rig.records()
	second := rig.ask(1)
	synctest.Wait()
	require.Empty(t, person.asked, "the person is asked one question at a time")
	if !want.secondShown {
		require.Equal(t, want.second, <-second)
		require.Equal(t, recorded, rig.records(), "a second request that is refused at once leaves no run")
		person.answer <- true
		require.Equal(t, want.first, <-first)
		require.Equal(t, rig.perRequest, rig.effects(), "only the request that was asked got through")
		return
	}
	person.answer <- true
	require.Equal(t, want.first, <-first)
	secondQuestion := <-person.asked
	rig.requireQuestion(t, secondQuestion, 1)
	require.NotEqual(t, firstQuestion.ID, secondQuestion.ID)
	require.NotEqual(t, firstQuestion.InvocationID, secondQuestion.InvocationID)
	person.answer <- true
	require.Equal(t, want.second, <-second)
	require.Equal(t, 2*rig.perRequest, rig.effects())
}

// scenarioOtherWindowAsks is a request of a second window while the first window's stands: it waits its turn, is asked on its own, and is not
// covered by what the person answered the first.
func scenarioOtherWindowAsks(t *testing.T, person *scriptedApprover, rig approverRig, want approverOutcomes) {
	first := rig.ask(1)
	firstQuestion := <-person.asked
	second := rig.ask(2)
	synctest.Wait()
	require.Empty(t, person.asked, "the person is asked one question at a time, whichever window asks")
	person.answer <- false
	require.Equal(t, want.refused, <-first)
	require.Zero(t, rig.effects(), "the first window's refused request got through")
	secondQuestion := <-person.asked
	rig.requireQuestion(t, secondQuestion, 2)
	require.NotEqual(t, firstQuestion.SessionID, secondQuestion.SessionID, "each window is its own caller")
	person.answer <- true
	require.Equal(t, want.approved, <-second)
	require.Equal(t, rig.perRequest, rig.effects(), "only the second window's request, which was approved, got through")
}

// scenarioOtherWindowCloses closes a window that asked nothing: the question of the first window stands, and is the person's to answer.
func scenarioOtherWindowCloses(t *testing.T, person *scriptedApprover, rig approverRig, want approverOutcomes) {
	done := rig.ask(1)
	<-person.asked
	rig.closeWindow(2)
	synctest.Wait()
	person.answer <- true
	require.Equal(t, want.approved, <-done)
	require.Equal(t, rig.perRequest, rig.effects())
}

func scenarioForeignCallers(t *testing.T, person *scriptedApprover, rig approverRig, want approverOutcomes) {
	require.ElementsMatch(t, slices.Collect(maps.Keys(want.foreign)), slices.Collect(maps.Keys(rig.foreign)))
	for _, kind := range slices.Sorted(maps.Keys(want.foreign)) {
		recorded := rig.records()
		require.Equal(t, want.foreign[kind], rig.foreign[kind](), "a %s call", kind)
		synctest.Wait()
		require.Empty(t, person.asked, "a %s call was put to the person", kind)
		require.Equal(t, recorded, rig.records(), "a %s call left a run", kind)
		require.Zero(t, rig.effects(), "a %s call got through", kind)
	}
}

// TestEveryPathThatAsksAPersonPutsItToOneApprover holds each path that asks a person before the hub acts: a single action, a bulk, a deletion
// batch (through the window's lane), a raw deletion and an extension command. Each is run as the person's windows, which a window realm
// admits, over one broker whose approver the test scripts, and must end as it has always ended when the person approves (the question is whole,
// as the request makes it), refuses, does not answer in time, when the caller gives up, the window is closed or the application quits, when a
// second request of the window or a request of another window is made while one stands, and when the caller is a host, a plugin or the UI of
// a plugin and not the person's window. Whoever asks, only the approver's yes lets a request through: every cell but the approved ones counts
// that nothing got through.
func TestEveryPathThatAsksAPersonPutsItToOneApprover(t *testing.T) {
	for _, path := range approverPaths() {
		t.Run(path.name, func(t *testing.T) {
			for _, scenario := range approverScenarios() {
				t.Run(scenario.name, func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						person := newScriptedApprover()
						rig := path.open(t, person)
						scenario.run(t, person, rig, path.want)
						synctest.Wait()
						require.Empty(t, person.asked, "a question was put to the person and not taken")
					})
				})
			}
		})
	}
}

// TestAnAutomationApproverChangesNothingOfWhatAPersonIsAsked runs every cell of the table above once more, over a broker that also has the approver of an
// automation's grant, which the test fails if it is put any question. Every path ends as it did without one, and none of the person's questions is the grant's to
// answer: the broker sends the question of an automation to its approver, and no other kind of question.
func TestAnAutomationApproverChangesNothingOfWhatAPersonIsAsked(t *testing.T) {
	for _, path := range approverPaths() {
		t.Run(path.name, func(t *testing.T) {
			for _, scenario := range approverScenarios() {
				t.Run(scenario.name, func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						person := newScriptedApprover()
						person.grant = newScriptedApprover()
						rig := path.open(t, person)
						scenario.run(t, person, rig, path.want)
						synctest.Wait()
						require.Empty(t, person.asked, "a question was put to the person and not taken")
						require.Empty(t, person.grant.asked, "a question of the person's paths was put to the approver of an automation")
					})
				})
			}
		})
	}
}

// approverPath is one path that asks a person before the hub acts, and how it ends in each case.
type approverPath struct {
	name string
	open func(*testing.T, *scriptedApprover) approverRig
	want approverOutcomes
}

func approverPaths() []approverPath {
	// An automation is refused on each of these paths at the boundary the rigs hold, which has no authorizer for it, as a plugin is: the rules of the hub
	// for an automation are held by TestAutomation... in automation_test.go, over a boundary that does admit it.
	windowOnly := func(kinds ...string) map[string]string {
		forbidden := make(map[string]string, len(kinds))
		for _, kind := range kinds {
			forbidden[kind] = "FORBIDDEN"
		}
		return forbidden
	}
	return []approverPath{
		{"action", openActionRig, approverOutcomes{
			approved: "ran", refused: "DECLINED", gaveUp: "CANCELLED", windowClosed: "CANCELLED", quit: "CANCELLED",
			timedOut: []string{"TIMEOUT"}, first: "ran", second: "ran", secondShown: true,
			// A host's own call is never asked, and runs: only a window's is.
			foreign: windowOnly("automation", "plugin", "plugin UI"),
		}},
		{"bulk", openBulkRig, approverOutcomes{
			approved: "ran", refused: "DECLINED", gaveUp: "CANCELLED", windowClosed: "CANCELLED", quit: "CANCELLED",
			timedOut: []string{"TIMEOUT", "CANCELLED"}, first: "ran", second: "ran", secondShown: true,
			foreign: windowOnly("host", "automation", "plugin", "plugin UI"),
		}},
		{"deletion batch", openDeleteLaneRig, approverOutcomes{
			approved: "ran", refused: "DECLINED", gaveUp: "CANCELLED", windowClosed: "CANCELLED", quit: "CANCELLED",
			timedOut: []string{"TIMEOUT", "CANCELLED"}, first: "ran", second: "CONFLICT", secondShown: false,
			foreign: windowOnly("host", "automation", "plugin", "plugin UI"),
		}},
		{"raw deletion", openRawDeleteRig, approverOutcomes{
			approved: "ran", refused: "DECLINED", gaveUp: "CANCELLED", windowClosed: "CANCELLED", quit: "CANCELLED",
			timedOut: []string{"TIMEOUT"}, first: "ran", second: "ran", secondShown: true,
			foreign: windowOnly("host", "automation", "plugin", "plugin UI"),
		}},
		{"extension command", openCommandRig, approverOutcomes{
			approved: "ran", refused: "refused", gaveUp: "CANCELLED", windowClosed: "CANCELLED", quit: "CANCELLED",
			timedOut: []string{"TIMEOUT", "CANCELLED"}, first: "ran", second: "ran", secondShown: true,
			foreign: windowOnly("host", "automation", "plugin", "plugin UI"),
		}},
	}
}
