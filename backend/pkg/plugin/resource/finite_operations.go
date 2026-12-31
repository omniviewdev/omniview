package resource

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	"github.com/omniviewdev/omniview/backend/pkg/writegate"
	"github.com/omniviewdev/omniview/internal/telemetry"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

func connectionForRoute(route resourcev2.AccessRoute) *sdktypes.Connection {
	if route.Connection == "" {
		return nil
	}
	return &sdktypes.Connection{ID: route.Connection}
}

type sourceEpochKey struct{}
type sourceEpochSnapshot struct {
	Connection string
	Epoch      uint64
}

// The host's refusals of a call whose connection changes under it. A plugin's own error is neither, whatever its class.
var (
	errRouteChanging = resourcev2.NewError("UNAVAILABLE", "Connection configuration is changing.")
	errRouteChanged  = resourcev2.NewError("RESET_REQUIRED", "Connection configuration changed.")
)

// operationGeneration joins native plugin ownership to the actual invocation.
// A target label is never consulted for authorization, lookup, or source access.
func (g *generations) operationGeneration(ctx context.Context, pluginID string, route resourcev2.AccessRoute) (ResourceProvider, *pluginState, context.Context, func(), error) {
	return g.operationGenerationExpected(ctx, pluginID, route, nil)
}

// Expected admission is checked under the same lock that captures the new
// operation epoch. Stale work must never promote itself across a profile reset.
func (g *generations) operationGenerationExpected(ctx context.Context, pluginID string, route resourcev2.AccessRoute, expected *catalogAdmission) (ResourceProvider, *pluginState, context.Context, func(), error) {
	if observed, ok := ctx.Value(observationKey{}).(Observation); ok {
		if observed.plugin != pluginID || observed.route != route {
			return nil, nil, nil, nil, resourcev2.NewError("RESET_REQUIRED", "Advertised resource route changed.")
		}
		if expected != nil && *expected != observed.admission {
			return nil, nil, nil, nil, resourcev2.NewError("RESET_REQUIRED", "Conflicting retained source observations.")
		}
		expected = &observed.admission
	}
	g.pluginsMu.RLock()
	generation := g.plugins[pluginID]
	if generation == nil || generation.provider == nil || generation.ctx == nil {
		g.pluginsMu.RUnlock()
		return nil, nil, nil, nil, apperror.PluginNotFound(pluginID)
	}
	if expected != nil && (generation != expected.generation || expected.epoch.Connection != route.Connection || generation.sourceEpoch[route.Connection] != expected.epoch.Epoch) {
		g.pluginsMu.RUnlock()
		return nil, nil, nil, nil, resourcev2.NewError("RESET_REQUIRED", "Expected source generation retired before acquisition.")
	}
	if generation.sourceTransitioning(route.Connection) {
		g.pluginsMu.RUnlock()
		return nil, nil, nil, nil, errRouteChanging
	}
	epoch := sourceEpochSnapshot{Connection: route.Connection, Epoch: generation.sourceEpoch[route.Connection]}
	provider := generation.provider
	operationCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(generation.ctx, cancel)
	g.pluginsMu.RUnlock()
	request, _ := invocation.FromContext(ctx)
	operationCtx = resourcev2.WithSession(operationCtx, resourcev2.Session{Connection: connectionForRoute(route), PluginConfig: nil, RequestID: request.ID(), RequesterID: string(request.Principal().Kind()), PluginID: pluginID, Values: nil})
	operationCtx = context.WithValue(operationCtx, sourceEpochKey{}, epoch)
	cleanup := func() { stop(); cancel() }
	if err := operationCtx.Err(); err != nil {
		cleanup()
		return nil, nil, nil, nil, err
	}
	return provider, generation, operationCtx, cleanup, nil
}

func (g *generations) currentGeneration(ctx context.Context, pluginID string, generation *pluginState) error {
	g.pluginsMu.RLock()
	defer g.pluginsMu.RUnlock()
	return g.currentGenerationLocked(ctx, pluginID, generation)
}

// Caller holds pluginsMu at the final mutation fence; never recursively RLock.
func (g *generations) currentGenerationLocked(ctx context.Context, pluginID string, generation *pluginState) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if generation == nil || g.plugins[pluginID] != generation || generation.provider == nil {
		return resourcev2.NewError("RESET_REQUIRED", "Provider generation retired.")
	}
	if epoch, ok := ctx.Value(sourceEpochKey{}).(sourceEpochSnapshot); ok && generation.sourceEpoch[epoch.Connection] != epoch.Epoch {
		return errRouteChanged
	}
	if epoch, ok := ctx.Value(sourceEpochKey{}).(sourceEpochSnapshot); ok && generation.sourceTransitioning(epoch.Connection) {
		return errRouteChanging
	}
	return nil
}

func (c *controller) admitOperationCatalog(ctx context.Context, pluginID string, provider ResourceProvider, generation *pluginState, route resourcev2.AccessRoute, authority, canonicalProvider string, request any) (context.Context, resourcev2.ResourceType, error) {
	defer c.beginCatalogRead()()
	catalog, read, err := c.askCatalog(ctx, provider, resourcev2.CatalogRequest{Route: route, Refresh: false})
	if err != nil {
		return ctx, resourcev2.ResourceType{}, err
	}
	return c.admitFetchedOperationCatalog(ctx, pluginID, generation, route, catalog, read, authority, canonicalProvider, request, nil)
}

func (c *controller) admitFetchedOperationCatalog(ctx context.Context, pluginID string, generation *pluginState, route resourcev2.AccessRoute, catalog resourcev2.Catalog, read uint64, authority, canonicalProvider string, request any, expectedCatalog *observedSearchCatalog) (context.Context, resourcev2.ResourceType, error) {
	expected := catalogBindingExpectation{revision: expectedCatalog, authorityChanges: nil, input: nil}
	return c.admitBoundOperationCatalog(ctx, pluginID, generation, route, catalog, read, authority, canonicalProvider, request, expected, nil)
}

