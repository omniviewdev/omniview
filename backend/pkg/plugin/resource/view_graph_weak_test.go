package resource

import (
	"context"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/links"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// weakLinkRig is the arm over a connection whose pod refers to a value that a gadget holds. The gadgets are not recorded and the rule over the value is weak: the link is made by the
// live key index alone, so it opens and closes with no commit of the history.
type weakLinkRig struct {
	*graphArmRig

	host    hostWindowRealm
	index   *links.Index
	gadgets graphextract.KeySource
	source  *ingestSource
	// noise numbers the changes of the index that move no link.
	noise int
}

// addUnrecordedGadgets adds to the catalog a type that has no identity that outlives the connection, so the host records none of it.
func addUnrecordedGadgets(t *testing.T, ingest *GraphIngest) {
	t.Helper()
	ingest.ctrl.pluginsMu.RLock()
	provider, ok := ingest.ctrl.plugins["p1"].provider.(*ingestProvider)
	ingest.ctrl.pluginsMu.RUnlock()
	require.True(t, ok)
	original := provider.CatalogFunc
	provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog, err := original(ctx, request)
		if err != nil {
			return catalog, err
		}
		gadgets := catalog.Types[0]
		gadgets.Type, gadgets.DisplayName, gadgets.Environment = "gadgets", "gadgets", nil
		catalog.Types = append(catalog.Types, gadgets)
		return catalog, nil
	})
}

func newWeakLinkRig(t *testing.T) *weakLinkRig {
	t.Helper()
	return newGadgetRig(t, link.Weak, false)
}

// newGadgetRig is newWeakLinkRig with the rule of the strength the test says, and with gadgets that have no source of updates when it says they are polled.
func newGadgetRig(t *testing.T, strength link.Strength, polled bool) *weakLinkRig {
	t.Helper()
	host := newHostWindowRealm()
	gadgets := func(ingest *GraphIngest) { addUnrecordedGadgets(t, ingest) }
	rig := &weakLinkRig{graphArmRig: newGraphArmRigSetup(t, &host, gadgets), host: host, index: links.New(links.DefaultLimits())}
	t.Cleanup(rig.index.Close)
	rig.ingest.SetLinks(rig.index)
	rig.ingest.ruleSet.set(ingestConnectionKey{pluginID: "p1", connection: "busy"}, &keyContribution{
		plugin: "p1", kinds: []keyKind{{name: link.KindAWSVPCID, cardinality: link.Exclusive, strength: strength}},
		references: []keyReference{{kind: link.KindAWSVPCID, relationship: "uses"}}, holders: nil,
	})
	require.NoError(t, rig.history.SetKeyLinkRules(t.Context(), rig.ingest.ruleSet.rules()))

	rig.source = rig.followGadgets(t, "busy", polled)
	rig.gadgets = rig.source.keySource()

	pods := graphextract.KeySource{Plugin: "p1", Connection: "busy", Type: "pods", Session: 1, Polled: false}
	rig.index.Follow(pods)
	for _, listed := range []graphextract.KeySource{pods, rig.gadgets} {
		rig.index.Begin(listed, "")
	}
	rig.index.Part(pods, "", []graphextract.KeyMember{{Scope: "", Name: "pod-busy", Keys: []graphhistory.Key{{Kind: link.KindAWSVPCID, Value: "vpc-1", Relationship: "uses"}}}})
	rig.index.End(pods, "", true, time.Unix(1, 0))
	rig.index.End(rig.gadgets, "", true, time.Unix(1, 0))
	return rig
}

// followGadgets gives a connection a source of gadgets that are followed for their keys alone, which the test drives.
func (r *weakLinkRig) followGadgets(t *testing.T, connection string, polled bool) *ingestSource {
	t.Helper()
	held := r.ingest.connection("p1", connection)
	require.NotNil(t, held)
	source := newIngestSource(held, ingestType{
		typ: "gadgets", polled: polled, keysOnly: true, keys: ingestKeys{owner: "p1", fields: []link.KeyField{{Kind: link.KindAWSVPCID, Path: "spec.groups"}}},
	}, "", "r1", nil)
	source.listing.Store(false)
	source.watching.Lock()
	source.observed.following, source.observed.units = true, []string{""}
	source.watching.Unlock()
	held.mu.Lock()
	held.sources["gadgets"] = source
	held.mu.Unlock()
	source.followFeed()
	t.Cleanup(func() {
		held.mu.Lock()
		delete(held.sources, "gadgets")
		held.mu.Unlock()
		source.cancel()
	})
	return source
}

