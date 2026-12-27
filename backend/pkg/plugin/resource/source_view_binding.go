package resource

import (
	"context"
	"slices"

	"github.com/google/uuid"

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
	var lent *lentRead
	if reader.Contributor != "" {
		var err error
		if lent, err = a.c.lentReadOf(ctx, binding, reader.Contributor); err != nil {
			return viewdata.Opened{}, lentError(err)
		}
	}
	switch b := binding.(type) {
	case viewdata.ResourcesBinding:
		opened, err := a.openResources(ctx, b, reader, lent)
		return lentOpened(opened, err, lent)
	case viewdata.ObjectBinding:
		opened, err := a.openObject(ctx, b, reader, lent)
		return lentOpened(opened, err, lent)
	case viewdata.GraphBinding, viewdata.ReadBinding, viewdata.SchemaBinding:
	}
	return viewdata.Opened{}, resourcev2.NewError("UNSUPPORTED", "Source sessions do not read the source of this binding.")
}

func (a *ViewArm) openResources(ctx context.Context, b viewdata.ResourcesBinding, reader viewdata.Reader, lent *lentRead) (viewdata.Opened, error) {
	resolved, err := a.c.ResolveTarget(ctx, b.Plugin, ResolveTargetRequest{
		Route: resourcev2.AccessRoute{Connection: b.Connection}, Type: b.Type, Representation: b.Representation, Scope: b.Scope,
	})
	if err != nil {
		return viewdata.Opened{}, err
	}
	// The key of the view is the key of the binding as resolved: a representation left empty, and a dimension left out, are the catalog's own words once resolved. Two bindings that
	// the catalog reads as one target are of one key, as they read one session.
	b.Representation, b.Scope = resolved.Target.Representation, resolved.Target.Scope
	return a.open(ctx, b.Plugin, b, resolved, string(b.Updates), reader, false, lent)
}

// openObject reads the one record the reference names when the type declares the dimension that selects its id (a point read, admitted for that record alone), and the
// collection that holds it otherwise, admitted for the whole collection: a selection-only dimension that the type does not declare so stays unrestricted, as an opaque id never
// implies a selection.
func (a *ViewArm) openObject(ctx context.Context, b viewdata.ObjectBinding, reader viewdata.Reader, lent *lentRead) (viewdata.Opened, error) {
	if b.Subject.Part != nil {
		return viewdata.Opened{}, resourcev2.NewError("UNSUPPORTED", "Binding field \"subject.part\" names a part of a resource, which the host does not read yet.")
	}
	address := b.Subject.Reference.Address
	catalog, err := a.c.Catalog(ctx, b.Plugin, resourcev2.CatalogRequest{Route: b.Subject.Route, Refresh: false})
	if err != nil {
		return viewdata.Opened{}, err
	}
	scope, point, err := objectScope(catalog, address)
	if err != nil {
		return viewdata.Opened{}, err
	}
	// The catalog that decides is the host's own, not the one the reader saw. Every later open of the session asks again (sourceObject.readsAsCatalog).
	if b.Require == viewdata.RequirePointNotSensitive && !objectReadTypes(catalog)[address.Type].plainPoint() {
		return viewdata.Opened{}, resourcev2.NewError("UNSUPPORTED", "This type is not read one object at a time, or its values are sensitive.")
	}
	resolved, err := a.c.ResolveTarget(ctx, b.Plugin, ResolveTargetRequest{Route: b.Subject.Route, Type: address.Type, Representation: b.Representation, Scope: scope})
	if err != nil {
		return viewdata.Opened{}, err
	}
	return a.open(ctx, b.Plugin, b, resolved, string(viewdata.UpdatesIfSupported), reader, point, lent)
}

// objectScope is the query scope that reads the object that address names, as the type's declared dimensions say it, and whether it is a point read. A type that declares the
// dimension that selects its id (Dimension.SelectsID) is read at the one record (resourcev2.ScopeForPointRead); any other is read through the collection that holds it.
func objectScope(catalog resourcev2.Catalog, address resourcev2.ResourceAddress) (resourcev2.QueryScope, bool, error) {
	for i := range catalog.Types {
		if catalog.Types[i].Type != address.Type {
			continue
		}
		scope, err := resourcev2.ScopeForPointRead(address, catalog.Types[i])
		return scope, selectsID(catalog.Types[i]), err
	}
	return nil, false, resourcev2.NewError("NOT_FOUND", "Resource type is not in the route catalog.")
}

// selectsID says that the type declares the dimension that selects its id: an object of it is read as a point read.
func selectsID(descriptor resourcev2.ResourceType) bool {
	return slices.ContainsFunc(descriptor.QueryDimensions, func(d resourcev2.Dimension) bool { return d.SelectsID })
}

// errObjectReadChanged is how an object session ends when the catalog no longer reads its object as the session does: as a point read where the type stopped
// declaring the dimension that selects its id, or as its collection where the type started to. The session never reads the other way for readers admitted for the
// one it read: it fails, and the binding is opened again, admitted for what it reads then.
var errObjectReadChanged = resourcev2.NewError(scopeCodeResetRequired, "The catalog changed how this object is read. Open the binding again.")

