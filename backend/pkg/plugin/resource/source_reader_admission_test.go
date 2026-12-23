package resource

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A session is shared, and what it does is for every owner that reads it, so what each owner may read is asked of its own principal and not of the session's, and not of
// the owner that happened to cause the read. The tests here say what a shared session does when the host refuses one of its owners and admits the others.

var errReaderRefused = errors.New("the host refuses this reader")

type gateCall struct{ owner, operation string }

// gateParking holds one call of the authorizer until a test lets it go, and answers it as the test says.
type gateParking struct {
	owner, operation string
	nth              int
	answer           error
	reached, release chan struct{}
}

// readerGate is the host's authorizer as a test says it: it admits every owner, except the owners, types and operations that it was told to refuse; it remembers which
// authority each call asked about; and it can hold one call of one owner until the test lets it go, to say what happens while a call waits for the host.
type readerGate struct {
	mu      sync.Mutex
	refused map[string]bool
	types   map[string]map[string]bool
	ops     map[string]map[string]bool
	calls   map[gateCall]int
	asked   map[gateCall][]string
	parks   []*gateParking
}

func newReaderGate() *readerGate {
	return &readerGate{refused: map[string]bool{}, types: map[string]map[string]bool{}, ops: map[string]map[string]bool{}, calls: map[gateCall]int{}, asked: map[gateCall][]string{}}
}

func (g *readerGate) Authorize(p invocation.Principal, operation string, target invocation.Target) error {
	call := gateCall{p.Owner(), operation}
	g.mu.Lock()
	g.calls[call]++
	n := g.calls[call]
	g.asked[call] = append(g.asked[call], target.Scope[invocationAuthority])
	var park *gateParking
	for _, candidate := range g.parks {
		if candidate.owner == call.owner && candidate.operation == operation && candidate.nth == n {
			park = candidate
		}
	}
	refused := g.refused[call.owner] || g.types[call.owner][target.ResourceType] || g.ops[call.owner][operation]
	g.mu.Unlock()
	if park != nil {
		close(park.reached)
		<-park.release
		return park.answer
	}
	if refused {
		return errReaderRefused
	}
	return nil
}

// refuse makes the host refuse every operation of the owner of the principal from now on.
func (g *readerGate) refuse(scope *invocation.Scope) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.refused[scope.Principal().Owner()] = true
}

// restore makes the host admit the owner again, whatever it was told to refuse it.
func (g *readerGate) restore(scope *invocation.Scope) {
	g.mu.Lock()
	defer g.mu.Unlock()
	owner := scope.Principal().Owner()
	delete(g.refused, owner)
	delete(g.types, owner)
	delete(g.ops, owner)
}

// refuseType makes the host refuse the owner every operation on one resource type.
func (g *readerGate) refuseType(scope *invocation.Scope, resourceType string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	owner := scope.Principal().Owner()
	if g.types[owner] == nil {
		g.types[owner] = map[string]bool{}
	}
	g.types[owner][resourceType] = true
}

// refuseOperation makes the host refuse the owner one operation, on every target.
func (g *readerGate) refuseOperation(scope *invocation.Scope, operation string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	owner := scope.Principal().Owner()
	if g.ops[owner] == nil {
		g.ops[owner] = map[string]bool{}
	}
	g.ops[owner][operation] = true
}

// parkNext holds the next call of the owner for the operation, until the test closes release; the call is then answered with answer, whatever the gate says by then.
func (g *readerGate) parkNext(scope *invocation.Scope, operation string, answer error) *gateParking {
	g.mu.Lock()
	defer g.mu.Unlock()
	owner := scope.Principal().Owner()
	park := &gateParking{owner: owner, operation: operation, nth: g.calls[gateCall{owner, operation}] + 1, answer: answer, reached: make(chan struct{}), release: make(chan struct{})}
	g.parks = append(g.parks, park)
	return park
}

