package graphhistory_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

func TestScopeKeyDoesNotDependOnTheOrderOfTheEntries(t *testing.T) {
	forward := []graphhistory.ScopeEntry{{Dimension: "account", Value: "42"}, {Dimension: "region", Value: "eu-west-1"}}
	backward := []graphhistory.ScopeEntry{forward[1], forward[0]}

	assert.Equal(t, "account=42&region=eu-west-1", graphhistory.ScopeKey(forward))
	assert.Equal(t, graphhistory.ScopeKey(forward), graphhistory.ScopeKey(backward), "the order of the dimensions is not part of an identity")
	assert.Empty(t, graphhistory.ScopeKey(nil), "a type with no identity dimension has the empty key")
}

func TestScopeKeyRoundTripsEveryCharacterAValueCanHold(t *testing.T) {
	entries := []graphhistory.ScopeEntry{
		{Dimension: "a b", Value: "x&y=z"},
		{Dimension: "namespace", Value: ""},
		{Dimension: "unicode", Value: "caf\u00e9 \u2603 100%"},
		{Dimension: "z", Value: "+;/?#"},
	}

	key := graphhistory.ScopeKey(entries)
	parsed, err := graphhistory.ParseScopeKey(key)

	require.NoError(t, err)
	assert.Equal(t, entries, parsed)
	assert.Equal(t, key, graphhistory.ScopeKey(parsed), "the key a read returns is the key that was written")
}

func TestParseScopeKeyRefusesWhatScopeKeyWouldNotHaveWritten(t *testing.T) {
	for name, key := range map[string]string{
		"entries out of order":            "b=1&a=2",
		"a repeated dimension":            "a=1&a=2",
		"an empty dimension":              "=x",
		"a bad escape":                    "a=%zz",
		"a needless escape":               "a=%41",
		"a semicolon between the entries": "a=1;b=2",
		"a dimension without a value":     "a",
	} {
		_, err := graphhistory.ParseScopeKey(key)
		require.ErrorIs(t, err, graphhistory.ErrInvalid, name)
	}

	entries, err := graphhistory.ParseScopeKey("a=x+y&b=1+2")
	require.NoError(t, err)
	assert.Equal(t, []graphhistory.ScopeEntry{{Dimension: "a", Value: "x y"}, {Dimension: "b", Value: "1 2"}}, entries)
}

func TestAnAllowListNeverMeansEverything(t *testing.T) {
	admitted := graphhistory.Population{Environment: "env-1", Type: "pods", Scope: "namespace=default"}

	require.NoError(t, graphhistory.ValidateAllow([]graphhistory.Population{admitted}))
	require.ErrorIs(t, graphhistory.ValidateAllow(nil), graphhistory.ErrInvalid, "an empty list admits nothing")
	require.ErrorIs(t, graphhistory.ValidateAllow([]graphhistory.Population{}), graphhistory.ErrInvalid)
	require.ErrorIs(t, graphhistory.ValidateAllow([]graphhistory.Population{admitted, {Environment: "env-1", Type: ""}}), graphhistory.ErrInvalid, "one bad member refuses the list")

	tooMany := make([]graphhistory.Population, graphhistory.MaxAllow+1)
	for i := range tooMany {
		tooMany[i] = admitted
	}
	require.ErrorIs(t, graphhistory.ValidateAllow(tooMany), graphhistory.ErrInvalid)
	require.NoError(t, graphhistory.ValidateAllow(tooMany[:graphhistory.MaxAllow]))
}

