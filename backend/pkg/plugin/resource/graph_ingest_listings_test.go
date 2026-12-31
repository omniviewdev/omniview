package resource

import (
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The history has one listing run of a population: a listing that begins while another of the same population is open takes the run over, and the end of the first then records as
// gone what the second has not named yet. Connections to one cluster write the same populations, so one listing of a type is written at a time.

// listings is what the frames of the history say of the listings of a type.
type listings struct {
	begun, whole int
	// overlapped counts the listings of a population that began while another of it was open, and gone what the end of a listing closed although it is there.
	overlapped, gone int
}

func listingsOf(frames []ingestFrame, typ string) listings {
	history := listingRuns{open: make(map[graphhistory.Population]map[string]bool), live: make(map[graphhistory.Population]map[string]bool)}
	for _, frame := range frames {
		if frame.population.Type == typ {
			history.take(frame)
		}
	}
	return history.seen
}

// listingRuns is what the history holds of the listings it is given: the names of the open one of each population, and the resources it holds as there.
type listingRuns struct {
	seen listings
	open map[graphhistory.Population]map[string]bool
	live map[graphhistory.Population]map[string]bool
}

func (h *listingRuns) take(frame ingestFrame) {
	population := frame.population
	named := h.open[population]
	switch frame.kind {
	case "begin":
		if named != nil {
			h.seen.overlapped++
		}
		h.seen.begun++
		h.open[population] = make(map[string]bool)
	case "part", "update":
		// The history refuses a part and an end of a listing that a reset closed, so they open and close nothing.
		if frame.kind == "part" && named == nil {
			return
		}
		if h.live[population] == nil {
			h.live[population] = make(map[string]bool)
		}
		for _, upsert := range frame.upserts {
			h.live[population][upsert.Name] = true
			if named != nil {
				named[upsert.Name] = true
			}
		}
	case "end":
		if frame.complete && named != nil {
			h.close(population, named)
		}
		delete(h.open, population)
	case "reset":
		delete(h.open, population)
	}
}

// close counts what the end of a whole listing records as gone.
func (h *listingRuns) close(population graphhistory.Population, named map[string]bool) {
	h.seen.whole++
	for name := range h.live[population] {
		if !named[name] {
			h.seen.gone++
		}
	}
}

// holdPart holds the next part of pods that a source gives the history, until release is called: that source's listing is open for as long.
func holdPart(t *testing.T, rig *sharing) func() {
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	// A test that fails before it releases must not leave the bubble with a source that is held.
	t.Cleanup(release)
	var taken atomic.Bool
	rig.history.sink.mu.Lock()
	rig.history.sink.during = func(frame ingestFrame) {
		if frame.kind == "part" && frame.population.Type == "pods" && taken.CompareAndSwap(false, true) {
			<-gate
		}
	}
	rig.history.sink.mu.Unlock()
	return release
}

// connects connects a connection whose plugin lists these pods, and does not wait for the history to have them.
func (r *sharing) connects(t *testing.T, connection string, pods ...string) {
	t.Helper()
	r.ingest.connectionReady("p1", connection)
	r.nodes[connection], r.pods[connection] = r.session(t, connection, "nodes"), r.session(t, connection, "pods")
	ingestSnapshot(r.nodes[connection], resourcev2.EnumerationExhausted)
	observations := make([]resourcev2.SourceObservation, 0, len(pods))
	for _, name := range pods {
		observations = append(observations, ingestObservation(r.pods[connection], name, "uid-"+name, ingestNodeName("node-1"), nil))
	}
	ingestSnapshot(r.pods[connection], resourcev2.EnumerationExhausted, observations...)
}

func (r *sharing) listingsOfPods() listings { return listingsOf(r.history.sink.all(), "pods") }

// fromTheSecondListing are the frames of pods from the begin of the second listing on, which is the listing of the connection that waited. Nothing of the first belongs among
// them: a reset would end the coverage that the second holds, and an end would end its run. Whether the first resets before that begin is for the scheduler: it gives up its
// turn and then resets, and the second takes the turn before that reset, which keeps the population covered, or after it.
func (r *sharing) fromTheSecondListing() []string {
	var frames []string
	begins := 0
	for _, frame := range r.history.sink.all() {
		if frame.population.Type != "pods" {
			continue
		}
		if frame.kind == "begin" {
			begins++
		}
		switch {
		case begins < 2:
		case frame.kind == "end" && !frame.complete:
			frames = append(frames, "partial end")
		default:
			frames = append(frames, frame.kind)
		}
	}
	return frames
}

func TestConnectionsThatListAtOnceWriteOneListingAtATime(t *testing.T) {
	for name, connections := range map[string][]string{
		"two": {"conn-1", "conn-2"}, "three": {"conn-1", "conn-2", "conn-3"}, "five": {"conn-1", "conn-2", "conn-3", "conn-4", "conn-5"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newSharing(t)
				release := holdPart(t, rig)
				for _, connection := range connections {
					rig.connects(t, connection, "pod-1", "pod-2")
				}
				synctest.Wait()

				assert.Equal(t, 1, rig.listingsOfPods().begun, "the others wait for the listing that is being written")
				release()
				synctest.Wait()

				assert.Equal(t, listings{begun: len(connections), whole: len(connections), overlapped: 0, gone: 0}, rig.listingsOfPods())
				for _, connection := range connections {
					assert.True(t, rig.sourceOf(t, connection, "pods").following(), connection)
				}
			})
		})
	}
}

