package resource

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// ownerPolicy admits every principal it has not revoked.
type ownerPolicy struct {
	mu      sync.Mutex
	revoked map[string]bool
}

func (p *ownerPolicy) revoke(owner string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.revoked[owner] = true
}

func (p *ownerPolicy) authorize(principal invocation.Principal, _ string, _ invocation.Target) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.revoked[principal.Owner()] {
		return errReaderRefused
	}
	return nil
}

func withOwnerPolicy(ctrl *controller) *ownerPolicy {
	policy := &ownerPolicy{revoked: make(map[string]bool)}
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(policy.authorize))
	return policy
}

// widgetCollection is a binding of the widgets' collection, which the session of the widgets reads and follows.
func widgetCollection(target resourcev2.ReadTarget) viewdata.ResourcesBinding {
	return viewdata.ResourcesBinding{
		Plugin: "p1", Connection: target.Route.Connection, Type: pointWidgetType, Scope: target.Scope,
		Representation: target.Representation, Updates: viewdata.UpdatesIfSupported, First: viewdata.FirstNone,
	}
}

// answerWidgets answers the next open of the widgets' collection with a complete snapshot of the widgets.
func answerWidgets(t *testing.T, provider *scriptedSourceProvider, ids ...string) scriptedSourceOpen {
	t.Helper()
	open := sourceNextOpen(t, provider)
	require.Nil(t, open.request.Point)
	sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: pointWidgetObservations(open.request.Target, "first", ids...)}})
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	return open
}

// followWidget follows the widget w1 for the caller of ctx: an interest that holds no view. answer plays the plugin while the follow waits for its baseline. It returns
// what the follow is told.
func followWidget(ctx context.Context, t *testing.T, ctrl *controller, target resourcev2.ReadTarget, answer func()) <-chan error {
	t.Helper()
	follow := viewdata.FollowRecord{Plugin: "p1", Route: target.Route, Reference: resourcev2.ResourceReference{Address: pointWidgetAddress(target, "w1")}}
	changes := make(chan error, 32)
	type followed struct {
		stop func()
		err  error
	}
	done := make(chan followed, 1)
	go func() {
		stop, err := (&readHost{c: ctrl}).FollowRecord(ctx, follow, func(err error) { changes <- err })
		done <- followed{stop: stop, err: err}
	}()
	answer()
	result := <-done
	require.NoError(t, result.err)
	t.Cleanup(result.stop)
	synctest.Wait()
	return changes
}

// followNotices takes everything a follow has been told so far.
func followNotices(changes <-chan error) []error {
	var all []error
	for {
		select {
		case err := <-changes:
			all = append(all, err)
		default:
			return all
		}
	}
}

// requireFollowRefused requires that the follow ended with the host's refusal, and was told nothing after it.
func requireFollowRefused(t *testing.T, changes <-chan error) {
	t.Helper()
	all := followNotices(changes)
	require.NotEmpty(t, all, "the follow is told that it ended")
	requireCode(t, "FORBIDDEN", all[len(all)-1])
}

func backoffElapses(open scriptedSourceOpen) {
	open.stream.Close()
	time.Sleep(sourceReopenBackoff[len(sourceReopenBackoff)-1])
	synctest.Wait()
}

// A collection session that lost its stream is opened again after a backoff only for readers that may still read it: a reader revoked while the session waits is
// retired, and the plugin is not asked again. The page has not listened to this view yet, so no delivery asks about its reader: the open itself must.
func TestACollectionSessionIsNotOpenedAgainForAReaderRevokedDuringItsBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, false)
		policy := withOwnerPolicy(ctrl)
		reader, ctx := windowScope(t, ctrl)
		opened := openAs(ctx, t, ctrl, widgetCollection(target.Target))
		open := answerWidgets(t, provider, "w1")
		synctest.Wait()

		open.stream.Close()
		synctest.Wait()
		policy.revoke(reader.Principal().Owner())
		time.Sleep(sourceReopenBackoff[len(sourceReopenBackoff)-1])
		synctest.Wait()
		noOpens(t, provider, "a reopen for a reader revoked during the backoff")
		require.Nil(t, viewOf(ctrl, opened.ViewID), "the revoked reader is retired")
	})
}

// A lingering session has no reader, so nobody can be asked whether it may be read: it is not opened again for nobody.
func TestALingeringCollectionSessionIsNotOpenedAgainForNobody(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, false)
		_, ctx := windowScope(t, ctrl)
		opened := openBinding(ctx, t, ctrl, widgetCollection(target.Target))
		open := answerWidgets(t, provider, "w1")
		synctest.Wait()
		require.NoError(t, ctrl.ViewArm().Close(ctx, opened.ViewID))
		synctest.Wait()

		backoffElapses(open)
		noOpens(t, provider, "a reconnect of a collection that nobody reads")
	})
}

// An agent's session runs as the call that opened it. When another call of the same agent joins it and the first call loses the collection, a reconnect is not made
// as the first call.
func TestAnAgentsCollectionSessionIsNotOpenedAgainAsACallThatLostTheCollection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, false)
		policy := withOwnerPolicy(ctrl)
		first, second := invocation.ForAgent("agent-session"), invocation.ForAgent("agent-session")
		for _, call := range []*invocation.Scope{first, second} {
			t.Cleanup(func() { ctrl.RetireSourceOwner(call.Principal().Owner()) })
		}
		openAs(first.Context(t.Context()), t, ctrl, widgetCollection(target.Target))
		open := answerWidgets(t, provider, "w1")
		openAs(second.Context(t.Context()), t, ctrl, widgetCollection(target.Target))
		synctest.Wait()
		noOpens(t, provider, "a second call of the agent joins the first one's session")

		policy.revoke(first.Principal().Owner())
		backoffElapses(open)
		noOpens(t, provider, "a reconnect as the call that lost the collection")
	})
}

