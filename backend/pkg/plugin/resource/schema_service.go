package resource

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"slices"

	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// SchemaFieldsRequest selects one navigation position in one admitted target.
type SchemaFieldsRequest struct {
	Request resourcev2.SchemaRequest      `json:"request"`
	Path    []resourcecatalog.PathSegment `json:"path"`
}

type SchemaFieldsResult struct {
	Type             string                      `json:"type"`
	Target           resourcev2.SchemaTarget     `json:"target"`
	Observation      string                      `json:"observation"`
	SchemaState      string                      `json:"schemaState"`
	SchemaRevision   string                      `json:"schemaRevision,omitempty"`
	Dialect          string                      `json:"dialect,omitempty"`
	Overlay          resourcecatalog.TypeOverlay `json:"overlay"`
	Fields           []resourcecatalog.FieldInfo `json:"fields"`
	Truncated        bool                        `json:"truncated"`
	TruncationReason string                      `json:"truncationReason,omitempty"`
}

// EditorSchemaResult is one coherent target observation and rendered document.
// The frontend owns its stable model URI before requesting this enrichment.
type EditorSchemaResult struct {
	Type           string                  `json:"type"`
	Target         resourcev2.SchemaTarget `json:"target"`
	Observation    string                  `json:"observation"`
	Status         string                  `json:"status"`
	Code           string                  `json:"code,omitempty"`
	SchemaRevision string                  `json:"schemaRevision,omitempty"`
	Dialect        string                  `json:"dialect,omitempty"`
	Root           string                  `json:"root,omitempty"`
	Document       *EditorSchemaDocument   `json:"document,omitempty"`
}

type EditorSchemaDocument struct {
	DocumentID string          `json:"documentId"`
	Schema     json.RawMessage `json:"schema"`
}

// TargetEditorSchemaRequest pins the read to the provider, authority and catalog
// of the acquired representation. KnownObservation makes revalidation metadata-only
// when the same normalized schema observation is still current.
type TargetEditorSchemaRequest struct {
	Request          resourcev2.SchemaRequest `json:"request"`
	Provider         string                   `json:"provider"`
	Authority        string                   `json:"authority"`
	CatalogRevision  string                   `json:"catalogRevision"`
	KnownObservation string                   `json:"knownObservation,omitempty"`
}

type TargetEditorSchemaResult struct {
	EditorSchemaResult
	Unchanged bool `json:"unchanged,omitempty"`
}

type targetEditorSchemaKey struct{}

const (
	editorStatusAvailable   = "available"
	editorStatusAbsent      = "absent"
	editorStatusUnavailable = "unavailable"
	editorStatusUnsupported = "unsupported"
	editorStatusInvalid     = "invalid"
	editorStatusLimit       = "limit"
)

func isDeterministicSchemaCode(code string) bool {
	return code == "INVALID_REQUEST" || code == "UNSUPPORTED" || code == "RESOURCE_LIMIT"
}

func isSchemaLifecycleCode(code string) bool {
	return code == "CANCELLED" || code == "TIMEOUT" || code == "RESET_REQUIRED"
}

// observeSchemaCatalog is retained for source/privacy and authoring callers that
// independently admit their exact target before using the snapshot.
func (c *controller) observeSchemaCatalog(ctx context.Context, pluginID string, provider ResourceProvider, generation *pluginState, route resourcev2.AccessRoute) (context.Context, *resourcecatalog.Snapshot, error) {
	ctx, admission, err := c.admitAncillaryCatalog(ctx, pluginID, provider, generation, route, "", nil)
	if err != nil {
		return ctx, nil, err
	}
	return c.observeSchemaSnapshot(ctx, pluginID, generation, route, admission.catalog)
}

func (c *controller) observeSchemaSnapshot(ctx context.Context, pluginID string, generation *pluginState, route resourcev2.AccessRoute, catalog resourcev2.Catalog) (context.Context, *resourcecatalog.Snapshot, error) {
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	if err := c.currentGenerationLocked(ctx, pluginID, generation); err != nil {
		return ctx, nil, err
	}
	return ctx, c.schemaSnapshotLocked(ctx, pluginID, generation, route, catalog), nil
}

func (c *controller) schemaSnapshotLocked(ctx context.Context, pluginID string, generation *pluginState, route resourcev2.AccessRoute, catalog resourcev2.Catalog) *resourcecatalog.Snapshot {
	epoch, _ := ctx.Value(sourceEpochKey{}).(sourceEpochSnapshot)
	key := resourcecatalog.ConnectionKey{PluginID: pluginID, Generation: generation.generationID, Connection: route.Connection, Epoch: epoch.Epoch}
	return c.schemas.Observe(key, catalog)
}

