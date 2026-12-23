package resource

import (
	"context"
	"errors"
	"time"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	// maxRouteBindings is the most bindings one generation of a plugin keeps: one for each connection that is read. A generation that
	// holds this many keeps no more: the read that would have added one is answered all the same, and the next builds it again.
	maxRouteBindings = 1024
	// routeBindingTimeout is how long the one fetch of a catalog may take that every read waiting for a binding shares. The fetch
	// goes on when the read that began it is given up, so that the reads that come after it do not fail with it.
	routeBindingTimeout = 10 * time.Second
	// routeBindingAttempts is how many times a read takes the binding of a route when the connection changes under it. A binding
	// that was taken before a change is not used after it, and a read that cannot get one that is current is refused.
	routeBindingAttempts = 3
)

// errRouteBindingChanged says that the catalog of a connection was observed to change while a binding was being taken, so that what was
// read may not be what the plugin says now: the binding is not kept, and is taken again.
var errRouteBindingChanged = errors.New("the catalog of the connection changed while its binding was taken")

// routeBinding is what the catalog of one route says about the resources of the graph history, taken from the plugin once and
// used for every resource of every read after it, while nothing it rests on has changed: the provider of the route, and for each
// type the authority the host assigns it and the dimensions of its identity. A reference is checked against the catalog and the
// authority of its route, which are the same for all the resources of a route: the plugin is asked for the catalog of the route,
// and never about a resource.
//
// A binding is current while the generation of the plugin that gave it is the one that runs, the plugin is not changing the
// connection, the epoch of the connection is the one it was read in, the host has observed no other native client for the
// connection, and the count of the changes of the connection's catalog revision that the host has observed is the one the binding
// was verified at (a revision is a hash of the content, so a catalog can return to an earlier one, and only a count tells that it
// went away). A new generation, a change of the connection's configuration, a replaced native client and a catalog of another
// revision seen by any operation on the route each end the binding. So does a source of the connection that stops following its
// type: a plugin that replaces its native client ends the sessions that followed the old one, and the next read takes the binding
// again, from the plugin, which is when the host sees the new client. A read uses a binding only when it found it current while it
// was reading: one it found in the generation, or one a fetch it waited for returned, and a binding that is not current then is taken
// again. A fetch during which the catalog was observed to change more than the fetch itself changed it is not kept either.
//
// What a read of the history may reach does not rest on a binding: a population is reached only while the connection's own sources
// observe it, and a source observes only while its session lives. A change of what the plugin says that nothing of the host
// observes, not an operation, not a session, not a source, is not seen until something does; a binding that is behind the plugin
// can leave a type out of a read, or name it with the authority it had, and never reach a population that is not observed.
type routeBinding struct {
	// generation is the generation of the plugin the catalog was read from, epoch the epoch of the connection then, active the
	// catalog binding of the native client it was read from, revision the revision of the catalog, and changes the count of the
	// changes of the revision that the host had observed when the binding was verified.
	generation *pluginState
	epoch      uint64
	active     string
	revision   string
	changes    uint64
	provider   string
	types      map[string]boundType
}

// boundType is what a route's catalog says of one type: the authority of the references of the type, and the dimensions its
// identity is made of.
type boundType struct {
	authority string
	identity  []resourcev2.Dimension
}

// currentIn reports whether the binding is what the generation holds for the connection now. The caller holds pluginsMu.
func (b *routeBinding) currentIn(generation *pluginState, connection string) bool {
	observed := generation.catalogBindings[connection]
	return generation == b.generation && generation.provider != nil && generation.ctx != nil && generation.ctx.Err() == nil &&
		!generation.sourceTransitioning(connection) && generation.sourceEpoch[connection] == b.epoch &&
		observed.active == b.active && observed.changes == b.changes
}

