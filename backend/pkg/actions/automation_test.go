package actions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	automationGrantID    = "grant-0001"
	automationConnection = "conn-1"
)

// automationAuthorizer is the host's authorizer as it is for an automation: the rule of its grant for the kind, and nothing refused to the host and the windows.
func automationAuthorizer() invocation.Authorizer {
	return invocation.AuthorizeFunc(func(p invocation.Principal, operation string, target invocation.Target) error {
		if p.Kind() == invocation.KindAutomation {
			return access.AuthorizeAutomation(p, operation, target)
		}
		return nil
	})
}

// allowEverything is an authorizer that admits every call, so that what the hub itself refuses is what a test sees.
func allowEverything() invocation.Authorizer {
	return invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })
}

func automationScope(plugin, connection string) *invocation.Scope {
	return invocation.ForAutomation(invocation.NewGrantHandle(automationGrantID, plugin, connection))
}

// admittedAs is a call that the host admitted as the principal of scope: the context of a question that its caller asks.
func admittedAs(t *testing.T, scope *invocation.Scope) context.Context {
	t.Helper()
	target := invocation.Target{Provider: pipelineGuardPlugin, Connection: automationConnection, Action: "restart"}
	ctx, err := invocation.NewBoundary(allowEverything()).Admit(scope.Context(t.Context()), "resource.Action", target)
	require.NoError(t, err)
	return ctx
}

// askerContext is the context a question of the kind is asked with: an automation's is a call that the host admitted as an automation, and every other question
// here is the person's, which is asked with no principal admitted, as the relay asks its own.
func askerContext(t *testing.T, kind string) context.Context {
	t.Helper()
	if kind != string(invocation.KindAutomation) {
		return t.Context()
	}
	return admittedAs(t, automationScope(pipelineGuardPlugin, automationConnection))
}

// countedApprover counts the questions it is put and answers each the same way.
type countedApprover struct {
	asked    atomic.Int32
	approved bool
	err      error
	last     atomic.Pointer[access.Confirmation]
}

func (c *countedApprover) Approve(_ context.Context, req access.Confirmation) (bool, error) {
	c.asked.Add(1)
	c.last.Store(&req)
	return c.approved, c.err
}

// heldApprover is shown a question and does not answer it until the question ends.
type heldApprover struct{ asked chan struct{} }

func (h heldApprover) Approve(ctx context.Context, _ access.Confirmation) (bool, error) {
	h.asked <- struct{}{}
	<-ctx.Done()
	return false, ctx.Err()
}

// automationRig is a hub whose one action is a write, over a broker that has the person's approver and the approver of a grant, and a counting provider.
type automationRig struct {
	hub      *Hub
	provider *pipelineGuardProvider
	service  *hostactivity.Service
	person   *countedApprover
	request  resourcev2.ActionRequest
}

func newAutomationRig(t *testing.T, declare func(*sdkaction.Descriptor), authorizer invocation.Authorizer, options ...BrokerOption) *automationRig {
	t.Helper()
	fixture := newRegistryFixture(t, 1, 1)
	fixture.list[0].Effect = sdkaction.EffectWrite
	if declare != nil {
		declare(&fixture.list[0])
	}
	hub, provider, _ := newPipelineGuardHub(t, fixture, authorizer)
	person := &countedApprover{approved: true}
	hub.SetBroker(NewBroker(person, options...))
	return &automationRig{hub: hub, provider: provider, service: usePipelineGuardRecorder(t, hub), person: person, request: pipelineGuardRequest(fixture)}
}

// requireNothingRan holds that the run went no further than refusal: nobody was asked, the provider was not called and no run was recorded or started.
func (r *automationRig) requireNothingRan(t *testing.T, grant *countedApprover, why string) {
	t.Helper()
	if grant != nil {
		require.Zero(t, grant.asked.Load(), "the approver of the grant was asked: %s", why)
	}
	require.Zero(t, r.person.asked.Load(), "the person was asked: %s", why)
	require.Zero(t, r.provider.dispatches.Load(), "the provider was called: %s", why)
	require.Empty(t, r.service.Snapshot().Records, "a run was recorded: %s", why)
	require.Zero(t, r.hub.Runs().Count(), "a run was started: %s", why)
}

