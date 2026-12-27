package resource

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

const (
	projectSchema = `{"type":"object","properties":{"spec":{"type":"object","properties":{
		"paused":{"type":"boolean"},"replicas":{"type":"integer"},"mode":{"type":"string"},
		"token":{"type":"string","writeOnly":true},"status":{"type":"string"},
		"parts":{"type":"array","items":{"type":"object","properties":{"name":{"type":"string"},"limit":{"type":"integer"}}}}}},
		"status":{"type":"object","properties":{"ready":{"type":"integer"}}}}}`
	pausedWhen = `has(self.body.spec.paused) && self.body.spec.paused`
)

func node(members map[string]resourcev2.Value) resourcev2.Value {
	return resourcev2.Value{Kind: "map", Map: members}
}

func pausedBody() map[string]resourcev2.Value {
	return map[string]resourcev2.Value{"status": node(map[string]resourcev2.Value{"ready": {Kind: "int64", Int: "3"}}), "spec": node(map[string]resourcev2.Value{
		"paused": {Kind: "bool", Bool: true}, "replicas": {Kind: "int64", Int: "3"}, "mode": {Kind: "string", String: "on"},
		"parts": {Kind: "list", List: []resourcev2.Value{node(map[string]resourcev2.Value{
			"name": {Kind: "string", String: "a"}, "limit": {Kind: "int64", Int: "1"},
		})}},
	})}
}

func titled(c check.Check, title string) check.Check {
	c.Title = title
	return c
}

// projectRig holds one paused member that the check "paused" fires on, beside the other checks given.
func projectRig(t *testing.T, more ...check.Check) (*checkRig, *checks.Finding) {
	t.Helper()
	rig := newCheckRig(t)
	schemaOf(rig.provider, projectSchema)
	loadChecks(t, rig, append([]check.Check{titled(bodyCheck("paused", pausedWhen, nil), "Paused")}, more...)...)
	rig.start(t, "p1", checkRigConnection)
	rig.listBody(t, pausedBody())
	found := rig.found("paused")
	require.NotNil(t, found)
	return rig, found
}

func (r *checkRig) project(t *testing.T, id string, changes ...sdkaction.Change) checks.Projection {
	t.Helper()
	told, err := r.host.Project(t.Context(), "p1", checkRigConnection, id, changes)
	require.NoError(t, err)
	r.judge()
	return told
}

func resume() sdkaction.Change {
	return sdkaction.Change{Path: "/spec/paused", Op: sdkaction.ChangeRemove, Before: "true\n"}
}

func replace(path, before, after string) sdkaction.Change {
	return sdkaction.Change{Path: path, Op: sdkaction.ChangeReplace, Before: before, After: after}
}

func TestAProjectionSaysWhetherTheChangeClearsTheFinding(t *testing.T) {
	for name, change := range map[string]sdkaction.Change{
		"removed":     resume(),
		"set false":   replace("/spec/paused", "true", "false"),
		"whole spec":  {Path: "/spec", Op: sdkaction.ChangeReplace, After: `{"paused":false}`},
		"no value of": {Path: "/spec/paused", Op: sdkaction.ChangeRemove},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig, found := projectRig(t)

				require.Equal(t, checks.ProjectedClear, rig.project(t, found.ID, change).Finding)
			})
		})
	}
	synctest.Test(t, func(t *testing.T) {
		rig, found := projectRig(t)

		told := rig.project(t, found.ID, replace("/spec/replicas", "3", "4"))

		require.Equal(t, checks.ProjectedFires, told.Finding)
		require.Empty(t, told.Opens)
	})
}

