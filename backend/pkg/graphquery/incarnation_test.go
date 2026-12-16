package graphquery

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// recreatePod records a pod again under another incarnation: the history says it was recreated, and what its name stands for from then on is the new object.
func (f *fixture) recreatePod(name, incarnation string) {
	f.t.Helper()
	node := graphhistory.Ref{Environment: f.env, Type: "nodes", Scope: "", Name: "node-1"}
	set := graphhistory.Ref{Environment: f.env, Type: "replicasets", Scope: namespaceDefault, Name: "rs-1"}
	f.ref.Advance(time.Second)
	require.NoError(f.t, f.ref.Update(graphhistory.Population{Environment: f.env, Type: "pods", Scope: ""}, []graphhistory.Upsert{
		upsertOf(namespaceDefault, name, "9", incarnation, edgeOf(set, "owns", graphhistory.SenseInverse), edgeOf(node, "runs_on", graphhistory.SenseForward)),
	}, nil))
}

func withoutIncarnation(target Target) Target {
	reference := *target.Reference
	reference.Incarnation = nil
	target.Reference = &reference
	return target
}

// secret is a resource of a type that the connection of the fixture does not observe: it is out of the reach of the caller.
func (f *fixture) secret() Target {
	address := resourcev2.ResourceAddress{
		Provider: "kubernetes", Authority: "authority:c1", Type: "secrets", Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "default"}}, ID: "token",
	}
	uid := "uid-token"
	return Target{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "c1"}, Reference: &resourcev2.ResourceReference{Address: address, Incarnation: &uid}}
}

// node is a resource of which the history records no incarnation, named with one.
func (f *fixture) node(incarnation string) Target {
	address := resourcev2.ResourceAddress{Provider: "kubernetes", Authority: "authority:c1", Type: "nodes", Scope: nil, ID: "node-1"}
	return Target{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "c1"}, Reference: &resourcev2.ResourceReference{Address: address, Incarnation: &incarnation}}
}

// incarnationRead is a read about one resource that holds it to the incarnation its reference names, as a window asks it.
type incarnationRead struct {
	name string
	read func(f *fixture, target Target) error
}

func incarnationReads() []incarnationRead {
	return []incarnationRead{
		{"history", func(f *fixture, target Target) error {
			_, err := f.hub.History(f.ctx, f.principal, HistoryRequest{Target: target})
			return err
		}},
		{"neighbourhood", func(f *fixture, target Target) error {
			_, err := f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: target, Up: 1, Down: 1})
			return err
		}},
		{"changes", func(f *fixture, target Target) error {
			_, err := f.hub.Changes(f.ctx, f.principal, ChangesRequest{Target: target, Up: 1, Down: 1})
			return err
		}},
	}
}

// A read about a resource whose reference names an incarnation that is not the one the history recorded at its address is about another object: it is refused in the words that the history
// gives for a resource that was never recorded, and nothing of what stands at the address is named or admitted. (A neighbourhood and the changes of a root that was never recorded have an
// empty answer and not an error: a reader that holds a reference that went stale is told so, and is not told that the resource has no relationships.)
func TestAReadThatNamesAnIncarnationThatIsNotTheRecordedOneIsRefusedAsAResourceNeverRecordedIs(t *testing.T) {
	probe := newFixture(t, false)
	_, never := probe.hub.History(probe.ctx, probe.principal, HistoryRequest{Target: probe.pod("ghost")})
	require.Error(t, never)
	require.Equal(t, "NOT_FOUND", codeOf(never))
	for _, read := range incarnationReads() {
		t.Run(read.name, func(t *testing.T) {
			f := newFixture(t, true)
			f.recreatePod("web-0", "uid-web-0-again")
			stale, current := f.pod("web-0"), withIncarnation(f.pod("web-0"), "uid-web-0-again")

			require.NoError(t, read.read(f, current), "the incarnation that stands at the address is read")
			require.NoError(t, read.read(f, withoutIncarnation(current)), "a reference that names none is read by its address")
			admitted := len(f.admitted)
			refusal := read.read(f, stale)

			require.Error(t, refusal)
			assert.Equal(t, "NOT_FOUND", codeOf(refusal))
			assert.Equal(t, never.Error(), refusal.Error(), "the words of a resource that was never recorded")
			assert.Equal(t, jsonOf(t, never), jsonOf(t, refusal), "as the window is sent them")
			assert.Len(t, f.admitted, admitted, "no resource of the answer about the other object was named or admitted")
		})
	}
}

// The incarnation that a reference names changes no answer about a resource that the caller may not read: it is refused before the history is asked for any data, whatever incarnation is named,
// and so tells nothing of the incarnations of the resources the caller may not read.
func TestTheIncarnationAReferenceNamesChangesNoAnswerAboutAResourceOutOfReach(t *testing.T) {
	for _, read := range incarnationReads() {
		t.Run(read.name, func(t *testing.T) {
			f := newFixture(t, true)
			recorded := f.secret()
			reads := f.reader.readCount()

			refused := read.read(f, recorded)
			require.Error(t, refused)
			for name, target := range map[string]Target{
				"another incarnation": withIncarnation(recorded, "uid-not-the-recorded-one"), "none": withoutIncarnation(recorded), "an empty one": withIncarnation(recorded, ""),
			} {
				err := read.read(f, target)
				require.Error(t, err, name)
				assert.Equal(t, refused.Error(), err.Error(), name)
				assert.Equal(t, jsonOf(t, refused), jsonOf(t, err), name)
			}
			assert.Equal(t, reads, f.reader.readCount(), "the history is asked for no data")
		})
	}
}

