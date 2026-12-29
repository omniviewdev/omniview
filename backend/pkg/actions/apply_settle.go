package actions

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/writegate"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// applyMovedSentence closes a question of an apply that the object no longer answers.
const applyMovedSentence = "The object changed. Review again."

// What is said of an apply that failed before it was sent: that its object could not be read, or, of anything after that, only that nothing was saved.
const (
	applyUnreadSentence  = "The resource could not be read, so nothing was saved."
	applyUnsavedSentence = "Nothing was saved."
)

func applyMoved() error { return resourcev2.NewError(applyConflictCode, applyMovedSentence) }

// ApplyUnread is a failure to read the object of an apply, as unsaved says it.
func ApplyUnread(err error) error { return unsaved(err, applyUnreadSentence) }

// unsaved is a failure before the write was sent, as every caller can read it: one that goes by the class alone takes a timeout or a lost connection for
// a write that may have been made. A class that already says that nothing was written, and a cancellation, stay what they are.
func unsaved(err error, sentence string) error {
	switch resourcev2.ErrorCode(err) {
	case applyConflictCode, actionForbiddenCode, "UNAUTHORIZED", "NOT_FOUND", "UNSUPPORTED", "INVALID_REQUEST", "RESOURCE_LIMIT", actionResetRequired, actionDeclinedCode, actionCancelledCode:
		return err
	}
	if err == nil || errors.Is(err, context.Canceled) {
		return err
	}
	return invalidApply(sentence)
}

// onto is the edit as it stands on the object as it was just read. An edit of that very revision is taken as it is. One of an earlier revision is put onto
// it, told apart from what changed since by the object as the caller read it: a place the edit changed must still hold what was read there. A cluster
// writes status at any moment, so a person's click is often a revision behind.
func onto(plan ApplyPlan, params resourcev2.Value, draft resourcev2.MutationRequest) (resourcev2.MutationRequest, error) {
	if *draft.ExpectedRevision == plan.StoredRevision {
		return draft, nil
	}
	edited, ok := rebase(params.Map[applyBaseParam], plan.Stored, draft.Input)
	if !ok {
		return draft, applyMoved()
	}
	draft.Input, draft.ExpectedRevision = edited, new(plan.StoredRevision)
	return draft, nil
}

// writeOnto is the edit on the object as it was just read (see onto) and the write made of it, for a review and for a question alike.
func writeOnto(plan ApplyPlan, params resourcev2.Value, draft resourcev2.MutationRequest) (resourcev2.MutationRequest, applyWrite, error) {
	request, err := onto(plan, params, draft)
	if err != nil {
		return request, applyWrite{}, err
	}
	write := applyWriteOf(plan, request)
	// As after the yes (see settleApply): of a newer version the host cannot say what a write-only value holds.
	if *request.ExpectedRevision != *draft.ExpectedRevision && setsWriteOnly(plan.WriteOnly, write.sent) {
		return request, write, applyMoved()
	}
	return request, write, nil
}

// applyQuestion is one write as it is to be asked about: the request on the object as it was read, the write made of it, and its change list.
type applyQuestion struct {
	request resourcev2.MutationRequest
	write   applyWrite
	review  applyReview
}

// questionOf makes the question of the edit on the object of the plan, or says why nobody is asked.
func questionOf(plan ApplyPlan, params resourcev2.Value, draft resourcev2.MutationRequest) (applyQuestion, error) {
	var question applyQuestion
	request, write, err := writeOnto(plan, params, draft)
	if err != nil {
		return question, err
	}
	question.request, question.write = request, write
	question.review.sent = question.write.diff(plan)
	// Only a question refuses what it could not show whole.
	shown := question.review.sent.refusal()
	if plan.unasked {
		shown = ""
	}
	if refusal := cmp.Or(ownedRefusal(plan, request.Input), WriteOnlyRefusal(plan.WriteOnly, plan.Stored, question.write.sent.Patch), shown); refusal != "" {
		return question, invalidApply(refusal)
	}
	return question, nil
}

// whileMoved runs attempt, a dry run of the edit on the object of the plan, and runs it again on the object as it then is while it answers a conflict and
// the object has moved since the plan read it. A review and a question follow this one rule.
func whileMoved(ctx context.Context, plan *ApplyPlan, attempt func() error) error {
	for settled := 0; ; settled++ {
		err := attempt()
		if resourcev2.ErrorCode(err) != applyConflictCode || settled == applyResettles {
			return err
		}
		record, readErr := rereadApply(ctx, *plan)
		switch {
		case readErr != nil:
			return readErr
		case *record.SourceRevision == plan.StoredRevision:
			return err
		case record.Representation != plan.Representation:
			return applyMoved()
		}
		plan.Stored, plan.StoredRevision = record.Body, *record.SourceRevision
	}
}

// dryRunQuestion asks the plugin about the write, as whileMoved does: the question is made again with each object that is dry-run.
func dryRunQuestion(ctx context.Context, plan *ApplyPlan, params resourcev2.Value, draft resourcev2.MutationRequest, question *applyQuestion) error {
	made := true
	var refused error
	err := whileMoved(ctx, plan, func() error {
		if !made {
			again, err := questionOf(*plan, params, draft)
			if err != nil {
				return err
			}
			*question = again
		}
		made = false
		refused = reviewDryRun(ctx, *plan, question.write, question.request.Input, &question.review)
		return refused
	})
	// A dry run that was cancelled or withdrawn says nothing of the edit.
	if flight, paged := plan.Context.Value(pageApplyFlightKey{}).(*pageApplyFlight); paged && ctx.Err() == nil && refused != nil && errors.Is(err, refused) {
		flight.refuseDryRun()
	}
	return err
}

