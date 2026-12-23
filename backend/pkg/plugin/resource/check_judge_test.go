package resource

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

const judgedMode = `self.body.spec.mode == "broken"`

// brokenRig is a rig whose pods have one member that the check "broken" fires on, with the fix it declares.
func brokenRig(t *testing.T) (*checkRig, scriptedSourceOpen, string) {
	t.Helper()
	rig := newCheckRig(t)
	schemaOf(rig.provider, checkBodySchema)
	broken := bodyCheck("broken", judgedMode, map[string]string{"mode": "self.body.spec.mode"})
	broken.Fixes = []check.Fix{{ID: "repair", Action: &check.ActionRef{Plugin: "p1", ID: "repair"}, Params: map[string]string{"from": "evidence.mode"}}}
	loadChecks(t, rig, broken)
	rig.start(t, "p1", checkRigConnection)
	open := rig.listBody(t, checkBody("broken"))
	found := rig.found("broken")
	require.NotNil(t, found)
	return rig, open, found.ID
}

func (r *checkRig) judgeFinding(t *testing.T, id string) checks.Judgement {
	t.Helper()
	judged, err := r.host.Judge(t.Context(), "p1", checkRigConnection, id)
	require.NoError(t, err)
	r.judge()
	return judged
}

func requireUnproven(t *testing.T, judged checks.Judgement, reason checks.JudgeReason) {
	t.Helper()
	require.Equal(t, checks.JudgeUnproven, judged.State, "reason %q", judged.Reason)
	require.Equal(t, reason, judged.Reason)
	require.Empty(t, judged.Fixes)
}

func TestJudgeSaysAFindingStillFiresAndBindsItsFixes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, _, id := brokenRig(t)

		judged := rig.judgeFinding(t, id)

		require.Equal(t, checks.JudgeFires, judged.State, "reason %q", judged.Reason)
		require.Empty(t, judged.Reason)
		require.Equal(t, "one", judged.Reference.Address.ID)
		require.NotZero(t, judged.Version)
		require.NotEmpty(t, judged.BodyRevision)
		require.Len(t, judged.Fixes, 1)
		require.Equal(t, "repair", judged.Fixes[0].ID)
		require.JSONEq(t, `{"from":"broken"}`, string(judged.Fixes[0].Params))
	})
}

func TestJudgeSaysClearOfWhatItJudgedClear(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, open, id := brokenRig(t)
		ingestChanged(open, ingestObservation(open, "one", "uid-1", checkBody("fine"), nil))
		rig.judge()

		judged := rig.judgeFinding(t, id)

		require.Equal(t, checks.JudgeClear, judged.State, "reason %q", judged.Reason)
		require.Empty(t, judged.Fixes)
	})
}

// The security row: a type that is not read in full never reads as fixed, although the rows the host holds would clear it.
func TestJudgeNeverSaysClearOfATypeThatIsNotReadInFull(t *testing.T) {
	follow := func(t *testing.T, rig *checkRig) *checkFollower {
		t.Helper()
		f, _ := rig.host.follower(checkRigKey(), "pods")
		require.NotNil(t, f)
		return f
	}
	//nolint:exhaustive // The reasons that are not of a type have tests of their own.
	cases := map[checks.JudgeReason]func(t *testing.T, rig *checkRig){
		checks.JudgeOff: func(_ *testing.T, rig *checkRig) { rig.background.Store(false) },
		checks.JudgeStopped: func(_ *testing.T, rig *checkRig) {
			rig.host.connectionStopped("p1", checkRigConnection)
		},
	}
	for _, reason := range []CheckCoverageReason{
		CheckCoverageWaiting, CheckCoverageUnsupported, CheckCoverageDenied, CheckCoverageUnavailable, CheckCoverageOverLimit,
		CheckCoverageIncomplete, CheckCoverageNoBody, CheckCoverageWithheld,
	} {
		cases[checks.JudgeReason(reason)] = func(t *testing.T, rig *checkRig) { follow(t, rig).setReason(reason) }
	}
	for reason, spoil := range cases {
		t.Run(string(reason), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig, open, id := brokenRig(t)
				ingestChanged(open, ingestObservation(open, "one", "uid-1", checkBody("fine"), nil))
				rig.judge()
				spoil(t, rig)

				requireUnproven(t, rig.judgeFinding(t, id), reason)
			})
		})
	}
}

