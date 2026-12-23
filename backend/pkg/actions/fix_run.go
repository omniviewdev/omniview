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
	maxRunNotes          = 4
	maxRunNoteBytes      = 256
)

const invalidRunContext = "Invalid action run context."

type runContextKey struct{}

// FixRun is what the host states of a fix or a rollback beyond the action it runs.
type FixRun struct {
	// Origin names the finding.
	Origin access.Origin
	// Context explains the run. Its changes, preview time and notes are the hub's to state.
	Context access.RunContext
	// Fence runs after the approval and before the second preview, with no lock held. An error refuses the run.
	Fence func(context.Context) error
	// Notes says what the question tells beside the changes of the first preview, which it is given a copy of.
	Notes func([]sdkaction.Change) []string
}

type fixHooksKey struct{}

// fixHooks is what an admission calls of a FixRun: the rest of it travels as the origin and the run context do.
type fixHooks struct {
	fence func(context.Context) error
	notes func([]sdkaction.Change) []string
}

// RunFix runs a fix or a rollback on the tracked lane and returns its activity record, also of a run that was refused once it had one.
// It runs a finite change only, which is refused before the plugin is looked up, and it always asks. The observer is told how a run that
// started ended.
func (h *Hub) RunFix(ctx context.Context, plugin string, request resourcev2.ActionRequest, run FixRun, observer func(ActionSnapshot)) (string, error) {
	if run.Origin.Validate() != nil {
		return "", resourcev2.NewError("INVALID_REQUEST", "A fix run names the finding that it repairs.")
	}
	descriptor := request.ExpectedDescriptor
	if descriptor == nil || descriptor.Streaming || descriptor.Effect != sdkaction.EffectWrite && descriptor.Effect != sdkaction.EffectDestructive {
		return "", resourcev2.NewError("INVALID_REQUEST", "Only a finite change runs as a fix.")
	}
	ctx = WithRunContext(WithOrigin(ctx, run.Origin), run.Context)
	ctx = context.WithValue(ctx, fixHooksKey{}, fixHooks{fence: run.Fence, notes: run.Notes})
	launch, err := h.startTrackedAction(ctx, plugin, request, nil, "", observer, false)
	if launch.recording == nil {
		return "", err
	}
	return launch.recording.Current().ID, err
}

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
	reason.Changes, reason.OmittedChanges, reason.PreviewedAt, reason.ServerChanges, reason.OmittedServerChanges = nil, 0, nil, nil, 0
	reason.Notes = nil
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
	fence   func(context.Context) error
}

func (h *Hub) prepareFix(ctx context.Context, plugin string, action *preparedAction, origin *access.Origin) (*fixRun, error) {
	fix := new(fixRun)
	if reason, ok := ctx.Value(runContextKey{}).(*access.RunContext); ok {
		if reason == nil || reason.CheckID != "" && reason.CheckID != origin.CheckID {
			return nil, resourcev2.NewError("INVALID_REQUEST", invalidRunContext)
		}
		fix.reason = *reason
		fix.reason.Evidence = slices.Clone(reason.Evidence)
	}
	fix.reason.CheckID = origin.CheckID
	hooks, _ := ctx.Value(fixHooksKey{}).(fixHooks)
	fix.fence = hooks.fence
	if action.Request.ExpectedDescriptor.Preview == sdkaction.PreviewDryRun {
		if err := h.showFixPreview(ctx, plugin, action, fix); err != nil {
			return nil, err
		}
	}
	return fix, fix.note(hooks.notes)
}

// note asks what the question tells beside the changes, and bounds it before anything of it is copied.
func (f *fixRun) note(say func([]sdkaction.Change) []string) error {
	if say == nil {
		return nil
	}
	notes := say(slices.Clone(f.changes))
	if len(notes) > maxRunNotes {
		return resourcev2.NewError("INVALID_REQUEST", invalidRunContext)
	}
	if len(notes) == 0 {
		return nil
	}
	f.reason.Notes = make([]string, len(notes))
	for i, note := range notes {
		if !explanationText(&note, maxRunNoteBytes) {
			return resourcev2.NewError("INVALID_REQUEST", invalidRunContext)
		}
		f.reason.Notes[i] = note
	}
	return nil
}

// showFixPreview adds the first dry run to what the person is asked.
func (h *Hub) showFixPreview(ctx context.Context, plugin string, action *preparedAction, fix *fixRun) error {
	// A protocol violation can leave an unknown write to record even on
	// the first dry run. Do not start one without a recorder.
	if h.recorder == nil && agentRunFromContext(ctx) == nil {
		return missingRecorder()
	}
	changes, err := h.previewFix(ctx, plugin, action)
	if err != nil {
		return err
	}
	fix.changes = changes
	fix.reason.PreviewedAt = new(time.Now().UTC())
	n := min(len(changes), maxShownChanges)
	fix.reason.OmittedChanges = len(changes) - n
	if n != 0 {
		fix.reason.Changes = make([]access.Change, n)
		for i, change := range changes[:n] {
			fix.reason.Changes[i] = access.Change{
				Path: consentText(change.Path, sdkaction.MaxPreviewPathBytes), Op: string(change.Op),
				Before: consentText(change.Before, sdkaction.MaxPreviewValueBytes), After: consentText(change.After, sdkaction.MaxPreviewValueBytes),
			}
		}
	}
	return nil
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
