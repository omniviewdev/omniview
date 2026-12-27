package resource

import (
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// The checks of a plugin on another's connection. The rig's plugin is p1, the owner, and acme brings the checks.

// lends makes p1 lend acme the types that acme's manifest asks: none, with no types, where acme asks nothing.
type lends struct{ asked atomic.Pointer[[]string] }

func (l *lends) set(types ...string) { l.asked.Store(&types) }

func (l *lends) of(contributor, owner string) PluginLending {
	var none PluginLending
	types := l.asked.Load()
	if contributor != "acme" || owner != "p1" || types == nil || len(*types) == 0 {
		return none
	}
	requirement := config.ConnectionRequirement{Plugin: owner, Operations: []string{"catalog", "enumerate"}, ResourceTypes: *types, Optional: true}
	consumer := config.PluginMeta{ID: contributor, Requires: &config.RequiresSpec{Connections: []config.ConnectionRequirement{requirement}}}
	lender := config.PluginMeta{ID: owner, Exports: &config.ExportsSpec{Connections: &config.ConnectionExport{Operations: []string{"catalog", "enumerate"}, ResourceTypes: []string{"*"}}}}
	grant, err := config.GrantConnections(consumer, lender, config.LendEveryType())
	if err != nil {
		panic(err)
	}
	return PluginLending{Running: true, Requirement: requirement, Offered: grant, Grant: grant}
}

func newLendingRig(t *testing.T, asked ...string) (*checkRig, *lends) {
	t.Helper()
	rig := newCheckRig(t)
	lending := new(lends)
	lending.set(asked...)
	rig.host.lending = lending.of
	return rig, lending
}

func acmeCheck(name, typ, when string, evidence map[string]string) check.Check {
	needs := []check.Need(nil)
	if evidence != nil {
		needs = []check.Need{check.NeedBody}
	}
	return check.Check{
		ID: "acme/" + name, Version: "1.0.0", Title: "Lent", Category: check.CategoryReliability, Severity: severity.Warning,
		Maturity: check.MaturityStable, Target: check.Target{Provider: "p1", Type: typ}, Needs: needs, When: when, Evidence: evidence,
		Message: "Lent",
	}
}

func loadAcme(t *testing.T, rig *checkRig, list ...check.Check) {
	t.Helper()
	require.Empty(t, rig.host.Engine().LoadPacks("acme", []check.Pack{{Schema: check.PackSchema, Checks: list}}))
	rig.host.PacksChanged("acme")
	rig.judge()
}

const webLabel = `has(self.facts.labels.app) && self.facts.labels.app == "web"`

func (r *checkRig) live() []*checks.Finding {
	var live []*checks.Finding
	for f := range r.findings().All() {
		if f.State.Live() {
			live = append(live, f)
		}
	}
	return live
}

func (r *checkRig) lentCoverage() *CheckConnectionCoverage {
	coverage := r.host.Coverage("p1", checkRigConnection)
	return &coverage
}

// lentPods starts a connection whose pods acme may read, with one check of acme that finds the one pod.
func lentPods(t *testing.T) (*checkRig, *lends) {
	t.Helper()
	rig, lending := newLendingRig(t, "pods")
	loadAcme(t, rig, acmeCheck("web", "pods", webLabel, nil))
	rig.start(t, "p1", checkRigConnection)
	rig.list(t, "pods", resourcev2.EnumerationExhausted)
	require.Len(t, rig.live(), 1)
	return rig, lending
}

func TestACheckOfAnotherPluginRunsOnATypeThatIsLentToIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, _ := lentPods(t)

		found := rig.live()[0]
		assert.Equal(t, "acme", found.Plugin, "a finding carries the name of the check's plugin")
		assert.Equal(t, "acme/web", found.Check)
		coverage := rig.lentCoverage()
		assert.Empty(t, coverage.NotRun)
		assert.Empty(t, coverage.Types)
		assert.Empty(t, coverage.Uncovered("pods"))
	})
}

