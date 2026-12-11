package resource

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"slices"
	"strconv"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/query"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	finiteQueryOperation   = "resource.QueryOnce"
	finiteSchemaOperation  = "resource.GetSchemaFields"
	finiteQueryDeadline    = 5 * time.Second
	maxFiniteQueries       = 16
	maxFiniteJSONBytes     = 64 << 10
	maxFiniteResultScratch = 512 << 10
	maxFiniteScanRows      = 16384
	maxFiniteScanBytes     = 64 << 20
	maxFiniteDocumentDepth = 32
	maxFiniteDocumentNodes = 4096
)

// FiniteQueryResult is the first globally ordered window of one exact snapshot.
// Truncated reports more matches than fit in this window; there is no continuation.
type FiniteQueryResult struct {
	Rows      []FiniteQueryRow         `json:"rows"`
	Count     resourcev2.Count         `json:"count"`
	Truncated bool                     `json:"truncated"`
	Source    FiniteQuerySource        `json:"source"`
	Facet     *query.FiniteFacetResult `json:"facet,omitempty"`
}

type FiniteQueryRow struct {
	Key            string                          `json:"key"`
	TargetID       string                          `json:"targetId"`
	Reference      resourcev2.ResourceReference    `json:"reference"`
	Representation resourcev2.Representation       `json:"representation"`
	SchemaRevision string                          `json:"schemaRevision"`
	SourceRevision *string                         `json:"sourceRevision,omitempty"`
	Values         map[string]query.ProjectedValue `json:"values"`
}

type FiniteQuerySource struct {
	Epoch       string   `json:"epoch"`
	Attempt     string   `json:"attempt"`
	Revision    string   `json:"revision"`
	Coverage    string   `json:"coverage"`
	Consistency string   `json:"consistency"`
	Continuity  string   `json:"continuity"`
	Limitations []string `json:"limitations"`
	ObservedAt  string   `json:"observedAt"`
}

// finiteQueryWork owns the current invocation and its demand until delivery.
type finiteQueryWork struct {
	ctx      context.Context
	interest *sourceInterest
	admitted bool
}

type finiteQueryTarget struct {
	pluginID, targetID string
	read               resourcev2.ReadTarget
	grant              invocation.Target
	representation     resourcev2.Representation
	admission          catalogAdmission
	catalog            resourcev2.Catalog
	privateSource      bool
}

type finiteQuerySchema struct {
	ctx         context.Context
	provider    ResourceProvider
	generation  *pluginState
	request     resourcev2.SchemaRequest
	grant       invocation.Target
	target      schemaTargetAdmission
	document    *resourcecatalog.Schema
	observation string
}

// QueryOnce executes the strict, single-target local QuerySpec subset. It uses
// snapshot-only enumeration and never pushes a predicate or result window down.
func (c *controller) QueryOnce(ctx context.Context, pluginID string, encoded string) (FiniteQueryResult, error) {
	ctx, cancel := context.WithTimeout(ctx, finiteQueryDeadline)
	defer cancel()
	ctx, end := h3StartOperation(ctx, finiteQueryOperation)
	var empty FiniteQueryResult
	var retErr error
	defer end(&retErr)
	if err := ctx.Err(); err != nil {
		retErr = apperror.ForResource(err, "")
		return empty, retErr
	}
	if len(encoded) > maxFiniteJSONBytes {
		retErr = apperror.ForResource(resourcev2.NewError("RESOURCE_LIMIT", "Query request exceeds the byte limit."), "")
		return empty, retErr
	}
	if c.finite.activeQueries.Add(1) > maxFiniteQueries {
		c.finite.activeQueries.Add(-1)
		retErr = apperror.ForResource(resourcev2.NewError("RESOURCE_LIMIT", "Too many active finite queries."), "")
		return empty, retErr
	}
	work := finiteQueryWork{ctx: ctx, interest: nil, admitted: false}
	out, retErr := c.runFiniteQuery(&work, pluginID, encoded)
	if work.admitted {
		finishResource(work.ctx, &retErr)
	}
	if retErr != nil {
		return empty, retErr
	}
	return out, nil
}

