package toolcatalog

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// world is what the connections of the fixture plugin declare, changed at random as a plugin and a person change it.
type world struct {
	source    *fakeSource
	random    *rand.Rand
	revisions map[string]int
	types     map[string]map[string]*declaredShape
	// silent are the connections whose reads are not answered.
	silent map[string]bool
}

// declaredShape is what one connection declares of one type.
type declaredShape struct {
	get, enumerate, actionable, denied bool
	name                               int
	actions                            map[string]int // the version of each action
}

func (w *world) shape() *declaredShape {
	out := &declaredShape{
		get: w.random.IntN(2) == 0, enumerate: true, actionable: w.random.IntN(4) != 0, denied: w.random.IntN(8) == 0,
		name: w.random.IntN(2), actions: map[string]int{},
	}
	for range w.random.IntN(5) {
		out.actions[fmt.Sprintf("a%d", w.random.IntN(6))] = w.random.IntN(2)
	}
	return out
}

// declare publishes what connection declares, under the revision it has.
func (w *world) declare(connection string) {
	route := fixturePlugin + "/" + connection
	var types []resourcev2.ResourceType
	for key := range w.source.typeActions {
		if strings.HasPrefix(key, route+"/") {
			delete(w.source.typeActions, key)
		}
	}
	for i := range 6 {
		id := fmt.Sprintf("t%d", i)
		shape := w.types[connection][id]
		if shape == nil {
			continue
		}
		declared := resourceType(id)
		declared.Capabilities = nil
		for _, one := range []struct {
			has bool
			op  resourcev2.Operation
		}{{shape.get, resourcev2.OperationGet}, {shape.enumerate, resourcev2.OperationEnumerate}, {shape.actionable, resourcev2.OperationAction}} {
			if one.has {
				declared.Capabilities = append(declared.Capabilities, resourcev2.Capability{Operation: one.op})
			}
		}
		declared.ShortNames = []string{fmt.Sprintf("n%d", shape.name)}
		types = append(types, declared)
		var actions []sdkaction.Descriptor
		for name, version := range shape.actions {
			action := resourceAction(name)
			action.Label = fmt.Sprintf("Check %d", version)
			actions = append(actions, action)
		}
		slices.SortFunc(actions, func(x, y sdkaction.Descriptor) int { return strings.Compare(x.ID, y.ID) })
		w.source.typeActions[route+"/"+id] = actions
	}
	w.source.types[route] = typesOf(strconv.Itoa(w.revisions[connection]), types...)
}

func (w *world) add(connection string) {
	w.revisions[connection]++
	w.types[connection] = map[string]*declaredShape{}
	for i := range 6 {
		if w.random.IntN(2) == 0 {
			w.types[connection][fmt.Sprintf("t%d", i)] = w.shape()
		}
	}
	w.declare(connection)
}

func newWorld(seed uint64) *world {
	w := &world{
		source: newFakeSource(), random: rand.New(rand.NewPCG(seed, 1)), revisions: map[string]int{},
		types: map[string]map[string]*declaredShape{}, silent: map[string]bool{},
	}
	w.source.connect(fixturePlugin, []string{"c0", "c1"})
	w.add("c0")
	w.add("c1")
	w.source.onTypes = func(_ context.Context, route string) error {
		if w.silent[strings.TrimPrefix(route, fixturePlugin+"/")] {
			return resourcev2.NewError("UNAVAILABLE", "no")
		}
		return nil
	}
	w.source.onTypeActions = func(_ context.Context, route, typ string) error {
		connection := strings.TrimPrefix(route, fixturePlugin+"/")
		if w.silent[connection] {
			return resourcev2.NewError("UNAVAILABLE", "no")
		}
		if shape := w.types[connection][typ]; shape != nil && shape.denied {
			return resourcev2.NewError("FORBIDDEN", "no")
		}
		return nil
	}
	return w
}