// followQuiet has the keys of the recorded pods of the connection quiet followed, by a source with no updates: how far they are known is said in the coverage of a walk and in no change of
// the history.
func (r *weakLinkRig) followQuiet(t *testing.T) graphextract.KeySource {
	t.Helper()
	held := r.ingest.connection("p1", "quiet")
	require.NotNil(t, held)
	synctest.Wait()
	held.mu.Lock()
	pods := held.sources["pods"]
	held.mu.Unlock()
	require.NotNil(t, pods)
	pods.session, pods.typ.polled = 1, true
	pods.typ.keys = ingestKeys{owner: "p1", fields: []link.KeyField{{Kind: link.KindAWSVPCID, Path: "spec.vpc"}}}
	quiet := pods.keySource()
	r.index.Follow(quiet)
	r.index.Begin(quiet, "")
	r.index.End(quiet, "", true, time.Unix(1, 0))
	return quiet
}

// unrelated changes a key of the connection busy that moves no link, which tells the watches that read the connection.
func (r *weakLinkRig) unrelated() {
	r.noise++
	pods := graphextract.KeySource{Plugin: "p1", Connection: "busy", Type: "pods", Session: 1, Polled: false}
	r.index.Update(pods, "", []graphextract.KeyMember{{Scope: "", Name: "pod-other-" + strconv.Itoa(r.noise), Keys: []graphhistory.Key{{Kind: link.KindAWSVPCID, Value: "vpc-other", Relationship: ""}}}}, nil)
}

// changesAll is the binding of the Graph page's feed with the probable links chosen.
func (r *weakLinkRig) changesAll() string {
	return graphBindingText("changes", map[string]any{"target": r.podTarget("busy"), "up": 1, "down": 1, "links": "all", "from": "1"})
}

// builtAgain says that the events end in a view built again: a reset, then an answer that opens another generation than the one before.
func builtAgain(t *testing.T, before viewdata.Event, told []viewdata.Event) {
	t.Helper()
	require.Equal(t, []string{viewdata.KindReset, viewdata.KindAnswer}, kindsOf(told))
	assert.NotEqual(t, before.ViewGeneration, told[1].ViewGeneration)
	assert.Equal(t, "1", told[1].Sequence)
}

// open and close move the link in the live index, and nowhere else.
func (r *weakLinkRig) openLink() {
	r.index.Update(r.gadgets, "", []graphextract.KeyMember{{Scope: "", Name: "gadget-held", Keys: []graphhistory.Key{{Kind: link.KindAWSVPCID, Value: "vpc-1", Relationship: ""}}}}, nil)
}

func (r *weakLinkRig) closeLink() {
	r.index.Update(r.gadgets, "", nil, []graphextract.KeyGone{{Scope: "", Name: "gadget-held"}})
}

// settleLinks is settle for a change of the index that follows another: the hub holds the marks of an entry for a second after the last it published.
func (r *weakLinkRig) settleLinks() {
	synctest.Wait()
	r.clock.advance(time.Second)
	synctest.Wait()
	r.settle()
}

func TestAnAllNeighbourhoodBindingIsToldOfAWeakLinkThatOnlyTheLiveIndexOpensAndCloses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newWeakLinkRig(t)
		reader := rig.hostReader(rig.host)
		request := map[string]any{"target": rig.podTarget("busy"), "up": 1, "down": 1, "links": "all"}
		opened := rig.open(reader, graphBindingText("neighbourhood", request))
		require.NotContains(t, viewAnswerOf(t, lastTold(reader, opened)), "gadget-held")

		rig.openLink()
		rig.settle()
		assert.Contains(t, viewAnswerOf(t, lastTold(reader, opened)), "gadget-held", "the link that the index opened is told with no read asked for")

		rig.closeLink()
		rig.settleLinks()
		assert.NotContains(t, viewAnswerOf(t, lastTold(reader, opened)), "gadget-held", "and so is its closing")

		// The signal ends with the binding.
		rig.arm.RetireOwner(reader.owner)
		synctest.Wait()
		told := len(reader.window.told(opened.ViewID))
		rig.openLink()
		rig.settle()
		assert.Len(t, reader.window.told(opened.ViewID), told)
		assert.Empty(t, rig.upstreamsOf(reader))
	})
}

// The Graph page draws the neighbourhood it read and follows it by the changes around its resource. Those hold no link of the index, so the binding is told again when the links of the
// neighbourhood are others, and the page reads the graph.
// What only the walk says (how far the index knows the pods of another connection) is told to a reader that may read that connection when it is handed the event, and to no other.
func TestASignalThatOnlyTheWalkCarriesIsHeldToItsConnectionsAtHandOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newWeakLinkRig(t)
		quiet := rig.followQuiet(t)
		reader := rig.hostReader(rig.host)
		opened := rig.open(reader, rig.changesAll())
		rig.settle()
		before := len(reader.window.told(opened.ViewID))

		rig.index.FailPoll(quiet)
		synctest.Wait()
		gate := &graphBudgetGate{Delivery: rig.delivery, entered: make(chan struct{}), resume: make(chan struct{})}
		rig.arm.delivery = gate
		rig.unrelated()
		rig.settleLinks()
		<-gate.entered
		rig.refuseConnectionTo(reader.owner, "quiet")
		close(gate.resume)
		synctest.Wait()
		for _, event := range reader.window.told(opened.ViewID)[before:] {
			assert.Nil(t, event.Graph, "nothing is handed to a reader that lost the connection")
			assert.NotEqual(t, viewdata.KindReset, event.Kind)
		}
	})
}

