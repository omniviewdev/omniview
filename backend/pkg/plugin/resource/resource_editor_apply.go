package resource

import (
	"context"
	"errors"
	"maps"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/internal/applypolicy"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const resourceEditorReviewTTL = 2 * time.Minute

// Only the sealed main frame can submit this envelope. It cannot nominate a
// window, resource, provider, revision or representation.
type resourceEditorPacket struct {
	Op          string               `json:"op"`
	Lease       string               `json:"lease,omitempty"`
	RequestID   uint32               `json:"requestId,omitempty"`
	SnapshotID  string               `json:"snapshotId,omitempty"`
	PolicyStamp string               `json:"policyStamp,omitempty"`
	Action      string               `json:"action,omitempty"`
	Draft       string               `json:"draft,omitempty"`
	PreviewID   string               `json:"previewId,omitempty"`
	Rule        applypolicy.RuleMode `json:"rule,omitempty"`
	Direct      *bool                `json:"direct,omitempty"`
	Dirty       *bool                `json:"dirty,omitempty"`
	Command     string               `json:"command,omitempty"`
	activated   bool
}

type resourceEditorIncoming struct {
	encoded   string
	activated bool
}

type resourceEditorAttempt struct {
	lease      string
	id         uint32
	snapshot   *resourceEditorSnapshot
	policy     resourceEditorPolicyView
	ctx        context.Context
	cancel     context.CancelFunc
	dispatched bool
	expires    time.Time
	writing    chan struct{}
}

type resourceEditorPreview struct {
	id        string
	lease     string
	attempt   uint32
	draft     string
	plan      resourceChangePlan
	policy    resourceEditorPolicyView
	expires   time.Time
	timer     *time.Timer
}

func (s *resourceEditorSession) validLeaseLocked(lease string) bool {
	return lease != "" && s.lease == lease && !s.rebinding && s.snapshotCurrentLocked(s.snapshot)
}

func (s *resourceEditorSession) currentLease(lease string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.validLeaseLocked(lease)
}

// Ambiguous native placement never grants authority. A distinct sealed control
// can select the visible target, without staging or dispatching anything.
func (s *resourceEditorSession) selectResource(packet resourceEditorPacket) {
	s.mu.Lock()
	if !packet.activated || !s.validLeaseLocked(packet.Lease) || s.attempt != nil || s.preview != nil || s.frozen {
		s.mu.Unlock()
		return
	}
	s.window.mu.Lock()
	s.window.selected = s.visit
	s.window.mu.Unlock()
	s.lease = uuid.NewString()
	s.mu.Unlock()
	s.signalVisibility()
}

func (s *resourceEditorSession) begin(packet resourceEditorPacket) (*resourceEditorAttempt, *resourceEditorPreview, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if packet.RequestID <= s.lastRequest {
		return nil, nil, ""
	}
	s.lastRequest = packet.RequestID
	if !packet.activated || !s.validLeaseLocked(packet.Lease) {
		return nil, nil, "REVIEW_CANCELLED"
	}
	if s.frozen || s.attempt != nil || !s.window.inspect(s.visit, false) {
		return nil, nil, "UNAVAILABLE"
	}
	var preview *resourceEditorPreview
	policy := s.policy
	if packet.Op == "confirm" {
		preview = s.preview
		if preview == nil || preview.id != packet.PreviewID || !time.Now().Before(preview.expires) || preview.draft != packet.Draft {
			s.clearPreviewLocked()
			return nil, nil, "UNAVAILABLE"
		}
		policy = preview.policy
	} else {
		if s.preview != nil {
			return nil, nil, "UNAVAILABLE"
		}
		if packet.PolicyStamp == "" || packet.PolicyStamp != policy.stamp ||
			packet.Op == "apply" && (packet.Action != "review" && packet.Action != "direct" ||
				packet.Action == "direct" && policy.decision.RequireReview) {
			return nil, nil, "POLICY_CHANGED"
		}
	}
	s.clearPreviewLocked()
	ctx, cancel := context.WithCancel(s.snapshot.ctx)
	a := &resourceEditorAttempt{lease: packet.Lease, id: packet.RequestID, snapshot: s.snapshot,
		policy: policy, ctx: ctx, cancel: cancel}
	if preview != nil {
		a.expires = preview.expires
	}
	s.attempt = a
	return a, preview, ""
}

func (s *resourceEditorSession) clearPreviewLocked() {
	if s.preview != nil {
		s.preview.timer.Stop()
		s.preview = nil
	}
}

func (s *resourceEditorSession) handle(packet resourceEditorPacket) {
	switch packet.Op {
	case "draftState":
		s.mu.Lock()
		b := s.snapshot
		s.mu.Unlock()
		if packet.Dirty != nil && b != nil && packet.SnapshotID == b.id && b.ctx.Err() == nil {
			s.notice(ResourceEditorStatus{Command: "draft", Dirty: packet.Dirty, Receipt: b.receipt()})
		}
	case "selectResource":
		s.selectResource(packet)
	case "command":
		if packet.activated && s.currentLease(packet.Lease) {
			switch packet.Command {
			case "palette", "nextTab", "previousTab":
				s.visibility(false)
				s.surface.place(nil)
				s.notify(packet.Command)
			}
		}
	case "cancelReview":
		s.mu.Lock()
		if s.validLeaseLocked(packet.Lease) && s.preview != nil && s.preview.id == packet.PreviewID {
			s.clearPreviewLocked()
		}
		s.mu.Unlock()
	case "apply", "confirm", "setRule", "setDefault":
		if packet.Op == "setDefault" && packet.Direct == nil {
			return
		}
		a, preview, refusal := s.begin(packet)
		if a == nil {
			if refusal != "" {
				s.sendResult(packet.Lease, packet.RequestID, refusal)
				if refusal == "POLICY_CHANGED" {
					s.signalVisibility()
				}
			}
			return
		}
		switch packet.Op {
		case "apply":
			go s.apply(a, packet.Action, packet.Draft)
		case "confirm":
			go s.commit(a, &preview.plan)
		default:
			go s.changePolicy(a, packet)
		}
	}
}

func (s *resourceEditorSession) end(a *resourceEditorAttempt, freeze bool) bool {
	a.cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.attempt != a {
		return false
	}
	s.attempt = nil
	if s.snapshot == a.snapshot {
		s.frozen = freeze
	}
	return true
}

func (s *resourceEditorSession) apply(a *resourceEditorAttempt, action, text string) {
	ctx, finish := context.WithTimeout(a.ctx, resourceChangeTimeout)
	defer finish()
	b := a.snapshot
	decision := s.ctrl.editors.policyStore().Current(ctx, b.scope, b.gvr)
	if decision != a.policy.decision {
		s.report(a, applypolicy.ErrChanged)
		return
	}
	draft, err := parseEditorYAML(ctx, text)
	if err != nil {
		s.report(a, err)
		return
	}
	plan, prediction, err := s.ctrl.previewResourceChange(ctx, &b.plan, b.baseline, draft)
	if err != nil {
		s.report(a, err)
		return
	}
	if action == "direct" && !a.policy.decision.RequireReview {
		material, err := resourcePreviewMaterial(ctx, b.baseline, draft, prediction)
		if err != nil {
			s.report(a, err)
			return
		}
		if !material {
			s.commit(a, &plan)
			return
		}
	}
	diff, err := buildResourceEditorDiff(ctx, b.baseline, draft, prediction)
	if err != nil {
		s.report(a, err)
		return
	}
	beforeText, err := formatEditorYAML(ctx, reviewEditorValue(b.baseline))
	if err != nil {
		s.report(a, err)
		return
	}
	effectiveText, err := formatEditorYAML(ctx, reviewEditorValue(prediction))
	if err != nil {
		s.report(a, err)
		return
	}
	if len(beforeText)+len(effectiveText) > maxResourceEditorDisplay {
		s.report(a, errResourceReviewLimit)
		return
	}
	review := &resourceEditorPreview{id: uuid.NewString(), lease: a.lease, attempt: a.id, draft: text,
		plan: plan, policy: a.policy, expires: time.Now().Add(resourceEditorReviewTTL)}
	_, err = s.ctrl.lookupExtensionRoot(ctx, plan.proof, &plan.member, nil, func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		if !s.attemptCurrentLocked(a) {
			return unavailableResourceChange()
		}
		review.timer = time.AfterFunc(resourceEditorReviewTTL, func() { s.discardReview(review, "EXPIRED") })
		s.preview, s.attempt = review, nil
		return nil
	})
	if err != nil {
		s.report(a, err)
		return
	}
	a.cancel()
	current := func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.snapshot == b && s.preview == review && s.validLeaseLocked(review.lease) &&
			s.window.inspect(s.visit, false) && time.Now().Before(review.expires)
	}
	if !s.surface.send(map[string]any{"event": "preview", "lease": a.lease, "requestId": a.id, "previewId": review.id,
		"beforeText": beforeText, "effectiveText": effectiveText,
		"changes": diff.Changes, "differences": diff.Differences, "retained": diff.Retained}, current) {
		code := "REVIEW_CANCELLED"
		if current() {
			code = "RESOURCE_LIMIT"
		}
		s.discardReview(review, code)
	}
}

