package resource

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

func checkObservedResource(t *testing.T, target resourcev2.ReadTarget, ref resourcev2.ResourceReference) graphquery.Resource {
	t.Helper()
	address, err := resourcev2.AddressKey(ref.Address)
	require.NoError(t, err)
	return graphquery.Resource{
		PluginID: "p1", AddressKey: address,
		Subject: resourcev2.Subject{Route: target.Route, Reference: &ref},
	}
}

func TestGraphCheckObservationFollowsNativeFactsAcrossHistoryRepeats(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	engine := rig.ingest.EnableChecks(t.Context())
	loadIngestCheck(t, engine, "p1", "p1", "pods")
	_, opened := ingestBaselineOfBoth(t, rig)
	target := opened.request.Target
	gc := rig.ingest.checks
	connection := rig.ingest.connection("p1", target.Route.Connection).checkConnection()
	wantIngestCheck(t, rig, connection, "p1", "uid-1")
	query := checks.Query{Connection: connection.ID}
	found := engine.Findings(query)
	key := found.At(0).Key
	original, ok := gc.feed.lookup(connection, target.Type, key)
	require.True(t, ok)
	require.True(t, original.Durable)
	require.Nil(t, original.Body)
	require.Empty(t, original.BodyRevision)
	resource := checkObservedResource(t, target, original.Reference)
	warning := checks.Badge{Count: 1, Severity: severity.Warning}
	require.Equal(t, warning, gc.badge(resource))

	row := func(name, uid, phase string) resourcev2.SourceObservation {
		return ingestObservationFacts(opened, name, uid, ingestNodeName("node-1"), map[string]string{"app": "web"},
			map[string]resourcev2.FactValue{testPhase: resourcev2.StringFact(phase)})
	}
	// The sibling in the same native batch lets the test wait for the body
	// change to pass through the adapter without relying on a clock delay.
	bodyOnly := row("pod-1", "uid-1", "Running")
	bodyOnly.Record.Body.Map["other"] = resourcev2.Value{Kind: "string", String: "not a fact"}
	ingestChanged(opened, bodyOnly, row("other", "sibling", "Stopped"))
	require.Eventually(t, func() bool {
		var count int
		err := gc.feed.Subjects(t.Context(), connection, target.Type, func(batch []checks.Subject) bool {
			count += len(batch)
			return true
		})
		return err == nil && count == 2
	}, 5*time.Second, time.Millisecond)
	held, ok := gc.feed.lookup(connection, target.Type, key)
	require.True(t, ok)
	require.Equal(t, original.Version, held.Version)
	require.Equal(t, warning, gc.badge(resource))

	// Phase is kept as last known by this declaration. The history writes no
	// new version, but the check must see the changed typed fact immediately.
	ingestChanged(opened, row("pod-1", "uid-1", "Stopped"))
	require.Eventually(t, func() bool { return engine.Findings(query).Len() == 0 }, 5*time.Second, time.Millisecond)
	stopped, ok := gc.feed.lookup(connection, target.Type, key)
	require.True(t, ok)
	require.Greater(t, stopped.Version, original.Version)
	require.Equal(t, 1, rig.sink.versions(target.Type, "pod-1"))
	require.Zero(t, gc.badge(resource))
	phase, present := original.Facts.Lookup(testPhase)
	require.True(t, present)
	require.Equal(t, resourcev2.StringFact("Running"), phase, "the borrowed observation was not mutated")

	ingestChanged(opened, row("pod-1", "uid-1", "Running"))
	wantIngestCheck(t, rig, connection, "p1", "uid-1")
	prior, ok := gc.feed.lookup(connection, target.Type, key)
	require.True(t, ok)
	replacement := row("pod-1", "uid-2", "Running")
	ingestChanged(opened, replacement)
	wantIngestCheck(t, rig, connection, "p1", "uid-2")
	current, ok := gc.feed.lookup(connection, target.Type, key)
	require.True(t, ok, "the durable key survives recreation")
	require.Greater(t, current.Version, prior.Version)
	require.Zero(t, gc.badge(resource))
	live := checkObservedResource(t, target, replacement.Record.Reference)
	require.Equal(t, warning, gc.badge(live))

	// The engine's host facts include metadata, independently of the
	// provider fact set. A labels-only change needs a new confirmation.
	renamed := row("pod-1", "uid-2", "Running")
	renamed.Metadata.Labels["app"] = "other"
	ingestChanged(opened, renamed)
	require.Eventually(t, func() bool {
		subject, retained := gc.feed.lookup(connection, target.Type, key)
		return retained && subject.Version > current.Version && gc.badge(live) == warning
	}, 5*time.Second, time.Millisecond)

	// The native removal names an address, not the durable finding key.
	sourceSend(opened.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{
		Kind: resourcev2.SourceChangeRemove, Reference: &replacement.Record.Reference,
	}}}})
	require.Eventually(t, func() bool { return engine.Findings(query).Len() == 0 }, 5*time.Second, time.Millisecond)
	_, ok = gc.feed.lookup(connection, target.Type, key)
	require.False(t, ok)
	require.Zero(t, gc.badge(live))
}

