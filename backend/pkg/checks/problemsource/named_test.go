package problemsource_test

import (
	"encoding/json"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/problemsource"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// catalog is a connection whose types are known by their names, with the findings the test gives it.
type catalog struct {
	problemsource.Host
	store *checks.Store
	types map[string][]string
}

func (c *catalog) Connected(string, string) bool { return true }

func (c *catalog) Coverage(string, string) resource.CheckConnectionCoverage {
	return resource.CheckConnectionCoverage{}
}

func (c *catalog) Findings(_, _ string, q checks.Query) checks.Snapshot { return c.store.Findings(q) }

func (c *catalog) TypeNames(_, _, typ string) [3]string {
	for name, types := range c.types {
		for _, one := range types {
			if one == typ {
				return [3]string{name}
			}
		}
	}
	return [3]string{}
}

func (c *catalog) TypeNamed(_, _, name string) string {
	if types := c.types[name]; len(types) == 1 {
		return types[0]
	}
	return ""
}

type named struct {
	t     *testing.T
	store *checks.Store
	// severity is that of the findings that are made next.
	severity severity.Severity
	list     *problems.Registry
	host     *catalog
	src      *problemsource.Source
}

func newNamed(t *testing.T) *named {
	t.Helper()
	store := checks.NewStore(t.Context(), checks.SystemClock(), nil)
	n := &named{t: t, store: store, severity: severity.Error, list: problems.New(nil), src: nil, host: &catalog{
		Host: nil, store: store, types: map[string][]string{"Secret": {"secret"}, "Pod": {"pod"}, "Deployment": {"deployment"}},
	}}
	n.src = problemsource.New(problemsource.Config{
		Host: n.host, Registry: n.list, Checks: func() []checks.LoadedCheck { return nil },
		Damaged: func(string, string) bool { return false }, Background: func() bool { return true }, Holding: nil,
	})
	t.Cleanup(func() { n.src.Close(); n.list.Close() })
	return n
}

// finds has a finding open on an object of a scope, with the evidence of pairs of names and values.
func (n *named) finds(typ, scope, name string, evidence ...string) {
	n.t.Helper()
	var items []check.EvidenceItem
	for i := 0; i < len(evidence); i += 2 {
		value, err := json.Marshal(evidence[i+1])
		require.NoError(n.t, err)
		items = append(items, check.EvidenceItem{Name: evidence[i], Value: value})
	}
	ref := resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
		Provider: plugin, Authority: "a", Type: typ, Scope: []resourcev2.ScopeEntry{{Dimension: "space", Value: scope}}, ID: name,
	}}
	n.store.Apply([]checks.Verdict{{
		Subject: &checks.Subject{
			Connection: connection, Provider: plugin, Type: typ, Key: scope + "/" + typ + "/" + name, Durable: true, Reference: ref,
		},
		Check: checks.FindingCheck{Plugin: plugin, ID: checkID, Version: "1.0.0", Major: 1, Severity: n.severity, Declared: ""},
		Evaluations: []eval.Evaluation{{Check: checkID, Part: nil, Result: check.Result{
			Outcome: check.OutcomeFire, Message: name, Evidence: items,
		}}},
	}})
	n.src.Changed(plugin, connection)
}

func (n *named) heads() map[string]int {
	n.t.Helper()
	out := map[string]int{}
	all := func(*problems.Record) bool { return true }
	for _, group := range problems.Arrange(n.list.Snapshot(), all, 0).Groups {
		out[group.Head.Label+" "+group.Head.Title] += len(group.Members)
	}
	return out
}

// missing is the evidence of a finding whose object names a Secret that is not there.
func missing(name string) []string {
	return []string{"causeType", "secret", "causeName", name, "causeState", "missing"}
}

func owned(owner string, more ...string) []string {
	return append([]string{"ownerKind", "Deployment", "ownerName", owner}, more...)
}

func listed(t *testing.T, body func(n *named)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) { body(newNamed(t)) })
}

func settle() {
	time.Sleep(time.Second)
	synctest.Wait()
}

func TestFiveOwnersWithOneMissingThingHaveOneHead(t *testing.T) {
	listed(t, func(n *named) {
		for _, owner := range []string{"a", "b", "c", "d", "e"} {
			n.finds("pod", "shop", owner+"-1", owned(owner, missing("db-password")...)...)
		}
		settle()
		assert.Equal(t, map[string]int{"Secret db-password": 5}, n.heads())
	})
}

