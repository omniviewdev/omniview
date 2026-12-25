package resource

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What the ingest records of the details of a resource is what its plugin declares: which labels may be recorded, and what a
// change of each fact means. The tests of the ingest drive the host's own source sessions and a sink that says how many
// versions the history would open, and hold every frame to the bounds of the history.

// The facts of a pod in the tests: its phase, whose changes people look for; its restarts, a counter that moves often; and
// an icon that is only shown.
const (
	testPhase    = "phase"
	testRestarts = "restarts"
	testIcon     = "icon"
)

// ingestPodFacts declares the facts of a pod, one tracked in each way a plugin can.
func ingestPodFacts() []resourcev2.FactField {
	return []resourcev2.FactField{
		{Name: testPhase, Kind: resourcev2.FactKindString, Description: "", Track: resourcev2.FactTrackChanges},
		{Name: testRestarts, Kind: resourcev2.FactKindNumber, Description: "", Track: resourcev2.FactTrackLatest},
		{Name: testIcon, Kind: resourcev2.FactKindString, Description: "", Track: resourcev2.FactTrackNone},
	}
}

// ingestFactsOfAPod is what a source derives for a pod of the type that [ingestPodFacts] declares.
func ingestFactsOfAPod(phase string, restarts float64, icon string) map[string]resourcev2.FactValue {
	return map[string]resourcev2.FactValue{
		testPhase: resourcev2.StringFact(phase), testRestarts: resourcev2.NumberFact(restarts), testIcon: resourcev2.StringFact(icon),
	}
}

// ingestPod is a pod on the first node, as a source observes it.
func ingestPod(open scriptedSourceOpen, name string, labels map[string]string, facts map[string]resourcev2.FactValue) resourcev2.SourceObservation {
	return ingestObservationFacts(open, name, "uid-"+name, ingestNodeName("node-1"), labels, facts)
}

// phaseFact says how it is tracked, so that a fact beside it that says so too changes nothing of what Info says.
func phaseFact() resourcev2.FactField {
	return resourcev2.FactField{Name: "phase", Kind: resourcev2.FactKindString, Track: resourcev2.FactTrackLatest}
}

// extraFact is one that the history records nothing of.
func extraFact() resourcev2.FactField {
	return resourcev2.FactField{Name: "extra", Kind: resourcev2.FactKindString, Track: resourcev2.FactTrackNone}
}

// Declarations that the history records nothing of are no part of what is recorded of a type: a fact that is not tracked
// leaves its source as it was, and the history without a gap.
func TestAnUntrackedFactDoesNotRestartASource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newIngestRig(t, resourcev2.QueryScope{})
		rig.provider.declare("pods", []resourcev2.FactField{phaseFact()}, nil)
		ingestBaselineOfBoth(t, rig)
		synctest.Wait()
		connection := rig.ingest.connection("p1", "conn-1")
		first, _, before := connection.decided()

		rig.provider.declare("pods", []resourcev2.FactField{phaseFact(), extraFact()}, nil)
		rig.provider.mu.Lock()
		declarations := rig.provider.declarations
		rig.provider.mu.Unlock()
		rig.provider.set("r2", declarations)
		for _, held := range rig.ingest.held() {
			held.wake()
		}
		synctest.Wait()

		plan, _, after := connection.decided()
		require.NotEqual(t, first.revision, plan.revision, "the new catalog was planned")
		assert.Same(t, before["pods"], after["pods"])
		assert.Empty(t, rig.sink.of("reset", "pods"))
	})
}

// ingestChanged sends a change of the session: the observations are upserted.
func ingestChanged(open scriptedSourceOpen, observations ...resourcev2.SourceObservation) {
	changes := make([]resourcev2.SourceChange, 0, len(observations))
	for i := range observations {
		changes = append(changes, resourcev2.SourceChange{Kind: resourcev2.SourceChangeUpsert, Observation: &observations[i], Reference: nil, SourceRevision: nil})
	}
	sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: changes}})
}

// ingestStartPods connects the connection, lists one node and the pods a test names, and waits until both are listed.
func ingestStartPods(t *testing.T, rig *ingestRig, pods func(open scriptedSourceOpen) []resourcev2.SourceObservation) (scriptedSourceOpen, scriptedSourceOpen) {
	t.Helper()
	rig.ingest.connectionReady("p1", "conn-1")
	nodes, podSession := rig.open(t, "nodes"), rig.open(t, "pods")
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted, ingestObservation(nodes, "node-1", "", map[string]resourcev2.Value{}, nil))
	ingestSnapshot(podSession, resourcev2.EnumerationExhausted, pods(podSession)...)
	rig.waitFrames(t, "both types listed", func(sink *ingestSink) bool {
		return len(sink.of("end", "nodes")) == 1 && len(sink.of("end", "pods")) == 1
	})
	return nodes, podSession
}

// ingestUpdatesOf lists the upserts of every update the sink was sent for a type, in order.
func ingestUpdatesOf(sink *ingestSink, typ string) []graphhistory.Upsert {
	var upserts []graphhistory.Upsert
	for _, frame := range sink.of("update", typ) {
		upserts = append(upserts, frame.upserts...)
	}
	return upserts
}

// ingestUpsertNamed returns the upsert of a resource among the upserts a test was sent.
func ingestUpsertNamed(t *testing.T, upserts []graphhistory.Upsert, name string) graphhistory.Upsert {
	t.Helper()
	for _, upsert := range upserts {
		if upsert.Name == name {
			return upsert
		}
	}
	require.Failf(t, "no such upsert", "no upsert names %q", name)
	return graphhistory.Upsert{}
}

// ingestWaitUpdates waits until the sink holds at least that many upserts of updates of pods, and returns them.
func ingestWaitUpdates(t *testing.T, rig *ingestRig, count int) []graphhistory.Upsert {
	t.Helper()
	require.Eventually(t, func() bool { return len(ingestUpdatesOf(rig.sink, "pods")) >= count }, 10*time.Second, time.Millisecond,
		"%d upserts of updates", count)
	return ingestUpdatesOf(rig.sink, "pods")
}

