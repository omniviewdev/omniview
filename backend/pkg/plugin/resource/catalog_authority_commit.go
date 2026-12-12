package resource

import (
	"context"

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
	if generation.ctx.Err() != nil || generation.sourceEpoch[connection] != admission.epoch.Epoch || generation.sourceChanging[connection] {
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
	return c.catalogAuthorityResolverLocked(pluginID)
}

// An unchanged catalog only reads an immutable authority snapshot. A changed
// catalog stages its file independently, then serializes the atomic replacement
// for this plugin's store. No host lock spans the filesystem calls.
func (c *controller) commitCatalogAuthorities(ctx context.Context, resolver *AuthorityResolver, pluginID string, catalog resourcev2.Catalog, admission catalogAdmission, stamp observedSearchCatalog, background bool) (catalogAuthoritySet, error) {
	for {
		base := resolver.published.Load()
		bindings, byType, err := planAuthorityCatalog(base.bindings, pluginID, admission.epoch.Connection, catalog)
		if err != nil {
			return catalogAuthoritySet{}, err
		}
		if bindings != nil {
			base, err = c.persistCatalogAuthorities(ctx, resolver, pluginID, admission, stamp, base, bindings, background)
			if err == errAuthorityCatalogConflict && !background {
				// The provider catalog is still eligible; rebase its durable
				// update on the winner without another provider request.
				continue
			}
			if err != nil {
				return catalogAuthoritySet{}, err
			}
		}
		c.pluginsMu.RLock()
		err = c.checkCatalogAuthorityLocked(ctx, pluginID, admission, stamp)
		c.pluginsMu.RUnlock()
		if err != nil {
			return catalogAuthoritySet{}, err
		}
		return catalogAuthoritySet{byType: byType, stamp: stamp, publication: base.publication}, nil
	}
}

func (c *controller) persistCatalogAuthorities(ctx context.Context, resolver *AuthorityResolver, pluginID string, admission catalogAdmission, stamp observedSearchCatalog, base *authoritySnapshot, bindings map[authorityRoute]authorityBinding, background bool) (*authoritySnapshot, error) {
	if background && c.calls.busy(pluginID) {
		return nil, errAuthorityCatalogConflict
	}
	temp, err := resolver.stage(bindings)
	if err != nil {
		return nil, err
	}
	defer func() {
		if temp != "" {
			resolver.root.Remove(temp)
		}
	}()
	if err = c.lockCatalogAuthorityCommit(ctx, resolver, pluginID, admission, stamp, background); err != nil {
		return nil, err
	}
	defer resolver.mu.Unlock()
	if resolver.published.Load() != base || (background && c.calls.busy(pluginID)) {
		return nil, errAuthorityCatalogConflict
	}
	if err = resolver.root.Rename(temp, authorityStoreName); err != nil {
		return nil, err
	}
	temp = ""
	c.finite.mu.Lock()
	resolver.bindings = bindings
	resolver.publishLocked()
	c.finite.mu.Unlock()
	return resolver.published.Load(), nil
}

// Validate under the native fence and reserve the plugin's store before
// dropping that fence. A concurrent retirement serializes its durable removal
// after this commit and invalidates the caller's delivery epoch first.
func (c *controller) lockCatalogAuthorityCommit(ctx context.Context, resolver *AuthorityResolver, pluginID string, admission catalogAdmission, stamp observedSearchCatalog, background bool) error {
	for {
		c.pluginsMu.RLock()
		err := c.checkCatalogAuthorityLocked(ctx, pluginID, admission, stamp)
		acquired := err == nil && resolver.mu.TryLock()
		c.pluginsMu.RUnlock()
		if err != nil || acquired {
			return err
		}
		if background {
			return errAuthorityCatalogConflict
		}
		// A retirement takes the native fence before the store mutex, so
		// wait for the current writer only after releasing the fence.
		resolver.mu.Lock()
		resolver.mu.Unlock()
	}
}