func TestACheckWhoseTypeIsNotLentIsNotRunAndSaysSo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, _ := newLendingRig(t, "nodes")
		loadAcme(t, rig, acmeCheck("web", "pods", webLabel, nil))

		rig.start(t, "p1", checkRigConnection)
		rig.judge()

		require.Empty(t, rig.provider.opens, "nothing is read for a check that may not read it")
		require.Zero(t, rig.findings().Len())
		coverage := rig.lentCoverage()
		require.Equal(t, []CheckNotRun{{Check: "acme/web", Plugin: "acme", Type: "pods", Reason: "not-asked"}}, coverage.NotRun)
		require.Equal(t, []CheckTypeCoverage{{Type: "pods", Reason: CheckCoverageNotLent}}, coverage.Types)
		require.Equal(t, CheckCoverageNotLent, coverage.Uncovered("pods"), "what did not run is no pass")
		require.False(t, coverage.Pending("pods", func(string) bool { return false }), "it is not on its way either")
	})
}

func TestACheckOfAPluginThatAsksNothingIsNoConcernOfTheConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, _ := newLendingRig(t)
		loadAcme(t, rig, acmeCheck("web", "pods", webLabel, nil))

		rig.start(t, "p1", checkRigConnection)
		rig.judge()

		require.Empty(t, rig.provider.opens)
		require.Empty(t, rig.lentCoverage().NotRun)
		require.Empty(t, rig.lentCoverage().Reads)
	})
}

func TestTheOwnersChecksRunBesideThemAndOnWhatIsNotLent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, _ := newLendingRig(t, "nodes")
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		loadAcme(t, rig, acmeCheck("phase", "pods", webLabel, nil))

		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)

		require.Len(t, rig.live(), 1, "the lent check of the same local name judges nothing")
		require.Equal(t, "p1/phase", rig.live()[0].Check)
		coverage := rig.lentCoverage()
		require.Empty(t, coverage.Types, "the type is read for the owner's check")
		require.Len(t, coverage.NotRun, 1)
		require.Empty(t, coverage.Uncovered("pods"), "the owner's check covers the type")
		require.Equal(t, 1, coverage.Unjudged("pods", func(check string) bool { return check == "p1/phase" }),
			"the check that did not run is one that could not judge, not one that passed")
		for _, row := range coverage.Engine.Rows {
			require.NotEqual(t, "acme/phase", row.Check, "a check that may not read a type has no row of it")
		}
	})
}

func TestTwoPacksWithOneLocalIDBothRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, _ := newLendingRig(t, "pods")
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		loadAcme(t, rig, acmeCheck("phase", "pods", webLabel, nil))

		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)

		ids := []string{}
		for _, f := range rig.live() {
			ids = append(ids, f.Check)
		}
		require.ElementsMatch(t, []string{"p1/phase", "acme/phase"}, ids)
	})
}

func TestASensitiveTypeIsNeverRunByAnotherPluginsCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, _ := newLendingRig(t, "pods")
		secretPods(rig.provider)
		loadAcme(t, rig, acmeCheck("web", "pods", webLabel, nil))

		rig.start(t, "p1", checkRigConnection)
		rig.judge()

		require.Empty(t, rig.provider.opens)
		require.Zero(t, rig.findings().Len())
		require.Equal(t, []CheckNotRun{{Check: "acme/web", Plugin: "acme", Type: "pods", Reason: "not-lent"}}, rig.lentCoverage().NotRun)
	})
}

func TestATypeThatBecomesSensitiveTakesWhatWasFoundWithIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, _ := lentPods(t)

		secretPods(rig.provider)
		rig.changed("r2")

		require.Zero(t, rig.findings().Len(), "nothing is kept, resolved or not")
		require.Equal(t, CheckCoverageNotLent, rig.lentCoverage().Uncovered("pods"))
	})
}

func TestTakingTheGrantAwayEndsTheFindingsAndCallsNothingHealthy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, lending := lentPods(t)

		lending.set("nodes")
		rig.host.LendingChanged()
		rig.judge()

		require.Zero(t, rig.findings().Len(), "what was found is not kept")
		coverage := rig.lentCoverage()
		require.Equal(t, CheckCoverageNotLent, coverage.Uncovered("pods"))
		require.Len(t, coverage.NotRun, 1)
		require.False(t, rig.read(), "nothing reads the type for it any more")
	})
}

