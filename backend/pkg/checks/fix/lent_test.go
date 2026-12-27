package fix_test

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/fix"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
)

// suggested makes the judged check one of acme, which the type is lent to, with the write or without. With it, the
// action of the rig's fix is named for others.
func suggested(r *rig, writes bool) {
	r.judged.LentTo, r.judged.LentWrites, r.judged.LentActions = "acme", writes, nil
	if writes {
		r.judged.LentActions = []string{"widget.patch"}
	}
}

func TestAFixThatAnotherPluginSuggestsNeedsTheWriteOfTheType(t *testing.T) {
	r := newRig(t)
	suggested(r, false)
	c := r.coordinator()

	read := offer(t, c)

	assert.Equal(t, fix.ReasonNotLent, read.Reason)
	assert.Empty(t, read.Hash)
}

func TestTheQuestionNamesWhoSuggestsTheFix(t *testing.T) {
	r := newRig(t)
	suggested(r, true)
	c := r.coordinator()

	_, err := apply(t, c, offer(t, c).Hash)

	require.NoError(t, err)
	require.Len(t, r.runs, 1)
	assert.Equal(t, &access.Suggester{ID: "acme", Name: "Acme tools"}, r.runs[0].Context.SuggestedBy)
}

func TestTheQuestionOfAPluginsOwnFixNamesNobody(t *testing.T) {
	r := newRig(t)
	c := r.coordinator()

	_, err := apply(t, c, offer(t, c).Hash)

	require.NoError(t, err)
	assert.Nil(t, r.runs[0].Context.SuggestedBy)
}

// What deletes, or what its plugin marks destructive, is its own check's to offer and nobody else's to suggest.
func TestADestructiveActionIsNotSuggested(t *testing.T) {
	r := newRig(t)
	r.listed[0].Effect = sdkaction.EffectDestructive
	require.NotEmpty(t, offer(t, r.coordinator()).Hash, "the plugin's own check offers it")

	suggested(r, true)
	refused := offer(t, r.coordinator())

	assert.Equal(t, fix.ReasonUnsupported, refused.Reason)
	assert.Empty(t, refused.Hash)
}

func TestADestructiveActionUndoesNoSuggestedFix(t *testing.T) {
	r := newRig(t)
	undoer := r.listed[0]
	undoer.ID, undoer.Effect = "widget.drop", sdkaction.EffectDestructive
	r.listed = append(r.listed, undoer)
	r.judged.Declared[0].Rollback = &check.Rollback{Action: &check.ActionRef{Plugin: "fixture-plugin", ID: "widget.drop"}}
	suggested(r, true)

	offered := offer(t, r.coordinator())

	require.NotEmpty(t, offered.Hash)
	assert.Equal(t, fix.RollbackUnavailable, offered.Rollback)
}

// An action that accepts chosen objects is planned, and no fix is one.
func TestAPlannedActionIsNoFix(t *testing.T) {
	r := newRig(t)
	r.listed[0].Accepts = &sdkaction.Accepts{}

	assert.Equal(t, fix.ReasonUnsupported, offer(t, r.coordinator()).Reason)
}

// A write that is taken away while the person is asked ends the run with nothing written.
func TestTheFenceRefusesASuggestedFixWhoseWriteWasTakenAway(t *testing.T) {
	r := newRig(t)
	suggested(r, true)
	c := r.coordinator()
	var fenced error
	r.during = func() {
		suggested(r, false)
		fenced = r.runs[0].Fence(t.Context())
	}

	_, err := apply(t, c, offer(t, c).Hash)

	require.NoError(t, err)
	require.Error(t, fenced)
}

// What was suggested is undone only while the type is still lent for changes.
func TestARollbackOfASuggestedFixNeedsTheWriteStill(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := fixed(t, func(r *rig) { suggested(r, true) })
		require.Equal(t, &access.Suggester{ID: "acme", Name: "Acme tools"}, v.runs[0].Context.SuggestedBy)
		v.set(func(r *rig) { suggested(r, false) })

		_, err := v.rollback(t)

		require.ErrorIs(t, err, fix.ErrNotLent)
		require.Len(t, v.requests, 1)
		assert.False(t, v.history(t)[0].CanRollBack, "nothing offers what would be refused")
		v.set(func(r *rig) { suggested(r, true) })

		_, err = v.rollback(t)

		require.NoError(t, err)
		assert.Equal(t, &access.Suggester{ID: "acme", Name: "Acme tools"}, v.runs1().Context.SuggestedBy)
	})
}

// The loan of a type is not enough: the connection's plugin names each action that others may suggest.
func TestAnActionThatIsNotNamedForOthersIsNotSuggested(t *testing.T) {
	r := newRig(t)
	suggested(r, true)
	r.judged.LentActions = []string{"widget.scale"}

	read := offer(t, r.coordinator())

	assert.Equal(t, fix.ReasonNotOpened, read.Reason)
	assert.Empty(t, read.Hash)
}

func TestAnUndoThatIsNotNamedForOthersIsNotPromised(t *testing.T) {
	r := newRig(t)
	undo := r.listed[0]
	undo.ID = "widget.restore"
	r.listed = append(r.listed, undo)
	r.judged.Declared[0].Rollback.Action.ID = undo.ID
	require.Equal(t, fix.RollbackBound, offer(t, r.coordinator()).Rollback, "the plugin's own check promises it")

	suggested(r, true)

	read := offer(t, r.coordinator())
	assert.Equal(t, fix.RollbackUnavailable, read.Rollback)
	assert.Contains(t, read.RollbackReason, "not open to other plugins")
}

// The second dry run takes as long as the plugin does: what is taken back meanwhile stops the write.
func TestALoanTakenBackDuringTheSecondPreviewStopsTheWrite(t *testing.T) {
	for name, take := range map[string]func(r *rig){
		"the write":  func(r *rig) { suggested(r, false) },
		"the action": func(r *rig) { r.judged.LentActions = nil },
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			suggested(r, true)
			c := r.coordinator()
			_, err := apply(t, c, offer(t, c).Hash)
			require.NoError(t, err)
			require.NoError(t, r.runs[0].Fence(t.Context()))
			require.NoError(t, r.runs[0].Final(t.Context()))

			take(r)

			require.ErrorIs(t, r.runs[0].Final(t.Context()), fix.ErrNotLent)
		})
	}
}

func TestAPluginsOwnFixAsksNoLoanBeforeTheWrite(t *testing.T) {
	r := newRig(t)
	c := r.coordinator()

	_, err := apply(t, c, offer(t, c).Hash)

	require.NoError(t, err)
	assert.Nil(t, r.runs[0].Final)
}

// A finding that was forgotten with its loan says why it is not undone, not only that it cannot be read. A judgement
// that says nothing of the object says nothing of a loan either.
func TestARollbackSaysThatItMayNotBeSuggestedOnlyWhereTheLoanIsKnownToBeGone(t *testing.T) {
	for name, one := range map[string]struct {
		reason checks.JudgeReason
		gone   bool
	}{"forgotten with its loan": {checks.JudgeNoFinding, true}, "a stopped connection": {checks.JudgeStopped, false}} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				v := fixed(t, func(r *rig) { suggested(r, true) })
				v.set(func(r *rig) { r.judged = checks.Judgement{State: checks.JudgeUnproven, Reason: one.reason} })

				_, err := v.rollback(t)

				if one.gone {
					require.ErrorIs(t, err, fix.ErrNotLent)
				} else {
					require.ErrorContains(t, err, "The object cannot be read now.")
				}
			})
		})
	}
}
