package resource

import (
	"context"
	"reflect"
	"slices"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A type's presentation is plugin data that chooses what a person sees first, so the catalog the host serves a window
// holds of it only what the host may draw. The catalog that leaves for anyone else holds none (ObserveCatalog).
//
// The members that name a value of a record (the columns, the creation time, the status word, the conditions and the
// words read from them) are served only once the host has judged them against the type's schema and found none secret.
//
//   - A path with a member name that the host's rules hold secret is dropped.
//   - A type whose history is sensitive has none.
//   - The schema's document must pass the hint gate, and must declare the path to a scalar; the conditions' path must be
//     a list whose items are all described alike. Without the conditions there are no words read from them.
//
// The judgement is kept (hintVerdict), never the schema: it is made where a schema read is published, and holds while
// the catalog revision, the representation and the authority that it was made under do, however old the schema grows.
// Reading a catalog makes no call for a schema. Opening a list starts one read beside itself (vetPresentation), which
// nothing waits for.
//
// The other members (the status roles, the read-only paths, the group and the list mode) show no value and pass as sent.
//
// The same judgement lists where the write-only values of the type's records are, which the host's screens withhold.
//
// A window keeps a catalog until something tells it otherwise, so the host does: EventCatalogPresentation.

// EventCatalogPresentation tells a window that the presentation hints of a connection's types changed. It carries no
// hint: a window reads the catalog again for them.
//
// It names a plugin, a connection and a type, so it goes to the native windows that were served that connection's
// catalog, each through its own, and to no other. A page of a browser cannot be addressed: Wails sends what is emitted
// to one to every page and every socket, so what is sent there names nothing (see [emitTo]).
const EventCatalogPresentation = "resource/catalog/presentation"

// catalogAnswerKey holds, in the context of a catalog call, the answer that a window is given. Only the service that a
// window calls puts it there.
type catalogAnswerKey struct{}

// catalogAnswer is what a catalog call gathers for the window that asked: who it is, and where the write-only values of
// the types are.
type catalogAnswer struct {
	window    application.Window
	writeOnly map[string]resourcecatalog.WriteOnly
}

func (a *catalogAnswer) known(typ string, values resourcecatalog.WriteOnly) {
	if a.writeOnly == nil {
		a.writeOnly = map[string]resourcecatalog.WriteOnly{}
	}
	a.writeOnly[typ] = values
}

// CatalogPresentationChange is the payload of EventCatalogPresentation.
type CatalogPresentationChange struct {
	// PluginID and ConnectionID are empty in what a page of a browser is told: any catalog it holds may have changed.
	PluginID     string `json:"pluginId"`
	ConnectionID string `json:"connectionId"`
	// Type is the type whose hints changed. Empty is every type of the connection.
	Type string `json:"type,omitempty"`
	// Withdrawn says that a hint a window may hold no longer holds: it is to be dropped now. Without it the catalog only
	// has more to show.
	Withdrawn bool `json:"withdrawn"`
}

//nolint:gochecknoinits // Wails discovers event types only from direct RegisterEvent calls, which it asks to be made in init functions.
func init() {
	application.RegisterEvent[CatalogPresentationChange](EventCatalogPresentation)
}

// hintFacts is what a judgement of a type's hints was made under. It is served only while every one of them holds.
type hintFacts struct {
	connection          resourcecatalog.ConnectionKey
	revision, provider  string
	authority           string
	representation      resourcev2.Representation
	sensitive           bool
	declaredFingerprint *resourcev2.TypePresentation
}

func (f *hintFacts) equal(other *hintFacts) bool {
	return f.connection == other.connection && f.revision == other.revision && f.provider == other.provider &&
		f.authority == other.authority && f.representation == other.representation && f.sensitive == other.sensitive &&
		reflect.DeepEqual(f.declaredFingerprint, other.declaredFingerprint)
}

// hintVerdict is what one reading of a type's schema decided. It holds none of the schema.
type hintVerdict struct {
	facts hintFacts
	// sequence orders the readings: an older one that is published late replaces nothing.
	sequence uint64
	// failed says that the last reading found no answer: nothing is judged until one does.
	failed bool
	// admitted is the block that is served, which is nil for a type that declares none and the declared block itself when
	// nothing of it is withheld; dropped says that a part was refused.
	admitted  *resourcev2.TypePresentation
	dropped   bool
	writeOnly resourcecatalog.WriteOnly
}

// presentationNotice is what the log last told of the dropped blocks of a route.
type presentationNotice struct {
	revision string
	types    int
}

// admitPresentations returns catalog with the presentation of each type cut to what the host may draw: by the type's
// verdict, or without one only the members that name no value. It counts each type that lost a part in catalog.Dropped.
// The catalog's own slices and blocks are the plugin's answer, which other readers may share: a block that changes is
// replaced in a copy.
func (c *controller) admitPresentations(ctx context.Context, pluginID string, route resourcev2.AccessRoute, admission catalogAdmission, catalog resourcev2.Catalog) resourcev2.Catalog {
	answer, _ := ctx.Value(catalogAnswerKey{}).(*catalogAnswer)
	// A plugin that resolves no schema has no write-only mark, and no verdict is ever made of its types.
	schemaless := answer != nil && !c.resolvesSchemas(ctx, pluginID)
	at := schemaRoute{pluginID: pluginID, connection: route.Connection}
	var (
		types []resourcev2.ResourceType
		moved []string // types whose verdict was made under another revision than this catalog's
	)
	// The types of this catalog whose hints a schema has to judge, which an open of one of their lists reads.
	unjudged := map[string]bool{}
	c.presentationMu.Lock()
	if answer != nil {
		c.holdCatalog(ctx, at, answer.window)
	}
	for i := range catalog.Types {
		descriptor := &catalog.Types[i]
		declared := descriptor.Presentation
		if namesValues(declared) && !sensitiveHistory(descriptor) {
			unjudged[descriptor.Type] = true
		}
		admitted, dropped := declared, false
		verdict, held := c.currentVerdictLocked(at, admission, &catalog, descriptor)
		// A verdict of another revision is no verdict any more, for this window or for one that read it.
		if !held && verdict.facts.revision != "" && verdict.facts.revision != catalog.Revision {
			delete(c.verdicts[at], descriptor.Type)
			moved = append(moved, descriptor.Type)
		}
		switch {
		case held:
			if verdict.admitted != nil && verdict.facts.declaredFingerprint != verdict.admitted {
				admitted = verdict.admitted
			}
			dropped = verdict.dropped
			if answer != nil {
				answer.known(descriptor.Type, verdict.writeOnly)
			}
		case declared != nil:
			admitted, dropped = admitPresentation(ctx, declared, nil, sensitiveHistory(descriptor))
		}
		if schemaless {
			answer.known(descriptor.Type, resourcecatalog.WriteOnly{Everything: false, Paths: nil})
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
	if c.hinted == nil {
		c.hinted = map[schemaRoute]map[string]bool{}
	}
	c.hinted[at] = unjudged
	c.presentationMu.Unlock()
	for _, typ := range moved {
		c.emitPresentation(CatalogPresentationChange{PluginID: pluginID, ConnectionID: route.Connection, Type: typ, Withdrawn: true})
	}
	if types != nil {
		catalog.Types = types
	}
	c.noticeDroppedPresentations(ctx, pluginID, route.Connection, catalog)
	return catalog
}

// currentVerdictLocked is the verdict of the type, if what it was made under is what the catalog is answered under.
// presentationMu is held.
func (c *controller) currentVerdictLocked(at schemaRoute, admission catalogAdmission, catalog *resourcev2.Catalog, descriptor *resourcev2.ResourceType) (hintVerdict, bool) {
	verdict, held := c.verdicts[at][descriptor.Type]
	if !held || verdict.failed || admission.generation == nil {
		return verdict, false
	}
	representation, ok := defaultRepresentation(descriptor)
	if !ok {
		return verdict, false
	}
	authority, bound := c.boundAuthority(at.pluginID, at.connection, catalog.Provider, descriptor.Type)
	if !bound {
		return verdict, false
	}
	now := hintFacts{
		connection: resourcecatalog.ConnectionKey{PluginID: at.pluginID, Generation: admission.generation.generationID, Connection: at.connection, Epoch: admission.epoch.Epoch},
		revision:   catalog.Revision, provider: catalog.Provider, authority: authority, representation: representation,
		sensitive: sensitiveHistory(descriptor), declaredFingerprint: descriptor.Presentation,
	}
	return verdict, verdict.facts.equal(&now)
}

func sensitiveHistory(descriptor *resourcev2.ResourceType) bool {
	return descriptor.History != nil && descriptor.History.Sensitive
}

// resolvesSchemas says that the plugin reads schemas, or that the host cannot say that it does not.
func (c *controller) resolvesSchemas(ctx context.Context, pluginID string) bool {
	provider, err := c.getProvider(pluginID)
	if err != nil {
		return true
	}
	features, err := c.providerFeatures(ctx, pluginID, provider)
	return err != nil || features.Has(resourcev2.FeatureSchemaResolver)
}

// holdCatalog notes the window that is about to be answered with a catalog of the route, which the changes of the
// catalog's verdicts are then told to. presentationMu is held. A window that is gone is not noted: RetireSourceOwner
// fences its owner before it releases what it held.
func (c *controller) holdCatalog(ctx context.Context, route schemaRoute, window application.Window) {
	request, ok := invocation.FromContext(ctx)
	if window == nil || !ok || request.Principal().Kind() != invocation.KindWindow || c.sources.delivery.Retired(request.Principal().Owner()) {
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

// hasHints says that the catalog last served for the route has a member that names a value in the type's presentation.
// A catalog that no one was served has hints for no one.
func (c *controller) hasHints(pluginID, connection, typ string) bool {
	c.presentationMu.Lock()
	defer c.presentationMu.Unlock()
	return c.hinted[schemaRoute{pluginID: pluginID, connection: connection}][typ]
}

// vetPresentation reads the schema that the hints of a list's type are judged by, beside the open of the list: nothing
// waits for it, and its verdict is told to the windows as any other is. A schema that is still fresh is not read again,
// and one being read is shared.
func (c *controller) vetPresentation(ctx context.Context, pluginID string, route resourcev2.AccessRoute, typ string) {
	_, catalog, err := c.routeCatalog(ctx, pluginID, route)
	if err != nil {
		return
	}
	i := slices.IndexFunc(catalog.Types, func(descriptor resourcev2.ResourceType) bool { return descriptor.Type == typ })
	if i < 0 || !namesValues(catalog.Types[i].Presentation) || sensitiveHistory(&catalog.Types[i]) {
		return
	}

	representation, ok := defaultRepresentation(&catalog.Types[i])
	if !ok {
		return
	}
	request := resourcev2.SchemaRequest{Route: route, Type: typ, Target: resourcev2.SchemaTarget{Representation: &representation, Auxiliary: nil}}
	ctx, err = c.admit(ctx, "resource.ResolveEditorSchema", schemaInvocationTarget(pluginID, request))
	if err != nil {
		return
	}
	// A refusal or a failure is the verdict's to hear: it is published, or nothing is.
	defer finishResource(ctx, &err)
	provider, generation, sessionCtx, cleanup, err := c.operationGeneration(ctx, pluginID, route)
	if err != nil {
		return
	}
	defer cleanup()
	sessionCtx, admitted, err := c.admitSchemaTarget(sessionCtx, pluginID, provider, generation, request)
	if err != nil {
		return
	}
	_, err = admitted.entry.ResolveForView(sessionCtx, schemaBindingSource(provider), schemaDocumentSource(provider, route))
}

// boundAuthority is the authority the type is bound to now.
func (c *controller) boundAuthority(pluginID, connection, provider, typ string) (string, bool) {
	c.finite.mu.Lock()
	defer c.finite.mu.Unlock()
	return c.finite.authorities[pluginID].Bound(pluginID, connection, provider, typ)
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

// judgeSchema is the verdict of a published schema reading. A type that has no schema has no hint that names a value
// and no write-only mark.
func judgeSchema(published *resourcecatalog.Publication) hintVerdict {
	descriptor := &published.Descriptor
	verdict := hintVerdict{
		facts: hintFacts{
			connection: published.Key, revision: published.Revision, provider: published.Provider, authority: published.Authority,
			representation: published.Representation, sensitive: sensitiveHistory(descriptor), declaredFingerprint: descriptor.Presentation,
		},
		sequence: published.Sequence, failed: published.Err != nil,
		admitted: nil, dropped: false, writeOnly: resourcecatalog.WriteOnly{Everything: false, Paths: nil},
	}
	if verdict.failed {
		return verdict
	}
	ctx := context.Background()
	schema := published.Result.Schema
	if descriptor.Presentation != nil {
		verdict.admitted, verdict.dropped = admitPresentation(ctx, descriptor.Presentation, schema, verdict.facts.sensitive)
	}
	if schema != nil {
		verdict.writeOnly = schema.WriteOnly(ctx)
	}
	return verdict
}

// schemaResolved hears every schema that the host reads, and replaces the verdict of its type. A verdict that differs
// from the one the windows may hold withdraws it; a first one tells them that there is more to read.
func (c *controller) schemaResolved(published resourcecatalog.Publication) {
	representation, ok := defaultRepresentation(&published.Descriptor)
	if !ok || published.Representation != representation {
		return
	}
	at := schemaRoute{pluginID: published.Key.PluginID, connection: published.Key.Connection}
	typ := published.Descriptor.Type
	change := CatalogPresentationChange{PluginID: at.pluginID, ConnectionID: at.connection, Type: typ, Withdrawn: false}
	next := judgeSchema(&published)

	c.presentationMu.Lock()
	old, known := c.verdicts[at][typ]
	if known && old.sequence > next.sequence {
		c.presentationMu.Unlock()
		return
	}
	if c.verdicts == nil {
		c.verdicts = map[schemaRoute]map[string]hintVerdict{}
	}
	if c.verdicts[at] == nil {
		c.verdicts[at] = map[string]hintVerdict{}
	}
	if next.failed {
		next.writeOnly = old.writeOnly
	}
	c.verdicts[at][typ] = next
	c.presentationMu.Unlock()

	held := known && !old.failed
	switch {
	case next.failed:
		if !held {
			return
		}
		change.Withdrawn = true
	case held:
		// What a window was served no longer holds if a value it was told it may draw is told otherwise.
		change.Withdrawn = !reflect.DeepEqual(old.writeOnly, next.writeOnly) ||
			(namesValues(old.admitted) && !reflect.DeepEqual(old.admitted, next.admitted))
		if !change.Withdrawn && old.facts.equal(&next.facts) && reflect.DeepEqual(old.admitted, next.admitted) {
			return
		}
	}
	c.emitPresentation(change)
}

// lastWriteOnly is what the last reading of the type's schema that answered marked write-only, if one did.
func (c *controller) lastWriteOnly(pluginID, connection, typ string) resourcecatalog.WriteOnly {
	c.presentationMu.Lock()
	defer c.presentationMu.Unlock()
	return c.verdicts[schemaRoute{pluginID: pluginID, connection: connection}][typ].writeOnly
}

// withdrawRetiredPresentations drops the verdicts that were made under an authority that their type is no longer bound
// to: a connection can be found to reach another backing with no change of its catalog's revision.
func (c *controller) withdrawRetiredPresentations(pluginID, connection string) {
	route := schemaRoute{pluginID: pluginID, connection: connection}
	var retired []string
	c.presentationMu.Lock()
	for typ, verdict := range c.verdicts[route] {
		authority, bound := c.boundAuthority(pluginID, connection, verdict.facts.provider, typ)
		if !bound || authority != verdict.facts.authority {
			delete(c.verdicts[route], typ)
			retired = append(retired, typ)
		}
	}
	c.presentationMu.Unlock()
	for _, typ := range retired {
		c.emitPresentation(CatalogPresentationChange{PluginID: pluginID, ConnectionID: connection, Type: typ, Withdrawn: true})
	}
}

// withdrawPresentations drops every verdict of a connection: its catalog moved on.
func (c *controller) withdrawPresentations(pluginID, connection string) {
	route := schemaRoute{pluginID: pluginID, connection: connection}
	c.presentationMu.Lock()
	served := len(c.verdicts[route]) > 0
	delete(c.verdicts, route)
	c.presentationMu.Unlock()
	if served {
		c.emitPresentation(CatalogPresentationChange{PluginID: pluginID, ConnectionID: connection, Type: "", Withdrawn: true})
	}
}

// forgetPresentations withdraws and forgets the verdicts of a connection, or of every connection of the plugin. The
// windows that held its catalog are told first, and then forgotten with it.
func (c *controller) forgetPresentations(pluginID, connection string) {
	var routes []schemaRoute
	c.presentationMu.Lock()
	for route := range c.holders {
		if route.pluginID == pluginID && (connection == "" || route.connection == connection) {
			routes = append(routes, route)
		}
	}
	for route := range c.verdicts {
		if _, held := c.holders[route]; !held && route.pluginID == pluginID && (connection == "" || route.connection == connection) {
			routes = append(routes, route)
		}
	}
	c.presentationMu.Unlock()
	for _, route := range routes {
		c.withdrawPresentations(route.pluginID, route.connection)
		c.presentationMu.Lock()
		delete(c.holders, route)
		delete(c.hinted, route)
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
	schema    *resourcecatalog.Schema // nil: there is none to judge by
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
	// The words are read from the conditions, so they never travel without them.
	if out.ConditionsField == nil {
		out.StatusConditions = nil
	}
	if len(out.Columns) == len(declared.Columns) && len(out.CreatedField) == len(declared.CreatedField) &&
		len(out.StatusField) == len(declared.StatusField) && sameConditions(out.ConditionsField, declared.ConditionsField) &&
		len(out.StatusConditions) == len(declared.StatusConditions) {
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