// An automation's run is always put to the approver of its grant, whatever the descriptor says, and never to the person: the question is the grant's own, with the
// grant's id, and the kind comes from the principal that the host admitted.
func TestAutomationIsAskedOfItsApproverWhateverTheDescriptorSays(t *testing.T) {
	for name, declare := range map[string]func(*sdkaction.Descriptor){
		"no confirmation declared": func(d *sdkaction.Descriptor) { d.Confirmation = nil },
		"a confirmation declared": func(d *sdkaction.Descriptor) {
			d.Confirmation = &sdkaction.Confirmation{Title: "Confirm", Message: "Check it.", Label: "Go"}
		},
	} {
		t.Run(name, func(t *testing.T) {
			grant := &countedApprover{approved: true}
			rig := newAutomationRig(t, declare, automationAuthorizer(), WithAutomation(grant))
			scope := automationScope(pipelineGuardPlugin, automationConnection)

			_, err := rig.hub.Action(scope.Context(t.Context()), pipelineGuardPlugin, rig.request)

			require.NoError(t, err)
			require.EqualValues(t, 1, grant.asked.Load())
			require.Zero(t, rig.person.asked.Load(), "the person is never asked an automation's question")
			require.EqualValues(t, 1, rig.provider.dispatches.Load())
			question := *grant.last.Load()
			require.Equal(t, string(invocation.KindAutomation), question.Kind)
			require.Equal(t, automationGrantID, question.GrantID)
			require.Equal(t, scope.Principal().Owner(), question.SessionID)
			require.Equal(t, TargetOfRequest(pipelineGuardPlugin, rig.request).Invocation(rig.request.Action), question.Target)
			require.Equal(t, string(sdkaction.EffectWrite), question.Effect)
			require.Equal(t, "exact", question.Stage)
			wire, err := json.Marshal(question)
			require.NoError(t, err)
			var fields map[string]any
			require.NoError(t, json.Unmarshal(wire, &fields))
			require.Equal(t, "automation", fields["kind"])
			require.Equal(t, automationGrantID, fields["grantID"])
			require.Len(t, rig.service.Snapshot().Records, 1, "a run of an automation is observed by activity as a task of the host")
		})
	}
}

// What the approver of a grant answers is all that decides: a no, and an approver that fails, both make no call of the provider.
func TestAutomationRevokedByItsApproverMakesNoPluginCall(t *testing.T) {
	for _, tc := range []struct {
		name  string
		grant *countedApprover
		code  string
	}{
		{"the approver says no", &countedApprover{approved: false}, "DECLINED"},
		{"the approver fails", &countedApprover{approved: true, err: errors.New("the grant cannot be read")}, "CONFIRMATION_UNAVAILABLE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newAutomationRig(t, nil, automationAuthorizer(), WithAutomation(tc.grant))

			_, err := rig.hub.Action(automationScope(pipelineGuardPlugin, automationConnection).Context(t.Context()), pipelineGuardPlugin, rig.request)

			requirePipelineCode(t, err, tc.code)
			require.EqualValues(t, 1, tc.grant.asked.Load())
			require.Zero(t, rig.person.asked.Load())
			require.Zero(t, rig.provider.dispatches.Load(), "revoked: the provider was not called")
		})
	}
}

// With no approver for automation the broker fails closed, and the person's approver, which is the window, is never asked in its place.
func TestAutomationWithNoApproverIsUnavailableAndTheWindowIsNeverAsked(t *testing.T) {
	for name, options := range map[string][]BrokerOption{"none given": nil, "a nil approver": {WithAutomation(nil)}} {
		t.Run(name, func(t *testing.T) {
			rig := newAutomationRig(t, nil, automationAuthorizer(), options...)

			_, err := rig.hub.Action(automationScope(pipelineGuardPlugin, automationConnection).Context(t.Context()), pipelineGuardPlugin, rig.request)

			requirePipelineCode(t, err, "CONFIRMATION_UNAVAILABLE")
			require.Zero(t, rig.person.asked.Load(), "the window was asked an automation's question")
			require.Zero(t, rig.provider.dispatches.Load())
		})
	}
	rig := newAutomationRig(t, nil, automationAuthorizer())
	rig.hub.SetBroker(nil)
	_, err := rig.hub.Action(automationScope(pipelineGuardPlugin, automationConnection).Context(t.Context()), pipelineGuardPlugin, rig.request)
	requirePipelineCode(t, err, "CONFIRMATION_UNAVAILABLE")
	require.Zero(t, rig.provider.dispatches.Load())
}

// What is not a finite write is refused to an automation before anyone is asked, whatever its approver would say: an approver that always says yes still cannot run a
// destructive action, a stream or a read. The hub reads the descriptor that it resolved, at the one place every run takes it, so each entry point refuses, whether the
// boundary admitted the call (the authorizer that admits everything) or not.
func TestAutomationNeverRunsWhatIsNotAFiniteWrite(t *testing.T) {
	for _, tc := range finiteWriteRefusals() {
		t.Run(tc.name, func(t *testing.T) { tc.run(t) })
	}
}