// A plugin that stops in the middle of its list has nothing to give the history, which is written from a list that the host holds whole: the others do not wait for it.
func TestAConnectionWhosePluginHangsInItsListKeepsNoOtherWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSharing(t)
		rig.ingest.connectionReady("p1", "conn-1")
		nodes, hung := rig.session(t, "conn-1", "nodes"), rig.session(t, "conn-1", "pods")
		ingestSnapshot(nodes, resourcev2.EnumerationExhausted)
		sourceSend(hung.stream, resourcev2.SourceFrame{Begin: &resourcev2.SourceBegin{Mode: hung.request.Mode}})
		sourceSend(hung.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{
			ingestObservation(hung, "pod-1", "uid-pod-1", ingestNodeName("node-1"), nil),
		}}})
		synctest.Wait()

		rig.connects(t, "conn-2", "pod-1")
		synctest.Wait()

		assert.Equal(t, listings{begun: 1, whole: 1, overlapped: 0, gone: 0}, rig.listingsOfPods())
		assert.True(t, rig.sourceOf(t, "conn-2", "pods").following())
		sourceSend(hung.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		assert.Equal(t, listings{begun: 2, whole: 2, overlapped: 0, gone: 0}, rig.listingsOfPods())
	})
}

func TestAListingThatFailsGivesItsTurnToTheNextAndListsAfterIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSharing(t)
		release := holdPart(t, rig)
		rig.connects(t, "conn-1", "pod-1", "pod-2")
		synctest.Wait()
		rig.connects(t, "conn-2", "pod-1", "pod-2")
		synctest.Wait()
		require.Equal(t, 1, rig.listingsOfPods().begun)

		rig.history.sink.failNext("part", graphhistory.ErrRelist)
		release()
		synctest.Wait()

		// The one that failed tries again at the next word of its session, or when its delay is over, whichever comes first.
		rig.clock.fire()
		synctest.Wait()
		assert.Equal(t, []string{"begin", "part", "end", "begin", "part", "end"}, rig.fromTheSecondListing(), "the second listed, and the first again, each on its own")
		assert.Zero(t, rig.listingsOfPods().gone)
		assert.True(t, rig.sourceOf(t, "conn-1", "pods").following())
		assert.True(t, rig.sourceOf(t, "conn-2", "pods").following())
	})
}

func TestAConnectionThatLeavesInItsListingGivesItsTurnToTheNext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSharing(t)
		release := holdPart(t, rig)
		rig.connects(t, "conn-1", "pod-1", "pod-2")
		synctest.Wait()
		rig.connects(t, "conn-2", "pod-1", "pod-2")
		synctest.Wait()
		leaving := rig.sourceOf(t, "conn-1", "pods")

		rig.settings.silence("p1", "conn-1", true)
		rig.ingest.SettingsChanged()
		synctest.Wait()
		assert.Equal(t, 1, rig.listingsOfPods().begun, "the listing is open until the call that is under way returns")
		release()
		synctest.Wait()

		ended(t, leaving)
		assert.Equal(t, []string{"begin", "part", "end"}, rig.fromTheSecondListing())
		assert.Zero(t, rig.listingsOfPods().gone)
		assert.Len(t, rig.history.sink.of("end", "pods"), 1, "the one that left ends nothing")
		assert.True(t, rig.sourceOf(t, "conn-2", "pods").following())
	})
}

