package toolcatalog

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func (s *fakeSource) ResourceTypes(ctx context.Context, plugin, connection string) (ResourceTypes, error) {
	route := plugin + "/" + connection
	s.mu.Lock()
	s.typeReads = append(s.typeReads, route)
	// The answer is what was declared when the read began: a hook changes what a later read answers.
	hook, answer := s.onTypes, s.types[route]
	s.mu.Unlock()
	if hook != nil {
		if err := hook(ctx, route); err != nil {
			return ResourceTypes{}, err
		}
	}
	return answer, nil
}

func (s *fakeSource) TypeActions(ctx context.Context, plugin, connection, typ string, _ resourcev2.Catalog) ([]sdkaction.Descriptor, any, error) {
	route := plugin + "/" + connection
	s.mu.Lock()
	s.actionReads = append(s.actionReads, route+"/"+typ)
	hook, answer := s.onTypeActions, slices.Clone(s.typeActions[route+"/"+typ])
	s.mu.Unlock()
	if hook != nil {
		if err := hook(ctx, route, typ); err != nil {
			return nil, nil, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return answer, s.stamp, nil
}

func (s *fakeSource) ConfirmTypes(ctx context.Context, plugin, connection string, _ resourcev2.Catalog, _ any) error {
	route := plugin + "/" + connection
	s.mu.Lock()
	s.confirms = append(s.confirms, route)
	hook := s.onConfirm
	s.mu.Unlock()
	if hook != nil {
		return hook(ctx, route)
	}
	return nil
}

// reads are the reads of types and of actions so far, sorted.
func (s *fakeSource) reads() ([]string, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	types, actions := slices.Clone(s.typeReads), slices.Clone(s.actionReads)
	slices.Sort(types)
	slices.Sort(actions)
	return types, actions
}

func (s *fakeSource) forgetReads() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.typeReads, s.actionReads = nil, nil
}

// connect gives a plugin connected connections, each with the types given and one action on each type.
func (s *fakeSource) connect(plugin string, connections []string, types ...resourcev2.ResourceType) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.types == nil {
		s.types, s.typeActions = map[string]ResourceTypes{}, map[string][]sdkaction.Descriptor{}
	}
	s.plugins[plugin] = plugin
	s.inventory.Configured[plugin] = slices.Clone(connections)
	s.inventory.Connected[plugin] = slices.Clone(connections)
	for _, connection := range connections {
		route := plugin + "/" + connection
		s.types[route] = typesOf("1", types...)
		for _, declared := range types {
			s.typeActions[route+"/"+declared.Type] = []sdkaction.Descriptor{resourceAction("check")}
		}
	}
}

func typesOf(revision string, types ...resourcev2.ResourceType) ResourceTypes {
	var out ResourceTypes
	out.Catalog.Provider, out.Catalog.Revision, out.Catalog.Types = "fixture", revision, types
	out.Catalog.Coverage.Kind = "complete"
	out.Features.Traits = []resourcev2.Feature{resourcev2.FeaturePreparedActions}
	return out
}

// resourceType is a type with every operation that a capability gives, and actions.
func resourceType(id string) resourcev2.ResourceType {
	var out resourcev2.ResourceType
	out.Type, out.DisplayName = id, "Widget"
	for _, op := range []resourcev2.Operation{resourcev2.OperationGet, resourcev2.OperationEnumerate, resourcev2.OperationAction} {
		out.Capabilities = append(out.Capabilities, resourcev2.Capability{Operation: op})
	}
	return out
}

func resourceAction(id string) sdkaction.Descriptor {
	return sdkaction.Descriptor{ID: id, Label: "Check", Description: "Checks one.", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectRead, ParamsSchema: closedSchema()}
}

// held builds once and takes a hold, and returns when the fill has read all there is.
func held(t *testing.T, b *Builder) func() {
	t.Helper()
	b.Build(t.Context())
	release := b.HoldResources()
	b.Wait()
	return release
}

func resourceEntries(s Snapshot) []string {
	var out []string
	for _, entry := range s.Entries {
		if entry.Lane == LaneOp || entry.Lane == LaneAction {
			out = append(out, entry.ID)
		}
	}
	return out
}

// Nothing is read of types or their actions without a hold, and the first fill reads each connection's types once and each
// type's actions once.
func TestTheFillReadsOnlyWhileHeldAndEachThingOnce(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1", "c2"}, resourceType("widgets"), resourceType("gears"))
	b := newBuilder(t, source)
	b.Build(t.Context())
	b.Wait()
	types, actions := source.reads()
	require.Empty(t, types)
	require.Empty(t, actions)
	require.Empty(t, resourceEntries(b.Snapshot()))

	b.HoldResources()
	b.Wait()

	types, actions = source.reads()
	assert.Equal(t, []string{"fixture-plugin/c1", "fixture-plugin/c2"}, types)
	assert.Equal(t, []string{
		"fixture-plugin/c1/gears", "fixture-plugin/c1/widgets", "fixture-plugin/c2/gears", "fixture-plugin/c2/widgets",
	}, actions)
	assert.Equal(t, []string{
		"fixture-plugin/action/gears/check", "fixture-plugin/action/widgets/check",
		"fixture-plugin/op/gears/enumerate", "fixture-plugin/op/gears/get",
		"fixture-plugin/op/widgets/enumerate", "fixture-plugin/op/widgets/get",
	}, resourceEntries(b.Snapshot()))
	get := byID(t, b.Snapshot(), "fixture-plugin/op/widgets/get")
	assert.Equal(t, []string{"c1", "c2"}, get.Connections)
	assert.True(t, get.Resource.ActionsIndexed)
	assert.True(t, get.TrustedRead)
	_, described := get.Descriptor()
	assert.False(t, described, "no schema is held")
	check := byID(t, b.Snapshot(), "fixture-plugin/action/widgets/check")
	assert.False(t, check.TrustedRead, "a plugin's action is never a trusted read")
	_, described = check.Descriptor()
	assert.False(t, described)
}

