package resource

import (
	"context"
	"slices"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A type's presentation is plugin data that chooses what a person sees first, so the catalog the host serves a window
// holds of it only what the host may draw. The catalog that leaves for anyone else holds none (ObserveCatalog).
//
// The members that name a value of a record (the columns, the creation time, the status word and the conditions) are
// served only while the host can say, from what it holds already, that the value is not secret. Reading a catalog makes
// no call for a schema, because opening a list reads one.
//
//   - A path with a member name that the host's rules hold secret is dropped.
//   - A type whose history is sensitive has none.
//   - The host must hold the type's schema: read under this catalog revision and authority, and still fresh. A type with
//     no schema, one not read yet, one read too long ago and one whose last read failed have none.
//   - The schema's document must pass the hint gate, and must declare the path to a scalar; the conditions' path must be
//     a list whose items are all described alike.
//
// The other members (the status roles, the read-only paths, the group and the list mode) show no value and pass as sent.
//
// A window keeps a catalog until something tells it otherwise, so the host does: EventCatalogPresentation.

// EventCatalogPresentation tells a window that the presentation hints of a connection's types changed. It carries no
// hint: a window reads the catalog again for them.
//
// It names a plugin, a connection and a type, so it goes to the native windows that were served that connection's
// catalog, each through its own, and to no other. A page of a browser cannot be addressed: Wails sends what is emitted
// to one to every page and every socket, so what is sent there names nothing (see [emitTo]).
const EventCatalogPresentation = "resource/catalog/presentation"

// catalogWindowKey holds, in the context of a catalog call, the window that the answer goes to. Only the service that a
// window calls puts it there.
type catalogWindowKey struct{}

// CatalogPresentationChange is the payload of EventCatalogPresentation.
type CatalogPresentationChange struct {
	// PluginID and ConnectionID are empty in what a page of a browser is told: any catalog it holds may have changed.
	PluginID     string `json:"pluginId"`
	ConnectionID string `json:"connectionId"`
	// Type is the type whose hints changed. Empty is every type of the connection.
	Type string `json:"type,omitempty"`
	// Withdrawn says that a hint a window may hold no longer holds: it is to be dropped now. Without it the catalog only
	// has more to show, which a screen may take on its next visit.
	Withdrawn bool `json:"withdrawn"`
}

//nolint:gochecknoinits // Wails discovers event types only from direct RegisterEvent calls, which it asks to be made in init functions.
func init() {
	application.RegisterEvent[CatalogPresentationChange](EventCatalogPresentation)
}

// hintRecord is what the host knows that windows hold of one type's hints.
type hintRecord struct {
	representation string
	// served says that a window may hold hints that name values, served under revision. It stays until those hints are
	// withdrawn: a later answer that withheld them took none back.
	served   bool
	revision string
	// provider and authority are what the served hints' type was bound to.
	provider, authority string
	// current says that the last answer, or a signal since, is up to date with a schema of the type, which document and
	// root name. A window that was answered without one is told when there is one to read.
	current  bool
	document [32]byte
	root     resourcecatalog.NodeID
}

func (r *hintRecord) withdraw() {
	r.served, r.current, r.document, r.root = false, false, [32]byte{}, 0
}

// presentationNotice is what the log last told of the dropped blocks of a route.
type presentationNotice struct {
	revision string
	types    int
}

// admitPresentations returns catalog with the presentation of each type cut to what the host may draw. It counts each
// type that lost a part in catalog.Dropped. The catalog's own slices and blocks are the plugin's answer, which other
// readers may share: a block that changes is replaced in a copy.
func (c *controller) admitPresentations(ctx context.Context, pluginID string, route resourcev2.AccessRoute, admission catalogAdmission, catalog resourcev2.Catalog) resourcev2.Catalog {
	var types []resourcev2.ResourceType
	for i := range catalog.Types {
		descriptor := &catalog.Types[i]
		declared := descriptor.Presentation
		if declared == nil {
			continue
		}
		var (
			admitted *resourcev2.TypePresentation
			dropped  bool
		)
		if namesValues(declared) {
			admitted, dropped = c.presentHints(ctx, pluginID, route, admission, &catalog, descriptor)
		} else {
			admitted, dropped = admitPresentation(ctx, declared, nil, false)
		}
		if dropped {
			catalog.Dropped.Presentation++
		}
		if admitted == declared {
			continue
		}
		if types == nil {
			types = slices.Clone(catalog.Types)
		}
		types[i].Presentation = admitted
	}
	if types != nil {
		catalog.Types = types
	}
	c.noticeDroppedPresentations(ctx, pluginID, route.Connection, catalog)
	return catalog
}

// holdCatalog notes the window that is about to be answered with a catalog of the route, which the changes of the
// catalog's hints are then told to. presentationMu is held. A window that is gone is not noted: RetireSourceOwner
// fences its owner before it releases what it held.
func (c *controller) holdCatalog(ctx context.Context, route schemaRoute) {
	window, ok := ctx.Value(catalogWindowKey{}).(application.Window)
	if !ok {
		return
	}
	request, ok := invocation.FromContext(ctx)
	if !ok || request.Principal().Kind() != invocation.KindWindow || c.sources.delivery.Retired(request.Principal().Owner()) {
		return
	}
	if c.holders == nil {
		c.holders = map[schemaRoute]map[string]application.Window{}
	}
	if c.holders[route] == nil {
		c.holders[route] = map[string]application.Window{}
	}
	c.holders[route][request.Principal().Owner()] = window
}

// releaseCatalogs forgets a window that is gone.
func (c *controller) releaseCatalogs(owner string) {
	c.presentationMu.Lock()
	defer c.presentationMu.Unlock()
	for route, windows := range c.holders {
		delete(windows, owner)
		if len(windows) == 0 {
			delete(c.holders, route)
		}
	}
}

// presentHints admits a block that names values, from the schema held now, and records what the window is answered.
// The schema is read and the answer recorded under one lock, so that a schema that is read meanwhile is heard after
// the record it has to be compared with (schemaResolved).
func (c *controller) presentHints(ctx context.Context, pluginID string, route resourcev2.AccessRoute, admission catalogAdmission, catalog *resourcev2.Catalog, descriptor *resourcev2.ResourceType) (*resourcev2.TypePresentation, bool) {
	change := CatalogPresentationChange{PluginID: pluginID, ConnectionID: route.Connection, Type: descriptor.Type, Withdrawn: true}
	key := schemaRoute{pluginID: pluginID, connection: route.Connection}
	representation, ok := defaultRepresentation(descriptor)
	c.presentationMu.Lock()
	c.holdCatalog(ctx, key)
	var (
		schema    *resourcecatalog.Schema
		authority string
	)
	if ok && admission.generation != nil {
		schema, authority = c.heldSchema(pluginID, route, admission, catalog.Provider, catalog.Revision, descriptor, representation)
	}
	sensitive := descriptor.History != nil && descriptor.History.Sensitive
	admitted, dropped := admitPresentation(ctx, descriptor.Presentation, schema, sensitive)

	record := c.presented[key][descriptor.Type]
	withdrawn := record.served && record.revision != catalog.Revision
	if withdrawn {
		record.withdraw()
	}
	record.representation, record.current = representation.ID, schema != nil
	if schema != nil {
		record.document, record.root = schema.Document.Digest, schema.Root
		if namesValues(admitted) {
			record.served, record.revision, record.provider, record.authority = true, catalog.Revision, catalog.Provider, authority
		}
	}
	if c.presented == nil {
		c.presented = map[schemaRoute]map[string]hintRecord{}
	}
	if c.presented[key] == nil {
		c.presented[key] = map[string]hintRecord{}
	}
	c.presented[key][descriptor.Type] = record
	c.presentationMu.Unlock()
	if withdrawn {
		c.emitPresentation(change)
	}
	return admitted, dropped
}

// boundAuthority is the authority the type is bound to now.
func (c *controller) boundAuthority(pluginID, connection, provider, typ string) (string, bool) {
	c.finite.mu.Lock()
	defer c.finite.mu.Unlock()
	return c.finite.authorities[pluginID].Bound(pluginID, connection, provider, typ)
}

// heldSchema is the schema of the type that the host still answers with, under the authority the type is bound to now,
// and that authority.
func (c *controller) heldSchema(pluginID string, route resourcev2.AccessRoute, admission catalogAdmission, provider, revision string, descriptor *resourcev2.ResourceType, representation resourcev2.Representation) (*resourcecatalog.Schema, string) {
	authority, bound := c.boundAuthority(pluginID, route.Connection, provider, descriptor.Type)
	if !bound {
		return nil, ""
	}
	key := resourcecatalog.ConnectionKey{PluginID: pluginID, Generation: admission.generation.generationID, Connection: route.Connection, Epoch: admission.epoch.Epoch}
	return c.schemas.Held(key, revision, authority, descriptor, representation), authority
}

// withdrawRetiredPresentations withdraws the hints that were served under an authority that their type is no longer
// bound to: a connection can be found to reach another backing with no change of its catalog's revision.
func (c *controller) withdrawRetiredPresentations(pluginID, connection string) {
	route := schemaRoute{pluginID: pluginID, connection: connection}
	var retired []string
	c.presentationMu.Lock()
	for typ, record := range c.presented[route] {
		if !record.served {
			continue
		}
		if authority, bound := c.boundAuthority(pluginID, connection, record.provider, typ); !bound || authority != record.authority {
			record.withdraw()
			c.presented[route][typ] = record
			retired = append(retired, typ)
		}
	}
	c.presentationMu.Unlock()
	for _, typ := range retired {
		c.emitPresentation(CatalogPresentationChange{PluginID: pluginID, ConnectionID: connection, Type: typ, Withdrawn: true})
	}
}

// defaultRepresentation is the representation that a list and a detail of the type read, whose schema the hints are of.
func defaultRepresentation(descriptor *resourcev2.ResourceType) (resourcev2.Representation, bool) {
	for _, representation := range descriptor.Representations {
		if representation.ID == descriptor.DefaultRepresentation {
			return representation, true
		}
	}
	var none resourcev2.Representation
	return none, false
}

// namesValues says that a block has a member that names a value of a record.
func namesValues(p *resourcev2.TypePresentation) bool {
	return p != nil && (len(p.Columns) > 0 || len(p.CreatedField) > 0 || len(p.StatusField) > 0 || p.ConditionsField != nil)
}

// schemaResolved hears every schema that the host reads. Hints served from another reading of the type's schema, or
// from one that the host can no longer read, are withdrawn. A window that was answered without a schema, or from
// another one, is told that there is more to read.
func (c *controller) schemaResolved(key resourcecatalog.ConnectionKey, typ, representation string, schema *resourcecatalog.Schema) {
	route := schemaRoute{pluginID: key.PluginID, connection: key.Connection}
	change := CatalogPresentationChange{PluginID: key.PluginID, ConnectionID: key.Connection, Type: typ, Withdrawn: false}
	c.presentationMu.Lock()
	record, known := c.presented[route][typ]
	if !known || record.representation != representation {
		c.presentationMu.Unlock()
		return
	}
	same := schema != nil && schema.Document.Digest == record.document && schema.Root == record.root
	switch {
	case record.served && !same:
		change.Withdrawn = true
		record.withdraw()
	case schema == nil || (same && record.current):
		c.presentationMu.Unlock()
		return
	default:
		record.current, record.document, record.root = true, schema.Document.Digest, schema.Root
	}
	c.presented[route][typ] = record
	c.presentationMu.Unlock()
	c.emitPresentation(change)
}

// withdrawPresentations withdraws every hint served for a connection: its catalog moved on.
func (c *controller) withdrawPresentations(pluginID, connection string) {
	route := schemaRoute{pluginID: pluginID, connection: connection}
	served := false
	c.presentationMu.Lock()
	for typ, record := range c.presented[route] {
		if record.served {
			served = true
			record.withdraw()
			c.presented[route][typ] = record
		}
	}
	c.presentationMu.Unlock()
	if served {
		c.emitPresentation(CatalogPresentationChange{PluginID: pluginID, ConnectionID: connection, Type: "", Withdrawn: true})
	}
}

// forgetPresentations withdraws and forgets the records of a connection, or of every connection of the plugin. The
// windows that held its catalog are told first, and then forgotten with it.
func (c *controller) forgetPresentations(pluginID, connection string) {
	var routes []schemaRoute
	c.presentationMu.Lock()
	for route := range c.presented {
		if route.pluginID == pluginID && (connection == "" || route.connection == connection) {
			routes = append(routes, route)
		}
	}
	c.presentationMu.Unlock()
	for _, route := range routes {
		c.withdrawPresentations(route.pluginID, route.connection)
		c.presentationMu.Lock()
		delete(c.presented, route)
		delete(c.holders, route)
		c.presentationMu.Unlock()
	}
}

// emitPresentation tells the windows that hold the catalog of the change's connection. Delivery to a window can wait
// for the window's thread, and a change is found under the controller's locks, so it is made on its own goroutine. The
// order of two changes does not matter: each one only makes a window read again, or drop what it may no longer hold.
func (c *controller) emitPresentation(change CatalogPresentationChange) {
	var (
		natives []application.Window
		page    application.Window
	)
	c.presentationMu.Lock()
	for _, window := range c.holders[schemaRoute{pluginID: change.PluginID, connection: change.ConnectionID}] {
		if invocation.IsBrowserPage(window) {
			page = window
		} else {
			natives = append(natives, window)
		}
	}
	c.presentationMu.Unlock()
	if len(natives) == 0 && page == nil {
		return
	}
	go func() {
		for _, window := range natives {
			emitTo(window, EventCatalogPresentation, change)
		}
		// One page stands for all: what a page emits reaches every one of them.
		if page != nil {
			emitTo(page, EventCatalogPresentation, CatalogPresentationChange{PluginID: "", ConnectionID: "", Type: "", Withdrawn: change.Withdrawn})
		}
	}()
}

// noticeDroppedPresentations tells a developer that blocks were dropped, once for each change of the revision or the
// count of a route. It names no text of the plugin's.
func (c *controller) noticeDroppedPresentations(ctx context.Context, pluginID, connection string, catalog resourcev2.Catalog) {
	if catalog.Dropped.Presentation == 0 {
		return
	}
	notice := presentationNotice{revision: catalog.Revision, types: catalog.Dropped.Presentation}
	if previous, _ := c.presentationNotices.Swap(schemaRoute{pluginID: pluginID, connection: connection}, notice); previous == notice {
		return
	}
	c.logger.Warnw(ctx, "resource type presentation dropped or partly dropped", "plugin_id", pluginID, "types", notice.types)
}

// presentationHints decides the value-naming members of one type's presentation.
type presentationHints struct {
	schema    *resourcecatalog.Schema // nil: the host holds none
	sensitive bool                    // the type's history is sensitive
	refused   bool                    // a member was refused for what it names, not for want of a schema
}

// allows says that values may be named at all, and that none of the names is a secret's.
func (h *presentationHints) allows(names []string) bool {
	for depth, name := range names {
		if secretMemberName(name, depth) {
			h.refused = true
			return false
		}
	}
	if h.sensitive || (h.schema != nil && h.schema.WithholdsHints()) {
		h.refused = true
		return false
	}
	return h.schema != nil
}

// scalar says that the value at the path may be drawn: the schema declares it as a scalar.
func (h *presentationHints) scalar(ctx context.Context, path resourcev2.FieldPath) bool {
	if !h.allows(path) {
		return false
	}
	if approveObservedSchemaPath(ctx, h.schema, path) != nil {
		h.refused = true
		return false
	}
	return true
}

func (h *presentationHints) optional(ctx context.Context, path resourcev2.FieldPath) resourcev2.FieldPath {
	if len(path) == 0 || !h.scalar(ctx, path) {
		return nil
	}
	return path
}

// conditions is the hint with the members that may be drawn. Without its list, its type or its status there is none.
func (h *presentationHints) conditions(ctx context.Context, hint *resourcev2.ConditionsHint) *resourcev2.ConditionsHint {
	if hint == nil || !h.allows(hint.Path) {
		return nil
	}
	list, err := walkSchema(h.schema).members(ctx, hint.Path, listKinds)
	if err == nil {
		err = list.leaf()
	}
	var items schemaWalk
	if err == nil {
		items, err = list.step(ctx, resourcecatalog.PathSegment{Kind: resourcecatalog.SegmentItem, Name: ""}, objectKinds)
	}
	if err != nil {
		h.refused = true
		return nil
	}
	member := func(name string) string {
		if name == "" || !h.allows(append(slices.Clip(hint.Path), name)) {
			return ""
		}
		at, stepErr := items.step(ctx, resourcecatalog.PathSegment{Kind: resourcecatalog.SegmentField, Name: name}, scalarKinds)
		if stepErr == nil {
			stepErr = at.leaf()
		}
		if stepErr != nil {
			h.refused = true
			return ""
		}
		return name
	}
	out := *hint
	out.Type, out.Status = member(hint.Type), member(hint.Status)
	out.Reason, out.Message, out.Time = member(hint.Reason), member(hint.Message), member(hint.Time)
	if out.Type == "" || out.Status == "" {
		return nil
	}
	return &out
}

// admitPresentation returns what the host serves of a declared block, which is declared itself when nothing of it is
// withheld, and whether a part was refused. A part that only wants for a schema is withheld, not refused. A block that
// breaks a bound or the text rule of the SDK is dropped whole: the decoder of a remote plugin drops it first, and this
// holds a provider inside the host process to the same.
func admitPresentation(ctx context.Context, declared *resourcev2.TypePresentation, schema *resourcecatalog.Schema, sensitive bool) (*resourcev2.TypePresentation, bool) {
	if declared.Validate() != nil {
		return nil, true
	}
	hints := presentationHints{schema: schema, sensitive: sensitive, refused: false}
	out := *declared
	out.Columns = nil
	for i := range declared.Columns {
		if hints.scalar(ctx, declared.Columns[i].Path) {
			out.Columns = append(out.Columns, declared.Columns[i])
		}
	}
	out.CreatedField = hints.optional(ctx, declared.CreatedField)
	out.StatusField = hints.optional(ctx, declared.StatusField)
	out.ConditionsField = hints.conditions(ctx, declared.ConditionsField)
	if len(out.Columns) == len(declared.Columns) && len(out.CreatedField) == len(declared.CreatedField) &&
		len(out.StatusField) == len(declared.StatusField) && sameConditions(out.ConditionsField, declared.ConditionsField) {
		return declared, false
	}
	return &out, hints.refused
}

func sameConditions(a, b *resourcev2.ConditionsHint) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Type == b.Type && a.Status == b.Status && a.Reason == b.Reason && a.Message == b.Message && a.Time == b.Time
}
