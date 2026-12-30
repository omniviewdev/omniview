package resource

import (
	"context"
	"reflect"
	"sync/atomic"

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

// samePlaces says two schemas withhold alike, so that what was found under one may be kept under the other.
func (s checkSchema) samePlaces(other checkSchema) bool {
	return reflect.DeepEqual(s.places, other.places)
}

// sameBodies says two schemas admit, withhold and declare alike, so that what was read under one stands.
func (s checkSchema) sameBodies(other checkSchema) bool {
	if !s.samePlaces(other) || (s.document == nil) != (other.document == nil) {
		return false
	}
	return s.document == nil || s.declared.ContentKey == other.declared.ContentKey && s.document.Root == other.document.Root &&
		reflect.DeepEqual(s.document.Document.Nodes, other.document.Document.Nodes)
}

// checkAdmissions counts the bodies that were read and the ones admission refused.
type checkAdmissions struct {
	read, refused atomic.Uint64
	// changed is told when the counts come to say another thing of the type.
	changed func()
}

// counted notes what became of a body, unless the call was ended: that says nothing of the body.
func (a *checkAdmissions) counted(ctx context.Context, err error) {
	switch {
	case err == nil:
		if a.read.Add(1) == 1 && a.refused.Load() != 0 {
			a.changed()
		}
	case ctx.Err() == nil:
		if a.refused.Add(1) == 1 && a.read.Load() == 0 {
			a.changed()
		}
	}
}

// checkSchemaAsk is a schema to read: that of a representation, under a catalog revision.
type checkSchemaAsk struct{ representation resourcev2.Representation }

// admits says an admission is one a check may read.
func (checkSchema) admits(admission resourcecatalog.Admission) bool {
	return resourcecatalog.OnlyNarrows(admission.Unvalidated) && len(admission.UnavailablePaths) == 0
}

// reader is the body of one member as a check reads it: decoded when asked, admitted whole, and then with every
// sensitive value withheld. It is nil, so that the check does not know, for a member whose record is not whole.
func (s checkSchema) reader(member sourceMember, admissions *checkAdmissions) func(context.Context) (resourcev2.Value, error) {
	if s.document == nil || member.header == nil || member.header.coverage.Kind != readCoverageComplete {
		return nil
	}
	coverage := member.header.coverage
	read := func(ctx context.Context) (resourcev2.Value, error) {
		var none resourcev2.Value
		body, err := decodeSourceBody(member, nil)
		if err != nil {
			return none, errCheckBody
		}
		if body, err = resourcecatalog.WithoutRefusedNulls(ctx, s.document, body, resourcecatalog.DefaultPolicy()); err != nil {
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
	return func(ctx context.Context) (resourcev2.Value, error) {
		body, err := read(ctx)
		admissions.counted(ctx, err)
		return body, err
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

func (f *checkFollower) newAdmissions() *checkAdmissions {
	host, key := f.conn.host, f.conn.key
	//nolint:exhaustruct // Nothing is counted yet.
	return &checkAdmissions{changed: func() { host.announceCoverage(key) }}
}

// reread asks for the schema of the type to be read, under the catalog of a revision, in place of one asked for before
// and not yet taken. Only the connection's goroutine calls it, so the send has room. From here on the bodies are not
// covered: the schema that waits may mark what the one in use does not.
func (f *checkFollower) reread(revision, representation string) {
	f.revision = revision
	f.mu.Lock()
	defer f.mu.Unlock()
	f.bodyReason = CheckCoverageWaiting
	select {
	case <-f.asks:
	default:
	}
	f.asks <- checkSchemaAsk{representation: resourcev2.Representation{ID: f.spec.target.Representation, Revision: representation}}
}

// replaceSchema reads the schema of a newer catalog. Until it is answered, what was read under the one before it is not
// confirmed: the type waits.
func (f *checkFollower) replaceSchema(ask checkSchemaAsk) {
	if f.schema.document != nil {
		// Nor does what was adopted before and is still to be staged cover them.
		f.rereading, f.adopted = true, false
		f.setBodyReason(CheckCoverageWaiting)
	}
	f.readSchema(ask)
}

// readSchema ends the read of a schema that was asked for before, and reads this one off the follower's goroutine.
func (f *checkFollower) readSchema(ask checkSchemaAsk) {
	if f.stopRead != nil {
		f.stopRead()
	}
	var ctx context.Context
	ctx, f.stopRead = context.WithCancel(f.ctx)
	// An answer to an earlier ask goes to a channel that nothing reads.
	f.schemas = make(chan checkSchema, 1)
	go f.resolveSchema(ctx, ask, f.schemas)
}

// resolveSchema reads the schema of the follower's type, which a plugin that does not answer cannot hold the follower
// by, and again after a growing delay while it cannot be read.
func (f *checkFollower) resolveSchema(ctx context.Context, ask checkSchemaAsk, answer chan<- checkSchema) {
	h := f.conn.host
	request := resourcev2.SchemaRequest{
		Route: resourcev2.AccessRoute{Connection: f.conn.key.connection}, Type: f.typ,
		Target: resourcev2.SchemaTarget{Representation: &ask.representation, Auxiliary: nil},
	}
	backoff := graphIngestBackoffFloor
	for {
		schema, err := h.ctrl.readCheckSchema(ctx, f.conn.key.pluginID, request)
		if err == nil {
			answer <- schema
			return
		}
		if ctx.Err() != nil || !f.stands() {
			return
		}
		f.setBodyReason(CheckCoverageNoBody)
		h.log.Warnw(ctx, "checks could not read the schema of a type", "pluginID", f.conn.key.pluginID, "connection_id", f.conn.key.connection, "type", f.typ, "errorClass", telemetryutil.ErrorClass(err))
		if resourcecatalog.Permanent(err) {
			// Nothing says what of the type is sensitive now, so nothing read under an earlier schema is kept, and the
			// next revision asks again.
			//nolint:exhaustruct // A schema that admits nothing has nothing but its places.
			answer <- checkSchema{places: resourcecatalog.WriteOnly{Everything: true, Paths: nil}}
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-h.clock.After(backoff):
		}
		backoff = min(backoff+backoff, graphIngestBackoffCeiling)
	}
}

func (f *checkFollower) setBodyReason(reason CheckCoverageReason) {
	f.say(func() { f.bodyReason = reason })
}

// adopt takes the schema of the type: what was found under other sensitive places is withdrawn, the engine is told what
// the bodies are declared as, and the type is staged whole again, now with them.
func (f *checkFollower) adopt(schema checkSchema) {
	h := f.conn.host
	h.mu.Lock()
	before, held := f.conn.schemas[f.typ]
	stands := f.stands()
	h.mu.Unlock()
	if !stands {
		return
	}
	// Under a schema that reads as before, the rows stand and nothing is judged again.
	if held && !before.sameBodies(schema) {
		f.lost(CheckCoverageWaiting)
		if !before.samePlaces(schema) && !h.engine.WithdrawType(f.connection.ID, f.typ, f.stands) {
			return
		}
		f.say(func() { f.admissions = f.newAdmissions() })
	}
	// Kept only now: whoever takes a schema next withdraws what this one hides if that has not been done.
	h.mu.Lock()
	if stands = f.stands(); stands {
		f.conn.schemas[f.typ] = schema
	}
	h.mu.Unlock()
	if !stands {
		return
	}
	f.schema, f.rereading = schema, false
	if f.writer.describeBody(schema.declared) {
		h.feed.redescribed(f.connection, f.typ)
	}
	if schema.document == nil {
		f.adopted = false
		f.setBodyReason(CheckCoverageNoBody)
		return
	}
	f.adopted = true
}
