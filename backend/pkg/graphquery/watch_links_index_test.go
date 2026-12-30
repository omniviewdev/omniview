package graphquery

import (
	"context"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// The fifth input of the registry: what the host's live key index holds of a connection changed. A resource that no history holds has its links from the index alone, so a commit never
// says that one of them opened or closed. The input names a connection and the kinds of the keys that began or ended, and a watch that follows links is nudged only when its reach reads
// the connection and a rule it follows joins one of the kinds. The nudge carries no data, and what the watcher reads after it says that it must read again.

// usesGroupRule is the rule the Ingress fixture is joined by: a resource that refers to the identifier of a group, under "uses", is linked to the resource that holds it.
func usesGroupRule() graphhistory.KeyLinkRule {
	return graphhistory.KeyLinkRule{
		Name: "uses-" + graphhistorytest.KeyVPCID, Join: graphhistory.JoinReference, Kind: graphhistorytest.KeyVPCID, With: "", Agree: nil, Relationship: "uses",
		Sense: graphhistory.SenseForward, Strength: graphhistory.KeyStrong,
	}
}

// newLinkedRig is the Ingress rig with a source of links that holds the rules: the registry asks it for the rules in force, as the hub does.
func newLinkedRig(t *testing.T, rules ...graphhistory.KeyLinkRule) *ingressRig {
	t.Helper()
	rig := newIngressRig(t)
	rig.linkSource(rules)
	return rig
}

// followsNothing is the watch of the root of the rig that does not follow links: another entry, which no change of the index concerns.
func (r *ingressRig) followsNothing() *WatchChanges {
	changes := r.root()
	changes.Root.Links = false
	return changes
}

// narrow is the watch of the root of the rig that follows links of a relationship that no rule in force makes.
func (r *ingressRig) narrow() *WatchChanges {
	changes := r.root()
	changes.Root.Relationships = []string{"owns"}
	return changes
}

// deferred says how many connections the entry of a watch holds changes of the live index for, against the reach that is being computed, and how many entries are marked.
func (r *ingressRig) deferred(token string) (int, int) {
	r.t.Helper()
	registry := r.hub.watches
	registry.mu.Lock()
	defer registry.mu.Unlock()
	return len(registry.tokens[token].entry.linkMarks), len(registry.marked)
}

// resetsOf is the causes of a reset that the watch holds and no read has told.
func (r *ingressRig) resetsOf(token string) resets {
	r.t.Helper()
	registry := r.hub.watches
	registry.mu.Lock()
	defer registry.mu.Unlock()
	w := registry.tokens[token]
	if w.links != nil {
		return w.resets | resetLinks
	}
	return w.resets
}

func TestWatchLinksRecheckOwnerAtDeliveryAndRead(t *testing.T) {
	for _, root := range []bool{true, false} {
		rig := newLinkedRig(t, usesGroupRule())
		rig.sources.set(accesstest.Connection{Key: access.Key{Plugin: "aws", Connection: "a1"}, Provider: "aws"})
		changes := rig.root()
		if !root {
			changes.Root = nil
		}
		scope := invocation.NewScope(invocation.KindWindow)
		deny := false
		boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, _ string, target invocation.Target) error {
			if deny && target.Connection == "a1" {
				return access.ErrNotPermitted
			}
			return nil
		}))
		ctx, err := boundary.Admit(linkContext(t.Context(), scope), OperationWatch, invocation.Target{})
		require.NoError(t, err)
		owner := scope.Principal()
		watch := rig.watchRoot(owner, ctx, changes)
		other, otherCtx := rig.window()
		allowed := rig.watchRoot(other, otherCtx, changes)
		rig.hub.LinksChanged("aws", "a1", nil, true)
		deny = true
		rig.step()
		assert.Empty(t, rig.log.of(watch.Token), "the mark predated revocation, not delivery")
		assert.Equal(t, []Nudge{{Token: allowed.Token, Data: true}}, rig.log.of(allowed.Token))
		delta := rig.next(owner, ctx, watch, watch.Cursor)
		assert.Nil(t, delta.Reset)
		// The opaque cursor may contain the substring a1 by chance.
		assert.NotContains(t, jsonOf(t, delta), `"a1"`)
		heard := rig.next(other, otherCtx, allowed, allowed.Cursor)
		require.NotNil(t, heard.Reset)
		assert.Equal(t, ResetLinks, heard.Reset.Cause)
		_, err = rig.hub.Watch(ctx, owner, WatchRequest{Changes: changes}, DetailTrimmed)
		require.Error(t, err, "a named connection must be admitted at registration")
		deny = false
		rig.hub.LinksChanged("aws", "a1", nil, true)
		rig.advance(time.Second)
		require.Len(t, rig.log.of(watch.Token), 1)
		deny = true
		assert.Nil(t, rig.next(owner, ctx, watch, watch.Cursor).Reset, "Next rechecks even a reset the pump published")
	}
}

