package actions

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// accessProvider answers the provider arm and counts every call that reaches the plugin: a question
// about access and a dispatch. It is the one place a test reads "how many RPCs".
type accessProvider struct {
	*registryFeatureProvider
	dispatches atomic.Int32
	mu         sync.Mutex
	asked      []resourcev2.ActionAccessRequest
	answer     func(context.Context, resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, error)
	// catalog is the one the provider serves now, which it checks a call against as a plugin of the SDK does.
	catalog func() resourcev2.Catalog
}

func (p *accessProvider) Action(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
	p.dispatches.Add(1)
	return resourcev2.Value{Kind: "null"}, nil
}

func (p *accessProvider) ActionPrepared(ctx context.Context, request resourcev2.ActionRequest, _ resourcev2.ResourceType) (resourcev2.Value, error) {
	return p.Action(ctx, request)
}

func (p *accessProvider) ActionAccess(ctx context.Context, request resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, error) {
	p.mu.Lock()
	p.asked = append(p.asked, request)
	p.mu.Unlock()
	if err := resourcev2.CheckCatalogRevision(ctx, p.catalog()); err != nil {
		return nil, err
	}
	return p.answer(ctx, request)
}

func (p *accessProvider) questions() []resourcev2.ActionAccessRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]resourcev2.ActionAccessRequest(nil), p.asked...)
}

type accessRig struct {
	*registryFixture
	hub      *Hub
	provider *accessProvider
	request  resourcev2.ActionRequest
}

func (r *accessRig) id(i int) string { return fmt.Sprintf("action-%04d", i) }

// newAccessRig lists total instance actions; those at the armed indexes declare the provider arm.
func newAccessRig(t testing.TB, total int, armed []int, statesTrait bool) *accessRig {
	t.Helper()
	return newAccessRigFor(t, total, armed, statesTrait, nil)
}

func newAccessRigFor(t testing.TB, total int, armed []int, statesTrait bool, authorizer invocation.Authorizer) *accessRig {
	t.Helper()
	f := newRegistryFixture(t, 1, total)
	for i := range f.list {
		d := &f.list[i]
		d.Scope = sdkaction.ScopeInstance
		if slices.Contains(armed, i) {
			d.Availability = &sdkaction.Availability{
				Reason:   "Declared: your credential may not do this.",
				Provider: &sdkaction.ProviderAccess{Operations: []string{"widgets:Restart"}},
			}
		}
	}
	traits := []resourcev2.Feature{resourcev2.FeaturePreparedActions}
	if statesTrait {
		traits = append(traits, resourcev2.FeatureActionAccess)
	}
	p := &accessProvider{registryFeatureProvider: &registryFeatureProvider{
		registryTestProvider: &f.p, features: resourcev2.FeatureSet{Traits: traits},
	}, catalog: func() resourcev2.Catalog { return f.catalog.Resource }}
	p.answer = func(_ context.Context, request resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, error) {
		out := make([]resourcev2.ActionAccess, len(request.Actions))
		for i, id := range request.Actions {
			out[i] = resourcev2.ActionAccess{Action: id, State: resourcev2.AccessAllowed}
		}
		return out, nil
	}
	source := f.source(t.Context())
	source.Provider = p
	hub := New(diagnosticHost{boundary: invocation.NewBoundary(authorizer), source: source}, nil)
	t.Cleanup(hub.Runs().StopAll)
	return &accessRig{f, hub, p, recorderInstanceRequest(f, "fixture-target", new("version-1"))}
}

func (r *accessRig) target() Target { return TargetOfRequest(pipelineGuardPlugin, r.request) }

func (r *accessRig) allIDs(n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = r.id(i)
	}
	return ids
}

// pin lists the target's actions as the person's window would and pins action i on the request.
func (r *accessRig) pin(ctx context.Context, t *testing.T, i int) {
	t.Helper()
	list, err := r.hub.GetActions(ctx, pipelineGuardPlugin, r.request.Route, r.request.Reference.Address.Type)
	require.NoError(t, err)
	index := -1
	for j := range list {
		if list[j].ID == r.id(i) {
			index = j
		}
	}
	require.GreaterOrEqual(t, index, 0)
	r.request.Action = r.id(i)
	r.request.ExpectedDescriptor = &list[index]
}

func accessStates(answers []resourcev2.ActionAccess) map[string]resourcev2.AccessState {
	out := make(map[string]resourcev2.AccessState, len(answers))
	for _, a := range answers {
		out[a.Action] = a.State
	}
	return out
}