// parkAt is parkNext for the nth call of the owner for the operation, counted from the first.
func (g *readerGate) parkAt(scope *invocation.Scope, operation string, nth int, answer error) *gateParking {
	g.mu.Lock()
	defer g.mu.Unlock()
	park := &gateParking{owner: scope.Principal().Owner(), operation: operation, nth: nth, answer: answer, reached: make(chan struct{}), release: make(chan struct{})}
	g.parks = append(g.parks, park)
	return park
}

// authoritiesAsked are the authorities of the targets the host was asked about for the operation by the owner, in the order it was asked.
func (g *readerGate) authoritiesAsked(scope *invocation.Scope, operation string) []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.asked[gateCall{scope.Principal().Owner(), operation}])
}

// gate installs a gate as the authorizer of the host.
func (r *audienceRig) gate() *readerGate {
	g := newReaderGate()
	r.ctrl.boundary = invocation.NewBoundary(g)
	return g
}

// openWith opens the view of the list for a window with the updates mode and syncs it, as a page does.
func (r *audienceRig) openWith(ctx context.Context, t *testing.T, updates string) viewdata.Opened {
	t.Helper()
	request := r.request
	request.Updates = updates
	view, err := r.ctrl.openView(ctx, "p1", request)
	require.NoError(t, err)
	require.NoError(t, r.ctrl.syncView(ctx, "p1", view.ViewID))
	return view
}

// delivered are the ids of every row that was ever delivered to a view, in the order it was.
func (r *audienceRig) delivered(t *testing.T, view viewdata.Opened) []string {
	t.Helper()
	var ids []string
	for _, emitted := range r.events.EventsWithKey(view.ViewID) {
		event := requireSourceViewEvent(t, emitted)
		for _, record := range event.Records {
			ids = append(ids, record.Record.Reference.Address.ID)
		}
		for _, record := range event.Upserts {
			ids = append(ids, record.Record.Reference.Address.ID)
		}
	}
	return ids
}

// hasView says that the coordinator still holds the view.
func (r *audienceRig) hasView(view viewdata.Opened) bool {
	r.ctrl.sources.mu.Lock()
	defer r.ctrl.sources.mu.Unlock()
	return r.ctrl.sources.views[view.ViewID] != nil
}

// bumpableCatalog is the catalog of the rig's pods with a revision that a test can move on: a new revision is a new binding of every session that reads the type.
type bumpableCatalog struct {
	mu      sync.Mutex
	catalog resourcev2.Catalog
}

func newBumpableCatalog(t *testing.T) *bumpableCatalog {
	t.Helper()
	catalog, err := audienceVisualCatalog(t.Context(), resourcev2.CatalogRequest{})
	require.NoError(t, err)
	catalog.Revision, err = resourcev2.BindCatalogRevision(bindingTestEpoch(t), "audience")
	require.NoError(t, err)
	return &bumpableCatalog{catalog: catalog}
}

func (b *bumpableCatalog) get(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.catalog, nil
}

// rebind gives the catalog a new revision and tells the host: every session that reads the route is bound again, in a recovery of its own.
func (b *bumpableCatalog) rebind(t *testing.T, rig *audienceRig) {
	t.Helper()
	b.mu.Lock()
	var err error
	b.catalog.Revision, err = resourcev2.BindCatalogRevision(bindingTestEpoch(t), "audience")
	b.mu.Unlock()
	require.NoError(t, err)
	_, _, err = rig.ctrl.ObserveCatalog(testInvocationContext(), "p1", rig.target.Target.Route)
	require.Equal(t, scopeCodeResetRequired, resourcev2.ErrorCode(err))
}

func TestPendingReaderDeniedAtPublicationCannotJoinAView(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		gate := rig.gate()
		_, actx := rig.window(t)
		b, bctx := rig.window(t)
		arm, binding := rig.ctrl.ViewArm(), resourcesBindingOf(rig.target)
		first, err := arm.Open(actx, binding, viewdata.Reader{})
		require.NoError(t, err)
		synctest.Wait()

		// Admit B's Open, then deny just the check after it acquired an interest.
		park := gate.parkAt(b, viewdata.OperationOpen, 2, errReaderRefused)
		close(park.release)
		opened, err := arm.Open(bctx, binding, viewdata.Reader{})
		requireCode(t, "FORBIDDEN", err)
		require.Zero(t, opened)
		require.False(t, hasViewOwnedBy(rig, b))
		require.False(t, rig.sessionOf(first).hasOwner(b.Principal().Owner()))
		require.NoError(t, arm.Sync(actx, first.ViewID))
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1)
		snapshot(opens[0], "still-visible")
		synctest.Wait()
		require.Equal(t, []string{"still-visible"}, rig.rows(t, first))
	})
}