// automationEntry is one way into the hub that runs an action.
type automationEntry struct {
	name      string
	streaming bool
	// sentence says that the refusal is the hub's own rule and its fixed sentence, not an earlier refusal of the lane: of the kind, or of the boundary.
	sentence bool
	run      func(context.Context, *automationRig) error
}

// automationEntries are the entry points of the hub that run one action, for a descriptor that streams or one that does not.
func automationEntries() []automationEntry {
	tracked := func(ctx context.Context, rig *automationRig) error {
		_, err := rig.hub.StartResourceAction(ctx, sdkactivity.StartResourceActionRequest{
			PluginID: pipelineGuardPlugin, Request: rig.request, Presentation: resourcev2.ActivityPresentation{Title: "Run action"},
		})
		return err
	}
	staged := func(ctx context.Context, rig *automationRig) error {
		_, _, err := rig.hub.PrepareActivityAction(ctx, pipelineGuardPlugin, rig.request, nil)
		return err
	}
	return []automationEntry{
		{"unary", false, true, func(ctx context.Context, rig *automationRig) error {
			_, err := rig.hub.Action(ctx, pipelineGuardPlugin, rig.request)
			return err
		}},
		{"tracked", false, true, tracked},
		{"staged", false, true, staged},
		{"retry", false, false, func(ctx context.Context, rig *automationRig) error {
			_, err := rig.hub.RetryAction(ctx, pipelineGuardPlugin, RetryRequest{Request: rig.request, RetryOf: "earlier"})
			return err
		}},
		{"tracked stream", true, true, tracked},
		{"staged stream", true, true, staged},
		{"stream", true, false, func(ctx context.Context, rig *automationRig) error {
			_, err := rig.hub.StreamAction(ctx, pipelineGuardPlugin, rig.request)
			return err
		}},
		{"adopted stream", true, false, func(ctx context.Context, rig *automationRig) error {
			_, err := rig.hub.AdoptStreamAction(ctx, pipelineGuardPlugin, rig.request, func(ActionSnapshot) {})
			return err
		}},
	}
}

// finiteWriteRefusal is one run that must be refused: a boundary, a descriptor that is not a finite write, and an entry point that fits it.
type finiteWriteRefusal struct {
	name string
	run  func(*testing.T)
}

// finiteWriteRefusals are every entry point that fits a descriptor, for every descriptor that is not a finite write, over the boundary of the host and one that
// admits everything.
func finiteWriteRefusals() []finiteWriteRefusal {
	var refusals []finiteWriteRefusal
	for _, authorizer := range []struct {
		name string
		make func() invocation.Authorizer
	}{{"the boundary of the host", automationAuthorizer}, {"a boundary that admits everything", allowEverything}} {
		for _, descriptor := range []struct {
			name      string
			effect    sdkaction.Effect
			streaming bool
			confirmed bool
		}{
			// The SDK refuses a destructive descriptor that declares no confirmation, so every one that reaches the hub has one.
			{"a destructive action", sdkaction.EffectDestructive, false, true},
			{"a read", sdkaction.EffectRead, false, false},
			{"a write that streams", sdkaction.EffectWrite, true, false},
			{"a destructive stream", sdkaction.EffectDestructive, true, true},
		} {
			for _, lane := range automationEntries() {
				if lane.streaming == descriptor.streaming {
					refusals = append(refusals, finiteWriteRefusal{
						name: authorizer.name + "/" + descriptor.name + "/" + lane.name,
						run: func(t *testing.T) {
							requireRefusedBeforeAnyQuestion(t, authorizer.make(), lane, func(d *sdkaction.Descriptor) {
								d.Effect, d.Streaming = descriptor.effect, descriptor.streaming
								if descriptor.confirmed {
									d.Confirmation = &sdkaction.Confirmation{Title: "Confirm", Message: "Check it.", Label: "Go"}
								}
							})
						},
					})
				}
			}
		}
	}
	return refusals
}

// requireRefusedBeforeAnyQuestion runs the entry point for an automation whose approver says yes to everything, and holds that the run was refused with the hub's
// own sentence where the lane reaches its rule, and that nobody was asked and nothing was called or recorded.
func requireRefusedBeforeAnyQuestion(t *testing.T, authorizer invocation.Authorizer, lane automationEntry, declare func(*sdkaction.Descriptor)) {
	t.Helper()
	grant := &countedApprover{approved: true}
	rig := newAutomationRig(t, declare, authorizer, WithAutomation(grant))

	err := lane.run(automationScope(pipelineGuardPlugin, automationConnection).Context(t.Context()), rig)

	var refusal *apperror.AppError
	require.ErrorAs(t, err, &refusal)
	require.Contains(t, []string{"FORBIDDEN", "UNSUPPORTED"}, refusal.Code)
	if lane.sentence {
		// The caller is shown the fixed text of a denial, as it is for every refusal; the sentence is the one the error carries for the host's diagnostics.
		var reason *resourcev2.ResourceOperationError
		require.ErrorAs(t, err, &reason)
		require.Equal(t, automationRefusal, reason.Message)
	}
	rig.requireNothingRan(t, grant, "whatever the approver says")
}

