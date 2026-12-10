package resource

import (
	"context"
	"errors"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/extensionread"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	maxResourceChangeBytes = 2 << 20
	resourceChangeTimeout  = 30 * time.Second
	resourceApplyOperation = "resource.Apply"
)

type resourceChangePlan struct {
	proof   ExtensionRootProof
	member  extensionRootMember
	request resourcev2.ApplyRequest
}

var errResourceChangeUnknown = errors.New("resource change outcome unknown")
var errResourceEditorReadDenied = errors.New("private manifest baseline is no longer readable")
var errResourceEditorBaselineChanged = errors.New("the exact readable manifest baseline has changed")
var errResourceEditorLayoutUnsupported = errors.New("the native inline editor cannot occupy this layout")

func publicResourceChangeError(err error) error {
	if err == nil {
		return nil
	}
	if err == errResourceChangeUnknown {
		out := apperror.New(apperror.TypeResourceProvider, 502, "Apply outcome unknown", "Refresh the resource before taking further action. The change may have been applied.")
		out.Code = "OUTCOME_UNKNOWN"
		return out
	}
	if err == errResourceEditorLayoutUnsupported {
		out := apperror.ForResource(resourcev2.NewError("UNSUPPORTED", ""), "")
		out.Code = "LAYOUT_UNSUPPORTED"
		return out
	}
	// Even an otherwise public provider sentence could quote private values.
	code := apperror.ForResource(err, "").Code
	return apperror.ForResource(resourcev2.NewError(code, ""), "")
}

func unavailableResourceChange() error {
	return resourcev2.NewError("UNAVAILABLE", "No current protected manifest editor is available.")
}

// The renderer supplies a source receipt, never an Apply target or baseline.
func (c *controller) resourceEditorPlan(ctx context.Context, proof ExtensionRootProof, watch *extensionRootWatch) (resourceChangePlan, error) {
	member, err := c.lookupExtensionRoot(ctx, proof, nil, watch, nil)
	if err != nil {
		return resourceChangePlan{}, err
	}
	header := member.header
	// Secrets and incomplete projections never enter the private webview.
	if header.coverage.Kind != "complete" || header.reference.Address.Type == "k8s:/secrets" ||
		member.catalogRevision == "" || header.sourceRevision == nil || *header.sourceRevision == "" {
		return resourceChangePlan{}, unavailableResourceChange()
	}
	proof.Reference = header.reference
	return resourceChangePlan{proof: proof, member: member, request: resourcev2.ApplyRequest{
		Mode: resourcev2.ApplyPreview, Route: member.route, Reference: copySourceReference(header.reference),
		ExpectedRevision: *header.sourceRevision, Representation: header.representation,
	}}, nil
}

func (c *controller) previewResourceChange(ctx context.Context, bound *resourceChangePlan, baseline, draft resourcev2.Value) (resourceChangePlan, resourcev2.Value, error) {
	var empty resourcev2.Value
	plan := *bound
	plan.request.Input = draft
	if err := resourcev2.ValidateApplyRequest(plan.request); err != nil {
		return plan, empty, err
	}
	if _, err := c.extensionRootMember(ctx, plan.proof, &plan.member); err != nil {
		return plan, empty, err
	}
	ctx, operation, cleanup, err := c.admitResourceApply(ctx, &plan)
	if err != nil {
		return plan, empty, err
	}
	defer cleanup()
	if err := c.recheckApplyBaseline(ctx, &plan, baseline); err != nil {
		return plan, empty, err
	}
	ctx, err = c.boundary.Reauthorize(ctx, operation.target)
	if err != nil {
		return plan, empty, err
	}
	if _, err := c.extensionRootMember(ctx, plan.proof, &plan.member); err != nil {
		return plan, empty, err
	}
	prediction, err := operation.provider.Apply(ctx, plan.request)
	if err != nil {
		return plan, empty, err
	}
	if err := resourcev2.ValidateOperationResult(plan.request, prediction, operation.descriptor); err != nil {
		return plan, empty, err
	}
	if err := boundResourceChangeRecord(prediction.Record); err != nil {
		return plan, empty, err
	}
	if err := resourceEditorProjection(ctx, prediction.Record.Body); err != nil {
		return plan, empty, err
	}
	// Publish the prediction only while the independently readable baseline is exact.
	if err := c.recheckApplyBaseline(ctx, &plan, baseline); err != nil {
		return plan, empty, err
	}
	if _, err := c.boundary.Reauthorize(ctx, operation.target); err != nil {
		return plan, empty, err
	}
	plan.request.Mode = resourcev2.ApplyCommit
	plan.request.IntentDigest = prediction.IntentDigest
	return plan, prediction.Record.Body, nil
}