func TestDeniedReaderCannotDistinguishForeignViewFromMissing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		gate := rig.gate()
		_, actx := rig.window(t)
		b, bctx := rig.window(t)
		view := rig.open(actx, t)
		gate.refuse(b)
		arm := rig.ctrl.ViewArm()
		for _, id := range []string{"absent", view.ViewID} {
			requireCode(t, "NOT_FOUND", arm.Sync(bctx, id))
			requireCode(t, "NOT_FOUND", arm.Refresh(bctx, id))
			requireCode(t, "NOT_FOUND", arm.Visible(bctx, id, false))
			require.NoError(t, arm.Close(bctx, id))
		}
		for _, op := range []string{viewdata.OperationSync, viewdata.OperationRefresh, viewdata.OperationVisible, viewdata.OperationClose} {
			require.Empty(t, gate.authoritiesAsked(b, op))
		}
		require.True(t, rig.hasView(view))
	})
}

// A and B finish snapshot-only views of one list. B is refused by its own principal: its refresh is refused. A refreshes. The rows that the refresh read are a new read
// of the plugin that B could not have caused, and B does not receive them: the replacement snapshot is given to each reader that its own principal still admits, and
// the reader it refuses leaves, with its view, without closing the session for A.
func TestAReaderRefusedByItsOwnPrincipalIsNotGivenTheSnapshotAnotherReaderRefreshed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		gate := rig.gate()
		_, actx := rig.window(t)
		b, bctx := rig.window(t)
		viewA, viewB := rig.openWith(actx, t, "none"), rig.openWith(bctx, t, "none")
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1)
		snapshot(opens[0], "r1")
		synctest.Wait()
		require.Equal(t, []string{"r1"}, rig.rows(t, viewA))
		require.Equal(t, []string{"r1"}, rig.rows(t, viewB))

		gate.refuse(b)
		requireCode(t, "FORBIDDEN", rig.ctrl.refreshView(bctx, "p1", viewB.ViewID))
		synctest.Wait()
		opens, _ = rig.provider.drain()
		require.Empty(t, opens, "a reader that is refused does not refresh the session")

		require.NoError(t, rig.ctrl.refreshView(actx, "p1", viewA.ViewID))
		synctest.Wait()
		opens, _ = rig.provider.drain()
		require.Len(t, opens, 1)
		snapshot(opens[0], "r2")
		synctest.Wait()

		require.Equal(t, []string{"r2"}, rig.rows(t, viewA))
		require.NotContains(t, rig.delivered(t, viewB), "r2", "the reader that the host refuses is not given what the other's refresh read")
		require.False(t, rig.hasView(viewB), "and its view is retired")
		require.True(t, rig.hasView(viewA))
		require.Equal(t, 1, rig.sessions(), "the session stays for the reader that is admitted")
	})
}

