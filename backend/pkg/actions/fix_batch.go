package actions

import (
	"cmp"
	"context"
	"errors"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Several findings of one fix are asked about once: the road of an action on chosen objects, with the plan made by the
// host from a dry run of each finding's own action. Each is then written by that action, held to the revision that the
// dry run after the yes answered, and recorded with its own origin.

// MaxFixes is the most findings that one question fixes.
const MaxFixes = resourcev2.MaxPlanTargets

const (
	noFixesToRun   = "Nothing can be fixed now."
	tooManyToList  = "It would change more than can be listed."
	fixesAskedMore = "They kept changing. Choose it again."
	// SnoozedFix is why a finding that a person put away is left out.
	SnoozedFix = "It is snoozed."
	// ClearedFix and GoneFix are why a finding needs no write any more: neither is one that could not be fixed.
	ClearedFix = "The check does not fire on it now."
	GoneFix    = "The object is gone."
	deniedFix  = "The provider does not allow this action on it."
	askerGone  = "It changed since the yes, and the window that asked was closed or reloaded, so it could not be asked again."
	lostSight  = "The findings could not be checked any more, so the rest were not tried."
	replaced   = "The connection or its plugin changed, so the rest were not tried."
)

// FixMember is one finding's run of a [Hub.RunFixes].
type FixMember struct {
	Request resourcev2.ActionRequest
	// Run is as [Hub.RunFix] takes it. Fence runs for this member just before its write, after the yes.
	Run FixRun
	// Began is told the record of the run, before anything of it is written.
	Began    func(record string)
	Observer func(ActionSnapshot)
}

// FixSkipped is a finding that the question says is not fixed, and why.
type FixSkipped struct {
	Reference resourcev2.ResourceReference
	Reason    string
}

// FixesBeside are lines of the host's about findings that are not among a pass: the question says them before its list,
// and the record, or the answer where nothing was asked, at its end.
type FixesBeside struct {
	Question, Record []string
}

// FixPass makes the members of a run as the findings are now. It is called once for each question, and once more after
// each yes, which holds only where both answer the same. approved says that it is the call after a yes.
type FixPass func(ctx context.Context, approved bool) ([]FixMember, []FixSkipped, error)

// settledFixError is what the fence of a member answers where its finding needs no write any more.
type settledFixError struct {
	error

	why string
}

// SettledFix is the answer of a fence where nothing is left to fix, why being [ClearedFix] or [GoneFix]. A run of one
// fix is refused by it as by any other; one of several goes on, and does not count it as a failure.
func SettledFix(why string) error {
	return settledFixError{error: resourcev2.NewError("CONFLICT", why), why: why}
}

func (e settledFixError) Unwrap() error { return e.error }

// ErrFixUnread is what the fence of a member answers where the findings cannot be checked any more, as after a lost
// connection. A run of several ends there, and the rest are not tried.
var ErrFixUnread = resourcev2.NewError("CONFLICT", "Nothing can be said of it now.")

// FixesOutcome is how a run of several fixes ended: the record of the last question, and what the host says where there
// is none.
type FixesOutcome struct {
	Record  string
	Message string
	// Done says that a run ended with nothing left to fix of what was chosen.
	Done bool
}

// fixTarget is one member with what its dry run answered.
type fixTarget struct {
	member FixMember
	fix    *fixRun
	shown  access.PlannedTarget
	// request is the member's with the revision of the dry run, which the write is held to.
	request resourcev2.ActionRequest
}

type fixPass struct {
	targets []fixTarget
	left    []access.PlannedLeft
	pin     bulkPin
	// group is what the batch is admitted as, and question the first member's, as the single run's would be.
	question    access.Confirmation
	displayName string
}

// RunFixes asks once about several fixes of one action on one connection, and runs those that the person said yes to,
// one after another. A member whose dry run fails is left out and named; after the yes each is made and previewed again,
// and where anything differs the person is asked again.
func (h *Hub) RunFixes(ctx context.Context, plugin string, build FixPass, beside FixesBeside) (FixesOutcome, error) {
	var outcome FixesOutcome
	window := windowOf(ctx)
	ctx = context.WithValue(ctx, approvedKey{}, false)
	asking, left := context.WithCancel(ctx)
	defer left()
	defer context.AfterFunc(window, left)()
	for round := range maxPlanRounds {
		pass, err := h.fixesPass(asking, plugin, build, false)
		if err != nil {
			return outcome, err
		}
		if len(pass.targets) == 0 {
			outcome.Message = nothingToFix(pass.left, beside.Record)
			return outcome, nil
		}
		planProgress(ctx, 0, 0)
		if round == 0 {
			if asking, err = h.askingFixes(asking, plugin, &pass.targets[0].request); err != nil {
				return outcome, err
			}
		}
		last := outcome.Record
		outcome, err = h.askAndFix(asking, window, plugin, build, pass, beside, round > 0, round != maxPlanRounds-1)
		outcome.Record = cmp.Or(outcome.Record, last)
		if !errors.Is(err, errPlanMoved) || askerIsGone(ctx, window) {
			return outcome, err
		}
	}
	outcome.Message = fixesAskedMore
	return outcome, nil
}

// askingFixes holds a question of several to the pause of that of one fix ([Hub.askingFix]), by the action alone: another
// press may choose other findings of it. request is that of any of them.
func (h *Hub) askingFixes(ctx context.Context, plugin string, request *resourcev2.ActionRequest) (context.Context, error) {
	var place resourcev2.ActionRequest
	place.Action, place.Route, place.Input.Kind = request.Action, request.Route, valueKindNull
	ctx, _, err := h.askingFix(ctx, plugin, place)
	return ctx, err
}

// fixesPass is the members as they are now, each with its dry run.
func (h *Hub) fixesPass(ctx context.Context, plugin string, build FixPass, approved bool) (*fixPass, error) {
	members, skipped, err := build(ctx, approved)
	if err != nil {
		return nil, err
	}
	if len(members) > MaxFixes {
		return nil, resourcev2.NewError("INVALID_REQUEST", "Too many findings for one question.")
	}
	pass := new(fixPass)
	var denied []int
	if len(members) != 0 {
		requests, invalid := fixRequests(ctx, members)
		if invalid != nil {
			return nil, invalid
		}
		var unpinned bulkPin
		_, pin, displayName, release, refused := h.checkBulkSet(ctx, plugin, requests, unpinned)
		if refused != nil {
			return nil, refused
		}
		defer release()
		if denied, err = h.deniedChildren(ctx, plugin, requests, pin.ActionObservation); err != nil {
			return nil, err
		}
		pass.pin, pass.displayName = pin, displayName
	}
	for _, one := range skipped {
		pass.left = append(pass.left, plannedLeft(pass.displayName, one.Reference, one.Reason))
	}
	for i := range members {
		if slices.Contains(denied, i) {
			pass.left = append(pass.left, plannedLeft(pass.displayName, members[i].Request.Reference, deniedFix))
			continue
		}
		if failed := h.previewMember(ctx, plugin, &members[i], pass); failed != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			pass.left = append(pass.left, plannedLeft(pass.displayName, members[i].Request.Reference, h.whyLeft(plugin, failed)))
		}
	}
	return pass, nil
}

