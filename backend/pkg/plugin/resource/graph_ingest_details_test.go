package resource

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The ingest tells the record of the details how it records each type it follows, and the record says when a plugin declares a
// type sensitive after the host recorded its details. These tests drive the whole ingest, as the tests of the declarations do.

// ingestDetailsRig is a rig whose ingest keeps a record of the details, with the pods a test lists.
func ingestDetailsRig(t *testing.T) *ingestRig {
	t.Helper()
	rig := newIngestRig(t, resourcev2.QueryScope{})
	rig.ingest.details = NewGraphHistoryDetailsRecord(nil, logging.NewNop())
	return rig
}

// ingestDeclareAgain makes the plugin declare what it declares of the pods now, as a new release of it does, and has the
// connection decide again, so that the pods are listed from a source that records what is declared.
func ingestDeclareAgain(t *testing.T, rig *ingestRig, revision string, history *resourcev2.HistoryPolicy) {
	t.Helper()
	rig.provider.declare("pods", ingestPodFacts(), history)
	rig.provider.set(revision, map[string][]resourcev2.RelationshipDescriptor{
		"pods": {ingestDeclared(resourcev2.RelRunsOn, "nodes", resourcev2.EdgeOutgoing, ingestFieldPath("spec.nodeName"))},
	})
	for _, held := range rig.ingest.held() {
		held.wake()
	}
	pods := rig.open(t, "pods")
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestPod(pods, "pod-1", map[string]string{"app": "web"}, ingestFactsOfAPod("Running", 1, "")))
}

func podsOlderDetails(rig *ingestRig) *GraphHistoryOlderDetails {
	return rig.ingest.details.olderOf("p1", "conn-1", "pods")
}

func TestIngestNotesHowItRecordsTheDetailsOfEachTypeAndAsksWhenARecordedTypeBecomesSensitive(t *testing.T) {
	rig := ingestDetailsRig(t)
	rig.provider.declare("pods", ingestPodFacts(), nil)
	ingestStartPods(t, rig, func(pods scriptedSourceOpen) []resourcev2.SourceObservation {
		return []resourcev2.SourceObservation{ingestPod(pods, "pod-1", map[string]string{"app": "web"}, ingestFactsOfAPod("Running", 1, ""))}
	})

	require.Eventually(t, func() bool { _, found := detailsEntryOf(rig.ingest.details, "p1", "conn-1", "pods"); return found }, 10*time.Second, time.Millisecond)
	entry, _ := detailsEntryOf(rig.ingest.details, "p1", "conn-1", "pods")
	assert.Equal(t, GraphHistoryDetailsRecorded, entry.Mode, "the host knows how it records the type")
	assert.Equal(t, graphhistory.InstantOf(rig.clock.Now()), entry.Since, "and since when")
	assert.Equal(t, graphhistory.Environment("env-1"), entry.Environment, "in which history")
	assert.NotEmpty(t, entry.Name, "and what its plugin calls it")
	assert.Nil(t, podsOlderDetails(rig), "a type recorded with details has no older details to ask about")
	nodes, found := detailsEntryOf(rig.ingest.details, "p1", "conn-1", "nodes")
	require.True(t, found)
	assert.Equal(t, GraphHistoryDetailsUndeclared, nodes.Mode, "a plugin that declares no facts is told apart")

	// A new release of the plugin declares the type sensitive.
	rig.clock.move(10 * time.Minute)
	ingestDeclareAgain(t, rig, "r2", &resourcev2.HistoryPolicy{Sensitive: true, WithholdLabelValues: nil})
	require.Eventually(t, func() bool { return podsOlderDetails(rig) != nil }, 10*time.Second, time.Millisecond)

	older := podsOlderDetails(rig)
	assert.Equal(t, GraphHistoryOlderDetailsAwaiting, older.State, "the person is asked")
	assert.Equal(t, GraphHistoryDetailsRecorded, older.Recorded)
	assert.Equal(t, boundInstantOf(rig.clock.Now()), older.Stopped, "from the moment the host began to record none")
	assert.Nil(t, rig.ingest.details.olderOf("p1", "conn-1", "nodes"), "a type that did not change is not asked about")
	rig.waitFrames(t, "the type is listed again", func(sink *ingestSink) bool { return len(sink.of("end", "pods")) == 2 })
	assert.Empty(t, rig.sink.of("part", "pods")[1].upserts[0].Labels, "and nothing of its details is recorded from then on")

	// The source counts as following the type a moment after it has handed on the end of its listing.
	var recorded GraphHistoryRecordedType
	require.Eventually(t, func() bool {
		for _, candidate := range rig.ingest.recording("p1", "conn-1").Types {
			if candidate.Type == "pods" {
				recorded = candidate
			}
		}
		return recorded.State == GraphHistoryTypeRecording
	}, 10*time.Second, time.Millisecond)
	assert.Equal(t, GraphHistoryDetailsSensitive, recorded.Details, "Info says the type is sensitive")
	require.NotNil(t, recorded.OlderDetails, "and that the older details of it still await a choice, which a window must tell the person")
	assert.Equal(t, GraphHistoryOlderDetailsAwaiting, recorded.OlderDetails.State)
	encoded, err := json.Marshal(recorded)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), `"olderDetails":{"type":"pods"`)
}