func (c *controller) admitBoundOperationCatalog(ctx context.Context, pluginID string, generation *pluginState, route resourcev2.AccessRoute, catalog resourcev2.Catalog, read uint64, authority, canonicalProvider string, request any, expected catalogBindingExpectation, stamp *actions.Stamp) (context.Context, resourcev2.ResourceType, error) {
	if err := resourcev2.ValidateCatalog(catalog); err != nil {
		return ctx, resourcev2.ResourceType{}, err
	}
	if err := checkObservedCatalog(ctx, pluginID, route, catalog); err != nil {
		return ctx, resourcev2.ResourceType{}, err
	}
	if err := c.currentGeneration(ctx, pluginID, generation); err != nil {
		return ctx, resourcev2.ResourceType{}, err
	}
	c.observeReadCatalog(ctx, pluginID, route, captureCatalogAdmission(ctx, generation), catalog, read)
	// A changed catalog need not support the old plan's operation. Observe
	// it under the plan's stamp, then require replanning instead of dispatch.
	changed := expected.revision != nil && catalog.Revision != expected.revision.revision
	var descriptor resourcev2.ResourceType
	if !changed {
		var err error
		descriptor, err = resourcev2.AdmitCatalogOperation(catalog, request)
		if err != nil {
			return ctx, resourcev2.ResourceType{}, err
		}
	}
	admission := catalogAcquisition{catalogAdmission: captureCatalogAdmission(ctx, generation), read: read}
	authorities, err := c.resolveCatalogAuthoritySetWithProof(ctx, pluginID, route, catalog, admission, expected)
	if err != nil {
		return ctx, resourcev2.ResourceType{}, err
	}
	if changed {
		return ctx, resourcev2.ResourceType{}, errEstateInventoryReset
	}
	if catalog.Provider != canonicalProvider {
		return ctx, resourcev2.ResourceType{}, resourcev2.NewError("INVALID_REQUEST", "Request provider is not bound to this route.")
	}
	if authorities.byType[descriptor.Type].Authority != authority {
		return ctx, resourcev2.ResourceType{}, errRouteChanged
	}
	if stamp != nil {
		*stamp = admission.actionStamp(authorities.stamp, authorities.binding, authorities.authorityChanges)
	}
	return resourcev2.WithCatalogRevision(ctx, catalog.Revision), descriptor, nil
}

func (c *controller) Get(ctx context.Context, pluginID string, input HostGetRequest) (_ viewdata.HostRecord, retErr error) {
	ctx, end := h3StartOperation(
		ctx,
		"resource.Get",
		attribute.String("plugin_id", pluginID),
		telemetryutil.ConnectionID(input.Request.Route.Connection),
		attribute.String("resource_type", input.Request.Reference.Address.Type),
	)
	defer end(&retErr)
	ctx = telemetry.WithPlugin(ctx, pluginID)
	op := telemetry.BeginOperation(ctx, "resource", "get")
	defer func() { op.End(retErr) }()
	return c.getExpected(ctx, pluginID, input, nil)
}

// A native caller with an observed route epoch must not dispatch Get on its replacement.
// Keep the same catalog, authority, Get permission, provider and delivery checks as an ordinary Get.
func (c *controller) getExpected(ctx context.Context, pluginID string, input HostGetRequest, expected *catalogAdmission) (viewdata.HostRecord, error) {
	request := input.Request
	ctx, err := c.admit(ctx, "resource.Get", referenceTarget(pluginID, request.Route, request.Reference))
	if err != nil {
		var noRecord viewdata.HostRecord
		return noRecord, err
	}
	result, operationErr := c.getAdmitted(ctx, pluginID, &input, expected)
	finishResource(ctx, &operationErr)
	return result, operationErr
}

func (c *controller) getAdmitted(ctx context.Context, pluginID string, input *HostGetRequest, expected *catalogAdmission) (viewdata.HostRecord, error) {
	var noRecord viewdata.HostRecord
	request := input.Request
	if err := validateGetInput(input); err != nil {
		return noRecord, err
	}
	provider, generation, ctx, cleanup, err := c.operationGenerationExpected(ctx, pluginID, request.Route, expected)
	if err != nil {
		return noRecord, err
	}
	defer cleanup()
	getter, ok := provider.(resourcev2.Getter)
	if !ok {
		return noRecord, resourcev2.NewError("UNSUPPORTED", "Get is not supported.")
	}
	ctx, descriptor, err := c.admitOperationCatalog(ctx, pluginID, provider, generation, request.Route, request.Reference.Address.Authority, request.Reference.Address.Provider, request)
	if err != nil {
		return noRecord, err
	}
	target, err := exactReadTarget(request, descriptor)
	if err != nil {
		return noRecord, err
	}
	exactTarget := referenceQueryTarget(pluginID, target, request.Reference)
	ctx, err = c.boundary.Reauthorize(ctx, exactTarget)
	if err != nil {
		return noRecord, err
	}
	if err = c.currentGetGeneration(ctx, pluginID, generation, request.Route); err != nil {
		return noRecord, err
	}
	check, _ := ctx.Value(observedSearchGetClaimKey{}).(*observedSearchGetCheck)
	if check != nil && !check.current(ctx) {
		return noRecord, unavailableObservedSearchResult()
	}
	record, err := getter.Get(ctx, request)
	if err != nil {
		check.noteGetFailure(err)
		c.checkConnectionError(pluginID, generation, err)
		return noRecord, err
	}
	if err = resourcev2.ValidateOperationResult(request, record, descriptor); err != nil {
		check.noteInvalidResult(err, request.Reference.Incarnation, record.Reference)
		return noRecord, err
	}
	if err = c.currentGeneration(ctx, pluginID, generation); err != nil {
		return noRecord, err
	}
	if err = c.validateReference(ctx, pluginID, request.Route, record.Reference); err != nil {
		return noRecord, err
	}
	// An observation-backed Get may wait on the provider. Re-admit its exact
	// query scope before returning evidence to the caller.
	if expected != nil {
		if ctx, err = c.boundary.Reauthorize(ctx, exactTarget); err != nil {
			return noRecord, err
		}
	}
	principal, _ := invocation.FromContext(ctx)
	out, err := envelopeRecord(generation.generationID, principal.Principal().Owner(), input.TargetID, target, record)
	if err != nil {
		return noRecord, err
	}
	out.Visuals = c.visualsOf(out.AddressKey)
	if err = c.getStillCurrent(ctx, pluginID, request.Route, generation, record.Reference); err != nil {
		return noRecord, err
	}
	telemetry.RecordResourceRecords(ctx, "get", 1)
	return out, nil
}

