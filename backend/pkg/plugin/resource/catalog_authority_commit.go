package resource

import (
	"context"
	"errors"
	"maps"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

var errAuthorityCatalogConflict = resourcev2.NewError(scopeCodeResetRequired, "Resource authority was updated by another operation.")

func (c *controller) catalogResolverFor(ctx context.Context, pluginID string, admission catalogAdmission, expected *observedSearchCatalog) (*AuthorityResolver, bool, bool, error) {
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	state, err := c.catalogStateLocked(ctx, pluginID, admission, expected)
	if err != nil {
		return nil, false, false, err
	}
	_, hasActions := admission.generation.provider.(resourcev2.ActionCatalog)
	c.finite.mu.Lock()
	defer c.finite.mu.Unlock()
	return c.catalogAuthorityResolverLocked(pluginID), state.active == "", hasActions, nil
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

type catalogAuthorityCommit struct {
	admission        catalogAdmission
	stamp            observedSearchCatalog
	authorityChanges *uint64
	background       bool
	input            catalogActionInput
}

// Plan against the last durable snapshot without holding the route's writer
// lock. Even an unchanged plan must validate that snapshot at the commit fence.
func (c *controller) commitCatalogAuthorities(ctx context.Context, resolver *AuthorityResolver, route *authorityRoute, catalog resourcev2.Catalog, commit catalogAuthorityCommit) (catalogAuthoritySet, error) {
	for {
		if _, err := c.catalogCommitState(ctx, route.key.plugin, commit, false); err != nil {
			return catalogAuthoritySet{}, err
		}
		base, err := catalogAuthoritySnapshot(ctx, resolver, route, commit.background)
		if err != nil {
			return catalogAuthoritySet{}, err
		}
		bindings, byType, err := planAuthorityCatalog(base.bindings, catalog)
		if err != nil {
			return catalogAuthoritySet{}, err
		}
		if commit.background && bindings != nil {
			c.estateInventory.Load().preservePeerAuthorities(ctx, route.key.plugin, commit, base.bindings, bindings)
			if maps.Equal(base.bindings, bindings) {
				bindings = nil
			}
		}
		snapshot, state, err := c.commitRouteAuthorities(ctx, resolver, route, base, bindings, commit)
		if !commit.background && errors.Is(err, errAuthorityCatalogConflict) {
			continue // Rebase a same-route conflict without another provider request.
		}
		if err != nil {
			return catalogAuthoritySet{}, err
		}
		return catalogAuthoritySet{
			byType: byType, stamp: commit.stamp, binding: state.active,
			authorityChanges: state.authorityChanges, publication: snapshot.publication, actionCurrent: state.actionInputCurrent(commit.input),
		}, nil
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

func (c *controller) commitRouteAuthorities(ctx context.Context, resolver *AuthorityResolver, route *authorityRoute, base *authoritySnapshot, bindings map[authorityType]authorityBinding, commit catalogAuthorityCommit) (*authoritySnapshot, catalogBindingState, error) {
	var empty catalogBindingState
	if bindings == nil {
		return c.confirmUnchangedRouteAuthorities(ctx, route, base, commit)
	}
	if commit.background && c.connectionCalls.busy(route.key.plugin) {
		c.retireUncommittedActionProof(ctx, route, base, commit)
		return nil, empty, errAuthorityCatalogConflict
	}
	if err := lockCatalogAuthority(ctx, &route.mu, commit.background); err != nil {
		if errors.Is(err, errAuthorityCatalogConflict) {
			c.retireUncommittedActionProof(ctx, route, base, commit)
		}
		return nil, empty, err
	}
	defer route.mu.Unlock()
	if route.published.Load() != base {
		return nil, empty, errAuthorityCatalogConflict
	}
	if err := c.beginCatalogAuthorityWrite(ctx, route.key.plugin, commit); err != nil {
		return nil, empty, err
	}
	fenced := false
	defer func() {
		if fenced {
			route.catalogCommitMu.Unlock()
		}
	}()
	snapshot, err := resolver.persistRouteLocked(route, bindings, func(mutate func() error) error {
		// Staging does not fence native observation. Once the namespace
		// mutation starts, keep the route stamp stable through publication.
		if err := lockCatalogAuthority(ctx, &route.catalogCommitMu, commit.background); err != nil {
			return err
		}
		fenced = true
		if commit.background && c.connectionCalls.busy(route.key.plugin) {
			return errAuthorityCatalogConflict
		}
		if _, err := c.catalogCommitState(ctx, route.key.plugin, commit, true); err != nil {
			return err
		}
		return mutate()
	})
	state := c.finishCatalogAuthorityWrite(ctx, route.key.plugin, commit, err == nil)
	if err != nil {
		return nil, empty, err
	}
	return snapshot, state, c.guardCatalogAuthority(ctx, route.key.plugin, commit.admission, commit.stamp)
}

func (c *controller) confirmUnchangedRouteAuthorities(ctx context.Context, route *authorityRoute, base *authoritySnapshot, commit catalogAuthorityCommit) (*authoritySnapshot, catalogBindingState, error) {
	// A writer can be past rename but not yet durable. Do not admit the
	// pre-rename snapshot once that writer has taken the commit fence.
	var empty catalogBindingState
	if err := lockCatalogAuthority(ctx, &route.catalogCommitMu, commit.background); err != nil {
		return nil, empty, err
	}
	defer route.catalogCommitMu.Unlock()
	if route.published.Load() != base {
		return nil, empty, errAuthorityCatalogConflict
	}
	c.pluginsMu.RLock()
	state, err := c.catalogCommitStateLocked(ctx, route.key.plugin, commit, false)
	if err == nil && !state.authorityWriting {
		// A restarted route can keep both its durable authority and its catalog revision.
		c.schemaViews.catalogObserved(route.key.plugin, route.key.connection, false)
		c.countViews.catalogObserved(route.key.plugin, route.key.connection, false)
	}
	c.pluginsMu.RUnlock()
	if err != nil || commit.input.revision == "" || state.authorityWriting || state.actionInputCurrent(commit.input) {
		return base, state, err
	}
	state, err = c.admitUnchangedActionInput(ctx, route.key.plugin, commit)
	return base, state, err
}

func (c *controller) admitUnchangedActionInput(ctx context.Context, plugin string, commit catalogAuthorityCommit) (catalogBindingState, error) {
	c.pluginsMu.Lock()
	defer c.pluginsMu.Unlock()
	state, err := c.catalogCommitStateLocked(ctx, plugin, commit, false)
	if err == nil && !state.authorityWriting && !state.actionInputCurrent(commit.input) {
		state.admitActionInput(commit.input)
		state.authorityChanges++
		commit.admission.generation.catalogBindings[commit.admission.epoch.Connection] = state
	}
	return state, err
}

func (c *controller) catalogCommitState(ctx context.Context, plugin string, commit catalogAuthorityCommit, ownWrite bool) (catalogBindingState, error) {
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	return c.catalogCommitStateLocked(ctx, plugin, commit, ownWrite)
}

func (c *controller) catalogCommitStateLocked(ctx context.Context, plugin string, commit catalogAuthorityCommit, ownWrite bool) (catalogBindingState, error) {
	state, err := c.catalogStateLocked(ctx, plugin, commit.admission, &commit.stamp)
	if err == nil {
		err = state.checkActionAuthority(commit.authorityChanges, ownWrite)
	}
	return state, err
}

// Only the route writer can begin/end this fence. Ordinary catalog observations
// can still proceed during staging; action proofs cannot cross a pending write.
func (c *controller) beginCatalogAuthorityWrite(ctx context.Context, plugin string, commit catalogAuthorityCommit) error {
	c.pluginsMu.Lock()
	defer c.pluginsMu.Unlock()
	state, err := c.catalogCommitStateLocked(ctx, plugin, commit, false)
	if err != nil {
		return err
	}
	state.authorityWriting = true
	commit.admission.generation.catalogBindings[commit.admission.epoch.Connection] = state
	return nil
}

// A background observer must not wait for a writer, but its valid catalog
// already disproves the old action evidence when the planned bindings differ.
func (c *controller) retireUncommittedActionProof(ctx context.Context, route *authorityRoute, base *authoritySnapshot, commit catalogAuthorityCommit) {
	c.pluginsMu.Lock()
	defer c.pluginsMu.Unlock()
	state, err := c.catalogStateLocked(ctx, route.key.plugin, commit.admission, &commit.stamp)
	if err != nil || state.authorityWriting || route.published.Load() != base {
		return
	}
	state.authorityChanges++
	commit.admission.generation.catalogBindings[route.key.connection] = state
}

func (c *controller) finishCatalogAuthorityWrite(ctx context.Context, plugin string, commit catalogAuthorityCommit, succeeded bool) catalogBindingState {
	c.pluginsMu.Lock()
	defer c.pluginsMu.Unlock()
	admission := commit.admission
	state := admission.generation.catalogBindings[admission.epoch.Connection]
	current := false
	if succeeded {
		_, err := c.catalogCommitStateLocked(ctx, plugin, commit, true)
		current = err == nil
		if current && commit.input.revision != "" {
			state.admitActionInput(commit.input)
		}
	}
	state.authorityWriting = false
	// A failed write doesn't prove the previous binding is safe to reuse.
	state.authorityChanges++
	admission.generation.catalogBindings[admission.epoch.Connection] = state
	c.schemaViews.authoritiesChanged(plugin, admission.epoch.Connection, current)
	if current {
		c.countViews.catalogObserved(plugin, admission.epoch.Connection, true)
	}
	c.withdrawRetiredPresentations(plugin, admission.epoch.Connection)
	return state
}