// whyLeft is why the dry run of a finding left it out. The consent window draws the reasons of a host's plan as the
// host's words: a sentence of the plugin's is quoted as its own, as are the blockers that its dry run found, which say
// what its provider refused.
func (h *Hub) whyLeft(plugin string, failed error) string {
	why := apperror.ForResource(failed, "").Detail
	words, quoted := "", false
	if blockers, blocked := FixBlocked(failed); blocked {
		words, quoted = apperror.PublicText(strings.Join(blockers, " "), apperror.MaxDetail)
	} else {
		var said pluginDryRunError
		var own *resourcev2.ResourceOperationError
		if errors.As(failed, &said) && errors.As(said.error, &own) {
			// A class that shows the host's words alone shows none of the plugin's.
			words, quoted = apperror.PublicText(own.Message, apperror.MaxDetail)
			quoted = quoted && words == why
		}
	}
	if !quoted {
		return why
	}
	return pluginSaid(h.shownName(plugin), words)
}

// shownName is the name of a plugin as a person reads it, its id where it has none.
func (h *Hub) shownName(plugin string) string {
	if h.pluginNames != nil {
		if named, shown := apperror.PublicText(h.pluginNames(plugin), subjectLabelRunes); shown {
			return named
		}
	}
	return plugin
}

// nothingToFix says that nothing was asked about, and each reason why.
func nothingToFix(left []access.PlannedLeft, said []string) string {
	why := []string{noFixesToRun}
	for _, one := range left {
		if !slices.Contains(why, one.Reason) {
			why = append(why, one.Reason)
		}
	}
	return strings.Join(append(why[:min(len(why), mostSaid+1)], said...), " ")
}