func schemaBindingSource(provider ResourceProvider) resourcecatalog.BindingSource {
	resolver, ok := provider.(resourcev2.SchemaResolver)
	if !ok {
		return nil
	}
	return resolver.ResolveSchema
}

func schemaDocumentSource(provider ResourceProvider, route resourcev2.AccessRoute) resourcecatalog.DocumentSource {
	documents, ok := provider.(resourcev2.SchemaDocumentProvider)
	if !ok {
		return nil
	}
	return func(ctx context.Context, ref resourcev2.SchemaDocumentReference) (resourcev2.SchemaDocument, error) {
		return documents.GetSchemaDocument(ctx, route, ref)
	}
}

func schemaReference(request resourcev2.SchemaRequest) *resourcev2.ResourceReference {
	if request.Target.Auxiliary != nil {
		return &request.Target.Auxiliary.Reference
	}
	return nil
}

func schemaInvocationTarget(pluginID string, request resourcev2.SchemaRequest) invocation.Target {
	ref := resourcev2.ResourceReference{}
	if reference := schemaReference(request); reference != nil {
		ref = *reference
	}
	return ancillaryTarget(pluginID, request.Route, request.Type, ref, "")
}

type schemaTargetAdmission struct {
	entry     *resourcecatalog.Entry
	provider  string
	authority string
}

func (c *controller) admitSchemaTarget(ctx context.Context, pluginID string, provider ResourceProvider, generation *pluginState, request resourcev2.SchemaRequest) (context.Context, schemaTargetAdmission, error) {
	if err := resourcev2.ValidateSchemaRequest(request); err != nil {
		return ctx, schemaTargetAdmission{}, err
	}
	pin, pinned := ctx.Value(targetEditorSchemaKey{}).(TargetEditorSchemaRequest)
	if pinned && (request.Target.Representation == nil || pin.Provider == "" || pin.Authority == "" || pin.CatalogRevision == "") {
		return ctx, schemaTargetAdmission{}, resourcev2.NewError("INVALID_REQUEST", "An acquired representation, provider, authority and catalog revision are required.")
	}
	ctx, admission, err := c.admitAncillaryCatalog(ctx, pluginID, provider, generation, request.Route, request.Type, schemaReference(request))
	if err != nil {
		return ctx, schemaTargetAdmission{}, err
	}
	catalog := admission.catalog
	if pinned && (catalog.Provider != pin.Provider || catalog.Revision != pin.CatalogRevision || admission.authority != pin.Authority) {
		return ctx, schemaTargetAdmission{}, resourcev2.NewError("RESET_REQUIRED", "The acquired schema target is no longer current.")
	}
	entry, err := c.bindSchemaTarget(ctx, pluginID, generation, request, admission)
	if err != nil {
		return ctx, schemaTargetAdmission{}, err
	}
	return ctx, schemaTargetAdmission{entry: entry, provider: catalog.Provider, authority: admission.authority}, nil
}

// Hold the authority writer's fence across cache selection so delayed admissions
// cannot replace a newer authority's entry or join its in-flight resolution.
func (c *controller) bindSchemaTarget(ctx context.Context, pluginID string, generation *pluginState, request resourcev2.SchemaRequest, admission ancillaryCatalogAdmission) (*resourcecatalog.Entry, error) {
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	if err := c.currentGenerationLocked(ctx, pluginID, generation); err != nil {
		return nil, err
	}
	c.finite.mu.Lock()
	defer c.finite.mu.Unlock()
	if !c.authorityMatchesLocked(pluginID, request.Route, admission.catalog.Provider, request.Type, admission.authority) {
		return nil, resourcev2.NewError("RESET_REQUIRED", "Schema authority retired before cache selection.")
	}
	return c.schemaSnapshotLocked(ctx, pluginID, generation, request.Route, admission.catalog).Target(request, admission.authority)
}

// finishSchemaTarget revalidates the original principal and captured lifecycle.
// Neither a fresh epoch nor a new authority can bless an old schema observation.
func (c *controller) finishSchemaTarget(ctx context.Context, operation, pluginID string, provider ResourceProvider, generation *pluginState, request resourcev2.SchemaRequest, admitted schemaTargetAdmission, observation string) error {
	if _, err := c.boundary.Admit(ctx, operation, schemaInvocationTarget(pluginID, request)); err != nil {
		return err
	}
	ctx, current, err := c.admitSchemaTarget(ctx, pluginID, provider, generation, request)
	if err != nil {
		return err
	}
	if current != admitted {
		return resourcev2.NewError("RESET_REQUIRED", "Schema target changed during resolution.")
	}
	return c.checkSchemaDelivery(ctx, pluginID, generation, request.Route, admitted, observation)
}

