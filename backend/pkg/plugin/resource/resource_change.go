package resource

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/extensionread"
	"github.com/omniviewdev/omniview/backend/pkg/transportjson"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	maxResourceChangeBytes = 2 << 20
	resourceChangeTTL      = 2 * time.Minute
	resourceChangeTimeout  = 30 * time.Second
	resourceApplyOperation = "resource.Apply"
)

type resourceChangeReviewRequest struct {
	Reserve string               `json:"reserve,omitempty"`
	Prepare *resourceChangeInput `json:"prepare,omitempty"`
	Discard string               `json:"discard,omitempty"`
}

type resourceChangeInput struct {
	ReviewID         string                    `json:"reviewId"`
	Root             ExtensionRootProof        `json:"root"`
	ExpectedRevision string                    `json:"expectedRevision"`
	Representation   resourcev2.Representation `json:"representation"`
	Input            resourcev2.Value          `json:"input"`
}

type preparedResourceChange struct {
	review          *resourceChangeReview
	before, preview resourcev2.Value
}

// ReviewResourceChange requests trusted native review or discards one window's pending work.
// The renderer receives only the outcome, never the preview or an approval capability.
func (s *ServiceWrapper) ReviewResourceChange(ctx context.Context, encoded string) error {
	if !NativeResourceChangeReviewAvailable {
		return publicResourceChangeError(resourcev2.NewError("UNSUPPORTED", "Native resource review is unavailable."))
	}
	window, _ := ctx.Value(application.WindowKey).(*application.WebviewWindow)
	if window == nil {
		return publicResourceChangeError(unavailableResourceChange())
	}
	if len(encoded) > maxResourceChangeBytes {
		return publicResourceChangeError(resourcev2.NewError("RESOURCE_LIMIT", ""))
	}
	var request resourceChangeReviewRequest
	if err := transportjson.Decode(encoded, &request); err != nil {
		return publicResourceChangeError(err)
	}
	return publicResourceChangeError(s.Ctrl.reviewResourceChange(s.realmContext(ctx), request))
}

var errResourceChangeUnknown = errors.New("resource change outcome unknown")

func publicResourceChangeError(err error) error {
	if err == nil {
		return nil
	}
	if err == errResourceChangeUnknown {
		out := apperror.New(apperror.TypeResourceProvider, 502, "Apply outcome unknown", "Refresh the resource before taking further action. The change may have been applied.")
		out.Code = "OUTCOME_UNKNOWN"
		return out
	}
	// Even an otherwise public provider sentence could quote the draft or an admission value.
	code := apperror.ForResource(err, "").Code
	public := apperror.ForResource(resourcev2.NewError(code, ""), "")
	if code == "CANCELLED" {
		// Unlike renderer bridge aborts, this is a definite pre-dispatch cancellation.
		public.Code = "REVIEW_CANCELLED"
	}
	return public
}

func validResourceChangeID(s string) bool {
	if len(s) != 36 {
		return false
	}
	id, err := uuid.Parse(s)
	return err == nil && id.Version() == 4 && id.Variant() == uuid.RFC4122 && id.String() == s
}

func (c *controller) resourceChangeWindow(ctx context.Context) (string, error) {
	admitted, err := c.boundary.Admit(ctx, "resource.ReviewResourceChange", invocation.Target{})
	if err != nil {
		return "", err
	}
	request, _ := invocation.FromContext(admitted)
	if request.Principal().Origin() != invocation.TrustedUI {
		return "", resourcev2.NewError("FORBIDDEN", "A host window is required.")
	}
	return request.Principal().Owner(), nil
}

