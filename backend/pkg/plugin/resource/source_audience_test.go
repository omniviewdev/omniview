package resource

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata/viewdatatest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// audienceRig is a host with one plugin whose source provider remembers who each upstream ran as, and the list of one connection that windows read.
type audienceRig struct {
	ctrl     *controller
	events   *recordingEmitter
	provider *requesterSourceProvider
	target   ResolvedTarget
	request  HostSourceViewRequest
}

func newAudienceRig(t *testing.T, catalog func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error)) *audienceRig {
	t.Helper()
	ctrl, events := newTestControllerWithEmitter(t)
	provider := newRequesterProvider("p1")
	if catalog != nil {
		provider.setCatalog(catalog)
	}
	registerMockPlugin(ctrl, "p1", provider)
	target := admittedReadTarget(t, ctrl, "p1", "conn-1", "native::Pod")
	return &audienceRig{ctrl: ctrl, events: events, provider: provider, target: target,
		request: HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"}}
}

// window issues the principal of a window, and the context of its calls. The window is retired when the test ends, as the realm retires a window that closes.
func (r *audienceRig) window(t *testing.T) (*invocation.Scope, context.Context) {
	t.Helper()
	scope := invocation.NewScope(invocation.KindWindow)
	t.Cleanup(func() { r.ctrl.RetireSourceOwner(scope.Principal().Owner()) })
	return scope, scope.Context(t.Context())
}

// open opens the view of the list for a window and syncs it, as a page does.
func (r *audienceRig) open(ctx context.Context, t *testing.T) viewdata.Opened {
	t.Helper()
	view, err := r.ctrl.openView(ctx, "p1", r.request)
	require.NoError(t, err)
	require.NoError(t, r.ctrl.syncView(ctx, "p1", view.ViewID))
	return view
}

// sessionOf is the session that a view reads.
func (r *audienceRig) sessionOf(view viewdata.Opened) *sourceSession {
	r.ctrl.sources.mu.Lock()
	defer r.ctrl.sources.mu.Unlock()
	return r.ctrl.sources.views[view.ViewID].session
}

func (r *audienceRig) sessions() int {
	r.ctrl.sources.mu.Lock()
	defer r.ctrl.sources.mu.Unlock()
	return len(r.ctrl.sources.sessions)
}

func observationsOf(target resourcev2.ReadTarget, ids ...string) []resourcev2.SourceObservation {
	observations := make([]resourcev2.SourceObservation, len(ids))
	for i, id := range ids {
		observations[i] = resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(sourceTestRecord(target, id, ""))}
	}
	return observations
}

// snapshot answers an upstream with a complete snapshot of the rows.
func snapshot(open scriptedSourceOpen, ids ...string) {
	sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: observationsOf(open.request.Target, ids...)}})
	boundary := sourceBoundary(resourcev2.EnumerationExhausted)
	if open.request.Mode == resourcev2.SourceModeSnapshot {
		boundary.SnapshotEnd.Continuity = resourcev2.ContinuityNotApplicable
	}
	sourceSend(open.stream, boundary)
}

// upserted tells a following upstream's rows that a row changed.
func upserted(open scriptedSourceOpen, observation resourcev2.SourceObservation) {
	sourceSend(open.stream, upsert(observation))
}

// rows are the rows that a view holds: what its events say, applied in order.
func (r *audienceRig) rows(t *testing.T, view viewdata.Opened) []string {
	t.Helper()
	held, byAddress := map[string]bool{}, map[string]string{}
	for _, emitted := range r.events.EventsWithKey(view.ViewID) {
		event := requireSourceViewEvent(t, emitted)
		switch event.Kind {
		case "reset":
			clear(held)
		case "snapshot":
			for _, record := range event.Records {
				held[record.Record.Reference.Address.ID], byAddress[record.AddressKey] = true, record.Record.Reference.Address.ID
			}
		case "changes":
			for _, removed := range event.Removes {
				delete(held, byAddress[removed.AddressKey])
			}
			for _, record := range event.Upserts {
				held[record.Record.Reference.Address.ID], byAddress[record.AddressKey] = true, record.Record.Reference.Address.ID
			}
		}
	}
	return slices.Sorted(maps.Keys(held))
}

