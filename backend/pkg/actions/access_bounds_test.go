package actions

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// hang makes the provider an uncooperative one: it never looks at its context and answers only when released, with a
// denial. entered says each time a call has reached it.
func (r *accessRig) hang(t *testing.T) (<-chan struct{}, func()) {
	t.Helper()
	gate, in := make(chan struct{}), make(chan struct{}, 64)
	r.provider.answer = func(_ context.Context, request resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, error) {
		in <- struct{}{}
		<-gate
		return []resourcev2.ActionAccess{{Action: request.Actions[0], State: resourcev2.AccessDenied, Reason: "late denial"}}, nil
	}
	release := sync.OnceFunc(func() { close(gate) })
	t.Cleanup(func() {
		release()
		r.hub.providerCalls.Wait()
	})
	return in, release
}

// The host stops waiting at its own deadline, whatever the provider does with its context, and a reply that comes later
// is not an answer: the person was told unknown.
func TestAccessWaitIsBoundedByTheHostWhateverTheProviderDoes(t *testing.T) {
	r := newAccessRig(t, 2, []int{0, 1}, true)
	r.hub.accessDeadline = time.Millisecond
	_, release := r.hang(t)
	answers, _, err := r.hub.Access(previewWindow(t), r.target(), r.allIDs(2))
	require.NoError(t, err)
	require.Equal(t, []resourcev2.ActionAccess{
		{Action: r.id(0), State: resourcev2.AccessUnknown}, {Action: r.id(1), State: resourcev2.AccessUnknown},
	}, answers)
	release()
	r.hub.providerCalls.Wait()
	require.Len(t, r.provider.questions(), 1)
}

// At run time the same bound holds, and a denial that arrives after it does not stop the run: unknown runs on.
func TestRunIgnoresADenialThatArrivesAfterTheDeadline(t *testing.T) {
	ctx := previewWindow(t)
	r := newAccessRig(t, 1, []int{0}, true)
	r.hub.accessDeadline = time.Millisecond
	_, release := r.hang(t)
	r.pin(ctx, t, 0)
	_, err := r.hub.Action(ctx, pipelineGuardPlugin, r.request)
	require.NoError(t, err)
	require.EqualValues(t, 1, r.provider.dispatches.Load())
	release()
}

// A provider that never answers can hold accessRealmQuota calls and no more, and holds none of a preview's slots.
func TestAccessHungCallsAreBoundedAndTakeNoPreviewSlot(t *testing.T) {
	r := newAccessRig(t, 2, []int{0}, true)
	r.hub.accessDeadline = time.Millisecond
	entered, release := r.hang(t)
	ctx := previewWindow(t)
	unknown := []resourcev2.ActionAccess{{Action: r.id(0), State: resourcev2.AccessUnknown}}
	for range accessRealmQuota {
		answers, _, err := r.hub.Access(ctx, r.target(), r.allIDs(2))
		require.NoError(t, err)
		require.Equal(t, unknown, answers)
		// The host stopped waiting; the provider's goroutine may not have reached the question yet. Wait for it, not for a time.
		<-entered
	}
	require.Len(t, r.provider.questions(), accessRealmQuota)
	answers, _, err := r.hub.Access(ctx, r.target(), r.allIDs(2))
	require.NoError(t, err)
	require.Equal(t, unknown, answers, "the next question is unknown, and is not put to the provider")
	require.Len(t, r.provider.questions(), accessRealmQuota)
	require.Empty(t, r.hub.runs.previews, "an access call takes no preview slot")
	require.Zero(t, r.hub.runs.Count())

	release()
	r.hub.providerCalls.Wait()
	_, _, err = r.hub.Access(ctx, r.target(), r.allIDs(2))
	require.NoError(t, err)
	<-entered
	require.Len(t, r.provider.questions(), accessRealmQuota+1, "the slots come back when the provider returns")
}

// A window that retires ends the provider's call and gives its slot back, though the caller's own context lives on.
func TestAccessEndsWhenTheWindowRetires(t *testing.T) {
	r := newAccessRig(t, 1, []int{0}, true)
	windows := newTestWindows(t)
	// The caller's own context lives on: only the window's lifetime, which its principal carries, retires.
	ctx := context.WithoutCancel(windows.caller(1))
	entered := make(chan struct{}, 1)
	r.provider.answer = func(call context.Context, _ resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, error) {
		entered <- struct{}{}
		<-call.Done()
		return nil, call.Err()
	}
	done := make(chan error, 1)
	go func() {
		_, _, err := r.hub.Access(ctx, r.target(), r.allIDs(1))
		done <- err
	}()
	<-entered
	windows.closeWindow(1)
	require.Error(t, <-done)
	r.hub.providerCalls.Wait()
	require.Empty(t, r.hub.runs.accesses, "the slot is free again")
}