// Bulk, deletion, an extension command and a raw mutation are the person's alone: each is refused to an automation by the rule of its own path, before any question,
// where the boundary admits it. The boundary of the host does not admit the operations of the last three to an automation at all, which the authority of the relay holds.
func TestAutomationIsRefusedWhereOnlyAWindowAsks(t *testing.T) {
	grant, person := &countedApprover{approved: true}, &countedApprover{approved: true}
	admit := func(t *testing.T, operation string, target invocation.Target) context.Context {
		t.Helper()
		ctx, err := invocation.NewBoundary(allowEverything()).Admit(automationScope(pipelineGuardPlugin, automationConnection).Context(t.Context()), operation, target)
		require.NoError(t, err)
		return ctx
	}
	target := invocation.Target{Provider: pipelineGuardPlugin, Connection: automationConnection, ResourceType: "objects", Object: "opaque", Action: "restart"}

	t.Run("bulk", func(t *testing.T) {
		f := newBulkTestFixture(t, 2, false, allowEverything())
		f.hub.SetBroker(NewBroker(person, WithAutomation(grant)))
		_, err := f.hub.RunBulk(automationScope(pipelineGuardPlugin, automationConnection).Context(t.Context()), pipelineGuardPlugin, f.input)
		requirePipelineCode(t, err, "FORBIDDEN")
		require.Empty(t, f.activity.Snapshot().Records)
	})
	t.Run("deletion", func(t *testing.T) {
		rig := newAutomationRig(t, nil, allowEverything(), WithAutomation(grant))
		_, attempt, err := rig.hub.ConfirmDelete(admit(t, "resource.Mutate", target), t.Context(), "generation", "digest", "Object", false, 1, resourcev2.MutationRequest{})
		require.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err))
		require.Nil(t, attempt)
		require.Zero(t, rig.person.asked.Load())
	})
	t.Run("extension command", func(t *testing.T) {
		rig := newAutomationRig(t, nil, allowEverything(), WithAutomation(grant))
		approved, err := rig.hub.confirmAdmittedCommand(admit(t, commandOperation, target), invocation.AuthenticatedWindows{}, nil, target, testCommandRequest())
		require.False(t, approved)
		require.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err))
		require.Zero(t, rig.person.asked.Load())
	})
	require.Zero(t, grant.asked.Load(), "the approver of a grant is asked for none of them")
	require.Zero(t, person.asked.Load())
}

// A grant is for one connection of one plugin. The boundary admits an automation only there, so a run, and the list of the actions it may run, on another connection
// or another plugin are refused before anything of the hub is done for them.
func TestAutomationReachesOnlyItsGrantsConnection(t *testing.T) {
	for _, tc := range []struct {
		name               string
		plugin, connection string
		allowed            bool
	}{
		{"the connection of its grant", pipelineGuardPlugin, automationConnection, true},
		{"another connection of the same plugin", pipelineGuardPlugin, "conn-2", false},
		{"the same connection name of another plugin", "p2", automationConnection, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			grant := &countedApprover{approved: true}
			rig := newAutomationRig(t, nil, automationAuthorizer(), WithAutomation(grant))
			ctx := automationScope(tc.plugin, tc.connection).Context(t.Context())

			_, listErr := rig.hub.GetActions(ctx, pipelineGuardPlugin, rig.request.Route, rig.request.TypeTarget.Type)
			_, runErr := rig.hub.Action(ctx, pipelineGuardPlugin, rig.request)

			if tc.allowed {
				require.NoError(t, listErr)
				require.NoError(t, runErr)
				require.EqualValues(t, 1, rig.provider.dispatches.Load())
				return
			}
			requirePipelineCode(t, listErr, "FORBIDDEN")
			requirePipelineCode(t, runErr, "FORBIDDEN")
			rig.requireNothingRan(t, grant, "the grant is for another connection")
		})
	}
}