func reviewEditorValue(value resourcev2.Value) resourcev2.Value {
	metadata := value.Map["metadata"]
	var filtered map[string]resourcev2.Value
	path := [1]reviewPathPart{reviewField("metadata")}
	for key := range metadata.Map {
		if volatileReviewField(path[:], key) {
			if filtered == nil {
				filtered = maps.Clone(metadata.Map)
			}
			delete(filtered, key)
		}
	}
	if _, status := value.Map["status"]; status || filtered != nil {
		value.Map = maps.Clone(value.Map)
		delete(value.Map, "status")
		if filtered != nil {
			metadata.Map = filtered
			value.Map["metadata"] = metadata
		}
	}
	return value
}

func (s *resourceEditorSession) discardReview(review *resourceEditorPreview, code string) {
	s.mu.Lock()
	current := s.preview == review
	if current {
		s.clearPreviewLocked()
	}
	s.mu.Unlock()
	if current {
		s.sendResult(review.lease, review.attempt, code)
	}
}

func (s *resourceEditorSession) commit(a *resourceEditorAttempt, plan *resourceChangePlan) {
	defer func() {
		if a.writing != nil {
			s.mu.Lock()
			close(a.writing)
			if s.writing == a.writing {
				s.writing = nil
			}
			s.mu.Unlock()
		}
	}()
	// Withdrawal interrupts final Get, not an already-dispatched provider call.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.ctx), resourceChangeTimeout)
	defer cancel()
	stop := context.AfterFunc(a.ctx, cancel)
	defer stop()
	b := a.snapshot
	err := s.ctrl.commitResourceChange(ctx, plan, b.baseline, func(ctx context.Context) error {
		err := s.ctrl.editors.policyStore().IfCurrent(ctx, b.scope, b.gvr, a.policy.decision, func() error {
			return s.fence(ctx, a, stop)
		})
		if err == nil {
			s.notice(ResourceEditorStatus{Command: "writePending", Receipt: b.receipt(), Attempt: a.id})
		}
		return err
	})
	if err != nil && err != errResourceChangeUnknown {
		if a.writing != nil {
			s.notice(ResourceEditorStatus{Command: "writeRejected", Receipt: b.receipt(), Attempt: a.id})
		}
		s.report(a, err)
		return
	}
	code, command := "applied", "applied"
	if err == errResourceChangeUnknown {
		code, command = "OUTCOME_UNKNOWN", "outcomeUnknown"
	}
	if s.end(a, true) {
		s.sendResult(a.lease, a.id, code)
	}
	s.notice(ResourceEditorStatus{Command: command, Receipt: b.receipt(), Attempt: a.id})
}

