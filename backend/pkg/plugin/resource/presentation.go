package resource

import (
	"context"
	"slices"

	"github.com/wailsapp/wails/v3/pkg/application"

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
//   - A value that a byte or binary format reaches, by any rule, is not named (Schema.Marked); the rest of the type is.
//   - The type's own schema must hold nothing the host does not see (Schema.WithholdsNames: a part that is only free, and what another type of the same document marks, count for nothing), must not mark the value at the path secret (Schema.Marked), and must declare the path to a scalar; the conditions' path must be
//     a list whose items are all described alike. Without the conditions there are no words read from them.
//
// The judgement is kept (hintVerdict), never the schema: it is made where a schema read is published, and holds while
// the catalog describes the type as it did and the authority is the same, however old the schema grows (hint_store.go).
// Reading a catalog makes no call for a schema. Opening a list starts one read beside itself (readHintSchema), which
// nothing waits for.
//
// The other members (the status roles, the read-only paths, the group and the list mode) show no value and pass as sent.
//
// The same judgement lists where the write-only values of the type's records are, which the host's screens withhold.
//
// A window keeps a catalog until something tells it otherwise, so the host does: EventCatalogPresentation.

// EventCatalogPresentation tells a window that the presentation hints of a connection's types changed. It carries no
// hint: a window reads the type again for them (ServiceWrapper.CatalogType), or the catalog when no type is named.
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

// presentationNotice is what the log last told of the dropped blocks of a route.
type presentationNotice struct {
	revision string
	types    int
}

// admitPresentations returns catalog with the presentation of each type cut to what the host may draw: by the type's
// verdict, or without one only the members that name no value. It counts each type that lost a part in catalog.Dropped.
// The catalog's own slices and blocks are the plugin's answer, which other readers may share: a block that changes is
// replaced in a copy.
func (c *controller) admitPresentations(ctx context.Context, pluginID string, route resourcev2.AccessRoute, admission catalogAcquisition, catalog resourcev2.Catalog) resourcev2.Catalog {
	answer, _ := ctx.Value(catalogAnswerKey{}).(*catalogAnswer)
	// A plugin that resolves no schema has no write-only mark, and no verdict is ever made of its types.
	schemaless := answer != nil && !c.resolvesSchemas(ctx, pluginID)
	at := schemaRoute{pluginID: pluginID, connection: route.Connection}
	connection := admission.connectionKey(pluginID, route.Connection)
	var types []resourcev2.ResourceType
	c.presentationMu.Lock()
	record := c.hintRouteLocked(at)
	if answer != nil {
		c.holdCatalogLocked(ctx, record, answer.window)
	}
	catalog = record.currentAnswer(connection, admission.read, catalog)
	first := answer != nil && record.served == ""
	if first {
		record.served = catalog.Revision
	}
	for i := range catalog.Types {
		descriptor := &catalog.Types[i]
		declared := descriptor.Presentation
		admitted, dropped := declared, false
		verdict, held := c.heldVerdictLocked(record, connection, &catalog, descriptor)
		switch {
		case held:
			// A block of which nothing is withheld is served as this catalog holds it.
			if verdict.admitted != verdict.descriptor.Presentation {
				admitted = verdict.admitted
			}
			dropped = verdict.dropped
			if answer != nil {
				answer.known(descriptor.Type, verdict.writeOnly)
			}
		case declared != nil:
			admitted, dropped = admitPresentation(ctx, declared, nil, SensitiveType(descriptor))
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
	c.presentationMu.Unlock()
	if first {
		c.payRecheck(at)
	}
	if types != nil {
		catalog.Types = types
	}
	c.noticeDroppedPresentations(ctx, pluginID, route.Connection, catalog)
	return catalog
}

// connectionKey names the connection as it was admitted. An admission of a test may have no generation.
func (a catalogAdmission) connectionKey(pluginID, connection string) resourcecatalog.ConnectionKey {
	key := resourcecatalog.ConnectionKey{PluginID: pluginID, Generation: "", Connection: connection, Epoch: a.epoch.Epoch}
	if a.generation != nil {
		key.Generation = a.generation.generationID
	}
	return key
}

// heldVerdictLocked is the verdict of the type, if it was made of the type as the catalog describes it and under the
// authority it is bound to now. presentationMu is held.
func (c *controller) heldVerdictLocked(record *routeHints, connection resourcecatalog.ConnectionKey, catalog *resourcev2.Catalog, descriptor *resourcev2.ResourceType) (hintVerdict, bool) {
	verdict, known := record.verdicts[descriptor.Type]
	if !known || verdict.failed || !verdict.decidedOf(connection, catalog, descriptor) {
		return verdict, false
	}
	authority, bound := c.boundAuthority(connection.PluginID, connection.Connection, catalog.Provider, descriptor.Type)
	return verdict, bound && authority == verdict.authority
}

// currentAnswer is the catalog to hand out for one that was read as numbered: an answer that a later read has replaced is
// not handed out, the route's own catalog is, with what was found of it. A retired route holds none. The revision says
// nothing here: a type may be described otherwise under it, and the window of the older answer was told of no verdict.
func (r *routeHints) currentAnswer(connection resourcecatalog.ConnectionKey, read uint64, catalog resourcev2.Catalog) resourcev2.Catalog {
	if r.connection != connection || read >= r.order || r.retired {
		return catalog
	}
	current := r.catalog
	current.Types = slices.Clone(current.Types)
	return current
}

// SensitiveType says that the plugin declared the type to hold credentials, secret material or arbitrary user configuration:
// no value of an object of it is recorded. What agents read of it is ResourceType.HiddenFromAgents, which follows this
// only where the plugin says nothing of agents.
func SensitiveType(descriptor *resourcev2.ResourceType) bool {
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
	return p != nil && (len(p.Columns) > 0 || len(p.CreatedField) > 0 || len(p.StatusField) > 0 || len(p.LeavingField) > 0 || p.ConditionsField != nil)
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
	marked    bool                    // which values the type's schema marks secret is not known (Schema.WithholdsNames)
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
	if h.sensitive || h.marked {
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
	if approveObservedSchemaPath(ctx, h.schema, path) != nil || h.schema.Marked(ctx, path) {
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

// conditions is the hint with the members that may be drawn. Without its list or its type there is none, nor without its
// status where it has one: a status that is named and withheld is not the same as conditions that have none.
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
		// The walk follows declared members; a mark can also reach a name of an item through a pattern or through another branch's additionalProperties.
		if stepErr != nil || h.schema.Marked(ctx, append(slices.Clone(hint.Path), "0", name)) {
			h.refused = true
			return ""
		}
		return name
	}
	out := *hint
	out.Type, out.Status = member(hint.Type), member(hint.Status)
	out.Reason, out.Message, out.Time = member(hint.Reason), member(hint.Message), member(hint.Time)
	if out.Type == "" || out.Status == "" && !hint.WithoutStatus {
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
	hints := presentationHints{schema: schema, marked: schema != nil && schema.WithholdsNames(), sensitive: sensitive, refused: false}
	out := *declared
	out.Columns = nil
	for i := range declared.Columns {
		if hints.scalar(ctx, declared.Columns[i].Path) {
			out.Columns = append(out.Columns, declared.Columns[i])
		}
	}
	out.CreatedField = hints.optional(ctx, declared.CreatedField)
	out.StatusField = hints.optional(ctx, declared.StatusField)
	out.LeavingField = hints.optional(ctx, declared.LeavingField)
	out.ConditionsField = hints.conditions(ctx, declared.ConditionsField)
	// The words are read from the conditions, so they never travel without them.
	if out.ConditionsField == nil || out.ConditionsField.WithoutStatus {
		out.StatusConditions = nil
	}
	if len(out.Columns) == len(declared.Columns) && len(out.CreatedField) == len(declared.CreatedField) &&
		len(out.StatusField) == len(declared.StatusField) && len(out.LeavingField) == len(declared.LeavingField) && sameConditions(out.ConditionsField, declared.ConditionsField) &&
		len(out.StatusConditions) == len(declared.StatusConditions) {
		return declared, false
	}
	return &out, hints.refused
}

func sameConditions(a, b *resourcev2.ConditionsHint) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Type == b.Type && a.Status == b.Status && a.WithoutStatus == b.WithoutStatus && a.Reason == b.Reason && a.Message == b.Message && a.Time == b.Time
}
