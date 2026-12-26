package viewdata

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The read arm answers a read binding with the output of a read action, and keeps it current by what the action follows (the SDK's Descriptor.Follows and MinIntervalMs): it runs the action
// once when the first reader of a binding attaches, and again only when something the action follows changes, when a reader asks for a refresh, or when the plugin's own description of the
// action changed under the run. It runs nothing on a timer: a timer exists only while a run is owed and the interval since the last run has not passed, and it ends with the run it waits for.
//
// WHO RUNS IT. Every binding has one upstream for each key (the audience of the reader and the digest of the binding), whatever the number of readers: it runs the action once for all of them,
// under a principal of its own that the host issues for the audience and that no window ends, so that the first reader to leave does not end what the others read. A reader is admitted with its
// own principal at attach, on every publication of an answer and again, by the delivery, when an event of its view leaves: a reader that the host refuses is retired alone, told that it was
// denied, and the upstream stays for the others. The one exception is an action that follows types: see WHO FOLLOWS.
//
// WHAT IT RUNS. Only a read action: its effect is read, it is finite, and it asks no confirmation. A binding never prompts, so an action that asks something is refused as unsupported, with
// the field named, as are a write, a destructive action and a stream. The action's descriptor is pinned to the run: a plugin that changes its description between the check and the run
// is read again and checked again, and never run on the strength of the description that was checked.
//
// WHAT IT FOLLOWS. The SDK validates the shape of a follow declaration and leaves two checks to the host, which the arm makes when a reader opens the binding: each followed type is a type of
// the connection's catalog, and a type that is followed in the scope that a target names declares the dimension it is named by. What the action follows is then watched: the target's own
// record through one read interest of the host (Follows.Self), and the followed types through one watch of the graph hub narrowed to the scope that the declaration names
// (Follows.Types, graphquery.WatchConnection.Scope). Each follow tells the upstream that a run is owed, and nothing else.
//
// WHO FOLLOWS. The hub lets only the host and a person's own native window follow the source of a population that the history does not record: it asks the caller of the watch, and no
// reader can answer for another. The watch of a followed type is therefore the opening window's own, with the principal and the transport's stamp of the call that opened the upstream (kept
// past that call, as the graph arm keeps them), and the hub says whether that window may follow. A window that may not (the page of a browser, a session of the audit gateway) is told
// that the type is not followed, as it is for a type that nothing records. Since the answer is about one window and not about the audience, an upstream that follows types is one window's:
// two windows that open one binding each have an upstream, and so each run the action, and the readers of one window share theirs. An upstream that follows no types, or the record of
// its own target, is shared by the audience as said above. The window's slots, the share of its distinct bindings and its retirement are the same either way.
//
// WHAT IT COSTS A WINDOW. Every view takes one of the window's slots at the moment it is made, joiners included, and gives it back when the view is removed from the arm, whatever removes it: the
// page's close, a denial, the window's retirement, a view whose open was left behind. The slots are the delivery's, shared by every arm (Delivery.TakeView): a window holds [MaxWindowViews] views
// of all its sources together, and a window that was retired holds none and opens none. A window's distinct bindings of one plugin are bounded as well ([MaxReadUpstreamsOwner]), for each
// window alone. A plugin also has a limit of 64 upstreams across all windows. Joining an existing upstream does not take another place in that limit.
//
// WHEN IT RUNS. One run is in flight and one is owed. A change that comes while a run is in flight, or inside the interval, makes one run that starts when both are over. The interval
// is the action's own, from 250 ms to 10 minutes and one second by default, and it floors the runs that a followed change causes: the first run and the run that a refresh asks for start at
// once, and a refresh is served by a run that began less than [ReadRefreshInterval] ago, as a refresh of a source session is.
//
// WHAT IT TELLS. An answer is told to the readers when it differs from the one they hold, compared by the bytes of its canonical JSON: an equal answer tells them nothing, and a different one is
// never held back. Its state is the one that [StateOfRun] maps, told when it changes. A failed run keeps the last answer unless the target is gone.

const (
	// MaxReadAnswerBytes bounds the answer of one run: the output of the action as JSON. A run that gives more fails, with RESOURCE_LIMIT, and the binding keeps the answer it held. The bound
	// keeps one answer inside the batch that a window is told (BatchBytes), with the room that its state and its neighbours need.
	MaxReadAnswerBytes = 1 << 20
	// ReadRefreshInterval applies to all requests for refresh, including after failed runs.
	ReadRefreshInterval = 5 * time.Second
	// MaxReadUpstreamsOwner bounds a window's distinct bindings of one plugin, including shared ones.
	MaxReadUpstreamsOwner  = 16
	maxReadUpstreamsPlugin = 64

	// readRunOperation is the operation of running an action, as the action hub admits it. A reader is admitted for it on the action's target: what the binding tells a reader is the
	// output of a run that the reader may make.
	readRunOperation  = "resource.Action"
	codeResetRequired = "RESET_REQUIRED"
	codeResourceLimit = "RESOURCE_LIMIT"
	readBindingLimit  = "Read binding limit reached."
	resetClosed       = "closed"
)

// ReadHost is what the read arm asks of the host: the action hub, the connection's catalog, the issue of principals and the means to follow a change. Every call is made for a caller whose
// context carries its principal, and the host admits it.
type ReadHost interface {
	// Actions lists the descriptors of the actions that the route offers for the type, or, for an empty type, those of the connection (an empty route, of the plugin).
	Actions(ctx context.Context, plugin string, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error)
	// Catalog is the catalog of the connection's types, as the caller may read it.
	Catalog(ctx context.Context, plugin string, route resourcev2.AccessRoute) (resourcev2.Catalog, error)
	// Admit asks whether the caller of ctx may do the operation on the action's target, and answers the context of the admitted call.
	Admit(ctx context.Context, operation, plugin string, request resourcev2.ActionRequest) (context.Context, error)
	// CheckRead resolves the reader's exact target, pinned descriptor and input as for a unary run, without dispatching.
	CheckRead(ctx context.Context, plugin string, request resourcev2.ActionRequest) error
	// Upstream issues the principal that an upstream of the audience runs under, admitted for running the action, and answers a context that carries it. The audience is that of the caller of
	// ctx, which is admitted already. It is no window's principal: it lasts as long as the upstream does.
	Upstream(ctx context.Context, audience access.Audience, plugin string, request resourcev2.ActionRequest) (context.Context, error)
	// AuditRead records a shared upstream starting or ending, never an individual run.
	AuditRead(ctx context.Context, record ReadAudit)
	// Run runs the action once, for the principal of ctx, through the action hub's unary lane.
	Run(ctx context.Context, plugin string, request resourcev2.ActionRequest) (resourcev2.Value, error)
	// FollowRecord follows the record that a reference names, for the principal of ctx. changed(nil) is called, with no lock held, when the record has a new revision, appears or is gone, and
	// changed(err) when the follow ended for another reason than its stop, after which it calls nothing. It is held until stop is called, which waits for the call that runs.
	FollowRecord(ctx context.Context, follow FollowRecord, changed func(error)) (stop func(), err error)
	// FollowChanges follows what the changes name, for the principal of ctx, through one watch of the graph hub: see [FollowChanges] for how changed is called. The hub asks that principal, and the
	// transport's stamp of ctx, whether it may follow the source of a population that the history does not record, and the host adds nothing to the answer.
	FollowChanges(ctx context.Context, changes graphquery.WatchChanges, changed func(error)) (stop func(), err error)
}

// ReadAudit identifies the audience and original opener of a read upstream. It deliberately
// carries neither the request nor the answer, nor a digest derived from their contents.
type ReadAudit struct {
	Audience   access.Audience
	Window     string
	Plugin     string
	Connection string
	Action     string
	Started    bool
}

type readShare struct {
	owner  string
	plugin string
}

// FollowRecord names the record that an instance action follows: the record of its own target.
type FollowRecord struct {
	Plugin    string
	Route     resourcev2.AccessRoute
	Reference resourcev2.ResourceReference
}

// ReadArm is the arm of the data plane that reads the bindings of the source read.
type ReadArm struct {
	host     ReadHost
	delivery *Delivery
	now      func() time.Time
	after    func(time.Duration, func()) func() bool

	// mu guards the upstreams, the views and the windows' shares of them. The lock order is the arm's, then an upstream's, which guards its views' state, then the delivery's slots, which guard
	// nothing else. None is held across a call of the host, of a queue of the delivery or of a follower.
	mu      sync.Mutex
	groups  map[Key]*readGroup
	plugins map[string]int
	views   map[string]*readView
	shares  map[readShare]map[Key]int
}

var _ Arm = (*ReadArm)(nil)

// ReadOption says how an arm differs from the host's: a test of what is run when moves the clock, as the host never does.
type ReadOption func(*ReadArm)

// WithReadClock sets the time that the arm reads, and the way it waits on it.
func WithReadClock(now func() time.Time, afterFunc func(time.Duration, func()) func() bool) ReadOption {
	return func(a *ReadArm) { a.now, a.after = now, afterFunc }
}

// NewReadArm makes the arm over the host, telling the windows through the delivery that every arm gives its events to.
func NewReadArm(host ReadHost, delivery *Delivery, options ...ReadOption) *ReadArm {
	a := &ReadArm{
		host: host, delivery: delivery, now: time.Now, after: AfterFunc,
		mu: sync.Mutex{}, groups: make(map[Key]*readGroup), plugins: make(map[string]int),
		views: make(map[string]*readView), shares: make(map[readShare]map[Key]int),
	}
	for _, option := range options {
		option(a)
	}
	return a
}

// Sources are the sources that the arm reads.
func (*ReadArm) Sources() []Source { return []Source{SourceRead} }

// requestOf is the request that runs the binding's action. Open pins it to the reader's discovery.
func requestOf(b ReadBinding) resourcev2.ActionRequest {
	var request resourcev2.ActionRequest
	request.Route, request.TypeTarget, request.Action, request.Input = b.Target.Route, b.Target.TypeTarget, b.Action, b.paramsOrNull()
	if b.Target.Reference != nil {
		request.Reference = *b.Target.Reference
	}
	return request
}

// A binding has either one shared upstream (window "") or one per window. Keep the
// generation through outstanding opens, even if the last view leaves: a discovery
// made before a change of mode cannot put the old partition back.
type readGroup struct {
	opening    int
	generation uint64
	windowed   bool
	byWindow   map[string]*readUpstream
}

// upstreamKey names an upstream of the arm: the key of the binding, and the window that reads it when the upstream follows types (see WHO FOLLOWS). Every other upstream names no window.
type upstreamKey struct {
	key    Key
	window string
}

// readOpen is what an open has settled before it asks for a view: who asked, the key of the binding for that audience, the upstream that it names, and the request that runs the action, pinned to
// the description that the caller found and what the action follows.
type readOpen struct {
	binding    ReadBinding
	upstream   upstreamKey
	generation uint64
	audience   access.Audience
	opener     invocation.Request
	request    resourcev2.ActionRequest
	plan       followPlan
}

// Open opens a view of a read binding. The caller is admitted for running the action, with its own principal, and finds the action itself: a binding that names an action that its target does
// not offer, or one that is not a finite read without a question, is refused, with the field named. It joins the upstream of its key when there is one, and otherwise makes it.
func (a *ReadArm) Open(ctx context.Context, binding Binding, reader Reader) (Opened, error) {
	admitted, open, err := a.admitOpen(ctx, binding, reader)
	if err != nil {
		return Opened{}, err
	}
	defer a.endOpen(open.upstream.key)
	for {
		if err = a.pinOpen(admitted, &open); err != nil {
			return Opened{}, err
		}
		opened, attachErr := a.attach(admitted, &open)
		if !errors.Is(attachErr, errModeChanged) {
			return opened, attachErr
		}
		a.mu.Lock()
		open.generation = a.groups[open.upstream.key].generation
		a.mu.Unlock()
	}
}

func (a *ReadArm) endOpen(key Key) {
	a.mu.Lock()
	defer a.mu.Unlock()
	g := a.groups[key]
	g.opening--
	if g.opening == 0 && len(g.byWindow) == 0 {
		delete(a.groups, key)
	}
}

// admitOpen admits a person's window for the action's target before consulting the binding's group.
func (a *ReadArm) admitOpen(ctx context.Context, binding Binding, reader Reader) (context.Context, readOpen, error) {
	var open readOpen
	b, ok := binding.(ReadBinding)
	if !ok {
		return ctx, open, refuseUnsupported(memberSource, "is not a source that the read arm reads")
	}
	if reader.TargetID != "" || reader.ExpectedProvider != nil || reader.ExpectedAuthority != nil {
		return ctx, open, resourcev2.NewError(codeInvalid, "A read binding holds no resolved target: leave \"targetId\", \"expectedProvider\" and \"expectedAuthority\" out of the request.")
	}
	request := requestOf(b)
	admitted, err := a.host.Admit(ctx, readRunOperation, b.Plugin, request)
	if err != nil {
		return ctx, open, err
	}
	opener, ok := invocation.FromContext(admitted)
	audience := access.AudienceOf(opener.Principal())
	if !ok || audience.Class() != access.ClassPerson {
		return ctx, open, resourcev2.NewError(codeForbidden, "Read bindings are not opened for this caller.")
	}
	// A window that was retired opens nothing, and the host is asked nothing more for it.
	if a.delivery.Retired(opener.Principal().Owner()) {
		return ctx, open, viewFailure(errNoView)
	}
	key, err := KeyOf(audience, b, graphquery.DetailTrimmed)
	if err != nil {
		return ctx, open, err
	}
	open.binding, open.audience, open.opener, open.request = b, audience, opener, request
	open.upstream.key = key
	a.mu.Lock()
	g := a.groups[key]
	if g == nil {
		g = new(readGroup)
		a.groups[key] = g
	}
	g.opening++
	open.generation = g.generation
	a.mu.Unlock()
	return admitted, open, nil
}

// pinOpen discovers and checks the request as this reader. A concurrent change of
// sharing mode requires a fresh check, not just a different lookup key.
func (a *ReadArm) pinOpen(ctx context.Context, open *readOpen) error {
	desc, err := a.discover(ctx, open.binding)
	if err != nil {
		return err
	}
	open.request.ExpectedDescriptor = &desc
	if err = a.host.CheckRead(ctx, open.binding.Plugin, open.request); err != nil {
		return err
	}
	open.plan, err = a.planFollows(ctx, open.binding, desc)
	if err != nil {
		return err
	}
	open.upstream.window = ""
	if open.plan.types != nil {
		open.upstream.window = open.opener.Principal().Owner()
	}
	return nil
}

// attach gives the opener a view of the upstream of its key: it joins the upstream when there is one, and otherwise makes it and joins that.
func (a *ReadArm) attach(ctx context.Context, open *readOpen) (Opened, error) {
	for {
		joined, joinErr := a.join(ctx, open)
		switch {
		case joinErr == nil:
			return a.settle(ctx, joined)
		case !errors.Is(joinErr, errNoUpstream):
			return Opened{}, joinErr
		}
		// There is no upstream of the key: one is made under a principal of its own, with no lock held, and registered unless another call registered one meanwhile.
		issued, issueErr := a.host.Upstream(ctx, open.audience, open.binding.Plugin, open.request)
		if issueErr != nil {
			return Opened{}, issueErr
		}
		candidate := a.newUpstream(issued, ctx, open.upstream, open.binding, open.request, open.plan)
		first, registerErr := a.register(ctx, candidate, open)
		if registerErr == nil {
			return a.settle(ctx, first)
		}
		candidate.cancel()
		if !errors.Is(registerErr, errUpstreamTaken) {
			return Opened{}, registerErr
		}
	}
}

// settle says whether the window still wants the view that its open made, and closes the view when it does not. The open waited on the host (the action, its target and the principal of the upstream)
// with no lock held, and the window may have been retired, or the call that asked may have ended, in the meantime: the view is then removed with nothing told, which gives the window's slot back
// and stops an upstream that nobody else reads before it ever runs, and the open is answered as an absent view is.
func (a *ReadArm) settle(ctx context.Context, v *readView) (Opened, error) {
	if a.delivery.Retired(v.owner) || ctx.Err() != nil || v.detached.Load() {
		a.detach(v, detachRetired)
		return Opened{}, viewFailure(errNoView)
	}
	// Registration does not make its caller responsible for starting the run:
	// a joiner may settle first, or be the only reader that settles at all.
	v.up.begin()
	return openedOf(v), nil
}

// openedOf is what opening answers for a view of an upstream.
func openedOf(v *readView) Opened {
	var opened Opened
	opened.ViewID, opened.Mode, opened.PullCursor = v.id, v.up.mode(), v.cursors.Current
	return opened
}

// discover finds the action that the binding names among the descriptors that its target offers the caller, and refuses it unless it is a finite read that asks no confirmation. What the
// caller may discover is what the host says: the caller's own principal asks.
func (a *ReadArm) discover(ctx context.Context, b ReadBinding) (sdkaction.Descriptor, error) {
	typ := ""
	switch {
	case b.Target.Reference != nil:
		typ = b.Target.Reference.Address.Type
	case b.Target.TypeTarget != nil:
		typ = b.Target.TypeTarget.Type
	}
	catalog, err := a.host.Actions(ctx, b.Plugin, b.Target.Route, typ)
	if err != nil {
		return sdkaction.Descriptor{}, err
	}
	i := slices.IndexFunc(catalog, func(d sdkaction.Descriptor) bool { return d.ID == b.Action && d.Scope == b.Target.Scope() })
	if i < 0 {
		return sdkaction.Descriptor{}, resourcev2.NewError(codeNotFound, "Binding field \"action\" names no action that its target offers.")
	}
	desc := catalog[i].Clone()
	switch {
	case desc.Effect != sdkaction.EffectRead:
		return sdkaction.Descriptor{}, refuseUnsupported("action", "names an action that is not a read")
	case desc.Streaming:
		return sdkaction.Descriptor{}, refuseUnsupported("action", "names a streaming action")
	case desc.Confirmation != nil:
		return sdkaction.Descriptor{}, refuseUnsupported("action", "names an action that asks for confirmation")
	}
	return desc, nil
}

// followPlan is what an upstream follows: the record of an instance action's own target, and the types of a connection in a scope.
type followPlan struct {
	record *FollowRecord
	types  *graphquery.WatchChanges
}

func (p followPlan) any() bool { return p.record != nil || p.types != nil }

// planFollows says what the action follows, and makes the checks that the SDK leaves to the host: each followed type is a type of the connection's catalog, and for a scope that the target
// names, each declares the dimension. The scope of a followed change is the whole connection for everywhere, the scope of the target for target (an instance's own scope, or the scope
// of a type target), and, for named, the scope whose dimension has the id of the target as its value.
func (a *ReadArm) planFollows(ctx context.Context, b ReadBinding, desc sdkaction.Descriptor) (followPlan, error) {
	var plan followPlan
	follows := desc.Follows
	if follows == nil {
		return plan, nil
	}
	if follows.Self {
		if b.Target.Reference == nil {
			return plan, refuseUnsupported("action", "follows its own record, and its target names none")
		}
		plan.record = &FollowRecord{Plugin: b.Plugin, Route: b.Target.Route, Reference: *b.Target.Reference}
	}
	if len(follows.Types) == 0 {
		return plan, nil
	}
	catalog, err := a.host.Catalog(ctx, b.Plugin, b.Target.Route)
	if err != nil {
		return followPlan{}, err
	}
	for _, typ := range follows.Types {
		i := slices.IndexFunc(catalog.Types, func(t resourcev2.ResourceType) bool { return t.Type == typ })
		if i < 0 {
			return followPlan{}, refuseUnsupported("action", "follows a type that the connection does not have")
		}
		if follows.Where == sdkaction.FollowNamed && !slices.ContainsFunc(catalog.Types[i].QueryDimensions, func(d resourcev2.Dimension) bool { return d.Name == follows.Dimension }) {
			return followPlan{}, refuseUnsupported("action", "follows a type that does not have the dimension it is named by")
		}
	}
	var scope resourcev2.QueryScope
	switch follows.Where {
	case sdkaction.FollowTarget:
		scope = scopeOfTarget(b.Target)
	case sdkaction.FollowNamed:
		if b.Target.Reference == nil {
			return followPlan{}, refuseUnsupported("action", "follows the scope that its target names, and its target names no resource")
		}
		scope = resourcev2.QueryScope{{Dimension: follows.Dimension, Match: resourcev2.ScopeOneOf, Values: &[]string{b.Target.Reference.Address.ID}}}
	case sdkaction.FollowEverywhere:
	}
	plan.types = &graphquery.WatchChanges{
		Connections: []graphquery.WatchConnection{{PluginID: b.Plugin, Connection: b.Target.Route.Connection, Types: slices.Clone(follows.Types), Scope: scope}},
		Root:        nil,
	}
	return plan, nil
}

// scopeOfTarget is the scope that an action's target is in: the identity of an instance, the query scope of a type target, and none for the connection.
func scopeOfTarget(target ActionTarget) resourcev2.QueryScope {
	switch {
	case target.TypeTarget != nil:
		return slices.Clone(target.TypeTarget.Scope)
	case target.Reference != nil:
		scope := make(resourcev2.QueryScope, len(target.Reference.Address.Scope))
		for i, entry := range target.Reference.Address.Scope {
			scope[i] = resourcev2.ScopeConstraint{Dimension: entry.Dimension, Match: resourcev2.ScopeOneOf, Values: &[]string{entry.Value}}
		}
		return scope
	}
	return nil
}

// newUpstream makes the upstream that id names, with the context it runs under and nothing yet attached. It runs nothing until a view is attached and begin is called. The upstream of a window
// follows types as that window: opener is the context of the call that opens it, from which the upstream keeps what the hub asks of a window that follows a source (its principal and the
// transport's stamp), and nothing of the call's end.
func (a *ReadArm) newUpstream(issued, opener context.Context, id upstreamKey, b ReadBinding, request resourcev2.ActionRequest, plan followPlan) *readUpstream {
	ctx, cancel := context.WithCancel(context.WithoutCancel(issued))
	u := new(readUpstream)
	u.arm, u.id, u.key, u.plugin, u.binding, u.ctx, u.cancel = a, id, id.key, b.Plugin, b, ctx, cancel
	u.followCtx = ctx
	if id.window != "" {
		var endFollow context.CancelFunc
		u.followCtx, endFollow = context.WithCancel(context.WithoutCancel(opener))
		u.cancel = func() {
			cancel()
			endFollow()
		}
	}
	u.request, u.interval, u.plan, u.views = request, request.ExpectedDescriptor.MinInterval(), plan, make(map[string]*readView)
	return u
}

func (a *ReadArm) newView(ctx context.Context, u *readUpstream, opener invocation.Request) *readView {
	v := new(readView)
	v.up, v.id, v.owner, v.opener, v.ctx = u, uuid.NewString(), opener.Principal().Owner(), opener, ctx
	v.cursors, v.wake, v.revision = Cursors{Current: rand.Text(), Next: ""}, make(chan struct{}, 1), 1
	v.hidden = new(Hidden)
	return v
}

// admitLocked refuses a caller that holds as many distinct bindings of the plugin as a window may. It changes nothing. The window's slot (a retired window holds none, and a window holds as many views as
// it may) is the last thing that can refuse the caller, and is taken where the view is made: see [ReadArm.join] and [ReadArm.register].
func (a *ReadArm) admitLocked(owner, plugin string, key Key) error {
	// Joining costs the same as opening. Only this window's bindings count.
	share := a.shares[readShare{owner: owner, plugin: plugin}]
	if share[key] == 0 && len(share) >= MaxReadUpstreamsOwner {
		return apperror.Busy(resourcev2.NewError(codeResourceLimit, readBindingLimit))
	}
	return nil
}

// join checks the binding's sharing mode before looking up the window. Otherwise
// a change of mode would miss the very upstream whose readers need to reopen.
func (a *ReadArm) join(ctx context.Context, open *readOpen) (*readView, error) {
	id, opener := open.upstream, open.opener
	a.mu.Lock()
	if err := a.admitLocked(opener.Principal().Owner(), open.binding.Plugin, id.key); err != nil {
		a.mu.Unlock()
		return nil, err
	}
	g := a.groups[id.key]
	if g.generation != open.generation {
		a.mu.Unlock()
		return nil, errModeChanged
	}
	if windowed := id.window != ""; g.generation == 0 || g.windowed != windowed {
		open.generation++
		a.switchModeLocked(id.key, g, windowed)
		return nil, errNoUpstream
	}
	defer a.mu.Unlock()
	u := g.byWindow[id.window]
	if u == nil {
		return nil, errNoUpstream
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	// The slot is taken last, before anything below changes: a call that is refused leaves the upstream as it found it, and no slot behind.
	if err := a.delivery.TakeView(opener.Principal().Owner()); err != nil {
		return nil, err
	}
	// The joiner already passed CheckRead for this pin. A changed descriptor
	// invalidates the previous answer even for an action without a follow.
	if !sameDescriptor(*u.request.ExpectedDescriptor, *open.request.ExpectedDescriptor) {
		u.repinLocked(open.request, open.plan)
		if !u.lastStart.IsZero() {
			u.oweLocked(false)
		}
	}
	return a.addLocked(ctx, u, opener, open.binding), nil
}

var (
	// errModeChanged asks an opener overtaken by a change of mode to discover again.
	errModeChanged = errors.New("read follow mode changed")
	// errNoUpstream says that the key has no upstream, and errUpstreamTaken that another call registered one first: neither reaches a caller.
	errNoUpstream    = errors.New("no read upstream")
	errUpstreamTaken = errors.New("read upstream taken")
)

// register makes the candidate the upstream of its key with the caller's view. It says errUpstreamTaken when another upstream of the key was registered first.
func (a *ReadArm) register(ctx context.Context, u *readUpstream, open *readOpen) (*readView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	opener := open.opener
	if err := a.admitLocked(opener.Principal().Owner(), u.plugin, u.key); err != nil {
		return nil, err
	}
	g := a.groups[u.key]
	if g.generation != open.generation {
		return nil, errModeChanged
	}
	if g.byWindow[u.id.window] != nil {
		return nil, errUpstreamTaken
	}
	if a.plugins[u.plugin] >= maxReadUpstreamsPlugin {
		return nil, apperror.Busy(resourcev2.NewError(codeResourceLimit, readBindingLimit))
	}
	if err := a.delivery.TakeView(opener.Principal().Owner()); err != nil {
		return nil, err
	}
	u.openingWindow = opener.Principal().Owner()
	g.byWindow[u.id.window] = u
	a.plugins[u.plugin]++
	u.mu.Lock()
	defer u.mu.Unlock()
	return a.addLocked(ctx, u, opener, u.binding), nil
}

// addLocked adds a view of the caller to the upstream and starts the worker that tells its window. The arm's lock and the upstream's are held, and the window's slot is held: the caller took it,
// and the view gives it back when it is removed (detachForPin).
func (a *ReadArm) addLocked(ctx context.Context, u *readUpstream, opener invocation.Request, binding ReadBinding) *readView {
	v := a.newView(ctx, u, opener)
	v.binding = binding
	u.views[v.id] = v
	a.views[v.id] = v
	share := readShare{owner: v.owner, plugin: u.plugin}
	if a.shares[share] == nil {
		a.shares[share] = make(map[Key]int)
	}
	a.shares[share][u.key]++
	go v.run()
	return v
}

// Sync tells the view's window its snapshot again, once the upstream holds an answer or a failure to tell.
func (a *ReadArm) Sync(ctx context.Context, id string) error {
	v, err := a.viewOf(ctx, id, OperationSync)
	if err != nil {
		return viewFailure(err)
	}
	return v.sync()
}

// Refresh reads the upstream of the view again, once for every reader of it and at most once in [ReadRefreshInterval].
func (a *ReadArm) Refresh(ctx context.Context, id string) error {
	v, err := a.viewOf(ctx, id, OperationRefresh)
	if err != nil {
		return viewFailure(err)
	}
	v.up.refresh()
	return nil
}

// Visible tells the host that the view's panel is shown or hidden. A panel that stays hidden for [HiddenPause] has its view closed as the reader's own close does, with nothing told: the
// upstream, and the follows and the action that it runs, go with its last view. A reader that is shown again after that asks for a view again: the view that it held is not found.
func (a *ReadArm) Visible(ctx context.Context, id string, visible bool) error {
	v, err := a.viewOf(ctx, id, OperationVisible)
	if err != nil {
		return viewFailure(err)
	}
	if visible {
		if !v.hidden.Show() {
			return viewFailure(errNoView)
		}
		return nil
	}
	v.hidden.Hide(a.after, func() { a.detach(v, detachClosed) })
	return nil
}

// Close closes the view. A view that is not the caller's, or does not exist, is no error and no effect.
func (a *ReadArm) Close(ctx context.Context, id string) error {
	v, err := a.viewOf(ctx, id, OperationClose)
	if errors.Is(err, errNoView) {
		return nil
	}
	if err != nil {
		return err
	}
	a.detach(v, detachClosed)
	return nil
}

// errNoView says that the id is no view of the caller's: it was never one, or it is another window's. Both answer the same.
var errNoView = errors.New("no such view")

// viewFailure is what a call that asks about a view answers: an id that is no view of the caller's is not found, as it is for every arm. An open that was left behind is told the same.
func viewFailure(err error) error {
	if errors.Is(err, errNoView) {
		return resourcev2.NewError(codeNotFound, "Source view not found.")
	}
	return err
}

// viewOf finds the view of the caller and admits the operation on the action's target. A foreign view is no view: it reveals no more than an absent id, even to a caller that the host would
// refuse the operation.
func (a *ReadArm) viewOf(ctx context.Context, id, operation string) (*readView, error) {
	a.mu.Lock()
	v := a.views[id]
	a.mu.Unlock()
	if v == nil || !v.opener.OwnedBy(ctx) {
		return nil, errNoView
	}
	if _, err := a.host.Admit(ctx, operation, v.up.plugin, v.up.requestOf()); err != nil {
		return nil, err
	}
	return v, nil
}

// RetireOwner closes the views of an owner whose window is gone, and keeps it from opening another. Nothing is told to a window that is gone. The window is fenced in the delivery first, as the
// coordinator does before it sweeps any arm: an open that is waiting on the host finds the window retired when it asks for its slot, or, when it already holds one, is closed by the sweep or by
// the open itself (settle).
func (a *ReadArm) RetireOwner(owner string) {
	a.delivery.Retire(owner)
	a.detachOwner(owner, detachRetired)
}

// CloseOwner closes every view of an owner whose page is over while its window stays, as the page's own close of each does: the next page of the window opens its own.
func (a *ReadArm) CloseOwner(owner string) { a.detachOwner(owner, detachClosed) }

func (a *ReadArm) detachOwner(owner string, kind detachKind) {
	a.mu.Lock()
	var gone []*readView
	for _, v := range a.views {
		if v.owner == owner {
			gone = append(gone, v)
		}
	}
	a.mu.Unlock()
	for _, v := range gone {
		a.detach(v, kind)
	}
}

// ResyncOwner asks every view of the owner that was told a snapshot to tell it again: the window was not told what they made while it could not be reached. A view that was never asked for its
// snapshot has nothing the window missed.
func (a *ReadArm) ResyncOwner(owner string) {
	a.mu.Lock()
	var views []*readView
	for _, v := range a.views {
		if v.owner == owner {
			views = append(views, v)
		}
	}
	a.mu.Unlock()
	for _, v := range views {
		v.resync()
	}
}

// How a view was detached from its upstream.
type detachKind int

const (
	// detachClosed is the close of the page that holds the view: it asked, and is told nothing.
	detachClosed detachKind = iota
	// detachRetired is the close of a view whose window is gone: nothing is told.
	detachRetired
	// detachDenied is the retirement of a reader whose access lapsed: it is told that it was denied, and that the view closed.
	detachDenied
	// detachReset closes a view that must reopen under a different sharing mode.
	detachReset
)

// detach takes the view out of its upstream, and closes the upstream when it was the last reader. Nothing but this view is touched: a reader that is refused, or closes, leaves the others
// to their upstream.
func (a *ReadArm) detach(v *readView, kind detachKind) {
	a.detachForPin(v, kind, nil)
}

// A check that lost a race with another descriptor change cannot retire a reader for the new pin.
func (a *ReadArm) detachForPin(v *readView, kind detachKind, pin *sdkaction.Descriptor) {
	u := v.up
	a.mu.Lock()
	u.mu.Lock()
	if v.closed || pin != nil && pin != u.request.ExpectedDescriptor {
		u.mu.Unlock()
		a.mu.Unlock()
		return
	}
	a.removeViewLocked(v, kind)
	last := len(u.views) == 0
	if last {
		g := a.groups[u.key]
		delete(g.byWindow, u.id.window)
		if len(g.byWindow) == 0 && g.opening == 0 {
			delete(a.groups, u.key)
		}
		a.releaseUpstreamLocked(u)
	}
	u.mu.Unlock()
	a.mu.Unlock()
	if kind != detachRetired {
		a.delivery.Cancel(v)
	}
	v.signal()
	if last {
		u.stop()
	}
}

// switchModeLocked ends all partitions of the previous mode together, including
// other windows' watches. It consumes the arm lock and stops follows outside it.
func (a *ReadArm) switchModeLocked(key Key, g *readGroup, windowed bool) {
	old := g.byWindow
	if g.opening == 0 {
		delete(a.groups, key)
	} else {
		g.byWindow = make(map[string]*readUpstream)
	}
	g.windowed = windowed
	g.generation++
	var closed []*readView
	for _, u := range old {
		u.mu.Lock()
		for _, v := range u.views {
			a.removeViewLocked(v, detachReset)
			closed = append(closed, v)
		}
		a.releaseUpstreamLocked(u)
		u.mu.Unlock()
	}
	a.mu.Unlock()
	for _, v := range closed {
		a.delivery.Cancel(v)
		v.signal()
	}
	for _, u := range old {
		u.stop()
	}
}

func (a *ReadArm) releaseUpstreamLocked(u *readUpstream) {
	u.closing = true
	if a.plugins[u.plugin]--; a.plugins[u.plugin] == 0 {
		delete(a.plugins, u.plugin)
	}
}

// removeViewLocked releases a view's slots under the arm and upstream locks.
func (a *ReadArm) removeViewLocked(v *readView, kind detachKind) {
	u := v.up
	v.closed, v.revision = true, v.revision+1
	v.unsubscribed = kind == detachClosed
	v.denied = kind == detachDenied
	v.finished = kind != detachDenied && kind != detachReset
	v.detached.Store(true)
	// The pause of the reader's panel ends with its view, on every path that detaches it.
	v.hidden.Stop()
	delete(u.views, v.id)
	delete(a.views, v.id)
	// The view is removed from the arm here and nowhere else, once: the slot it took goes back with it.
	a.delivery.ReleaseView(v.owner)
	share := readShare{owner: v.owner, plugin: u.plugin}
	held := a.shares[share]
	if held[u.key]--; held[u.key] == 0 {
		delete(held, u.key)
		if len(held) == 0 {
			delete(a.shares, share)
		}
	}
}

// runFailureCode is the code of the error of a run. What the plugin wrote with it is never read.
func runFailureCode(err error) string {
	if code := resourcev2.ErrorCode(err); code != "" {
		return code
	}
	return apperror.ForResource(err, "").Code
}
