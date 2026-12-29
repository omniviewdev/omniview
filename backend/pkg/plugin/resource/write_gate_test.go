package resource

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/writegate"
	"github.com/omniviewdev/omniview/backend/pkg/writegate/writegatetest"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func protects(ctrl *controller, after int) *writegatetest.Port {
	port := &writegatetest.Port{Owner: "p1", Connection: "conn-1", After: after}
	ctrl.WriteGate().Use(port)
	return port
}

// requireNotChanged holds what a caller is told of a refused write. sent says that an earlier send of it was made, and proven to have written nothing.
func requireNotChanged(t *testing.T, err error, sent bool) {
	t.Helper()
	problem := requireAppError(t, err)
	require.False(t, actions.OutcomeUnknown(err))
	require.Equal(t, "FORBIDDEN", problem.Code)
	require.Equal(t, writegatetest.Refusal, problem.Detail)
	require.Equal(t, !sent, problem.NotDispatched)
}

func TestAProtectedConnectionTakesNoWriteFromAnyCaller(t *testing.T) {
	for caller, scope := range map[string]*invocation.Scope{
		"a window": invocation.NewScope(invocation.KindWindow), "an agent": invocation.ForAgent("session"), "the host": invocation.NewScope(invocation.KindHost),
	} {
		for _, operation := range []string{"update", "delete"} {
			t.Run(caller+", "+operation, func(t *testing.T) {
				rig := newDeleteRig(t)
				rig.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
				_, approve := holdDeleteConsent(rig.ctrl)
				close(approve)
				request := deleteConsentRequest(t, rig.ctrl)
				if request.Operation = operation; operation == "update" {
					request.Input = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{}}
				}
				port := protects(rig.ctrl, 0)

				_, err := rig.ctrl.Mutate(scope.Context(t.Context()), "p1", request)

				requireNotChanged(t, err, false)
				require.Zero(t, rig.sentCount())
				require.Equal(t, []writegate.Ask{{Owner: "p1", Connection: "conn-1", Effect: writegate.Write}}, port.Asked())
				rig.ctrl.StopConsent()
			})
		}
	}
}

func TestADeleteOfSeveralStopsWhereItsConnectionBecomesProtected(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newDeleteRig(t)
		port := protects(rig.ctrl, 1)
		ask, yes := deleteDialog(t, rig.ctrl, "one", "two", "three")
		result, err := yes(ask())
		require.NoError(t, err)
		require.Equal(t, 1, rig.sentCount())
		require.Len(t, port.Asked(), 3)
		refused := 0
		for _, outcome := range result.Delete.Outcomes {
			if outcome.Status == "accepted" {
				continue
			}
			refused++
			require.Equal(t, "failed", outcome.Status)
			require.Equal(t, writegatetest.Refusal, outcome.Error.Detail)
			require.True(t, outcome.Error.NotDispatched)
		}
		require.Equal(t, 2, refused)
		rig.ctrl.StopConsent()
	})
}

// staleOnce is a plugin whose catalog moves under the first write, which it proves it did not make.
func staleOnce(provider *mockProvider) *atomic.Int32 {
	var sent atomic.Int32
	now := catalogMovedAfterwards(provider)
	provider.GetFunc = func(_ context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
		return batchDeleteRecord(request), nil
	}
	provider.MutateFunc = func(context.Context, resourcev2.MutationRequest) (resourcev2.Record, error) {
		sent.Add(1)
		now.Store(catalogWithAnother)
		return resourcev2.Record{}, resourcev2.WriteRefused(resourcev2.NewError(scopeCodeResetRequired, "The accepted catalog revision is no longer current."))
	}
	return &sent
}

func TestASecondSendOfADeleteAsksTheGateAgain(t *testing.T) {
	t.Run("one", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			rig := newDeleteRig(t)
			sent := staleOnce(rig.provider)
			_, approve := holdDeleteConsent(rig.ctrl)
			close(approve)
			request := deleteConsentRequest(t, rig.ctrl)
			port := protects(rig.ctrl, 1)
			_, err := rig.ctrl.Mutate(applyWindow(t), "p1", request)
			requireNotChanged(t, err, true)
			require.EqualValues(t, 1, sent.Load())
			require.Len(t, port.Asked(), 2)
			rig.ctrl.StopConsent()
		})
	})
	t.Run("of several", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			rig := newDeleteRig(t)
			sent := staleOnce(rig.provider)
			port := protects(rig.ctrl, 1)
			ask, yes := deleteDialog(t, rig.ctrl, "one")
			result, err := yes(ask())
			require.NoError(t, err)
			require.EqualValues(t, 1, sent.Load())
			require.Len(t, port.Asked(), 2)
			require.Equal(t, "failed", result.Delete.Outcomes[0].Status)
			require.Equal(t, writegatetest.Refusal, result.Delete.Outcomes[0].Error.Detail, "the host's words, and not said by the plugin")
			rig.ctrl.StopConsent()
		})
	})
}