// A check that broke its budget too often is quarantined: what it said before proves nothing.
// A clear of a check that reads the clock says something of an object that did not change.
func TestJudgeSaysThatACheckReadsTheClock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		schemaOf(rig.provider, checkBodySchema)
		aged := bodyCheck("aged", judgedMode, map[string]string{"mode": "self.body.spec.mode"})
		aged.Clock = "1m"
		loadChecks(t, rig, aged)
		rig.start(t, "p1", checkRigConnection)
		rig.listBody(t, checkBody("broken"))
		found := rig.found("aged")
		require.NotNil(t, found)

		require.True(t, rig.judgeFinding(t, found.ID).Clocked)
	})
}

func TestJudgeSaysNothingOfAQuarantinedCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		schemaOf(rig.provider, `{"type":"object","properties":{"spec":{"type":"object","properties":{"parts":{"type":"array","items":{"type":"object","properties":{"name":{"type":"string"}}}}}}}}`)
		each := bodyCheck("part", `p.name != "fine"`, nil)
		each.Each = &check.Each{In: "self.body.spec.parts", As: "p"}
		loadChecks(t, rig, each)
		rig.start(t, "p1", checkRigConnection)
		body := func(count int) map[string]resourcev2.Value {
			parts := make([]resourcev2.Value, count)
			for i := range parts {
				parts[i] = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"name": {Kind: "string", String: strconv.Itoa(i)}}}
			}
			return map[string]resourcev2.Value{"spec": {Kind: "map", Map: map[string]resourcev2.Value{"parts": {Kind: "list", List: parts}}}}
		}
		open := rig.listBody(t, body(1))
		found := rig.found("part")
		require.NotNil(t, found)
		// A list this long is over the budget of one evaluation, every time.
		for i := range checks.BreachLimit {
			ingestChanged(open, ingestObservation(open, "one", "uid-1", body(checks.MaxOpenFindings+i), nil))
			rig.judge()
		}

		requireUnproven(t, rig.judgeFinding(t, found.ID), checks.JudgeQuarantined)
	})
}

// A source that was lost holds nothing: what it listed is neither clear nor gone.
func TestJudgeSaysNothingOfALostSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, _, id := brokenRig(t)
		f, _ := rig.host.follower(checkRigKey(), "pods")
		f.lost(CheckCoverageUnavailable)
		rig.judge()

		requireUnproven(t, rig.judgeFinding(t, id), checks.JudgeReason(CheckCoverageUnavailable))
	})
}

func TestJudgeOfAConnectionWithNoCatalogIsUnproven(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		held := make(chan struct{})
		catalog := rig.provider.currentCatalog()
		rig.provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			<-held
			return catalog(ctx, request)
		})
		defer close(held)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.host.connectionReady("p1", checkRigConnection, rig.ctrl.plugins["p1"])
		synctest.Wait()
		requireUnproven(t, rig.judgeFinding(t, "any"), checks.JudgeReason(CheckCoverageWaiting))
		require.NoError(t, rig.host.Close())
	})
}

func TestJudgeOfAFindingThatIsNotHeld(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, _, _ := brokenRig(t)

		requireUnproven(t, rig.judgeFinding(t, "nothing"), checks.JudgeNoFinding)
	})
}

func TestJudgeOfAFindingWhoseCheckNoLongerRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, _, id := brokenRig(t)
		loadChecks(t, rig, bodyCheck("other", judgedMode, nil))
		rig.judge()

		requireUnproven(t, rig.judgeFinding(t, id), checks.JudgeWithdrawn)
	})
}

func TestJudgeSaysGoneOfASubjectThatLeftAFullPopulation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, open, id := brokenRig(t)
		reference := sourceTestRecord(open.request.Target, "one", "uid-1").Reference
		sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{
			{Kind: resourcev2.SourceChangeRemove, Observation: nil, Reference: &reference, SourceRevision: nil},
		}}})
		rig.judge()

		judged := rig.judgeFinding(t, id)

		require.Equal(t, checks.JudgeGone, judged.State, "reason %q", judged.Reason)
		f, _ := rig.host.follower(checkRigKey(), "pods")
		f.setReason(CheckCoverageIncomplete)
		requireUnproven(t, rig.judgeFinding(t, id), checks.JudgeReason(CheckCoverageIncomplete))
	})
}