func (s *resourceEditorSession) attemptCurrentLocked(a *resourceEditorAttempt) bool {
	return s.snapshot == a.snapshot && s.attempt == a && s.validLeaseLocked(a.lease) &&
		!s.frozen && a.ctx.Err() == nil && s.window.inspect(s.visit, false)
}

func (s *resourceEditorSession) fence(ctx context.Context, a *resourceEditorAttempt, detach func() bool) error {
	plan := &a.snapshot.plan
	_, err := s.ctrl.lookupExtensionRoot(ctx, plan.proof, &plan.member, nil, func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		if !s.attemptCurrentLocked(a) || a.dispatched || ctx.Err() != nil ||
			!a.expires.IsZero() && !time.Now().Before(a.expires) {
			return unavailableResourceChange()
		}
		if detach != nil {
			if !detach() {
				return unavailableResourceChange()
			}
			a.writing = make(chan struct{})
			s.writing = a.writing
		}
		a.dispatched = true
		return nil
	})
	return err
}

func (s *resourceEditorSession) sendResult(lease string, id uint32, code string) {
	s.surface.send(map[string]any{"event": "result", "lease": lease, "requestId": id, "code": code}, nil)
}

func (s *resourceEditorSession) report(a *resourceEditorAttempt, err error) {
	if errors.Is(err, errResourceEditorReadDenied) {
		s.denyRead(a.snapshot)
	}
	code := apperror.ForResource(err, "").Code
	if !a.dispatched && a.ctx.Err() != nil && code != "FORBIDDEN" && code != "UNAUTHORIZED" && code != "PERMISSION_DENIED" {
		code = "REVIEW_CANCELLED"
	}
	if errors.Is(err, applypolicy.ErrChanged) {
		code = "POLICY_CHANGED"
	}
	stale := code == "RESET_REQUIRED" || code == "CONFLICT" && errors.Is(err, errResourceEditorBaselineChanged)
	if code == "CONFLICT" && !stale {
		code = "APPLY_CONFLICT"
	}
	if s.end(a, stale) {
		s.sendResult(a.lease, a.id, code)
		if stale {
			s.notifyReceipt("refreshNeeded", a.snapshot.receipt())
		}
		if code == "POLICY_CHANGED" {
			go s.refreshPolicy(a.snapshot)
		}
	}
}

