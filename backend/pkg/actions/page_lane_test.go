package actions

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func pageLaneConfirmation() *sdkaction.Confirmation {
	return &sdkaction.Confirmation{Title: "Confirm action", Message: "Check the selected scope.", Label: "Continue"}
}

// pageRunContext is the context of a page's run from a window of its own; the hub keeps declines for each window.
func pageRunContext(ctx context.Context) context.Context {
	return pageLaneContext(ctx, laneRun)
}

func pageLaneContext(ctx context.Context, lane string) context.Context {
	return withPageLane(ctx, lane, invocation.NewScope(invocation.KindWindow).Principal())
}

// pageLaneFixture is a hub with one type action of the given effect, a window caller and a broker that records every question.
func pageLaneFixture(t *testing.T, effect sdkaction.Effect) (*Hub, *pipelineGuardProvider, context.Context, resourcev2.ActionRequest, chan access.Confirmation) {
	t.Helper()
	fixture := newRegistryFixture(t, 1, 1)
	fixture.list[0].Effect = effect
	if effect == sdkaction.EffectDestructive {
		fixture.list[0].Confirmation = pageLaneConfirmation()
	}
	hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
	usePipelineGuardRecorder(t, hub)
	presented := make(chan access.Confirmation, 4)
	hub.SetBroker(NewBroker(pipelineConsentApprover(func(_ context.Context, req access.Confirmation) (bool, error) {
		presented <- req
		return true, nil
	})))
	return hub, provider, ctx, pipelineGuardRequest(fixture), presented
}

// The run lane of a plugin page is a window's run: the same question, the same record and the same outcome for a person's decline as a row menu's run. The page
// requests; the person in the native window approves.
func TestRunLaneIsAWindowRun(t *testing.T) {
	t.Run("asks the person and dispatches on approval", func(t *testing.T) {
		hub, provider, ctx, request, presented := pageLaneFixture(t, sdkaction.EffectDestructive)
		_, err := hub.Action(ctx, pipelineGuardPlugin, request)
		require.NoError(t, err)
		menu := <-presented

		_, err = hub.Action(pageRunContext(ctx), pipelineGuardPlugin, request)
		require.NoError(t, err)
		page := <-presented
		require.EqualValues(t, 2, provider.dispatches.Load())
		require.Equal(t, menu.Kind, page.Kind)
		require.Equal(t, menu.Target, page.Target)
		require.Equal(t, menu.Effect, page.Effect)
		require.Equal(t, menu.Title, page.Title)
		require.Equal(t, menu.ArgumentsJSON, page.ArgumentsJSON)
		require.Equal(t, menu.Stage, page.Stage)
		// The one difference: the question of a page's run says that a page of the plugin asks.
		require.Empty(t, menu.PageOf)
		require.Equal(t, pipelineGuardPlugin, page.PageOf)
	})

	t.Run("a decline dispatches nothing and is a refusal before dispatch", func(t *testing.T) {
		fixture := newRegistryFixture(t, 1, 1)
		fixture.list[0].Effect = sdkaction.EffectDestructive
		fixture.list[0].Confirmation = pageLaneConfirmation()
		hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
		service := usePipelineGuardRecorder(t, hub)
		hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) { return false, nil })))
		_, err := hub.Action(pageRunContext(ctx), pipelineGuardPlugin, pipelineGuardRequest(fixture))
		requirePipelineCode(t, err, "DECLINED")
		var refusal *apperror.AppError
		require.ErrorAs(t, err, &refusal)
		require.True(t, refusal.NotDispatched, "the page reads a decline before dispatch as a denial")
		require.Zero(t, provider.dispatches.Load())
		records := service.Snapshot().Records
		require.Len(t, records, 1)
		require.Equal(t, string(sdkaction.OutcomeDenied), records[0].Task.State)
	})

	t.Run("an action that opens the host's own view is refused", func(t *testing.T) {
		hub, provider, ctx, request, presented := pageLaneFixture(t, sdkaction.EffectOpenUI)
		_, err := hub.Action(pageRunContext(ctx), pipelineGuardPlugin, request)
		requirePipelineCode(t, err, "UNSUPPORTED")
		require.Zero(t, provider.dispatches.Load())
		require.Empty(t, presented)
	})

	t.Run("a host action is refused whoever asks", func(t *testing.T) {
		hub, provider, ctx, request, presented := pageLaneFixture(t, sdkaction.EffectWrite)
		for _, id := range []string{DeleteActionID, "omniview/resource.apply.v1", "omniview/anything.at.all"} {
			request.Action = id
			_, err := hub.Action(pageRunContext(ctx), pipelineGuardPlugin, request)
			requirePipelineCode(t, err, "INVALID_REQUEST")
		}
		require.Zero(t, provider.dispatches.Load())
		require.Empty(t, presented)
	})
}

// A confirmation that nobody answered is the person's non-answer, and the page reads it as a denial. A deadline of the host's own work before dispatch is not,
// and keeps its class: the page reads it as an error. The host decides which is which, from where the error came, and not the page from the words.
func TestRunLaneTellsAnExpiredConfirmationFromAnOperationalDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixture := newRegistryFixture(t, 1, 1)
		fixture.list[0].Effect = sdkaction.EffectDestructive
		fixture.list[0].Confirmation = pageLaneConfirmation()
		hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
		usePipelineGuardRecorder(t, hub)
		hub.SetBroker(NewBroker(pipelineConsentApprover(func(ctx context.Context, _ access.Confirmation) (bool, error) {
			<-ctx.Done()
			return false, ctx.Err()
		})))
		request := pipelineGuardRequest(fixture)
		// One question at a time: nobody answers, and the virtual clock runs past the deadline.
		unanswered := func(asked context.Context) error {
			var answer error
			var wg sync.WaitGroup
			wg.Go(func() { _, answer = hub.Action(asked, pipelineGuardPlugin, request) })
			time.Sleep(confirmationTimeout + time.Second)
			wg.Wait()
			return answer
		}
		answers := []error{unanswered(pageRunContext(ctx)), unanswered(ctx)}

		requirePipelineCode(t, answers[0], "DECLINED")
		var page *apperror.AppError
		require.ErrorAs(t, answers[0], &page)
		require.True(t, page.NotDispatched)
		// A window's own run keeps the class it always had.
		requirePipelineCode(t, answers[1], "TIMEOUT")
		require.Zero(t, provider.dispatches.Load())
	})
}