func TestWatchLinksRootRevocationBlocksFarMarks(t *testing.T) {
	for _, kind := range []invocation.Kind{invocation.KindWindow, invocation.KindHost} {
		rig := newLinkedRig(t, usesGroupRule())
		scope := invocation.NewScope(kind)
		deny := false
		boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, _ string, target invocation.Target) error {
			if deny && target.Object == rig.ingress {
				return access.ErrNotPermitted
			}
			return nil
		}))
		ctx, err := boundary.Admit(linkContext(t.Context(), scope), OperationWatch, invocation.Target{})
		require.NoError(t, err)
		watched := rig.watchRoot(scope.Principal(), ctx, rig.root())
		rig.hub.LinksChanged("aws", "a1", nil, true)
		deny = true
		rig.step()
		assert.Empty(t, rig.log.of(watched.Token))
		assert.Nil(t, rig.next(scope.Principal(), ctx, watched, watched.Cursor).Reset)
	}
}

func TestWatchLinksOutboxRechecksOnlyTheConnectionsThatChanged(t *testing.T) {
	rig := newLinkedRig(t, usesGroupRule())
	scope := invocation.NewScope(invocation.KindWindow)
	deny := false
	boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, _ string, target invocation.Target) error {
		if deny && target.Connection == "a1" {
			return access.ErrNotPermitted
		}
		return nil
	}))
	ctx, err := boundary.Admit(linkContext(t.Context(), scope), OperationWatch, invocation.Target{})
	require.NoError(t, err)
	owner := scope.Principal()
	watched := rig.watchRoot(owner, ctx, rig.root())
	// The first change was readable and is still unread. It must not authorize a later change to another connection.
	rig.hub.LinksChanged("kubernetes", "k1", nil, true)
	rig.step()
	require.Len(t, rig.log.of(watched.Token), 1)
	settings, err := rig.hub.Watch(ctx, owner, WatchRequest{State: &WatchState{}, Notify: true, Load: "settings"}, DetailTrimmed)
	require.NoError(t, err)
	registry := rig.hub.watches
	entered, release := make(chan struct{}), make(chan struct{})
	registry.nudge = func(owner string, n Nudge) {
		if n.Token == settings.Token {
			close(entered)
			<-release
		}
		rig.log.add(owner, n)
	}
	rig.hub.StateChanged(rigPlugin, rigConnection, StateFlags{Record: true})
	registry.step(ctx)
	<-entered
	rig.clock.Advance(time.Second)
	rig.hub.LinksChanged("aws", "a1", nil, true)
	registry.step(ctx)
	deny = true
	close(release)
	registry.senders.Wait()
	assert.Len(t, rig.log.of(watched.Token), 1)
}

func TestWatchLinksRecordedRefusalsCannotExposeChanges(t *testing.T) {
	for _, atBoundary := range []bool{true, false} {
		rig := newIngressRig(t)
		rig.linkSource(rig.fixture.Rules())
		scope := invocation.NewScope(invocation.KindWindow)
		boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, _ string, target invocation.Target) error {
			if atBoundary && target.Connection == "a1" && target.Object != "" {
				return access.ErrNotPermitted
			}
			return nil
		}))
		ctx, err := boundary.Admit(linkContext(t.Context(), scope), OperationWatch, invocation.Target{})
		require.NoError(t, err)
		watched := rig.watchRoot(scope.Principal(), ctx, rig.root())
		admissions := 0
		rig.hub.admit = func(_ context.Context, _ string, location access.Location) error {
			admissions++
			if location.Route.Connection == "a1" {
				return access.ErrNotPermitted
			}
			return nil
		}
		rig.securityGroup(rig.fixture.SharedSecurityGroup(), false)
		rig.settle()
		rig.step()
		assert.Zero(t, admissions, "the pump never calls a plugin")
		if atBoundary {
			assert.Empty(t, rig.log.of(watched.Token))
		} else {
			assert.Equal(t, []Nudge{{Token: watched.Token, Data: true}}, rig.log.of(watched.Token), "only the same bare nudge as for a readable change")
		}
		delta := rig.next(scope.Principal(), ctx, watched, watched.Cursor)
		assert.True(t, delta.quiet())
		assert.False(t, delta.More)
		assert.False(t, delta.Truncation.Truncated)
		assert.Positive(t, admissions)
	}
}

func TestWatchLinksLiveOnlyLossDropsPendingMarks(t *testing.T) {
	for _, afterPump := range []bool{true, false} {
		rig := newLinkedRig(t, usesGroupRule())
		key := access.Key{Plugin: "aws", Connection: "a1"}
		rig.sources.set(accesstest.Connection{Key: key, Provider: key.Plugin})
		window, ctx := rig.window()
		watched := rig.watchRoot(window, ctx, rig.root())
		rig.hub.LinksChanged(key.Plugin, key.Connection, nil, true)
		if afterPump {
			rig.step()
		}
		already := rig.log.of(watched.Token)
		rig.sources.remove(key)
		rig.hub.ReachChanged(key.Plugin, key.Connection)
		rig.step()
		assert.Equal(t, already, rig.log.of(watched.Token))
		assert.Nil(t, rig.next(window, ctx, watched, watched.Cursor).Reset)
		rig.sources.set(accesstest.Connection{Key: key, Provider: key.Plugin})
		rig.hub.ReachChanged(key.Plugin, key.Connection)
		rig.hub.LinksChanged(key.Plugin, key.Connection, nil, true)
		rig.advance(time.Second)
		require.Len(t, rig.log.of(watched.Token), len(already)+1, "a newly readable live connection has no new population to trigger a reach reset")
		delta := rig.next(window, ctx, watched, watched.Cursor)
		require.NotNil(t, delta.Reset)
		assert.Equal(t, ResetLinks, delta.Reset.Cause)
	}
}