func validateGetInput(input *HostGetRequest) error {
	if err := validateTargetLabel(input.TargetID); err != nil {
		return err
	}
	return resourcev2.ValidateGetRequest(input.Request)
}

// getStillCurrent says that the generation and the reference that a Get read are still the plugin's current, before the record is given to the caller.
func (c *controller) getStillCurrent(ctx context.Context, pluginID string, route resourcev2.AccessRoute, generation *pluginState, reference resourcev2.ResourceReference) error {
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	if err := c.currentGenerationLocked(ctx, pluginID, generation); err != nil {
		return err
	}
	if !c.referenceCurrentLocked(pluginID, route, reference) {
		return resourcev2.NewError("RESET_REQUIRED", "Resource authority retired before delivery.")
	}
	return nil
}

func exactReadTarget(request resourcev2.GetRequest, descriptor resourcev2.ResourceType) (resourcev2.ReadTarget, error) {
	scope, err := resourcev2.ScopeForAddress(request.Reference.Address, descriptor)
	if err != nil {
		return resourcev2.ReadTarget{}, err
	}
	return resourcev2.ReadTarget{Route: request.Route, Provider: request.Reference.Address.Provider, Authority: request.Reference.Address.Authority, Type: request.Reference.Address.Type, Scope: scope, Representation: request.Representation}, nil
}

func (c *controller) Enumerate(ctx context.Context, pluginID string, input HostEnumerateRequest) (HostSourcePage, error) {
	defer c.pageLoading(ctx, pluginID, input.Request.Target.Route.Connection)()
	return c.enumerate(ctx, pluginID, input, nil, nil)
}

func (c *controller) enumerateInventory(ctx context.Context, pluginID string, input HostEnumerateRequest, run *inventorySearchRun) (SourcePageMetadata, inventoryPageAdmission, error) {
	var admission inventoryPageAdmission
	page, err := c.enumerate(ctx, pluginID, input, run, &admission)
	return page.SourcePage, admission, err
}

type enumerationObservation struct {
	inventory *inventorySearchRun
	expected  *catalogAdmission
	read      observedSearchRouteRead
	catalog   observedSearchCatalog
	shared    estateInventoryShared
}

func (c *controller) enumerate(ctx context.Context, pluginID string, input HostEnumerateRequest, inventory *inventorySearchRun, inventoryAdmission *inventoryPageAdmission) (HostSourcePage, error) {
	ctx, end := h3StartOperation(
		ctx,
		"resource.Enumerate",
		attribute.String("plugin_id", pluginID),
		telemetryutil.ConnectionID(input.Request.Target.Route.Connection),
		attribute.String("resource_type", input.Request.Target.Type),
	)
	var err error
	defer end(&err)
	ctx = telemetry.WithPlugin(ctx, pluginID)
	request := input.Request
	var search enumerationObservation
	search.inventory = inventory
	op := telemetry.BeginOperation(ctx, "resource", "enumerate")
	defer func() { op.End(err) }()
	target := readTarget(pluginID, request.Target)
	ctx, err = c.admit(ctx, "resource.Enumerate", target)
	if err != nil {
		search.denyAdmission(ctx, pluginID, request.Target, target.Scope["query-scope"])
		var empty HostSourcePage
		return empty, err
	}
	page, err := c.enumerateAdmitted(ctx, pluginID, input, &search, target.Scope["query-scope"], inventoryAdmission)
	// A fenced inventory commit is already visible. A work deadline that
	// fires afterward cannot turn its admission into a retry.
	if inventory == nil || err != nil {
		finishResource(ctx, &err)
	}
	return page, err
}

func (c *controller) enumerateAdmitted(ctx context.Context, pluginID string, input HostEnumerateRequest, search *enumerationObservation, queryScope string, inventoryAdmission *inventoryPageAdmission) (HostSourcePage, error) {
	var empty HostSourcePage
	request := input.Request
	if err := validateTargetLabel(input.TargetID); err != nil {
		return empty, err
	}
	if err := resourcev2.ValidateEnumerateRequest(request); err != nil {
		return empty, err
	}
	if err := search.admitInventory(ctx, c, pluginID, request.Target, queryScope); err != nil {
		return empty, err
	}
	provider, generation, ctx, cleanup, err := c.operationGenerationExpected(ctx, pluginID, request.Target.Route, search.expected)
	if err != nil {
		return empty, err
	}
	defer cleanup()
	return c.enumeratePage(ctx, pluginID, input, provider, generation, search, inventoryAdmission)
}

func (search *enumerationObservation) denyAdmission(ctx context.Context, pluginID string, target resourcev2.ReadTarget, queryScope string) {
	if search.inventory == nil || ctx.Err() != nil {
		return
	}
	if caller, ok := invocation.FromContext(ctx); ok && search.inventory.matches(caller.Principal(), pluginID, target, queryScope) {
		search.inventory.Revoke()
	}
}

