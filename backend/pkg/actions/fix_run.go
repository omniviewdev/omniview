package actions

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	MaxEvidenceRows       = 16
	maxShownChanges       = 16
	MaxCheckTitleBytes    = 256
	MaxFindingBytes       = 1024
	maxVerificationBytes  = 512
	MaxEvidenceLabelBytes = 128
	MaxEvidenceValueBytes = 512
	maxRunNotes           = 5
	maxSuggesterBytes     = 128
	MaxRunNoteBytes       = 256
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
	// Final, where it is set, runs after the second preview, just before the write, with no lock held: that preview
	// takes as long as the plugin does. An error refuses the run.
	Final func(context.Context) error
	// Notes says what the question tells beside the first preview, which it is given a copy of: its revision, its changes
	// and its warnings.
	Notes func(ctx context.Context, preview sdkaction.Preview) []access.Note
	// Shortened is told, before Notes, that the first preview left changes out for its size: what it lists is not all.
	Shortened func()
}

type fixHooksKey struct{}

type ofFixKey struct{}

// ForFix marks the dry runs of a context as those of a fix, of which the host judges every value on the object
// ([Host.PreviewWithholds]). [Hub.RunFix] marks its own.
func ForFix(ctx context.Context) context.Context { return context.WithValue(ctx, ofFixKey{}, true) }

// OfFix says that a dry run is of a fix.
func OfFix(ctx context.Context) bool {
	marked, _ := ctx.Value(ofFixKey{}).(bool)
	return marked
}

// fixHooks is what an admission calls of a FixRun: the rest of it travels as the origin and the run context do.
type fixHooks struct {
	fence     func(context.Context) error
	final     func(context.Context) error
	notes     func(context.Context, sdkaction.Preview) []access.Note
	shortened func()
}

// RunFix runs a fix or a rollback on the tracked lane and returns its activity record, also of a run that was refused once it had one.
// It runs a finite change of one instance only, with a dry run and a fence, where the consent window draws what it changes; everything else
// is refused before the plugin is looked up, and it always asks. The observer is told once how a run with a record ended.
func (h *Hub) RunFix(ctx context.Context, plugin string, request resourcev2.ActionRequest, run FixRun, observer func(ActionSnapshot)) (string, error) {
	if run.Origin.Validate() != nil {
		return "", resourcev2.NewError("INVALID_REQUEST", "A fix run names the finding that it repairs.")
	}
	if !h.changeListConsent {
		return "", resourcev2.NewError("UNSUPPORTED", "A fix runs only where the consent window shows what it changes.")
	}
	if run.Fence == nil || !fixable(&request) {
		return "", resourcev2.NewError("INVALID_REQUEST", "Only a finite change of one resource, with a dry run and a fence, runs as a fix.")
	}
	ctx = WithRunContext(WithOrigin(ctx, run.Origin), run.Context)
	ctx = context.WithValue(ForFix(ctx), fixHooksKey{}, fixHooks{fence: run.Fence, final: run.Final, notes: run.Notes, shortened: run.Shortened})
	// No yes that a call carries is one to this run: it is asked whatever the context says.
	ctx = context.WithValue(ctx, approvedKey{}, false)
	ctx, ask, err := h.askingFix(ctx, plugin, request)
	if err != nil {
		return "", err
	}
	launch, err := h.startTrackedAction(ctx, plugin, request, nil, "", observer, false)
	// The question was held back when its turn came.
	if err != nil && ask != nil && ask.held.Load() > 0 {
		err = pagePaused(ask)
	}
	if launch.recording == nil {
		return "", err
	}
	return launch.recording.Current().ID, err
}

// askingFix holds a fix to the pause that a page's question has ([Hub.askingPage]): a page runs in the code of its window
// and can call what the sheet calls, so without it a refused question could be put again without end.
func (h *Hub) askingFix(ctx context.Context, plugin string, request resourcev2.ActionRequest) (context.Context, *pageAsk, error) {
	// The call is not admitted yet: its principal is who calls.
	window, ok := invocation.PrincipalOf(ctx)
	if !ok || window.Kind() != invocation.KindWindow {
		return ctx, nil, nil
	}
	// The lane marks what names the question, and nothing else: the run is the window's own.
	_, ask, err := h.askingPage(withPageLane(ctx, laneRun, window), plugin, request)
	if err != nil || ask == nil {
		return ctx, nil, err
	}
	return context.WithValue(ctx, pageAskKey{}, ask), ask, nil
}