func TestWatchLinksHiddenConnectionLeavesWholeDeltaUnchanged(t *testing.T) {
	rig := newLinkedRig(t, usesGroupRule())
	scope := invocation.NewScope(invocation.KindWindow)
	boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, _ string, target invocation.Target) error {
		if target.Connection == "private" {
			return access.ErrNotPermitted
		}
		return nil
	}))
	ctx, err := boundary.Admit(linkContext(t.Context(), scope), OperationWatch, invocation.Target{})
	require.NoError(t, err)
	window := scope.Principal()
	watched := rig.watchRoot(window, ctx, &WatchChanges{})
	read := func() Delta {
		delta := rig.next(window, ctx, watched, watched.Cursor)
		position := rig.positionOfCursor(window, watched, delta.Cursor)
		delta.Cursor = position.text()
		return delta
	}
	want := read()
	rig.sources.set(accesstest.Observing("aws", "private", rig.other, "hidden"))
	rig.hub.ReachChanged("aws", "private")
	rig.hub.LinksChanged("aws", "private", nil, true)
	rig.step()
	assert.Empty(t, rig.log.all())
	assert.Equal(t, want, read())
}

func TestWatchLinksGuestsDoNotFollowKeyedChanges(t *testing.T) {
	window := invocation.ForWindow(nil, "", nil).Principal()
	for _, scope := range []*invocation.Scope{
		invocation.NewScope(invocation.KindWindow), invocation.ForPluginUI("kubernetes", window), invocation.ForPlugin("kubernetes"), invocation.ForAgent("session"),
		invocation.ForAutomation(invocation.NewGrantHandle("grant-k1", "kubernetes", "k1")),
	} {
		rig := newLinkedRig(t, usesGroupRule())
		rig.hub.policy = access.New(rig.sources, access.WithAgents(accesstest.NewAgents("session",
			access.Key{Plugin: "kubernetes", Connection: "k1"}, access.Key{Plugin: "aws", Connection: "a1"},
		)))
		principal, ctx := rig.admitted(scope)
		changes := rig.root()
		if principal.Kind() != invocation.KindAgent {
			changes.Connections = nil
		}
		if principal.Kind() == invocation.KindPluginUI {
			watched, err := rig.hub.Watch(ctx, principal, WatchRequest{Changes: changes, Notify: true}, DetailTrimmed)
			require.Error(t, err)
			assert.Equal(t, "FORBIDDEN", codeOf(err))
			assert.Empty(t, watched.Token)
			assert.Empty(t, rig.hub.watches.entries)
			continue
		}
		watched := rig.watchRoot(principal, ctx, changes)
		rig.hub.LinksChanged("kubernetes", "k1", nil, true)
		rig.step()
		assert.Empty(t, rig.log.of(watched.Token))
		before := rig.cursorAfter(principal, watched, "")
		delta := rig.next(principal, ctx, watched, before)
		assert.Nil(t, delta.Reset)
		require.NotEmpty(t, delta.Nodes, "the ordinary root still reads")
		for _, edge := range delta.Edges {
			assert.NotEqual(t, OriginKeys, edge.Origin)
		}
		rig.securityGroup(rig.fixture.SharedSecurityGroup(), false)
		rig.settle()
		rig.advance(time.Second)
		assert.Empty(t, rig.log.of(watched.Token), "peeks must not follow links either")
		require.NoError(t, rig.hub.watches.invariants())
	}
}

