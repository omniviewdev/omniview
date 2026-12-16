package resource

import (
	"context"
	"errors"
	"net/http"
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
	follows map[schemaRoute]map[*schemaFollow]struct{}
}

var _ viewdata.SchemaOwner = (*schemaViewOwner)(nil)

// schemaRoute is a connection of a plugin: what a catalog is of.
type schemaRoute struct{ pluginID, connection string }

// schemaFollow is one upstream that waits for the catalog of a route to change revision.
type schemaFollow struct{ changed func() }

// SchemaArm is the arm of the data plane that reads schemas: its views tell their windows on the one delivery that the source views tell theirs on.
func (c *controller) SchemaArm() *viewdata.SchemaArm { return c.schemaArm }

func newSchemaViewOwner(c *controller) *schemaViewOwner {
	return &schemaViewOwner{c: c, mu: sync.Mutex{}, follows: make(map[schemaRoute]map[*schemaFollow]struct{})}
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
	return &schemaViewReader{owner: o, binding: b, scope: sessionScope(request.Principal(), audience)}, nil
}

// schemaViewReader reads one binding for one audience.
type schemaViewReader struct {
	owner   *schemaViewOwner
	binding viewdata.SchemaBinding
	scope   *invocation.Scope
}

var _ viewdata.SchemaReader = (*schemaViewReader)(nil)

// Read resolves the schema now, as the reader's own principal.
func (r *schemaViewReader) Read(ctx context.Context) (viewdata.SchemaPayload, error) {
	payload, err := r.owner.read(r.scope.Context(ctx), r.binding)
	return payload, schemaCoded(err)
}

// Follow calls changed when the catalog of the binding's connection changes revision.
func (r *schemaViewReader) Follow(changed func()) func() {
	return r.owner.follow(schemaRoute{pluginID: r.binding.Plugin, connection: r.binding.Connection}, changed)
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

func (o *schemaViewOwner) follow(route schemaRoute, changed func()) func() {
	held := &schemaFollow{changed: changed}
	o.mu.Lock()
	if o.follows[route] == nil {
		o.follows[route] = make(map[*schemaFollow]struct{})
	}
	o.follows[route][held] = struct{}{}
	o.mu.Unlock()
	return func() {
		o.mu.Lock()
		defer o.mu.Unlock()
		delete(o.follows[route], held)
		if len(o.follows[route]) == 0 {
			delete(o.follows, route)
		}
	}
}

// catalogChanged says that the catalog of a connection changed revision: every upstream that reads from it reads again. It is called under the controller's locks, so it takes no
// other and waits for nothing: what it calls only owes a read.
func (o *schemaViewOwner) catalogChanged(pluginID, connection string) {
	if o == nil {
		return
	}
	o.mu.Lock()
	held := make([]*schemaFollow, 0, len(o.follows[schemaRoute{pluginID: pluginID, connection: connection}]))
	for follow := range o.follows[schemaRoute{pluginID: pluginID, connection: connection}] {
		held = append(held, follow)
	}
	o.mu.Unlock()
	for _, follow := range held {
		follow.changed()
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
func (o *schemaViewOwner) read(ctx context.Context, b viewdata.SchemaBinding) (viewdata.SchemaPayload, error) {
	var none viewdata.SchemaPayload
	request, err := o.request(ctx, b)
	if err != nil {
		return none, err
	}
	if b.Path == "" {
		result, resolveErr := o.c.ResolveEditorSchema(ctx, b.Plugin, request)
		if resolveErr != nil {
			return none, resolveErr
		}
		return schemaDocumentPayload(result), nil
	}
	read, err := o.c.schemaFieldsAt(ctx, b.Plugin, request, b.Path)
	switch {
	case err == nil:
		return schemaFieldsPayload(read), nil
	case schemaFound(err):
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
func (c *controller) schemaFieldsAt(ctx context.Context, pluginID string, request resourcev2.SchemaRequest, pointer string) (schemaFieldsRead, error) {
	ctx, err := c.admit(ctx, "resource.GetSchemaFields", schemaInvocationTarget(pluginID, request))
	if err != nil {
		return schemaFieldsRead{}, err
	}
	return c.readSchemaFields(ctx, pluginID, request, func(schema *resourcecatalog.Schema) ([]resourcecatalog.PathSegment, *resourcecatalog.FieldInfo, error) {
		return resourcecatalog.PathOfPointer(ctx, schema, pointer, resourcecatalog.DefaultPolicy())
	})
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
