package resource

import (
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// recordPolicy admits no read of the widgets' collection, and admits the one widget w1 to every principal it has not revoked.
type recordPolicy struct {
	mu      sync.Mutex
	revoked map[string]bool
}

func (p *recordPolicy) revoke(owner string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.revoked == nil {
		p.revoked = make(map[string]bool)
	}
	p.revoked[owner] = true
}

func (p *recordPolicy) authorize(principal invocation.Principal, operation string, at invocation.Target) error {
	p.mu.Lock()
	revoked := p.revoked[principal.Owner()]
	p.mu.Unlock()
	if revoked && at.ResourceType == pointWidgetType {
		return errReaderRefused
	}
	return onlyRecord(principal, operation, at)
}

func withRecordPolicy(ctrl *controller) *recordPolicy {
	policy := new(recordPolicy)
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(policy.authorize))
	return policy
}

// noOpens fails t if the plugin was asked to open a source. The caller has waited for the bubble to settle.
func noOpens(t *testing.T, provider *scriptedSourceProvider, why string) {
	t.Helper()
	select {
	case open := <-provider.opens:
		t.Fatalf("%s: the plugin was asked to open %v (point %v)", why, open.request.Target.Scope, open.request.Point)
	default:
	}
}

// lastState is the state of the binding as the last event that carries one tells it.
func lastState(t *testing.T, events *recordingEmitter, view viewdata.Opened) viewdata.DataState {
	t.Helper()
	emitted := events.EventsWithKey(view.ViewID)
	for i := len(emitted) - 1; i >= 0; i-- {
		if event := requireSourceViewEvent(t, emitted[i]); event.State != nil {
			return *event.State
		}
	}
	t.Fatal("the view told no state")
	return viewdata.DataState{}
}

// readPoint answers a point read of w1: the plugin confirms the point and sends the record.
func readPoint(t *testing.T, provider *scriptedSourceProvider) scriptedSourceOpen {
	t.Helper()
	open := sourceNextOpen(t, provider)
	require.NotNil(t, open.request.Point)
	beginPoint(open)
	sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: pointWidgetObservations(open.request.Target, "first", "w1")}})
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	return open
}

// An object that the host reads through its collection, because the type did not declare the dimension that selects its ID, is never listed again once the type
// declares it: the binding is bound again from the catalog it has now, and fails closed rather than read the collection, or the record, for readers admitted for the
// other.
func TestAnObjectReadThroughItsCollectionIsNotListedAgainOnceTheTypeSelectsItsID(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, events, provider, target, catalog := pointWidgetsCatalogFixture(t, false)
		_, ctx := windowScope(t, ctrl)
		opened := openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, "w1"))
		open := sourceNextOpen(t, provider)
		require.Nil(t, open.request.Point)
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: pointWidgetObservations(open.request.Target, "first", "w1", "w2")}})
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		require.Equal(t, viewdata.PhaseReady, lastState(t, events, opened).Phase)

		catalog.set(true)
		recoverRoute(ctrl)
		synctest.Wait()
		noOpens(t, provider, "a recovery of the binding under a catalog that selects the ID")
		require.Equal(t, viewdata.PhaseFailed, lastState(t, events, opened).Phase)
		require.Empty(t, viewRows(t, events, opened))

		_ = ctrl.ViewArm().Refresh(ctx, opened.ViewID)
		synctest.Wait()
		noOpens(t, provider, "a refresh of the failed binding")
	})
}

// guardedWidgetBinding is pointWidgetBinding that requires a point read of a type that is not sensitive.
func guardedWidgetBinding(target resourcev2.ReadTarget, id string) viewdata.ObjectBinding {
	binding := pointWidgetBinding(target, id)
	binding.Require = viewdata.RequirePointNotSensitive
	return binding
}

// A binding that requires a point read of a type that is not sensitive is refused by the host's own catalog, whatever the reader believes of it: the plugin is asked
// for neither the collection nor the record.
func TestAGuardedObjectBindingIsRefusedForATypeItDoesNotAllow(t *testing.T) {
	for name, is := range map[string]struct{ selects, sensitive bool }{
		"a type read through its collection": {selects: false, sensitive: false},
		"a sensitive type":                   {selects: true, sensitive: true},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, _, provider, target, catalog := pointWidgetsCatalogFixture(t, is.selects)
				if is.sensitive {
					catalog.setSensitive(true)
					catalog.observe(t, ctrl)
				}
				_, ctx := windowScope(t, ctrl)

				_, err := ctrl.ViewArm().Open(ctx, guardedWidgetBinding(target.Target, "w1"), viewdata.Reader{})
				var refused *resourcev2.ResourceOperationError
				require.ErrorAs(t, err, &refused)
				require.Equal(t, "UNSUPPORTED", refused.Code)
				synctest.Wait()
				noOpens(t, provider, "a refused binding")
			})
		})
	}
}