func (search *enumerationObservation) admitInventory(ctx context.Context, c *controller, pluginID string, target resourcev2.ReadTarget, queryScope string) error {
	if search.inventory == nil {
		return nil
	}
	caller, _ := invocation.FromContext(ctx)
	if !search.inventory.matches(caller.Principal(), pluginID, target, queryScope) {
		return resourcev2.NewError("FORBIDDEN", "Inventory acquisition does not match this window or target.")
	}
	read, admission, err := c.inventorySearchDispatch(ctx, search.inventory, false)
	search.read, search.expected = read, &admission
	return err
}

func (search *enumerationObservation) beforeDispatch(ctx context.Context, c *controller, pluginID string, generation *pluginState, route resourcev2.AccessRoute) error {
	search.catalog = c.observedSearchCatalogFor(ctx, pluginID, generation, route)
	if search.inventory == nil {
		c.searchObservations.beginRoutePage(&search.read)
		return nil
	}
	if search.catalog != search.inventory.scope.key.catalog {
		return retiredInventorySearch()
	}
	read, _, err := c.inventorySearchDispatch(ctx, search.inventory, true)
	search.read = read
	return err
}

func (search *enumerationObservation) failure(ctx context.Context, c *controller, pluginID string, generation *pluginState, target resourcev2.ReadTarget, err error) {
	if search.inventory != nil {
		c.inventorySearchFailure(ctx, search.inventory, search.read, err)
		return
	}
	c.observeSearchPageFailure(ctx, pluginID, generation, target, search.catalog, search.read, err)
}

func (c *controller) enumeratePage(ctx context.Context, pluginID string, input HostEnumerateRequest, provider ResourceProvider, generation *pluginState, search *enumerationObservation, admission *inventoryPageAdmission) (HostSourcePage, error) {
	var empty HostSourcePage
	request := input.Request
	enumerator, ok := provider.(resourcev2.Enumerator)
	if !ok {
		return empty, resourcev2.NewError("UNSUPPORTED", "Enumeration is not supported.")
	}
	if search.inventory == nil {
		search.read = c.beginObservedSearchRead(ctx, pluginID, request.Target)
		defer func() { c.searchObservations.endRouteRead(search.read) }()
		search.catalog = c.observedSearchCatalogState(ctx, pluginID, generation, request.Target.Route)
	}
	search.shared = c.sharedInventoryPage(ctx, provider, generation, search.inventory, request)
	var descriptor resourcev2.ResourceType
	var err error
	if search.shared.page != nil {
		// The page key proves the exact catalog and target. No provider
		// descriptor needs to be retained after validating the original page.
		ctx = resourcev2.WithCatalogRevision(ctx, search.inventory.scope.key.catalog.revision)
	} else {
		ctx, descriptor, err = c.admitEnumerationCatalog(ctx, pluginID, provider, generation, request, search.inventory)
		if err == nil && search.inventory != nil && !slices.Equal(descriptor.IdentityDimensions, search.inventory.scope.shape.identities) {
			err = errInventoryCatalogChanged
		}
	}
	if err != nil {
		search.failure(ctx, c, pluginID, generation, request.Target, err)
		return empty, err
	}
	if err = search.beforeDispatch(ctx, c, pluginID, generation, request.Target.Route); err != nil {
		return empty, err
	}
	if search.shared.page != nil {
		return c.handOffPage(ctx, pluginID, generation, request, search, admission)
	}
	held, isHeld, err := c.heldInventoryPage(ctx, pluginID, generation, descriptor, search.inventory, request)
	if err != nil {
		return empty, err
	}
	if isHeld {
		return c.admitInventoryPage(ctx, search.inventory, held, admission)
	}
	reach, release := search.reach(ctx, generation)
	page, err := enumerator.Enumerate(reach, request)
	cut := reach.Err() != nil
	release()
	if err != nil {
		search.keepFailure(cut, err, false)
		search.failure(ctx, c, pluginID, generation, request.Target, err)
		c.checkConnectionError(pluginID, generation, err)
		return empty, err
	}
	if err = resourcev2.ValidateOperationResult(request, page, descriptor); err != nil {
		search.keepFailure(cut, err, true)
		return empty, err
	}
	search.keepPage(page)
	if err = c.currentGeneration(ctx, pluginID, generation); err != nil {
		return empty, err
	}
	if search.inventory != nil {
		telemetry.RecordResourceRecords(ctx, "enumerate", int64(len(page.Records)))
		return c.admitInventoryPage(ctx, search.inventory, page, admission)
	}
	out, err := c.hostPage(ctx, generation, input.TargetID, request.Target, page)
	if err != nil {
		return empty, err
	}
	if err = c.currentGeneration(ctx, pluginID, generation); err != nil {
		return empty, err
	}
	c.observeSearchPage(ctx, pluginID, generation, request.Target, search.catalog, search.read, descriptor.DisplayName, &out)
	telemetry.RecordResourceRecords(ctx, "enumerate", int64(len(out.Records)))
	return out, nil
}