// bindingOf returns the binding of a route. While the one the generation of the plugin kept is current it is returned, and the
// plugin is not asked anything: a read of the history, which names a route for every resource it returns, costs the plugin one
// catalog when something changed and none when nothing did. Otherwise the catalog is read from the plugin, once for the reads that
// wait for it, and the authorities of its types are resolved from it, once and not for each type.
func (c *controller) bindingOf(ctx context.Context, pluginID string, route resourcev2.AccessRoute) (*routeBinding, error) {
	if route.Connection == "" {
		return nil, resourcev2.NewError("INVALID_REQUEST", "An explicit access route is required.")
	}
	if bound := c.currentRouteBinding(pluginID, route.Connection); bound != nil {
		return bound, nil
	}
	return c.bindRoute(ctx, pluginID, route)
}

// currentRouteBinding returns the binding the generation of the plugin keeps for a connection when it is current, and nil when
// there is none or the connection has changed since it was taken.
func (c *controller) currentRouteBinding(pluginID, connection string) *routeBinding {
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	generation := c.plugins[pluginID]
	if generation == nil {
		return nil
	}
	if bound := generation.routeBindings[connection]; bound != nil && bound.currentIn(generation, connection) {
		return bound
	}
	return nil
}

// bindRoute takes a binding from the catalog of the plugin. A fetch that is in progress for the route is shared, and a read
// that waited for one found what it returned when it began, which may be from before something changed: it is used only if
// it is current when the read gets it, and otherwise taken again, as is a fetch during which the catalog was observed to change.
func (c *controller) bindRoute(ctx context.Context, pluginID string, route resourcev2.AccessRoute) (*routeBinding, error) {
	for range routeBindingAttempts {
		bound, err := c.fetchBinding(ctx, pluginID, route)
		if errors.Is(err, errRouteBindingChanged) || errors.Is(err, errCatalogRevisionChanged) || errors.Is(err, errCatalogSuperseded) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if c.bindingCurrent(pluginID, route.Connection, bound) {
			return bound, nil
		}
	}
	return nil, resourcev2.NewError("RESET_REQUIRED", "The connection changed while its catalog was read.")
}

// bindingCurrent reports whether a binding is what the generation of the plugin holds for the connection now.
func (c *controller) bindingCurrent(pluginID, connection string, bound *routeBinding) bool {
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	generation := c.plugins[pluginID]
	return generation != nil && bound.currentIn(generation, connection)
}

