package resource

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// ViewArm is the arm of the data plane (viewdata.ViewDataService) that reads source sessions: the bindings of the sources resources and object. A binding becomes the target and
// the update mode that the coordinator keys its sessions by, and a view of it is a view of the coordinator, so that every rule of the sessions holds for it as it held for a view
// that a window opened with a resolved target: one session for each audience and target, a reader admitted with its own principal at attach and at every frame that gives rows,
// a reader whose access lapses retired alone, and a view that belongs to the window that opened it and to no other.
//
// The arm admits every call itself, with the principal in the context that the service gives it: it decides nothing that the service has not been asked.
type ViewArm struct{ c *controller }

var (
	_ viewdata.Arm    = (*ViewArm)(nil)
	_ viewdata.Puller = (*ViewArm)(nil)
)

// ViewArm is the arm of the data plane that reads the sessions of this controller. Native composition only.
func (c *controller) ViewArm() *ViewArm { return &ViewArm{c: c} }

// Sources are the sources of bindings that the arm reads.
func (*ViewArm) Sources() []viewdata.Source {
	return []viewdata.Source{viewdata.SourceResources, viewdata.SourceObject}
}

// Open opens a view of a resources or an object binding. The binding names a plugin, a connection and a type, and no provider or authority: the arm resolves the target the
// way ResolveTarget does for a page, so a binding is never stale against the catalog of its route, and opens the view the coordinator keeps for that target.
func (a *ViewArm) Open(ctx context.Context, binding viewdata.Binding, reader viewdata.Reader) (viewdata.Opened, error) {
	switch b := binding.(type) {
	case viewdata.ResourcesBinding:
		return a.openResources(ctx, b, reader)
	case viewdata.ObjectBinding:
		return a.openObject(ctx, b, reader)
	case viewdata.GraphBinding, viewdata.ReadBinding, viewdata.SchemaBinding:
	}
	return viewdata.Opened{}, resourcev2.NewError("UNSUPPORTED", "Source sessions do not read the source of this binding.")
}

func (a *ViewArm) openResources(ctx context.Context, b viewdata.ResourcesBinding, reader viewdata.Reader) (viewdata.Opened, error) {
	if b.First == viewdata.FirstPage {
		return viewdata.Opened{}, resourcev2.NewError("UNSUPPORTED", "Binding field \"first\" asks for an early first page, which the host does not give yet.")
	}
	resolved, err := a.c.ResolveTarget(ctx, b.Plugin, ResolveTargetRequest{
		Route: resourcev2.AccessRoute{Connection: b.Connection}, Type: b.Type, Representation: b.Representation, Scope: b.Scope,
	})
	if err != nil {
		return viewdata.Opened{}, err
	}
	// The key of the view is the key of the binding as resolved: a representation left empty, and a dimension left out, are the catalog's own words once resolved. Two bindings that
	// the catalog reads as one target are of one key, as they read one session.
	b.Representation, b.Scope = resolved.Target.Representation, resolved.Target.Scope
	return a.open(ctx, b.Plugin, b, resolved, string(b.Updates), reader)
}

// openObject opens the view of one object: the source session of the collection that holds that one object, read with the object's identity as its scope. The scope is what the
// catalog lets the arm say of one object and no more: every query dimension that is also an identity dimension of the type is the value the reference has for it, and the one query
// dimension that no identity dimension names (a name, in a catalog that selects by name) is the reference's id. A type that declares no such dimension is read through the
// collection its identity dimensions give, and the reader takes the object from it. The reference's incarnation, if it names one, is the reader's to check against the record.
func (a *ViewArm) openObject(ctx context.Context, b viewdata.ObjectBinding, reader viewdata.Reader) (viewdata.Opened, error) {
	if b.Subject.Part != nil {
		return viewdata.Opened{}, resourcev2.NewError("UNSUPPORTED", "Binding field \"subject.part\" names a part of a resource, which the host does not read yet.")
	}
	address := b.Subject.Reference.Address
	catalog, err := a.c.Catalog(ctx, b.Plugin, resourcev2.CatalogRequest{Route: b.Subject.Route, Refresh: false})
	if err != nil {
		return viewdata.Opened{}, err
	}
	scope, err := objectScope(catalog, address)
	if err != nil {
		return viewdata.Opened{}, err
	}
	resolved, err := a.c.ResolveTarget(ctx, b.Plugin, ResolveTargetRequest{Route: b.Subject.Route, Type: address.Type, Representation: b.Representation, Scope: scope})
	if err != nil {
		return viewdata.Opened{}, err
	}
	if address.Provider != resolved.Target.Provider {
		return viewdata.Opened{}, resourcev2.NewError("INVALID_REQUEST", "Reference provider is not bound to this route.")
	}
	if address.Authority != resolved.Target.Authority {
		return viewdata.Opened{}, resourcev2.NewError("RESET_REQUIRED", "Reference authority is not current for this route.")
	}
	return a.open(ctx, b.Plugin, b, resolved, string(viewdata.UpdatesIfSupported), reader)
}