// readsAsCatalog says that the object session reads its object as the catalog says it is read: a point read exactly when the type declares the dimension that selects
// its id, and, for a guarded session, of a type that is not sensitive. A session of no object, and a catalog without the type, are not its to say.
func (o *sourceObject) readsAsCatalog(catalog resourcev2.Catalog, typ string) bool {
	if o == nil {
		return true
	}
	for i := range catalog.Types {
		if catalog.Types[i].Type == typ {
			read := objectReadOf(catalog.Types[i])
			return read.selectsID == o.point && (!o.guarded || read.plainPoint())
		}
	}
	return true
}

// retireObjectRead ends an object session whose catalog no longer reads its object as it does (retireObjectReadLocked). A generation names the attempt that found
// it, and an attempt that is no longer the session's retires nothing; an empty one is any.
func (s *sourceSession) retireObjectRead(generation string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sc := s.coordinator
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if s.closed || generation != "" && s.generation != generation {
		return
	}
	s.retireObjectReadLocked()
}

// retireObjectReadLocked ends the object session for good (errObjectReadChanged): its stream, its rows, its reads and its readers' state end at once, and nothing
// opens it again. A refresh and a recovery of it fail before they ask the plugin (objectRetired), and it leaves its key, so a binding that is opened later, even
// when the catalog changed back, reads a session of its own. It stays the coordinator's until its last reader leaves, and closes then. The caller holds the session's
// lock and the coordinator's.
func (s *sourceSession) retireObjectReadLocked() {
	if s.objectRetired {
		return
	}
	s.rebindFailedLocked(errObjectReadChanged)
	s.readBindingRetired = true
	s.objectRetired = true
	s.coordinator.leaveKeyLocked(s)
}

// leaveKeyLocked keeps the session for the readers it has and takes it out of the reach of new ones: a binding opened from now on reads a session of its own.
func (sc *sourceCoordinator) leaveKeyLocked(s *sourceSession) {
	if sc.sessions[s.key] == s {
		delete(sc.sessions, s.key)
		s.key += "\x00retired:" + uuid.NewString()
		sc.sessions[s.key] = s
	}
}

// objectReadFencedLocked says that no catalog committed since the object session read its catalog changed how its type reads (catalogBindingState.objectReadCurrent):
// the commit of such a catalog fences the session at once, and it applies, opens and delivers nothing more, even when a later commit changes the type back. A session
// of no object is always current. The caller holds the session's lock and pluginsMu, so no commit can come between this answer and what the caller does under it.
func (s *sourceSession) objectReadFencedLocked() bool {
	if s.object == nil {
		return true
	}
	binding, _ := s.ctx.Value(sourceBindingKey{}).(sourceBinding)
	return s.pluginGeneration.catalogBindings[s.target.Route.Connection].objectReadCurrent(s.target.Type, binding.ObjectReads, s.object.guarded)
}

// objectReadCurrent is catalogBindingState.objectReadCurrent for an object read of target that took taken, under pluginsMu.
func (c *controller) objectReadCurrent(generation *pluginState, target resourcev2.ReadTarget, taken objectCounts, guarded bool) bool {
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	return generation.catalogBindings[target.Route.Connection].objectReadCurrent(target.Type, taken, guarded)
}

// objectReadCurrentLocked is objectReadFencedLocked for a caller that holds the session's lock and not pluginsMu.
func (s *sourceSession) objectReadCurrentLocked() bool {
	if s.object == nil {
		return true
	}
	c := s.coordinator.ctrl
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	return s.objectReadFencedLocked()
}

// objectReadCurrent is objectReadCurrentLocked under the session's lock.
func (s *sourceSession) objectReadCurrent() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.objectReadCurrentLocked()
}

// retireStaleObjectReads retires, right after a catalog of the route is committed, every object session that the commit fenced (objectReadCurrentLocked), whatever
// the catalog's search refresh does later.
func (sc *sourceCoordinator) retireStaleObjectReads(pluginID, connection string) {
	sc.mu.Lock()
	var sessions []*sourceSession
	for _, s := range sc.sessions {
		if s.object != nil && s.pluginID == pluginID && s.target.Route.Connection == connection {
			sessions = append(sessions, s)
		}
	}
	sc.mu.Unlock()
	for _, s := range sessions {
		s.mu.Lock()
		if !s.closed && !s.objectReadCurrentLocked() {
			sc.mu.Lock()
			s.retireObjectReadLocked()
			sc.mu.Unlock()
		}
		s.mu.Unlock()
	}
}

// pointCoverage is what a point read keeps of the coverage its plugin reported: its words about what it did not read could name another record, so any limitation is
// the host's own sentence.
func pointCoverage(coverage resourcev2.SourceCoverage) resourcev2.SourceCoverage {
	if len(coverage.Limitations) != 0 {
		coverage.Limitations = []string{pointReadLimitation}
	}
	return coverage
}

