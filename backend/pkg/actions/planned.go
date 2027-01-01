package actions

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/writegate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// An action that accepts chosen objects (action.Descriptor.Accepts) is planned by its plugin and written by the host.
// The plugin is asked what it would change under a grant that reads and writes nothing, retired as its answer comes.
// The host reads each object it names itself, refuses what no plan may change, writes the question from those objects,
// and on the person's yes plans once more: it writes only where the second plan says the same about the same values.
// Nothing of a plan leaves the host but the lines of the question, and nothing the plugin says decides how a write ended.

// PreparePlanned reads one object of owner on a connection as the host's own apply does, and answers how to write it.
type PreparePlanned func(ctx context.Context, owner string, request resourcev2.MutationRequest) (ApplyPlan, error)

const (
	// maxPlanRounds is how many questions one press asks at most: the plan, the plans that took its place because it
	// changed while the person was asked, and the plans of what is left after writing.
	maxPlanRounds = 3
	// maxPlanAttempts is how often an object may move on under a plan, or under its write, before the run gives it up.
	maxPlanAttempts = 3
	planDeadline    = 30 * time.Second
	// maxRecordDetails is the most of its lines that a target's record keeps.
	maxRecordDetails = 16 << 10
	planOperation    = "resource.Action"
	// stageActionPlan is the question about a plan's objects and changes.
	stageActionPlan = "action-plan"

	planAlreadySo = "Already so. Nothing was changed."
	// maxSaidLeft is the most objects left out of a plan that writes nothing that are named one by one.
	maxSaidLeft = 8
	// maxQuoted is the most of a plugin's sentence that a refusal quotes, in runes.
	maxQuoted    = 300
	planMoreToDo = "There is more to do. Choose it again to see what."
)

var (
	errPlanMoved  = resourcev2.NewError("CONFLICT", "It changed while you were asked. Nothing was written. Try again.")
	errPlanBehind = resourcev2.NewError("CONFLICT", "An object changed while it was planned. Nothing was written. Try again.")
)

type plannedKey struct{}

// planned marks the one lane that runs an action that accepts chosen objects.
func planned(ctx context.Context) bool {
	marked, _ := ctx.Value(plannedKey{}).(bool)
	return marked
}

// PlannedOutcome is how a press on chosen objects ended: the record of the last run that was asked about, and what the
// host says where there is none or more.
type PlannedOutcome struct {
	Record  *sdkactivity.Record
	Message string
	// Sent says of each object a write was sent for what became of it, a line for each change that was made.
	Sent []string
}

type plannedRun struct {
	consumer string
	action   *preparedAction
	chosen   []resourcev2.ResourceReference
	prepare  PreparePlanned
	lent     *lentRun
	// ownAccess says that the plugin serves connections of its own, which the list of a plan does not cover.
	ownAccess bool
	// window is the call that pressed, until stop ends it.
	window context.Context
	stop   context.CancelCauseFunc
}

type plannedTarget struct {
	target  resourcev2.PlanTarget
	request resourcev2.MutationRequest
	write   applyWrite
	apply   ApplyPlan
	// before are the stored values at the changed paths: what a yes was given on.
	before []resourcev2.Value
	shown  access.PlannedTarget
}

type plannedPass struct {
	plan    resourcev2.ActionPlan
	targets []plannedTarget
	left    []access.PlannedLeft
	dangers []string
	// again says that the person was asked about a plan before, which no longer held at the yes.
	again bool
}

func (p *plannedPass) release() {
	if p == nil {
		return
	}
	for i := range p.targets {
		if release := p.targets[i].apply.Release; release != nil {
			release()
		}
	}
}

// writes says whether the pass would change anything.
func (p *plannedPass) writes() bool {
	return slices.ContainsFunc(p.targets, func(t plannedTarget) bool { return len(t.shown.Changes) != 0 })
}

// same says whether a yes to first holds for now: the same objects, the same changes to the same old values, and the
// same words. A newer revision alone asks nothing.
func samePass(first, now *plannedPass) bool {
	if len(first.targets) != len(now.targets) || !reflect.DeepEqual(first.left, now.left) ||
		!slices.Equal(first.plan.Warnings, now.plan.Warnings) || !slices.Equal(first.plan.Blockers, now.plan.Blockers) {
		return false
	}
	for i := range first.targets {
		if !sameTarget(&first.targets[i], &now.targets[i]) {
			return false
		}
	}
	return true
}