// ingestFlushed says that the ingest has read everything a session was sent so far: it sends a marker, a pod that is new
// and so is always a change, and waits for the update that carries it. What was sent before is read before it, so a
// flood that sent no frame is over when the marker comes, and whatever was sent for the flood has come too.
func ingestFlushed(t *testing.T, rig *ingestRig, pods scriptedSourceOpen, marker resourcev2.SourceObservation) []graphhistory.Upsert {
	t.Helper()
	ingestChanged(pods, marker)
	require.Eventually(t, func() bool {
		return slices.ContainsFunc(ingestUpdatesOf(rig.sink, "pods"), func(upsert graphhistory.Upsert) bool { return upsert.Name == marker.Record.Reference.Address.ID })
	}, 10*time.Second, time.Millisecond, "the update of the marker")
	return ingestUpdatesOf(rig.sink, "pods")
}

// ingestPassReported returns once the pass that listed the pods has logged what it left out. A source logs that after the
// sink has taken the end of the listing, and before the pass that sends a later change.
func ingestPassReported(t *testing.T, rig *ingestRig, pods scriptedSourceOpen) {
	t.Helper()
	ingestFlushed(t, rig, pods, ingestPod(pods, "marker", nil, nil))
}

func TestIngestRecordsEachLabelAsTheDeclarationOfItsPluginAllows(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	rig.provider.declare("pods", ingestPodFacts(), &resourcev2.HistoryPolicy{Sensitive: false, WithholdLabelValues: []string{"owner", "*-hash"}})
	labels := map[string]string{
		"app":               "web",
		"empty":             "",
		"owner":             "alice",
		"pod-template-hash": "5d8f7c9b6",
		"api_token":         "not-a-secret-really",
		"note":              "ghp_" + strings.Repeat("a", 20),
		"long":              strings.Repeat("v", resourcev2.MaxHistoryLabelValueBytes+1),
		"bad\x01key":        "v",
	}

	ingestStartPods(t, rig, func(pods scriptedSourceOpen) []resourcev2.SourceObservation {
		return []resourcev2.SourceObservation{ingestPod(pods, "pod-1", labels, ingestFactsOfAPod("Running", 1, "a.png"))}
	})

	pod := ingestUpsertNamed(t, rig.sink.of("part", "pods")[0].upserts, "pod-1")
	assert.Equal(t, map[string]string{"app": "web", "empty": ""}, pod.Labels, "a label whose value is empty is recorded with it")
	assert.Equal(t, []string{"api_token", "long", "note", "owner", "pod-template-hash"}, pod.WithheldLabels,
		"a label the plugin declares, one that names a credential, one whose value looks like one, and one that is too long keep their keys and lose their values")
	values := slices.Collect(maps.Values(pod.Labels))
	assert.NotContains(t, values, "alice", "no withheld value is sent")
	assert.NotContains(t, values, "5d8f7c9b6")
	assert.NotContains(t, pod.Labels, "bad\x01key", "a key that holds a control character is no label worth keeping")
	assert.NotContains(t, pod.WithheldLabels, "bad\x01key")
	require.NoError(t, pod.Validate(), "a withheld key is a key the history can hold, and it is not among the labels it holds")
}

func TestIngestSendsNothingWhenOnlyTheValueOfAWithheldLabelChanges(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	rig.provider.declare("pods", ingestPodFacts(), &resourcev2.HistoryPolicy{Sensitive: false, WithholdLabelValues: []string{"owner"}})
	_, pods := ingestStartPods(t, rig, func(pods scriptedSourceOpen) []resourcev2.SourceObservation {
		return []resourcev2.SourceObservation{ingestPod(pods, "pod-1", map[string]string{"app": "web", "owner": "alice"}, ingestFactsOfAPod("Running", 1, ""))}
	})
	require.Equal(t, 1, rig.sink.versions("pods", "pod-1"))

	// The value of a label the history never sees changes, and changes again: nothing the history holds differs.
	ingestChanged(pods, ingestPod(pods, "pod-1", map[string]string{"app": "web", "owner": "bob"}, ingestFactsOfAPod("Running", 1, "")))
	ingestChanged(pods, ingestPod(pods, "pod-1", map[string]string{"app": "web", "owner": ""}, ingestFactsOfAPod("Running", 1, "")))
	sent := ingestFlushed(t, rig, pods, ingestPod(pods, "pod-2", nil, ingestFactsOfAPod("Running", 0, "")))
	require.Len(t, sent, 1, "only the marker was sent")
	assert.Equal(t, "pod-2", sent[0].Name)
	assert.Equal(t, 1, rig.sink.versions("pods", "pod-1"), "a withheld value that changes opens no version by itself")

	// The key is another matter: it is recorded, so a key that goes and a key that comes back are changes.
	ingestChanged(pods, ingestPod(pods, "pod-1", map[string]string{"app": "web"}, ingestFactsOfAPod("Running", 1, "")))
	gone := ingestUpsertNamed(t, ingestWaitUpdates(t, rig, 2), "pod-1")
	assert.Empty(t, gone.WithheldLabels, "the pod no longer carries the label")
	ingestChanged(pods, ingestPod(pods, "pod-1", map[string]string{"app": "web", "owner": "carol"}, ingestFactsOfAPod("Running", 1, "")))
	back := ingestWaitUpdates(t, rig, 3)[2]
	assert.Equal(t, []string{"owner"}, back.WithheldLabels)
	assert.Equal(t, 3, rig.sink.versions("pods", "pod-1"))
}

func TestIngestSendsAChangeOfWhetherAValueIsWithheldAsAChange(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	rig.provider.declare("pods", ingestPodFacts(), nil)
	_, pods := ingestStartPods(t, rig, func(pods scriptedSourceOpen) []resourcev2.SourceObservation {
		return []resourcev2.SourceObservation{ingestPod(pods, "pod-1", map[string]string{"note": "fine"}, ingestFactsOfAPod("Running", 1, ""))}
	})

	// The value comes to look like a credential: the key stays and the value goes.
	ingestChanged(pods, ingestPod(pods, "pod-1", map[string]string{"note": "ghp_" + strings.Repeat("b", 20)}, ingestFactsOfAPod("Running", 1, "")))
	first := ingestWaitUpdates(t, rig, 1)[0]
	assert.Empty(t, first.Labels)
	assert.Equal(t, []string{"note"}, first.WithheldLabels, "the key is withheld, and not recorded with an empty value")

	// Another value that looks like one: the same key, withheld, and the history sees no difference.
	ingestChanged(pods, ingestPod(pods, "pod-1", map[string]string{"note": "ghp_" + strings.Repeat("c", 20)}, ingestFactsOfAPod("Running", 1, "")))
	ingestFlushed(t, rig, pods, ingestPod(pods, "pod-2", nil, ingestFactsOfAPod("Running", 0, "")))
	assert.Equal(t, 2, rig.sink.versions("pods", "pod-1"))

	// It stops looking like one: the value is recorded again.
	ingestChanged(pods, ingestPod(pods, "pod-1", map[string]string{"note": "fine again"}, ingestFactsOfAPod("Running", 1, "")))
	last := ingestUpsertNamed(t, ingestWaitUpdates(t, rig, 3)[2:], "pod-1")
	assert.Equal(t, map[string]string{"note": "fine again"}, last.Labels)
	assert.Empty(t, last.WithheldLabels)
}

