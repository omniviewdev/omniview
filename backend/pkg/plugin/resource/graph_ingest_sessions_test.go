package resource

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// ingestListAgain lists the node and the pods a test names to the sessions that the ingest opens when it starts observing a
// connection again, waits until both types are listed for the second time, and returns the session of the pods.
func ingestListAgain(t *testing.T, rig *ingestRig, pods func(open scriptedSourceOpen) []resourcev2.SourceObservation) scriptedSourceOpen {
	t.Helper()
	nodes, podSession := rig.open(t, "nodes"), rig.open(t, "pods")
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted, ingestObservation(nodes, "node-1", "", map[string]resourcev2.Value{}, nil))
	ingestSnapshot(podSession, resourcev2.EnumerationExhausted, pods(podSession)...)
	rig.waitFrames(t, "both types listed again", func(sink *ingestSink) bool {
		return len(sink.of("end", "nodes")) == 2 && len(sink.of("end", "pods")) == 2
	})
	return podSession
}

// What the ingest remembers of the facts kept as last known goes with the session of observation that remembers it, and that is
// a decision. Within one session a change of only those facts writes nothing (the tests of the tracking say so). The first listing
// of a new session, after the connection is connected again, recording is turned off and on, or the application is started
// again, sends the values the facts have then, and the history opens a version for a resource whose only difference from its live
// version is one of them. Keeping the memory across sessions would need the seam to carry such facts apart from what a version is
// made of, and it does not.
func TestIngestSendsTheFactsKeptAsLastKnownAsTheyAreWhenItStartsToObserveATypeAgain(t *testing.T) {
	waitReset := func(t *testing.T, rig *ingestRig) {
		t.Helper()
		rig.waitFrames(t, "both types reset", func(sink *ingestSink) bool {
			return len(sink.of("reset", "pods")) == 1 && len(sink.of("reset", "nodes")) == 1
		})
	}
	for _, test := range []struct {
		name    string
		restart func(t *testing.T, rig *ingestRig)
	}{
		{"the connection is connected again", func(t *testing.T, rig *ingestRig) {
			rig.ingest.connectionStopped("p1", "conn-1")
			waitReset(t, rig)
			rig.ingest.connectionReady("p1", "conn-1")
		}},
		{"recording is turned off and on again", func(t *testing.T, rig *ingestRig) {
			rig.settings.enabled.Store(false)
			rig.ingest.SettingsChanged()
			waitReset(t, rig)
			rig.settings.enabled.Store(true)
			rig.ingest.SettingsChanged()
		}},
		{"the application is started again over the same history", func(t *testing.T, rig *ingestRig) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			require.NoError(t, rig.ingest.Shutdown(ctx))
			waitReset(t, rig)
			rig.ingest = newGraphIngest(rig.ctrl, rig.sink, rig.settings, logging.NewNop(), rig.clock)
			rig.ctrl.graphIngest.Store(rig.ingest)
			rig.ingest.connectionReady("p1", "conn-1")
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			rig := newIngestRig(t, resourcev2.QueryScope{})
			rig.provider.declare("pods", ingestPodFacts(), nil)
			_, pods := ingestStartPods(t, rig, func(pods scriptedSourceOpen) []resourcev2.SourceObservation {
				return []resourcev2.SourceObservation{
					ingestPod(pods, "pod-1", map[string]string{"app": "web"}, ingestFactsOfAPod("Running", 1, "")),
					ingestPod(pods, "pod-2", map[string]string{"app": "api"}, ingestFactsOfAPod("Running", 5, "")),
				}
			})

			// Within the session the counter of one pod moves, and nothing is written for it.
			ingestChanged(pods, ingestPod(pods, "pod-1", map[string]string{"app": "web"}, ingestFactsOfAPod("Running", 9, "")))
			sent := ingestFlushed(t, rig, pods, ingestPod(pods, "pod-9", nil, ingestFactsOfAPod("Running", 0, "")))
			require.Len(t, sent, 1, "only the marker was sent")
			require.Equal(t, 1, rig.sink.versions("pods", "pod-1"))

			test.restart(t, rig)
			pods = ingestListAgain(t, rig, func(open scriptedSourceOpen) []resourcev2.SourceObservation {
				return []resourcev2.SourceObservation{
					ingestPod(open, "pod-1", map[string]string{"app": "web"}, ingestFactsOfAPod("Running", 9, "")),
					ingestPod(open, "pod-2", map[string]string{"app": "api"}, ingestFactsOfAPod("Running", 5, "")),
					ingestPod(open, "pod-9", nil, ingestFactsOfAPod("Running", 0, "")),
				}
			})

			again := rig.sink.of("part", "pods")[1].upserts
			assert.JSONEq(t, `{"phase":"Running","restarts":9}`, string(ingestUpsertNamed(t, again, "pod-1").Attributes), "the first listing of the new session sends the value the counter has now")
			assert.JSONEq(t, `{"phase":"Running","restarts":5}`, string(ingestUpsertNamed(t, again, "pod-2").Attributes))
			assert.Equal(t, 2, rig.sink.versions("pods", "pod-1"), "the history opens a version for a resource whose only difference is a fact kept as last known")
			assert.Equal(t, 1, rig.sink.versions("pods", "pod-2"), "and none for one whose facts did not move")
			assert.Equal(t, 1, rig.sink.versions("pods", "pod-9"))

			// The new session remembers what its listing sent, so within it the counters write nothing again.
			before := len(ingestUpdatesOf(rig.sink, "pods"))
			ingestChanged(pods, ingestPod(pods, "pod-1", map[string]string{"app": "web"}, ingestFactsOfAPod("Running", 12, "")))
			sent = ingestFlushed(t, rig, pods, ingestPod(pods, "pod-10", nil, ingestFactsOfAPod("Running", 0, "")))
			assert.Len(t, sent, before+1, "only the marker was sent")
			assert.Equal(t, 2, rig.sink.versions("pods", "pod-1"))
		})
	}
}