// The kind of a question is the admitted caller's, never the question's own: a window cannot put its question to the approver of a grant by naming the kind, and an
// automation cannot put its question to the person by leaving it out. The grant is the principal's too, and a window has none to name.
func TestTheKindAndTheGrantOfAQuestionAreTheAdmittedCallersNotTheQuestions(t *testing.T) {
	rig := newAutomationRig(t, nil, automationAuthorizer())
	grant := &countedApprover{approved: true}
	rig.hub.SetBroker(NewBroker(rig.person, WithAutomation(grant)))
	target := invocation.Target{Provider: pipelineGuardPlugin, Connection: automationConnection, Action: "restart"}
	forged := access.Confirmation{Kind: string(invocation.KindAutomation), GrantID: "forged-grant"}

	window, err := invocation.NewBoundary(nil).Admit(invocation.NewScope(invocation.KindWindow).Context(t.Context()), "resource.Action", target)
	require.NoError(t, err)
	require.NoError(t, rig.hub.askApprover(window, forged))

	require.EqualValues(t, 1, rig.person.asked.Load(), "a window's question is the person's whatever kind it names")
	require.Zero(t, grant.asked.Load())
	question := *rig.person.last.Load()
	require.Equal(t, string(invocation.KindWindow), question.Kind)
	require.Empty(t, question.GrantID)

	automation, err := invocation.NewBoundary(automationAuthorizer()).Admit(automationScope(pipelineGuardPlugin, automationConnection).Context(t.Context()), "resource.Action", target)
	require.NoError(t, err)
	require.NoError(t, rig.hub.askApprover(automation, access.Confirmation{Kind: string(invocation.KindWindow)}))

	require.EqualValues(t, 1, rig.person.asked.Load(), "an automation's question is never the person's")
	require.EqualValues(t, 1, grant.asked.Load())
	question = *grant.last.Load()
	require.Equal(t, string(invocation.KindAutomation), question.Kind)
	require.Equal(t, automationGrantID, question.GrantID)
}

// A question of an automation ends with its caller and with the application as the person's does, and the approver of the grant is told: it is held until its context ends.
func TestAutomationQuestionEndsWithItsCallerAndWithTheApplication(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  func(context.CancelFunc, *Hub)
	}{
		{"the caller gives up", func(cancel context.CancelFunc, _ *Hub) { cancel() }},
		{"the application quits", func(_ context.CancelFunc, hub *Hub) { hub.StopConsent() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			held := heldApprover{asked: make(chan struct{}, 1)}
			rig := newAutomationRig(t, nil, automationAuthorizer(), WithAutomation(held))
			ctx, cancel := context.WithCancel(automationScope(pipelineGuardPlugin, automationConnection).Context(t.Context()))
			defer cancel()
			done := make(chan error, 1)
			go func() {
				_, err := rig.hub.Action(ctx, pipelineGuardPlugin, rig.request)
				done <- err
			}()
			<-held.asked

			tc.end(cancel, rig.hub)

			requirePipelineCode(t, <-done, "CANCELLED")
			require.Zero(t, rig.provider.dispatches.Load())
			require.Zero(t, rig.person.asked.Load())
		})
	}
}

// An automation has a line of its own, with the bound of the person's: a burst of questions of an automation, which its approver holds, is refused once the one being
// asked and the sixteen that wait are in, and the person's question is asked and answered at once. The same holds the other way: a person's questions that fill their
// line leave an automation's to be asked and answered at once. There is no clock to wait on: the approvers answer when the test lets them, and nothing is asked twice.
func TestAutomationBurstNeverStarvesAPersonNorAPersonAnAutomation(t *testing.T) {
	for _, tc := range []struct{ name, filling, other string }{
		{"an automation's burst", string(invocation.KindAutomation), string(invocation.KindWindow)},
		{"a person's burst", string(invocation.KindWindow), string(invocation.KindAutomation)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { requireABurstLeavesTheOtherLineFree(t, tc.filling, tc.other) })
		})
	}
}

// requireABurstLeavesTheOtherLineFree fills the line of questions of the kind filling, whose approver holds every question, with a burst, and holds that a question of
// the kind other, whose approver answers at once, is asked and answered while the burst stands.
func requireABurstLeavesTheOtherLineFree(t *testing.T, filling, other string) {
	t.Helper()
	const burst = 100
	release := make(chan struct{})
	var filled, answered atomic.Int32
	holding := brokerTestApprover(func(ctx context.Context, _ access.Confirmation) (bool, error) {
		filled.Add(1)
		select {
		case <-release:
			return true, nil
		case <-ctx.Done():
			return false, ctx.Err()
		}
	})
	immediate := brokerTestApprover(func(context.Context, access.Confirmation) (bool, error) {
		answered.Add(1)
		return true, nil
	})
	person, grant := access.Approver(holding), access.Approver(immediate)
	if filling == string(invocation.KindAutomation) {
		person, grant = immediate, holding
	}
	b := NewBroker(person, WithAutomation(grant))

	results := make(chan brokerTestDecision, burst)
	asker, fillingAsker := askerContext(t, other), askerContext(t, filling)
	for range burst {
		go func() {
			approved, reason := b.Ask(fillingAsker, access.Confirmation{Kind: filling})
			results <- brokerTestDecision{approved: approved, reason: reason}
		}()
	}
	synctest.Wait()
	require.Len(t, results, burst-1-confirmationQueueLimit, "all but the one being asked and the line of sixteen are refused at once")
	for range burst - 1 - confirmationQueueLimit {
		require.Equal(t, brokerTestDecision{reason: "unavailable"}, <-results)
	}
	require.EqualValues(t, 1, filled.Load(), "an approver is asked one question at a time, an automation's as the person's")

	approved, reason := b.Ask(asker, access.Confirmation{Kind: other})

	require.True(t, approved, "the other line is not waiting behind the full one")
	require.Equal(t, "approved", reason)
	require.EqualValues(t, 1, answered.Load())
	require.EqualValues(t, 1, filled.Load(), "and its question went to its own approver")

	close(release)
	for range 1 + confirmationQueueLimit {
		require.Equal(t, brokerTestDecision{approved: true, reason: "approved"}, <-results)
	}
	require.EqualValues(t, 1+confirmationQueueLimit, filled.Load())
}