// pointFrame is the frame with pointCoverage applied to every coverage it carries. The plugin's frame is not changed.
func pointFrame(frame resourcev2.SourceFrame) resourcev2.SourceFrame {
	if frame.SnapshotEnd != nil {
		end := *frame.SnapshotEnd
		end.Coverage = pointCoverage(end.Coverage)
		frame.SnapshotEnd = &end
	}
	if frame.Changes != nil && frame.Changes.Coverage != nil {
		changes := *frame.Changes
		coverage := pointCoverage(*changes.Coverage)
		changes.Coverage = &coverage
		frame.Changes = &changes
	}
	return frame
}

// An object session admits the collection and reference but retains only the requested
// address and incarnation. Its phase is committed with its membership under
// the session lock, never inferred later from the number of delivered rows.
//
// A point read (point) reads the one record and nothing else, and its readers are admitted for that record (grant) alone: the plugin declared the dimension that
// selects its id, the open names the record, and the plugin's first frame confirms it (resourcev2.SourcePhaseTracker fails the session otherwise). It never covers another reader.
type sourceObject struct {
	point       bool
	guarded     bool // the binding requires a point read of a type that is not sensitive
	key         string
	grant       invocation.Target
	reference   resourcev2.ResourceReference
	replacement *string
	phase       viewdata.Phase
}

// pointReadLimitation is what the host says of a point read whose plugin reported limitations: the plugin's own words could name another record.
const pointReadLimitation = "The source limited its read of this record."

// pointAddress is the address the open of a point read names, and nil for any other session.
func (o *sourceObject) pointAddress() *resourcev2.ResourceAddress {
	if o == nil || !o.point {
		return nil
	}
	address := o.reference.Address
	address.Scope = slices.Clone(address.Scope)
	return &address
}

// sourceAccess is what a reader of target is admitted for: the one record of a point read, and the collection that target reads otherwise.
func sourceAccess(pluginID string, target resourcev2.ReadTarget, object *sourceObject) invocation.Target {
	if object != nil && object.point {
		return object.grant
	}
	return readTarget(pluginID, target)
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
func (a *ViewArm) open(ctx context.Context, pluginID string, binding viewdata.Binding, resolved ResolvedTarget, updates string, reader viewdata.Reader, point bool, lent *lentRead) (viewdata.Opened, error) {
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
	if lent != nil {
		if err := lent.prime(ctx, a.c, resolved.Target.Representation); err != nil {
			return viewdata.Opened{}, err
		}
	}
	return a.c.openView(ctx, pluginID, HostSourceViewRequest{TargetID: label, Target: resolved.Target, Updates: updates, binding: binding, projection: reader.Projection, point: point, loaded: nil, lent: lent})
}

// lentOpened is what the window of a lent view is answered: a failure without the words of the owner's plugin, and a target that names no connection of the owner.
func lentOpened(opened viewdata.Opened, err error, lent *lentRead) (viewdata.Opened, error) {
	if lent == nil {
		return opened, err
	}
	opened.Target.Route = resourcev2.AccessRoute{Connection: ""}
	return opened, lentError(err)
}

// lentFailure is err as the window of the view of the id is told it: of a lent view, without the words of the owner's plugin.
func (a *ViewArm) lentFailure(id string, err error) error {
	sc := a.c.sources
	sc.mu.Lock()
	v := sc.views[id]
	sc.mu.Unlock()
	if v == nil || v.lent == nil {
		return err
	}
	return lentError(err)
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
	return a.lentFailure(id, a.c.syncView(ctx, pluginID, id))
}

// Refresh reads the session of the view again, which tells every reader of the session its snapshot again, at most once in sourceRunRefreshInterval.
func (a *ViewArm) Refresh(ctx context.Context, id string) error {
	_, err := a.RefreshMarked(ctx, id)
	return err
}

// RefreshMarked is Refresh that also answers the mark which the verdict of the read carries (viewdata.HostSourceStatus.Answers).
func (a *ViewArm) RefreshMarked(ctx context.Context, id string) (uint64, error) {
	pluginID, ok := a.pluginOf(id)
	if !ok {
		return 0, resourcev2.NewError("NOT_FOUND", "Source view not found.")
	}
	mark, err := a.c.refreshViewFor(ctx, pluginID, id, true)
	return mark, a.lentFailure(id, err)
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
	err := a.c.visibleView(ctx, pluginID, id, visible)
	if err == nil {
		sc := a.c.sources
		sc.mu.Lock()
		if v := sc.views[id]; v != nil && v.lent != nil {
			v.lent.away.Store(!visible)
		}
		sc.mu.Unlock()
	}
	return err
}

// Pull answers the pull of a page of a browser: the events that the delivery of its window holds for the views it names.
func (a *ViewArm) Pull(ctx context.Context, ids []string, since map[string]string) (viewdata.Batch, error) {
	return a.c.pullViewEvents(ctx, ids, since)
}
