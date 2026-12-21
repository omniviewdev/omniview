package resource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func actionGraphSources(t *testing.T, rig *ingestRig) (scriptedSourceOpen, scriptedSourceOpen) {
	t.Helper()
	rig.sink.setClock(graphhistory.InstantOf(rig.clock.Now().Add(time.Hour)))
	rig.ingest.connectionReady("p1", "conn-1")
	node, pod := rig.open(t, "nodes"), rig.open(t, "pods")
	ingestSnapshot(node, resourcev2.EnumerationExhausted, ingestObservation(node, "worker", "worker-uid", map[string]resourcev2.Value{}, nil))
	ingestSnapshot(pod, resourcev2.EnumerationExhausted)
	waitActionGraphSources(t, rig, "nodes", "pods")
	return node, pod
}

func waitActionGraphSources(t *testing.T, rig *ingestRig, types ...string) {
	t.Helper()
	held := rig.ingest.connection("p1", "conn-1")
	require.NotNil(t, held)
	require.Eventually(t, func() bool {
		_, _, sources := held.decided()
		for _, typ := range types {
			source := sources[typ]
			if source == nil {
				return false
			}
			if _, observing := source.observing(); !observing {
				return false
			}
		}
		return true
	}, 2*time.Second, time.Millisecond)
}

func actionGraphStart(rig *ingestRig, target resourcev2.ReadTarget, runID string) actions.RunStart {
	return actions.RunStart{
		RunID: runID, PluginID: "p1", ActorKind: "person", Started: rig.clock.Now(),
		DescriptorDigest: strings.Repeat("a", 64), ParamsHash: strings.Repeat("b", 64),
		Request: resourcev2.ActionRequest{
			Route: target.Route, Action: "drain",
			Reference: resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
				Provider: target.Provider, Authority: target.Authority, Type: target.Type, ID: "worker",
			}, Incarnation: new("worker-uid")},
		},
	}
}

func shutdownActionGraph(t *testing.T, ingest *GraphIngest) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	require.NoError(t, ingest.Shutdown(ctx))
}

func actionGraphFrame(t *testing.T, sequence *sdkaction.AffectedSequence, observer actions.RunObserver, frame sdkaction.AffectedFrame) {
	t.Helper()
	require.NoError(t, sequence.Accept(&frame))
	observer.Affected(&frame)
}

func TestGraphActionRunKeepsAcceptedReceiptsAcrossRetirement(t *testing.T) {
	namespaces, zones := []string{"blue / west"}, []string{"one+two"}
	scope := resourcev2.QueryScope{
		{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: &namespaces},
		{Dimension: "zone", Match: resourcev2.ScopeOneOf, Values: &zones},
	}
	rig := newIngestRig(t, scope, "namespace", "zone")
	node, _ := actionGraphSources(t, rig)
	start := actionGraphStart(rig, node.request.Target, "run-1")
	start.ActorKind, start.SessionLabel, start.RetryOf, start.ParentID = "agent", "a1b2c3d4", "first", "batch"
	start.Request.Input = resourcev2.Value{Kind: "string", String: "private request input"}
	observer := rig.ingest.BindActionRun(t.Context(), start)
	require.NotNil(t, observer)
	pod := sdkaction.AffectedResource{
		Type: "pods", ID: "reused-name", Incarnation: "first-uid", Disposition: sdkaction.DispositionUncertain,
		Scope: []sdkaction.AffectedScope{{Dimension: "namespace", Value: "blue / west"}, {Dimension: "zone", Value: "one+two"}},
	}
	var seq sdkaction.AffectedSequence
	actionGraphFrame(t, &seq, observer, sdkaction.AffectedFrame{Sequence: 1, Resources: []sdkaction.AffectedResource{pod}})
	pod.Disposition = sdkaction.DispositionAccepted
	recreated := pod
	recreated.Incarnation, recreated.Disposition = "replacement-uid", sdkaction.DispositionUncertain
	actionGraphFrame(t, &seq, observer, sdkaction.AffectedFrame{Sequence: 2, Resources: []sdkaction.AffectedResource{pod, recreated}})
	_, writes := rig.sink.actions()
	require.Zero(t, writes, "receipt delivery does not write to history")

	registerMockPlugin(rig.ctrl, "p1", rig.provider)
	pod.Incarnation = "retired-uid"
	actionGraphFrame(t, &seq, observer, sdkaction.AffectedFrame{Sequence: 3, Resources: []sdkaction.AffectedResource{pod}})
	observer.Finish(sdkaction.OutcomeUnknown)
	observer.Finish(sdkaction.OutcomeSucceeded)
	shutdownActionGraph(t, rig.ingest)

	runs, writes := rig.sink.actions()
	require.Equal(t, 1, writes)
	require.Len(t, runs, 1)
	run := runs[0]
	assert.Equal(t, "unknown", run.Outcome)
	assert.True(t, run.Incomplete)
	assert.Equal(t, "agent", run.ActorKind)
	assert.Equal(t, "a1b2c3d4", run.SessionLabel)
	assert.Nil(t, run.Origin)
	assert.Equal(t, graphhistory.InstantOf(start.Started), run.Started)
	assert.Equal(t, graphhistory.InstantOf(start.Started.Add(time.Hour)), run.Admitted)
	assert.Equal(t, "first", run.RetryOf)
	assert.Equal(t, "batch", run.ParentID)
	podRef := graphhistory.Ref{Environment: "env-1", Type: "pods", Scope: "namespace=blue+%2F+west&zone=one%2Btwo", Name: "reused-name"}
	assert.Equal(t, []graphhistory.ActionLink{
		{Node: graphhistory.Ref{Environment: "env-1", Type: "nodes", Name: "worker"}, Incarnation: "worker-uid", Role: graphhistory.ActionRoleTarget},
		{Node: podRef, Incarnation: "first-uid", Role: graphhistory.ActionRoleAffected, Disposition: graphhistory.ActionDispositionAccepted},
		{Node: podRef, Incarnation: "replacement-uid", Role: graphhistory.ActionRoleAffected, Disposition: graphhistory.ActionDispositionUncertain},
	}, run.Links)
}