// objectScope is the query scope of the collection that holds the object that address names, as the type's declared dimensions say it.
func objectScope(catalog resourcev2.Catalog, address resourcev2.ResourceAddress) (resourcev2.QueryScope, error) {
	for i := range catalog.Types {
		descriptor := &catalog.Types[i]
		if descriptor.Type != address.Type {
			continue
		}
		if err := resourcev2.ValidateAddress(address, descriptor.IdentityDimensions); err != nil {
			return nil, err
		}
		identity := make(map[string]string, len(address.Scope))
		for _, entry := range address.Scope {
			identity[entry.Dimension] = entry.Value
		}
		scope := make(resourcev2.QueryScope, 0, len(descriptor.QueryDimensions))
		var selecting []string
		for _, dimension := range descriptor.QueryDimensions {
			value, named := identity[dimension.Name]
			if !named {
				selecting = append(selecting, dimension.Name)
				continue
			}
			scope = append(scope, oneOf(dimension.Name, value))
		}
		if len(selecting) == 1 {
			scope = append(scope, oneOf(selecting[0], address.ID))
		}
		return scope, nil
	}
	return nil, resourcev2.NewError("NOT_FOUND", "Resource type is not in the route catalog.")
}

func oneOf(dimension, value string) resourcev2.ScopeConstraint {
	values := []string{value}
	return resourcev2.ScopeConstraint{Dimension: dimension, Match: resourcev2.ScopeOneOf, Values: &values}
}

// open opens the coordinator's view of the resolved target. The label of the records is the reader's own when it gave one, and the one the resolution made otherwise.
func (a *ViewArm) open(ctx context.Context, pluginID string, binding viewdata.Binding, resolved ResolvedTarget, updates string, reader viewdata.Reader) (viewdata.Opened, error) {
	label := reader.TargetID
	if label == "" {
		label = resolved.TargetID
	}
	return a.c.openView(ctx, pluginID, HostSourceViewRequest{TargetID: label, Target: resolved.Target, Updates: updates, binding: binding, projection: reader.Projection})
}

// pluginOf is the plugin whose session the view of the id reads, and false when the coordinator holds no such view.
func (a *ViewArm) pluginOf(id string) (string, bool) {
	sc := a.c.sources
	sc.mu.Lock()
	v := sc.views[id]
	sc.mu.Unlock()
	if v == nil {
		return "", false
	}
	return v.session.pluginID, true
}

// Sync tells the view's window its snapshot again.
func (a *ViewArm) Sync(ctx context.Context, id string) error {
	pluginID, ok := a.pluginOf(id)
	if !ok {
		return resourcev2.NewError("NOT_FOUND", "Source view not found.")
	}
	return a.c.syncView(ctx, pluginID, id)
}

// Refresh reads the session of the view again, which tells every reader of the session its snapshot again, at most once in sourceRunRefreshInterval.
func (a *ViewArm) Refresh(ctx context.Context, id string) error {
	pluginID, ok := a.pluginOf(id)
	if !ok {
		return resourcev2.NewError("NOT_FOUND", "Source view not found.")
	}
	return a.c.refreshViewFor(ctx, pluginID, id, true)
}

// Close closes the view. A view that is not the caller's, or does not exist, is no error and no effect.
func (a *ViewArm) Close(ctx context.Context, id string) error {
	pluginID, ok := a.pluginOf(id)
	if !ok {
		return nil
	}
	return a.c.closeView(ctx, pluginID, id)
}

// Visible records that the view's panel is shown or hidden.
func (a *ViewArm) Visible(ctx context.Context, id string, visible bool) error {
	pluginID, ok := a.pluginOf(id)
	if !ok {
		return resourcev2.NewError("NOT_FOUND", "Source view not found.")
	}
	return a.c.visibleView(ctx, pluginID, id, visible)
}

// Pull answers the pull of a page of a browser: the events that the delivery of its window holds for the views it names.
func (a *ViewArm) Pull(ctx context.Context, ids []string, since map[string]string) (viewdata.Batch, error) {
	return a.c.pullViewEvents(ctx, ids, since)
}