func TestASignalThatOnlyTheWalkCarriesIsHeldToItsConnectionsAtAPullRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newWeakLinkRig(t)
		quiet := rig.followQuiet(t)
		reader := rig.hostReader(rig.host)
		rig.windows.windows[reader.owner] = &watchPage{watchWindow: newWatchWindow(11), client: "page"}
		opened := rig.open(reader, rig.changesAll())
		rig.settle()
		pull := func(cursor string) viewdata.Batch {
			return rig.delivery.Pull(reader.owner, []string{opened.ViewID}, map[string]string{opened.ViewID: cursor})
		}
		first := pull(opened.PullCursor)
		require.Equal(t, []string{viewdata.KindAnswer}, kindsOf(first.Events))

		rig.index.FailPoll(quiet)
		rig.unrelated()
		rig.settleLinks()
		cursor := first.Cursors[opened.ViewID]
		offered := pull(cursor)
		require.NotContains(t, viewAnswerOf(t, first.Events[0]), `"connection":"quiet"`, "what the walk says of the far connection is in no answer")
		require.Contains(t, kindsOf(offered.Events), viewdata.KindAnswer, "the walk's signal is offered while the reader may read the connection")

		rig.refuseConnectionTo(reader.owner, "quiet")
		for _, event := range pull(cursor).Events {
			assert.Nil(t, event.Graph, "a retry of the same cursor must not replay it")
			assert.NotEqual(t, viewdata.KindReset, event.Kind)
		}
	})
}

// A stub is told to a window of the host alone, and a change of one is no signal of the index: the resource behind it may be one that the reader is not to hear of. A read that the reader
// asks for itself compares the stubs that it may be drawn.
func TestAChangeOfAStubAloneIsToldToAReadTheReaderAsksForAndToNoOther(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newWeakLinkRig(t)
		rig.updateLinkedPod("busy", "linked")
		rig.updateLinkedPod("quiet", "linked")
		own, other := rig.hostReader(rig.host), rig.reader(12)
		rig.refuseConnectionTo(own.owner, "quiet")
		rig.refuseConnectionTo(other.owner, "quiet")
		drawn := rig.open(own, graphBindingText("neighbourhood", map[string]any{"target": rig.podTarget("busy"), "up": 1, "down": 1, "links": "all"}))
		require.Contains(t, viewAnswerOf(t, lastTold(own, drawn)), `"stub"`, "the neighbourhood the reader draws has the stub")
		require.NoError(t, rig.arm.Close(own.ctx, drawn.ViewID))
		binding := rig.changesAll()
		mine, theirs := rig.open(own, binding), rig.open(other, binding)
		rig.settle()
		told := func() (int, int) {
			return len(own.window.told(mine.ViewID)), len(other.window.told(theirs.ViewID))
		}
		ownBefore, otherBefore := told()
		same := func(why string) {
			ownNow, otherNow := told()
			assert.Equal(t, ownBefore, ownNow, why)
			assert.Equal(t, otherBefore, otherNow, why)
		}

		// The far pod loses its key: the stub is gone, and nothing that a reader may read changed.
		rig.dropKeys()
		rig.settleLinks()
		same("a change of a connection the readers are refused is no event")
		rig.unrelated()
		rig.settleLinks()
		same("a nudge of another change tells nothing of the stub")

		require.NoError(t, rig.arm.Refresh(own.ctx, mine.ViewID))
		require.NoError(t, rig.arm.Refresh(other.ctx, theirs.ViewID))
		synctest.Wait()
		ownNow, otherNow := told()
		assert.Greater(t, ownNow, ownBefore, "a read the reader asks for is compared with the stubs it may be drawn")
		assert.Equal(t, otherBefore, otherNow, "and a window that is drawn none is told nothing")

		// The stub is back, and the reader loses its access before it is handed what its own read found.
		rig.updateLinkedPod("quiet", "back")
		time.Sleep(graphRefreshInterval)
		gate := &graphBudgetGate{Delivery: rig.delivery, entered: make(chan struct{}), resume: make(chan struct{})}
		rig.arm.delivery = gate
		require.NoError(t, rig.arm.Refresh(own.ctx, mine.ViewID))
		<-gate.entered
		rig.refuseConnectionTo(own.owner, "busy")
		close(gate.resume)
		synctest.Wait()
		for _, event := range own.window.told(mine.ViewID)[ownNow:] {
			assert.Nil(t, event.Graph, "a reader whose access was taken back is told nothing of the stub")
			assert.NotEqual(t, viewdata.KindReset, event.Kind)
		}
	})
}