// step makes one change, and says what it was.
func (w *world) step(b *Builder, hold *func()) string {
	connections := w.source.inventory.Configured[fixturePlugin]
	connection := fmt.Sprintf("c%d", w.random.IntN(4))
	configured := slices.Contains(connections, connection)
	edit := func(change func()) {
		w.source.mu.Lock()
		change()
		w.source.mu.Unlock()
		b.Request()
	}
	switch w.random.IntN(9) {
	case 0: // Another catalog.
		if configured {
			edit(func() { w.add(connection) })
			return "declare " + connection
		}
	case 1: // One type moves under the same revision: what it declares says so.
		if configured {
			id := fmt.Sprintf("t%d", w.random.IntN(6))
			edit(func() {
				next := w.shape()
				if old := w.types[connection][id]; old != nil {
					next.name = 1 - old.name
				}
				w.types[connection][id] = next
				w.declare(connection)
			})
			return "type " + connection + "/" + id
		}
	case 2:
		edit(func() { w.silent[connection] = !w.silent[connection] })
		return "silent " + connection
	case 3:
		b.Invalidate(fixturePlugin, connection)
		return "invalidate " + connection
	case 4:
		(*hold)()
		*hold = b.HoldResources()
		return "hold"
	case 5: // A profile is added or removed.
		edit(func() {
			if configured {
				connections = slices.DeleteFunc(slices.Clone(connections), func(c string) bool { return c == connection })
			} else {
				connections = append(slices.Clone(connections), connection)
				w.add(connection)
			}
			w.source.inventory.Configured[fixturePlugin] = connections
			w.source.inventory.Connected[fixturePlugin] = slices.Clone(connections)
		})
		return "profile " + connection
	case 6:
		edit(func() { delete(w.source.plugins, fixturePlugin) })
		b.Wait()
		edit(func() { w.source.plugins[fixturePlugin] = fixturePlugin })
		return "plugin stop"
	default:
		b.Request()
		return "build"
	}
	return "nothing"
}

// said is what of a snapshot a person is told: the generation and the order of reads do not count.
func said(snapshot Snapshot) []string {
	var out []string
	for _, entry := range snapshot.Entries {
		if entry.Lane != LaneOp && entry.Lane != LaneAction {
			continue
		}
		out = append(out, fmt.Sprintf("%s %v +%d indexed=%t", entry.ID, entry.Connections, entry.MoreConnections,
			entry.Resource == nil || entry.Resource.ActionsIndexed))
	}
	return append(out, fmt.Sprintf("omitted %d, complete %t", snapshot.Omitted[fixturePlugin], snapshot.ResourcesComplete))
}

// Whatever happened before, what is published is what a builder that starts now publishes.
func TestTheIndexIsThatOfAFreshBuilder(t *testing.T) {
	for _, room := range []int{maxPluginEntries, 25, 12} {
		t.Run(strconv.Itoa(room), func(t *testing.T) {
			for seed := range uint64(150) {
				w := newWorld(seed)
				b := New(Options{Source: w.source})
				b.limits.perPlugin = room
				release := held(t, b)
				var steps []string
				for range 12 {
					steps = append(steps, w.step(b, &release))
					b.Wait()
				}
				w.source.mu.Lock()
				clear(w.silent)
				w.source.mu.Unlock()
				b.Request()
				b.Wait()

				fresh := New(Options{Source: w.source})
				fresh.limits.perPlugin = room
				held(t, fresh)
				equal := assert.Equal(t, said(fresh.Snapshot()), said(b.Snapshot()), "seed %d after %s", seed, strings.Join(steps, ", "))
				fresh.Close()
				b.Close()
				require.True(t, equal)
			}
		})
	}
}