func (c *controller) checkSchemaDelivery(ctx context.Context, pluginID string, generation *pluginState, route resourcev2.AccessRoute, admitted schemaTargetAdmission, observation string) error {
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	return c.checkSchemaDeliveryLocked(ctx, pluginID, generation, route, admitted, observation)
}

func (c *controller) checkSchemaDeliveryLocked(ctx context.Context, pluginID string, generation *pluginState, route resourcev2.AccessRoute, admitted schemaTargetAdmission, observation string) error {
	if err := c.currentGenerationLocked(ctx, pluginID, generation); err != nil {
		return err
	}
	if err := admitted.entry.Current(observation); err != nil {
		return err
	}
	// ResolveTarget can replace authority without changing the epoch or schema entry.
	if !c.authorityCurrentLocked(pluginID, route, admitted.provider, admitted.entry.Type, admitted.authority) {
		return resourcev2.NewError("RESET_REQUIRED", "Schema authority retired before delivery.")
	}
	return nil
}

func (c *controller) GetSchemaFields(ctx context.Context, pluginID string, request SchemaFieldsRequest) (out SchemaFieldsResult, retErr error) {
	ctx, end := h3StartOperation(
		ctx,
		"resource.GetSchemaFields",
		attribute.String("plugin_id", pluginID),
		telemetryutil.ConnectionID(request.Request.Route.Connection),
		attribute.String("resource_type", request.Request.Type),
	)
	defer end(&retErr)
	ctx, err := c.admit(ctx, "resource.GetSchemaFields", schemaInvocationTarget(pluginID, request.Request))
	if err != nil {
		return out, err
	}
	defer finishResource(ctx, &retErr)
	names := make([]string, len(request.Path))
	for i, segment := range request.Path {
		names[i] = segment.Name
	}
	read, err := c.readSchemaFields(ctx, pluginID, request.Request, nil, names, func(*resourcecatalog.Schema) ([]resourcecatalog.PathSegment, *resourcecatalog.FieldInfo, error) {
		return request.Path, nil, nil
	})
	return read.result, err
}

// schemaFieldsRead is what a read of the fields below a position of a schema made: the fields, the description of the field the position is when the reader named it by a
// pointer, and what the resolution said when it made no schema.
type schemaFieldsRead struct {
	result     SchemaFieldsResult
	field      *resourcecatalog.FieldInfo
	resolveErr error
}

// schemaPathOf says where to navigate in a schema that was resolved: the path of segments, and the description of the field that it ends at when there is one.
type schemaPathOf func(*resourcecatalog.Schema) ([]resourcecatalog.PathSegment, *resourcecatalog.FieldInfo, error)

// readSchemaFields reads the fields below a position of the schema of a target, for a call that was admitted. The reader names the position by a path of segments, or by a
// pointer that is read against the schema once it is resolved (pathOf). names are the record member names along that path, one per step ("" for a step that names none),
// and the path privacy of withholdPrivateHints applies to them.
func (c *controller) readSchemaFields(ctx context.Context, pluginID string, request resourcev2.SchemaRequest, view *schemaViewReader, names []string, pathOf schemaPathOf) (schemaFieldsRead, error) {
	var none schemaFieldsRead
	provider, generation, sessionCtx, cleanup, err := c.operationGeneration(ctx, pluginID, request.Route)
	if err != nil {
		return none, err
	}
	defer cleanup()
	sessionCtx, admitted, err := c.admitSchemaTarget(sessionCtx, pluginID, provider, generation, request)
	if err != nil {
		return none, err
	}
	resolution, resolveErr := view.resolve(sessionCtx, generation, admitted, schemaBindingSource(provider), schemaDocumentSource(provider, request.Route))
	if resolveErr != nil && (isDenialCode(resourcev2.ErrorCode(resolveErr)) || isSchemaLifecycleCode(resourcev2.ErrorCode(resolveErr)) || (!isDeterministicSchemaCode(resourcev2.ErrorCode(resolveErr)) && resolution.Binding.State != "unavailable")) {
		return none, resolveErr
	}
	var (
		path  []resourcecatalog.PathSegment
		field *resourcecatalog.FieldInfo
	)
	if resolveErr == nil {
		if path, field, err = pathOf(resolution.Schema); err != nil {
			return none, err
		}
	}
	out, err := schemaFields(sessionCtx, admitted.entry, resolution, resolveErr, path)
	if err != nil {
		return none, err
	}
	withholdPrivateHints(names, out.Fields, field)
	if err = c.finishSchemaTarget(sessionCtx, "resource.GetSchemaFields", pluginID, provider, generation, request, admitted, resolution.Observation); err != nil {
		return none, err
	}
	return schemaFieldsRead{result: out, field: field, resolveErr: resolveErr}, nil
}

