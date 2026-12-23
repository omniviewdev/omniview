package graphquery

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

func TestWatchFindingsOnlyNudgeAuthenticatedLiveGraphsOfTheNamedRoute(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0")
	rig.settle()
	windows, scope, _ := authenticatedWindow(t)
	rig.hub.policy = access.New(rig.sources, access.WithWindows(windows), access.WithHostWindows(stateHostWindow{native: scope.Principal()}),
		access.WithAgents(accesstest.NewAgents("session", access.Key{Plugin: rigPlugin, Connection: rigConnection})))
	window, plain := rig.admitted(scope)
	ctx := windows.Authenticate(plain)
	named := &WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection}}}
	// A watch hears findings when it asks to, and for the person's own window alone: the detail of the runs it is told is
	// another matter, and a feed is told trimmed runs whatever it asks.
	watch := func(changes *WatchChanges, detail Detail) Watch {
		t.Helper()
		w, err := rig.hub.Watch(ctx, window, WatchRequest{Changes: changes, Notify: true, Findings: true}, detail)
		require.NoError(t, err)
		return w
	}
	root := watch(rig.rootOf("web-0", false), DetailFull)
	whole := watch(named, DetailTrimmed)
	watch(&WatchChanges{Connections: []WatchConnection{{PluginID: rigOther, Connection: rigOtherConn}}}, DetailTrimmed)
	watch(&WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection, Types: []string{"nodes"}}}}, DetailTrimmed)
	watch(&WatchChanges{}, DetailTrimmed)
	trimmed := rig.watchConnection(window, ctx, "trimmed")
	asked, askedErr := rig.hub.Watch(ctx, window, WatchRequest{Changes: named, Notify: true}, DetailFull)
	require.NoError(t, askedErr)
	var guestReads []func() Delta
	for _, guest := range []*invocation.Scope{scope, invocation.ForPlugin(rigPlugin), invocation.ForAgent("session"), invocation.NewScope(invocation.KindHost)} {
		p, unstamped := rig.admitted(guest)
		w, watchErr := rig.hub.Watch(unstamped, p, WatchRequest{Changes: named, Notify: true, Findings: true}, DetailFull)
		require.NoError(t, watchErr)
		guestReads = append(guestReads, func() Delta { return rig.next(p, unstamped, w, w.Cursor) })
	}
	rig.hub.FindingsChanged(rigOther, rigConnection)
	rig.hub.FindingsChanged(rigPlugin, rigOtherConn)
	rig.step()
	require.Empty(t, rig.log.all())
	for range 20 {
		rig.hub.FindingsChanged(rigPlugin, rigConnection)
	}
	joining := watch(named, DetailTrimmed)
	reads := rig.reader.calls("Changes") + rig.reader.calls("PopulationChanges")
	rig.step()
	assert.Equal(t, reads, rig.reader.calls("Changes")+rig.reader.calls("PopulationChanges"), "no history reads to determine a badge wake")
	assert.ElementsMatch(t, []Nudge{{Token: root.Token, Data: true}, {Token: whole.Token, Data: true}}, rig.log.all())
	for _, read := range guestReads {
		assert.Nil(t, read().Reset, "polling must not disclose a private wake even without notifications")
	}
	assert.Nil(t, rig.next(window, ctx, trimmed, trimmed.Cursor).Reset, "a watch that did not ask hears nothing")
	assert.Nil(t, rig.next(window, ctx, asked, asked.Cursor).Reset, "the detail of the runs is not the findings: full detail alone follows none")
	assert.Nil(t, rig.next(window, ctx, joining, joining.Cursor).Reset)
	assert.Nil(t, rig.next(window, plain, whole, whole.Cursor).Reset, "a read without its stamp cannot see the mark")
	// A feed reads trimmed, and hears the same: the reset says only to read again.
	readAs := map[string]Detail{root.Token: DetailFull, whole.Token: DetailTrimmed}
	for _, w := range []Watch{root, whole} {
		delta, nextErr := rig.hub.Next(ctx, window, w.Token, w.Cursor, 0, readAs[w.Token])
		require.NoError(t, nextErr)
		require.NotNil(t, delta.Reset)
		assert.Equal(t, ResetLive, delta.Reset.Cause)
		assert.Equal(t, []WatchedConnection{{Plugin: rigPlugin, Connection: rigConnection}}, delta.Reset.Connections, "the connection to read again, as for any live reset")
		assert.Empty(t, delta.Coverage.Skipped)
		assert.Empty(t, delta.Nodes)
		assert.Empty(t, delta.Edges)
		assert.Empty(t, delta.Runs)
		assert.Empty(t, delta.Keys)
		next, nextErr := rig.hub.Next(ctx, window, w.Token, delta.Cursor, 0, readAs[w.Token])
		require.NoError(t, nextErr)
		assert.Nil(t, next.Reset, "one reset consumes the whole batch")
	}
	rig.hub.FindingsChanged(rigPlugin, rigConnection)
	require.NoError(t, rig.hub.Unwatch(ctx, window, root.Token))
	rig.advance(time.Second)
	assert.Len(t, rig.log.of(root.Token), 1, "cancel drops queued changes even for a root not following links")
	require.NoError(t, rig.hub.watches.invariants())
}

