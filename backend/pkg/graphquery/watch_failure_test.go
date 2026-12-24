package graphquery

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// What a watch does when the history cannot be read, and when a request is not one.

func TestWatchAHistoryThatCannotBeReadIsToldOnceAndNeverInAStorm(t *testing.T) {
	for name, test := range map[string]struct {
		err   error
		cause ResetCause
	}{
		"a clearing":      {graphhistory.ErrNotFound, ResetCleared},
		"a history down":  {graphhistory.ErrUnavailable, ResetUnavailable},
		"a history ended": {graphhistory.ErrClosed, ResetUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newWatchRig(t, true)
			rig.listPods("web-0")
			rig.settle()
			window, ctx := rig.window()
			watched := rig.watchConnection(window, ctx, "a")
			rig.updatePod("web-0", "2")
			rig.settle()

			rig.reader.fail(test.err)
			delta := rig.next(window, ctx, watched, watched.Cursor)
			require.NotNil(t, delta.Reset)
			assert.Equal(t, test.cause, delta.Reset.Cause)
			assert.Empty(t, delta.Nodes, "a delta that is a reset holds no changes")
			for range 3 {
				assert.True(t, rig.next(window, ctx, watched, watched.Cursor).quiet(), "a history that cannot be read is told once, and not at every read")
			}

			rig.reader.fail(nil)
			back := rig.next(window, ctx, watched, watched.Cursor)
			if test.cause == ResetUnavailable {
				require.NotNil(t, back.Reset, "a history that is back is told, so that what the watcher holds of it is read again")
				assert.Equal(t, ResetUnavailable, back.Reset.Cause)
			} else {
				assert.Equal(t, []string{"modified web-0"}, changedNames(back), "a clearing that ended is a window like another")
			}
		})
	}
}

func TestWatchAnErrorOfTheHistoryThatIsNoCauseOfAResetIsTheHostsWordsAndNeverTheHistorys(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0")
	rig.settle()
	window, ctx := rig.window()
	watched := rig.watchConnection(window, ctx, "a")
	rig.reader.fail(errors.New("open /Users/someone/history.db: permission denied"))

	_, err := rig.hub.Next(ctx, window, watched.Token, watched.Cursor, 0, DetailTrimmed)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "someone", "no text of the history reaches a window")
	assert.NotContains(t, err.Error(), "history.db")
	assert.Len(t, rig.failed.failed, 1, "the class of the failure is reported to the host")
}

type lyingFeedDepth struct {
	Reader
	entry string
}

func (r lyingFeedDepth) PopulationChanges(ctx context.Context, query graphhistory.PopulationChangesQuery) (graphhistory.ChangesResult, error) {
	page, err := r.Reader.PopulationChanges(ctx, query)
	if err != nil || len(page.Nodes) == 0 {
		return page, err
	}
	change := &page.Nodes[0]
	switch r.entry {
	case "node":
		change.Depth = 1
	case "edge":
		page.Links = []graphhistory.LinkChange{{Kind: graphhistory.ChangeAdded, At: change.At, Link: linkOf(change.Ref, podRef(change.Ref.Environment, "web-1")), Depth: -1}}
	case "key":
		page.Keys = []graphhistory.KeyChange{{Kind: graphhistory.ChangeAdded, At: change.At, Ref: change.Ref, Key: graphhistory.Key{Kind: "id", Value: "one"}, Depth: 1}}
	}
	return page, nil
}

func TestWatchPopulationFeedRefusesNonzeroDepth(t *testing.T) {
	for _, entry := range []string{"node", "edge", "key"} {
		t.Run(entry, func(t *testing.T) {
			rig := newWatchRig(t, true)
			rig.hub.reader = lyingFeedDepth{Reader: rig.reader, entry: entry}
			rig.listPods("web-0", "web-1")
			rig.settle()
			window, ctx := rig.window()
			watched := rig.watchConnection(window, ctx, "a")
			rig.updatePod("web-0", "2")
			rig.settle()
			delta, err := rig.hub.Next(ctx, window, watched.Token, watched.Cursor, 0, DetailTrimmed)
			require.Error(t, err)
			require.Equal(t, internalFault, codeOf(err))
			assert.Empty(t, delta)
		})
	}
}

