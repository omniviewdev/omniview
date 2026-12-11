package resource

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/namesearch"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	observedSearchOperation  = "resource.SearchObservedResources"
	observedResolveOperation = "resource.ResolveObservedResource"
	maxObservedSearchLimit   = 64
	maxObservedSearchQuery   = 1024
	maxObservedTypeVisualKey = 1024
	observedSearchHandleSize = 36 // Canonical UUID string.
)

// ObservedResourceSearch is the host shell's window-local, best-effort name
// search. It is not exposed through the plugin SDK or external agent tools.
type ObservedResourceSearch struct {
	ctrl  *controller
	realm invocation.ContextScope
}

func NewObservedResourceSearch(ctrl Controller, realm invocation.ContextScope) *ObservedResourceSearch {
	native, ok := ctrl.(*controller)
	if !ok {
		panic("observed resource search requires the native resource controller")
	}
	return &ObservedResourceSearch{ctrl: native, realm: realm}
}

// ObservedResourceScope contains optional byte-exact filters from the shell.
// RankingContext and KindHints only break ties among eligible results.
type ObservedResourceScope struct {
	PluginID       string                               `json:"pluginID,omitempty"`
	ConnectionID   string                               `json:"connectionID,omitempty"`
	ResourceKey    string                               `json:"resourceKey,omitempty"`
	ID             string                               `json:"id,omitempty"`
	RankingContext *ObservedResourceRankingContext      `json:"rankingContext,omitempty"`
	KindHints      map[string]ObservedResourceKindHints `json:"kindHints,omitempty"`
}

// ObservedResourceRankingContext prefers the shell's exact plugin and
// connection, then the indexed scope and active type on that route.
type ObservedResourceRankingContext struct {
	PluginID            string `json:"pluginID"`
	ConnectionID        string `json:"connectionID"`
	ScopeDimension      string `json:"scopeDimension,omitempty"`
	ScopeValue          string `json:"scopeValue,omitempty"`
	ActiveTypeVisualKey string `json:"activeTypeVisualKey,omitempty"`
}

// ObservedResourceKindHints are preferences owned by the plugin whose ID
// keys the map. Only the exact requested plugin or active route uses them.
type ObservedResourceKindHints struct {
	Priorities map[string]string `json:"priorities,omitempty"`
}

// ObservedResourceHit contains presentation and identity, not a resource body.
// A handle is an opaque selection receipt, never a resource grant.
type ObservedResourceHit struct {
	Handle       string `json:"handle"`
	PluginID     string `json:"pluginID"`
	ConnectionID string `json:"connectionID"`
	ResourceKey  string `json:"resourceKey"`
	KindLabel    string `json:"kindLabel,omitempty"`
	ID           string `json:"id"`
	ScopeValue   string `json:"scopeValue"`
	Name         string `json:"name"`
	AddressKey   string `json:"addressKey"`
	Tier         string `json:"tier"`
}

type ObservedResourceSearchResult struct {
	Hits          []ObservedResourceHit `json:"hits"`
	Limited       bool                  `json:"limited"`
	NameWordCount int                   `json:"nameWordCount"`
}

type ObservedResourceResolution struct {
	ObservedResourceHit
	Reference resourcev2.ResourceReference `json:"reference"`
	Route     resourcev2.AccessRoute       `json:"route"`
}

func (s *ObservedResourceSearch) admit(ctx context.Context, operation string, target invocation.Target) (context.Context, invocation.Principal, error) {
	ctx, err := s.ctrl.boundary.Admit(s.realm.Context(ctx), operation, target)
	if err != nil {
		return ctx, invocation.Principal{}, err
	}
	request, _ := invocation.FromContext(ctx)
	if principal := request.Principal(); principal.Origin() == invocation.TrustedUI {
		return ctx, principal, nil
	}
	return ctx, invocation.Principal{}, resourcev2.NewError("FORBIDDEN", "Observed resource search requires an authenticated host window.")
}

