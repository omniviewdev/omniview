package resource

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// admitConnectionCatalog settles native identity and durable authority before
// readiness. Relationship declarations and object acquisition are not admission.
func (c *controller) admitConnectionCatalog(ctx context.Context, pluginID string, route resourcev2.AccessRoute) (catalogAdmission, resourcev2.Catalog, error) {
	ctx, cancel := context.WithTimeout(ctx, connectionAdmissionTimeout)
	defer cancel()
	return c.admitConnectionCatalogCurrent(ctx, pluginID, route, true, nil)
}

func (c *controller) admitConnectionCatalogCurrent(parent context.Context, pluginID string, route resourcev2.AccessRoute, reacquire bool, expected *catalogAdmission) (catalogAdmission, resourcev2.Catalog, error) {
	provider, generation, ctx, cleanup, err := c.operationGenerationExpected(parent, pluginID, route, expected)
	if err != nil {
		return catalogAdmission{}, resourcev2.Catalog{}, err
	}
	defer cleanup()
	if generationErr := generation.ctx.Err(); generationErr != nil {
		return catalogAdmission{}, resourcev2.Catalog{}, generationErr
	}
	defer c.beginCatalogRead()()
	catalog, read, err := c.askCatalog(ctx, provider, resourcev2.CatalogRequest{Route: route, Refresh: false})
	if err == nil {
		err = resourcev2.ValidateCatalog(catalog)
	}
	if err == nil {
		err = graphextract.AdmitKeys(pluginID, catalog)
	}
	if err == nil {
		c.observeReadCatalog(ctx, pluginID, route, captureCatalogAdmission(ctx, generation), catalog, read)
	}
	if err == nil && catalog.Coverage.Kind != "complete" {
		err = resourcev2.NewError("UNAVAILABLE", "Connection admission requires complete discovered support.")
	}
	if err != nil {
		return catalogAdmission{}, resourcev2.Catalog{}, err
	}
	admission := captureCatalogAdmission(ctx, generation)
	_, err = c.resolveCatalogAuthorities(ctx, pluginID, route, catalog, catalogAcquisition{catalogAdmission: admission, read: read})
	if err == nil {
		return admission, catalog, c.currentGeneration(ctx, pluginID, generation)
	}
	if !reacquire {
		return catalogAdmission{}, resourcev2.Catalog{}, err
	}
	return c.reacquireConnectionCatalog(parent, pluginID, route, catalog, admission, err)
}

func (c *controller) reacquireConnectionCatalog(ctx context.Context, pluginID string, route resourcev2.AccessRoute, catalog resourcev2.Catalog, admission catalogAdmission, cause error) (catalogAdmission, resourcev2.Catalog, error) {
	if errors.Is(cause, errCatalogRevisionChanged) || errors.Is(cause, errCatalogAuthorityChanged) {
		// These observation conflicts did not retire the source. Reacquire
		// only under the same provider generation and route epoch.
		return c.admitConnectionCatalogCurrent(ctx, pluginID, route, false, &admission)
	}
	if resourcev2.ErrorCode(cause) != scopeCodeResetRequired {
		return catalogAdmission{}, resourcev2.Catalog{}, cause
	}
	// Only this observation's single retirement permits reacquisition. An
	// intervening reset, provider replacement, or configuration change cannot.
	binding, bindingErr := resourcev2.CatalogBindingEpoch(catalog.Revision)
	generation := admission.generation
	c.pluginsMu.RLock()
	retiredByObservation := bindingErr == nil &&
		c.plugins[pluginID] == generation && generation.ctx.Err() == nil &&
		!generation.sourceTransitioning(route.Connection) &&
		generation.sourceEpoch[route.Connection] == admission.epoch.Epoch+1 &&
		generation.catalogBindings[route.Connection].active == binding
	c.pluginsMu.RUnlock()
	if !retiredByObservation {
		return catalogAdmission{}, resourcev2.Catalog{}, cause
	}
	next := catalogAdmission{generation: generation, epoch: sourceEpochSnapshot{Connection: route.Connection, Epoch: admission.epoch.Epoch + 1}}
	return c.admitConnectionCatalogCurrent(ctx, pluginID, route, false, &next)
}

