package actions

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// pageLaneFixture is a hub with one type action of the given effect, a window caller and a broker that records every question.
func pageLaneFixture(t *testing.T, effect sdkaction.Effect) (*Hub, *pipelineGuardProvider, context.Context, resourcev2.ActionRequest, chan access.Confirmation) {
	t.Helper()
	fixture := newRegistryFixture(t, 1, 1)
	fixture.list[0].Effect = effect
	if effect == sdkaction.EffectDestructive {
		fixture.list[0].Confirmation = &sdkaction.Confirmation{Title: "Confirm action", Message: "Check the selected scope.", Label: "Continue"}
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

// The quiet-read lane of a plugin page runs an action that reads and nothing else, and it decides that from the descriptor the registry pinned,
// before any question is asked, so that a page cannot start a change through it.
func TestReadLaneRunsOnlyActionsThatRead(t *testing.T) {
	for _, test := range []struct {
		effect sdkaction.Effect
		runs   bool
	}{
		{sdkaction.EffectRead, true},
		{sdkaction.EffectWrite, false},
		{sdkaction.EffectDestructive, false},
		{sdkaction.EffectOpenUI, false},
	} {
		t.Run(string(test.effect), func(t *testing.T) {
			hub, provider, ctx, request, presented := pageLaneFixture(t, test.effect)
			_, err := hub.Action(withPageLane(ctx, laneRead), pipelineGuardPlugin, request)
			if test.runs {
				require.NoError(t, err)
				require.EqualValues(t, 1, provider.dispatches.Load())
				return
			}
			// An action that opens the host's view is no unary run for anyone; the registry says so before this lane's rule.
			refusal := "FORBIDDEN"
			if test.effect == sdkaction.EffectOpenUI {
				refusal = "UNSUPPORTED"
			}
			requirePipelineCode(t, err, refusal)
			require.Zero(t, provider.dispatches.Load())
			require.Empty(t, presented, "a refused read is refused before anyone is asked")
			require.Zero(t, hub.Runs().Count())
		})
	}
}

// The run lane of a plugin page is a window's run: the same question, the same record and the same outcome for a person's decline as a row menu's run. The page
// requests; the person in the native window approves.
func TestRunLaneIsAWindowRun(t *testing.T) {
	t.Run("asks the person and dispatches on approval", func(t *testing.T) {
		hub, provider, ctx, request, presented := pageLaneFixture(t, sdkaction.EffectDestructive)
		_, err := hub.Action(ctx, pipelineGuardPlugin, request)
		require.NoError(t, err)
		menu := <-presented

		_, err = hub.Action(withPageLane(ctx, laneRun), pipelineGuardPlugin, request)
		require.NoError(t, err)
		page := <-presented
		require.EqualValues(t, 2, provider.dispatches.Load())
		require.Equal(t, menu.Kind, page.Kind)
		require.Equal(t, menu.Target, page.Target)
		require.Equal(t, menu.Effect, page.Effect)
		require.Equal(t, menu.Title, page.Title)
		require.Equal(t, menu.ArgumentsJSON, page.ArgumentsJSON)
		require.Equal(t, menu.Stage, page.Stage)
	})

	t.Run("a decline dispatches nothing", func(t *testing.T) {
		fixture := newRegistryFixture(t, 1, 1)
		fixture.list[0].Effect = sdkaction.EffectDestructive
		fixture.list[0].Confirmation = &sdkaction.Confirmation{Title: "Confirm action", Message: "Check the selected scope.", Label: "Continue"}
		hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
		service := usePipelineGuardRecorder(t, hub)
		hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) { return false, nil })))
		_, err := hub.Action(withPageLane(ctx, laneRun), pipelineGuardPlugin, pipelineGuardRequest(fixture))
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
		_, err := hub.Action(withPageLane(ctx, laneRun), pipelineGuardPlugin, request)
		requirePipelineCode(t, err, "UNSUPPORTED")
		require.Zero(t, provider.dispatches.Load())
		require.Empty(t, presented)
	})

	t.Run("a host action is refused whoever asks", func(t *testing.T) {
		hub, provider, ctx, request, presented := pageLaneFixture(t, sdkaction.EffectWrite)
		for _, id := range []string{DeleteActionID, "omniview/resource.apply.v1", "omniview/anything.at.all"} {
			request.Action = id
			_, err := hub.Action(withPageLane(ctx, laneRun), pipelineGuardPlugin, request)
			requirePipelineCode(t, err, "INVALID_REQUEST")
		}
		require.Zero(t, provider.dispatches.Load())
		require.Empty(t, presented)
	})
}