func (c *controller) runFiniteQuery(work *finiteQueryWork, pluginID, encoded string) (FiniteQueryResult, error) {
	defer func() { c.releaseFiniteQuerySlot(work.interest) }()
	var out FiniteQueryResult
	spec, err := query.Decode([]byte(encoded))
	if err != nil {
		return out, apperror.ForResource(err, "")
	}
	if len(spec.Targets) != 1 {
		return out, apperror.ForResource(resourcev2.NewError("UNSUPPORTED", "An exact finite query requires one target."), "")
	}
	selection := spec.Targets[0]
	target := resourcev2.ReadTarget{
		Provider: selection.Provider, Authority: selection.Authority, Type: selection.Type,
		Route: selection.AccessRoute, Scope: selection.Scope, Representation: selection.Representation.ID,
	}
	requested := readTarget(pluginID, target)
	work.ctx, err = c.admitFiniteTarget(work.ctx, requested)
	if err != nil {
		return out, err
	}
	work.admitted = true
	if spec.Delivery.Mode != "once" || spec.Delivery.After != nil || (spec.Delivery.AllowPartial != nil && *spec.Delivery.AllowPartial) {
		return out, resourcev2.NewError("UNSUPPORTED", "Only the first exact finite window is supported.")
	}
	if err = validateTargetLabel(selection.TargetID); err != nil {
		return out, err
	}

	return c.executeFiniteQuery(work, pluginID, &spec, target, requested)
}

func (c *controller) releaseFiniteQuerySlot(interest *sourceInterest) {
	if interest == nil {
		c.finite.activeQueries.Add(-1)
		return
	}
	closing := c.sources.detachInterests([]*sourceInterest{interest})
	if len(closing) == 0 {
		c.finite.activeQueries.Add(-1)
		return
	}
	// Do not wait on native teardown after the delivery fence. The closing
	// query still occupies its concurrency slot.
	go func() {
		defer c.finite.activeQueries.Add(-1)
		c.sources.closeSessions(closing)
	}()
}

func (c *controller) executeFiniteQuery(work *finiteQueryWork, pluginID string, spec *query.QuerySpec, target resourcev2.ReadTarget, requested invocation.Target) (FiniteQueryResult, error) {
	var out FiniteQueryResult
	bound, err := c.bindFiniteQueryTarget(work, pluginID, &spec.Targets[0], target, requested)
	if err != nil {
		return out, err
	}
	schema, cleanup, err := c.resolveFiniteQuerySchema(work.ctx, &bound)
	if err != nil {
		return out, err
	}
	defer cleanup()
	if spec.Facet != nil {
		parts := make([]string, len(spec.Facet.Path))
		for i, step := range spec.Facet.Path {
			parts[i] = *step.Name
		}
		if err = approveObservedSchemaPath(schema.ctx, schema.document, parts); err != nil {
			return out, err
		}
	}
	plan, err := query.CompileFinite(schema.ctx, *spec, bound.catalog.Revision+"\x00"+schema.observation, schema.target.entry, schema.document)
	if err != nil {
		return out, err
	}
	var viewID string
	if spec.SourceViewID != nil {
		viewID = *spec.SourceViewID
	}
	sourceRevision, err := c.openFiniteQuerySource(work, &bound, schema.grant, sourceDemand{
		viewID: viewID, queryOnly: spec.Facet != nil || bound.privateSource, retainOnly: false,
	})
	if err != nil {
		return out, err
	}
	watermark, readErr := readFiniteQuerySnapshot(work.ctx, work.interest, plan, schema.document, &bound, &out)
	// A data-dependent error is a disclosure too. Current grants and a
	// terminal source failure take precedence over it.
	if err = c.finishFiniteQueryRead(work, &bound, &schema, watermark, sourceRevision); err != nil {
		return out, err
	}
	return out, readErr
}