// fixRequests holds the members to one action on one connection and type, each on another object.
func fixRequests(ctx context.Context, members []FixMember) ([]resourcev2.ActionRequest, error) {
	requests := make([]resourcev2.ActionRequest, len(members))
	seen := map[string]bool{}
	var common string
	for i := range members {
		request := members[i].Request
		if members[i].Run.Origin.Validate() != nil || members[i].Run.Fence == nil || !fixable(&request) {
			return nil, resourcev2.NewError("INVALID_REQUEST", "Only a finite change of one resource, with a dry run and a fence, runs as a fix.")
		}
		digest, _, err := validateBulkMember(ctx, request)
		if err != nil {
			return nil, err
		}
		// What destroys is asked with what depends on its object, which one question over several does not count.
		if request.ExpectedDescriptor.Effect != sdkaction.EffectWrite {
			return nil, resourcev2.NewError("UNSUPPORTED", "A fix that destroys something is run one at a time.")
		}
		key, err := resourcev2.AddressKey(request.Reference.Address)
		if err != nil {
			return nil, err
		}
		if i == 0 {
			common = digest
		} else if digest != common || !sameBulkRouteAndType(members[0].Request, request) || seen[key] {
			return nil, resourcev2.NewError("INVALID_REQUEST", "The fixes must run one action on different objects of one type.")
		}
		seen[key] = true
		requests[i] = request
	}
	return requests, nil
}

// fixContext is the context of one member, as [Hub.RunFix] makes that of its run.
func fixContext(ctx context.Context, run *FixRun) context.Context {
	ctx = WithRunContext(WithOrigin(ForFix(ctx), run.Origin), run.Context)
	return context.WithValue(ctx, fixHooksKey{}, fixHooks{fence: run.Fence, final: run.Final, notes: run.Notes, shortened: run.Shortened})
}