// A menu of 20 items makes no plugin call when none declares the arm, and one call, naming only the
// arm-declaring items, when three do. The provider is sent the one target and those ids and nothing else.
func TestAccessAsksOnceForTheArmedItemsOfAMenu(t *testing.T) {
	for _, tc := range []struct {
		name  string
		armed []int
		calls int
	}{
		{"none declare the arm", nil, 0},
		{"three declare the arm", []int{2, 9, 17}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := previewWindow(t)
			r := newAccessRig(t, 20, tc.armed, true)
			answers, _, err := r.hub.Access(ctx, r.target(), r.allIDs(20))
			require.NoError(t, err)
			require.Len(t, answers, len(tc.armed))
			require.Len(t, r.provider.questions(), tc.calls)
			require.Zero(t, r.provider.dispatches.Load())
			if tc.calls == 0 {
				return
			}
			asked := r.provider.questions()[0]
			require.Equal(t, []string{r.id(2), r.id(9), r.id(17)}, asked.Actions)
			require.Equal(t, r.request.Route, asked.Route)
			require.Equal(t, r.request.Reference, asked.Reference, "the one target of the menu")
			require.Nil(t, asked.TypeTarget)
		})
	}
}

// What the arm answers is advisory text of the plugin: only a denial keeps its sentence, the sentence is cleaned,
// a sentence that looks like a secret or a home path is dropped, and an action the provider skipped is unknown.
func TestAccessCleansAndBoundsTheProvidersAnswers(t *testing.T) {
	r := newAccessRig(t, 6, []int{0, 1, 2, 3, 4, 5}, true)
	r.provider.answer = func(context.Context, resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, error) {
		return []resourcev2.ActionAccess{
			{Action: r.id(0), State: resourcev2.AccessAllowed, Reason: "allowed text is not kept"},
			{Action: r.id(1), State: resourcev2.AccessDenied, Reason: "Your role\x00 cannot\n\n  restart widgets."},
			{Action: r.id(2), State: resourcev2.AccessDenied, Reason: "see /Users/someone/.config/credentials"},
			{Action: r.id(3), State: resourcev2.AccessUnknown, Reason: "unknown text is not kept"},
			// id 4 is skipped; id 99 was never asked about.
			{Action: "action-0099", State: resourcev2.AccessDenied, Reason: "unsolicited"},
		}, nil
	}
	answers, _, err := r.hub.Access(previewWindow(t), r.target(), r.allIDs(6))
	require.NoError(t, err)
	require.Equal(t, []resourcev2.ActionAccess{
		{Action: r.id(0), State: resourcev2.AccessAllowed},
		{Action: r.id(1), State: resourcev2.AccessDenied, Reason: "Your role cannot restart widgets."},
		{Action: r.id(2), State: resourcev2.AccessDenied},
		{Action: r.id(3), State: resourcev2.AccessUnknown},
		{Action: r.id(4), State: resourcev2.AccessUnknown},
		{Action: r.id(5), State: resourcev2.AccessUnknown},
	}, answers, "one answer for each asked action, in order")
}

// A plugin that does not state the trait is sent nothing and every action is unknown. So is every
// failure of the call: it is never a denial. Only the caller's own cancellation is an error.
func TestAccessUnknownWithoutTraitOrOnFailure(t *testing.T) {
	t.Run("trait not stated", func(t *testing.T) {
		r := newAccessRig(t, 3, []int{0, 1}, false)
		answers, _, err := r.hub.Access(previewWindow(t), r.target(), r.allIDs(3))
		require.NoError(t, err)
		require.Equal(t, map[string]resourcev2.AccessState{r.id(0): resourcev2.AccessUnknown, r.id(1): resourcev2.AccessUnknown}, accessStates(answers))
		require.Empty(t, r.provider.questions())
	})
	for name, failure := range map[string]error{
		"provider error":    resourcev2.NewError("PROVIDER_ERROR", "the credential service is down"),
		"provider timeout":  resourcev2.NewError("TIMEOUT", "too slow"),
		"unsupported":       resourcev2.NewError("UNSUPPORTED", "no"),
		"stale catalog":     resourcev2.NewError(actionResetRequired, "moved"),
		"plain Go error":    errors.New("boom"),
		"deadline exceeded": context.DeadlineExceeded,
	} {
		t.Run(name, func(t *testing.T) {
			r := newAccessRig(t, 3, []int{0, 1}, true)
			r.provider.answer = func(context.Context, resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, error) {
				return nil, failure
			}
			answers, _, err := r.hub.Access(previewWindow(t), r.target(), r.allIDs(3))
			require.NoError(t, err)
			require.Equal(t, map[string]resourcev2.AccessState{r.id(0): resourcev2.AccessUnknown, r.id(1): resourcev2.AccessUnknown}, accessStates(answers))
		})
	}
	t.Run("invalid answer", func(t *testing.T) {
		r := newAccessRig(t, 2, []int{0}, true)
		r.provider.answer = func(context.Context, resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, error) {
			return []resourcev2.ActionAccess{{Action: r.id(0), State: resourcev2.AccessDenied}}, nil // a denial needs a reason
		}
		answers, _, err := r.hub.Access(previewWindow(t), r.target(), r.allIDs(2))
		require.NoError(t, err)
		require.Equal(t, resourcev2.AccessUnknown, answers[0].State)
	})
	t.Run("caller cancels", func(t *testing.T) {
		r := newAccessRig(t, 2, []int{0}, true)
		ctx, cancel := context.WithCancel(previewWindow(t))
		r.provider.answer = func(context.Context, resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, error) {
			cancel()
			return nil, context.Canceled
		}
		_, _, err := r.hub.Access(ctx, r.target(), r.allIDs(2))
		require.Error(t, err)
	})
}

