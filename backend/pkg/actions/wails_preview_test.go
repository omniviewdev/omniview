package actions

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// previewController answers a dry run and counts every path that could change
// something. The embedded interface is nil, so any other method panics.
type previewController struct {
	wailsController
	previews atomic.Int32
	writes   atomic.Int32
	seen     resourcev2.ActionRequest
	answer   sdkaction.Preview
	fail     error
}

func (c *previewController) Preview(_ context.Context, _ string, request resourcev2.ActionRequest) (sdkaction.Preview, ActionObservation, error) {
	c.previews.Add(1)
	c.seen = request
	return c.answer, ActionObservation{}, c.fail
}

func (c *previewController) Action(context.Context, string, resourcev2.ActionRequest) (resourcev2.Value, error) {
	c.writes.Add(1)
	return resourcev2.Value{}, nil
}

func (c *previewController) StreamAction(context.Context, string, resourcev2.ActionRequest) (string, error) {
	c.writes.Add(1)
	return "", nil
}

func (c *previewController) StartResourceAction(context.Context, sdkactivity.StartResourceActionRequest) (sdkactivity.Record, error) {
	c.writes.Add(1)
	return sdkactivity.Record{}, nil
}

func (c *previewController) RunBulk(context.Context, string, BulkRequest) (sdkactivity.Record, error) {
	c.writes.Add(1)
	return sdkactivity.Record{}, nil
}

func (c *previewController) RetryAction(context.Context, string, RetryRequest) (sdkactivity.Record, error) {
	c.writes.Add(1)
	return sdkactivity.Record{}, nil
}

func (c *previewController) RunDeleteBatch(context.Context, string, DeleteBatchRequest) (DeleteBatchResult, error) {
	c.writes.Add(1)
	return DeleteBatchResult{}, nil
}

func TestWailsPreviewAnswersForAWindowAndRunsNothing(t *testing.T) {
	controller := &previewController{answer: sdkaction.Preview{
		Changes:  []sdkaction.Change{{Path: "/spec/replicas", Op: sdkaction.ChangeReplace, Before: "1", After: "3"}},
		Warnings: []string{"Review the count."}, Blockers: []string{"The target is locked."},
	}}
	service, ctx, _ := newWailsLaneFixture(t, controller)
	encoded, err := service.Preview(ctx, "p1", wailsTestActionJSON)
	require.NoError(t, err)
	require.JSONEq(t, `{"changes":[{"path":"/spec/replicas","op":"replace","before":"1","after":"3"}],"warnings":["Review the count."],"blockers":["The target is locked."]}`, encoded,
		"a blocker is data, not a failure")
	require.Equal(t, "restart", controller.seen.Action)
	require.Equal(t, "9007199254740993", controller.seen.Input.Int, "the exact input travels, without rounding")
	require.EqualValues(t, 1, controller.previews.Load())
	require.Zero(t, controller.writes.Load())
}

func TestWailsPreviewAnswersAnEmptyPreviewWithEmptyLists(t *testing.T) {
	controller := &previewController{answer: sdkaction.Preview{Changes: []sdkaction.Change{}, Warnings: []string{}, Blockers: []string{}}}
	service, ctx, _ := newWailsLaneFixture(t, controller)
	encoded, err := service.Preview(ctx, "p1", wailsTestActionJSON)
	require.NoError(t, err)
	require.JSONEq(t, `{"changes":[],"warnings":[],"blockers":[]}`, encoded)
}