func TestIngestAsksNothingWhenASensitiveTypeStopsBeingSensitiveOrWasAlwaysSensitive(t *testing.T) {
	rig := ingestDetailsRig(t)
	sensitive := &resourcev2.HistoryPolicy{Sensitive: true, WithholdLabelValues: nil}
	rig.provider.declare("pods", ingestPodFacts(), sensitive)
	ingestStartPods(t, rig, func(pods scriptedSourceOpen) []resourcev2.SourceObservation {
		return []resourcev2.SourceObservation{ingestPod(pods, "pod-1", nil, ingestFactsOfAPod("Running", 1, ""))}
	})
	require.Eventually(t, func() bool { return len(rig.ingest.details.probes()) == 1 }, 10*time.Second, time.Millisecond,
		"a sensitive type the host has no record of is left to the history to say: it is not asked of the person yet")
	assert.Nil(t, podsOlderDetails(rig), "a type that was always sensitive needs nothing")

	ingestDeclareAgain(t, rig, "r2", nil)
	rig.waitFrames(t, "the type is listed again", func(sink *ingestSink) bool { return len(sink.of("end", "pods")) == 2 })

	assert.Nil(t, podsOlderDetails(rig), "a type that is recorded with details again needs nothing")
	again, _ := detailsEntryOf(rig.ingest.details, "p1", "conn-1", "pods")
	assert.Equal(t, GraphHistoryDetailsRecorded, again.Mode)
}

func TestIngestNotesNothingWhileRecordingIsOffForTheConnection(t *testing.T) {
	rig := ingestDetailsRig(t)
	rig.settings.enabled.Store(false)

	rig.ingest.connectionReady("p1", "conn-1")
	rig.ingest.SettingsChanged()

	require.Never(t, func() bool { return detailsEntryCount(rig.ingest.details) > 0 }, 100*time.Millisecond, 5*time.Millisecond,
		"a connection that is not recorded is not looked at")
}