// RunPlanned runs an action that accepts chosen objects, for a window the host made. input names the owner's connection,
// the action with its pinned descriptor and input, and what was chosen.
func (h *Hub) RunPlanned(
	ctx context.Context, consumer string, input resourcev2.ActionRequest, prepare PreparePlanned,
) (_ PlannedOutcome, retErr error) {
	var outcome PlannedOutcome
	target, err := RunTarget(consumer, input)
	if err != nil {
		return outcome, apperror.ForResource(err, "")
	}
	ctx, err = h.host.Admit(ctx, planOperation, target)
	if err != nil {
		return outcome, err
	}
	defer h.host.Finish(ctx, &retErr)
	request, _ := invocation.FromContext(ctx)
	defer func() {
		if retErr != nil {
			problem := apperror.ForResource(retErr, request.ID())
			problem.NotDispatched = len(outcome.Sent) == 0
			retErr = problem
		}
	}()
	if request.Principal().Kind() != invocation.KindWindow {
		return outcome, errBorrowedCaller
	}
	if err = h.runs.refuses(consumer, ownerOf(input.ExpectedDescriptor), input.Route.Connection); err != nil {
		return outcome, err
	}
	// No yes comes with a call that plans: what a form's button or a window's dialog said yes to is not the list that the
	// host is about to write, which nobody has seen yet. Every round is asked.
	ctx = context.WithValue(context.WithValue(WithBorrowedRoute(ctx), plannedKey{}, true), approvedKey{}, false)
	action, cleanup, err := h.resolve(ctx, consumer, input, new(false))
	if err != nil {
		return outcome, err
	}
	defer cleanup()
	run, err := h.plannedRunOf(consumer, &action, prepare)
	if err != nil {
		return outcome, err
	}
	defer run.stop(nil)
	outcome, err = h.planRounds(action.Context, run)
	return outcome, err
}

// plannedRunOf is what every round of a press holds to: the resolved action, its loan and what was chosen.
func (h *Hub) plannedRunOf(consumer string, action *preparedAction, prepare PreparePlanned) (*plannedRun, error) {
	provider, ok := action.source.Provider.(resourcev2.Provider)
	if !ok {
		return nil, resourcev2.DelegationNotActive()
	}
	features, err := resourcev2.DetectFeatures(action.Context, provider)
	if err != nil {
		return nil, err
	}
	lent := loanOf(action.Context)
	if lent == nil || lent.object == nil || h.planDelegator == nil || h.recorder == nil {
		return nil, resourcev2.DelegationNotActive()
	}
	if err = resourcev2.CheckActionChosen(action.Request, action.Request.ExpectedDescriptor); err != nil {
		return nil, err
	}
	if err = h.checkStart(action.Context, consumer, *action); err != nil {
		return nil, err
	}
	window, stop := context.WithCancelCause(windowOf(action.Context))
	return &plannedRun{
		consumer: consumer, action: action, chosen: action.Request.Chosen, prepare: prepare, lent: lent,
		ownAccess: features.Has(resourcev2.FeatureConnections), window: window, stop: stop,
	}, nil
}

// planRounds plans, asks and writes, and plans again for what is left.
func (h *Hub) planRounds(ctx context.Context, run *plannedRun) (PlannedOutcome, error) {
	var outcome PlannedOutcome
	// What only plans and asks ends with the window's call, or at the person's stop, also after a yes, from which the
	// run itself goes on: nothing is planned or asked for a person who left.
	asking, left := context.WithCancel(ctx)
	defer left()
	defer context.AfterFunc(run.window, left)()
	// wrote says that the press has written something, and moved that the plan asked about last no longer held at its yes.
	wrote, moved := false, false
	for round := range maxPlanRounds {
		pass, err := h.planPass(asking, run)
		if err != nil {
			// What was written stands, and a later plan that cannot be used says nothing against it.
			if wrote {
				outcome.Message = planMoreToDo
				return outcome, nil
			}
			return outcome, err
		}
		if !pass.writes() {
			pass.release()
			if !wrote {
				outcome.Message = nothingToWrite(run.lent.plugins.Asks, pass.plan, pass.left)
			}
			return outcome, nil
		}
		// The window stops saying what it said of the run before: a question of the host's is open.
		planProgress(ctx, 0, 0)
		pass.again = moved
		another := round != maxPlanRounds-1
		record, written, sent, err := h.askAndWrite(ctx, asking, run, pass, another)
		pass.release()
		if record != nil {
			outcome.Record = record
		}
		outcome.Sent = append(outcome.Sent, sent...)
		wrote = wrote || written > 0 || len(sent) > 0
		moved = errors.Is(err, errPlanMoved)
		switch {
		// The yes was to another plan than the one that holds now: nothing of it was written, and that one is asked about.
		case moved && another && run.window.Err() == nil:
			continue
		case err != nil && wrote:
			// The last yes came too late: without this only the record would say that it wrote nothing.
			if moved {
				outcome.Message = planMoreToDo
			}
			return outcome, nil
		case err != nil:
			return outcome, err
		// A person who cancelled is asked nothing more.
		case written < len(pass.targets), run.window.Err() != nil:
			return outcome, nil
		}
	}
	outcome.Message = planMoreToDo
	return outcome, nil
}

// planPass asks the plugin for its plan and holds it to what the host itself reads. An object that moved on between the
// plugin's read and the host's has it planned again.
func (h *Hub) planPass(ctx context.Context, run *plannedRun) (*plannedPass, error) {
	for attempt := 1; ; attempt++ {
		pass, err := h.planOnce(ctx, run)
		if !errors.Is(err, errPlanBehind) || attempt == maxPlanAttempts {
			return pass, err
		}
	}
}