func (c *controller) reviewResourceChange(ctx context.Context, request resourceChangeReviewRequest) error {
	// Reserve must have acknowledged before the renderer sends a draft. A late
	// prepare cannot resurrect an ID that an earlier discard already removed.
	if request.Prepare == nil && request.Reserve == "" && request.Discard == "" ||
		request.Prepare != nil && (request.Reserve != "" || request.Discard != "") ||
		request.Reserve != "" && request.Discard != "" {
		return resourcev2.NewError("INVALID_REQUEST", "Specify exactly one review operation.")
	}
	if input := request.Prepare; input != nil {
		prepared, err := c.prepareResourceChange(ctx, input)
		if err != nil {
			return err
		}
		review := prepared.review
		defer c.changes.finish(review.owner, review)
		return c.resourceChangePrompt(ctx, prepared, func() error {
			if err := review.lifetime.Err(); err != nil {
				return err
			}
			return c.confirmResourceChange(ctx, review)
		})
	}
	id := request.Discard
	if request.Reserve != "" {
		id = request.Reserve
	}
	if !validResourceChangeID(id) {
		return unavailableResourceChange()
	}
	owner, err := c.resourceChangeWindow(ctx)
	if err != nil {
		return err
	}
	if request.Reserve != "" {
		return c.changes.reserve(owner, id)
	}
	c.changes.discard(owner, id)
	return nil
}

func (c *controller) prepareResourceChange(ctx context.Context, input *resourceChangeInput) (_ *preparedResourceChange, retErr error) {
	if !validResourceChangeID(input.ReviewID) {
		return nil, resourcev2.NewError("INVALID_REQUEST", "Invalid review identity.")
	}
	owner, err := c.resourceChangeWindow(ctx)
	if err != nil {
		return nil, err
	}
	review, err := c.changes.start(owner, input.ReviewID)
	if err != nil {
		return nil, err
	}
	defer func() {
		if retErr != nil {
			c.changes.finish(owner, review)
		}
	}()
	proof := input.Root
	member, err := c.extensionRootMember(ctx, proof, nil)
	if err != nil {
		return nil, err
	}
	header := member.header
	// Core Secrets are projection-only, even if a provider misstates coverage.
	if header.coverage.Kind != "complete" || header.reference.Address.Type == "k8s:/secrets" || member.catalogRevision == "" {
		return nil, unavailableResourceChange()
	}
	if header.sourceRevision == nil || *header.sourceRevision != input.ExpectedRevision || header.representation != input.Representation {
		return nil, resourcev2.NewError("CONFLICT", "The draft baseline is no longer current.")
	}
	proof.Reference = header.reference
	plan := resourceChangePlan{proof: proof, member: member, request: resourcev2.ApplyRequest{
		Mode: resourcev2.ApplyPreview, Route: member.route, Reference: copySourceReference(header.reference),
		ExpectedRevision: input.ExpectedRevision, Representation: header.representation, Input: input.Input,
	}}
	if err := resourcev2.ValidateApplyRequest(plan.request); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, resourceChangeTimeout)
	defer cancel()
	stopReview := context.AfterFunc(review.lifetime, cancel)
	defer stopReview()
	watch := &extensionRootWatch{kind: extensionRootReview, lifetime: review.lifetime, cancel: review.cancel}
	if _, err := c.lookupExtensionRoot(ctx, proof, &member, watch, nil); err != nil {
		return nil, err
	}
	context.AfterFunc(review.lifetime, func() {
		c.changes.finish(owner, review)
		watch.detach()
	})

	ctx, operation, cleanup, err := c.admitResourceApply(ctx, &plan)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	if _, err := c.readApplyBaseline(ctx, &plan, operation.target); err != nil {
		return nil, err
	}
	ctx, err = c.boundary.Reauthorize(ctx, operation.target)
	if err != nil {
		return nil, err
	}
	if _, err := c.extensionRootMember(ctx, proof, &member); err != nil {
		return nil, err
	}
	prediction, err := operation.provider.Apply(ctx, plan.request)
	if err != nil {
		return nil, err
	}
	if err := resourcev2.ValidateOperationResult(plan.request, prediction, operation.descriptor); err != nil {
		return nil, err
	}
	if err := boundResourceChangeRecord(prediction.Record); err != nil {
		return nil, err
	}
	// Deliver the prediction only while the exact baseline is still independently readable.
	before, err := c.readApplyBaseline(ctx, &plan, operation.target)
	if err != nil {
		return nil, err
	}
	ctx, err = c.boundary.Reauthorize(ctx, operation.target)
	if err != nil {
		return nil, err
	}

	plan.request.Mode = resourcev2.ApplyCommit
	plan.request.IntentDigest = prediction.IntentDigest
	_, err = c.lookupExtensionRoot(ctx, proof, &member, nil, func() error {
		return c.changes.publish(ctx, review, &plan)
	})
	if err != nil {
		return nil, err
	}
	return &preparedResourceChange{review: review, before: before, preview: prediction.Record.Body}, nil
}