func TestIngestSaysWhetherASourceStillRecordsTheDetailsOfAType(t *testing.T) {
	rig := ingestDetailsRig(t)
	rig.provider.declare("pods", ingestPodFacts(), nil)
	ingestStartPods(t, rig, func(pods scriptedSourceOpen) []resourcev2.SourceObservation {
		return []resourcev2.SourceObservation{ingestPod(pods, "pod-1", nil, ingestFactsOfAPod("Running", 1, ""))}
	})
	entry, met := detailsEntryOf(rig.ingest.details, "p1", "conn-1", "pods")
	require.True(t, met)
	assert.True(t, rig.ingest.sendsDetailsIn(entry.Environment, "pods"), "a source of a type that is recorded with details sends them")
	assert.False(t, rig.ingest.sendsDetailsIn(entry.Environment, "services"), "a type nothing follows sends none")
	assert.False(t, rig.ingest.sendsDetailsIn("another-history", "pods"), "nor does a source that records into another history")
	assert.False(t, (*GraphIngest)(nil).sendsDetailsIn(entry.Environment, "pods"))

	ingestDeclareAgain(t, rig, "r2", &resourcev2.HistoryPolicy{Sensitive: true, WithholdLabelValues: nil})
	rig.waitFrames(t, "the type is listed again", func(sink *ingestSink) bool { return len(sink.of("end", "pods")) == 2 })

	assert.False(t, rig.ingest.sendsDetailsIn(entry.Environment, "pods"), "once the source is replaced by one that records none, none is sent")
}

func TestIngestKeepsWhenItMetATypeAsTheClockOfTheHistoryReadsAndNotAsTheClockOfTheHostDoes(t *testing.T) {
	rig := ingestDetailsRig(t)
	// The clock of the history is hours behind the clock of the host, as after a step of a clock: the versions are stamped by it.
	history := graphhistory.InstantOf(rig.clock.Now().Add(-5 * time.Hour))
	rig.sink.setClock(history)
	rig.provider.declare("pods", ingestPodFacts(), &resourcev2.HistoryPolicy{Sensitive: true, WithholdLabelValues: nil})
	ingestStartPods(t, rig, func(pods scriptedSourceOpen) []resourcev2.SourceObservation {
		return []resourcev2.SourceObservation{ingestPod(pods, "pod-1", nil, ingestFactsOfAPod("Running", 1, ""))}
	})
	require.Eventually(t, func() bool { return len(rig.ingest.details.probes()) == 1 }, 10*time.Second, time.Millisecond)

	entry, _ := detailsEntryOf(rig.ingest.details, "p1", "conn-1", "pods")
	assert.Equal(t, history, entry.Since, "since when the host records no details is an instant of the history, which stamps the versions")
	assert.Equal(t, history, rig.ingest.details.probes()[0].at, "and the history is asked as of it: what the host wrote since is stamped after it, so it is not what the history held")

	// The plugin goes back to recording details after the clock of the history moved on.
	later := graphhistory.InstantOf(rig.clock.Now().Add(-4 * time.Hour))
	rig.sink.setClock(later)
	ingestDeclareAgain(t, rig, "r2", nil)
	require.Eventually(t, func() bool {
		again, _ := detailsEntryOf(rig.ingest.details, "p1", "conn-1", "pods")
		return again.Mode == GraphHistoryDetailsRecorded
	}, 10*time.Second, time.Millisecond)
	again, _ := detailsEntryOf(rig.ingest.details, "p1", "conn-1", "pods")
	assert.Equal(t, later, again.Since, "and so is the moment it records details again, which is what a removal chosen later stops at")
}

func TestIngestForgetsAConnectionAPersonRemoved(t *testing.T) {
	rig := ingestDetailsRig(t)
	rig.provider.declare("pods", ingestPodFacts(), nil)
	ingestStartPods(t, rig, func(pods scriptedSourceOpen) []resourcev2.SourceObservation {
		return []resourcev2.SourceObservation{ingestPod(pods, "pod-1", nil, ingestFactsOfAPod("Running", 1, ""))}
	})
	require.Eventually(t, func() bool { _, found := detailsEntryOf(rig.ingest.details, "p1", "conn-1", "pods"); return found }, 10*time.Second, time.Millisecond)

	rig.ingest.connectionRemoved("p1", "conn-1", "Connection one")
	(*GraphIngest)(nil).connectionRemoved("p1", "conn-1", "")

	_, found := detailsEntryOf(rig.ingest.details, "p1", "conn-1", "pods")
	assert.False(t, found, "what the record says of a connection that is gone is no longer said")
}
