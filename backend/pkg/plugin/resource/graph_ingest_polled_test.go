package resource

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A type with no source of updates is polled: listed when its connection connects, and listed again only when it is asked to.

// polledRig is a rig whose plugin has, besides its two types, a polled type that opts in to being recorded from its lists.
func polledRig(t *testing.T) *ingestRig {
	t.Helper()
	rig := newIngestRig(t, resourcev2.QueryScope{})
	rig.provider.polled = []string{"gadgets"}
	return rig
}

// polledSource is the source that follows the polled type of the connection.
func polledSource(t *testing.T, rig *ingestRig) *ingestSource {
	t.Helper()
	for _, source := range rig.ingest.connection("p1", "conn-1").running() {
		if source.typ.typ == "gadgets" {
			return source
		}
	}
	require.FailNow(t, "no source follows the polled type")
	return nil
}

// polledSnapshot is the list of a session that lists and ends: its boundary has no continuity, for there are no updates to follow it.
func polledSnapshot(open scriptedSourceOpen, enumeration string, observations ...resourcev2.SourceObservation) {
	sourceSend(open.stream, resourcev2.SourceFrame{Begin: &resourcev2.SourceBegin{Mode: open.request.Mode}})
	sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: observations}})
	sourceSend(open.stream, resourcev2.SourceFrame{SnapshotEnd: &resourcev2.SourceSnapshotEnd{
		Coverage: resourcev2.SourceCoverage{Enumeration: enumeration, Consistency: resourcev2.ConsistencyBestEffort}, Continuity: resourcev2.ContinuityNotApplicable,
	}})
}

// frameKinds lists the kinds of the frames the history was given for a type, in order.
func frameKinds(sink *ingestSink, typ string) []string {
	var kinds []string
	for _, frame := range sink.all() {
		if frame.population.Type == typ {
			kinds = append(kinds, frame.kind)
		}
	}
	return kinds
}

func TestPolledTypeIsListedOnceWhenItsConnectionConnectsAndRecordedFromTheList(t *testing.T) {
	rig := polledRig(t)

	rig.ingest.connectionReady("p1", "conn-1")
	gadgets := rig.open(t, "gadgets")
	require.Equal(t, resourcev2.SourceModeSnapshot, gadgets.request.Mode, "a type with no source of updates is listed, and is asked for no updates")
	polledSnapshot(gadgets, resourcev2.EnumerationExhausted,
		ingestObservation(gadgets, "g-1", "", map[string]resourcev2.Value{}, map[string]string{"app": "a"}),
		ingestObservation(gadgets, "g-2", "", map[string]resourcev2.Value{}, map[string]string{"app": "b"}))
	rig.waitFrames(t, "the list is written and the gap after it opened", func(sink *ingestSink) bool { return len(sink.of("reset", "gadgets")) == 1 })

	assert.Equal(t, []string{"begin", "part", "end", "reset"}, frameKinds(rig.sink, "gadgets"), "a list is a snapshot that ends, and the time after it is a gap")
	assert.Len(t, rig.sink.of("part", "gadgets")[0].upserts, 2)
	assert.True(t, rig.sink.of("end", "gadgets")[0].complete, "a list that the plugin said was exhaustive is complete")
	assert.Equal(t, graphhistory.ResetStopped, rig.sink.of("reset", "gadgets")[0].reason)
	assert.Empty(t, rig.sink.violations())
	assert.False(t, polledSource(t, rig).retrying.Load())
}

func TestPolledTypeIsListedAgainOnlyWhenAskedAndEachListIsWhole(t *testing.T) {
	rig := polledRig(t)
	rig.ingest.connectionReady("p1", "conn-1")
	first := rig.open(t, "gadgets")
	polledSnapshot(first, resourcev2.EnumerationExhausted,
		ingestObservation(first, "g-1", "", map[string]resourcev2.Value{}, nil), ingestObservation(first, "g-2", "", map[string]resourcev2.Value{}, nil))
	rig.waitFrames(t, "the first list", func(sink *ingestSink) bool { return len(sink.of("reset", "gadgets")) == 1 })

	polledSource(t, rig).listAgain()
	second := rig.open(t, "gadgets")
	polledSnapshot(second, resourcev2.EnumerationExhausted, ingestObservation(second, "g-1", "", map[string]resourcev2.Value{}, nil))
	rig.waitFrames(t, "the second list", func(sink *ingestSink) bool { return len(sink.of("reset", "gadgets")) == 2 })

	assert.Equal(t, []string{"begin", "part", "end", "reset", "begin", "part", "end", "reset"}, frameKinds(rig.sink, "gadgets"))
	assert.Len(t, rig.sink.of("part", "gadgets")[1].upserts, 1, "a list names what the plugin listed, and a member it left out is for the history to close")
	assert.True(t, rig.sink.of("end", "gadgets")[1].complete)
}

func TestPolledListThatFailsClosesNothingAndIsNotListedAgainByTheHost(t *testing.T) {
	rig := polledRig(t)
	rig.ingest.connectionReady("p1", "conn-1")
	first := rig.open(t, "gadgets")
	polledSnapshot(first, resourcev2.EnumerationExhausted, ingestObservation(first, "g-1", "", map[string]resourcev2.Value{}, nil))
	rig.waitFrames(t, "the first list", func(sink *ingestSink) bool { return len(sink.of("reset", "gadgets")) == 1 })
	source := polledSource(t, rig)

	rig.provider.refusing(func(resourcev2.SourceOpenRequest) error { return errors.New("the plugin is not able to list") })
	source.listAgain()
	require.Eventually(t, func() bool { return source.retrying.Load() }, 10*time.Second, time.Millisecond, "a list that failed is told, and the source waits to be asked")

	assert.Equal(t, []string{"begin", "part", "end", "reset"}, frameKinds(rig.sink, "gadgets"), "a list that failed wrote nothing: no end that is complete, and no member closed")
	assert.True(t, source.alive(), "the source stays, as a type that was listed whole once")

	rig.provider.refusing(nil)
	source.listAgain()
	second := rig.open(t, "gadgets")
	polledSnapshot(second, resourcev2.EnumerationExhausted, ingestObservation(second, "g-1", "", map[string]resourcev2.Value{}, nil))
	rig.waitFrames(t, "the list that is asked for after it", func(sink *ingestSink) bool { return len(sink.of("reset", "gadgets")) == 2 })
	assert.False(t, source.retrying.Load(), "a list that was whole ends the interruption")
}

func TestPolledListThatIsCutIsNeverCompleteSoItClosesNothing(t *testing.T) {
	rig := polledRig(t)
	rig.ingest.connectionReady("p1", "conn-1")
	gadgets := rig.open(t, "gadgets")

	polledSnapshot(gadgets, resourcev2.EnumerationPartial, ingestObservation(gadgets, "g-1", "", map[string]resourcev2.Value{}, nil))
	rig.waitFrames(t, "the list", func(sink *ingestSink) bool { return len(sink.of("reset", "gadgets")) == 1 })

	assert.False(t, rig.sink.of("end", "gadgets")[0].complete, "a list that the plugin cut is not complete, and a member it did not name is not deleted")
}