// A reader that opens its view while the session is being bound again, and that the host refuses for the new binding, is refused with a view that it can no longer
// publish, even while the retirement is still closing the view of another reader. B has joined the session and not yet published its view when the recovery decides
// that B and C may not read what the session reads now.
func TestAReaderRetiredBeforeItPublishesItsViewCannotPublishItWhileTheRetirementCloses(t *testing.T) {
	catalog := newBumpableCatalog(t)
	rig := newAudienceRig(t, catalog.get)
	gate := rig.gate()
	_, actx := rig.window(t)
	c, cctx := rig.window(t)
	b, bctx := rig.window(t)
	rig.open(actx, t)
	viewC := rig.open(cctx, t)
	first := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
	snapshot(first, "r1")
	rig.awaitRows(t, viewC, "r1")

	// B's open waits in its second call of the host (after its interest joined the session, before its view is published).
	park := gate.parkAt(b, observedWatchOperation, 2, nil)
	opened := make(chan error, 1)
	go func() {
		_, err := rig.ctrl.openView(bctx, "p1", rig.request)
		opened <- err
	}()
	<-park.reached

	// The recovery of the new binding refuses B and C, and closes the view of C; the close of that view is slow.
	rig.ctrl.sources.mu.Lock()
	slow := rig.ctrl.sources.views[viewC.ViewID]
	rig.ctrl.sources.mu.Unlock()
	slow.mu.Lock()
	gate.refuse(b)
	gate.refuse(c)
	catalog.rebind(t, rig)
	require.Eventually(t, func() bool { return !rig.hasView(viewC) }, 30*time.Second, time.Millisecond, "the recovery retired the view of C")

	// B's open goes on while the retirement is slow. B was refused: it has no view to publish.
	close(park.release)
	require.Error(t, <-opened, "a reader that the recovery retired publishes no view")
	require.False(t, hasViewOwnedBy(rig, b), "and none is left of it")
	slow.mu.Unlock()
}

// A view is taken out of a session that others read on, and closed under no lock of it. The close of a view waits for the lock of the view and for what it tells, and what
// the session is held for meanwhile, the opens, refreshes and recovery of its other readers, would wait with it.
func TestASessionIsNotHeldWhileAViewOfOneReaderIsClosed(t *testing.T) {
	for name, end := range map[string]func(rig *audienceRig, gate *readerGate, s *sourceSession, reader *invocation.Scope){
		"the delivery finds its reader refused": func(_ *audienceRig, gate *readerGate, s *sourceSession, reader *invocation.Scope) {
			gate.refuse(reader)
			s.AdmitDelivery(reader.Principal().Owner())
		},
		"the window of its reader is gone": func(rig *audienceRig, _ *readerGate, _ *sourceSession, reader *invocation.Scope) {
			rig.ctrl.RetireSourceOwner(reader.Principal().Owner())
		},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newAudienceRig(t, nil)
			gate := rig.gate()
			_, actx := rig.window(t)
			c, cctx := rig.window(t)
			rig.open(actx, t)
			viewC := rig.open(cctx, t)
			rig.ctrl.sources.mu.Lock()
			slow := rig.ctrl.sources.views[viewC.ViewID]
			rig.ctrl.sources.mu.Unlock()
			session := slow.session
			// The close of the view is held where it ends the load that it paused: it has let the view's own lock go by then, and holds only what its caller holds.
			closing, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			slow.loaded = func() {
				if slow.Standing().Closed {
					once.Do(func() {
						close(closing)
						<-release
					})
				}
			}
			snapshot(sourceNextOpen(t, rig.provider.scriptedSourceProvider), "r1")
			rig.awaitRows(t, viewC, "r1")

			ended := make(chan struct{})
			go func() {
				defer close(ended)
				end(rig, gate, session, c)
			}()
			defer func() {
				close(release)
				<-ended
			}()

			select {
			case <-closing:
			case <-time.After(time.Minute):
				require.FailNow(t, "the view of the reader was not closed")
			}
			require.Eventually(t, func() bool {
				if !session.mu.TryLock() {
					return false
				}
				defer session.mu.Unlock()
				return session.views[viewC.ViewID] == nil
			}, 10*time.Second, time.Millisecond, "the view left the session, and the session is free while the view is closed")
		})
	}
}

// awaitRows waits until the view holds exactly the rows: the events it emits are what the wait is for.
func (r *audienceRig) awaitRows(t *testing.T, view viewdata.Opened, ids ...string) {
	t.Helper()
	for {
		emitted := r.events.CountEvents(view.ViewID)
		if slices.Equal(r.rows(t, view), ids) {
			return
		}
		r.events.WaitForNEvents(t, view.ViewID, emitted+1, time.Minute)
	}
}

