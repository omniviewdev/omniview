package toolcatalog

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Connections whose reads hang are read after the others, also when the pass that saw them hang was overtaken.
func TestConnectionsThatHungAreReadLast(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := newFakeSource()
		source.connect(fixturePlugin, []string{"c", "d", "z"}, resourceType("widgets"))
		hang := func(release <-chan struct{}) func(context.Context, string) error {
			return func(_ context.Context, route string) error {
				if route == "fixture-plugin/z" {
					return nil
				}
				<-release
				return resourcev2.NewError("TIMEOUT", "no")
			}
		}
		first, second := make(chan struct{}), make(chan struct{})
		source.onTypes = hang(first)
		b := New(Options{Source: source})
		defer b.Close()
		b.Build(t.Context())
		b.HoldResources()
		synctest.Wait()
		source.mu.Lock()
		source.onTypes = hang(second)
		source.mu.Unlock()
		b.Request()
		synctest.Wait()
		// The order of the turns starts at the first connection again, so that only what failed puts z first.
		b.mu.Lock()
		b.cursor = resourceRoute{}
		b.mu.Unlock()
		close(first)
		synctest.Wait()

		assert.Contains(t, resourceEntries(b.Snapshot()), "fixture-plugin/op/widgets/get")
		close(second)
		b.Wait()
	})
}

// A connection's pass ends after three reads in a row that may succeed later, not after one.
func TestAConnectionIsStoppedAfterThreeFailuresInARow(t *testing.T) {
	types := make([]resourcev2.ResourceType, 8)
	for i := range types {
		types[i] = resourceType(fmt.Sprintf("t%d", i))
	}
	t.Run("all fail", func(t *testing.T) {
		source := newFakeSource()
		source.connect(fixturePlugin, []string{"c1"}, types...)
		source.onTypeActions = func(context.Context, string, string) error { return resourcev2.NewError("UNAVAILABLE", "no") }
		held(t, newBuilder(t, source))

		_, actions := source.reads()
		assert.GreaterOrEqual(t, len(actions), 3)
		assert.LessOrEqual(t, len(actions), 3+fillReads-1)
	})
	t.Run("two fail", func(t *testing.T) {
		source := newFakeSource()
		source.connect(fixturePlugin, []string{"c1"}, types...)
		source.onTypeActions = func(_ context.Context, _, typ string) error {
			if typ == "t0" || typ == "t1" {
				return resourcev2.NewError("UNAVAILABLE", "no")
			}
			return nil
		}
		held(t, newBuilder(t, source))

		_, actions := source.reads()
		assert.Len(t, actions, 8)
	})
}

// A mark that joins a pass over every connection still withdraws, though the read that follows fails.
func TestAMarkMergedIntoAFullPassWithdraws(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := newFakeSource()
		source.connect(fixturePlugin, []string{"c1"}, resourceType("widgets"))
		b := New(Options{Source: source})
		defer b.Close()
		b.Build(t.Context())
		b.HoldResources()
		b.Wait()
		require.Contains(t, resourceEntries(b.Snapshot()), "fixture-plugin/action/widgets/check")

		release := make(chan struct{})
		source.mu.Lock()
		source.onTypes = func(context.Context, string) error {
			<-release
			return resourcev2.NewError("UNAVAILABLE", "no")
		}
		source.mu.Unlock()
		b.Request()
		synctest.Wait()
		b.Request()
		synctest.Wait()
		b.Invalidate(fixturePlugin, "c1")
		close(release)
		b.Wait()

		assert.NotContains(t, resourceEntries(b.Snapshot()), "fixture-plugin/action/widgets/check")
	})
}

// A new hold whose fill ran before the old one's release dropped anything leaves nothing of the old one published.
func TestAHoldTakenBeforeTheOldOneDroppedPublishesNothingOfIt(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1"}, resourceType("widgets"))
	b := newBuilder(t, source)
	held(t, b)
	source.mu.Lock()
	source.onTypes = func(context.Context, string) error { return resourcev2.NewError("UNAVAILABLE", "no") }
	source.mu.Unlock()

	b.mu.Lock()
	old := b.holdEpoch
	b.holdEpoch++
	b.wakeFillLocked(true)
	b.mu.Unlock()
	b.Wait()
	b.dropResources(old)

	assert.Empty(t, resourceEntries(b.Snapshot()))
}