// fixable says whether the request is a finite change of one instance whose action has a dry run.
func fixable(request *resourcev2.ActionRequest) bool {
	d := request.ExpectedDescriptor
	return d != nil && !d.Streaming && (d.Effect == sdkaction.EffectWrite || d.Effect == sdkaction.EffectDestructive) &&
		d.Preview == sdkaction.PreviewDryRun && d.Scope == sdkaction.ScopeInstance && request.Scope() == sdkaction.ScopeInstance &&
		request.Reference.Incarnation != nil && *request.Reference.Incarnation != ""
}

// runHook runs one hook of a fix run with a context that ends, bounded as a question is. A panic and a deadline refuse the run.
func (h *Hub) runHook(ctx context.Context, action string, hook func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, confirmationTimeout)
	defer cancel()
	// A panic leaves this error.
	err := resourcev2.NewError("UNAVAILABLE", "The run could not be checked.")
	h.guardHook(ctx, action, func() { err = hook(ctx) })
	if cause := ctx.Err(); cause != nil {
		return cause
	}
	return err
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
	if len(reason.Evidence) > MaxEvidenceRows || !explanationText(&reason.CheckTitle, MaxCheckTitleBytes) ||
		!explanationText(&reason.Message, MaxFindingBytes) || !explanationText(&reason.Verification, maxVerificationBytes) {
		return nil
	}
	if reason.SuggestedBy != nil {
		suggester := *reason.SuggestedBy
		if !explanationText(&suggester.ID, maxSuggesterBytes) || !explanationText(&suggester.Name, maxSuggesterBytes) {
			return nil
		}
		reason.SuggestedBy = &suggester
	}
	reason.Evidence = slices.Clone(reason.Evidence)
	for i := range reason.Evidence {
		row := &reason.Evidence[i]
		if !explanationText(&row.Label, MaxEvidenceLabelBytes) || !explanationText(&row.Value, MaxEvidenceValueBytes) {
			return nil
		}
	}
	reason.Changes, reason.OmittedChanges, reason.PreviewedAt, reason.ServerChanges, reason.OmittedServerChanges = nil, 0, nil, nil, 0
	reason.Notes, reason.Warnings = nil, nil
	return &reason
}

func explanationText(text *string, limit int) bool {
	if len(*text) > limit || !utf8.ValidString(*text) {
		return false
	}
	*text = consentText(agentout.Redact(*text), limit)
	return len(*text) <= limit
}

// explanationNote is [explanationText] of a note, which may name pointers.
func explanationNote(text *string, limit int) bool {
	if len(*text) > limit || !utf8.ValidString(*text) {
		return false
	}
	*text = noteText(agentout.Redact(*text), limit)
	return len(*text) <= limit
}

// RunNoteFits says that the hub takes a note of a question with this text: it cleans the text before it holds it to
// [MaxRunNoteBytes], and cleaning can make it longer.
func RunNoteFits(text string) bool { return explanationNote(&text, MaxRunNoteBytes) }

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

// consentPath cleans a JSON Pointer name by name: the "/" between two is none of either, and a long pointer is no opaque
// run of a credential. A name that is shaped as one is not shown. A pointer longer than limit characters keeps the names
// it starts with and the name of the field, and says how many characters stand between; it is never cut at its end. It is
// empty where the name of the field does not fit, so that nothing would say which field it is.
func consentPath(path string, limit int) string {
	names := strings.Split(path, "/")
	shown := make([]string, len(names))
	for i, name := range names {
		shown[i] = consentName(name, limit)
	}
	// The field's name is asked first: cut to fit, it would pass for a whole pointer that fits.
	last := len(names) - 1
	if shown[last] != "[REDACTED]" && utf8.RuneCountInString(apperror.SpelledName(names[last])) > limit {
		return ""
	}
	if whole := strings.Join(shown, "/"); utf8.RuneCountInString(whole) <= limit {
		return whole
	}
	// The most of the start that fits beside what is left out and the field.
	for kept := last - 1; kept > 0; kept-- {
		left := utf8.RuneCountInString(strings.Join(names[kept:last], "/"))
		cut := strings.Join(shown[:kept], "/") + "/… " + strconv.Itoa(left) + " more characters …/" + shown[last]
		if utf8.RuneCountInString(cut) <= limit {
			return cut
		}
	}
	return ""
}

// consentValue is [consentText] of a value of a change, [apperror.Spelled], so that the question shows no other value
// than the change has.
func consentValue(value string, limit int) string {
	return consentSpelled(value, apperror.Spelled, limit)
}

// consentName is [consentValue] of a name, [apperror.SpelledName].
func consentName(value string, limit int) string {
	return consentSpelled(value, apperror.SpelledName, limit)
}