// The fixture's ordinary sink shares an environment. Give a second cohort an
// independent handle to test a single route that actually observes both.
type graphActionCohortSink struct{ *ingestSink }

func (s graphActionCohortSink) EnsureEnvironment(ctx context.Context, spec graphhistory.EnvironmentSpec) (graphhistory.Environment, error) {
	environment, err := s.ingestSink.EnsureEnvironment(ctx, spec)
	if spec.Fingerprints[0].Value == "uid-2" {
		return "env-2", err
	}
	return environment, err
}

func TestGraphActionRunUsesObservedEnvironmentAndExactAuthority(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	catalogue := rig.provider.currentCatalog()
	rig.provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog, err := catalogue(ctx, request)
		if err != nil {
			return catalog, err
		}
		workloads, servers := catalog.Types[0], catalog.Types[1]
		workloads.Type, workloads.Environment = "workloads", ingestTestEnvironment("uid-2")
		servers.Type, servers.Environment = "servers", ingestTestEnvironment("uid-2")
		catalog.Types = append(catalog.Types, workloads, servers)
		return catalog, nil
	})
	rig.provider.set("r1", map[string][]resourcev2.RelationshipDescriptor{
		"pods":      {ingestDeclared(resourcev2.RelRunsOn, "nodes", resourcev2.EdgeOutgoing, ingestFieldPath("spec.nodeName"))},
		"workloads": {ingestDeclared(resourcev2.RelRunsOn, "servers", resourcev2.EdgeOutgoing, ingestFieldPath("spec.nodeName"))},
	})
	rig.ingest = newGraphIngest(rig.ctrl, graphActionCohortSink{rig.sink}, rig.settings, logging.NewNop(), rig.clock)
	rig.ctrl.graphIngest.Store(rig.ingest)
	node, _ := actionGraphSources(t, rig)
	workload, server := rig.open(t, "workloads"), rig.open(t, "servers")
	ingestSnapshot(workload, resourcev2.EnumerationExhausted)
	ingestSnapshot(server, resourcev2.EnumerationExhausted)
	waitActionGraphSources(t, rig, "workloads", "servers")

	start := actionGraphStart(rig, server.request.Target, "run-2")
	foreign := start
	foreign.Request.Reference.Address.Authority = node.request.Target.Authority
	// Distinct types on this fixture have independently assigned authority.
	require.NotEqual(t, start.Request.Reference.Address.Authority, foreign.Request.Reference.Address.Authority)
	require.Nil(t, rig.ingest.BindActionRun(t.Context(), foreign))
	foreign = start
	foreign.PluginID = "other-plugin"
	require.Nil(t, rig.ingest.BindActionRun(t.Context(), foreign))
	stale := context.WithValue(t.Context(), sourceEpochKey{}, sourceEpochSnapshot{Connection: "old-route"})
	require.Nil(t, rig.ingest.BindActionRun(stale, start))

	// The type target has no object identity. An observed sibling in the same
	// environment may be affected, but the independently observed node cannot.
	start.Request.Reference = resourcev2.ResourceReference{}
	start.Request.TypeTarget = &resourcev2.TypeActionTarget{
		Provider: server.request.Target.Provider, Authority: server.request.Target.Authority, Type: "servers",
	}
	observer := rig.ingest.BindActionRun(t.Context(), start)
	require.NotNil(t, observer)
	var seq sdkaction.AffectedSequence
	actionGraphFrame(t, &seq, observer, sdkaction.AffectedFrame{Sequence: 1, Resources: []sdkaction.AffectedResource{
		{Type: "nodes", ID: "worker", Incarnation: "worker-uid", Disposition: sdkaction.DispositionAccepted},
		{Type: "workloads", ID: "job", Incarnation: "job-uid", Disposition: sdkaction.DispositionAccepted},
	}})
	actionGraphFrame(t, &seq, observer, sdkaction.AffectedFrame{Sequence: 2, Final: true})
	observer.Finish(sdkaction.OutcomeSucceeded)
	shutdownActionGraph(t, rig.ingest)

	runs, _ := rig.sink.actions()
	require.Len(t, runs, 1)
	assert.Equal(t, graphhistory.Environment("env-2"), runs[0].Environment)
	assert.True(t, runs[0].Incomplete, "a receipt from a different environment was left out")
	assert.Equal(t, []graphhistory.ActionLink{{
		Node: graphhistory.Ref{Environment: "env-2", Type: "workloads", Name: "job"}, Incarnation: "job-uid",
		Role: graphhistory.ActionRoleAffected, Disposition: graphhistory.ActionDispositionAccepted,
	}}, runs[0].Links)
}