// Only the native approval path reaches this method, never a renderer binding.
func (c *controller) confirmResourceChange(ctx context.Context, review *resourceChangeReview) error {
	if !review.plan.member.window.OwnedBy(ctx) {
		return unavailableResourceChange()
	}
	if !c.changes.claim(review) {
		return unavailableResourceChange()
	}
	defer c.changes.finish(review.owner, review)
	plan := review.plan
	ctx, cancel := context.WithTimeout(ctx, resourceChangeTimeout)
	defer cancel()
	stopReview := context.AfterFunc(review.lifetime, cancel)
	defer stopReview()
	if _, err := c.extensionRootMember(ctx, plan.proof, &plan.member); err != nil {
		return err
	}
	ctx, operation, cleanup, err := c.admitResourceApply(ctx, plan)
	if err != nil {
		return err
	}
	defer cleanup()
	if _, err := c.readApplyBaseline(ctx, plan, operation.target); err != nil {
		return err
	}
	ctx, err = c.boundary.Reauthorize(ctx, operation.target)
	if err != nil {
		return err
	}
	_, err = c.lookupExtensionRoot(ctx, plan.proof, &plan.member, nil, func() error {
		return c.changes.consume(ctx, review, stopReview)
	})
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// The provider call is the ambiguity boundary. Do not retry. Its own successful write may retire the old row.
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
		// Only a definite rejection can prove that dispatch did not write. Transport and server failures cannot.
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

func (c *controller) readApplyBaseline(ctx context.Context, plan *resourceChangePlan, target invocation.Target) (resourcev2.Value, error) {
	var empty resourcev2.Value
	req := plan.request
	fresh, err := c.getExpected(extensionread.WithReplyLimit(ctx, maxResourceChangeBytes), plan.proof.Owner, HostGetRequest{
		TargetID: plan.member.targetID, Request: resourcev2.GetRequest{
			Route: req.Route, Reference: copySourceReference(req.Reference), Representation: req.Representation.ID,
		},
	}, &plan.member.admission)
	if err != nil {
		return empty, err
	}
	record := fresh.Record
	if fresh.Key != plan.proof.RowKey || !exactRootReference(record.Reference, req.Reference) || record.Representation != req.Representation ||
		record.SourceRevision == nil || *record.SourceRevision != req.ExpectedRevision {
		return empty, resourcev2.NewError("CONFLICT", "The draft baseline is no longer current.")
	}
	if record.Coverage.Kind != "complete" {
		return empty, unavailableResourceChange()
	}
	if err := boundResourceChangeRecord(record); err != nil {
		return empty, err
	}
	target.Action = ""
	if _, err := c.admit(ctx, "resource.Get", target); err != nil {
		return empty, err
	}
	return record.Body, nil
}

func boundResourceChangeRecord(record resourcev2.Record) error {
	size, err := resourcev2.RecordWireSize(record)
	if err != nil {
		return err
	}
	if size > maxResourceChangeBytes {
		return resourcev2.NewError("RESOURCE_LIMIT", "The manifest exceeds the review limit.")
	}
	return nil
}

func unavailableResourceChange() error {
	return resourcev2.NewError("UNAVAILABLE", "No current resource change review is available.")
}

// One reservation per native window, including an in-flight dry-run or confirmation preflight.
// The registry lock is a leaf: cancellation hooks perform cleanup outside it.
type resourceChangeReviews struct {
	mu      sync.Mutex
	windows map[string]*resourceChangeReview
	now     func() time.Time
}

type resourceChangeReview struct {
	id         string
	owner      string
	lifetime   context.Context
	cancel     context.CancelFunc
	plan       *resourceChangePlan // immutable after publication
	expires    time.Time
	timer      *time.Timer
	preparing  bool
	confirming bool
}

type resourceChangePlan struct {
	proof   ExtensionRootProof
	member  extensionRootMember
	request resourcev2.ApplyRequest
}

func (r *resourceChangeReviews) reserve(owner, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if current := r.windows[owner]; current != nil {
		if current.id == id {
			return unavailableResourceChange()
		}
		r.dropLocked(owner, current)
	}
	if r.windows == nil {
		r.windows = make(map[string]*resourceChangeReview)
	}
	lifetime, cancel := context.WithCancel(context.Background())
	review := &resourceChangeReview{id: id, owner: owner, lifetime: lifetime, cancel: cancel, expires: r.now().Add(resourceChangeTimeout)}
	r.windows[owner] = review
	review.timer = time.AfterFunc(resourceChangeTimeout, func() { r.finish(owner, review) })
	return nil
}

func (r *resourceChangeReviews) start(owner, id string) (*resourceChangeReview, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	review := r.windows[owner]
	if review == nil || review.id != id || review.preparing || !r.currentLocked(review) {
		return nil, context.Canceled
	}
	review.preparing = true
	return review, nil
}

func (r *resourceChangeReviews) publish(ctx context.Context, review *resourceChangeReview, plan *resourceChangePlan) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.windows[review.owner] != review || !r.currentLocked(review) || ctx.Err() != nil || !review.timer.Stop() {
		return unavailableResourceChange()
	}
	review.plan = plan
	review.expires = r.now().Add(resourceChangeTTL)
	review.timer = time.AfterFunc(resourceChangeTTL, review.cancel)
	return nil
}