// A part that left the list is judged clear although its finding is already resolved.
func TestJudgeSaysClearOfAPartThatIsNoLongerThere(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		schemaOf(rig.provider, `{"type":"object","properties":{"spec":{"type":"object","properties":{"parts":{"type":"array","items":{"type":"object","properties":{"name":{"type":"string"}}}}}}}}`)
		each := bodyCheck("part", `p.name != "fine"`, nil)
		each.Each = &check.Each{In: "self.body.spec.parts", As: "p"}
		loadChecks(t, rig, each)
		rig.start(t, "p1", checkRigConnection)
		body := func(names ...string) map[string]resourcev2.Value {
			parts := make([]resourcev2.Value, len(names))
			for i, name := range names {
				parts[i] = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"name": {Kind: "string", String: name}}}
			}
			return map[string]resourcev2.Value{"spec": {Kind: "map", Map: map[string]resourcev2.Value{"parts": {Kind: "list", List: parts}}}}
		}
		open := rig.listBody(t, body("bad", "fine"))
		found := rig.found("part")
		require.NotNil(t, found)
		require.Equal(t, checks.JudgeFires, rig.judgeFinding(t, found.ID).State)
		ingestChanged(open, ingestObservation(open, "one", "uid-1", body("fine"), nil))
		rig.judge()
		require.Zero(t, rig.findings().Len(), "the engine resolved it")

		judged := rig.judgeFinding(t, found.ID)

		require.Equal(t, checks.JudgeClear, judged.State, "reason %q", judged.Reason)
	})
}

// hookedFacts runs a step while the check reads the subject, which is while it judges it.
type hookedFacts struct {
	checks.FactReader
	step func()
}

func (h hookedFacts) Lookup(name string) (resourcev2.FactValue, bool) {
	h.step()
	return h.FactReader.Lookup(name)
}

// factRig is a rig whose one pod the facts check "phase" fires on, with a step that runs while it is judged again.
func factRig(t *testing.T, step *func()) (*checkRig, *checkPopulation, *checks.Finding) {
	t.Helper()
	rig := newCheckRig(t)
	loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
	rig.start(t, "p1", checkRigConnection)
	rig.list(t, "pods", resourcev2.EnumerationExhausted)
	require.Equal(t, 1, rig.findings().Len())
	f, _ := rig.host.follower(checkRigKey(), "pods")
	population := f.writer.population
	population.mu.Lock()
	for i := range population.rows {
		population.rows[i].Facts = hookedFacts{FactReader: population.rows[i].Facts, step: func() { (*step)() }}
	}
	population.mu.Unlock()
	return rig, population, rig.findings().At(0)
}

// Checks that are switched off while a subject is judged answer nothing of it.
func TestJudgeSaysNothingWhenChecksGoOffWhileItJudges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		step := func() {}
		rig, _, found := factRig(t, &step)
		step = func() { rig.background.Store(false) }

		requireUnproven(t, rig.judgeFinding(t, found.ID), checks.JudgeOff)
	})
}

// The proof is asked again after the judgement: a source lost while it ran proves nothing.
func TestJudgeSaysNothingWhenTheSourceIsLostWhileItJudges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		step := func() {}
		rig, _, found := factRig(t, &step)
		f, _ := rig.host.follower(checkRigKey(), "pods")
		step = func() { f.setReason(CheckCoverageUnavailable) }

		requireUnproven(t, rig.judgeFinding(t, found.ID), checks.JudgeReason(CheckCoverageUnavailable))
	})
}

// judgeWaiting starts a judgement of a finding while the test holds the population, and returns its answer's channel.
func judgeWaiting(ctx context.Context, rig *checkRig, id string) <-chan checks.Judgement {
	done := make(chan checks.Judgement, 1)
	go func() {
		judged, _ := rig.host.Judge(ctx, "p1", checkRigConnection, id)
		done <- judged
	}()
	synctest.Wait()
	return done
}

// The proof and the finding are asked for again once the population is held.
func TestJudgeAsksAgainUnderTheLockOfThePopulation(t *testing.T) {
	for name, tc := range map[string]struct {
		meanwhile func(t *testing.T, rig *checkRig, found *checks.Finding)
		reason    checks.JudgeReason
	}{
		"the finding was withdrawn": {func(t *testing.T, rig *checkRig, found *checks.Finding) {
			require.True(t, rig.host.engine.WithdrawType(found.Connection, "pods", nil))
		}, checks.JudgeNoFinding},
		"the source was lost": {func(_ *testing.T, rig *checkRig, _ *checks.Finding) {
			f, _ := rig.host.follower(checkRigKey(), "pods")
			f.setReason(CheckCoverageDenied)
		}, checks.JudgeReason(CheckCoverageDenied)},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				step := func() {}
				rig, population, found := factRig(t, &step)
				population.pass.Lock()
				done := judgeWaiting(t.Context(), rig, found.ID)
				tc.meanwhile(t, rig, found)
				before := rig.host.engine.Evaluations()

				population.pass.Unlock()

				requireUnproven(t, <-done, tc.reason)
				require.Equal(t, before, rig.host.engine.Evaluations(), "nothing is judged, and so nothing recorded")
			})
		})
	}
}

