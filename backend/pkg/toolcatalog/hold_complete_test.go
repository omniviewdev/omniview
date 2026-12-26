package toolcatalog

import (
	"context"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Whether the resource entries are complete, and whether asking again later can bring more, are two answers.
func TestIncompleteEntriesSayWhetherMoreIsBeingRead(t *testing.T) {
	quiet := resourceType("quiet")
	quiet.Capabilities = quiet.Capabilities[:2]
	for name, one := range map[string]struct {
		arrange           func(source *fakeSource, b *Builder)
		complete, reading bool
	}{
		"all read": {func(*fakeSource, *Builder) {}, true, false},
		"actions that failed": {func(s *fakeSource, _ *Builder) {
			s.onTypeActions = func(context.Context, string, string) error { return resourcev2.NewError("UNAVAILABLE", "no") }
		}, false, true},
		"actions refused": {func(s *fakeSource, _ *Builder) {
			s.onTypeActions = func(context.Context, string, string) error { return resourcev2.NewError("FORBIDDEN", "no") }
		}, false, false},
		"actions past the bound": {func(_ *fakeSource, b *Builder) { b.limits.indexed = 1 }, false, false},
		"a partial catalog": {func(s *fakeSource, _ *Builder) {
			answer := s.types["fixture-plugin/c1"]
			answer.Catalog.Coverage.Kind = "partial"
			s.types["fixture-plugin/c1"] = answer
		}, false, false},
		"a running plugin whose states were not answered": {func(s *fakeSource, _ *Builder) {
			s.plugins["other-plugin"] = "other"
			s.inventory.Configured["other-plugin"] = []string{"c9"}
			s.inventory.Unanswered = []string{"other-plugin"}
		}, false, true},
		"a stopped plugin whose states were not answered": {func(s *fakeSource, _ *Builder) {
			s.inventory.Unanswered = []string{"other-plugin"}
		}, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			source := newFakeSource()
			source.connect(fixturePlugin, []string{"c1"}, resourceType("a"), resourceType("b"))
			b := newBuilder(t, source)
			one.arrange(source, b)
			held(t, b)

			snapshot := b.Snapshot()
			assert.Equal(t, one.complete, snapshot.ResourcesComplete, "complete")
			assert.Equal(t, one.reading, snapshot.ResourcesReading, "reading")
		})
	}
}

// A connection that was lost or marked is not complete while its catalog is being read again, and is being read.
func TestAConnectionIsIncompleteWhileItIsReadAgain(t *testing.T) {
	for name, move := range map[string]func(t *testing.T, source *fakeSource, b *Builder){
		"marked": func(_ *testing.T, _ *fakeSource, b *Builder) { b.Invalidate(fixturePlugin, "c1") },
		"reconnected": func(t *testing.T, source *fakeSource, b *Builder) {
			for _, connected := range [][]string{nil, {"c1"}} {
				source.mu.Lock()
				source.inventory.Connected = map[string][]string{fixturePlugin: connected}
				source.mu.Unlock()
				b.Build(t.Context())
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				source := newFakeSource()
				source.connect(fixturePlugin, []string{"c1"}, resourceType("widgets"))
				b := New(Options{Source: source})
				defer b.Close()
				release := held(t, b)
				defer release()
				require.True(t, b.Snapshot().ResourcesComplete)
				gate := make(chan struct{})
				source.mu.Lock()
				source.onTypes = func(context.Context, string) error { <-gate; return nil }
				source.mu.Unlock()

				move(t, source, b)
				synctest.Wait()

				assert.False(t, b.Snapshot().ResourcesComplete)
				assert.True(t, b.Snapshot().ResourcesReading)
				close(gate)
				b.Wait()
				assert.True(t, b.Snapshot().ResourcesComplete)
				assert.False(t, b.Snapshot().ResourcesReading)
			})
		})
	}
}

// A hold taken while a build runs leaves the published snapshot as it was, which must already say that the entries are
// still being read.
func TestAHoldSaysAtOnceThatTheEntriesAreBeingRead(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1"}, resourceType("widgets"))
	b := newBuilder(t, source)
	b.Build(t.Context())
	release := source.holdReads()
	b.Request()
	<-source.entered

	drop := b.HoldResources()
	defer drop()
	assert.True(t, b.Snapshot().ResourcesReading)
	assert.False(t, b.Snapshot().ResourcesComplete)
	release()
	b.Wait()
}