func TestWatchLinksAgentRevocationDiscardsAllPendingCausesWithoutAffectingWindow(t *testing.T) {
	rig := newLinkedRig(t, usesGroupRule())
	kube := access.Key{Plugin: "kubernetes", Connection: "k1"}
	cloud := access.Key{Plugin: "aws", Connection: "a1"}
	rig.hub.policy = linkPolicy(rig.sources, access.WithAgents(accesstest.NewAgents("session", kube, cloud)))
	agent, ctx := rig.principal(invocation.KindAgent, "session")
	window, windowCtx := rig.window()
	root := rig.watchRoot(agent, ctx, rig.root())
	connection := rig.watchRoot(agent, ctx, &WatchChanges{Connections: rig.root().Connections})
	follower := rig.watchRoot(window, windowCtx, rig.root())

	rig.hub.LinksChanged(cloud.Plugin, cloud.Connection, nil, true)
	rig.step()
	assert.Empty(t, rig.log.of(root.Token))
	assert.Empty(t, rig.log.of(connection.Token))
	require.Len(t, rig.log.of(follower.Token), 1)
	rig.hub.Maintained(Maintenance{Kind: MaintenanceExpired})
	rig.hub.LinksChanged(cloud.Plugin, cloud.Connection, nil, true)
	rig.hub.policy = linkPolicy(rig.sources, access.WithAgents(accesstest.NewAgents("session", kube)))
	rig.hub.AgentReachChanged("")
	rig.advance(time.Second)
	for _, w := range []Watch{root, connection} {
		assert.Empty(t, rig.log.of(w.Token))
		delta, err := rig.hub.Next(ctx, agent, w.Token, w.Cursor, 0, DetailTrimmed)
		require.EqualError(t, err, unknownWatch().Error())
		assert.Empty(t, delta)
	}
	require.Len(t, rig.log.of(follower.Token), 2)
	delta := rig.next(window, windowCtx, follower, follower.Cursor)
	require.NotNil(t, delta.Reset)
	assert.Equal(t, ResetExpired, delta.Reset.Cause)
	require.NoError(t, rig.hub.watches.invariants())
}

func TestWatchLinksAgreementAndThrottle(t *testing.T) {
	rule := usesGroupRule()
	rule.Join, rule.Agree, rule.Sense = graphhistory.JoinHolders, []string{"aws.account"}, graphhistory.SenseSymmetric
	rig := newLinkedRig(t, rule)
	window, ctx := rig.window()
	watched := rig.watchRoot(window, ctx, rig.root())
	cursor := watched.Cursor
	mark := func() { rig.hub.LinksChanged("aws", "a1", []string{"aws.account"}, false) }
	mark()
	rig.step()
	delta := rig.next(window, ctx, watched, cursor)
	require.NotNil(t, delta.Reset)
	assert.Equal(t, ResetLinks, delta.Reset.Cause)
	cursor = delta.Cursor
	for range 3 {
		mark()
		assert.Nil(t, rig.next(window, ctx, watched, cursor).Reset, "a read cannot publish an early reset")
		rig.advance(WatchInterval)
		assert.Nil(t, rig.next(window, ctx, watched, cursor).Reset)
	}
	require.Len(t, rig.log.of(watched.Token), 1)
	rig.hub.Maintained(Maintenance{Kind: MaintenanceRules})
	rig.step()
	delta = rig.next(window, ctx, watched, cursor)
	require.NotNil(t, delta.Reset)
	assert.Equal(t, ResetRules, delta.Reset.Cause, "data resets do not wait for links")
	rig.advance(WatchInterval)
	delta = rig.next(window, ctx, watched, delta.Cursor)
	require.NotNil(t, delta.Reset)
	assert.Equal(t, ResetLinks, delta.Reset.Cause)
	require.Len(t, rig.log.of(watched.Token), 3)
}

func TestWatchLinksNeverMaskRecoveryOrExpiry(t *testing.T) {
	for _, cause := range []ResetCause{ResetExpired, ResetUnavailable} {
		rig := newLinkedRig(t, usesGroupRule())
		window, ctx := rig.window()
		watched := rig.watchRoot(window, ctx, rig.root())
		cursor := rig.cursorAfter(window, watched, "1000")
		if cause == ResetUnavailable {
			rig.reader.fail(graphhistory.ErrUnavailable)
			delta := rig.next(window, ctx, watched, watched.Cursor)
			require.NotNil(t, delta.Reset)
			require.Equal(t, ResetUnavailable, delta.Reset.Cause)
			rig.reader.fail(nil)
			cursor = delta.Cursor
		}
		rig.hub.LinksChanged("aws", "a1", nil, true)
		rig.step()
		delta := rig.next(window, ctx, watched, cursor)
		require.NotNil(t, delta.Reset)
		assert.Equal(t, cause, delta.Reset.Cause)
		assert.Nil(t, rig.next(window, ctx, watched, delta.Cursor).Reset)
	}
}