// After the person declines a page's run, the same page asking for the same action on the same target is answered as a denial without asking again, until the
// memory of the decline ends. The memory is the hub's own clock (the registry's), a decline of the person's own press is never held against the person, and an
// approval or another action or another target is not held back.
func TestRunLaneDoesNotAskAgainAfterADeclineForAWhile(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 2)
	for i := range fixture.list {
		fixture.list[i].Effect = sdkaction.EffectDestructive
		fixture.list[i].Confirmation = pageLaneConfirmation()
	}
	hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
	usePipelineGuardRecorder(t, hub)
	now := time.Unix(1_000_000, 0)
	hub.registry.now = func() time.Time { return now }
	var asked atomic.Int32
	var approve atomic.Bool
	hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
		asked.Add(1)
		return approve.Load(), nil
	})))
	request := pipelineGuardRequest(fixture)
	other := request
	other.Action = fixture.list[0].ID
	page := pageRunContext(ctx)

	_, err := hub.Action(page, pipelineGuardPlugin, request)
	requirePipelineCode(t, err, "DECLINED")
	require.EqualValues(t, 1, asked.Load())

	_, err = hub.Action(page, pipelineGuardPlugin, request)
	requirePipelineCode(t, err, "DECLINED")
	var refusal *apperror.AppError
	require.ErrorAs(t, err, &refusal)
	require.True(t, refusal.NotDispatched)
	require.EqualValues(t, 1, asked.Load(), "the person was not asked a second time")

	_, err = hub.Action(ctx, pipelineGuardPlugin, request)
	requirePipelineCode(t, err, "DECLINED")
	require.EqualValues(t, 2, asked.Load(), "the person's own press is always asked")

	_, err = hub.Action(pageRunContext(ctx), pipelineGuardPlugin, request)
	requirePipelineCode(t, err, "DECLINED")
	require.EqualValues(t, 3, asked.Load(), "a decline in one window is not held against another")
	asked.Store(2)

	_, err = hub.Action(page, pipelineGuardPlugin, other)
	requirePipelineCode(t, err, "DECLINED")
	require.EqualValues(t, 3, asked.Load(), "another action is its own question")

	now = now.Add(pageDeclineMemory - time.Second)
	_, err = hub.Action(page, pipelineGuardPlugin, request)
	requirePipelineCode(t, err, "DECLINED")
	require.EqualValues(t, 3, asked.Load())

	now = now.Add(2 * time.Second)
	approve.Store(true)
	_, err = hub.Action(page, pipelineGuardPlugin, request)
	require.NoError(t, err)
	require.EqualValues(t, 4, asked.Load(), "the memory ended, so the person is asked")
	require.EqualValues(t, 1, provider.dispatches.Load())

	// An approval leaves no memory.
	_, err = hub.Action(page, pipelineGuardPlugin, request)
	require.NoError(t, err)
	require.EqualValues(t, 5, asked.Load())
}

type pageLaneController struct {
	wailsController
	action   func(context.Context, string, resourcev2.ActionRequest) (resourcev2.Value, error)
	apply    func(context.Context, string, ApplyRequest) (sdkactivity.Record, error)
	withdraw func(context.Context, string, ApplyRequest, string) (bool, error)
}

func (c pageLaneController) RunApply(ctx context.Context, pluginID string, request ApplyRequest) (sdkactivity.Record, error) {
	return c.apply(ctx, pluginID, request)
}

func (c pageLaneController) WithdrawPageApply(ctx context.Context, pluginID string, request ApplyRequest, nonce string) (bool, error) {
	return c.withdraw(ctx, pluginID, request, nonce)
}

func (c pageLaneController) Action(ctx context.Context, pluginID string, request resourcev2.ActionRequest) (resourcev2.Value, error) {
	return c.action(ctx, pluginID, request)
}

func (c pageLaneController) RunPageAction(ctx context.Context, pluginID string, request resourcev2.ActionRequest) (resourcev2.Value, string, error) {
	value, err := c.action(ctx, pluginID, request)
	return value, "", err
}

func pageLaneRequestJSON(t *testing.T, mutate func(*resourcev2.ActionRequest)) string {
	t.Helper()
	request := pipelineGuardRequest(newRegistryFixture(t, 1, 1))
	if mutate != nil {
		mutate(&request)
	}
	encoded, err := json.Marshal(request)
	require.NoError(t, err)
	return string(encoded)
}

// A page's lane marks the call with the lane's name and takes only a resource target; a connection or plugin action is not for a page, and the host does not
// take the lane's word for it: the request is looked at here, before the controller. A window's own lane carries no mark.
func TestRunLaneMarksTheCallAndTakesOnlyAResourceTarget(t *testing.T) {
	var seen atomic.Value
	var calls atomic.Int32
	controller := pageLaneController{action: func(ctx context.Context, _ string, _ resourcev2.ActionRequest) (resourcev2.Value, error) {
		calls.Add(1)
		seen.Store(pageLaneOf(ctx))
		return resourcev2.Value{Kind: "null"}, nil
	}}
	service, ctx, _ := newWailsLaneFixture(t, controller)

	result, err := service.Run(ctx, "p1", laneRun, pageLaneRequestJSON(t, nil))
	require.NoError(t, err)
	require.NotNil(t, result.Value)
	require.Equal(t, laneRun, seen.Load())

	for name, mutate := range map[string]func(*resourcev2.ActionRequest){
		"connection": func(r *resourcev2.ActionRequest) { r.TypeTarget = nil },
		"plugin": func(r *resourcev2.ActionRequest) {
			r.TypeTarget = nil
			r.Route = resourcev2.AccessRoute{}
		},
	} {
		_, err = service.Run(ctx, "p1", laneRun, pageLaneRequestJSON(t, mutate))
		requireActionBindingCode(t, err, "FORBIDDEN")
		require.EqualValues(t, 1, calls.Load(), name)
	}

	_, err = service.Run(ctx, "p1", laneUnary, pageLaneRequestJSON(t, nil))
	require.NoError(t, err)
	require.Empty(t, seen.Load())
}

