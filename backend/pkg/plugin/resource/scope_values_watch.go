package resource

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/telemetry"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Live scope values (SC1, S5). A window that shows the control of a scope dimension asks the host to watch it (WatchScopeValues). The plugin's side
// (resourcev2.ScopeValuesWatcher) says THAT the values changed, never what they are, and the host passes that on as one event, EventScopeValuesChanged, which
// carries no values either: the window reads ScopeValues again, with its admission and its limits. The event is sent as connection/status is, to every window,
// and a window hears it for the keys it asked about: a window that has no interest has no listener.
//
// ONE WATCH for each plugin, connection and dimension, however many windows ask. Each interest has an id of its own, so a let go ends only the interest it
// names (the window's, in the plugin it names). The watch ends with its last interest, and a window's interests end with the window's realm scope
// (RetireSourceOwner), as its sources do. The watch belongs to no window's call: it runs as the host.
//
// THE LOOP (run). Each pass admits as the host, prepares the call as ScopeValues does (the generation, the route's catalog with the dimension declared, the
// catalog's revision pinned) and opens the plugin's watch, which blocks until it ends. The plugin's callback only marks that it was called; the loop's own
// goroutine then checks that the generation and the connection's configuration the watch was opened on are still current and emits. A signal that finds
// them gone ends the pass instead, which opens again with the catalog pinned anew. So does the generation retiring, which cancels the plugin's call: the pass
// ends at once and does not wait for a call that ignores its context (relayScopeValuesWatch says what is left of one). Whether the watch's own end was the
// host's is decided by the loop's context and never by the error: the plugin's error for a stopped connection is its own CANCELLED, which is no
// context.Canceled over the wire.
// How a watch ends decides what comes next:
//   - A refusal that waiting does not change (UNSUPPORTED, a permission refusal, INVALID_REQUEST, which a stopped connection answers in a moment): nothing is
//     told and nothing is asked again on a timer. The watch waits until something may have changed it: another interest, the connection starting, or the
//     generation that refused it ending.
//   - RESET_REQUIRED: the revision it was opened with is stale. The loop pins the catalog again and opens it at once; a second in a row, within the same outage,
//     is any other end.
//   - Any other end, and a nil return while an interest holds it: the windows are told once for the outage (a signal may have been lost) and the watch is opened
//     again after a wait that grows from one second to fifteen. The wait is the injected clock. A reopened watch says when it is live, which tells the windows
//     again, so a window reads after a reopen. An outage is over only when a watch that was live stayed open as long as the longest wait, counted from its first
//     signal that was told to where the plugin's call returned (the injected clock again), and not from before its opening, which may have been slow, nor to when the host
//     got round to the end, which a consumer of the events that is slow can put long after: one that ends sooner is the outage going on, whatever it said, so a plugin that
//     signals and ends over and over is waited out longer and longer and told once, and a reset after a signal is pinned again once, not for ever.
//
// Crash recovery is never called from here: whether a plugin is dead is for its connection and its lifecycle to say.

// maxScopeValuesInterestsPerOwner bounds what one window can ask the host to watch: a window shows the controls of one connection at a time.
const maxScopeValuesInterestsPerOwner = 16

// The waits before a watch that ended is opened again, by the number of waits since it last signalled.
const (
	scopeValuesReopenQuick   = time.Second
	scopeValuesReopenSlow    = 5 * time.Second
	scopeValuesReopenSlowest = 15 * time.Second
)

// The classes of the plugin's error the loop tells apart (the SDK's reviewed vocabulary).
const (
	scopeCodeUnsupported          = "UNSUPPORTED"
	scopeCodeInvalidRequest       = "INVALID_REQUEST"
	scopeCodeForbidden            = "FORBIDDEN"
	scopeCodeUnauthorized         = "UNAUTHORIZED"
	scopeCodePermissionDenied     = "PERMISSION_DENIED"
	scopeCodeConnectionNotStarted = "CONNECTION_NOT_STARTED"
	scopeCodeResetRequired        = "RESET_REQUIRED"
	scopeCodeNotFound             = "NOT_FOUND"
	scopeCodeResourceLimit        = "RESOURCE_LIMIT"
)