func TestGraphActionRunReportsMissingObservedCoverage(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	rig.ingest.connectionReady("p1", "conn-1")
	node, _ := rig.open(t, "nodes"), rig.open(t, "pods")
	start := actionGraphStart(rig, node.request.Target, "starting")
	start.ActorKind, start.SessionLabel = "agent", "a1b2c3d4"
	foreign := start
	foreign.Request.Reference.Address.Authority = "not-the-admitted-authority"
	require.Nil(t, rig.ingest.BindActionRun(t.Context(), foreign))
	require.Nil(t, rig.ingest.BindActionRun(t.Context(), start))

	emitter, ok := rig.ctrl.emitter.(*recordingEmitter)
	require.True(t, ok)
	events := emitter.EventsWithKey("activity/observation-error")
	require.Len(t, events, 1, "a verified attempt lost to startup reports history loss; an unmatched address does not")
	runs, writes := rig.sink.actions()
	assert.Empty(t, runs)
	assert.Zero(t, writes, "no environment is guessed from an opening source")
}

func TestGraphActionRunRecordsCallerCancellationWithCurrentNativeProof(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	node, _ := actionGraphSources(t, rig)
	start := actionGraphStart(rig, node.request.Target, "canceled")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	observer := rig.ingest.BindActionRun(ctx, start)
	require.NotNil(t, observer)
	observer.Finish(sdkaction.OutcomeCancelled)

	stale := context.WithValue(ctx, sourceEpochKey{}, sourceEpochSnapshot{Connection: "old-route"})
	require.Nil(t, rig.ingest.BindActionRun(stale, start), "detaching cancellation does not detach native provenance")
	shutdownActionGraph(t, rig.ingest)
	runs, _ := rig.sink.actions()
	require.Len(t, runs, 1)
	assert.Equal(t, "cancelled", runs[0].Outcome)
	assert.Equal(t, "person", runs[0].ActorKind)
	assert.Empty(t, runs[0].SessionLabel)
	assert.Nil(t, runs[0].Origin)
	assert.False(t, runs[0].Incomplete, "cancellation alone does not prove missing receipts")
	require.Len(t, runs[0].Links, 1)
	assert.Equal(t, "worker-uid", runs[0].Links[0].Incarnation)
}