// The lane refuses a host action itself, before the controller and before a place in the quota is taken, and says what the page reads as a denial: the refusal is
// FORBIDDEN and the host attests that nothing was dispatched.
func TestRunLaneRefusesAHostActionBeforeTheController(t *testing.T) {
	var calls atomic.Int32
	service, ctx, _ := newWailsLaneFixture(t, pageLaneController{action: func(context.Context, string, resourcev2.ActionRequest) (resourcev2.Value, error) {
		calls.Add(1)
		return resourcev2.Value{Kind: "null"}, nil
	}})
	for _, id := range []string{DeleteActionID, "omniview/anything.at.all", "omniview/dev.plugins.v1"} {
		for _, lane := range []string{laneRun, laneRead} {
			_, err := service.Run(ctx, "p1", lane, pageLaneRequestJSON(t, func(r *resourcev2.ActionRequest) { r.Action = id }))
			refusal := requireActionBindingFailure(t, err)
			require.Equal(t, "FORBIDDEN", refusal.Code)
			require.True(t, refusal.NotDispatched)
		}
	}
	require.Zero(t, calls.Load())
}

// pageLaneTargets are the three targets a page can name: a resource (with the incarnation it read), a resource type, and the connection alone.
func pageLaneTargets(t *testing.T) map[string]func(*resourcev2.ActionRequest) {
	t.Helper()
	instance := pipelineGuardRequest(newRegistryFixture(t, 1, 1))
	return map[string]func(*resourcev2.ActionRequest){
		"instance": func(r *resourcev2.ActionRequest) {
			r.TypeTarget = nil
			r.Reference = resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
				Provider: instance.TypeTarget.Provider, Authority: instance.TypeTarget.Authority, Type: instance.TypeTarget.Type,
				Scope: []resourcev2.ScopeEntry{}, ID: "object",
			}, Incarnation: new("uid-1")}
		},
		"type":       func(*resourcev2.ActionRequest) {},
		"connection": func(r *resourcev2.ActionRequest) { r.TypeTarget = nil },
	}
}

// No widening: of every lane, action and target a page can name, what reaches the hub is what reached it before this change and exactly one more triple, the
// apply of the run lane on one resource. Everything else of the host stays refused before the controller.
func TestPageLanesAdmitExactlyOneHostTriple(t *testing.T) {
	var reached []string
	var triple string
	service, ctx, _ := newWailsLaneFixture(t, pageLaneController{
		action: func(context.Context, string, resourcev2.ActionRequest) (resourcev2.Value, error) {
			reached = append(reached, "action "+triple)
			return resourcev2.Value{Kind: "null"}, nil
		},
		apply: func(context.Context, string, ApplyRequest) (sdkactivity.Record, error) {
			reached = append(reached, "apply "+triple)
			return sdkactivity.Record{ID: "run-1"}, nil
		},
		withdraw: func(context.Context, string, ApplyRequest, string) (bool, error) {
			reached = append(reached, "withdraw "+triple)
			return false, nil
		},
	})
	for _, lane := range []string{laneRun, laneRead, laneRunWithdraw} {
		for _, action := range []string{"restart", ApplyActionID, DeleteActionID, "omniview/anything.at.all"} {
			for target, mutate := range pageLaneTargets(t) {
				triple = lane + " " + action + " " + target
				_, _ = service.Run(ctx, "p1", lane, pageLaneRequestJSON(t, func(r *resourcev2.ActionRequest) {
					mutate(r)
					r.Action = action
					if action == ApplyActionID {
						r.Input = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
							"object": {Kind: "map", Map: map[string]resourcev2.Value{}}, "expectedRevision": {Kind: "string", String: "r1"},
						}}
					}
				}))
			}
		}
	}
	require.ElementsMatch(t, []string{
		"action run restart instance", "action run restart type", "action read restart instance", "action read restart type",
		"apply run " + ApplyActionID + " instance", "withdraw run-withdraw " + ApplyActionID + " instance",
	}, reached)
}

// A page's apply can be withdrawn until the person answers it: a decline or an expiry keeps its own class (and the decline memory), and after the work
// is committed nothing withdraws it. A yes that is not yet committed can still be withdrawn: the recheck and the fence come after it, and nothing is written.
func TestAWithdrawalAfterTheAnswerWithdrawsNothing(t *testing.T) {
	hub := New(diagnosticHost{boundary: invocation.NewBoundary(nil), source: Source{}}, nil)
	t.Cleanup(func() { stopBulkTestHub(hub) })
	flightOf := func() (*pageApplyFlight, *pendingConsent) {
		pending, err := hub.beginConsent(t.Context(), t.Context())
		require.NoError(t, err)
		t.Cleanup(pending.end)
		flight := &pageApplyFlight{}
		flight.attach(pending)
		return flight, pending
	}

	asked, pending := flightOf()
	require.True(t, asked.withdraw(), "a question not yet answered is withdrawn")
	require.Error(t, pending.ctx.Err())

	declined, pending := flightOf()
	pending.answered(false)
	require.False(t, declined.withdraw(), "a decline or an expiry stays the person's answer")
	require.NoError(t, pending.ctx.Err())

	approved, pending := flightOf()
	pending.answered(true)
	require.True(t, approved.withdraw(), "a yes is withdrawn until the work is committed")

	committed, pending := flightOf()
	pending.answered(true)
	require.NoError(t, pending.commit())
	require.False(t, committed.withdraw())
}