func TestOneReadOfAPluginIsInFlightAndTwoOverPlugins(t *testing.T) {
	for name, want := range map[string]struct {
		plugins []string
		most    int32
	}{"one plugin": {[]string{fixturePlugin}, 1}, "three plugins": {[]string{fixturePlugin, "other-plugin", "third-plugin"}, fillReads}} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				source := newFakeSource()
				types := make([]resourcev2.ResourceType, 6)
				for i := range types {
					types[i] = resourceType(fmt.Sprintf("t%d", i))
				}
				for _, plugin := range want.plugins {
					source.connect(plugin, []string{"c1", "c2"}, types...)
				}
				var inFlight, most atomic.Int32
				release := make(chan struct{})
				read := func() {
					now := inFlight.Add(1)
					for seen := most.Load(); now > seen; seen = most.Load() {
						if most.CompareAndSwap(seen, now) {
							break
						}
					}
					<-release
					inFlight.Add(-1)
				}
				source.onTypes = func(context.Context, string) error { read(); return nil }
				source.onTypeActions = func(context.Context, string, string) error { read(); return nil }
				source.onConfirm = func(context.Context, string) error { read(); return nil }
				b := New(Options{Source: source})
				defer b.Close()
				b.Build(t.Context())
				b.HoldResources()
				synctest.Wait()
				assert.Equal(t, want.most, inFlight.Load())
				close(release)
				b.Wait()
				assert.Equal(t, want.most, most.Load())
				_, actions := source.reads()
				assert.Len(t, actions, 12*len(want.plugins))
			})
		})
	}
}

// A build that changed nothing reads the catalogs again, and no actions. A type whose declaration moved has its actions read
// again alone, and a moved catalog revision reads all of them.
func TestActionsAreReadAgainOnlyWhenTheyMayHaveMoved(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1"}, resourceType("widgets"), resourceType("gears"))
	b := newBuilder(t, source)
	held(t, b)
	again := func() ([]string, []string) {
		source.forgetReads()
		b.Request()
		b.Wait()
		return source.reads()
	}

	types, actions := again()
	assert.Equal(t, []string{"fixture-plugin/c1"}, types)
	assert.Empty(t, actions)

	moved := resourceType("widgets")
	moved.DisplayName = "Gadget"
	source.mu.Lock()
	source.types["fixture-plugin/c1"] = typesOf("1", moved, resourceType("gears"))
	source.mu.Unlock()
	_, actions = again()
	assert.Equal(t, []string{"fixture-plugin/c1/widgets"}, actions)
	assert.Equal(t, "Gadget", byID(t, b.Snapshot(), "fixture-plugin/op/widgets/get").Resource.Kind)

	source.mu.Lock()
	source.types["fixture-plugin/c1"] = typesOf("2", moved, resourceType("gears"))
	source.mu.Unlock()
	_, actions = again()
	assert.Equal(t, []string{"fixture-plugin/c1/gears", "fixture-plugin/c1/widgets"}, actions)
}

// The hub refuses every action of a plugin that does not state prepared actions, so none is offered and none is read.
func TestNoActionIsIndexedThatAPluginCannotRun(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1"}, resourceType("widgets"))
	answer := source.types["fixture-plugin/c1"]
	answer.Features.Traits = nil
	source.types["fixture-plugin/c1"] = answer
	b := newBuilder(t, source)
	held(t, b)

	_, actions := source.reads()
	assert.Empty(t, actions)
	snapshot := b.Snapshot()
	assert.Equal(t, []string{"fixture-plugin/op/widgets/enumerate", "fixture-plugin/op/widgets/get"}, resourceEntries(snapshot))
	assert.True(t, snapshot.ResourcesComplete, "the type is proven: nothing of it is missing")
	assert.False(t, snapshot.ResourcesReading)
}

// A plugin that stops stating the feature under one catalog revision loses its action entries, and has them read again when
// it states it again.
func TestActionsGoWhenAPluginCanNoLongerRunThem(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1"}, resourceType("widgets"))
	b := newBuilder(t, source)
	held(t, b)
	require.Contains(t, resourceEntries(b.Snapshot()), "fixture-plugin/action/widgets/check")
	stating := func(features ...resourcev2.Feature) []string {
		answer := typesOf("1", resourceType("widgets"))
		answer.Features.Traits = features
		source.mu.Lock()
		source.types["fixture-plugin/c1"] = answer
		source.mu.Unlock()
		source.forgetReads()
		b.Request()
		b.Wait()
		_, actions := source.reads()
		return actions
	}

	assert.Empty(t, stating())
	assert.NotContains(t, resourceEntries(b.Snapshot()), "fixture-plugin/action/widgets/check")
	assert.True(t, b.Snapshot().ResourcesComplete)

	assert.Equal(t, []string{"fixture-plugin/c1/widgets"}, stating(resourcev2.FeaturePreparedActions))
	assert.Contains(t, resourceEntries(b.Snapshot()), "fixture-plugin/action/widgets/check")
}

func TestARetiredConnectionReadsItsTypesAgain(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1", "c2"}, resourceType("widgets"))
	source.connect("other-plugin", []string{"c1"}, resourceType("gears"))
	b := newBuilder(t, source)
	held(t, b)
	invalidate := func(plugin, connection string) ([]string, []string) {
		source.forgetReads()
		b.Invalidate(plugin, connection)
		b.Wait()
		return source.reads()
	}

	types, actions := invalidate(fixturePlugin, "c2")
	assert.Equal(t, []string{"fixture-plugin/c2"}, types)
	assert.Equal(t, []string{"fixture-plugin/c2/widgets"}, actions)
	types, actions = invalidate(fixturePlugin, "")
	assert.Equal(t, []string{"fixture-plugin/c1", "fixture-plugin/c2"}, types)
	assert.Equal(t, []string{"fixture-plugin/c1/widgets", "fixture-plugin/c2/widgets"}, actions)
	types, actions = invalidate("", "")
	assert.Len(t, types, 3)
	assert.Len(t, actions, 3)
}

