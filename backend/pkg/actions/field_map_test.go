package actions

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A provider's field map comes out of the hub on the public problem of a run, cleaned, on the window's own lane and on both page
// lanes: the binding sends that problem as its error.
func TestARunCarriesTheProvidersFieldMap(t *testing.T) {
	for name, lane := range map[string]func(context.Context) context.Context{
		"the window's run": func(ctx context.Context) context.Context { return ctx },
		"a page's run":     pageRunContext,
		"a page's read":    func(ctx context.Context) context.Context { return pageLaneContext(ctx, laneRead) },
	} {
		t.Run(name, func(t *testing.T) {
			hub, provider, ctx, request, _ := pageLaneFixture(t, sdkaction.EffectRead)
			provider.replyErr = &resourcev2.ResourceOperationError{
				Code: "INVALID_INPUT", Message: "The input was not accepted.", Fields: map[string]string{"/name": "Use\x00 lower case."},
			}

			_, err := hub.Action(lane(ctx), pipelineGuardPlugin, request)

			var problem *apperror.AppError
			require.ErrorAs(t, err, &problem)
			require.Equal(t, "INVALID_REQUEST", problem.Code)
			require.Equal(t, map[string]string{"/name": "Use lower case."}, problem.Fields)
			require.EqualValues(t, 1, provider.dispatches.Load())
		})
	}
}