// An answer is accepted only while the source it was asked under still holds: a profile change during the call makes it unknown.
func TestAccessDiscardsAnAnswerWhenTheSourceChangedDuringTheCall(t *testing.T) {
	r := newAccessRig(t, 1, []int{0}, true)
	r.provider.answer = func(_ context.Context, request resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, error) {
		r.catalog.Stamp.Changes++ // the connection's credential or profile changed while the provider answered
		return []resourcev2.ActionAccess{{Action: request.Actions[0], State: resourcev2.AccessDenied, Reason: "Not for the old profile."}}, nil
	}
	answers, _, err := r.hub.Access(previewWindow(t), r.target(), r.allIDs(1))
	require.NoError(t, err)
	require.Equal(t, []resourcev2.ActionAccess{{Action: r.id(0), State: resourcev2.AccessUnknown}}, answers)
}

// At run time the same holds: a denial made under a source that no longer holds is not an answer, and it is not a refusal
// by the plugin. The run is refused by the host's own check of the source, and never dispatched.
func TestRunDoesNotRefuseOnADenialFromAChangedSource(t *testing.T) {
	ctx := previewWindow(t)
	r := newAccessRig(t, 1, []int{0}, true)
	r.provider.answer = func(_ context.Context, request resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, error) {
		r.catalog.Stamp.Changes++
		return []resourcev2.ActionAccess{{Action: request.Actions[0], State: resourcev2.AccessDenied, Reason: "Not for the old profile."}}, nil
	}
	r.pin(ctx, t, 0)
	_, err := r.hub.Action(ctx, pipelineGuardPlugin, r.request)
	var app *apperror.AppError
	require.ErrorAs(t, err, &app)
	require.Nil(t, app.ProviderAccess, "no plugin denial is attributed")
	require.NotEqual(t, "FORBIDDEN", app.Code)
	require.Zero(t, r.provider.dispatches.Load())
}

// Descriptor evidence is shared by every window of the plugin: another window that replaces the descriptors while this one's call is out
// makes its answer one about descriptors that are gone.
func TestAccessDiscardsAnAnswerWhenAnotherWindowReplacedTheDescriptors(t *testing.T) {
	r := newAccessRig(t, 1, []int{0}, true)
	r.provider.answer = func(_ context.Context, request resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, error) {
		r.hub.registry.mu.Lock()
		clear(r.hub.registry.observations)
		r.hub.registry.mu.Unlock()
		return []resourcev2.ActionAccess{{Action: request.Actions[0], State: resourcev2.AccessDenied, Reason: "Not for the old descriptors."}}, nil
	}
	answers, _, err := r.hub.Access(previewWindow(t), r.target(), r.allIDs(1))
	require.NoError(t, err)
	require.Equal(t, []resourcev2.ActionAccess{{Action: r.id(0), State: resourcev2.AccessUnknown}}, answers)
}

func TestRunDoesNotRefuseOnADenialAboutDescriptorsAnotherWindowReplaced(t *testing.T) {
	ctx := previewWindow(t)
	r := newAccessRig(t, 1, []int{0}, true)
	r.provider.answer = func(_ context.Context, request resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, error) {
		r.hub.registry.mu.Lock()
		clear(r.hub.registry.observations)
		r.hub.registry.mu.Unlock()
		return []resourcev2.ActionAccess{{Action: request.Actions[0], State: resourcev2.AccessDenied, Reason: "Not for the old descriptors."}}, nil
	}
	r.pin(ctx, t, 0)
	// The denial is about descriptors that are gone, so it refuses nothing: the run goes on to the host's own checks, which decide it.
	_, err := r.hub.Action(ctx, pipelineGuardPlugin, r.request)
	var app *apperror.AppError
	if errors.As(err, &app) {
		require.Nil(t, app.ProviderAccess, "no plugin denial is attributed")
	}
}

// One MCP session cannot get more than the bound by making a new owner for each call.
func TestAccessSlotsAreCountedPerAgentSessionAndNotPerCall(t *testing.T) {
	r := newAccessRig(t, 1, []int{0}, true)
	boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
	admit := func(scope *invocation.Scope) context.Context {
		ctx, err := boundary.Admit(scope.Context(t.Context()), "resource.Action", invocation.Target{})
		require.NoError(t, err)
		return ctx
	}
	var releases []func()
	for range accessRealmQuota {
		release, ok := r.hub.runs.reserveAccess(admit(invocation.ForAgent("session-1")))
		require.True(t, ok)
		releases = append(releases, release)
	}
	_, ok := r.hub.runs.reserveAccess(admit(invocation.ForAgent("session-1")))
	require.False(t, ok, "a fresh principal of the same session shares its slots")
	other, ok := r.hub.runs.reserveAccess(admit(invocation.ForAgent("session-2")))
	require.True(t, ok, "another session has its own")
	other()
	releases[0]()
	again, ok := r.hub.runs.reserveAccess(admit(invocation.ForAgent("session-1")))
	require.True(t, ok)
	again()
	for _, release := range releases[1:] {
		release()
	}
	require.Empty(t, r.hub.runs.accesses)
}