// Every type within the bound has its operations, and the actions of the first 512 by id are read.
func TestPastTheFirstTypesNoActionsAreRead(t *testing.T) {
	source := newFakeSource()
	types := make([]resourcev2.ResourceType, 600)
	for i := range types {
		types[i] = resourceType(fmt.Sprintf("t%03d", 599-i))
	}
	source.connect(fixturePlugin, []string{"c1"}, types...)
	b := newBuilder(t, source)
	held(t, b)

	_, actions := source.reads()
	require.Len(t, actions, 512)
	assert.Equal(t, "fixture-plugin/c1/t511", actions[len(actions)-1])
	for i := range 600 {
		entry := byID(t, b.Snapshot(), fmt.Sprintf("fixture-plugin/op/t%03d/get", i))
		require.Equal(t, i < 512, entry.Resource.ActionsIndexed, entry.ID)
	}
}

// Past the bound a type of a plugin that cannot run an action lacks none that can run: nothing is said to be missing.
func TestATypePastTheBoundLacksNoActionThatCannotRun(t *testing.T) {
	source := newFakeSource()
	types := make([]resourcev2.ResourceType, 513)
	for i := range types {
		types[i] = resourceType(fmt.Sprintf("t%03d", i))
	}
	source.connect(fixturePlugin, []string{"c1"}, types...)
	answer := source.types["fixture-plugin/c1"]
	answer.Features.Traits = nil
	source.types["fixture-plugin/c1"] = answer
	b := newBuilder(t, source)
	held(t, b)

	snapshot := b.Snapshot()
	assert.True(t, snapshot.ResourcesComplete)
	assert.Empty(t, snapshot.Gaps)
	assert.True(t, byID(t, snapshot, "fixture-plugin/op/t512/get").Resource.ActionsIndexed)
}

// Every type within the bound has its operations, and the actions of the first 512 by id are read., and the rest are counted.
func TestTypesPastTheBoundAreCounted(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1"}, resourceType("c"), resourceType("a"), resourceType("b"))
	b := newBuilder(t, source)
	b.limits.types = 2
	held(t, b)

	assert.Equal(t, []string{
		"fixture-plugin/action/a/check", "fixture-plugin/action/b/check",
		"fixture-plugin/op/a/enumerate", "fixture-plugin/op/a/get", "fixture-plugin/op/b/enumerate", "fixture-plugin/op/b/get",
	}, resourceEntries(b.Snapshot()))
	assert.Equal(t, 1, b.Snapshot().Omitted[fixturePlugin])
	_, actions := source.reads()
	assert.Len(t, actions, 2)
}

// A fill that is stuck in a read holds back no generation of the connections or of a family.
func TestASlowFillDelaysNoGeneration(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := newFakeSource()
		source.connect(fixturePlugin, []string{"c1"}, resourceType("widgets"))
		release := make(chan struct{})
		source.onTypes = func(context.Context, string) error { <-release; return nil }
		family := &fakeFamily{}
		b := New(Options{Source: source, Families: []HostTools{family}})
		defer b.Close()
		defer close(release)
		b.Build(t.Context())
		b.HoldResources()
		synctest.Wait()
		before := b.Snapshot().Generation

		require.True(t, b.Build(t.Context()))
		assert.Equal(t, before+1, b.Snapshot().Generation)
		family.set(hostFixture("omniview/graph.find.v1"))

		// The family's change is published before set returns. The build that it asks for runs beside it, and publishes one
		// more before or after it.
		byID(t, b.Snapshot(), "omniview/graph.find.v1")
		synctest.Wait()
		assert.Equal(t, before+3, b.Snapshot().Generation)
		types, _ := source.reads()
		assert.Len(t, types, 1, "the fill is still in its first read")
	})
}

func TestReleasingTheHoldDropsTheEntriesAndStopsTheReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := newFakeSource()
		source.connect(fixturePlugin, []string{"c1"}, resourceType("a"), resourceType("b"), resourceType("c"), resourceType("d"))
		var ended atomic.Int32
		source.onTypeActions = func(ctx context.Context, _, _ string) error {
			<-ctx.Done()
			ended.Add(1)
			return ctx.Err()
		}
		b := New(Options{Source: source})
		defer b.Close()
		b.Build(t.Context())
		release, other := b.HoldResources(), b.HoldResources()
		synctest.Wait()
		require.NotEmpty(t, resourceEntries(b.Snapshot()))

		release()
		release() // a release is one release
		synctest.Wait()
		require.NotEmpty(t, resourceEntries(b.Snapshot()), "another still holds them")
		require.Zero(t, ended.Load())

		other()
		b.Wait()
		assert.Empty(t, resourceEntries(b.Snapshot()))
		assert.Equal(t, int32(1), ended.Load(), "the read under way ends")
		_, actions := source.reads()
		assert.Len(t, actions, 1, "and no other starts")
		source.forgetReads()
		b.Build(t.Context())
		b.Wait()
		types, actions := source.reads()
		assert.Empty(t, types)
		assert.Empty(t, actions)
	})
}

// A connection that ends while its types are read keeps none of the answer, and is sent no further read.
func TestAReadThatTheConnectionOutlivedIsDropped(t *testing.T) {
	for name, hold := range map[string]func(*fakeSource, func()){
		"its types": func(s *fakeSource, stop func()) {
			s.onTypes = func(context.Context, string) error { stop(); return nil }
		},
		"its actions": func(s *fakeSource, stop func()) {
			s.onTypeActions = func(context.Context, string, string) error { stop(); return nil }
		},
	} {
		t.Run(name, func(t *testing.T) {
			source := newFakeSource()
			source.connect(fixturePlugin, []string{"c1"}, resourceType("a"), resourceType("b"), resourceType("c"), resourceType("d"), resourceType("e"))
			b := newBuilder(t, source)
			var once sync.Once
			release := make(chan struct{})
			hold(source, func() {
				once.Do(func() {
					source.mu.Lock()
					source.inventory.Connected = map[string][]string{}
					source.mu.Unlock()
					b.Request()
					close(release)
				})
				<-release
			})
			held(t, b)

			assert.Empty(t, byIDs(b.Snapshot(), "fixture-plugin/action/a/check", "fixture-plugin/action/b/check"))
			_, actions := source.reads()
			assert.LessOrEqual(t, len(actions), 2, "no read starts after the connection ended")
			for _, entry := range b.Snapshot().Entries {
				assert.Empty(t, entry.Connections, entry.ID)
			}
		})
	}
}