func TestGraphActionRunNeedsAnExactObservedIdentityAndFinalWatermark(t *testing.T) {
	namespaces, zones := []string{"north"}, []string{"zone"}
	scope := resourcev2.QueryScope{
		{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: &namespaces},
		{Dimension: "zone", Match: resourcev2.ScopeOneOf, Values: &zones},
	}
	rig := newIngestRig(t, scope, "namespace", "zone")
	_, pod := actionGraphSources(t, rig)
	start := actionGraphStart(rig, pod.request.Target, "complete")
	start.Request.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "zone", Value: "zone"}, {Dimension: "namespace", Value: "north"}}
	excluded := start
	excluded.Request.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "south"}, {Dimension: "zone", Value: "zone"}}
	require.Nil(t, rig.ingest.BindActionRun(t.Context(), excluded), "same route and type do not imply the requested scope is observed")

	complete := rig.ingest.BindActionRun(t.Context(), start)
	require.NotNil(t, complete)
	receipts := []sdkaction.AffectedResource{{
		Type: "pods", ID: "retained-pod", Incarnation: "retained-uid", Disposition: sdkaction.DispositionAccepted,
		Scope: []sdkaction.AffectedScope{{Dimension: "namespace", Value: "north"}, {Dimension: "zone", Value: "zone"}},
	}}
	var seq sdkaction.AffectedSequence
	actionGraphFrame(t, &seq, complete, sdkaction.AffectedFrame{Sequence: 1, Resources: receipts})
	actionGraphFrame(t, &seq, complete, sdkaction.AffectedFrame{Sequence: 2, Final: true})
	complete.Finish(sdkaction.OutcomeSucceeded)

	for _, mode := range []struct {
		runID     string
		streaming bool
	}{
		{runID: "target-only", streaming: false},
		{runID: "nonreporting-stream", streaming: true},
	} {
		start.RunID = mode.runID
		start.Request.ExpectedDescriptor = &sdkaction.Descriptor{
			ID: start.Request.Action, Label: "Drain", Scope: sdkaction.ScopeInstance,
			Effect: sdkaction.EffectWrite, Streaming: mode.streaming,
		}
		observer := rig.ingest.BindActionRun(t.Context(), start)
		require.NotNil(t, observer)
		observer.Finish(sdkaction.OutcomeSucceeded)
	}

	start.RunID = "no-watermark"
	missing := rig.ingest.BindActionRun(t.Context(), start)
	require.NotNil(t, missing)
	seq = sdkaction.AffectedSequence{}
	actionGraphFrame(t, &seq, missing, sdkaction.AffectedFrame{Sequence: 1, Resources: receipts})
	missing.Finish(sdkaction.OutcomeSucceeded)

	start.RunID = "scope-loss"
	filtered := rig.ingest.BindActionRun(t.Context(), start)
	require.NotNil(t, filtered)
	seq = sdkaction.AffectedSequence{}
	actionGraphFrame(t, &seq, filtered, sdkaction.AffectedFrame{Sequence: 1, Resources: []sdkaction.AffectedResource{
		{Type: "pods", ID: "out-of-scope", Incarnation: "uid-1", Disposition: sdkaction.DispositionAccepted,
			Scope: []sdkaction.AffectedScope{{Dimension: "namespace", Value: "south"}, {Dimension: "zone", Value: "zone"}}},
		{Type: "pods", ID: "no-zone", Incarnation: "uid-2", Disposition: sdkaction.DispositionAccepted,
			Scope: []sdkaction.AffectedScope{{Dimension: "namespace", Value: "north"}}},
	}})
	actionGraphFrame(t, &seq, filtered, sdkaction.AffectedFrame{Sequence: 2, Final: true})
	filtered.Finish(sdkaction.OutcomeSucceeded)
	shutdownActionGraph(t, rig.ingest)

	runs, _ := rig.sink.actions()
	require.Len(t, runs, 5)
	assert.False(t, runs[0].Incomplete, "the receipt sequence reached its watermark")
	require.Len(t, runs[0].Links, 2)
	for _, run := range runs[1:3] {
		assert.False(t, run.Incomplete, run.RunID)
		require.Len(t, run.Links, 1, run.RunID)
	}
	assert.True(t, runs[3].Incomplete, "a started sequence did not send its watermark")
	require.Len(t, runs[3].Links, 2)
	assert.Equal(t, "retained-uid", runs[3].Links[1].Incarnation)
	assert.True(t, runs[4].Incomplete, "a watermark cannot undo rejected receipt evidence")
	require.Len(t, runs[4].Links, 1)
	for _, run := range runs {
		assert.Equal(t, "namespace=north&zone=zone", run.Links[0].Node.Scope)
		assert.Equal(t, graphhistory.ActionRoleTarget, run.Links[0].Role)
		assert.Empty(t, run.Links[0].Disposition, "success does not imply target acceptance")
	}
}