func (c *controller) bindFiniteQueryTarget(work *finiteQueryWork, pluginID string, selection *query.Target, target resourcev2.ReadTarget, requested invocation.Target) (finiteQueryTarget, error) {
	var bound finiteQueryTarget
	admission, catalog, err := c.routeCatalog(work.ctx, pluginID, target.Route)
	if err != nil {
		return bound, err
	}
	if catalog.Provider != target.Provider {
		return bound, resourcev2.NewError("INVALID_REQUEST", "Query provider is not bound to this route.")
	}
	typeIndex := slices.IndexFunc(catalog.Types, func(typ resourcev2.ResourceType) bool { return typ.Type == target.Type })
	if typeIndex < 0 {
		return bound, resourcev2.NewError("NOT_FOUND", "Query type is not in the route catalog.")
	}
	descriptor := catalog.Types[typeIndex]
	target.Scope, err = normalizeQueryScope(descriptor, target.Scope)
	if err != nil {
		return bound, err
	}
	effective := readTarget(pluginID, target)
	if effective.Scope["query-scope"] != requested.Scope["query-scope"] {
		if work.ctx, err = c.admitFiniteTarget(work.ctx, effective); err != nil {
			return bound, err
		}
	}
	representationIndex := slices.IndexFunc(descriptor.Representations, func(representation resourcev2.Representation) bool {
		return representation.ID == selection.Representation.ID && representation.Revision == selection.Representation.Revision
	})
	if representationIndex < 0 {
		return bound, resourcev2.NewError("RESET_REQUIRED", "Query representation is no longer current.")
	}
	enumerate := resourcev2.EnumerateRequest{Target: target, PageSize: 0, Cursor: nil}
	if err = resourcev2.ValidateEnumerateRequest(enumerate); err != nil {
		return bound, err
	}
	if _, err = resourcev2.AdmitCatalogOperation(catalog, enumerate); err != nil {
		return bound, err
	}
	// Pin exactly the catalog and epoch already admitted. Acquisition may join
	// an existing source, but it cannot retry under a new lifecycle or binding.
	catalogJSON, err := json.Marshal(catalog)
	if err != nil {
		return bound, err
	}
	work.ctx = WithObservation(work.ctx, Observation{
		admission: admission, plugin: pluginID, route: target.Route, digest: sha256.Sum256(catalogJSON), discovery: nil,
	})
	if admissionBatchFrom(work.ctx) != nil {
		work.ctx = context.WithValue(work.ctx, admissionBatchContextKey{}, nil)
	}
	return finiteQueryTarget{
		pluginID: pluginID, targetID: selection.TargetID, read: target, grant: effective,
		representation: descriptor.Representations[representationIndex], admission: admission, catalog: catalog,
		privateSource: !addressSidecarRepresentation(descriptor, target.Representation),
	}, nil
}

func (c *controller) resolveFiniteQuerySchema(ctx context.Context, bound *finiteQueryTarget) (finiteQuerySchema, func(), error) {
	var schema finiteQuerySchema
	schema.request = resourcev2.SchemaRequest{
		Route: bound.read.Route, Type: bound.read.Type,
		Target: resourcev2.SchemaTarget{Representation: &bound.representation, Auxiliary: nil},
	}
	schema.grant = schemaInvocationTarget(bound.pluginID, schema.request)
	if _, err := c.boundary.Admit(ctx, finiteSchemaOperation, schema.grant); err != nil {
		return schema, nil, err
	}
	provider, generation, schemaCtx, cleanup, err := c.operationGenerationExpected(ctx, bound.pluginID, bound.read.Route, &bound.admission)
	if err != nil {
		return schema, nil, err
	}
	schema.provider, schema.generation, schema.ctx = provider, generation, schemaCtx
	if err = c.bindFiniteQuerySchema(&schema, bound); err != nil {
		cleanup()
		return schema, nil, err
	}
	return schema, cleanup, nil
}

func (c *controller) bindFiniteQuerySchema(schema *finiteQuerySchema, bound *finiteQueryTarget) error {
	var err error
	schema.ctx, schema.target, err = c.admitSchemaTarget(schema.ctx, bound.pluginID, schema.provider, schema.generation, schema.request)
	if err != nil {
		return err
	}
	if schema.target.authority != bound.read.Authority {
		return resourcev2.NewError("RESET_REQUIRED", "Query authority is no longer current.")
	}
	resolution, err := schema.target.entry.Resolve(schema.ctx, schemaBindingSource(schema.provider), schemaDocumentSource(schema.provider, bound.read.Route))
	if err != nil {
		return resourcev2.NewError(sourceReadFailureCode(err), "The query schema could not be admitted.")
	}
	if resolution.Binding.State == "absent" {
		return resourcev2.NewError("UNSUPPORTED", "Exact queries require a full validation schema.")
	}
	document := resolution.Schema
	if document == nil {
		return resourcev2.NewError("UNAVAILABLE", "The query schema is unavailable.")
	}
	if document.Validation != resourcecatalog.ValidationFull || len(document.Unvalidated) != 0 {
		return resourcev2.NewError("UNSUPPORTED", "Exact queries cannot use reduced schema validation.")
	}
	schema.document, schema.observation = document, resolution.Observation
	return nil
}