func TestWatchAKeyThatAppearsInTheLiveIndexNudgesTheWatchesThatFollowLinksOverItsKindOnce(t *testing.T) {
	rig := newLinkedRig(t, usesGroupRule())
	window, ctx := rig.window()
	following := rig.watchRoot(window, ctx, rig.root())
	rig.watchRoot(window, ctx, rig.followsNothing())
	narrow := rig.watchRoot(window, ctx, rig.narrow())
	connection := rig.watchConnection(window, ctx, "connection-load")
	registry := rig.hub.watches
	require.EqualValues(t, 3, registry.linkers.Load(), "both linked roots and the connection watch follow links")
	require.NoError(t, registry.invariants())
	reads := rig.reader.calls("Changes")
	armed := rig.clock.armed()

	rig.hub.LinksChanged("aws", "a1", []string{"acme.other"}, false)
	rig.step()
	assert.Empty(t, rig.log.all(), "a kind that no rule in force joins is no change of any link a watch follows")
	assert.Equal(t, armed, rig.clock.armed(), "and moves nothing, not even a time")

	rig.hub.LinksChanged("aws", "a1", []string{"acme.other", graphhistorytest.KeyVPCID}, false)
	rig.step()
	require.Equal(t, []Nudge{{Token: following.Token, Data: true, Recording: false, Record: false, Ended: ""}}, rig.log.all(), "only the watch that follows links over the kind is told, and the nudge says nothing but that")
	assert.Empty(t, rig.log.of(narrow.Token), "a watch whose relationships no rule over the kind makes follows no link of it")
	assert.Empty(t, rig.log.of(connection.Token), "a connection watch follows no other connection")
	assert.Equal(t, reads, rig.reader.calls("Changes"), "the history is not asked: what the index changed is no change that it holds")

	delta := rig.next(window, ctx, following, following.Cursor)
	require.NotNil(t, delta.Reset, "the delta cannot hold a link of the index, so it says that the watcher must read again")
	assert.Equal(t, ResetLinks, delta.Reset.Cause)
	assert.Empty(t, delta.Edges)
	assert.Empty(t, delta.Keys)
	assert.NotContains(t, jsonOf(t, delta), graphhistorytest.KeyVPCID, "and it names no kind")
	again := rig.next(window, ctx, following, delta.Cursor)
	assert.Nil(t, again.Reset, "a reset is told once")
	require.NoError(t, registry.invariants())
}

func TestWatchTheChangesOfTheLiveIndexThatComeWhileANudgeWaitsAreOneNudge(t *testing.T) {
	rig := newLinkedRig(t, usesGroupRule())
	window, ctx := rig.window()
	watched := rig.watchRoot(window, ctx, rig.root())
	kinds := []string{graphhistorytest.KeyVPCID}

	rig.hub.LinksChanged("aws", "a1", kinds, false)
	rig.step()
	require.Len(t, rig.log.of(watched.Token), 1, "the first change after a quiet interval is told at once")

	for range 5 {
		rig.hub.LinksChanged("aws", "a1", kinds, false)
		rig.hub.LinksChanged("kubernetes", "k1", nil, true)
	}
	rig.step()
	require.Len(t, rig.log.of(watched.Token), 1, "what comes while the interval runs is held")
	rig.advance(time.Second)
	require.Len(t, rig.log.of(watched.Token), 2, "and told once when it ends, for all of it")
	rig.advance(WatchInterval)
	assert.Len(t, rig.log.of(watched.Token), 2, "and no more")
	assert.Equal(t, 0, rig.clock.armed(), "no timer is left for it")
}

func TestWatchAChangeOfHowFarAListIsKnownNudgesTheWatchesThatFollowLinks(t *testing.T) {
	rig := newLinkedRig(t, usesGroupRule())
	window, ctx := rig.window()
	watched := rig.watchRoot(window, ctx, rig.root())

	rig.hub.LinksChanged("aws", "a1", nil, true)
	rig.step()
	require.Len(t, rig.log.of(watched.Token), 1, "a list that landed changes what the answer says of how far its links are known, whichever keys it held")
	delta := rig.next(window, ctx, watched, watched.Cursor)
	require.NotNil(t, delta.Reset)
	assert.Equal(t, ResetLinks, delta.Reset.Cause)

	rig.hub.LinksChanged("aws", "a1", nil, false)
	rig.advance(WatchInterval)
	assert.Len(t, rig.log.of(watched.Token), 1, "a change that names no kind and no state is none")
}

func TestWatchAChangeOfTheLiveIndexInAConnectionTheWatchCannotReadMovesNothingForIt(t *testing.T) {
	rig := newLinkedRig(t, usesGroupRule())
	window, ctx := rig.window()
	watched := rig.watchRoot(window, ctx, rig.root())
	registry := rig.hub.watches
	kinds := []string{graphhistorytest.KeyVPCID}
	armed := rig.clock.armed()

	for _, key := range []access.Key{{Plugin: "aws", Connection: "a2"}, {Plugin: "kubernetes", Connection: "k2"}, {Plugin: "other", Connection: "a1"}} {
		rig.hub.LinksChanged(key.Plugin, key.Connection, kinds, true)
	}
	_, marked := rig.deferred(watched.Token)
	assert.Zero(t, marked, "no entry is marked for a connection its reach does not name: nothing waits to be told")
	rig.step()
	rig.advance(WatchInterval)
	assert.Empty(t, rig.log.of(watched.Token), "a watch is told of what it reads and of nothing else")
	assert.Equal(t, armed, rig.clock.armed(), "not even by the time at which it comes")
	require.Zero(t, rig.resetsOf(watched.Token), "and holds no reset for it")

	// A connection that the host does not have open is one the caller reads nothing of, whatever it was named by.
	rig.sources.remove(access.Key{Plugin: "aws", Connection: "a1"})
	rig.hub.ReachChanged("aws", "a1")
	rig.step()
	told := len(rig.log.of(watched.Token))
	rig.hub.LinksChanged("aws", "a1", kinds, true)
	rig.advance(WatchInterval)
	assert.Len(t, rig.log.of(watched.Token), told, "the keys of a connection that is not open say nothing to a watch that cannot read it")
	require.NoError(t, registry.invariants())
}

