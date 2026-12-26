package actions

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
)

func pod(name string) User { return User{Plugin: "p", Type: "pods", Connection: "c", Name: name} }

// askedAbout is the window's question of a delete whose targets the evidence is of.
func askedAbout(t *testing.T, evidence ...*DeleteEvidence) *Question {
	t.Helper()
	slot := &questionSlot{}
	ctx := context.WithValue(context.Background(), questionSlotKey{}, slot)
	err := new(Hub).askInDialog(ctx, slot, NativeDeletePlan{Evidence: evidence, Digest: "d"}, access.Confirmation{Title: "Delete x?"}, len(evidence), deleteFlightKey{})
	require.ErrorIs(t, err, errAsked)
	return slot.question
}

func usedEvidence(more bool, users ...User) *DeleteEvidence {
	return &DeleteEvidence{Users: Users{Read: users, More: more}}
}

func TestADeleteSaysWhoUsesWhatItDeletes(t *testing.T) {
	question := askedAbout(t, usedEvidence(false, pod("web-2"), pod("web-1"), pod("web-3")))
	assert.Equal(t, "Used by 3", question.UsedBy)
	assert.Equal(t, []string{"web-1", "web-2", "web-3"}, question.UsedByNames)

	// One that uses two of the targets is one; where not every link was read, the number is a least one.
	question = askedAbout(t, usedEvidence(false, pod("web-1")), usedEvidence(true, pod("web-1"), pod("web-2")), nil)
	assert.Equal(t, "Used by at least 2", question.UsedBy)
	assert.Equal(t, []string{"web-1", "web-2"}, question.UsedByNames)

	// Nothing read to use it is not said, neither as none nor as unknown.
	question = askedAbout(t, usedEvidence(true), usedEvidence(false))
	assert.Empty(t, question.UsedBy)
	assert.Empty(t, question.UsedByNames)
}

func TestADeleteNamesTwentyOfThoseThatUseIt(t *testing.T) {
	users := make([]User, 23)
	for i := range users {
		users[i] = pod(fmt.Sprintf("web-%02d", i))
	}
	question := askedAbout(t, usedEvidence(false, users...))
	assert.Equal(t, "Used by 23", question.UsedBy)
	require.Len(t, question.UsedByNames, 21)
	assert.Equal(t, "web-19", question.UsedByNames[19])
	assert.Equal(t, "and 3 more", question.UsedByNames[20])
}
