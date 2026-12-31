package resource

import (
	"cmp"
	"context"
	"crypto/rand"
	jsonv2 "encoding/json/v2"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// GraphViewArm is the arm of the data plane (viewdata.Service) that reads the graph hub: the bindings of the source graph. A binding names a verb of the hub and the hub's own request
// for it (view_graph_verbs.go), and the arm keeps one upstream for every window and key: the read, and one watch of the hub that tells the arm when what the read depends on changed.
//
// THE UPSTREAM. It reads the hub as the window that opened it, with the principal and the stamp of the transport that the window's own calls have, and is the window's alone: what the hub
// computes (the reach, the links that join resources, the stubs, the detail, the action runs) is the caller's, and an upstream that two windows shared would tell one of them what only
// the other may read. Two views of one window that read one binding share it. Its key holds the audience of the reader, and the detail that the reader is told ([graphquery.Detail]): the
// authenticated window of the host is told more of an answer than any other window. An upstream is admitted as every read of the hub is (the boundary, a place of the window and a slot
// of the pool), and takes its watches from the window's own share of the hub's: it takes no more of the hub than the window's own reads do.
//
// WHAT IT READS. An answer read (neighbourhood, find, coverage, info, path, explain, diff) is read once when the upstream starts, and again each time the hub's nudge says that what it
// depends on changed: one read is in flight and one is owed, however many nudges come, and the answer is told to the readers only when its canonical JSON differs from the last. A feed
// (changes, history) is read once, as its first page, and then by each delta of the watch, in the order the watch told them; a delta that says reset, and a feed that outgrew what an
// upstream keeps for a reader that joins it late, are read again from the first page, which every reader is told as a new generation of its view.
//
// WHAT WAKES IT. The hub's nudge, which carries no data (graphquery.Nudge), and nothing else: no timer is armed by an upstream, whatever it reads. A population that the history does
// not record wakes no watch until the host ticks it from its source session; its answer says so in its own coverage, and its state is stale (viewdata.StateOfGraph). A read that the
// hub refuses a watch for, that a watch was let go of for room, or that names the instant it reads as of (nothing recorded later can change it), is read once and followed by nothing: its
// state says it is not live, and a reader that asks again is given the chance of a watch. A panel that stays hidden for viewdata.HiddenPause has its view closed (Visible), and an
// upstream closes, and lets go of its watch, with its last view.
//
// THE READERS. Each is admitted with its own principal when it opens its view (the boundary, and the catalog and authority of its routes), when it asks for a sync or a refresh, whenever
// its window is to be told and at hand-off in the delivery (the roots and the connections disclosed by the picture, without asking a plugin). A reader whose access lapses is
// retired, with the other views of its window, and told that it was denied: the denial is a status that carries no data, and it outlives the view. What the upstream held for it is taken
// back first, so that no view tells it and none that opens later is given it. A view belongs to the window that opened it and to no other: a foreign id answers as an absent one does.
//
// LOCKS. The order is the order of this list, and nothing takes a lock named before one it holds. None is held across a call of the hub, the boundary or the delivery.
//
//	arm.mu          the upstreams, the views and the retired owners
//	upstream.mu     one upstream: its readers, its picture of the answer, its watch
//	view.mu         one view: what it has told its reader
type GraphViewArm struct {
	queries  *GraphQueryService
	delivery graphViewDelivery
	// taps routes the hub's nudges of an owner that has no window to the upstream that holds its watch. It is nil for a host that records no graph history.
	taps graphNudgeTaps
	now  func() time.Time
	// after arms the pause of a panel that is hidden (viewdata.Hidden).
	after func(time.Duration, func()) func() bool

	mu        sync.Mutex
	upstreams map[graphUpstreamKey]*graphUpstream
	views     map[string]*graphView
	// documents is what each window's opens said of its documents.
	documents map[string]windowDocuments
}

var _ viewdata.Arm = (*GraphViewArm)(nil)

// graphViewDelivery is the shared window delivery as used by the graph arm.
type graphViewDelivery interface {
	TakeView(owner string) error
	ReleaseView(owner string)
	Retired(owner string) bool
	Retire(owner string)
	Degraded(owner string) bool
	Add(viewdata.Item)
	Cancel(viewdata.View)
}

// graphUpstreamKey names an upstream: the window that reads it, and the binding and detail it reads.
type graphUpstreamKey struct {
	owner string
	key   viewdata.Key
}

// graphNudgeTaps is what the arm asks of the host's routing of nudges: the nudges of the watch of an owner are told to a function of the arm in place of the window, until it stops.
type graphNudgeTaps interface {
	tap(owner, token string, tell func(graphquery.Nudge)) (stop func())
}

const (
	// graphRefreshInterval is the least time between two reads that readers ask an upstream for: a refresh within it is served by the read that began within it.
	graphRefreshInterval = 5 * time.Second
	// maxGraphDeltas and maxGraphDeltaBytes bound the deltas that an upstream of a feed keeps for the readers that join it late. A feed that outgrows them is read again from its first page.
	maxGraphDeltas     = 256
	maxGraphDeltaBytes = 1 << 20
	// graphViewMode is the mode every graph view reports: it is a snapshot that the arm follows.
	graphViewMode = "snapshotAndUpdates"
)

// GraphViewArm makes the arm of the data plane that reads the graph hub, over the service that reads it for a window and the delivery of this controller's windows. It is told, as the other
// arms that keep views of their own are, when a window is gone, when it missed what its views made, and when what its budget says of them changed (view_owner_hooks.go). Native composition only.
func (c *controller) GraphViewArm(queries *GraphQueryService) *GraphViewArm {
	var taps graphNudgeTaps
	if feed := queries.ingest.watchFeed(); feed != nil {
		taps = feed.windows
	}
	arm := newGraphViewArm(queries, c.sources.delivery, taps, time.Now, viewdata.AfterFunc)
	c.viewOwners.join(viewOwnerHooks{retire: arm.RetireOwner, viewsOf: arm.ViewsOf, resync: arm.ResyncOwner, announce: arm.AnnounceOwner, connections: nil})
	return arm
}

func newGraphViewArm(queries *GraphQueryService, delivery *viewdata.Delivery, taps graphNudgeTaps, now func() time.Time, after func(time.Duration, func()) func() bool) *GraphViewArm {
	arm := &GraphViewArm{
		queries: queries, delivery: delivery, taps: taps, now: now, after: after,
		mu: sync.Mutex{}, upstreams: make(map[graphUpstreamKey]*graphUpstream), views: make(map[string]*graphView), documents: make(map[string]windowDocuments),
	}
	if queries.ingest != nil {
		queries.ingest.views.Store(arm)
	}
	return arm
}

// Sources are the sources of bindings that the arm reads.
func (*GraphViewArm) Sources() []viewdata.Source { return []viewdata.Source{viewdata.SourceGraph} }

func graphViewNotFound() error { return resourcev2.NewError("NOT_FOUND", "Source view not found.") }

// Open opens a view of a graph binding for the caller of ctx. The caller is admitted for every connection and resource that the request names, as for a read of the hub; the view joins
// the upstream of its key, or starts one.
func (a *GraphViewArm) Open(ctx context.Context, binding viewdata.Binding, reader viewdata.Reader) (viewdata.Opened, error) {
	b, ok := binding.(viewdata.GraphBinding)
	if !ok {
		return viewdata.Opened{}, resourcev2.NewError("UNSUPPORTED", "The graph hub does not read the source of this binding.")
	}
	if reader.TargetID != "" || reader.ExpectedProvider != nil || reader.ExpectedAuthority != nil {
		return viewdata.Opened{}, resourcev2.NewError("INVALID_REQUEST", "A graph binding holds no resolved target: a request that opens one names no \"targetId\", \"expectedProvider\" or \"expectedAuthority\".")
	}
	// Before anything is admitted: the order in which the opens of a window arrive is the order of its documents, which admission may not keep.
	if caller, known := invocation.PrincipalOf(a.windowOf(ctx)); known && !a.arrive(caller.Owner(), reader.Document) {
		return viewdata.Opened{}, graphViewNotFound()
	}
	verb, ok := graphVerbOf(b.Read)
	if !ok {
		return viewdata.Opened{}, resourcev2.NewError("UNSUPPORTED", "Binding field \"read\" names a read that the graph arm does not serve.")
	}
	read, err := verb.decode(b)
	if err != nil {
		return viewdata.Opened{}, err
	}
	if b.Plugin != "" {
		if !graphPageVerb(b.Read) {
			return viewdata.Opened{}, resourcev2.NewError("UNSUPPORTED", "Binding field \"read\" names a read that a page does not have.")
		}
		if read, err = narrowToPage(b.Plugin, read); err != nil {
			return viewdata.Opened{}, err
		}
		// Key the narrowed request: bindings that differ only in what the page overrides read the same, and share one upstream.
		if b.Request, err = pageRequest(read); err != nil {
			return viewdata.Opened{}, err
		}
	}
	admitted, err := a.admitReader(ctx, read.targets())
	if err != nil {
		return viewdata.Opened{}, err
	}
	opener, _ := invocation.FromContext(admitted)
	if a.delivery.Retired(opener.Principal().Owner()) {
		return viewdata.Opened{}, graphViewNotFound()
	}
	if changes, feed := read.(changesRead); feed && changes.request.Target.Reference == nil {
		changes.request.Connections = a.admitConnections(ctx, opener, changes.request.Connections)
		if len(changes.request.Connections) == 0 {
			// A watch of no connections follows every connection. Never widen a refusal into that watch.
			return viewdata.Opened{}, noGraphHistoryError()
		}
		// Key the effective request, including the same defaults for an already sorted set as for a filtered one.
		b.Request, err = jsonv2.Marshal(changes.request, jsonv2.OmitZeroStructFields(true))
		if err != nil {
			return viewdata.Opened{}, err
		}
		read = changes
	}
	audience, err := sessionAudience(opener.Principal())
	if err != nil {
		return viewdata.Opened{}, err
	}
	detail := graphquery.DetailTrimmed
	if b.Plugin == "" && a.queries.ownWindow(admitted) {
		detail = graphquery.DetailFull
	}
	key, err := viewdata.KeyOf(audience, b, detail)
	if err != nil {
		return viewdata.Opened{}, err
	}
	return a.attach(ctx, opener, key, b, verb, read, detail, reader.Document)
}

// windowOf is the context of the window that calls, as the admission of its reads makes it.
func (a *GraphViewArm) windowOf(ctx context.Context) context.Context {
	if a.queries.realm == nil {
		return ctx
	}
	return a.queries.realm.Context(ctx)
}

// windowDocuments is what a window's opens said of its documents: the one that last asked, and those it has left, newest last. A window that reloads tells the host nothing of what its old
// document held, and keeps its owner.
type windowDocuments struct {
	current string
	left    []string
}

// maxLeftDocuments bounds what is kept of a window's past documents: an open of a document older than that many reloads is long over.
const maxLeftDocuments = 16

// arrive notes the document that an open comes from, before anything is asked for it: the first open of a new document closes the views of the one before. It answers false for an open of
// a document that the window has left, which is refused: it was sent by a page that is gone, and must take nothing from the one that is there.
func (a *GraphViewArm) arrive(owner, document string) bool {
	if document == "" {
		return true
	}
	a.mu.Lock()
	held := a.documents[owner]
	switch {
	case a.delivery.Retired(owner), held.current == document:
		a.mu.Unlock()
		return true
	case slices.Contains(held.left, document):
		a.mu.Unlock()
		return false
	}
	if held.current != "" {
		held.left = append(held.left, held.current)
		if over := len(held.left) - maxLeftDocuments; over > 0 {
			held.left = slices.Delete(held.left, 0, over)
		}
	}
	held.current = document
	a.documents[owner] = held
	// What the documents before hold leaves the table in the same step, so that nothing of the new one joins it.
	var ended []*graphUpstream
	var views []*graphView
	for key, up := range a.upstreams {
		if key.owner != owner || up.document == document {
			continue
		}
		delete(a.upstreams, key)
		ended = append(ended, up)
		up.mu.Lock()
		for id, v := range up.views {
			delete(a.views, id)
			a.delivery.ReleaseView(owner)
			views = append(views, v)
		}
		clear(up.views)
		up.mu.Unlock()
	}
	a.mu.Unlock()
	for _, v := range views {
		v.close(false)
	}
	for _, up := range ended {
		up.close()
	}
	return true
}

// graphBoundaryTarget is what the boundary is asked about for a target of a read: the resource, or the connection.
func graphBoundaryTarget(target graphquery.Target) invocation.Target {
	if target.Reference != nil {
		return referenceTarget(target.PluginID, target.Route, *target.Reference)
	}
	return invocation.Target{Provider: target.PluginID, Connection: target.Route.Connection, ResourceType: "", Object: "", Action: "", Scope: nil}
}

// admitReader admits the caller of ctx for each target the request names, as the service that reads the graph admits it: the boundary, the catalog and authority of the route, and a
// caller that is a window. It answers the context of the last admission, which holds the request that was admitted.
func (a *GraphViewArm) admitReader(ctx context.Context, targets []graphquery.Target) (context.Context, error) {
	var admitted context.Context
	for _, target := range targets {
		var err error
		if admitted, err = a.queries.admitTarget(ctx, viewdata.OperationOpen, target, requireWindow); err != nil {
			return nil, err
		}
	}
	return admitted, nil
}

// attach makes the view of the opener on the upstream of its window and key, which it starts when there is none. A window holds at most viewdata.MaxWindowViews views, in every arm
// together: the delivery counts them, and the view takes its place at publication, under the arm's lock, and gives it back once, when it leaves the arm (detach). A window that was retired
// takes none, and a view that was published as its window was retired is detached again.
func (a *GraphViewArm) attach(
	ctx context.Context, opener invocation.Request, key viewdata.Key, b viewdata.GraphBinding, verb graphVerb, read graphRead, detail graphquery.Detail, document string,
) (viewdata.Opened, error) {
	owner := opener.Principal().Owner()
	a.mu.Lock()
	// A removal can commit while the boundary checks the reader. Close that gap at publication, under the same lock as connectionRemoved, never on delivery.
	if changes, ok := read.(changesRead); ok && slices.ContainsFunc(changes.request.Connections, a.unlistedConnection) {
		a.mu.Unlock()
		return viewdata.Opened{}, noGraphHistoryError()
	}
	// A newer document may have asked while this one was being admitted.
	if document != "" && a.documents[owner].current != document {
		a.mu.Unlock()
		return viewdata.Opened{}, graphViewNotFound()
	}
	if err := a.delivery.TakeView(owner); err != nil {
		a.mu.Unlock()
		return viewdata.Opened{}, err
	}
	upstream := graphUpstreamKey{owner: owner, key: key}
	up := a.upstreams[upstream]
	created := up == nil
	if created {
		up = newGraphUpstream(ctx, a, owner, key, b, verb, read, detail)
		up.document = document
		a.upstreams[upstream] = up
	}
	cursor := rand.Text()
	v := newGraphView(context.WithoutCancel(ctx), a, up, opener, uuid.NewString(), cursor)
	up.attach(v)
	a.views[v.id] = v
	a.mu.Unlock()
	if created {
		up.start()
	}
	if a.delivery.Retired(owner) || ctx.Err() != nil {
		a.detach(v, false)
		return viewdata.Opened{}, graphViewNotFound()
	}
	var opened viewdata.Opened
	opened.ViewID, opened.Mode, opened.PullCursor = v.id, graphViewMode, cursor
	return opened, nil
}

// admitted checks the picture held now. Delivery checks the immutable admission pinned to the event instead: a replacement may already have dropped a connection the event discloses.
func (v *graphView) admitted() bool {
	v.up.mu.Lock()
	admission := v.up.pic.admission
	v.up.mu.Unlock()
	return admission.admits(v)
}

// Recheck the reader's boundary and connection permissions. A picture with findings also requires
// the same authenticated host window and the right to read each resource bearing a badge.
func (g *graphAdmission) admits(v *graphView) bool {
	for _, target := range g.up.targets {
		if !v.opener.PermitsTarget(v.ctx, graphBoundaryTarget(target)) {
			return false
		}
	}
	if changes, ok := g.up.read.(changesRead); ok {
		for _, c := range changes.request.Connections {
			key := access.Key{Plugin: c.PluginID, Connection: c.Connection}
			if !v.arm.permitsConnection(v.ctx, v.opener, graphquery.OperationChanges, key) {
				return false
			}
		}
	}
	for _, root := range g.roots {
		if !v.opener.PermitsTarget(v.ctx, graphBoundaryTarget(root)) {
			return false
		}
	}
	for key := range g.far {
		if !v.arm.permitsConnection(v.ctx, v.opener, g.up.verb.operation, key) {
			return false
		}
	}
	return len(g.badges) == 0 || g.admitsBadges(v)
}

// admitConnections checks the controller's inventory at open, not the ingest's live sessions. A watch follows a configured connection across stops and starts, until removal or loss of
// permission. Decode gave this open its own slice, so it can put the set in one order for every reader of the window.
func (a *GraphViewArm) admitConnections(ctx context.Context, opener invocation.Request, named []graphquery.WatchConnection) []graphquery.WatchConnection {
	for i := range named {
		slices.Sort(named[i].Types)
		named[i].Types = slices.Compact(named[i].Types)
	}
	slices.SortFunc(named, compareChangeConnections)
	named = slices.CompactFunc(named, func(a, b graphquery.WatchConnection) bool { return compareChangeConnections(a, b) == 0 })
	return slices.DeleteFunc(named, func(c graphquery.WatchConnection) bool {
		key := access.Key{Plugin: c.PluginID, Connection: c.Connection}
		return a.unlistedConnection(c) || !a.permitsConnection(ctx, opener, graphquery.OperationChanges, key)
	})
}

func (a *GraphViewArm) unlistedConnection(c graphquery.WatchConnection) bool {
	ingest := a.queries.ingest
	key := access.Key{Plugin: c.PluginID, Connection: c.Connection}
	return key != access.HostKey() && (ingest == nil || !ingest.ctrl.connectionListed(key.Plugin, key.Connection))
}

// Filters are part of an entry: two slices of the same connection need not follow the same populations.
func compareChangeConnections(a, b graphquery.WatchConnection) int {
	if order := cmp.Or(cmp.Compare(a.PluginID, b.PluginID), cmp.Compare(a.Connection, b.Connection)); order != 0 {
		return order
	}
	if order := slices.Compare(a.Types, b.Types); order != 0 {
		return order
	}
	return slices.CompareFunc(a.Scope, b.Scope, func(a, b resourcev2.ScopeConstraint) int {
		if order := cmp.Or(cmp.Compare(a.Dimension, b.Dimension), cmp.Compare(a.Match, b.Match)); order != 0 || a.Values == nil {
			return order
		}
		return slices.Compare(*a.Values, *b.Values)
	})
}

func (a *GraphViewArm) permitsConnection(ctx context.Context, opener invocation.Request, operation string, key access.Key) bool {
	if !a.queries.policy.Permits(opener.Principal(), key) || !opener.PermitsConnection(ctx, key.Plugin, key.Connection) {
		return false
	}
	target := invocation.Target{Provider: key.Plugin, Connection: key.Connection, ResourceType: "", Object: "", Action: "", Scope: nil}
	_, err := a.queries.boundary.Admit(ctx, operation, target)
	return err == nil
}

// viewOf is the view of the id when the caller opened it, and nil for an id that is not the caller's, and for one that does not exist: the two are answered alike.
func (a *GraphViewArm) viewOf(ctx context.Context, id string) *graphView {
	a.mu.Lock()
	v := a.views[id]
	a.mu.Unlock()
	if v == nil || !v.opener.OwnedBy(ctx) {
		return nil
	}
	return v
}

// Sync tells the view's window its snapshot again: the picture of the upstream, as a new generation of the view.
func (a *GraphViewArm) Sync(ctx context.Context, id string) error {
	v := a.viewOf(ctx, id)
	if v == nil {
		return graphViewNotFound()
	}
	// The reader may sync a view that it may no longer open: the host is asked, and a reader it refuses is retired.
	if !v.admitted() {
		a.retire(v)
		return graphViewNotFound()
	}
	v.sync()
	return ctx.Err()
}

// Refresh reads the upstream of the view again, which tells every reader of it the new answer when it differs: at most once in graphRefreshInterval for an upstream, whoever asks, and
// at once for an upstream that failed, whose reader asks to retry.
func (a *GraphViewArm) Refresh(ctx context.Context, id string) error {
	v := a.viewOf(ctx, id)
	if v == nil {
		return graphViewNotFound()
	}
	if !v.admitted() {
		a.retire(v)
		return graphViewNotFound()
	}
	v.up.refresh()
	// A graph says "No access" of what was refused: its Refresh asks that again too.
	if ingest := a.queries.ingest; ingest != nil && ingest.ctrl != nil {
		for _, target := range v.up.targets {
			if target.PluginID != "" && target.Route.Connection != "" {
				ingest.ctrl.askRefused(target.PluginID, target.Route.Connection, true)
			}
		}
		// A view of the changes of connections names them beside its target, which is empty.
		if changes, ok := v.up.read.(changesRead); ok {
			for _, named := range changes.request.Connections {
				ingest.ctrl.askRefused(named.PluginID, named.Connection, true)
			}
		}
	}
	return ctx.Err()
}

// Close closes the view, which the reader asked for: it will pull nothing more. A view that is not the caller's, or does not exist, is no error and no effect.
func (a *GraphViewArm) Close(ctx context.Context, id string) error {
	if v := a.viewOf(ctx, id); v != nil {
		a.detach(v, true)
	}
	return nil
}

// Visible tells the host that the view's panel is shown or hidden. A panel that stays hidden for viewdata.HiddenPause has its view closed, as the reader's own close does and with nothing told:
// the upstream, and the watch of the hub that it holds, go with its last view. A reader that is shown again after that asks for a view again: the view that it held is not found.
func (a *GraphViewArm) Visible(ctx context.Context, id string, visible bool) error {
	v := a.viewOf(ctx, id)
	if v == nil {
		return graphViewNotFound()
	}
	if visible {
		if !v.hidden.Show() {
			return graphViewNotFound()
		}
		return nil
	}
	v.hidden.Hide(a.after, func() { a.detach(v, true) })
	return nil
}

// retire retires a reader whose access lapsed, with its view: it is told that it was denied, once, and what it was told stays no longer than that. The host closed the view, not the reader,
// so what is left to tell is still pulled.
func (a *GraphViewArm) retire(v *graphView) {
	v.terminal(forbiddenCode)
	a.detach(v, false)
}

// detach takes the view out of the arm and its upstream, which is closed with its last view, and gives back the place it took in its window. unsubscribe says that the reader closed the view.
func (a *GraphViewArm) detach(v *graphView, unsubscribe bool) {
	a.mu.Lock()
	if _, held := a.views[v.id]; !held {
		a.mu.Unlock()
		v.close(unsubscribe)
		return
	}
	delete(a.views, v.id)
	up := v.up
	last := up.detach(v)
	upstream := graphUpstreamKey{owner: v.owner, key: up.key}
	if last && a.upstreams[upstream] == up {
		delete(a.upstreams, upstream)
	}
	a.mu.Unlock()
	a.delivery.ReleaseView(v.owner)
	v.close(unsubscribe)
	if last {
		up.close()
	}
}

// connectionReady reads once more every view that follows links: a connection that is ready, the first time or again, or whose catalog is another, may hold what a resource of another is linked to, and no watch names it until an answer
// does. However many connections become ready while a view is being read, it is read once more.
func (a *GraphViewArm) connectionReady() {
	a.mu.Lock()
	var following []*graphUpstream
	for _, up := range a.upstreams {
		if !up.fixed && crossesLinks(up.read) {
			following = append(following, up)
		}
	}
	a.mu.Unlock()
	for _, up := range following {
		up.wake()
	}
}

// crossesLinks says that what a read answers can come from a connection that it does not name: the links of a resource, or of the resources of a list.
func crossesLinks(read graphRead) bool {
	switch r := read.(type) {
	case linkedRead:
		return followsLinks(r.request.Links)
	case neighbourhoodRead:
		return followsLinks(r.request.Links)
	}
	return false
}

// connectionRemoved ends every upstream that explicitly names the removed connection. A connection reached only through a link, or followed by a global info view, just changes the answer.
// Unpublish all the readers together so that a later connection with this ID cannot join the old watch. Only the final delivery still needs the upstream's readers, for admission.
func (a *GraphViewArm) connectionRemoved(plugin, connection string) {
	var ended []*graphUpstream
	a.mu.Lock()
	for key, up := range a.upstreams {
		if !up.namesConnection(plugin, connection) {
			continue
		}
		delete(a.upstreams, key)
		ended = append(ended, up)
		up.mu.Lock()
		for id, v := range up.views {
			delete(a.views, id)
			v.mu.Lock()
			// Withdraw any queued answer. Its sequence may never have reached the page, so the status starts a fresh generation.
			v.removed, v.begun = true, false
			v.revision++
			v.mu.Unlock()
		}
		up.mu.Unlock()
	}
	a.mu.Unlock()
	for _, up := range ended {
		up.close()
		for _, v := range up.views {
			a.delivery.ReleaseView(v.owner)
			v.hidden.Stop()
			a.delivery.Cancel(v)
			v.signal()
		}
	}
}

func (u *graphUpstream) namesConnection(plugin, connection string) bool {
	for _, target := range u.targets {
		if target.PluginID == plugin && target.Route.Connection == connection {
			return true
		}
	}
	changes, ok := u.read.(changesRead)
	return ok && slices.ContainsFunc(changes.request.Connections, func(c graphquery.WatchConnection) bool {
		return c.PluginID == plugin && c.Connection == connection
	})
}

// RetireOwner closes every view of a window that was retired, and keeps it from opening another: the delivery fences the window (Delivery.Retire), so that a view that was being opened is
// found by the check that follows its publication. Another window's upstream is not touched: no upstream is shared by two windows.
func (a *GraphViewArm) RetireOwner(owner string) {
	if owner == "" {
		return
	}
	a.delivery.Retire(owner)
	a.mu.Lock()
	delete(a.documents, owner)
	a.mu.Unlock()
	for _, v := range a.viewsOf(owner) {
		a.detach(v, false)
	}
}

// ViewsOf notes the views that an owner has now, and answers what closes each of them, as the page's own close does. A view that is opened later is not among them. Which document the window had last is kept, so
// that a late open of it evicts nothing.
func (a *GraphViewArm) ViewsOf(owner string) []func() {
	views := a.viewsOf(owner)
	closes := make([]func(), len(views))
	for i, v := range views {
		closes[i] = func() { a.detach(v, true) }
	}
	return closes
}

// viewsOf are the views that the owner holds now.
func (a *GraphViewArm) viewsOf(owner string) []*graphView {
	a.mu.Lock()
	defer a.mu.Unlock()
	var views []*graphView
	for _, v := range a.views {
		if v.owner == owner {
			views = append(views, v)
		}
	}
	return views
}

// ResyncOwner asks every view of the owner to be built again: the window was not told what they made while it could not be reached.
func (a *GraphViewArm) ResyncOwner(owner string) {
	for _, v := range a.viewsOf(owner) {
		v.resyncLater()
	}
}

// AnnounceOwner asks every view of the owner to tell its window its state again: what the budget of the window says of its views changed.
func (a *GraphViewArm) AnnounceOwner(owner string) {
	for _, v := range a.viewsOf(owner) {
		v.signal()
	}
}

// tap routes the nudges of the watch of the owner to tell, until the function it answers is called. A host with no registry of watch windows tells nobody, and its upstreams are read once.
func (a *GraphViewArm) tap(owner, token string, tell func(graphquery.Nudge)) func() {
	if a.taps == nil {
		return func() {}
	}
	return a.taps.tap(owner, token, tell)
}