func TestIngestSendsAFactChangeOnlyWhenThePluginTracksIt(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	rig.provider.declare("pods", ingestPodFacts(), nil)
	_, pods := ingestStartPods(t, rig, func(pods scriptedSourceOpen) []resourcev2.SourceObservation {
		return []resourcev2.SourceObservation{ingestPod(pods, "pod-1", map[string]string{"app": "web"}, ingestFactsOfAPod("Running", 1, "a.png"))}
	})
	listed := ingestUpsertNamed(t, rig.sink.of("part", "pods")[0].upserts, "pod-1")
	assert.JSONEq(t, `{"phase":"Running","restarts":1}`, string(listed.Attributes), "the fact kept as last known is recorded with the listing, and the one that is never recorded is not")

	// A flood of changes of the counter, and of the icon that is never recorded: no frame.
	for restarts := 2; restarts <= 41; restarts++ {
		ingestChanged(pods, ingestPod(pods, "pod-1", map[string]string{"app": "web"}, ingestFactsOfAPod("Running", float64(restarts), fmt.Sprintf("%d.png", restarts))))
	}
	sent := ingestFlushed(t, rig, pods, ingestPod(pods, "pod-2", nil, ingestFactsOfAPod("Running", 0, "")))
	require.Len(t, sent, 1, "a change of a fact kept as last known, or never recorded, sends no frame: only the marker was sent")
	assert.Equal(t, 1, rig.sink.versions("pods", "pod-1"))

	// A change of the phase makes a version, and the counter is recorded with the value it has then.
	ingestChanged(pods, ingestPod(pods, "pod-1", map[string]string{"app": "web"}, ingestFactsOfAPod("Failed", 41, "")))
	phase := ingestUpsertNamed(t, ingestWaitUpdates(t, rig, 2)[1:], "pod-1")
	assert.JSONEq(t, `{"phase":"Failed","restarts":41}`, string(phase.Attributes))
	assert.Equal(t, 2, rig.sink.versions("pods", "pod-1"))

	// A version that another change makes records the counter as it is by then, and not as it was at the last version.
	ingestChanged(pods, ingestPod(pods, "pod-1", map[string]string{"app": "web"}, ingestFactsOfAPod("Failed", 57, "")))
	ingestChanged(pods, ingestPod(pods, "pod-1", map[string]string{"app": "api"}, ingestFactsOfAPod("Failed", 58, "")))
	label := ingestUpsertNamed(t, ingestWaitUpdates(t, rig, 3)[2:], "pod-1")
	assert.Equal(t, map[string]string{"app": "api"}, label.Labels)
	assert.JSONEq(t, `{"phase":"Failed","restarts":58}`, string(label.Attributes))
	assert.Equal(t, 3, rig.sink.versions("pods", "pod-1"))
}

func TestIngestKeepsEveryFactOfAPluginThatDeclaresNoTrackingAsLastKnown(t *testing.T) {
	// The catalog of a plugin built on an SDK that predates the declarations: a fact, and no tracking and no history for it.
	rig := newIngestRig(t, resourcev2.QueryScope{})
	phase := func(open scriptedSourceOpen, name, label, value string) resourcev2.SourceObservation {
		return ingestObservationFacts(open, name, "uid-"+name, ingestNodeName("node-1"), map[string]string{"app": label}, map[string]resourcev2.FactValue{testPhase: resourcev2.StringFact(value)})
	}
	_, pods := ingestStartPods(t, rig, func(pods scriptedSourceOpen) []resourcev2.SourceObservation {
		return []resourcev2.SourceObservation{phase(pods, "pod-1", "web", "Running")}
	})
	require.Eventually(t, func() bool { return len(rig.ingest.recording("p1", "conn-1").Types) == 2 }, 10*time.Second, time.Millisecond)
	for _, recorded := range rig.ingest.recording("p1", "conn-1").Types {
		assert.Equal(t, GraphHistoryDetailsUndeclared, recorded.Details, recorded.Type+": the window is told that its plugin does not declare which details to track")
	}

	// The phase changes, and it is kept as last known: no version.
	ingestChanged(pods, phase(pods, "pod-1", "web", "Failed"))
	sent := ingestFlushed(t, rig, pods, phase(pods, "pod-2", "web", "Running"))
	assert.Len(t, sent, 1)
	assert.Equal(t, 1, rig.sink.versions("pods", "pod-1"), "a plugin that declares nothing gets a version when labels or relationships change, and not for facts")

	// A label changes, and the version records the phase it has by then.
	ingestChanged(pods, phase(pods, "pod-1", "api", "Failed"))
	changed := ingestUpsertNamed(t, ingestWaitUpdates(t, rig, 2)[1:], "pod-1")
	assert.JSONEq(t, `{"phase":"Failed"}`, string(changed.Attributes))
	assert.Equal(t, 2, rig.sink.versions("pods", "pod-1"))
}

