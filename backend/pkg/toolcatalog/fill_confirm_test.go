package toolcatalog

import (
	"context"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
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

	// Another pass, with the confirm still failing, applies nothing either.
	b.Request()
	b.Wait()
	require.Len(t, source.confirms, 2)
	assert.Zero(t, actionsOf(b.Snapshot()))
	assert.False(t, b.Snapshot().ResourcesComplete)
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

// Types that keep failing do not take the lists that were read before them: those are still confirmed.
func TestTypesThatKeepFailingLeaveTheOtherListsToBeConfirmed(t *testing.T) {
	source := newFakeSource()
	types := manyTypesOf(28)
	for _, id := range []string{"z0", "z1", "z2"} {
		types = append(types, resourceType(id))
	}
	source.connect(fixturePlugin, []string{"c1"}, types...)
	source.onTypeActions = func(_ context.Context, _, typ string) error {
		if typ[0] == 'z' {
			return resourcev2.NewError("UNAVAILABLE", "no")
		}
		return nil
	}
	b := newBuilder(t, source)
	held(t, b)

	assert.Equal(t, 28, actionsOf(b.Snapshot()))
	b.Request()
	b.Wait()
	assert.Equal(t, 28, actionsOf(b.Snapshot()))
}

// A build that arrives inside a chunk keeps the lists read so far for the next pass, so that frequent builds do not stop
// the fill.
func TestFrequentBuildsDoNotStopTheFill(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1"}, manyTypesOf(40)...)
	b := newBuilder(t, source)
	var listed, builds atomic.Int32
	source.onTypeActions = func(context.Context, string, string) error {
		// The builds stop at last, so that the test ends also where no list is ever confirmed.
		if listed.Add(1)%20 == 0 && builds.Add(1) <= 100 {
			b.Request()
		}
		return nil
	}
	held(t, b)

	assert.Equal(t, 40, actionsOf(b.Snapshot()))
	assert.LessOrEqual(t, listed.Load(), int32(45))
}

// Lists that are carried to a later pass are dropped when their connection was marked, lost, or has another catalog, or
// when the route moved: none of them is published.
func TestCarriedListsAreDroppedWhenTheirConnectionMoved(t *testing.T) {
	for name, move := range map[string]func(t *testing.T, source *fakeSource, b *Builder){
		"marked": func(_ *testing.T, _ *fakeSource, b *Builder) {
			b.Invalidate(fixturePlugin, "c1")
			b.Request()
		},
		"another catalog": func(_ *testing.T, source *fakeSource, b *Builder) {
			source.mu.Lock()
			answer := source.types["fixture-plugin/c1"]
			answer.Catalog.Revision = "2"
			source.types["fixture-plugin/c1"] = answer
			source.mu.Unlock()
			b.Request()
		},
		"another capability": func(_ *testing.T, source *fakeSource, b *Builder) {
			source.mu.Lock()
			answer := source.types["fixture-plugin/c1"]
			answer.Catalog.Types = slices.Clone(answer.Catalog.Types)
			for i := range answer.Catalog.Types {
				declared := &answer.Catalog.Types[i]
				declared.Capabilities = append(slices.Clone(declared.Capabilities),
					resourcev2.Capability{Operation: resourcev2.OperationDelete})
			}
			source.types["fixture-plugin/c1"] = answer
			source.mu.Unlock()
			b.Request()
		},
		"reconnected": func(t *testing.T, source *fakeSource, b *Builder) {
			for _, connected := range [][]string{nil, {"c1"}} {
				source.mu.Lock()
				source.inventory.Connected = map[string][]string{fixturePlugin: connected}
				source.mu.Unlock()
				b.Build(t.Context())
			}
		},
		"the route moved": func(_ *testing.T, source *fakeSource, b *Builder) {
			source.mu.Lock()
			source.stamp++
			source.mu.Unlock()
			b.Request()
		},
	} {
		t.Run(name, func(t *testing.T) {
			source := newFakeSource()
			source.connect(fixturePlugin, []string{"c1"}, manyTypesOf(40)...)
			b := newBuilder(t, source)
			var listed atomic.Int32
			source.onTypeActions = func(context.Context, string, string) error {
				if listed.Add(1) != 20 {
					return nil
				}
				source.mu.Lock()
				for route := range source.typeActions {
					source.typeActions[route] = []sdkaction.Descriptor{resourceAction("new")}
				}
				source.mu.Unlock()
				move(t, source, b)
				return nil
			}
			held(t, b)
			// What a failed confirm left pending is read by one more pass.
			b.Request()
			b.Wait()

			var names []string
			for _, entry := range b.Snapshot().Entries {
				if entry.Lane == LaneAction {
					names = append(names, entry.Name)
				}
			}
			assert.Len(t, names, 40)
			assert.NotContains(t, names, "check")
		})
	}
}

// A list that its confirm rejected is not carried, also where a build ended the pass while it was asked.
func TestARejectedListIsNotCarried(t *testing.T) {
	for _, code := range []string{"RESET_REQUIRED", "FORBIDDEN"} {
		t.Run(code, func(t *testing.T) {
			source := newFakeSource()
			source.connect(fixturePlugin, []string{"c1"}, manyTypesOf(2)...)
			b := newBuilder(t, source)
			var confirms atomic.Int32
			source.onConfirm = func(context.Context, string) error {
				if confirms.Add(1) > 1 {
					return nil
				}
				source.mu.Lock()
				for route := range source.typeActions {
					source.typeActions[route] = []sdkaction.Descriptor{resourceAction("new")}
				}
				source.mu.Unlock()
				b.Request()
				return resourcev2.NewError(code, "no")
			}
			held(t, b)
			b.Request()
			b.Wait()

			var names []string
			for _, entry := range b.Snapshot().Entries {
				if entry.Lane == LaneAction {
					names = append(names, entry.Name)
				}
			}
			assert.Len(t, names, 2)
			assert.NotContains(t, names, "check")
		})
	}
}

// Lists read under different route stamps are not confirmed together.
func TestListsOfARouteThatMovedAreNotConfirmed(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1"}, manyTypesOf(8)...)
	var listed atomic.Int32
	source.onTypeActions = func(context.Context, string, string) error {
		if listed.Add(1) == 4 {
			source.mu.Lock()
			source.stamp++
			source.mu.Unlock()
		}
		return nil
	}
	b := newBuilder(t, source)
	held(t, b)

	assert.Zero(t, actionsOf(b.Snapshot()))
	assert.False(t, b.Snapshot().ResourcesComplete)
	b.Request()
	b.Wait()
	assert.Equal(t, 8, actionsOf(b.Snapshot()))
}
