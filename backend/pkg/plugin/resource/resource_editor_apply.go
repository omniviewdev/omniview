package resource

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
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
	Op        string `json:"op"`
	Lease     string `json:"lease,omitempty"`
	Draft     string `json:"draft,omitempty"`
	PreviewID string `json:"previewId,omitempty"`
	Required  *bool  `json:"required,omitempty"`
	Dirty     *bool  `json:"dirty,omitempty"`
	Command   string `json:"command,omitempty"`
	activated bool
}

type resourceEditorIncoming struct {
	encoded   string
	activated bool
}

type resourceEditorAttempt struct {
	lease      string
	ctx        context.Context
	cancel     context.CancelFunc
	dispatched bool
	expires    time.Time
	writing    chan struct{}
}

type resourceEditorPreview struct {
	id       string
	draft    string
	plan     resourceChangePlan
	decision applypolicy.Decision
	expires  time.Time
	timer    *time.Timer
}

func (s *resourceEditorSession) liveLease(lease string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.validLeaseLocked(lease)
}

func (s *resourceEditorSession) validLeaseLocked(lease string) bool {
	return lease != "" && s.lease == lease && s.ctx.Err() == nil && !s.frozen
}

func (s *resourceEditorSession) begin(packet resourceEditorPacket) (*resourceEditorAttempt, *resourceEditorPreview) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !packet.activated || !s.validLeaseLocked(packet.Lease) || s.attempt != nil {
		return nil, nil
	}
	var preview *resourceEditorPreview
	if packet.Op == "confirm" {
		preview = s.preview
		if preview == nil || preview.id != packet.PreviewID || !time.Now().Before(preview.expires) || preview.draft != packet.Draft {
			s.clearPreviewLocked()
			return nil, nil
		}
	} else if s.preview != nil {
		return nil, nil
	}
	s.clearPreviewLocked()
	ctx, cancel := context.WithCancel(s.ctx)
	a := &resourceEditorAttempt{lease: packet.Lease, ctx: ctx, cancel: cancel}
	if preview != nil {
		a.expires = preview.expires
	}
	s.attempt = a
	return a, preview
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
		if packet.Dirty != nil {
			s.emit(map[string]any{"sessionId": s.key.id, "command": "draft", "dirty": *packet.Dirty})
		}
	case "command":
		if packet.activated && s.liveLease(packet.Lease) {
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
	case "apply", "confirm", "setRequireReview", "enrollDirect":
		if (packet.Op == "setRequireReview" || packet.Op == "enrollDirect") && packet.Required == nil {
			return
		}
		a, preview := s.begin(packet)
		if a == nil {
			if packet.activated && s.liveLease(packet.Lease) {
				s.result(packet.Lease, "UNAVAILABLE")
			}
			return
		}
		switch packet.Op {
		case "apply":
			go s.apply(a, packet.Draft)
		case "confirm":
			go s.commit(a, &preview.plan, preview.decision)
		default:
			go s.changePolicy(a, packet.Op == "enrollDirect", *packet.Required)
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
	current := s.validLeaseLocked(a.lease)
	s.frozen = freeze
	return current
}

func (s *resourceEditorSession) apply(a *resourceEditorAttempt, text string) {
	ctx, finish := context.WithTimeout(a.ctx, resourceChangeTimeout)
	defer finish()
	draft, err := parseEditorYAML(ctx, text)
	if err != nil {
		s.report(a, err)
		return
	}
	decision := s.ctrl.editors.policy.Current(ctx, s.scope, s.gvr)
	plan, prediction, err := s.ctrl.previewResourceChange(ctx, &s.plan, s.baseline, draft)
	if err != nil {
		s.report(a, err)
		return
	}
	if !decision.RequireReview {
		material, err := resourcePreviewMaterial(ctx, s.baseline, draft, prediction)
		if err != nil {
			s.report(a, err)
			return
		}
		if !material {
			s.commit(a, &plan, decision)
			return
		}
	}
	diff, err := buildResourceEditorDiff(ctx, s.baseline, draft, prediction)
	if err != nil {
		s.report(a, err)
		return
	}
	review := &resourceEditorPreview{
		id: uuid.NewString(), draft: text, plan: plan, decision: decision, expires: time.Now().Add(resourceEditorReviewTTL),
	}
	_, err = s.ctrl.lookupExtensionRoot(ctx, plan.proof, &plan.member, nil, func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.attempt != a || !s.validLeaseLocked(a.lease) || a.ctx.Err() != nil {
			return unavailableResourceChange()
		}
		review.timer = time.AfterFunc(resourceEditorReviewTTL, func() { s.discardReview(a.lease, review, "EXPIRED") })
		s.preview, s.attempt = review, nil
		return nil
	})
	if err != nil {
		s.report(a, err)
		return
	}
	a.cancel()
	if !s.surface.send(map[string]any{"event": "preview", "lease": a.lease, "previewId": review.id,
		"changes": diff.Changes, "differences": diff.Differences, "retained": diff.Retained}) {
		s.discardReview(a.lease, review, "RESOURCE_LIMIT")
	}
}

