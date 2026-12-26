package actions

import (
	"context"
	"fmt"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func pod(name string) User { return User{Plugin: "p", Type: "pods", Connection: "c", Name: name} }

// kindOf names the types the catalog of the deletion holds, and leaves every other its own text.
func kindOf(typ string) string {
	switch typ {
	case "pods":
		return "Pod"
	case "sets":
		return "Set"
	}
	return typ
}

// askedAbout is the window's question of a delete whose targets the evidence is of.
func askedAbout(t *testing.T, evidence ...*DeleteEvidence) *Question {
	t.Helper()
	slot := &questionSlot{}
	ctx := context.WithValue(context.Background(), questionSlotKey{}, slot)
	err := new(Hub).askInDialog(ctx, slot, NativeDeletePlan{Evidence: evidence, Digest: "d", TypeName: kindOf}, access.Confirmation{Title: "Delete x?"}, len(evidence), deleteFlightKey{})
	require.ErrorIs(t, err, errAsked)
	return slot.question
}

func usedEvidence(more bool, users ...User) *DeleteEvidence {
	return &DeleteEvidence{Users: Users{Read: users, More: more}}
}

func TestADeleteSaysWhoUsesWhatItDeletes(t *testing.T) {
	question := askedAbout(t, usedEvidence(false, pod("web-2"), pod("web-1"), pod("web-3")))
	assert.Equal(t, "Used by 3", question.UsedBy)
	assert.Equal(t, []string{"Pod web-1", "Pod web-2", "Pod web-3"}, question.UsedByNames)

	// One that uses two of the targets is one; where not every link was read, the number is a least one.
	question = askedAbout(t, usedEvidence(false, pod("web-1")), usedEvidence(true, pod("web-1"), pod("web-2")), nil)
	assert.Equal(t, "Used by at least 2", question.UsedBy)
	assert.Equal(t, []string{"Pod web-1", "Pod web-2"}, question.UsedByNames)

	// Nothing read to use it is not said, neither as none nor as unknown.
	question = askedAbout(t, usedEvidence(true), usedEvidence(false))
	assert.Empty(t, question.UsedBy)
	assert.Empty(t, question.UsedByNames)
}

func TestADeleteNamesTenOfThoseThatUseItByKind(t *testing.T) {
	users := []User{{Plugin: "other", Type: "other::v1::Gate", Connection: "c", Name: "front"}, {Plugin: "p", Type: "sets", Connection: "c", Name: "web"}}
	for i := range 20 {
		users = append(users, pod(fmt.Sprintf("web-%02d", i)))
	}
	question := askedAbout(t, usedEvidence(false, users...))
	assert.Equal(t, "Used by 22", question.UsedBy)
	require.Len(t, question.UsedByNames, 11)
	assert.Equal(t, "Pod web-00", question.UsedByNames[0])
	assert.Equal(t, "Pod web-09", question.UsedByNames[9])
	assert.Equal(t, "and 12 more", question.UsedByNames[10])

	// A type the catalog of the deletion does not name is said by the name alone.
	question = askedAbout(t, usedEvidence(false, users[0], users[1]))
	assert.Equal(t, []string{"Set web", "front"}, question.UsedByNames)
}

// Where two would read alike, each says where it is.
func TestTwoUsersThatReadAlikeSayWhereTheyAre(t *testing.T) {
	first, second, third := pod("postgres-0"), pod("postgres-0"), pod("web")
	first.Scope, first.In = "a", "shop"
	second.Scope, second.In = "b", "test"
	third.Scope, third.In = "a", "shop"
	question := askedAbout(t, usedEvidence(false, first, second, third))
	assert.Equal(t, []string{"Pod postgres-0 (shop)", "Pod postgres-0 (test)", "Pod web"}, question.UsedByNames)
}

// Two of one name in two scopes are two.
func TestUsersOfOneNameInTwoScopesAreTwo(t *testing.T) {
	first, second := pod("postgres-0"), pod("postgres-0")
	first.Scope, second.Scope = "a", "b"
	question := askedAbout(t, usedEvidence(false, first), usedEvidence(false, second))
	assert.Equal(t, "Used by 2", question.UsedBy)
}

// A target whose links were not read may be used by more than were read of the others.
func TestATargetWhoseLinksWereNotReadLeavesRoomForMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := New(diagnosticHost{}, nil)
		stuck := make(chan struct{})
		hub.SetDependents(linkingCounter{dependentCounterFunc: countsTwo, links: func(_ context.Context, reference resourcev2.ResourceReference) *access.LinkedEvidence {
			if reference.Address.ID != "read" {
				<-stuck // Never answers in time.
			}
			return nil
		}})
		targets := make([]DependentTarget, 2)
		targets[0].Reference.Address.ID, targets[1].Reference.Address.ID = "read", "unread"

		evidence := hub.EvidenceEach(t.Context(), "acme", targets)

		synctest.Wait()
		assert.False(t, evidence[0].Users.More)
		assert.True(t, evidence[1].Users.More)
		close(stuck)
	})
}