// A guarded session ends, for good, once its type is sensitive: at the commit that says so, and at the next open when a recovery is the first to read it. A
// binding that requires nothing reads the record as before.
func TestAGuardedObjectReadEndsWhenItsTypeBecomesSensitive(t *testing.T) {
	for name, learn := range map[string]func(*testing.T, *controller, *pointCatalog){
		"the host reads the revision": func(t *testing.T, ctrl *controller, catalog *pointCatalog) { catalog.observe(t, ctrl) },
		"a recovery opens it again":   func(_ *testing.T, ctrl *controller, _ *pointCatalog) { recoverRoute(ctrl) },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, events, provider, target, catalog := pointWidgetsCatalogFixture(t, true)
				_, ctx := windowScope(t, ctrl)
				opened := openBinding(ctx, t, ctrl, guardedWidgetBinding(target.Target, "w1"))
				open := readPoint(t, provider)
				synctest.Wait()
				require.Equal(t, viewdata.PhaseReady, lastState(t, events, opened).Phase)

				catalog.setSensitive(true)
				learn(t, ctrl, catalog)
				synctest.Wait()
				noOpens(t, provider, "the retirement")
				require.Equal(t, viewdata.PhaseFailed, lastState(t, events, opened).Phase)
				require.True(t, streamClosed(open))
				require.Empty(t, viewRows(t, events, opened))

				_ = ctrl.ViewArm().Refresh(ctx, opened.ViewID)
				synctest.Wait()
				noOpens(t, provider, "a refresh of the failed binding")

				plain := openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, "w1"))
				readPoint(t, provider)
				synctest.Wait()
				require.Equal(t, []string{"w1"}, viewRows(t, events, plain))
			})
		})
	}
}

// A revision of the catalog that changes how an object is read retires its session at once, whichever way it changes: the session's stream, its rows and its
// readers' state end, and no read of the collection or of the record follows, not even when the reader asks for one.
func TestARevisionThatChangesHowAnObjectIsReadRetiresItsSessionAtOnce(t *testing.T) {
	for name, declared := range map[string]bool{"the type stops selecting the ID": true, "the type starts selecting the ID": false} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, events, provider, target, catalog := pointWidgetsCatalogFixture(t, declared)
				_, ctx := windowScope(t, ctrl)
				opened := openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, "w1"))
				open := sourceNextOpen(t, provider)
				require.Equal(t, declared, open.request.Point != nil)
				if declared {
					beginPoint(open)
				}
				sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: pointWidgetObservations(open.request.Target, "first", "w1")}})
				sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
				synctest.Wait()
				require.Equal(t, viewdata.PhaseReady, lastState(t, events, opened).Phase)

				catalog.declare(t, ctrl, !declared)
				synctest.Wait()
				state := lastState(t, events, opened)
				require.Equal(t, viewdata.PhaseFailed, state.Phase, "the binding fails as soon as the host reads the revision")
				require.NotNil(t, state.Error)
				require.Equal(t, scopeCodeResetRequired, state.Error.Code)
				require.True(t, streamClosed(open), "and its stream is closed")
				require.Empty(t, viewRows(t, events, opened), "and the record it held is gone")
				noOpens(t, provider, "the retirement")

				_ = ctrl.ViewArm().Refresh(ctx, opened.ViewID)
				synctest.Wait()
				noOpens(t, provider, "a refresh of the retired binding")
				require.Equal(t, viewdata.PhaseFailed, lastState(t, events, opened).Phase)
			})
		})
	}
}

// A point read that lost its stream is opened again after a backoff only for readers that may still read its record: a reader revoked while the session waits is
// retired, and the plugin is not asked again.
func TestAPointReadIsNotOpenedAgainForAReaderRevokedDuringItsBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, events, provider, target, _ := pointWidgetsCatalogFixture(t, true)
		policy := withRecordPolicy(ctrl)
		reader, ctx := windowScope(t, ctrl)
		opened := openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, "w1"))
		open := readPoint(t, provider)
		synctest.Wait()
		require.Equal(t, viewdata.PhaseReady, lastState(t, events, opened).Phase)

		open.stream.Close()
		synctest.Wait()
		policy.revoke(reader.Principal().Owner())
		time.Sleep(sourceReopenBackoff[len(sourceReopenBackoff)-1])
		synctest.Wait()
		noOpens(t, provider, "a reopen for a reader revoked during the backoff")
		require.Empty(t, ctrl.sources.viewsOf(reader.Principal().Owner()), "the revoked reader is retired")
	})
}