// A call that is given up does not wait for the scan that holds the population.
func TestJudgeThatIsGivenUpDoesNotWaitForAScan(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		step := func() {}
		rig, population, found := factRig(t, &step)
		population.pass.Lock()
		defer population.pass.Unlock()
		ctx, cancel := context.WithCancel(t.Context())
		done := judgeWaiting(ctx, rig, found.ID)

		cancel()
		synctest.Wait()

		select {
		case judged := <-done:
			require.Equal(t, checks.JudgeUnproven, judged.State)
		default:
			t.Error("the call waits for the population")
		}
	})
}

// A catalog revision that the host knows and has not read may hold what no rows show; neither does a follower that has
// published nothing.
func TestJudgeSaysNothingOfAnUnreadRevisionOrOfNoRows(t *testing.T) {
	for name, spoil := range map[string]func(rig *checkRig){
		"a newer revision is known": func(rig *checkRig) {
			rig.host.mu.Lock()
			defer rig.host.mu.Unlock()
			rig.host.connections[checkRigKey()].seen = "r-next"
		},
		"nothing is published": func(rig *checkRig) {
			f, _ := rig.host.follower(checkRigKey(), "pods")
			f.mu.Lock()
			defer f.mu.Unlock()
			releaseRows(f.rows)
			f.rows = nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				step := func() {}
				rig, _, found := factRig(t, &step)
				spoil(rig)

				requireUnproven(t, rig.judgeFinding(t, found.ID), checks.JudgeReason(CheckCoverageWaiting))
			})
		})
	}
}

// A check that could not decide is never taken for one that does not fire.
func TestJudgeNeverReadsAnUnknownResultAsClear(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, open, id := brokenRig(t)
		observation := ingestObservation(open, "one", "uid-1", checkBody("fine"), nil)
		observation.Record.Coverage = resourcev2.Coverage{Kind: "partial", Paths: []string{"/spec"}, Reason: "cut"}
		ingestChanged(open, observation)
		rig.judge()

		requireUnproven(t, rig.judgeFinding(t, id), checks.JudgeUndecided)
	})
}

// An object made again under the name is not the one the finding was of.
func TestJudgeSaysGoneOfAnObjectThatWasReplaced(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, open, id := brokenRig(t)
		ingestChanged(open, ingestObservation(open, "one", "uid-2", checkBody("fine"), nil))
		rig.judge()

		judged := rig.judgeFinding(t, id)

		require.Equal(t, checks.JudgeGone, judged.State, "reason %q", judged.Reason)
	})
}

// The params of a fix come from the facts as they are: none is bound for a type that may hold secrets.
func TestJudgeBindsNoFixOfASensitiveType(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		rig.provider.declare("pods", []resourcev2.FactField{{Name: "phase", Kind: resourcev2.FactKindString}}, &resourcev2.HistoryPolicy{Sensitive: true})
		require.Empty(t, rig.host.Engine().LoadPacks("p1", []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{{
			ID: "p1/phase", Version: "1.0.0", Title: "Running resource", Category: check.CategoryReliability,
			Severity: severity.Warning, Maturity: check.MaturityStable, Target: check.Target{Provider: "p1", Type: "pods"},
			When: `self.facts.phase == "Running"`, Message: "Resource is running",
			Fixes: []check.Fix{{ID: "repair", Action: &check.ActionRef{Plugin: "p1", ID: "repair"}, Params: map[string]string{"from": "self.facts.phase"}}},
		}}}}))
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		require.Equal(t, 1, rig.findings().Len())

		judged := rig.judgeFinding(t, rig.findings().At(0).ID)

		require.Equal(t, checks.JudgeFires, judged.State, "reason %q", judged.Reason)
		require.True(t, judged.Sensitive)
		require.Empty(t, judged.Fixes)
	})
}