// searched are the names that the search of a window finds for a query among the rows it has observed.
func searched(t *testing.T, service *ObservedResourceSearch, query string) []string {
	t.Helper()
	out, err := service.SearchObservedResources(t.Context(), query, 16, ObservedResourceScope{})
	require.NoError(t, err)
	names := make([]string, len(out.Hits))
	for i, hit := range out.Hits {
		names[i] = hit.Name
	}
	slices.Sort(names)
	return names
}

func requireCode(t *testing.T, code string, err error) {
	t.Helper()
	require.Error(t, err)
	require.Equal(t, code, apperror.ForResource(err, "").Code)
}

// The sharing counts: one list in two windows is one plugin watch, and twenty panels on eight distinct bindings are eight.
func TestWindowsOfOneAudienceShareOneUpstreamAndKeepTheirViewsApart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		a, actx := rig.window(t)
		b, bctx := rig.window(t)
		viewA, viewB := rig.open(actx, t), rig.open(bctx, t)
		synctest.Wait()
		opens, requesters := rig.provider.drain()
		require.Len(t, opens, 1, "one list in two windows is one plugin watch")
		require.Equal(t, []string{"window"}, requesters)
		snapshot(opens[0], "r1", "r2")
		synctest.Wait()
		require.Equal(t, []string{"r1", "r2"}, rig.rows(t, viewA))
		require.Equal(t, []string{"r1", "r2"}, rig.rows(t, viewB))

		session := rig.sessionOf(viewA)
		require.Same(t, session, rig.sessionOf(viewB))
		owners := session.ownerSet()
		require.Len(t, owners, 2)
		for _, window := range []*invocation.Scope{a, b} {
			held := owners[window.Principal().Owner()]
			require.Equal(t, 1, held.interests, "a window holds one interest in the session")
			require.Equal(t, 1, held.views, "and it is a view")
			require.True(t, held.window)
		}
		require.Equal(t, access.AudienceOf(a.Principal()), session.audience)
		require.NotEqual(t, a.Principal(), session.principal)
		require.NotEqual(t, b.Principal(), session.principal)
		opener, _ := invocation.FromContext(session.ctx)
		require.Equal(t, session.principal, opener.Principal(), "every call of the session carries the session's principal")
		require.True(t, opener.OwnedBy(session.ctx))
		require.Nil(t, session.principal.WindowLifetime().Done(), "the session's principal has no window to end with")

		keyOf := func(view viewdata.Opened) string {
			for _, emitted := range rig.events.EventsWithKey(view.ViewID) {
				if event := requireSourceViewEvent(t, emitted); event.Kind == "snapshot" {
					return event.Records[0].Key
				}
			}
			return ""
		}
		require.NotEmpty(t, keyOf(viewA))
		require.NotEqual(t, keyOf(viewA), keyOf(viewB), "a row of one window is not the row of another: each window keys the rows it reads")
		requireCode(t, "NOT_FOUND", rig.ctrl.syncView(actx, "p1", viewB.ViewID))
		requireCode(t, "NOT_FOUND", rig.ctrl.refreshView(actx, "p1", viewB.ViewID))
		require.NoError(t, rig.ctrl.closeView(actx, "p1", viewB.ViewID))
		require.Equal(t, []string{"r1", "r2"}, rig.rows(t, viewB), "a window cannot close the view of another")
	})
}

func TestTwentyPanelsOnEightBindingsOpenEightUpstreams(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		var windows []context.Context
		for range 4 {
			_, ctx := rig.window(t)
			windows = append(windows, ctx)
		}
		var targets []ResolvedTarget
		for i := range 8 {
			targets = append(targets, admittedReadTarget(t, rig.ctrl, "p1", fmt.Sprintf("conn-%d", i+1), "native::Pod"))
		}
		var views []viewdata.Opened
		for panel := range 20 {
			target := targets[panel%8]
			view, err := rig.ctrl.openView(windows[panel%4], "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
			require.NoError(t, err)
			views = append(views, view)
		}
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 8, "twenty panels on eight distinct bindings are eight plugin watches")
		require.Equal(t, 8, rig.sessions())
		for panel, view := range views {
			require.NoError(t, rig.ctrl.closeView(windows[panel%4], "p1", view.ViewID))
		}
		synctest.Wait()
		require.Zero(t, rig.sessions(), "the last reader of each binding closes it")
		for _, open := range opens {
			require.True(t, streamClosed(open))
		}
	})
}