func TestWatchAChangeOfTheLiveIndexThatComesWhileTheReachIsComputedAgainIsHeldAgainstTheReachThatComes(t *testing.T) {
	kinds := []string{graphhistorytest.KeyVPCID}
	t.Run("a connection that is still read tells the watch once the reach is applied", func(t *testing.T) {
		rig := newLinkedRig(t, usesGroupRule())
		window, ctx := rig.window()
		watched := rig.watchRoot(window, ctx, rig.root())
		registry := rig.hub.watches

		rig.hub.ReachChanged("aws", "a1")
		rig.hub.LinksChanged("aws", "a1", kinds, false)
		held, marked := rig.deferred(watched.Token)
		assert.Equal(t, 1, held, "the change is held with the connection it names, against the reach that is being computed")
		assert.Zero(t, marked, "and tells nobody while the reach is not known")
		require.NoError(t, registry.invariants())

		rig.step()
		require.Len(t, rig.log.of(watched.Token), 1, "the reach came, it reads the connection still, and the watch is told")
		held, _ = rig.deferred(watched.Token)
		assert.Zero(t, held, "and holds nothing of it")
		delta := rig.next(window, ctx, watched, watched.Cursor)
		require.NotNil(t, delta.Reset)
		assert.Equal(t, ResetLinks, delta.Reset.Cause)
	})
	t.Run("a connection that is not read any more tells it nothing of the keys", func(t *testing.T) {
		rig := newLinkedRig(t, usesGroupRule())
		window, ctx := rig.window()
		watched := rig.watchRoot(window, ctx, rig.root())
		registry := rig.hub.watches

		rig.sources.remove(access.Key{Plugin: "aws", Connection: "a1"})
		rig.hub.ReachChanged("aws", "a1")
		rig.hub.LinksChanged("aws", "a1", kinds, false)
		rig.step()
		assert.Zero(t, rig.resetsOf(watched.Token)&resetLinks, "the reach that came does not read the connection: the change of its keys moved nothing for the watch")
		delta := rig.next(window, ctx, watched, watched.Cursor)
		require.NotNil(t, delta.Reset)
		assert.Equal(t, ResetReach, delta.Reset.Cause, "what it is told is that its reach changed, which it was told of anyway")
		require.NoError(t, registry.invariants())
	})
	t.Run("a connection the watch never named is held for nothing", func(t *testing.T) {
		rig := newLinkedRig(t, usesGroupRule())
		window, ctx := rig.window()
		watched := rig.watchRoot(window, ctx, rig.root())
		registry := rig.hub.watches

		rig.hub.ReachChanged("aws", "a1")
		rig.hub.LinksChanged("aws", "a2", kinds, false)
		held, _ := rig.deferred(watched.Token)
		assert.Zero(t, held, "a connection the watch never named cannot enter its reach")
		rig.step()
		assert.Empty(t, rig.log.of(watched.Token))
		require.NoError(t, registry.invariants())
	})
}

func TestWatchWithNoRuleInForceNoChangeOfTheLiveIndexIsOneAWatchFollows(t *testing.T) {
	rig := newLinkedRig(t)
	window, ctx := rig.window()
	watched := rig.watchRoot(window, ctx, rig.root())

	rig.hub.LinksChanged("aws", "a1", []string{graphhistorytest.KeyVPCID}, true)
	rig.advance(WatchInterval)
	assert.Empty(t, rig.log.of(watched.Token), "a read that follows links with no rule in force follows none")

	rig.hub.links = nil
	rig.hub.LinksChanged("aws", "a1", []string{graphhistorytest.KeyVPCID}, true)
	rig.advance(WatchInterval)
	assert.Empty(t, rig.log.of(watched.Token), "and a hub that has no source of links follows none")
}

