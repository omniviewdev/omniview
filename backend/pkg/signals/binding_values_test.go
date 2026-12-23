package signals_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// The values that a person gives with a binding, for the inputs of a recipe, and the datasource that a binding narrows
// its provider to.

func betaDatasource(uid string) signals.Source {
	return signals.Source{PluginID: beta, DatasourceUID: uid, DatasourceKind: "store"}
}

// recipeRouted is newRouted where alpha's memory is a recipe with the input "cluster", which beta evaluates over two
// datasources.
func recipeRouted(t *testing.T, store *documents, recipes ...signals.Descriptor) *routed {
	t.Helper()
	r := newRouted(t, store)
	if len(recipes) == 0 {
		recipes = []signals.Descriptor{recipeDescriptor("memory", "a")}
	}
	r.alpha.SetCatalog(owned(recipes...))
	r.other.SetCatalog(signals.Catalog{Epoch: "1", Evaluators: []signals.Evaluator{
		{Name: evaluatorName, Source: betaDatasource("ds-1")},
		{Name: evaluatorName, Source: betaDatasource("ds-2")},
	}})
	r.other.OnQuery(func(_ context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
		var response signals.QueryResponse
		for _, id := range q.Signals {
			response.Frames = append(response.Frames, numeric(betaDatasource(q.Datasource), id, q.Subjects, time.Now().UnixMicro()))
		}
		return response, nil
	})
	return r
}

func valued(value string) hub.Binding {
	binding := bound()
	binding.Values = []hub.BindingValue{{Name: "cluster", Value: value}}
	return binding
}

func clusterOf(t *testing.T, q signals.QueryRequest) string {
	t.Helper()
	require.Len(t, q.Recipes, 1)
	at := slices.IndexFunc(q.Recipes[0].Params, func(p signals.RecipeParam) bool { return p.Name == "cluster" })
	require.GreaterOrEqual(t, at, 0)
	return q.Recipes[0].Params[at].Value
}

func readMemory(t *testing.T, r *routed) signals.Frame {
	t.Helper()
	answer, err := r.hub.Query(t.Context(), window(), ofThing("memory"))
	require.NoError(t, err)
	require.Len(t, answer.Frames, 1)
	advance(time.Second)
	return answer.Frames[0]
}

// A document that was written before bindings held values is read and written as it was.
func TestADocumentOfS4StillReads(t *testing.T) {
	store := newDocuments()
	document := []byte(`{"version":1,"bindings":[{"about":{"plugin":"alpha","connection":"c1"},"datasource":"ds-1",` +
		`"told":{"plugin":"beta","connection":"b1"}}],"preferences":null}`)
	require.NoError(t, store.Save("routes", document))

	saved, err := hub.NewSaved(store)

	require.NoError(t, err)
	require.Equal(t, []hub.Binding{bound()}, saved.Bindings(about()))
	synctest.Test(t, func(t *testing.T) {
		r := recipeRouted(t, store)
		require.NoError(t, r.bind(t, bound()))
		assert.Empty(t, r.person.got, "a binding that is saved is not asked again")
	})
}

func TestAnInputTakesTheBindingsValue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := newDocuments()
		r := recipeRouted(t, store)
		require.NoError(t, r.bind(t, valued("east")))

		frame := readMemory(t, r)

		require.Equal(t, signals.StatusOK, frame.Meta.Status)
		require.Len(t, r.other.Queries(), 1)
		require.Equal(t, "east", clusterOf(t, r.other.Queries()[0]))
		catalog, err := r.hub.Catalog(t.Context(), window(), hub.CatalogRequest{Subject: thing(connection)})
		require.NoError(t, err)
		require.Equal(t, []string{"cluster"}, catalog.Descriptors[0].Selected.Inputs, "a screen can still ask for it")

		again, err := hub.NewSaved(store)
		require.NoError(t, err)
		assert.Equal(t, []hub.Binding{valued("east")}, again.Bindings(about()))
	})
}

func TestOtherValuesAskAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := recipeRouted(t, newDocuments())
		require.NoError(t, r.bind(t, valued("east")))
		readMemory(t, r)
		require.NoError(t, r.bind(t, valued("east")))
		require.Len(t, r.person.got, 1, "the same values are not asked again")

		require.NoError(t, r.bind(t, valued("west")))

		require.Len(t, r.person.got, 2)
		bindings, err := r.hub.ListBindings(window(), about())
		require.NoError(t, err)
		require.Equal(t, []hub.Binding{valued("west")}, bindings, "the values replace those of the binding")
		readMemory(t, r)
		require.Len(t, r.other.Queries(), 2, "no point of the old value is read")
		require.Equal(t, "west", clusterOf(t, r.other.Queries()[1]))
		require.NoError(t, r.hub.RemoveBinding(t.Context(), window(), bound()), "a binding is removed without its values")
		bindings, err = r.hub.ListBindings(window(), about())
		require.NoError(t, err)
		require.Empty(t, bindings)
	})
}

func TestARefusedQuestionKeepsTheOldValues(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := recipeRouted(t, newDocuments())
		require.NoError(t, r.bind(t, valued("east")))
		r.person.yes = false

		require.Error(t, r.bind(t, valued("west")))

		readMemory(t, r)
		require.Equal(t, "east", clusterOf(t, r.other.Queries()[0]))
	})
}

