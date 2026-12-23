package resource

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// schemaViewOwner is the owner of the schemas that the schema arm of the data plane (viewdata.SchemaArm) shares: the controller's resource catalog. The arm keeps the upstreams and the
// views; the owner admits a reader for the operation that has always admitted the read of a schema, resolves the schema through the same path as the editor's schema, and says
// when the plugin's catalog changed revision.
//
// A schema binding names a type and no representation: the owner reads the type's default representation, as a list does. A binding with no path asks for the document of the
// whole type (ResolveEditorSchema) and one with a path asks for the field that the path names and the fields below it (GetSchemaFields). Nothing here is read for a list: only an
// open view of a schema binding reads a schema.
type schemaViewOwner struct {
	c *controller

	mu      sync.Mutex
	follows map[schemaRoute]map[*schemaViewReader]struct{}
}

var _ viewdata.SchemaOwner = (*schemaViewOwner)(nil)

// schemaRoute is a connection of a plugin: what a catalog is of.
type schemaRoute struct{ pluginID, connection string }

// schemaAuthority pins the admitted plugin generation, connection epoch and type authority, never a later lookup of the route.
type schemaAuthority struct {
	admission           catalogAdmission
	provider, authority string
}

// SchemaArm is the arm of the data plane that reads schemas: its views tell their windows on the one delivery that the source views tell theirs on.
func (c *controller) SchemaArm() *viewdata.SchemaArm { return c.schemaArm }

func newSchemaViewOwner(c *controller) *schemaViewOwner {
	return &schemaViewOwner{c: c, mu: sync.Mutex{}, follows: make(map[schemaRoute]map[*schemaViewReader]struct{})}
}

// schemaViewOperation is the operation that a read of the binding is admitted for: the one that the editor's schema, and the fields of a schema, were admitted for before the
// binding, so that a binding reaches no more than they did.
func schemaViewOperation(b viewdata.SchemaBinding) string {
	if b.Path == "" {
		return "resource.ResolveEditorSchema"
	}
	return "resource.GetSchemaFields"
}

func schemaViewRoute(b viewdata.SchemaBinding) resourcev2.AccessRoute {
	return resourcev2.AccessRoute{Connection: b.Connection}
}

// Admit asks the host whether the caller of ctx may read the schema that the binding names.
func (o *schemaViewOwner) Admit(ctx context.Context, b viewdata.SchemaBinding) (context.Context, error) {
	var target resourcev2.SchemaRequest
	target.Route, target.Type = schemaViewRoute(b), b.Type
	return o.c.boundary.Admit(ctx, schemaViewOperation(b), schemaInvocationTarget(b.Plugin, target))
}

// Reader makes what reads the binding for an audience, under a principal of its own: the audience's class, with no window, as a source session runs. Only a person (a window of the
// host) and the UI of a plugin read schemas through a binding; an agent's calls and a grant's are not among them, whatever the host's authorizer says.
func (o *schemaViewOwner) Reader(ctx context.Context, audience access.Audience, b viewdata.SchemaBinding) (viewdata.SchemaReader, error) {
	request, ok := invocation.FromContext(ctx)
	if !ok || (audience.Class() != access.ClassPerson && audience.Class() != access.ClassPlugin) {
		return nil, resourcev2.NewError("FORBIDDEN", "Schema views are not opened for this caller.")
	}
	reader := new(schemaViewReader)
	reader.owner, reader.binding, reader.scope = o, b, sessionScope(request.Principal(), audience)
	return reader, nil
}

// schemaViewReader reads one binding for one audience.
type schemaViewReader struct {
	owner   *schemaViewOwner
	binding viewdata.SchemaBinding
	scope   *invocation.Scope
	// The owner lock protects the pin and subscriptions. The controller's pluginsMu always comes first.
	pin              schemaAuthority
	changed, retired func()
	waiting          bool // retired, awaiting confirmation of the route's authority
}

var _ viewdata.SchemaReader = (*schemaViewReader)(nil)

