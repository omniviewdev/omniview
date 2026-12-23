package resource

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// How long a connection that could not be read is left before it is read again.
const checkCatalogRetry = 10 * time.Second

// checkConnection follows what the checks of one connected connection read. Its goroutine alone tells the engine of the
// connection, and its successor starts to after it has ended.
type checkConnection struct {
	host   *CheckHost
	key    ingestConnectionKey
	ctx    context.Context
	cancel context.CancelFunc
	poke   chan struct{}
	done   chan struct{}
	after  *checkConnection

	// retired is set, before anything else is done, once the connection stops.
	retired atomic.Bool
	// revision is the revision of the catalog last read.
	revision atomic.Pointer[string]

	// mu guards what follows. Nothing is called under it.
	mu       sync.Mutex
	observed *checks.Connection
	// followers holds one follower for each type read.
	followers map[string]*checkFollower
	// refused says why a targeted type is not followed.
	refused map[string]CheckCoverageReason
	// pending holds the types with a transition since the last badge wake.
	pending map[string]struct{}
}

func newCheckConnection(h *CheckHost, key ingestConnectionKey, after *checkConnection) *checkConnection {
	ctx, cancel := context.WithCancel(h.ctx)
	return &checkConnection{
		host: h, key: key, ctx: ctx, cancel: cancel, poke: make(chan struct{}, 1), done: make(chan struct{}), after: after,
		retired: atomic.Bool{}, revision: atomic.Pointer[string]{}, mu: sync.Mutex{}, observed: nil,
		followers: make(map[string]*checkFollower), refused: nil, pending: nil,
	}
}

func (c *checkConnection) wake() {
	select {
	case c.poke <- struct{}{}:
	default:
	}
}

func (c *checkConnection) run() {
	h := c.host
	defer h.work.Done()
	defer func() {
		h.mu.Lock()
		if h.ending[c.key] == c {
			delete(h.ending, c.key)
		}
		h.mu.Unlock()
		close(c.done)
	}()
	if c.after != nil {
		// The predecessor is cancelled, and tells the engine it has ended before this one says it began.
		<-c.after.done
		c.after = nil
	}
	defer c.release()
	for c.ctx.Err() == nil {
		var retry <-chan time.Time
		if c.reconcile() {
			retry = h.clock.After(checkCatalogRetry)
		}
		select {
		case <-c.ctx.Done():
			return
		case <-c.poke:
		case <-retry:
		}
	}
}

// release ends the followers and withdraws the connection from the engine.
func (c *checkConnection) release() {
	c.mu.Lock()
	observed := c.observed
	followers := c.followers
	c.observed, c.followers, c.refused, c.pending = nil, make(map[string]*checkFollower), nil, nil
	c.mu.Unlock()
	for _, f := range followers {
		f.stop()
	}
	if observed == nil {
		return
	}
	h := c.host
	h.engine.Forget(observed.ID)
	h.feed.undescribe(*observed)
	h.mu.Lock()
	delete(h.ids, observed.ID)
	h.mu.Unlock()
	h.findingsChanged(c.key)
}

// drop ends the followers and keeps what the engine holds, which it marks stale.
func (c *checkConnection) drop() {
	c.mu.Lock()
	followers := c.followers
	c.followers = make(map[string]*checkFollower)
	observed := c.observed
	c.mu.Unlock()
	for typ, f := range followers {
		f.stop()
		c.host.feed.reset(*observed, typ)
	}
}

// reconcile brings what is followed of the connection in line with the settings, the packs and the catalog of now. It
// reports whether it has to be tried again on its own.
func (c *checkConnection) reconcile() bool {
	h := c.host
	if !h.enabled(c.key) {
		c.release()
		return false
	}
	route := resourcev2.AccessRoute{Connection: c.key.connection}
	_, catalog, err := h.ctrl.routeCatalog(invocation.HostContext(c.ctx), c.key.pluginID, route)
	if err != nil {
		if c.ctx.Err() != nil {
			return false
		}
		h.log.Warnw(c.ctx, "checks could not read the catalog of a connection", "pluginID", c.key.pluginID, "connection_id", c.key.connection, "errorClass", telemetryutil.ErrorClass(err))
		if checkRefused(err) {
			c.release()
		} else {
			c.drop()
		}
		return true
	}
	if catalog.Coverage.Kind != readCoverageComplete {
		c.drop()
		return true
	}
	connection := checkConnectionOf(c.key, catalog.Provider)
	c.mu.Lock()
	observed := c.observed
	c.mu.Unlock()
	if observed != nil && *observed != connection {
		c.release()
		observed = nil
	}
	seen := c.revision.Swap(&catalog.Revision)
	if seen != nil && *seen != catalog.Revision {
		c.drop()
	}
	declared := make(map[string]*eval.Facts, len(catalog.Types))
	for i := range catalog.Types {
		declared[catalog.Types[i].Type] = ingestDeclaredOf(catalog.Types[i])
	}
	changed := h.feed.describe(connection, declared)
	if observed == nil {
		h.mu.Lock()
		h.ids[connection.ID] = c.key
		h.mu.Unlock()
		c.mu.Lock()
		c.observed = &connection
		c.mu.Unlock()
		if observeErr := h.engine.Observe(connection); observeErr != nil {
			h.log.Warnw(c.ctx, "checks could not observe a connection", "pluginID", c.key.pluginID, "errorClass", telemetryutil.ErrorClass(observeErr))
			c.release()
			return false
		}
	} else {
		for _, typ := range changed {
			h.feed.redescribed(connection, typ)
		}
	}
	c.follow(connection, catalog)
	return false
}

