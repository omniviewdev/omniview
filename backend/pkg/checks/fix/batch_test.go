package fix_test

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/fix"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// bulk is a rig whose action runs on several objects, with what each pass of a run of several made.
type bulk struct {
	*rig
	members []actions.FixMember
	skipped []actions.FixSkipped
	// yes runs the run of several after its one pass.
	yes func(members []actions.FixMember)
}

func newBulk(t *testing.T) *bulk {
	t.Helper()
	b := &bulk{rig: newRig(t), yes: func([]actions.FixMember) {}}
	b.listed[0].Bulk = true
	b.object = func(finding string) string { return finding }
	b.several = func(ctx context.Context, build actions.FixPass) (actions.FixesOutcome, error) {
		members, skipped, err := build(ctx, false)
		if err != nil {
			return actions.FixesOutcome{}, err
		}
		b.members, b.skipped = members, skipped
		b.yes(members)
		return actions.FixesOutcome{Record: "batch-1"}, nil
	}
	return b
}

func chosen(ids ...string) []fix.Chosen {
	out := make([]fix.Chosen, len(ids))
	for i, id := range ids {
		of := finding
		of.ID = id
		out[i] = fix.Chosen{Finding: of, Reference: resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{ID: id}}}
	}
	return out
}

func TestEachFindingOfSeveralIsARunOfItsOwn(t *testing.T) {
	b := newBulk(t)
	c := b.coordinator()
	b.yes = func(members []actions.FixMember) {
		for i, member := range members {
			member.Began([]string{"record-one", "record-two"}[i])
			require.NoError(t, member.Run.Fence(t.Context()))
			member.Observer(actions.ActionSnapshot{Event: actions.ActionEventDTO{Type: sdkaction.EventComplete}, Terminal: true})
		}
	}

	several, err := c.ApplyFixes(window(t), chosen("finding-1", "finding-2"), "resume", fix.Aside{})

	require.NoError(t, err)
	assert.Equal(t, "batch-1", several.Record)
	require.Len(t, b.members, 2)
	assert.Empty(t, b.skipped)
	assert.Equal(t, "finding-1", b.members[0].Run.Origin.FindingID)
	assert.Equal(t, "finding-2", b.members[1].Run.Origin.FindingID)
	for _, one := range chosen("finding-1", "finding-2") {
		state, unread := c.UnderWay(window(t), one.Finding)
		require.NoError(t, unread)
		assert.Equal(t, fix.StateVerifying, state, one.Finding.ID)
	}
}

func TestAFindingOfSeveralThatHasARunUnderWayIsLeftOutAndNamed(t *testing.T) {
	b := newBulk(t)
	c := b.coordinator()
	b.yes = func(members []actions.FixMember) { members[0].Began("record-one") }
	_, err := c.ApplyFixes(window(t), chosen("finding-1"), "resume", fix.Aside{})
	require.NoError(t, err)

	b.yes = func([]actions.FixMember) {}
	_, err = c.ApplyFixes(window(t), chosen("finding-1", "finding-2"), "resume", fix.Aside{})

	require.NoError(t, err)
	require.Len(t, b.members, 1)
	assert.Equal(t, "finding-2", b.members[0].Run.Origin.FindingID)
	require.Len(t, b.skipped, 1)
	assert.Equal(t, "finding-1", b.skipped[0].Reference.Address.ID)
	assert.Equal(t, "A run of this finding is under way.", b.skipped[0].Reason)
}

// Nothing is remembered of a finding whose run never got a record: it is offered again.
func TestAQuestionThatIsRefusedLeavesNoRunOfAnyFinding(t *testing.T) {
	b := newBulk(t)
	c := b.coordinator()

	_, err := c.ApplyFixes(window(t), chosen("finding-1", "finding-2"), "resume", fix.Aside{})

	require.NoError(t, err)
	for _, one := range chosen("finding-1", "finding-2") {
		state, unread := c.UnderWay(window(t), one.Finding)
		require.NoError(t, unread)
		assert.Empty(t, state)
	}
}

