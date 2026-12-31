package resource

import (
	"context"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// ReferenceAdmitter admits a native utility against one exact resource catalog.
// It does not fetch a resource body or grant resource Get permission.
type ReferenceAdmitter func(context.Context, string, string, resourcev2.AccessRoute, resourcev2.ResourceReference) (context.Context, error)

// referenceFence is what an admitted context says of what admitted it, beside the source epoch: the run of the plugin.
type referenceFenceKey struct{}

type referenceFence struct {
	plugin     string
	generation *pluginState
}

// ReferenceCurrent is native-only. It says whether what admitted a reference is still there, for a context that
// AdmitReference returned: the same run of the plugin, with the same source behind the route. A utility that reads after
// it has admitted asks it before it uses the reference. It asks no plugin.
func (c *controller) ReferenceCurrent(admitted context.Context) error {
	fence, ok := admitted.Value(referenceFenceKey{}).(referenceFence)
	if !ok {
		return resourcev2.NewError("RESET_REQUIRED", "The reference was not admitted.")
	}
	return c.currentGeneration(admitted, fence.plugin, fence.generation)
}

// AdmittedReference is a reference as it was admitted, and the system behind its route, as far as the plugin says one.
type AdmittedReference struct {
	Reference resourcev2.ResourceReference
	System    resourcev2.NativeAuthorityHint
}

type (
	admittedReferenceKey struct{}
	renewedReferenceKey  struct{}
)

// WithAdmittedReference is ctx with what was admitted. AdmitReference answers one.
func WithAdmittedReference(ctx context.Context, admitted AdmittedReference) context.Context {
	return context.WithValue(ctx, admittedReferenceKey{}, admitted)
}

// AdmittedReferenceOf is what AdmitReference admitted.
func AdmittedReferenceOf(ctx context.Context) (AdmittedReference, bool) {
	admitted, ok := ctx.Value(admittedReferenceKey{}).(AdmittedReference)
	return admitted, ok
}

// RenewReference has AdmitReference take a reference anew that was admitted before, as was. The authority of a route ends with the
// process of its plugin, and a person who starts something again means the same object. It is refused where the plugin now says another
// system than it did, and that is a move of the connection, which waits for a person. A plugin that says none is taken at its connection's word.
func RenewReference(ctx context.Context, was AdmittedReference) context.Context {
	return context.WithValue(ctx, renewedReferenceKey{}, was)
}

// RenewedReferenceOf is what RenewReference was given.
func RenewedReferenceOf(ctx context.Context) (AdmittedReference, bool) {
	was, ok := ctx.Value(renewedReferenceKey{}).(AdmittedReference)
	return was, ok
}

// systemOf is the system that the plugin says is behind a type of its catalog, and zero where it says none.
func systemOf(catalog resourcev2.Catalog, typ string) resourcev2.NativeAuthorityHint {
	for i := range catalog.Types {
		if hint := catalog.Types[i].NativeAuthorityHint; catalog.Types[i].Type == typ && hint != nil {
			return *hint
		}
	}
	return resourcev2.NativeAuthorityHint{Scheme: "", ID: "", Continuity: ""}
}

// renewed is reference under the authority that the route has now.
func (c *controller) renewed(
	pluginID string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference, was AdmittedReference, admission ancillaryCatalogAdmission,
) (resourcev2.ResourceReference, error) {
	now := systemOf(admission.catalog, reference.Address.Type)
	if was.System.ID != "" && now.ID != "" && was.System.Scheme == now.Scheme && was.System.ID != now.ID {
		c.noteReplaced(pluginID, route.Connection, resourcev2.NewError(scopeCodeResetRequired, ""))
		if c.targetMoved(pluginID, route.Connection) {
			return reference, systemWords{&c.connectionBook}.moved(pluginID, route.Connection)
		}
		// One that is not started has no notice, so nobody could answer those words. Its next check finds the other system.
		return reference, resourcev2.NewError(scopeCodeResetRequired, "The connection reaches another system.")
	}
	reference.Address.Authority = admission.authority
	return reference, checkAncillaryReference(admission.catalog, admission.authority, reference.Address.Type, &reference)
}

// AdmitReference is native-only; utilities supply their actual fixed operation.
func (c *controller) AdmitReference(ctx context.Context, operation string, pluginID string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference) (admitted context.Context, retErr error) {
	switch operation {
	case "exec.CreateSession", "logs.CreateSession", "networker.StartResourcePortForwardingSession", "metric.Query", "metric.Subscribe", "signals.Read":
	default:
		return ctx, resourcev2.NewError("INVALID_REQUEST", "Unsupported resource reference utility operation.")
	}
	ctx, err := c.admit(ctx, operation, referenceTarget(pluginID, route, reference))
	if err != nil {
		return ctx, err
	}
	defer finishResource(ctx, &retErr)
	if route.Connection == "" || !utf8.ValidString(route.Connection) {
		return ctx, resourcev2.NewError("INVALID_REQUEST", "An explicit access route is required.")
	}
	if err := resourcev2.ValidateAddress(reference.Address); err != nil {
		return ctx, err
	}
	if reference.Incarnation != nil && (*reference.Incarnation == "" || !utf8.ValidString(*reference.Incarnation)) {
		return ctx, resourcev2.NewError("INVALID_REQUEST", "Invalid incarnation token.")
	}
	provider, generation, sessionCtx, cleanup, err := c.operationGeneration(ctx, pluginID, route)
	if err != nil {
		return ctx, err
	}
	defer cleanup()
	was, renews := RenewedReferenceOf(ctx)
	named := &reference
	if renews {
		named = nil
	}
	sessionCtx, admission, err := c.admitAncillaryCatalog(sessionCtx, pluginID, provider, generation, route, reference.Address.Type, named)
	if err != nil {
		return ctx, err
	}
	if renews {
		if reference, err = c.renewed(pluginID, route, reference, was, admission); err != nil {
			return ctx, err
		}
		// What was admitted so far is the retired reference. The one that is used is admitted as itself.
		if ctx, err = c.admit(ctx, operation, referenceTarget(pluginID, route, reference)); err != nil {
			return ctx, err
		}
	}
	catalog := admission.catalog
	if len(catalog.Revision) > resourcev2.MaxCatalogRevisionBytes {
		return ctx, resourcev2.NewError("RESOURCE_LIMIT", "The accepted catalog revision exceeds the transport limit.")
	}
	if err := resourcev2.ValidateCatalogRevision(catalog.Revision); err != nil {
		return ctx, err
	}
	var scope resourcev2.QueryScope
	for _, descriptor := range catalog.Types {
		if descriptor.Type == reference.Address.Type {
			scope, err = resourcev2.ScopeForAddress(reference.Address, descriptor)
			if err != nil {
				return ctx, err
			}
			break
		}
	}
	// Keep the original request lifetime. The temporary catalog acquisition
	// context is canceled on return and must never own the utility operation.
	admitted = context.WithValue(ctx, sourceEpochKey{}, captureCatalogAdmission(sessionCtx, generation).epoch)
	admitted = context.WithValue(admitted, referenceFenceKey{}, referenceFence{plugin: pluginID, generation: generation})
	admitted = resourcev2.WithCatalogRevision(admitted, catalog.Revision)
	target := resourcev2.ReadTarget{Route: route, Provider: reference.Address.Provider, Authority: reference.Address.Authority, Type: reference.Address.Type, Scope: scope}
	admitted, err = c.boundary.Reauthorize(admitted, referenceQueryTarget(pluginID, target, reference))
	if err != nil {
		return admitted, err
	}
	if err := c.currentGeneration(admitted, pluginID, generation); err != nil {
		return admitted, err
	}
	request, _ := invocation.FromContext(admitted)
	admitted = resourcev2.WithSession(admitted, resourcev2.Session{Connection: connectionForRoute(route), PluginConfig: nil, RequestID: request.ID(), RequesterID: string(request.Principal().Kind()), PluginID: pluginID, Values: nil})
	system := systemOf(catalog, reference.Address.Type)
	if system.ID == "" {
		// Not said now: the one that was said stays what a later one is compared with.
		system = was.System
	}
	admitted = WithAdmittedReference(admitted, AdmittedReference{Reference: reference, System: system})
	// The batch scopes catalog sharing to admission only; delivery-time work
	// that re-admits through this context must acquire its own catalog.
	return context.WithValue(admitted, admissionBatchContextKey{}, (*admissionBatch)(nil)), nil
}