// The broker sends the question of an automation to the approver of a grant and every other question to the person's, and each fails closed alone: a build with no
// native surface has no person's approver and a headless one has no window, but the approver of a grant still answers, and with none given nothing of an
// automation's is answered by anybody else.
func TestBrokerSendsEachKindOfQuestionToItsOwnApprover(t *testing.T) {
	person, grant := &countedApprover{approved: true}, &countedApprover{approved: true}
	automation, window := access.Confirmation{Kind: string(invocation.KindAutomation)}, access.Confirmation{Kind: string(invocation.KindWindow)}

	for _, tc := range []struct {
		name     string
		broker   *Broker
		question access.Confirmation
		reason   string
		asked    *countedApprover
	}{
		{"an automation's, with an approver for it", NewBroker(person, WithAutomation(grant)), automation, "approved", grant},
		{"a person's, with an approver for automation too", NewBroker(person, WithAutomation(grant)), window, "approved", person},
		{"an automation's, with none for automation", NewBroker(person), automation, "unavailable", nil},
		{"an automation's, with none for automation but the nil one", NewBroker(person, WithAutomation(nil)), automation, "unavailable", nil},
		{"a person's, with no person's approver", NewBroker(nil, WithAutomation(grant)), window, "unavailable", nil},
		{"an automation's, with no person's approver", NewBroker(nil, WithAutomation(grant)), automation, "approved", grant},
		{"an automation's, from no broker", nil, automation, "unavailable", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := map[*countedApprover]int32{person: person.asked.Load(), grant: grant.asked.Load()}

			approved, reason := tc.broker.Ask(askerContext(t, tc.question.Kind), tc.question)

			require.Equal(t, tc.reason, reason)
			require.Equal(t, tc.reason == "approved", approved)
			for each, count := range before {
				want := count
				if each == tc.asked {
					want++
				}
				require.Equal(t, want, each.asked.Load(), "the approver that was asked")
			}
		})
	}
}

// The line a question waits in is its admitted caller's, not its own kind's: a question that names another kind than the principal admitted for it, or names an
// automation with no admitted automation, was built wrongly. It is refused as an internal error and neither approver is asked.
func TestBrokerRefusesAQuestionThatIsNotItsAdmittedCallers(t *testing.T) {
	for _, tc := range []struct {
		name  string
		asker func(*testing.T) context.Context
		kind  string
		reach string // The approver the question reaches: "person", "grant", or "" when it is refused.
	}{
		{"an automation naming a window", func(t *testing.T) context.Context { return askerContext(t, "automation") }, "window", ""},
		{"an automation naming an agent", func(t *testing.T) context.Context { return askerContext(t, "automation") }, "agent", ""},
		{"an automation naming nothing", func(t *testing.T) context.Context { return askerContext(t, "automation") }, "", ""},
		{"a window naming an automation", func(t *testing.T) context.Context { return admittedAs(t, invocation.NewScope(invocation.KindWindow)) }, "automation", ""},
		{"a window naming an agent", func(t *testing.T) context.Context { return admittedAs(t, invocation.NewScope(invocation.KindWindow)) }, "agent", ""},
		{"an agent naming a window", func(t *testing.T) context.Context { return admittedAs(t, invocation.ForAgent("session-1")) }, "window", ""},
		{"no principal naming an automation", func(t *testing.T) context.Context { return t.Context() }, "automation", ""},
		{"an automation naming an automation", func(t *testing.T) context.Context { return askerContext(t, "automation") }, "automation", "grant"},
		{"a window naming a window", func(t *testing.T) context.Context { return admittedAs(t, invocation.NewScope(invocation.KindWindow)) }, "window", "person"},
		{"an agent naming an agent", func(t *testing.T) context.Context { return admittedAs(t, invocation.ForAgent("session-1")) }, "agent", "person"},
		{"no principal naming a window, as the relay asks its own", func(t *testing.T) context.Context { return t.Context() }, "window", "person"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			person, grant := &countedApprover{approved: true}, &countedApprover{approved: true}
			broker := NewBroker(person, WithAutomation(grant))

			approved, reason := broker.Ask(tc.asker(t), access.Confirmation{Kind: tc.kind})

			require.Equal(t, tc.reach != "", approved)
			if tc.reach == "" {
				require.Equal(t, confirmationInternal, reason)
			}
			asks := func(who string) int32 {
				if tc.reach == who {
					return 1
				}
				return 0
			}
			require.Equal(t, asks("person"), person.asked.Load())
			require.Equal(t, asks("grant"), grant.asked.Load())
		})
	}
}