// The first test after the key flip. The window that opened a session closes first, and the window that joined keeps what it had: its rows, the visuals of them,
// its search, a refresh of the list and the reopening of the session after a lost stream, which the plugin sees as calls of the session and never of a window.
func TestTheWindowThatOpenedASessionClosesFirstAndTheOtherKeepsRowsVisualsSearchAndRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, audienceVisualCatalog)
		engine := derived.NewEngine(derived.Options{})
		routes := &visualRoutes{owners: map[string][]string{}}
		engine.SetSink(routes)
		engine.Start()
		rig.ctrl.SetDerived(engine)
		t.Cleanup(func() {
			rig.ctrl.visualDemand.stop()
			engine.Stop()
		})
		rule := `{"id":"user/gold","target":{"provider":%q,"type":%q},"when":[{"field":"tier","op":"eq","value":"gold"}],"style":{"tone":"red","identity":"gold"}}`
		engine.ApplySettings(`{"version":2,"revision":1,"rules":[`+fmt.Sprintf(rule, rig.target.Target.Provider, "native::Pod")+`]}`, "", false)

		a, actx := rig.window(t)
		b, bctx := rig.window(t)
		searchB := NewObservedResourceSearch(rig.ctrl, b)
		viewA, viewB := rig.open(actx, t), rig.open(bctx, t)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1)
		first := opens[0]
		sourceSend(first.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{tiered(first.request.Target, "web-1", "gold", nil)}}})
		sourceSend(first.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		require.Equal(t, []string{"web-1"}, rig.rows(t, viewA))
		require.Equal(t, []string{"web-1"}, rig.rows(t, viewB))
		require.Equal(t, []string{"web-1"}, searched(t, searchB, "web"))
		key, err := resourcev2.AddressKey(sourceTestRecord(first.request.Target, "web-1", "").Reference.Address)
		require.NoError(t, err)
		require.ElementsMatch(t, []string{a.Principal().Owner(), b.Principal().Owner()}, routes.ownersOf(derived.ResourceKeyPrefix+key), "the visuals of a row reach every window that reads it")

		// The window that opened the session closes.
		rig.ctrl.RetireSourceOwner(a.Principal().Owner())
		synctest.Wait()
		require.False(t, streamClosed(first), "the other window reads the upstream on")
		require.Equal(t, 1, rig.sessions())
		upserted(first, tiered(first.request.Target, "web-2", "gold", nil))
		synctest.Wait()
		require.Equal(t, []string{"web-1", "web-2"}, rig.rows(t, viewB), "the rows of the window that stays follow the upstream")
		key2, err := resourcev2.AddressKey(sourceTestRecord(first.request.Target, "web-2", "").Reference.Address)
		require.NoError(t, err)
		require.Equal(t, []string{b.Principal().Owner()}, routes.ownersOf(derived.ResourceKeyPrefix+key2), "the visuals reach the window that stays and not the one that left")
		require.Equal(t, []string{"web-1", "web-2"}, searched(t, searchB, "web"), "its search follows the upstream")

		// A refresh by the window that stays reopens the upstream, as the session and not as the window that left.
		require.NoError(t, rig.ctrl.refreshView(bctx, "p1", viewB.ViewID))
		synctest.Wait()
		opens, requesters := rig.provider.drain()
		require.Len(t, opens, 1)
		require.Equal(t, []string{"window"}, requesters)
		require.True(t, streamClosed(first))
		second := opens[0]
		sourceSend(second.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{tiered(second.request.Target, "web-3", "gold", nil)}}})
		sourceSend(second.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		require.Equal(t, []string{"web-3"}, rig.rows(t, viewB))

		// A lost stream reopens after its backoff, again as the session.
		sourceSend(second.stream, resourcev2.SourceFrame{Reset: &resourcev2.SourceReset{Reason: resourcev2.SourceResetContinuityLost}})
		synctest.Wait()
		time.Sleep(sourceReopenBackoff[0] + time.Millisecond)
		synctest.Wait()
		opens, requesters = rig.provider.drain()
		require.Len(t, opens, 1)
		require.Equal(t, []string{"window"}, requesters)
		third := opens[0]
		sourceSend(third.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{tiered(third.request.Target, "web-4", "gold", nil)}}})
		sourceSend(third.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		require.Equal(t, []string{"web-4"}, rig.rows(t, viewB))
		require.Equal(t, []string{"web-4"}, searched(t, searchB, "web"))

		require.NoError(t, rig.ctrl.closeView(bctx, "p1", viewB.ViewID))
		synctest.Wait()
		require.False(t, streamClosed(third), "the session stays for a reader that returns")
		keepNoneIdle(rig.ctrl)
		synctest.Wait()
		require.True(t, streamClosed(third), "and goes when the host needs the memory")
		require.Zero(t, rig.sessions())
	})
}