func (h *Hub) planOnce(ctx context.Context, run *plannedRun) (*plannedPass, error) {
	kinds, err := h.readChosen(ctx, run)
	if err != nil {
		return nil, err
	}
	plan, err := h.askPlan(ctx, run)
	if err != nil {
		return nil, err
	}
	if len(plan.Blockers) != 0 {
		blockers := make([]string, len(plan.Blockers))
		for i, blocker := range plan.Blockers {
			blockers[i] = pluginSaid(run.lent.plugins.Asks, blocker)
		}
		return nil, &resourcev2.ResourceOperationError{
			Code: applyConflictCode, Title: "It cannot run", Message: run.lent.plugins.Asks + " says it cannot run now.",
			Suggestions: blockers, Err: nil, Fields: nil,
		}
	}
	pass := &plannedPass{plan: plan, targets: nil, left: nil, dangers: nil, again: false}
	if err = h.holdPlan(ctx, run, pass, kinds); err != nil {
		pass.release()
		return nil, err
	}
	return pass, nil
}

// readChosen reads each chosen object by the host's own read, before the plugin is told of it. It answers what the
// owner calls the type of each, by address.
func (h *Hub) readChosen(ctx context.Context, run *plannedRun) (map[string]string, error) {
	kinds := make(map[string]string, len(run.chosen))
	for _, reference := range run.chosen {
		_, apply, err := h.readPlanned(ctx, run, reference, nil)
		if err != nil {
			return nil, err
		}
		apply.Release()
		key, err := resourcev2.AddressKey(reference.Address)
		if err != nil {
			return nil, err
		}
		kinds[key] = apply.DisplayName
	}
	return kinds, nil
}

// holdPlan puts into pass each target that holds, and each chosen object that the plan leaves.
func (h *Hub) holdPlan(ctx context.Context, run *plannedRun, pass *plannedPass, kinds map[string]string) error {
	mentioned := make(map[string]bool, len(pass.plan.Targets)+len(pass.plan.Skipped))
	for i := range pass.plan.Targets {
		target := &pass.plan.Targets[i]
		key, err := resourcev2.AddressKey(target.Reference.Address)
		if err != nil {
			return err
		}
		mentioned[key] = true
		prepared, err := h.planTarget(ctx, run, pass, target)
		if err != nil {
			return err
		}
		_, prepared.shown.Chosen = kinds[key]
		pass.targets = append(pass.targets, prepared)
	}
	for i := range pass.plan.Skipped {
		skip := &pass.plan.Skipped[i]
		key, err := resourcev2.AddressKey(skip.Reference.Address)
		if err != nil {
			return err
		}
		mentioned[key] = true
		pass.left = append(pass.left, plannedLeft(kinds[key], skip.Reference, skip.Reason))
	}
	for _, reference := range run.chosen {
		key, err := resourcev2.AddressKey(reference.Address)
		if err != nil {
			return err
		}
		if !mentioned[key] {
			pass.left = append(pass.left, plannedLeft(kinds[key], reference, ""))
		}
	}
	return nil
}

// askPlan is the whole life of a plan's grant: made for the one call, and retired as it returns.
func (h *Hub) askPlan(ctx context.Context, run *plannedRun) (resourcev2.ActionPlan, error) {
	var none resourcev2.ActionPlan
	planner, ok := run.action.source.Provider.(resourcev2.ActionPlanner)
	if !ok {
		return none, actionRegistryUnsupported()
	}
	ctx, cancel := context.WithTimeout(ctx, planDeadline)
	defer cancel()
	defer watchCancellation(h.consentLifetime, cancel)()
	if err := run.lent.check(); err != nil {
		return none, err
	}
	if err := recheckActionPolicy(ctx); err != nil {
		return none, err
	}
	request := run.action.Request
	token, release, err := h.planDelegator(ctx, run.consumer, *request.ExpectedDescriptor, request.Route.Connection)
	if err != nil {
		return none, err
	}
	retire, published := h.grants.publish(h.consentLifetime, release)
	defer retire()
	defer clear(token)
	if !published {
		// Only the host's stop publishes no grant: the plan is called off, and refuses nobody.
		return none, context.Canceled
	}
	request.DelegationToken = token
	plan, err := planner.PlanAction(ctx, request)
	retire()
	if err != nil {
		return none, planFailed(run.lent.plugins.Asks, err)
	}
	// A provider that runs in this process is held to what one over the wire is.
	if err = resourcev2.ValidateActionPlan(plan); err != nil {
		return none, actionProtocolError("The plugin answered a plan that cannot be used.")
	}
	if err = resourcev2.CheckActionPlanSkips(plan.Skipped, run.chosen); err != nil {
		return none, actionProtocolError("The plugin answered a plan that cannot be used.")
	}
	return plan, nil
}

// readPlanned reads an object of the lent connection by the host's own read, at the incarnation reference names. A nil
// revision reads it at whatever revision it is by now.
func (h *Hub) readPlanned(
	ctx context.Context, run *plannedRun, reference resourcev2.ResourceReference, revision *string,
) (resourcev2.MutationRequest, ApplyPlan, error) {
	var none ApplyPlan
	route := run.action.Request.Route
	owner := run.action.Request.ExpectedDescriptor.ConnectionOwner
	empty := emptyPlanMap()
	request := resourcev2.MutationRequest{
		Route: route, Reference: reference, Operation: applyMutation, Input: empty, ExpectedRevision: revision,
		DryRun: false, Patch: nil,
	}
	// Before anything is read: the plugin is lent this type for what the action does, now.
	kind, err := run.lent.object(reference.Address)
	if err != nil {
		return request, none, err
	}
	admitted, err := h.admitActionPolicy(ctx, applyAdmission, applyTarget(owner, request).Invocation(applyMutation))
	if err != nil {
		return request, none, err
	}
	apply, err := run.prepare(admitted, owner, request)
	if err != nil {
		if code := resourcev2.ErrorCode(err); code == "NOT_FOUND" || code == "RESET_REQUIRED" {
			err = goneRefusal(run, kind, reference)
		}
		return request, none, err
	}
	return request, apply, nil
}