func (c *controller) openFiniteQuerySource(work *finiteQueryWork, bound *finiteQueryTarget, schemaGrant invocation.Target, demand sourceDemand) (string, error) {
	if _, err := c.boundary.Admit(work.ctx, finiteSchemaOperation, schemaGrant); err != nil {
		return "", err
	}
	ctx, err := c.admitFiniteTarget(work.ctx, bound.grant)
	work.ctx = ctx
	if err != nil {
		return "", err
	}
	if demand.viewID != "" {
		if _, err = c.boundary.Admit(ctx, openSourceViewOperation, bound.grant); err != nil {
			return "", err
		}
	}
	interest, err := c.sources.acquireBound(ctx, bound.pluginID, bound.read, "none", demand)
	if err != nil {
		return "", err
	}
	work.interest = interest
	if err = c.sources.attachReadInterest(interest); err != nil {
		return "", err
	}
	interest.session.mu.Lock()
	binding, ok := interest.session.ctx.Value(sourceBindingKey{}).(sourceBinding)
	interest.session.mu.Unlock()
	if !ok || binding.Representation != bound.representation {
		return "", errSourceReadResetRequired
	}
	if binding.CatalogRevision == bound.catalog.Revision {
		return binding.CatalogRevision, nil
	}
	// A retained source may have ignored an unrelated support change.
	var limits resourcev2.SourceLimits
	sourceRequest := resourcev2.SourceOpenRequest{
		SessionID: "", Generation: "", Target: bound.read, Mode: resourcev2.SourceModeSnapshot, Limits: limits,
		Acquisition: resourcev2.SourceAcquisition{Kind: resourcev2.SourceAcquisitionEnumerate, Language: "", Query: nil},
		Binding:     resourcev2.RepresentationBinding{Representation: binding.Representation},
	}
	sourceCtx := resourcev2.WithCatalogRevisionForRoute(ctx, bound.read.Provider, bound.read.Route, binding.CatalogRevision)
	return binding.CatalogRevision, resourcev2.CheckSourceCatalog(sourceCtx, bound.catalog, sourceRequest, binding.Descriptor)
}

func (c *controller) finishFiniteQueryRead(work *finiteQueryWork, bound *finiteQueryTarget, schema *finiteQuerySchema, watermark sourceReadWatermark, sourceRevision string) error {
	if err := c.checkFiniteGrants(work.ctx, bound.grant, schema.grant, work.interest.viewID != ""); err != nil {
		return err
	}
	if watermark.epoch != "" {
		if err := c.refreshFiniteQuerySchema(work, bound, schema); err != nil {
			return err
		}
	}
	return c.checkFiniteQueryDelivery(schema.ctx, work.interest, watermark, sourceRevision, schema.target, schema.observation)
}

func (c *controller) refreshFiniteQuerySchema(work *finiteQueryWork, bound *finiteQueryTarget, schema *finiteQuerySchema) error {
	_, current, err := c.admitSchemaTarget(schema.ctx, bound.pluginID, schema.provider, schema.generation, schema.request)
	if grantErr := c.checkFiniteGrants(work.ctx, bound.grant, schema.grant, work.interest.viewID != ""); grantErr != nil {
		return grantErr
	}
	if err != nil {
		if end := work.interest.readEnd(); end != nil && !isDenialCode(sourceReadFailureCode(err)) {
			return end
		}
		return err
	}
	if current != schema.target {
		return resourcev2.NewError("RESET_REQUIRED", "Query schema target changed before delivery.")
	}
	return nil
}

func (c *controller) admitFiniteTarget(ctx context.Context, target invocation.Target) (context.Context, error) {
	ctx, err := c.admit(ctx, finiteQueryOperation, target)
	if err != nil {
		return ctx, err
	}
	_, err = c.boundary.Admit(ctx, "resource.Enumerate", target)
	return ctx, err
}

func (c *controller) checkFiniteGrants(ctx context.Context, target, schema invocation.Target, held bool) error {
	if _, err := c.admitFiniteTarget(ctx, target); err != nil {
		return err
	}
	if held {
		if _, err := c.boundary.Admit(ctx, openSourceViewOperation, target); err != nil {
			return err
		}
	}
	_, err := c.boundary.Admit(ctx, finiteSchemaOperation, schema)
	return err
}

func (c *controller) checkFiniteSourceGrants(ctx context.Context, pluginID string, target resourcev2.ReadTarget, held bool) error {
	var ref resourcev2.ResourceReference
	schema := ancillaryTarget(pluginID, target.Route, target.Type, ref, "")
	schema.Scope[representationScope] = target.Representation
	return c.checkFiniteGrants(ctx, readTarget(pluginID, target), schema, held)
}

