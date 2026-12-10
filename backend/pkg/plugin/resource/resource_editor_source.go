package resource

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/omniviewdev/omniview/internal/applypolicy"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

var errResourceEditorAdvanced = errors.New("the same manifest has a newer source revision")

type resourceEditorSnapshot struct {
	id        string
	schemaKey string
	ctx       context.Context
	cancel    context.CancelCauseFunc
	watch     extensionRootWatch
	plan      resourceChangePlan
	baseline  resourcev2.Value
	scope     applypolicy.Scope
	gvr       applypolicy.GVR
}

func (b *resourceEditorSnapshot) receipt() string { return b.plan.proof.ViewGeneration }

func (b *resourceEditorSnapshot) release() {
	b.cancel(nil)
	if b.watch.view != nil {
		b.watch.detach()
	}
}

func (b *resourceEditorSnapshot) sameTarget(other *resourceEditorSnapshot) bool {
	a, z := &b.plan, &other.plan
	return b.watch.view == other.watch.view && a.proof.ViewID == z.proof.ViewID &&
		a.member.targetID == z.member.targetID && a.member.sourceGeneration == z.member.sourceGeneration &&
		a.proof.Owner == z.proof.Owner && a.request.Route == z.request.Route &&
		a.request.Representation == z.request.Representation && a.member.admission == z.member.admission &&
		exactRootReference(a.request.Reference, z.request.Reference)
}

func (s *resourceEditorSession) snapshotCurrentLocked(b *resourceEditorSnapshot) bool {
	return b != nil && s.snapshot == b && !s.readDenied && s.ctx.Err() == nil && b.ctx.Err() == nil
}

func (s *resourceEditorSession) snapshotCurrent(b *resourceEditorSnapshot) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotCurrentLocked(b)
}

func (s *resourceEditorSession) sendSnapshot(b *resourceEditorSnapshot, event map[string]any) bool {
	return s.surface.send(event, func() bool { return s.snapshotCurrent(b) })
}

type resourceEditorPolicyView struct {
	decision applypolicy.Decision
	stamp    string
}

func (p resourceEditorPolicyView) appendTo(event map[string]any) {
	event["requireReview"] = p.decision.RequireReview
	event["policyAvailable"] = p.decision.Editable
	event["directByDefault"] = p.decision.DirectByDefault
	event["rule"] = p.decision.Rule
	event["policyStamp"] = p.stamp
}

func (s *resourceEditorSession) loadSnapshot(ctx context.Context, proof ExtensionRootProof, prior *resourceEditorSnapshot) (_ *resourceEditorSnapshot, _ map[string]any, _ resourceEditorPolicyView, retErr error) {
	var policy resourceEditorPolicyView
	if prior == nil {
		s.root.lifetime, s.root.cancel = s.ctx, s.cancel
	}
	lifetime, cancel := context.WithCancelCause(s.ctx)
	b := &resourceEditorSnapshot{id: uuid.NewString(), ctx: lifetime, cancel: cancel,
		watch: extensionRootWatch{kind: extensionRootReview, lifetime: lifetime, document: &s.root,
			cancel: func() { cancel(nil) }, advance: func() { cancel(errResourceEditorAdvanced) }},
	}
	defer func() {
		if retErr != nil {
			b.release()
		}
	}()
	ctx, finish := context.WithTimeout(ctx, resourceChangeTimeout)
	defer finish()
	stop := context.AfterFunc(lifetime, finish)
	defer stop()
	var err error
	b.plan, err = s.ctrl.resourceEditorPlan(ctx, proof, &b.watch)
	if err != nil {
		return nil, nil, policy, err
	}
	if prior != nil && !b.sameTarget(prior) {
		return nil, nil, policy, unavailableResourceChange()
	}
	if prior != nil && prior.plan.member.catalogRevision == b.plan.member.catalogRevision {
		b.schemaKey = prior.schemaKey
	} else {
		b.schemaKey = uuid.NewString()
	}
	b.baseline, err = s.ctrl.readApplyBaseline(ctx, &b.plan)
	if err != nil {
		return nil, nil, policy, err
	}
	check := b.plan
	check.request.Input = b.baseline
	if err := resourcev2.ValidateApplyRequest(check.request); err != nil {
		return nil, nil, policy, err
	}
	_, operation, cleanup, err := s.ctrl.admitResourceApply(ctx, &check)
	if err != nil {
		return nil, nil, policy, err
	}
	cleanup()
	b.scope, b.gvr = resourceEditorPolicyTarget(&b.plan, operation.descriptor)
	policy = resourceEditorPolicyView{decision: s.ctrl.editors.policyStore().Current(ctx, b.scope, b.gvr), stamp: uuid.NewString()}
	text, err := formatEditorYAML(ctx, b.baseline)
	if err != nil {
		return nil, nil, policy, err
	}
	if _, err := s.ctrl.extensionRootMember(ctx, b.plan.proof, &b.plan.member); err != nil {
		return nil, nil, policy, err
	}
	address := b.plan.request.Reference.Address
	scope := make([]resourcev2.ScopeEntry, 0, len(address.Scope))
	for _, entry := range address.Scope {
		scope = append(scope, resourcev2.ScopeEntry{Dimension: safeReviewText(entry.Dimension), Value: safeReviewText(entry.Value)})
	}
	event := map[string]any{
		"schemaKey": b.schemaKey,
		"event": "session", "text": text, "editable": true, "sourceReceipt": b.receipt(), "snapshotId": b.id,
		"target": resourceEditorTarget{Provider: safeReviewText(address.Provider), Connection: safeReviewText(b.plan.request.Route.Connection),
			Type: safeReviewText(address.Type), Name: safeReviewText(address.ID), Scope: scope,
			APIVersion: safeReviewText(b.baseline.Map["apiVersion"].String)},
	}
	policy.appendTo(event)
	if s.theme == "light" || s.theme == "dark" {
		event["theme"] = s.theme
	}
	return b, event, policy, nil
}