// A search may have been admitted just before a browser socket was replaced.
// Recheck its owner without another provider read before handing back names.
func (s *ObservedResourceSearch) callerCurrent(ctx context.Context, principal invocation.Principal) bool {
	realm, ok := s.realm.(interface {
		CallerCurrent(context.Context, invocation.Principal) bool
	})
	return !ok || realm.CallerCurrent(ctx, principal)
}

func (scope ObservedResourceScope) matches(key observedSearchScopeKey) bool {
	return (scope.PluginID == "" || scope.PluginID == key.pluginID) && (scope.ConnectionID == "" || scope.ConnectionID == key.connectionID) &&
		(scope.ResourceKey == "" || scope.ResourceKey == key.resourceKey)
}

func (s *ObservedResourceSearch) SearchObservedResources(ctx context.Context, query string, limit int, scope ObservedResourceScope) (ObservedResourceSearchResult, error) {
	var out ObservedResourceSearchResult
	out.Hits = []ObservedResourceHit{}
	if len(query) > maxObservedSearchQuery || !utf8.ValidString(query) || limit < 0 || limit > maxObservedSearchLimit ||
		len(scope.PluginID)+len(scope.ConnectionID)+len(scope.ResourceKey)+len(scope.ID) > maxObservedSearchKeyBytes {
		return out, resourcev2.NewError("INVALID_REQUEST", "Invalid observed resource search.")
	}
	var target invocation.Target
	target.Provider, target.Connection, target.ResourceType, target.Object = scope.PluginID, scope.ConnectionID, scope.ResourceKey, scope.ID
	ctx, principal, err := s.admit(ctx, observedSearchOperation, target)
	if err != nil {
		return out, err
	}
	hasFilters := target.Provider != "" || target.Connection != "" || target.ResourceType != "" || target.Object != ""
	searched := limit > 0 && (hasFilters || strings.TrimSpace(query) != "") && s.search(ctx, principal, query, limit, scope, &out)
	if !s.callerCurrent(ctx, principal) {
		return ObservedResourceSearchResult{Hits: []ObservedResourceHit{}, Limited: false, NameWordCount: 0}, unavailableObservedSearchResult()
	}
	if !searched && ctx.Err() == nil {
		out.NameWordCount = namesearch.NameWordCount(query)
	}
	finishResource(ctx, &err)
	return out, err
}