func TestWatchAWatchOfANeighbourhoodWhoseHistoryCannotBeReadIsToldOnce(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0")
	rig.settle()
	window, ctx := rig.window()
	root := rig.watchRoot(window, ctx, rig.rootOf("web-0", false))

	rig.reader.fail(graphhistory.ErrUnavailable)
	rig.updatePod("web-0", "2")
	rig.settle()
	rig.step()
	assert.Len(t, rig.log.of(root.Token), 1, "a history that cannot be read is told, and the watcher learns why when it reads")
	rig.advance(WatchInterval)
	rig.updatePod("web-0", "3")
	rig.settle()
	rig.advance(WatchInterval)
	assert.Len(t, rig.log.of(root.Token), 1, "and not again for every commit that comes while it lasts")

	rig.reader.fail(nil)
	rig.updatePod("web-0", "4")
	rig.settle()
	rig.advance(WatchInterval)
	assert.Len(t, rig.log.of(root.Token), 2, "a history that is back says what changed")
	rig.gate.set(func(g *scriptedGate) { g.off = true })
	rig.updatePod("web-0", "5")
	rig.settle()
	rig.advance(WatchInterval)
	assert.Len(t, rig.log.of(root.Token), 3, "a history that is off is not asked: the watcher is told that it cannot be read")
	assert.Equal(t, 3, rig.reader.calls("Changes"), "and the read it was not asked is not made")
}

func TestWatchARequestThatNoCallerMakesIsRefusedBeforeAnythingIsKept(t *testing.T) {
	rig := newWatchRig(t, true)
	window, ctx := rig.window()
	connection := func(plugin, name string, types ...string) *WatchChanges {
		return &WatchChanges{Connections: []WatchConnection{{PluginID: plugin, Connection: name, Types: types}}, Root: nil}
	}
	tooMany := make([]WatchConnection, MaxWatchTargets+1)
	for i := range tooMany {
		tooMany[i] = WatchConnection{PluginID: rigPlugin, Connection: fmt.Sprintf("c%d", i), Types: nil}
	}
	root := rig.rootOf("web-0", false)
	root.Root.Up = MaxNeighbourhoodDepth + 1
	notAResource := rig.rootOf("web-0", false)
	notAResource.Root.Target.Reference = nil

	for name, request := range map[string]WatchRequest{
		"a watch of nothing":                        {Changes: nil, State: nil, Notify: true, Load: "a", Replaces: "", Cursor: ""},
		"a connection with no plugin":               {Changes: connection("", rigConnection), State: nil, Notify: true, Load: "a", Replaces: "", Cursor: ""},
		"a connection with no name":                 {Changes: connection(rigPlugin, ""), State: nil, Notify: true, Load: "a", Replaces: "", Cursor: ""},
		"a type with no name":                       {Changes: connection(rigPlugin, rigConnection, ""), State: nil, Notify: true, Load: "a", Replaces: "", Cursor: ""},
		"more connections than a reach reads":       {Changes: &WatchChanges{Connections: tooMany, Root: nil}, State: nil, Notify: true, Load: "a", Replaces: "", Cursor: ""},
		"a walk that is too deep":                   {Changes: root, State: nil, Notify: true, Load: "a", Replaces: "", Cursor: ""},
		"a root that is no resource":                {Changes: notAResource, State: nil, Notify: true, Load: "a", Replaces: "", Cursor: ""},
		"a load that is not printable":              {Changes: connection(rigPlugin, rigConnection), State: nil, Notify: true, Load: "a\x00b", Replaces: "", Cursor: ""},
		"a load that is too long":                   {Changes: connection(rigPlugin, rigConnection), State: nil, Notify: true, Load: strings.Repeat("a", MaxWatchLoad+1), Replaces: "", Cursor: ""},
		"a state that names a plugin only":          {Changes: nil, State: &WatchState{PluginID: rigPlugin, Connection: ""}, Notify: true, Load: "a", Replaces: "", Cursor: ""},
		"a cursor for a watch that follows no data": {Changes: nil, State: &WatchState{PluginID: "", Connection: ""}, Notify: true, Load: "a", Replaces: "", Cursor: "x"},
		"a cursor that is not one the hub gave":     {Changes: connection(rigPlugin, rigConnection), State: nil, Notify: true, Load: "a", Replaces: "", Cursor: "not-a-cursor"},
		"a cursor that is too long":                 {Changes: connection(rigPlugin, rigConnection), State: nil, Notify: true, Load: "a", Replaces: "", Cursor: strings.Repeat("a", MaxWatchCursorBytes+1)},
	} {
		_, err := rig.hub.Watch(ctx, window, request, DetailTrimmed)
		require.Error(t, err, name)
		assert.Equal(t, "INVALID_REQUEST", resourcev2Code(err), name)
	}
	assert.Zero(t, rig.hub.watches.listening.Load(), "a request that was refused holds nothing")
	require.NoError(t, rig.hub.watches.invariants())
}