// The proof and what was left out are kept by connection, so that a consumer counts only the connections that its caller
// may see: one that is refused says nothing to a caller of the others.
func TestTheProofIsKeptByConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := newFakeSource()
		source.connect(fixturePlugin, []string{"c1", "c2"}, resourceType("widgets"))
		refused := source.types["fixture-plugin/c2"]
		refused.Catalog.Types = append(slices.Clone(refused.Catalog.Types), resourceType(strings.Repeat("x", 600)))
		source.types["fixture-plugin/c2"] = refused
		source.onTypeActions = func(_ context.Context, route, _ string) error {
			if route == "fixture-plugin/c2" {
				return resourcev2.NewError("FORBIDDEN", "no")
			}
			return nil
		}
		b := New(Options{Source: source})
		defer b.Close()
		release := held(t, b)
		defer release()

		snapshot := b.Snapshot()
		second := ConnectionRef{fixturePlugin, "c2"}
		assert.Equal(t, Proof{Complete: true, Reading: false}, snapshot.ResourcesHost)
		assert.Equal(t, map[ConnectionRef]Proof{second: {Complete: false, Reading: false}}, snapshot.ResourcesByConnection)
		assert.Equal(t, map[Gap]Missing{
			{Plugin: fixturePlugin, Connection: "c2"}:                  MissingEntries,
			{Plugin: fixturePlugin, Connection: "c2", Type: "widgets"}: MissingActions,
		}, snapshot.Gaps)
		for connection, complete := range map[string]bool{"c1": true, "c2": false} {
			result, err := Search(snapshot, only(connection), Query{Text: "widgets get"})
			require.NoError(t, err)
			assert.Equal(t, complete, result.Complete, connection)
			require.NotEmpty(t, result.Rows)
			assert.Equal(t, !complete, result.Rows[0].ActionsUnlisted, connection)
		}

		gate := make(chan struct{})
		source.mu.Lock()
		source.onTypes = func(context.Context, string) error { <-gate; return nil }
		source.mu.Unlock()
		b.Invalidate(fixturePlugin, "c2")
		synctest.Wait()

		assert.Equal(t, map[ConnectionRef]Proof{second: {Complete: false, Reading: true}}, b.Snapshot().ResourcesByConnection)
		close(gate)
		b.Wait()
	})
}

// only is the access of a caller that sees every entry and these connections.
func only(connections ...string) Access {
	access := open()
	access.Connection = func(_, _, connection string) bool { return slices.Contains(connections, connection) }
	access.Runs = func(_ *Entry, connection string) bool { return slices.Contains(connections, connection) }
	return access
}

// unlisted are the actions_unlisted of the rows of a query, by id.
func unlisted(t *testing.T, s Snapshot, access Access) map[string]bool {
	t.Helper()
	result, err := Search(s, access, Query{Text: "widget", Limit: 20})
	require.NoError(t, err)
	out := map[string]bool{}
	for _, row := range result.Rows {
		out[row.ID] = row.ActionsUnlisted
	}
	return out
}

// What a limit cuts or a rule refuses is said by the rows of its type, on every entry of the type alike, and a build over
// the same says nothing new.
func TestEveryCutOfActionsIsSaidByTheRowsOfItsType(t *testing.T) {
	for name, one := range map[string]struct {
		actions []string
		arrange func(l *limits)
	}{
		"the room of the plugin":     {[]string{"a", "b", "c", "d"}, func(l *limits) { l.perPlugin = 2 }},
		"the room of the generation": {[]string{"a", "b", "c", "d"}, func(l *limits) { l.total = 2 }},
		"an id that is refused":      {[]string{"a", "b", strings.Repeat("x", 257)}, func(*limits) {}},
	} {
		t.Run(name, func(t *testing.T) {
			source := newFakeSource()
			source.connect(fixturePlugin, []string{"c1", "c2"}, resourceType("widgets"))
			for _, route := range []string{"fixture-plugin/c1/widgets", "fixture-plugin/c2/widgets"} {
				var list []sdkaction.Descriptor
				for _, id := range one.actions {
					list = append(list, resourceAction(id))
				}
				source.typeActions[route] = list
			}
			b := newBuilder(t, source)
			one.arrange(&b.limits)
			release := held(t, b)
			defer release()

			snapshot := b.Snapshot()
			for _, connection := range []string{"c1", "c2"} {
				rows := unlisted(t, snapshot, only(connection))
				require.GreaterOrEqual(t, len(rows), 2)
				for id, said := range rows {
					assert.True(t, said, "%s on %s", id, connection)
				}
				result, err := Search(snapshot, only(connection), Query{Text: "widget"})
				require.NoError(t, err)
				assert.False(t, result.Complete)
			}
			b.Build(t.Context())
			b.Wait()
			assert.False(t, b.Snapshot().Changed)
		})
	}
}