// Read resolves the schema now, as the reader's own principal.
func (r *schemaViewReader) Read(ctx context.Context, _ bool) (viewdata.SchemaPayload, error) {
	payload, err := r.read(r.scope.Context(ctx), r.binding)
	return payload, schemaCoded(err)
}

// resolve captures the exact admission used by either schema projection. Non-view consumers keep their ordinary demand-time cache.
func (r *schemaViewReader) resolve(ctx context.Context, generation *pluginState, admitted schemaTargetAdmission, resolve resourcecatalog.BindingSource, fetch resourcecatalog.DocumentSource) (resourcecatalog.Resolution, error) {
	if r == nil {
		return admitted.entry.Resolve(ctx, resolve, fetch)
	}
	pin := schemaAuthority{admission: captureCatalogAdmission(ctx, generation), provider: admitted.provider, authority: admitted.authority}
	if !r.bind(pin) {
		return resourcecatalog.Resolution{}, resourcev2.NewError(scopeCodeResetRequired, "Schema authority retired before resolution.")
	}
	return admitted.entry.ResolveForView(ctx, resolve, fetch)
}

func (r *schemaViewReader) bind(pin schemaAuthority) bool {
	o := r.owner
	o.c.pluginsMu.RLock()
	defer o.c.pluginsMu.RUnlock()
	o.mu.Lock()
	defer o.mu.Unlock()
	if !r.currentLocked(pin) {
		return false
	}
	if r.pin.admission.generation != nil && r.pin != pin {
		r.invalidateLocked(true)
	}
	r.pin, r.waiting = pin, false
	return true
}

func (r *schemaViewReader) currentLocked(pin schemaAuthority) bool {
	c, b := r.owner.c, r.binding
	generation := pin.admission.generation
	return generation != nil && c.plugins[b.Plugin] == generation && generation.provider != nil && generation.ctx.Err() == nil &&
		generation.sourceEpoch[b.Connection] == pin.admission.epoch.Epoch && c.authorityCurrentLocked(b.Plugin, schemaViewRoute(b), pin.provider, b.Type, pin.authority)
}

// Current is the final hand-off fence, including the interval between generation cancellation and catalog removal.
func (r *schemaViewReader) Current() bool {
	o := r.owner
	o.c.pluginsMu.RLock()
	defer o.c.pluginsMu.RUnlock()
	o.mu.Lock()
	defer o.mu.Unlock()
	if r.currentLocked(r.pin) {
		return true
	}
	if r.pin.admission.generation != nil {
		r.invalidateLocked(false)
	}
	return false
}

func (r *schemaViewReader) invalidateLocked(rebind bool) {
	var empty schemaAuthority
	r.pin, r.waiting = empty, !rebind
	if r.retired != nil {
		r.retired()
		if rebind {
			r.changed()
		}
	}
}

// Follow subscribes to revision changes and to retirement of the authority independently of revision changes.
func (r *schemaViewReader) Follow(changed, retired func()) func() {
	o := r.owner
	route := schemaRoute{pluginID: r.binding.Plugin, connection: r.binding.Connection}
	o.mu.Lock()
	if o.follows[route] == nil {
		o.follows[route] = make(map[*schemaViewReader]struct{})
	}
	r.changed, r.retired = changed, retired
	o.follows[route][r] = struct{}{}
	o.mu.Unlock()
	return func() {
		o.mu.Lock()
		defer o.mu.Unlock()
		r.changed, r.retired = nil, nil
		delete(o.follows[route], r)
		if len(o.follows[route]) == 0 {
			delete(o.follows, route)
		}
	}
}

// Close lets go of what the reader holds: nothing, once its Follow is stopped.
func (*schemaViewReader) Close() {}

// schemaCoded gives an error that the host's boundary made, which is not one of the resource errors that the states are told by, the code of its class: a refusal is FORBIDDEN.
func schemaCoded(err error) error {
	var app *apperror.AppError
	if errors.As(err, &app) && app.Status == http.StatusForbidden {
		return resourcev2.NewError("FORBIDDEN", "Access to this data was refused.")
	}
	return err
}

