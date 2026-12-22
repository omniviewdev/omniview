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

func (s *fakeSource) TypeActions(ctx context.Context, plugin, connection, typ string, _ resourcev2.Catalog) ([]sdkaction.Descriptor, error) {
	route := plugin + "/" + connection
	s.mu.Lock()
	s.actionReads = append(s.actionReads, route+"/"+typ)
	hook, answer := s.onTypeActions, slices.Clone(s.typeActions[route+"/"+typ])
	s.mu.Unlock()
	if hook != nil {
		if err := hook(ctx, route, typ); err != nil {
			return nil, err
		}
	}
	return answer, nil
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

func TestNoMoreThanTwoActionReadsAreInFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := newFakeSource()
		types := make([]resourcev2.ResourceType, 6)
		for i := range types {
			types[i] = resourceType(fmt.Sprintf("t%d", i))
		}
		source.connect(fixturePlugin, []string{"c1", "c2"}, types...)
		var inFlight, most atomic.Int32
		release := make(chan struct{})
		source.onTypeActions = func(context.Context, string, string) error {
			now := inFlight.Add(1)
			for seen := most.Load(); now > seen; seen = most.Load() {
				if most.CompareAndSwap(seen, now) {
					break
				}
			}
			<-release
			inFlight.Add(-1)
			return nil
		}
		b := New(Options{Source: source})
		defer b.Close()
		b.Build(t.Context())
		b.HoldResources()
		synctest.Wait()
		assert.Equal(t, int32(2), inFlight.Load())
		close(release)
		b.Wait()
		assert.Equal(t, int32(2), most.Load())
		_, actions := source.reads()
		assert.Len(t, actions, 12)
	})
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

// Only the first types of a connection by id have entries, and the rest are counted.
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
		b.Build(t.Context())
		b.HoldResources()
		synctest.Wait()
		before := b.Snapshot().Generation

		require.True(t, b.Build(t.Context()))
		family.set(hostFixture("omniview/graph.find.v1"))

		assert.Equal(t, before+2, b.Snapshot().Generation)
		close(release)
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
		assert.Equal(t, int32(2), ended.Load(), "the reads under way end")
		_, actions := source.reads()
		assert.Len(t, actions, 2, "and no other starts")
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
	route.Features = resourcev2.FeatureSet{Traits: []resourcev2.Feature{resourcev2.FeatureHealth, resourcev2.FeatureScopeValues}}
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