// Only the host and a window may ask. Every other kind is refused before the plugin is reached.
func TestAccessIsAskedForAWindowAndTheHostOnly(t *testing.T) {
	window := invocation.ForWindow(func(string) application.Window { return nil }, "", nil)
	for _, tc := range []struct {
		kind  invocation.Kind
		scope *invocation.Scope
		ok    bool
	}{
		{invocation.KindHost, invocation.NewScope(invocation.KindHost), true},
		{invocation.KindWindow, invocation.NewScope(invocation.KindWindow), true},
		{invocation.KindAgent, invocation.ForAgent("session-1"), false},
		{invocation.KindPluginUI, invocation.ForPluginUI("plugin-a", window.Principal()), false},
		{invocation.KindPlugin, invocation.ForPlugin("plugin-a"), false},
		{invocation.KindAutomation, invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", pipelineGuardPlugin, "conn-1")), false},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			r := newAccessRig(t, 2, []int{0}, true)
			_, _, err := r.hub.Access(tc.scope.Context(t.Context()), r.target(), r.allIDs(2))
			if tc.ok {
				require.NoError(t, err)
				require.Len(t, r.provider.questions(), 1)
				return
			}
			requirePipelineCode(t, err, "FORBIDDEN")
			require.Empty(t, r.provider.questions())
		})
	}
}

// A target that is not this plugin's own on this route is refused with one fixed sentence, whatever is wrong with it, and
// the provider is never called: a page cannot ask plugin B about plugin A's object, nor about a connection that is not B's.
func TestAccessRefusesATargetThatIsNotThePluginsOwn(t *testing.T) {
	const fixed = "The action target is not valid."
	for name, change := range map[string]func(*accessRig, *Target){
		"another plugin's provider": func(_ *accessRig, target *Target) {
			reference := *target.Reference
			reference.Address.Provider = "another-plugin"
			target.Reference = &reference
		},
		"another authority": func(_ *accessRig, target *Target) {
			reference := *target.Reference
			reference.Address.Authority = "another-authority"
			target.Reference = &reference
		},
		"a type target of another provider": func(r *accessRig, target *Target) {
			target.Reference = nil
			target.TypeTarget = &resourcev2.TypeActionTarget{
				Provider: "another-plugin", Authority: "host-authority", Type: r.request.Reference.Address.Type,
				Scope: resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: new([]string{"default"})}},
			}
		},
		"a type target with another authority": func(r *accessRig, target *Target) {
			target.Reference = nil
			target.TypeTarget = &resourcev2.TypeActionTarget{
				Provider: "provider", Authority: "another-authority", Type: r.request.Reference.Address.Type,
				Scope: resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: new([]string{"default"})}},
			}
		},
		"a scope the type's action capability does not cover": func(_ *accessRig, target *Target) {
			reference := *target.Reference
			reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "elsewhere"}}
			target.Reference = &reference
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newAccessRig(t, 2, []int{0}, true)
			target := r.target()
			change(r, &target)
			_, _, err := r.hub.Access(previewWindow(t), target, r.allIDs(2))
			requirePipelineCode(t, err, "INVALID_REQUEST")
			require.ErrorContains(t, err, fixed)
			require.Empty(t, r.provider.questions())
		})
	}
	for name, change := range map[string]func(*Target){
		"another plugin":     func(target *Target) { target.PluginID = "another-plugin" },
		"another connection": func(target *Target) { target.Route = resourcev2.AccessRoute{Connection: "conn-of-another-plugin"} },
	} {
		t.Run(name, func(t *testing.T) {
			r := newAccessRig(t, 2, []int{0}, true)
			target := r.target()
			change(&target)
			_, _, err := r.hub.Access(previewWindow(t), target, r.allIDs(2))
			require.Error(t, err)
			require.Empty(t, r.provider.questions())
		})
	}
}

