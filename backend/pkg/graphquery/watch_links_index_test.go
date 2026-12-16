package graphquery

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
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
	return len(registry.tokens[token].entry.deferredLinks), len(registry.marked)
}

// resetsOf is the causes of a reset that the watch holds and no read has told.
func (r *ingressRig) resetsOf(token string) resets {
	r.t.Helper()
	registry := r.hub.watches
	registry.mu.Lock()
	defer registry.mu.Unlock()
	return registry.tokens[token].resets
}

func TestWatchAKeyThatAppearsInTheLiveIndexNudgesTheWatchesThatFollowLinksOverItsKindOnce(t *testing.T) {
	rig := newLinkedRig(t, usesGroupRule())
	window, ctx := rig.window()
	following := rig.watchRoot(window, ctx, rig.root())
	rig.watchRoot(window, ctx, rig.followsNothing())
	narrow := rig.watchRoot(window, ctx, rig.narrow())
	connection := rig.watchConnection(window, ctx, "connection-load")
	registry := rig.hub.watches
	require.EqualValues(t, 2, registry.linkers.Load(), "two entries follow links: the one that crosses every relationship, and the one that names a relationship")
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
	assert.Empty(t, rig.log.of(connection.Token), "a watch of populations follows no link")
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
	rig.advance(WatchInterval)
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
	t.Run("a connection that the old reach did not read is held for nothing", func(t *testing.T) {
		rig := newLinkedRig(t, usesGroupRule())
		window, ctx := rig.window()
		watched := rig.watchRoot(window, ctx, rig.root())
		registry := rig.hub.watches

		rig.hub.ReachChanged("aws", "a1")
		rig.hub.LinksChanged("aws", "a2", kinds, false)
		held, _ := rig.deferred(watched.Token)
		assert.Zero(t, held, "a connection the reach did not read is not held, whatever reach comes: the reach that changed tells the watch of what it reads")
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