// The controller calls these under pluginsMu. Notifications fence a delivery or owe a read; they never call back into the controller.
func (o *schemaViewOwner) catalogObserved(pluginID, connection string, revisionChanged bool) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	for r := range o.follows[schemaRoute{pluginID: pluginID, connection: connection}] {
		if revisionChanged || r.waiting {
			r.rereadLocked()
		}
	}
}

// Consume the wakeup before scheduling the read: the read itself observes the catalog again.
func (r *schemaViewReader) rereadLocked() {
	r.waiting = false
	r.changed()
}

// A durable authority write can recover a route without a revision change or replace one type without advancing the connection epoch.
func (o *schemaViewOwner) authoritiesChanged(pluginID, connection string, current bool) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	for r := range o.follows[schemaRoute{pluginID: pluginID, connection: connection}] {
		switch {
		case r.waiting && current:
			r.rereadLocked()
		case r.pin.admission.generation != nil && !r.currentLocked(r.pin):
			r.invalidateLocked(true)
		}
	}
}

func (c *controller) dropSchemasLocked(pluginID, connection string) {
	c.countViews.retire(pluginID, connection)
	c.forgetPresentations(pluginID, connection)
	if o := c.schemaViews; o != nil {
		o.mu.Lock()
		for route, readers := range o.follows {
			if route.pluginID == pluginID && (connection == "" || route.connection == connection) {
				for reader := range readers {
					reader.invalidateLocked(false)
				}
			}
		}
		o.mu.Unlock()
	}
	if connection == "" {
		c.schemas.DropPlugin(pluginID)
	} else {
		c.schemas.DropConnection(pluginID, connection)
	}
}

// request is the read of the binding's type: its default representation, as the catalog of the route declares it.
func (o *schemaViewOwner) request(ctx context.Context, b viewdata.SchemaBinding) (resourcev2.SchemaRequest, error) {
	var none resourcev2.SchemaRequest
	route := schemaViewRoute(b)
	catalog, err := o.c.Catalog(ctx, b.Plugin, resourcev2.CatalogRequest{Route: route, Refresh: false})
	if err != nil {
		return none, err
	}
	for i := range catalog.Types {
		descriptor := &catalog.Types[i]
		if descriptor.Type != b.Type {
			continue
		}
		for j := range descriptor.Representations {
			if descriptor.Representations[j].ID == descriptor.DefaultRepresentation {
				representation := descriptor.Representations[j]
				return resourcev2.SchemaRequest{Route: route, Type: b.Type, Target: resourcev2.SchemaTarget{Representation: &representation, Auxiliary: nil}}, nil
			}
		}
		return none, resourcev2.NewError("UNSUPPORTED", "The resource type declares no default representation.")
	}
	return none, resourcev2.NewError("NOT_FOUND", "Resource type is not in the route catalog.")
}

// read resolves the schema that the binding names.
func (r *schemaViewReader) read(ctx context.Context, b viewdata.SchemaBinding) (viewdata.SchemaPayload, error) {
	var none viewdata.SchemaPayload
	o := r.owner
	request, err := o.request(ctx, b)
	if err != nil {
		return none, err
	}
	if b.Path == "" {
		result, resolveErr := o.c.readEditorSchema(ctx, b.Plugin, request, r)
		if resolveErr != nil {
			return none, resolveErr
		}
		return schemaDocumentPayload(result), nil
	}
	read, err := r.schemaFieldsAt(ctx, b.Plugin, request, b.Path)
	switch {
	case err == nil:
		return schemaFieldsPayload(read), nil
	case schemaFound(err) && r.Current():
		return schemaFailurePayload(request, err), nil
	default:
		return none, err
	}
}

// schemaFound says that the failure of a read is what the catalog found of the schema, and so an answer: a path that the schema does not have, a walk that is over a limit, a
// schema that the host does not read, or the plugin's own word that the schema is not for the caller. A refusal of the host's boundary is the caller's, and no answer of the schema's.
func schemaFound(err error) bool {
	code := resourcev2.ErrorCode(err)
	var boundary *apperror.AppError
	return isDeterministicSchemaCode(code) || (isDenialCode(code) && !errors.As(err, &boundary))
}

