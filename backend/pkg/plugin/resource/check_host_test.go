package resource

import (
	"maps"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/settings"
	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

type checkDB struct {
	mu     sync.Mutex
	values map[string]any
}

func (d *checkDB) LoadCategory(string) (map[string]any, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return maps.Clone(d.values), nil
}

func (d *checkDB) SaveCategory(_ string, values map[string]any) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.values = values
	return nil
}

// newTestCheckHost runs checks over ctrl, with every switch on, and closes them with the test.
func newTestCheckHost(t testing.TB, ctrl *controller, wake func(string, string), sinks ...checks.FindingSink) (*CheckHost, *atomic.Bool) {
	t.Helper()
	background := new(atomic.Bool)
	background.Store(true)
	_, logger := recordingLogger()
	h, err := NewCheckHost(ctrl, CheckHostOptions{
		Settings: settings.Open(new(checkDB)), Background: background.Load, Development: false,
		Clock: checks.SystemClock(), Log: logger, Wake: wake, Sinks: sinks,
	})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, h.Close()) })
	return h, background
}

func loadIngestCheck(t testing.TB, engine *checks.Engine, owner, provider, typ string) {
	t.Helper()
	pack := check.Pack{Schema: check.PackSchema, Checks: []check.Check{{
		ID: owner + "/phase", Version: "1.0.0", Title: "Running resource", Category: check.CategoryReliability,
		Severity: severity.Warning, Maturity: check.MaturityStable, Target: check.Target{Provider: provider, Type: typ},
		When: `self.facts.phase == "Running"`, Message: "Resource is running",
	}}}
	require.Empty(t, engine.LoadPacks(owner, []check.Pack{pack}))
}

// checkRig runs checks over the ingest rig's plugin with no history: nothing connects the ingest.
type checkRig struct {
	*ingestRig
	host       *CheckHost
	background *atomic.Bool
}

const checkRigConnection = "conn-1"

func newCheckRig(t testing.TB) *checkRig {
	t.Helper()
	return newCheckRigWith(t, nil)
}

func newCheckRigWith(t testing.TB, wake func(string, string), sinks ...checks.FindingSink) *checkRig {
	t.Helper()
	rig := newIngestRig(t, resourcev2.QueryScope{})
	// Nothing is recorded: what a test sees read is what the checks read.
	rig.settings.enabled.Store(false)
	started(rig.provider)
	host, background := newTestCheckHost(t, rig.ctrl, wake, sinks...)
	return &checkRig{ingestRig: rig, host: host, background: background}
}

// list answers the session of a type with one running member, and lets the engine judge it.
func (r *checkRig) list(t *testing.T, typ, enumeration string) scriptedSourceOpen {
	t.Helper()
	open := r.open(t, typ)
	ingestSnapshot(open, enumeration, ingestObservation(open, "one", "uid-1", map[string]resourcev2.Value{}, map[string]string{"app": "web"}))
	r.judge()
	return open
}

func (r *checkRig) judge() {
	synctest.Wait()
	r.host.engine.Flush()
	synctest.Wait()
}

func (r *checkRig) findings() checks.Snapshot { return r.host.engine.Findings(checks.Query{}) }

func (r *checkRig) coverage() []CheckTypeCoverage {
	return r.host.Coverage("p1", checkRigConnection).Types
}

func TestAFindingNeedsNoHistory(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		rig.settings.enabled.Store(false)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "nodes")
		rig.start(t, "p1", checkRigConnection)

		rig.list(t, "nodes", resourcev2.EnumerationExhausted)

		require.Equal(t, 1, rig.findings().Len(), "a type with no relationship is checked")
		require.Empty(t, rig.coverage())
		require.Empty(t, rig.provider.opens, "only the type a check reads is followed")
		require.Empty(t, rig.sink.of("begin", "nodes"), "nothing is recorded")
	})
}

func TestAPluginWithoutPacksOpensNoSessionAndIsConnected(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		require.False(t, rig.host.Connected("p1", checkRigConnection))

		rig.start(t, "p1", checkRigConnection)

		require.True(t, rig.host.Connected("p1", checkRigConnection))
		require.Empty(t, rig.provider.opens)
		rig.host.connectionStopped("p1", checkRigConnection)
		require.False(t, rig.host.Connected("p1", checkRigConnection))
	})
}

func TestAStopWithdrawsAndTheNextConnectionFindsTheSameFinding(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		id := rig.findings().At(0).ID

		rig.host.connectionStopped("p1", checkRigConnection)
		rig.judge()
		require.Zero(t, rig.findings().Len())

		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		require.Equal(t, 1, rig.findings().Len())
		require.Equal(t, id, rig.findings().At(0).ID)
	})
}