func TestWailsRunRefusesAChangedDescriptorAfterPreview(t *testing.T) {
	r := newPreviewRig(t, nil)
	person := &countedApprover{}
	r.hub.SetBroker(NewBroker(person))
	records := usePipelineGuardRecorder(t, r.hub)
	windows := newTestWindows(t)
	ctx := windows.caller(1)
	service := NewService(&wailsLaneController{Hub: r.hub}, windows.windows, nil, NewHostCatalog())
	r.discover(ctx, t)
	r.provider.preview = func(context.Context, resourcev2.ActionRequest) (sdkaction.Preview, error) {
		return sdkaction.Preview{}, nil
	}
	request, err := json.Marshal(r.request)
	require.NoError(t, err)
	_, err = service.Preview(ctx, pipelineGuardPlugin, string(request))
	require.NoError(t, err)

	r.list[0].Label = "New declaration"
	r.hub.Registry().Invalidate(pipelineGuardPlugin, r.request.Route.Connection)
	envelope, err := json.Marshal(map[string]any{
		"pluginID": pipelineGuardPlugin, "request": json.RawMessage(request),
		"presentation": map[string]string{"title": "Inspect"},
	})
	require.NoError(t, err)
	_, err = service.Run(ctx, pipelineGuardPlugin, laneTracked, string(envelope))
	require.Equal(t, "RESET_REQUIRED", requireActionBindingFailure(t, err).Code)
	require.Zero(t, person.asked.Load())
	require.Empty(t, records.Snapshot().Records)
}

func TestWailsPreviewRefusesEveryCallerButAnAuthenticatedWindow(t *testing.T) {
	controller := &previewController{}
	service, window, _ := newWailsLaneFixture(t, controller)
	page := window.Value(application.WindowKey)
	for name, ctx := range map[string]context.Context{
		"no caller":  t.Context(),
		"host":       invocation.HostContext(t.Context()),
		"agent":      invocation.ForAgent("session-1").Context(t.Context()),
		"plugin":     invocation.ForPlugin("p1").Context(t.Context()),
		"automation": invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", "p1", "conn-1")).Context(t.Context()),
		"unknown window": invocation.WithNativeWindowID(
			context.WithValue(invocation.HostContext(t.Context()), application.WindowKey, page), 17),
	} {
		t.Run(name, func(t *testing.T) {
			// A refusal comes before the request is read, so malformed text proves the order.
			encoded, err := service.Preview(ctx, "p1", `malformed JSON`)
			require.Equal(t, "FORBIDDEN", requireActionBindingFailure(t, err).Code)
			require.Empty(t, encoded)
		})
	}
	require.Zero(t, controller.previews.Load())
	require.Zero(t, controller.writes.Load())
}

func TestWailsPreviewRefusesWhatOnlyTheHostMaySet(t *testing.T) {
	controller := &previewController{}
	service, ctx, _ := newWailsLaneFixture(t, controller)
	origin, marshalErr := json.Marshal(fixtureOrigin())
	require.NoError(t, marshalErr)
	inject := func(field, value string) string {
		return strings.TrimSuffix(wailsTestActionJSON, "}") + `,"` + field + `":` + value + `}`
	}
	for name, test := range map[string]struct{ encoded, detail string }{
		"origin":       {inject("origin", string(origin)), "unknown domain DTO field: origin"},
		"context":      {inject("context", string(origin)), "unknown domain DTO field: context"},
		"operation id": {inject("operationId", `"op-1"`), "Action operation IDs are reserved for the host."},
	} {
		t.Run(name, func(t *testing.T) {
			encoded, err := service.Preview(ctx, "p1", test.encoded)
			app := requireActionBindingFailure(t, err)
			require.Equal(t, "INVALID_REQUEST", app.Code)
			require.Equal(t, test.detail, app.Detail)
			require.Empty(t, encoded)
		})
	}
	require.Zero(t, controller.previews.Load())
	require.Zero(t, controller.writes.Load())
}

func TestWailsPreviewReportsARefusalWithoutAPreview(t *testing.T) {
	refusal := apperror.ForResource(resourcev2.NewError("UNSUPPORTED", "The provider does not advertise this action execution lane."), "")
	controller := &previewController{fail: refusal}
	service, ctx, _ := newWailsLaneFixture(t, controller)
	encoded, err := service.Preview(ctx, "p1", wailsTestActionJSON)
	app := requireActionBindingFailure(t, err)
	require.Equal(t, "UNSUPPORTED", app.Code)
	require.Empty(t, encoded)
	require.Empty(t, refusal.RequestID, "classification must not mutate native errors")
	require.Zero(t, controller.writes.Load())
}