// previewMember adds one member to the pass by the dry run of its action.
func (h *Hub) previewMember(ctx context.Context, plugin string, member *FixMember, pass *fixPass) error {
	admitted, err := h.admitBulkChild(fixContext(ctx, &member.Run), plugin, member.Request)
	if err != nil {
		return err
	}
	action, cleanup, err := h.prepareBulkAction(admitted, plugin, member.Request, pass.pin, func(action preparedAction) error {
		return h.validateActionDispatch(action.Context, plugin, action, false)
	})
	if err != nil {
		return err
	}
	defer cleanup()
	fix, err := h.prepareFix(action.Context, plugin, &action, &member.Run.Origin)
	if err != nil {
		return err
	}
	if fix.reason.OmittedChanges != 0 {
		return resourcev2.NewError("UNSUPPORTED", tooManyToList)
	}
	descriptor := action.Request.ExpectedDescriptor
	parameters, err := QuestionParameters(descriptor, action.Request.Input)
	if err != nil {
		return err
	}
	notes := make([]string, 0, len(fix.reason.Notes)+len(fix.reason.Warnings))
	for _, note := range fix.reason.Notes {
		notes = append(notes, note.Text)
	}
	// What the dry run warns of stands at its own object: one list of all would not say which rolls out what.
	for _, warning := range fix.reason.Warnings {
		notes = append(notes, pluginSaid(h.shownName(plugin), warning))
	}
	address := action.Request.Reference.Address
	pass.targets = append(pass.targets, fixTarget{
		member: *member, fix: fix, request: action.Request,
		shown: access.PlannedTarget{
			Kind: consentText(action.Type.DisplayName, subjectLabelRunes), ID: address.ID, Scope: plannedScope(address), Chosen: true,
			Changes: fix.reason.Changes, Parameters: parameters, Notes: notes,
		},
	})
	if len(pass.targets) == 1 {
		stamp, unstamped := sourceStamp(action.Context, action.source)
		if unstamped != nil {
			return unstamped
		}
		if pass.question, err = h.actionQuestion(action.Context, plugin, &action, nil, stamp); err != nil {
			return err
		}
	}
	return nil
}

// askAndFix asks about one pass and writes it. asking ends what is done before the writes.
func (h *Hub) askAndFix(
	asking, window context.Context, plugin string, build FixPass, pass *fixPass, beside FixesBeside, again, more bool,
) (FixesOutcome, error) {
	var outcome FixesOutcome
	confirmation, requests := fixQuestion(pass, again)
	confirmation.Planned.Dangers = beside.Question
	admitted, err := h.admitBulkChild(asking, plugin, requests[0])
	if err != nil {
		return outcome, err
	}
	origins := make([]*access.Origin, len(pass.targets))
	for i := range pass.targets {
		origins[i] = &pass.targets[i].member.Run.Origin
	}
	admitted = context.WithValue(admitted, batchOriginsKey{}, origins)
	// The question ends with the plugin's process.
	parent, children, approval, err := h.confirmBatch(admitted, pass.pin.key.stamp.Generation, confirmation, requests, nil)
	if parent == nil {
		return outcome, err
	}
	outcome.Record = parent.Current().ID
	if err != nil {
		// The question was held back when its turn came.
		if ask := pageAskIn(asking); ask != nil && ask.held.Load() > 0 {
			err = pagePaused(ask)
		}
		return outcome, err
	}
	defer approval.end()
	approval.outliveWindow(requests)
	// The call of the window tells of a stop too.
	defer context.AfterFunc(window, func() {
		if pressStopped(window) {
			approval.batch.stop()
		}
	})()
	// The person said yes: what is made again after it is the run's own time, and no question that waits.
	parent.Observe(ActionSnapshot{Sequence: 1, Event: plannedEvent(sdkaction.EventReady), Terminal: false, ResultUnavailable: false})
	// What is made again has its own time, with that of a dry run for each: a person who reads many objects may have
	// taken most of the question's.
	after, done := context.WithTimeout(approval.pending.ctx, confirmationTimeout+time.Duration(len(pass.targets))*actionPreviewDeadline)
	defer done()
	approval.ctx = after
	// The yes was to what was shown: each is made and previewed again, and the writes are those of the second.
	now, err := h.fixesPass(approval.ctx, plugin, build, true)
	// Another system behind the connection, or another binding of it, may read the same: the yes was not to it.
	if err == nil && (!sameFixes(pass, now) || !sameSource(pass.pin.key.stamp, now.pin.key.stamp, &requests[0])) {
		err = errPlanMoved
	}
	var writeCtx context.Context
	if err == nil {
		writeCtx, err = approval.commit()
	}
	if err != nil {
		switch {
		case errors.Is(err, errPlanMoved) && askerIsGone(asking, window) && !pressStopped(window):
			nobodyToAsk(parent, children)
		case more && errors.Is(err, errPlanMoved):
			takenOver(parent, children)
		default:
			finishBatchRefusal(approval.ctx, parent, children, err)
		}
		return outcome, err
	}
	// The yes was to all of them: only a stop ends them, and not the end of the call that asked. A stop ends what is not
	// sent yet at once. What is sent is answered, as a bulk action's is, until the batch is cut; a plugin that can cancel
	// is asked to instead, and is waited for as long as the action may take.
	over, stopFollowing := context.WithCancel(writeCtx)
	defer stopFollowing()
	approval.batch.stopGently(stopFollowing)
	writeCtx = context.WithValue(writeCtx, batchOverKey{}, over)
	outcome.Message, outcome.Done = h.writeFixes(writeCtx, window, plugin, now, beside.Record, approval, parent, children)
	return outcome, nil
}