// The window's follower of the Graph page and of the Relationships section names the connection it follows first, and then the connections that the links of what it has read reach (the
// runtime's `GraphHistoryFollowOptions.links`). A link opens or closes when keys change at either end of it, and a watch hears of a connection only when it names it: a watch of the centre
// alone is not told of keys of the far connection, and one that names both is. The hub never names a connection for a watch: what the follower does not name is not followed.
func TestWatchAConnectionWatchThatNamesTheFarConnectionOfALinkIsToldOfItsKeysAndOneThatNamesTheCentreAloneIsNot(t *testing.T) {
	rig := newLinkedRig(t, usesGroupRule())
	window, ctx := rig.window()
	centre, far := WatchConnection{PluginID: "kubernetes", Connection: "k1"}, WatchConnection{PluginID: "aws", Connection: "a1"}
	alone := rig.watchRoot(window, ctx, &WatchChanges{Connections: []WatchConnection{centre}})
	both := rig.watchRoot(window, ctx, &WatchChanges{Connections: []WatchConnection{centre, far}})
	registry := rig.hub.watches
	kinds := []string{graphhistorytest.KeyVPCID}
	require.EqualValues(t, 2, registry.linkers.Load(), "both are connection watches of a window, and follow the links of the connections they name")
	require.NoError(t, registry.invariants())

	rig.hub.LinksChanged("aws", "a1", kinds, false)
	rig.step()
	require.Equal(t, []Nudge{{Token: both.Token, Data: true}}, rig.log.all(), "keys that changed in the far connection tell the watch that names it, and the nudge says nothing but that")
	assert.Empty(t, rig.log.of(alone.Token), "a watch of the centre alone follows no other connection: what opens there is not told to it")
	delta := rig.next(window, ctx, both, both.Cursor)
	require.NotNil(t, delta.Reset)
	assert.Equal(t, ResetLinks, delta.Reset.Cause)
	assert.Nil(t, rig.next(window, ctx, alone, alone.Cursor).Reset)

	rig.hub.LinksChanged("kubernetes", "k1", kinds, false)
	rig.advance(time.Second)
	assert.Len(t, rig.log.of(alone.Token), 1, "the connection that both name tells both")
	assert.Len(t, rig.log.of(both.Token), 2)
	require.NoError(t, registry.invariants())
}

// A watch that names a connection that the window may not read is refused as a whole, and the refusal does not say which connection it was: the follower takes it as one that does not pass, and
// follows the connection alone (the runtime's `GraphHistoryFollower`). Nothing of a connection that the window may not read is told to it, and a watch of the rest is granted.
func TestWatchAWatchThatNamesAConnectionTheWindowMayNotReadIsRefusedAsAWholeAndOneThatNamesTheRestIsNot(t *testing.T) {
	rig := newLinkedRig(t, usesGroupRule())
	scope := invocation.NewScope(invocation.KindWindow)
	deny := false
	boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, _ string, target invocation.Target) error {
		if deny && target.Connection == "a1" {
			return access.ErrNotPermitted
		}
		return nil
	}))
	ctx, err := boundary.Admit(linkContext(t.Context(), scope), OperationWatch, invocation.Target{})
	require.NoError(t, err)
	window := scope.Principal()
	centre, far := WatchConnection{PluginID: "kubernetes", Connection: "k1"}, WatchConnection{PluginID: "aws", Connection: "a1"}
	take := func(connections ...WatchConnection) error {
		_, takeErr := rig.hub.Watch(ctx, window, WatchRequest{Changes: &WatchChanges{Connections: connections}, Notify: true, Load: "page"}, DetailTrimmed)
		return takeErr
	}

	require.NoError(t, take(centre, far), "a window that may read both is told of both")
	deny = true
	err = take(centre, far)
	require.Error(t, err)
	assert.Equal(t, "FORBIDDEN", codeOf(err), "a refusal that asking again does not change")
	assert.NotContains(t, err.Error(), "a1", "and it names no connection")
	require.NoError(t, take(centre), "the rest is followed")
	assert.Equal(t, "INVALID_REQUEST", codeOf(take(slices.Repeat([]WatchConnection{centre}, MaxWatchTargets+1)...)), "and a watch names at most as many as the host takes")

	// What a page asks for when its links reach more than a watch names: the most the host takes, the state of the first, and no more.
	most := []WatchConnection{centre}
	for i := 1; i < MaxWatchTargets; i++ {
		most = append(most, WatchConnection{PluginID: "aws", Connection: "a" + strconv.Itoa(i+1)})
	}
	_, err = rig.hub.Watch(ctx, window, WatchRequest{Changes: &WatchChanges{Connections: most}, State: &WatchState{PluginID: centre.PluginID, Connection: centre.Connection}, Notify: true, Load: "page"}, DetailTrimmed)
	require.NoError(t, err, "a watch that names as many as the host takes, with the state of the first, is taken")
}

// weakGroupRule is the rule of the Ingress fixture as a weak one: a shared value that is evidence and no proof.
func weakGroupRule() graphhistory.KeyLinkRule {
	rule := usesGroupRule()
	rule.Strength = graphhistory.KeyWeak
	return rule
}

// bothInMode is the watch of the two connections of the Ingress, as the view-data arm takes it for a read in a link mode.
func bothInMode(mode LinkMode) *WatchChanges {
	return &WatchChanges{Connections: []WatchConnection{{PluginID: "kubernetes", Connection: "k1"}, {PluginID: "aws", Connection: "a1"}}, Links: mode}
}

