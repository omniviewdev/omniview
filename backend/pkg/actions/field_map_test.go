package actions

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

var errRefusedInput = &resourcev2.ResourceOperationError{
	Code: "INVALID_INPUT", Message: "The input was not accepted.", Fields: map[string]string{"/name": "Use\x00 lower case."},
}

// A provider's field map leaves the binding only for the person who gave the input of a plugin's action: its preview, a finite
// run of a window and a page's run. Every other lane, and the host's apply, answers the same refusal without it (the apply's
// lanes through the host's adapter of the provider: plugin/resource, TestTheApplyCarriesNoFieldMapOnAnyLane).
func TestOnlyPreviewAndRunLanesCarryAProvidersFieldMap(t *testing.T) {
	carried := map[string]string{"/name": "Use lower case."}
	// A hub whose provider refuses a finite action of the given effect, or a stream before it is ready.
	hubOf := func(t *testing.T, effect sdkaction.Effect, streaming bool) (*wailsLaneController, resourcev2.ActionRequest) {
		t.Helper()
		fixture := newRegistryFixture(t, 1, 1)
		fixture.list[0].Effect, fixture.list[0].Streaming = effect, streaming
		hub, provider, _ := newPipelineGuardHub(t, fixture, nil)
		usePipelineGuardRecorder(t, hub)
		provider.replyErr = errRefusedInput
		provider.stream = func(chan<- actionStreamEvent) error { return errRefusedInput }
		refuse := func(context.Context, string) (sdkactivity.Record, error) {
			return sdkactivity.Record{}, apperror.ForResource(errRefusedInput, "request-1")
		}
		return &wailsLaneController{
			Hub: hub,
			bulk: func(ctx context.Context, id string, _ BulkRequest) (sdkactivity.Record, error) {
				return refuse(ctx, id)
			},
			retry: func(ctx context.Context, id string, _ RetryRequest) (sdkactivity.Record, error) {
				return refuse(ctx, id)
			},
			apply: func(ctx context.Context, _ string, _ ApplyRequest) (sdkactivity.Record, error) {
				return sdkactivity.Record{}, applyProblem(ctx, errRefusedInput, true)
			},
		}, pipelineGuardRequest(fixture)
	}
	encode := func(t *testing.T, value any) string {
		t.Helper()
		encoded, err := json.Marshal(value)
		require.NoError(t, err)
		return string(encoded)
	}
	require.NotEmpty(t, wailsTestApplyJSON)
	pageApply := `{"route":{"connection":"conn-1"},"reference":` + wailsTestDeleteReferenceJSON + `,"action":"` + ApplyActionID +
		`","input":{"kind":"map","value":{}}}`

	for _, tc := range []struct {
		name      string
		lane      string
		effect    sdkaction.Effect
		streaming bool
		encoded   func(*testing.T, resourcev2.ActionRequest) string
		want      map[string]string
	}{
		{name: "a window's finite run", lane: laneUnary, effect: sdkaction.EffectRead, want: carried},
		{name: "a page's run", lane: laneFront, effect: sdkaction.EffectWrite, want: carried},
		{name: "a page's apply", lane: laneRun, effect: sdkaction.EffectWrite, encoded: func(*testing.T, resourcev2.ActionRequest) string { return pageApply }},
		{name: "a page's quiet read", lane: laneRead, effect: sdkaction.EffectRead},
		{name: "a stream refused before it is ready", lane: laneStream, effect: sdkaction.EffectRead, streaming: true},
		{name: "a tracked admission", lane: laneTracked, effect: sdkaction.EffectWrite, streaming: true, encoded: func(t *testing.T, request resourcev2.ActionRequest) string {
			return `{"pluginID":"` + pipelineGuardPlugin + `","request":` + encode(t, request) + `,"presentation":{"title":"Restart"}}`
		}},
		{name: "a batch", lane: laneBulk, effect: sdkaction.EffectWrite, encoded: func(t *testing.T, request resourcev2.ActionRequest) string {
			return `{"requests":[` + encode(t, request) + `]}`
		}},
		{name: "a retry", lane: laneRetry, effect: sdkaction.EffectWrite, encoded: func(t *testing.T, request resourcev2.ActionRequest) string {
			return `{"request":` + encode(t, request) + `,"retryOf":"prior"}`
		}},
		{name: "the window's apply", lane: laneApply, effect: sdkaction.EffectWrite, encoded: func(*testing.T, resourcev2.ActionRequest) string { return wailsTestApplyJSON }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			controller, request := hubOf(t, tc.effect, tc.streaming)
			service, ctx, _ := newWailsLaneFixture(t, controller)
			var encoded string
			if tc.encoded != nil {
				encoded = tc.encoded(t, request)
			} else {
				encoded = encode(t, request)
			}

			_, err := service.Run(ctx, pipelineGuardPlugin, tc.lane, encoded)

			var problem *apperror.AppError
			require.ErrorAs(t, err, &problem)
			require.Equal(t, "INVALID_REQUEST", problem.Code, problem.Detail)
			require.Equal(t, tc.want, problem.Fields)
		})
	}

	t.Run("a preview", func(t *testing.T) {
		rig := newPreviewRig(t, invocation.Authorizer(nil))
		rig.provider.preview = func(context.Context, resourcev2.ActionRequest) (sdkaction.Preview, error) {
			return sdkaction.Preview{}, errRefusedInput
		}
		service, ctx, _ := newWailsLaneFixture(t, &wailsLaneController{Hub: rig.hub})
		rig.discover(invocation.HostContext(t.Context()), t)

		_, err := service.Preview(ctx, pipelineGuardPlugin, encode(t, rig.request))

		var problem *apperror.AppError
		require.ErrorAs(t, err, &problem)
		require.Equal(t, carried, problem.Fields, problem.Detail)
	})
}