func readFiniteQuerySnapshot(ctx context.Context, interest *sourceInterest, plan *query.FinitePlan, schema *resourcecatalog.Schema, target *finiteQueryTarget, out *FiniteQueryResult) (sourceReadWatermark, error) {
	changes := interest.changes()
	for {
		var watermark sourceReadWatermark
		err := interest.view(ctx, func(snapshot *sourceReadSnapshot) error {
			source, mark, snapshotErr := finiteQuerySnapshotSource(snapshot)
			if snapshotErr != nil || mark.epoch == "" {
				return snapshotErr
			}
			watermark = mark
			out.Source = source
			return evaluateFiniteQuery(ctx, snapshot, plan, schema, target, out)
		})
		if err != nil || watermark.epoch != "" {
			return watermark, err
		}
		select {
		case _, ok := <-changes:
			if !ok {
				return watermark, interest.readEnd()
			}
		case <-ctx.Done():
			return watermark, ctx.Err()
		}
	}
}

func finiteQuerySnapshotSource(snapshot *sourceReadSnapshot) (FiniteQuerySource, sourceReadWatermark, error) {
	var source FiniteQuerySource
	var watermark sourceReadWatermark
	if err := snapshot.err(); err != nil {
		return source, watermark, err
	}
	fresh := snapshot.freshness()
	if !fresh.synchronized {
		return source, watermark, nil
	}
	coverage := snapshot.coverage()
	if snapshot.state != sourceStateFinished || fresh.mode != resourcev2.SourceModeSnapshot || coverage.state != readCoverageComplete || coverage.consistency != resourcev2.ConsistencyPointInTime {
		if err := snapshot.err(); err != nil {
			return source, watermark, err
		}
		return source, watermark, resourcev2.NewError("UNSUPPORTED", "Exact queries require a complete point-in-time snapshot.")
	}
	if snapshot.rows > maxFiniteScanRows {
		return source, watermark, resourcev2.NewError("RESOURCE_LIMIT", "Query source exceeds the scan row limit.")
	}
	if coverage.limitations == nil {
		coverage.limitations = []string{}
	}
	watermark = snapshot.revision()
	return FiniteQuerySource{
		Epoch: watermark.epoch, Attempt: coverage.attempt, Revision: strconv.FormatUint(watermark.revision, 10),
		Coverage: coverage.state, Consistency: coverage.consistency, Continuity: coverage.continuity,
		Limitations: coverage.limitations, ObservedAt: fresh.observedAt.UTC().Format(time.RFC3339Nano),
	}, watermark, nil
}

func evaluateFiniteQuery(ctx context.Context, snapshot *sourceReadSnapshot, plan *query.FinitePlan, schema *resourcecatalog.Schema, target *finiteQueryTarget, out *FiniteQueryResult) error {
	window := plan.NewWindow()
	policy := resourcecatalog.DefaultPolicy()
	remaining := maxFiniteScanBytes
	if err := snapshot.rangeMembers(ctx, func(member sourceReadMember) error {
		if member.stale {
			return resourcev2.NewError("RESET_REQUIRED", "The query snapshot contains stale records.")
		}
		if member.member.bodyOutput > maxFiniteJSONBytes || member.member.bodyOutput > remaining {
			return resourcev2.NewError("RESOURCE_LIMIT", "Query source exceeds the document or scan byte limit.")
		}
		remaining -= member.member.bodyOutput
		row, materializeErr := snapshot.materialize(member)
		if materializeErr != nil {
			return materializeErr
		}
		source := row.observation.Record
		// A query reads the body alone: the plugin's derived facts are not evaluated.
		record := resourcev2.Record{Reference: source.Reference, Body: source.Body, Representation: source.Representation,
			Coverage: source.Coverage, SourceRevision: source.SourceRevision, Derived: nil}
		if admissionErr := admitFiniteQueryDocument(ctx, schema, record, policy); admissionErr != nil {
			return admissionErr
		}
		if addErr := window.Add(ctx, row.addressKey, record); addErr != nil {
			return resourcev2.NewError(sourceReadFailureCode(addErr), "A source record could not be evaluated.")
		}
		return nil
	}); err != nil {
		return err
	}
	return fillFiniteQueryWindow(ctx, snapshot.interest, window, target, schema.SchemaRevision, out)
}