func TestAFindingOfSeveralWhoseFixCannotRunIsLeftOutAndSaysWhy(t *testing.T) {
	for name, one := range map[string]struct {
		change func(b *bulk)
		why    string
	}{
		"not of several objects": {func(b *bulk) { b.listed[0].Bulk = false }, "The action does not run on several objects."},
		"destructive":            {func(b *bulk) { b.listed[0].Effect = sdkaction.EffectDestructive }, "The action does not run on several objects."},
		"cleared":                {func(b *bulk) { b.judged.State, b.judged.Declared = checks.JudgeClear, nil }, "The check does not fire on it now."},
		"deleted":                {func(b *bulk) { b.judged.State, b.judged.Declared = checks.JudgeGone, nil }, "The object is gone."},
		"not lent":               {func(b *bulk) { suggested(b.rig, false) }, "The type is not lent for changes."},
		"not named for others": {func(b *bulk) {
			suggested(b.rig, true)
			b.judged.LentActions = nil
		}, "The action is not open to the other plugin."},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBulk(t)
			one.change(b)

			_, err := b.coordinator().ApplyFixes(window(t), chosen("finding-1", "finding-2"), "resume", fix.Aside{})

			require.NoError(t, err)
			assert.Empty(t, b.members)
			require.Len(t, b.skipped, 2)
			assert.Equal(t, one.why, b.skipped[0].Reason)
		})
	}
}

func TestSeveralFindingsAreOfOneConnectionEachOnceAndNoMoreThanAQuestionHolds(t *testing.T) {
	b := newBulk(t)
	c := b.coordinator()
	twice := chosen("finding-1", "finding-1")
	apart := chosen("finding-1", "finding-2")
	apart[1].Finding.Connection = "another"
	many := make([]string, actions.MaxFixes+1)
	for i := range many {
		many[i] = "finding-" + string(rune('a'+i%26)) + string(rune('a'+i/26))
	}
	for name, of := range map[string][]fix.Chosen{"none": nil, "twice": twice, "two connections": apart, "too many": chosen(many...)} {
		_, err := c.ApplyFixes(window(t), of, "resume", fix.Aside{})

		assert.Error(t, err, name)
	}
}

// The writes of several follow one another: the check may be turned off, or an earlier write may clear a later finding.
func TestAFindingOfSeveralIsJudgedAgainJustBeforeItsWrite(t *testing.T) {
	b := newBulk(t)
	c := b.coordinator()
	var refused error
	b.yes = func(members []actions.FixMember) {
		require.NoError(t, members[0].Run.Fence(t.Context()))
		b.judged.State = checks.JudgeClear
		refused = members[1].Run.Fence(t.Context())
	}

	_, err := c.ApplyFixes(window(t), chosen("finding-1", "finding-2"), "resume", fix.Aside{})

	require.NoError(t, err)
	require.ErrorContains(t, refused, "The check does not fire on it now.")
}

// From the yes on no run of several waits for approval: not while each is made again, and not while it waits for its turn.
func TestARunOfSeveralReadsAsApprovedFromTheYesOn(t *testing.T) {
	b := newBulk(t)
	c := b.coordinator()
	stands := func() []fix.State {
		var states []fix.State
		for _, one := range chosen("finding-1", "finding-2") {
			state, err := c.UnderWay(window(t), one.Finding)
			require.NoError(t, err)
			runs, err := c.Runs(window(t), one.Finding)
			require.NoError(t, err)
			require.Len(t, runs, 1)
			assert.Equal(t, state, runs[0].State)
			states = append(states, state)
		}
		return states
	}
	both := func(state fix.State) []fix.State { return []fix.State{state, state} }
	b.several = func(ctx context.Context, build actions.FixPass) (actions.FixesOutcome, error) {
		// The first yes does not hold: the person is asked again.
		for _, approved := range []bool{false, true, false, true} {
			members, _, err := build(ctx, approved)
			require.NoError(t, err)
			require.Len(t, members, 2)
			if !approved {
				assert.Equal(t, both(fix.StateAsking), stands())
				continue
			}
			assert.Equal(t, both(fix.StateRunning), stands())
			b.members = members
		}
		b.members[0].Began("record-one")
		require.NoError(t, b.members[0].Run.Fence(t.Context()))
		assert.Equal(t, both(fix.StateRunning), stands())
		return actions.FixesOutcome{Record: "batch-1", Done: true}, nil
	}

	several, err := c.ApplyFixes(window(t), chosen("finding-1", "finding-2"), "resume", fix.Aside{})

	require.NoError(t, err)
	assert.True(t, several.Done)
	state, err := c.UnderWay(window(t), chosen("finding-2")[0].Finding)
	require.NoError(t, err)
	assert.Empty(t, state, "nothing was run for it")
}