// Actions that were cut for room are read again when there is room, and until then their type says that it lacks some.
func TestActionsCutForRoomAreReadAgainWhenItOpens(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1", "c2"}, resourceType("gears"))
	source.types["fixture-plugin/c2"] = typesOf("1", resourceType("widgets"))
	actions := []sdkaction.Descriptor{resourceAction("x"), resourceAction("y"), resourceAction("z")}
	source.typeActions["fixture-plugin/c1/gears"] = actions
	source.typeActions["fixture-plugin/c2/widgets"] = actions
	b := newBuilder(t, source)
	b.limits.perPlugin = 4
	held(t, b)
	require.False(t, byID(t, b.Snapshot(), "fixture-plugin/action/widgets/x").Resource.ActionsIndexed)

	source.mu.Lock()
	source.inventory.Configured[fixturePlugin] = []string{"c2"}
	source.inventory.Connected[fixturePlugin] = []string{"c2"}
	source.mu.Unlock()
	b.Build(t.Context())
	b.Wait()

	for _, name := range []string{"x", "y", "z"} {
		entry := byID(t, b.Snapshot(), "fixture-plugin/action/widgets/"+name)
		assert.True(t, entry.Resource.ActionsIndexed, name)
	}
}

// What the fill holds is walked for the plugin's room when it may be past it, and before a publication: not after every
// read.
func TestTheRoomIsNotWalkedAfterEveryRead(t *testing.T) {
	types := make([]resourcev2.ResourceType, 20)
	for i := range types {
		types[i] = resourceType(fmt.Sprintf("t%02d", i))
	}
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1"}, types...)
	b := newBuilder(t, source)
	held(t, b)

	b.publish.Lock()
	defer b.publish.Unlock()
	assert.LessOrEqual(t, b.trims, uint64(2))
}

// A plugin's room is one for each id and content: variants of one id count apart.
func TestVariantsOfOneIDAreEachCounted(t *testing.T) {
	source := newFakeSource()
	declared := resourceType("widgets")
	declared.Capabilities = declared.Capabilities[:2]
	source.connect(fixturePlugin, []string{"c1", "c2"}, declared)
	declared.ShortNames = []string{"wg"}
	source.types["fixture-plugin/c2"] = typesOf("1", declared)
	b := newBuilder(t, source)
	b.limits.perPlugin = 1
	held(t, b)

	assert.Len(t, resourceEntries(b.Snapshot()), 1)
	assert.Equal(t, 3, b.Snapshot().Omitted[fixturePlugin])
}

// selected is what one selection of the fixture plugin's resource entries costs, by allocations and by bytes.
func selected(b *Builder) (float64, uint64) {
	once := func() {
		b.publish.Lock()
		defer b.publish.Unlock()
		b.resources = nil
		_, _ = b.resourceParts(confirmedOnly(b.inventory, b.confirmed), b.names, b.plugins, 1)
	}
	allocations := testing.AllocsPerRun(5, once)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	once()
	runtime.ReadMemStats(&after)
	return allocations, after.TotalAlloc - before.TotalAlloc
}

// What does not fit the plugin's room is neither built nor joined: a selection costs what fits, over any number of
// connections.
func TestASelectionCostsWhatFitsThePlugin(t *testing.T) {
	connections := make([]string, 300)
	for i := range connections {
		connections[i] = fmt.Sprintf("c%03d", i)
	}
	t.Run("variants", func(t *testing.T) {
		source := newFakeSource()
		source.connect(fixturePlugin, connections, resourceType("widgets"))
		for i, connection := range connections {
			declared := resourceType("widgets")
			declared.ShortNames = []string{"w" + strings.Repeat("x", i%7) + strconv.Itoa(i)}
			source.types["fixture-plugin/"+connection] = typesOf("1", declared)
		}
		b := newBuilder(t, source)
		b.limits.perPlugin = 1
		held(t, b)

		allocations, _ := selected(b)

		assert.Less(t, allocations, 200.0)
	})
	t.Run("alike", func(t *testing.T) {
		source := newFakeSource()
		source.connect(fixturePlugin, connections, resourceType("widgets"))
		b := newBuilder(t, source)
		b.limits.connections = 2
		held(t, b)
		entries := resourceEntries(b.Snapshot())
		require.True(t, slices.Contains(entries, "fixture-plugin/op/widgets/get"))

		_, bytes := selected(b)

		assert.Less(t, bytes, uint64(100<<10))
	})
}