// scopeValuesReopenWait is the wait before a watch that ended is opened again: one second, then five, then fifteen for as long as it keeps ending.
func scopeValuesReopenWait(waits int) time.Duration {
	switch waits {
	case 0:
		return scopeValuesReopenQuick
	case 1:
		return scopeValuesReopenSlow
	default:
		return scopeValuesReopenSlowest
	}
}

// scopeValuesRefused is whether the plugin's answer is a refusal that waiting does not change.
func scopeValuesRefused(code string) bool {
	switch code {
	case scopeCodeUnsupported, scopeCodeInvalidRequest, scopeCodeForbidden, scopeCodeUnauthorized, scopeCodePermissionDenied, scopeCodeConnectionNotStarted:
		return true
	default:
		return false
	}
}

// ScopeValuesChangedPayload is what EventScopeValuesChanged carries: which values changed, never the values.
type ScopeValuesChangedPayload struct {
	PluginID     string `json:"pluginID"`
	ConnectionID string `json:"connectionID"`
	Dimension    string `json:"dimension"`
}

type scopeValuesKey struct {
	pluginID  string
	route     resourcev2.AccessRoute
	dimension string
}

type scopeValuesWatch struct {
	key    scopeValuesKey
	cancel context.CancelFunc
	// wake holds one mark when something happened that may let a watch the plugin refused open: another interest, the connection starting. A pass clears it
	// before it opens, so a mark is only of what happened while the pass ran.
	wake chan struct{}
	// done closes when the watch's loop has ended.
	done chan struct{}
	// refs is the number of interests that hold the watch. Guarded by the registry's mutex.
	refs int
}

// poke leaves the mark, if it is not there already.
func (watch *scopeValuesWatch) poke() {
	select {
	case watch.wake <- struct{}{}:
	default:
	}
}

// waitForChange waits for what may let a refused watch open: a mark, or the end of the generation that refused it. It answers false when the watch's own
// context ended first.
func (watch *scopeValuesWatch) waitForChange(ctx context.Context, generation *pluginState) bool {
	select {
	case <-watch.wake:
		return true
	case <-generation.ctx.Done():
		return true
	case <-ctx.Done():
		return false
	}
}

type scopeValuesInterest struct {
	id    string
	owner string
	watch *scopeValuesWatch
}

type scopeValuesWatches struct {
	ctrl *controller
	// after is the clock of a reopen, and now the clock of how long a pass lived: a test gives them ones it moves.
	after func(time.Duration) <-chan time.Time
	now   func() time.Time

	mu        sync.Mutex
	watches   map[scopeValuesKey]*scopeValuesWatch
	interests map[string]*scopeValuesInterest
	// retired holds the owners whose scope the realm retired: a call of theirs that was still running cannot take an interest afterwards, as for sources.
	retired map[string]struct{}
}

func newScopeValuesWatches(c *controller) *scopeValuesWatches {
	return &scopeValuesWatches{
		ctrl:      c,
		after:     time.After,
		now:       time.Now,
		mu:        sync.Mutex{},
		watches:   make(map[scopeValuesKey]*scopeValuesWatch),
		interests: make(map[string]*scopeValuesInterest),
		retired:   make(map[string]struct{}),
	}
}

// acquire takes an interest of owner in the key. It opens the key's watch when no other interest holds it, and wakes it when one does: the interest was
// admitted a moment ago, which a watch the plugin refused may be glad of.
func (w *scopeValuesWatches) acquire(owner string, key scopeValuesKey) (*scopeValuesInterest, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, retired := w.retired[owner]; retired {
		return nil, resourcev2.NewError(scopeCodeNotFound, "Scope values owner retired.")
	}
	held := 0
	for _, interest := range w.interests {
		if interest.owner == owner {
			held++
		}
	}
	if held >= maxScopeValuesInterestsPerOwner {
		return nil, resourcev2.NewError(scopeCodeResourceLimit, "Scope values interest limit reached.")
	}
	watch := w.watches[key]
	if watch == nil {
		ctx, cancel := context.WithCancel(invocation.HostContext(context.Background()))
		watch = &scopeValuesWatch{key: key, cancel: cancel, wake: make(chan struct{}, 1), done: make(chan struct{}), refs: 0}
		w.watches[key] = watch
		go w.run(ctx, watch)
	} else {
		watch.poke()
	}
	watch.refs++
	interest := &scopeValuesInterest{id: uuid.NewString(), owner: owner, watch: watch}
	w.interests[interest.id] = interest
	return interest, nil
}

