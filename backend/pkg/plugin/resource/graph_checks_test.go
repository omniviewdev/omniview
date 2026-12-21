package resource

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

func loadIngestCheck(t *testing.T, engine *checks.Engine, owner, provider, typ string) {
	t.Helper()
	pack := check.Pack{Schema: check.PackSchema, Checks: []check.Check{{
		ID: owner + "/phase", Version: "1.0.0", Title: "Running resource", Category: check.CategoryReliability,
		Severity: severity.Warning, Maturity: check.MaturityStable, Target: check.Target{Provider: provider, Type: typ},
		When: `self.facts.phase == "Running"`, Message: "Resource is running",
	}}}
	require.Empty(t, engine.LoadPacks(owner, []check.Pack{pack}))
}

// Observe the public result of a real check over the ingest rig's source
// session. No test port supplies subjects or pushes the engine's input sink.
func wantIngestCheck(t *testing.T, rig *ingestRig, connection checks.Connection, owner, incarnation string) {
	t.Helper()
	gc := rig.ingest.checks
	require.Eventually(t, func() bool {
		found := gc.engine.Findings(checks.Query{Connection: connection.ID})
		if found.Len() != 1 {
			return false
		}
		f := found.At(0)
		if f.Plugin != owner || f.Reference.Incarnation == nil || *f.Reference.Incarnation != incarnation {
			return false
		}
		subject, ok := gc.feed.lookup(connection, f.Type, f.Key)
		return ok && gc.engine.OpenBadge(connection.ID, f.Key, f.Reference, subject.Version) == (checks.Badge{Count: 1, Severity: severity.Warning})
	}, 5*time.Second, time.Millisecond, "one confirmed finding from the current source incarnation")
}

func TestGraphChecksLatePackReplaysOnlyTheHeldInterest(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	engine := rig.ingest.EnableChecks(t.Context())
	_, opened := ingestBaselineOfBoth(t, rig)
	target := opened.request.Target
	key := ingestConnectionKey{pluginID: "p1", connection: target.Route.Connection}
	connection := graphCheckConnection(key, target.Provider)
	require.Zero(t, engine.Evaluations())

	// The graph is already quiet. Loading a pack must bootstrap a complete
	// input without waiting for an update or opening another upstream.
	loadIngestCheck(t, engine, key.pluginID, target.Provider, target.Type)
	wantIngestCheck(t, rig, connection, key.pluginID, "uid-1")
	require.Empty(t, engine.LoadPacks(key.pluginID, nil))
	require.Zero(t, engine.Findings(checks.Query{Connection: connection.ID}).Len())
	require.Zero(t, engine.Stats().Resolved, "the graph counts what is open: the findings that a withdrawal resolved are not kept")
	loadIngestCheck(t, engine, key.pluginID, target.Provider, target.Type)
	wantIngestCheck(t, rig, connection, key.pluginID, "uid-1")
	require.Empty(t, rig.provider.opens)
	require.Len(t, rig.sink.of("end", target.Type), 1, "a local checks replay must not relist history")

	require.NoError(t, rig.ingest.Shutdown(t.Context()))
	require.ErrorIs(t, engine.Observe(connection), checks.ErrClosed)
}

func TestGraphChecksRequireANewPopulationAfterRevocation(t *testing.T) {
	for _, reason := range []string{"disconnect", "recording off"} {
		t.Run(reason, func(t *testing.T) {
			rig := newIngestRig(t, resourcev2.QueryScope{})
			engine := rig.ingest.EnableChecks(t.Context())
			loadIngestCheck(t, engine, "p1", "p1", "pods")
			_, opened := ingestBaselineOfBoth(t, rig)
			target := opened.request.Target
			key := ingestConnectionKey{pluginID: "p1", connection: target.Route.Connection}
			connection := graphCheckConnection(key, target.Provider)
			wantIngestCheck(t, rig, connection, key.pluginID, "uid-1")
			previous := rig.ingest.connection(key.pluginID, key.connection)
			if reason == "disconnect" {
				rig.ingest.connectionStopped(key.pluginID, key.connection)
			} else {
				rig.settings.enabled.Store(false)
				rig.ingest.SettingsChanged()
			}
			_, live := rig.ingest.checks.current(previous, target.Provider)
			require.False(t, live)
			rig.waitFrames(t, "both interests ended", func(sink *ingestSink) bool {
				return len(sink.of("reset", "pods")) == 1 && len(sink.of("reset", "nodes")) == 1
			})
			if reason == "disconnect" {
				rig.ingest.connectionReady(key.pluginID, key.connection)
			} else {
				rig.settings.enabled.Store(true)
				rig.ingest.SettingsChanged()
			}
			ingestListAgain(t, rig, func(open scriptedSourceOpen) []resourcev2.SourceObservation {
				require.Zero(t, engine.Findings(checks.Query{Connection: connection.ID}).Len(), "nothing from the retired source")
				return []resourcev2.SourceObservation{ingestObservation(open, "pod-1", "uid-2", ingestNodeName("node-1"), nil)}
			})
			wantIngestCheck(t, rig, connection, key.pluginID, "uid-2")
			if reason == "disconnect" {
				// A planner finishing after its successor must not withdraw the
				// new incarnation, even though the engine ID was reused.
				rig.ingest.checks.forget(previous)
				require.Equal(t, 1, engine.Findings(checks.Query{Connection: connection.ID}).Len())
			}
		})
	}
}

func TestGraphChecksSeparatePluginsWithTheSameProviderAndRoute(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	engine := rig.ingest.EnableChecks(t.Context())
	_, opened := ingestBaselineOfBoth(t, rig)
	target := opened.request.Target
	first := graphCheckConnection(ingestConnectionKey{pluginID: "p1", connection: target.Route.Connection}, target.Provider)
	loadIngestCheck(t, engine, "p1", target.Provider, target.Type)
	wantIngestCheck(t, rig, first, "p1", "uid-1")

	// The second plugin advertises the same provider in its own catalog and
	// uses the same route and address. Its declaration alone may judge it.
	registerMockPlugin(rig.ctrl, "p2", rig.provider)
	rig.ingest.connectionReady("p2", target.Route.Connection)
	ingestListAgain(t, rig, func(open scriptedSourceOpen) []resourcev2.SourceObservation {
		return []resourcev2.SourceObservation{ingestObservation(open, "pod-1", "other", ingestNodeName("node-1"), nil)}
	})
	second := graphCheckConnection(ingestConnectionKey{pluginID: "p2", connection: target.Route.Connection}, target.Provider)
	require.Zero(t, engine.Findings(checks.Query{Connection: second.ID}).Len())
	loadIngestCheck(t, engine, "p2", target.Provider, target.Type)
	wantIngestCheck(t, rig, second, "p2", "other")
	rig.ingest.pluginStopped("p1")
	require.Eventually(t, func() bool {
		return engine.Findings(checks.Query{Connection: first.ID}).Len() == 0
	}, 5*time.Second, time.Millisecond)
	wantIngestCheck(t, rig, second, "p2", "other")
}