func (c *controller) NativeQuery(ctx context.Context, pluginID string, input HostNativeQueryRequest) (_result HostSourcePage, retErr error) {
	ctx, end := h3StartOperation(
		ctx,
		"resource.NativeQuery",
		attribute.String("plugin_id", pluginID),
		telemetryutil.ConnectionID(input.Request.Target.Route.Connection),
		attribute.String("resource_type", input.Request.Target.Type),
	)
	defer end(&retErr)
	ctx = telemetry.WithPlugin(ctx, pluginID)
	op := telemetry.BeginOperation(ctx, "resource", "query")
	defer func() { op.End(retErr) }()
	request := input.Request
	ctx, err := c.admit(ctx, "resource.NativeQuery", readTarget(pluginID, request.Target))
	if err != nil {
		return _result, err
	}
	defer finishResource(ctx, &retErr)
	if err := validateTargetLabel(input.TargetID); err != nil {
		return _result, err
	}
	if err := resourcev2.ValidateNativeQueryRequest(request); err != nil {
		return _result, err
	}
	provider, generation, ctx, cleanup, err := c.operationGeneration(ctx, pluginID, request.Target.Route)
	if err != nil {
		return _result, err
	}
	defer cleanup()
	querier, ok := provider.(resourcev2.NativeQuerier)
	if !ok {
		return _result, resourcev2.NewError("UNSUPPORTED", "Native query is not supported.")
	}
	searchRead := c.beginObservedSearchRead(ctx, pluginID, request.Target)
	defer func() { c.searchObservations.endRouteRead(searchRead) }()
	beforeCatalog := c.observedSearchCatalogState(ctx, pluginID, generation, request.Target.Route)
	ctx, descriptor, err := c.admitOperationCatalog(ctx, pluginID, provider, generation, request.Target.Route, request.Target.Authority, request.Target.Provider, request)
	if err != nil {
		c.observeSearchPageFailure(ctx, pluginID, generation, request.Target, beforeCatalog, searchRead, err)
		return _result, err
	}
	if err := resourcev2.ValidateNativeQueryInput(descriptor, request); err != nil {
		return _result, err
	}
	searchCatalog := c.observedSearchCatalogFor(ctx, pluginID, generation, request.Target.Route)
	c.searchObservations.beginRoutePage(&searchRead)
	page, err := querier.NativeQuery(ctx, request)
	if err != nil {
		c.observeSearchPageFailure(ctx, pluginID, generation, request.Target, searchCatalog, searchRead, err)
		c.checkConnectionError(pluginID, generation, err)
		return _result, err
	}
	if err := resourcev2.ValidateOperationResult(request, page, descriptor); err != nil {
		return _result, err
	}
	if err := c.currentGeneration(ctx, pluginID, generation); err != nil {
		return _result, err
	}
	out, err := c.hostPage(ctx, generation, input.TargetID, request.Target, page)
	if err != nil {
		return _result, err
	}
	if err := c.currentGeneration(ctx, pluginID, generation); err != nil {
		return _result, err
	}
	c.observeSearchPage(ctx, pluginID, generation, request.Target, searchCatalog, searchRead, descriptor.DisplayName, &out)
	telemetry.RecordResourceRecords(ctx, "query", int64(len(out.Records)))
	return out, nil
}

func (c *controller) hostPage(ctx context.Context, generation *pluginState, targetID string, target resourcev2.ReadTarget, page resourcev2.SourcePage) (HostSourcePage, error) {
	principal, _ := invocation.FromContext(ctx)
	out := HostSourcePage{Records: make([]viewdata.HostRecord, 0, len(page.Records)), SourcePage: sourcePageMetadata(page)}
	for _, record := range page.Records {
		if err := ctx.Err(); err != nil {
			return HostSourcePage{}, err
		}
		row, err := envelopeRecord(generation.generationID, principal.Principal().Owner(), targetID, target, record)
		if err != nil {
			return HostSourcePage{}, err
		}
		row.Visuals = c.visualsOf(row.AddressKey)
		out.Records = append(out.Records, row)
	}
	return out, nil
}

func sourcePageMetadata(page resourcev2.SourcePage) SourcePageMetadata {
	return SourcePageMetadata{NextCursor: page.NextCursor, Count: page.Count, Coverage: page.Coverage, Consistency: page.Consistency, SourceRevision: page.SourceRevision}
}