func TestGraphActionRunUsesReturnedUIDOnlyForTheRequestedAddress(t *testing.T) {
	namespaces := []string{"north", "south"}
	scope := resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: &namespaces}}
	rig := newIngestRig(t, scope, "namespace")
	_, pod := actionGraphSources(t, rig)
	cases := []struct {
		id, originalUID, wantUID string
		alterReply               func(*resourcev2.ResourceReference)
		afterFinish              bool
	}{
		{id: "exact", wantUID: "deleted-uid"},
		{id: "known", originalUID: "known-uid", wantUID: "known-uid"},
		{id: "foreign-authority", alterReply: func(ref *resourcev2.ResourceReference) { ref.Address.Authority = "foreign" }},
		{id: "another-scope", alterReply: func(ref *resourcev2.ResourceReference) {
			ref.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "south"}}
		}},
		{id: "after-finish", afterFinish: true},
	}
	for _, tc := range cases {
		start := actionGraphStart(rig, pod.request.Target, tc.id)
		start.Request.Action = actions.DeleteActionID
		start.Request.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "north"}}
		start.Request.Reference.Incarnation = nil
		if tc.originalUID != "" {
			start.Request.Reference.Incarnation = new(tc.originalUID)
		}
		observer := rig.ingest.BindActionRun(t.Context(), start)
		require.NotNil(t, observer)
		binder, ok := observer.(interface {
			BindResultReference(resourcev2.ResourceReference)
		})
		require.True(t, ok)
		reply := start.Request.Reference
		reply.Incarnation = new("deleted-uid")
		if tc.alterReply != nil {
			tc.alterReply(&reply)
		}
		if tc.afterFinish {
			observer.Finish(sdkaction.OutcomeSucceeded)
			binder.BindResultReference(reply)
		} else {
			binder.BindResultReference(reply)
			observer.Finish(sdkaction.OutcomeSucceeded)
		}
	}
	shutdownActionGraph(t, rig.ingest)

	runs, _ := rig.sink.actions()
	require.Len(t, runs, len(cases))
	for i, run := range runs {
		tc := cases[i]
		require.Equal(t, tc.id, run.RunID)
		if tc.wantUID == "" {
			assert.Empty(t, run.Links, run.RunID)
			continue
		}
		assert.Equal(t, tc.wantUID, assertGraphActionTargetUID(t, run), run.RunID)
	}
}

func assertGraphActionTargetUID(t *testing.T, run graphhistory.ActionRun) string {
	t.Helper()
	require.Len(t, run.Links, 1)
	link := run.Links[0]
	assert.Equal(t, graphhistory.ActionRoleTarget, link.Role)
	assert.Empty(t, link.Disposition)
	assert.Equal(t, "namespace=north", link.Node.Scope)
	return link.Incarnation
}

func TestGraphActionRunBoundsReceiptCountAndEscapedBytes(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	node, _ := actionGraphSources(t, rig)
	for _, tc := range []struct {
		id, prefix string
		count      int
		batch      int
	}{
		{id: "link-bound", count: graphhistory.MaxActionLinks + 1, batch: 128},
		{id: "byte-bound", prefix: strings.Repeat("&", 500), count: 768, batch: 16},
	} {
		observer := rig.ingest.BindActionRun(t.Context(), actionGraphStart(rig, node.request.Target, tc.id))
		require.NotNil(t, observer)
		var seq sdkaction.AffectedSequence
		sequence := uint32(1)
		var resources [128]sdkaction.AffectedResource
		for first := 0; first < tc.count; first += tc.batch {
			frame := resources[:min(tc.batch, tc.count-first)]
			for i := range frame {
				frame[i] = sdkaction.AffectedResource{
					Type: "pods", ID: fmt.Sprintf("%s%d", tc.prefix, first+i), Incarnation: "uid",
					Disposition: sdkaction.DispositionAccepted,
				}
			}
			actionGraphFrame(t, &seq, observer, sdkaction.AffectedFrame{Sequence: sequence, Resources: frame})
			sequence++
		}
		actionGraphFrame(t, &seq, observer, sdkaction.AffectedFrame{Sequence: sequence, Final: true})
		observer.Finish(sdkaction.OutcomeSucceeded)
	}
	shutdownActionGraph(t, rig.ingest)

	runs, _ := rig.sink.actions()
	require.Len(t, runs, 2)
	assert.True(t, runs[0].Incomplete)
	require.Len(t, runs[0].Links, graphhistory.MaxActionLinks)
	assert.Equal(t, "4095", runs[0].Links[len(runs[0].Links)-1].Node.Name)
	assert.True(t, runs[1].Incomplete)
	encoded, err := json.Marshal(runs[1])
	require.NoError(t, err)
	assert.LessOrEqual(t, len(encoded), graphhistory.MaxActionRunBytes)
	assert.Greater(t, len(encoded), graphhistory.MaxActionRunBytes*9/10, "retain the prefix that fits")
	assert.Less(t, len(runs[1].Links), 769, "JSON expansion reached the byte bound before the link bound")
}