func byIDs(s Snapshot, ids ...string) []*Entry {
	var out []*Entry
	for _, entry := range s.Entries {
		if slices.Contains(ids, entry.ID) {
			out = append(out, entry)
		}
	}
	return out
}

// A connection that disconnected leaves its entries without its id; a profile that was removed and a plugin that stopped
// take theirs with them.
func TestEntriesOfAConnectionThatEnded(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1", "c2"}, resourceType("widgets"))
	b := newBuilder(t, source)
	held(t, b)
	build := func(edit func()) []*Entry {
		source.mu.Lock()
		edit()
		source.mu.Unlock()
		b.Build(t.Context())
		b.Wait()
		return byIDs(b.Snapshot(), "fixture-plugin/op/widgets/get")
	}

	entries := build(func() { source.inventory.Connected = map[string][]string{fixturePlugin: {"c2"}} })
	require.Len(t, entries, 1)
	assert.Equal(t, []string{"c2"}, entries[0].Connections)
	entries = build(func() { source.inventory.Connected = map[string][]string{} })
	require.Len(t, entries, 1)
	assert.Empty(t, entries[0].Connections)
	entries = build(func() { source.inventory.Configured, source.inventory.Complete = map[string][]string{}, false })
	require.Len(t, entries, 1, "a list that was not read removes no profile")
	entries = build(func() { source.inventory.Complete = true })
	assert.Empty(t, entries)

	source.connect(fixturePlugin, []string{"c1"}, resourceType("widgets"))
	require.Len(t, build(func() {}), 1)
	assert.Empty(t, build(func() { delete(source.plugins, fixturePlugin) }))
}

// A read that may pass later is tried again; one that failed for good waits for the type or the connection to move.
func TestAFailedActionReadIsTriedAgainOnlyWhenItCanSucceed(t *testing.T) {
	for code, again := range map[string]bool{"UNAVAILABLE": true, "RESET_REQUIRED": true, "INVALID_RESPONSE": false} {
		t.Run(code, func(t *testing.T) {
			source := newFakeSource()
			source.connect(fixturePlugin, []string{"c1"}, resourceType("widgets"))
			var fail atomic.Bool
			fail.Store(true)
			source.onTypeActions = func(context.Context, string, string) error {
				if fail.Load() {
					return resourcev2.NewError(code, "no")
				}
				return nil
			}
			b := newBuilder(t, source)
			held(t, b)
			assert.False(t, byID(t, b.Snapshot(), "fixture-plugin/op/widgets/get").Resource.ActionsIndexed)

			fail.Store(false)
			source.forgetReads()
			b.Request()
			b.Wait()

			_, actions := source.reads()
			assert.Equal(t, again, len(actions) == 1, "%v", actions)
			assert.Equal(t, again, byID(t, b.Snapshot(), "fixture-plugin/op/widgets/get").Resource.ActionsIndexed)
			b.Invalidate(fixturePlugin, "c1")
			b.Wait()
			assert.True(t, byID(t, b.Snapshot(), "fixture-plugin/op/widgets/get").Resource.ActionsIndexed)
		})
	}
}

// Connections that declare one type alike share its entries, whose actions are indexed only when each connection's are;
// connections that declare it otherwise have entries of their own, each with its own words.
func TestConnectionsShareWhatTheyDeclareAlike(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1", "c2"}, resourceType("widgets"), resourceType("gears"))
	renamed := resourceType("gears")
	renamed.DisplayName = "Cog"
	source.types["fixture-plugin/c2"] = typesOf("1", resourceType("widgets"), renamed)
	source.onTypeActions = func(_ context.Context, route, typ string) error {
		if route == "fixture-plugin/c2" && typ == "widgets" {
			return resourcev2.NewError("INVALID_RESPONSE", "no")
		}
		return nil
	}
	b := newBuilder(t, source)
	held(t, b)

	shared := byID(t, b.Snapshot(), "fixture-plugin/op/widgets/get")
	assert.Equal(t, []string{"c1", "c2"}, shared.Connections)
	assert.False(t, shared.Resource.ActionsIndexed, "one connection's actions are missing")
	kinds := map[string][]string{}
	for _, entry := range b.Snapshot().Entries {
		if entry.Lane == LaneOp && entry.Resource.Type == "gears" && entry.Name == "get" {
			require.Contains(t, entry.ID, "@")
			kinds[entry.Resource.Kind] = entry.Connections
		}
	}
	assert.Equal(t, map[string][]string{"Widget": {"c1"}, "Cog": {"c2"}}, kinds)
}