// audienceVisualCatalog is the catalog of one type of pods with a "tier" fact, readable as a source.
func audienceVisualCatalog(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	catalog := canonicalTestCatalog("p1", "native::Pod")
	pod := &catalog.Types[0]
	pod.Capabilities = append(pod.Capabilities, resourcev2.Capability{Operation: resourcev2.OperationSourceUpdates, Scope: resourcev2.QueryScope{}, Guarantee: resourcev2.ContinuityBestEffort})
	pod.Facts = []resourcev2.FactField{{Name: "tier", Kind: resourcev2.FactKindString}}
	return catalog, nil
}

// visualRoutes records the owners that the derived store sends each binding change to, at the moment it sends it.
type visualRoutes struct {
	mu     sync.Mutex
	owners map[string][]string
}

func (v *visualRoutes) Changed(change derived.Change) {
	var owners []string
	change.Owners(func(owner string) { owners = append(owners, owner) })
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(owners) != 0 {
		v.owners[change.Key] = owners
	}
}

func (v *visualRoutes) ownersOf(key string) []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return slices.Clone(v.owners[key])
}

func permutations(items []string) [][]string {
	if len(items) <= 1 {
		return [][]string{slices.Clone(items)}
	}
	var out [][]string
	for i := range items {
		rest := slices.Concat(items[:i], items[i+1:])
		for _, tail := range permutations(rest) {
			out = append(out, append([]string{items[i]}, tail...))
		}
	}
	return out
}

// ingest acquires the list as graph ingest does: as the host, for the target alone, with no binding and no view.
func (r *audienceRig) ingest(t *testing.T) *sourceInterest {
	t.Helper()
	ctx, err := r.ctrl.admit(invocation.HostContext(t.Context()), viewdata.OperationOpen, readTarget("p1", r.target.Target))
	require.NoError(t, err)
	ingest, err := r.ctrl.sources.acquire(ctx, "p1", r.target.Target, "required")
	require.NoError(t, err)
	t.Cleanup(func() { r.ctrl.sources.releaseInterest(ingest) })
	return ingest
}

// Graph ingest reads a session as the host, and the person's pages read it as windows, each through a binding of its own and with the fields it names: they are one audience and
// one upstream, whichever opens it. Whichever of the three goes first, the session stays for the others, still follows the upstream for them, and closes with the last.
func TestGraphIngestAndTwoWindowListsShareOneSessionWhateverLeavesFirst(t *testing.T) {
	for _, opener := range []string{"ingest", "window"} {
		for _, order := range permutations([]string{"first window", "second window", "ingest"}) {
			t.Run(opener+" opens; "+strings.Join(order, ", ")+" leave", func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					rig := newAudienceRig(t, nil)
					a, actx := rig.window(t)
					b, bctx := rig.window(t)
					binding := resourcesBindingOf(rig.target)
					var ingest *sourceInterest
					if opener == "ingest" {
						ingest = rig.ingest(t)
						synctest.Wait()
					}
					views := map[string]viewdata.Opened{"first window": openReader(actx, t, rig, binding, viewdata.Reader{})}
					synctest.Wait()
					opens, _ := rig.provider.drain()
					require.Len(t, opens, 1, "the reader that opens the session reads the upstream")
					upstream := opens[0]
					snapshot(upstream, "r0")
					synctest.Wait()
					if ingest == nil {
						ingest = rig.ingest(t)
					}
					views["second window"] = openReader(bctx, t, rig, binding, viewdata.Reader{Projection: viewdata.Projection{Fields: []string{"/name"}}})
					synctest.Wait()
					opens, _ = rig.provider.drain()
					require.Empty(t, opens, "the readers after it join the session, and ask the plugin and its cluster nothing")
					require.Equal(t, 1, rig.sessions())

					leave := map[string]func(){
						"first window":  func() { rig.ctrl.RetireSourceOwner(a.Principal().Owner()) },
						"second window": func() { rig.ctrl.RetireSourceOwner(b.Principal().Owner()) },
						"ingest":        func() { rig.ctrl.sources.releaseInterest(ingest) },
					}
					reading := map[string]bool{"first window": true, "second window": true, "ingest": true}
					for step, who := range order {
						leave[who]()
						synctest.Wait()
						delete(reading, who)
						rig.requireStillRead(t, upstream, views, reading, who, step)
					}
				})
			})
		}
	}
}