func (c *controller) Mutate(ctx context.Context, pluginID string, request resourcev2.MutationRequest) (_result resourcev2.Record, retErr error) {
	ctx, end := h3StartOperation(
		ctx,
		"resource.Mutate",
		attribute.String("plugin_id", pluginID),
		telemetryutil.ConnectionID(request.Route.Connection),
		attribute.String("resource_type", request.Reference.Address.Type),
	)
	defer end(&retErr)
	ctx = telemetry.WithPlugin(ctx, pluginID)
	op := telemetry.BeginOperation(ctx, "resource", "mutate")
	defer func() { op.End(retErr) }()
	var sent bool
	var consent *actions.DeleteConsent
	defer func() {
		deletion := request.Operation == string(resourcev2.OperationDelete)
		finishMutation(retErr, sent, deletion, consent)
		if sent && !deletion && !request.DryRun { // The end of a delete is that of its run.
			c.sources.wroteWithoutRun(pluginID, request)
		}
	}()
	ctx, err := c.admit(ctx, "resource.Mutate", mutationTarget(pluginID, request))
	if err != nil {
		return _result, err
	}
	defer finishResource(ctx, &retErr)
	if err := resourcev2.ValidateMutationRequest(request); err != nil {
		return _result, err
	}
	// Not an update: its CONFLICT is of the revision that it was made from.
	if request.Operation == string(resourcev2.OperationDelete) {
		if err = (actionHost{c}).ConnectionMoved(pluginID, request.Route.Connection); err != nil {
			return _result, err
		}
	}
	provider, generation, ctx, cleanup, err := c.operationGeneration(ctx, pluginID, request.Route)
	if err != nil {
		return _result, err
	}
	defer cleanup()
	mutator, ok := provider.(resourcev2.Mutator)
	if !ok {
		return _result, resourcev2.NewError("UNSUPPORTED", "Mutation is not supported.")
	}
	invoked, _ := invocation.FromContext(ctx)
	human, err := mutationCaller(invoked.Principal().Kind())
	if err != nil {
		return _result, err
	}
	// A page creates through [controller.RunCreate], which asks, saves and follows. The relay asks about an agent's itself.
	if human && request.Operation == string(resourcev2.OperationCreate) {
		return _result, resourcev2.NewError("UNSUPPORTED", "Use the create of the page.")
	}
	needsConsent := human && actions.MutationRequiresConfirmation(request.Operation)
	if request.Operation == mutationUpdate {
		// The schema that guards the update is read under the catalog that admits it, not another of its own.
		var release func()
		ctx, release = WithReleasableAdmissionBatch(ctx)
		defer release()
	}
	source := actionCatalogSource{ctrl: c, plugin: pluginID, route: request.Route, provider: provider, admission: captureCatalogAdmission(ctx, generation)}
	var stamp actions.Stamp
	unread := ctx
	ctx, descriptor, err := c.admitMutation(ctx, source, request, &stamp)
	if err != nil {
		return _result, err
	}

	if needsConsent {
		request, descriptor, consent, err = c.confirmDelete(unread, source, &stamp, request, descriptor)
		if err != nil {
			return _result, err
		}
		ctx = resourcev2.WithCatalogRevision(unread, stamp.Revision)
	}
	stillCleared := func() error { return nil }
	if request.Operation == mutationUpdate {
		if request, stillCleared, err = c.guardWriteOnly(ctx, source, generation, descriptor, request, stamp); err != nil {
			return _result, err
		}
	}
	var proof *actions.Stamp
	if needsConsent {
		proof = &stamp
	}
	if err = c.commitMutation(ctx, source, proof, human, consent); err != nil {
		return _result, err
	}
	// Last: the recheck above can wait, and what cleared an update can change while it does.
	if err = stillCleared(); err != nil {
		return _result, err
	}
	// Nothing else ends a write that no window's call ends.
	write, stop := context.WithTimeout(ctx, actions.ExecutionDeadline)
	defer stop()
	write, answered, err := c.AwaitWrite(write, pluginID, "", writeLabel(request), nil)
	defer answered()
	if err != nil {
		return _result, err
	}
	pass, err := c.mayWrite(write, pluginID, request.Route.Connection)
	if err != nil {
		return _result, err
	}
	// From here the window's call ends it no more; a call that ended before this, while the gate was asked too, sends nothing.
	if err = actions.KeepRunning(ctx); err != nil {
		return _result, err
	}
	sent = true
	if request.Operation == string(resourcev2.OperationDelete) {
		actions.MarkDeleteDispatched(ctx, consent)
	}
	var result resourcev2.Record
	if needsConsent {
		var asked offered
		asked.descriptor, asked.stamp = descriptor, stamp
		result, err = c.dispatchOnceMore(write, unread, pass, source, mutator, asked, request)
	} else {
		result, err = c.dispatchMutation(write, pass, source, mutator, request, descriptor)
	}
	if err == nil && request.Operation == string(resourcev2.OperationDelete) &&
		request.Reference.Incarnation == nil && result.Reference.Incarnation != nil {
		actions.BindDeleteResultReference(ctx, consent, result.Reference)
	}
	return result, err
}

// writeLabel names a mutation in the question of an end.
func writeLabel(request resourcev2.MutationRequest) string {
	if request.Operation == "" {
		return request.Reference.Address.ID
	}
	return strings.ToUpper(request.Operation[:1]) + request.Operation[1:] + " " + request.Reference.Address.ID
}

// mutationCaller says whether a mutation is a person's, held to the consent and the recheck of a window. The host's own
// mutations and an agent's, which the relay has already asked about and authorized, are not. A caller of any other kind has
// no rule here and is refused, not let through as the host is.
func mutationCaller(kind invocation.Kind) (bool, error) {
	switch kind {
	case invocation.KindWindow:
		return true, nil
	case invocation.KindHost, invocation.KindAgent:
		return false, nil
	case invocation.KindPluginUI, invocation.KindPlugin, invocation.KindAutomation:
	}
	return false, resourcev2.NewError("FORBIDDEN", "Human confirmation requires an admitted window.")
}

// mayWrite asks the gate for one write on a connection of the plugin, before anything notes it as sent. ctx is the context the write is sent on.
func (c *controller) mayWrite(ctx context.Context, pluginID, connectionID string) (writegate.Pass, error) {
	return c.WriteGate().Ask(ctx, pluginID, connectionID, writegate.Write)
}

// dispatchMutation makes the one call of a mutation to the plugin.
func (c *controller) dispatchMutation(ctx context.Context, pass writegate.Pass, source actionCatalogSource, mutator resourcev2.Mutator, request resourcev2.MutationRequest, descriptor resourcev2.ResourceType) (resourcev2.Record, error) {
	if err := pass.Take(source.plugin, request.Route.Connection); err != nil {
		return resourcev2.Record{}, actions.MarkRefused(err)
	}
	record, err := mutator.Mutate(ctx, request)
	if err != nil {
		return resourcev2.Record{}, actions.MarkRefused(err)
	}
	if err := resourcev2.ValidateOperationResult(request, record, descriptor); err != nil {
		return resourcev2.Record{}, err
	}
	if err = source.current(ctx); err != nil {
		return resourcev2.Record{}, err
	}
	c.observeInventoryMutation(ctx, source.plugin, source.admission.generation, request, record.Reference)
	telemetry.RecordResourceRecords(ctx, "mutate", 1)
	// Plugin facts reach windows as visuals through views, never as record content.
	record.Derived = nil
	return record, nil
}

// sendAgainWithin is how soon a plugin's refusal must come for its write to go out again: a yes is not for long, and a plugin reads its catalog first.
const sendAgainWithin = 5 * time.Second