func TestGraphCheckObservationRejectsSupersededReceiptBeforeEvaluation(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	engine := rig.ingest.EnableChecks(t.Context())
	loadIngestCheck(t, engine, "p1", "p1", "pods")
	_, opened := ingestBaselineOfBoth(t, rig)
	target := opened.request.Target
	c := rig.ingest.connection("p1", target.Route.Connection)
	connection := c.checkConnection()
	wantIngestCheck(t, rig, connection, "p1", "uid-1")
	ref := sourceTestRecord(target, "pod-1", "uid-1").Reference
	resource := checkObservedResource(t, target, ref)
	require.Equal(t, 1, rig.ingest.checks.badge(resource).Count)

	// Keep engine and feed on the first version until the native source
	// commits the replacement. Do not depend on the history writer's timing.
	_, _, sources := c.decided()
	source := sources[target.Type]
	source.watching.Lock()
	session := source.observed.action.interest.session
	receipt := source.checked.positions[resource.AddressKey].receipt
	source.watching.Unlock()
	c.checkPass.Lock()
	defer c.checkPass.Unlock()
	ingestChanged(opened, ingestObservationFacts(opened, "pod-1", "uid-1", ingestNodeName("node-1"), map[string]string{"app": "changed"},
		map[string]resourcev2.FactValue{testPhase: resourcev2.StringFact("Stopped")}))
	require.Eventually(t, func() bool {
		session.mu.Lock()
		defer session.mu.Unlock()
		row, present := session.members[resource.AddressKey]
		return present && row.header.memberRevision != receipt
	}, 5*time.Second, time.Millisecond)
	require.Equal(t, 1, engine.Findings(checks.Query{Connection: connection.ID}).Len())
	require.Zero(t, rig.ingest.checks.badge(resource), "an outstanding verdict is not about the current native row")
}

func TestGraphCheckObservationRequiresExactScopedAddress(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{{Dimension: "zone", Match: resourcev2.ScopeAny}}, "zone")
	engine := rig.ingest.EnableChecks(t.Context())
	loadIngestCheck(t, engine, "p1", "p1", "pods")
	var east, west graphquery.Resource
	_, opened := ingestStartPods(t, rig, func(open scriptedSourceOpen) []resourcev2.SourceObservation {
		row := func(zone, phase string) resourcev2.SourceObservation {
			observation := ingestObservationFacts(open, "same", "uid", ingestNodeName("node-1"), nil,
				map[string]resourcev2.FactValue{testPhase: resourcev2.StringFact(phase)})
			observation.Record.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "zone", Value: zone}}
			return observation
		}
		a, b := row("east", "Running"), row("west", "Stopped")
		east = checkObservedResource(t, open.request.Target, a.Record.Reference)
		west = checkObservedResource(t, open.request.Target, b.Record.Reference)
		return []resourcev2.SourceObservation{a, b}
	})
	connection := rig.ingest.connection("p1", opened.request.Target.Route.Connection).checkConnection()
	wantIngestCheck(t, rig, connection, "p1", "uid")
	gc := rig.ingest.checks
	require.Equal(t, 1, gc.badge(east).Count)
	require.Zero(t, gc.badge(west))
	mixed := east
	mixed.Reference = west.Reference
	require.Zero(t, gc.badge(mixed))
	mixed = east
	mixed.AddressKey = west.AddressKey
	require.Zero(t, gc.badge(mixed))
	mixed = east
	mixed.PluginID = "other"
	require.Zero(t, gc.badge(mixed))
	mixed = east
	mixed.Route.Connection = "another"
	require.Zero(t, gc.badge(mixed))
	mixed = east
	mixed.Handle = "opaque"
	require.Zero(t, gc.badge(mixed))
}

func TestGraphCheckObservationRevokesUnconfirmedPopulations(t *testing.T) {
	for _, loss := range []string{"partial", "denied", "sensitive", "reset"} {
		t.Run(loss, func(t *testing.T) {
			rig := newIngestRig(t, resourcev2.QueryScope{})
			timers := retryTestClock(rig.ctrl)
			engine := rig.ingest.EnableChecks(t.Context())
			loadIngestCheck(t, engine, "p1", "p1", "pods")
			_, opened := ingestBaselineOfBoth(t, rig)
			target := opened.request.Target
			connection := rig.ingest.connection("p1", target.Route.Connection).checkConnection()
			wantIngestCheck(t, rig, connection, "p1", "uid-1")
			resource := checkObservedResource(t, target, sourceTestRecord(target, "pod-1", "uid-1").Reference)
			gc := rig.ingest.checks
			require.Equal(t, 1, gc.badge(resource).Count)
			switch loss {
			case "partial":
				change := sourceReadUpserts(ingestObservation(opened, "another", "uid-2", ingestNodeName("node-1"), nil))
				change.Changes.Coverage = &resourcev2.SourceCoverage{Enumeration: resourcev2.EnumerationPartial, Consistency: resourcev2.ConsistencyBestEffort}
				sourceSend(opened.stream, change)
			case "denied":
				sourceSend(opened.stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "FORBIDDEN", Message: "access lost"}})
			case "sensitive":
				ingestDeclareAgain(t, rig, "r2", &resourcev2.HistoryPolicy{Sensitive: true})
			case "reset":
				sourceSend(opened.stream, resourcev2.SourceFrame{Reset: &resourcev2.SourceReset{Reason: resourcev2.SourceResetContinuityLost}})
			}
			require.Eventually(t, func() bool {
				found := engine.Findings(checks.Query{Connection: connection.ID})
				return found.Len() == 1 && found.At(0).IsStale()
			}, 5*time.Second, time.Millisecond, "loss of coverage is not evidence of deletion")
			require.Zero(t, gc.badge(resource))
			err := gc.feed.Subjects(t.Context(), connection, target.Type, func([]checks.Subject) bool {
				t.Fatal("the revoked population was still scannable")
				return false
			})
			require.ErrorIs(t, err, errGraphCheckUnlisted)
			if loss == "reset" {
				retryTestTick(t, timers, time.Second)
				reopened := rig.open(t, target.Type)
				ingestSnapshot(reopened, resourcev2.EnumerationExhausted)
				require.Eventually(t, func() bool {
					return engine.Findings(checks.Query{Connection: connection.ID}).Len() == 0
				}, 5*time.Second, time.Millisecond, "a complete empty listing resolves the old finding")
			}
		})
	}
}