// A target the SDK refuses, a plugin action and too many ids are refused before admission or any call.
func TestAccessRefusesWhatNoRequestCouldName(t *testing.T) {
	r := newAccessRig(t, 40, []int{0}, true)
	ctx := previewWindow(t)
	for name, tc := range map[string]struct {
		target Target
		ids    []string
	}{
		"no ids":      {r.target(), nil},
		"too many":    {r.target(), r.allIDs(33)},
		"repeated id": {r.target(), []string{r.id(0), r.id(0)}},
		"plugin":      {pluginTarget(pipelineGuardPlugin), []string{r.id(0)}},
		"both type and resource": {func() Target {
			t := r.target()
			t.TypeTarget = &resourcev2.TypeActionTarget{Provider: "p", Authority: "a", Type: "widgets"}
			return t
		}(), []string{r.id(0)}},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := r.hub.Access(ctx, tc.target, tc.ids)
			require.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))
		})
	}
	require.Empty(t, r.provider.questions())
}

// The answer is a read: one span, with the outcome alone. It holds no target, action id or provider text.
func TestAccessSpanCarriesTheOutcomeAlone(t *testing.T) {
	r := newAccessRig(t, 2, []int{0}, true)
	r.provider.answer = func(context.Context, resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, error) {
		return []resourcev2.ActionAccess{{Action: r.id(0), State: resourcev2.AccessDenied, Reason: "private provider sentence"}}, nil
	}
	spans := captureActionSpans(t, r.hub)
	_, _, err := r.hub.Access(previewWindow(t), r.target(), r.allIDs(2))
	require.NoError(t, err)
	span := requireActionSpan(t, spans, "resource.action.access", "")
	require.Equal(t, "success", diagnosticAttribute(span, "omniview.outcome"))
	require.Len(t, span.Attributes(), 1)
	require.NotContains(t, fmt.Sprint(span.Attributes(), span.Events()), "private provider sentence")
}

// A run of an action with the arm asks the provider once more, before any question and before dispatch. A denial
// ends the run there: nobody is asked, nothing is recorded and the provider's write path is not reached. unknown, a
// failed call and a plugin that does not state the trait run on.
func TestRunAsksTheProviderAgainAndOnlyADenialStopsIt(t *testing.T) {
	for _, tc := range []struct {
		name     string
		trait    bool
		answer   func(context.Context, resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, error)
		code     string
		asks     int
		person   int32
		dispatch int32
	}{
		{"denied", true, answers(resourcev2.AccessDenied, "Your role cannot restart widgets."), "FORBIDDEN", 1, 0, 0},
		{"unknown runs on", true, answers(resourcev2.AccessUnknown, ""), "DECLINED", 1, 1, 0},
		{"allowed still asks the person", true, answers(resourcev2.AccessAllowed, ""), "DECLINED", 1, 1, 0},
		{"error runs on", true, func(context.Context, resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, error) {
			return nil, resourcev2.NewError("PROVIDER_ERROR", "down")
		}, "DECLINED", 1, 1, 0},
		{"no trait runs on without a call", false, answers(resourcev2.AccessDenied, "never asked"), "DECLINED", 0, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := previewWindow(t)
			r := newAccessRig(t, 2, []int{0}, tc.trait)
			r.provider.answer = tc.answer
			r.f().Confirmation = &sdkaction.Confirmation{Title: "Confirm", Message: "Check it.", Label: "Go"}
			person := &countedApprover{approved: false}
			r.hub.SetBroker(NewBroker(person))
			r.pin(ctx, t, 0)
			_, err := r.hub.Action(ctx, pipelineGuardPlugin, r.request)
			requirePipelineCode(t, err, tc.code)
			require.Len(t, r.provider.questions(), tc.asks)
			require.Equal(t, tc.person, person.asked.Load())
			require.Equal(t, tc.dispatch, r.provider.dispatches.Load())
			if tc.code == "FORBIDDEN" {
				// The class text is the host's; the provider's cleaned sentence rides in the cause.
				var cause *resourcev2.ResourceOperationError
				require.ErrorAs(t, err, &cause)
				require.Equal(t, "Your role cannot restart widgets.", cause.Message)
			}
		})
	}
}

