package resource

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// pageApply is a page's runAction of the host's apply, through the window's Wails service, the real hub and this controller.
func (f *applyFixture) pageApply(window context.Context, t *testing.T, service *actions.Service, input actions.ApplyRequest) error {
	t.Helper()
	encoded, err := json.Marshal(resourcev2.ActionRequest{Route: input.Route, Reference: input.Reference, Action: actions.ApplyActionID, Input: input.Input})
	require.NoError(t, err)
	_, err = service.Run(window, "p1", "run", string(encoded))
	return err
}

func pageApplyService(t *testing.T, f *applyFixture) (*actions.Service, context.Context) {
	t.Helper()
	windows, window := newActionTestWindows(t.Context(), t, nil)
	return actions.NewService(f.ctrl, windows, nil, actions.NewHostCatalog()), window(1)
}

// A page applies an edit to its own plugin's record: the person is asked with the change list as for the window's own apply, one fenced update is sent, and
// the run is recorded.
func TestAPageAppliesToItsOwnRecordAndThePersonIsAsked(t *testing.T) {
	f := newApplyFixture(t)
	service, window := pageApplyService(t, f)
	require.NoError(t, f.pageApply(window, t, service, f.request(t, "r1", nil)))
	require.Len(t, f.asked, 1)
	require.True(t, f.asked[0].Context.Unchecked)
	require.Len(t, f.mutations, 1)
	require.Equal(t, new("r1"), f.mutations[0].ExpectedRevision)
	require.Len(t, f.activity.Snapshot().Records, 1)
	requireNoSecret(t, f)
}

// A decline is the person's answer to the page: the same apply is denied for a while without a question, and nothing is written.
func TestAPagesDeclinedApplyIsNotAskedAgainForAWhile(t *testing.T) {
	f := newApplyFixture(t)
	f.approve = false
	service, window := pageApplyService(t, f)
	for range 2 {
		problem := requireAppError(t, f.pageApply(window, t, service, f.request(t, "r1", nil)))
		require.Equal(t, "DECLINED", problem.Code)
		require.True(t, problem.NotDispatched)
	}
	require.Len(t, f.asked, 1)
	require.Empty(t, f.mutations)
}

// A page's apply holds every fence of the window's: another plugin's record, an apply without the incarnation the page read, a stale revision and a build
// whose consent window cannot show the change list are refused before the person is asked, and nothing is written.
func TestAPagesApplyKeepsEveryFenceOfTheWindows(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*applyFixture, *actions.ApplyRequest)
		code   string
	}{
		"another plugin's record": {func(_ *applyFixture, r *actions.ApplyRequest) { r.Reference.Address.Provider = "other-plugin" }, "INVALID_REQUEST"},
		"no incarnation":          {func(_ *applyFixture, r *actions.ApplyRequest) { r.Reference.Incarnation = nil }, "INVALID_REQUEST"},
		"stale revision":          {func(f *applyFixture, _ *actions.ApplyRequest) { f.stored.SourceRevision = new("r2") }, "CONFLICT"},
		"stable build":            {func(f *applyFixture, _ *actions.ApplyRequest) { f.ctrl.SetChangeListConsent(false) }, "UNSUPPORTED"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newApplyFixture(t)
			service, window := pageApplyService(t, f)
			input := f.request(t, "r1", nil)
			tc.change(f, &input)
			problem := requireAppError(t, f.pageApply(window, t, service, input))
			require.Equal(t, tc.code, problem.Code)
			require.True(t, problem.NotDispatched)
			require.Empty(t, f.asked)
			require.Empty(t, f.mutations)
			var app *apperror.AppError
			require.ErrorAs(t, problem, &app)
		})
	}
}
