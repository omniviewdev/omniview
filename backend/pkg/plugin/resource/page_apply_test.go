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
	encoded, err := json.Marshal(resourcev2.ActionRequest{Route: input.Route, Reference: input.Reference, Action: actions.ApplyActionID, Input: input.Input, OperationID: pageNonce})
	require.NoError(t, err)
	_, err = service.Run(window, "p1", "run", string(encoded))
	return err
}

// What the activity operation of a page's apply says of where it came from.
const pageStartedApply = "Started by a page of the plugin."

// A window's own apply is asked and recorded as before: no page is named.
func TestAWindowsApplyNamesNoPage(t *testing.T) {
	f := newApplyFixture(t)
	_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))
	require.NoError(t, err)
	require.Len(t, f.asked, 1)
	require.Equal(t, "Apply changes to "+f.asked[0].Subject.Name+"?", f.asked[0].Title)
	require.Empty(t, f.asked[0].PageOf)
	require.Empty(t, f.activity.Snapshot().Records[0].Presentation.Message)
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
	// The question says, in the host's words, that a page of the plugin asks, and names the plugin.
	require.Equal(t, "Apply changes to "+f.asked[0].Subject.Name+"?", f.asked[0].Title, "one form for all: the action and the object first")
	require.Equal(t, "p1", f.asked[0].PageOf)
	require.Len(t, f.mutations, 1)
	require.Equal(t, new("r1"), f.mutations[0].ExpectedRevision)
	records := f.activity.Snapshot().Records
	require.Len(t, records, 1)
	// History tells it from the person's own apply.
	require.Equal(t, pageStartedApply, records[0].Presentation.Message)
	requireNoSecret(t, f)
}

// The window withdraws a page's apply by stopping the call when the page on screen changes while the person is asked: an approval that comes after that
// writes nothing.
func TestAWithdrawnPageApplyWritesNothing(t *testing.T) {
	f := newApplyFixture(t)
	service, window := pageApplyService(t, f)
	call, withdraw := context.WithCancel(window)
	t.Cleanup(withdraw)
	f.onAsk = withdraw
	require.Error(t, f.pageApply(call, t, service, f.request(t, "r1", nil)))
	require.Len(t, f.asked, 1)
	require.Empty(t, f.mutations)
}

// pageWithdraw is the window's withdrawal of its page's apply of a record, through the window's Wails service: the answer says whether a question was
// withdrawn before the person's yes.
func pageWithdraw(window context.Context, t *testing.T, service *actions.Service, input actions.ApplyRequest) (bool, error) {
	t.Helper()
	return pageWithdrawNonce(window, t, service, input, pageNonce)
}

// The window's nonce for one page apply: it is sent with the apply and repeated on its withdrawal.
const pageNonce = "nonce-1"

func pageWithdrawNonce(window context.Context, t *testing.T, service *actions.Service, input actions.ApplyRequest, nonce string) (bool, error) {
	t.Helper()
	encoded, err := json.Marshal(resourcev2.ActionRequest{Route: input.Route, Reference: input.Reference, Action: actions.ApplyActionID, Input: resourcev2.Value{Kind: "null"}, OperationID: nonce})
	require.NoError(t, err)
	result, err := service.Run(window, "p1", "run-withdraw", string(encoded))
	if err != nil {
		return false, err
	}
	require.NotNil(t, result.Value)
	return result.Value.Bool, nil
}

// The window withdraws its page's apply while the person is asked: the host confirms the withdrawal, the run is a denial before dispatch, and nothing
// is written, though the person said yes after it.
func TestAPageApplyWithdrawnWhileAskedIsDeniedAndWritesNothing(t *testing.T) {
	f := newApplyFixture(t)
	service, window := pageApplyService(t, f)
	input := f.request(t, "r1", nil)
	var withdrawn bool
	f.onAsk = func() {
		var err error
		withdrawn, err = pageWithdraw(window, t, service, input)
		require.NoError(t, err)
	}
	problem := requireAppError(t, f.pageApply(window, t, service, input))
	require.True(t, withdrawn)
	require.Equal(t, "DECLINED", problem.Code)
	require.True(t, problem.NotDispatched)
	require.Empty(t, f.mutations)
	// Nothing is waiting any more.
	again, err := pageWithdraw(window, t, service, input)
	require.NoError(t, err)
	require.False(t, again)
}