// A page's apply names the resource, its route, its input and the window's nonce for it (its operation id), and nothing else: a descriptor it expects or a
// delegation is refused, not dropped, before the controller (as the window's preview does).
func TestRunLaneRefusesAnApplyThatCarriesMore(t *testing.T) {
	var calls atomic.Int32
	service, ctx, _ := newWailsLaneFixture(t, pageLaneController{apply: func(context.Context, string, ApplyRequest) (sdkactivity.Record, error) {
		calls.Add(1)
		return sdkactivity.Record{ID: "run-1"}, nil
	}})
	for name, mutate := range map[string]func(*resourcev2.ActionRequest){
		"descriptor": func(r *resourcev2.ActionRequest) {
			r.ExpectedDescriptor = &sdkaction.Descriptor{ID: ApplyActionID, Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite}
		},
	} {
		_, err := service.Run(ctx, "p1", laneRun, pageLaneRequestJSON(t, func(r *resourcev2.ActionRequest) {
			pageLaneTargets(t)["instance"](r)
			r.Action = ApplyActionID
			mutate(r)
		}))
		refusal := requireActionBindingFailure(t, err)
		require.Equal(t, "FORBIDDEN", refusal.Code, name)
		require.True(t, refusal.NotDispatched, name)
	}
	// A delegation has no JSON form, so no page sends one; the lane refuses it all the same.
	request := pipelineGuardRequest(newRegistryFixture(t, 1, 1))
	pageLaneTargets(t)["instance"](&request)
	request.Action, request.DelegationToken = ApplyActionID, resourcev2.DelegationToken("token")
	require.Equal(t, resourcev2.NewError(actionForbiddenCode, pageApplyRefusal), requirePageRequest(laneRun, request))
	require.Zero(t, calls.Load())
}

// A page's apply runs on the window's apply path, marked as the page's, with the resource the page named. The host answers no value: the page reads ok.
func TestRunLaneHandsAnApplyToTheApplyPath(t *testing.T) {
	var received []ApplyRequest
	var lanes []string
	service, ctx, _ := newWailsLaneFixture(t, pageLaneController{apply: func(ctx context.Context, pluginID string, request ApplyRequest) (sdkactivity.Record, error) {
		require.Equal(t, "p1", pluginID)
		received, lanes = append(received, request), append(lanes, pageLaneOf(ctx))
		return sdkactivity.Record{ID: "run-1"}, nil
	}})
	result, err := service.Run(ctx, "p1", laneRun, pageLaneRequestJSON(t, func(r *resourcev2.ActionRequest) {
		pageLaneTargets(t)["instance"](r)
		r.Action = ApplyActionID
		r.Input = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"expectedRevision": {Kind: "string", String: "r1"}}}
	}))
	require.NoError(t, err)
	require.Equal(t, &resourcev2.Value{Kind: "null"}, result.Value)
	require.Nil(t, result.Record, "the page is told the outcome, not the record")
	require.Equal(t, []string{laneRun}, lanes)
	require.Len(t, received, 1)
	require.Equal(t, "object", received[0].Reference.Address.ID)
	require.Equal(t, "r1", received[0].Input.Map["expectedRevision"].String)
}

// pageLaneWindow is a native window with an ID of its own, so that two of them can be admitted by one realm.
type pageLaneWindow struct {
	application.Window
	id uint
}

func (w *pageLaneWindow) ID() uint { return w.id }

func (*pageLaneWindow) OnWindowEvent(events.WindowEventType, func(*application.WindowEvent)) func() {
	return func() {}
}

// twoWindowService is a service whose realm has two native windows, and the context of a call from each.
func twoWindowService(t *testing.T, controller wailsController) (*Service, [2]context.Context) {
	t.Helper()
	first, second := &pageLaneWindow{Window: nil, id: 7}, &pageLaneWindow{Window: nil, id: 8}
	realm := invocation.NewWindowRealm(nil, invocation.WithNativeWindowCreation(func(register func(application.Window)) {
		register(first)
		register(second)
	}))
	windows := invocation.NewAuthenticatedWindows(realm)
	var contexts [2]context.Context
	for i, window := range []*pageLaneWindow{first, second} {
		contexts[i] = invocation.WithNativeWindowID(context.WithValue(t.Context(), application.WindowKey, window), window.ID())
		_, _, err := windows.AdmitCaller(contexts[i])
		require.NoError(t, err)
	}
	return NewService(controller, windows, nil, NewHostCatalog()), contexts
}