func TestIngestRecordsOnlyWhatIdentifiesAndRelatesATypeItsPluginDeclaresSensitive(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	rig.provider.declare("pods", ingestPodFacts(), &resourcev2.HistoryPolicy{Sensitive: true, WithholdLabelValues: nil})
	_, pods := ingestStartPods(t, rig, func(pods scriptedSourceOpen) []resourcev2.SourceObservation {
		first := ingestPod(pods, "pod-1", map[string]string{"app": "web", "token": "x"}, ingestFactsOfAPod("Running", 1, "a.png"))
		first.Record.SourceRevision = new("rv-7")
		return []resourcev2.SourceObservation{first}
	})

	pod := ingestUpsertNamed(t, rig.sink.of("part", "pods")[0].upserts, "pod-1")
	assert.Empty(t, pod.Labels, "no label of a sensitive type is recorded")
	assert.Empty(t, pod.WithheldLabels, "not even by its key")
	assert.Empty(t, pod.Attributes, "and no fact, whatever its plugin says of its tracking")
	assert.Equal(t, "uid-pod-1", pod.Incarnation)
	assert.Equal(t, "rv-7", pod.SourceRevision)
	require.Len(t, pod.Edges, 1, "its relationships are recorded")
	assert.Equal(t, "runs_on", pod.Edges[0].Relationship)
	require.NoError(t, pod.Validate())
	require.Eventually(t, func() bool { return len(rig.ingest.recording("p1", "conn-1").Types) == 2 }, 10*time.Second, time.Millisecond)
	for _, recorded := range rig.ingest.recording("p1", "conn-1").Types {
		if recorded.Type == "pods" {
			assert.Equal(t, GraphHistoryDetailsSensitive, recorded.Details, "the window is told that the type is recorded without details, and why")
		}
	}

	// What it does not record cannot make a version: the labels, the phase and the counter change, and nothing is sent.
	ingestChanged(pods, ingestPod(pods, "pod-1", map[string]string{"app": "api"}, ingestFactsOfAPod("Failed", 9, "b.png")))
	sent := ingestFlushed(t, rig, pods, ingestPod(pods, "pod-2", nil, ingestFactsOfAPod("Running", 0, "")))
	assert.Len(t, sent, 1, "only the marker was sent")
	assert.Equal(t, 1, rig.sink.versions("pods", "pod-1"))

	// A relationship is recorded, so a change of it is a change.
	ingestChanged(pods, ingestObservationFacts(pods, "pod-1", "uid-pod-1", ingestNodeName("node-2"), map[string]string{"app": "api"}, ingestFactsOfAPod("Failed", 9, "b.png")))
	moved := ingestUpsertNamed(t, ingestWaitUpdates(t, rig, 2)[1:], "pod-1")
	assert.Equal(t, "node-2", moved.Edges[0].Target.Name)
}

func TestIngestRecordsNothingMoreOfATypeFromTheObservationAfterItBecomesSensitive(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	rig.provider.declare("pods", ingestPodFacts(), nil)
	ingestStartPods(t, rig, func(pods scriptedSourceOpen) []resourcev2.SourceObservation {
		return []resourcev2.SourceObservation{ingestPod(pods, "pod-1", map[string]string{"app": "web"}, ingestFactsOfAPod("Running", 1, ""))}
	})
	before := ingestUpsertNamed(t, rig.sink.of("part", "pods")[0].upserts, "pod-1")
	require.NotEmpty(t, before.Labels)
	require.NotEmpty(t, before.Attributes)

	// A new release of the plugin declares the type sensitive.
	rig.provider.declare("pods", ingestPodFacts(), &resourcev2.HistoryPolicy{Sensitive: true, WithholdLabelValues: nil})
	rig.provider.set("r2", map[string][]resourcev2.RelationshipDescriptor{
		"pods": {ingestDeclared(resourcev2.RelRunsOn, "nodes", resourcev2.EdgeOutgoing, ingestFieldPath("spec.nodeName"))},
	})
	for _, held := range rig.ingest.held() {
		held.wake()
	}
	pods := rig.open(t, "pods")
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestPod(pods, "pod-1", map[string]string{"app": "web"}, ingestFactsOfAPod("Running", 1, "")))
	rig.waitFrames(t, "the type is listed again", func(sink *ingestSink) bool { return len(sink.of("end", "pods")) == 2 })

	after := ingestUpsertNamed(t, rig.sink.of("part", "pods")[1].upserts, "pod-1")
	assert.Empty(t, after.Labels, "from the next observation on nothing of the details is recorded")
	assert.Empty(t, after.WithheldLabels)
	assert.Empty(t, after.Attributes)
	assert.Equal(t, before.Incarnation, after.Incarnation, "the resource is the same one")
	assert.Equal(t, 2, rig.sink.versions("pods", "pod-1"), "the history opens a version without the details, since what it holds differs")
	require.Eventually(t, func() bool {
		return slices.ContainsFunc(rig.ingest.recording("p1", "conn-1").Types, func(recorded GraphHistoryRecordedType) bool {
			return recorded.Type == "pods" && recorded.Details == GraphHistoryDetailsSensitive
		})
	}, 10*time.Second, time.Millisecond)
}

// ingestLosePlace makes the session of a type unable to say what changed since the place the ingest last acknowledged: the
// next pass lists the type again. The sink is told inside a pass, which stores its place as it ends, so a test that has
// seen the listing waits for that end: a place lost before it would be stored over.
func ingestLosePlace(t *testing.T, rig *ingestRig, typ string) {
	t.Helper()
	require.Eventually(t, func() bool {
		rig.ctrl.sources.mu.Lock()
		var interests []*sourceInterest
		for _, interest := range rig.ctrl.sources.interests {
			if interest.read != nil && interest.session != nil && interest.session.target.Type == typ {
				interests = append(interests, interest)
			}
		}
		// A read that ends takes the session's lock and then this one.
		rig.ctrl.sources.mu.Unlock()
		lost := false
		for _, interest := range interests {
			interest.session.mu.Lock()
			if interest.read.active == nil && interest.read.baseline == interest.session.readWatermarkLocked() {
				interest.read.baseline = sourceReadWatermark{epoch: "another", revision: 7}
				lost = true
			}
			interest.session.mu.Unlock()
		}
		return lost
	}, 10*time.Second, time.Millisecond, "the pass of the "+typ+" ends")
}