// A connection that an entry has no room for is said only to a caller that sees it.
func TestAConnectionCutFromAnEntryIsSaidToWhoSeesIt(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1", "c2"}, resourceType("widgets"))
	b := newBuilder(t, source)
	b.limits.connections = 1
	release := held(t, b)
	defer release()
	snapshot := b.Snapshot()
	// Told of both, and runs on the listed one only: writes are off on the cut one.
	readsOnly := only("c1", "c2")
	readsOnly.Runs = only("c1").Runs

	for name, one := range map[string]struct {
		access            Access
		complete, atLeast bool
		rows              bool
	}{
		"not used there": {readsOnly, false, false, true},
		"the listed one": {only("c1"), true, false, true},
		"the cut one":    {only("c2"), false, false, false},
		"both":           {only("c1", "c2"), false, true, true},
	} {
		result, err := Search(snapshot, one.access, Query{Text: "widget get"})
		require.NoError(t, err)
		assert.Equal(t, one.complete, result.Complete, name)
		assert.Equal(t, one.rows, len(result.Rows) > 0, name)
		for _, row := range result.Rows {
			assert.Equal(t, one.atLeast, row.ConnectionCountAtLeast, name)
		}
	}
	result, err := Search(snapshot, only("c2"), Query{Text: "conn:c2"})
	require.NoError(t, err)
	assert.Zero(t, result.Total)
	assert.False(t, result.Complete)
}

// The actions of two connections together may be past the room that each is within: the entries of the type then say it
// for the connection whose actions are left out, each alike, and a build over the same says nothing new.
func TestActionsThatTheUnionLeavesOutAreSaidByEveryEntry(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1", "c2"}, resourceType("widgets"))
	source.typeActions["fixture-plugin/c1/widgets"] = []sdkaction.Descriptor{resourceAction("a"), resourceAction("b"), resourceAction("c")}
	source.typeActions["fixture-plugin/c2/widgets"] = []sdkaction.Descriptor{resourceAction("a"), resourceAction("d"), resourceAction("e")}
	b := newBuilder(t, source)
	b.limits.perPlugin = 3
	release := held(t, b)
	defer release()

	for connection, want := range map[string]bool{"c1": false, "c2": true} {
		rows := unlisted(t, b.Snapshot(), only(connection))
		require.NotEmpty(t, rows)
		for id, said := range rows {
			assert.Equal(t, want, said, "%s on %s", id, connection)
		}
	}
	b.Build(t.Context())
	b.Wait()
	assert.False(t, b.Snapshot().Changed)
}

// What a connection that is gone declared is still found by who may see that connection, and by nobody else: it does not
// become everybody's when it disconnects.
func TestAConnectionThatIsGoneIsStillAskedAbout(t *testing.T) {
	source := newFakeSource()
	source.add(fixturePlugin, pluginAction("probe"), connectionAction("ping"))
	source.connect(fixturePlugin, []string{"c1", "c2"}, resourceType("widgets"))
	blocked := source.types["fixture-plugin/c2"]
	blocked.Catalog.Types = append(slices.Clone(blocked.Catalog.Types), resourceType("gizmos"))
	source.types["fixture-plugin/c2"] = blocked
	source.typeActions["fixture-plugin/c2/gizmos"] = []sdkaction.Descriptor{resourceAction("check")}
	b := newBuilder(t, source)
	release := held(t, b)
	defer release()

	ids := func(connections ...string) []string {
		result, err := Search(b.Snapshot(), only(connections...), Query{Text: "plugin:fixture-plugin", Limit: 20})
		require.NoError(t, err)
		var out []string
		for _, row := range result.Rows {
			out = append(out, row.ID)
			assert.Subset(t, connections, row.Connections, "a connection that is gone is not listed")
		}
		return out
	}
	ofGizmos := func(id string) bool { return strings.Contains(id, "/gizmos/") }
	for name, connected := range map[string][]string{"one is gone": {"c1"}, "all are gone": {}} {
		source.mu.Lock()
		source.inventory.Connected[fixturePlugin] = connected
		source.mu.Unlock()
		b.Build(t.Context())
		b.Wait()

		assert.False(t, slices.ContainsFunc(ids("c1"), ofGizmos), name)
		assert.True(t, slices.ContainsFunc(ids("c2"), ofGizmos), name)
		assert.Contains(t, ids("c2"), "fixture-plugin/connection-action/ping", name)
		// A plugin's own action has no connection by its nature, and nothing else is shown to who sees none.
		assert.Equal(t, []string{"fixture-plugin/plugin-action/probe"}, ids(), name)
	}
}

// An action that has no room for a connection is not listed for it: what else that connection lists of the type says so.
func TestAnActionCutFromAConnectionIsSaidByTheTypesRows(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1", "c2"}, resourceType("widgets"))
	gets := resourceType("widgets")
	gets.Capabilities = append(gets.Capabilities[:1:1], gets.Capabilities[2])
	source.types["fixture-plugin/c1"] = typesOf("1", gets)
	b := newBuilder(t, source)
	b.limits.connections = 1
	release := held(t, b)
	defer release()

	assert.Equal(t, map[string]bool{"fixture-plugin/op/widgets/enumerate": true}, unlisted(t, b.Snapshot(), only("c2")))
}