// The sink stamps a run with the instant at which it records it, and the stamp is part of the run once it is kept, so the budget that the host builds a run to has to
// count it. The run here is built to the bound to the byte: the links take the budget in steps of the most that a link takes, then of a medium link, and the last link takes what is left.
func TestGraphActionRunBuiltToTheByteBoundFitsOnceTheSinkHasStampedIt(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	node, _ := actionGraphSources(t, rig)
	start := actionGraphStart(rig, node.request.Target, "to-the-bound")
	start.ActorKind, start.SessionLabel = "automation", "grant-00"
	origin := access.Origin{
		Kind: "fix", CheckID: "fixture-check", CheckVersion: "1", FindingID: "finding-1", FixID: "repair",
		EvidenceHash: strings.Repeat("a", 64),
	}
	start.Origin = new(origin)
	observer := rig.ingest.BindActionRun(t.Context(), start)
	start.Origin.CheckID = "changed after admission"
	require.NotNil(t, observer)
	built, ok := observer.(*graphActionRun)
	require.True(t, ok)

	// A link of a name of n bytes of plain text takes base+n bytes, and one of the characters that JSON escapes to six bytes takes six for each.
	linkBytes := func(name string) int {
		return graphhistory.ActionLink{
			Node: graphhistory.Ref{Environment: built.environment, Type: "pods", Scope: "", Name: name}, Incarnation: "uid",
			Role: graphhistory.ActionRoleAffected, Disposition: graphhistory.ActionDispositionAccepted,
		}.EncodedBytes()
	}
	base := linkBytes("")
	longest := base + graphhistory.MaxNameBytes + 1 // the most that a link of plain text takes, with the comma that comes before it
	rig.ingest.actions.mu.Lock()
	left := graphhistory.MaxActionRunBytes - built.bytes
	rig.ingest.actions.mu.Unlock()

	var names []string
	take := func(name string) {
		names = append(names, name)
		left -= linkBytes(name) + 1
	}
	escaped := func(i int) string { return fmt.Sprintf("%s%05d", strings.Repeat("&", 500), i) }
	for i := 0; left > linkBytes(escaped(i))+1+longest; i++ {
		take(escaped(i))
	}
	for i := 0; left > longest; i++ {
		take(fmt.Sprintf("%0256d", i))
	}
	last := left - 1 - base
	require.True(t, last >= 1 && last <= graphhistory.MaxNameBytes, "the last link takes what is left: %d bytes of name", last)
	take(strings.Repeat("z", last))
	require.Zero(t, left)

	var seq sdkaction.AffectedSequence
	sequence := uint32(1)
	const batch = 16
	for first := 0; first < len(names); first += batch {
		var frame []sdkaction.AffectedResource
		for _, name := range names[first:min(first+batch, len(names))] {
			frame = append(frame, sdkaction.AffectedResource{Type: "pods", ID: name, Incarnation: "uid", Disposition: sdkaction.DispositionAccepted})
		}
		actionGraphFrame(t, &seq, observer, sdkaction.AffectedFrame{Sequence: sequence, Resources: frame})
		sequence++
	}
	actionGraphFrame(t, &seq, observer, sdkaction.AffectedFrame{Sequence: sequence, Final: true})
	rig.ingest.actions.mu.Lock()
	spent, incomplete := built.bytes, built.run.Incomplete
	rig.ingest.actions.mu.Unlock()
	require.Equal(t, graphhistory.MaxActionRunBytes, spent, "the budget of the run is spent to the byte")
	require.False(t, incomplete, "no link was left out for want of room")
	observer.Finish(sdkaction.OutcomeSucceeded)
	shutdownActionGraph(t, rig.ingest)

	runs, _ := rig.sink.actions()
	require.Len(t, runs, 1, "a sink that stamps the run keeps a run that was built to the bound")
	stamped := runs[0]
	assert.Equal(t, "automation", stamped.ActorKind)
	assert.Equal(t, "grant-00", stamped.SessionLabel)
	assert.Equal(t, new(graphhistory.ActionOrigin(origin)), stamped.Origin)
	stamped.Recorded = "9223372036854775807"
	require.NoError(t, stamped.Validate())
	assert.LessOrEqual(t, stamped.EncodedBytes(), graphhistory.MaxActionRunBytes)
	assert.Greater(t, stamped.EncodedBytes(), graphhistory.MaxActionRunBytes-64, "the run was built to the bound")
}

