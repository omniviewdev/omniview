package derived

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

// worstRule styles what has a finding whose worst is an error.
func worstRule() visuals.Rule {
	return visuals.Rule{ID: "worst", Target: target("pods"), When: []visuals.Selector{eq("checks.worst", visuals.StringScalar("error"))},
		Style: visuals.Style{Tone: visuals.ToneRed}}
}

func countRule(count float64) visuals.Rule {
	return visuals.Rule{ID: "count", Target: target("pods"), When: []visuals.Selector{eq("checks.count", visuals.NumberScalar(count))},
		Style: visuals.Style{Tone: visuals.ToneOrange}}
}

func countPresent() visuals.Rule {
	return visuals.Rule{ID: "counted", Target: target("pods"), When: []visuals.Selector{{Field: "checks.count", Op: visuals.OpPresent}},
		Style: visuals.Style{Tone: visuals.ToneOrange}}
}

func finding(id string, grade severity.Severity) CheckFinding {
	return CheckFinding{ID: id, Severity: grade}
}

func (h *harness) found(connection string, byAddressKey map[string][]CheckFinding) {
	h.engine.SetCheckFacts("fixture", connection, byAddressKey)
	h.settle()
}

func TestAUserRuleOnTheWorstFindingStylesTheObjectAndTellsItsWindows(t *testing.T) {
	h := newHarness(t)
	h.userRules(worstRule())
	h.upsert(nil, item{typ: "pods", id: "a"}, item{typ: "pods", id: "b"})
	h.sink.reset()

	h.found("one", map[string][]CheckFinding{h.key("pods", "a"): {finding("f1", severity.Warning), finding("f2", severity.Error)}})

	expectStyle(t, h.style("pods", "a"), VisualStyle{Tone: visuals.ToneRed})
	expectDefault(t, h.style("pods", "b"))
	require.Len(t, h.sink.changes, 1)
	assert.Equal(t, ResourceKeyPrefix+h.key("pods", "a"), h.sink.changes[0].Key)
}

func TestTheFactsAreAbsentAndNeverZeroWithNoFinding(t *testing.T) {
	h := newHarness(t)
	h.userRules(countPresent(), countRule(0))
	h.upsert(nil, item{typ: "pods", id: "a"})
	expectDefault(t, h.style("pods", "a"))

	h.found("one", map[string][]CheckFinding{h.key("pods", "a"): {finding("f1", severity.Info)}})
	expectStyle(t, h.style("pods", "a"), VisualStyle{Tone: visuals.ToneOrange})

	// A connection whose checks are off says nothing.
	h.found("one", nil)
	expectDefault(t, h.style("pods", "a"))
}

func TestOneFindingOfTwoConnectionsCountsOnceAndEachTakesOnlyItsOwnAway(t *testing.T) {
	h := newHarness(t)
	h.userRules(countRule(1))
	h.upsert(nil, item{typ: "pods", id: "a"})
	key := h.key("pods", "a")

	h.found("one", map[string][]CheckFinding{key: {finding("f1", severity.Warning)}})
	h.found("two", map[string][]CheckFinding{key: {finding("f1", severity.Warning)}})
	expectStyle(t, h.style("pods", "a"), VisualStyle{Tone: visuals.ToneOrange})

	h.found("one", nil)
	expectStyle(t, h.style("pods", "a"), VisualStyle{Tone: visuals.ToneOrange})

	h.found("two", map[string][]CheckFinding{key: {finding("f1", severity.Warning), finding("f2", severity.Warning)}})
	expectDefault(t, h.style("pods", "a"))
}

func TestAnObjectSeenAfterItsFindingHasTheFacts(t *testing.T) {
	h := newHarness(t)
	h.userRules(worstRule())
	h.found("one", map[string][]CheckFinding{h.key("pods", "a"): {finding("f1", severity.Error)}})

	h.upsert(nil, item{typ: "pods", id: "a"})

	expectStyle(t, h.style("pods", "a"), VisualStyle{Tone: visuals.ToneRed})
}

// A plugin's fact of the same name is not the host's: on the object, on a part of it, and on a link of a release.
func TestAPluginsFactOfTheSameNameIsNotReadByARule(t *testing.T) {
	h := newHarness(t)
	partRule := worstRule()
	partRule.ID, partRule.Part = "worst-part", "containers"
	h.userRules(worstRule(), partRule, countPresent())

	h.upsert(nil, item{typ: "pods", id: "a",
		facts: map[string]resourcev2.FactValue{"checks.worst": str("error"), "checks.count": resourcev2.NumberFact(3)},
		parts: []resourcev2.DerivedPart{{Category: "containers", Name: "c", Facts: map[string]resourcev2.FactValue{"checks.worst": str("error")}}},
	})

	expectDefault(t, h.style("pods", "a"))
	expectDefault(t, h.engine.Visual(ResourceKeyPrefix+h.key("pods", "a")+"#containers/c"))
	link := member("releases", "r", map[string]resourcev2.FactValue{"checks.worst": str("error")})
	set, err := NewFactSet(&resourcev2.DerivedFacts{Links: []resourcev2.DerivedLink{link}}, nil)
	require.NoError(t, err)
	_, read := set.links[0].Lookup("checks.worst")
	assert.False(t, read)
}