// Checks run whether or not the history of a connection is recorded, so a badge on a connection that is served live is
// told of too.
func TestWatchFindingsReachAConnectionThatIsNotRecorded(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0")
	rig.settle()
	windows, scope, stamped := authenticatedWindow(t)
	window := scope.Principal()
	rig.hub.policy = access.New(rig.sources, access.WithRecording(func(string, string) bool { return false }),
		access.WithWindows(windows), access.WithHostWindows(stateHostWindow{native: window}))
	ctx := scope.Context(stamped)
	ctx, err := invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })).
		Admit(ctx, OperationWatch, invocation.Target{})
	require.NoError(t, err)
	named := &WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection}}}
	for _, changes := range []*WatchChanges{named, rig.rootOf("web-0", false)} {
		watched, watchErr := rig.hub.Watch(ctx, window, WatchRequest{Changes: changes, Notify: true, Findings: true}, DetailTrimmed)
		require.NoError(t, watchErr)
		rig.hub.FindingsChanged(rigPlugin, rigConnection)
		rig.step()
		rig.advance(time.Second)

		require.NotEmpty(t, rig.log.of(watched.Token), "root %v", changes.Root != nil)
		delta := rig.next(window, ctx, watched, watched.Cursor)
		require.NotNil(t, delta.Reset, "root %v", changes.Root != nil)
		assert.Equal(t, ResetLive, delta.Reset.Cause)
		require.NoError(t, rig.hub.Unwatch(ctx, window, watched.Token))
	}
}

// A root that the reach refuses hears no finding, also one of a connection that it may read.
func TestWatchFindingsSayNothingToARootThatIsRefused(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0")
	rig.settle()
	windows, scope, stamped := authenticatedWindow(t)
	window := scope.Principal()
	rig.hub.policy = access.New(rig.sources, access.WithWindows(windows), access.WithHostWindows(stateHostWindow{native: window}))
	ctx, err := invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })).
		Admit(scope.Context(stamped), OperationWatch, invocation.Target{})
	require.NoError(t, err)
	root := rig.rootOf("web-0", true, WatchConnection{PluginID: rigOther, Connection: rigOtherConn})
	watched, err := rig.hub.Watch(ctx, window, WatchRequest{Changes: root, Notify: true, Findings: true}, DetailTrimmed)
	require.NoError(t, err)
	// The connection lists another namespace than the root's from here on, so that the reach does not hold the object.
	rig.sources.set(accesstest.Connection{
		Key: access.Key{Plugin: rigPlugin, Connection: rigConnection}, Provider: rigPlugin,
		Observed: []access.Observed{{
			Type: "pods", Authority: "authority-of-" + rigConnection, Environment: rig.env,
			Scopes: []string{graphhistory.ScopeKey([]graphhistory.ScopeEntry{{Dimension: "namespace", Value: "unlisted"}})},
		}},
	})

	read := rig.next(window, ctx, watched, watched.Cursor)

	rig.hub.FindingsChanged(rigOther, rigOtherConn)
	rig.step()

	assert.Nil(t, rig.next(window, ctx, watched, read.Cursor).Reset)
}

func TestWatchFindingsRecheckRevocationAndCoalesceWithLiveChanges(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0")
	rig.settle()
	windows, scope, stamped := authenticatedWindow(t)
	window := scope.Principal()
	rig.hub.policy = access.New(rig.sources, access.WithWindows(windows), access.WithHostWindows(stateHostWindow{native: window}))
	deny := false
	boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, _ string, target invocation.Target) error {
		if deny && target.Object == "web-0" {
			return access.ErrNotPermitted
		}
		return nil
	}))
	ctx, err := boundary.Admit(scope.Context(stamped), OperationWatch, invocation.Target{})
	require.NoError(t, err)
	root := rig.rootOf("web-0", true, WatchConnection{PluginID: rigOther, Connection: rigOtherConn})
	watched, err := rig.hub.Watch(ctx, window, WatchRequest{Changes: root, Notify: true, Findings: true}, DetailTrimmed)
	require.NoError(t, err)
	rig.hub.FindingsChanged(rigOther, rigOtherConn)
	deny = true
	rig.step()
	assert.Empty(t, rig.log.all(), "the root was revoked after a far change but before delivery")
	deny = false
	rig.hub.FindingsChanged(rigOther, rigOtherConn)
	rig.step()
	require.Equal(t, []Nudge{{Token: watched.Token, Data: true}}, rig.log.all())
	deny = true
	assert.Nil(t, rig.next(window, ctx, watched, watched.Cursor).Reset, "a queued mark cannot pass a later refusal")
	deny = false
	for range 10 {
		rig.hub.FindingsChanged(rigPlugin, rigConnection)
		rig.step()
	}
	assert.Len(t, rig.log.all(), 1)
	rig.advance(time.Second)
	assert.Len(t, rig.log.all(), 2)
	delta := rig.next(window, ctx, watched, watched.Cursor)
	require.NotNil(t, delta.Reset)
	assert.Equal(t, ResetLive, delta.Reset.Cause)
	require.NoError(t, rig.hub.watches.invariants())
}
