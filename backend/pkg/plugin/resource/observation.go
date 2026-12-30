package resource

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Observation is an opaque, retained advertisement of one native route catalog.
// Its private admission identity cannot be supplied by an external caller.
type Observation struct {
	admission catalogAdmission
	plugin    string
	route     resourcev2.AccessRoute
	digest    [32]byte
	discovery *catalogDiscovery
}

// Generation returns the retained provider's opaque ID and cancellation-only
// lifetime. Neither grants access to the provider or carries invocation values.
func (o Observation) Generation() (string, context.Context) {
	generation := o.admission.generation
	if generation == nil {
		return "", nil
	}
	return generation.generationID, observationLifetime{source: generation.ctx}
}

type observationLifetime struct {
	source context.Context
}

func (l observationLifetime) Deadline() (time.Time, bool) { return l.source.Deadline() }
func (l observationLifetime) Done() <-chan struct{}       { return l.source.Done() }
func (l observationLifetime) Err() error                  { return l.source.Err() }
func (l observationLifetime) Value(any) any               { return nil }

func (l observationLifetime) AfterFunc(f func()) func() bool {
	return context.AfterFunc(l.source, f)
}

type observationKey struct{}
type discoveryKey struct{}

var errAdvertisedCatalogChanged = resourcev2.NewError("RESET_REQUIRED", "Advertised resource catalog changed; discover tools again.")

// DiscoveryContext enables request-scoped reuse for read-only tool discovery.
// Call ValidateDiscovery before publishing any result built with this context.
func (o Observation) DiscoveryContext(ctx context.Context) context.Context {
	return context.WithValue(WithObservation(ctx, o), discoveryKey{}, true)
}

type catalogDiscovery struct {
	controller       *controller
	catalog          resourcev2.Catalog
	authorities      map[string]AuthorityResolution
	stamp            observedSearchCatalog
	authorityChanges uint64
}

// ValidateDiscovery fences publication after all read-only discovery calls.
// An operation still admits the caller and checks its own current catalog.
func (o Observation) ValidateDiscovery(ctx context.Context) error {
	if o.discovery == nil {
		return nil
	}
	ctx = o.DiscoveryContext(ctx)
	if _, _, err := o.discovery.controller.routeCatalog(ctx, o.plugin, o.route); err != nil {
		return err
	}
	_, _, err := o.discovery.controller.discoveryCatalog(ctx, o.plugin, o.route)
	return err
}

func retainedDiscovery(ctx context.Context) (Observation, bool) {
	if enabled, _ := ctx.Value(discoveryKey{}).(bool); !enabled {
		var empty Observation
		return empty, false
	}
	o, _ := ctx.Value(observationKey{}).(Observation)
	return o, o.discovery != nil
}

// discoveryCatalog reuses only the owned discovery snapshot, never operational
// admission. Every caller must still authorize its own operation and target.
func (c *controller) discoveryCatalog(ctx context.Context, pluginID string, route resourcev2.AccessRoute) (Observation, bool, error) {
	o, reused := retainedDiscovery(ctx)
	if !reused {
		return Observation{}, false, nil
	}
	if epoch, present := ctx.Value(sourceEpochKey{}).(sourceEpochSnapshot); present && epoch != o.admission.epoch {
		return o, true, errAdvertisedCatalogChanged
	}
	source := actionCatalogSource{ctrl: c, plugin: pluginID, route: route, provider: nil, admission: o.admission}
	if _, err := source.stamp(ctx); err != nil {
		return o, true, err
	}
	return o, true, checkCatalogContextRevision(ctx, route, o.discovery.catalog)
}

// WithObservation retains discovery provenance until the actual native admission. The epoch of the observed connection
// replaces the one that ctx holds: the call of a plugin that borrows a connection holds its own epoch for the same
// connection id, which says nothing about the owner's.
func WithObservation(ctx context.Context, observation Observation) context.Context {
	ctx = context.WithValue(ctx, sourceEpochKey{}, observation.admission.epoch)
	return context.WithValue(ctx, observationKey{}, observation)
}

