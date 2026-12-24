package resource

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// soleHostWindow is the realm of a host that created one window, and no other.
type soleHostWindow struct{ principal invocation.Principal }

func (s soleHostWindow) HostWindow(principal invocation.Principal) bool {
	return principal == s.principal
}

// hostWatchOf is the watch of the host's own source by a window.
func hostWatchOf(load string) GraphWatchRequest {
	return GraphWatchRequest{
		Changes: &graphquery.WatchChanges{Connections: []graphquery.WatchConnection{{PluginID: access.HostPlugin, Connection: access.HostConnection, Types: nil}}, Root: nil},
		Load:    load, Replaces: "", Cursor: "",
	}
}

// A window that watches what the host records of itself is told when what it may read of it changes, though no population that it reads is written: a connection that is recorded
// for the first time is one more node it reads, and one that the person stops recording is one it reads no more, before the writers have closed its node. What the closing of that
// node commits is not told to it as content, for it no longer reads the node.
func TestAWindowThatWatchesTheHostEnvironmentIsToldWhenAConnectionAppearsAndWhenOneIsSwitchedOff(t *testing.T) {
	rig := startHostRig(t, true)
	clock := &watchClock{mu: sync.Mutex{}, now: time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC), timers: nil}
	scope := invocation.NewScope(invocation.KindWindow)
	boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
	valid := func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error { return nil }
	policy := access.New(rig.ingest, access.WithHost(rig.ingest), access.WithHostWindows(soleHostWindow{principal: scope.Principal()}))
	admission := NewGraphHistoryAdmission(valid, scope, boundary, rig.settings, rig.ingest, logging.NewNop())
	hub := newGraphHub(rig.sink, admission, policy, clock, nil)
	t.Cleanup(rig.ingest.closeWatches)
	recorder := newWatchWindow(1)
	caller := &watchCaller{
		service: NewGraphQueryService(admission, hub, policy, nil), ctx: context.WithValue(context.Background(), application.WindowKey, recorder),
		scope: scope, window: recorder, principal: scope.Principal(),
	}

	watched, err := caller.service.Watch(caller.ctx, hostWatchOf("load-host"))
	require.NoError(t, err)
	require.Empty(t, recorder.nudges(), "a watch is told of what happens after it was taken")

	// A connection is recorded for the first time: the window reads one more node, and is told once.
	rig.settings.set(true, "p1/a")
	rig.connections("p1", types.Connection{ID: "a", Name: "Alpha"})
	rig.ingest.connectionsListed("p1")
	rig.waitEvents(t, 1)
	rig.settle()
	require.True(t, rig.sink.Drain(time.Minute), "the history told the hub of every commit")
	told := caller.told(t, 1)
	require.Len(t, told, 1, "one connection that appears is one nudge")
	assert.Equal(t, watched.Token, told[0].Token)
	read, err := caller.service.WatchNext(caller.ctx, watched.Token, watched.Cursor)
	require.NoError(t, err, "the window reads what it was told of, and is told of the next change by another nudge")

	// The person turns the switch of a off, and the writers have not listed again: the window reads no node of a from this moment, and is told so.
	clock.advance(graphquery.WatchInterval)
	rig.settings.set(true)
	rig.ingest.SettingsChanged()
	rig.waitEvents(t, 2)
	rig.settle()
	require.True(t, rig.sink.Drain(time.Minute), "the history told the hub of every commit")
	told = caller.told(t, 2)
	assert.Len(t, told, 2, "a switch that turns a node unreadable is told")

	delta, err := caller.service.WatchNext(caller.ctx, watched.Token, read.Cursor)
	require.NoError(t, err)
	assert.Empty(t, delta.Nodes, "and the closing of the node of a is not told to the window as content")
}
