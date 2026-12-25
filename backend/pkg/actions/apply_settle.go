package actions

import (
	"context"
	"maps"
	"slices"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// applyMovedSentence closes a question of an apply that the object no longer answers.
const applyMovedSentence = "The object changed. Review again."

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
	moved := resourcev2.NewError(applyConflictCode, applyMovedSentence)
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
