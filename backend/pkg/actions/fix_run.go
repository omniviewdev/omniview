package actions

import (
	"context"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	maxEvidenceRows      = 16
	maxShownChanges      = 16
	maxCheckTitleBytes   = 256
	maxFindingBytes      = 1024
	maxVerificationBytes = 512
	maxEvidenceLabel     = 128
	maxEvidenceValue     = 512
)

type runContextKey struct{}

// WithRunContext attaches the check's explanation to a native fix or rollback.
// WithOrigin names the check. Neither this context nor an earlier preview can
// supply what the action would change. An invalid explanation refuses the run.
func WithRunContext(ctx context.Context, reason access.RunContext) context.Context {
	return context.WithValue(ctx, runContextKey{}, checkExplanation(reason))
}

// A present but nil explanation is a rejected input, not an absent one. Check
// the bounds before copying or redacting any caller-owned data.
func checkExplanation(reason access.RunContext) *access.RunContext {
	if len(reason.Evidence) > maxEvidenceRows || !explanationText(&reason.CheckTitle, maxCheckTitleBytes) ||
		!explanationText(&reason.Message, maxFindingBytes) || !explanationText(&reason.Verification, maxVerificationBytes) {
		return nil
	}
	reason.Evidence = slices.Clone(reason.Evidence)
	for i := range reason.Evidence {
		row := &reason.Evidence[i]
		if !explanationText(&row.Label, maxEvidenceLabel) || !explanationText(&row.Value, maxEvidenceValue) {
			return nil
		}
	}
	reason.Changes, reason.OmittedChanges, reason.PreviewedAt = nil, 0, nil
	return &reason
}

func explanationText(text *string, limit int) bool {
	if len(*text) > limit || !utf8.ValidString(*text) {
		return false
	}
	*text = agentout.Redact(*text)
	return len(*text) <= limit
}

// Keep the redacted preview separate from the approver's copy. In particular,
// a change made to the question cannot change the recorded before values.
type fixRun struct {
	reason  access.RunContext
	changes []sdkaction.Change
}

func (h *Hub) prepareFix(ctx context.Context, plugin string, action *preparedAction, origin *access.Origin) (*fixRun, error) {
	fix := new(fixRun)
	if reason, ok := ctx.Value(runContextKey{}).(*access.RunContext); ok {
		if reason == nil || reason.CheckID != "" && reason.CheckID != origin.CheckID {
			return nil, resourcev2.NewError("INVALID_REQUEST", "Invalid action run context.")
		}
		fix.reason = *reason
		fix.reason.Evidence = slices.Clone(reason.Evidence)
	}
	fix.reason.CheckID = origin.CheckID
	if action.Request.ExpectedDescriptor.Preview != sdkaction.PreviewDryRun {
		return fix, nil
	}

	// Use the pending consent's lifetime and the admitted source. No second
	// admission, grant reservation or acquisition; no lock spans this RPC.
	previewCtx, span := h.startPreview(ctx)
	preview, observed, err := h.previewResolved(previewCtx, plugin, action)
	endActionStage(span, err)
	if err != nil {
		return nil, err
	}
	if len(preview.Blockers) != 0 {
		return nil, &resourcev2.ResourceOperationError{
			Code: "CONFLICT", Title: "Fix blocked", Message: "The preview found blockers.", Suggestions: preview.Blockers, Err: nil,
		}
	}
	// The provider borrowed the pinned request. Do not even start a record if
	// it changed. Keep the observation through approval, refresh and dispatch.
	if err = observed.checkRequest(action.Request); err != nil {
		return nil, err
	}
	action.observation = observed
	fix.changes = preview.Changes
	fix.reason.PreviewedAt = new(time.Now().UTC())
	n := min(len(preview.Changes), maxShownChanges)
	fix.reason.OmittedChanges = len(preview.Changes) - n
	if n != 0 {
		fix.reason.Changes = make([]access.Change, n)
		for i, change := range preview.Changes[:n] {
			fix.reason.Changes[i] = access.Change{Path: change.Path, Op: string(change.Op), Before: change.Before, After: change.After}
		}
	}
	return fix, nil
}

func (f *fixRun) bindPreImage(ctx context.Context, recording Recording) error {
	if len(f.changes) == 0 {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if binder, ok := recording.(interface {
		bindPreImage([]sdkaction.Change) error
	}); ok {
		return binder.bindPreImage(f.changes)
	}
	return nil
}