// schemaFieldsAt reads the field that a pointer into a record's body names, and the fields below it, for a call that is not yet admitted.
func (r *schemaViewReader) schemaFieldsAt(ctx context.Context, pluginID string, request resourcev2.SchemaRequest, pointer string) (schemaFieldsRead, error) {
	c := r.owner.c
	ctx, err := c.admit(ctx, "resource.GetSchemaFields", schemaInvocationTarget(pluginID, request))
	if err != nil {
		return schemaFieldsRead{}, err
	}
	return c.readSchemaFields(ctx, pluginID, request, r, pointerNames(pointer), func(schema *resourcecatalog.Schema) ([]resourcecatalog.PathSegment, *resourcecatalog.FieldInfo, error) {
		return resourcecatalog.PathOfPointer(ctx, schema, pointer, resourcecatalog.DefaultPolicy())
	})
}

// pointerNames are the member names that an RFC 6901 pointer passes through, unescaped: one per step, as PathOfPointer makes one segment per step.
// A map value has no name in its segment, so the privacy of the key that selects it is read here. Text that is not a pointer has none; PathOfPointer refuses it.
func pointerNames(pointer string) []string {
	if pointer == "" || pointer[0] != '/' {
		return nil
	}
	names := strings.Split(pointer[1:], "/")
	for i, name := range names {
		names[i] = strings.NewReplacer("~1", "/", "~0", "~").Replace(name)
	}
	return names
}

// schemaDocumentPayload is the answer for a binding with no path: the editor's document of the whole type, as ResolveEditorSchema tells it.
func schemaDocumentPayload(result EditorSchemaResult) viewdata.SchemaPayload {
	var payload viewdata.SchemaPayload
	payload.Type, payload.Target, payload.Observation = result.Type, result.Target, result.Observation
	payload.Status, payload.Code = viewdata.SchemaStatus(result.Status), result.Code
	payload.SchemaRevision, payload.Dialect, payload.Root = result.SchemaRevision, result.Dialect, result.Root
	if result.Document != nil {
		payload.Document = &viewdata.SchemaDocument{DocumentID: result.Document.DocumentID, Schema: result.Document.Schema}
	}
	return payload
}

// schemaFieldsPayload is the answer for a binding with a path: the field that the path names, and the fields below it, as GetSchemaFields tells them. Its status is the one the
// editor's schema has for the same resolution: the overlay says whether a schema was checked, is absent, or could not be had.
func schemaFieldsPayload(read schemaFieldsRead) viewdata.SchemaPayload {
	result := read.result
	var payload viewdata.SchemaPayload
	payload.Type, payload.Target, payload.Observation = result.Type, result.Target, result.Observation
	payload.SchemaRevision, payload.Dialect = result.SchemaRevision, result.Dialect
	payload.Field, payload.Fields, payload.Overlay = read.field, result.Fields, &result.Overlay
	payload.Truncated, payload.TruncationReason = result.Truncated, result.TruncationReason
	switch result.Overlay.HostEvaluation {
	case resourcecatalog.HostEvaluationSchemaChecked:
		payload.Status = viewdata.SchemaAvailable
	case resourcecatalog.HostEvaluationDynamic:
		payload.Status = viewdata.SchemaAbsent
	default:
		status, code, lifecycleErr := schemaFailure(read.resolveErr)
		if lifecycleErr != nil {
			status, code = editorStatusUnavailable, sourceReadUnavailableCode
		}
		payload.Status, payload.Code = viewdata.SchemaStatus(status), code
	}
	return payload
}

// schemaFailurePayload is the answer for a read that the catalog refused for what it is: its status and its code, and what it is of.
func schemaFailurePayload(request resourcev2.SchemaRequest, err error) viewdata.SchemaPayload {
	var payload viewdata.SchemaPayload
	payload.Type, payload.Target = request.Type, request.Target
	status, code, _ := schemaFailure(err)
	payload.Status, payload.Code = viewdata.SchemaStatus(status), code
	return payload
}