func TestReferencesAndPopulationsRefuseTextTheHistoryCannotKeep(t *testing.T) {
	valid := graphhistory.Ref{Environment: "env-1", Type: "pods", Scope: "namespace=default", Name: "web-0"}
	require.NoError(t, valid.Validate())
	unscoped := valid
	unscoped.Scope = ""
	require.NoError(t, unscoped.Validate(), "a type with no scope has a reference with the empty scope key")

	for name, ref := range map[string]graphhistory.Ref{
		"no environment":         {Environment: "", Type: "pods", Scope: "", Name: "web-0"},
		"no type":                {Environment: "env-1", Type: "", Scope: "", Name: "web-0"},
		"no name":                {Environment: "env-1", Type: "pods", Scope: "", Name: ""},
		"a NUL byte":             {Environment: "env-1", Type: "pods", Scope: "", Name: "web\x00-0"},
		"text that is not UTF-8": {Environment: "env-1", Type: "pods", Scope: "", Name: "web\xff-0"},
		"a name too long":        {Environment: "env-1", Type: "pods", Scope: "", Name: strings.Repeat("n", graphhistory.MaxNameBytes+1)},
		"a scope too long":       {Environment: "env-1", Type: "pods", Scope: strings.Repeat("s", graphhistory.MaxNameBytes+1), Name: "web-0"},
		"a handle too long":      {Environment: graphhistory.Environment(strings.Repeat("e", graphhistory.MaxNameBytes+1)), Type: "pods", Scope: "", Name: "web-0"},
		"a type with a NUL":      {Environment: "env-1", Type: "po\x00ds", Scope: "", Name: "web-0"},
		"a scope with a NUL":     {Environment: "env-1", Type: "pods", Scope: "a=\x00", Name: "web-0"},
	} {
		require.ErrorIs(t, ref.Validate(), graphhistory.ErrInvalid, name)
	}
	longest := valid
	longest.Name = strings.Repeat("n", graphhistory.MaxNameBytes)
	require.NoError(t, longest.Validate(), "a name exactly at the bound is valid")

	require.ErrorIs(t, graphhistory.Population{Environment: "", Type: "pods", Scope: ""}.Validate(), graphhistory.ErrInvalid)
	require.ErrorIs(t, graphhistory.Population{Environment: "env-1", Type: "", Scope: ""}.Validate(), graphhistory.ErrInvalid)
	require.ErrorIs(t, graphhistory.Population{Environment: "env-1", Type: "pods", Scope: "a\x00"}.Validate(), graphhistory.ErrInvalid)
}

func TestAPopulationCoversTheResourcesOfItsTypeAndScope(t *testing.T) {
	ref := graphhistory.Ref{Environment: "env-1", Type: "pods", Scope: "namespace=default", Name: "web-0"}

	for name, test := range map[string]struct {
		population graphhistory.Population
		covers     bool
	}{
		"the scope of the resource":  {graphhistory.Population{Environment: "env-1", Type: "pods", Scope: "namespace=default"}, true},
		"every scope of the type":    {graphhistory.Population{Environment: "env-1", Type: "pods", Scope: ""}, true},
		"another scope":              {graphhistory.Population{Environment: "env-1", Type: "pods", Scope: "namespace=other"}, false},
		"another type":               {graphhistory.Population{Environment: "env-1", Type: "services", Scope: ""}, false},
		"another environment":        {graphhistory.Population{Environment: "env-2", Type: "pods", Scope: ""}, false},
		"a scope that merely begins": {graphhistory.Population{Environment: "env-1", Type: "pods", Scope: "namespace=def"}, false},
	} {
		assert.Equal(t, test.covers, test.population.Covers(ref), name)
	}
}

func TestAUnitIsPermittedByTheAllowListThatReadsItsTypeAndScope(t *testing.T) {
	allow := []graphhistory.Population{
		{Environment: "env-1", Type: "pods", Scope: "namespace=default"},
		{Environment: "env-1", Type: "services", Scope: ""},
	}

	for name, test := range map[string]struct {
		unit      graphhistory.Unit
		permitted bool
	}{
		"the scope an entry names":                  {graphhistory.Unit{Type: "pods", Scope: "namespace=default"}, true},
		"another scope of that type":                {graphhistory.Unit{Type: "pods", Scope: "namespace=other"}, false},
		"every scope of a type read in one scope":   {graphhistory.Unit{Type: "pods", Scope: ""}, false},
		"a scope of a type read in every scope":     {graphhistory.Unit{Type: "services", Scope: "namespace=other"}, true},
		"every scope of a type read in every scope": {graphhistory.Unit{Type: "services", Scope: ""}, true},
		"a type the list leaves out":                {graphhistory.Unit{Type: "secrets", Scope: ""}, false},
	} {
		assert.Equal(t, test.permitted, test.unit.Within("env-1", allow), name)
	}
	assert.False(t, graphhistory.Unit{Type: "pods", Scope: "namespace=default"}.Within("env-2", allow), "another environment")
	assert.False(t, graphhistory.Unit{Type: "pods", Scope: ""}.Within("env-1", nil), "an empty list permits nothing")
}

