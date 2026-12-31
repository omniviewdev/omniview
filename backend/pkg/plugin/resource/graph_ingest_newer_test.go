package resource

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A connection's list is as old as the moment its plugin took it, and it is written when it is whole. What another connection to the same cluster told the history since stays as
// that one told it: the older list neither ends what it lacks, brings back what went, nor writes over what changed.

// slowPod is a pod as a plugin lists or reports it, with the incarnation and the app a test names.
type slowPod struct{ name, incarnation, app string }

func (p slowPod) of(open scriptedSourceOpen) resourcev2.SourceObservation {
	return ingestObservation(open, p.name, p.incarnation, ingestNodeName("node-1"), map[string]string{"app": p.app})
}

func firstPod() slowPod  { return slowPod{name: "pod-1", incarnation: "uid-1", app: "web"} }
func secondPod() slowPod { return slowPod{name: "pod-2", incarnation: "uid-2", app: "web"} }

// lists connects a connection whose plugin has listed these pods and not yet said that its list ends, which the returned call says.
func (r *sharing) lists(t *testing.T, connection string, pods ...slowPod) func() {
	t.Helper()
	r.ingest.connectionReady("p1", connection)
	nodes, open := r.session(t, connection, "nodes"), r.session(t, connection, "pods")
	r.nodes[connection], r.pods[connection] = nodes, open
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted)
	observations := make([]resourcev2.SourceObservation, 0, len(pods))
	for _, pod := range pods {
		observations = append(observations, pod.of(open))
	}
	sourceSend(open.stream, resourcev2.SourceFrame{Begin: &resourcev2.SourceBegin{Mode: open.request.Mode}})
	sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: observations}})
	synctest.Wait()
	return func() {
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
	}
}

// reports has a connection's plugin tell that these pods changed, and returns when the history has been given it.
func (r *sharing) reports(connection string, pods ...slowPod) {
	observations := make([]resourcev2.SourceObservation, 0, len(pods))
	for _, pod := range pods {
		observations = append(observations, pod.of(r.pods[connection]))
	}
	ingestChanged(r.pods[connection], observations...)
	synctest.Wait()
}

// removes has a connection's plugin tell that a pod went.
func (r *sharing) removes(connection string, pod slowPod) {
	reference := sourceTestRecord(r.pods[connection].request.Target, pod.name, pod.incarnation).Reference
	sourceSend(r.pods[connection].stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeRemove, Reference: &reference}}}})
	synctest.Wait()
}

// told are the states of a pod that the history was given, in order, one for each that differs from the one before: the app it has, or "gone".
func (r *sharing) told(name string) []string {
	history := podStates{name: name}
	for _, frame := range r.history.sink.all() {
		if frame.population.Type == "pods" {
			history.take(frame)
		}
	}
	return history.states
}

// podStates is what the frames of the history say of one pod: listed says whether the open listing has named it.
type podStates struct {
	name            string
	states          []string
	listing, listed bool
}

func (p *podStates) say(state string) {
	if len(p.states) == 0 && state == "gone" {
		return
	}
	if len(p.states) == 0 || p.states[len(p.states)-1] != state {
		p.states = append(p.states, state)
	}
}

func (p *podStates) take(frame ingestFrame) {
	switch frame.kind {
	case "begin":
		p.listing, p.listed = true, false
	case "part", "update":
		p.wrote(frame)
	case "end":
		if p.listing && frame.complete && !p.listed {
			p.say("gone")
		}
		p.listing = false
	case "reset":
		p.listing = false
	}
}

func (p *podStates) wrote(frame ingestFrame) {
	for _, upsert := range frame.upserts {
		if upsert.Name == p.name {
			p.listed = true
			p.say(upsert.Labels["app"])
		}
	}
	for _, remove := range frame.removes {
		if remove.Name == p.name {
			p.say("gone")
		}
	}
}

func TestAnOlderListDoesNotEndWhatAnotherConnectionCreatedSince(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSharing(t)
		rig.lists(t, "conn-1", firstPod())()
		ends := rig.lists(t, "conn-2", firstPod())
		rig.reports("conn-1", secondPod())

		ends()

		assert.Equal(t, []string{"web"}, rig.told("pod-2"), "it is there, and was never gone")
		assert.True(t, rig.sourceOf(t, "conn-2", "pods").following())
		// The connection that listed without it hears of it, and of its end, as of any other.
		rig.reports("conn-2", secondPod())
		rig.removes("conn-2", secondPod())
		assert.Equal(t, []string{"web", "gone"}, rig.told("pod-2"))
	})
}

