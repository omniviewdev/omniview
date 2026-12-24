package resource

import (
	"context"
	"strings"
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
	// Incomplete means query work or evidence changes prevented a complete ranking.
	Incomplete bool `json:"incomplete"`
	// CoverageLimited means an observation or acquisition is known to be
	// partial. False does not certify coverage of the whole estate.
	CoverageLimited bool `json:"coverageLimited"`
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
	if principal := request.Principal(); principal.Kind() == invocation.KindWindow {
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
		var empty ObservedResourceSearchResult
		empty.Hits = []ObservedResourceHit{}
		return empty, unavailableObservedSearchResult()
	}
	if !searched && ctx.Err() == nil {
		out.NameWordCount = namesearch.NameWordCount(query)
	}
	finishResource(ctx, &err)
	return out, err
}

func (s *ObservedResourceSearch) search(ctx context.Context, principal invocation.Principal, query string, limit int, scope ObservedResourceScope, out *ObservedResourceSearchResult) bool {
	candidates := s.ctrl.searchObservations.candidateScopes(principal, scope)
	if candidates.actor == nil {
		return false
	}
	// Re-admit acquisition scopes, not documents. Policy runs without
	// either the search-store lock or the native generation lock.
	candidates.authorize(ctx, s)
	if ctx.Err() != nil {
		return false
	}
	q, passive, current := s.rankPassive(ctx, &candidates, scope, query, limit, out)
	if !current {
		return false
	}
	inventory, searched := candidates.rankInventory(ctx, q, scope.ID, out)
	searched = searched || len(candidates.passive) != 0
	candidates.authorizeDelivery(ctx, s, passive, inventory)
	s.deliverSearch(ctx, &candidates, passive, inventory, limit, out)
	return searched
}

func (scope ObservedResourceScope) query(query string, limit int, candidates *observedSearchCandidates) namesearch.Query {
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
	q.KindPriorities = scope.kindPriorities(plugin, connection, candidates)
	return q
}

func (scope ObservedResourceScope) kindPriorities(plugin, connection string, candidates *observedSearchCandidates) map[string]namesearch.KindPriority {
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
	add := func(key observedSearchScopeKey, navigationKind string) {
		if key.pluginID != plugin || connection != "" && key.connectionID != connection || navigationKind == "" {
			return
		}
		var priority namesearch.KindPriority
		switch declared[navigationKind] {
		case "low":
			priority = namesearch.LowKindPriority
		case "high":
			priority = namesearch.HighKindPriority
		default:
			return
		}
		if priorities == nil {
			priorities = make(map[string]namesearch.KindPriority)
		}
		priorities[navigationKind] = priority
	}
	for candidate := range candidates.passive {
		add(candidate.key, candidate.navigationKind)
	}
	for _, entry := range candidates.inventory {
		add(entry.scope.key, entry.scope.navigationKind)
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

func (s *ObservedResourceSearch) allowSearchScope(ctx context.Context, key observedSearchScopeKey) bool {
	target := key.target()
	if _, err := s.ctrl.boundary.Admit(ctx, observedSearchOperation, target); err != nil {
		return false
	}
	return s.allowSearchAcquisition(ctx, key, target)
}

func (s *ObservedResourceSearch) allowSearchAcquisition(ctx context.Context, key observedSearchScopeKey, target invocation.Target) bool {
	if key.inventoryEpoch != 0 {
		if _, err := s.ctrl.boundary.Admit(ctx, inventoryAttachOperation, target); err != nil {
			return false
		}
	}
	_, err := s.ctrl.boundary.Admit(ctx, key.operation, target)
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
	claim := st.claim(ctx, principal, handle)
	if claim.actor == nil {
		return out, unavailableObservedSearchResult()
	}
	key := claim.key()
	route := resourcev2.AccessRoute{Connection: key.connectionID}
	resolveTarget := referenceTarget(key.pluginID, route, claim.reference)
	if !s.allowResolution(ctx, &claim, resolveTarget) || !s.callerCurrent(ctx, principal) {
		return out, unavailableObservedSearchResult()
	}
	admission, current := c.observedClaimAdmission(ctx, &claim, false)
	if !current {
		return out, unavailableObservedSearchResult()
	}
	// Get independently admits the exact reference and pins the catalog
	// revision as well as the expected native generation and route epoch.
	get := resourcev2.GetRequest{Route: route, Reference: copySourceReference(claim.reference), Representation: claim.representation}
	getCtx := context.WithValue(ctx, observedSearchGetCatalogKey{}, key.catalog)
	getCtx = resourcev2.WithCatalogRevision(getCtx, key.catalog.revision)
	var check observedSearchGetCheck
	read := st.beginRouteRead(key.pluginID, key.connectionID)
	defer st.endRouteRead(read)
	claim.dispatch.read = read
	check.addressKey = claim.hit.AddressKey
	check.current = func(ctx context.Context) bool {
		if !s.callerCurrent(ctx, principal) || !s.allowResolution(ctx, &claim, resolveTarget) {
			return false
		}
		_, valid := c.observedClaimAdmission(ctx, &claim, true)
		return valid
	}
	getCtx = context.WithValue(getCtx, observedSearchGetClaimKey{}, &check)
	record, err := c.getExpected(getCtx, key.pluginID, HostGetRequest{TargetID: handle, Request: get}, &admission)
	if err != nil {
		c.retireFailedObservedGet(ctx, &claim, read, check.contradicted, err)
		return out, unavailableObservedSearchResult()
	}
	// The instance the window saw, where its record states one, else the record at its address that still states none. A type that states no incarnation says nothing of a replacement, so its page shows what is at the address now.
	if record.AddressKey != claim.hit.AddressKey || !sameIncarnation(record.Record.Reference.Incarnation, claim.reference.Incarnation) {
		// A claim that states no incarnation is not contradicted by a record that states one: to retire every observation at the address would retire that record's own.
		c.rejectObservedClaim(ctx, &claim, record.AddressKey == claim.hit.AddressKey && claim.reference.Incarnation != nil)
		return out, unavailableObservedSearchResult()
	}
	if !s.allowResolution(ctx, &claim, resolveTarget) {
		return out, unavailableObservedSearchResult()
	}
	if _, current = c.observedClaimAdmission(ctx, &claim, false); !current {
		return out, unavailableObservedSearchResult()
	}
	return ObservedResourceResolution{ObservedResourceHit: claim.hit, Reference: copySourceReference(claim.reference), Route: route}, nil
}

func (s *ObservedResourceSearch) allowResolution(ctx context.Context, claim *observedResourceClaim, exact invocation.Target) bool {
	key := claim.key()
	target := key.target()
	c := s.ctrl
	if !s.allowSearchAcquisition(ctx, key, target) {
		if ctx.Err() == nil {
			c.searchObservations.revokeClaimScope(claim)
		}
		return false
	}
	if _, err := c.boundary.Admit(ctx, observedResolveOperation, target); err != nil {
		return false
	}
	_, err := c.boundary.Admit(ctx, observedResolveOperation, exact)
	return err == nil
}

func (c *controller) retireFailedObservedGet(ctx context.Context, claim *observedResourceClaim, read observedSearchRouteRead, contradicted bool, err error) {
	switch {
	case resourcev2.ErrorCode(err) == scopeCodeConnectionNotStarted:
		c.retireObservedStoppedRoute(claim.key(), read)
	case contradicted:
		c.rejectObservedClaim(ctx, claim, true)
	default:
		if code, denied := sourceFailureClass(err); denied || code == scopeCodeResetRequired || code == scopeCodeUnsupported {
			c.rejectObservedClaim(ctx, claim, false)
		}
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