func TestASaveOnAProtectedConnectionIsNotSent(t *testing.T) {
	f := newApplyFixture(t)
	port := protects(f.ctrl, 0)
	record, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))
	requireNotChanged(t, err, false)
	require.Empty(t, f.mutations)
	require.Equal(t, string(sdkaction.OutcomeDenied), record.Task.State)
	require.Equal(t, []writegate.Ask{{Owner: "p1", Connection: "conn-1", Effect: writegate.Write}}, port.Asked())
}

// An apply goes out again where the object moved under it. The connection becomes protected between two of the sends.
func TestASaveThatSettlesAgainAsksTheGateForEachSend(t *testing.T) {
	f := newApplyFixture(t)
	write, moves := f.provider.MutateFunc, 0
	f.provider.MutateFunc = func(ctx context.Context, request resourcev2.MutationRequest) (resourcev2.Record, error) {
		moves++
		f.restore("moved-"+string(rune('0'+moves)), func(body map[string]resourcev2.Value) { body["ready"] = num("1") })
		return write(ctx, request)
	}
	port := protects(f.ctrl, 2)
	record, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))
	requireNotChanged(t, err, false)
	require.Len(t, f.mutations, 2)
	require.Len(t, port.Asked(), 3)
	require.NotEqual(t, string(sdkaction.OutcomeUnknown), record.Task.State)
}

// A write with no pass of the gate reaches no plugin, however it came to the one function that sends.
func TestAWriteWithoutAPassIsNotSent(t *testing.T) {
	rig := newDeleteRig(t)
	var none writegate.Pass
	request := deleteConsentRequest(t, rig.ctrl)
	_, err := rig.ctrl.dispatchMutation(t.Context(), none, actionCatalogSource{ctrl: rig.ctrl, plugin: "p1", route: request.Route, provider: rig.provider}, rig.provider, request, resourcev2.ResourceType{})
	require.Error(t, err)
	require.False(t, actions.WriteUnsettled(err))
	require.Zero(t, rig.sentCount())
}

// The caller gives up while the gate is asked: nothing is sent, and nobody reads that the outcome is not known.
func TestAWriteGivenUpWhileTheGateIsAskedIsNotSent(t *testing.T) {
	requireCancelled := func(t *testing.T, err error) {
		t.Helper()
		problem := requireAppError(t, err)
		require.Equal(t, "CANCELLED", problem.Code)
		require.False(t, actions.OutcomeUnknown(err))
		require.True(t, problem.NotDispatched)
	}
	for caller, scope := range map[string]*invocation.Scope{
		"a window": invocation.NewScope(invocation.KindWindow), "an agent": invocation.ForAgent("session"), "the host": invocation.NewScope(invocation.KindHost),
	} {
		t.Run(caller+", update", func(t *testing.T) {
			rig := newDeleteRig(t)
			rig.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
			request := deleteConsentRequest(t, rig.ctrl)
			request.Operation, request.Input = "update", resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{}}
			ctx, cancel := context.WithCancel(scope.Context(t.Context()))
			defer cancel()
			call, left := actions.FollowCaller(ctx) // As the service of a window does.
			defer left()
			protects(rig.ctrl, 1).During = cancel
			_, err := rig.ctrl.Mutate(call, "p1", request)
			requireCancelled(t, err)
			require.Zero(t, rig.sentCount())
		})
	}
	t.Run("a save", func(t *testing.T) {
		f := newApplyFixture(t)
		ctx, cancel := context.WithCancel(applyWindow(t))
		defer cancel()
		protects(f.ctrl, 1).During = cancel
		record, err := f.ctrl.RunApply(ctx, "p1", f.request(t, "r1", nil))
		requireCancelled(t, err)
		require.Empty(t, f.mutations)
		require.Equal(t, string(sdkaction.OutcomeCancelled), record.Task.State)
	})
	t.Run("a save whose window left after the yes", func(t *testing.T) {
		f := newApplyFixture(t)
		ctx, cancel := context.WithCancel(applyWindow(t))
		defer cancel()
		call, left := actions.FollowCaller(ctx)
		defer left()
		protects(f.ctrl, 1).During = cancel
		record, err := f.ctrl.RunApply(call, "p1", f.request(t, "r1", nil))
		require.NoError(t, err, "the yes keeps the write")
		require.Len(t, f.mutations, 1)
		require.Equal(t, string(sdkaction.OutcomeSucceeded), record.Task.State)
	})
}