// The relay's question is about the action it admitted: a request whose action and pinned descriptor differ is refused.
func TestCheckProviderAccessAsksAboutTheActionItAdmits(t *testing.T) {
	r := newAccessRig(t, 2, []int{0, 1}, true)
	r.pin(previewWindow(t), t, 0)
	request := r.request
	request.Action = r.id(1) // the descriptor pinned on it is action 0's
	err := r.hub.CheckProviderAccess(previewWindow(t), pipelineGuardPlugin, request)
	require.Error(t, err)
	require.Empty(t, r.provider.questions())
	request.Action = r.id(0)
	require.NoError(t, r.hub.CheckProviderAccess(previewWindow(t), pipelineGuardPlugin, request))
	require.Len(t, r.provider.questions(), 1)
	require.Equal(t, []string{r.id(0)}, r.provider.questions()[0].Actions)
}

// A menu that closes ends the host's wait at once, though the provider ignores its context.
func TestAccessCallerCancellationEndsAHungWait(t *testing.T) {
	r := newAccessRig(t, 1, []int{0}, true)
	entered, release := r.hang(t)
	ctx, cancel := context.WithCancel(previewWindow(t))
	done := make(chan error, 1)
	go func() {
		_, _, err := r.hub.Access(ctx, r.target(), r.allIDs(1))
		done <- err
	}()
	<-entered
	cancel()
	require.Error(t, <-done)
	release()
}

// An access call that fails with RESET_REQUIRED is unknown, and does not retire the pins of the route: another action
// that was listed before still runs.
func TestAccessResetRequiredDoesNotRetireUnrelatedPins(t *testing.T) {
	ctx := previewWindow(t)
	r := newAccessRig(t, 2, []int{0}, true)
	r.provider.answer = func(context.Context, resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, error) {
		return nil, resourcev2.NewError(actionResetRequired, "moved")
	}
	// The window listed the menu and keeps the observation it will dispatch under, as a tracked run does.
	list, observation, err := r.hub.ObserveActions(ctx, pipelineGuardPlugin, r.request.Route, r.request.Reference.Address.Type)
	require.NoError(t, err)
	r.request.Action, r.request.ExpectedDescriptor = r.id(1), &list[1]
	answers, _, err := r.hub.Access(ctx, r.target(), r.allIDs(2))
	require.NoError(t, err)
	require.Equal(t, resourcev2.AccessUnknown, answers[0].State)
	_, err = r.hub.Action(WithActionObservation(ctx, observation), pipelineGuardPlugin, r.request)
	require.NoError(t, err)
	require.EqualValues(t, 1, r.provider.dispatches.Load())
}

// A plugin's denial reaches the person at run time as structured, cleaned data on the error: the class's words stay the
// host's own in Detail.
func TestRunDeniedCarriesThePluginsSentenceInAStructuredField(t *testing.T) {
	for _, tc := range []struct{ name, said, want string }{
		{"a sentence", "Your role\x00 cannot\n restart widgets.", "Your role cannot restart widgets."},
		{"a sentence that looks like a secret", "token=abcdef0123456789abcdef0123456789", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := previewWindow(t)
			r := newAccessRig(t, 1, []int{0}, true)
			r.provider.answer = func(_ context.Context, request resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, error) {
				return []resourcev2.ActionAccess{{Action: request.Actions[0], State: resourcev2.AccessDenied, Reason: tc.said}}, nil
			}
			r.pin(ctx, t, 0)
			_, err := r.hub.Action(ctx, pipelineGuardPlugin, r.request)
			var app *apperror.AppError
			require.ErrorAs(t, err, &app)
			require.Equal(t, "FORBIDDEN", app.Code)
			require.Equal(t, "The operation is not permitted.", app.Detail)
			require.Equal(t, &apperror.ProviderAccessDenial{Reason: tc.want, Denied: 1, Targets: 1}, app.ProviderAccess)
		})
	}
}

// A grant's run is refused on a denial before its approver is asked, as a person's is, and nothing is recorded.
func TestAutomationRunDeniedByTheProviderIsRefusedBeforeItsApproverIsAsked(t *testing.T) {
	r := newAccessRigFor(t, 1, []int{0}, true, automationAuthorizer())
	r.f().Effect = sdkaction.EffectWrite
	r.provider.answer = answers(resourcev2.AccessDenied, "No.")
	grant, person := &countedApprover{approved: true}, &countedApprover{approved: true}
	r.hub.SetBroker(NewBroker(person, WithAutomation(grant)))
	records := usePipelineGuardRecorder(t, r.hub)
	ctx := automationCaller(t)
	r.pin(ctx, t, 0)
	_, err := r.hub.Action(ctx, pipelineGuardPlugin, r.request)
	requirePipelineCode(t, err, "FORBIDDEN")
	require.Zero(t, grant.asked.Load())
	require.Zero(t, person.asked.Load())
	require.Zero(t, r.provider.dispatches.Load())
	require.Empty(t, records.Snapshot().Records)
}