func (w *scopeValuesWatches) find(id string) *scopeValuesInterest {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.interests[id]
}

func (w *scopeValuesWatches) release(interest *scopeValuesInterest) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.releaseLocked(interest)
}

// releaseLocked ends an interest, once, and the watch with its last one. Caller holds w.mu. Cancelling only signals: nothing is joined under the lock.
func (w *scopeValuesWatches) releaseLocked(interest *scopeValuesInterest) {
	if w.interests[interest.id] != interest {
		return
	}
	delete(w.interests, interest.id)
	watch := interest.watch
	if watch.refs--; watch.refs == 0 {
		delete(w.watches, watch.key)
		watch.cancel()
	}
}

// retireOwner ends every interest of an owner whose realm scope is gone, and keeps it from taking another.
func (w *scopeValuesWatches) retireOwner(owner string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.retired[owner] = struct{}{}
	w.closeOwnerLocked(owner)
}

// closeOwner ends the interests of an owner whose page is over: the next page of its window takes its own.
func (w *scopeValuesWatches) closeOwner(owner string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closeOwnerLocked(owner)
}

func (w *scopeValuesWatches) closeOwnerLocked(owner string) {
	for _, interest := range w.interests {
		if interest.owner == owner {
			w.releaseLocked(interest)
		}
	}
}

// stopAll ends every interest and so every watch.
func (w *scopeValuesWatches) stopAll() {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, interest := range w.interests {
		w.releaseLocked(interest)
	}
}

// connectionReady wakes the watches of a connection that has started: one the plugin refused because the connection was not started opens again now.
func (w *scopeValuesWatches) connectionReady(pluginID, connectionID string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for key, watch := range w.watches {
		if key.pluginID == pluginID && key.route.Connection == connectionID {
			watch.poke()
		}
	}
}

// scopeValuesOutage is what a watch that keeps ending remembers since it last stayed live: the waits it made, whether it used the one stale pin it is allowed,
// and whether the windows were told of the outage.
type scopeValuesOutage struct {
	waits    int
	repinned bool
	told     bool
}

// run keeps the key's watch open for as long as ctx lives, which is as long as an interest holds the watch.
func (w *scopeValuesWatches) run(ctx context.Context, watch *scopeValuesWatch) {
	defer close(watch.done)
	outage := scopeValuesOutage{waits: 0, repinned: false, told: false}
	for {
		// A mark left before this pass says nothing of what the pass is about to find out.
		select {
		case <-watch.wake:
		default:
		}
		generation, liveFor, err := w.ctrl.openScopeValuesWatch(ctx, watch.key, w.now)
		if ctx.Err() != nil {
			return
		}
		if liveFor >= scopeValuesReopenSlowest {
			outage = scopeValuesOutage{waits: 0, repinned: false, told: false}
		}
		if !w.settle(ctx, watch, generation, err, &outage) {
			return
		}
	}
}

// settle does what the end of a pass says, waiting as it says, and answers false when the watch's own context ended meanwhile.
func (w *scopeValuesWatches) settle(ctx context.Context, watch *scopeValuesWatch, generation *pluginState, err error, outage *scopeValuesOutage) bool {
	code := resourcev2.ErrorCode(err)
	switch {
	case scopeValuesRefused(code) && generation != nil:
		return watch.waitForChange(ctx, generation)
	case code == scopeCodeResetRequired && !outage.repinned:
		outage.repinned = true
		return true
	}
	c, key := w.ctrl, watch.key
	if !outage.told {
		outage.told = true
		c.logger.Warnw(ctx, "scope values watch ended", "pluginID", key.pluginID, "connection_id", key.route.Connection, "dimension", key.dimension, "errorClass", telemetryutil.ErrorClass(err))
		telemetry.RecordPluginStreamEvent(ctx, key.pluginID, "watch", "closed_error")
		c.emitScopeValuesChanged(key)
	}
	select {
	case <-w.after(scopeValuesReopenWait(outage.waits)):
	case <-ctx.Done():
		return false
	}
	outage.waits++
	telemetry.RecordPluginStreamEvent(ctx, key.pluginID, "watch", "reconnect")
	return true
}

