package toolcatalog

import (
	"context"
	"fmt"
	"strconv"
	"strings"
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

// Actions that the plugin's room left out are published when there is room, and until then their type says that it lacks
// some.
func TestActionsCutForRoomArePublishedWhenItOpens(t *testing.T) {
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

// Every publication of a fill is one selection, and a fill publishes each connection's types and actions once.
func TestAFillSelectsOncePerPublication(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1", "c2", "c3"}, resourceType("widgets"), resourceType("gears"))
	b := newBuilder(t, source)
	held(t, b)

	b.publish.Lock()
	defer b.publish.Unlock()
	assert.Equal(t, uint64(6), b.selections)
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

// mostHeld is the most that the fill holds of one connection.
func mostHeld(b *Builder) int {
	b.publish.Lock()
	defer b.publish.Unlock()
	var most int
	for _, state := range b.fill.routes {
		var count int
		for _, t := range state.types {
			count += len(t.ops) + len(t.actions)
		}
		most = max(most, count)
	}
	return most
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

// What is held of each connection is no more than the plugin's room, and what is published no more than it over all.
func TestWhatIsHeldIsBoundedByThePluginsRoom(t *testing.T) {
	t.Run("alike", func(t *testing.T) {
		source, connections := manyAlike(false)
		b := newBuilder(t, source)
		b.limits.connections = 2
		held(t, b)

		assert.Equal(t, 3, mostHeld(b), "one action and two operations")
		get := byID(t, b.Snapshot(), "fixture-plugin/op/widgets/get")
		assert.Equal(t, connections[:2], get.Connections)
		assert.Equal(t, len(connections)-2, get.MoreConnections)
	})
	t.Run("variants", func(t *testing.T) {
		source, _ := manyAlike(true)
		b := newBuilder(t, source)
		b.limits.perPlugin = 1
		held(t, b)

		assert.Equal(t, 1, mostHeld(b))
		assert.Len(t, resourceEntries(b.Snapshot()), 1)
		assert.Equal(t, 3*300-1, b.Snapshot().Omitted[fixturePlugin])
	})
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

// manyTypes is a source of three connections that declare the same 600 types of 12 actions.
func manyTypes() *fakeSource {
	types := make([]resourcev2.ResourceType, 600)
	for i := range types {
		types[i] = resourceType(fmt.Sprintf("t%03d", i))
	}
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1", "c2", "c3"}, types...)
	actions := make([]sdkaction.Descriptor, 12)
	for i := range actions {
		actions[i] = resourceAction(fmt.Sprintf("a%02d", i))
	}
	for route := range source.typeActions {
		source.typeActions[route] = actions
	}
	return source
}

// BenchmarkResourceSelection measures one selection.
func BenchmarkResourceSelection(b *testing.B) {
	for name, of := range map[string]struct {
		source func() *fakeSource
		room   int
	}{
		"300 alike":            {func() *fakeSource { source, _ := manyAlike(false); return source }, 4},
		"300 variants":         {func() *fakeSource { source, _ := manyAlike(true); return source }, 4},
		"3 of 600 types of 12": {manyTypes, maxPluginEntries},
	} {
		b.Run(name, func(b *testing.B) {
			builder := New(Options{Source: of.source()})
			defer builder.Close()
			builder.limits.perPlugin = of.room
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
