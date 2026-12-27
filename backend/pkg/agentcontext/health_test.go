package agentcontext

import (
	"fmt"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/agentout/agentouttest"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

const firstFinding = "fixture-plugin/c1/id-alpha"

// failing is n open findings of one object, as the port answers them.
func failing(n int) Findings {
	out := Findings{Open: n, Worst: severity.Error}
	for i := range n {
		out.Listed = append(out.Listed, Finding{
			Check: fmt.Sprintf("fixture-plugin/check-%d", i), Title: fmt.Sprintf("Check %d fails", i), Severity: severity.Error,
		})
	}
	return out
}

func healthAt(t testing.TB, tree members, member string) members {
	t.Helper()
	health, ok := at(tree, member)["health"].(members)
	require.True(t, ok, "no health of the %s: %v", member, tree[member])
	return health
}

func (r *rig) detail(t testing.TB, typ string) {
	t.Helper()
	r.publish(t, "main", detailOf(typ, "alpha"))
}

func TestASubjectSaysItsOpenFindings(t *testing.T) {
	r := newRig(t)
	found := failing(6)
	found.Suppressed, found.Snoozed, found.Resolving, found.Stale, found.CouldNotJudge = 1, 2, 3, 4, 5
	r.host.find(firstFinding, found)
	r.detail(t, "widgets")

	body, tree := r.read(t, newGate())

	golden(t, "health", body)
	unchangedByTheRelay(t, body)
	health := healthAt(t, tree, "subject")
	assert.Len(t, health["findings"], 5, "six findings list five")
	assert.InDelta(t, 6, health["open"], 0, "and count six")
	assert.Equal(t, []string{"fixture-plugin/c1/widgets/id-alpha"}, r.host.asked, "asked of the subject's own object")
}

func TestNoFindingsNotCheckedAndCouldNotJudgeAreDifferent(t *testing.T) {
	r := newRig(t)
	r.detail(t, "widgets")

	_, tree := r.read(t, newGate())
	assert.Equal(t, members{"checked": true, "open": float64(0)}, healthAt(t, tree, "subject"))

	r.host.find(firstFinding, Findings{Checks: 3, CouldNotJudge: 2})
	_, tree = r.read(t, newGate())
	assert.Equal(t, members{"checked": true, "open": float64(0), "checks": float64(3), "couldNotJudge": float64(2)}, healthAt(t, tree, "subject"))

	// Where no check could judge, how many there are is said beside why.
	r.host.find(firstFinding, Findings{Uncovered: "could-not-judge", Checks: 1, CouldNotJudge: 1})
	_, tree = r.read(t, newGate())
	assert.Equal(t, members{"checked": false, "why": "could-not-judge", "checks": float64(1), "couldNotJudge": float64(1)}, healthAt(t, tree, "subject"))

	for _, why := range []string{"off", "denied", "waiting", "unsupported", "turned-off", "unavailable"} {
		r.host.find(firstFinding, Findings{Uncovered: why})
		body, uncovered := r.read(t, newGate())
		assert.Equal(t, members{"checked": false, "why": why}, healthAt(t, uncovered, "subject"))
		assert.NotContains(t, body, "healthy")
	}

	// What a type that is only partly checked was found to have is shown beside why, as the findings section shows it.
	found := failing(1)
	found.Uncovered = "incomplete"
	r.host.find(firstFinding, found)
	_, tree = r.read(t, newGate())
	health := healthAt(t, tree, "subject")
	assert.Equal(t, false, health["checked"])
	assert.InDelta(t, 1, health["open"], 0)
	assert.Len(t, health["findings"], 1)
}

func TestAWithheldTypeHasNoHealthAndIsNotAskedFor(t *testing.T) {
	for _, typ := range []string{"gadgets", "sprockets", "undeclared"} {
		r := newRig(t)
		r.host.find(firstFinding, failing(3))
		r.detail(t, typ)

		body, tree := r.read(t, newGate())

		assert.Equal(t, "not shown for this type", at(tree, "subject")["health"])
		assert.NotContains(t, body, "check-0")
		assert.NotContains(t, body, "fails")
		assert.Empty(t, r.host.asked, typ)
	}
}

func TestASubjectThatIsNotShownHasNoFindingsAsked(t *testing.T) {
	for name, narrow := range map[string]func(*fakeGate){
		"plugin off":         func(g *fakeGate) { g.off["fixture-plugin"] = true },
		"connection blocked": func(g *fakeGate) { g.unseen["fixture-plugin/c1"] = true },
		"resources not read": func(g *fakeGate) { g.unread["fixture-plugin/c1"] = true },
		"sharing off":        func(g *fakeGate) { g.sharing = SharingOff },
	} {
		r, gate := newRig(t), newGate()
		narrow(gate)
		r.host.find(firstFinding, failing(3))
		r.detail(t, "widgets")

		body, _ := r.read(t, gate)

		assert.NotContains(t, body, "health", name)
		assert.NotContains(t, body, "check-0", name)
		assert.Empty(t, r.host.asked, name)
	}
}

func TestOnlyTheSubjectAndTheFocusSayTheirFindings(t *testing.T) {
	r := newRig(t)
	record := pageOf("list", "widgets")
	record["subject"] = members{"kind": "type", "route": members{"connection": "c1"}, "plugin": "fixture-plugin", "provider": "widgets", "type": "widgets"}
	record["selection"] = members{"count": 1, "subjects": []any{subjectOf("c1", "widgets", "id-alpha", "")}}
	record["panel"] = members{"tool": "logs", "subject": subjectOf("c1", "widgets", "id-alpha", "")}
	record["focus"] = subjectOf("c1", "widgets", "id-focus", "")
	r.host.find("fixture-plugin/c1/id-focus", failing(1))
	r.publish(t, "main", record)

	body, tree := r.read(t, newGate())

	assert.Equal(t, 1, strings.Count(body, `"health"`))
	assert.InDelta(t, 1, healthAt(t, tree, "focus")["open"], 0)
	assert.Equal(t, []string{"fixture-plugin/c1/widgets/id-focus"}, r.host.asked)
}

// A focus on another connection does not say its plugin: the findings are of the one plugin that owns the connection,
// and where two do, whose object it is is not known, and nothing is said.
func TestAFocusOfAConnectionThatTwoPluginsOwnSaysNoFindings(t *testing.T) {
	r := newRig(t)
	record := pageOf("graph", "g")
	record["focus"] = subjectOf("c1", "widgets", "id-alpha", "")
	r.host.find(firstFinding, failing(1))
	r.publish(t, "main", record)

	body, _ := r.read(t, newGate())

	assert.NotContains(t, body, "health")
	assert.Empty(t, r.host.asked)

	at(record, "focus", "route")["connection"] = "c2"
	r.publish(t, "main", record)
	_, tree := r.read(t, newGate())
	assert.InDelta(t, 0, healthAt(t, tree, "focus")["open"], 0)
	assert.Equal(t, []string{"fixture-plugin/c2/widgets/id-alpha"}, r.host.asked)
}

func TestAChecksNameNeedsTheContentOfItsPlugin(t *testing.T) {
	r, gate := newRig(t), newGate()
	found := failing(2)
	r.host.owners[found.Listed[1].Check] = "other-plugin"
	r.host.find(firstFinding, found)
	r.detail(t, "widgets")

	gate.content["other-plugin"] = true
	body, tree := r.read(t, gate)
	assert.InDelta(t, 2, healthAt(t, tree, "subject")["open"], 0)
	assert.Contains(t, body, "check-0")
	assert.NotContains(t, body, "check-1")

	// Without the content of the object's own plugin no check is named, whoever's it is.
	gate = newGate()
	gate.content["fixture-plugin"] = true
	body, tree = r.read(t, gate)
	assert.InDelta(t, 2, healthAt(t, tree, "subject")["open"], 0)
	assert.Equal(t, "error", healthAt(t, tree, "subject")["severity"])
	assert.NotContains(t, body, "check-")
	assert.NotContains(t, body, "fails")
}

func TestTheTextsOfACheckAreCleaned(t *testing.T) {
	token := "ghp_" + strings.Repeat("A1b2", 9)
	r := newRig(t)
	r.host.find(firstFinding, Findings{Open: 3, Worst: severity.Warning, Listed: []Finding{
		{Check: "fixture-plugin/a", Title: "token " + token + "\u202e\nmore", Severity: severity.Warning},
		{Check: "fixture-plugin/" + token, Title: "dropped-title", Severity: severity.Warning},
		{Check: "fixture-plugin/b\u202e", Title: "dropped-too", Severity: severity.Warning},
	}})
	r.detail(t, "widgets")

	body, tree := r.read(t, newGate())

	for _, secret := range []string{token, "\u202e", "\\u202e", "\\n", "dropped"} {
		assert.NotContains(t, body, secret)
	}
	assert.Len(t, healthAt(t, tree, "subject")["findings"], 1, "an id is not rewritten: its finding is only counted")
	assert.InDelta(t, 3, healthAt(t, tree, "subject")["open"], 0)
	unchangedByTheRelay(t, body)
}

func TestTheTitleOfACheckStaysInsideTheEnvelope(t *testing.T) {
	for _, item := range agentouttest.Corpus() {
		r := newRig(t)
		r.host.find(firstFinding, Findings{Open: 1, Worst: severity.Error, Listed: []Finding{{Check: "fixture-plugin/a", Title: item.Text, Severity: severity.Error}}})
		r.detail(t, "widgets")

		body, _ := r.read(t, newGate())
		text := Quoted([]byte(body))

		require.LessOrEqual(t, len(body), 8<<10, item.Name)
		assert.Equal(t, 1, strings.Count(strings.ToLower(text), "<omniview"), item.Name)
		assert.Equal(t, 1, strings.Count(strings.ToLower(text), "</omniview"), item.Name)
		assert.Equal(t, body, string(agentout.RedactJSON([]byte(body))), item.Name)
	}
}

func TestTheListsOfFindingsAreCutAfterTheSelectionAndCounted(t *testing.T) {
	r := newRig(t)
	r.host.find("fixture-plugin/c1/id-focus", failing(5))
	r.host.find(firstFinding, failing(5))
	record := detailOf("widgets", "alpha")
	record["focus"] = subjectOf("c1", "widgets", "id-focus", "")
	record["selection"] = members{"count": 40, "subjects": many(20)}
	r.publish(t, "main", record)

	_, whole := r.read(t, newGate())
	require.Zero(t, number(t, whole, "truncated", "subjects"), "this test needs a room that holds everything")

	// Room for everything but the selection, and then but the lists of findings.
	fits := func(limit int) members {
		_, tree := r.readOf(t, newGate(), "", roomFor(limit))
		return tree
	}
	tree := fits(3 << 10)
	assert.Positive(t, number(t, tree, "truncated", "subjects"))
	assert.Len(t, healthAt(t, tree, "subject")["findings"], 5, "the selection is cut first")

	tree = fits(1100)
	assert.Empty(t, entries(t, tree, "selection", "subjects"))
	require.NotNil(t, tree["subject"])
	listed, _ := healthAt(t, tree, "subject")["findings"].([]any)
	focused, _ := healthAt(t, tree, "focus")["findings"].([]any)
	assert.Equal(t, 10-len(listed)-len(focused), number(t, tree, "truncated", "findings"))
	assert.InDelta(t, 5, healthAt(t, tree, "subject")["open"], 0, "what is counted stays")
}

func TestAChangeOfTheFindingsOfWhatIsShownTellsTheWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, gate := newRig(t), newGate()
		r.detail(t, "widgets")
		require.Zero(t, r.host.followed, "nothing is followed while nothing watches")
		current, _ := r.watch(t, gate, "")
		synctest.Wait()

		r.host.find(firstFinding, failing(1))
		synctest.Wait()
		assert.Equal(t, 1, current.told)

		r.host.find("fixture-plugin/c1/another", failing(1))
		synctest.Wait()
		assert.Equal(t, 1, current.told, "a finding of an object that is not shown says nothing")

		_, _ = r.watch(t, gate, "")
		synctest.Wait()
		assert.Equal(t, 1, r.host.followed, "one view follows once")
		r.view.Close()
		assert.Zero(t, r.host.followed)
	})
}

func TestAWatchOfAWithheldTypeIsToldNothingOfItsFindings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.detail(t, "gadgets")
		current, _ := r.watch(t, newGate(), "")
		synctest.Wait()

		r.host.find(firstFinding, failing(1))
		synctest.Wait()

		assert.Zero(t, current.told)
		assert.Empty(t, r.host.asked)
	})
}