// hasViewOwnedBy says that the coordinator holds a view of the window.
func hasViewOwnedBy(rig *audienceRig, scope *invocation.Scope) bool {
	rig.ctrl.sources.mu.Lock()
	defer rig.ctrl.sources.mu.Unlock()
	for _, v := range rig.ctrl.sources.views {
		if v.owner == scope.Principal().Owner() {
			return true
		}
	}
	return false
}

// B is denied the Deployments that the pods of a list are controlled by, and allowed the pods. A reads the list and its Deployments; B reads the list. When A leaves,
// nothing keeps the Deployments open for B: a linked read is made as the reader that names it, so B, who may not read them, neither opens them nor holds them for
// the session, and the pods of B do not carry what the Deployments say.
func TestAReaderDeniedALinkedTypeIsNotServedItBecauseAnotherReaderOfTheSessionMayRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, engine, _ := visualFixture(t)
		rule := `{"id":"user/owner","target":{"provider":%q,"type":%q},"propagate":true,"style":{"identity":"web"}}`
		engine.ApplySettings(`{"version":2,"revision":2,"rules":[`+fmt.Sprintf(rule, target.Target.Provider, visualOwnerType)+`]}`, false)
		gate := newReaderGate()
		ctrl.boundary = invocation.NewBoundary(gate)
		a, b := invocation.NewScope(invocation.KindWindow), invocation.NewScope(invocation.KindWindow)
		t.Cleanup(func() {
			ctrl.RetireSourceOwner(a.Principal().Owner())
			ctrl.RetireSourceOwner(b.Principal().Owner())
		})
		gate.refuseType(b, visualOwnerType)
		request := HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"}
		for _, scope := range []*invocation.Scope{a, b} {
			view, err := ctrl.openView(scope.Context(t.Context()), "p1", request)
			require.NoError(t, err)
			require.NoError(t, ctrl.syncView(scope.Context(t.Context()), "p1", view.ViewID))
		}
		pods := nextOpenOf(t, provider, visualPodType)
		pod := tiered(target.Target, "web-1", "gold", nil, controllerLink(target.Target, "web", "d1"))
		sourceSend(pods.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{pod}}})
		sourceSend(pods.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		owners := nextOpenOf(t, provider, visualOwnerType)
		sourceSend(owners.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{
			{Record: resourcev2.CompactSourceRecord(sourceTestRecord(owners.request.Target, "web", "d1"))},
		}}})
		sourceSend(owners.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		key, err := resourcev2.AddressKey(pod.Record.Reference.Address)
		require.NoError(t, err)
		style := engine.Visual(derived.ResourceKeyPrefix + key)
		require.NotNil(t, style)
		require.Equal(t, "web", style.Identity, "the pod of A carries what its Deployment says")

		ctrl.RetireSourceOwner(a.Principal().Owner())
		time.Sleep(sourceSessionLinger)
		synctest.Wait()
		require.True(t, streamClosed(owners), "the Deployments are not held open for a reader that is denied them")
		style = engine.Visual(derived.ResourceKeyPrefix + key)
		require.True(t, style == nil || style.Identity == "", "the pod of B carries nothing that B may not read")
		require.False(t, streamClosed(pods), "the list stays open for B")
	})
}