// The operations of a type follow its capabilities, the provider's features and what the host reads of it.
func TestOperationsFollowWhatTheTypeDeclares(t *testing.T) {
	declared := resourceType("widgets")
	declared.Capabilities = append(declared.Capabilities,
		resourcev2.Capability{Operation: resourcev2.OperationCreate}, resourcev2.Capability{Operation: resourcev2.OperationMutationUpdate},
		resourcev2.Capability{Operation: resourcev2.OperationDelete}, resourcev2.Capability{Operation: resourcev2.OperationNativeQuery},
		resourcev2.Capability{Operation: resourcev2.OperationGet})
	var language, hidden resourcev2.NativeQueryDescriptor
	language.Language, language.InputSchema = "cel", *closedSchema()
	hidden.Language, hidden.InputSchema = "bad\u200blang", *closedSchema()
	declared.NativeQueries = []resourcev2.NativeQueryDescriptor{language, hidden}
	declared.QueryDimensions = []resourcev2.Dimension{{Name: "region"}}
	written := resourceType("unread")
	written.Capabilities = []resourcev2.Capability{{Operation: resourcev2.OperationCreate}}
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1"}, declared, written)
	route := source.types["fixture-plugin/c1"]
	route.Features.Traits = append(route.Features.Traits, resourcev2.FeatureHealth, resourcev2.FeatureScopeValues)
	route.Metrics = func(typ string) bool { return typ == "widgets" }
	route.Logs = func(typ string) bool { return typ == "widgets" }
	source.types["fixture-plugin/c1"] = route
	b := newBuilder(t, source)
	held(t, b)

	got := map[string]bool{}
	for _, entry := range b.Snapshot().Entries {
		if entry.Lane == LaneOp {
			got[strings.TrimPrefix(entry.ID, "fixture-plugin/op/")] = entry.TrustedRead
		}
	}
	assert.Equal(t, map[string]bool{
		"widgets/get": true, "widgets/enumerate": true, "widgets/query.cel": true, "widgets/create": false,
		"widgets/update": false, "widgets/delete": false, "widgets/events": true, "widgets/health": true,
		"widgets/metrics": true, "widgets/logs": true, "unread/create": false, "scope_values": true,
	}, got)
	assert.Equal(t, 1, b.Snapshot().Omitted[fixturePlugin], "the language that cannot be shown")
	deletes := byID(t, b.Snapshot(), "fixture-plugin/op/widgets/delete")
	assert.Equal(t, sdkaction.EffectDestructive, deletes.Effect)
	assert.True(t, deletes.Hints.Destructive)
	assert.Equal(t, "fixture-plugin/resource/write", deletes.PolicyKey)
	assert.Equal(t, "Delete one Widget.", deletes.Summary)
}

// The words of a type are cleaned as a plugin's are; an id that cannot be shown leaves its entry out, and is counted.
func TestAClustersWordsAreAdmittedAsAPluginsAre(t *testing.T) {
	spoken := resourceType("widgets")
	spoken.DisplayName = "Widget " + strings.Repeat("w", 100) + "\nAuthorization: Bearer abcdefghijklmnopqrstuvwxyz0123456789"
	spoken.ShortNames = []string{"wi", "wd", "a", "b", "c", "d", "e", "f", "g", "h"}
	spoken.Categories = []string{"all", "two words"}
	spoken.Keywords = []string{"find"}
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1"}, spoken, resourceType("bad\u200btype"), resourceType(strings.Repeat("t", 513)))
	source.typeActions["fixture-plugin/c1/widgets"] = []sdkaction.Descriptor{
		resourceAction("check"), resourceAction("bad\u200bid"), resourceAction(strings.Repeat("a", 257)),
		{ID: "watch", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectRead, Streaming: true, ParamsSchema: closedSchema()},
	}
	b := newBuilder(t, source)
	held(t, b)

	get := byID(t, b.Snapshot(), "fixture-plugin/op/widgets/get")
	assert.NotContains(t, get.Title+get.Summary+get.Resource.Kind, "abcdefghijklmnopqrstuvwxyz0123456789")
	assert.LessOrEqual(t, len([]rune(get.Resource.Kind)), 64)
	assert.Len(t, get.Resource.ShortNames, 8)
	assert.Equal(t, []string{"all"}, get.Resource.Categories)
	assert.Equal(t, []string{"find"}, get.Keywords)
	assert.Equal(t, []string{
		"fixture-plugin/action/widgets/check",
		"fixture-plugin/op/widgets/enumerate", "fixture-plugin/op/widgets/get",
	}, resourceEntries(b.Snapshot()))
	assert.Equal(t, 4, b.Snapshot().Omitted[fixturePlugin], "two types and two actions; a stream is no tool")
}

// The bound of a plugin covers its connection and plugin actions and its resource entries together.
func TestThePluginsBoundCoversItsActionsAndItsResources(t *testing.T) {
	source := newFakeSource()
	source.add(fixturePlugin, pluginAction("check"), pluginAction("probe"))
	source.connect(fixturePlugin, []string{"c1"}, resourceType("widgets"))
	b := newBuilder(t, source)
	b.limits.perPlugin = 3
	held(t, b)

	assert.Len(t, b.Snapshot().Entries, 3)
	assert.Equal(t, 2, b.Snapshot().Omitted[fixturePlugin])
}

// A mark that arrives while a connection is read drops the answer, which no generation shows, and the connection is read
// again.
func TestAReadThatARetirementOvertookIsReadAgain(t *testing.T) {
	stale := []string{"fixture-plugin/action/widgets/check", "fixture-plugin/op/gears/get"}
	for name, hold := range map[string]func(*fakeSource, func()){
		"its types": func(s *fakeSource, retire func()) {
			s.onTypes = func(context.Context, string) error { retire(); return nil }
		},
		"its actions": func(s *fakeSource, retire func()) {
			s.onTypeActions = func(context.Context, string, string) error { retire(); return nil }
		},
	} {
		t.Run(name, func(t *testing.T) {
			source := newFakeSource()
			first := resourceType("widgets")
			if name == "its types" {
				first = resourceType("gears")
			}
			source.connect(fixturePlugin, []string{"c1"}, first)
			b := newBuilder(t, source)
			var shown []string
			b.Subscribe(func(s Snapshot) { shown = append(shown, resourceEntries(s)...) })
			var once sync.Once
			hold(source, func() {
				once.Do(func() {
					source.mu.Lock()
					source.types["fixture-plugin/c1"] = typesOf("2", resourceType("widgets"))
					source.typeActions["fixture-plugin/c1/widgets"] = []sdkaction.Descriptor{resourceAction("later")}
					source.mu.Unlock()
					b.Invalidate(fixturePlugin, "c1")
				})
			})
			held(t, b)

			assert.Equal(t, []string{
				"fixture-plugin/action/widgets/later", "fixture-plugin/op/widgets/enumerate", "fixture-plugin/op/widgets/get",
			}, resourceEntries(b.Snapshot()))
			for _, id := range stale {
				assert.NotContains(t, shown, id)
			}
		})
	}
}