// planTarget holds one target of a plan to the object the host reads: on the owner's connection, of an accepted type
// lent for the write, at the incarnation and revision the planner read, with changes that fit it and that may be made.
func (h *Hub) planTarget(ctx context.Context, run *plannedRun, pass *plannedPass, target *resourcev2.PlanTarget) (_ plannedTarget, retErr error) {
	var none plannedTarget
	descriptor := run.action.Request.ExpectedDescriptor
	first, address := run.chosen[0].Address, target.Reference.Address
	if address.Provider != first.Provider || address.Authority != first.Authority {
		return none, planRefusal("The plan names an object of another connection.")
	}
	if !descriptor.Accepts.Takes(address.Type) {
		return none, planRefusal("The plan changes a type of object that the action does not accept: " + visibleText(address.Type) + ".")
	}
	request, apply, err := h.readPlanned(ctx, run, target.Reference, &target.Revision)
	if err != nil {
		return none, err
	}
	defer func() {
		if retErr != nil {
			apply.Release()
		}
	}()
	if apply.StoredRevision != target.Revision {
		return none, errPlanBehind
	}
	// The plugin was given the object without its write-only values, as every borrower is: it writes none of its type.
	if apply.WriteOnly.Everything || len(apply.WriteOnly.Paths) != 0 {
		return none, resourcev2.NewError("GRANT_DENIED", ApplyWriteOnlyRefusal)
	}
	draft, before, err := planDraft(apply.Stored, target.Changes, apply.ReadOnly)
	if err != nil {
		return none, err
	}
	request.Input, request.ExpectedRevision = draft, &apply.StoredRevision
	write := applyWriteOf(apply, request)
	rows, err := plannedRows(apply, draft, target.Changes, before)
	if err != nil {
		return none, err
	}
	kind := consentText(apply.DisplayName, subjectLabelRunes)
	// The question's page shows what is hidden in a text of a plugin or an object, so each is handed over as it is.
	shown := access.PlannedTarget{Kind: kind, ID: address.ID, Scope: plannedScope(address), Chosen: false, Changes: rows}
	pass.dangers = planDangers(pass.dangers, address, kind, rows, target.Changes, before)
	return plannedTarget{target: *target, request: request, write: write, apply: apply, before: before, shown: shown}, nil
}

// plannedRows are the question's lines of one target, from the plan itself. The new value is the plugin's own text and
// is always shown whole. The old one is the object's, and is withheld where the host would withhold it from an apply.
// A replace with what the object holds is no line.
func plannedRows(apply ApplyPlan, draft resourcev2.Value, changes []resourcev2.PlanChange, before []resourcev2.Value) ([]access.Change, error) {
	var rows []access.Change
	scope, sensitive := apply.scope(apply.Stored, draft)
	old := applyDiff{sensitive: sensitive} //nolint:exhaustruct // Only what says a value of the object.
	for i := range changes {
		change := &changes[i]
		if change.Op == resourcev2.PlanReplace && sameValue(before[i], *change.Value) {
			continue
		}
		row := access.Change{Path: change.Path, Op: string(change.Op), Before: "", After: ""}
		if change.Op != resourcev2.PlanAdd {
			at, hidden := scope, false
			for _, step := range planSteps(change.Path) {
				at = old.memberScope(at, step)
				hidden = hidden || at != nil && at.Hidden()
			}
			if !hidden {
				row.Before = old.shown(at, before[i])
			}
		}
		if change.Op != resourcev2.PlanRemove {
			shown, err := plannedValue(*change.Value)
			if err != nil {
				return nil, err
			}
			row.After = shown
		}
		rows = append(rows, row)
	}
	namePlanned(rows)
	return rows, nil
}

// plannedValue is a new value in whole, as the question shows it.
func plannedValue(value resourcev2.Value) (string, error) {
	native, err := resourcev2.NativeFromValue(value)
	if err == nil {
		var encoded []byte
		if encoded, err = json.Marshal(native); err == nil {
			return escapedText(encoded), nil
		}
	}
	return "", planRefusal("The plan writes a value that the question cannot show.")
}

func plannedScope(address resourcev2.ResourceAddress) []string {
	var scope []string
	for _, entry := range address.Scope {
		scope = append(scope, entry.Dimension+"="+entry.Value)
	}
	return scope
}

func plannedLeft(kind string, reference resourcev2.ResourceReference, reason string) access.PlannedLeft {
	return access.PlannedLeft{
		Kind: consentText(kind, subjectLabelRunes), ID: reference.Address.ID, Scope: plannedScope(reference.Address), Reason: reason,
	}
}

