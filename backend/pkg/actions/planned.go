package actions

import (
	"context"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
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
	// maxPlanRounds is how many questions one press asks at most: the plan, and the plans of what is left after writing.
	maxPlanRounds = 3
	planDeadline  = 30 * time.Second
	planOperation = "resource.Action"
	// stageActionPlan is the question about a plan's objects and changes.
	stageActionPlan = "action-plan"

	planAlreadySo = "Already so. Nothing was changed."
	planMoreToDo  = "There is more to do. Choose it again to see what."
)

var errPlanMoved = resourcev2.NewError("CONFLICT", "It changed while you were asked. Nothing was written. Choose it again.")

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
}

type plannedRun struct {
	consumer string
	action   *preparedAction
	chosen   []resourcev2.ResourceReference
	prepare  PreparePlanned
	lent     *lentRun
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
		a, b := &first.targets[i], &now.targets[i]
		if !reflect.DeepEqual(a.target.Reference, b.target.Reference) || !reflect.DeepEqual(a.target.Changes, b.target.Changes) ||
			!reflect.DeepEqual(a.before, b.before) || !reflect.DeepEqual(a.shown.Changes, b.shown.Changes) {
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
	sent := false
	defer func() {
		if retErr != nil {
			problem := apperror.ForResource(retErr, request.ID())
			problem.NotDispatched = !sent
			retErr = problem
		}
	}()
	if request.Principal().Kind() != invocation.KindWindow {
		return outcome, errBorrowedCaller
	}
	if err = h.runs.refuses(consumer, "", input.Route.Connection); err != nil {
		return outcome, err
	}
	ctx = context.WithValue(WithBorrowedRoute(ctx), plannedKey{}, true)
	action, cleanup, err := h.resolve(ctx, consumer, input, new(false))
	if err != nil {
		return outcome, err
	}
	defer cleanup()
	run, err := h.plannedRunOf(consumer, &action, prepare)
	if err != nil {
		return outcome, err
	}
	outcome, sent, err = h.planRounds(action.Context, run)
	return outcome, err
}

// plannedRunOf is what every round of a press holds to: the resolved action, its loan and what was chosen.
func (h *Hub) plannedRunOf(consumer string, action *preparedAction, prepare PreparePlanned) (*plannedRun, error) {
	lent := loanOf(action.Context)
	if lent == nil || lent.object == nil || h.planDelegator == nil || h.recorder == nil {
		return nil, resourcev2.DelegationNotActive()
	}
	if err := resourcev2.CheckActionChosen(action.Request, action.Request.ExpectedDescriptor); err != nil {
		return nil, err
	}
	if err := h.checkStart(action.Context, consumer, *action); err != nil {
		return nil, err
	}
	return &plannedRun{consumer: consumer, action: action, chosen: action.Request.Chosen, prepare: prepare, lent: lent}, nil
}

// planRounds plans, asks and writes, and plans again for what is left. sent says whether anything was written.
func (h *Hub) planRounds(ctx context.Context, run *plannedRun) (PlannedOutcome, bool, error) {
	var outcome PlannedOutcome
	sent := false
	for round := range maxPlanRounds {
		pass, err := h.planPass(ctx, run)
		if err != nil {
			// What was written stands, and a later plan that cannot be used says nothing against it.
			if round != 0 {
				outcome.Message = planMoreToDo
				return outcome, sent, nil
			}
			return outcome, sent, err
		}
		if !pass.writes() {
			pass.release()
			if round == 0 {
				outcome.Message = planAlreadySo
			}
			return outcome, sent, nil
		}
		record, written, err := h.askAndWrite(ctx, run, pass)
		pass.release()
		if record != nil {
			outcome.Record = record
		}
		sent = sent || written > 0
		switch {
		case err != nil && round != 0:
			return outcome, sent, nil
		case err != nil:
			return outcome, sent, err
		case written < len(pass.targets):
			return outcome, sent, nil
		}
	}
	outcome.Message = planMoreToDo
	return outcome, sent, nil
}

// planPass asks the plugin for its plan and holds it to what the host itself reads.
func (h *Hub) planPass(ctx context.Context, run *plannedRun) (*plannedPass, error) {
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
			blockers[i] = visibleText(blocker)
		}
		return nil, &resourcev2.ResourceOperationError{
			Code: applyConflictCode, Title: "It cannot run", Message: run.lent.plugins.Asks + " says it cannot run now.",
			Suggestions: blockers, Err: nil, Fields: nil,
		}
	}
	pass := &plannedPass{plan: plan, targets: nil, left: nil, dangers: nil}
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
		return none, unavailableAction()
	}
	request.DelegationToken = token
	plan, err := planner.PlanAction(ctx, request)
	retire()
	if err != nil {
		return none, err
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
	if _, err := run.lent.object(reference.Address); err != nil {
		return request, none, err
	}
	admitted, err := h.admitActionPolicy(ctx, applyAdmission, applyTarget(owner, request).Invocation(applyMutation))
	if err != nil {
		return request, none, err
	}
	apply, err := run.prepare(admitted, owner, request)
	if err != nil {
		if code := resourcev2.ErrorCode(err); code == "NOT_FOUND" || code == "RESET_REQUIRED" {
			err = resourcev2.NewError("CONFLICT", "An object is gone, or another one is in its place. Choose it again.")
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
		return none, resourcev2.NewError("CONFLICT", "An object changed while it was planned. Choose it again.")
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
	diff := write.diff(apply)
	if diff.unlisted() != 0 {
		return none, planRefusal("The plan changes more than the question can show.")
	}
	kind := consentText(apply.DisplayName, subjectLabelRunes)
	// The question's page shows what is hidden in a text of a plugin or an object, so each is handed over as it is.
	shown := access.PlannedTarget{Kind: kind, ID: address.ID, Scope: plannedScope(address), Chosen: false, Changes: applyRows(diff.changes)}
	pass.dangers = planDangers(pass.dangers, address, kind, shown.Changes, target.Changes)
	return plannedTarget{target: *target, request: request, write: write, apply: apply, before: before, shown: shown}, nil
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

// planDangers adds what the host says before the list: something removed, a value that is not shown, a right of access,
// or no replicas. rows are what the question shows of the changes.
func planDangers(dangers []string, address resourcev2.ResourceAddress, kind string, rows []access.Change, changes []resourcev2.PlanChange) []string {
	named := kind + " " + address.ID
	add := func(line string) {
		if !slices.Contains(dangers, line) {
			dangers = append(dangers, line)
		}
	}
	// A side that the change has and the row does not show is withheld: a secret, or what the host cannot tell from one.
	if slices.ContainsFunc(rows, func(row access.Change) bool {
		return row.Before == "" && row.Op != string(resourcev2.PlanAdd) || row.After == "" && row.Op != string(resourcev2.PlanRemove)
	}) {
		add("Values of " + named + " are not shown: they may be secret")
	}
	if strings.Contains(address.Type, "rbac.authorization.k8s.io") {
		add("Changes a right of access: " + named)
	}
	for i := range changes {
		change := &changes[i]
		switch {
		case change.Op == resourcev2.PlanRemove:
			add("Removes " + change.Path + " from " + named)
		case change.Path == "/spec/replicas" && change.Value != nil && (change.Value.Int == "0" || change.Value.Uint == "0"):
			add("Sets the replicas of " + named + " to 0")
		}
	}
	return dangers
}

func plannedEvent(kind sdkaction.EventType) ActionEventDTO {
	return ActionEventDTO{Type: kind, Data: nil, Error: nil, Activity: nil, Run: nil, refused: false, wroteNothing: false}
}

// askAndWrite asks the person about one plan and writes it. written counts the targets that are now as the plan said.
func (h *Hub) askAndWrite(ctx context.Context, run *plannedRun, pass *plannedPass) (*sdkactivity.Record, int, error) {
	action := run.action
	stamp, err := sourceStamp(ctx, action.source)
	if err != nil {
		return nil, 0, err
	}
	confirmation, requests, err := h.plannedQuestion(ctx, run, pass, stamp)
	if err != nil {
		return nil, 0, err
	}
	// The question ends with the plugin's process and with the lent connection, as with the window.
	lifetime, ended := context.WithCancel(action.source.Lifetime)
	defer ended()
	defer context.AfterFunc(ctx, ended)()
	parent, children, approval, err := h.confirmBatch(ctx, lifetime, confirmation, requests, nil)
	if parent == nil {
		return nil, 0, err
	}
	record := func() *sdkactivity.Record { return new(parent.Current()) }
	if err != nil {
		return record(), 0, err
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
		finishBatchRefusal(approval.ctx, parent, children, err)
		return record(), 0, err
	}
	defer now.release()
	writeCtx, cancel := context.WithCancel(writeCtx)
	defer cancel()
	defer context.AfterFunc(ctx, cancel)()
	parent.Observe(ActionSnapshot{
		Sequence: 1, Event: plannedEvent(sdkaction.EventReady),
		Terminal: false, ResultUnavailable: false,
	})
	written := h.writePlanned(writeCtx, run, approval, now, parent, children)
	return record(), written, nil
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
		Stops: descriptor.Accepts.Selection == sdkaction.SelectOne, Warnings: pass.plan.Warnings,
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

// writePlanned writes the targets in the plan's order, each once, and records what became of each. It answers how many
// are now as the plan said.
func (h *Hub) writePlanned(
	ctx context.Context, run *plannedRun, approval *batchApproval, now *plannedPass, parent Recording, children []Recording,
) int {
	var tally batchTally
	written, stop := 0, false
	one := run.action.Request.ExpectedDescriptor.Accepts.Selection == sdkaction.SelectOne
	reasons := batchReasons{total: len(children), names: nil, order: nil}
	for i := range children {
		child := children[i]
		if i >= len(now.targets) || stop || ctx.Err() != nil {
			markBatchSkipped(child)
			tally.skipped++
			continue
		}
		target := &now.targets[i]
		sent, err := h.writeTarget(ctx, run, approval, target, child)
		event := plannedEvent(sdkaction.EventComplete)
		if err != nil {
			caller, _ := invocation.FromContext(ctx)
			if event = failedActionEvent(err, caller.ID()); sent {
				event = nativeActionFailureEvent(err, caller.ID(), true)
			}
		}
		ended := ActionSnapshot{Sequence: 1, Event: event, Terminal: true, ResultUnavailable: false}
		if err != nil && !sent {
			presentation := child.Current().Presentation
			presentation.Message = "Not written: " + apperror.ForResource(err, "").Detail
			skipBatchRecording(child, presentation)
			tally.failed++
			reasons.add(target.shown.ID, apperror.ForResource(err, "").Detail)
			stop = one
			continue
		}
		if len(target.shown.Changes) == 0 {
			presentation := child.Current().Presentation
			presentation.Message = planAlreadySo
			event.Activity = &presentation
		}
		ended.Event = event
		recordActionSnapshot(child, ended)
		tally.add(snapshotOutcome(ended))
		if err == nil {
			written++
			continue
		}
		reasons.add(target.shown.ID, apperror.ForResource(err, "").Detail)
		stop = one
	}
	tally.reason = reasons.String()
	tally.stopped = ctx.Err() != nil || h.consentLifetime.Err() != nil
	tally.finish(parent, parent.Current().Presentation.Title)
	return written
}

// writeTarget sends the one write of a target, having asked again everything the yes rests on. sent says whether the
// write may have reached the owner: then only the owner's own words say how it ended, and it is never sent again.
func (h *Hub) writeTarget(
	ctx context.Context, run *plannedRun, approval *batchApproval, target *plannedTarget, child Recording,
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
	markDispatched(child)
	if _, err = target.apply.Dispatch(ctx, target.write.sent); err != nil {
		if resourcev2.ErrorCode(err) == applyConflictCode {
			return true, resourcev2.NewError(applyConflictCode, target.shown.ID+" changed before it was written.")
		}
		return true, err
	}
	return true, nil
}