// The gate can take a while to answer. A connection that moved, or was configured anew, meanwhile takes no write.
func TestAWriteWhoseConnectionChangedWhileTheGateWasAskedIsNotSent(t *testing.T) {
	changes := map[string]struct {
		change     func(*controller)
		code, told string
	}{
		"moved": {change: func(c *controller) {
			c.targets.mu.Lock()
			defer c.targets.mu.Unlock()
			c.targets.replaced = map[[2]string]bool{{"p1", "conn-1"}: true}
		}, code: "RESET_REQUIRED", told: "conn-1 now points at another cluster. Nothing was changed."},
		"configured anew": {change: func(c *controller) {
			c.pluginsMu.Lock()
			defer c.pluginsMu.Unlock()
			c.plugins["p1"].sourceEpoch = map[string]uint64{"conn-1": 7}
		}, code: "RESET_REQUIRED", told: "Connection configuration changed. Nothing was changed."},
		"plugin replaced": {change: func(c *controller) {
			c.pluginsMu.Lock()
			defer c.pluginsMu.Unlock()
			// Its context is left running: what hears of the end has not yet.
			was := c.plugins["p1"]
			c.plugins["p1"] = &pluginState{provider: was.provider, version: was.version, ctx: was.ctx, cancel: was.cancel, generationID: "another"}
		}, code: "RESET_REQUIRED", told: "Connection configuration changed. Nothing was changed."},
	}
	requireTold := func(t *testing.T, err error, code, told string) {
		t.Helper()
		problem := requireAppError(t, err)
		require.False(t, actions.OutcomeUnknown(err))
		require.Equal(t, code, problem.Code)
		require.Equal(t, told, problem.Detail)
		require.True(t, problem.NotDispatched)
	}
	for name, change := range changes {
		for _, operation := range []string{"update", "delete"} {
			t.Run(name+", "+operation, func(t *testing.T) {
				rig := newDeleteRig(t)
				rig.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
				_, approve := holdDeleteConsent(rig.ctrl)
				close(approve)
				request := deleteConsentRequest(t, rig.ctrl)
				if request.Operation = operation; operation == "update" {
					request.Input = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{}}
				}
				rig.ctrl.WriteGate().Use(&writegatetest.Port{During: func() { change.change(rig.ctrl) }})

				_, err := rig.ctrl.Mutate(invocation.NewScope(invocation.KindWindow).Context(t.Context()), "p1", request)

				requireTold(t, err, change.code, change.told)
				require.Zero(t, rig.sentCount())
				rig.ctrl.StopConsent()
			})
		}
		t.Run(name+", a delete of several", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newDeleteRig(t)
				rig.ctrl.WriteGate().Use(&writegatetest.Port{During: func() { change.change(rig.ctrl) }})
				ask, yes := deleteDialog(t, rig.ctrl, "one")
				result, err := yes(ask())
				require.NoError(t, err)
				require.Zero(t, rig.sentCount())
				require.Equal(t, "failed", result.Delete.Outcomes[0].Status)
				require.Equal(t, change.told, result.Delete.Outcomes[0].Error.Detail)
				require.True(t, result.Delete.Outcomes[0].Error.NotDispatched)
				rig.ctrl.StopConsent()
			})
		})
		t.Run(name+", a save", func(t *testing.T) {
			f := newApplyFixture(t)
			f.ctrl.WriteGate().Use(&writegatetest.Port{During: func() { change.change(f.ctrl) }})
			record, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))
			requireTold(t, err, change.code, change.told)
			require.Empty(t, f.mutations)
			require.Equal(t, string(sdkaction.OutcomeDenied), record.Task.State)
			require.Contains(t, record.Presentation.Message, change.told)
		})
	}
}

// The object moved under the first send, so the save goes out again: the connection moved meanwhile.
func TestASecondSendOfASaveOnAMovedConnectionSaysSoInItsRecord(t *testing.T) {
	f := newApplyFixture(t)
	write := f.provider.MutateFunc
	f.provider.MutateFunc = func(ctx context.Context, request resourcev2.MutationRequest) (resourcev2.Record, error) {
		f.restore("moved-1", func(body map[string]resourcev2.Value) { body["ready"] = num("1") })
		return write(ctx, request)
	}
	asked := 0
	f.ctrl.WriteGate().Use(&writegatetest.Port{During: func() {
		if asked++; asked == 2 {
			f.ctrl.targets.mu.Lock()
			defer f.ctrl.targets.mu.Unlock()
			f.ctrl.targets.replaced = map[[2]string]bool{{"p1", "conn-1"}: true}
		}
	}})
	record, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))
	const told = "conn-1 now points at another cluster. Nothing was changed."
	problem := requireAppError(t, err)
	require.Equal(t, "RESET_REQUIRED", problem.Code)
	require.Equal(t, told, problem.Detail)
	require.True(t, problem.NotDispatched)
	require.Len(t, f.mutations, 1)
	require.Contains(t, record.Presentation.Message, told)
}