// consentSpelled shows value spelled unless it may be a credential; nothing of one with no letter or digit, as {} or "",
// can be one. Where that is longer than limit characters, what fits of value is shown with the count of those left out.
func consentSpelled(value string, spell func(string) string, limit int) string {
	if strings.ContainsFunc(value, isLetterOrDigit) && consentText(value, limit) == "[REDACTED]" {
		return "[REDACTED]"
	}
	shown := spell(value)
	if utf8.RuneCountInString(shown) <= limit {
		return shown
	}
	runes := []rune(value)
	cut := func(kept int) string {
		return spell(string(runes[:kept])) + "… " + strconv.Itoa(len(runes)-kept) + " more characters"
	}
	return cut(sort.Search(len(runes), func(kept int) bool { return utf8.RuneCountInString(cut(kept+1)) > limit }))
}

// differsUnshown is said of the new value of a change where it reads as the old one does and is not it, for what was cut
// off or hidden.
const differsUnshown = " (differs in a part that is not shown)"

func isLetterOrDigit(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// noteText cleans a note of a question, of which each word that is a JSON Pointer is cleaned as one ([consentPath]). The
// rules that read a text whole read it with a word in the place of each pointer.
func noteText(text string, limit int) string {
	words := strings.Split(text, " ")
	read := slices.Clone(words)
	for i, word := range words {
		if strings.HasPrefix(word, "/") {
			words[i], read[i] = cmp.Or(consentPath(word, limit), "[a long path]"), "path"
		}
	}
	if _, safe := apperror.PublicText(strings.Join(read, " "), limit); !safe {
		return "[REDACTED]"
	}
	return apperror.CleanDisplayText(strings.Join(words, " "))
}

// Keep the redacted preview separate from the approver's copy. In particular,
// a change made to the question cannot change the recorded before values.
type fixRun struct {
	reason  access.RunContext
	changes []sdkaction.Change
	// revision and warnings are the first dry run's, held by value and in full: the second answers the same revision and warns of no
	// other.
	revision string
	warnings []string
	fence    func(context.Context) error
	final    func(context.Context) error
}

const unpinnedFix = "This action cannot hold a fix to the previewed object."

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
	fix.fence, fix.final = hooks.fence, hooks.final
	// Without a dry run there is no revision to hold the write to.
	if action.Request.ExpectedDescriptor.Preview != sdkaction.PreviewDryRun {
		return nil, resourcev2.NewError("UNSUPPORTED", unpinnedFix)
	}
	if err := h.showFixPreview(ctx, plugin, action, fix); err != nil {
		return nil, err
	}
	if action.shortened && hooks.shortened != nil {
		if err := h.runHook(ctx, action.Request.Action, func(context.Context) error {
			hooks.shortened()
			return nil
		}); err != nil {
			return nil, err
		}
	}
	if hooks.notes == nil {
		return fix, nil
	}
	var notes []access.Note
	if err := h.runHook(ctx, action.Request.Action, func(ctx context.Context) error {
		notes = hooks.notes(ctx, sdkaction.Preview{
			Revision: fix.revision, Changes: slices.Clone(fix.changes), Warnings: slices.Clone(fix.reason.Warnings), Blockers: nil,
		})
		return nil
	}); err != nil {
		return nil, err
	}
	return fix, fix.note(notes)
}