// planDangers adds what the host says before the list: a value that is not shown, a right of access,
// or no replicas. rows are what the question shows of the changes.
func planDangers(dangers []string, address resourcev2.ResourceAddress, kind string, rows []access.Change, changes []resourcev2.PlanChange,
	before []resourcev2.Value,
) []string {
	named := kind + " " + address.ID
	add := func(line string) {
		if !slices.Contains(dangers, line) {
			dangers = append(dangers, line)
		}
	}
	// An old value that the change has and the row does not show is withheld: a secret, or what cannot be told from one.
	if slices.ContainsFunc(rows, func(row access.Change) bool { return row.Before == "" && row.Op != string(resourcev2.PlanAdd) }) {
		add("Old values of " + named + " are not shown: they may be secret")
	}
	if strings.Contains(address.Type, "rbac.authorization.k8s.io") {
		add("Changes a right of access: " + named)
	}
	// A removal of one value has its own line in the list, and no second one here. A whole block that goes is said first.
	for i := range changes {
		change := &changes[i]
		switch {
		case change.Op == resourcev2.PlanRemove && (before[i].Kind == mcpMapKind || before[i].Kind == applyListKind):
			add("Removes all of " + dotted(planSteps(change.Path)) + " from " + named)
		case change.Path == "/spec/replicas" && change.Value != nil && (change.Value.Int == "0" || change.Value.Uint == "0"):
			add("Sets the replicas of " + named + " to 0")
		}
	}
	return dangers
}

func plannedEvent(kind sdkaction.EventType) ActionEventDTO {
	return ActionEventDTO{Type: kind, Data: nil, Error: nil, Activity: nil, Run: nil, refused: false, wroteNothing: false}
}

// askAndWrite asks the person about one plan and writes it. asking ends what is done before the writes; ctx is the run's,
// and the writes go on from it. more says that another question may follow this one. written counts the targets that are now as the plan said; sent says what became of those
// a write was sent for.
func (h *Hub) askAndWrite(
	ctx, asking context.Context, run *plannedRun, pass *plannedPass, more bool,
) (*sdkactivity.Record, int, []string, error) {
	action := run.action
	stamp, err := sourceStamp(asking, action.source)
	if err != nil {
		return nil, 0, nil, err
	}
	confirmation, requests, err := h.plannedQuestion(asking, run, pass, stamp)
	if err != nil {
		return nil, 0, nil, err
	}
	// The question ends with the plugin's process and with the lent connection, as with the window.
	lifetime, ended := context.WithCancel(action.source.Lifetime)
	defer ended()
	defer context.AfterFunc(ctx, ended)()
	parent, children, approval, err := h.confirmBatch(asking, lifetime, confirmation, requests, nil)
	if parent == nil {
		return nil, 0, nil, err
	}
	record := func() *sdkactivity.Record { return new(parent.Current()) }
	if err != nil {
		return record(), 0, nil, err
	}
	defer approval.end()
	// The yes was to what was shown: the plan is made again, and the writes are those of the second.
	now, err := h.planPass(approval.ctx, run)
	if err == nil && !samePass(pass, now) {
		err = errPlanMoved
	}
	var writeCtx context.Context
	if err == nil {
		writeCtx, err = approval.commit()
	}
	if err != nil {
		now.release()
		if more && errors.Is(err, errPlanMoved) {
			takenOver(parent, children)
		} else {
			finishBatchRefusal(approval.ctx, parent, children, err)
		}
		return record(), 0, nil, err
	}
	defer now.release()
	// A stop is the press's own Cancel: what is being written is not cut.
	approval.batch.stopGently(func() { run.stop(errPlanStopped) })
	writeCtx, cancel := context.WithCancel(writeCtx)
	defer cancel()
	defer context.AfterFunc(ctx, cancel)()
	parent.Observe(ActionSnapshot{
		Sequence: 1, Event: plannedEvent(sdkaction.EventReady),
		Terminal: false, ResultUnavailable: false,
	})
	written, sent := h.writePlanned(writeCtx, run.window, run, approval, now, parent, children)
	return record(), written, sent, nil
}