// What a read is held to is the incarnation that stood at the address at the instant it is about: the old one for a read of the time before it was recreated, the new one for a read of now, and
// no page of a history that goes on is refused for the versions it holds of the older one.
func TestTheIncarnationThatStoodAtTheInstantOfAReadIsTheOneItIsHeldTo(t *testing.T) {
	f := newFixture(t, false)
	before := Instant(f.ref.Clock())
	f.recreatePod("web-0", "uid-web-0-again")
	old, current := f.pod("web-0"), withIncarnation(f.pod("web-0"), "uid-web-0-again")
	hood := func(target Target, at Instant) error {
		_, err := f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: target, At: at, Up: 1, Down: 1})
		return err
	}
	history := func(target Target, to Instant) error {
		_, err := f.hub.History(f.ctx, f.principal, HistoryRequest{Target: target, To: to})
		return err
	}
	changes := func(target Target, to Instant) error {
		_, err := f.hub.Changes(f.ctx, f.principal, ChangesRequest{Target: target, To: to})
		return err
	}

	for name, read := range map[string]func(Target, Instant) error{"neighbourhood": hood, "history": history, "changes": changes} {
		require.NoError(t, read(old, before), name+": the old incarnation stood at the address then")
		require.NoError(t, read(current, ""), name+": the new one stands there now")
		require.Equal(t, "NOT_FOUND", codeOf(read(current, before)), name+": the new one did not stand there then")
		require.Equal(t, "NOT_FOUND", codeOf(read(old, "")), name+": and the old one does not stand there now")
	}

	cursor, pages := "", 0
	for {
		page, err := f.hub.History(f.ctx, f.principal, HistoryRequest{Target: current, Limit: 1, Cursor: cursor})
		require.NoError(t, err, "the pages after the first go on from it, whichever incarnation their versions are of")
		pages++
		if page.Next == "" {
			break
		}
		cursor = page.Next
		require.Less(t, pages, 20)
	}
	assert.Greater(t, pages, 2, "the history of the pod holds the versions of both incarnations")
}

func TestChangesIncludesTheIncarnationAtTheLastMicrosecond(t *testing.T) {
	f := newFixture(t, false)
	old := f.pod("web-0")
	current := withIncarnation(old, "uid-web-0-again")
	f.recreatePod("web-0", "uid-web-0-again")
	newest, err := f.hub.History(f.ctx, f.principal, HistoryRequest{Target: current, Limit: 1})
	require.NoError(t, err)
	require.Len(t, newest.Versions, 1)
	at := newest.Versions[0].From

	page, err := f.hub.Changes(f.ctx, f.principal, ChangesRequest{Target: old, To: at})
	require.Error(t, err)
	require.Equal(t, "NOT_FOUND", codeOf(err))
	require.Empty(t, page)
	page, err = f.hub.Changes(f.ctx, f.principal, ChangesRequest{Target: current, To: at})
	require.NoError(t, err)
	require.NotEmpty(t, page.Nodes)
	require.Equal(t, at, page.Nodes[len(page.Nodes)-1].At)
}

type recreatingReader struct {
	Reader
	recreate func()
	before   bool
}

func (r recreatingReader) Changes(ctx context.Context, query graphhistory.ChangesQuery) (graphhistory.ChangesResult, error) {
	if r.before {
		r.recreate()
	}
	page, err := r.Reader.Changes(ctx, query)
	if !r.before {
		r.recreate()
	}
	return page, err
}

func TestChangesChecksTheIncarnationAtItsOwnSnapshot(t *testing.T) {
	for _, when := range []string{"before", "after"} {
		t.Run(when, func(t *testing.T) {
			f := newFixture(t, false)
			f.hub.reader = recreatingReader{
				Reader: f.reader, before: when == "before", recreate: func() { f.recreatePod("web-0", "uid-web-0-again") },
			}
			page, err := f.hub.Changes(f.ctx, f.principal, ChangesRequest{Target: f.pod("web-0"), Limit: 1})
			if when == "before" {
				require.Error(t, err)
				require.Equal(t, "NOT_FOUND", codeOf(err))
				require.Empty(t, page)
				require.Empty(t, f.admitted, "even an earlier row of a window about the replacement must not be admitted")
				return
			}
			require.NoError(t, err, "a replacement committed after the page settled belongs to the next window")
			require.NotEmpty(t, page.Nodes)
		})
	}
}

func TestWatchOfAnObservedRootWithHistoryOff(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.gate.set(func(g *scriptedGate) { g.off = true })
	rig.hub.reader = nil
	window, ctx := rig.window()
	w := rig.watchRoot(window, ctx, rig.rootOf("web-0", false))
	require.NotEmpty(t, w.Token)
	require.Empty(t, w.Cursor)
	delta := rig.next(window, ctx, w, "")
	require.NotNil(t, delta.Reset)
	require.Equal(t, ResetUnavailable, delta.Reset.Cause)
}