// The hub tells a finding that needs no write any more by the answer of its fence.
func TestTheFenceOfASettledFindingSaysSo(t *testing.T) {
	for _, settled := range []struct {
		state checks.JudgeState
		why   string
	}{{checks.JudgeClear, actions.ClearedFix}, {checks.JudgeGone, actions.GoneFix}} {
		b := newBulk(t)
		b.yes = func(members []actions.FixMember) {
			b.judged.State = settled.state
			assert.Equal(t, actions.SettledFix(settled.why), members[0].Run.Fence(t.Context()))
		}

		_, err := b.coordinator().ApplyFixes(window(t), chosen("finding-1"), "resume", fix.Aside{})

		require.NoError(t, err)
	}
}

// Nobody changed an object that is not read any more: the fence says so, and ends a run of several where no other
// finding can be judged either.
func TestTheFenceOfWhatIsNotReadAnyMoreSaysSo(t *testing.T) {
	for reason, lost := range map[checks.JudgeReason]bool{
		checks.JudgeStopped: true, checks.JudgeOff: true, checks.JudgeWithdrawn: true, checks.JudgeQuarantined: true,
		checks.JudgeUndecided: false, checks.JudgeNoFinding: false,
	} {
		b := newBulk(t)
		b.yes = func(members []actions.FixMember) {
			b.judged.State, b.judged.Reason, b.judged.Declared = checks.JudgeUnproven, reason, nil
			err := members[0].Run.Fence(t.Context())
			require.ErrorContains(t, err, "Nothing can be said of it now.")
			assert.Equal(t, lost, errors.Is(err, actions.ErrFixUnread), reason)
		}

		_, err := b.coordinator().ApplyFixes(window(t), chosen("finding-1"), "resume", fix.Aside{})

		require.NoError(t, err)
	}
}

func TestOfTwoFindingsOfOneObjectTheFirstIsFixed(t *testing.T) {
	b := newBulk(t)
	b.object = func(finding string) string {
		if finding == "finding-3" {
			return "two"
		}
		return "one"
	}

	_, err := b.coordinator().ApplyFixes(window(t), chosen("finding-1", "finding-2", "finding-3"), "resume", fix.Aside{})

	require.NoError(t, err)
	require.Len(t, b.members, 2)
	assert.Equal(t, "finding-1", b.members[0].Run.Origin.FindingID)
	assert.Equal(t, "finding-3", b.members[1].Run.Origin.FindingID)
	require.Len(t, b.skipped, 1)
	assert.Equal(t, "finding-2", b.skipped[0].Reference.Address.ID)
	assert.Equal(t, "Another finding of the same object was chosen.", b.skipped[0].Reason)
}

func TestWhatDoesNotFitAmongTheRunsUnderWayIsLeftOutAndNamed(t *testing.T) {
	b := newBulk(t)
	c := b.coordinator()
	b.yes = func(members []actions.FixMember) {
		for _, member := range members {
			member.Began("record-" + member.Run.Origin.FindingID)
		}
	}
	ids := make([]string, actions.MaxFixes-1)
	for i := range ids {
		ids[i] = "finding-" + strconv.Itoa(i)
	}
	_, err := c.ApplyFixes(window(t), chosen(ids...), "resume", fix.Aside{})
	require.NoError(t, err)

	_, err = c.ApplyFixes(window(t), chosen("next-1", "next-2", "next-3"), "resume", fix.Aside{})

	require.NoError(t, err)
	require.Len(t, b.members, 1)
	assert.Equal(t, "next-1", b.members[0].Run.Origin.FindingID)
	require.Len(t, b.skipped, 2)
	assert.Equal(t, "next-2", b.skipped[0].Reference.Address.ID)
	assert.Equal(t, "Too many fixes are under way.", b.skipped[0].Reason)
}

func TestWhatIsBesideAFixOfSeveralIsSaidToWhoReadsIt(t *testing.T) {
	b := newBulk(t)
	c := b.coordinator()

	_, err := c.ApplyFixes(window(t), chosen("finding-1"), "resume", fix.Aside{Snoozed: chosen("finding-2"), Beyond: 5})

	require.NoError(t, err)
	assert.Equal(t, actions.FixesBeside{
		Question: []string{"1 finding is snoozed and is not fixed.", "5 more that fire are not in this question. Choose it again for them."},
		Record:   []string{"1 finding is snoozed and is not fixed.", "5 more were not in the question."},
	}, b.beside)
}