// plannedQuestion is the host's question about a plan, and the runs it would record, one for each object.
func (h *Hub) plannedQuestion(
	ctx context.Context, run *plannedRun, pass *plannedPass, stamp Stamp,
) (access.Confirmation, []resourcev2.ActionRequest, error) {
	var none access.Confirmation
	confirmation, err := h.actionQuestion(ctx, run.consumer, run.action, nil, stamp)
	if err != nil {
		return none, nil, err
	}
	descriptor := run.action.Request.ExpectedDescriptor
	planned := &access.Planned{
		Dangers: pass.dangers, Targets: nil, Left: pass.left,
		Stops: descriptor.Accepts.Selection == sdkaction.SelectOne, Warnings: pass.plan.Warnings, OwnAccess: run.ownAccess,
		Again: pass.again,
	}
	requests := make([]resourcev2.ActionRequest, len(pass.targets))
	for i := range pass.targets {
		planned.Targets = append(planned.Targets, pass.targets[i].shown)
		reference := pass.targets[i].target.Reference
		requests[i] = resourcev2.ActionRequest{
			Route: run.action.Request.Route, Reference: reference, Action: descriptor.ID,
			Input: run.action.Request.Input, ExpectedDescriptor: descriptor,
			TypeTarget: nil, OperationID: "", ExpectedRevision: nil, Chosen: nil, DelegationToken: nil,
		}
	}
	// The objects and their changes are the question's own rows: the arguments are what the action was given.
	input, err := run.action.Request.Input.MarshalJSON()
	if err != nil {
		return none, nil, resourcev2.NewError("INVALID_REQUEST", "The plan cannot be confirmed.")
	}
	name := "(" + strconv.Itoa(len(run.chosen)) + " selected)"
	if len(run.chosen) == 1 {
		name = run.chosen[0].Address.ID
	}
	if text := descriptor.Confirmation; text != nil {
		confirmation.Message = strings.ReplaceAll(text.Message, namePlaceholder, name)
		SetPlainTitle(&confirmation, text.Title, descriptor.Label, name)
	}
	confirmation.ArgumentsJSON, confirmation.Stage, confirmation.Planned = string(input), stageActionPlan, planned
	return confirmation, requests, nil
}

// takenOver ends the run of a question that another about the same press takes the place of: nothing is said against it.
func takenOver(parent Recording, children []Recording) {
	for _, child := range children {
		markBatchSkipped(child)
	}
	presentation := parent.Current().Presentation
	presentation.Message = "The plan changed. It was asked again."
	event := cancelledActionEvent()
	event.Activity = &presentation
	recordPredispatchSnapshot(parent, ActionSnapshot{Sequence: 1, Event: event, Terminal: true, ResultUnavailable: false})
}

// askerLeft is why the rest of a plan was not written.
const askerLeft = "The window that asked was closed or reloaded, so the rest were not written."

// writePlanned writes the targets in the plan's order, each once, and records what became of each. It answers how many
// are now as the plan said, and what became of those a write was sent for. window is the call that pressed: once it is
// over, by Cancel or a window that went, what is being written runs to its end and nothing more is sent.
func (h *Hub) writePlanned(
	ctx, window context.Context, run *plannedRun, approval *batchApproval, now *plannedPass, parent Recording, children []Recording,
) (int, []string) {
	var tally batchTally
	var wrote []string
	written, stop := 0, false
	one := run.action.Request.ExpectedDescriptor.Accepts.Selection == sdkaction.SelectOne
	reasons := batchReasons{total: len(children), names: nil, order: nil}
	for i := range children {
		child := children[i]
		if i >= len(now.targets) || stop || ctx.Err() != nil || window.Err() != nil {
			markBatchSkipped(child)
			tally.skipped++
			continue
		}
		target := &now.targets[i]
		lines := plannedLines(target.recorded())
		planProgress(ctx, i+1, len(children))
		sent, err := h.writeUnmoved(ctx, window, run, approval, now.plan.Warnings, target, child)
		event := plannedEvent(sdkaction.EventComplete)
		if err != nil {
			caller, _ := invocation.FromContext(ctx)
			if event = failedActionEvent(err, caller.ID()); sent {
				event = nativeActionFailureEvent(err, caller.ID(), true)
			}
		}
		// The record of a failed write says its error in place of its details: what was tried stands after it.
		if event.Error != nil {
			problem := *event.Error
			problem.Detail = strings.TrimSpace(problem.Detail + "\n" + lines)
			event.Error = &problem
		}
		ended := ActionSnapshot{Sequence: 1, Event: event, Terminal: true, ResultUnavailable: false}
		if err != nil && !sent {
			// A run that was cancelled before this object was sent skips it, as it does the ones after it.
			if window.Err() != nil {
				markBatchSkipped(child)
				tally.skipped++
				continue
			}
			notWritten(child, target, lines, err, &tally, &reasons)
			stop = one
			continue
		}
		// The record of each object says what the question said would change there, however its write ended.
		event.Activity = writtenPresentation(child, target, lines)
		ended.Event = event
		recordActionSnapshot(child, ended)
		tally.add(snapshotOutcome(ended))
		if sent {
			wrote = append(wrote, sentLines(target, event.Type)...)
		}
		if err == nil {
			written++
			continue
		}
		reasons.add(target.shown.ID, apperror.ForResource(err, "").Detail)
		stop = one
	}
	tally.reason = reasons.String()
	tally.stopped = ctx.Err() != nil || window.Err() != nil || h.consentLifetime.Err() != nil
	tally.own = pressStopped(window)
	if tally.skipped > 0 && window.Err() != nil && !tally.own && !stoppedByPerson(parent) {
		tally.own, tally.said = true, []string{askerLeft} // It is no failure of the run.
	}
	tally.finish(parent, parent.Current().Presentation.Title)
	return written, wrote
}