// dispatchOnceMore sends a write that a person said yes to, and sends it a second time where the plugin proves that it did not make it because the catalog
// had moved, and the same change is offered under another one now. unread is ctx without a revision of the catalog. pass is for the first send: the second
// asks the gate again.
func (c *controller) dispatchOnceMore(ctx, unread context.Context, pass writegate.Pass, source actionCatalogSource, mutator resourcev2.Mutator, sent offered, request resourcev2.MutationRequest) (resourcev2.Record, error) {
	first := time.Now()
	record, err := c.dispatchMutation(ctx, pass, source, mutator, request, sent.descriptor)
	if !actions.RefusedForCatalog(err) || time.Since(first) > sendAgainWithin {
		return record, err
	}
	digest, digestErr := deleteDescriptorDigest(sent.descriptor)
	if digestErr != nil {
		return record, err
	}
	now, lookErr := c.offeredAgain(unread, source, sent.stamp, digest, request)
	if lookErr != nil || now.stamp.Revision == sent.stamp.Revision || c.finalMutationFence(unread, source, now.stamp) != nil {
		return record, err
	}
	// What ends the write (ctx) does not end the look, and an end that has a yes lets nothing more start.
	ended := func() bool {
		return ctx.Err() != nil || actions.Stopped(ctx) || c.Runs().Refuses(source.plugin, request.Route.Connection) != nil
	}
	if ended() {
		return record, actions.UnsentIfStopped(ctx, err)
	}
	pass, refused := c.mayWrite(ctx, source.plugin, request.Route.Connection)
	switch {
	case refused != nil:
		return resourcev2.Record{}, actions.MarkRefused(refused)
	case ended(): // The gate can wait too.
		return record, actions.UnsentIfStopped(ctx, err)
	}
	return c.dispatchMutation(resourcev2.WithCatalogRevision(ctx, now.stamp.Revision), pass, source, mutator, request, now.descriptor)
}

func finishMutation(err error, sent, deletion bool, consent *actions.DeleteConsent) {
	// Called after finishResource: only the native dispatch gate, not any
	// provider field, can tell us that the mutation was never attempted.
	var problem *apperror.AppError
	if errors.As(err, &problem) {
		problem.NotDispatched = !sent
		// Only what does not say how the write ended: a refusal is one, to a person and to an agent's record. A delete takes fewer classes for one.
		if sent && (deletion && !actions.WriteRefused(problem.Err) || !deletion && actions.WriteUnsettled(problem.Err)) {
			cause := problem.Err
			problem.Err = actions.MarkOutcomeUnknown(problem.Err)
			if deletion {
				actions.UntoldDeletion(problem, cause)
			} else {
				problem.Detail = actions.UntoldChange(problem.Detail)
			}
		}
	}
	if consent != nil {
		consent.Finish(err, sent)
	}
}

func mutationCatalogExpectation(ctx context.Context, source actionCatalogSource) (catalogBindingExpectation, error) {
	observed, ok := ctx.Value(observationKey{}).(Observation)
	var none catalogBindingExpectation
	if !ok {
		return none, nil
	}
	if observed.discovery == nil || observed.discovery.controller != source.ctrl {
		return none, errAdvertisedCatalogChanged
	}
	if _, err := source.stamp(ctx); err != nil {
		return none, err
	}
	return catalogBindingExpectation{revision: &observed.discovery.stamp, authorityChanges: &observed.discovery.authorityChanges, input: nil}, nil
}

// writeTarget is where a write goes, of a mutation or of a create that may have no name.
func writeTarget(request any) resourcev2.TypeActionTarget {
	if create, ok := request.(resourcev2.WriteRequest); ok {
		return create.Target
	}
	mutation, _ := request.(resourcev2.MutationRequest)
	address := mutation.Reference.Address
	return resourcev2.TypeActionTarget{Provider: address.Provider, Authority: address.Authority, Type: address.Type, Scope: nil}
}

// admitMutation admits a [resourcev2.MutationRequest] or a [resourcev2.WriteRequest].
func (c *controller) admitMutation(ctx context.Context, source actionCatalogSource, request any, stamp *actions.Stamp) (context.Context, resourcev2.ResourceType, error) {
	expected, err := mutationCatalogExpectation(ctx, source)
	if err != nil {
		return ctx, resourcev2.ResourceType{}, err
	}
	defer c.beginCatalogRead()()
	catalog, read, err := c.askCatalog(ctx, source.provider, resourcev2.CatalogRequest{Route: source.route, Refresh: false})
	if err != nil {
		return ctx, resourcev2.ResourceType{}, err
	}
	address := writeTarget(request)
	ctx, descriptor, err := c.admitBoundOperationCatalog(ctx, source.plugin, source.admission.generation, source.route, catalog, read, address.Authority, address.Provider, request, expected, stamp)
	if batch := admissionBatchFrom(ctx); batch != nil && err == nil {
		admitted := captureCatalogAdmission(ctx, source.admission.generation)
		key := admissionBatchKey{plugin: source.plugin, route: source.route, generation: source.admission.generation, epoch: admitted.epoch, typ: address.Type}
		batch.store(key, ancillaryCatalogAdmission{catalog: catalog, authority: address.Authority, read: read})
	}
	return ctx, descriptor, err
}

// confirmDelete asks the person, and leaves in stamp what the change is offered under after the yes. ctx observes no revision of the catalog.
func (c *controller) confirmDelete(ctx context.Context, source actionCatalogSource, stamp *actions.Stamp, input resourcev2.MutationRequest, descriptor resourcev2.ResourceType) (resourcev2.MutationRequest, resourcev2.ResourceType, *actions.DeleteConsent, error) {
	digest, err := deleteDescriptorDigest(descriptor)
	if err != nil {
		return input, descriptor, nil, err
	}
	if err = source.checkStamp(ctx, *stamp); err != nil {
		return input, descriptor, nil, err
	}
	generation := source.admission.generation
	owned, consent, err := c.ConfirmDelete(ctx, generation.ctx, generation.generationID, digest, descriptor.DisplayName, descriptor.DeletesContents, stamp.Changes, input)
	if err != nil {
		return input, descriptor, nil, err
	}
	now, err := c.offeredAgain(consent.Context(), source, *stamp, digest, owned)
	if err == nil {
		*stamp = now.stamp
	}
	return owned, now.descriptor, consent, err
}