// A withdrawal names the apply it withdraws by the window's nonce: a stale one, for an earlier apply of the same record, or none, withdraws nothing, and
// the apply that is waiting is asked and runs.
func TestAStaleWithdrawalWithdrawsNothing(t *testing.T) {
	f := newApplyFixture(t)
	service, window := pageApplyService(t, f)
	input := f.request(t, "r1", nil)
	f.onAsk = func() {
		for _, nonce := range []string{"nonce-0", ""} {
			withdrawn, err := pageWithdrawNonce(window, t, service, input, nonce)
			require.NoError(t, err)
			require.False(t, withdrawn, nonce)
		}
	}
	require.NoError(t, f.pageApply(window, t, service, input))
	require.Len(t, f.mutations, 1)
}

// A withdrawal that comes after the person's yes withdraws nothing: the host says so, and the run answers its own outcome.
func TestAPageApplyApprovedBeforeTheWithdrawalAnswersItsOutcome(t *testing.T) {
	f := newApplyFixture(t)
	service, window := pageApplyService(t, f)
	input := f.request(t, "r1", nil)
	mutate := f.provider.MutateFunc
	var withdrawn *bool
	f.provider.MutateFunc = func(ctx context.Context, request resourcev2.MutationRequest) (resourcev2.Record, error) {
		matched, err := pageWithdraw(window, t, service, input)
		require.NoError(t, err)
		withdrawn = &matched
		return mutate(ctx, request)
	}
	require.NoError(t, f.pageApply(window, t, service, input))
	require.Equal(t, new(false), withdrawn)
	require.Len(t, f.mutations, 1)
}

// The withdrawal lane takes only the host's apply of one resource.
func TestThePageWithdrawalLaneTakesOnlyAnApply(t *testing.T) {
	f := newApplyFixture(t)
	service, window := pageApplyService(t, f)
	input := f.request(t, "r1", nil)
	encoded, err := json.Marshal(resourcev2.ActionRequest{Route: input.Route, Reference: input.Reference, Action: actions.DeleteActionID, Input: resourcev2.Value{Kind: "null"}})
	require.NoError(t, err)
	_, err = service.Run(window, "p1", "run-withdraw", string(encoded))
	require.Equal(t, "FORBIDDEN", requireAppError(t, err).Code)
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

// saveAsking runs an apply as the window's own shell does: the asking way, by the lane given.
func saveAsking(window context.Context, t *testing.T, f *applyFixture, service *actions.Service) {
	t.Helper()
	input := f.request(t, "r1", nil)
	encoded, err := json.Marshal(input)
	require.NoError(t, err)
	_, err = service.RunAsking(window, "p1", "apply", string(encoded))
	require.NoError(t, err)
}

// The person's save from a window that calls the asking way writes with no window; the plain run is asked as before. A burst is asked, and so is any save beside a plugin with no process of its own.
func TestAWindowsOwnSaveAsksNobodyOnlyTheAskingWay(t *testing.T) {
	for name, unbacked := range map[string]bool{"quiet until a burst": false, "beside a plugin with no process": true} {
		t.Run(name, func(t *testing.T) {
			f := newApplyFixture(t)
			f.history.starts, f.history.outcomes = make(chan actions.RunStart, 16), make(chan observedDeleteOutcome, 16)
			f.ctrl.SetUnbackedUI(func() bool { return unbacked })
			service, window := pageApplyService(t, f)
			if !unbacked {
				for range 5 {
					saveAsking(window, t, f, service)
				}
				require.Empty(t, f.asked)
				require.Len(t, f.mutations, 5)
				// The history says where a save that nobody was asked about came from.
				for _, record := range f.activity.Snapshot().Records {
					require.Equal(t, "Started from the edit sheet.", record.Presentation.Message)
				}
			}
			saveAsking(window, t, f, service)
			require.Len(t, f.asked, 1)
		})
	}
}

func TestThePlainRunOfAnApplyIsAskedAsBefore(t *testing.T) {
	f := newApplyFixture(t)
	_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))
	require.NoError(t, err)
	require.Len(t, f.asked, 1)
}