// The run lane is bounded per window by what is in flight, so that a page cannot queue native confirmations without end, and one window's runs are not another's. A
// run that ends, by its answer or because its caller gave up, gives its place back.
func TestRunLaneBoundsRunsInFlightPerWindow(t *testing.T) {
	var entered sync.WaitGroup
	var dispatched atomic.Int32
	controller := pageLaneController{action: func(ctx context.Context, _ string, _ resourcev2.ActionRequest) (resourcev2.Value, error) {
		dispatched.Add(1)
		entered.Done()
		<-ctx.Done()
		return resourcev2.Value{Kind: "null"}, ctx.Err()
	}}
	service, windows := twoWindowService(t, controller)
	encoded := pageLaneRequestJSON(t, nil)

	var done sync.WaitGroup
	ended := make(chan struct{}, actionPageRunQuota)
	holds := make([]context.CancelFunc, actionPageRunQuota)
	entered.Add(actionPageRunQuota)
	for i := range actionPageRunQuota {
		held, cancel := context.WithCancel(windows[0])
		holds[i] = cancel
		done.Go(func() {
			_, _ = service.Run(held, "p1", laneRun, encoded)
			ended <- struct{}{}
		})
	}
	entered.Wait()

	_, err := service.Run(windows[0], "p1", laneRun, encoded)
	limit := requireActionBindingFailure(t, err)
	require.Equal(t, "RESOURCE_LIMIT", limit.Code, "the public class the docs promise")
	require.Equal(t, apperror.TypeResourceLimit, limit.Type)
	require.True(t, limit.NotDispatched)
	require.EqualValues(t, actionPageRunQuota, dispatched.Load(), "a refused run reaches no controller")

	// Another window is its own count.
	entered.Add(1)
	other, stop := context.WithCancel(windows[1])
	var otherDone sync.WaitGroup
	otherDone.Go(func() { _, _ = service.Run(other, "p1", laneRun, encoded) })
	entered.Wait()
	stop()
	otherDone.Wait()

	// A run whose caller gave up gives its place back.
	holds[0]()
	<-ended
	entered.Add(1)
	reused, end := context.WithCancel(windows[0])
	var reuse sync.WaitGroup
	reuse.Go(func() { _, err = service.Run(reused, "p1", laneRun, encoded) })
	entered.Wait() // it reached the controller, so the place was free
	end()
	reuse.Wait()
	for _, cancel := range holds {
		cancel()
	}
	done.Wait()
	require.ErrorIs(t, err, context.Canceled, "the run started and was cancelled; it was not refused for room")
}

// Questions that a page's run puts to the person are held to a share of the line, so that a page cannot fill the line and leave the person's own presses
// unanswered. A page's question past its share is refused as the limit; a question of the person's own run, asked after it, is still taken.
func TestPageQuestionsCannotFillTheLineOfTheirPerson(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		broker := NewBroker(pipelineConsentApprover(func(ctx context.Context, _ access.Confirmation) (bool, error) {
			select {
			case <-release:
			case <-ctx.Done():
			}
			return true, nil
		}))
		ask := func(ctx context.Context) (bool, string) {
			return broker.Ask(ctx, access.Confirmation{Kind: string(invocation.KindWindow)})
		}
		// Each question is from a window of its own, so that the share's own limit is what is tested (one window holds at most confirmationPagePerWindow).
		var wg sync.WaitGroup
		for range confirmationPageLimit {
			wg.Go(func() { ask(pageRunContext(context.Background())) })
		}
		synctest.Wait() // one is on screen; the rest wait their turn in the line
		require.Len(t, broker.person.admitted, confirmationPageLimit)

		approved, reason := ask(pageRunContext(context.Background()))
		require.False(t, approved)
		require.Equal(t, confirmationBusy, reason, "past its share, a page's question is refused at once")
		require.Len(t, broker.person.admitted, confirmationPageLimit, "a refused question takes no place in the line")

		person, cancel := context.WithCancel(context.Background())
		answered := make(chan string, 1)
		go func() {
			_, why := ask(person)
			answered <- why
		}()
		synctest.Wait()
		require.Len(t, broker.person.admitted, confirmationPageLimit+1, "the person's own question was taken into the line, behind the pages' share")
		cancel()
		require.Equal(t, confirmationCancelled, <-answered)

		close(release)
		wg.Wait()
	})
}

func TestConsentRefusalOfAFullPageShareIsTheLimit(t *testing.T) {
	require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(consentRefusal(confirmationBusy)))
}

// A question that its asker gave up on still holds its place in the line until the approver lets go of it, so it must hold its place in the pages' share for as long:
// otherwise nine pages' questions can be in the line at once.
func TestPageShareIsHeldUntilTheApproverLetsGo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		broker := NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
			<-release // an approver that does not look at its context
			return true, nil
		}))
		ask := func(ctx context.Context) (bool, string) {
			return broker.Ask(ctx, access.Confirmation{Kind: string(invocation.KindWindow)})
		}
		first, giveUp := context.WithCancel(pageRunContext(context.Background()))
		var wg sync.WaitGroup
		wg.Go(func() { ask(first) })
		synctest.Wait() // it is on screen
		for range confirmationPageLimit - 1 {
			wg.Go(func() { ask(pageRunContext(context.Background())) })
		}
		synctest.Wait()
		giveUp()
		synctest.Wait() // its caller has gone, and the approver has not let go of it
		require.Len(t, broker.person.admitted, confirmationPageLimit)

		approved, reason := ask(pageRunContext(context.Background()))
		require.False(t, approved)
		require.Equal(t, confirmationBusy, reason, "the place of the question on screen is still a page's")
		require.Len(t, broker.person.admitted, confirmationPageLimit)

		close(release)
		wg.Wait()
		require.Empty(t, broker.pageShare, "every place is given back")
		require.Empty(t, broker.person.admitted)
	})
}

// A page's run that finds the whole line full of other questions is refused as the limit, the class the docs promise a page, and gives its place in the share back.
// A press in a menu that finds the line full keeps the answer it always had.
func TestAFullLineRefusesAPageAsTheLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		broker := NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
			<-release
			return true, nil
		}))
		ask := func(ctx context.Context) (bool, string) {
			return broker.Ask(ctx, access.Confirmation{Kind: string(invocation.KindWindow)})
		}
		var wg sync.WaitGroup
		for range 1 + confirmationQueueLimit {
			wg.Go(func() { ask(context.Background()) })
		}
		synctest.Wait()
		require.Len(t, broker.person.admitted, 1+confirmationQueueLimit)

		_, reason := ask(pageRunContext(context.Background()))
		require.Equal(t, confirmationBusy, reason)
		require.Empty(t, broker.pageShare, "a refused question takes no place in the share")
		_, reason = ask(context.Background())
		require.Equal(t, confirmationUnavailable, reason)

		close(release)
		wg.Wait()
	})
}