// A page that joins the session graph ingest opened is told what its own binding and its own fields say, and nothing of either is the session's.
func TestAPageOnTheSessionOfGraphIngestIsToldItsOwnStateAndFields(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		rig.ingest(t)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1)
		scope, ctx := rig.window(t)
		binding := resourcesBindingOf(rig.target)
		key, err := viewdata.KeyOf(access.AudienceOf(scope.Principal()), binding, graphquery.DetailTrimmed)
		require.NoError(t, err)

		// The session has begun to read its snapshot: the page is told the rows it holds, as it is told those of a session it opened.
		stageRows(opens[0], "r1")
		whole := openReader(ctx, t, rig, binding, viewdata.Reader{})
		named := openReader(ctx, t, rig, binding, viewdata.Reader{Projection: viewdata.Projection{Fields: []string{"/absent"}}})
		synctest.Wait()
		sourceSend(opens[0].stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		for _, view := range []viewdata.Opened{whole, named} {
			var kinds []string
			for _, emitted := range rig.events.EventsWithKey(view.ViewID) {
				event := requireSourceViewEvent(t, emitted)
				kinds = append(kinds, event.Kind)
				if event.Status != nil {
					require.NotNil(t, event.State, event.Kind)
					require.Equal(t, key.String(), event.State.Source.Key, event.Kind)
				}
				for _, record := range event.Records {
					require.Equal(t, view.ViewID == whole.ViewID, len(viewdatatest.Exact(record.Record).Map) != 0, "%s: a page takes the fields it named", event.Kind)
				}
			}
			require.Equal(t, []string{"snapshot", "snapshotEnd"}, kinds)
		}
	})
}

// A page and graph ingest that read one session bind again together, once, when the connection's binding changes, and a page the host refuses joins neither.
func TestAPageAndGraphIngestBindAgainOnceAndARefusedPageJoinsNeither(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, err := audienceVisualCatalog(t.Context(), resourcev2.CatalogRequest{})
		require.NoError(t, err)
		catalog.Revision, err = resourcev2.BindCatalogRevision(bindingTestEpoch(t), "audience")
		require.NoError(t, err)
		rig := newAudienceRig(t, func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil })
		refused, rctx := rig.window(t)
		rig.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(p invocation.Principal, _ string, _ invocation.Target) error {
			if p == refused.Principal() {
				return errDeliveryHidden
			}
			return nil
		}))
		ingest := rig.ingest(t)
		_, ctx := rig.window(t)
		view := openReader(ctx, t, rig, resourcesBindingOf(rig.target), viewdata.Reader{})
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1)
		snapshot(opens[0], "r1")
		synctest.Wait()
		_, err = rig.ctrl.ViewArm().Open(rctx, resourcesBindingOf(rig.target), viewdata.Reader{})
		require.Error(t, err, "graph ingest reads the list, and the window that the host refuses is told nothing of it")
		require.Empty(t, rig.ctrl.sources.viewsOf(refused.Principal().Owner()))

		catalog.Revision, err = resourcev2.BindCatalogRevision(bindingTestEpoch(t), "audience")
		require.NoError(t, err)
		_, _, err = rig.ctrl.ObserveCatalog(ctx, "p1", rig.target.Target.Route)
		require.Equal(t, scopeCodeResetRequired, resourcev2.ErrorCode(err))
		synctest.Wait()
		opens, _ = rig.provider.drain()
		require.Len(t, opens, 1, "one session binds again, for both")
		require.Same(t, ingest.session, rig.sessionOf(view))
		snapshot(opens[0], "r2")
		synctest.Wait()
		require.Equal(t, []string{"r2"}, rig.rows(t, view))
	})
}