// sentLines say what became of a target that a write was sent for, always in a line at least: the changes made, cleaned
// as its record's are, or in the host's words that it was not written or that this is not known. Nothing is read back
// from the record: a store that is full, or cannot save, keeps no text of it.
func sentLines(target *plannedTarget, ended sdkaction.EventType) []string {
	object := plannedObject(target.shown.Kind, target.shown.ID, target.shown.Scope)
	switch ended {
	case sdkaction.EventComplete:
		var lines []string
		for line := range strings.Lines(agentout.Redact(plannedLines(target.recorded()))) {
			lines = append(lines, object+": "+strings.TrimSuffix(line, "\n"))
		}
		if len(lines) == 0 {
			return []string{object + ": written."}
		}
		return lines
	case sdkaction.EventUnknown:
		return []string{object + ": not known whether it was written."}
	case sdkaction.EventError, sdkaction.EventCancelled, sdkaction.EventReady, sdkaction.EventProgress, sdkaction.EventAffected:
	}
	return []string{object + ": not written."}
}

// goneRefusal is for an object that is not the one that was named. One that the person chose ends the run for good: it is
// not a conflict, after which the window keeps the action's form to be sent again. One that they did not is the plan's,
// whose next one may leave it out, and its name is the plugin's own text.
func goneRefusal(run *plannedRun, kind string, reference resourcev2.ResourceReference) error {
	chosen := slices.ContainsFunc(run.chosen, func(one resourcev2.ResourceReference) bool {
		return reflect.DeepEqual(one, reference)
	})
	address := reference.Address
	if !chosen {
		return resourcev2.NewError("CONFLICT", "An object that the plan changes is gone, or another one is in its place.")
	}
	return &resourcev2.ResourceOperationError{
		Code: "NOT_FOUND", Title: "Nothing was written",
		Message: plannedObject(consentText(kind, subjectLabelRunes), address.ID, plannedScope(address)) +
			" is gone, or another one is in its place. Choose it again.",
		Suggestions: nil, Err: nil, Fields: nil,
	}
}

// plannedObject names one object of a plan in a sentence of the host's.
func plannedObject(kind, id string, scope []string) string {
	object := kind + " " + visibleText(id)
	if len(scope) != 0 {
		object += " (" + visibleText(strings.Join(scope, ", ")) + ")"
	}
	return object
}

// nothingToWrite is what the window is told of a plan that writes nothing: that all is already so, only where the plan
// left no chosen object out, and else why each was left, a reason as the plugin's own words. A plan that says nothing of
// any object is said as that.
func nothingToWrite(plugin string, plan resourcev2.ActionPlan, left []access.PlannedLeft) string {
	if len(left) == 0 {
		return planAlreadySo
	}
	if len(plan.Targets) == 0 && len(plan.Skipped) == 0 {
		object := left[0].Kind + " " + visibleText(left[0].ID)
		if len(left) > 1 {
			object = strconv.Itoa(len(left)) + " objects"
		}
		return plugin + " plans no change of " + object + ". Nothing was changed."
	}
	said := []string{"Nothing was changed."}
	for i := range left {
		if i == maxSaidLeft {
			said = append(said, "And "+strconv.Itoa(len(left)-i)+" more.")
			break
		}
		object := left[i].Kind + " " + visibleText(left[i].ID)
		if left[i].Reason == "" {
			said = append(said, object+" is not in the plan.")
			continue
		}
		said = append(said, object+": "+pluginSaid(plugin, left[i].Reason))
	}
	return strings.Join(said, " ")
}

// pluginSaid quotes a plugin's words as the plugin's: its quotation marks cannot end the quote, and it is cut so that a
// sentence of the host's with it stays one that is shown.
func pluginSaid(plugin, words string) string {
	words = strings.NewReplacer("“", `"`, "”", `"`).Replace(visibleText(words))
	if cut := []rune(words); len(cut) > maxQuoted {
		words = string(cut[:maxQuoted]) + "…"
	}
	return plugin + " says: “" + words + "”"
}

// planFailed is a planner's own error with the host's title, its sentence quoted as the plugin's. Any other error says
// the host's words already.
func planFailed(plugin string, err error) error {
	var own *resourcev2.ResourceOperationError
	if !errors.As(err, &own) || own.Message == "" {
		return err
	}
	suggestions := make([]string, len(own.Suggestions))
	for i, suggestion := range own.Suggestions {
		suggestions[i] = pluginSaid(plugin, suggestion)
	}
	return &resourcev2.ResourceOperationError{
		Code: own.Code, Title: "It could not be planned", Message: pluginSaid(plugin, own.Message),
		// What it refused of the input, by its place: shown at the form's own fields, under the plugin's name.
		Suggestions: suggestions, Err: own, Fields: own.Fields,
	}
}

// writtenPresentation is how a record of a sent write, or of an object that needed none, is shown.
func writtenPresentation(child Recording, target *plannedTarget, lines string) *resourcev2.ActivityPresentation {
	presentation := child.Current().Presentation
	presentation.Details = lines
	if len(target.shown.Changes) == 0 {
		presentation.Message = planAlreadySo
	}
	return &presentation
}

// notWritten records an object that the host did not send a write for, and why.
func notWritten(child Recording, target *plannedTarget, lines string, err error, tally *batchTally, reasons *batchReasons) {
	why := apperror.ForResource(err, "").Detail
	presentation := child.Current().Presentation
	presentation.Message, presentation.Details = "Not written: "+why, lines
	skipBatchRecording(child, presentation)
	tally.failed++
	reasons.add(target.shown.ID, why)
}

