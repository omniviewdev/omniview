package resource

import (
	"context"
	"reflect"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog/celtypes"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// errCheckBody says a body did not pass admission. It names nothing of the body.
var errCheckBody = resourcev2.NewError("UNSUPPORTED", "The body cannot be read by checks.")

// checkSchema is what the bodies of one type are admitted and withheld by.
type checkSchema struct {
	// document is nil where no body of the type can be admitted.
	document *resourcecatalog.Schema
	places   resourcecatalog.WriteOnly
	declared *eval.Body
}

// newCheckSchema is the one rule of which schema lets a check read bodies: what admission does not enforce of it only
// narrows values (resourcecatalog.OnlyNarrows), and every sensitive place of it can be listed. A type without such a
// schema has no body to a check.
func newCheckSchema(ctx context.Context, revision string, entry *resourcecatalog.Entry, schema *resourcecatalog.Schema) (checkSchema, error) {
	var none checkSchema
	if schema == nil {
		return none, nil
	}
	places := schema.Sensitive(ctx)
	// The places are kept also where no body is admitted: a change of them withdraws what was found.
	none.places = places
	if places.Everything || !resourcecatalog.OnlyNarrows(schema.Unvalidated) {
		return none, ctx.Err()
	}
	environment, err := celtypes.NewEnvironment(revision, entry, schema)
	if err != nil {
		return none, err
	}
	return checkSchema{
		document: schema, places: places,
		declared: &eval.Body{Options: environment.Options, ContentKey: environment.ContentKey},
	}, ctx.Err()
}

// sameAs says two schemas admit and withhold alike, as far as what was found under them may be kept.
func (s checkSchema) sameAs(other checkSchema) bool { return reflect.DeepEqual(s.places, other.places) }

// admits says an admission is one a check may read.
func (checkSchema) admits(admission resourcecatalog.Admission) bool {
	return resourcecatalog.OnlyNarrows(admission.Unvalidated) && len(admission.UnavailablePaths) == 0
}

// reader is the body of one member as a check reads it: decoded when asked, admitted whole, and then with every
// sensitive value withheld. It is nil, so that the check does not know, for a member whose record is not whole.
func (s checkSchema) reader(member sourceMember) func(context.Context) (resourcev2.Value, error) {
	if s.document == nil || member.header == nil || member.header.coverage.Kind != readCoverageComplete {
		return nil
	}
	coverage := member.header.coverage
	return func(ctx context.Context) (resourcev2.Value, error) {
		var none resourcev2.Value
		body, err := decodeSourceBody(member)
		if err != nil {
			return none, errCheckBody
		}
		admission, err := resourcecatalog.Admit(ctx, s.document, body, coverage, resourcecatalog.DefaultPolicy())
		if err != nil || !s.admits(admission) {
			return none, errCheckBody
		}
		withheld, ok := resourcecatalog.Withhold(body, s.places)
		if !ok {
			return none, errCheckBody
		}
		return withheld, nil
	}
}

// readCheckSchema resolves the schema of the representation a type is followed in, under the catalog the connection
// holds, as the host.
func (c *controller) readCheckSchema(ctx context.Context, pluginID string, request resourcev2.SchemaRequest) (checkSchema, error) {
	ctx, err := c.admit(invocation.HostContext(ctx), "resource.ResolveEditorSchema", schemaInvocationTarget(pluginID, request))
	if err != nil {
		return checkSchema{}, err
	}
	schema, err := c.resolveCheckSchema(ctx, pluginID, request)
	finishResource(ctx, &err)
	return schema, err
}

func (c *controller) resolveCheckSchema(ctx context.Context, pluginID string, request resourcev2.SchemaRequest) (checkSchema, error) {
	var none checkSchema
	provider, generation, work, cleanup, err := c.operationGeneration(ctx, pluginID, request.Route)
	if err != nil {
		return none, err
	}
	defer cleanup()
	work, admitted, err := c.admitSchemaTarget(work, pluginID, provider, generation, request)
	if err != nil {
		return none, err
	}
	resolution, err := admitted.entry.Resolve(work, schemaBindingSource(provider), schemaDocumentSource(provider, request.Route))
	if err != nil {
		return none, err
	}
	return newCheckSchema(work, resolution.Observation, admitted.entry, resolution.Schema)
}

// resolveSchema reads the schema of the follower's type off its goroutine, which a plugin that does not answer cannot
// hold, and again after a growing delay while it cannot be read. The follower takes the answer when it comes.
func (f *checkFollower) resolveSchema() {
	h := f.conn.host
	representation := resourcev2.Representation{ID: f.spec.target.Representation, Revision: f.representation}
	request := resourcev2.SchemaRequest{
		Route: resourcev2.AccessRoute{Connection: f.conn.key.connection}, Type: f.typ,
		Target: resourcev2.SchemaTarget{Representation: &representation, Auxiliary: nil},
	}
	backoff := graphIngestBackoffFloor
	for {
		schema, err := h.ctrl.readCheckSchema(f.ctx, f.conn.key.pluginID, request)
		if err == nil {
			f.schemas <- schema
			return
		}
		if !f.stands() {
			return
		}
		f.setBodyReason(CheckCoverageNoBody)
		h.log.Warnw(f.ctx, "checks could not read the schema of a type", "pluginID", f.conn.key.pluginID, "connection_id", f.conn.key.connection, "type", f.typ, "errorClass", telemetryutil.ErrorClass(err))
		select {
		case <-f.ctx.Done():
			return
		case <-h.clock.After(backoff):
		}
		backoff = min(backoff+backoff, graphIngestBackoffCeiling)
	}
}

func (f *checkFollower) setBodyReason(reason CheckCoverageReason) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.bodyReason = reason
}

// adopt takes the schema of the type: what was found under other sensitive places is withdrawn, the engine is told what
// the bodies are declared as, and the type is staged whole again, now with them.
func (f *checkFollower) adopt(schema checkSchema) {
	h := f.conn.host
	h.mu.Lock()
	before, held := f.conn.schemas[f.typ]
	stands := f.stands()
	if stands {
		f.conn.schemas[f.typ] = schema
	}
	h.mu.Unlock()
	if !stands {
		return
	}
	if held && !before.sameAs(schema) {
		f.lost(CheckCoverageWaiting)
		h.engine.WithdrawType(f.connection.ID, f.typ, f.stands)
	}
	f.schema = schema
	if h.feed.describeBody(f.connection, f.typ, schema.declared) {
		h.feed.redescribed(f.connection, f.typ)
	}
	reason := CheckCoverageReason("")
	if schema.document == nil {
		reason = CheckCoverageNoBody
	}
	f.setBodyReason(reason)
}
