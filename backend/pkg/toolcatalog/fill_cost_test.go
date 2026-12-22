package toolcatalog

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A connection whose read hung is read after the others, also when the pass that saw it hang was overtaken.
func TestAConnectionThatHungIsReadLast(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := newFakeSource()
		source.connect(fixturePlugin, []string{"c", "z"}, resourceType("widgets"))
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

// factsHeld is how many facts the fill holds of the fixture plugin.
func factsHeld(b *Builder) int {
	b.publish.Lock()
	defer b.publish.Unlock()
	var count int
	if facts := b.fill.facts[fixturePlugin]; facts != nil {
		for _, of := range facts.types {
			count += len(of)
		}
	}
	return count
}

// manyAlike is a source of connections that declare one type each, alike unless vary says otherwise.
func manyAlike(vary bool) (*fakeSource, []string) {
	connections := make([]string, 300)
	for i := range connections {
		connections[i] = fmt.Sprintf("c%03d", i)
	}
	source := newFakeSource()
	source.connect(fixturePlugin, connections, resourceType("widgets"))
	if vary {
		for i, connection := range connections {
			declared := resourceType("widgets")
			declared.ShortNames = []string{"w" + strconv.Itoa(i)}
			source.types["fixture-plugin/"+connection] = typesOf("1", declared)
		}
	}
	return source, connections
}

// What is held of a plugin is one fact for each id and content, over any number of connections, and no more than its room.
func TestWhatIsHeldIsBoundedByThePluginsRoom(t *testing.T) {
	t.Run("alike", func(t *testing.T) {
		source, connections := manyAlike(false)
		b := newBuilder(t, source)
		b.limits.connections = 2
		held(t, b)

		assert.Equal(t, 3, factsHeld(b), "one action and two operations")
		get := byID(t, b.Snapshot(), "fixture-plugin/op/widgets/get")
		assert.Equal(t, connections[:2], get.Connections)
		assert.Equal(t, len(connections)-2, get.MoreConnections)
	})
	t.Run("variants", func(t *testing.T) {
		source, _ := manyAlike(true)
		b := newBuilder(t, source)
		b.limits.perPlugin = 1
		held(t, b)

		assert.Equal(t, 1, factsHeld(b))
		assert.Len(t, resourceEntries(b.Snapshot()), 1)
		assert.Equal(t, 3*300-1, b.Snapshot().Omitted[fixturePlugin])
	})
}

// A read that is denied leaves nothing of what was held of the type, also of a type that is read again for room.
func TestADeniedReadOfACutTypeLeavesNothingOfIt(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1", "c2"}, resourceType("gears"))
	source.types["fixture-plugin/c2"] = typesOf("1", resourceType("widgets"))
	actions := []sdkaction.Descriptor{resourceAction("x"), resourceAction("y"), resourceAction("z")}
	source.typeActions["fixture-plugin/c1/gears"] = actions
	source.typeActions["fixture-plugin/c2/widgets"] = actions
	var reads atomic.Int32
	source.onTypeActions = func(_ context.Context, route, _ string) error {
		if route == "fixture-plugin/c2" && reads.Add(1) > 1 {
			return resourcev2.NewError("FORBIDDEN", "no")
		}
		return nil
	}
	b := newBuilder(t, source)
	b.limits.perPlugin = 4
	held(t, b)
	require.Contains(t, resourceEntries(b.Snapshot()), "fixture-plugin/action/widgets/x")

	source.mu.Lock()
	source.inventory.Configured[fixturePlugin] = []string{"c2"}
	source.inventory.Connected[fixturePlugin] = []string{"c2"}
	source.mu.Unlock()
	b.Build(t.Context())
	b.Wait()

	require.EqualValues(t, 2, reads.Load())
	assert.NotContains(t, resourceEntries(b.Snapshot()), "fixture-plugin/action/widgets/x")
}

// What a mark keeps out of the publication takes no room: what was cut for it comes back.
func TestMarkedActionsTakeNoRoom(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1", "c2"}, resourceType("gears"))
	source.types["fixture-plugin/c2"] = typesOf("1", resourceType("widgets"))
	source.typeActions["fixture-plugin/c2/widgets"] = []sdkaction.Descriptor{resourceAction("check")}
	b := newBuilder(t, source)
	b.limits.perPlugin = 1
	held(t, b)
	require.Equal(t, []string{"fixture-plugin/action/gears/check"}, resourceEntries(b.Snapshot()))

	source.mu.Lock()
	source.onTypes = func(_ context.Context, route string) error {
		if route == "fixture-plugin/c1" {
			return resourcev2.NewError("UNAVAILABLE", "no")
		}
		return nil
	}
	source.mu.Unlock()
	b.Invalidate(fixturePlugin, "c1")
	b.Wait()

	assert.Equal(t, []string{"fixture-plugin/action/widgets/check"}, resourceEntries(b.Snapshot()))
}

// An id with several contents keeps the suffix of the one that fits the room.
func TestAVariantThatFitsTheRoomKeepsItsSuffix(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1", "c2"}, resourceType("widgets"))
	other := resourceAction("check")
	other.Label = "Check again"
	source.typeActions["fixture-plugin/c2/widgets"] = []sdkaction.Descriptor{other}
	b := newBuilder(t, source)
	b.limits.perPlugin = 1
	held(t, b)

	entries := resourceEntries(b.Snapshot())
	require.Len(t, entries, 1)
	assert.NotEqual(t, "fixture-plugin/action/widgets/check", entries[0])
	assert.True(t, strings.HasPrefix(entries[0], "fixture-plugin/action/widgets/check"), entries[0])

	// Also when the connection of the variant that is kept is read again and the other is not.
	for _, connection := range []string{"c1", "c2"} {
		b.Invalidate(fixturePlugin, connection)
		b.Wait()
		again := resourceEntries(b.Snapshot())
		require.Len(t, again, 1, connection)
		assert.NotEqual(t, "fixture-plugin/action/widgets/check", again[0], connection)
	}
}

// A connection that has nothing to show still has what it leaves out counted.
func TestAConnectionWithNothingToShowIsCounted(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1", "c2"}, resourceType("widgets"))
	source.types["fixture-plugin/c2"] = typesOf("1", resourceType("a\u200b"))
	b := newBuilder(t, source)
	held(t, b)

	assert.Equal(t, 1, b.Snapshot().Omitted[fixturePlugin])
}

// BenchmarkResourceSelection measures one selection over many connections.
func BenchmarkResourceSelection(b *testing.B) {
	for name, vary := range map[string]bool{"alike": false, "variants": true} {
		b.Run(name, func(b *testing.B) {
			source, _ := manyAlike(vary)
			builder := New(Options{Source: source})
			defer builder.Close()
			builder.limits.perPlugin = 4
			builder.Build(b.Context())
			defer builder.HoldResources()()
			builder.Wait()
			b.ReportAllocs()
			for b.Loop() {
				builder.publish.Lock()
				builder.resources = nil
				_, _ = builder.resourceParts(confirmedOnly(builder.inventory, builder.confirmed), builder.names, builder.plugins, 1)
				builder.publish.Unlock()
			}
		})
	}
}