// Each owner that reads a session is held the sources of the types its rows link to, as that owner: a window that joins a session another window reads is held them open
// for itself, and releases them when it leaves while the other's stay, and the sources close with the last of them.
func TestEachOwnerOfASessionIsHeldItsLinkedSourcesOpenAndReleasesThemWhenItLeaves(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _, _ := visualFixture(t)
		a, b := invocation.NewScope(invocation.KindWindow), invocation.NewScope(invocation.KindWindow)
		t.Cleanup(func() {
			ctrl.RetireSourceOwner(a.Principal().Owner())
			ctrl.RetireSourceOwner(b.Principal().Owner())
		})
		request := HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"}
		open := func(scope *invocation.Scope) {
			view, err := ctrl.openView(scope.Context(t.Context()), "p1", request)
			require.NoError(t, err)
			require.NoError(t, ctrl.syncView(scope.Context(t.Context()), "p1", view.ViewID))
		}
		heldBy := func(scope *invocation.Scope) int {
			ctrl.sources.mu.Lock()
			defer ctrl.sources.mu.Unlock()
			held := 0
			for _, interest := range ctrl.sources.interests {
				if interest.owner == scope.Principal().Owner() && interest.operation == demandOperation && interest.session != nil && interest.session.target.Type == visualOwnerType {
					held++
				}
			}
			return held
		}
		open(a)
		pods := nextOpenOf(t, provider, visualPodType)
		sourceSend(pods.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{
			tiered(target.Target, "web-1", "gold", nil, controllerLink(target.Target, "web", "d1")),
		}}})
		sourceSend(pods.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		owners := nextOpenOf(t, provider, visualOwnerType)
		synctest.Wait()
		require.Equal(t, 1, heldBy(a))
		require.Zero(t, heldBy(b))
		for len(provider.opens) != 0 {
			<-provider.opens // the other sources that the first window's demands opened
		}

		open(b)
		synctest.Wait()
		require.Equal(t, 1, heldBy(a))
		require.Equal(t, 1, heldBy(b), "the window that joined is held the Deployments open for itself")
		select {
		case extra := <-provider.opens:
			t.Fatalf("the sources that both windows read are one upstream each, and %s opened another", extra.request.Target.Type)
		default:
		}

		ctrl.RetireSourceOwner(b.Principal().Owner())
		synctest.Wait()
		require.Zero(t, heldBy(b))
		require.Equal(t, 1, heldBy(a))
		require.False(t, streamClosed(owners), "the Deployments stay open for the window that reads on")
		ctrl.RetireSourceOwner(a.Principal().Owner())
		time.Sleep(sourceSessionLinger)
		synctest.Wait()
		require.True(t, streamClosed(owners), "and close with the last reader, once the linger is over")
	})
}

// A source session is read by owners, and each interest it holds is the interest of an owner that reads: the machinery of a session, the demands of its linked types
// included, takes no interest as the principal of the session, which is nobody's reader and no window.
func TestNoInterestIsHeldByThePrincipalOfASession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _, _ := visualFixture(t)
		a := invocation.NewScope(invocation.KindWindow)
		t.Cleanup(func() { ctrl.RetireSourceOwner(a.Principal().Owner()) })
		view, err := ctrl.openView(a.Context(t.Context()), "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
		require.NoError(t, err)
		require.NoError(t, ctrl.syncView(a.Context(t.Context()), "p1", view.ViewID))
		pods := nextOpenOf(t, provider, visualPodType)
		sourceSend(pods.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{
			tiered(target.Target, "web-1", "gold", nil, controllerLink(target.Target, "web", "d1")),
		}}})
		sourceSend(pods.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		nextOpenOf(t, provider, visualOwnerType)
		synctest.Wait()

		sc := ctrl.sources
		sc.mu.Lock()
		defer sc.mu.Unlock()
		require.Greater(t, len(sc.interests), 1, "the list and the sources that it names are read")
		for _, session := range sc.sessions {
			for _, interest := range sc.interests {
				require.NotEqual(t, session.principal.Owner(), interest.owner, "an interest is held by the principal of a session")
			}
		}
		for _, interest := range sc.interests {
			require.Equal(t, a.Principal().Owner(), interest.owner)
			require.True(t, interest.window)
		}
	})
}

// A refresh that a reader starts is admitted for the target the session reads then. If the reader leaves while the host answers, and the session is bound again for the
// others, the refresh is not made: it would read the new target for a reader that left, and was never admitted for it.
func TestARefreshOfAReaderThatLeftWhileTheHostAnsweredReadsNothingOfWhatTheSessionReadsNow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog := newBumpableCatalog(t)
		rig := newAudienceRig(t, catalog.get)
		gate := rig.gate()
		a, actx := rig.window(t)
		_, bctx := rig.window(t)
		viewA, viewB := rig.open(actx, t), rig.open(bctx, t)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1)
		snapshot(opens[0], "r1")
		synctest.Wait()

		park := gate.parkNext(a, "viewdata.Refresh", nil)
		refreshed := make(chan error, 1)
		go func() { refreshed <- rig.ctrl.refreshView(actx, "p1", viewA.ViewID) }()
		synctest.Wait()
		<-park.reached
		rig.ctrl.RetireSourceOwner(a.Principal().Owner())
		catalog.rebind(t, rig)
		synctest.Wait()
		opens, _ = rig.provider.drain()
		require.Len(t, opens, 1, "the session is bound again for B")
		snapshot(opens[0], "r2")
		synctest.Wait()
		require.Equal(t, []string{"r2"}, rig.rows(t, viewB))

		close(park.release)
		requireCode(t, "NOT_FOUND", <-refreshed)
		synctest.Wait()
		opens, _ = rig.provider.drain()
		require.Empty(t, opens, "the reader that left read nothing of what B reads")
	})
}

