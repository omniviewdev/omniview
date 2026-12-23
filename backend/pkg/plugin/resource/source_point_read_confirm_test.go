package resource

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// openAs opens the binding for the caller of ctx, without the sync a window's page makes.
func openAs(ctx context.Context, t *testing.T, ctrl *controller, binding viewdata.Binding) viewdata.Opened {
	t.Helper()
	opened, err := ctrl.ViewArm().Open(ctx, binding, viewdata.Reader{})
	require.NoError(t, err)
	return opened
}

// No open of a point read is made for nobody, whoever the session runs as: a window's stays with no owner and is not opened again, and an agent's closes with its reader, since no other call
// may read on under its authority.
func TestAnIdlePointReadIsNotOpenedAgainForNobody(t *testing.T) {
	for name, caller := range map[string]func(*testing.T, *controller) context.Context{
		"a window's session": func(t *testing.T, ctrl *controller) context.Context {
			_, ctx := windowScope(t, ctrl)
			return ctx
		},
		"an agent's session": func(t *testing.T, ctrl *controller) context.Context {
			agent := invocation.ForAgent("agent-session")
			t.Cleanup(func() { ctrl.RetireSourceOwner(agent.Principal().Owner()) })
			return agent.Context(t.Context())
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, true)
				withRecordPolicy(ctrl)
				ctx := caller(t, ctrl)
				opened := openAs(ctx, t, ctrl, pointWidgetBinding(target.Target, "w1"))
				open := readPoint(t, provider)
				synctest.Wait()
				session := viewOf(ctrl, opened.ViewID).session
				require.NoError(t, ctrl.ViewArm().Close(ctx, opened.ViewID))
				synctest.Wait()
				ctrl.sources.mu.Lock()
				idle := session.idle.Load() != 0
				ctrl.sources.mu.Unlock()
				require.Equal(t, name == "a window's session", idle)
				require.Equal(t, !idle, streamClosed(open))

				open.stream.Close()
				time.Sleep(sourceReopenBackoff[len(sourceReopenBackoff)-1])
				synctest.Wait()
				noOpens(t, provider, "a reconnect of a point read that nobody reads")
			})
		})
	}
}

// An agent's session runs as the call that opened it. When another call of the same agent joins it and the first call loses the record, a reconnect is not made as
// the first call: it is made as the call that may still read the record.
func TestAnAgentsPointReadIsOpenedAgainAsACallThatStillReadsTheRecord(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, true)
		policy := withRecordPolicy(ctrl)
		first, second := invocation.ForAgent("agent-session"), invocation.ForAgent("agent-session")
		for _, call := range []*invocation.Scope{first, second} {
			t.Cleanup(func() { ctrl.RetireSourceOwner(call.Principal().Owner()) })
		}
		binding := pointWidgetBinding(target.Target, "w1")
		openAs(first.Context(t.Context()), t, ctrl, binding)
		open := readPoint(t, provider)
		openAs(second.Context(t.Context()), t, ctrl, binding)
		synctest.Wait()
		noOpens(t, provider, "a second call of the agent joins the first one's session")

		policy.revoke(first.Principal().Owner())
		open.stream.Close()
		time.Sleep(sourceReopenBackoff[len(sourceReopenBackoff)-1])
		synctest.Wait()
		request, ok := invocation.FromContext(readPoint(t, provider).ctx)
		require.True(t, ok)
		require.Equal(t, second.Principal(), request.Principal(), "the reconnect is made as the call that may still read the record")
	})
}

// A delivery asks only about its recipient. A recipient that left the session before it was asked is not asked, and is given nothing.
func TestAPointReadGivesNothingToARecipientThatLeft(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, true)
		_, ctx := windowScope(t, ctrl)
		opened := openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, "w1"))
		readPoint(t, provider)
		synctest.Wait()
		require.False(t, viewOf(ctrl, opened.ViewID).session.AdmitDelivery("an-owner-that-left"))
	})
}

