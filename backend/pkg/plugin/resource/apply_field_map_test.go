package resource

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The apply is the host's action: whatever a provider names by field when the stored object is read or written, every lane of the
// apply answers with the host's sentence only, through the host's own adapter of the provider.
func TestTheApplyCarriesNoFieldMapOnAnyLane(t *testing.T) {
	refusal := &resourcev2.ResourceOperationError{
		Code: "INVALID_INPUT", Message: "The input was not accepted.", Fields: map[string]string{"/replicas": "Too many."},
	}
	atWrite := func(f *applyFixture) {
		f.provider.MutateFunc = func(context.Context, resourcev2.MutationRequest) (resourcev2.Record, error) {
			return resourcev2.Record{}, refusal
		}
	}
	atRead := func(f *applyFixture) {
		f.provider.GetFunc = func(context.Context, resourcev2.GetRequest) (resourcev2.Record, error) {
			return resourcev2.Record{}, refusal
		}
	}
	encode := func(t *testing.T, value any) string {
		t.Helper()
		encoded, err := json.Marshal(value)
		require.NoError(t, err)
		return string(encoded)
	}
	request := func(input actions.ApplyRequest) resourcev2.ActionRequest {
		return resourcev2.ActionRequest{Route: input.Route, Reference: input.Reference, Action: actions.ApplyActionID, Input: input.Input}
	}
	pageRun := func(f *applyFixture, t *testing.T, service *actions.Service, window context.Context, input actions.ApplyRequest) error {
		return f.pageApply(window, t, service, input)
	}
	windowRun := func(_ *applyFixture, t *testing.T, service *actions.Service, window context.Context, input actions.ApplyRequest) error {
		_, err := service.Run(window, "p1", "apply", encode(t, map[string]any{"route": input.Route, "reference": input.Reference, "input": input.Input}))
		return err
	}
	preview := func(_ *applyFixture, t *testing.T, service *actions.Service, window context.Context, input actions.ApplyRequest) error {
		_, err := service.Preview(window, "p1", encode(t, request(input)))
		return err
	}
	for name, tc := range map[string]struct {
		refuse func(*applyFixture)
		ask    func(*applyFixture, *testing.T, *actions.Service, context.Context, actions.ApplyRequest) error
	}{
		"a page's apply refused at the write":     {atWrite, pageRun},
		"a page's apply refused at the read":      {atRead, pageRun},
		"the window's apply refused at the write": {atWrite, windowRun},
		"the window's apply refused at the read":  {atRead, windowRun},
		"a preview refused at the read":           {atRead, preview},
	} {
		t.Run(name, func(t *testing.T) {
			f := newApplyFixture(t)
			input := f.request(t, "r1", nil)
			service, window := pageApplyService(t, f)
			tc.refuse(f)

			err := tc.ask(f, t, service, window, input)

			problem := requireAppError(t, err)
			require.Equal(t, "INVALID_REQUEST", problem.Code, problem.Detail)
			require.Nil(t, problem.Fields)
			require.NotContains(t, problem.Error(), "Too many.")
		})
	}
}