func TestGraphActionShutdownClosesOpenObserversWithoutGuessingOutcome(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	node, _ := actionGraphSources(t, rig)
	start := actionGraphStart(rig, node.request.Target, "inflight")
	observer := rig.ingest.BindActionRun(t.Context(), start)
	require.NotNil(t, observer)
	var seq sdkaction.AffectedSequence
	actionGraphFrame(t, &seq, observer, sdkaction.AffectedFrame{Sequence: 1, Resources: []sdkaction.AffectedResource{{
		Type: "pods", ID: "pod", Incarnation: "uid", Disposition: sdkaction.DispositionAccepted,
	}}})
	actionGraphFrame(t, &seq, observer, sdkaction.AffectedFrame{Sequence: 2, Final: true})

	known := rig.ingest.BindActionRun(t.Context(), actionGraphStart(rig, node.request.Target, "known"))
	require.NotNil(t, known)
	seq = sdkaction.AffectedSequence{}
	actionGraphFrame(t, &seq, known, sdkaction.AffectedFrame{Sequence: 1, Final: true})
	// Activity has observed a terminal outcome, but is still persisting it.
	reservable, ok := known.(interface{ ReserveFinish(sdkaction.Outcome) })
	require.True(t, ok)
	reservable.ReserveFinish(sdkaction.OutcomeSucceeded)
	pending := actionGraphStart(rig, node.request.Target, "revoked")
	revoked := make(chan struct{})
	pending.RevokedOutcome = func() sdkaction.Outcome {
		select {
		case <-revoked:
			return sdkaction.OutcomeCancelled
		default:
			return ""
		}
	}
	require.NotNil(t, rig.ingest.BindActionRun(t.Context(), pending))
	close(revoked)
	rig.clock.move(time.Minute)
	shutdownActionGraph(t, rig.ingest)
	observer.Finish(sdkaction.OutcomeSucceeded)
	known.Finish(sdkaction.OutcomeSucceeded)
	require.Nil(t, rig.ingest.BindActionRun(t.Context(), start))

	runs, writes := rig.sink.actions()
	require.Equal(t, 3, writes)
	byID := make(map[string]graphhistory.ActionRun, len(runs))
	for _, run := range runs {
		byID[run.RunID] = run
	}
	inflight := byID["inflight"]
	assert.Equal(t, "unknown", inflight.Outcome)
	assert.True(t, inflight.Incomplete, "unknown outcome remains incomplete even with a final watermark")
	require.Len(t, inflight.Links, 2)
	assert.Equal(t, graphhistory.ActionDispositionAccepted, inflight.Links[1].Disposition)
	terminal := byID["known"]
	assert.Equal(t, "succeeded", terminal.Outcome, "persist the known outcome even if Activity has not published it")
	assert.False(t, terminal.Incomplete)
	assert.Equal(t, graphhistory.InstantOf(start.Started), terminal.Finished, "shutdown does not change the terminal instant")
	assert.Equal(t, "cancelled", byID["revoked"].Outcome, "revoked predispatch is not an unknown native outcome")
	assert.False(t, byID["revoked"].Incomplete, "no provider receipts are missing when dispatch was revoked")
}

func waitActionSignal(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for graph action writer")
	}
}

// Pause after the bind has captured its observed environment but before it
// queues. The real clock never waits; the gate makes the race deterministic.
type graphActionBindClockGate struct {
	graphIngestSink
	entered, release chan struct{}
}

func (g graphActionBindClockGate) Clock() graphhistory.Instant {
	close(g.entered)
	<-g.release
	return g.graphIngestSink.Clock()
}

func TestGraphActionBindFencesOnlyItsOwnEnvironmentAndPolicy(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*ingestRig)
		record bool
	}{
		{name: "other environment cleared", record: true, change: func(rig *ingestRig) {
			rig.ingest.stopRecordingIn("env-other")
		}},
		{name: "promptness changed", record: true, change: func(rig *ingestRig) {
			rig.settings.level.Store(graphhistory.PromptnessEconomy)
			rig.ingest.SettingsChanged()
		}},
		{name: "own environment cleared", change: func(rig *ingestRig) {
			rig.ingest.stopRecordingIn("env-1")
		}},
		{name: "disabled and re-enabled", change: func(rig *ingestRig) {
			rig.settings.enabled.Store(false)
			rig.ingest.SettingsChanged()
			rig.settings.enabled.Store(true)
			rig.ingest.SettingsChanged()
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testGraphActionBindFence(t, tc.change, tc.record)
		})
	}
}