func admitFiniteQueryDocument(ctx context.Context, schema *resourcecatalog.Schema, record resourcev2.Record, policy resourcecatalog.Policy) error {
	nodes := maxFiniteDocumentNodes
	if !finiteDocumentWithinLimits(record.Body, 0, &nodes) {
		return resourcev2.NewError("RESOURCE_LIMIT", "Query source exceeds the document depth or value limit.")
	}
	admission, err := resourcecatalog.Admit(ctx, schema, record.Body, record.Coverage, policy)
	if err != nil {
		return resourcev2.NewError(sourceReadFailureCode(err), "A source record failed full schema admission.")
	}
	if admission.Validation != resourcecatalog.ValidationFull || len(admission.Unvalidated) != 0 || len(admission.UnavailablePaths) != 0 || record.Coverage.Kind != readCoverageComplete {
		return resourcev2.NewError("UNSUPPORTED", "A source record cannot be fully validated with complete body coverage.")
	}
	return nil
}

func fillFiniteQueryWindow(ctx context.Context, interest *sourceInterest, window *query.FiniteWindow, target *finiteQueryTarget, schemaRevision string, out *FiniteQueryResult) error {
	result, err := window.Result(ctx)
	if err != nil {
		return err
	}
	out.Count = resourcev2.Count{Kind: "exact", Value: new(strconv.FormatUint(result.Count, 10))}
	out.Truncated = result.Count > uint64(len(result.Rows))
	out.Facet = result.Facet
	out.Rows = make([]FiniteQueryRow, 0, len(result.Rows))
	for _, row := range result.Rows {
		key, keyErr := rowMembershipKey(interest.readAdmission.generation.generationID, interest.owner, target.targetID, interest.target, row.AddressKey, row.Reference.Incarnation)
		if keyErr != nil {
			return keyErr
		}
		out.Rows = append(out.Rows, FiniteQueryRow{
			Key: key, TargetID: target.targetID, Reference: row.Reference, Representation: target.representation,
			SchemaRevision: schemaRevision, SourceRevision: row.SourceRevision, Values: row.Values,
		})
	}
	return checkFiniteQueryResultSize(out)
}

func checkFiniteQueryResultSize(out *FiniteQueryResult) error {
	estimate, ok := sourceViewSize(*out, maxFiniteResultScratch)
	if !ok {
		return resourcev2.NewError("RESOURCE_LIMIT", "Query result exceeds the byte limit.")
	}
	if estimate <= maxFiniteJSONBytes {
		return nil
	}
	// The preflight is an upper bound, not the wire size. Only encode when
	// needed, with scratch bounded before encoding/json allocates.
	encoded, err := json.Marshal(out)
	if err != nil {
		return err
	}
	if len(encoded) > maxFiniteJSONBytes {
		return resourcev2.NewError("RESOURCE_LIMIT", "Query result exceeds the byte limit.")
	}
	return nil
}

func finiteDocumentWithinLimits(value resourcev2.Value, depth int, nodes *int) bool {
	if depth > maxFiniteDocumentDepth || *nodes == 0 {
		return false
	}
	*nodes--
	for _, child := range value.List {
		if !finiteDocumentWithinLimits(child, depth+1, nodes) {
			return false
		}
	}
	for _, child := range value.Map {
		if !finiteDocumentWithinLimits(child, depth+1, nodes) {
			return false
		}
	}
	return true
}

// Recheck source and schema together after current catalog and grant admission.
// No provider or policy callback runs under the publication fence.
func (c *controller) checkFiniteQueryDelivery(ctx context.Context, interest *sourceInterest, watermark sourceReadWatermark, catalogRevision string, schemaTarget schemaTargetAdmission, schemaObservation string) error {
	s := interest.session
	s.mu.Lock()
	defer s.mu.Unlock()
	c.sources.mu.Lock()
	defer c.sources.mu.Unlock()
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	if err := interest.readAdmissionLocked(); err != nil {
		return err
	}
	if s.readFailureCode != "" {
		return sourceReadFailure(s.readFailureCode)
	}
	binding, ok := s.ctx.Value(sourceBindingKey{}).(sourceBinding)
	if !ok || binding.CatalogRevision != catalogRevision ||
		(watermark.epoch != "" && (s.status.State != sourceStateFinished || s.readWatermarkLocked() != watermark)) {
		return errSourceReadResetRequired
	}
	return c.checkSchemaDeliveryLocked(ctx, s.pluginID, s.pluginGeneration, interest.target.Route, schemaTarget, schemaObservation)
}