func TestAPluginThatAsksNothingAnyMoreLosesItsFindings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, lending := lentPods(t)

		lending.set()
		rig.host.LendingChanged()
		rig.judge()

		require.Empty(t, rig.live())
		require.False(t, rig.read())
	})
}

func TestAGrantThatComesRunsTheCheckOnWhatIsAlreadyRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, lending := newLendingRig(t, "nodes")
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		loadAcme(t, rig, acmeCheck("web", "pods", webLabel, nil))
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		require.Len(t, rig.live(), 1)

		lending.set("pods")
		rig.host.LendingChanged()
		rig.judge()

		require.Len(t, rig.live(), 2)
		require.Empty(t, rig.lentCoverage().NotRun)
	})
}

func TestUnloadingThePluginEndsItsFindings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, _ := lentPods(t)

		require.Empty(t, rig.host.Engine().LoadPacks("acme", nil))
		rig.host.PacksChanged("acme")
		rig.judge()

		require.Empty(t, rig.live())
		require.False(t, rig.read())
	})
}

func TestAStopOfTheConnectionOrItsPluginEndsTheLentFindings(t *testing.T) {
	for name, stop := range map[string]func(*checkRig){
		"connection": func(rig *checkRig) { rig.host.connectionStopped("p1", checkRigConnection) },
		"plugin":     func(rig *checkRig) { rig.host.pluginStopped("p1") },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig, _ := lentPods(t)

				stop(rig)
				rig.judge()

				require.Empty(t, rig.live())
				for f := range rig.findings().All() {
					require.Equal(t, checks.TransitionWithdrawn, f.Transitions[len(f.Transitions)-1].Kind, "it is not said to be fixed")
				}
				require.NotEmpty(t, rig.lentCoverage().Uncovered("pods"))
			})
		})
	}
}

func TestALentCheckReadsNoFactOfTheOwnersPlugin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, _ := newLendingRig(t, "pods")
		loadAcme(t, rig, acmeCheck("facts", "pods", `self.facts.phase == "Running"`, nil))
		rig.start(t, "p1", checkRigConnection)

		rig.list(t, "pods", resourcev2.EnumerationExhausted)

		require.Zero(t, rig.findings().Len())
		rows := rig.lentCoverage().Engine.Rows
		require.Len(t, rows, 1)
		require.NotEmpty(t, rows[0].Refused, "it is said to judge nothing")
		require.Contains(t, rows[0].Refused[0], "not lent")
	})
}

// A lent object that a check reads is masked as every other lent read is.
func TestALentCheckReadsABodyAsItIsLent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, _ := newLendingRig(t, "pods")
		schemaOf(rig.provider, `{"type":"object","properties":{"spec":{"type":"object","properties":{
			"token":{"type":"string","writeOnly":true},"copy":{"type":"string"},"password":{"type":"string"},"mode":{"type":"string"}}}}}`)
		evidence := map[string]string{"token": "self.body.spec.token", "copy": "self.body.spec.copy", "password": "self.body.spec.password"}
		loadAcme(t, rig, acmeCheck("body", "pods", `self.body.spec.mode == "broken"`, evidence))
		rig.start(t, "p1", checkRigConnection)

		rig.listBody(t, map[string]resourcev2.Value{"spec": {Kind: "map", Map: map[string]resourcev2.Value{
			"mode":     {Kind: "string", String: "broken"},
			"token":    {Kind: "string", String: "canary-token"},
			"copy":     {Kind: "string", String: `{"token":"canary-copy"}`},
			"password": {Kind: "string", String: "canary-password"},
		}}})

		require.Len(t, rig.live(), 1)
		text, err := json.Marshal([]any{rig.live()[0]})
		require.NoError(t, err)
		assert.Contains(t, fmt.Sprint(rig.live()[0].Evidence), "[withheld]", "a write-only value reads as withheld")
		for _, value := range []string{"canary-token", "canary-copy", "canary-password"} {
			assert.NotContains(t, string(text), value)
		}
	})
}

func TestAGrantTakenAwayAndGivenBackFindsAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, lending := lentPods(t)
		lending.set("nodes")
		rig.host.LendingChanged()
		rig.judge()

		lending.set("pods")
		rig.host.LendingChanged()
		rig.judge()
		rig.list(t, "pods", resourcev2.EnumerationExhausted)

		require.Len(t, rig.live(), 1)
		require.Empty(t, rig.lentCoverage().NotRun)
	})
}

