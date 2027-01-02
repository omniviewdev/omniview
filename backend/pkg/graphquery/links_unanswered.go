package graphquery

import (
	"context"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/links"
)

// A window may say that what a resource leads to is not there only on two grounds, which the hub tells apart: the resource refers to a value that nothing holds ([Node.Unanswered]), and every resource
// of the types that could hold it is known ([Coverage.Listed]). Each is said only when it is known. Neither names the value.

// follows says whether a reference of a node is one that a rule of this read joins, forward and by a strong key: of any other, that nothing was found says nothing.
func (j *joiner) follows(key links.Key) bool {
	return slices.ContainsFunc(j.l.rules.byKind[key.Kind], func(rule *graphhistory.KeyLinkRule) bool {
		return rule.Join == graphhistory.JoinReference && rule.Relationship == key.Relationship && rule.Sense == graphhistory.SenseForward && rule.Strength == graphhistory.KeyStrong
	})
}

// noteReference keeps whether anything holds the value of a reference that was just looked up: a resource that the caller may not read, or that the read has no room for, holds it too, and so does the
// node itself.
func (j *joiner) noteReference(node int, self links.Resource, key links.Key, rule *graphhistory.KeyLinkRule) {
	held := j.matched[groupKey(node, rule, key.Digest)] > 0 || slices.ContainsFunc(j.hits, func(hit links.Hit) bool { return hit.Relationship == "" })
	for stub := range j.stubs {
		held = held || (stub.near == node && stub.rule == rule.Name)
	}
	if held || j.l.src.LeavesOut(self.Plugin, self.Connection, key.Kind) {
		j.shut = append(j.shut, key.Relationship)
		return
	}
	j.open = append(j.open, key.Relationship)
}

// answer tells of a node the references that nothing answers, when the keys of the node are known and the walk follows its links down.
func (j *joiner) answer(ctx context.Context, node int, connection access.Key, typ string) {
	depth := j.hood.Nodes[node].Depth
	if len(j.open) == 0 || depth < 0 || depth >= j.request.Down {
		return
	}
	if _, walked := j.live[node]; !walked && !j.vouches(connection, typ) {
		return
	}
	var unanswered []string
	for _, relationship := range j.open {
		if !slices.Contains(j.shut, relationship) && !slices.Contains(unanswered, relationship) {
			unanswered = append(unanswered, relationship)
		}
	}
	// Only for a caller that reads every resource of the populations it reads: of any other, whether this is said would tell that a resource it may not read holds the value.
	if len(unanswered) == 0 {
		return
	}
	if j.readsAll == nil {
		whole := j.c.wholeReach(ctx)
		j.readsAll = &whole
	}
	if !*j.readsAll {
		return
	}
	slices.Sort(unanswered)
	j.hood.Nodes[node].Unanswered = unanswered
	if _, known := j.whole[connection]; known {
		return
	}
	var whole []string
	for _, state := range j.l.indexed[connection] {
		if j.vouches(connection, state.Type) {
			whole = append(whole, state.Type)
		}
	}
	slices.Sort(whole)
	if j.whole == nil {
		j.whole = make(map[access.Key][]string)
	}
	j.whole[connection] = whole
}

// vouches says whether the index held every resource of a type that bears a key when the read began: it was listed whole, in every scope, and not longer ago than a read trusts, and the caller reads
// every scope of it, or the index holds it alone, or while the history waits for its next list.
func (j *joiner) vouches(key access.Key, typ string) bool {
	if j.l.walk.Stalled(key) || !j.l.src.ListsEverywhere(key.Plugin, key.Connection, typ) || (!j.c.reach.ObservesWhole(key, typ) && !j.l.livesInIndex(key, typ) && !awaited(j.c.reach, key, typ)) {
		return false
	}
	now := j.c.hub.watches.clock.Now()
	return slices.ContainsFunc(j.l.indexed[key], func(state links.TypeState) bool {
		return state.Type == typ && state.Complete() && !links.Stale(state, now)
	})
}