// A follow of a record (a read action's) holds no view, and is asked about as a view is: a follow whose principal loses the record ends before it is told a change,
// and the session is not opened again for it.
func TestAFollowOfARecordEndsWhenItsReaderLosesTheRecord(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, true)
		policy := withRecordPolicy(ctrl)
		reader, ctx := windowScope(t, ctrl)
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
		open := readPoint(t, provider)
		result := <-done
		require.NoError(t, result.err)
		defer result.stop()
		synctest.Wait()

		policy.revoke(reader.Principal().Owner())
		upserted(open, pointWidgetObservations(open.request.Target, "second", "w1")[0])
		synctest.Wait()
		select {
		case err := <-changes:
			require.Error(t, err, "the follow ends, and is told no change of a record it may no longer read")
		default:
			t.Fatal("the follow of a revoked reader went on")
		}

		open.stream.Close()
		time.Sleep(sourceReopenBackoff[len(sourceReopenBackoff)-1])
		synctest.Wait()
		noOpens(t, provider, "a reopen for a follow whose reader was revoked")
	})
}

// A point read keeps no word of the plugin's about what it did not read: the limitations of its snapshot and of its changes, which an older or scripted plugin could
// write about another record, reach the page as the host's own fixed sentence.
func TestAPointReadTellsItsLimitationsInTheHostsWords(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, events, provider, target, _ := pointWidgetsCatalogFixture(t, true)
		_, ctx := windowScope(t, ctrl)
		opened := openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, "w1"))
		open := sourceNextOpen(t, provider)
		beginPoint(open)
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: pointWidgetObservations(open.request.Target, "first", "w1")}})
		end := sourceBoundary(resourcev2.EnumerationExhausted)
		end.SnapshotEnd.Coverage.Limitations = []string{"widget w2 of team blue was skipped"}
		sourceSend(open.stream, end)
		synctest.Wait()
		changed := pointWidgetObservations(open.request.Target, "second", "w1")[0]
		sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{
			Changes:  []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeUpsert, Observation: &changed}},
			Coverage: &resourcev2.SourceCoverage{Enumeration: resourcev2.EnumerationPartial, Consistency: resourcev2.ConsistencyBestEffort, Limitations: []string{"widget w3 is private"}},
		}})
		synctest.Wait()

		var told []string
		for _, emitted := range events.EventsWithKey(opened.ViewID) {
			if event := requireSourceViewEvent(t, emitted); event.Status != nil && event.Status.Coverage != nil {
				told = append(told, event.Status.Coverage.Limitations...)
			}
		}
		require.NotEmpty(t, told)
		for _, limitation := range told {
			require.Equal(t, pointReadLimitation, limitation)
		}
		session := viewOf(ctrl, opened.ViewID).session
		session.mu.Lock()
		held := slices.Clone(session.provenance.coverage.Limitations)
		session.mu.Unlock()
		require.Equal(t, []string{pointReadLimitation}, held, "the session keeps none of the plugin's words")
	})
}

// A point session is bound again in a recovery as a point read, for the record alone: a reader that may read only the record keeps reading it, and a reader revoked
// during the recovery is retired.
func TestAPointReadIsBoundAgainForItsRecordAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, events, provider, target, _ := pointWidgetsCatalogFixture(t, true)
		policy := withRecordPolicy(ctrl)
		_, actx := windowScope(t, ctrl)
		b, bctx := windowScope(t, ctrl)
		first := openBinding(actx, t, ctrl, pointWidgetBinding(target.Target, "w1"))
		readPoint(t, provider)
		second := openBinding(bctx, t, ctrl, pointWidgetBinding(target.Target, "w1"))
		noOpens(t, provider, "the second reader of the record")
		synctest.Wait()

		policy.revoke(b.Principal().Owner())
		recoverRoute(ctrl)
		synctest.Wait()
		open := sourceNextOpen(t, provider)
		want := pointWidgetAddress(open.request.Target, "w1")
		require.Equal(t, &want, open.request.Point, "the recovered session opens the record, named")
		require.ElementsMatch(t, pointWidgetScope("w1"), open.request.Target.Scope)
		noOpens(t, provider, "the revoked reader")
		beginPoint(open)
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: pointWidgetObservations(open.request.Target, "again", "w1")}})
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		require.Equal(t, viewdata.PhaseReady, lastState(t, events, first).Phase, "the reader of the record alone reads it again")
		require.Equal(t, []string{"w1"}, viewRows(t, events, first))
		require.Nil(t, viewOf(ctrl, second.ViewID), "the revoked reader is retired")
	})
}
