package actions

import (
	"context"
	"encoding/json"
	"errors"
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
			require.Equal(t, actionTarget(pipelineGuardPlugin, rig.request), question.Target)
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
		{"the approver fails", &countedApprover{approved: true, err: errors.New("the grant cannot be read")}, "UNAVAILABLE"},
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

			requirePipelineCode(t, err, "UNAVAILABLE")
			require.Zero(t, rig.person.asked.Load(), "the window was asked an automation's question")
			require.Zero(t, rig.provider.dispatches.Load())
		})
	}
	rig := newAutomationRig(t, nil, automationAuthorizer())
	rig.hub.SetBroker(nil)
	_, err := rig.hub.Action(automationScope(pipelineGuardPlugin, automationConnection).Context(t.Context()), pipelineGuardPlugin, rig.request)
	requirePipelineCode(t, err, "UNAVAILABLE")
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
			PluginID: pipelineGuardPlugin, Request: rig.request, Presentation: sdkactivity.Presentation{Title: "Run action"},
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
		_, attempt, err := rig.hub.ConfirmDelete(admit(t, "resource.Mutate", target), t.Context(), "generation", "digest", 1, resourcev2.MutationRequest{})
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
	for range burst {
		go func() {
			approved, reason := b.Ask(t.Context(), access.Confirmation{Kind: filling})
			results <- brokerTestDecision{approved: approved, reason: reason}
		}()
	}
	synctest.Wait()
	require.Len(t, results, burst-1-confirmationQueueLimit, "all but the one being asked and the line of sixteen are refused at once")
	for range burst - 1 - confirmationQueueLimit {
		require.Equal(t, brokerTestDecision{reason: "unavailable"}, <-results)
	}
	require.EqualValues(t, 1, filled.Load(), "an approver is asked one question at a time, an automation's as the person's")

	approved, reason := b.Ask(t.Context(), access.Confirmation{Kind: other})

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

			approved, reason := tc.broker.Ask(t.Context(), tc.question)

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