func (r *resourceChangeReviews) claim(review *resourceChangeReview) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.windows[review.owner] != review || review.plan == nil || review.confirming {
		return false
	}
	if !r.currentLocked(review) {
		r.dropLocked(review.owner, review)
		return false
	}
	review.confirming = true
	return true
}

func (r *resourceChangeReviews) consume(ctx context.Context, review *resourceChangeReview, stopReview func() bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.windows[review.owner] != review || !r.currentLocked(review) || ctx.Err() != nil || !stopReview() {
		return unavailableResourceChange()
	}
	// Detach review cancellation at dispatch; cancellation thereafter cannot re-arm approval.
	r.dropLocked(review.owner, review)
	return nil
}

func (r *resourceChangeReviews) currentLocked(review *resourceChangeReview) bool {
	return review.lifetime.Err() == nil && r.now().Before(review.expires)
}

func (r *resourceChangeReviews) discard(owner, id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if review := r.windows[owner]; review != nil && review.id == id {
		r.dropLocked(owner, review)
	}
}

func (r *resourceChangeReviews) finish(owner string, review *resourceChangeReview) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.windows[owner] == review {
		r.dropLocked(owner, review)
	}
}

func (r *resourceChangeReviews) retireOwner(owner string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if review := r.windows[owner]; review != nil {
		r.dropLocked(owner, review)
	}
}

func (r *resourceChangeReviews) clear() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for owner, review := range r.windows {
		r.dropLocked(owner, review)
	}
}

func (r *resourceChangeReviews) dropLocked(owner string, review *resourceChangeReview) {
	delete(r.windows, owner)
	if review.timer != nil {
		review.timer.Stop()
	}
	review.cancel()
}