// offered is a change as the route offers it: the catalog, its type and the stamp of both.
type offered struct {
	catalog    resourcev2.Catalog
	descriptor resourcev2.ResourceType
	stamp      actions.Stamp
}

// offeredAgain reads after a person's yes what the route offers now. The yes is held to the type it was given for (digest), on the same system and by
// the same start of the plugin and the connection. What else came to the catalog or left it says nothing of the change. ctx observes no earlier
// revision of the catalog: the caller goes on under the one that is answered.
func (c *controller) offeredAgain(ctx context.Context, source actionCatalogSource, asked actions.Stamp, digest string, request any) (offered, error) {
	var now offered
	err := actions.LookUntilStill(ctx, func() (bool, error) {
		var moving bool
		var err error
		if now, moving, err = c.readOffer(ctx, source, asked, digest, request); err == nil && source.checkStamp(ctx, now.stamp) != nil {
			return true, errCatalogRevisionChanged
		}
		return moving, err
	})
	return now, err
}

// readOffer is one look of offeredAgain. True says that the host was taking over another catalog meanwhile, so that another look can answer.
func (c *controller) readOffer(ctx context.Context, source actionCatalogSource, asked actions.Stamp, digest string, request any) (offered, bool, error) {
	var none offered
	if err := invocation.Recheck(ctx); err != nil {
		return none, false, err
	}
	expected, err := mutationCatalogExpectation(ctx, source)
	if err != nil {
		return none, false, err
	}
	defer c.beginCatalogRead()()
	catalog, read, err := c.askCatalog(ctx, source.provider, resourcev2.CatalogRequest{Route: source.route, Refresh: false})
	if err != nil {
		return none, false, err
	}
	if err = resourcev2.ValidateCatalog(catalog); err != nil {
		return none, false, err
	}
	descriptor, err := verifyDeleteDescriptor(catalog, digest, request)
	if err != nil {
		c.observeReadCatalog(ctx, source.plugin, source.route, source.admission, catalog, read)
		return none, false, err
	}
	now := offered{catalog: catalog, descriptor: descriptor, stamp: asked}
	if catalog.Revision == asked.Revision && source.checkStamp(ctx, asked) == nil {
		return now, false, nil
	}
	address := writeTarget(request)
	if _, _, err = c.admitBoundOperationCatalog(ctx, source.plugin, source.admission.generation, source.route, catalog, read, address.Authority, address.Provider, request, expected, &now.stamp); err != nil {
		return none, resourcev2.ErrorCode(err) == scopeCodeResetRequired, err
	}
	if now.stamp.Generation != asked.Generation || now.stamp.Epoch != asked.Epoch || now.stamp.Binding != asked.Binding {
		return none, false, errCatalogRevisionChanged
	}
	return now, false, nil
}

func currentDeleteCatalog(ctx context.Context, source actionCatalogSource, stamp actions.Stamp) (resourcev2.Catalog, error) {
	if err := source.checkStamp(ctx, stamp); err != nil {
		return resourcev2.Catalog{}, err
	}
	defer source.ctrl.beginCatalogRead()()
	catalog, read, err := source.ctrl.askCatalog(ctx, source.provider, resourcev2.CatalogRequest{Route: source.route, Refresh: false})
	if err != nil {
		return resourcev2.Catalog{}, err
	}
	if err = resourcev2.ValidateCatalog(catalog); err != nil {
		return resourcev2.Catalog{}, err
	}
	source.ctrl.observeReadCatalog(ctx, source.plugin, source.route, source.admission, catalog, read)
	if err = checkObservedCatalog(ctx, source.plugin, source.route, catalog); err != nil {
		return resourcev2.Catalog{}, err
	}
	return catalog, nil
}

func verifyDeleteDescriptor(catalog resourcev2.Catalog, digest string, request any) (resourcev2.ResourceType, error) {
	descriptor, err := resourcev2.AdmitCatalogOperation(catalog, request)
	if err != nil {
		return resourcev2.ResourceType{}, errCatalogRevisionChanged
	}
	fresh, err := deleteDescriptorDigest(descriptor)
	if err != nil || fresh != digest || catalog.Provider != writeTarget(request).Provider {
		return resourcev2.ResourceType{}, errCatalogRevisionChanged
	}
	return descriptor, nil
}

func (c *controller) commitMutation(ctx context.Context, source actionCatalogSource, stamp *actions.Stamp, human bool, consent *actions.DeleteConsent) error {
	if consent != nil {
		ctx = consent.Context()
	}
	if stamp != nil {
		if err := c.finalMutationFence(ctx, source, *stamp); err != nil {
			return err
		}
		return consent.Commit()
	}
	if human {
		if err := invocation.Recheck(ctx); err != nil {
			return err
		}
	}
	if c.Runs().Blocked(source.plugin) {
		return resourcev2.NewError("UNAVAILABLE", "Provider generation retired.")
	}
	if _, retained := ctx.Value(observationKey{}).(Observation); retained {
		_, err := source.stamp(ctx)
		return err
	}
	return source.current(ctx)
}

// finalMutationFence is the last check before a write a person approved is sent, after every read of the catalog: the caller is still admitted, the
// plugin's generation is live, and the catalog stamp, the connection's epoch included, is the one the person was asked under.
func (c *controller) finalMutationFence(ctx context.Context, source actionCatalogSource, stamp actions.Stamp) error {
	if err := invocation.Recheck(ctx); err != nil {
		return err
	}
	if c.Runs().Blocked(source.plugin) {
		return resourcev2.NewError("UNAVAILABLE", "Provider generation retired.")
	}
	return source.checkStamp(ctx, stamp)
}

func deleteDescriptorDigest(descriptor resourcev2.ResourceType) (string, error) {
	encoded, err := json.Marshal(descriptor)
	if err != nil {
		return "", resourcev2.NewError("PROVIDER_ERROR", "The admitted delete capability cannot be confirmed.")
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:]), nil
}