// fetchBinding waits for the one fetch of the catalog that the reads of a route share, but leaves when its own call ends.
func (c *controller) fetchBinding(ctx context.Context, pluginID string, route resourcev2.AccessRoute) (*routeBinding, error) {
	// Never let a plugin initiate a detached fetch that outlives its slot,
	// deadline or process. It can still reuse a current cached binding.
	if principalOf(ctx).Kind() == invocation.KindPlugin {
		return c.readRouteBinding(ctx, pluginID, route)
	}
	taken := c.bindingFlights.DoChan(pluginID+"\x00"+route.Connection, func() (any, error) {
		// A previous flight may have kept the binding and ended between bindingOf's lookup and this flight starting.
		if bound := c.currentRouteBinding(pluginID, route.Connection); bound != nil {
			return bound, nil
		}
		fetching, cancel := context.WithTimeout(context.WithoutCancel(ctx), routeBindingTimeout)
		defer cancel()
		return c.readRouteBinding(fetching, pluginID, route)
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case result := <-taken:
		if result.Err != nil {
			return nil, result.Err
		}
		bound, _ := result.Val.(*routeBinding)
		return bound, nil
	}
}

func (c *controller) readRouteBinding(ctx context.Context, pluginID string, route resourcev2.AccessRoute) (*routeBinding, error) {
	startedIn, before := c.catalogChangesOf(pluginID, route.Connection)
	admission, catalog, err := c.routeCatalog(ctx, pluginID, route)
	if err != nil {
		return nil, err
	}
	resolutions, err := c.resolveCatalogAuthorities(ctx, pluginID, route, catalog, admission)
	if err != nil {
		return nil, err
	}
	active, err := resourcev2.CatalogBindingEpoch(catalog.Revision)
	if err != nil {
		return nil, err
	}
	bound := &routeBinding{
		generation: admission.generation, epoch: admission.epoch.Epoch, active: active, revision: catalog.Revision, changes: 0, provider: catalog.Provider,
		types: make(map[string]boundType, len(catalog.Types)),
	}
	for _, descriptor := range catalog.Types {
		if resolution, resolved := resolutions[descriptor.Type]; resolved {
			bound.types[descriptor.Type] = boundType{authority: resolution.Authority, identity: descriptor.IdentityDimensions}
		}
	}
	if !c.keepRouteBinding(pluginID, route.Connection, startedIn, before, bound) {
		return nil, errRouteBindingChanged
	}
	return bound, nil
}

// catalogChangesOf returns the generation of the plugin and the count of the changes of the catalog revision that the host has
// observed for a connection in it. A fetch of the catalog reads it before it asks the plugin.
func (c *controller) catalogChangesOf(pluginID, connection string) (*pluginState, uint64) {
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	generation := c.plugins[pluginID]
	if generation == nil {
		return nil, 0
	}
	return generation, generation.catalogBindings[connection].changes
}

// keepRouteBinding says whether a binding is current, stamps it with the count of changes it was verified at, and keeps it for the
// reads after it. It is not current when the connection or the generation changed while the catalog was read, when the host has
// observed another revision since, or when the revision changed more than once since the fetch began: the fetch's own observation
// may have changed it once, and any more means that another operation saw another revision, so that what the fetch read, which may
// be the older, was not the last to be written. A generation that keeps as many bindings as it may drops those that are no longer
// current, and when it keeps as many all the same, keeps no more: the read is answered and the next takes the binding again.
func (c *controller) keepRouteBinding(pluginID, connection string, startedIn *pluginState, before uint64, bound *routeBinding) bool {
	c.pluginsMu.Lock()
	defer c.pluginsMu.Unlock()
	generation := bound.generation
	if generation == nil || generation != startedIn || c.plugins[pluginID] != generation {
		return false
	}
	observed := generation.catalogBindings[connection]
	if observed.revision != bound.revision || observed.changes-before > 1 {
		return false
	}
	bound.changes = observed.changes
	if !bound.currentIn(generation, connection) {
		return false
	}
	if _, kept := generation.routeBindings[connection]; !kept && len(generation.routeBindings) >= maxRouteBindings {
		for other, held := range generation.routeBindings {
			if !held.currentIn(generation, other) {
				delete(generation.routeBindings, other)
			}
		}
		if len(generation.routeBindings) >= maxRouteBindings {
			return true
		}
	}
	if generation.routeBindings == nil {
		generation.routeBindings = make(map[string]*routeBinding)
	}
	generation.routeBindings[connection] = bound
	return true
}

// dropRouteBinding ends the binding that the generation of the plugin keeps for a connection.
func (c *controller) dropRouteBinding(pluginID, connection string) {
	c.pluginsMu.Lock()
	defer c.pluginsMu.Unlock()
	if generation := c.plugins[pluginID]; generation != nil {
		delete(generation.routeBindings, connection)
	}
}

// validateBoundReference checks a reference against the binding of its route, as validateReference checks it against the
// route's catalog and authority, and answers the same: the address is valid, the type is in the catalog of the route and its
// provider is the route's, the authority is the one the host assigns the type now, and the address has the dimensions the type
// declares. It differs in where the catalog comes from: the binding is the one catalog the plugin was asked for.
func (c *controller) validateBoundReference(ctx context.Context, pluginID string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference) error {
	if err := resourcev2.ValidateAddress(reference.Address); err != nil {
		return err
	}
	if reference.Incarnation != nil && (*reference.Incarnation == "" || !utf8.ValidString(*reference.Incarnation)) {
		return resourcev2.NewError("INVALID_REQUEST", "Invalid incarnation token.")
	}
	bound, err := c.bindingOf(ctx, pluginID, route)
	if err != nil {
		return err
	}
	typ, found := bound.types[reference.Address.Type]
	if !found {
		return resourcev2.NewError("NOT_FOUND", "Resource type is not in the route catalog.")
	}
	if reference.Address.Provider != bound.provider {
		return resourcev2.NewError("INVALID_REQUEST", "Reference provider is not bound to this route.")
	}
	if reference.Address.Authority != typ.authority {
		return resourcev2.NewError("RESET_REQUIRED", "Reference authority is not current for this route.")
	}
	return resourcev2.ValidateAddress(reference.Address, typ.identity)
}