// dropKeys records the pod of the connection quiet with no key, which ends the link the history made to it.
func (r *weakLinkRig) dropKeys() {
	var pod graphhistory.Upsert
	pod.Name, pod.Incarnation, pod.Labels = "pod-quiet", "uid-quiet", map[string]string{"revision": "dropped"}
	r.history.Advance(time.Minute)
	population := graphhistory.Population{Environment: r.sink.named("quiet"), Type: "pods", Scope: ""}
	require.NoError(r.t, r.history.Update(population, []graphhistory.Upsert{pod}, nil))
	require.True(r.t, r.history.Drain(time.Minute))
}

// A walk that cannot be read says so and no more: the answer the reader holds is not told again as another, and what it holds is compared with as it was when the walk is read again.
func TestAWalkThatFailsTellsNoAnswerAndTheNextOneIsNoOtherLink(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newWeakLinkRig(t)
		rig.openLink()
		reader := rig.hostReader(rig.host)
		opened := rig.open(reader, rig.changesAll())
		rig.settle()
		before := len(reader.window.told(opened.ViewID))

		// The authority of the route changes while the walk waits at the boundary, so that the walk fails and the read before it did not.
		release := rig.hold(graphquery.OperationNeighbourhood)
		rig.unrelated()
		rig.settleLinks()
		rig.mu.Lock()
		rig.invalid = resourcev2.NewError("RESET_REQUIRED", "The authority of the route changed.")
		rig.mu.Unlock()
		release()
		synctest.Wait()
		failed := reader.window.told(opened.ViewID)[before:]
		require.Equal(t, []string{viewdata.KindStatus}, kindsOf(failed), "a failure tells a state, and no answer")
		assert.NotEqual(t, viewdata.PhaseDenied, failed[0].State.Phase)
		assert.NotEqual(t, viewdata.PhaseReady, failed[0].State.Phase)

		rig.mu.Lock()
		rig.invalid = nil
		rig.mu.Unlock()
		rig.unrelated()
		rig.settleLinks()
		recovered := reader.window.told(opened.ViewID)[before+1:]
		require.Equal(t, []string{viewdata.KindAnswer}, kindsOf(recovered), "after a failure the next answer is told, and the view is not built again")
		assert.Equal(t, failed[0].ViewGeneration, recovered[0].ViewGeneration)
	})
}

// The walk the arm makes beside a feed, to name the far connections in its watch, is no read a person makes: it asks no polled type to be listed again. Only a neighbourhood the person
// reads does.
func TestTheWalkBesideAChangesBindingAsksNoPolledTypeToListAgain(t *testing.T) {
	for _, mode := range []string{"strong", "all"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newGadgetRig(t, link.Strong, true)
				rig.openLink()
				reader := rig.hostReader(rig.host)
				opened := rig.open(reader, graphBindingText("changes", map[string]any{"target": rig.podTarget("busy"), "up": 1, "down": 1, "links": mode, "from": "1"}))
				rig.settle()
				require.NotEmpty(t, reader.window.told(opened.ViewID))
				assert.Empty(t, rig.source.relist, "the walk asked for the gadgets to be listed again")
			})
		})
	}
}

func TestAnAllChangesBindingIsToldAgainWhenTheLinksOfTheIndexAroundItsResourceAreOthers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newWeakLinkRig(t)
		reader := rig.hostReader(rig.host)
		opened := rig.open(reader, rig.changesAll())
		rig.settle()
		told := func() []viewdata.Event { return reader.window.told(opened.ViewID) }
		before := len(told())

		rig.openLink()
		rig.settle()
		require.Greater(t, len(told()), before, "the link that the index opened is told")
		// The answer says what it said, so a reader keeps what it holds unless the view is built again.
		builtAgain(t, told()[before-1], told()[before:])
		after := len(told())

		rig.index.Update(rig.gadgets, "", []graphextract.KeyMember{{Scope: "", Name: "gadget-other", Keys: []graphhistory.Key{{Kind: link.KindAWSVPCID, Value: "vpc-2", Relationship: ""}}}}, nil)
		rig.settleLinks()
		assert.Len(t, told(), after, "a change of the index that moves no link of the resource is told to nobody")

		rig.closeLink()
		rig.settleLinks()
		require.Greater(t, len(told()), after, "and so is its closing")
		builtAgain(t, told()[after-1], told()[after:])

		rig.arm.RetireOwner(reader.owner)
		synctest.Wait()
		assert.Empty(t, rig.upstreamsOf(reader))
	})
}
