package toolcatalog

import (
	"context"
	"fmt"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func manyTypesOf(count int) []resourcev2.ResourceType {
	types := make([]resourcev2.ResourceType, count)
	for i := range types {
		types[i] = resourceType(fmt.Sprintf("t%03d", i))
	}
	return types
}

func actionsOf(snapshot Snapshot) int {
	var count int
	for _, entry := range snapshot.Entries {
		if entry.Lane == LaneAction {
			count++
		}
	}
	return count
}

// The lists of a connection's actions are confirmed 32 at a time, and the rest when it has no type left.
func TestActionListsAreConfirmedThirtyTwoAtATime(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1"}, manyTypesOf(70)...)
	b := newBuilder(t, source)
	held(t, b)

	assert.Equal(t, []string{"fixture-plugin/c1", "fixture-plugin/c1", "fixture-plugin/c1"}, source.confirms)
	assert.Equal(t, 70, actionsOf(b.Snapshot()))
	assert.True(t, b.Snapshot().ResourcesComplete)
}

// A catalog that moved between the lists and their confirm publishes none of them: the types stay pending, the connection
// is not marked, and a later pass reads them again.
func TestListsOfAnotherCatalogAreNotPublished(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1"}, resourceType("widgets"), resourceType("gears"))
	source.onConfirm = func(context.Context, string) error { return resourcev2.NewError("RESET_REQUIRED", "moved") }
	b := newBuilder(t, source)
	held(t, b)

	assert.Zero(t, actionsOf(b.Snapshot()))
	assert.Len(t, source.confirms, 1)
	get := byID(t, b.Snapshot(), "fixture-plugin/op/widgets/get")
	assert.False(t, get.Resource.ActionsIndexed)
	assert.False(t, b.Snapshot().ResourcesComplete)
	b.mu.Lock()
	assert.Empty(t, b.marks)
	b.mu.Unlock()

	source.mu.Lock()
	source.onConfirm = nil
	source.mu.Unlock()
	b.Request()
	b.Wait()

	assert.Equal(t, 2, actionsOf(b.Snapshot()))
	assert.True(t, b.Snapshot().ResourcesComplete)
}

// A confirm that keeps failing ends the connection's reads after three in a row, also with lists answered in between.
func TestConfirmsThatKeepFailingEndTheConnectionsReads(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1"}, manyTypesOf(300)...)
	source.onConfirm = func(context.Context, string) error { return resourcev2.NewError("UNAVAILABLE", "no") }
	b := newBuilder(t, source)
	held(t, b)

	_, actions := source.reads()
	assert.Len(t, source.confirms, failuresInARow)
	assert.Len(t, actions, failuresInARow*confirmEvery)
	assert.Zero(t, actionsOf(b.Snapshot()))
}

// A release while lists wait for their confirm sends nothing more and applies none of them.
func TestAReleaseMidChunkSendsNothingMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := newFakeSource()
		source.connect(fixturePlugin, []string{"c1"}, manyTypesOf(70)...)
		release := make(chan struct{})
		source.onTypeActions = func(_ context.Context, _, typ string) error {
			if typ == "t040" {
				<-release
			}
			return nil
		}
		b := New(Options{Source: source})
		defer b.Close()
		b.Build(t.Context())
		let := b.HoldResources()
		synctest.Wait()
		require.Len(t, source.confirms, 1)
		applied := func() int {
			b.publish.Lock()
			defer b.publish.Unlock()
			var count int
			for _, state := range b.fill.routes {
				for _, typ := range state.types {
					count += len(typ.actions)
				}
			}
			return count
		}
		require.Equal(t, confirmEvery, applied(), "the confirmed lists alone are kept")

		let()
		close(release)
		b.Wait()

		_, actions := source.reads()
		assert.Len(t, actions, 41)
		assert.Len(t, source.confirms, 1)
		assert.Empty(t, resourceEntries(b.Snapshot()))
	})
}