func schemaFields(ctx context.Context, entry *resourcecatalog.Entry, resolution resourcecatalog.Resolution, resolveErr error, path []resourcecatalog.PathSegment) (SchemaFieldsResult, error) {
	out := SchemaFieldsResult{Type: entry.Type, Target: entry.Target, Observation: resolution.Observation,
		SchemaState: resolution.Binding.State, Dialect: resolution.Binding.Dialect,
		Overlay: resourcecatalog.OverlayFor(entry, resolution.Schema, resolveErr), Fields: []resourcecatalog.FieldInfo{}}
	if out.SchemaState == "" {
		out.SchemaState = "unavailable"
	}
	if resolution.Binding.Revision != nil {
		out.SchemaRevision = *resolution.Binding.Revision
	}
	if resolveErr != nil {
		return out, nil //nolint:nilerr // the answer says it, in its overlay and schema state
	}
	navigation, err := resourcecatalog.Navigate(ctx, resolution.Schema, path, resourcecatalog.DefaultPolicy())
	if err != nil {
		return SchemaFieldsResult{}, err
	}
	if navigation.Fields != nil {
		out.Fields = navigation.Fields
	}
	out.Truncated, out.TruncationReason = navigation.Truncated, navigation.TruncationReason
	return out, nil
}

// withholdPrivateHints applies the host's path privacy (privateMember: the rules of observedPublicPointer) to the defaults and examples that the catalog keeps from
// cluster-authored schemas, where a read of schema fields serves them. The catalog withholds what the schema itself marks sensitive; a field whose path has a private name,
// or that is beneath one, loses its hints here, and a hint that holds an object with a private member anywhere in it is dropped whole: a default of /spec must not carry
// /spec/password. field is the field that names ends at, when the reader named one; fields are the fields below it.
func withholdPrivateHints(names []string, fields []resourcecatalog.FieldInfo, field *resourcecatalog.FieldInfo) {
	private := false
	for depth, name := range names {
		private = private || privateMember(name, depth)
	}
	if field != nil && (private || hintsHoldPrivateMember(field, len(names))) {
		withholdHints(field)
	}
	for i := range fields {
		f := &fields[i]
		if private || privateMember(f.Segment.Name, len(names)) || hintsHoldPrivateMember(f, len(names)+1) {
			withholdHints(f)
		}
	}
}

func withholdHints(f *resourcecatalog.FieldInfo) {
	f.Default, f.Examples, f.AnnotationsOmitted = nil, nil, false
}

// hintsHoldPrivateMember says that the default or an example of a field holds a private member; depth is that of the members of the field's value.
func hintsHoldPrivateMember(f *resourcecatalog.FieldInfo, depth int) bool {
	return valueHoldsPrivateMember(f.Default, depth) || slices.ContainsFunc(f.Examples, func(example json.RawMessage) bool {
		return valueHoldsPrivateMember(example, depth)
	})
}

// valueHoldsPrivateMember says that a JSON value holds a member that privateMember forbids, at any depth. An array's items are one step deeper than
// the array, as in a pointer. A value that does not decode is treated as holding one.
func valueHoldsPrivateMember(value json.RawMessage, depth int) bool {
	if len(value) == 0 || value[0] != '{' && value[0] != '[' {
		return false
	}
	var tree any
	if json.Unmarshal(value, &tree) != nil {
		return true
	}
	return holdsPrivateMember(tree, depth)
}