// A change that does not fit what the host holds says nothing, and never that the finding clears.
func TestAProjectionOfAChangeThatDoesNotFitSaysNothing(t *testing.T) {
	for name, changes := range map[string][]sdkaction.Change{
		"none":                       nil,
		"another value before":       {replace("/spec/paused", "false", "false")},
		"another number before":      {resume(), replace("/spec/replicas", "2", "4")},
		"a path the body lacks":      {{Path: "/spec/other", Op: sdkaction.ChangeRemove}},
		"a parent the body lacks":    {{Path: "/metadata/name", Op: sdkaction.ChangeAdd, After: `"x"`}},
		"add of what is there":       {{Path: "/spec/paused", Op: sdkaction.ChangeAdd, After: "false"}},
		"add without a value":        {{Path: "/spec/other", Op: sdkaction.ChangeAdd}},
		"replace without a value":    {{Path: "/spec/paused", Op: sdkaction.ChangeReplace, Before: "true"}},
		"a value that is not JSON":   {{Path: "/spec/paused", Op: sdkaction.ChangeReplace, After: "false false"}},
		"the whole object":           {{Path: "", Op: sdkaction.ChangeReplace, After: "{}"}},
		"add to a list":              {resume(), {Path: "/spec/parts/1", Op: sdkaction.ChangeAdd, After: "{}"}},
		"removal from a list":        {resume(), {Path: "/spec/parts/0", Op: sdkaction.ChangeRemove}},
		"past the end of a list":     {resume(), replace("/spec/parts/1/limit", "", "2")},
		"below a scalar":             {resume(), replace("/spec/mode/x", "", "1")},
		"a null":                     {replace("/spec/mode", `"on"`, "null"), resume()},
		"a null within a value":      {{Path: "/spec", Op: sdkaction.ChangeReplace, After: `{"paused":false,"mode":null}`}},
		"a null within a list":       {replace("/spec/parts", "", `[null]`), resume()},
		"a value of another type":    {replace("/spec/paused", "true", `"no"`)},
		"the second does not fit":    {resume(), resume()},
		"a value that was held back": {{Path: "/spec/token", Op: sdkaction.ChangeReplace, Before: `"a"`, After: `"b"`}, resume()},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig, found := projectRig(t)

				told := rig.project(t, found.ID, changes...)

				require.Equal(t, checks.ProjectedNothing, told.Finding)
				require.Empty(t, told.Opens)
			})
		})
	}
}

// Only a check that reads the body and nothing else can be asked of a body that does not exist yet.
func TestAProjectionSaysNothingOfACheckThatReadsMoreThanTheBody(t *testing.T) {
	for name, more := range map[string]func(*check.Check){
		"a fact":  func(c *check.Check) { c.When = pausedWhen + ` && self.facts.phase != "x"` },
		"a clock": func(c *check.Check) { c.Clock = "1m" },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newCheckRig(t)
				schemaOf(rig.provider, projectSchema)
				paused := bodyCheck("paused", pausedWhen, nil)
				more(&paused)
				loadChecks(t, rig, paused)
				rig.start(t, "p1", checkRigConnection)
				rig.listBody(t, pausedBody())
				found := rig.found("paused")
				require.NotNil(t, found)

				require.Equal(t, checks.ProjectedNothing, rig.project(t, found.ID, resume()).Finding)
			})
		})
	}
}

func TestAProjectionSaysNothingOfASensitiveType(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		schemaOf(rig.provider, projectSchema)
		rig.provider.declare("pods", nil, &resourcev2.HistoryPolicy{Sensitive: true})
		require.Empty(t, rig.host.Engine().LoadPacks("p1", []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{{
			ID: "p1/named", Version: "1.0.0", Title: "Named", Category: check.CategoryReliability,
			Severity: severity.Warning, Maturity: check.MaturityStable, Target: check.Target{Provider: "p1", Type: "pods"},
			When: "true", Message: "Named",
		}}}}))
		rig.start(t, "p1", checkRigConnection)
		rig.listBody(t, pausedBody())
		require.Equal(t, 1, rig.findings().Len())

		require.Equal(t, checks.ProjectedNothing, rig.project(t, rig.findings().At(0).ID, resume()).Finding)
	})
}

func TestAProjectionNamesTheChecksThatWouldFire(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		aged := titled(bodyCheck("aged", `self.body.spec.replicas == 0`, nil), "Stopped by age")
		aged.Clock = "1m"
		each := titled(bodyCheck("limit", `p.limit > 5`, nil), "Limit too high")
		each.Each = &check.Each{In: "self.body.spec.parts", As: "p"}
		rig, found := projectRig(t,
			titled(bodyCheck("zero", `self.body.spec.replicas == 0`, nil), "Stopped"),
			titled(bodyCheck("running", `self.body.spec.replicas > 0`, nil), "Running"),
			aged, each)

		told := rig.project(t, found.ID, replace("/spec/replicas", "3", "0"), replace("/spec/parts/0/limit", "1", "9"))

		require.Equal(t, checks.ProjectedFires, told.Finding)
		require.Equal(t, []string{"Limit too high", "Stopped"}, told.Opens)
	})
}