// An allow set says of a list what the unit and the population say of it by reading it through. Every list of up to three populations over a small alphabet that holds each of the
// cases that tell the two apart (an empty environment, type and scope, a scope that is every scope, and one that is not) is asked about every resource and unit of the alphabet.
func TestAnAllowSetHoldsWhatTheListItWasMadeFromHolds(t *testing.T) {
	environments := []graphhistory.Environment{"", "env-1", "env-2"}
	types := []string{"", "pods", "secrets"}
	scopes := []string{"", "namespace=a", "namespace=b"}
	var universe []graphhistory.Population
	for _, environment := range environments {
		for _, typ := range types {
			for _, scope := range scopes {
				universe = append(universe, graphhistory.Population{Environment: environment, Type: typ, Scope: scope})
			}
		}
	}
	check := func(allow []graphhistory.Population) {
		set := graphhistory.NewAllowSet(allow)
		for _, probe := range universe {
			ref := graphhistory.Ref{Environment: probe.Environment, Type: probe.Type, Scope: probe.Scope, Name: "n"}
			want := slices.ContainsFunc(allow, func(population graphhistory.Population) bool { return population.Covers(ref) })
			if set.Covers(ref) != want {
				t.Fatalf("the list %v and the resource %v: the set says %v, the list says %v", allow, ref, !want, want)
			}
			unit := graphhistory.Unit{Type: probe.Type, Scope: probe.Scope}
			if set.Within(probe.Environment, unit) != unit.Within(probe.Environment, allow) {
				t.Fatalf("the list %v and the unit %v of %q: the set and the list disagree", allow, unit, probe.Environment)
			}
		}
	}
	check(nil)
	for i, first := range universe {
		check([]graphhistory.Population{first})
		for j := i + 1; j < len(universe); j++ {
			check([]graphhistory.Population{first, universe[j]})
			for _, third := range universe[j+1:] {
				check([]graphhistory.Population{first, universe[j], third})
			}
		}
	}
	assert.False(t, graphhistory.AllowSet{}.Covers(graphhistory.Ref{Environment: "env-1", Type: "pods", Scope: "", Name: "n"}), "the zero value holds nothing")
}

func TestValidateUnitsRefusesWhatACoverageReadMayNotName(t *testing.T) {
	require.NoError(t, graphhistory.ValidateUnits(nil), "no unit asks to discover")
	units := make([]graphhistory.Unit, graphhistory.MaxCoverageUnits)
	for i := range units {
		units[i] = graphhistory.Unit{Type: "pods", Scope: strings.Repeat("s", i)}
	}
	require.NoError(t, graphhistory.ValidateUnits(units), "exactly the most is valid")

	for name, bad := range map[string][]graphhistory.Unit{
		"one over the most": append(units[:len(units):len(units)], graphhistory.Unit{Type: "pods", Scope: ""}),
		"no type":           {{Type: "", Scope: ""}},
		"a long type":       {{Type: strings.Repeat("t", graphhistory.MaxNameBytes+1), Scope: ""}},
		"a scope with NUL":  {{Type: "pods", Scope: "a=\x00"}},
		"a bad scope":       {{Type: "pods", Scope: "a=\xff"}},
	} {
		require.ErrorIs(t, graphhistory.ValidateUnits(bad), graphhistory.ErrInvalid, name)
	}
}
