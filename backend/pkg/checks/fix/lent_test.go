package fix_test

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/checks/fix"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
)

// suggested makes the judged check one of acme, which the type is lent to, with the write or without.
func suggested(r *rig, writes bool) {
	r.judged.LentTo, r.judged.LentWrites = "acme", writes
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

		require.ErrorContains(t, err, "not lent")
		require.Len(t, v.requests, 1)
		v.set(func(r *rig) { suggested(r, true) })

		_, err = v.rollback(t)

		require.NoError(t, err)
		assert.Equal(t, &access.Suggester{ID: "acme", Name: "Acme tools"}, v.runs1().Context.SuggestedBy)
	})
}