// The memory of a decline names the target, not the order its scope was written in.
func TestDeclineMemoryIgnoresTheOrderOfAScope(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	request := pipelineGuardRequest(fixture)
	a := resourcev2.ScopeConstraint{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: new([]string{"b", "a"})}
	b := resourcev2.ScopeConstraint{Dimension: "cluster", Match: resourcev2.ScopeOneOf, Values: new([]string{"x"})}
	page := pageRunContext(context.Background())
	keyOf := func(scope resourcev2.QueryScope) pageDeclineKey {
		target := *request.TypeTarget
		target.Scope = scope
		asked := request
		asked.TypeTarget = &target
		key, named := pageDeclineKeyOf(page, pipelineGuardPlugin, asked)
		require.True(t, named)
		return key
	}
	reordered := resourcev2.ScopeConstraint{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: new([]string{"a", "b"})}
	require.Equal(t, keyOf(resourcev2.QueryScope{a, b}), keyOf(resourcev2.QueryScope{b, reordered}))
	other := resourcev2.ScopeConstraint{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: new([]string{"a", "c"})}
	require.NotEqual(t, keyOf(resourcev2.QueryScope{a, b}), keyOf(resourcev2.QueryScope{b, other}))
	require.Equal(t, []string{"b", "a"}, *a.Values, "the caller's request is not reordered")
}

// A call whose window is not admitted never reaches the hub, and the page reads that as a refusal before dispatch.
func TestRunLaneAdmissionRefusalSaysNothingWasDispatched(t *testing.T) {
	service, _, _ := newWailsLaneFixture(t, pageLaneController{action: func(context.Context, string, resourcev2.ActionRequest) (resourcev2.Value, error) {
		t.Fatal("an unadmitted call reached the controller")
		return resourcev2.Value{}, nil
	}})
	_, err := service.Run(t.Context(), "p1", laneRun, pageLaneRequestJSON(t, nil))
	refusal := requireActionBindingFailure(t, err)
	require.Equal(t, "FORBIDDEN", refusal.Code)
	require.True(t, refusal.NotDispatched)

	_, err = service.Run(t.Context(), "p1", laneUnary, pageLaneRequestJSON(t, nil))
	require.False(t, requireActionBindingFailure(t, err).NotDispatched, "a window's own run keeps what it always said")
}

// The read lane of a plugin page (`callAction`) runs an action that reads, and decides that from the descriptor that the registry pinned for the run, before
// anything is asked or recorded. An action with no effect is not a read. A window's own run, with no mark, is unchanged.
func TestReadLaneRunsOnlyActionsThatRead(t *testing.T) {
	for _, test := range []struct {
		name   string
		effect sdkaction.Effect
		refuse string // the code of the refusal, or "" when the action runs
	}{
		{"read", sdkaction.EffectRead, ""},
		{"write", sdkaction.EffectWrite, "FORBIDDEN"},
		{"destructive", sdkaction.EffectDestructive, "FORBIDDEN"},
		// The registry does not admit a descriptor whose effect it does not know, so these never reach the lane's rule: they fail closed before it (and the rule
		// itself refuses them, below).
		{"no effect", "", "INVALID_REQUEST"},
		{"an effect nobody knows", "scribble", "INVALID_REQUEST"},
		// The registry refuses an action that opens the host's view on every unary lane before this lane's rule.
		{"open-ui", sdkaction.EffectOpenUI, "UNSUPPORTED"},
	} {
		t.Run(test.name, func(t *testing.T) {
			hub, provider, ctx, request, presented := pageLaneFixture(t, test.effect)
			_, err := hub.Action(pageLaneContext(ctx, laneRead), pipelineGuardPlugin, request)
			if test.refuse == "" {
				require.NoError(t, err)
				require.EqualValues(t, 1, provider.dispatches.Load())
				return
			}
			var refusal *apperror.AppError
			require.ErrorAs(t, err, &refusal)
			require.Equal(t, test.refuse, refusal.Code)
			if test.refuse == "FORBIDDEN" {
				var refused readLaneRefusalError
				require.ErrorAs(t, err, &refused)
			}
			require.Zero(t, provider.dispatches.Load())
			require.Empty(t, presented, "a refused read is refused before anyone is asked")
			require.Zero(t, hub.Runs().Count())
		})
	}
}

// The refusal records nothing: a write that the read lane refuses leaves no activity, where the same write on the window's own lane leaves one.
func TestReadLaneRefusalRecordsNothingAndTheWindowsOwnLaneIsUnchanged(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	fixture.list[0].Effect = sdkaction.EffectWrite
	hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
	activity := usePipelineGuardRecorder(t, hub)
	hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) { return true, nil })))
	request := pipelineGuardRequest(fixture)

	_, err := hub.Action(pageLaneContext(ctx, laneRead), pipelineGuardPlugin, request)
	requirePipelineCode(t, err, "FORBIDDEN")
	require.Empty(t, activity.Snapshot().Records)
	require.Zero(t, provider.dispatches.Load())

	_, err = hub.Action(ctx, pipelineGuardPlugin, request)
	require.NoError(t, err, "the window's own lane runs a write as it always did")
	require.Len(t, activity.Snapshot().Records, 1)
	require.EqualValues(t, 1, provider.dispatches.Load())
}