// What an agent or a plugin reads of the shared entity has no connection, so it says nothing of findings.
func TestWhatIsReadOfAnEntityHoldsNoFindingFact(t *testing.T) {
	h := newHarness(t)
	posed := item{typ: "pods", id: "a",
		facts: map[string]resourcev2.FactValue{"checks.worst": str("error"), "checks.count": resourcev2.NumberFact(3), "phase": str("Running")},
		parts: []resourcev2.DerivedPart{{Category: "containers", Name: "c", Facts: map[string]resourcev2.FactValue{"checks.count": resourcev2.NumberFact(1)}}},
	}
	h.upsert(nil, posed)
	h.found("one", map[string][]CheckFinding{h.key("pods", "a"): {finding("f1", severity.Error)}})

	held, ok := h.engine.Facts(h.key("pods", "a"))
	require.True(t, ok)
	record := &resourcev2.Record{Reference: *posed.reference(), Derived: &resourcev2.DerivedFacts{Facts: posed.facts, Parts: posed.parts}}
	described := h.engine.Describe([]DescribeInput{{AddressKey: h.key("pods", "a"), Record: record}, {AddressKey: "", Record: record}})

	for _, facts := range []EntityFacts{held, *described[0], *described[1]} {
		assert.NotContains(t, facts.Facts, "checks.worst")
		assert.NotContains(t, facts.Facts, "checks.count")
		assert.Contains(t, facts.Facts, "phase")
		require.Len(t, facts.Parts, 1)
		assert.Empty(t, facts.Parts[0].Facts)
	}
}

func TestACheckCannotReadTheFindingFacts(t *testing.T) {
	h := newHarness(t)
	h.upsert(nil, item{typ: "pods", id: "a", facts: map[string]resourcev2.FactValue{"checks.worst": str("error")}})
	h.found("one", map[string][]CheckFinding{h.key("pods", "a"): {finding("f1", severity.Error)}})
	n := h.entity("pods", "a")

	for _, reader := range []CheckFacts{
		{Facts: n.facts},
		{Reference: item{typ: "pods", id: "a"}.reference(), Name: "a", Facts: n.facts},
	} {
		for _, name := range []string{"checks.worst", "checks.count"} {
			_, ok := reader.Lookup(name)
			assert.False(t, ok, name)
		}
	}
}

func TestOnlyWhatARuleReadsIsResolvedAgain(t *testing.T) {
	h := newHarness(t)
	h.userRules(visuals.Rule{ID: "named", Target: target("pods"), When: []visuals.Selector{eq("name", visuals.StringScalar("a"))},
		Style: visuals.Style{Tone: visuals.ToneRed}}, countRule(2), visuals.Rule{ID: "deploys", Target: target("deployments"),
		When: []visuals.Selector{eq("checks.worst", visuals.StringScalar("error"))}, Style: visuals.Style{Tone: visuals.ToneRed}})
	h.upsert(nil, item{typ: "pods", id: "a"}, item{typ: "services", id: "s"})
	queued := func(byAddressKey map[string][]CheckFinding) int {
		h.engine.SetCheckFacts("fixture", "one", byAddressKey)
		h.engine.mu.Lock()
		defer h.engine.mu.Unlock()
		return len(h.engine.queue) - h.engine.head
	}

	assert.Zero(t, queued(map[string][]CheckFinding{h.key("services", "s"): {finding("f1", severity.Error)}}), "no rule of its type reads them")
	assert.Equal(t, 1, queued(map[string][]CheckFinding{h.key("pods", "a"): {finding("f2", severity.Error)}}))
	h.settle()
	// The count stays as it is: a rule of pods reads the count alone, so another worst is nothing to it.
	assert.Zero(t, queued(map[string][]CheckFinding{h.key("pods", "a"): {finding("f2", severity.Warning)}}))
}

// The rule editor offers what it can read: a plugin's declared fact of the same name is not offered beside the host's.
func TestTheRuleEditorIsOfferedTheFindingFacts(t *testing.T) {
	target := catalogTarget(&typeInfo{provider: fixtureProvider, typ: "pods",
		facts: []resourcev2.FactField{{Name: "checks.worst", Kind: resourcev2.FactKindBool}, {Name: "phase", Kind: resourcev2.FactKindString}}})

	kinds := map[string][]resourcev2.FactKind{}
	for _, field := range target.Facts {
		kinds[field.Name] = append(kinds[field.Name], field.Kind)
	}
	assert.Equal(t, []resourcev2.FactKind{resourcev2.FactKindString}, kinds["checks.worst"])
	assert.Equal(t, []resourcev2.FactKind{resourcev2.FactKindNumber}, kinds["checks.count"])
	assert.Contains(t, kinds, "phase")
}