// scopeValuesTarget is what an admission of a watch of a dimension of a connection names: the same target the read of its values (ScopeValues) is admitted with.
func scopeValuesTarget(pluginID string, route resourcev2.AccessRoute, dimension string) invocation.Target {
	return invocation.Target{Provider: pluginID, Connection: route.Connection, ResourceType: "", Object: "", Action: "", Scope: map[string]string{"dimension": dimension}}
}

// declaresScopeDimension is whether a type of the catalog declares dimension as one it is queried by, which is what makes it one a plugin lists values for.
func declaresScopeDimension(catalog resourcev2.Catalog, dimension string) bool {
	for _, descriptor := range catalog.Types {
		for _, candidate := range descriptor.QueryDimensions {
			if candidate.Name == dimension {
				return true
			}
		}
	}
	return false
}

// prepareScopeValuesWatch does what ScopeValues does before it asks the provider (the generation, the route's catalog with the dimension declared and its
// revision pinned) and what only a watch needs: the plugin states the watch. That is asked of the features the plugin stated and never of the type, which a
// transport client has whatever the plugin behind it can do. The generation is answered whenever one was captured, error or not. The caller ends the operation
// with cleanup, which a watch holds for as long as it runs.
func (c *controller) prepareScopeValuesWatch(ctx context.Context, pluginID string, route resourcev2.AccessRoute, dimension string) (resourcev2.ScopeValuesWatcher, *pluginState, context.Context, func(), error) {
	provider, generation, ctx, cleanup, err := c.operationGeneration(ctx, pluginID, route)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	fail := func(err error) (resourcev2.ScopeValuesWatcher, *pluginState, context.Context, func(), error) {
		cleanup()
		return nil, generation, nil, nil, err
	}
	features, err := c.providerFeatures(ctx, pluginID, provider)
	if err != nil {
		return fail(err)
	}
	if !features.Has(resourcev2.FeatureScopeValuesWatch) {
		return fail(resourcev2.NewError(scopeCodeUnsupported, "Scope value watching is not supported."))
	}
	watcher, ok := provider.(resourcev2.ScopeValuesWatcher)
	if !ok {
		return fail(resourcev2.NewError(scopeCodeInvalidRequest, "Provider advertised an unavailable scope values watch."))
	}
	_, catalog, err := c.routeCatalog(ctx, pluginID, route)
	if err != nil {
		return fail(err)
	}
	if !declaresScopeDimension(catalog, dimension) {
		return fail(resourcev2.NewError(scopeCodeUnsupported, "Scope discovery dimension is not declared on this route."))
	}
	return watcher, generation, resourcev2.WithCatalogRevision(ctx, catalog.Revision), cleanup, nil
}

// scopeWatchEnd is how a call of the plugin's watch ended, and when: the time is read where the call returns, and not where the pass gets round to the end, which a consumer of the windows' events that is slow can put long after.
type scopeWatchEnd struct {
	err error
	at  time.Time
}

// scopeValuesLiveFor is how long a watch that was live from since (the zero time when it never was) had been live at until.
func scopeValuesLiveFor(since, until time.Time) time.Duration {
	if since.IsZero() {
		return 0
	}
	return until.Sub(since)
}