// The public sentence of the refusal tells an author where the write goes, in the class FORBIDDEN, and says that nothing was dispatched.
func TestReadLaneRefusalTellsTheAuthorToUseRunAction(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	fixture.list[0].Effect = sdkaction.EffectWrite
	hub, provider, _ := newPipelineGuardHub(t, fixture, nil)
	service, ctx, _ := newWailsLaneFixture(t, &wailsLaneController{Hub: hub})
	request, err := json.Marshal(pipelineGuardRequest(fixture))
	require.NoError(t, err)

	_, err = service.Run(ctx, pipelineGuardPlugin, laneRead, string(request))
	refusal := requireActionBindingFailure(t, err)
	require.Equal(t, "FORBIDDEN", refusal.Code)
	require.Contains(t, refusal.Detail, "runAction")
	require.True(t, refusal.NotDispatched)
	require.Zero(t, provider.dispatches.Load())

	err = requirePageLane(pageLaneContext(context.Background(), laneRead), &sdkaction.Descriptor{Effect: sdkaction.EffectWrite})
	require.Error(t, err)
	for _, effect := range []sdkaction.Effect{"", "scribble", sdkaction.EffectOpenUI, sdkaction.EffectDestructive} {
		require.Error(t, requirePageLane(pageLaneContext(context.Background(), laneRead), &sdkaction.Descriptor{Effect: effect}), "effect %q is not a read", effect)
	}
	require.NoError(t, requirePageLane(pageLaneContext(context.Background(), laneRead), &sdkaction.Descriptor{Effect: sdkaction.EffectRead}))
	require.NoError(t, requirePageLane(pageLaneContext(context.Background(), laneRun), &sdkaction.Descriptor{Effect: sdkaction.EffectWrite}))
	require.NoError(t, requirePageLane(context.Background(), &sdkaction.Descriptor{Effect: sdkaction.EffectWrite}))
}

// A read that declares a confirmation (it shows a stored secret, say) asks the person exactly as it did before the lane narrowed.
func TestReadLaneAsksForAReadThatDeclaresAConfirmation(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	fixture.list[0].Effect = sdkaction.EffectRead
	fixture.list[0].Confirmation = pageLaneConfirmation()
	hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
	usePipelineGuardRecorder(t, hub)
	presented := make(chan access.Confirmation, 4)
	var approve atomic.Bool
	hub.SetBroker(NewBroker(pipelineConsentApprover(func(_ context.Context, req access.Confirmation) (bool, error) {
		presented <- req
		return approve.Load(), nil
	})))
	request := pipelineGuardRequest(fixture)

	_, err := hub.Action(ctx, pipelineGuardPlugin, request)
	requirePipelineCode(t, err, "DECLINED")
	menu := <-presented

	_, err = hub.Action(pageLaneContext(ctx, laneRead), pipelineGuardPlugin, request)
	requirePipelineCode(t, err, "DECLINED")
	page := <-presented
	// The question of a page's call says that a page of the plugin asks, on this lane as on the run lane.
	require.Empty(t, menu.PageOf)
	require.Equal(t, pipelineGuardPlugin, page.PageOf)
	require.Equal(t, menu.Title, page.Title)
	require.Equal(t, menu.Effect, page.Effect)
	require.Equal(t, menu.ArgumentsJSON, page.ArgumentsJSON)
	require.Zero(t, provider.dispatches.Load())

	approve.Store(true)
	_, err = hub.Action(pageLaneContext(ctx, laneRead), pipelineGuardPlugin, request)
	require.NoError(t, err)
	require.EqualValues(t, 1, provider.dispatches.Load())
}

// Reads that can ask count against the same share of the line as runs, so a page cannot fill the line through either and leave the person's own presses unanswered.
func TestReadLaneQuestionsShareThePagesPartOfTheLine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		broker := NewBroker(pipelineConsentApprover(func(ctx context.Context, _ access.Confirmation) (bool, error) {
			select {
			case <-release:
			case <-ctx.Done():
			}
			return true, nil
		}))
		ask := func(ctx context.Context) (bool, string) {
			return broker.Ask(ctx, access.Confirmation{Kind: string(invocation.KindWindow)})
		}
		var wg sync.WaitGroup
		for i := range confirmationPageLimit {
			lane := laneRead
			if i%2 == 1 {
				lane = laneRun
			}
			wg.Go(func() { ask(pageLaneContext(context.Background(), lane)) })
		}
		synctest.Wait()
		require.Len(t, broker.person.admitted, confirmationPageLimit)

		for _, lane := range []string{laneRead, laneRun} {
			_, reason := ask(pageLaneContext(context.Background(), lane))
			require.Equal(t, confirmationBusy, reason, lane)
		}
		require.Len(t, broker.person.admitted, confirmationPageLimit)

		person, cancel := context.WithCancel(context.Background())
		answered := make(chan string, 1)
		go func() {
			_, why := ask(person)
			answered <- why
		}()
		synctest.Wait()
		require.Len(t, broker.person.admitted, confirmationPageLimit+1, "the person's own question is still taken")
		cancel()
		require.Equal(t, confirmationCancelled, <-answered)

		close(release)
		wg.Wait()
		require.Empty(t, broker.pageShare)
	})
}

// A read-lane call marks the hub's context with its lane, takes only a resource target and no host action, and is refused before the controller when its window is not
// admitted, with the host's attestation that nothing was dispatched. It takes no place in the count of runs.
func TestReadLaneIsMarkedAndNarrowedByTheService(t *testing.T) {
	var seen atomic.Value
	var calls atomic.Int32
	controller := pageLaneController{action: func(ctx context.Context, _ string, _ resourcev2.ActionRequest) (resourcev2.Value, error) {
		calls.Add(1)
		seen.Store(pageLaneOf(ctx))
		return resourcev2.Value{Kind: "null"}, nil
	}}
	service, ctx, _ := newWailsLaneFixture(t, controller)

	result, err := service.Run(ctx, "p1", laneRead, pageLaneRequestJSON(t, nil))
	require.NoError(t, err)
	require.NotNil(t, result.Value)
	require.Equal(t, laneRead, seen.Load())

	for _, mutate := range []func(*resourcev2.ActionRequest){
		func(r *resourcev2.ActionRequest) { r.TypeTarget = nil },
		func(r *resourcev2.ActionRequest) { r.Action = DeleteActionID },
	} {
		_, err = service.Run(ctx, "p1", laneRead, pageLaneRequestJSON(t, mutate))
		refusal := requireActionBindingFailure(t, err)
		require.Equal(t, "FORBIDDEN", refusal.Code)
		require.True(t, refusal.NotDispatched)
	}
	require.EqualValues(t, 1, calls.Load())

	_, err = service.Run(t.Context(), "p1", laneRead, pageLaneRequestJSON(t, nil))
	require.True(t, requireActionBindingFailure(t, err).NotDispatched)

	// Reads take no place in the count of runs: more of them than a window may run at once, all in flight, are all taken.
	var inFlight sync.WaitGroup
	hold := make(chan struct{})
	slow := pageLaneController{action: func(_ context.Context, _ string, _ resourcev2.ActionRequest) (resourcev2.Value, error) {
		inFlight.Done()
		<-hold
		return resourcev2.Value{Kind: "null"}, nil
	}}
	slowService, slowCtx, _ := newWailsLaneFixture(t, slow)
	inFlight.Add(actionPageRunQuota + 2)
	var done sync.WaitGroup
	for range actionPageRunQuota + 2 {
		done.Go(func() { _, _ = slowService.Run(slowCtx, "p1", laneRead, pageLaneRequestJSON(t, nil)) })
	}
	inFlight.Wait()
	close(hold)
	done.Wait()
}