// ObserveCatalog captures catalog and native generation in one acquisition.
func (c *controller) ObserveCatalog(ctx context.Context, pluginID string, route resourcev2.AccessRoute) (resourcev2.Catalog, Observation, error) {
	admission, catalog, err := c.routeCatalog(ctx, pluginID, route)
	if err != nil {
		return resourcev2.Catalog{}, Observation{}, err
	}
	expected := catalogBindingExpectation{revision: nil, authorityChanges: nil, input: nil}
	if c.supportsActionCatalog(admission.generation) {
		// The wire copy normalizes containers such as nil capability scopes.
		// Action admission compares the provider's typed catalog, like a
		// normal load, not its presentation copy retained for discovery.
		input := fingerprintActionCatalog(catalog)
		expected.input = &input
	}
	encoded, err := json.Marshal(catalog)
	if err != nil {
		return resourcev2.Catalog{}, Observation{}, err
	}
	var retained resourcev2.Catalog
	if err := json.Unmarshal(encoded, &retained); err != nil {
		return resourcev2.Catalog{}, Observation{}, err
	}
	var owned resourcev2.Catalog
	if err := json.Unmarshal(encoded, &owned); err != nil {
		return resourcev2.Catalog{}, Observation{}, err
	}
	// A presentation is for the window's own screens. The connection broker hands this catalog to another plugin and
	// the agent relay reads it: neither is sent one.
	for i := range retained.Types {
		retained.Types[i].Presentation = nil
	}
	set, err := c.resolveCatalogAuthoritySetWithProof(context.WithValue(ctx, sourceEpochKey{}, admission.epoch), pluginID, route, owned, admission, expected)
	if err != nil {
		return resourcev2.Catalog{}, Observation{}, err
	}
	discovery := &catalogDiscovery{
		controller: c, catalog: owned, authorities: set.byType,
		stamp: set.stamp, authorityChanges: set.authorityChanges,
	}
	return retained, Observation{admission: admission.catalogAdmission, plugin: pluginID, route: route, digest: sha256.Sum256(encoded), discovery: discovery}, nil
}

func checkCatalogContextRevision(ctx context.Context, route resourcev2.AccessRoute, catalog resourcev2.Catalog) error {
	if _, present := resourcev2.CatalogRevisionForRouteFromContext(ctx, catalog.Provider, route); present {
		return resourcev2.CheckCatalogRevisionForRoute(ctx, catalog, route)
	}
	return nil
}

func checkObservedCatalog(ctx context.Context, pluginID string, route resourcev2.AccessRoute, catalog resourcev2.Catalog) error {
	if err := checkCatalogContextRevision(ctx, route, catalog); err != nil {
		return err
	}
	observed, ok := ctx.Value(observationKey{}).(Observation)
	if !ok {
		return nil
	}
	encoded, err := json.Marshal(catalog)
	if err != nil {
		return err
	}
	if observed.plugin != pluginID || observed.route != route || observed.digest != sha256.Sum256(encoded) {
		return errAdvertisedCatalogChanged
	}
	return nil
}

// AdmitObservation authorizes delivery of a retained source-page remainder.
// Cached records cannot bypass the same operation's current native admission.
func (c *controller) AdmitObservation(ctx context.Context, pluginID string, route resourcev2.AccessRoute, operation string, target resourcev2.ReadTarget) (retErr error) {
	ctx, err := c.admit(ctx, operation, readTarget(pluginID, target))
	if err != nil {
		return err
	}
	defer finishResource(ctx, &retErr)
	_, catalog, err := c.routeCatalog(ctx, pluginID, route)
	if err != nil {
		return err
	}
	return checkObservedCatalog(ctx, pluginID, route, catalog)
}

// ResolveToolTarget resolves identity and scope without demanding read support or
// choosing an undeclared representation for independent write-only operations.
func (c *controller) ResolveToolTarget(ctx context.Context, pluginID string, route resourcev2.AccessRoute, resourceType string) (_target resourcev2.ReadTarget, retErr error) {
	ctx, err := c.admit(ctx, "resource.ResolveTarget", invocation.Target{Provider: pluginID, Connection: route.Connection, ResourceType: resourceType})
	if err != nil {
		return _target, err
	}
	defer finishResource(ctx, &retErr)
	observed, reused, err := c.discoveryCatalog(ctx, pluginID, route)
	if err != nil {
		return _target, err
	}
	var catalog resourcev2.Catalog
	admission := catalogAcquisition{catalogAdmission: observed.admission, read: 0}
	if reused {
		catalog = observed.discovery.catalog
	} else {
		admission, catalog, err = c.routeCatalog(ctx, pluginID, route)
		if err != nil {
			return _target, err
		}
	}
	for _, descriptor := range catalog.Types {
		if descriptor.Type != resourceType {
			continue
		}
		var authority AuthorityResolution
		if reused {
			authority = observed.discovery.authorities[resourceType]
		} else {
			authority, err = c.resolveAuthority(ctx, pluginID, route, catalog, admission, resourceType)
			if err != nil {
				return _target, err
			}
		}
		scope := make(resourcev2.QueryScope, 0, len(descriptor.QueryDimensions))
		for _, dimension := range descriptor.QueryDimensions {
			scope = append(scope, resourcev2.ScopeConstraint{Dimension: dimension.Name, Match: resourcev2.ScopeAny})
		}
		return resourcev2.ReadTarget{Route: route, Provider: catalog.Provider, Authority: authority.Authority, Type: resourceType, Scope: scope}, nil
	}
	return _target, resourcev2.NewError("NOT_FOUND", "Resource type is not in the route catalog.")
}