func TestAProjectionSaysOfOnePartWhatTheChangeDoesToIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		schemaOf(rig.provider, projectSchema)
		each := bodyCheck("limit", `p.limit < 5`, nil)
		each.Each = &check.Each{In: "self.body.spec.parts", As: "p"}
		loadChecks(t, rig, each)
		rig.start(t, "p1", checkRigConnection)
		rig.listBody(t, pausedBody())
		found := rig.found("limit")
		require.NotNil(t, found)

		require.Equal(t, checks.ProjectedClear, rig.project(t, found.ID, replace("/spec/parts/0/limit", "1", "9")).Finding)
		require.Equal(t, checks.ProjectedFires, rig.project(t, found.ID, replace("/spec/parts/0/limit", "1", "2")).Finding)
		require.Equal(t, checks.ProjectedClear, rig.project(t, found.ID, sdkaction.Change{Path: "/spec/parts", Op: sdkaction.ChangeReplace, After: "[]"}).Finding)
	})
}

// A projection is a question: nothing that is held, found or counted is other for it.
func TestAProjectionRecordsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, found := projectRig(t, titled(bodyCheck("zero", `self.body.spec.replicas == 0`, nil), "Stopped"))
		coverage, before := rig.coverage(), rig.findings()
		held := *before.At(0)

		require.Equal(t, []string{"Stopped"}, rig.project(t, found.ID, resume(), replace("/spec/replicas", "3", "0")).Opens)

		require.Equal(t, 1, rig.findings().Len())
		require.Equal(t, held, *rig.findings().At(0))
		require.Equal(t, coverage, rig.coverage())
		require.Equal(t, checks.JudgeFires, rig.judgeFinding(t, found.ID).State, "the body that is held still is paused")
		require.Nil(t, rig.found("zero"))
	})
}

func TestAProjectionSaysNothingOfAFindingThatCannotBeJudged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, found := projectRig(t)
		rig.background.Store(false)

		require.Equal(t, checks.ProjectedNothing, rig.project(t, found.ID, resume()).Finding)
		require.Equal(t, checks.ProjectedNothing, rig.project(t, "other", resume()).Finding)
	})
}

// What a controller writes follows the change and no dry run shows it: a check that reads it is not said to open.
func TestAProjectionNamesNoCheckThatReadsTheStatus(t *testing.T) {
	for name, when := range map[string]string{
		"a member":  `self.body.status.ready < self.body.spec.replicas`,
		"with has":  `has(self.body.status) && self.body.spec.replicas > 3`,
		"the parts": `p.limit > self.body.status.ready`,
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				reads := titled(bodyCheck("behind", when, nil), "Behind")
				if name == "the parts" {
					reads.Each = &check.Each{In: "self.body.spec.parts", As: "p"}
				}
				rig, found := projectRig(t, reads)

				told := rig.project(t, found.ID, replace("/spec/replicas", "3", "5"), replace("/spec/parts/0/limit", "1", "9"))

				require.Equal(t, checks.ProjectedFires, told.Finding)
				require.Empty(t, told.Opens)
			})
		})
	}
}

// A check of another plugin is judged of what is lent to it, which a projection does not shape: it is not asked.
func TestAProjectionAsksNoCheckOfAnotherPlugin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, _ := newLendingRig(t, "pods")
		schemaOf(rig.provider, projectSchema)
		lent := acmeCheck("zero", "pods", `self.body.spec.replicas == 0`, map[string]string{"replicas": "self.body.spec.replicas"})
		loadAcme(t, rig, lent)
		loadChecks(t, rig, titled(bodyCheck("paused", pausedWhen, nil), "Paused"))
		rig.start(t, "p1", checkRigConnection)
		rig.listBody(t, pausedBody())
		found := rig.found("paused")
		require.NotNil(t, found)

		told := rig.project(t, found.ID, resume(), replace("/spec/replicas", "3", "0"))

		require.Equal(t, checks.ProjectedClear, told.Finding)
		require.Empty(t, told.Opens)
		rig.judge()
		require.Len(t, rig.live(), 1, "the lent check runs, and fires on nothing as the object is")
	})
}