// recorded are the question's rows as they may be saved, and told when all is over. Of an owner that resolves no schema only names and shapes judged the old
// values, which can miss a secret: the person who was asked saw them, and none is kept.
func (t *plannedTarget) recorded() []access.Change {
	if !t.apply.Unmarked {
		return t.shown.Changes
	}
	rows := slices.Clone(t.shown.Changes)
	for i := range rows {
		rows[i].Before = ""
	}
	return rows
}

// plannedLines are the question's lines of one target as its record keeps them.
func plannedLines(rows []access.Change) string {
	var lines strings.Builder
	for _, row := range rows {
		before, after := row.Before, row.After
		switch resourcev2.PlanOp(row.Op) {
		case resourcev2.PlanAdd:
			before = "nothing"
		case resourcev2.PlanRemove:
			after = "removed"
		case resourcev2.PlanReplace:
		}
		if before == "" {
			before = "not shown"
		}
		lines.WriteString(row.Name + ": " + before + " -> " + after + "\n")
	}
	// The record's own redaction takes out what looks secret, as of every run's words.
	text := lines.String()
	if len(text) > maxRecordDetails {
		text = strings.ToValidUTF8(text[:maxRecordDetails], "") + "…"
	}
	return text
}

// writeUnmoved writes a target, and where its object's revision alone moved before the write, plans again and writes
// under the new one: only where the plan still says the same of the same values, with the same warnings.
func (h *Hub) writeUnmoved(
	ctx, window context.Context, run *plannedRun, approval *batchApproval, warnings []string, target *plannedTarget, child Recording,
) (bool, error) {
	for attempt := 1; ; attempt++ {
		sent, err := h.writeTarget(ctx, window, run, approval, target, child)
		if resourcev2.ErrorCode(err) != applyConflictCode || attempt == maxPlanAttempts {
			return sent, err
		}
		// A conflict is the owner's refusal: nothing was written.
		replan, left := context.WithCancel(ctx)
		defer left()
		defer context.AfterFunc(window, left)()
		again, planErr := h.planPass(replan, run)
		if planErr != nil {
			return sent, err
		}
		defer again.release()
		fresh := again.target(target.target.Reference.Address)
		if fresh == nil || !slices.Equal(warnings, again.plan.Warnings) || !sameTarget(target, fresh) {
			return sent, err
		}
		target = fresh
	}
}

func (p *plannedPass) target(address resourcev2.ResourceAddress) *plannedTarget {
	for i := range p.targets {
		if reflect.DeepEqual(p.targets[i].target.Reference.Address, address) {
			return &p.targets[i]
		}
	}
	return nil
}

// sameTarget says whether a yes to a holds for b: the same object, the same changes to the same old values.
func sameTarget(a, b *plannedTarget) bool {
	return reflect.DeepEqual(a.target.Reference, b.target.Reference) && reflect.DeepEqual(a.target.Changes, b.target.Changes) &&
		reflect.DeepEqual(a.before, b.before) && reflect.DeepEqual(a.shown.Changes, b.shown.Changes)
}

// writeTarget sends the one write of a target, having asked again everything the yes rests on. sent says whether the
// write may have reached the owner: then only the owner's own words say how it ended, and it is never sent again.
func (h *Hub) writeTarget(
	ctx, window context.Context, run *plannedRun, approval *batchApproval, target *plannedTarget, child Recording,
) (bool, error) {
	if err := approval.check(ctx); err != nil {
		return false, err
	}
	if err := run.lent.check(); err != nil {
		return false, err
	}
	reference := target.target.Reference
	if _, err := run.lent.object(reference.Address); err != nil {
		return false, err
	}
	owner := run.action.Request.ExpectedDescriptor.ConnectionOwner
	if err := h.runs.refuses(owner, "", run.action.Request.Route.Connection); err != nil {
		return false, err
	}
	if len(target.shown.Changes) == 0 {
		return false, nil
	}
	// The write goes on the context its object was read on, which names the owner's connection as the host holds it: the
	// run's own context names the borrower's. It ends with the run and with the owner's plugin.
	written, cancel := context.WithTimeout(context.WithoutCancel(target.apply.Context), ExecutionDeadline)
	defer cancel()
	defer context.AfterFunc(ctx, cancel)()
	defer context.AfterFunc(target.apply.Lifetime, cancel)()
	ctx, err := h.admitActionPolicy(written, applyAdmission, applyTarget(owner, target.request).Invocation(applyMutation))
	if err != nil {
		return false, err
	}
	if err = target.apply.Recheck(ctx, target.write.sent); err != nil {
		return false, err
	}
	pass, err := h.gate.Ask(ctx, owner, target.write.sent.Route.Connection, writegate.Write)
	if err != nil {
		return false, err
	}
	// The last look before the send: planning again and the checks above may have outlasted the person's patience.
	if window.Err() != nil {
		return false, resourcev2.NewError("CANCELLED", "Cancelled before it was written.")
	}
	markDispatched(child)
	if _, err = target.apply.Dispatch(ctx, pass, target.write.sent); err != nil {
		if resourcev2.ErrorCode(err) == applyConflictCode {
			return true, resourcev2.NewError(applyConflictCode, target.shown.ID+" changed before it was written.")
		}
		return true, err
	}
	return true, nil
}