func TestWatchReplacementWinsOverAPendingReset(t *testing.T) {
	for _, first := range []string{"pump", "next"} {
		t.Run(first, func(t *testing.T) {
			rig := newWatchRig(t, true)
			rig.listPods("web-0")
			rig.settle()
			window, ctx := rig.window()
			watched := rig.watchRoot(window, ctx, rig.rootOf("web-0", true))
			rig.recreatePod("web-0", "replacement")
			rig.settle()
			rig.hub.Maintained(Maintenance{Kind: MaintenanceExpired})
			if first == "pump" {
				rig.step()
			}
			page, err := rig.hub.Next(ctx, window, watched.Token, watched.Cursor, 0, DetailTrimmed)
			require.Error(t, err)
			require.Equal(t, "NOT_FOUND", codeOf(err))
			require.Empty(t, page)
			require.Equal(t, []Nudge{{Token: watched.Token, Ended: EndReplaced}}, rig.log.of(watched.Token))
		})
	}
}

func TestWatchEndsWhenItsRootIsReplaced(t *testing.T) {
	for _, first := range []string{"pump", "next"} {
		t.Run(first, func(t *testing.T) {
			rig := newWatchRig(t, true)
			rig.listPods("web-0")
			rig.settle()
			window, ctx := rig.window()
			pinned := rig.watchRoot(window, ctx, rig.rootOf("web-0", false))
			byName := rig.rootOf("web-0", false)
			byName.Root.Target.Reference.Incarnation = nil
			tracking := rig.watchRoot(window, ctx, byName)

			rig.recreatePod("web-0", "uid-web-0-again")
			rig.settle()
			if first == "pump" {
				rig.step()
				require.Equal(t, []Nudge{{Token: pinned.Token, Ended: "replaced"}}, rig.log.of(pinned.Token))
			}
			got, err := rig.hub.Next(ctx, window, pinned.Token, pinned.Cursor, 0, DetailTrimmed)
			require.Error(t, err)
			require.Equal(t, "NOT_FOUND", codeOf(err))
			require.Empty(t, got)
			rig.step()
			require.Equal(t, []Nudge{{Token: pinned.Token, Ended: "replaced"}}, rig.log.of(pinned.Token))
			require.NotEmpty(t, rig.next(window, ctx, tracking, tracking.Cursor).Nodes)
			require.EqualValues(t, 1, rig.hub.watches.listening.Load())
			require.NoError(t, rig.hub.watches.invariants())
		})
	}
}

// A resource of which the history records no incarnation is read by its address though the reference names one: there is nothing recorded to tell it from.
func TestAReferenceThatNamesAnIncarnationOfAResourceThatRecordsNoneIsReadByItsAddress(t *testing.T) {
	for _, read := range incarnationReads() {
		t.Run(read.name, func(t *testing.T) {
			f := newFixture(t, false)

			require.NoError(t, read.read(f, f.node("an incarnation the history does not record")))
		})
	}
}

// The root of a watch is held to the incarnation it names when the watch is taken, as a read is: a root that was recreated is refused in the words of a resource never recorded and holds no place,
// and one that is recorded as named, one that names none and one that was never recorded are taken: a watch follows what is not recorded yet once it is.
func TestAWatchIsNotTakenOfAnIncarnationThatIsNotTheRecordedOne(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0")
	rig.settle()
	rig.recreatePod("web-0", "uid-web-0-again")
	rig.settle()
	window, ctx := rig.window()

	_, err := rig.hub.Watch(ctx, window, WatchRequest{Changes: rig.rootOf("web-0", false), Notify: true, Load: "stale"}, DetailTrimmed)
	require.Error(t, err)
	assert.Equal(t, "NOT_FOUND", codeOf(err))
	require.EqualError(t, err, rig.hub.Words(ctx, OperationWatch, graphhistory.ErrNotFound).Error(), "in the words of a resource that was never recorded")
	assert.Zero(t, rig.hub.watches.listening.Load(), "and it holds no place")
	require.NoError(t, rig.hub.watches.invariants())

	current := rig.rootOf("web-0", false)
	again := "uid-web-0-again"
	current.Root.Target.Reference.Incarnation = &again
	unnamed := rig.rootOf("web-0", false)
	unnamed.Root.Target.Reference.Incarnation = nil
	for _, changes := range []*WatchChanges{current, unnamed, rig.rootOf("ghost", false)} {
		rig.watchRoot(window, ctx, changes)
	}
	assert.EqualValues(t, 3, rig.hub.watches.listening.Load())
	require.NoError(t, rig.hub.watches.invariants())
}

func (r *watchRig) recreatePod(name, incarnation string) {
	r.t.Helper()
	r.ref.Pass()
	require.NoError(r.t, r.ref.Update(r.pods(), []graphhistory.Upsert{upsertOf(namespaceDefault, name, "9", incarnation)}, nil))
}