func (s *resourceEditorSession) sendPolicy(lease string, policy resourceEditorPolicyView) {
	event := map[string]any{"event": "policy", "lease": lease}
	policy.appendTo(event)
	s.surface.send(event, nil)
}

func (s *resourceEditorSession) refreshPolicy(b *resourceEditorSnapshot) {
	ctx, finish := context.WithTimeout(b.ctx, resourceChangeTimeout)
	defer finish()
	decision := s.ctrl.editors.policyStore().Current(ctx, b.scope, b.gvr)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.snapshot == b && b.ctx.Err() == nil && s.policy.decision != decision {
		s.policy = resourceEditorPolicyView{decision: decision, stamp: uuid.NewString()}
		s.signalVisibility()
	}
}

func (s *resourceEditorSession) changePolicy(a *resourceEditorAttempt, packet resourceEditorPacket) {
	ctx, finish := context.WithTimeout(a.ctx, resourceChangeTimeout)
	defer finish()
	b := a.snapshot
	store := s.ctrl.editors.policyStore()
	expected := a.policy.decision
	ctx = applypolicy.WithEditFence(ctx, func() error { return s.fence(ctx, a, nil) })
	var err error
	if packet.Op == "setDefault" {
		err = store.SetDefault(ctx, b.scope, b.gvr, expected, *packet.Direct)
	} else {
		err = store.SetRule(ctx, b.scope, b.gvr, expected, packet.Rule)
	}
	if err != nil {
		s.report(a, err)
		return
	}
	current := store.Current(ctx, b.scope, b.gvr)
	s.mu.Lock()
	policy := s.policy
	if s.snapshot == b && ctx.Err() == nil && policy.decision != current {
		policy = resourceEditorPolicyView{decision: current, stamp: uuid.NewString()}
		s.policy = policy
	}
	s.mu.Unlock()
	if s.end(a, false) {
		event := map[string]any{"event": "policy", "lease": a.lease, "requestId": a.id}
		policy.appendTo(event)
		s.surface.send(event, nil)
		s.signalVisibility()
	}
}

func resourceEditorPolicyTarget(plan *resourceChangePlan, descriptor resourcev2.ResourceType) (applypolicy.Scope, applypolicy.GVR) {
	address := plan.request.Reference.Address
	if plan.proof.Owner != "kubernetes" || address.Provider != "kubernetes" || address.Authority == "" {
		return applypolicy.Scope{}, applypolicy.GVR{}
	}
	name, kubernetes := strings.CutPrefix(address.Type, "k8s:")
	group, plural, typed := strings.Cut(name, "/")
	version, native := strings.CutPrefix(plan.request.Representation.ID, "kubernetes.object.v1/")
	if !kubernetes || !typed || !native {
		return applypolicy.Scope{}, applypolicy.GVR{}
	}
	if group != "" {
		var match bool
		version, match = strings.CutPrefix(version, group+"/")
		if !match {
			return applypolicy.Scope{}, applypolicy.GVR{}
		}
	}
	var uid string
	for _, evidence := range descriptor.Environment {
		if evidence.Scheme != "kubernetes.namespace-uid.v1" || evidence.Strength != resourcev2.EnvironmentStrong || !evidence.Exclusive || evidence.ID == "" {
			continue
		}
		if uid != "" && uid != evidence.ID {
			return applypolicy.Scope{}, applypolicy.GVR{}
		}
		uid = evidence.ID
	}
	if uid == "" {
		return applypolicy.Scope{}, applypolicy.GVR{}
	}
	// The opaque native authority is fresh every process and stays in every
	// runtime source and dispatch fence. Only verified cluster continuity is durable.
	return applypolicy.Scope{Owner: plan.proof.Owner, Provider: address.Provider, Connection: plan.request.Route.Connection,
		Continuity: uid}, applypolicy.GVR{Group: group, Version: version, Resource: plural}
}
