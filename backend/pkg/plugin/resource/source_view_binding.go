package resource

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// ViewArm is the arm of the data plane (viewdata.Service) that reads source sessions: the bindings of the sources resources and object. A binding becomes the target and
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

// Open resolves a resources or object binding and checks the reader's expected target before opening a view.
//
// A label is the label of a target that the reader holds, and the records of the view carry it. The host resolves the binding again, so a reader that gives a label says which provider
// and authority it resolved that target for, both: a label with neither, or with one of them, could be given the rows of another authority under the label of the one it holds.
// A reader that gives no label holds no target, and may leave them out.
func (a *ViewArm) Open(ctx context.Context, binding viewdata.Binding, reader viewdata.Reader) (viewdata.Opened, error) {
	if reader.TargetID != "" && (reader.ExpectedProvider == nil || reader.ExpectedAuthority == nil) {
		return viewdata.Opened{}, resourcev2.NewError("INVALID_REQUEST", "A request that names the label of a resolved target (\"targetId\") must give its \"expectedProvider\" and \"expectedAuthority\".")
	}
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

// openObject admits the entire collection needed to find the reference. A selection-only dimension is unrestricted: an opaque id never implies a selection.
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
	return a.open(ctx, b.Plugin, b, resolved, string(viewdata.UpdatesIfSupported), reader)
}

// objectScope is the query scope of the collection that holds the object that address names, as the type's declared dimensions say it.
func objectScope(catalog resourcev2.Catalog, address resourcev2.ResourceAddress) (resourcev2.QueryScope, error) {
	for i := range catalog.Types {
		if catalog.Types[i].Type == address.Type {
			return resourcev2.ScopeForAddress(address, catalog.Types[i])
		}
	}
	return nil, resourcev2.NewError("NOT_FOUND", "Resource type is not in the route catalog.")
}

// An object session admits the collection and reference but retains only the requested
// address and incarnation. Its phase is committed with its membership under
// the session lock, never inferred later from the number of delivered rows.
type sourceObject struct {
	// A tapped object must never carry one window's list into another
	// window's detail, including a later join or binding recovery.
	window      string
	covered     bool
	key         string
	grant       invocation.Target
	reference   resourcev2.ResourceReference
	replacement *string
	phase       viewdata.Phase
}

func (o *sourceObject) observe(header *sourceMemberHeader, exhausted bool) bool {
	o.replacement = nil
	switch {
	case header == nil && exhausted:
		o.phase = viewdata.PhaseNotFound
	case header == nil || o.reference.Incarnation != nil && header.reference.Incarnation == nil:
		o.phase = viewdata.PhaseUnavailable
	case o.reference.Incarnation != nil && !sameIncarnation(o.reference.Incarnation, header.reference.Incarnation):
		o.phase = viewdata.PhaseReplaced
		// Keep only the token so a delayed deletion of the old incarnation
		// cannot invalidate proof that a different object is present.
		o.replacement = header.reference.Incarnation
	default:
		o.phase = viewdata.PhaseReady
		return true
	}
	return false
}

// Filter after validating the transaction, before publishing any member,
// observation, count or receipt. A replacement also removes a former match.
func (s *sourceSession) selectObjectSnapshotLocked(exhausted bool) bool {
	o := s.object
	member := s.staging[o.key]
	if !o.observe(member.header, exhausted) && member.header != nil {
		delete(s.staging, o.key)
		s.stagingBytes -= member.size
		member.release()
	}
	// Seeing the address retires its stale evidence even when the provider
	// did not exhaust the entire collection.
	return exhausted || member.header != nil
}

func (o *sourceObject) selectChanges(touched map[string]*sourceMember) int {
	next, changed := touched[o.key]
	if !changed {
		return 0
	}
	if next == nil {
		o.observe(nil, true)
	} else if !o.observe(next.header, true) {
		touched[o.key] = nil
		return next.size
	}
	return 0
}

// open opens the coordinator's view of the resolved target. The label of the records is the reader's own when it gave one, and the one the resolution made otherwise.
func (a *ViewArm) open(ctx context.Context, pluginID string, binding viewdata.Binding, resolved ResolvedTarget, updates string, reader viewdata.Reader) (viewdata.Opened, error) {
	if reader.ExpectedProvider != nil && *reader.ExpectedProvider != resolved.Target.Provider ||
		reader.ExpectedAuthority != nil && *reader.ExpectedAuthority != resolved.Target.Authority {
		return viewdata.Opened{}, resourcev2.NewError("RESET_REQUIRED", "The resolved target is no longer current for this route.")
	}
	if object, ok := binding.(viewdata.ObjectBinding); ok {
		address := object.Subject.Reference.Address
		if address.Provider != resolved.Target.Provider {
			return viewdata.Opened{}, resourcev2.NewError("INVALID_REQUEST", "Reference provider is not bound to this route.")
		}
		if address.Authority != resolved.Target.Authority {
			return viewdata.Opened{}, resourcev2.NewError("RESET_REQUIRED", "Reference authority is not current for this route.")
		}
	}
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

// Visible tells the host that the view's panel is shown or hidden: a panel that stays hidden for viewdata.HiddenPause has its view closed (visibleView).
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