// fixQuestion is the question about a pass, which has at least one target.
func fixQuestion(pass *fixPass, again bool) (access.Confirmation, []resourcev2.ActionRequest) {
	first := &pass.targets[0]
	confirmation := pass.question
	descriptor := first.request.ExpectedDescriptor
	planned := &access.Planned{
		Dangers: nil, Targets: make([]access.PlannedTarget, len(pass.targets)), Left: pass.left,
		Stops: false, Warnings: nil, OwnAccess: false, Again: again, OfHost: true,
	}
	requests := make([]resourcev2.ActionRequest, len(pass.targets))
	for i := range pass.targets {
		target := &pass.targets[i]
		planned.Targets[i], requests[i] = target.shown, target.request
	}
	name := first.request.Reference.Address.ID
	if len(requests) > 1 {
		name = "(" + strconv.Itoa(len(requests)) + " selected)"
		subject := invocation.Target{
			Provider: confirmation.Target.Provider, Connection: first.request.Route.Connection,
			ResourceType: first.request.Reference.Address.Type, Object: first.request.Reference.Address.ID,
			Action: first.request.Action, Scope: nil,
		}
		confirmation.Subject = resourceSubject(subject, pass.displayName, len(requests))
	}
	title := descriptor.Label
	if text := descriptor.Confirmation; text != nil {
		title = cmp.Or(text.Title, title)
		confirmation.Message = strings.ReplaceAll(text.Message, namePlaceholder, name)
	}
	SetPlainTitle(&confirmation, title, descriptor.Label, name)
	reason := first.fix.reason
	confirmation.ArgumentsJSON, confirmation.Parameters, confirmation.Stage = "{}", nil, stageActionPlan
	confirmation.Planned, confirmation.Origin = planned, nil
	// What the first object's own question says of it alone is not said of them all.
	confirmation.Facts, confirmation.DependentCounts, confirmation.LinkedEvidence = nil, nil, nil
	//nolint:exhaustruct // Each object's changes and notes are the plan's own rows.
	confirmation.Context = &access.RunContext{CheckID: reason.CheckID, CheckTitle: reason.CheckTitle, SuggestedBy: reason.SuggestedBy}
	return confirmation, requests
}

// sameFixes says whether a yes to first holds for now: the same findings, objects, changes and params, and the same
// words. It compares what the run of one fix holds to after its yes, not only what is listed: a value or a warning that
// the question hides, and the offer that the origin's hash binds. A newer revision alone asks nothing.
func sameFixes(first, now *fixPass) bool {
	if len(first.targets) != len(now.targets) || !reflect.DeepEqual(first.left, now.left) {
		return false
	}
	for i := range first.targets {
		a, b := &first.targets[i], &now.targets[i]
		if a.member.Run.Origin != b.member.Run.Origin || !reflect.DeepEqual(a.shown, b.shown) ||
			!reflect.DeepEqual(a.request.Reference, b.request.Reference) || !reflect.DeepEqual(a.request.Input, b.request.Input) ||
			!slices.Equal(a.fix.changes, b.fix.changes) || !slices.Equal(a.fix.warnings, b.fix.warnings) ||
			!slices.Equal(a.fix.reason.Warnings, b.fix.reason.Warnings) {
			return false
		}
	}
	return true
}