// fence consumes one visible private activation under the current policy and
// source locks. It must not perform provider I/O or enter the native UI thread.
func (c *controller) commitResourceChange(ctx context.Context, plan *resourceChangePlan, baseline resourcev2.Value, fence func(context.Context) error) error {
	if !plan.member.window.OwnedBy(ctx) || plan.request.Mode != resourcev2.ApplyCommit {
		return unavailableResourceChange()
	}
	if err := resourcev2.ValidateApplyRequest(plan.request); err != nil {
		return err
	}
	if _, err := c.extensionRootMember(ctx, plan.proof, &plan.member); err != nil {
		return err
	}
	ctx, operation, cleanup, err := c.admitResourceApply(ctx, plan)
	if err != nil {
		return err
	}
	defer cleanup()
	if err := c.recheckApplyBaseline(ctx, plan, baseline); err != nil {
		return err
	}
	ctx, err = c.boundary.Reauthorize(ctx, operation.target)
	if err != nil {
		return err
	}
	if err := fence(ctx); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// The provider call is the ambiguity boundary. Never retry. A successful
	// write can retire the source member before its acknowledgement arrives.
	result, err := operation.provider.Apply(ctx, plan.request)
	if err == nil && resourcev2.ValidateOperationResult(plan.request, result, operation.descriptor) != nil {
		return errResourceChangeUnknown
	}
	c.pluginsMu.RLock()
	generation := plan.member.admission.generation
	current := generation.ctx.Err() == nil && c.currentGenerationLocked(ctx, plan.proof.Owner, generation) == nil &&
		c.referenceCurrentLocked(plan.proof.Owner, plan.request.Route, plan.request.Reference)
	c.pluginsMu.RUnlock()
	if !current {
		return errResourceChangeUnknown
	}
	if err != nil {
		switch resourcev2.ErrorCode(err) {
		case "CONFLICT", "ALREADY_EXISTS", "FORBIDDEN", "PERMISSION_DENIED", "UNAUTHORIZED", "NOT_FOUND", "INVALID_REQUEST", "INVALID_INPUT", "UNSUPPORTED", "RESOURCE_LIMIT":
			return err
		default:
			return errResourceChangeUnknown
		}
	}
	return nil
}

type admittedResourceApply struct {
	provider   resourcev2.Applier
	descriptor resourcev2.ResourceType
	target     invocation.Target
}

func (c *controller) admitResourceApply(ctx context.Context, plan *resourceChangePlan) (context.Context, admittedResourceApply, func(), error) {
	var out admittedResourceApply
	plugin, req := plan.proof.Owner, plan.request
	target := referenceTarget(plugin, req.Route, req.Reference)
	target.Action = string(resourcev2.OperationApply)
	ctx, err := c.admit(ctx, resourceApplyOperation, target)
	if err != nil {
		return ctx, out, nil, err
	}
	ctx = resourcev2.WithCatalogRevisionForRoute(ctx, req.Reference.Address.Provider, req.Route, plan.member.catalogRevision)
	provider, generation, ctx, cleanup, err := c.operationGenerationExpected(ctx, plugin, req.Route, &plan.member.admission)
	if err != nil {
		return ctx, out, nil, err
	}
	fail := func(err error) (context.Context, admittedResourceApply, func(), error) {
		cleanup()
		return ctx, admittedResourceApply{}, nil, err
	}
	applier, ok := provider.(resourcev2.Applier)
	if !ok {
		return fail(resourcev2.NewError("UNSUPPORTED", "Apply is not supported."))
	}
	features, err := c.providerFeatures(ctx, plugin, provider)
	if err != nil {
		return fail(err)
	}
	if !features.Has(resourcev2.FeatureApply) {
		return fail(resourcev2.NewError("UNSUPPORTED", "Apply is not negotiated."))
	}
	ctx, descriptor, err := c.admitOperationCatalog(ctx, plugin, provider, generation, req.Route, req.Reference.Address.Authority, req.Reference.Address.Provider, req)
	if err != nil {
		return fail(err)
	}
	if descriptor.ModelRepresentation == req.Representation.ID {
		return fail(resourcev2.NewError("UNSUPPORTED", "Apply requires a native editable representation."))
	}
	exact, err := exactReadTarget(resourcev2.GetRequest{Route: req.Route, Reference: req.Reference, Representation: req.Representation.ID}, descriptor)
	if err != nil {
		return fail(err)
	}
	target = referenceQueryTarget(plugin, exact, req.Reference)
	target.Action = string(resourcev2.OperationApply)
	ctx, err = c.boundary.Reauthorize(ctx, target)
	if err != nil {
		return fail(err)
	}
	return ctx, admittedResourceApply{provider: applier, descriptor: descriptor, target: target}, cleanup, nil
}