func testGraphActionBindFence(t *testing.T, change func(*ingestRig), record bool) {
	t.Helper()
	rig := newIngestRig(t, resourcev2.QueryScope{})
	entered, release := make(chan struct{}), make(chan struct{})
	gate := graphActionBindClockGate{graphIngestSink: rig.sink, entered: entered, release: release}
	rig.ingest = newGraphIngest(rig.ctrl, gate, rig.settings, logging.NewNop(), rig.clock)
	rig.ctrl.graphIngest.Store(rig.ingest)
	node, _ := actionGraphSources(t, rig)
	start := actionGraphStart(rig, node.request.Target, "binding")
	observer := make(chan actions.RunObserver, 1)
	go func() { observer <- rig.ingest.BindActionRun(t.Context(), start) }()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	waitActionSignal(t, entered)
	change(rig)
	close(release)
	select {
	case bound := <-observer:
		if record {
			require.NotNil(t, bound)
			bound.Finish(sdkaction.OutcomeSucceeded)
		} else {
			require.Nil(t, bound)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for graph binding")
	}
	shutdownActionGraph(t, rig.ingest)
	runs, _ := rig.sink.actions()
	if record {
		require.Len(t, runs, 1)
		assert.Equal(t, "binding", runs[0].RunID)
	} else {
		assert.Empty(t, runs)
	}
}

func TestGraphActionRunRecordingDisableDropsStaleQueueAndObservers(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	node, _ := actionGraphSources(t, rig)
	entered, canceled := make(chan struct{}), make(chan struct{})
	rig.sink.beforeAction = func(ctx context.Context, run graphhistory.ActionRun) error {
		if run.RunID == "writing" {
			close(entered)
			<-ctx.Done()
			close(canceled)
		}
		return ctx.Err()
	}
	write := rig.ingest.BindActionRun(t.Context(), actionGraphStart(rig, node.request.Target, "writing"))
	queued := rig.ingest.BindActionRun(t.Context(), actionGraphStart(rig, node.request.Target, "queued"))
	active := rig.ingest.BindActionRun(t.Context(), actionGraphStart(rig, node.request.Target, "active"))
	require.NotNil(t, write)
	require.NotNil(t, queued)
	require.NotNil(t, active)
	write.Finish(sdkaction.OutcomeSucceeded)
	waitActionSignal(t, entered)
	queued.Finish(sdkaction.OutcomeSucceeded)

	rig.settings.enabled.Store(false)
	rig.ingest.SettingsChanged()
	require.Nil(t, rig.ingest.BindActionRun(t.Context(), actionGraphStart(rig, node.request.Target, "excluded")))
	waitActionSignal(t, canceled)
	rig.settings.enabled.Store(true)
	rig.ingest.SettingsChanged()
	active.Finish(sdkaction.OutcomeSucceeded)
	shutdownActionGraph(t, rig.ingest)

	runs, writes := rig.sink.actions()
	assert.Equal(t, 1, writes, "neither the closed queue nor a stale observer writes after re-enable")
	assert.Empty(t, runs)
}

func TestGraphActionClearWaitsForWritesAndFencesOldObservers(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	details, _ := newDetails(t)
	rig.ingest.details = details
	node, _ := actionGraphSources(t, rig)
	entered, canceled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	released := false
	defer func() {
		if !released {
			close(release)
		}
	}()
	rig.sink.beforeAction = func(ctx context.Context, run graphhistory.ActionRun) error {
		if run.RunID == "writing" {
			close(entered)
			<-ctx.Done()
			close(canceled)
			<-release
		}
		return ctx.Err()
	}
	write := rig.ingest.BindActionRun(t.Context(), actionGraphStart(rig, node.request.Target, "writing"))
	older := rig.ingest.BindActionRun(t.Context(), actionGraphStart(rig, node.request.Target, "older"))
	require.NotNil(t, write)
	require.NotNil(t, older)
	write.Finish(sdkaction.OutcomeSucceeded)
	waitActionSignal(t, entered)

	require.NoError(t, details.claimClear("p1", "conn-1", nil, detailsAt(0)))
	stopped := make(chan struct{})
	go func() {
		rig.ingest.stopRecordingIn("env-1")
		close(stopped)
	}()
	waitActionSignal(t, canceled)
	select {
	case <-stopped:
		t.Fatal("clearing crossed an unfinished action history write")
	default:
	}
	close(release)
	released = true
	waitActionSignal(t, stopped)
	pass, pending := details.nextClear(nil)
	require.True(t, pending)
	require.True(t, stepClear(details, pass, 0, true, detailsAt(1)))
	older.Finish(sdkaction.OutcomeSucceeded)
	shutdownActionGraph(t, rig.ingest)

	runs, writes := rig.sink.actions()
	assert.Equal(t, 1, writes, "an old observer cannot write past a completed clear")
	assert.Empty(t, runs)
}

func TestGraphActionRunReportsDurabilityLossWithoutReplay(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	node, _ := actionGraphSources(t, rig)
	rig.sink.beforeAction = func(context.Context, graphhistory.ActionRun) error {
		return errors.New("private failure path")
	}
	observer := rig.ingest.BindActionRun(t.Context(), actionGraphStart(rig, node.request.Target, "failed-durability"))
	require.NotNil(t, observer)
	observer.Finish(sdkaction.OutcomeSucceeded)
	shutdownActionGraph(t, rig.ingest)

	runs, writes := rig.sink.actions()
	assert.Empty(t, runs)
	assert.Equal(t, 1, writes, "no write retry")
	emitter, ok := rig.ctrl.emitter.(*recordingEmitter)
	require.True(t, ok)
	events := emitter.EventsWithKey("activity/observation-error")
	require.Len(t, events, 1)
	require.Len(t, events[0].Data, 1)
	payload, err := json.Marshal(events[0].Data[0])
	require.NoError(t, err)
	assert.JSONEq(t, `{"id":"failed-durability","pluginID":"p1","message":"Resource history could not record this action. This does not change its execution outcome."}`, string(payload))
}