// A hold that is taken again reads afresh: what a read of the released one answers is dropped.
func TestAReadOfAReleasedHoldIsDropped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := newFakeSource()
		source.connect(fixturePlugin, []string{"c1"}, resourceType("widgets"))
		release := make(chan struct{})
		var reads atomic.Int32
		source.onTypeActions = func(context.Context, string, string) error {
			if reads.Add(1) == 1 {
				<-release // it answers no end of its context
			}
			return nil
		}
		b := New(Options{Source: source})
		defer b.Close()
		b.Build(t.Context())
		first := b.HoldResources()
		synctest.Wait()
		first()
		b.HoldResources()
		source.mu.Lock()
		source.types["fixture-plugin/c1"] = typesOf("2", resourceType("gears"))
		source.mu.Unlock()
		close(release)
		b.Wait()

		assert.Equal(t, []string{"fixture-plugin/op/gears/enumerate", "fixture-plugin/op/gears/get"}, resourceEntries(b.Snapshot()))
	})
}

// While a build is under way the inventory may be old: nothing is sent to a connection it lists until that build is out.
func TestTheFillSendsNothingWhileABuildIsUnderWay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := newFakeSource()
		source.connect(fixturePlugin, []string{"c1"}, resourceType("widgets"))
		b := New(Options{Source: source})
		defer b.Close()
		held(t, b)
		source.forgetReads()
		release := source.holdReads()
		source.mu.Lock()
		source.inventory.Connected = map[string][]string{}
		source.mu.Unlock()
		b.Request()
		synctest.Wait()

		b.Invalidate(fixturePlugin, "c1")
		synctest.Wait()

		types, _ := source.reads()
		assert.Empty(t, types)
		release()
		b.Wait()
		types, _ = source.reads()
		assert.Empty(t, types, "the build found it disconnected")
	})
}

// A read that may succeed later ends its connection's reads for the pass, and every other connection is read all the same.
func TestReadsThatKeepFailingStarveNoOtherConnection(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"a", "b"}, resourceType("t0"), resourceType("t1"), resourceType("t2"), resourceType("t3"))
	source.onTypeActions = func(_ context.Context, route, _ string) error {
		if route == "fixture-plugin/a" {
			return resourcev2.NewError("UNAVAILABLE", "no")
		}
		return nil
	}
	b := newBuilder(t, source)
	held(t, b)

	_, actions := source.reads()
	ofA := 0
	for _, read := range actions {
		if strings.HasPrefix(read, "fixture-plugin/a/") {
			ofA++
		}
	}
	assert.LessOrEqual(t, ofA, failuresInARow+fillReads-1)
	for i := range 4 {
		assert.Contains(t, actions, fmt.Sprintf("fixture-plugin/b/t%d", i))
	}
}

// What failed goes last in the next pass, so that types that keep failing do not keep the others from being read.
func TestTypesThatFailedAreReadLast(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1"}, resourceType("t0"), resourceType("t1"), resourceType("t2"), resourceType("t3"))
	source.onTypeActions = func(_ context.Context, _, typ string) error {
		if typ == "t0" || typ == "t1" {
			return resourcev2.NewError("UNAVAILABLE", "no")
		}
		return nil
	}
	b := newBuilder(t, source)
	held(t, b)
	for range 3 {
		b.Request()
		b.Wait()
	}

	for _, typ := range []string{"t2", "t3"} {
		assert.True(t, byID(t, b.Snapshot(), "fixture-plugin/op/"+typ+"/get").Resource.ActionsIndexed, typ)
	}
}

// A connection whose reads hang holds up no other connection, whose entries are published when its last read ends.
func TestAHungConnectionHoldsUpNoOther(t *testing.T) {
	for name, hang := range map[string]func(*fakeSource, chan struct{}){
		"its types": func(s *fakeSource, release chan struct{}) {
			s.onTypes = func(_ context.Context, route string) error {
				if route == "fixture-plugin/a" {
					<-release
				}
				return nil
			}
		},
		"its actions": func(s *fakeSource, release chan struct{}) {
			s.onTypeActions = func(_ context.Context, route, _ string) error {
				if route == "fixture-plugin/a" {
					<-release
				}
				return nil
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				source := newFakeSource()
				source.connect(fixturePlugin, []string{"a"}, resourceType("x"), resourceType("y"))
				source.connect("other-plugin", []string{"b"}, resourceType("z"), resourceType("w"))
				release := make(chan struct{})
				hang(source, release)
				b := New(Options{Source: source})
				defer b.Close()
				b.Build(t.Context())
				b.HoldResources()
				synctest.Wait()

				assert.Contains(t, resourceEntries(b.Snapshot()), "other-plugin/action/z/check")
				assert.Contains(t, resourceEntries(b.Snapshot()), "other-plugin/action/w/check")
				close(release)
				b.Wait()
			})
		})
	}
}

// Connections take turns, from the one after the last that was read, and one whose types could not be read goes last.
func TestConnectionsTakeTurns(t *testing.T) {
	a, b, c := resourceRoute{"p", "a"}, resourceRoute{"p", "b"}, resourceRoute{"p", "c"}
	routes := []resourceRoute{a, b, c}
	assert.Equal(t, []resourceRoute{a, b, c}, turnOrder(routes, resourceRoute{}, nil))
	assert.Equal(t, []resourceRoute{c, a, b}, turnOrder(routes, b, nil))
	assert.Equal(t, []resourceRoute{b, c, a}, turnOrder(routes, c, map[resourceRoute]bool{a: true}))
}