// The host keeps none of a point read's limitation text, and the frame that carries it is charged as the plugin sent it: a removal whose coverage carries a long
// limitation is applied, not refused as over a limit.
func TestAPointReadAppliesAChangeWhoseLimitationTheHostRewrites(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, events, provider, target, _ := pointWidgetsCatalogFixture(t, true)
		_, ctx := windowScope(t, ctrl)
		opened := openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, "w1"))
		open := readPoint(t, provider)
		synctest.Wait()
		reference := pointWidgetRecord(open.request.Target, "w1", "first").Reference
		sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{
			Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeRemove, Reference: &reference}},
			Coverage: &resourcev2.SourceCoverage{
				Enumeration: resourcev2.EnumerationExhausted, Consistency: resourcev2.ConsistencyBestEffort,
				Limitations: []string{strings.Repeat("widget w2 of team blue was skipped. ", 32)},
			},
		}})
		synctest.Wait()
		state := lastState(t, events, opened)
		require.Equal(t, viewdata.PhaseNotFound, state.Phase, "the removal is applied")
		require.Nil(t, state.Error)
	})
}

// A retired object session stays retired: when the catalog changes back, its old view does not open it again, a recovery does not bind it again, and a new binding of
// the record reads a session of its own.
func TestARetiredObjectSessionIsNeverOpenedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, events, provider, target, catalog := pointWidgetsCatalogFixture(t, true)
		_, ctx := windowScope(t, ctrl)
		old := openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, "w1"))
		readPoint(t, provider)
		synctest.Wait()
		retired := viewOf(ctrl, old.ViewID).session

		catalog.declare(t, ctrl, false)
		synctest.Wait()
		require.Equal(t, viewdata.PhaseFailed, lastState(t, events, old).Phase)
		catalog.declare(t, ctrl, true)
		synctest.Wait()
		_ = ctrl.ViewArm().Refresh(ctx, old.ViewID)
		synctest.Wait()
		noOpens(t, provider, "a refresh of the retired binding after the catalog changed back")
		recoverRoute(ctrl)
		synctest.Wait()
		noOpens(t, provider, "a recovery of the retired binding")
		require.Equal(t, viewdata.PhaseFailed, lastState(t, events, old).Phase)

		fresh := openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, "w1"))
		open := readPoint(t, provider)
		require.NotNil(t, open.request.Point)
		synctest.Wait()
		require.NotSame(t, retired, viewOf(ctrl, fresh.ViewID).session, "a new binding reads a session of its own")
		require.Equal(t, viewdata.PhaseReady, lastState(t, events, fresh).Phase)
	})
}

// A follow of a record of a type that does not select its ID is admitted as it was: for the collection that holds the record when it opens, and not asked again for
// the record at later reads.
func TestAFollowOfACollectionReadIsAdmittedAsBefore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, false)
		ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, _ string, at invocation.Target) error {
			if at.Object != "" {
				return errors.New("the policy names no record")
			}
			return nil
		}))
		_, ctx := windowScope(t, ctrl)
		host := &readHost{c: ctrl}
		follow := viewdata.FollowRecord{Plugin: "p1", Route: target.Target.Route, Reference: resourcev2.ResourceReference{Address: pointWidgetAddress(target.Target, "w1")}}
		changes := make(chan error, 8)
		type followed struct {
			stop func()
			err  error
		}
		done := make(chan followed, 1)
		go func() {
			stop, err := host.FollowRecord(ctx, follow, func(err error) { changes <- err })
			done <- followed{stop: stop, err: err}
		}()
		open := sourceNextOpen(t, provider)
		require.Nil(t, open.request.Point)
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: pointWidgetObservations(open.request.Target, "first", "w1", "w2")}})
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		result := <-done
		require.NoError(t, result.err)
		defer result.stop()
		synctest.Wait()

		upserted(open, pointWidgetObservations(open.request.Target, "second", "w1")[0])
		synctest.Wait()
		select {
		case err := <-changes:
			require.NoError(t, err, "the follow is told the change, as before")
		default:
			t.Fatal("the follow was told nothing")
		}
	})
}
