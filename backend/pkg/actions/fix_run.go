package actions

import (
	"context"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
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
	*text = consentText(agentout.Redact(*text), limit)
	return len(*text) <= limit
}

// Only clean the presentation. Never rewrite a typed input, a JSON pointer
// used for rollback, or the evidence compared across the two observations.
func consentText(value string, limit int) string {
	if value == "" {
		return ""
	}
	if text, safe := apperror.PublicText(value, limit); safe {
		return text
	}
	return "[REDACTED]"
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

	// A protocol violation can leave an unknown write to record even on
	// the first dry run. Do not start one without a recorder.
	if h.recorder == nil && agentRunFromContext(ctx) == nil {
		return nil, missingRecorder()
	}
	changes, err := h.previewFix(ctx, plugin, action)
	if err != nil {
		return nil, err
	}
	fix.changes = changes
	fix.reason.PreviewedAt = new(time.Now().UTC())
	fix.reason.Changes, fix.reason.OmittedChanges = consentChanges(changes)
	return fix, nil
}

// consentChanges is what a question shows of a preview's changes: the first maxShownChanges, each value cleaned for display, and the count of the rest.
func consentChanges(changes []sdkaction.Change) ([]access.Change, int) {
	n := min(len(changes), maxShownChanges)
	if n == 0 {
		return nil, len(changes)
	}
	shown := make([]access.Change, n)
	for i, change := range changes[:n] {
		shown[i] = access.Change{
			Path: consentText(change.Path, sdkaction.MaxPreviewPathBytes), Op: string(change.Op),
			Before: consentText(change.Before, sdkaction.MaxPreviewValueBytes), After: consentText(change.After, sdkaction.MaxPreviewValueBytes),
		}
	}
	return shown, len(changes) - n
}

// Both previews use the pending consent's lifetime and the admitted source.
// Neither re-admits the caller, takes a second grant slot or holds a lock.
func (h *Hub) previewFix(ctx context.Context, plugin string, action *preparedAction) ([]sdkaction.Change, error) {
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
	if err = observed.checkRequest(action.Request); err != nil {
		return nil, err
	}
	action.observation = observed
	return preview.Changes, nil
}

var errFixChanged = resourcev2.NewError("CONFLICT", "It changed while you were asked.")

// The request pin cannot detect another writer changing the object during
// consent. Compare all redacted changes, including any omitted from the view.
func (h *Hub) recheckFix(ctx context.Context, plugin string, action *preparedAction, first *fixRun, recording Recording) error {
	if action.Request.ExpectedDescriptor.Preview != sdkaction.PreviewDryRun {
		return nil
	}
	current, err := h.previewFix(ctx, plugin, action)
	if err != nil {
		return err
	}
	if !slices.Equal(first.changes, current) {
		return errFixChanged
	}
	if err = ctx.Err(); err != nil || len(current) == 0 {
		return err
	}
	if binder, ok := recording.(interface {
		bindPreImage([]sdkaction.Change, time.Time) error
	}); ok {
		return binder.bindPreImage(current, time.Now().UTC())
	}
	return nil
}