// The same refresh by a reader that stays is admitted again for the target that the session reads by then, and made if it is.
func TestARefreshIsAdmittedAgainForTheTargetASessionWasBoundToWhileTheHostAnswered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog := newBumpableCatalog(t)
		rig := newAudienceRig(t, catalog.get)
		gate := rig.gate()
		a, actx := rig.window(t)
		viewA := rig.open(actx, t)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1)
		snapshot(opens[0], "r1")
		synctest.Wait()

		park := gate.parkNext(a, "viewdata.Refresh", nil)
		refreshed := make(chan error, 1)
		go func() { refreshed <- rig.ctrl.refreshView(actx, "p1", viewA.ViewID) }()
		synctest.Wait()
		<-park.reached
		catalog.rebind(t, rig)
		synctest.Wait()
		opens, _ = rig.provider.drain()
		require.Len(t, opens, 1, "the session is bound again")
		snapshot(opens[0], "r2")
		synctest.Wait()

		close(park.release)
		require.NoError(t, <-refreshed)
		synctest.Wait()
		asked := gate.authoritiesAsked(a, "viewdata.Refresh")
		require.Len(t, asked, 2, "the host is asked again, for what the session reads now")
		require.NotEqual(t, asked[0], asked[1])
		opens, _ = rig.provider.drain()
		require.Len(t, opens, 1, "and the refresh is made")
	})
}

// The recovery of a binding decides which readers its own principals refuse, and retires them in the step that gives the others the binding, if it is still the
// current recovery. A recovery for an old epoch that is slow, and ends after a newer one admitted every reader, retires no one.
func TestARecoveryThatIsNoLongerTheCurrentOneRetiresNoReader(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog := newBumpableCatalog(t)
		rig := newAudienceRig(t, catalog.get)
		gate := rig.gate()
		_, actx := rig.window(t)
		b, bctx := rig.window(t)
		rig.open(actx, t)
		viewB := rig.open(bctx, t)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1)
		snapshot(opens[0], "r1")
		synctest.Wait()

		// The recovery of the second epoch asks the host about B, and the host is slow to say that B may not read the new binding.
		park := gate.parkNext(b, observedWatchOperation, errReaderRefused)
		catalog.rebind(t, rig)
		synctest.Wait()
		<-park.reached
		// The third epoch is bound, and B is admitted for it.
		catalog.rebind(t, rig)
		synctest.Wait()
		opens, _ = rig.provider.drain()
		require.Len(t, opens, 1, "the session is bound for the third epoch")
		snapshot(opens[0], "r2")
		synctest.Wait()
		require.Equal(t, []string{"r2"}, rig.rows(t, viewB))

		// The recovery of the second epoch goes on with its answer, which is for a binding that is not current any more.
		close(park.release)
		synctest.Wait()
		require.True(t, rig.hasView(viewB), "a recovery that is not current retires no reader")
		require.Equal(t, []string{"r2"}, rig.rows(t, viewB))
	})
}