func (s *ObservedResourceSearch) search(ctx context.Context, principal invocation.Principal, query string, limit int, scope ObservedResourceScope, out *ObservedResourceSearchResult) bool {
	c := s.ctrl
	st := &c.searchObservations
	actor, eligible := st.candidateScopes(principal, scope)
	if actor == nil {
		return false
	}
	// Re-admit acquisition scopes, not individual documents. Policy runs
	// outside both the store and generation locks.
	for candidate := range eligible {
		if ctx.Err() != nil {
			return false
		}
		eligible[candidate] = s.allowSearchScope(ctx, candidate)
	}

	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	for candidate, allowed := range eligible {
		if allowed && !c.observedSearchScopeCurrentLocked(candidate.key) {
			delete(eligible, candidate)
		}
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	now := time.Now()
	st.pruneLocked(now)
	if actor != st.actors[principal.Owner()] || ctx.Err() != nil {
		return false
	}
	out.Limited = st.filterSearchScopesLocked(actor, eligible, now)
	if len(eligible) == 0 {
		return false
	}
	actor.findLocked(ctx, query, limit, scope, eligible, out)
	return true
}

func (st *observedSearchStore) candidateScopes(principal invocation.Principal, scope ObservedResourceScope) (*observedSearchActor, map[*observedSearchScope]bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	now := time.Now()
	st.pruneLocked(now)
	actor := st.actors[principal.Owner()]
	if actor == nil || actor.principal != principal {
		return nil, nil
	}
	actor.pruneScopesLocked(now)
	var eligible map[*observedSearchScope]bool
	for key, candidate := range actor.scopes {
		if scope.matches(key) {
			if eligible == nil {
				eligible = make(map[*observedSearchScope]bool)
			}
			eligible[candidate] = true
		}
	}
	return actor, eligible
}

func (st *observedSearchStore) filterSearchScopesLocked(actor *observedSearchActor, eligible map[*observedSearchScope]bool, now time.Time) bool {
	limited := now.Before(actor.omittedUntil) || now.Before(actor.inventoryLimitedUntil)
	for candidate, allowed := range eligible {
		switch {
		case actor.scopes[candidate.key] != candidate:
			delete(eligible, candidate)
		case !allowed:
			if candidate.key.inventoryEpoch != 0 {
				st.revokeInventoryScopeLocked(actor, candidate.key)
			} else {
				st.dropScopeLocked(actor, candidate)
			}
			delete(eligible, candidate)
		default:
			limited = limited || candidate.limited(now)
		}
	}
	return limited
}

func (a *observedSearchActor) findLocked(ctx context.Context, query string, limit int, scope ObservedResourceScope, eligible map[*observedSearchScope]bool, out *ObservedResourceSearchResult) {
	var q namesearch.Query
	q.Text, q.Limit, q.Profile = query, limit+1, namesearch.HostContextProfile
	q.ExactPlugin = scope.PluginID
	q.Filter.Connection = observedSearchFacet(scope.ConnectionID)
	q.Filter.Kind = observedSearchFacet(scope.ResourceKey)
	if hint := scope.RankingContext; hint != nil && hint.PluginID != "" && hint.ConnectionID != "" &&
		len(hint.PluginID)+len(hint.ConnectionID)+len(hint.ScopeValue) <= maxObservedSearchKeyBytes {
		q.HostContext.Plugin, q.HostContext.Connection = hint.PluginID, hint.ConnectionID
		if hint.ScopeDimension == observedSearchScopeDimension {
			q.HostContext.Scope = hint.ScopeValue
		}
		if len(hint.ActiveTypeVisualKey) <= maxObservedTypeVisualKey && utf8.ValidString(hint.ActiveTypeVisualKey) {
			q.ActiveKind = hint.ActiveTypeVisualKey
		}
	}
	plugin, connection := scope.PluginID, ""
	if plugin == "" {
		plugin, connection = q.HostContext.Plugin, q.HostContext.Connection
	}
	q.KindPriorities = scope.kindPriorities(plugin, connection, eligible)
	q.Allow = func(handle string) bool {
		row := a.byHandle[handle]
		return eligible[row.scope] && (scope.ID == "" || row.reference.Address.ID == scope.ID)
	}
	result := a.index.SearchContext(ctx, q)
	out.NameWordCount = result.NameWordCount
	out.Limited = out.Limited || result.Limited || len(result.Hits) > limit
	if size := min(limit, len(result.Hits)); size != 0 {
		out.Hits = make([]ObservedResourceHit, 0, size)
		for _, hit := range result.Hits[:size] {
			out.Hits = append(out.Hits, a.byHandle[hit.ID].hit(string(hit.Tier)))
		}
	}
}

func (scope ObservedResourceScope) kindPriorities(plugin, connection string, eligible map[*observedSearchScope]bool) map[string]namesearch.KindPriority {
	if plugin == "" || len(plugin) > maxObservedTypeVisualKey || len(scope.KindHints) > namesearch.MaxKindPriorities {
		return nil
	}
	declared := scope.KindHints[plugin].Priorities
	if len(declared) == 0 {
		return nil
	}
	remaining := namesearch.MaxKindPriorities
	for _, hint := range scope.KindHints {
		if len(hint.Priorities) > remaining {
			return nil
		}
		remaining -= len(hint.Priorities)
	}
	// Bind declarations to admitted native types, not folded type names,
	// provider labels, or names in another plugin's catalog.
	var priorities map[string]namesearch.KindPriority
	for candidate := range eligible {
		if candidate.key.pluginID != plugin || connection != "" && candidate.key.connectionID != connection || candidate.navigationKind == "" {
			continue
		}
		var priority namesearch.KindPriority
		switch declared[candidate.navigationKind] {
		case "low":
			priority = namesearch.LowKindPriority
		case "high":
			priority = namesearch.HighKindPriority
		default:
			continue
		}
		if priorities == nil {
			priorities = make(map[string]namesearch.KindPriority)
		}
		priorities[candidate.navigationKind] = priority
	}
	return priorities
}

// The engine can narrow its postings by a folded facet. Allow still checks
// the original byte-exact acquisition scope and ID before the result limit.
func observedSearchFacet(value string) string {
	if len(value) > maxObservedSearchQuery {
		return ""
	}
	return strings.TrimSpace(value)
}

func (s *ObservedResourceSearch) allowSearchScope(ctx context.Context, scope *observedSearchScope) bool {
	target := scope.key.target()
	if _, err := s.ctrl.boundary.Admit(ctx, observedSearchOperation, target); err != nil {
		return false
	}
	if scope.key.inventoryEpoch != 0 {
		if _, err := s.ctrl.boundary.Admit(ctx, inventoryAttachOperation, target); err != nil {
			return false
		}
	}
	_, err := s.ctrl.boundary.Admit(ctx, scope.key.operation, target)
	return err == nil
}

func (r *observedSearchRecord) hit(tier string) ObservedResourceHit {
	return ObservedResourceHit{Handle: r.handle, PluginID: r.address.pluginID, ConnectionID: r.address.connectionID,
		ResourceKey: r.reference.Address.Type, KindLabel: r.scope.key.kindName, ID: r.reference.Address.ID,
		ScopeValue: r.scopeValue, Name: r.name, AddressKey: r.address.addressKey, Tier: tier}
}

func unavailableObservedSearchResult() error {
	return resourcev2.NewError("UNAVAILABLE", "The observed resource is no longer available.")
}

func (s *ObservedResourceSearch) ResolveObservedResource(ctx context.Context, handle string) (ObservedResourceResolution, error) {
	var out ObservedResourceResolution
	var target invocation.Target
	ctx, principal, err := s.admit(ctx, observedResolveOperation, target)
	if err != nil {
		return out, err
	}
	if len(handle) != observedSearchHandleSize {
		err = unavailableObservedSearchResult()
	} else {
		out, err = s.resolve(ctx, principal, handle)
	}
	if err == nil && !s.callerCurrent(ctx, principal) {
		return ObservedResourceResolution{}, unavailableObservedSearchResult()
	}
	finishResource(ctx, &err)
	return out, err
}

func (s *ObservedResourceSearch) resolve(ctx context.Context, principal invocation.Principal, handle string) (ObservedResourceResolution, error) {
	var out ObservedResourceResolution
	c := s.ctrl
	st := &c.searchObservations
	row, claim := st.claim(principal, handle)
	if row == nil {
		return out, unavailableObservedSearchResult()
	}
	key := claim.scope.key
	route := resourcev2.AccessRoute{Connection: key.connectionID}
	resolveTarget := referenceTarget(key.pluginID, route, claim.reference)
	if !s.allowResolution(ctx, &claim, resolveTarget) {
		return out, unavailableObservedSearchResult()
	}
	c.pluginsMu.RLock()
	current := c.observedSearchScopeCurrentLocked(key)
	admission := catalogAdmission{generation: c.plugins[key.pluginID], epoch: sourceEpochSnapshot{Connection: key.connectionID, Epoch: key.epoch}}
	c.pluginsMu.RUnlock()
	if !current || !st.claimCurrent(ctx, row, &claim) {
		return out, unavailableObservedSearchResult()
	}
	// A matching address alone cannot verify the instance the window saw.
	if claim.reference.Incarnation == nil {
		st.rejectClaim(row, &claim, false)
		return out, unavailableObservedSearchResult()
	}
	// Get independently admits the exact reference and pins the catalog
	// revision as well as the expected native generation and route epoch.
	get := resourcev2.GetRequest{Route: route, Reference: copySourceReference(claim.reference), Representation: claim.representation}
	getCtx := context.WithValue(ctx, observedSearchGetCatalogKey{}, key.catalog)
	getCtx = resourcev2.WithCatalogRevision(getCtx, key.catalog.revision)
	read := st.beginRouteRead(key.pluginID, key.connectionID)
	defer st.endRouteRead(read)
	record, err := c.getExpected(getCtx, key.pluginID, HostGetRequest{TargetID: handle, Request: get}, &admission)
	if err != nil {
		if resourcev2.ErrorCode(err) == scopeCodeConnectionNotStarted {
			c.retireObservedStoppedRoute(key, read)
		} else if code, denied := sourceFailureClass(err); denied || code == "NOT_FOUND" || code == scopeCodeResetRequired || code == scopeCodeUnsupported {
			st.rejectClaim(row, &claim, code == "NOT_FOUND")
		}
		return out, unavailableObservedSearchResult()
	}
	if record.AddressKey != claim.address.addressKey || !sameIncarnation(record.Record.Reference.Incarnation, claim.reference.Incarnation) {
		st.rejectClaim(row, &claim, false)
		return out, unavailableObservedSearchResult()
	}
	if !s.allowResolution(ctx, &claim, resolveTarget) {
		return out, unavailableObservedSearchResult()
	}
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	if !c.observedSearchScopeCurrentLocked(key) || !st.claimCurrent(ctx, row, &claim) {
		return out, unavailableObservedSearchResult()
	}
	return ObservedResourceResolution{ObservedResourceHit: claim.hit(""), Reference: copySourceReference(claim.reference), Route: route}, nil
}

func (s *ObservedResourceSearch) allowResolution(ctx context.Context, claim *observedSearchRecord, exact invocation.Target) bool {
	scope := claim.scope
	target := scope.key.target()
	c := s.ctrl
	var err error
	if scope.key.inventoryEpoch != 0 {
		_, err = c.boundary.Admit(ctx, inventoryAttachOperation, target)
	}
	if err == nil {
		_, err = c.boundary.Admit(ctx, scope.key.operation, target)
	}
	if err != nil {
		if ctx.Err() == nil {
			st := &c.searchObservations
			st.mu.Lock()
			if scope.key.inventoryEpoch != 0 && claim.actor.scopes[scope.key] == scope {
				st.revokeInventoryScopeLocked(claim.actor, scope.key)
			} else {
				st.dropScopeLocked(claim.actor, scope)
			}
			st.mu.Unlock()
		}
		return false
	}
	if _, err := c.boundary.Admit(ctx, observedResolveOperation, target); err != nil {
		return false
	}
	_, err = c.boundary.Admit(ctx, observedResolveOperation, exact)
	return err == nil
}

func (st *observedSearchStore) claim(principal invocation.Principal, handle string) (*observedSearchRecord, observedSearchRecord) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.pruneLocked(time.Now())
	if actor := st.actors[principal.Owner()]; actor != nil && actor.principal == principal {
		if row := actor.byHandle[handle]; row != nil {
			return row, *row
		}
	}
	var empty observedSearchRecord
	return nil, empty
}