func TestJudgeSaysWhichCheckAndParamsJudged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		schemaOf(rig.provider, checkBodySchema)
		broken := bodyCheck("broken", `self.body.spec.mode == params.mode`, nil)
		broken.Params = map[string]check.Param{"mode": {Schema: sdkaction.SchemaProperty{Type: sdkaction.SchemaString}, Default: []byte(`"broken"`)}}
		loadChecks(t, rig, broken)
		rig.start(t, "p1", checkRigConnection)
		rig.listBody(t, checkBody("broken"))
		found := rig.found("broken")
		require.NotNil(t, found)

		judged := rig.judgeFinding(t, found.ID)

		require.Equal(t, "1.0.0", judged.CheckVersion)
		require.Equal(t, map[string]json.RawMessage{"mode": []byte(`"broken"`)}, judged.Params)
		require.False(t, judged.Sensitive)
		require.True(t, judged.DataFrom.IsZero(), "the check reads no signal")
	})
}

// A person who opens a finding again and again does not quarantine its check.
func TestJudgeCountsNoBreach(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		schemaOf(rig.provider, `{"type":"object","properties":{"spec":{"type":"object","properties":{"parts":{"type":"array","items":{"type":"object","properties":{"name":{"type":"string"}}}}}}}}`)
		each := bodyCheck("part", `p.name != "fine"`, nil)
		each.Each = &check.Each{In: "self.body.spec.parts", As: "p"}
		loadChecks(t, rig, each)
		rig.start(t, "p1", checkRigConnection)
		body := func(count int) map[string]resourcev2.Value {
			parts := make([]resourcev2.Value, count)
			for i := range parts {
				parts[i] = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"name": {Kind: "string", String: strconv.Itoa(i)}}}
			}
			return map[string]resourcev2.Value{"spec": {Kind: "map", Map: map[string]resourcev2.Value{"parts": {Kind: "list", List: parts}}}}
		}
		open := rig.listBody(t, body(1))
		found := rig.found("part")
		require.NotNil(t, found)
		ingestChanged(open, ingestObservation(open, "one", "uid-1", body(checks.MaxOpenFindings), nil))
		rig.judge()

		for range checks.BreachLimit {
			requireUnproven(t, rig.judgeFinding(t, found.ID), checks.JudgeUndecided)
		}
	})
}

// A schema that waits to be read may mark what the one in use does not: the bodies are not covered from the moment it is
// asked for, and staging what the earlier one admits does not cover them again.
func TestRereadLeavesTheBodiesWaitingAtOnce(t *testing.T) {
	f := &checkFollower{asks: make(chan checkSchemaAsk, 1), adopted: true}

	f.reread("r2", "rep")

	require.Equal(t, CheckCoverageWaiting, f.bodyReason)
	f.bodiesStaged()
	require.Equal(t, CheckCoverageWaiting, f.bodyReason)
}

// writeProbe answers the facts of a subject, and says whether the population could be written while they were read.
type writeProbe struct {
	checks.FactReader
	population *checkPopulation
	writable   *bool
}

func (p writeProbe) Lookup(name string) (resourcev2.FactValue, bool) {
	if p.population.pass.TryLock() {
		p.population.pass.Unlock()
		*p.writable = true
	}
	return p.FactReader.Lookup(name)
}

// A newer upsert waits for the judgement: its verdict is recorded after it, and no older one overwrites it.
func TestJudgeHoldsThePopulationWhileItJudges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		require.Equal(t, 1, rig.findings().Len())
		found := rig.findings().At(0)
		f, _ := rig.host.follower(checkRigKey(), "pods")
		population := f.writer.population
		writable, asked := false, 0
		population.mu.Lock()
		for i := range population.rows {
			population.rows[i].Facts = writeProbe{FactReader: probeCounter{population.rows[i].Facts, &asked}, population: population, writable: &writable}
		}
		population.mu.Unlock()

		judged := rig.judgeFinding(t, found.ID)

		require.Equal(t, checks.JudgeFires, judged.State, "reason %q", judged.Reason)
		require.Positive(t, asked, "the check read the subject")
		require.False(t, writable, "no writer may change the population while it is judged")
	})
}

type probeCounter struct {
	checks.FactReader
	asked *int
}

func (p probeCounter) Lookup(name string) (resourcev2.FactValue, bool) {
	*p.asked++
	return p.FactReader.Lookup(name)
}
