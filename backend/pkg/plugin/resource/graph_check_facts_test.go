package resource

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// redeclare publishes another catalog whose pods declare these facts, and lets the ingest plan it.
func redeclare(rig *ingestRig, revision string, facts ...resourcev2.FactField) {
	rig.provider.declare("pods", facts, nil)
	rig.provider.mu.Lock()
	declarations := rig.provider.declarations
	rig.provider.mu.Unlock()
	rig.provider.set(revision, declarations)
	for _, held := range rig.ingest.held() {
		held.wake()
	}
	synctest.Wait()
	if rig.ingest.checks != nil {
		rig.ingest.checks.engine.Flush()
		synctest.Wait()
	}
}

// phaseFact says how it is tracked, so that a fact beside it that says so too changes nothing of what Info says.
func phaseFact() resourcev2.FactField {
	return resourcev2.FactField{Name: "phase", Kind: resourcev2.FactKindString, Track: resourcev2.FactTrackLatest}
}

// extraFact is one that the history records nothing of.
func extraFact() resourcev2.FactField {
	return resourcev2.FactField{Name: "extra", Kind: resourcev2.FactKindString, Track: resourcev2.FactTrackNone}
}

// Declarations that only the checks read are no part of what is recorded of a type: a fact that is not tracked leaves
// its source as it was, and the history without a gap.
func TestAnUntrackedFactDoesNotRestartASource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newIngestRig(t, resourcev2.QueryScope{})
		rig.provider.declare("pods", []resourcev2.FactField{phaseFact()}, nil)
		ingestBaselineOfBoth(t, rig)
		synctest.Wait()
		connection := rig.ingest.connection("p1", "conn-1")
		first, _, before := connection.decided()

		redeclare(rig, "r2", phaseFact(), extraFact())

		plan, _, after := connection.decided()
		require.NotEqual(t, first.revision, plan.revision, "the new catalog was planned")
		assert.Same(t, before["pods"], after["pods"])
		assert.Empty(t, rig.sink.of("reset", "pods"))
	})
}

// The facts of the graph's types are typed by what their catalog declares now.
func TestGraphChecksFollowTheFactsATypeDeclares(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newIngestRig(t, resourcev2.QueryScope{})
		engine := rig.ingest.EnableChecks(t.Context())
		pack := check.Pack{Schema: check.PackSchema, Checks: []check.Check{{
			ID: "p1/extra", Version: "1.0.0", Title: "Running resource", Category: check.CategoryReliability,
			Severity: severity.Warning, Maturity: check.MaturityStable, Target: check.Target{Provider: "p1", Type: "pods"},
			When: `self.facts.phase == "Running" || has(self.facts.extra)`,
		}}}
		require.Empty(t, engine.LoadPacks("p1", []check.Pack{pack}))
		rig.provider.declare("pods", []resourcev2.FactField{phaseFact(), extraFact()}, nil)
		_, opened := ingestBaselineOfBoth(t, rig)
		synctest.Wait()
		engine.Flush()
		connection := graphCheckConnection(ingestConnectionKey{pluginID: "p1", connection: "conn-1"}, opened.request.Target.Provider)
		stale := func() bool {
			found := engine.Findings(checks.Query{Connection: connection.ID})
			require.Equal(t, 1, found.Len())
			return found.At(0).IsStale()
		}
		refused := func() []string {
			rows := engine.Coverage(connection.ID).Rows
			require.Len(t, rows, 1)
			return rows[0].Refused
		}
		require.False(t, stale())
		require.Empty(t, refused())

		redeclare(rig, "r2", phaseFact())
		assert.True(t, stale())
		assert.Len(t, refused(), 1)

		redeclare(rig, "r3", phaseFact(), extraFact())
		assert.False(t, stale())
		assert.Empty(t, refused())

		require.NoError(t, rig.ingest.Shutdown(t.Context()))
		rig.ingest.checks.feed.mu.RLock()
		defer rig.ingest.checks.feed.mu.RUnlock()
		assert.Empty(t, rig.ingest.checks.feed.declared)
	})
}