func (c *controller) readApplyBaseline(ctx context.Context, plan *resourceChangePlan) (resourcev2.Value, error) {
	var empty resourcev2.Value
	req := plan.request
	// The surrounding Apply admission already qualifies the route. Adding a
	// second qualified pin would make the independent Get ambiguous.
	ctx = resourcev2.WithCatalogRevision(ctx, plan.member.catalogRevision)
	fresh, err := c.getExpected(extensionread.WithReplyLimit(ctx, maxResourceChangeBytes), plan.proof.Owner, HostGetRequest{
		TargetID: plan.member.targetID, Request: resourcev2.GetRequest{
			Route: req.Route, Reference: req.Reference, Representation: req.Representation.ID,
		},
	}, &plan.member.admission)
	if err != nil {
		switch apperror.ForResource(err, "").Code {
		case "FORBIDDEN", "PERMISSION_DENIED", "UNAUTHORIZED":
			return empty, errors.Join(err, errResourceEditorReadDenied)
		}
		return empty, err
	}
	record := fresh.Record
	if record.Coverage.Kind != "complete" {
		return empty, errors.Join(resourcev2.NewError("FORBIDDEN", "The full manifest is no longer readable."), errResourceEditorReadDenied)
	}
	if fresh.Key != plan.proof.RowKey || !exactRootReference(record.Reference, req.Reference) || record.Representation != req.Representation ||
		record.SourceRevision == nil || *record.SourceRevision != req.ExpectedRevision {
		return empty, errors.Join(resourcev2.NewError("CONFLICT", "The draft baseline is no longer current."), errResourceEditorBaselineChanged)
	}
	if err := boundResourceChangeRecord(record); err != nil {
		return empty, err
	}
	if err := resourceEditorProjection(ctx, record.Body); err != nil {
		if resourcev2.ErrorCode(err) == "UNSUPPORTED" {
			return empty, errors.Join(resourcev2.NewError("FORBIDDEN", "The manifest contains protected data."), errResourceEditorReadDenied)
		}
		return empty, err
	}
	return record.Body, nil
}

func (c *controller) recheckApplyBaseline(ctx context.Context, plan *resourceChangePlan, expected resourcev2.Value) error {
	got, err := c.readApplyBaseline(ctx, plan)
	if err != nil {
		return err
	}
	walk := resourceReviewWalk{ctx: ctx}
	same, err := walk.sameValue(expected, got)
	if err != nil {
		return err
	}
	if !same {
		return errors.Join(resourcev2.NewError("CONFLICT", "The manifest no longer matches the editor snapshot."), errResourceEditorBaselineChanged)
	}
	return nil
}

func boundResourceChangeRecord(record resourcev2.Record) error {
	if record.Coverage.Kind != "complete" {
		return unavailableResourceChange()
	}
	size, err := resourcev2.RecordWireSize(record)
	if err != nil {
		return err
	}
	if size > maxResourceChangeBytes {
		return errResourceReviewLimit
	}
	return nil
}
