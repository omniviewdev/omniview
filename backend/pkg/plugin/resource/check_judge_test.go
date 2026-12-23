package resource

import (
	"context"
	"strconv"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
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

func (r *checkRig) judgeFinding(t *testing.T, id string) CheckJudgement {
	t.Helper()
	judged, err := r.host.Judge(t.Context(), "p1", checkRigConnection, id)
	require.NoError(t, err)
	r.judge()
	return judged
}

func requireUnproven(t *testing.T, judged CheckJudgement, reason CheckJudgeReason) {
	t.Helper()
	require.Equal(t, CheckJudgeUnproven, judged.State, "reason %q", judged.Reason)
	require.Equal(t, reason, judged.Reason)
	require.Empty(t, judged.Fixes)
}

func TestJudgeSaysAFindingStillFiresAndBindsItsFixes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, _, id := brokenRig(t)

		judged := rig.judgeFinding(t, id)

		require.Equal(t, CheckJudgeFires, judged.State, "reason %q", judged.Reason)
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

		require.Equal(t, CheckJudgeClear, judged.State, "reason %q", judged.Reason)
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
	cases := map[CheckJudgeReason]func(t *testing.T, rig *checkRig){
		CheckJudgeOff: func(_ *testing.T, rig *checkRig) { rig.background.Store(false) },
		CheckJudgeStopped: func(_ *testing.T, rig *checkRig) {
			rig.host.connectionStopped("p1", checkRigConnection)
		},
	}
	for _, reason := range []CheckCoverageReason{
		CheckCoverageWaiting, CheckCoverageUnsupported, CheckCoverageDenied, CheckCoverageUnavailable, CheckCoverageOverLimit,
		CheckCoverageIncomplete, CheckCoverageNoBody, CheckCoverageWithheld,
	} {
		cases[CheckJudgeReason(reason)] = func(t *testing.T, rig *checkRig) { follow(t, rig).setReason(reason) }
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

		requireUnproven(t, rig.judgeFinding(t, found.ID), CheckJudgeQuarantined)
	})
}

// A source that was lost holds nothing: what it listed is neither clear nor gone.
func TestJudgeSaysNothingOfALostSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, _, id := brokenRig(t)
		f, _ := rig.host.follower(checkRigKey(), "pods")
		f.lost(CheckCoverageUnavailable)
		rig.judge()

		requireUnproven(t, rig.judgeFinding(t, id), CheckJudgeReason(CheckCoverageUnavailable))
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
		requireUnproven(t, rig.judgeFinding(t, "any"), CheckJudgeReason(CheckCoverageWaiting))
		require.NoError(t, rig.host.Close())
	})
}

func TestJudgeOfAFindingThatIsNotHeld(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, _, _ := brokenRig(t)

		requireUnproven(t, rig.judgeFinding(t, "nothing"), CheckJudgeNoFinding)
	})
}

func TestJudgeOfAFindingWhoseCheckNoLongerRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, _, id := brokenRig(t)
		loadChecks(t, rig, bodyCheck("other", judgedMode, nil))
		rig.judge()

		requireUnproven(t, rig.judgeFinding(t, id), CheckJudgeWithdrawn)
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

		require.Equal(t, CheckJudgeGone, judged.State, "reason %q", judged.Reason)
		f, _ := rig.host.follower(checkRigKey(), "pods")
		f.setReason(CheckCoverageIncomplete)
		requireUnproven(t, rig.judgeFinding(t, id), CheckJudgeReason(CheckCoverageIncomplete))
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
		require.Equal(t, CheckJudgeFires, rig.judgeFinding(t, found.ID).State)
		ingestChanged(open, ingestObservation(open, "one", "uid-1", body("fine"), nil))
		rig.judge()
		require.Zero(t, rig.findings().Len(), "the engine resolved it")

		judged := rig.judgeFinding(t, found.ID)

		require.Equal(t, CheckJudgeClear, judged.State, "reason %q", judged.Reason)
	})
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

		require.Equal(t, CheckJudgeFires, judged.State, "reason %q", judged.Reason)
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