// note bounds what the question tells beside the changes before anything of it is copied.
func (f *fixRun) note(notes []access.Note) error {
	if len(notes) > maxRunNotes {
		return resourcev2.NewError("INVALID_REQUEST", invalidRunContext)
	}
	if len(notes) == 0 {
		return nil
	}
	f.reason.Notes = make([]access.Note, len(notes))
	for i, note := range notes {
		if note.Source != access.NoteFromHost && note.Source != access.NoteFromCheck || !explanationNote(&note.Text, MaxRunNoteBytes) {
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
	preview, err := h.previewFix(ctx, plugin, action)
	if err != nil {
		return err
	}
	// Without a revision the write could land on another object than the one the person is shown.
	if preview.Revision == "" {
		return resourcev2.NewError("UNSUPPORTED", unpinnedFix)
	}
	action.Request.ExpectedRevision = new(preview.Revision)
	changes := preview.Changes
	fix.changes, fix.revision, fix.warnings = changes, preview.Revision, action.warnings
	// The SDK bounds how many there are and how long each is.
	if len(preview.Warnings) != 0 {
		fix.reason.Warnings = make([]string, len(preview.Warnings))
		for i, warning := range preview.Warnings {
			fix.reason.Warnings[i] = consentText(warning, sdkaction.MaxPreviewTextBytes)
		}
	}
	fix.reason.PreviewedAt = new(time.Now().UTC())
	n := min(len(changes), maxShownChanges)
	fix.reason.OmittedChanges = len(changes) - n
	if n != 0 {
		fix.reason.Changes = make([]access.Change, n)
		for i, change := range changes[:n] {
			before, after := consentValue(change.Before, sdkaction.MaxPreviewValueBytes), consentValue(change.After, sdkaction.MaxPreviewValueBytes)
			// Two values that differ never read as one.
			if change.Before != change.After && before == after {
				after = consentValue(change.After, sdkaction.MaxPreviewValueBytes-len(differsUnshown)) + differsUnshown
			}
			path := consentPath(change.Path, sdkaction.MaxPreviewPathBytes)
			if path == "" && change.Path != "" {
				return resourcev2.NewError("UNSUPPORTED", "A change of the fix is of a field whose name is too long to be shown.")
			}
			fix.reason.Changes[i] = access.Change{Path: path, Op: string(change.Op), Before: before, After: after}
		}
	}
	return nil
}

// Both previews use the pending consent's lifetime and the admitted source.
// Neither re-admits the caller, takes a second grant slot or holds a lock.
func (h *Hub) previewFix(ctx context.Context, plugin string, action *preparedAction) (sdkaction.Preview, error) {
	var none sdkaction.Preview
	previewCtx, span := h.startPreview(ctx)
	preview, observed, err := h.previewResolved(previewCtx, plugin, action)
	endActionStage(span, err)
	if err != nil {
		return none, err
	}
	if len(preview.Blockers) != 0 {
		return none, &resourcev2.ResourceOperationError{
			Code: applyConflictCode, Title: "Fix blocked", Message: "The preview found blockers.", Suggestions: preview.Blockers, Fields: nil, Err: errFixBlocked,
		}
	}
	if err = observed.checkRequest(action.Request); err != nil {
		return none, err
	}
	action.observation = observed
	return preview, nil
}

var errFixChanged = resourcev2.NewError("CONFLICT", "It changed while you were asked.")

// sameButUntold says that two changes are the same as far as both tell: the values of one of them may be left out.
func sameButUntold(first, second sdkaction.Change) bool {
	untold := func(c sdkaction.Change) bool { return c.Before == "" && c.After == "" }
	return first.Path == second.Path && first.Op == second.Op && (first == second || untold(first) || untold(second))
}

// errFixUncompared is the cause of a fix whose second dry run could not be compared with its first.
var errFixUncompared = errors.New("the dry runs of the fix cannot be compared")

// FixUncompared says that a fix was not run because the dry run after the person's yes could not be compared with the one
// that was approved.
func FixUncompared(err error) bool { return errors.Is(err, errFixUncompared) }

// errFixBlocked is the cause of a fix that a blocker of its dry run stopped.
var errFixBlocked = errors.New("the dry run of the fix found blockers")

// FixBlocked gives the blockers of the dry run that a fix was not run for, redacted as a preview shows them, and says
// whether that is what stopped it.
func FixBlocked(err error) ([]string, bool) {
	var stopped *resourcev2.ResourceOperationError
	if !errors.Is(err, errFixBlocked) || !errors.As(err, &stopped) {
		return nil, false
	}
	return stopped.Suggestions, true
}

// QuestionExpired says that a run was not made because nobody answered its question in time.
func QuestionExpired(err error) bool {
	var expired expiredConfirmationError
	return errors.As(err, &expired)
}

// The object may move while the person is asked. The second dry run is held to the revision of the first, must answer with it,
// and may change nothing else and warn of nothing else: all redacted changes are compared, those the view left out included.
func (h *Hub) recheckFix(ctx context.Context, plugin string, action *preparedAction, first *fixRun, recording Recording) error {
	preview, err := h.previewFix(ctx, plugin, action)
	if err != nil {
		return err
	}
	current := preview.Changes
	unseen := func(warning string) bool { return !slices.Contains(first.warnings, warning) }
	if preview.Revision != first.revision || slices.ContainsFunc(action.warnings, unseen) {
		return errFixChanged
	}
	if !slices.Equal(first.changes, current) {
		// The object is the one that was approved, and one dry run states no values: nothing says it changed.
		if slices.EqualFunc(first.changes, current, sameButUntold) {
			return &resourcev2.ResourceOperationError{
				Code: applyConflictCode, Title: "Fix not compared", Message: "The preview could not be compared with the one that was approved.",
				Suggestions: nil, Fields: nil, Err: errFixUncompared,
			}
		}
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