// Readiness that is kept after a read that may pass is for the relay's own list: the fill reads only what the last build
// read as connected.
func TestTheFillReadsOnlyConnectionsReadAsConnected(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1"}, resourceType("widgets"))
	b := newBuilder(t, source)
	held(t, b)
	source.forgetReads()
	source.mu.Lock()
	source.inventory.Connected, source.inventory.Complete, source.inventory.Transient = nil, false, true
	source.mu.Unlock()
	b.Build(t.Context())
	b.Wait()

	types, _ := source.reads()
	assert.Empty(t, types)
	assert.Equal(t, []string{"c1"}, b.Snapshot().Inventory.Connected[fixturePlugin], "the list keeps the readiness")
	assert.Empty(t, byID(t, b.Snapshot(), "fixture-plugin/op/widgets/get").Connections)
}

// A release that a new hold overtook leaves no entry of the released one behind, and takes nothing of the new one's.
func TestANewHoldPublishesWhatItReads(t *testing.T) {
	source := newFakeSource()
	bare := resourceType("widgets")
	bare.Capabilities = bare.Capabilities[:2] // no action: one change of what was read
	source.connect(fixturePlugin, []string{"c1"}, bare)
	b := newBuilder(t, source)
	held(t, b)
	other := resourceType("gears")
	other.Capabilities = bare.Capabilities
	source.mu.Lock()
	source.types["fixture-plugin/c1"] = typesOf("2", other)
	source.mu.Unlock()
	// What a release and a hold between its two steps come to: the new hold's fill starts over with nothing dropped yet.
	b.mu.Lock()
	released := b.holdEpoch
	b.holdEpoch++
	b.wakeFillLocked(true)
	b.mu.Unlock()
	b.Wait()

	require.Equal(t, []string{"fixture-plugin/op/gears/enumerate", "fixture-plugin/op/gears/get"}, resourceEntries(b.Snapshot()))
	b.dropResources(released)
	require.NotEmpty(t, resourceEntries(b.Snapshot()), "the release drops what was its own")
}

// What a retirement marked is in no publication until it is read again.
func TestMarkedActionsAreLeftOutUntilReadAgain(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1"}, resourceType("widgets"))
	b := newBuilder(t, source)
	held(t, b)
	source.onTypes = func(context.Context, string) error { return resourcev2.NewError("UNAVAILABLE", "no") }

	b.Invalidate(fixturePlugin, "c1")
	b.Wait()

	assert.Empty(t, resourceEntries(b.Snapshot()))
	b.Build(t.Context())
	assert.Empty(t, resourceEntries(b.Snapshot()), "nor in a build's")
}

// An action declared alike on a type that two connections describe otherwise is two entries, each with its own words and
// its own completeness.
func TestActionsOfTypesDescribedOtherwiseStayApart(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1", "c2"}, resourceType("gears"))
	renamed := resourceType("gears")
	renamed.DisplayName = "Cog"
	source.types["fixture-plugin/c2"] = typesOf("1", renamed)
	b := newBuilder(t, source)
	held(t, b)

	kinds := map[string][]string{}
	for _, entry := range b.Snapshot().Entries {
		if entry.Lane == LaneAction {
			kinds[entry.Resource.Kind] = entry.Connections
		}
	}
	assert.Equal(t, map[string][]string{"Widget": {"c1"}, "Cog": {"c2"}}, kinds)

	source.onTypeActions = func(_ context.Context, route, _ string) error {
		if route == "fixture-plugin/c2" {
			return resourcev2.NewError("INVALID_RESPONSE", "no")
		}
		return nil
	}
	b.Invalidate(fixturePlugin, "")
	b.Wait()
	indexed := map[string]bool{}
	for _, entry := range b.Snapshot().Entries {
		if entry.Lane == LaneOp && entry.Name == "get" {
			indexed[entry.Resource.Kind] = entry.Resource.ActionsIndexed
		}
	}
	assert.Equal(t, map[string]bool{"Widget": true, "Cog": false}, indexed)
}

// What has no entry is counted once for each thing left out, over the connections.
func TestOmittedCountsEachThingLeftOut(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1", "c2"}, resourceType("widgets"))
	source.types["fixture-plugin/c1"] = typesOf("1", resourceType("widgets"), resourceType("a\u200b"), resourceType("both\u200b"))
	source.types["fixture-plugin/c2"] = typesOf("1", resourceType("widgets"), resourceType("b\u200b"), resourceType("both\u200b"))
	b := newBuilder(t, source)
	held(t, b)

	assert.Equal(t, 3, b.Snapshot().Omitted[fixturePlugin])
}

// A capability declared twice is one operation, and what it leaves out is counted once.
func TestARepeatedCapabilityIsReadOnce(t *testing.T) {
	declared := resourceType("widgets")
	var hidden resourcev2.NativeQueryDescriptor
	hidden.Language, hidden.InputSchema = "bad\u200blang", *closedSchema()
	declared.NativeQueries = []resourcev2.NativeQueryDescriptor{hidden}
	query := resourcev2.Capability{Operation: resourcev2.OperationNativeQuery}
	declared.Capabilities = append(declared.Capabilities, query, query, query)
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1"}, declared)
	b := newBuilder(t, source)
	held(t, b)

	assert.Equal(t, 1, b.Snapshot().Omitted[fixturePlugin])
}

// The plugin's room bounds what the fill keeps of the actions of all its types.
func TestTheRoomOfAPluginBoundsTheActionsKept(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1"}, resourceType("a"), resourceType("b"), resourceType("c"))
	for route := range source.typeActions {
		source.typeActions[route] = []sdkaction.Descriptor{resourceAction("x"), resourceAction("y"), resourceAction("z")}
	}
	b := newBuilder(t, source)
	b.limits.perPlugin = 3
	held(t, b)

	b.publish.Lock()
	var kept []string
	for _, state := range b.fill.routes {
		for _, typ := range state.types {
			for _, action := range typ.actions {
				kept = append(kept, action.id)
			}
		}
	}
	b.publish.Unlock()
	slices.Sort(kept)
	assert.Equal(t, []string{"fixture-plugin/action/a/x", "fixture-plugin/action/a/y", "fixture-plugin/action/a/z"}, kept)
	assert.Equal(t, []string{"fixture-plugin/action/a/x", "fixture-plugin/action/a/y", "fixture-plugin/action/a/z"}, resourceEntries(b.Snapshot()))
	assert.Equal(t, 12, b.Snapshot().Omitted[fixturePlugin], "six operations and six actions")
}