// One window cannot take the pages' whole share of the line: it holds at most confirmationPagePerWindow of the places, through runs and confirming reads
// together, so that another window's page still gets one. A place that a window gives back is its own again.
func TestOneWindowCannotTakeThePagesWholeShare(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		broker := NewBroker(pipelineConsentApprover(func(ctx context.Context, _ access.Confirmation) (bool, error) {
			select {
			case <-release:
			case <-ctx.Done():
			}
			return true, nil
		}))
		ask := func(ctx context.Context) (bool, string) {
			return broker.Ask(ctx, access.Confirmation{Kind: string(invocation.KindWindow)})
		}
		first := invocation.NewScope(invocation.KindWindow).Principal()
		second := invocation.NewScope(invocation.KindWindow).Principal()
		from := func(window invocation.Principal, lane string) context.Context {
			return withPageLane(context.Background(), lane, window)
		}

		var wg sync.WaitGroup
		for i := range confirmationPagePerWindow {
			lane := laneRead
			if i%2 == 1 {
				lane = laneRun
			}
			wg.Go(func() { ask(from(first, lane)) })
		}
		synctest.Wait()
		for _, lane := range []string{laneRead, laneRun} {
			_, reason := ask(from(first, lane))
			require.Equal(t, confirmationBusy, reason, "the window's own part of the share is full: %s", lane)
		}
		require.Len(t, broker.pageShare, confirmationPagePerWindow, "a refused question takes no place")

		// Another window still has its own part.
		for range confirmationPagePerWindow {
			wg.Go(func() { ask(from(second, laneRead)) })
		}
		synctest.Wait()
		require.Len(t, broker.pageShare, confirmationPageLimit)
		_, reason := ask(from(second, laneRun))
		require.Equal(t, confirmationBusy, reason)

		close(release)
		wg.Wait()
		require.Empty(t, broker.pageShare)
		require.Empty(t, broker.pageWindows.held, "every window's count is given back")

		// And a window that gave its places back can ask again.
		_, reason = ask(from(first, laneRead))
		require.NotEqual(t, confirmationBusy, reason)
	})
}

// A decline of a page's call is remembered for the same window, plugin, action and target whichever of the two page calls asked: a decline through runAction holds back
// callAction of the same confirming read, and the other way round. A press in a menu is never held back, and another window or target is its own question.
func TestDeclineMemoryHoldsAcrossTheTwoPageLanes(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	fixture.list[0].Effect = sdkaction.EffectRead
	fixture.list[0].Confirmation = pageLaneConfirmation()
	hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
	usePipelineGuardRecorder(t, hub)
	now := time.Unix(2_000_000, 0)
	hub.registry.now = func() time.Time { return now }
	var asked atomic.Int32
	var approve atomic.Bool
	hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
		asked.Add(1)
		return approve.Load(), nil
	})))
	request := pipelineGuardRequest(fixture)
	window := invocation.NewScope(invocation.KindWindow).Principal()
	page := func(lane string) context.Context { return withPageLane(ctx, lane, window) }

	_, err := hub.Action(page(laneRun), pipelineGuardPlugin, request)
	requirePipelineCode(t, err, "DECLINED")
	require.EqualValues(t, 1, asked.Load())

	_, err = hub.Action(page(laneRead), pipelineGuardPlugin, request)
	requirePipelineCode(t, err, "DECLINED")
	var refusal *apperror.AppError
	require.ErrorAs(t, err, &refusal)
	require.True(t, refusal.NotDispatched)
	require.EqualValues(t, 1, asked.Load(), "a decline through runAction holds back callAction")

	_, err = hub.Action(ctx, pipelineGuardPlugin, request)
	requirePipelineCode(t, err, "DECLINED")
	require.EqualValues(t, 2, asked.Load(), "a press in a menu is always asked")

	now = now.Add(pageDeclineMemory + time.Second)
	_, err = hub.Action(page(laneRead), pipelineGuardPlugin, request)
	requirePipelineCode(t, err, "DECLINED")
	require.EqualValues(t, 3, asked.Load(), "after the memory ends the person is asked")

	_, err = hub.Action(page(laneRun), pipelineGuardPlugin, request)
	requirePipelineCode(t, err, "DECLINED")
	require.EqualValues(t, 3, asked.Load(), "a decline through callAction holds back runAction")

	_, err = hub.Action(withPageLane(ctx, laneRead, invocation.NewScope(invocation.KindWindow).Principal()), pipelineGuardPlugin, request)
	requirePipelineCode(t, err, "DECLINED")
	require.EqualValues(t, 4, asked.Load(), "another window is its own question")

	// A read that asks no one is not remembered and not held back.
	approve.Store(true)
	now = now.Add(pageDeclineMemory + time.Second)
	for range 2 {
		_, err = hub.Action(page(laneRead), pipelineGuardPlugin, request)
		require.NoError(t, err)
	}
	require.EqualValues(t, 6, asked.Load())
	require.EqualValues(t, 2, provider.dispatches.Load())
}
