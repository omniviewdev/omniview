package resource

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type HostSourcePage struct {
	Records    []viewdata.HostRecord `json:"records"`
	SourcePage SourcePageMetadata    `json:"sourcePage"`
}

// WindowSourcePage is a [HostSourcePage] as the window that read it is told it.
type WindowSourcePage struct {
	Records    []viewdata.ReadRecord `json:"records"`
	SourcePage SourcePageMetadata    `json:"sourcePage"`
}

func windowPage(page HostSourcePage, err error) (WindowSourcePage, error) {
	if err != nil {
		return WindowSourcePage{}, err
	}
	told := WindowSourcePage{Records: make([]viewdata.ReadRecord, len(page.Records)), SourcePage: page.SourcePage}
	for i, record := range page.Records {
		if told.Records[i], err = viewdata.NewReadRecord(record); err != nil {
			return WindowSourcePage{}, err
		}
	}
	return told, nil
}

type SourcePageMetadata struct {
	NextCursor     *string             `json:"nextCursor,omitempty"`
	Count          resourcev2.Count    `json:"count"`
	Coverage       resourcev2.Coverage `json:"coverage"`
	Consistency    string              `json:"consistency"`
	SourceRevision *string             `json:"sourceRevision,omitempty"`
}
type ResolveTargetRequest struct {
	Route          resourcev2.AccessRoute `json:"route"`
	Type           string                 `json:"type"`
	Representation string                 `json:"representation,omitempty"`
	Scope          resourcev2.QueryScope  `json:"scope"`
}
type AuthorityEvidence struct {
	Continuity  string   `json:"continuity"`
	Limitations []string `json:"limitations"`
}
type ResolvedTarget struct {
	TargetID        string                `json:"targetId"`
	Target          resourcev2.ReadTarget `json:"target"`
	Authority       AuthorityEvidence     `json:"authority"`
	CatalogRevision string                `json:"catalogRevision"`
}
type HostGetRequest struct {
	TargetID string                `json:"targetId"`
	Request  resourcev2.GetRequest `json:"request"`
}
type HostEnumerateRequest struct {
	TargetID string                      `json:"targetId"`
	Request  resourcev2.EnumerateRequest `json:"request"`
}
type HostNativeQueryRequest struct {
	TargetID string                        `json:"targetId"`
	Request  resourcev2.NativeQueryRequest `json:"request"`
}

type finiteState struct {
	mu            sync.Mutex
	authorities   map[string]*AuthorityResolver
	activeQueries atomic.Int32
}

func (c *controller) getLifecycle(ctx context.Context, pluginID string) (resourcev2.ConnectionLifecycle, error) {
	_, lifecycle, err := c.lifecycleGeneration(ctx, pluginID)
	return lifecycle, err
}

// lifecycleGeneration is getLifecycle with the generation that the lifecycle belongs to, read together, so that a
// failure of a call on it is reported of the process that was called.
func (c *controller) lifecycleGeneration(
	ctx context.Context, pluginID string,
) (*pluginState, resourcev2.ConnectionLifecycle, error) {
	c.pluginsMu.RLock()
	generation := c.plugins[pluginID]
	var provider ResourceProvider
	if generation != nil {
		provider = generation.provider
	}
	c.pluginsMu.RUnlock()
	if provider == nil {
		return nil, nil, apperror.PluginNotFound(pluginID)
	}
	features, err := c.providerFeatures(ctx, pluginID, provider)
	if err != nil {
		return nil, nil, err
	}
	if !features.Has(resourcev2.FeatureConnections) {
		return nil, nil, resourcev2.NewError("UNSUPPORTED", "Connection lifecycle is not supported.")
	}
	lifecycle, ok := provider.(resourcev2.ConnectionLifecycle)
	if !ok {
		return nil, nil, resourcev2.NewError("UNSUPPORTED", "Connection lifecycle is not supported.")
	}
	return generation, lifecycle, nil
}