func TestAnOlderListDoesNotBringBackWhatAnotherConnectionSawGo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSharing(t)
		rig.lists(t, "conn-1", firstPod(), secondPod())()
		ends := rig.lists(t, "conn-2", firstPod(), secondPod())
		rig.removes("conn-1", secondPod())

		ends()

		assert.Equal(t, []string{"web", "gone"}, rig.told("pod-2"))
		// Its own word that it went comes later, and says nothing new.
		rig.removes("conn-2", secondPod())
		assert.Equal(t, []string{"web", "gone"}, rig.told("pod-2"))
	})
}

// An object of the same name that is not the one that went is another one: the list that names it is heeded.
func TestAnOlderListKeepsAnotherObjectOfTheNameThatWent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSharing(t)
		rig.lists(t, "conn-1", secondPod())()
		ends := rig.lists(t, "conn-2", slowPod{name: "pod-2", incarnation: "uid-again", app: "again"})
		rig.removes("conn-1", secondPod())

		ends()

		assert.Equal(t, []string{"web", "gone", "again"}, rig.told("pod-2"))
	})
}

func TestAnOlderListDoesNotWriteOverWhatAnotherConnectionSawChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSharing(t)
		rig.lists(t, "conn-1", firstPod())()
		ends := rig.lists(t, "conn-2", firstPod())
		changed := slowPod{name: "pod-1", incarnation: "uid-1", app: "api"}
		rig.reports("conn-1", changed)

		ends()

		assert.Equal(t, []string{"web", "api"}, rig.told("pod-1"))
		rig.reports("conn-2", changed)
		assert.Equal(t, []string{"web", "api"}, rig.told("pod-1"))
	})
}

// Two connections that connect together: the list written first names what the one written after it was taken too early to hold.
func TestAnOlderListDoesNotEndWhatTheListWrittenBeforeItNamed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSharing(t)
		older := rig.lists(t, "conn-1", firstPod())
		newer := rig.lists(t, "conn-2", firstPod(), secondPod())

		newer()
		older()

		assert.Equal(t, []string{"web"}, rig.told("pod-2"))
		require.Len(t, rig.history.sink.of("end", "pods"), 2)
		assert.True(t, rig.sourceOf(t, "conn-1", "pods").following())
	})
}

// What was told before a connection began to list is part of what its list was taken after: the list is what there is.
func TestAListIsHeededOverWhatWasToldBeforeItBegan(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSharing(t)
		rig.lists(t, "conn-1", firstPod(), secondPod())()

		rig.lists(t, "conn-2", firstPod())()

		assert.Equal(t, []string{"web", "gone"}, rig.told("pod-2"), "a list that is whole ends what it lacks")
	})
}

// A plugin may list a session again from the start: its new list is older than what another connection told while it took it.
func TestASessionThatListsAgainDoesNotEndWhatAnotherConnectionCreatedMeanwhile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSharing(t)
		rig.lists(t, "conn-1", firstPod())()
		rig.lists(t, "conn-2", firstPod())()
		sourceSend(rig.pods["conn-2"].stream, resourcev2.SourceFrame{Reset: &resourcev2.SourceReset{Reason: resourcev2.SourceResetContinuityLost}})
		synctest.Wait()
		rig.clock.fire()
		time.Sleep(time.Minute)
		synctest.Wait()
		open := rig.session(t, "conn-2", "pods")
		rig.pods["conn-2"] = open
		sourceSend(open.stream, resourcev2.SourceFrame{Begin: &resourcev2.SourceBegin{Mode: open.request.Mode}})
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{firstPod().of(open)}}})
		synctest.Wait()
		rig.reports("conn-1", secondPod())

		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()

		require.True(t, rig.sourceOf(t, "conn-2", "pods").following())
		require.Len(t, rig.history.sink.of("end", "pods"), 3, "the second connection listed again")
		assert.Equal(t, []string{"web"}, rig.told("pod-2"))
	})
}

// A connection that has to list again, because the history asked, heeds what the others told while it waited.
func TestAListAskedForAgainHeedsWhatOthersToldWhileItWaited(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSharing(t)
		rig.lists(t, "conn-1", firstPod())()
		rig.lists(t, "conn-2", firstPod())()
		source := rig.sourceOf(t, "conn-2", "pods")
		rig.history.sink.failNext("update", graphhistory.ErrRelist)
		rig.reports("conn-2", slowPod{name: "pod-9", incarnation: "uid-9", app: "web"})
		require.True(t, source.retrying.Load(), "the second waits to list again")
		rig.reports("conn-1", secondPod())

		rig.clock.fire()
		synctest.Wait()

		require.True(t, source.following())
		assert.Equal(t, []string{"web"}, rig.told("pod-2"))
	})
}