func TestOneOwnerHasNoHead(t *testing.T) {
	listed(t, func(n *named) {
		n.finds("pod", "shop", "a-1", owned("a", missing("db-password")...)...)
		n.finds("pod", "shop", "a-2", owned("a", missing("db-password")...)...)
		settle()
		assert.Empty(t, n.heads())
	})
}

func TestTheSameNameInTwoScopesIsTwoThings(t *testing.T) {
	listed(t, func(n *named) {
		for _, scope := range []string{"shop", "test"} {
			n.finds("pod", scope, "a", missing("db-password")...)
			n.finds("pod", scope, "b", missing("db-password")...)
		}
		settle()
		assert.Len(t, problems.Arrange(n.list.Snapshot(), func(*problems.Record) bool { return true }, 0).Groups, 2)
	})
}

func TestWhatCannotBeNamedMakesNoHead(t *testing.T) {
	long := strings.Repeat("n", 254)
	for _, evidence := range [][]string{
		{"causeType", "volume", "causeName", "x", "causeState", "missing"},
		{"causeType", "secret", "causeName", "x", "causeState", "broken"},
		{"causeType", "secret", "causeName", long, "causeState", "missing"},
		{"causeType", "secret", "causeState", "missing"},
	} {
		listed(t, func(n *named) {
			n.finds("pod", "shop", "a", evidence...)
			n.finds("pod", "shop", "b", evidence...)
			settle()
			assert.Empty(t, n.heads(), "%.80v", evidence)
		})
	}
}

func TestAProblemIsUnderTheProblemOfItsOwner(t *testing.T) {
	listed(t, func(n *named) {
		n.finds("deployment", "shop", "web")
		n.finds("pod", "shop", "web-1", owned("web")...)
		n.finds("pod", "test", "web-2", owned("web")...)
		settle()
		assert.Equal(t, map[string]int{"demo/widget.failed web": 1}, n.heads())
	})
}

func TestAnOwnerKindThatTwoTypesHaveLinksNothing(t *testing.T) {
	listed(t, func(n *named) {
		n.host.types["Deployment"] = []string{"deployment", "other-deployment"}
		n.finds("deployment", "shop", "web")
		n.finds("pod", "shop", "web-1", owned("web")...)
		settle()
		assert.Empty(t, n.heads())
	})
}

func TestAHeadGoesWithTheLastButOneOfItsRows(t *testing.T) {
	listed(t, func(n *named) {
		n.finds("pod", "shop", "a", missing("db-password")...)
		n.finds("pod", "shop", "b", missing("db-password")...)
		settle()
		require.Len(t, n.heads(), 1)
		// The object says it no longer.
		n.finds("pod", "shop", "b")
		settle()
		assert.Empty(t, n.heads())
	})
}

// A note on the owner, such as that somebody paused it, is no problem of the owner for errors to go under.
func TestAnOwnersNoteHeadsNothing(t *testing.T) {
	listed(t, func(n *named) {
		n.severity = severity.Info
		n.finds("deployment", "shop", "web")
		n.severity = severity.Error
		n.finds("pod", "shop", "web-1", owned("web")...)
		settle()
		assert.Empty(t, n.heads())
	})
}

func TestAThingThatOneCallsMissingIsMissing(t *testing.T) {
	for _, states := range [][2]string{{"missing", "incomplete"}, {"incomplete", "missing"}} {
		listed(t, func(n *named) {
			n.finds("pod", "shop", "a", "causeType", "secret", "causeName", "db", "causeState", states[0])
			n.finds("pod", "shop", "b", "causeType", "secret", "causeName", "db", "causeState", states[1])
			settle()
			groups := problems.Arrange(n.list.Snapshot(), func(*problems.Record) bool { return true }, 0).Groups
			require.Len(t, groups, 1)
			assert.Equal(t, "missing", groups[0].Thing.State, "%v", states)
			assert.Equal(t, "secret", groups[0].Thing.Type, "who may be told the name is judged by the type")
		})
	}
}

// A name that is not as it was written is another object's.
func TestANameWithWhatIsNotDrawnNamesNothing(t *testing.T) {
	listed(t, func(n *named) {
		n.finds("pod", "shop", "a", missing("db\u200bpassword")...)
		n.finds("pod", "shop", "b", missing("db\u200bpassword")...)
		settle()
		assert.Empty(t, n.heads())
	})
}