func TestWatchACursorIsBoundToTheKindOfCallerAndTheChangesItContinues(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0")
	rig.settle()
	window, ctx := rig.window()
	watched := rig.watchConnection(window, ctx, "a")
	otherChanges := rig.watchRoot(window, ctx, rig.rootOf("web-0", false))
	require.NotEmpty(t, watched.Cursor)

	_, err := rig.hub.Next(ctx, window, otherChanges.Token, watched.Cursor, 0, DetailTrimmed)
	require.Error(t, err, "the cursor of changes continues no other changes")
	plugin, pluginCtx := rig.principal("plugin", rigPlugin)
	mine := rig.watchConnection(plugin, pluginCtx, "a")
	_, err = rig.hub.Next(pluginCtx, plugin, mine.Token, watched.Cursor, 0, DetailTrimmed)
	require.Error(t, err, "nor is it good for a caller of another kind")

	again, err := rig.hub.Watch(ctx, window, WatchRequest{
		Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection, Types: nil}}, Root: nil}, State: nil,
		Notify: true, Load: "b", Replaces: "", Cursor: watched.Cursor,
	}, DetailTrimmed)
	require.NoError(t, err, "it survives the watch that gave it: another watch of the same changes continues from it")
	assert.Equal(t, watched.Cursor, again.Cursor)
	rig.step()
	assert.Len(t, rig.log.of(again.Token), 1, "and a watch that continues one is told at once, so that the watcher reads what it missed")
}

func TestWatchAHubWithNoClockUsesTheSystemsAndOneWithNoNudgeTellsNobody(t *testing.T) {
	rig := newWatchRig(t, false)
	rig.listPods("web-0")
	rig.settle()
	system, systemUpkeep := New(Config{
		Reader: rig.reader, Policy: rig.hub.policy, Admit: rig.hub.admit, Gate: rig.gate, Depth: func() int { return 2 }, Report: rig.failed, Clock: nil, Nudge: rig.log.add,
	})
	t.Cleanup(systemUpkeep.Close)
	window, ctx := rig.window()
	watched, err := system.Watch(ctx, window, WatchRequest{
		Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection, Types: nil}}, Root: nil}, State: nil,
		Notify: true, Load: "a", Replaces: "", Cursor: "",
	}, DetailTrimmed)
	require.NoError(t, err)
	rig.ref.SetEventHandler(systemUpkeep.Committed)
	rig.updatePod("web-0", "2")
	rig.settle()
	rig.log.wait(1)
	assert.Equal(t, []Nudge{{Token: watched.Token, Data: true}}, rig.log.of(watched.Token), "the first nudge after a quiet interval goes at once on the system's clock")

	silent, silentUpkeep := New(Config{Reader: rig.reader, Policy: rig.hub.policy, Admit: rig.hub.admit, Gate: rig.gate, Depth: func() int { return 2 }, Report: rig.failed, Clock: nil, Nudge: nil})
	t.Cleanup(silentUpkeep.Close)
	_, err = silent.Watch(ctx, window, WatchRequest{
		Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection, Types: nil}}, Root: nil}, State: nil,
		Notify: true, Load: "a", Replaces: "", Cursor: "",
	}, DetailTrimmed)
	require.NoError(t, err, "a hub with no nudge keeps its watches for callers that read them")
	silentUpkeep.Committed(graphhistory.Event{Kind: graphhistory.EventCommitted, Populations: []graphhistory.Population{rig.pods()}})
}
