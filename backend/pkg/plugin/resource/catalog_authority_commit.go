package resource

import (
	"context"
	"errors"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

var errAuthorityCatalogConflict = resourcev2.NewError(scopeCodeResetRequired, "Resource authority was updated by another operation.")

func (c *controller) catalogResolverFor(ctx context.Context, pluginID string, admission catalogAdmission, expected *observedSearchCatalog) (*AuthorityResolver, bool, error) {
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	state, err := c.catalogStateLocked(ctx, pluginID, admission, expected)
	if err != nil {
		return nil, false, err
	}
	c.finite.mu.Lock()
	defer c.finite.mu.Unlock()
	return c.catalogAuthorityResolverLocked(pluginID), state.active == "", nil
}

func catalogRestartNeedsRetirement(ctx context.Context, resolver *AuthorityResolver, route *authorityRoute, background bool) (bool, error) {
	if err := lockCatalogAuthority(ctx, &route.mu, background); err != nil {
		return false, err
	}
	defer route.mu.Unlock()
	// Persisted hints and uncertain writes cannot prove continuity for a new
	// native source generation. Read without admitting those assignments.
	if route.pending != nil {
		return true, nil
	}
	snapshot, err := resolver.peekRouteLocked(route)
	return err == nil && len(snapshot.bindings) != 0, err
}

func (c *controller) guardCatalogAuthority(ctx context.Context, pluginID string, admission catalogAdmission, stamp observedSearchCatalog) error {
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	_, err := c.catalogStateLocked(ctx, pluginID, admission, &stamp)
	return err
}

// Background discovery yields to foreground authority work on the same route.
func lockCatalogAuthority(ctx context.Context, mu *authorityMutex, background bool) error {
	if !background {
		return mu.LockContext(ctx)
	}
	if !mu.TryLock() {
		return errAuthorityCatalogConflict
	}
	return nil
}

// Plan against the last durable snapshot without holding the route's writer
// lock. Even an unchanged plan must validate that snapshot at the commit fence.
func (c *controller) commitCatalogAuthorities(ctx context.Context, resolver *AuthorityResolver, route *authorityRoute, catalog resourcev2.Catalog, admission catalogAdmission, stamp observedSearchCatalog, background bool) (catalogAuthoritySet, error) {
	guard := func() error { return c.guardCatalogAuthority(ctx, route.key.plugin, admission, stamp) }
	for {
		if err := guard(); err != nil {
			return catalogAuthoritySet{}, err
		}
		base, err := catalogAuthoritySnapshot(ctx, resolver, route, background)
		if err != nil {
			return catalogAuthoritySet{}, err
		}
		bindings, byType, err := planAuthorityCatalog(base.bindings, catalog)
		if err != nil {
			return catalogAuthoritySet{}, err
		}
		snapshot, err := c.commitRouteAuthorities(ctx, resolver, route, base, bindings, guard, background)
		if !background && errors.Is(err, errAuthorityCatalogConflict) {
			continue // Rebase a same-route conflict without another provider request.
		}
		if err != nil {
			return catalogAuthoritySet{}, err
		}
		return catalogAuthoritySet{byType: byType, stamp: stamp, publication: snapshot.publication}, nil
	}
}

func catalogAuthoritySnapshot(ctx context.Context, resolver *AuthorityResolver, route *authorityRoute, background bool) (*authoritySnapshot, error) {
	if snapshot := route.published.Load(); snapshot != nil {
		return snapshot, nil
	}
	if err := lockCatalogAuthority(ctx, &route.mu, background); err != nil {
		return nil, err
	}
	defer route.mu.Unlock()
	return resolver.loadRouteLocked(route)
}

func (c *controller) commitRouteAuthorities(ctx context.Context, resolver *AuthorityResolver, route *authorityRoute, base *authoritySnapshot, bindings map[authorityType]authorityBinding, guard func() error, background bool) (*authoritySnapshot, error) {
	check := func() error {
		if route.published.Load() != base {
			return errAuthorityCatalogConflict
		}
		return guard()
	}
	if bindings == nil {
		// A writer can be past rename but not yet durable. Do not admit the
		// pre-rename snapshot once that writer has taken the commit fence.
		if err := lockCatalogAuthority(ctx, &route.catalogCommitMu, background); err != nil {
			return nil, err
		}
		defer route.catalogCommitMu.Unlock()
		return base, check()
	}
	if background && c.calls.busy(route.key.plugin) {
		return nil, errAuthorityCatalogConflict
	}
	if err := lockCatalogAuthority(ctx, &route.mu, background); err != nil {
		return nil, err
	}
	defer route.mu.Unlock()
	if err := check(); err != nil {
		return nil, err
	}
	fenced := false
	defer func() {
		if fenced {
			route.catalogCommitMu.Unlock()
		}
	}()
	snapshot, err := resolver.persistRouteLocked(route, bindings, func(mutate func() error) error {
		// Staging does not fence observation. Once the namespace mutation
		// starts, keep the route stamp stable through sync and publication.
		if err := lockCatalogAuthority(ctx, &route.catalogCommitMu, background); err != nil {
			return err
		}
		fenced = true
		if background && c.calls.busy(route.key.plugin) {
			return errAuthorityCatalogConflict
		}
		if err := guard(); err != nil {
			return err
		}
		return mutate()
	})
	if err != nil {
		return nil, err
	}
	return snapshot, guard()
}
