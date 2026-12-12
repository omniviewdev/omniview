package resource

import (
	"context"
	"errors"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

var errAuthorityCatalogConflict = resourcev2.NewError(scopeCodeResetRequired, "Resource authority was updated by another operation.")

// Caller holds pluginsMu. Catalog stamps qualify the source epoch and also
// distinguish a revision that disappeared and later returned.
func (c *controller) checkCatalogAuthorityLocked(ctx context.Context, pluginID string, admission catalogAdmission, stamp observedSearchCatalog) error {
	generation := admission.generation
	if err := c.currentGenerationLocked(ctx, pluginID, generation); err != nil {
		return err
	}
	connection := admission.epoch.Connection
	if generation.ctx.Err() != nil || generation.sourceEpoch[connection] != admission.epoch.Epoch || generation.sourceTransitioning(connection) {
		return resourcev2.NewError(scopeCodeResetRequired, "Connection changed during catalog authority resolution.")
	}
	if !stamp.matches(generation.catalogBindings[connection]) {
		return errCatalogRevisionChanged
	}
	return nil
}

func (c *controller) catalogResolverFor(ctx context.Context, pluginID string, admission catalogAdmission, stamp observedSearchCatalog) (*AuthorityResolver, error) {
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	if err := c.checkCatalogAuthorityLocked(ctx, pluginID, admission, stamp); err != nil {
		return nil, err
	}
	c.finite.mu.Lock()
	defer c.finite.mu.Unlock()
	return c.catalogAuthorityResolverLocked(pluginID), nil
}

func (c *controller) guardCatalogAuthority(ctx context.Context, pluginID string, admission catalogAdmission, stamp observedSearchCatalog) error {
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	return c.checkCatalogAuthorityLocked(ctx, pluginID, admission, stamp)
}

// An unchanged catalog only reads its immutable authority snapshot. The
// route's commit lock covers staging, rename and directory sync independently
// of every other route; no controller lock spans any of those operations.
func (c *controller) commitCatalogAuthorities(ctx context.Context, resolver *AuthorityResolver, pluginID string, catalog resourcev2.Catalog, admission catalogAdmission, stamp observedSearchCatalog, background bool) (catalogAuthoritySet, error) {
	route, err := resolver.route(authorityConnection{pluginID, admission.epoch.Connection})
	if err != nil {
		return catalogAuthoritySet{}, err
	}
	guard := func() error { return c.guardCatalogAuthority(ctx, pluginID, admission, stamp) }
	for {
		if err = guard(); err != nil {
			return catalogAuthoritySet{}, err
		}
		base, loadErr := catalogAuthoritySnapshot(resolver, route)
		if loadErr != nil {
			return catalogAuthoritySet{}, loadErr
		}
		bindings, byType, planErr := planAuthorityCatalog(base.bindings, catalog)
		if planErr != nil {
			return catalogAuthoritySet{}, planErr
		}
		if bindings != nil {
			base, err = c.commitRouteAuthorities(resolver, route, base, bindings, guard, background)
			if !background && errors.Is(err, errAuthorityCatalogConflict) {
				continue // Rebase a same-route conflict without another provider request.
			}
			if err != nil {
				return catalogAuthoritySet{}, err
			}
		}
		if err = guard(); err != nil {
			return catalogAuthoritySet{}, err
		}
		return catalogAuthoritySet{byType: byType, stamp: stamp, publication: base.publication}, nil
	}
}

func catalogAuthoritySnapshot(resolver *AuthorityResolver, route *authorityRoute) (*authoritySnapshot, error) {
	if snapshot := route.published.Load(); snapshot != nil {
		return snapshot, snapshot.err
	}
	route.mu.Lock()
	defer route.mu.Unlock()
	return resolver.loadRouteLocked(route)
}

func (c *controller) commitRouteAuthorities(resolver *AuthorityResolver, route *authorityRoute, base *authoritySnapshot, bindings map[authorityType]authorityBinding, guard func() error, background bool) (*authoritySnapshot, error) {
	check := guard
	if background {
		if c.calls.busy(route.key.plugin) || !route.mu.TryLock() {
			return nil, errAuthorityCatalogConflict
		}
		check = func() error {
			if c.calls.busy(route.key.plugin) {
				return errAuthorityCatalogConflict
			}
			return guard()
		}
	} else {
		route.mu.Lock()
	}
	defer route.mu.Unlock()
	if route.published.Load() != base {
		return nil, errAuthorityCatalogConflict
	}
	if err := check(); err != nil {
		return nil, err
	}
	return resolver.persistRouteLocked(route, base, bindings, check)
}