// An operation that was cut for room is published when the connection that took the room is gone, also of a type that has
// no actions.
func TestARestoredOperationIsPublished(t *testing.T) {
	source := newFakeSource()
	gears, widgets := resourceType("gears"), resourceType("widgets")
	gears.Capabilities, widgets.Capabilities = gears.Capabilities[:2], widgets.Capabilities[:2]
	source.connect(fixturePlugin, []string{"c1", "c2"}, gears)
	source.types["fixture-plugin/c2"] = typesOf("1", widgets)
	b := newBuilder(t, source)
	b.limits.perPlugin = 2
	held(t, b)

	source.mu.Lock()
	source.inventory.Configured[fixturePlugin] = []string{"c2"}
	source.inventory.Connected[fixturePlugin] = []string{"c2"}
	source.mu.Unlock()
	b.Build(t.Context())
	b.Wait()

	assert.Equal(t, []string{"fixture-plugin/op/widgets/enumerate", "fixture-plugin/op/widgets/get"}, resourceEntries(b.Snapshot()))
}

// A variant that comes to say what the kept one says leaves its id without a suffix.
func TestAVariantThatCameToMatchLeavesNoSuffix(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1", "c2"}, resourceType("widgets"))
	other := resourceAction("check")
	other.Label = "Check again"
	source.typeActions["fixture-plugin/c2/widgets"] = []sdkaction.Descriptor{other}
	b := newBuilder(t, source)
	b.limits.perPlugin = 1
	held(t, b)

	source.mu.Lock()
	source.typeActions["fixture-plugin/c2/widgets"] = []sdkaction.Descriptor{resourceAction("check")}
	source.types["fixture-plugin/c2"] = typesOf("2", resourceType("widgets"))
	source.mu.Unlock()
	b.Request()
	b.Wait()

	assert.Equal(t, []string{"fixture-plugin/action/widgets/check"}, resourceEntries(b.Snapshot()))
}

// The room that a connection's cut actions can take is its own to give: when one of its types moves, under the same
// revision, the others are read again.
func TestAConnectionThatMovedWithinItsRoomHasItsCutActionsRead(t *testing.T) {
	source := newFakeSource()
	a, c := resourceType("a"), resourceType("b")
	a.Capabilities, c.Capabilities = a.Capabilities[2:], c.Capabilities[2:]
	source.connect(fixturePlugin, []string{"c1"}, a, c)
	for route := range source.typeActions {
		source.typeActions[route] = []sdkaction.Descriptor{resourceAction("x"), resourceAction("y")}
	}
	b := newBuilder(t, source)
	b.limits.perPlugin = 3
	held(t, b)
	require.Len(t, resourceEntries(b.Snapshot()), 3)

	source.mu.Lock()
	a.ShortNames = []string{"moved"}
	source.types["fixture-plugin/c1"] = typesOf("1", a, c)
	source.typeActions["fixture-plugin/c1/a"] = nil
	source.mu.Unlock()
	b.Request()
	b.Wait()

	assert.Equal(t, []string{"fixture-plugin/action/b/x", "fixture-plugin/action/b/y"}, resourceEntries(b.Snapshot()))
}

// retained is how many connections anything is held of.
func retained(b *Builder) int {
	b.publish.Lock()
	defer b.publish.Unlock()
	return len(b.fill.routes) + len(b.fill.failed)
}

// Connections that came and went leave nothing behind.
func TestRemovedConnectionsLeaveNoState(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c"}, resourceType("widgets"))
	b := newBuilder(t, source)
	held(t, b)
	before := retained(b)
	set := func(connections []string) {
		source.mu.Lock()
		source.inventory.Configured[fixturePlugin] = connections
		source.inventory.Connected[fixturePlugin] = connections
		source.mu.Unlock()
		b.Build(t.Context())
		b.Wait()
	}
	for i := range 1000 {
		one := fmt.Sprintf("gone%d", i)
		source.mu.Lock()
		source.types["fixture-plugin/"+one] = typesOf("1", resourceType("widgets"))
		source.mu.Unlock()
		set([]string{"c", one})
		set([]string{"c"})
	}

	assert.Equal(t, before, retained(b))
}