const (
	// applyConflictCode is the class of a write, or a comparison, that the object is no longer what it was for.
	applyConflictCode = "CONFLICT"
	// applyResettles is how often a write that the object moved under is settled again: a cluster may write status more often than a distant one can be
	// read and then written.
	applyResettles = 3
)

// dispatchApply sends the write that was settled. A plugin that answers a conflict wrote nothing: where the object then stands at another revision than
// the one sent, it moved between the read and the write, and the whole comparison is made again. pass is for the first send, and each later one asks
// the gate again. It says whether a write may have happened.
func (h *Hub) dispatchApply(pluginID string, pass writegate.Pass, plan ApplyPlan, asked, write applyWrite, draft resourcev2.Value, review *applyReview) (bool, error) {
	// Nothing else ends a write that no window's call ends.
	ctx, cancel := context.WithTimeout(plan.Context, ExecutionDeadline)
	defer cancel()
	for settled := 0; ; settled++ {
		_, err := plan.Dispatch(ctx, pass, write.sent)
		if refusalClass(err) != applyConflictCode || settled == applyResettles {
			return true, err
		}
		again, settleErr := settleApply(ctx, plan, asked, draft, review)
		if settleErr != nil {
			return false, unsaved(settleErr, applyUnsavedSentence)
		}
		if *again.sent.ExpectedRevision == *write.sent.ExpectedRevision {
			return true, err
		}
		write = again
		if err = plan.Recheck(ctx, write.sent); err != nil {
			return false, unsaved(err, applyUnsavedSentence)
		}
		if err = h.runs.blockedRefusal(pluginID); err != nil {
			return false, err
		}
		if pass, err = h.gate.Ask(ctx, pluginID, write.sent.Route.Connection, writegate.Write); err != nil {
			return false, err
		}
	}
}

// settleApply reads the object again after the person's yes and answers the write to send. A question is about an object and the changes it listed, not
// about a version: a cluster writes status at any moment. An object still at the revision it was read at takes the write that was asked about. A newer one
// takes the same changes, put onto it and fenced by its revision, where the person would be shown exactly what they were shown: the same list and, after a
// dry run, the same differences of the server's. Anything else is a conflict, and nothing is sent.
func settleApply(ctx context.Context, plan ApplyPlan, asked applyWrite, draft resourcev2.Value, review *applyReview) (applyWrite, error) {
	record, err := rereadApply(ctx, plan)
	if err != nil {
		return asked, err
	}
	if *record.SourceRevision == *asked.sent.ExpectedRevision {
		return asked, nil
	}
	moved := applyMoved()
	edited, ok := rebase(plan.Stored, record.Body, draft)
	if !ok || record.Representation != plan.Representation {
		return asked, moved
	}
	plan.Stored = record.Body
	request := asked.sent
	request.Input, request.Patch, request.ExpectedRevision = edited, nil, record.SourceRevision
	write := applyWriteOf(plan, request)
	list := write.diff(plan)
	if (write.sent.Patch == nil) != (asked.sent.Patch == nil) || !list.same(review.sent) || ownedRefusal(plan, edited) != "" ||
		setsWriteOnly(plan.WriteOnly, write.sent) ||
		WriteOnlyRefusal(plan.WriteOnly, plan.Stored, write.sent.Patch) != "" {
		return asked, moved
	}
	if !review.checked {
		return write, nil
	}
	would, err := dryRunApply(ctx, plan, write.sent, edited)
	if err != nil {
		return asked, err
	}
	if server := plan.serverDiff(edited, would); !server.same(review.server) {
		return asked, moved
	}
	return write, nil
}

// rereadApply is the second read, under the bound of a dry run: a connection that died while the person was asked does not hold their yes.
func rereadApply(ctx context.Context, plan ApplyPlan) (resourcev2.Record, error) {
	ctx, cancel := context.WithTimeout(ctx, actionPreviewDeadline)
	defer cancel()
	record, err := plan.Reread(ctx)
	return record, ApplyUnread(err)
}

// same says that two change lists read alike to a person.
func (d *applyDiff) same(shown applyDiff) bool {
	return slices.Equal(d.changes, shown.changes) && d.omitted == shown.omitted && d.unshown == shown.unshown && d.merged == shown.merged
}

// rebase is draft, an edit of base, as an edit of now: each place the edit left alone is as now holds it, and each place it changed is as the edit holds
// it. It answers false where both changed one place. A map is compared member by member, and anything else, a list too, as a whole.
func rebase(base, now, draft resourcev2.Value) (resourcev2.Value, bool) {
	switch {
	case sameValue(base, draft):
		return now, true
	case sameValue(base, now):
		return draft, true
	case base.Kind != mcpMapKind || now.Kind != mcpMapKind || draft.Kind != mcpMapKind:
		return now, false
	}
	members := make(map[string]resourcev2.Value, len(now.Map))
	maps.Copy(members, now.Map)
	for _, key := range memberKeys(base.Map, draft.Map) {
		was, stored := base.Map[key]
		edited, kept := draft.Map[key]
		if stored == kept && (!stored || sameValue(was, edited)) {
			// The edit left it alone.
			continue
		}
		current, present := now.Map[key]
		switch {
		case stored == present && (!stored || sameValue(was, current)):
			if kept {
				members[key] = edited
			} else {
				delete(members, key)
			}
		case stored && kept && present:
			value, ok := rebase(was, current, edited)
			if !ok {
				return now, false
			}
			members[key] = value
		default:
			return now, false
		}
	}
	now.Map = members
	return now, true
}
