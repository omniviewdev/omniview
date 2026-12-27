package resource

import (
	"context"
	"encoding/json"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// deleteDialog is a window that asks with its own dialog, over a delete of the named objects.
func deleteDialog(t *testing.T, ctrl *controller, ids ...string) (func() actions.RunResult, func(actions.RunResult) (actions.RunResult, error)) {
	t.Helper()
	var create func(application.Window)
	realm := invocation.NewWindowRealm(nil, invocation.WithNativeWindowCreation(func(add func(application.Window)) { create = add }))
	window := &estatePerfWindow{id: 1}
	create(window)
	input := nativeDeleteBatchRequest(t, ctrl, ids...)
	service := actions.NewService(ctrl, invocation.NewAuthenticatedWindows(realm), nil, actions.NewHostCatalog())
	encoded, err := json.Marshal(map[string]any{
		"route": input.Route, "targets": input.Targets, "token": strconv.FormatInt(time.Now().UnixMilli(), 10) + "." + uuid.NewString(),
	})
	require.NoError(t, err)
	call := invocation.WithNativeWindowID(context.WithValue(t.Context(), application.WindowKey, window), window.ID())
	ask := func() actions.RunResult {
		asked, askErr := service.RunAsking(call, "p1", "delete", string(encoded))
		require.NoError(t, askErr)
		require.NotNil(t, asked.Question)
		return asked
	}
	yes := func(asked actions.RunResult) (actions.RunResult, error) {
		return service.RunApproved(call, "p1", "delete", string(encoded), asked.Question.ID)
	}
	return ask, yes
}

// The count of what depends on the targets is a courtesy: the question waits a moment for it, and after the yes nothing waits for it at all.
func TestADeletesCountNeverHoldsItsSend(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _ := newTestControllerWithEmitter(t)
		newTestActionRecorder(t, ctrl)
		provider := finiteTestProvider("native")
		var gets atomic.Int32
		provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
			gets.Add(1)
			return batchDeleteRecord(req), nil
		}
		var sending sync.Mutex
		var first time.Time
		provider.MutateFunc = func(_ context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
			sending.Lock()
			defer sending.Unlock()
			if first.IsZero() {
				first = time.Now()
			}
			return batchDeleteRecord(resourcev2.GetRequest{Route: req.Route, Reference: req.Reference, Representation: "native"}), nil
		}
		registerMockPlugin(ctrl, "p1", provider)
		var counts atomic.Int32
		ctrl.SetDependents(dependentCounterFunc(func(ctx context.Context, _ string, _ resourcev2.AccessRoute, _ resourcev2.ResourceReference) access.DependentCounts {
			counts.Add(1)
			<-ctx.Done()
			return access.NotCounted()
		}))
		ids := make([]string, 26)
		for i := range ids {
			ids[i] = "o" + strconv.Itoa(i)
		}
		ask, yes := deleteDialog(t, ctrl, ids...)
		began := time.Now()
		asked := ask()
		require.Equal(t, actions.CountWait, time.Since(began))
		counted := counts.Load()
		began = time.Now()
		_, err := yes(asked)
		require.NoError(t, err)
		require.Zero(t, first.Sub(began), "nothing waits between the yes and the first send")
		require.Equal(t, counted, counts.Load(), "nothing is counted after the yes")
		require.EqualValues(t, 2*len(ids), gets.Load(), "one read of each for the question and one before its DELETE")
		ctrl.StopConsent()
	})
}

// One object gone between the question and the yes is told as gone, and the others are deleted.
func TestAnObjectGoneUnderTheQuestionDoesNotHoldBackTheRest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _ := newTestControllerWithEmitter(t)
		newTestActionRecorder(t, ctrl)
		provider := finiteTestProvider("native")
		var gone atomic.Bool
		provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
			if gone.Load() && req.Reference.Address.ID == "two" {
				return resourcev2.Record{}, resourcev2.NewError("NOT_FOUND", "gone")
			}
			return batchDeleteRecord(req), nil
		}
		var sending sync.Mutex
		var sent []string
		provider.MutateFunc = func(_ context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
			sending.Lock()
			defer sending.Unlock()
			sent = append(sent, req.Reference.Address.ID)
			return batchDeleteRecord(resourcev2.GetRequest{Route: req.Route, Reference: req.Reference, Representation: "native"}), nil
		}
		registerMockPlugin(ctrl, "p1", provider)
		ask, yes := deleteDialog(t, ctrl, "one", "two", "three")
		asked := ask()
		gone.Store(true)
		result, err := yes(asked)
		require.NoError(t, err)
		require.Nil(t, result.Question)
		require.ElementsMatch(t, []string{"one", "three"}, sent)
		require.Equal(t, "skipped", result.Delete.Outcomes[1].Status)
		require.Equal(t, "This resource is gone. It was not deleted.", result.Delete.Outcomes[1].Error.Detail)
		ctrl.StopConsent()
	})
}

// Facts that are not taken cannot say what they warned of: that something warned is not lost with them.
func TestWarningsInFactsThatAreNotTakenAreSaidToBeThere(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	for said, facts := range map[bool]map[string]resourcev2.FactValue{
		true:  {"delete.warnings": resourcev2.StringsFact([]string{"Data is lost."})},
		false: {"delete.finalizers": resourcev2.StringsFact([]string{"example.org/wait"})},
	} {
		preview := &deletePreview{}
		// A type that declares no fact takes none.
		ctrl.addDerivedDeleteEvidence(resourcev2.ResourceType{}, &resourcev2.DerivedFacts{Facts: facts}, preview)
		require.Equal(t, said, preview.WarningsCut)
		require.Empty(t, preview.Warnings)
	}
}