func holdsPrivateMember(value any, depth int) bool {
	switch v := value.(type) {
	case map[string]any:
		for name, member := range v {
			if privateMember(name, depth) || holdsPrivateMember(member, depth+1) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(v, func(item any) bool { return holdsPrivateMember(item, depth+1) })
	}
	return false
}

// ResolveTargetEditorSchema uses the same continuous native admission as the legacy
// resolver, rechecking the acquisition both before reading and before returning.
func (c *controller) ResolveTargetEditorSchema(ctx context.Context, pluginID string, request TargetEditorSchemaRequest) (TargetEditorSchemaResult, error) {
	result, err := c.ResolveEditorSchema(context.WithValue(ctx, targetEditorSchemaKey{}, request), pluginID, request.Request)
	if err != nil {
		return TargetEditorSchemaResult{}, err
	}
	unchanged := request.KnownObservation != "" && request.KnownObservation == result.Observation &&
		(result.Status == editorStatusAvailable || result.Status == editorStatusAbsent)
	if unchanged {
		result.Document = nil
	}
	return TargetEditorSchemaResult{EditorSchemaResult: result, Unchanged: unchanged}, nil
}

func (c *controller) ResolveEditorSchema(ctx context.Context, pluginID string, request resourcev2.SchemaRequest) (EditorSchemaResult, error) {
	return c.readEditorSchema(ctx, pluginID, request, nil)
}

func (c *controller) readEditorSchema(ctx context.Context, pluginID string, request resourcev2.SchemaRequest, view *schemaViewReader) (EditorSchemaResult, error) {
	var out EditorSchemaResult
	var err error
	ctx, end := h3StartOperation(
		ctx,
		"resource.ResolveEditorSchema",
		attribute.String("plugin_id", pluginID),
		telemetryutil.ConnectionID(request.Route.Connection),
		attribute.String("resource_type", request.Type),
	)
	defer end(&err)
	ctx, err = c.admit(ctx, "resource.ResolveEditorSchema", schemaInvocationTarget(pluginID, request))
	if err == nil {
		out, err = c.resolveEditorTarget(ctx, pluginID, request, view)
		finishResource(ctx, &err)
	}
	return out, err
}

func (c *controller) resolveEditorTarget(ctx context.Context, pluginID string, request resourcev2.SchemaRequest, view *schemaViewReader) (EditorSchemaResult, error) {
	var out EditorSchemaResult
	provider, generation, sessionCtx, cleanup, err := c.operationGeneration(ctx, pluginID, request.Route)
	if err != nil {
		return out, err
	}
	defer cleanup()
	sessionCtx, admitted, err := c.admitSchemaTarget(sessionCtx, pluginID, provider, generation, request)
	if err != nil {
		return out, err
	}
	resolution, resolveErr := view.resolve(sessionCtx, generation, admitted, schemaBindingSource(provider), schemaDocumentSource(provider, request.Route))
	out, err = editorSchema(admitted.entry, resolution, resolveErr)
	if err != nil {
		return EditorSchemaResult{}, err
	}
	if err = c.finishSchemaTarget(sessionCtx, "resource.ResolveEditorSchema", pluginID, provider, generation, request, admitted, resolution.Observation); err != nil {
		return EditorSchemaResult{}, err
	}
	return out, nil
}

func editorSchema(entry *resourcecatalog.Entry, resolution resourcecatalog.Resolution, resolveErr error) (EditorSchemaResult, error) {
	out := EditorSchemaResult{Type: entry.Type, Target: entry.Target, Observation: resolution.Observation, Dialect: resolution.Binding.Dialect}
	if resolution.Binding.Revision != nil {
		out.SchemaRevision = *resolution.Binding.Revision
	}
	if resolveErr == nil && resolution.Schema != nil {
		rendered, err := resolution.Schema.Document.EditorJSON()
		resolveErr = err
		if err == nil {
			out.Status, out.Root = editorStatusAvailable, resourcecatalog.EditorRoot(resolution.Schema)
			out.Document = &EditorSchemaDocument{DocumentID: hex.EncodeToString(resolution.Schema.Document.Digest[:]), Schema: json.RawMessage(rendered)}
			return out, nil
		}
	}
	if resolveErr == nil {
		out.Status = editorStatusAbsent
		return out, nil
	}
	status, code, lifecycleErr := schemaFailure(resolveErr)
	if lifecycleErr != nil {
		return EditorSchemaResult{}, lifecycleErr
	}
	out.Status, out.Code = status, code
	return out, nil
}

// schemaFailure says what a resolution that made no schema tells a reader: the status, and the reviewed machine code of it. A failure of the call's own life (cancelled, timed
// out, reset) is no answer of the schema's: it is returned as the error that it is.
func schemaFailure(resolveErr error) (string, string, error) {
	code := resourcev2.ErrorCode(resolveErr)
	if isSchemaLifecycleCode(code) {
		return "", "", resolveErr
	}
	// Only reviewed machine codes are returned; provider diagnostics never cross.
	if resourcev2.ValidateSchemaUnavailableReason(code) != nil {
		code = "UNAVAILABLE"
	}
	switch code {
	case "UNSUPPORTED":
		return editorStatusUnsupported, code, nil
	case "INVALID_REQUEST":
		return editorStatusInvalid, code, nil
	case "RESOURCE_LIMIT":
		return editorStatusLimit, code, nil
	default:
		return editorStatusUnavailable, code, nil
	}
}