func (s *resourceEditorSession) rebind(ctx context.Context, proof ExtensionRootProof) error {
	s.mu.Lock()
	prior, writing := s.snapshot, s.writing
	if prior == nil || s.rebinding || s.readDenied || s.ctx.Err() != nil ||
		!(context.Cause(prior.ctx) == errResourceEditorAdvanced || prior.ctx.Err() == nil && s.frozen) {
		s.mu.Unlock()
		return unavailableResourceChange()
	}
	// An ordinary request can refresh this exact document, never retarget it.
	if proof.ViewID != prior.plan.proof.ViewID || proof.Owner != prior.plan.proof.Owner || proof.Connection != prior.plan.proof.Connection ||
		!exactRootReference(proof.Reference, prior.plan.request.Reference) {
		s.mu.Unlock()
		return unavailableResourceChange()
	}
	s.rebinding = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.rebinding = false
		s.mu.Unlock()
	}()
	if writing != nil {
		select {
		case <-writing:
		case <-ctx.Done():
			return ctx.Err()
		case <-s.ctx.Done():
			return s.ctx.Err()
		}
	}
	if prior.ctx.Err() == nil {
		// An acknowledged no-op can leave the receipt unchanged. Its old
		// authority still goes away before the independent refresh.
		prior.cancel(errResourceEditorAdvanced)
	}
	if context.Cause(prior.ctx) != errResourceEditorAdvanced {
		return unavailableResourceChange()
	}
	next, initial, policy, err := s.loadSnapshot(ctx, proof, prior)
	if err != nil {
		if errors.Is(err, errResourceEditorReadDenied) {
			s.denyRead(prior)
			return err
		}
		// Another revision may have arrived during the read. Keep the hidden
		// model for a matching newer receipt, never for an explicit denial.
		switch resourcev2.ErrorCode(err) {
		case "CONFLICT", "CANCELLED", "RESET_REQUIRED", "UNAVAILABLE":
		default:
			s.cancel()
		}
		return err
	}
	s.layoutMu.Lock()
	if s.ctx.Err() != nil || next.ctx.Err() != nil || context.Cause(prior.ctx) != errResourceEditorAdvanced {
		s.layoutMu.Unlock()
		next.release()
		return unavailableResourceChange()
	}
	s.visibility(false)
	s.surface.place(nil)
	s.mu.Lock()
	s.snapshot, s.policy, s.frozen = next, policy, false
	needsSchema := s.sentSchema != next.schemaKey
	s.mu.Unlock()
	prior.release()
	ready := s.ready
	if !ready {
		s.initial = initial
	}
	s.watchSnapshot(next)
	s.layoutMu.Unlock()
	if ready && !s.sendSnapshot(next, initial) {
		if s.snapshotCurrent(next) {
			s.cancel()
		}
		return unavailableResourceChange()
	}
	if ready && needsSchema {
		go s.resolveSchema(next)
	}
	return nil
}

func (s *resourceEditorSession) watchSnapshot(b *resourceEditorSnapshot) {
	context.AfterFunc(b.ctx, func() {
		s.layoutMu.Lock()
		defer s.layoutMu.Unlock()
		s.mu.Lock()
		current := s.snapshot == b
		s.mu.Unlock()
		if !current || s.ctx.Err() != nil {
			return
		}
		if context.Cause(b.ctx) != errResourceEditorAdvanced {
			s.cancel()
			return
		}
		s.visibility(false)
		s.surface.place(nil)
		s.notifyReceipt("stale", b.receipt())
	})
}

func (s *resourceEditorSession) denyRead(b *resourceEditorSnapshot) {
	s.layoutMu.Lock()
	defer s.layoutMu.Unlock()
	s.mu.Lock()
	if s.snapshot != b || s.readDenied || s.ctx.Err() != nil {
		s.mu.Unlock()
		return
	}
	s.readDenied = true
	s.mu.Unlock()
	s.visibility(false)
	s.surface.place(nil)
	s.notice(ResourceEditorStatus{Command: "readDenied", Receipt: b.receipt()})
	s.cancel()
}