func (c *controller) Catalog(ctx context.Context, pluginID string, request resourcev2.CatalogRequest) (_result resourcev2.Catalog, retErr error) {
	ctx, end := h3StartOperation(
		ctx,
		"resource.Catalog",
		attribute.String("plugin_id", pluginID),
		telemetryutil.ConnectionID(request.Route.Connection),
	)
	defer end(&retErr)
	ctx, err := c.admit(ctx, "resource.Catalog", invocation.Target{Provider: pluginID, Connection: request.Route.Connection})
	if err != nil {
		return _result, err
	}
	defer finishResource(ctx, &retErr)
	admission, catalog, err := c.routeCatalogExpected(ctx, pluginID, request, nil, nil)
	if err != nil {
		return _result, err
	}
	if err = c.observePublicCatalog(ctx, pluginID, request.Route, catalog, admission); err != nil {
		return _result, err
	}
	return c.admitPresentations(ctx, pluginID, request.Route, admission, catalog), nil
}

// ResolveTarget makes missing query dimensions explicit as route-local any.
// Omitted representation requires an explicit provider-declared default.
func (c *controller) ResolveTarget(ctx context.Context, pluginID string, request ResolveTargetRequest) (_result ResolvedTarget, retErr error) {
	ctx, end := h3StartOperation(
		ctx,
		"resource.ResolveTarget",
		attribute.String("plugin_id", pluginID),
		telemetryutil.ConnectionID(request.Route.Connection),
		attribute.String("resource_type", request.Type),
	)
	defer end(&retErr)
	ctx, err := c.admit(ctx, "resource.ResolveTarget", invocation.Target{Provider: pluginID, Connection: request.Route.Connection, ResourceType: request.Type})
	if err != nil {
		return _result, err
	}
	defer finishResource(ctx, &retErr)
	generation, catalog, err := c.routeCatalog(ctx, pluginID, request.Route)
	if err != nil {
		return _result, err
	}
	var descriptor *resourcev2.ResourceType
	for i := range catalog.Types {
		if catalog.Types[i].Type == request.Type {
			descriptor = &catalog.Types[i]
			break
		}
	}
	if descriptor == nil {
		return _result, resourcev2.NewError("NOT_FOUND", "Resource type is not in the route catalog.")
	}
	scope, representation, err := resolveTargetBinding(*descriptor, request)
	if err != nil {
		return _result, err
	}
	authority, err := c.resolveAuthority(ctx, pluginID, request.Route, catalog, generation, request.Type)
	if err != nil {
		return _result, err
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return _result, ctxErr
	}
	return resolvedReadTarget(request, catalog, authority, scope, representation), nil
}

func resolveTargetBinding(descriptor resourcev2.ResourceType, request ResolveTargetRequest) (resourcev2.QueryScope, string, error) {
	scope, err := normalizeQueryScope(descriptor, request.Scope)
	if err != nil {
		return nil, "", err
	}
	representation := request.Representation
	if representation == "" {
		representation = descriptor.DefaultRepresentation
	}
	for _, candidate := range descriptor.Representations {
		if candidate.ID == representation {
			return scope, representation, nil
		}
	}
	return nil, "", resourcev2.NewError("INVALID_REQUEST", "Select an explicit catalog representation.")
}

func resolvedReadTarget(request ResolveTargetRequest, catalog resourcev2.Catalog, authority AuthorityResolution, scope resourcev2.QueryScope, representation string) ResolvedTarget {
	return ResolvedTarget{TargetID: uuid.NewString(), Target: resourcev2.ReadTarget{Route: request.Route, Provider: catalog.Provider, Authority: authority.Authority, Type: request.Type, Scope: scope, Representation: representation}, Authority: AuthorityEvidence{Continuity: authority.Continuity, Limitations: authority.Limitations}, CatalogRevision: catalog.Revision}
}

// normalizeQueryScope makes every declared query dimension explicit, defaulting
// an omitted one to route-local any, and admits the result against the type's
// dimensions. ResolveTarget and completion share it, so a scope accepted by one
// is the scope the other binds into its identity.
func normalizeQueryScope(descriptor resourcev2.ResourceType, supplied resourcev2.QueryScope) (resourcev2.QueryScope, error) {
	if err := resourcev2.ValidateScope(supplied); err != nil {
		return nil, err
	}
	scope := make(resourcev2.QueryScope, 0, len(descriptor.QueryDimensions))
	used := make(map[string]bool, len(supplied))
	for _, dimension := range descriptor.QueryDimensions {
		constraint := resourcev2.ScopeConstraint{Dimension: dimension.Name, Match: resourcev2.ScopeAny}
		for _, candidate := range supplied {
			if candidate.Dimension == dimension.Name {
				constraint = candidate
				used[candidate.Dimension] = true
				break
			}
		}
		scope = append(scope, constraint)
	}
	if len(used) != len(supplied) {
		return nil, resourcev2.NewError("INVALID_REQUEST", "Unknown query scope dimension.")
	}
	if err := resourcev2.ValidateScope(scope, descriptor.QueryDimensions); err != nil {
		return nil, err
	}
	return scope, nil
}