// writeFixes writes each member of the pass that the yes holds for, in order, and records what became of it. It answers
// what the record says of them, and whether nothing is left to fix.
func (h *Hub) writeFixes(
	ctx, window context.Context, plugin string, pass *fixPass, said []string, approval *batchApproval, parent Recording,
	children []Recording,
) (string, bool) {
	var tally batchTally
	tally.ofFixes = true
	name := objectNames(pass)
	// What a person snoozed has its own line among said: it is no finding that could not be fixed.
	left := slices.DeleteFunc(slices.Clone(pass.left), func(one access.PlannedLeft) bool { return one.Reason == SnoozedFix })
	reasons := batchReasons{total: len(children), names: nil, order: nil}
	// ended is why the run ends before the rest, empty while it goes on.
	ended := ""
	// The batch holds every stop, also one that came when the window was gone. It hears of a press stop a moment after
	// the press's call does.
	stopped := func() bool { return approval.batch.stopped.Load() || pressStopped(window) }
	for i, child := range children {
		if i >= len(pass.targets) || ended != "" || stopped() || ctx.Err() != nil || h.consentLifetime.Err() != nil {
			markBatchSkipped(child)
			tally.skipped++
			continue
		}
		target := &pass.targets[i]
		planProgress(ctx, i+1, len(children))
		target.member.Began(child.Current().ID)
		member := fixContext(ctx, &target.member.Run)
		// Nothing is sent yet, so the checks end with a stop.
		checking := fixContext(batchOver(ctx), &target.member.Run)
		var snapshot ActionSnapshot
		sent := false
		err := h.runHook(checking, target.request.Action, target.member.Run.Fence)
		if final := target.member.Run.Final; err == nil && final != nil {
			err = h.runHook(checking, target.request.Action, final)
		}
		if errors.Is(err, ErrFixUnread) {
			markBatchSkipped(child)
			tally.skipped++
			target.member.Observer(ActionSnapshot{Sequence: 1, Event: cancelledActionEvent(), Terminal: true, ResultUnavailable: false})
			ended = lostSight
			continue
		}
		var settled settledFixError
		if errors.As(err, &settled) {
			finishSettled(child, settled.why)
			target.member.Observer(ActionSnapshot{Sequence: 1, Event: cancelledActionEvent(), Terminal: true, ResultUnavailable: false})
			left = append(left, plannedLeft(target.shown.Kind, target.request.Reference, settled.why))
			continue
		}
		if err != nil {
			snapshot = finishBulkChildPredispatch(member, child, err)
		} else {
			// The revision is the host's to set, on the request as resolved.
			request := target.request
			request.ExpectedRevision = nil
			snapshot, sent = h.runBulkChild(member, plugin, request, target.request.ExpectedRevision, child, pass.pin, approval)
		}
		target.member.Observer(snapshot)
		countMember(&tally, &reasons, child, name(target.shown.ID, target.shown.Scope), snapshot, sent)
		// Each is tried: an answer that was lost is its member's own. A connection that is gone ends the rest.
		if snapshot.Event.Error != nil && snapshot.Event.Error.Code == actionResetRequired {
			ended = replaced
		}
	}
	tally.own = tally.own || stopped()
	tally.leave(left)
	tally.said = append(leftWords(left, name), said...)
	if why := untried(&tally, ended, parent); why != "" {
		tally.said = append(tally.said, why)
	}
	tally.reason = reasons.String()
	tally.stopped = ctx.Err() != nil || h.consentLifetime.Err() != nil
	title := parent.Current().Presentation.Title
	return tally.presentation(title).Message, tally.finish(parent, title) == sdkaction.EventComplete
}