func TestIngestOpensNoVersionForFactsKeptAsLastKnownWhenItListsATypeAgain(t *testing.T) {
	for name, relist := range map[string]func(t *testing.T, rig *ingestRig, pods scriptedSourceOpen){
		"the session lost its place": func(t *testing.T, rig *ingestRig, pods scriptedSourceOpen) {
			ingestLosePlace(t, rig, "pods")
			// What makes the ingest look again is a change, and it is one of the phase of another pod.
			ingestChanged(pods, ingestPod(pods, "pod-3", nil, ingestFactsOfAPod("Failed", 7, "")))
		},
		"the history asked for the type to be listed again": func(_ *testing.T, rig *ingestRig, _ scriptedSourceOpen) {
			rig.sink.emit(graphhistory.Event{Kind: graphhistory.EventRelist, Population: graphhistory.Population{Environment: "env-1", Type: "pods", Scope: ""}, Relist: graphhistory.RelistStale, Err: nil})
		},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newIngestRig(t, resourcev2.QueryScope{})
			rig.provider.declare("pods", ingestPodFacts(), nil)
			_, pods := ingestStartPods(t, rig, func(pods scriptedSourceOpen) []resourcev2.SourceObservation {
				return []resourcev2.SourceObservation{
					ingestPod(pods, "pod-1", map[string]string{"app": "web"}, ingestFactsOfAPod("Running", 1, "")),
					ingestPod(pods, "pod-2", map[string]string{"app": "api"}, ingestFactsOfAPod("Running", 5, "")),
					ingestPod(pods, "pod-3", nil, ingestFactsOfAPod("Running", 0, "")),
				}
			})
			// The counters move, and the history is sent nothing.
			for restarts := 2; restarts <= 21; restarts++ {
				ingestChanged(pods, ingestPod(pods, "pod-1", map[string]string{"app": "web"}, ingestFactsOfAPod("Running", float64(restarts), "")))
				ingestChanged(pods, ingestPod(pods, "pod-2", map[string]string{"app": "api"}, ingestFactsOfAPod("Running", float64(restarts+10), "")))
			}
			sent := ingestFlushed(t, rig, pods, ingestPod(pods, "pod-9", nil, ingestFactsOfAPod("Running", 0, "")))
			require.Len(t, sent, 1)

			relist(t, rig, pods)
			rig.waitFrames(t, "the type is listed again", func(sink *ingestSink) bool { return len(sink.of("end", "pods")) == 2 })

			// The listing names every pod, and says of the ones whose counters moved what the history holds.
			again := rig.sink.of("part", "pods")[1].upserts
			assert.JSONEq(t, `{"phase":"Running","restarts":1}`, string(ingestUpsertNamed(t, again, "pod-1").Attributes), "the facts that moved since are sent as the history has them")
			assert.JSONEq(t, `{"phase":"Running","restarts":5}`, string(ingestUpsertNamed(t, again, "pod-2").Attributes))
			assert.Empty(t, rig.sink.violations())
			for _, pod := range []string{"pod-1", "pod-2"} {
				assert.Equal(t, 1, rig.sink.versions("pods", pod), pod+": no version for a counter that moved, after the type was listed again")
			}

			// What the new listing remembers is as good as what the first one did: the counters move again, and nothing is sent.
			before := len(ingestUpdatesOf(rig.sink, "pods"))
			for restarts := 30; restarts <= 40; restarts++ {
				ingestChanged(pods, ingestPod(pods, "pod-1", map[string]string{"app": "web"}, ingestFactsOfAPod("Running", float64(restarts), "")))
			}
			sent = ingestFlushed(t, rig, pods, ingestPod(pods, "pod-10", nil, ingestFactsOfAPod("Running", 0, "")))
			assert.Len(t, sent, before+1, "only the marker was sent")
			assert.Equal(t, 1, rig.sink.versions("pods", "pod-1"))
		})
	}
}

func TestIngestSendsAMemberThatChangedWhileNothingWasObservedAsItIsNow(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	rig.provider.declare("pods", ingestPodFacts(), nil)
	_, pods := ingestStartPods(t, rig, func(pods scriptedSourceOpen) []resourcev2.SourceObservation {
		return []resourcev2.SourceObservation{
			ingestPod(pods, "pod-1", map[string]string{"app": "web"}, ingestFactsOfAPod("Running", 1, "")),
			ingestPod(pods, "pod-3", nil, ingestFactsOfAPod("Running", 0, "")),
		}
	})

	// While nothing is observed the phase of a pod changes, and the counter of another moves.
	ingestLosePlace(t, rig, "pods")
	ingestChanged(pods, ingestPod(pods, "pod-1", map[string]string{"app": "web"}, ingestFactsOfAPod("Running", 9, "")), ingestPod(pods, "pod-3", nil, ingestFactsOfAPod("Failed", 4, "")))
	rig.waitFrames(t, "the type is listed again", func(sink *ingestSink) bool { return len(sink.of("end", "pods")) == 2 })

	again := rig.sink.of("part", "pods")[1].upserts
	assert.JSONEq(t, `{"phase":"Running","restarts":1}`, string(ingestUpsertNamed(t, again, "pod-1").Attributes), "the counter moved: the history is told what it holds")
	assert.JSONEq(t, `{"phase":"Failed","restarts":4}`, string(ingestUpsertNamed(t, again, "pod-3").Attributes), "the phase changed: the history is told what it is now, and the counter with it")
	assert.Equal(t, 1, rig.sink.versions("pods", "pod-1"))
	assert.Equal(t, 2, rig.sink.versions("pods", "pod-3"))
}

// ingestDeclaredPods plans a catalog whose pods declare the facts and the history a test names, and a relationship to the
// configmaps they use, and returns the plan of the pods.
func ingestDeclaredPods(t *testing.T, facts []resourcev2.FactField, history *resourcev2.HistoryPolicy) ingestType {
	t.Helper()
	pods := ingestTestType("pods", "namespace")
	pods.Facts, pods.History = facts, history
	declaration := ingestDeclared(resourcev2.RelUses, "configmaps", resourcev2.EdgeOutgoing, ingestFieldPath("spec.configs"))
	declaration.ScopeExtractors = []resourcev2.ScopeExtractor{{Dimension: "namespace", FieldPath: "metadata.namespace"}}
	plan := planIngest(resourcev2.Catalog{Revision: "r1", Types: []resourcev2.ResourceType{pods, ingestTestType("configmaps", "namespace")}},
		map[string][]resourcev2.RelationshipDescriptor{"pods": {declaration}}, maxGraphIngestTypes)
	for _, recorded := range plan.types {
		if recorded.typ == "pods" {
			return recorded
		}
	}
	require.Fail(t, "the pods are not recorded")
	return ingestType{}
}