func TestAPartialListingResolvesNothingAndIsNamed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)

		rig.list(t, "pods", resourcev2.EnumerationPartial)

		require.Zero(t, rig.findings().Len(), "no verdict from part of a type")
		require.Equal(t, []CheckTypeCoverage{{Type: "pods", Reason: CheckCoverageIncomplete}}, rig.coverage())
	})
}

func TestTurningChecksOffWithdrawsWhatTheyFound(t *testing.T) {
	for name, off := range map[string]func(t *testing.T, rig *checkRig){
		"the connection": func(t *testing.T, rig *checkRig) {
			require.NoError(t, rig.host.store.SetOff("p1", checkRigConnection, true))
		},
		"background checks": func(_ *testing.T, rig *checkRig) {
			rig.background.Store(false)
			rig.host.SettingsChanged()
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newCheckRig(t)
				loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
				rig.start(t, "p1", checkRigConnection)
				rig.list(t, "pods", resourcev2.EnumerationExhausted)
				require.Equal(t, 1, rig.findings().Len())

				off(t, rig)
				rig.judge()

				require.Zero(t, rig.findings().Len())
				require.True(t, rig.host.Coverage("p1", checkRigConnection).Off)
				require.True(t, rig.host.Connected("p1", checkRigConnection), "a connection that is off is still connected")
				require.Empty(t, rig.ctrl.sources.interests, "nothing is read")
			})
		})
	}
}

func TestASensitiveTypeIsReadOnlyByNameAndKeepsNoEvidence(t *testing.T) {
	for target, read := range map[string]bool{"*": false, "pods": true} {
		t.Run(target, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newCheckRig(t)
				rig.provider.declare("pods", []resourcev2.FactField{{Name: "phase", Kind: resourcev2.FactKindString}}, &resourcev2.HistoryPolicy{Sensitive: true})
				loadIngestCheck(t, rig.host.Engine(), "p1", "p1", target)
				rig.start(t, "p1", checkRigConnection)

				if !read {
					rig.list(t, "nodes", resourcev2.EnumerationExhausted)
					require.Empty(t, rig.provider.opens, "the sensitive type is not followed")
					require.Equal(t, []CheckTypeCoverage{{Type: "pods", Reason: CheckCoverageUnsupported}}, rig.coverage(), "a type that is skipped is named")
					return
				}
				rig.list(t, "pods", resourcev2.EnumerationExhausted)
				require.Equal(t, 1, rig.findings().Len())
				require.Empty(t, rig.findings().At(0).Evidence)
			})
		})
	}
}

func TestATypeTheHostHasNoRoomForIsNamed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		defer fillAllowance(rig.ctrl, true)()

		rig.start(t, "p1", checkRigConnection)

		require.Empty(t, rig.provider.opens)
		require.Equal(t, []CheckTypeCoverage{{Type: "pods", Reason: CheckCoverageOverLimit}}, rig.coverage())
	})
}

func TestACatalogThatDeclaresLessMarksTheFindingStale(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		require.False(t, rig.findings().At(0).IsStale())

		rig.provider.declare("pods", []resourcev2.FactField{}, nil)
		rig.provider.set("r2", nil)
		rig.host.catalogObserved("p1", checkRigConnection, "r2")
		rig.judge()

		require.Equal(t, 1, rig.findings().Len())
		require.True(t, rig.findings().At(0).IsStale())
	})
}

func TestUninstallingAPluginErasesWhatWasSetForItsChecks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		require.NoError(t, rig.host.store.SetOff("p1", checkRigConnection, true))

		require.NoError(t, rig.ctrl.OnPluginUninstalled("p1"))

		require.False(t, rig.host.store.For("p1", checkRigConnection).Off)
	})
}

func TestAWithheldLabelReadsAsWithheld(t *testing.T) {
	observed := derived.CheckFacts(derived.Observed{Labels: map[string]string{"app": "web", "team-secret": "hunter2", "owner": "ana"}, HasLabels: true})

	read := checkFacts(observed, &resourcev2.HistoryPolicy{WithholdLabelValues: []string{"owner"}})

	require.Equal(t, map[string]string{"app": "web", "team-secret": resourcecatalog.Withheld, "owner": resourcecatalog.Withheld}, read.Labels)
	require.Equal(t, "hunter2", observed.Labels["team-secret"], "the session's labels are not written")
}