const (
	actionWarmupWorkers = 4
	actionWarmupTypes   = 32
	actionWarmupTimeout = 10 * time.Second
)

type actionWarmupKey struct{}

type actionWarmupSeed struct {
	plugin    string
	route     resourcev2.AccessRoute
	principal invocation.Principal
	catalog   actions.Catalog
}

func actionWarmupFromContext(ctx context.Context) (*actionWarmupSeed, invocation.Principal) {
	seed, _ := ctx.Value(actionWarmupKey{}).(*actionWarmupSeed)
	if seed != nil {
		req, _ := invocation.FromContext(ctx)
		if req.Operation() == "resource.GetActions" {
			return seed, req.Principal()
		}
	}
	return nil, invocation.Principal{}
}

// Warm only a native connection-ready catalog or a revision change of a live
// route. Each type still passes Hub.GetActions admission for the same caller.
func (c *controller) warmActionCatalog(ctx context.Context, plugin string, route resourcev2.AccessRoute, catalog resourcev2.Catalog, admission catalogAdmission, set catalogAuthoritySet, changed bool) {
	req, ok := invocation.FromContext(ctx)
	if !ok || req.Principal().Kind() != invocation.KindHost || !req.OwnedBy(ctx) {
		return
	}
	if _, retained := ctx.Value(observationKey{}).(Observation); retained {
		return
	}
	if req.Operation() != "resource.StartConnection" && (!changed || !c.connectionStarted(plugin, route.Connection)) {
		return
	}
	if ctx.Err() != nil || c.Runs().Blocked(plugin) {
		return
	}
	var candidates [actionWarmupTypes]string
	count := 0
	for _, typ := range catalog.Types {
		if slices.ContainsFunc(typ.Capabilities, func(capability resourcev2.Capability) bool {
			return capability.Operation == resourcev2.OperationAction
		}) {
			candidates[count] = typ.Type
			count++
			if count == len(candidates) {
				break
			}
		}
	}
	if count == 0 {
		return
	}
	select {
	case c.actionWarmups <- struct{}{}:
	default:
		return
	}
	// The provider's catalog may borrow buffers. Take ownership before
	// handing it to a worker that outlives this catalog event.
	encoded, err := json.Marshal(catalog)
	if err != nil {
		<-c.actionWarmups
		return
	}
	source := actionCatalogSource{ctrl: c, plugin: plugin, route: route, provider: nil, admission: admission}
	go source.warmActionTypes(ctx, req.Principal(), set, encoded, candidates[:count])
}

func (s actionCatalogSource) warmActionTypes(ctx context.Context, principal invocation.Principal, set catalogAuthoritySet, encoded []byte, candidates []string) {
	defer func() { <-s.ctrl.actionWarmups }()
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), actionWarmupTimeout)
	defer cancel()
	stop := context.AfterFunc(s.admission.generation.ctx, cancel)
	defer stop()

	var owned resourcev2.Catalog
	if err := json.Unmarshal(encoded, &owned); err != nil {
		return
	}
	seed := &actionWarmupSeed{
		plugin: s.plugin, route: s.route, principal: principal,
		catalog: s.admission.actionCatalog(owned, set, sha256.Sum256(encoded)),
	}
	work = context.WithValue(work, actionWarmupKey{}, seed)
	for _, typ := range candidates {
		if err := s.checkStamp(work, seed.catalog.Stamp); err != nil || s.ctrl.Runs().Blocked(s.plugin) {
			return
		}
		if _, err := s.ctrl.GetActions(work, s.plugin, s.route, typ); resourcev2.ErrorCode(err) == scopeCodeResetRequired {
			return
		}
	}
}