// A question that was not approved ends its run with the error of its reason, and one that does not match its caller is an internal error, not the person's no.
func TestConsentRefusalOfEveryReason(t *testing.T) {
	codeOf := func(reason string) string {
		var refusal *resourcev2.ResourceOperationError
		require.ErrorAs(t, consentRefusal(reason), &refusal)
		return refusal.Code
	}
	require.Equal(t, "DECLINED", codeOf(confirmationDenied))
	require.Equal(t, "TIMEOUT", codeOf(confirmationTimedOut))
	require.Equal(t, "INTERNAL", codeOf(confirmationInternal))
	require.Equal(t, "CONFIRMATION_UNAVAILABLE", codeOf(confirmationUnavailable))
	// A window reads the code, the status and the host's words; a provider that sends the code is not passed on as the host.
	published := apperror.ForResource(consentRefusal(confirmationUnavailable), "request-1")
	require.Equal(t, []any{"CONFIRMATION_UNAVAILABLE", 503, "none", "Omniview could not ask for a confirmation."}, []any{published.Code, published.Status, published.Recovery, published.Detail})
	require.Equal(t, "CONFIRMATION_UNAVAILABLE", apperror.ForResource(published, "request-2").Code, "published once more, it says the same")
	forged := apperror.ForResource(&resourcev2.ResourceOperationError{Code: "CONFIRMATION_UNAVAILABLE", Title: "PLUGIN-TITLE", Message: "PLUGIN-SENTENCE"}, "request-3")
	require.Equal(t, "INTERNAL", forged.Code)
	require.NotContains(t, forged.Error(), "PLUGIN")
	require.ErrorIs(t, consentRefusal(confirmationCancelled), context.Canceled)
}

// holdingProvider holds every run of an automation that reaches it until the test lets it go, so that the runs stay in flight. The person's runs pass through.
type holdingProvider struct {
	*pipelineGuardProvider
	started chan struct{}
	release chan struct{}
}

func (p *holdingProvider) ActionPrepared(ctx context.Context, request resourcev2.ActionRequest, _ resourcev2.ResourceType) (resourcev2.Value, error) {
	return p.Action(ctx, request)
}

func (p *holdingProvider) Action(ctx context.Context, request resourcev2.ActionRequest) (resourcev2.Value, error) {
	if admitted, ok := invocation.FromContext(ctx); ok && admitted.Principal().Kind() == invocation.KindAutomation {
		p.started <- struct{}{}
		select {
		case <-p.release:
		case <-ctx.Done():
			return resourcev2.Value{}, ctx.Err()
		}
	}
	return p.pipelineGuardProvider.Action(ctx, request)
}

// hold makes the runs of an automation wait in the provider until the test closes release.
func (r *automationRig) hold() *holdingProvider {
	held := &holdingProvider{pipelineGuardProvider: r.provider, started: make(chan struct{}, 256), release: make(chan struct{})}
	host, _ := r.hub.host.(diagnosticHost)
	host.source.Provider = held
	r.hub.host = host
	return held
}

// run is one run of the grant, made as a runner does that makes a scope for each run: each scope of a grant is a principal of its own.
func (r *automationRig) run(t *testing.T, grant *invocation.GrantHandle) error {
	t.Helper()
	_, err := r.hub.Action(invocation.ForAutomation(grant).Context(t.Context()), pipelineGuardPlugin, r.request)
	return err
}