// requireStillRead holds that the session is open while any reader is left: it follows the upstream for each of them, and closes with the last.
func (r *audienceRig) requireStillRead(t *testing.T, upstream scriptedSourceOpen, views map[string]viewdata.Opened, reading map[string]bool, left string, step int) {
	t.Helper()
	if len(reading) == 0 {
		keepNoneIdle(r.ctrl)
		synctest.Wait()
		require.True(t, streamClosed(upstream), "the last reader to leave leaves nothing to keep the session for but the memory it takes")
		require.Zero(t, r.sessions())
		return
	}
	require.False(t, streamClosed(upstream), "%s left and the session closed for the others", left)
	require.Equal(t, 1, r.sessions())
	id := fmt.Sprintf("after-%d", step)
	upserted(upstream, resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(sourceTestRecord(upstream.request.Target, id, ""))})
	synctest.Wait()
	for name, view := range views {
		if reading[name] {
			require.Contains(t, r.rows(t, view), id, "%s still reads the session after %s left", name, left)
		}
	}
}

// A reader that its own principal no longer admits leaves a session that the others of its audience read on: its interest is retired, with the view it held, and
// the session is not closed for the rest. It is checked where a reader is checked: when it refreshes, and when the session binds again.
func TestAReaderThatLosesItsAccessLeavesTheSessionTheOthersKeepReading(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, err := audienceVisualCatalog(t.Context(), resourcev2.CatalogRequest{})
		require.NoError(t, err)
		catalog.Revision, err = resourcev2.BindCatalogRevision(bindingTestEpoch(t), "audience")
		require.NoError(t, err)
		rig := newAudienceRig(t, func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil })
		a, actx := rig.window(t)
		b, bctx := rig.window(t)
		var revoked atomic.Bool
		rig.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(p invocation.Principal, _ string, _ invocation.Target) error {
			if revoked.Load() && p == b.Principal() {
				return errDeliveryHidden
			}
			return nil
		}))
		viewA, viewB := rig.open(actx, t), rig.open(bctx, t)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1)
		first := opens[0]
		snapshot(first, "r1")
		synctest.Wait()

		revoked.Store(true)
		requireCode(t, "FORBIDDEN", rig.ctrl.refreshView(bctx, "p1", viewB.ViewID))
		synctest.Wait()
		opens, _ = rig.provider.drain()
		require.Empty(t, opens, "a reader that is refused does not refresh the session")
		require.False(t, streamClosed(first), "and does not close it")

		// The session binds again, and each reader is asked again, by its own principal.
		catalog.Revision, err = resourcev2.BindCatalogRevision(bindingTestEpoch(t), "audience")
		require.NoError(t, err)
		_, _, err = rig.ctrl.ObserveCatalog(actx, "p1", rig.target.Target.Route)
		require.Equal(t, scopeCodeResetRequired, resourcev2.ErrorCode(err))
		synctest.Wait()
		opens, _ = rig.provider.drain()
		require.Len(t, opens, 1, "the session binds again for the reader that is still admitted")
		session := rig.sessionOf(viewA)
		require.False(t, session.hasOwner(b.Principal().Owner()), "the refused reader left the session")
		require.True(t, session.hasOwner(a.Principal().Owner()))
		rig.ctrl.sources.mu.Lock()
		require.NotContains(t, rig.ctrl.sources.views, viewB.ViewID, "with the view it held")
		require.Contains(t, rig.ctrl.sources.views, viewA.ViewID)
		rig.ctrl.sources.mu.Unlock()
		snapshot(opens[0], "r2")
		synctest.Wait()
		require.Equal(t, []string{"r2"}, rig.rows(t, viewA))
		requireCode(t, "NOT_FOUND", rig.ctrl.syncView(bctx, "p1", viewB.ViewID))
	})
}

