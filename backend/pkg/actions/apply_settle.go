package actions

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// applyMovedSentence closes a question of an apply that the object no longer answers.
const applyMovedSentence = "The object changed. Review again."

// applyUnreadSentence is said of an apply whose object could not be read: nothing was sent.
const applyUnreadSentence = "The resource could not be read, so nothing was saved."

func applyMoved() error { return resourcev2.NewError(applyConflictCode, applyMovedSentence) }

// ApplyUnsaved is a failure to read the object, or to check the write, before it was sent, as every caller can read it: one that goes by the class alone takes a timeout or a lost connection for
// a write that may have been made. A class that already says that nothing was written, and a cancellation, stay what they are.
func ApplyUnsaved(err error) error {
	switch resourcev2.ErrorCode(err) {
	case applyConflictCode, actionForbiddenCode, "UNAUTHORIZED", "NOT_FOUND", "UNSUPPORTED", "INVALID_REQUEST", "RESOURCE_LIMIT", actionResetRequired, actionDeclinedCode, actionCancelledCode:
		return err
	}
	if err == nil || errors.Is(err, context.Canceled) {
		return err
	}
	return invalidApply(applyUnreadSentence)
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

// applyQuestion is one write as it is to be asked about: the request on the object as it was read, the write made of it, and its change list.
type applyQuestion struct {
	request resourcev2.MutationRequest
	write   applyWrite
	review  applyReview
}

// questionOf makes the question of the edit on the object of the plan, or says why nobody is asked.
func questionOf(plan ApplyPlan, params resourcev2.Value, draft resourcev2.MutationRequest) (applyQuestion, error) {
	var question applyQuestion
	request, err := onto(plan, params, draft)
	if err != nil {
		return question, err
	}
	question.request, question.write = request, applyWriteOf(plan, request)
	// As after the yes (see settleApply): of a newer version the host cannot say what a write-only value holds.
	if *request.ExpectedRevision != *draft.ExpectedRevision && setsWriteOnly(plan.WriteOnly, question.write.sent) {
		return question, applyMoved()
	}
	question.review.sent = question.write.diff(plan)
	if refusal := cmp.Or(ownedRefusal(plan, request.Input), WriteOnlyRefusal(plan.WriteOnly, plan.Stored, question.write.sent.Patch), question.review.sent.refusal()); refusal != "" {
		return question, invalidApply(refusal)
	}
	return question, nil
}

// questionAnew makes the question again where the object has moved since the plan read it, and says whether it has.
func questionAnew(ctx context.Context, plan *ApplyPlan, params resourcev2.Value, draft resourcev2.MutationRequest, question *applyQuestion) (bool, error) {
	record, err := rereadApply(ctx, *plan)
	if err != nil {
		return false, ApplyUnsaved(err)
	}
	if *record.SourceRevision == plan.StoredRevision {
		return false, nil
	}
	if record.Representation != plan.Representation {
		return false, applyMoved()
	}
	plan.Stored, plan.StoredRevision = record.Body, *record.SourceRevision
	*question, err = questionOf(*plan, params, draft)
	return true, err
}

// dryRunQuestion asks the plugin about the write. A dry run that answers a conflict of an object that has moved since it was read is made again on the
// object as it then is, and so is the question.
func dryRunQuestion(ctx context.Context, plan *ApplyPlan, params resourcev2.Value, draft resourcev2.MutationRequest, question *applyQuestion) error {
	for settled := 0; ; settled++ {
		err := reviewDryRun(ctx, *plan, question.write, question.request.Input, &question.review)
		if err == nil {
			return nil
		}
		if resourcev2.ErrorCode(err) == applyConflictCode && settled < applyResettles {
			moved, moveErr := questionAnew(ctx, plan, params, draft, question)
			if moveErr != nil {
				return moveErr
			}
			if moved {
				continue
			}
		}
		// A dry run that was cancelled or withdrawn says nothing of the edit.
		if flight, paged := plan.Context.Value(pageApplyFlightKey{}).(*pageApplyFlight); paged && ctx.Err() == nil {
			flight.refuseDryRun()
		}
		return err
	}
}

const (
	// applyConflictCode is the class of a write, or a comparison, that the object is no longer what it was for.
	applyConflictCode = "CONFLICT"
	// applyResettles is how often a write that the object moved under is settled again: a cluster may write status more often than a distant one can be
	// read and then written.
	applyResettles = 3
)

// dispatchApply sends the write that was settled. A plugin that answers a conflict wrote nothing: where the object then stands at another revision than
// the one sent, it moved between the read and the write, and the whole comparison is made again. It says whether a write may have happened.
func (h *Hub) dispatchApply(pluginID string, plan ApplyPlan, asked, write applyWrite, draft resourcev2.Value, review *applyReview) (bool, error) {
	for settled := 0; ; settled++ {
		_, err := plan.Dispatch(plan.Context, write.sent)
		if resourcev2.ErrorCode(err) != applyConflictCode || settled == applyResettles {
			return true, err
		}
		again, settleErr := settleApply(plan.Context, plan, asked, draft, review)
		if settleErr != nil {
			return false, settleErr
		}
		if *again.sent.ExpectedRevision == *write.sent.ExpectedRevision {
			return true, err
		}
		write = again
		if err = plan.Recheck(plan.Context, write.sent); err != nil {
			return false, err
		}
		if h.runs.Blocked(pluginID) {
			return false, unavailableAction()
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
	return plan.Reread(ctx)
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