// pressStopped says that the person stopped the run whose call is window. That call also ends when its window closes or reloads, which stops nothing.
func pressStopped(window context.Context) bool {
	return errors.Is(context.Cause(window), errPlanStopped)
}

// askerIsGone says that nobody can be asked again: the call that asked, which is window, is over, or its window is closed.
func askerIsGone(ctx, window context.Context) bool {
	asker, _ := invocation.PrincipalOf(ctx)
	return window.Err() != nil || asker.WindowLifetime().Err() != nil
}

// nobodyToAsk ends a run whose yes was to another plan than the one that holds now, where the window that would be asked again is gone.
func nobodyToAsk(parent Recording, children []Recording) {
	for _, child := range children {
		markBatchSkipped(child)
	}
	tally := batchTally{ofFixes: true, own: true, skipped: len(children), said: []string{askerGone}} //nolint:exhaustruct // The rest is zero.
	tally.finish(parent, parent.Current().Presentation.Title)
}

// leave counts the findings that nothing was written for, by what became of them.
func (t *batchTally) leave(left []access.PlannedLeft) {
	for _, one := range left {
		switch one.Reason {
		case ClearedFix:
			t.done++
		case GoneFix:
			t.gone++
		default:
			t.left++
		}
	}
}

// untried is why the rest were not tried, empty where all were, or where the person knows, as they stopped the run.
func untried(tally *batchTally, ended string, parent Recording) string {
	if tally.skipped == 0 || tally.own || stoppedByPerson(parent) {
		return ""
	}
	return ended
}

// finishSettled ends the run of a finding that needed no write any more: nothing was sent for it.
func finishSettled(child Recording, why string) {
	presentation := child.Current().Presentation
	presentation.Message = why + " Nothing was written."
	skipBatchRecording(child, presentation)
}

// objectNames names the objects of a pass in its record: with their scope where they stand in more than one, so that
// two of one name are told apart.
func objectNames(pass *fixPass) func(id string, scope []string) string {
	seen := map[string]bool{}
	for i := range pass.targets {
		seen[strings.Join(pass.targets[i].shown.Scope, ",")] = true
	}
	for _, one := range pass.left {
		seen[strings.Join(one.Scope, ",")] = true
	}
	several := len(seen) > 1
	return func(id string, scope []string) string {
		if !several || len(scope) == 0 {
			return id
		}
		values := make([]string, len(scope))
		for i, part := range scope {
			_, values[i], _ = strings.Cut(part, "=")
		}
		return id + " (" + strings.Join(values, ", ") + ")"
	}
}

// mostSaid is how many reasons, and names of one reason, a message lists.
const mostSaid = 5

// leftHeading is what became of the findings that nothing was written for, by the reason.
func leftHeading(reason string) string {
	switch reason {
	case ClearedFix:
		return "Already done, "
	case GoneFix:
		return "Gone, "
	default:
		return "Left out, "
	}
}

// leftWords says each reason that nothing was written for findings, with the objects it is of.
func leftWords(left []access.PlannedLeft, name func(id string, scope []string) string) []string {
	var reasons []string
	names := map[string][]string{}
	for _, one := range left {
		if names[one.Reason] == nil {
			reasons = append(reasons, one.Reason)
		}
		names[one.Reason] = append(names[one.Reason], name(one.ID, one.Scope))
	}
	// The record takes a message of a bounded length: a few of each, and how many more.
	var said []string
	for _, reason := range reasons[:min(len(reasons), mostSaid)] {
		of := names[reason]
		listed := strings.Join(of[:min(len(of), mostSaid)], ", ")
		if more := len(of) - mostSaid; more > 0 {
			listed += " and " + strconv.Itoa(more) + " more"
		}
		said = append(said, leftHeading(reason)+listed+": "+reason)
	}
	if more := len(reasons) - mostSaid; more > 0 {
		said = append(said, "Left out for "+strconv.Itoa(more)+" more reasons.")
	}
	return said
}