// The one that observed a type leaves while another writes its first listing of it: a reset now would have the history refuse the end of that listing.
func TestTheCoverageIsNotResetUnderAListingThatIsBeingWritten(t *testing.T) {
	for name, test := range map[string]struct {
		enumeration string
		resets      int
	}{
		"the listing is whole": {enumeration: resourcev2.EnumerationExhausted, resets: 0},
		"it lists only part":   {enumeration: resourcev2.EnumerationPartial, resets: 1},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newSharing(t)
				rig.connects(t, "conn-1", "pod-1")
				synctest.Wait()
				leaving := rig.sourceOf(t, "conn-1", "pods")
				release := holdPart(t, rig)
				rig.ingest.connectionReady("p1", "conn-2")
				nodes, pods := rig.session(t, "conn-2", "nodes"), rig.session(t, "conn-2", "pods")
				ingestSnapshot(nodes, resourcev2.EnumerationExhausted)
				ingestSnapshot(pods, test.enumeration, ingestObservation(pods, "pod-1", "uid-pod-1", ingestNodeName("node-1"), nil))
				synctest.Wait()

				rig.turnOff(t, "conn-1")
				ended(t, leaving)

				assert.Empty(t, rig.history.sink.of("reset", "pods"), "the listing of the second is open")
				release()
				synctest.Wait()
				assert.Len(t, rig.history.sink.of("reset", "pods"), test.resets)
				assert.Len(t, rig.history.sink.of("end", "pods"), 2)
				assert.Equal(t, 0, rig.listingsOfPods().gone)
			})
		})
	}
}

// A connection that waits for its turn and leaves takes nobody's turn with it.
func TestAConnectionThatLeavesWhileItWaitsWritesNoListing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSharing(t)
		release := holdPart(t, rig)
		rig.connects(t, "conn-1", "pod-1")
		synctest.Wait()
		rig.connects(t, "conn-2", "pod-1")
		rig.connects(t, "conn-3", "pod-1")
		synctest.Wait()

		rig.settings.silence("p1", "conn-2", true)
		rig.ingest.SettingsChanged()
		synctest.Wait()
		release()
		synctest.Wait()

		assert.Equal(t, listings{begun: 2, whole: 2, overlapped: 0, gone: 0}, rig.listingsOfPods())
		assert.True(t, rig.sourceOf(t, "conn-3", "pods").following())
	})
}

// The history asks every connection to list a population again at once.
func TestTheListingsTheHistoryAsksForAreWrittenOneAtATime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSharing(t)
		for _, connection := range []string{"conn-1", "conn-2", "conn-3"} {
			rig.connects(t, connection, "pod-1", "pod-2")
			synctest.Wait()
		}
		release := holdPart(t, rig)

		rig.history.sink.emit(graphhistory.Event{Kind: graphhistory.EventRelist, Population: graphhistory.Population{Environment: "env-1", Type: "pods", Scope: ""}, Relist: graphhistory.RelistStale, Err: nil})
		synctest.Wait()

		assert.Equal(t, 4, rig.listingsOfPods().begun)
		release()
		synctest.Wait()
		assert.Equal(t, listings{begun: 6, whole: 6, overlapped: 0, gone: 0}, rig.listingsOfPods())
	})
}

// Connections whose sessions list different scopes write some populations in common: the turn is of the type, so that none of them is written by two at once.
func TestConnectionsThatWriteSomeScopesInCommonTakeTurns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		selected := []string{"a", "b"}
		reach := newReachRig(t, resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: &selected}, {Dimension: "zone", Match: resourcev2.ScopeAny}}, "namespace", "zone")
		rig := &sharing{reachRig: reach, nodes: make(map[string]scriptedSourceOpen), pods: make(map[string]scriptedSourceOpen)}
		connects := func(connection string, namespaces ...string) {
			rig.ingest.connectionReady("p1", connection)
			nodes, pods := rig.session(t, connection, "nodes"), rig.session(t, connection, "pods")
			ingestSnapshot(nodes, resourcev2.EnumerationExhausted)
			observations := make([]resourcev2.SourceObservation, 0, len(namespaces))
			for _, namespace := range namespaces {
				pod := ingestObservation(pods, "pod-"+namespace, "uid-"+namespace, ingestNodeName("node-1"), nil)
				pod.Record.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: namespace}, {Dimension: "zone", Value: "z"}}
				observations = append(observations, pod)
			}
			ingestSnapshot(pods, resourcev2.EnumerationExhausted, observations...)
		}
		release := holdPart(t, rig)
		connects("conn-1", "a", "b")
		synctest.Wait()

		connects("conn-2", "b")
		synctest.Wait()

		begun := rig.listingsOfPods().begun
		release()
		synctest.Wait()
		all := rig.listingsOfPods()
		assert.Equal(t, 0, all.overlapped)
		assert.Less(t, begun, all.begun, "the second wrote nothing while the first listing was open")
		assert.True(t, rig.sourceOf(t, "conn-2", "pods").following())
	})
}