func TestIngestPlanTakesWhatItRecordsOfEachFactFromTheTrackingItsPluginDeclares(t *testing.T) {
	facts := []resourcev2.FactField{
		{Name: "phase", Kind: resourcev2.FactKindString, Description: "", Track: resourcev2.FactTrackChanges},
		{Name: "restarts", Kind: resourcev2.FactKindNumber, Description: "", Track: resourcev2.FactTrackLatest},
		{Name: "icon", Kind: resourcev2.FactKindString, Description: "", Track: resourcev2.FactTrackNone},
		{Name: "image", Kind: resourcev2.FactKindString, Description: "", Track: ""},
	}
	declared := ingestTestType("pods", "namespace")
	declared.Facts = facts

	recorded, state := ingestTypeOf(declared)

	require.Empty(t, state)
	assert.Equal(t, []ingestFact{{name: "image", changes: false}, {name: "phase", changes: true}, {name: "restarts", changes: false}}, recorded.facts,
		"a fact that changes makes versions, one kept as last known does not, a fact with no tracking is kept as last known, and one that is never recorded is left out")
	assert.Equal(t, GraphHistoryDetailsRecorded, recorded.details, "its plugin declares the tracking of some of the facts")
	assert.Nil(t, recorded.history, "a plugin that declares no history policy declares nothing")

	declared.History = &resourcev2.HistoryPolicy{Sensitive: true, WithholdLabelValues: nil}
	sensitive, _ := ingestTypeOf(declared)
	assert.Empty(t, sensitive.facts, "no fact of a sensitive type is recorded, whatever its plugin says of its tracking")
	assert.Equal(t, GraphHistoryDetailsSensitive, sensitive.details)

	for name, test := range map[string]struct {
		facts   []resourcev2.FactField
		history *resourcev2.HistoryPolicy
		details GraphHistoryDetails
	}{
		"facts and no tracking":                {facts: []resourcev2.FactField{{Name: "phase", Kind: resourcev2.FactKindString, Description: "", Track: ""}}, details: GraphHistoryDetailsUndeclared},
		"facts and no tracking, and a policy":  {facts: []resourcev2.FactField{{Name: "phase", Kind: resourcev2.FactKindString, Description: "", Track: ""}}, history: &resourcev2.HistoryPolicy{Sensitive: false, WithholdLabelValues: []string{"owner"}}, details: GraphHistoryDetailsUndeclared},
		"one fact tracked and one not":         {facts: []resourcev2.FactField{{Name: "phase", Kind: resourcev2.FactKindString, Description: "", Track: resourcev2.FactTrackChanges}, {Name: "icon", Kind: resourcev2.FactKindString, Description: "", Track: ""}}, details: GraphHistoryDetailsRecorded},
		"every fact declared as never kept":    {facts: []resourcev2.FactField{{Name: "icon", Kind: resourcev2.FactKindString, Description: "", Track: resourcev2.FactTrackNone}}, details: GraphHistoryDetailsRecorded},
		"no fact, so nothing to track":         {facts: nil, details: GraphHistoryDetailsRecorded},
		"sensitive, with no tracking declared": {facts: []resourcev2.FactField{{Name: "phase", Kind: resourcev2.FactKindString, Description: "", Track: ""}}, history: &resourcev2.HistoryPolicy{Sensitive: true, WithholdLabelValues: nil}, details: GraphHistoryDetailsSensitive},
	} {
		descriptor := ingestTestType("pods", "namespace")
		descriptor.Facts, descriptor.History = test.facts, test.history
		planned, planState := ingestTypeOf(descriptor)
		require.Empty(t, planState, name)
		assert.Equal(t, test.details, planned.details, name)
	}
}

func TestIngestPlanHoldsADeclarationAsAValueSoThatOnlyAChangedOneRestartsASource(t *testing.T) {
	policy := func(sensitive bool, patterns ...string) *resourcev2.HistoryPolicy {
		return &resourcev2.HistoryPolicy{Sensitive: sensitive, WithholdLabelValues: patterns}
	}
	plan := func(history *resourcev2.HistoryPolicy, track resourcev2.FactTrack) ingestType {
		descriptor := ingestTestType("pods", "namespace")
		descriptor.History = history
		descriptor.Facts = []resourcev2.FactField{{Name: "phase", Kind: resourcev2.FactKindString, Description: "", Track: track}}
		planned, state := ingestTypeOf(descriptor)
		require.Empty(t, state)
		return planned
	}

	base := plan(policy(false, "owner"), resourcev2.FactTrackChanges)

	assert.Equal(t, base, plan(policy(false, "owner"), resourcev2.FactTrackChanges), "the same declaration, read again from another catalog, is the same plan")
	assert.Equal(t, plan(nil, ""), plan(policy(false), ""), "a declaration that declares nothing is the same as none")
	assert.NotEqual(t, base, plan(policy(false, "owner", "*-hash"), resourcev2.FactTrackChanges), "a pattern more")
	assert.NotEqual(t, base, plan(policy(true, "owner"), resourcev2.FactTrackChanges), "a type that became sensitive")
	assert.NotEqual(t, base, plan(policy(false, "owner"), resourcev2.FactTrackLatest), "a fact that is tracked another way")

	descriptor := ingestTestType("pods", "namespace")
	descriptor.History = policy(false, "owner")
	held, _ := ingestTypeOf(descriptor)
	descriptor.History.WithholdLabelValues[0] = "changed in the catalog"
	assert.Equal(t, []string{"owner"}, held.history.WithholdLabelValues, "the plan holds no memory of the catalog")
}

func TestIngestAppliesTheJudgementOfTheSDKToEveryLabel(t *testing.T) {
	longKey := strings.Repeat("k", graphhistory.MaxNameBytes)
	for name, test := range map[string]struct {
		history  *resourcev2.HistoryPolicy
		labels   map[string]string
		recorded map[string]string
		withheld []string
	}{
		"a type that declares nothing records an ordinary label, and one whose value is empty": {
			labels: map[string]string{"app": "web", "empty": "", "app.kubernetes.io/name": "api"}, recorded: map[string]string{"app": "web", "empty": "", "app.kubernetes.io/name": "api"},
		},
		"a key that names a credential keeps its key and loses its value": {
			labels: map[string]string{"app": "web", "db-password": "x", "API_KEY": "y"}, recorded: map[string]string{"app": "web"}, withheld: []string{"API_KEY", "db-password"},
		},
		"a value that looks like a credential keeps its key and loses its value": {
			labels:   map[string]string{"a": "postgres://user:pw@db/x", "b": "password=hunter2", "c": "AKIAABCDEFGHIJKLMNOP", "d": "eyJhbGciOi.eyJzdWIi.sig", "e": "plain"},
			recorded: map[string]string{"e": "plain"}, withheld: []string{"a", "b", "c", "d"},
		},
		"a value that is too long, or holds a control character, is withheld": {
			labels:   map[string]string{"short": strings.Repeat("v", resourcev2.MaxHistoryLabelValueBytes), "long": strings.Repeat("v", resourcev2.MaxHistoryLabelValueBytes+1), "control": "a\x00b", "newline": "a\nb"},
			recorded: map[string]string{"short": strings.Repeat("v", resourcev2.MaxHistoryLabelValueBytes)}, withheld: []string{"control", "long", "newline"},
		},
		"a key that is empty, too long or holds a control character is no label": {
			labels: map[string]string{"": "v", "bad\x00": "v", "bad\x7f": "v", longKey + "x": "v", longKey: "v", "good": "v"}, recorded: map[string]string{longKey: "v", "good": "v"},
		},
		"a pattern of the plugin withholds the values of the keys it matches, whatever their case": {
			history:  &resourcev2.HistoryPolicy{Sensitive: false, WithholdLabelValues: []string{"owner", "example.com/*", "*-hash", "*contact*"}},
			labels:   map[string]string{"Owner": "a", "example.com/team": "b", "pod-template-hash": "c", "contact-email": "d", "my-contact": "e", "app": "web", "ownership": "f"},
			recorded: map[string]string{"app": "web", "ownership": "f"}, withheld: []string{"Owner", "contact-email", "example.com/team", "my-contact", "pod-template-hash"},
		},
		"a pattern that is a lone star withholds every value": {
			history: &resourcev2.HistoryPolicy{Sensitive: false, WithholdLabelValues: []string{"*"}}, labels: map[string]string{"app": "web", "empty": ""}, withheld: []string{"app", "empty"},
		},
		"a sensitive type records no label, not even by its key": {
			history: &resourcev2.HistoryPolicy{Sensitive: true, WithholdLabelValues: nil}, labels: map[string]string{"app": "web", "password": "x"},
		},
		"no label": {},
	} {
		typ := ingestTestType("pods", "namespace")
		typ.History = test.history
		planned, state := ingestTypeOf(typ)
		require.Empty(t, state, name)

		recorded, withheld := planned.graphLabels(test.labels)

		assert.Equal(t, test.recorded, recorded, name)
		assert.Equal(t, test.withheld, withheld, name+": the keys, sorted")
		for key := range recorded {
			assert.NotContains(t, withheld, key, name+": a label is recorded or withheld, never both")
		}
	}
}