func (st *observedSearchStore) claimCurrentLocked(row, claim *observedSearchRecord) bool {
	if row.handle != claim.handle || row.actor.byHandle[claim.handle] != row || row.scope != claim.scope || row.representation != claim.representation {
		return false
	}
	if row.inventoryPrimary() {
		return time.Now().Before(row.inventory.deadline)
	}
	return row.isLive() || time.Now().Before(row.deadline)
}

func (st *observedSearchStore) claimCurrent(ctx context.Context, row, claim *observedSearchRecord) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return ctx.Err() == nil && st.claimCurrentLocked(row, claim)
}

func (st *observedSearchStore) rejectClaim(row, claim *observedSearchRecord, missing bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if row.revision == claim.revision && st.claimCurrentLocked(row, claim) {
		if missing && st.tracksInventoryLocked(row.actor, row.address.routeKey()) {
			st.recordRemovalLocked(row.address.routeKey(), row.actor.principal.Owner(), observedSearchRemoval{
				addressKey: row.address.addressKey, incarnation: row.reference.Incarnation,
			})
		}
		st.removeLocked(row)
	}
}

func (c *controller) retireObservedStoppedRoute(key observedSearchScopeKey, read observedSearchRouteRead) {
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	// A current stop retires the route even after its selecting window closes.
	if c.observedSearchScopeCurrentLocked(key) {
		c.searchObservations.dropRouteIfUnchanged(read)
	}
}