// openScopeValuesWatch opens the plugin's watch and relays its signals until it ends. It answers the generation the watch was opened on (when it was) and how long the watch was live: from the first signal that was told (the time, by now, when it
// arrived) to its end, which is where the plugin's call returned when it was the call that ended (zero when no signal was told).
func (c *controller) openScopeValuesWatch(ctx context.Context, key scopeValuesKey, now func() time.Time) (*pluginState, time.Duration, error) {
	admitted, err := c.admit(ctx, "resource.WatchScopeValues", scopeValuesTarget(key.pluginID, key.route, key.dimension))
	if err != nil {
		return nil, 0, err
	}
	watcher, generation, opened, cleanup, err := c.prepareScopeValuesWatch(admitted, key.pluginID, key.route, key.dimension)
	if err != nil {
		return generation, 0, err
	}
	defer cleanup()
	// The plugin's callback never blocks, whatever goroutine it runs on: it leaves one mark, and a signal that finds a mark is the same signal.
	signalled := make(chan struct{}, 1)
	changed := func() {
		select {
		case signalled <- struct{}{}:
		default:
		}
	}
	// This channel has room for the call's end, so the goroutine that runs the call ends when the call returns, however late, even if the pass is gone by then (relayScopeValuesWatch).
	ended := make(chan scopeWatchEnd, 1)
	go func() {
		callErr := watcher.WatchScopeValues(opened, key.route, key.dimension, changed)
		ended <- scopeWatchEnd{err: callErr, at: now()}
	}()
	liveFor, err := c.relayScopeValuesWatch(ctx, opened, key, generation, now, signalled, ended)
	return generation, liveFor, err
}

// relayScopeValuesWatch tells the windows of the signals of an open watch until its pass ends, and answers how long the watch was live and why the pass ended: the plugin's call returned (endScopeValuesPass), a signal found the pass stale, the
// generation retired, or the loop's own context ended.
//
// A generation that retires ends the pass whether or not the plugin's call returns: opened is the context the call was given, which the host cancels then, and the pass does not wait for a plugin that ignores it and says nothing, which would keep the
// watch from opening again on the generation that took the place (a signal is the only other thing that finds the generation gone). The call that is left is the plugin's alone, as one already is when the last interest lets go (ctx), and it is
// bounded by it: one goroutine for each pass that ended without it, which ends when the call returns, however late, and holds nothing of the host's. What it signals or ends with then is left in the channels of the pass that is gone, which nobody
// reads, so it reaches no pass after it. When both contexts ended, opened ends with ctx: run looks at ctx first, so that closing the last interest still stops the loop and does not open the watch again.
func (c *controller) relayScopeValuesWatch(ctx, opened context.Context, key scopeValuesKey, generation *pluginState, now func() time.Time, signalled <-chan struct{}, ended <-chan scopeWatchEnd) (time.Duration, error) {
	var liveSince time.Time
	for {
		select {
		case <-signalled:
			if staleErr := c.tellScopeValuesSignal(opened, key, generation, now, &liveSince); staleErr != nil {
				return scopeValuesLiveFor(liveSince, now()), staleErr
			}
		case end := <-ended:
			return c.endScopeValuesPass(opened, key, generation, now, &liveSince, signalled, end)
		case <-opened.Done():
			return scopeValuesLiveFor(liveSince, now()), opened.Err()
		case <-ctx.Done():
			// The loop ends with its context and does not look at how long the watch was live.
			return 0, ctx.Err()
		}
	}
}

// endScopeValuesPass ends a pass because the plugin's call returned. The plugin calls changed before its watch returns, so a change it signalled just before it ended is pending here, and a select that finds both ready may take the end first. The change is
// told before the end is handled, through the same checks as any signal: after an outage that was told already nothing else tells the windows, and one that was never told of it reads it only when a picker opens.
func (c *controller) endScopeValuesPass(opened context.Context, key scopeValuesKey, generation *pluginState, now func() time.Time, liveSince *time.Time, signalled <-chan struct{}, end scopeWatchEnd) (time.Duration, error) {
	select {
	case <-signalled:
		if staleErr := c.tellScopeValuesSignal(opened, key, generation, now, liveSince); staleErr != nil {
			return scopeValuesLiveFor(*liveSince, end.at), staleErr
		}
	default:
	}
	return scopeValuesLiveFor(*liveSince, end.at), end.err
}