// A window that joins a session while its snapshot is staged, after it committed and while it is being read again ends with the rows the session has now, as a second
// view of one window does.
func TestAWindowThatJoinsASessionMidSnapshotOrMidRefreshEndsWithTheCurrentRows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, actx := rig.window(t)
		viewA := rig.open(actx, t)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1)
		first := opens[0]

		// Mid-snapshot: the rows are staged, and the boundary has not come.
		sourceSend(first.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: observationsOf(first.request.Target, "r1", "r2")}})
		synctest.Wait()
		_, bctx := rig.window(t)
		viewB := rig.open(bctx, t)
		synctest.Wait()
		// The window is told the rows as a list that is still read (loadingRows): with no count and no end of the snapshot.
		require.Equal(t, []string{"r1", "r2"}, rig.rows(t, viewB))
		joined := rig.events.EventsWithKey(viewB.ViewID)
		require.Len(t, joined, 1)
		loading := requireSourceViewEvent(t, joined[0])
		require.Equal(t, sourceEventSnapshot, loading.Kind)
		require.Equal(t, "snapshotting", loading.Status.State)
		require.Equal(t, resourcev2.Count{Kind: sourceCountUnknown, Value: nil}, loading.Status.Count)
		sourceSend(first.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		require.Equal(t, []string{"r1", "r2"}, rig.rows(t, viewA))
		require.Equal(t, []string{"r1", "r2"}, rig.rows(t, viewB))

		// Warm: the session committed before the window came.
		_, cctx := rig.window(t)
		viewC := rig.open(cctx, t)
		synctest.Wait()
		require.Equal(t, []string{"r1", "r2"}, rig.rows(t, viewC))

		// Mid-refresh: the session reads the upstream again, and has been told nothing yet.
		require.NoError(t, rig.ctrl.refreshView(actx, "p1", viewA.ViewID))
		synctest.Wait()
		opens, _ = rig.provider.drain()
		require.Len(t, opens, 1)
		_, dctx := rig.window(t)
		viewD := rig.open(dctx, t)
		synctest.Wait()
		snapshot(opens[0], "r3")
		synctest.Wait()
		for name, view := range map[string]viewdata.Opened{"a": viewA, "b": viewB, "c": viewC, "d": viewD} {
			require.Equal(t, []string{"r3"}, rig.rows(t, view), "window %s ends with the rows of the new snapshot and none of the old", name)
		}
	})
}

// What an owner holds of a session besides its views goes with the owner, and the session stays for the others: a read of the session that it held (a graph
// observation, a query) is ended, and its read route and its accounting are released, as when the session closes.
func TestRetiringAnOwnerEndsTheReadsItHeldOnASessionTheOthersKeepReading(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		a, actx := rig.window(t)
		b, bctx := rig.window(t)
		viewB := rig.open(bctx, t)
		admitted, err := rig.ctrl.admit(actx, "resource.GetRelated", readTarget("p1", rig.target.Target))
		require.NoError(t, err)
		reader, err := rig.ctrl.sources.acquire(admitted, "p1", rig.target.Target, "ifSupported")
		require.NoError(t, err)
		require.NoError(t, rig.ctrl.sources.attachReadInterest(reader))
		synctest.Wait()
		session := rig.sessionOf(viewB)
		require.Same(t, session, reader.session)
		session.mu.Lock()
		require.Contains(t, session.readers, reader)
		session.mu.Unlock()

		rig.ctrl.RetireSourceOwner(a.Principal().Owner())
		session.mu.Lock()
		defer session.mu.Unlock()
		require.False(t, session.closed, "the other window reads the session on")
		require.Error(t, reader.read.end, "the read of the owner that left is ended")
		require.NotContains(t, session.readers, reader)
		require.True(t, session.hasOwner(b.Principal().Owner()))
		require.False(t, session.hasOwner(a.Principal().Owner()))
	})
}

// A demand is held for the audience of the session that names it, and goes with the last session that names it: a window that leaves a session another window reads
// takes none of the demands of it, and the last window to leave takes them all.
func TestAWindowThatLeavesASessionTakesNoneOfTheDemandsOfItsOtherReaders(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _, _ := visualFixture(t)
		a, b := invocation.NewScope(invocation.KindWindow), invocation.NewScope(invocation.KindWindow)
		t.Cleanup(func() {
			ctrl.RetireSourceOwner(a.Principal().Owner())
			ctrl.RetireSourceOwner(b.Principal().Owner())
		})
		request := HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"}
		for _, scope := range []*invocation.Scope{a, b} {
			view, err := ctrl.openView(scope.Context(t.Context()), "p1", request)
			require.NoError(t, err)
			require.NoError(t, ctrl.syncView(scope.Context(t.Context()), "p1", view.ViewID))
		}
		pods := nextOpenOf(t, provider, visualPodType)
		sourceSend(pods.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{
			tiered(target.Target, "web-1", "gold", nil, controllerLink(target.Target, "web", "d1")),
		}}})
		sourceSend(pods.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		owners := nextOpenOf(t, provider, visualOwnerType)
		synctest.Wait()

		ctrl.RetireSourceOwner(a.Principal().Owner())
		synctest.Wait()
		require.False(t, streamClosed(pods))
		require.False(t, streamClosed(owners), "the window that left takes no demand of a session the other still reads")
		ctrl.RetireSourceOwner(b.Principal().Owner())
		keepNoneIdle(ctrl)
		synctest.Wait()
		require.True(t, streamClosed(pods))
		require.True(t, streamClosed(owners), "the last reader takes the demands of the session with it")
	})
}