func (s *resourceEditorSession) discardReview(lease string, review *resourceEditorPreview, code string) {
	s.mu.Lock()
	current := s.preview == review && s.validLeaseLocked(lease)
	if current {
		s.clearPreviewLocked()
	}
	s.mu.Unlock()
	if current {
		s.result(lease, code)
	}
}

func (s *resourceEditorSession) commit(a *resourceEditorAttempt, plan *resourceChangePlan, decision applypolicy.Decision) {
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
	err := s.ctrl.commitResourceChange(ctx, plan, s.baseline, func(ctx context.Context) error {
		return s.ctrl.editors.policy.IfCurrent(ctx, s.scope, s.gvr, decision, func() error {
			return s.fence(ctx, a, stop)
		})
	})
	if err == nil || err == errResourceChangeUnknown {
		if s.end(a, true) {
			if err == nil {
				s.result(a.lease, "applied")
			} else {
				s.result(a.lease, "OUTCOME_UNKNOWN")
			}
		}
		if err == nil {
			s.notify("applied")
		} else {
			s.notify("outcomeUnknown")
		}
		s.cancel()
		return
	}
	s.report(a, err)
}

func (s *resourceEditorSession) fence(ctx context.Context, a *resourceEditorAttempt, detach func() bool) error {
	_, err := s.ctrl.lookupExtensionRoot(ctx, s.plan.proof, &s.plan.member, nil, func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		if !s.validLeaseLocked(a.lease) || s.attempt != a || a.dispatched || a.ctx.Err() != nil || ctx.Err() != nil {
			return unavailableResourceChange()
		}
		if !a.expires.IsZero() && !time.Now().Before(a.expires) {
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

func (s *resourceEditorSession) result(lease, code string) {
	s.surface.send(map[string]any{"event": "result", "lease": lease, "code": code})
}

func (s *resourceEditorSession) report(a *resourceEditorAttempt, err error) {
	code := apperror.ForResource(err, "").Code
	if errors.Is(err, applypolicy.ErrChanged) {
		code = "POLICY_CHANGED"
	}
	if s.end(a, false) {
		s.result(a.lease, code)
	}
}

func (s *resourceEditorSession) changePolicy(a *resourceEditorAttempt, enroll, required bool) {
	ctx, finish := context.WithTimeout(a.ctx, resourceChangeTimeout)
	defer finish()
	store := s.ctrl.editors.policy
	decision := store.Current(ctx, s.scope, s.gvr)
	if !decision.Editable {
		s.report(a, resourcev2.NewError("UNAVAILABLE", "The confirmation policy is unavailable."))
		return
	}
	if err := s.fence(ctx, a, nil); err != nil {
		s.report(a, err)
		return
	}
	var err error
	if enroll {
		var review []applypolicy.GVR
		if required {
			review = []applypolicy.GVR{s.gvr}
		}
		err = store.Enroll(ctx, s.scope, s.gvr, decision, review)
	} else {
		err = store.SetReview(ctx, s.scope, s.gvr, decision, required)
	}
	if err != nil {
		s.report(a, err)
		return
	}
	current := store.Current(ctx, s.scope, s.gvr)
	if s.end(a, false) {
		s.surface.send(map[string]any{"event": "policy", "lease": a.lease, "requireReview": current.RequireReview,
			"policyAvailable": current.Editable, "directByDefault": current.Enrolled})
	}
}

func resourceEditorPolicyTarget(plan *resourceChangePlan, descriptor resourcev2.ResourceType) (applypolicy.Scope, applypolicy.GVR) {
	address := plan.request.Reference.Address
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
	if uid == "" || address.Authority == "" {
		return applypolicy.Scope{}, applypolicy.GVR{}
	}
	binding, _ := json.Marshal([2]string{uid, address.Authority})
	identity := sha256.Sum256(binding)
	return applypolicy.Scope{Owner: plan.proof.Owner, Provider: address.Provider, Connection: plan.request.Route.Connection,
		Continuity: hex.EncodeToString(identity[:])}, applypolicy.GVR{Group: group, Version: version, Resource: plural}
}
