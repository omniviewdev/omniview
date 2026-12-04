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
	Rows      []FiniteQueryRow  `json:"rows"`
	Count     resourcev2.Count  `json:"count"`
	Truncated bool              `json:"truncated"`
	Source    FiniteQuerySource `json:"source"`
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

// QueryOnce executes the strict, single-target local QuerySpec subset. It uses
// snapshot-only enumeration and never pushes a predicate or result window down.
func (c *controller) QueryOnce(ctx context.Context, pluginID string, encoded string) (out FiniteQueryResult, retErr error) {
	ctx, cancel := context.WithTimeout(ctx, finiteQueryDeadline)
	defer cancel()
	ctx, end := h3StartOperation(ctx, finiteQueryOperation)
	defer end(&retErr)
	if err := ctx.Err(); err != nil {
		return out, apperror.ForResource(err, "")
	}
	if len(encoded) > maxFiniteJSONBytes {
		return out, apperror.ForResource(resourcev2.NewError("RESOURCE_LIMIT", "Query request exceeds the byte limit."), "")
	}
	admitted := false
	defer func() {
		if admitted {
			finishResource(ctx, &retErr)
		}
		if retErr != nil {
			out = FiniteQueryResult{}
		}
	}()
	if c.finite.activeQueries.Add(1) > maxFiniteQueries {
		c.finite.activeQueries.Add(-1)
		return out, apperror.ForResource(resourcev2.NewError("RESOURCE_LIMIT", "Too many active finite queries."), "")
	}
	var interest *sourceInterest
	defer func() {
		if interest != nil {
			closing := c.sources.detachInterests([]*sourceInterest{interest})
			if len(closing) != 0 {
				// Do not wait on native teardown after the delivery fence.
				// The closing query still occupies its concurrency slot.
				go func() {
					defer c.finite.activeQueries.Add(-1)
					c.sources.closeSessions(closing)
				}()
				return
			}
		}
		c.finite.activeQueries.Add(-1)
	}()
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
	ctx, err = c.admitFiniteTarget(ctx, requested)
	if err != nil {
		return out, err
	}
	admitted = true
	if spec.Delivery.Mode != "once" || spec.Delivery.After != nil || (spec.Delivery.AllowPartial != nil && *spec.Delivery.AllowPartial) {
		return out, resourcev2.NewError("UNSUPPORTED", "Only the first exact finite window is supported.")
	}
	if err := validateTargetLabel(selection.TargetID); err != nil {
		return out, err
	}

	admission, catalog, err := c.routeCatalog(ctx, pluginID, target.Route)
	if err != nil {
		return out, err
	}
	if catalog.Provider != target.Provider {
		return out, resourcev2.NewError("INVALID_REQUEST", "Query provider is not bound to this route.")
	}
	typeIndex := slices.IndexFunc(catalog.Types, func(typ resourcev2.ResourceType) bool { return typ.Type == target.Type })
	if typeIndex < 0 {
		return out, resourcev2.NewError("NOT_FOUND", "Query type is not in the route catalog.")
	}
	descriptor := catalog.Types[typeIndex]
	target.Scope, err = normalizeQueryScope(descriptor, target.Scope)
	if err != nil {
		return out, err
	}
	effective := readTarget(pluginID, target)
	if effective.Scope["query-scope"] != requested.Scope["query-scope"] {
		if ctx, err = c.admitFiniteTarget(ctx, effective); err != nil {
			return out, err
		}
	}
	representationIndex := slices.IndexFunc(descriptor.Representations, func(representation resourcev2.Representation) bool {
		return representation.ID == selection.Representation.ID && representation.Revision == selection.Representation.Revision
	})
	if representationIndex < 0 {
		return out, resourcev2.NewError("RESET_REQUIRED", "Query representation is no longer current.")
	}
	representation := descriptor.Representations[representationIndex]
	enumerate := resourcev2.EnumerateRequest{Target: target}
	if err := resourcev2.ValidateEnumerateRequest(enumerate); err != nil {
		return out, err
	}
	if _, err := resourcev2.AdmitCatalogOperation(catalog, enumerate); err != nil {
		return out, err
	}

	// Pin exactly the catalog and epoch already admitted. Acquisition may join
	// an existing source, but it cannot retry under a new lifecycle or binding.
	catalogJSON, err := json.Marshal(catalog)
	if err != nil {
		return out, err
	}
	ctx = WithObservation(ctx, Observation{admission: admission, plugin: pluginID, route: target.Route, digest: sha256.Sum256(catalogJSON)})
	if admissionBatchFrom(ctx) != nil {
		ctx = context.WithValue(ctx, admissionBatchContextKey{}, nil)
	}
	request := resourcev2.SchemaRequest{Route: target.Route, Type: target.Type, Target: resourcev2.SchemaTarget{Representation: &representation}}
	schemaGrant := schemaInvocationTarget(pluginID, request)
	if _, err := c.boundary.Admit(ctx, finiteSchemaOperation, schemaGrant); err != nil {
		return out, err
	}
	provider, generation, schemaCtx, cleanup, err := c.operationGenerationExpected(ctx, pluginID, target.Route, &admission)
	if err != nil {
		return out, err
	}
	defer cleanup()
	schemaCtx, schemaTarget, err := c.admitSchemaTarget(schemaCtx, pluginID, provider, generation, request)
	if err != nil {
		return out, err
	}
	if schemaTarget.authority != target.Authority {
		return out, resourcev2.NewError("RESET_REQUIRED", "Query authority is no longer current.")
	}
	resolution, err := schemaTarget.entry.Resolve(schemaCtx, schemaBindingSource(provider), schemaDocumentSource(provider, target.Route))
	if err != nil {
		return out, resourcev2.NewError(sourceReadFailureCode(err), "The query schema could not be admitted.")
	}
	schema := resolution.Schema
	if resolution.Binding.State == "absent" {
		return out, resourcev2.NewError("UNSUPPORTED", "Exact queries require a full validation schema.")
	}
	if schema == nil {
		return out, resourcev2.NewError("UNAVAILABLE", "The query schema is unavailable.")
	}
	if schema.Validation != resourcecatalog.ValidationFull || len(schema.Unvalidated) != 0 {
		return out, resourcev2.NewError("UNSUPPORTED", "Exact queries cannot use reduced schema validation.")
	}
	plan, err := query.CompileFinite(schemaCtx, spec, catalog.Revision+"\x00"+resolution.Observation, schemaTarget.entry, schema)
	if err != nil {
		return out, err
	}
	if _, err := c.boundary.Admit(ctx, finiteSchemaOperation, schemaGrant); err != nil {
		return out, err
	}
	ctx, err = c.admitFiniteTarget(ctx, effective)
	if err != nil {
		return out, err
	}
	interest, err = c.sources.acquire(ctx, pluginID, target, "none")
	if err != nil {
		return out, err
	}
	if err := c.sources.attachReadInterest(interest); err != nil {
		return out, err
	}
	interest.session.mu.Lock()
	binding := interest.session.ctx.Value(sourceBindingKey{}).(sourceBinding)
	interest.session.mu.Unlock()
	if binding.Representation != representation {
		return out, errSourceReadResetRequired
	}
	if binding.CatalogRevision != catalog.Revision {
		// A retained source may have ignored an unrelated support change.
		sourceRequest := resourcev2.SourceOpenRequest{
			Target: target, Mode: resourcev2.SourceModeSnapshot,
			Acquisition: resourcev2.SourceAcquisition{Kind: resourcev2.SourceAcquisitionEnumerate},
			Binding:     resourcev2.RepresentationBinding{Representation: binding.Representation},
		}
		sourceCtx := resourcev2.WithCatalogRevisionForRoute(ctx, target.Provider, target.Route, binding.CatalogRevision)
		if err := resourcev2.CheckSourceCatalog(sourceCtx, catalog, sourceRequest, binding.Descriptor); err != nil {
			return out, err
		}
	}
	watermark, readErr := readFiniteQuerySnapshot(ctx, interest, plan, schema, selection.TargetID, representation, &out)
	// A data-dependent error is a disclosure too. Current grants and a
	// terminal source failure take precedence over it.
	if err := c.checkFiniteGrants(ctx, effective, schemaGrant); err != nil {
		return out, err
	}
	if watermark.epoch != "" {
		_, currentSchema, err := c.admitSchemaTarget(schemaCtx, pluginID, provider, generation, request)
		if grantErr := c.checkFiniteGrants(ctx, effective, schemaGrant); grantErr != nil {
			return out, grantErr
		}
		if err != nil {
			if end := interest.readEnd(); end != nil && !isDenialCode(sourceReadFailureCode(err)) {
				return out, end
			}
			return out, err
		}
		if currentSchema != schemaTarget {
			return out, resourcev2.NewError("RESET_REQUIRED", "Query schema target changed before delivery.")
		}
	}
	if err := c.checkFiniteQueryDelivery(schemaCtx, interest, watermark, binding.CatalogRevision, schemaTarget, resolution.Observation); err != nil {
		return out, err
	}
	return out, readErr
}