func TestIngestRecordsNoMoreLabelsThanTheHistoryHoldsAndKeepsTheFirstByKey(t *testing.T) {
	labels := make(map[string]string, 3*graphhistory.MaxLabels)
	for i := range 3 * graphhistory.MaxLabels {
		value := "v"
		if i%2 == 1 {
			value = "ghp_" + strings.Repeat("a", 20) // withheld
		}
		labels[fmt.Sprintf("k%03d", i)] = value
	}
	typ := ingestTestType("pods", "namespace")
	planned, _ := ingestTypeOf(typ)

	recorded, withheld := planned.graphLabels(labels)

	assert.Equal(t, graphhistory.MaxLabels, len(recorded)+len(withheld), "the labels that are recorded and the ones that are withheld are together no more than the history holds")
	assert.Contains(t, recorded, "k000", "the first by the order of the keys are kept")
	assert.Contains(t, withheld, "k001")
	assert.NotContains(t, recorded, fmt.Sprintf("k%03d", graphhistory.MaxLabels))
	assert.True(t, slices.IsSorted(withheld))
	upsert := graphhistory.Upsert{Name: "web-0", Labels: recorded, WithheldLabels: withheld}
	assert.NoError(t, upsert.Validate())
}

// ingestDigestOf projects a member of the pods that [ingestDeclaredPods] plans, and returns its digest.
func ingestDigestOf(t *testing.T, typ ingestType, profile boundsProfile, claimed []string) ingestDigest {
	t.Helper()
	upsert, _, changing, ok := typ.upsertOf(profile.member(t))
	require.True(t, ok)
	typ.attach(&upsert, "env-1", graphextract.Member{Body: []byte(profile.body)}, nil, claimed)
	return digestOf(&upsert, changing)
}

func TestIngestDigestSaysWhatAVersionIsMadeOf(t *testing.T) {
	typ := ingestDeclaredPods(t, []resourcev2.FactField{
		{Name: "phase", Kind: resourcev2.FactKindString, Description: "", Track: resourcev2.FactTrackChanges},
		{Name: "restarts", Kind: resourcev2.FactKindNumber, Description: "", Track: resourcev2.FactTrackLatest},
	}, &resourcev2.HistoryPolicy{Sensitive: false, WithholdLabelValues: []string{"owner"}})
	claimed := typ.origins()
	body := func(targets ...string) string {
		quoted := make([]string, len(targets))
		for i, target := range targets {
			quoted[i] = `"` + target + `"`
		}
		return `{"metadata":{"namespace":"shop"},"spec":{"configs":[` + strings.Join(quoted, ",") + `]}}`
	}
	revision := "rv-1"
	base := boundsProfile{
		name: "web-0", namespace: "shop", incarnation: new("uid-1"), revision: &revision, body: body("cfg-a"),
		labels: map[string]string{"app": "web", "owner": "alice"},
		facts:  map[string]resourcev2.FactValue{"phase": resourcev2.StringFact("Running"), "restarts": resourcev2.NumberFact(1)},
	}
	with := func(change func(*boundsProfile)) boundsProfile {
		profile := base
		profile.labels, profile.facts = maps.Clone(base.labels), maps.Clone(base.facts)
		change(&profile)
		return profile
	}
	digest := ingestDigestOf(t, typ, base, claimed)

	for name, profile := range map[string]boundsProfile{
		"the same member":                     base,
		"another revision, which is evidence": with(func(p *boundsProfile) { p.revision = new("rv-2") }),
		"a counter that moved":                with(func(p *boundsProfile) { p.facts["restarts"] = resourcev2.NumberFact(99) }),
		"a withheld value that changed":       with(func(p *boundsProfile) { p.labels["owner"] = "bob" }),
		"a withheld value that is empty":      with(func(p *boundsProfile) { p.labels["owner"] = "" }),
		"a fact that is never recorded":       with(func(p *boundsProfile) { p.facts["icon"] = resourcev2.StringFact("a.png") }),
		"a body that differs where nothing is read": with(func(p *boundsProfile) {
			p.body = `{"metadata":{"namespace":"shop"},"spec":{"configs":["cfg-a"],"other":1}}`
		}),
	} {
		assert.Equal(t, digest, ingestDigestOf(t, typ, profile, claimed), name+": the history would hold one version for both")
	}
	for name, profile := range map[string]boundsProfile{
		"a fact whose changes are versions":  with(func(p *boundsProfile) { p.facts["phase"] = resourcev2.StringFact("Failed") }),
		"a label whose value is recorded":    with(func(p *boundsProfile) { p.labels["app"] = "api" }),
		"a label added":                      with(func(p *boundsProfile) { p.labels["tier"] = "front" }),
		"a withheld label added":             with(func(p *boundsProfile) { p.labels["pod-owner"] = "x"; p.labels["api_token"] = "y" }),
		"a withheld label gone":              with(func(p *boundsProfile) { delete(p.labels, "owner") }),
		"a value that came to be withheld":   with(func(p *boundsProfile) { p.labels["app"] = "ghp_" + strings.Repeat("a", 20) }),
		"another incarnation":                with(func(p *boundsProfile) { p.incarnation = new("uid-2") }),
		"an edge that moved":                 with(func(p *boundsProfile) { p.body = body("cfg-b") }),
		"an edge more":                       with(func(p *boundsProfile) { p.body = body("cfg-a", "cfg-b") }),
		"a fact that was not derived before": with(func(p *boundsProfile) { delete(p.facts, "phase") }),
	} {
		assert.NotEqual(t, digest, ingestDigestOf(t, typ, profile, claimed), name+": something the history makes a version of differs")
	}
	assert.NotEqual(t, digest, ingestDigestOf(t, typ, base, append(slices.Clone(claimed), "uses:dropped")), "the origins the member claims are part of what the history is told")
	assert.NotEqual(t, digest, ingestDigestOf(t, typ, base, nil), "and so is whether the member says anything of its edges")
	for range 20 {
		assert.Equal(t, digest, ingestDigestOf(t, typ, base, claimed), "the digest does not depend on the order a map is read in")
	}
}