// The lane refuses a host action itself, before the controller and before a place in the quota is taken, and says what the page reads as a denial: the refusal is
// FORBIDDEN and the host attests that nothing was dispatched.
func TestPageLanesRefuseAHostActionBeforeTheController(t *testing.T) {
	var calls atomic.Int32
	service, ctx, _ := newWailsLaneFixture(t, pageLaneController{action: func(context.Context, string, resourcev2.ActionRequest) (resourcev2.Value, error) {
		calls.Add(1)
		return resourcev2.Value{Kind: "null"}, nil
	}})
	for _, lane := range []string{laneRead, laneRun} {
		for _, id := range []string{DeleteActionID, "omniview/resource.apply.v1"} {
			_, err := service.Run(ctx, "p1", lane, pageLaneRequestJSON(t, func(r *resourcev2.ActionRequest) { r.Action = id }))
			refusal := requireActionBindingFailure(t, err)
			require.Equal(t, "FORBIDDEN", refusal.Code)
			require.True(t, refusal.NotDispatched)
		}
	}
	require.Zero(t, calls.Load())
}

type pageLaneController struct {
	wailsController
	action func(context.Context, string, resourcev2.ActionRequest) (resourcev2.Value, error)
}

func (c pageLaneController) Action(ctx context.Context, pluginID string, request resourcev2.ActionRequest) (resourcev2.Value, error) {
	return c.action(ctx, pluginID, request)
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

// A page's lanes mark the call with the lane's name and take only a resource target; a connection or plugin action is not for a page, and the host does not
// take the lane's word for it: the request is looked at here, before the controller.
func TestPageLanesMarkTheCallAndTakeOnlyAResourceTarget(t *testing.T) {
	var seen atomic.Value
	var calls atomic.Int32
	controller := pageLaneController{action: func(ctx context.Context, _ string, _ resourcev2.ActionRequest) (resourcev2.Value, error) {
		calls.Add(1)
		seen.Store(pageLaneOf(ctx))
		return resourcev2.Value{Kind: "null"}, nil
	}}
	service, ctx, _ := newWailsLaneFixture(t, controller)

	for _, lane := range []string{laneRead, laneRun} {
		t.Run(lane, func(t *testing.T) {
			calls.Store(0)
			result, err := service.Run(ctx, "p1", lane, pageLaneRequestJSON(t, nil))
			require.NoError(t, err)
			require.NotNil(t, result.Value)
			require.Equal(t, lane, seen.Load())

			for name, mutate := range map[string]func(*resourcev2.ActionRequest){
				"connection": func(r *resourcev2.ActionRequest) { r.TypeTarget = nil },
				"plugin": func(r *resourcev2.ActionRequest) {
					r.TypeTarget = nil
					r.Route = resourcev2.AccessRoute{}
				},
			} {
				_, err = service.Run(ctx, "p1", lane, pageLaneRequestJSON(t, mutate))
				requireActionBindingCode(t, err, "FORBIDDEN")
				require.EqualValues(t, 1, calls.Load(), name)
			}
		})
	}

	// The host's own lane for a window carries no mark.
	_, err := service.Run(ctx, "p1", laneUnary, pageLaneRequestJSON(t, nil))
	require.NoError(t, err)
	require.Empty(t, seen.Load())
}

// The run lane is bounded per window by what is in flight, so that a page cannot queue native confirmations without end. A run that ends gives its place back,
// and the read lane takes none.
func TestRunLaneBoundsRunsInFlightPerWindow(t *testing.T) {
	release := make(chan struct{})
	var entered sync.WaitGroup
	var dispatched atomic.Int32
	controller := pageLaneController{action: func(ctx context.Context, _ string, _ resourcev2.ActionRequest) (resourcev2.Value, error) {
		dispatched.Add(1)
		entered.Done()
		select {
		case <-release:
		case <-ctx.Done():
		}
		return resourcev2.Value{Kind: "null"}, nil
	}}
	service, ctx, _ := newWailsLaneFixture(t, controller)
	encoded := pageLaneRequestJSON(t, nil)

	entered.Add(actionPageRunQuota)
	var done sync.WaitGroup
	failures := make(chan error, actionPageRunQuota)
	for range actionPageRunQuota {
		done.Go(func() {
			if _, err := service.Run(ctx, "p1", laneRun, encoded); err != nil {
				failures <- err
			}
		})
	}
	entered.Wait()

	_, err := service.Run(ctx, "p1", laneRun, encoded)
	limit := requireActionBindingFailure(t, err)
	require.Equal(t, apperror.TypeResourceLimit, limit.Type)
	require.True(t, limit.NotDispatched)
	require.EqualValues(t, actionPageRunQuota, dispatched.Load(), "a refused run reaches no controller")

	entered.Add(1)
	close(release)
	_, err = service.Run(ctx, "p1", laneRead, encoded)
	require.NoError(t, err, "the read lane has no quota")
	done.Wait()
	close(failures)
	for err := range failures {
		require.NoError(t, err)
	}

	// Every place is back.
	entered.Add(1)
	_, err = service.Run(ctx, "p1", laneRun, encoded)
	require.NoError(t, err)
}