func TestAGrantTakenAwayWhileTheCatalogCannotBeReadStillEndsTheFindings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, lending := lentPods(t)
		rig.host.mu.Lock()
		c := rig.host.connections[checkRigKey()]
		c.failedLocked(CheckCoverageUnavailable, false)
		c.wake()
		rig.host.mu.Unlock()
		rig.judge()
		require.Len(t, rig.live(), 1, "what was found is held, stale, while the catalog cannot be read")

		lending.set("nodes")
		rig.host.LendingChanged()
		rig.judge()

		require.Zero(t, rig.findings().Len())
	})
}

func TestAnotherPluginsCheckMakesNoSensitiveTypeReadForTheOwners(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, _ := newLendingRig(t, "pods")
		secretPods(rig.provider)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "*")
		loadAcme(t, rig, acmeCheck("web", "pods", webLabel, nil))

		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "nodes", resourcev2.EnumerationExhausted)

		require.Empty(t, rig.provider.opens, "the sensitive type is not followed")
		require.Contains(t, rig.coverage(), CheckTypeCoverage{Type: "pods", Reason: CheckCoverageUnsupported})
	})
}

func TestATypeThatAnotherPluginNamesAndTheConnectionDoesNotHaveIsAbsent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, _ := newLendingRig(t, "widgets")
		loadAcme(t, rig, acmeCheck("web", "widgets", webLabel, nil))

		rig.start(t, "p1", checkRigConnection)
		rig.judge()

		require.Empty(t, rig.provider.opens)
		coverage := rig.lentCoverage()
		require.Equal(t, []string{"widgets"}, coverage.Absent)
		require.NotContains(t, coverage.Types, CheckTypeCoverage{Type: "widgets", Reason: CheckCoverageWaiting}, "nothing is on its way")
	})
}

// A check of another plugin than the connection's calls none of the owner's actions.
func TestALentCheckBindsNoFixOfTheOwner(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, _ := newLendingRig(t, "pods")
		withFix := acmeCheck("web", "pods", webLabel, nil)
		withFix.Fixes = []check.Fix{{
			ID: "restart", Title: "Restart", Action: &check.ActionRef{Plugin: "p1", ID: "restart"},
			Rollback: &check.Rollback{None: true, Reason: "it cannot be undone"},
		}}
		loadAcme(t, rig, withFix)
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		require.Len(t, rig.live(), 1)

		judged := rig.judgeFinding(t, rig.live()[0].ID)

		require.Equal(t, checks.JudgeFires, judged.State)
		require.Empty(t, judged.Fixes)
	})
}

// The checks of other plugins take no room from the owner's: past a bound the types read for them alone are left out.
func TestTheTypesReadForOtherPluginsAloneAreBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, _ := lentPods(t)
		loadAcme(t, rig, acmeCheck("web", "*", webLabel, nil))
		c := rig.host.connections[checkRigKey()]
		connection := *c.observed
		want := map[string]checkWant{}
		loans := map[checkLoanKey]*checks.Loan{}
		for i := range maxLentFollowers + 2 {
			typ := fmt.Sprintf("t%03d", i)
			want[typ] = checkWant{spec: checkSpec{target: resourcev2.ReadTarget{Type: typ}}}
			loans[checkLoanKey{plugin: "acme", typ: typ}] = &checks.Loan{}
		}
		rig.host.feed.setLoans(connection, loans)

		c.restrict(connection, want)

		over := []string{}
		for typ, w := range want {
			if w.reason == CheckCoverageOverLimit {
				over = append(over, typ)
			}
		}
		require.ElementsMatch(t, []string{"t064", "t065"}, over)
	})
}

func TestALentLabelThatAPageWouldCoverReadsAsWithheld(t *testing.T) {
	labels := map[string]string{"app": "web", "endpoint": "https://bob:hunter2@db.example.com/?a=1"}

	read := lentLabels(labels)

	require.Equal(t, map[string]string{"app": "web", "endpoint": resourcecatalog.Withheld}, read)
	require.Contains(t, labels["endpoint"], "hunter2", "the session's labels are not written")
}