// A grant has a bound on its runs in flight, and the count is the grant's: a loop that makes a fresh scope for each run, with an approver that says yes to all of them,
// is refused with the limit error once the grant holds its bound, before anybody is asked and before a record is made, while the person's action on the plugin and the
// runs of another grant still begin. A run that ends gives its place back.
func TestAutomationRunsOfOneGrantAreBoundWhateverScopesMakeThem(t *testing.T) {
	grant := &countedApprover{approved: true}
	rig := newAutomationRig(t, nil, automationAuthorizer(), WithAutomation(grant))
	held := rig.hold()
	handle := invocation.NewGrantHandle(automationGrantID, pipelineGuardPlugin, automationConnection)
	results := make(chan error, 2*actionGrantQuota)
	for range actionGrantQuota {
		go func() { results <- rig.run(t, handle) }()
	}
	for range actionGrantQuota {
		<-held.started
	}

	requirePipelineCode(t, rig.run(t, handle), "RESOURCE_LIMIT")
	require.EqualValues(t, actionGrantQuota, grant.asked.Load(), "the run that was refused asked nobody")
	require.Len(t, rig.service.Snapshot().Records, actionGrantQuota, "and left no record")

	_, err := rig.hub.Action(invocation.NewScope(invocation.KindWindow).Context(t.Context()), pipelineGuardPlugin, rig.request)
	require.NoError(t, err, "the person's action begins")
	go func() {
		results <- rig.run(t, invocation.NewGrantHandle("grant-0002", pipelineGuardPlugin, automationConnection))
	}()
	<-held.started

	close(held.release)
	for range actionGrantQuota + 1 {
		require.NoError(t, <-results)
	}
	require.NoError(t, rig.run(t, handle), "the runs that ended gave their places back")
}

// The tracked and the staged lanes hold the same bound, from admission to the outcome of the run, and give the place back when the run ends.
func TestAutomationRunsOfOneGrantAreBoundOnTheTrackedAndStagedLanesToo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAutomationRig(t, nil, automationAuthorizer(), WithAutomation(&countedApprover{approved: true}))
		held := rig.hold()
		handle := invocation.NewGrantHandle(automationGrantID, pipelineGuardPlugin, automationConnection)
		scope := func() context.Context { return invocation.ForAutomation(handle).Context(t.Context()) }
		tracked := func() error {
			_, err := rig.hub.StartResourceAction(scope(), sdkactivity.StartResourceActionRequest{
				PluginID: pipelineGuardPlugin, Request: rig.request, Presentation: resourcev2.ActivityPresentation{Title: "Run action"},
			})
			return err
		}
		refusals := make(chan string, 2)
		staged := func() {
			_, start, err := rig.hub.PrepareActivityAction(scope(), pipelineGuardPlugin, rig.request, func(snapshot ActionSnapshot) {
				if snapshot.Event.Error != nil {
					refusals <- snapshot.Event.Error.Code
				}
			})
			require.NoError(t, err)
			start()
		}
		for range actionGrantQuota / 2 {
			require.NoError(t, tracked())
			staged()
		}
		synctest.Wait()
		require.Len(t, held.started, actionGrantQuota, "every run is in flight")

		requirePipelineCode(t, tracked(), "RESOURCE_LIMIT")
		staged()
		synctest.Wait()
		require.Equal(t, "RESOURCE_LIMIT", <-refusals, "a staged run is refused when it starts")

		close(held.release)
		synctest.Wait()
		require.NoError(t, tracked(), "the runs that ended gave their places back")
		synctest.Wait()
	})
}

// A runner with a grant for each of many connections takes at most what the headroom leaves: the last of the plugin's active tasks stay the person's, so the person's
// next action on the plugin still begins when the runs of grants have taken all they may. Each grant asks for its whole bound, and the first run of a new grant is the
// one that the headroom refuses.
func TestAutomationNeverTakesTheLastTasksOfThePluginFromAPerson(t *testing.T) {
	grant := &countedApprover{approved: true}
	rig := newAutomationRig(t, nil, automationAuthorizer(), WithAutomation(grant))
	held := rig.hold()
	results := make(chan error, 256)
	var inFlight int
	refused := false
	for id := 0; !refused && id < 64; id++ {
		handle := invocation.NewGrantHandle(fmt.Sprintf("grant-%04d", id), pipelineGuardPlugin, automationConnection)
		for range actionGrantQuota {
			go func() { results <- rig.run(t, handle) }()
			select {
			case <-held.started:
				inFlight++
			case err := <-results:
				requirePipelineCode(t, err, "RESOURCE_LIMIT")
				refused = true
			}
			if refused {
				break
			}
		}
	}
	require.True(t, refused, "the runs of grants reach a bound below the producer's own")
	require.Positive(t, inFlight)
	require.EqualValues(t, inFlight, grant.asked.Load(), "the run that was refused asked nobody")

	_, err := rig.hub.Action(invocation.NewScope(invocation.KindWindow).Context(t.Context()), pipelineGuardPlugin, rig.request)
	require.NoError(t, err, "the person's next action on the plugin begins")

	close(held.release)
	for range inFlight {
		require.NoError(t, <-results)
	}
}