func TestOnlyTheBoundDatasourceServes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := recipeRouted(t, newDocuments())
		claims := func() []string {
			catalog, err := r.hub.Catalog(t.Context(), window(), hub.CatalogRequest{Subject: thing(connection)})
			require.NoError(t, err)
			var out []string
			for _, choice := range catalog.Descriptors {
				for _, claim := range append([]hub.Claim{choice.Selected}, choice.Alternatives...) {
					out = append(out, claim.Descriptor.Source.DatasourceUID)
				}
			}
			return out
		}
		require.NoError(t, r.bind(t, bound()))
		require.Equal(t, []string{"ds-1"}, claims())
		readMemory(t, r)
		require.Equal(t, "ds-1", r.other.Queries()[0].Datasource)

		require.NoError(t, r.hub.RemoveBinding(t.Context(), window(), bound()))
		every := bound()
		every.Datasource = ""
		require.NoError(t, r.bind(t, every))

		require.ElementsMatch(t, []string{"ds-1", "ds-2"}, claims(), "a binding with no datasource is of all of them")
	})
}

// The value of the binding of a datasource is taken over that of the binding of them all.
func TestTheValueOfTheNamedDatasourceWins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := recipeRouted(t, newDocuments())
		every := valued("anywhere")
		every.Datasource = ""
		require.NoError(t, r.bind(t, every))
		require.NoError(t, r.bind(t, valued("here")))

		readMemory(t, r)

		require.Equal(t, "ds-1", r.other.Queries()[0].Datasource)
		require.Equal(t, "here", clusterOf(t, r.other.Queries()[0]))
	})
}

func TestTheValueCapsHold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := recipeRouted(t, newDocuments())
		many := bound()
		for i := range hub.MaxBindingValues + 1 {
			many.Values = append(many.Values, hub.BindingValue{Name: fmt.Sprintf("n%02d", i), Value: "v"})
		}
		for name, binding := range map[string]hub.Binding{
			"too many":            many,
			"too long":            valued(strings.Repeat("v", hub.MaxBindingValueBytes+1)),
			"no value":            valued(""),
			"a word of a recipe":  valued("subject.id"),
			"a name twice":        {Subject: about(), Provider: told(), Values: []hub.BindingValue{{Name: "a", Value: "1"}, {Name: "a", Value: "2"}}},
			"a name of no length": {Subject: about(), Provider: told(), Values: []hub.BindingValue{{Name: "", Value: "1"}}},
		} {
			err := r.bind(t, binding)
			require.Equal(t, hub.ClassInvalid, hub.ClassOf(err), name)
		}
		require.Empty(t, r.person.got)
		longest := many
		longest.Values = longest.Values[:hub.MaxBindingValues]
		longest.Values[0].Value = strings.Repeat("v", hub.MaxBindingValueBytes)
		require.NoError(t, r.bind(t, longest))
	})
}

func TestAControlCharacterInAValueIsRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := recipeRouted(t, newDocuments())
		for _, value := range []string{"a\nb", "a\x00", "a\u202eb", "a\u200bb"} {
			err := r.bind(t, valued(value))
			require.Equal(t, hub.ClassInvalid, hub.ClassOf(err), "%q", value)
			require.NotContains(t, err.Error(), value)
		}
		require.Empty(t, r.person.got)
	})
}

func TestTheQuestionShowsEveryValue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := recipeRouted(t, newDocuments())
		binding := bound()
		binding.Values = []hub.BindingValue{{Name: "zone", Value: "z"}, {Name: "cluster", Value: "east"}}

		require.NoError(t, r.bind(t, binding))

		require.Len(t, r.person.got, 1)
		assert.Equal(t, []hub.BindingValue{{Name: "cluster", Value: "east"}, {Name: "zone", Value: "z"}}, r.person.got[0].Binding.Values)
		assert.Equal(t, "zone", binding.Values[0].Name, "the caller's list is not changed")
		encoded, err := json.Marshal(r.store.all())
		require.NoError(t, err)
		assert.NotEmpty(t, encoded)
	})
}

// A read that is under way when the values change is not answered with a mix: nothing is asked with the old value after
// the change.
func TestOneReadSeesOneSetOfBindings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := recipeRouted(t, newDocuments())
		require.NoError(t, r.bind(t, valued("east")))
		release := r.other.Hold()
		done := start(t.Context(), r.hub, window(), ofThing("memory"))
		synctest.Wait()

		require.NoError(t, r.bind(t, valued("west")))
		release()
		reply := <-done

		require.Error(t, reply.err)
		require.Empty(t, r.other.Queries())
		advance(time.Second)
		readMemory(t, r)
		require.Equal(t, "west", clusterOf(t, r.other.Queries()[0]))
	})
}

// Fourteen recipes of 4 KiB fit a catalog, and with a value of 1 KiB in each they pass what one query holds.
func TestRecipesOverTheBytesSplitTheBatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var recipes []signals.Descriptor
		var ids []string
		for i := range 14 {
			id := fmt.Sprintf("cpu%d", i)
			ids = append(ids, id)
			recipes = append(recipes, recipeDescriptor(id, strings.Repeat("x", signals.MaxRecipeExpressionBytes)))
		}
		r := recipeRouted(t, newDocuments(), recipes...)
		require.NoError(t, r.bind(t, valued(strings.Repeat("v", hub.MaxBindingValueBytes))))

		answer, err := r.hub.Query(t.Context(), window(), ofThing(ids...))

		require.NoError(t, err)
		require.Empty(t, answer.NoData)
		require.Greater(t, len(r.other.Queries()), 1)
		asked := 0
		for _, q := range r.other.Queries() {
			require.NoError(t, q.ValidatePublished())
			asked += len(q.Signals)
		}
		require.Equal(t, len(ids), asked)
	})
}