// The search store of each window is fed for the window whose own principal admits it, at every frame: a window that the host refuses is not given what the upstream
// sends while it is refused, whatever the principal of the session may do, and the window that is admitted is. A search reads only what its window may read when it is
// asked, so what a store holds is seen when the window is admitted again: it must not hold what arrived while it was refused.
func TestASessionFeedsTheSearchOfEachWindowOnlyWhileItsOwnPrincipalIsAdmitted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		gate := rig.gate()
		a, actx := rig.window(t)
		b, bctx := rig.window(t)
		searchA, searchB := NewObservedResourceSearch(rig.ctrl, a), NewObservedResourceSearch(rig.ctrl, b)
		rig.open(actx, t)
		rig.open(bctx, t)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1)
		snapshot(opens[0], "web-1")
		synctest.Wait()
		require.Equal(t, []string{"web-1"}, searched(t, searchA, "web"))
		require.Equal(t, []string{"web-1"}, searched(t, searchB, "web"))

		gate.refuseOperation(b, observedWatchOperation)
		upserted(opens[0], resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(sourceTestRecord(opens[0].request.Target, "web-2", ""))})
		synctest.Wait()
		require.Equal(t, []string{"web-1", "web-2"}, searched(t, searchA, "web"))
		gate.restore(b)
		require.NotContains(t, searched(t, searchB, "web"), "web-2", "the window that the host refused was not fed while it was refused")
	})
}

// boundCalls is the host's authorizer in the shape that production has it for the kinds of callers it admits: the host and the windows read what they ask, a call of an
// agent is admitted for the one operation and the one connection it was bound to, and the principal of an agent that no call made, and every other kind, is refused.
type boundCalls struct {
	mu    sync.Mutex
	bound map[string]map[string]bool
}

func (b *boundCalls) bind(call *invocation.Scope, operations ...string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	owner := call.Principal().Owner()
	if b.bound[owner] == nil {
		b.bound[owner] = map[string]bool{}
	}
	for _, operation := range operations {
		b.bound[owner][operation] = true
	}
}

func (b *boundCalls) Authorize(p invocation.Principal, operation string, target invocation.Target) error {
	switch p.Kind() {
	case invocation.KindHost, invocation.KindWindow:
		return nil
	case invocation.KindAgent:
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.bound[p.Owner()][operation] && target.Connection == "conn-1" {
			return nil
		}
	case invocation.KindPluginUI, invocation.KindPlugin, invocation.KindAutomation:
	}
	return errReaderRefused
}

func newBoundCalls() *boundCalls { return &boundCalls{bound: map[string]map[string]bool{}} }

// An agent reads a source through the call that the relay bound to an operation: the session that the call opens acts with that call's authority, and never with a
// principal that the relay did not admit. Another call of the same agent session reads the same session, with its own.
func TestAnAgentOpensASessionWithTheAuthorityOfTheCallThatAdmittedItAndNeverWiderThanThat(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		relay := newBoundCalls()
		rig.ctrl.boundary = invocation.NewBoundary(relay)
		first, second := invocation.ForAgent("s1"), invocation.ForAgent("s1")
		relay.bind(first, "resource.GetRelated")
		relay.bind(second, "resource.GetRelated")
		open := func(call *invocation.Scope) *sourceInterest {
			admitted, err := rig.ctrl.admit(call.Context(t.Context()), "resource.GetRelated", readTarget("p1", rig.target.Target))
			require.NoError(t, err)
			interest, err := rig.ctrl.sources.acquire(admitted, "p1", rig.target.Target, "ifSupported")
			require.NoError(t, err, "the relay admitted the call; the session it opens acts with the call's authority")
			t.Cleanup(func() { rig.ctrl.sources.releaseInterest(interest) })
			return interest
		}
		one := open(first)
		synctest.Wait()
		opens, requesters := rig.provider.drain()
		require.Len(t, opens, 1)
		require.Equal(t, []string{"agent"}, requesters)
		require.Equal(t, first.Principal(), one.session.principal, "the session acts as the call that admitted it")

		two := open(second)
		synctest.Wait()
		opens, _ = rig.provider.drain()
		require.Empty(t, opens, "another call of the same agent session reads the same upstream")
		require.Same(t, one.session, two.session)

		stranger := invocation.ForAgent("s1")
		_, err := rig.ctrl.admit(stranger.Context(t.Context()), "resource.GetRelated", readTarget("p1", rig.target.Target))
		requireCode(t, "FORBIDDEN", err)
	})
}