func (c *controller) validateReference(ctx context.Context, pluginID string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference) error {
	if err := resourcev2.ValidateAddress(reference.Address); err != nil {
		return err
	}
	if reference.Incarnation != nil && (*reference.Incarnation == "" || !utf8.ValidString(*reference.Incarnation)) {
		return resourcev2.NewError("INVALID_REQUEST", "Invalid incarnation token.")
	}
	generation, catalog, err := c.routeCatalog(ctx, pluginID, route)
	if err != nil {
		return err
	}
	authority, err := c.resolveAuthority(ctx, pluginID, route, catalog, generation, reference.Address.Type)
	if err != nil {
		return err
	}
	if reference.Address.Provider != catalog.Provider {
		return resourcev2.NewError("INVALID_REQUEST", "Reference provider is not bound to this route.")
	}
	if reference.Address.Authority != authority.Authority {
		return resourcev2.NewError("RESET_REQUIRED", "Reference authority is not current for this route.")
	}
	for _, descriptor := range catalog.Types {
		if descriptor.Type == reference.Address.Type {
			return resourcev2.ValidateAddress(reference.Address, descriptor.IdentityDimensions)
		}
	}
	return resourcev2.NewError("NOT_FOUND", "Resource type is not in the route catalog.")
}

func (c *controller) validateReadTarget(ctx context.Context, pluginID string, target resourcev2.ReadTarget) error {
	generation, catalog, err := c.routeCatalog(ctx, pluginID, target.Route)
	if err != nil {
		return err
	}
	authority, err := c.resolveAuthority(ctx, pluginID, target.Route, catalog, generation, target.Type)
	if err != nil {
		return err
	}
	if target.Provider != catalog.Provider {
		return resourcev2.NewError("INVALID_REQUEST", "Target provider is not bound to this route.")
	}
	if target.Authority != authority.Authority {
		return resourcev2.NewError("RESET_REQUIRED", "Target authority is not current for this route.")
	}
	for _, descriptor := range catalog.Types {
		if descriptor.Type != target.Type {
			continue
		}
		if err := resourcev2.ValidateScope(target.Scope, descriptor.QueryDimensions); err != nil {
			return err
		}
		for _, representation := range descriptor.Representations {
			if representation.ID == target.Representation {
				return nil
			}
		}
		return resourcev2.NewError("INVALID_REQUEST", "Representation is not in the route catalog.")
	}
	return resourcev2.NewError("NOT_FOUND", "Resource type is not in the route catalog.")
}

// targetId is a bounded request-local membership label, not a capability or
// lease. Every operation re-admits its full canonical request independently.
func validateTargetLabel(id string) error {
	if id == "" || len(id) > 128 || !utf8.ValidString(id) {
		return resourcev2.NewError("INVALID_REQUEST", "Invalid target membership label.")
	}
	return nil
}

func rowIdentity(generationID, owner, targetID string, target resourcev2.ReadTarget, reference resourcev2.ResourceReference) (string, string, error) {
	addressKey, err := resourcev2.AddressKey(reference.Address)
	if err != nil {
		return "", "", err
	}
	key, err := rowMembershipKey(generationID, owner, targetID, target, addressKey, reference.Incarnation)
	return key, addressKey, err
}

func rowMembershipKey(generationID, owner, targetID string, target resourcev2.ReadTarget, addressKey string, incarnation *string) (string, error) {
	membership, err := json.Marshal([]any{generationID, owner, targetID, target.Route, target.Representation, addressKey, incarnation})
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(membership)
	return "row:" + hex.EncodeToString(digest[:]), nil
}

func envelopeRecord(generationID, owner, targetID string, target resourcev2.ReadTarget, record resourcev2.Record) (viewdata.HostRecord, error) {
	key, addressKey, err := rowIdentity(generationID, owner, targetID, target, record.Reference)
	if err != nil {
		return viewdata.HostRecord{}, err
	}
	facts := record.Derived
	record.Derived = nil
	return viewdata.NewHostRecord(key, addressKey, targetID, record, target.Route, facts), nil
}