// checkRefused says a connection is refused for good, so that nothing read of it before holds.
func checkRefused(err error) bool {
	switch resourcev2.ErrorCode(err) {
	case errorCodeForbidden, errorCodeDenied, unauthorizedCode, "GRANT_DENIED", scopeCodeUnsupported, errorCodeNotFound:
		return true
	}
	return false
}

// The engine partitions by ID alone. Length prefixes keep the namespaces
// separate even when a route contains the separators or the provider name.
func checkConnectionOf(key ingestConnectionKey, provider string) checks.Connection {
	id := fmt.Sprintf("%d:%s%d:%s%s", len(key.pluginID), key.pluginID, len(key.connection), key.connection, provider)
	return checks.Connection{ID: id, Provider: provider}
}

// checkFollowable is the one place that says whether a type can be followed for checks: it has a default representation
// and one source of updates, whose scope is what is read.
func checkFollowable(descriptor resourcev2.ResourceType) (resourcev2.ReadTarget, bool) {
	capability, advertised := ingestCapabilityOf(descriptor, resourcev2.OperationSourceUpdates)
	target := resourcev2.ReadTarget{Route: resourcev2.AccessRoute{Connection: ""}, Provider: "", Authority: "", Type: descriptor.Type, Scope: capability.Scope, Representation: descriptor.DefaultRepresentation}
	return target, advertised == 1 && descriptor.DefaultRepresentation != "" && descriptor.Type != ""
}

// checkWanted is a type that the checks of a connection read, and how it was asked for.
type checkWanted struct {
	descriptor resourcev2.ResourceType
	exact      bool
}

// wanted lists the types the checks read of a catalog, those a check names exactly first, each part by name. A
// sensitive type is read only when a check names it exactly.
func (c *checkConnection) wanted(connection checks.Connection, catalog resourcev2.Catalog) []checkWanted {
	patterns := c.host.feed.patterns(connection)
	var out []checkWanted
	for i := range catalog.Types {
		descriptor := catalog.Types[i]
		exact := slices.Contains(patterns, descriptor.Type)
		matched := exact || slices.ContainsFunc(patterns, func(pattern string) bool { return checkPatternMatches(pattern, descriptor.Type) })
		sensitive := descriptor.History != nil && descriptor.History.Sensitive
		if matched && (!sensitive || exact) {
			out = append(out, checkWanted{descriptor: descriptor, exact: exact})
		}
	}
	slices.SortFunc(out, func(a, b checkWanted) int {
		if a.exact != b.exact {
			if a.exact {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.descriptor.Type, b.descriptor.Type)
	})
	return out
}

func checkPatternMatches(pattern, typ string) bool {
	return pattern == "*" || pattern == typ || (strings.HasSuffix(pattern, "/*") && strings.HasPrefix(typ, strings.TrimSuffix(pattern, "*")))
}

// follow starts a follower for each type that is wanted and has none that runs, and ends those no longer wanted.
func (c *checkConnection) follow(connection checks.Connection, catalog resourcev2.Catalog) {
	wanted := c.wanted(connection, catalog)
	keep := make(map[string]bool, len(wanted))
	for i := range wanted {
		keep[wanted[i].descriptor.Type] = true
	}
	var gone []*checkFollower
	c.mu.Lock()
	for typ, f := range c.followers {
		if !keep[typ] || f.parked() {
			gone = append(gone, f)
			delete(c.followers, typ)
		}
	}
	c.mu.Unlock()
	for _, f := range gone {
		f.stop()
		if !keep[f.typ] {
			c.host.feed.reset(connection, f.typ)
		}
	}
	refused := make(map[string]CheckCoverageReason)
	for i := range wanted {
		descriptor := wanted[i].descriptor
		c.mu.Lock()
		_, running := c.followers[descriptor.Type]
		c.mu.Unlock()
		if running {
			continue
		}
		target, followable := checkFollowable(descriptor)
		if !followable {
			refused[descriptor.Type] = CheckCoverageUnsupported
			continue
		}
		f := newCheckFollower(c, connection, catalog.Revision, descriptor, target)
		interest, err := f.open()
		if err != nil {
			f.cancel()
			if reason := checkCoverageOf(err); reason != "" {
				refused[descriptor.Type] = reason
			} else {
				// The catalog changed under the plan.
				c.wake()
			}
			continue
		}
		c.mu.Lock()
		c.followers[descriptor.Type] = f
		c.mu.Unlock()
		go f.run(interest)
	}
	c.mu.Lock()
	c.refused = refused
	c.mu.Unlock()
}