// An interest that holds no view is asked again before the session is opened again for it, as a view is.
func TestAFollowOfACollectionIsNotOpenedAgainForAFollowerRevokedDuringItsBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, false)
		policy := withOwnerPolicy(ctrl)
		follower, ctx := windowScope(t, ctrl)
		var open scriptedSourceOpen
		changes := followWidget(ctx, t, ctrl, target.Target, func() { open = answerWidgets(t, provider, "w1") })

		open.stream.Close()
		synctest.Wait()
		followNotices(changes)
		policy.revoke(follower.Principal().Owner())
		time.Sleep(sourceReopenBackoff[len(sourceReopenBackoff)-1])
		synctest.Wait()
		noOpens(t, provider, "a reopen for a follower revoked during the backoff")
		requireFollowRefused(t, changes)
	})
}

// The session that another reader keeps open is opened again for it, and the follower that the host no longer admits is dropped with the host's refusal.
func TestAReopenedCollectionDropsTheViewlessInterestItNoLongerAdmits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, events, provider, target, _ := pointWidgetsCatalogFixture(t, false)
		policy := withOwnerPolicy(ctrl)
		viewer, follower := invocation.ForAgent("agent-session"), invocation.ForAgent("agent-session")
		for _, call := range []*invocation.Scope{viewer, follower} {
			t.Cleanup(func() { ctrl.RetireSourceOwner(call.Principal().Owner()) })
		}
		// A follow names no representation, so this view of the object names none either: the two read one session.
		binding := pointWidgetBinding(target.Target, "w1")
		binding.Representation = ""
		opened := openBinding(viewer.Context(t.Context()), t, ctrl, binding)
		open := answerWidgets(t, provider, "w1")
		synctest.Wait()
		changes := followWidget(follower.Context(t.Context()), t, ctrl, target.Target, func() {})
		noOpens(t, provider, "the follow joins the session of the view")

		open.stream.Close()
		synctest.Wait()
		followNotices(changes)
		policy.revoke(follower.Principal().Owner())
		time.Sleep(sourceReopenBackoff[len(sourceReopenBackoff)-1])
		synctest.Wait()

		answerWidgets(t, provider, "w1")
		synctest.Wait()
		require.Equal(t, viewdata.PhaseReady, lastState(t, events, opened).Phase, "the reader the host admits reads on")
		requireFollowRefused(t, changes)
		require.False(t, viewOf(ctrl, opened.ViewID).session.hasOwner(follower.Principal().Owner()), "the refused interest is dropped")
	})
}

// A follow holds no view and is read again at every change: it is asked again before each read, as a follow of a point read is.
func TestAFollowOfACollectionEndsWhenItsFollowerLosesTheCollection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, false)
		policy := withOwnerPolicy(ctrl)
		follower, ctx := windowScope(t, ctrl)
		var open scriptedSourceOpen
		changes := followWidget(ctx, t, ctrl, target.Target, func() { open = answerWidgets(t, provider, "w1") })
		followNotices(changes)

		policy.revoke(follower.Principal().Owner())
		upserted(open, pointWidgetObservations(open.request.Target, "second", "w1")[0])
		synctest.Wait()
		requireFollowRefused(t, changes)
	})
}

// A follow that the plugin refuses to watch ends with the plugin's terminal outcome, whether it sends the record first or not. It is never opened as a snapshot,
// which a page would read as ready: not by a refresh, not by a recovery of its binding, and not by a later reader.
func TestAPointFollowThatThePluginRefusesToWatchIsNeverReadAsASnapshot(t *testing.T) {
	for name, tc := range map[string]struct {
		code     string
		snapshot bool
		phase    viewdata.Phase
	}{
		"the record, then forbidden":   {code: "FORBIDDEN", snapshot: true, phase: viewdata.PhaseDenied},
		"forbidden":                    {code: "FORBIDDEN", phase: viewdata.PhaseDenied},
		"the record, then unsupported": {code: "UNSUPPORTED", snapshot: true, phase: viewdata.PhaseFailed},
		"unsupported":                  {code: "UNSUPPORTED", phase: viewdata.PhaseFailed},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, events, provider, target, _ := pointWidgetsCatalogFixture(t, true)
				_, ctx := windowScope(t, ctrl)
				refuse := func() scriptedSourceOpen {
					open := sourceNextOpen(t, provider)
					require.Equal(t, resourcev2.SourceModeSnapshotAndUpdates, open.request.Mode, "a follow is opened to follow")
					beginPoint(open)
					if tc.snapshot {
						sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: pointWidgetObservations(open.request.Target, "first", "w1")}})
						sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
					}
					sourceSend(open.stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: tc.code, Message: "watch refused"}})
					synctest.Wait()
					return open
				}
				ended := func(view viewdata.Opened, why string) {
					state := lastState(t, events, view)
					require.Equal(t, tc.phase, state.Phase, why)
					require.NotNil(t, state.Error, why)
				}

				opened := openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, "w1"))
				refuse()
				ended(opened, "the refused follow")
				time.Sleep(sourceReopenBackoff[len(sourceReopenBackoff)-1])
				synctest.Wait()
				noOpens(t, provider, "a refused follow is not opened again by the host")

				require.NoError(t, ctrl.ViewArm().Refresh(ctx, opened.ViewID))
				refuse()
				ended(opened, "a refresh of the refused follow")

				recoverRoute(ctrl)
				synctest.Wait()
				refuse()
				noOpens(t, provider, "after the recovery")

				require.NoError(t, ctrl.ViewArm().Close(ctx, opened.ViewID))
				later := openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, "w1"))
				refuse()
				ended(later, "a later reader")
			})
		})
	}
}