// tellScopeValuesSignal is a signal the plugin gave: the windows are told unless the pass is not current any more (deliverScopeValuesChanged), and the first signal told is when the watch showed it was live, which is left in
// liveSince. The time is read before the windows are told: whoever sees the event sees a watch that is already live.
func (c *controller) tellScopeValuesSignal(opened context.Context, key scopeValuesKey, generation *pluginState, now func() time.Time, liveSince *time.Time) error {
	at := now()
	if err := c.deliverScopeValuesChanged(opened, key, generation); err != nil {
		return err
	}
	if liveSince.IsZero() {
		*liveSince = at
	}
	return nil
}

// deliverScopeValuesChanged tells the windows that the values changed, unless the watch is not current any more: its generation is gone or its connection's
// configuration moved on. What a stale watch says is of what is no more, so it says nothing, and the error ends its pass.
func (c *controller) deliverScopeValuesChanged(ctx context.Context, key scopeValuesKey, generation *pluginState) error {
	if err := c.currentGeneration(ctx, key.pluginID, generation); err != nil {
		return err
	}
	c.emitScopeValuesChanged(key)
	return nil
}

func (c *controller) emitScopeValuesChanged(key scopeValuesKey) {
	if emitter := c.emitter; emitter != nil {
		emitter.Emit(EventScopeValuesChanged, ScopeValuesChangedPayload{PluginID: key.pluginID, ConnectionID: key.route.Connection, Dimension: key.dimension})
	}
}

// WatchScopeValues takes the window's interest in the values of a dimension of a connection and answers its id. It asks what ScopeValues asks before it asks the plugin, so
// what ScopeValues would refuse is refused here: a plugin that states no watch, a dimension the route does not declare, a connection that is not started.
func (c *controller) WatchScopeValues(ctx context.Context, pluginID string, route resourcev2.AccessRoute, dimension string) (_ string, retErr error) {
	ctx, end := h3StartOperation(
		ctx,
		"resource.WatchScopeValues",
		attribute.String("plugin_id", pluginID),
		telemetryutil.ConnectionID(route.Connection),
	)
	defer end(&retErr)
	ctx, err := c.admit(ctx, "resource.WatchScopeValues", scopeValuesTarget(pluginID, route, dimension))
	if err != nil {
		return "", err
	}
	// An interest taken is let go when the call ends in an error, which the call's own context can be (finishResource below).
	var interest *scopeValuesInterest
	defer func() {
		if retErr != nil && interest != nil {
			c.scopeWatches.release(interest)
		}
	}()
	defer finishResource(ctx, &retErr)
	_, _, _, cleanup, err := c.prepareScopeValuesWatch(ctx, pluginID, route, dimension)
	if err != nil {
		return "", err
	}
	cleanup()
	request, _ := invocation.FromContext(ctx)
	interest, err = c.scopeWatches.acquire(request.Principal().Owner(), scopeValuesKey{pluginID: pluginID, route: route, dimension: dimension})
	if err != nil {
		return "", err
	}
	return interest.id, nil
}

// CloseScopeValuesWatch lets go of an interest. An id that is none, another plugin's, or another window's, is no error and no effect, as for a source view. It is admitted as closeView is: against the interest's own target, and before the
// owner is compared, so a policy that refuses that target refuses the let go whoever asks (the realm allows every window), and the ids are random UUIDs.
//
//nolint:nonamedreturns // Deferred span completion observes the returned error.
func (c *controller) CloseScopeValuesWatch(ctx context.Context, pluginID, watchID string) (retErr error) {
	ctx, end := h3StartOperation(ctx, "resource.CloseScopeValuesWatch", attribute.String("plugin_id", pluginID))
	defer end(&retErr)
	interest := c.scopeWatches.find(watchID)
	if interest == nil || interest.watch.key.pluginID != pluginID {
		return nil
	}
	key := interest.watch.key
	ctx, err := c.admit(ctx, "resource.CloseScopeValuesWatch", scopeValuesTarget(key.pluginID, key.route, key.dimension))
	if err != nil {
		return err
	}
	defer finishResource(ctx, &retErr)
	if request, _ := invocation.FromContext(ctx); request.Principal().Owner() == interest.owner {
		c.scopeWatches.release(interest)
	}
	return nil
}