func TestIngestRemembersOnlyWhatItNeedsOfAMember(t *testing.T) {
	typ := ingestDeclaredPods(t, []resourcev2.FactField{
		{Name: "phase", Kind: resourcev2.FactKindString, Description: "", Track: resourcev2.FactTrackChanges},
		{Name: "restarts", Kind: resourcev2.FactKindNumber, Description: "", Track: resourcev2.FactTrackLatest},
		{Name: "note", Kind: resourcev2.FactKindString, Description: "", Track: resourcev2.FactTrackLatest},
	}, nil)
	profile := boundsProfile{
		name: "web-0", namespace: "shop", incarnation: nil, revision: nil, labels: map[string]string{"app": "web"}, body: `{}`,
		facts: map[string]resourcev2.FactValue{"phase": resourcev2.StringFact("Running"), "restarts": resourcev2.NumberFact(3), "note": resourcev2.StringFact("n")},
	}

	_, held, changing, ok := typ.upsertOf(profile.member(t))

	require.True(t, ok)
	assert.JSONEq(t, `{"phase":"Running"}`, "{"+string(changing)+"}")
	assert.JSONEq(t, `{"note":"n","restarts":3}`, "{"+held.latest+"}", "of the facts it only the ones kept as last known, which a listing sends again")

	allChanging := ingestDeclaredPods(t, []resourcev2.FactField{{Name: "phase", Kind: resourcev2.FactKindString, Description: "", Track: resourcev2.FactTrackChanges}}, nil)
	_, held, _, ok = allChanging.upsertOf(profile.member(t))
	require.True(t, ok)
	assert.Empty(t, held.latest, "a type whose facts all make versions has nothing to remember of them but the digest")
	sensitive := ingestDeclaredPods(t, []resourcev2.FactField{{Name: "phase", Kind: resourcev2.FactKindString, Description: "", Track: resourcev2.FactTrackChanges}}, &resourcev2.HistoryPolicy{Sensitive: true, WithholdLabelValues: nil})
	_, held, changing, ok = sensitive.upsertOf(profile.member(t))
	require.True(t, ok)
	assert.Empty(t, held.latest)
	assert.Empty(t, changing, "a sensitive type records no fact")
}

func TestIngestFactsOfEveryTrackingTogetherStayWithinTheBoundOfTheAttributes(t *testing.T) {
	var declared []resourcev2.FactField
	values := make(map[string]resourcev2.FactValue)
	for i := range 12 {
		name := fmt.Sprintf("fact%02d", i)
		track := resourcev2.FactTrackChanges
		if i%2 == 1 {
			track = resourcev2.FactTrackLatest
		}
		declared = append(declared, resourcev2.FactField{Name: name, Kind: resourcev2.FactKindString, Description: "", Track: track})
		values[name] = resourcev2.StringFact(strings.Repeat("v", maxGraphIngestFactBytes-2))
	}
	typ := ingestDeclaredPods(t, declared, nil)
	profile := boundsProfile{name: "web-0", namespace: "shop", incarnation: nil, revision: nil, labels: nil, body: `{}`, facts: values}

	upsert, held, changing, ok := typ.upsertOf(profile.member(t))

	require.True(t, ok)
	require.NoError(t, upsert.Validate())
	assert.LessOrEqual(t, len(upsert.Attributes), maxGraphIngestAttributeBytes, "the facts of both kinds together are the attributes, and they are within their bound")
	assert.Equal(t, 3, strings.Count(string(upsert.Attributes), `"fact`), "the first facts that fit are kept, whichever way they are tracked: three of about a kilobyte in four")
	assert.NotEmpty(t, changing)
	assert.NotEmpty(t, held.latest)
	assert.LessOrEqual(t, len(changing)+len(held.latest), len(upsert.Attributes), "what the source remembers is part of what it sent")
}

func TestIngestSaysWhatItRecordsOfTheDetailsOfATypeOnlyWhenItFollowsTheType(t *testing.T) {
	ingest := newGraphIngest(nil, newIngestSink(), &ingestSettings{}, logging.NewNop(), &ingestFakeClock{})
	key := ingestConnectionKey{pluginID: "p1", connection: "conn-1"}
	ingest.connections[key] = &ingestConnection{
		key: key, handles: map[string]graphhistory.Environment{"pods": "env-1"},
		plan: ingestPlan{
			revision: "r1", unrecorded: nil,
			types:   []ingestType{{typ: "pods", details: GraphHistoryDetailsSensitive, scopes: ingestScopes{mode: ingestScopeWhole}}},
			skipped: []ingestSkip{{typ: "events", state: GraphHistoryTypeNoEnvironment}},
		},
	}

	recording := ingest.recording("p1", "conn-1")

	require.Len(t, recording.Types, 2)
	skipped, err := json.Marshal(recording.Types[0])
	require.NoError(t, err)
	assert.JSONEq(t, `{"type":"events","state":"noEnvironment","partial":false}`, string(skipped), "a type that is not followed says nothing of its details")
	followed, err := json.Marshal(recording.Types[1])
	require.NoError(t, err)
	assert.JSONEq(t, `{"type":"pods","state":"starting","partial":false,"details":"sensitive"}`, string(followed), "and one that is followed says them")
}