func answers(state resourcev2.AccessState, reason string) func(context.Context, resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, error) {
	return func(_ context.Context, request resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, error) {
		return []resourcev2.ActionAccess{{Action: request.Actions[0], State: state, Reason: reason}}, nil
	}
}

func (r *accessRig) f() *sdkaction.Descriptor { return &r.list[0] }

// The same run of an action without the arm makes no access call at all: one plugin call for the run, as before.
func TestRunOfAnActionWithoutTheArmMakesNoAccessCall(t *testing.T) {
	ctx := previewWindow(t)
	r := newAccessRig(t, 2, []int{0}, true)
	r.pin(ctx, t, 1)
	_, err := r.hub.Action(ctx, pipelineGuardPlugin, r.request)
	require.NoError(t, err)
	require.Empty(t, r.provider.questions())
	require.EqualValues(t, 1, r.provider.dispatches.Load())

	r.pin(ctx, t, 0)
	_, err = r.hub.Action(ctx, pipelineGuardPlugin, r.request)
	require.NoError(t, err)
	require.Len(t, r.provider.questions(), 1, "the arm is asked once more for its own action: one extra call")
	require.EqualValues(t, 2, r.provider.dispatches.Load())
}

// A run denied by the arm is refused for the host's own lanes too: the arm narrows every caller's run.
func TestDeniedRunIsRefusedBeforeConsentRecordOrDispatchOnEveryLane(t *testing.T) {
	ctx := previewWindow(t)
	r := newAccessRig(t, 1, []int{0}, true)
	r.provider.answer = answers(resourcev2.AccessDenied, "No.")
	r.f().Effect = sdkaction.EffectWrite
	person := &countedApprover{approved: true}
	r.hub.SetBroker(NewBroker(person))
	records := usePipelineGuardRecorder(t, r.hub)
	r.pin(ctx, t, 0)
	_, err := r.hub.Action(ctx, pipelineGuardPlugin, r.request)
	requirePipelineCode(t, err, "FORBIDDEN")
	_, err = r.hub.StartResourceAction(ctx, sdkactivity.StartResourceActionRequest{
		PluginID: pipelineGuardPlugin, Request: r.request, Presentation: resourcev2.ActivityPresentation{Title: "Run action"},
	})
	requirePipelineCode(t, err, "FORBIDDEN")
	require.Zero(t, person.asked.Load())
	require.Zero(t, r.provider.dispatches.Load())
	require.Empty(t, records.Snapshot().Records)
	require.Zero(t, r.hub.Runs().Count())
}

// A descriptor that names an owner and declares the arm is refused by the SDK's rule: it is no host decision to bend.
func TestProviderArmWithConnectionOwnerIsRefused(t *testing.T) {
	d := sdkaction.Descriptor{
		ID: "borrow", Label: "Borrow", Scope: sdkaction.ScopeConnection, Effect: sdkaction.EffectRead, ConnectionOwner: "owner",
		Availability: &sdkaction.Availability{Reason: "No.", Provider: &sdkaction.ProviderAccess{Operations: []string{"x"}}},
	}
	require.Error(t, sdkaction.Validate(d))
	d.ConnectionOwner = ""
	require.NoError(t, sdkaction.Validate(d))
}

// BenchmarkAccessBatch asks for N arm-declaring actions in one call. It reports the plugin calls
// of one operation, which stays at one whatever N is: that count is the regression guard.
func BenchmarkAccessBatch(b *testing.B) {
	for _, n := range []int{1, 8, 32} {
		b.Run(fmt.Sprintf("ids=%d", n), func(b *testing.B) {
			armed := make([]int, n)
			for i := range armed {
				armed[i] = i
			}
			r := newAccessRig(b, n, armed, true)
			ctx := invocation.HostContext(b.Context())
			ids := r.allIDs(n)
			target := r.target()
			b.ReportAllocs()
			for b.Loop() {
				if _, _, err := r.hub.Access(ctx, target, ids); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(len(r.provider.questions()))/float64(b.N), "calls/op")
		})
	}
}