// A query language is exact in the entry's id and redacted in its words.
func TestAQueryLanguageIsRedactedInProse(t *testing.T) {
	const language = "ghp_abcdefghijklmnopqrstuvwxyz0123456789"
	declared := resourceType("widgets")
	var query resourcev2.NativeQueryDescriptor
	query.Language, query.InputSchema = language, *closedSchema()
	declared.NativeQueries = []resourcev2.NativeQueryDescriptor{query}
	declared.Capabilities = []resourcev2.Capability{{Operation: resourcev2.OperationNativeQuery}}
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1"}, declared)
	b := newBuilder(t, source)
	held(t, b)

	entry := byID(t, b.Snapshot(), "fixture-plugin/op/widgets/query."+language)
	assert.NotContains(t, entry.Summary, language)
	assert.NotContains(t, entry.Title, language)
}

// A read that ended with its context says nothing of the type, and is made again.
func TestAReadEndedByItsContextIsMadeAgain(t *testing.T) {
	for name, failure := range map[string]error{
		"deadline": context.DeadlineExceeded, "cancelled": context.Canceled,
		"TIMEOUT": resourcev2.NewError("TIMEOUT", "no"), "CANCELLED": resourcev2.NewError("CANCELLED", "no"),
	} {
		t.Run(name, func(t *testing.T) {
			source := newFakeSource()
			source.connect(fixturePlugin, []string{"c1"}, resourceType("widgets"))
			var reads atomic.Int32
			source.onTypeActions = func(context.Context, string, string) error {
				if reads.Add(1) == 1 {
					return failure
				}
				return nil
			}
			b := newBuilder(t, source)
			held(t, b)
			b.Request()
			b.Wait()

			assert.Contains(t, resourceEntries(b.Snapshot()), "fixture-plugin/action/widgets/check")
		})
	}
}

// A synchronous build, which is no signal, ends the pass too: a read it overtook is not kept.
func TestABuildThatOvertookAReadDropsIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := newFakeSource()
		source.connect(fixturePlugin, []string{"c1"}, resourceType("widgets"))
		release := make(chan struct{})
		var reads atomic.Int32
		source.onTypeActions = func(context.Context, string, string) error {
			if reads.Add(1) == 1 {
				<-release
			}
			return nil
		}
		b := New(Options{Source: source})
		defer b.Close()
		b.Build(t.Context())
		b.HoldResources()
		synctest.Wait()
		source.mu.Lock()
		source.inventory.Connected = map[string][]string{}
		source.mu.Unlock()
		b.Build(t.Context())
		close(release)
		b.Wait()
		source.mu.Lock()
		source.inventory.Connected = map[string][]string{fixturePlugin: {"c1"}}
		source.mu.Unlock()
		b.Build(t.Context())
		b.Wait()

		assert.Equal(t, int32(2), reads.Load(), "read again once connected")
	})
}

// signalling is a failure that says, when it is asked what it is, that something moved.
type signalling struct{ moved func() }

func (signalling) Error() string { return "no" }

func (s signalling) Is(error) bool {
	s.moved()
	return false
}

// A signal that arrives between a read's end and the keeping of it drops it.
func TestASignalBeforeAnAnswerIsKeptDropsIt(t *testing.T) {
	t.Run("its actions", func(t *testing.T) {
		source := newFakeSource()
		source.connect(fixturePlugin, []string{"c1"}, resourceType("widgets"))
		b := newBuilder(t, source)
		var once sync.Once
		source.onTypeActions = func(context.Context, string, string) error {
			var failure error
			once.Do(func() { failure = signalling{moved: b.Request} })
			return failure
		}
		held(t, b)

		assert.Contains(t, resourceEntries(b.Snapshot()), "fixture-plugin/action/widgets/check")
	})
	t.Run("its types", func(t *testing.T) {
		source := newFakeSource()
		source.connect(fixturePlugin, []string{"c1"}, resourceType("gears"))
		b := newBuilder(t, source)
		var shown []string
		b.Subscribe(func(s Snapshot) { shown = append(shown, resourceEntries(s)...) })
		var once sync.Once
		route := source.types["fixture-plugin/c1"]
		route.Metrics = func(string) bool {
			once.Do(func() {
				source.mu.Lock()
				source.types["fixture-plugin/c1"] = typesOf("2", resourceType("widgets"))
				source.mu.Unlock()
				b.Request()
			})
			return false
		}
		source.types["fixture-plugin/c1"] = route
		held(t, b)

		assert.Contains(t, resourceEntries(b.Snapshot()), "fixture-plugin/op/widgets/get")
		assert.NotContains(t, shown, "fixture-plugin/op/gears/get")
	})
}

// A plugin that stopped takes what was read of it: once it runs again it is read again.
func TestAStoppedPluginIsReadAgain(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1"}, resourceType("widgets"))
	b := newBuilder(t, source)
	held(t, b)
	build := func(edit func()) {
		source.mu.Lock()
		edit()
		source.mu.Unlock()
		b.Build(t.Context())
		b.Wait()
	}
	build(func() { delete(source.plugins, fixturePlugin) })
	source.forgetReads()
	build(func() { source.plugins[fixturePlugin] = fixturePlugin })

	_, actions := source.reads()
	assert.Equal(t, []string{"fixture-plugin/c1/widgets"}, actions)
}

// A build before the host is ready has no inventory to fill from.
func TestAHoldBeforeTheFirstBuildReadsNothing(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1"}, resourceType("widgets"))
	source.inventory.Unread = true
	b := newBuilder(t, source)
	held(t, b)
	types, _ := source.reads()
	assert.Empty(t, types)
}