// The principal of a session is its audience's and nobody's reader: for every kind of caller that opens a session, the audience of the session's principal is the
// audience of the caller, and the principal is not the caller's.
func TestASessionRunsUnderAPrincipalOfItsAudience(t *testing.T) {
	window := invocation.ForWindow(nil, "", nil)
	openers := map[string]*invocation.Scope{
		"host":      invocation.NewScope(invocation.KindHost),
		"window":    window,
		"plugin-ui": invocation.ForPluginUI("p1", window.Principal()),
		"plugin":    invocation.ForPlugin("p1"),
	}
	for name, opener := range openers {
		t.Run(name, func(t *testing.T) {
			audience, err := sessionAudience(opener.Principal())
			require.NoError(t, err)
			scope := sessionScope(opener.Principal(), audience)
			require.Equal(t, audience, access.AudienceOf(scope.Principal()), "the principal of the session is of the audience it serves")
			require.NotEqual(t, opener.Principal(), scope.Principal())
			require.NotEqual(t, opener.Principal().Owner(), scope.Principal().Owner())
			require.Nil(t, scope.Principal().WindowLifetime().Done(), "no window ends it")
		})
	}
	t.Run("agent", func(t *testing.T) {
		// The relay admits the call of an agent, and no principal made for it: the session that the call opens acts with the call.
		opener := invocation.ForAgent("s1")
		call := opener.Context(t.Context())
		audience, err := sessionAudience(opener.Principal())
		require.NoError(t, err)
		ctx, principal, err := (&sourceCoordinator{}).sessionContext(call, opener.Principal(), audience, readTarget("p1", resourcev2.ReadTarget{}))
		require.NoError(t, err)
		require.Equal(t, opener.Principal(), principal)
		require.Equal(t, call, ctx)
	})
	for name, refused := range map[string]invocation.Principal{
		"automation":  invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", "p1", "conn-1")).Principal(),
		"no audience": invocation.ForPlugin("").Principal(),
		"zero":        {},
	} {
		t.Run("refused "+name, func(t *testing.T) {
			_, err := sessionAudience(refused)
			requireCode(t, "FORBIDDEN", err)
		})
	}
}

// Windows that come and go while an upstream sends changes leave nothing behind: after the last of them, no session, interest, view or owner is left.
func TestWindowsThatComeAndGoLeaveNoSessionInterestViewOrOwner(t *testing.T) {
	rig := newAudienceRig(t, nil)
	stop := make(chan struct{})
	var drained sync.WaitGroup
	drained.Add(1)
	go func() {
		defer drained.Done()
		for {
			select {
			case open := <-rig.provider.opens:
				snapshot(open, "r1")
			case <-stop:
				return
			}
		}
	}()
	var wg sync.WaitGroup
	for w := range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 12 {
				scope := invocation.NewScope(invocation.KindWindow)
				ctx := scope.Context(context.Background())
				view, err := rig.ctrl.openView(ctx, "p1", rig.request)
				if err != nil {
					continue
				}
				_ = rig.ctrl.syncView(ctx, "p1", view.ViewID)
				if (w+i)%2 == 0 {
					_ = rig.ctrl.closeView(ctx, "p1", view.ViewID)
				}
				rig.ctrl.RetireSourceOwner(scope.Principal().Owner())
			}
		}()
	}
	wg.Wait()
	close(stop)
	drained.Wait()
	keepNoneIdle(rig.ctrl)
	sc := rig.ctrl.sources
	sc.mu.Lock()
	defer sc.mu.Unlock()
	require.Empty(t, sc.sessions)
	require.Empty(t, sc.interests)
	require.Empty(t, sc.views)
	require.Empty(t, sc.viewInterests)
}