func (c *controller) admitFiniteTarget(ctx context.Context, target invocation.Target) (context.Context, error) {
	ctx, err := c.admit(ctx, finiteQueryOperation, target)
	if err != nil {
		return ctx, err
	}
	_, err = c.boundary.Admit(ctx, "resource.Enumerate", target)
	return ctx, err
}

func (c *controller) checkFiniteGrants(ctx context.Context, target, schema invocation.Target) error {
	if _, err := c.admitFiniteTarget(ctx, target); err != nil {
		return err
	}
	_, err := c.boundary.Admit(ctx, finiteSchemaOperation, schema)
	return err
}

func readFiniteQuerySnapshot(ctx context.Context, interest *sourceInterest, plan *query.FinitePlan, schema *resourcecatalog.Schema, targetID string, representation resourcev2.Representation, out *FiniteQueryResult) (sourceReadWatermark, error) {
	changes := interest.changes()
	for {
		var watermark sourceReadWatermark
		err := interest.view(ctx, func(snapshot *sourceReadSnapshot) error {
			if err := snapshot.err(); err != nil {
				return err
			}
			fresh := snapshot.freshness()
			if !fresh.synchronized {
				return nil
			}
			coverage := snapshot.coverage()
			if snapshot.state != sourceStateFinished || fresh.mode != resourcev2.SourceModeSnapshot || coverage.state != readCoverageComplete || coverage.consistency != resourcev2.ConsistencyPointInTime {
				if err := snapshot.err(); err != nil {
					return err
				}
				return resourcev2.NewError("UNSUPPORTED", "Exact queries require a complete point-in-time snapshot.")
			}
			if snapshot.rows > maxFiniteScanRows {
				return resourcev2.NewError("RESOURCE_LIMIT", "Query source exceeds the scan row limit.")
			}
			watermark = snapshot.revision()
			out.Source = FiniteQuerySource{
				Epoch: watermark.epoch, Attempt: coverage.attempt, Revision: strconv.FormatUint(watermark.revision, 10),
				Coverage: coverage.state, Consistency: coverage.consistency, Continuity: coverage.continuity,
				Limitations: coverage.limitations, ObservedAt: fresh.observedAt.UTC().Format(time.RFC3339Nano),
			}
			if out.Source.Limitations == nil {
				out.Source.Limitations = []string{}
			}
			return evaluateFiniteQuery(ctx, snapshot, plan, schema, targetID, representation, out)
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

func evaluateFiniteQuery(ctx context.Context, snapshot *sourceReadSnapshot, plan *query.FinitePlan, schema *resourcecatalog.Schema, targetID string, representation resourcev2.Representation, out *FiniteQueryResult) error {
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
		row, err := snapshot.materialize(member)
		if err != nil {
			return err
		}
		record := resourcev2.Record(row.observation.Record)
		nodes := maxFiniteDocumentNodes
		if !finiteDocumentWithinLimits(record.Body, 0, &nodes) {
			return resourcev2.NewError("RESOURCE_LIMIT", "Query source exceeds the document depth or value limit.")
		}
		admission, err := resourcecatalog.Admit(ctx, schema, record.Body, record.Coverage, policy)
		if err != nil {
			return resourcev2.NewError(sourceReadFailureCode(err), "A source record failed full schema admission.")
		}
		if admission.Validation != resourcecatalog.ValidationFull || len(admission.Unvalidated) != 0 || len(admission.UnavailablePaths) != 0 || record.Coverage.Kind != "complete" {
			return resourcev2.NewError("UNSUPPORTED", "A source record cannot be fully validated with complete body coverage.")
		}
		if err := window.Add(ctx, row.addressKey, record); err != nil {
			return resourcev2.NewError(sourceReadFailureCode(err), "A source record could not be evaluated.")
		}
		return nil
	}); err != nil {
		return err
	}
	rows, count, err := window.Result(ctx)
	if err != nil {
		return err
	}
	out.Count = resourcev2.Count{Kind: "exact", Value: new(strconv.FormatUint(count, 10))}
	out.Truncated = count > uint64(len(rows))
	out.Rows = make([]FiniteQueryRow, 0, len(rows))
	interest := snapshot.interest
	for _, row := range rows {
		key, err := rowMembershipKey(interest.readAdmission.generation.generationID, interest.owner, targetID, interest.target, row.AddressKey, row.Reference.Incarnation)
		if err != nil {
			return err
		}
		out.Rows = append(out.Rows, FiniteQueryRow{
			Key: key, TargetID: targetID, Reference: row.Reference, Representation: representation,
			SchemaRevision: schema.SchemaRevision, SourceRevision: row.SourceRevision, Values: row.Values,
		})
	}
	estimate, ok := sourceViewSize(*out, maxFiniteResultScratch)
	if !ok {
		return resourcev2.NewError("RESOURCE_LIMIT", "Query result exceeds the byte limit.")
	}
	if estimate > maxFiniteJSONBytes {
		// The preflight is an upper bound, not the wire size. Only encode
		// when needed, with scratch bounded before encoding/json allocates.
		encoded, err := json.Marshal(out)
		if err != nil {
			return err
		}
		if len(encoded) > maxFiniteJSONBytes {
			return resourcev2.NewError("RESOURCE_LIMIT", "Query result exceeds the byte limit.")
		}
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
	if (watermark.epoch != "" && (s.status.State != sourceStateFinished || s.readWatermarkLocked() != watermark)) ||
		s.ctx.Value(sourceBindingKey{}).(sourceBinding).CatalogRevision != catalogRevision {
		return errSourceReadResetRequired
	}
	return c.checkSchemaDeliveryLocked(ctx, s.pluginID, s.pluginGeneration, interest.target.Route, schemaTarget, schemaObservation)
}