func TestWatchAKeyOfAWeakRuleResetsTheWatchThatFollowsEveryLinkAndNotTheStrongOne(t *testing.T) {
	rig := newLinkedRig(t, weakGroupRule())
	window, ctx := rig.window()
	strong := rig.watchRoot(window, ctx, bothInMode(""))
	all := rig.watchRoot(window, ctx, bothInMode(LinksAll))
	require.NoError(t, rig.hub.watches.invariants())

	rig.hub.LinksChanged("aws", "a1", []string{graphhistorytest.KeyVPCID}, false)
	rig.step()
	require.Equal(t, []Nudge{{Token: all.Token, Data: true}}, rig.log.all(), "only the watch that follows weak links is told, and the two share no entry")
	delta := rig.next(window, ctx, all, all.Cursor)
	require.NotNil(t, delta.Reset)
	assert.Equal(t, ResetLinks, delta.Reset.Cause)
	assert.Nil(t, rig.next(window, ctx, strong, strong.Cursor).Reset)

	// A list that lands moves what is known of the links of a weak rule too.
	rig.hub.LinksChanged("aws", "a1", nil, true)
	rig.advance(time.Second)
	assert.Len(t, rig.log.of(all.Token), 2)
	assert.Empty(t, rig.log.of(strong.Token))
}

func TestWatchWithNoRuleInForceAChangeOfTheLiveIndexResetsNoWatchThatFollowsEveryLink(t *testing.T) {
	rig := newLinkedRig(t)
	window, ctx := rig.window()
	watched := rig.watchRoot(window, ctx, bothInMode(LinksAll))

	rig.hub.LinksChanged("aws", "a1", []string{graphhistorytest.KeyVPCID}, true)
	rig.advance(WatchInterval)
	assert.Empty(t, rig.log.of(watched.Token))
	assert.Zero(t, rig.resetsOf(watched.Token))
}

func TestWatchAWeakKeyOfAConnectionTheWatchCannotReadMarksNothingAndMovesNoNudgeOrWake(t *testing.T) {
	rig := newLinkedRig(t, weakGroupRule())
	window, ctx := rig.window()
	watched := rig.watchRoot(window, ctx, bothInMode(LinksAll))
	armed := rig.clock.armed()

	for _, key := range []access.Key{{Plugin: "aws", Connection: "a2"}, {Plugin: "kubernetes", Connection: "k2"}, {Plugin: "other", Connection: "a1"}} {
		rig.hub.LinksChanged(key.Plugin, key.Connection, []string{graphhistorytest.KeyVPCID}, true)
	}
	held, _ := rig.deferred(watched.Token)
	assert.Zero(t, held, "no change is held for a connection the watch cannot read")
	rig.step()
	assert.Equal(t, armed, rig.clock.armed(), "not even a time moves")
	rig.advance(WatchInterval)
	assert.Empty(t, rig.log.of(watched.Token))
	assert.Zero(t, rig.resetsOf(watched.Token))
}

// The signal ends with the subscription: letting go of the watch ends the call that waits on it, stops its timer and leaves nothing that a later change of the index could reach.
func TestWatchLettingGoOfAWatchThatFollowsEveryLinkEndsTheCallThatWaitsAndItsSignal(t *testing.T) {
	rig := newLinkedRig(t, weakGroupRule())
	window, ctx := rig.window()
	watched := rig.watchRoot(window, ctx, bothInMode(LinksAll))
	rig.hub.LinksChanged("aws", "a1", []string{graphhistorytest.KeyVPCID}, false)
	rig.step()
	delta := rig.next(window, ctx, watched, watched.Cursor)
	require.NotNil(t, delta.Reset)
	rig.advance(WatchInterval)
	armed := rig.clock.armed()

	ended := make(chan error, 1)
	go func() {
		_, err := rig.hub.Next(ctx, window, watched.Token, delta.Cursor, MaxWatchWait, DetailFull)
		ended <- err
	}()
	rig.clock.waitArmed(armed + 1)
	require.NoError(t, rig.hub.Unwatch(ctx, window, watched.Token))
	require.Error(t, <-ended, "the call that waits ends with its watch")
	assert.Equal(t, armed, rig.clock.armed())
	assert.Zero(t, rig.hub.watches.linkers.Load())
	told := len(rig.log.all())
	rig.hub.LinksChanged("aws", "a1", []string{graphhistorytest.KeyVPCID}, true)
	rig.advance(WatchInterval)
	assert.Len(t, rig.log.all(), told)
}

func TestWatchTheEntriesThatFollowLinksAreHeldWhileAWatchOfThemIs(t *testing.T) {
	rig := newLinkedRig(t, usesGroupRule())
	window, ctx := rig.window()
	registry := rig.hub.watches
	require.Zero(t, registry.linkers.Load(), "with no watch that follows links the input returns after one atomic load")

	one := rig.watchRoot(window, ctx, rig.root())
	two := rig.watchRoot(window, ctx, rig.root())
	require.EqualValues(t, 1, registry.linkers.Load(), "two watches of one root are one entry")
	require.NoError(t, registry.invariants())

	require.NoError(t, rig.hub.Unwatch(ctx, window, one.Token))
	require.EqualValues(t, 1, registry.linkers.Load(), "the entry is held while a watch of it is")
	require.NoError(t, rig.hub.Unwatch(ctx, window, two.Token))
	require.Zero(t, registry.linkers.Load())
	registry.mu.Lock()
	listed := len(registry.linking)
	registry.mu.Unlock()
	assert.Zero(t, listed, "and let go of with the last")
	require.NoError(t, registry.invariants())
}
