package resource

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/telemetryutil"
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
// goroutine then checks that the generation the watch was opened on is still the current one and emits. How a watch ends decides what comes next:
//   - UNSUPPORTED: the plugin cannot watch it in that generation. Nobody is told and nothing waits on the clock: the loop waits for that generation to end and
//     asks the next one.
//   - RESET_REQUIRED: the revision it was opened with is stale. The loop pins the catalog again and opens it at once; a second in a row, with no signal between,
//     is any other end.
//   - Any other end, and a nil return while an interest holds it: the windows are told once for the outage (a signal may have been lost) and the watch is opened
//     again after a wait that grows from one second to fifteen. The wait is the injected clock. A watch that signalled is a new beginning.
//
// Crash recovery is never called from here: whether a plugin is dead is for its connection and its lifecycle to say.

// maxScopeValuesInterestsPerOwner bounds what one window can ask the host to watch: a window shows the controls of one connection at a time.
const maxScopeValuesInterestsPerOwner = 16

// scopeValuesReopenBackoff is the wait before a watch that ended is opened again, by the number of waits since it last signalled. The last is kept.
var scopeValuesReopenBackoff = []time.Duration{time.Second, 5 * time.Second, 15 * time.Second}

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
	// done closes when the watch's loop has ended.
	done chan struct{}
	// refs is the number of interests that hold the watch. Guarded by the registry's mutex.
	refs int
}

type scopeValuesInterest struct {
	id    string
	owner string
	watch *scopeValuesWatch
}

type scopeValuesWatches struct {
	ctrl *controller
	// after is the clock of a reopen: a test gives it one it fires.
	after func(time.Duration) <-chan time.Time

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
		watches:   make(map[scopeValuesKey]*scopeValuesWatch),
		interests: make(map[string]*scopeValuesInterest),
		retired:   make(map[string]struct{}),
	}
}

// acquire takes an interest of owner in the key, and opens the key's watch when no other interest holds it.
func (w *scopeValuesWatches) acquire(owner string, key scopeValuesKey) (*scopeValuesInterest, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, retired := w.retired[owner]; retired {
		return nil, resourcev2.NewError("NOT_FOUND", "Scope values owner retired.")
	}
	held := 0
	for _, interest := range w.interests {
		if interest.owner == owner {
			held++
		}
	}
	if held >= maxScopeValuesInterestsPerOwner {
		return nil, resourcev2.NewError("RESOURCE_LIMIT", "Scope values interest limit reached.")
	}
	watch := w.watches[key]
	if watch == nil {
		ctx, cancel := context.WithCancel(invocation.HostContext(context.Background()))
		watch = &scopeValuesWatch{key: key, cancel: cancel, done: make(chan struct{})}
		w.watches[key] = watch
		go w.run(ctx, watch)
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

// run keeps the key's watch open for as long as ctx lives, which is as long as an interest holds the watch.
func (w *scopeValuesWatches) run(ctx context.Context, watch *scopeValuesWatch) {
	defer close(watch.done)
	c, key := w.ctrl, watch.key
	var waits int
	var repinned, told bool
	for {
		generation, live, err := c.openScopeValuesWatch(ctx, key)
		if ctx.Err() != nil {
			return
		}
		if live {
			waits, repinned, told = 0, false, false
		}
		switch resourcev2.ErrorCode(err) {
		case "UNSUPPORTED":
			if generation != nil {
				select {
				case <-generation.ctx.Done():
				case <-ctx.Done():
					return
				}
				continue
			}
		case "RESET_REQUIRED":
			if !repinned {
				repinned = true
				continue
			}
		}
		if !told {
			told = true
			c.logger.Warnw(ctx, "scope values watch ended", "pluginID", key.pluginID, "connectionID", key.route.Connection, "dimension", key.dimension, "errorClass", telemetryutil.ErrorClass(err))
			telemetry.RecordPluginStreamEvent(ctx, key.pluginID, "watch", "closed_error")
			c.emitScopeValuesChanged(key)
		}
		select {
		case <-w.after(scopeValuesReopenBackoff[min(waits, len(scopeValuesReopenBackoff)-1)]):
		case <-ctx.Done():
			return
		}
		waits++
		telemetry.RecordPluginStreamEvent(ctx, key.pluginID, "watch", "reconnect")
	}
}

// scopeValuesTarget is what an admission of a watch of a dimension of a connection names: the same target the read of its values (ScopeValues) is admitted with.
func scopeValuesTarget(pluginID string, route resourcev2.AccessRoute, dimension string) invocation.Target {
	return invocation.Target{Provider: pluginID, Connection: route.Connection, Scope: map[string]string{"dimension": dimension}}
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
		return fail(resourcev2.NewError("UNSUPPORTED", "Scope value watching is not supported."))
	}
	watcher, ok := provider.(resourcev2.ScopeValuesWatcher)
	if !ok {
		return fail(resourcev2.NewError("INVALID_REQUEST", "Provider advertised an unavailable scope values watch."))
	}
	_, catalog, err := c.routeCatalog(ctx, pluginID, route)
	if err != nil {
		return fail(err)
	}
	if !declaresScopeDimension(catalog, dimension) {
		return fail(resourcev2.NewError("UNSUPPORTED", "Scope discovery dimension is not declared on this route."))
	}
	return watcher, generation, resourcev2.WithCatalogRevision(ctx, catalog.Revision), cleanup, nil
}

// openScopeValuesWatch opens the plugin's watch and relays its signals until it ends. live is whether it signalled; generation is the one it was opened on.
func (c *controller) openScopeValuesWatch(ctx context.Context, key scopeValuesKey) (generation *pluginState, live bool, err error) {
	admitted, err := c.admit(ctx, "resource.WatchScopeValues", scopeValuesTarget(key.pluginID, key.route, key.dimension))
	if err != nil {
		return nil, false, err
	}
	watcher, generation, opened, cleanup, err := c.prepareScopeValuesWatch(admitted, key.pluginID, key.route, key.dimension)
	if err != nil {
		return generation, false, err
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
	ended := make(chan error, 1)
	go func() { ended <- watcher.WatchScopeValues(opened, key.route, key.dimension, changed) }()
	for {
		select {
		case <-signalled:
			live = true
			c.deliverScopeValuesChanged(opened, key, generation)
		case err = <-ended:
			return generation, live, err
		case <-ctx.Done():
			return generation, live, ctx.Err()
		}
	}
}

// deliverScopeValuesChanged tells the windows that the values changed, unless the watch's generation is gone, or its connection's configuration moved on:
// what a retired watch says is of what is no more.
func (c *controller) deliverScopeValuesChanged(ctx context.Context, key scopeValuesKey, generation *pluginState) {
	if c.currentGeneration(ctx, key.pluginID, generation) != nil {
		return
	}
	c.emitScopeValuesChanged(key)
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
		attribute.String("connection_id", route.Connection),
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

// CloseScopeValuesWatch lets go of an interest. An id that is none, another plugin's, or another window's, is no error and no effect, as for a source view.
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
