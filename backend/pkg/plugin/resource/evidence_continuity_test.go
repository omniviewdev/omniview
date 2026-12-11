package resource

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/evidence"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestEvidenceEpochTracksAdmittedSourceLossAndReopen(t *testing.T) {
	for _, tc := range []struct {
		name   string
		lose   func(*sourceSession, scriptedSourceOpen)
		reopen bool
	}{
		{name: "reset", reopen: true, lose: func(_ *sourceSession, open scriptedSourceOpen) {
			sourceSend(open.stream, resourcev2.SourceFrame{Reset: &resourcev2.SourceReset{Reason: resourcev2.SourceResetContinuityLost}})
		}},
		{name: "terminal_failure", reopen: true, lose: func(_ *sourceSession, open scriptedSourceOpen) {
			sourceSend(open.stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "PROVIDER_ERROR"}})
		}},
		{name: "transport_denial", reopen: true, lose: func(session *sourceSession, open scriptedSourceOpen) {
			// The SDK wraps a denial after streaming began in RESET_REQUIRED.
			session.receiveError(open.request.Generation, &resourcev2.ResourceOperationError{
				Code: "RESET_REQUIRED", Err: resourcev2.NewError("FORBIDDEN", "denied"),
			})
		}},
		{name: "binding_mismatch", lose: func(_ *sourceSession, open scriptedSourceOpen) {
			sourceSend(open.stream, resourcev2.SourceFrame{Reset: &resourcev2.SourceReset{Reason: resourcev2.SourceResetBindingChanged}})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl, _, provider, target := sourceTestFixture(t)
			_ = retryTestClock(ctrl) // Reopen explicitly, not on a wall-clock timer.
			var epochs evidence.Epochs
			ctrl.SetEvidenceContinuityBarrier(epochs.RecordGap)
			route := evidence.Route{PluginID: "p1", ConnectionID: target.Target.Route.Connection}
			ctx := testInvocationContext()
			view := sourceTestOpen(t, ctrl, target)
			t.Cleanup(func() { require.NoError(t, ctrl.CloseSourceView(ctx, "p1", view.ViewID)) })
			open := sourceNextOpen(t, provider)
			following := func() bool {
				states, err := ctrl.GetSourceStates(ctx, "p1", target.Target.Route)
				return err == nil && states.Types[target.Target.Type].State == sourceStateFollowing
			}
			sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
			require.Eventually(t, following, time.Second, time.Millisecond)
			old, releaseOld, err := epochs.Pin(route)
			require.NoError(t, err)
			defer releaseOld()

			tc.lose(retryTestSession(ctrl, view.ViewID), open)
			select {
			case <-old.Context().Done():
			case <-time.After(time.Second):
				t.Fatal("lost source observation did not retire the evidence epoch")
			}
			fresh, releaseFresh, err := epochs.Pin(route)
			require.NoError(t, err)
			defer releaseFresh()
			require.Equal(t, evidence.ContinuityUnknown, fresh.Continuity())
			if tc.reopen {
				require.NoError(t, ctrl.RefreshSourceView(ctx, "p1", view.ViewID))
				reopened := sourceNextOpen(t, provider)
				require.NotEqual(t, open.request.Generation, reopened.request.Generation)
				sourceSend(reopened.stream, sourceBoundary(resourcev2.EnumerationExhausted))
				require.Eventually(t, following, time.Second, time.Millisecond)
				require.True(t, fresh.Current(), "reopen must not rotate the same loss twice")
				require.False(t, old.Current(), "a new source baseline must not revive the old evidence epoch")
			}
		})
	}
}
