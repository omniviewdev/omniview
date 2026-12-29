package resource

import (
	"context"
	"maps"
	"reflect"
	"slices"
	"weak"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The host keeps one record of each route's hints, and it follows the route's current catalog: the catalog last
// admitted, what a schema reading decided of each of its types (never the schema), the windows that were served it and
// the schema reads under way beside list opens. Every admitted catalog replaces it under one lock, in the order the
// reads were started; a verdict that was made of something else goes then, and the windows are told once. A window
// whose read began before the record's is given the record's catalog. While catalog reads are under way the record of
// a retired route keeps when it retired, so that a read from before cannot bring it back; then it is dropped.

// routeHints is the record of one route. presentationMu guards it.
type routeHints struct {
	// order is that of the catalog read that catalog is, or of the retirement.
	order      uint64
	retired    bool
	connection resourcecatalog.ConnectionKey // the connection that catalog was read from
	catalog    resourcev2.Catalog            // zero before the first read and once the route retires
	verdicts   map[string]hintVerdict
	holders    map[string]application.Window // the windows served, by their owner
	served     string                        // the revision of the catalog they were first served, or last told of
	awaited    bool                          // a lent read did not find the catalog held, and is told once it is
	vetting    map[string]*hintFlight        // the schema reads under way beside list opens, by type
	ctx        context.Context               //nolint:containedctx // It ends the reads made for this catalog.
	end        context.CancelFunc
}

// hintFlight is one schema read beside a list open.
type hintFlight struct {
	descriptor resourcev2.ResourceType // the type as it was read for
	stop       context.CancelFunc
}

// hintVerdict is what one reading of a type's schema decided, and what it was decided of. It holds none of the schema.
type hintVerdict struct {
	connection         resourcecatalog.ConnectionKey
	revision, provider string
	authority          string
	descriptor         resourcev2.ResourceType // the type as the catalog described it
	sequence           uint64                  // orders the readings: an older one that is published late replaces nothing
	failed             bool                    // the last reading found no answer: nothing is judged until one does
	admitted           *resourcev2.TypePresentation
	dropped            bool
	writeOnly          resourcecatalog.WriteOnly
	sensitive          resourcecatalog.WriteOnly // every place the schema marks secret, which a page covers
	marked             bool                      // writeOnly and sensitive are what a reading that answered said
	// The schema the reading answered with, which says what names are the type's own. Its document is the catalog's, held
	// weakly: a verdict keeps nothing that the catalog's budget does not count, and names are drawn as written once the
	// document is gone.
	document   weak.Pointer[resourcecatalog.Document]
	schemaRoot resourcecatalog.NodeID
}

// decidedOf says that the verdict was made of the type as this catalog of this connection describes it.
func (v *hintVerdict) decidedOf(connection resourcecatalog.ConnectionKey, catalog *resourcev2.Catalog, descriptor *resourcev2.ResourceType) bool {
	if v.connection != connection || v.revision != catalog.Revision || v.provider != catalog.Provider {
		return false
	}
	read, ok := defaultRepresentation(&v.descriptor)
	now, still := defaultRepresentation(descriptor)
	return ok && still && read == now && SensitiveType(&v.descriptor) == SensitiveType(descriptor) &&
		reflect.DeepEqual(v.descriptor.Presentation, descriptor.Presentation) && resourcecatalog.SameTargetContract(v.descriptor, *descriptor)
}

// hintRouteLocked is the record of the route, made if there is none. presentationMu is held.
func (c *controller) hintRouteLocked(at schemaRoute) *routeHints {
	record := c.hintRoutes[at]
	if record == nil {
		record = &routeHints{} //nolint:exhaustruct // Everything of it is made as it is first needed.
		record.ctx, record.end = context.WithCancel(context.Background())
		if c.hintRoutes == nil {
			c.hintRoutes = map[schemaRoute]*routeHints{}
		}
		c.hintRoutes[at] = record
	}
	return record
}

func typeIndex(catalog *resourcev2.Catalog, typ string) int {
	return slices.IndexFunc(catalog.Types, func(descriptor resourcev2.ResourceType) bool { return descriptor.Type == typ })
}

// observeHintCatalog makes an admitted catalog the route's, unless a later read or a retirement is already. The
// verdicts that were made of something else go.
func (c *controller) observeHintCatalog(ctx context.Context, pluginID string, route resourcev2.AccessRoute, admission catalogAdmission, catalog resourcev2.Catalog, order uint64) {
	if order == 0 || admission.generation == nil {
		return
	}
	c.keepKnownWords(ctx, pluginID, catalog)
	connection := resourcecatalog.ConnectionKey{PluginID: pluginID, Generation: admission.generation.generationID, Connection: route.Connection, Epoch: admission.epoch.Epoch}
	at := schemaRoute{pluginID: pluginID, connection: route.Connection}
	// A later step of this read may replace a type of its own slice.
	catalog.Types = slices.Clone(catalog.Types)
	c.presentationMu.Lock()
	record := c.hintRouteLocked(at)
	if order < record.order {
		c.presentationMu.Unlock()
		return
	}
	gone := record.dropUnmatched(connection, &catalog)
	revised := record.catalog.Revision != catalog.Revision
	if revised || record.catalog.Provider != catalog.Provider {
		record.end()
		record.ctx, record.end = context.WithCancel(context.Background())
		record.vetting = nil
	}
	record.dropChangedFlights(&catalog)
	moved := record.connection != connection || record.catalog.Revision != catalog.Revision || record.catalog.Provider != catalog.Provider
	record.order, record.catalog, record.connection, record.retired = order, catalog, connection, false
	windows := record.windows()
	c.presentationMu.Unlock()
	emitWithdrawn(windows, at, gone)
	c.tellSystemSeen(ctx, pluginID, route.Connection, admission, &catalog, order)
	if moved {
		c.heldChanged()
		c.tellAwaited(pluginID, route.Connection)
		// A type of the catalog that is now held may be one that is never lent.
		c.recheckLent(pluginID, route.Connection)
	}
	// The ingest plans again from a catalog of another revision, also where no session reads it. Its own read is what it
	// plans from: it would otherwise wake itself without end where a plugin answers another revision each time.
	if revised && ctx.Value(planningReadKey{}) == nil {
		c.graphIngest.Load().catalogKept(pluginID, route.Connection)
	}
}

// observeReadCatalog makes a valid catalog that an operation asked the plugin for the route's, as routeCatalog does, also
// when the operation is then refused: what the host says it holds of a type (HeldType) is then not of a catalog that the
// plugin no longer answers. A catalog whose added kinds do not stand under the plugin's name is not held, as routeCatalog
// holds none, and neither is one of a connection that has stopped or changed since it was asked for: no retirement would
// drop it.
func (c *controller) observeReadCatalog(ctx context.Context, pluginID string, route resourcev2.AccessRoute, admission catalogAdmission, catalog resourcev2.Catalog, read uint64) {
	c.pluginsMu.RLock()
	_, err := c.catalogStateLocked(ctx, pluginID, admission, nil)
	c.pluginsMu.RUnlock()
	if err == nil && graphextract.AdmitKeys(pluginID, catalog) == nil {
		c.observeHintCatalog(ctx, pluginID, route, admission, catalog, read)
	}
}

// dropUnmatched drops the verdicts that were made of something else than the catalog says, and names the types that
// had one to lose.
func (r *routeHints) dropUnmatched(connection resourcecatalog.ConnectionKey, catalog *resourcev2.Catalog) []string {
	if len(r.verdicts) == 0 {
		return nil
	}
	index := make(map[string]int, len(catalog.Types))
	for i := range catalog.Types {
		index[catalog.Types[i].Type] = i
	}
	var gone []string
	for typ, verdict := range r.verdicts {
		i, listed := index[typ]
		if listed && verdict.decidedOf(connection, catalog, &catalog.Types[i]) {
			continue
		}
		delete(r.verdicts, typ)
		if !verdict.failed {
			gone = append(gone, typ)
		}
	}
	return gone
}

// dropChangedFlights ends the reads that are under way for a type the catalog describes otherwise: what they find is
// not the type's, and the next list open reads it as it is.
func (r *routeHints) dropChangedFlights(catalog *resourcev2.Catalog) {
	for typ, flight := range r.vetting {
		if i := typeIndex(catalog, typ); i < 0 || !reflect.DeepEqual(flight.descriptor, catalog.Types[i]) {
			flight.stop()
			delete(r.vetting, typ)
		}
	}
}

// askCatalog asks the plugin for a route's catalog, and numbers the read as it begins.
func (c *controller) askCatalog(ctx context.Context, provider ResourceProvider, request resourcev2.CatalogRequest) (resourcev2.Catalog, uint64, error) {
	read := c.hintOrder.Add(1)
	catalog, err := provider.Catalog(ctx, request)
	return catalog, read, err
}

// beginCatalogRead notes a catalog read under way, until done is called.
func (c *controller) beginCatalogRead() func() {
	c.presentationMu.Lock()
	defer c.presentationMu.Unlock()
	c.catalogReads++
	return func() {
		c.presentationMu.Lock()
		defer c.presentationMu.Unlock()
		if c.catalogReads--; c.catalogReads > 0 {
			return
		}
		maps.DeleteFunc(c.hintRoutes, func(_ schemaRoute, record *routeHints) bool { return record.retired })
	}
}

// windows are those the record's signals go to. presentationMu is held.
func (r *routeHints) windows() []application.Window {
	windows := make([]application.Window, 0, len(r.holders))
	for _, window := range r.holders {
		windows = append(windows, window)
	}
	return windows
}

// emitWithdrawn tells the windows once that hints of the route no longer hold, naming the type when it is one.
func emitWithdrawn(windows []application.Window, at schemaRoute, types []string) {
	if len(types) == 0 {
		return
	}
	change := CatalogPresentationChange{PluginID: at.pluginID, ConnectionID: at.connection, Type: "", Withdrawn: true}
	if len(types) == 1 {
		change.Type = types[0]
	}
	emitPresentation(windows, change)
}

// emitPresentation tells the windows of a change. Delivery to a window can wait for the window's thread, and a change
// is found under the controller's locks, so it is made on its own goroutine. The order of two changes does not matter:
// each one only makes a window read again, or drop what it may no longer hold.
func emitPresentation(windows []application.Window, change CatalogPresentationChange) {
	if len(windows) == 0 {
		return
	}
	go func() {
		var page application.Window
		for _, window := range windows {
			if invocation.IsBrowserPage(window) {
				page = window
			} else {
				emitTo(window, EventCatalogPresentation, change)
			}
		}
		// One page stands for all: what a page emits reaches every one of them.
		if page != nil {
			emitTo(page, EventCatalogPresentation, CatalogPresentationChange{PluginID: "", ConnectionID: "", Type: "", Withdrawn: change.Withdrawn})
		}
	}()
}

// holdCatalogLocked notes the window that is about to be answered with a catalog of the route, which the changes of the
// catalog's verdicts are then told to. presentationMu is held. A window that is gone is not noted: RetireSourceOwner
// fences its owner before it releases what it held.
func (c *controller) holdCatalogLocked(ctx context.Context, record *routeHints, window application.Window) {
	request, ok := invocation.FromContext(ctx)
	if window == nil || !ok || request.Principal().Kind() != invocation.KindWindow || c.sources.delivery.Retired(request.Principal().Owner()) {
		return
	}
	if record.holders == nil {
		record.holders = map[string]application.Window{}
	}
	record.holders[request.Principal().Owner()] = window
}

// releaseCatalogs forgets a window that is gone.
func (c *controller) releaseCatalogs(owner string) {
	c.presentationMu.Lock()
	defer c.presentationMu.Unlock()
	for _, record := range c.hintRoutes {
		delete(record.holders, owner)
	}
}

// hasHints says that the route's catalog has a type whose hints a schema has to judge.
func (c *controller) hasHints(pluginID, connection, typ string) bool {
	c.presentationMu.Lock()
	defer c.presentationMu.Unlock()
	record := c.hintRoutes[schemaRoute{pluginID: pluginID, connection: connection}]
	if record == nil {
		return false
	}
	i := typeIndex(&record.catalog, typ)
	return i >= 0 && namesValues(record.catalog.Types[i].Presentation) && !SensitiveType(&record.catalog.Types[i])
}

// readHintSchema reads, beside the open of a list, the schema that the hints of its type are judged by: nothing waits
// for it, and its verdict is told to the windows as any other is. It reads for one open of a type at a time, under the
// catalog the route holds, which it does not ask the plugin for again, and it ends when that catalog is replaced. A
// schema that is still fresh is not read again.
func (c *controller) readHintSchema(caller context.Context, pluginID string, route resourcev2.AccessRoute, typ string) {
	if !c.hasHints(pluginID, route.Connection, typ) {
		return
	}
	at := schemaRoute{pluginID: pluginID, connection: route.Connection}
	c.presentationMu.Lock()
	record := c.hintRoutes[at]
	if record == nil || record.vetting[typ] != nil {
		c.presentationMu.Unlock()
		return
	}
	i := typeIndex(&record.catalog, typ)
	if i < 0 {
		c.presentationMu.Unlock()
		return
	}
	if record.vetting == nil {
		record.vetting = map[string]*hintFlight{}
	}
	vetting, catalog, read := record.vetting, record.catalog, record.order
	ctx, stop := context.WithCancel(context.WithoutCancel(caller))
	flight := &hintFlight{descriptor: catalog.Types[i], stop: stop}
	vetting[typ] = flight
	unhook := context.AfterFunc(record.ctx, stop)
	c.presentationMu.Unlock()
	go func() {
		defer func() {
			unhook()
			stop()
			c.presentationMu.Lock()
			if vetting[typ] == flight {
				delete(vetting, typ)
			}
			c.presentationMu.Unlock()
		}()
		c.vetHints(ctx, pluginID, route, catalog, read, typ)
	}()
}

// vetHints is the read itself. A refusal or a failure is the verdict's to hear: it is published, or nothing is.
func (c *controller) vetHints(ctx context.Context, pluginID string, route resourcev2.AccessRoute, catalog resourcev2.Catalog, read uint64, typ string) {
	i := typeIndex(&catalog, typ)
	if i < 0 {
		return
	}
	representation, ok := defaultRepresentation(&catalog.Types[i])
	if !ok {
		return
	}
	request := resourcev2.SchemaRequest{Route: route, Type: typ, Target: resourcev2.SchemaTarget{Representation: &representation, Auxiliary: nil}}
	ctx, err := c.admit(ctx, "resource.ResolveEditorSchema", schemaInvocationTarget(pluginID, request))
	if err != nil {
		return
	}
	defer finishResource(ctx, &err)
	provider, generation, sessionCtx, cleanup, err := c.operationGeneration(ctx, pluginID, route)
	if err != nil {
		return
	}
	defer cleanup()
	admission := catalogAcquisition{catalogAdmission: captureCatalogAdmission(sessionCtx, generation), read: read}
	authority, err := c.resolveAuthority(sessionCtx, pluginID, route, catalog, admission, typ)
	if err != nil {
		return
	}
	sessionCtx = resourcev2.WithCatalogRevision(sessionCtx, catalog.Revision)
	entry, err := c.bindSchemaTarget(sessionCtx, pluginID, generation, request, ancillaryCatalogAdmission{catalog: catalog, authority: authority.Authority, read: read})
	if err != nil {
		return
	}
	_, err = entry.ResolveForView(sessionCtx, schemaBindingSource(provider), schemaDocumentSource(provider, route))
}

// judgeSchema is the verdict of a published schema reading. A type that has no schema has no hint that names a value
// and no write-only mark.
func judgeSchema(published *resourcecatalog.Publication) hintVerdict {
	descriptor := &published.Descriptor
	verdict := hintVerdict{
		connection: published.Key, revision: published.Revision, provider: published.Provider, authority: published.Authority,
		descriptor: published.Descriptor, sequence: published.Sequence, failed: published.Err != nil,
		admitted: nil, dropped: false, writeOnly: resourcecatalog.WriteOnly{Everything: false, Paths: nil}, sensitive: resourcecatalog.WriteOnly{Everything: false, Paths: nil}, document: weak.Pointer[resourcecatalog.Document]{}, schemaRoot: 0,
		marked: published.Err == nil,
	}
	if verdict.failed {
		return verdict
	}
	ctx := context.Background()
	schema := published.Result.Schema
	if descriptor.Presentation != nil {
		verdict.admitted, verdict.dropped = admitPresentation(ctx, descriptor.Presentation, schema, SensitiveType(descriptor))
	}
	if schema != nil {
		verdict.writeOnly, verdict.sensitive = schema.WriteOnly(ctx), schema.Covered(ctx)
		verdict.sensitive.Closed = schema.ClosedPlaces(ctx, secretTextName)
		verdict.document, verdict.schemaRoot = weak.Make(schema.Document), schema.Root
	}
	return verdict
}

// replacesLocked says that a published reading of a type's schema is one to judge: it is newer than the verdict of the
// type, and was made of the type as the route has it now. presentationMu is held.
func (c *controller) replacesLocked(record *routeHints, published *resourcecatalog.Publication) bool {
	typ := published.Descriptor.Type
	if old, known := record.verdicts[typ]; known && old.sequence >= published.Sequence {
		return false
	}
	i := typeIndex(&record.catalog, typ)
	if i < 0 {
		return false
	}
	read := hintVerdict{connection: published.Key, revision: published.Revision, provider: published.Provider, descriptor: published.Descriptor} //nolint:exhaustruct // Only what it was made of.
	if !read.decidedOf(record.connection, &record.catalog, &record.catalog.Types[i]) {
		return false
	}
	authority, bound := c.boundAuthority(published.Key.PluginID, published.Key.Connection, published.Provider, typ)
	return bound && authority == published.Authority
}

// schemaResolved hears every schema that the host reads or answers again, and replaces the verdict of its type. A
// verdict that differs from the one the windows may hold withdraws it; a first one tells them that there is more to
// read.
func (c *controller) schemaResolved(published resourcecatalog.Publication) {
	representation, ok := defaultRepresentation(&published.Descriptor)
	if !ok || published.Representation != representation {
		return
	}
	at := schemaRoute{pluginID: published.Key.PluginID, connection: published.Key.Connection}
	typ := published.Descriptor.Type
	// An answer that is given again is judged once.
	c.presentationMu.Lock()
	record := c.hintRoutes[at]
	wanted := record != nil && c.replacesLocked(record, &published)
	c.presentationMu.Unlock()
	if !wanted {
		return
	}
	next := judgeSchema(&published)

	c.presentationMu.Lock()
	record = c.hintRoutes[at]
	if record == nil || !c.replacesLocked(record, &published) {
		c.presentationMu.Unlock()
		return
	}
	old, known := record.verdicts[typ]
	if next.failed {
		next.writeOnly, next.sensitive, next.marked = old.writeOnly, old.sensitive, old.marked
		next.document, next.schemaRoot = old.document, old.schemaRoot
	}
	if record.verdicts == nil {
		record.verdicts = map[string]hintVerdict{}
	}
	record.verdicts[typ] = next
	windows := record.windows()
	c.presentationMu.Unlock()

	change := CatalogPresentationChange{PluginID: at.pluginID, ConnectionID: at.connection, Type: typ, Withdrawn: false}
	served := known && !old.failed
	switch {
	case next.failed:
		if !served {
			return
		}
		change.Withdrawn = true
	case served:
		// What a window was served no longer holds if a value it was told it may draw is told otherwise.
		change.Withdrawn = !reflect.DeepEqual(old.writeOnly, next.writeOnly) || !reflect.DeepEqual(old.sensitive, next.sensitive) ||
			(namesValues(old.admitted) && !reflect.DeepEqual(old.admitted, next.admitted))
		same := old.connection == next.connection && old.revision == next.revision && old.authority == next.authority &&
			reflect.DeepEqual(old.admitted, next.admitted)
		if !change.Withdrawn && same {
			return
		}
	}
	emitPresentation(windows, change)
}

// lastWriteOnly is what the last reading of the type's schema that answered marked write-only, and whether there was
// such a reading of the type as the route has it now.
func (c *controller) lastWriteOnly(pluginID, connection, typ string, representation resourcev2.Representation) (resourcecatalog.WriteOnly, bool) {
	writeOnly, read, known := c.readMarks(pluginID, connection, typ)
	return writeOnly, known && read == representation
}

// readMarks is the marks of that reading and the representation whose schema was read.
func (c *controller) readMarks(pluginID, connection, typ string) (resourcecatalog.WriteOnly, resourcev2.Representation, bool) {
	c.presentationMu.Lock()
	defer c.presentationMu.Unlock()
	var none resourcecatalog.WriteOnly
	var unread resourcev2.Representation
	verdict, known := c.markedLocked(pluginID, connection, typ)
	if !known {
		return none, unread, false
	}
	read, ok := defaultRepresentation(&verdict.descriptor)
	return verdict.writeOnly, read, ok
}

// sensitivePlaces is the places that the same reading marks secret.
func (c *controller) sensitivePlaces(pluginID, connection, typ string) (resourcecatalog.WriteOnly, *resourcecatalog.Schema, bool) {
	c.presentationMu.Lock()
	defer c.presentationMu.Unlock()
	verdict, known := c.markedLocked(pluginID, connection, typ)
	if document := verdict.document.Value(); document != nil {
		return verdict.sensitive, &resourcecatalog.Schema{Document: document, Root: verdict.schemaRoot}, known //nolint:exhaustruct // The names read the document alone.
	}
	return verdict.sensitive, nil, known
}

// markedLocked is the verdict of the type, where it was made of a schema that answered and of the type as the route has
// it now. presentationMu is held.
func (c *controller) markedLocked(pluginID, connection, typ string) (hintVerdict, bool) {
	var none hintVerdict
	record := c.hintRoutes[schemaRoute{pluginID: pluginID, connection: connection}]
	if record == nil {
		return none, false
	}
	verdict, known := record.verdicts[typ]
	i := typeIndex(&record.catalog, typ)
	if !known || !verdict.marked || i < 0 || !verdict.decidedOf(record.connection, &record.catalog, &record.catalog.Types[i]) {
		return none, false
	}
	return verdict, true
}

// dropVerdicts drops the route's verdicts that drop says to, and tells its windows once.
func (c *controller) dropVerdicts(at schemaRoute, drop func(typ string, verdict *hintVerdict) bool) {
	var gone []string
	var windows []application.Window
	c.presentationMu.Lock()
	if record := c.hintRoutes[at]; record != nil {
		for typ, verdict := range record.verdicts {
			if drop(typ, &verdict) {
				delete(record.verdicts, typ)
				if !verdict.failed {
					gone = append(gone, typ)
				}
			}
		}
		windows = record.windows()
	}
	c.presentationMu.Unlock()
	emitWithdrawn(windows, at, gone)
}

// withdrawRetiredPresentations drops the verdicts that were made under an authority that their type is no longer bound
// to: a connection can be found to reach another backing with no change of its catalog's revision.
func (c *controller) withdrawRetiredPresentations(pluginID, connection string) {
	c.dropVerdicts(schemaRoute{pluginID: pluginID, connection: connection}, func(typ string, verdict *hintVerdict) bool {
		authority, bound := c.boundAuthority(pluginID, connection, verdict.provider, typ)
		return !bound || authority != verdict.authority
	})
}

// withdrawPresentations drops every verdict of a connection: its binding moved on.
func (c *controller) withdrawPresentations(pluginID, connection string) {
	c.dropVerdicts(schemaRoute{pluginID: pluginID, connection: connection}, func(string, *hintVerdict) bool { return true })
}

// forgetPresentations retires the record of a connection, or of every connection of the plugin: the windows that held
// its catalog are told, and then forgotten with everything else of it.
func (c *controller) forgetPresentations(pluginID, connection string) {
	var routes []schemaRoute
	c.presentationMu.Lock()
	for at := range c.hintRoutes {
		if at.pluginID == pluginID && (connection == "" || at.connection == connection) {
			routes = append(routes, at)
		}
	}
	c.presentationMu.Unlock()
	for _, at := range routes {
		c.withdrawPresentations(at.pluginID, at.connection)
		c.presentationMu.Lock()
		record := c.hintRoutes[at]
		if record != nil {
			record.end()
			record.order, record.retired, record.catalog = c.hintOrder.Add(1), true, resourcev2.Catalog{} //nolint:exhaustruct // Nothing of the catalog is kept.
			record.verdicts, record.holders, record.vetting, record.served = nil, nil, nil, ""
			if c.catalogReads == 0 {
				delete(c.hintRoutes, at)
			}
		}
		c.presentationMu.Unlock()
	}
}
