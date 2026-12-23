package signals_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/unit"
)

// The recipes of the connection's own plugin, hubtest.Alpha, which another plugin, hubtest.Beta, evaluates over one of
// its datasources.

const (
	evaluatorName = "eval"
	evaluatorUID  = "ds-1"
)

func evaluated() signals.Source {
	return signals.Source{PluginID: hubtest.Beta, DatasourceUID: evaluatorUID, DatasourceKind: "store"}
}

func recipeOf(signal, expression string) *signals.Recipe {
	return &signals.Recipe{
		ID: signal, Evaluator: evaluatorName, Expression: expression, Unit: unit.None,
		Params: []signals.RecipeParam{{Name: "thing", Value: "subject.id"}, {Name: "cluster", Value: ""}},
	}
}

// recipeDescriptor is a descriptor of Alpha whose values another source computes.
func recipeDescriptor(signal, expression string) signals.Descriptor {
	d := descriptor(hubtest.Alpha, signal)
	d.Source = signals.Source{PluginID: hubtest.Alpha, ProviderID: "recipes"}
	d.Recipe = recipeOf(signal, expression)
	d.RangeReuse = true
	return d
}

func owned(descriptors ...signals.Descriptor) signals.Catalog {
	return signals.Catalog{Descriptors: descriptors, Epoch: "1"}
}

// evaluating is a provider that evaluates recipes and answers each signal of a query for each subject.
func evaluating() *hubtest.Fake {
	fake := hubtest.NewFake()
	fake.SetCatalog(signals.Catalog{Epoch: "1", Evaluators: []signals.Evaluator{
		{Name: evaluatorName, Source: evaluated(), RangeReuse: true},
	}})
	fake.OnQuery(func(_ context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
		if q.Window.Range != nil {
			return series(evaluated(), q), nil
		}
		var response signals.QueryResponse
		for _, id := range q.Signals {
			response.Frames = append(response.Frames, numeric(evaluated(), id, q.Subjects, time.Now().UnixMicro()))
		}
		return response, nil
	})
	return fake
}

func series(source signals.Source, q signals.QueryRequest) signals.QueryResponse {
	var response signals.QueryResponse
	w := *q.Window.Range
	for _, subject := range q.Subjects {
		for _, id := range q.Signals {
			b := signals.NewGridSeries(signals.SeriesSpec{Source: source, Signal: id}, signals.Grid{From: w.From, Step: w.Step})
			if _, err := b.AddSubject(subject.PluginID, subject.Subject); err != nil {
				panic(err)
			}
			for at := w.From; at <= w.To; at += w.Step {
				b.Point(1)
			}
			frame, err := b.Frame()
			if err != nil {
				panic(err)
			}
			response.Frames = append(response.Frames, frame)
		}
	}
	return response
}

// plain is a provider of Alpha with the catalog, which answers what it is asked natively.
func plain(catalog signals.Catalog) *hubtest.Fake {
	fake := hubtest.NewFake()
	fake.SetCatalog(catalog)
	fake.OnQuery(func(_ context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
		var response signals.QueryResponse
		for _, id := range q.Signals {
			response.Frames = append(response.Frames, numeric(hubtest.Source(hubtest.Alpha), id, q.Subjects, time.Now().UnixMicro()))
		}
		return response, nil
	})
	return fake
}

func needsASource(t *testing.T, status signals.Status, message string) {
	t.Helper()
	require.Equal(t, signals.StatusUnsupported, status)
	require.Contains(t, message, "needs a source")
}

func TestARecipeIsNeverAskedOfItsOwner(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		owner := plain(owned(recipeDescriptor("cpu", "a")))
		h := configured(t, hub.Config{Providers: hubtest.Providers{hubtest.Alpha: owner}})

		catalog := warm(t, h)
		require.Len(t, catalog.Descriptors, 1)
		needsASource(t, catalog.Descriptors[0].Selected.Status, catalog.Descriptors[0].Selected.Message)
		require.Empty(t, catalog.Descriptors[0].Alternatives)

		for _, request := range []hub.QueryRequest{current("a", "cpu"), history(1, 3)} {
			answer := mustQuery(t, h, request)
			require.Len(t, answer.Frames, 1)
			needsASource(t, answer.Frames[0].Meta.Status, answer.Frames[0].Meta.Message)
		}
		require.Empty(t, owner.Queries())
	})
}

func TestAnUnboundEvaluatorIsToldNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		other := evaluating()
		h := configured(t, hub.Config{Providers: hubtest.Providers{
			hubtest.Alpha: plain(owned(recipeDescriptor("cpu", "a"))), hubtest.Beta: other,
		}})
		warm(t, h)

		mustQuery(t, h, current("a", "cpu"))
		mustQuery(t, h, history(1, 3))

		require.Empty(t, other.Calls())
	})
}

func TestABoundEvaluatorGetsTheRecipeAndItsOwnConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		owner := plain(owned(recipeDescriptor("cpu", "a")))
		other := evaluating()
		h := configured(t, withSources(owner, other))
		catalog := warm(t, h)
		require.Len(t, catalog.Descriptors, 1)
		claim := catalog.Descriptors[0].Selected
		require.Equal(t, signals.StatusOK, claim.Status)
		require.Equal(t, route(hubtest.Beta, "provider-route"), claim.Provider)
		require.Equal(t, evaluated(), claim.Descriptor.Source)
		require.Equal(t, []string{"cluster"}, claim.Inputs)

		mustQuery(t, h, current("a", "cpu"))

		require.Empty(t, owner.Queries())
		require.Len(t, other.Queries(), 1)
		q := other.Queries()[0]
		require.NoError(t, q.ValidatePublished())
		require.Equal(t, "provider-route", q.Connection)
		require.Equal(t, evaluatorUID, q.Datasource)
		require.Equal(t, []signals.Recipe{*recipeOf("cpu", "a")}, q.Recipes)
		require.Equal(t, hubtest.Alpha, q.Subjects[0].PluginID)
		require.Equal(t, "provider-route", q.Subjects[0].Subject.Route.Connection)
	})
}

func TestItsFramesComeBackOnTheSubjectsRoute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := configured(t, withSources(plain(owned(recipeDescriptor("cpu", "a"))), evaluating()))
		warm(t, h)

		answer := mustQuery(t, h, current("a", "cpu"))

		require.Len(t, answer.Frames, 1)
		require.Equal(t, signals.StatusOK, answer.Frames[0].Meta.Status)
		require.Equal(t, connection, answer.Frames[0].Meta.Subjects[0].Subject.Route.Connection)
		require.Equal(t, hubtest.Alpha, answer.Frames[0].Meta.Subjects[0].PluginID)
		require.Equal(t, evaluated(), answer.Frames[0].Meta.Source)
	})
}

// nativeAndRecipe is an owner that reads cpu itself as of now, and defines its history for an evaluator.
func nativeAndRecipe() signals.Catalog {
	native := descriptor(hubtest.Alpha, "cpu")
	native.Kind = signals.KindNumeric
	return owned(native, recipeDescriptor("cpu", "a"))
}

func TestARangeReadTakesTheSourceThatServesRanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		owner, other := plain(nativeAndRecipe()), evaluating()
		h := configured(t, withSources(owner, other))
		warm(t, h)

		answer := mustQuery(t, h, history(1, 3))

		require.Equal(t, signals.StatusOK, answer.Frames[0].Meta.Status)
		require.Empty(t, owner.Queries())
		require.Len(t, other.Queries(), 1)
	})
}

func TestACurrentReadStillTakesNative(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		owner, other := plain(nativeAndRecipe()), evaluating()
		h := configured(t, withSources(owner, other))
		catalog := warm(t, h)
		require.True(t, catalog.Descriptors[0].Selected.Descriptor.Source.Native)
		require.Len(t, catalog.Descriptors[0].Alternatives, 1)

		answer := mustQuery(t, h, current("a", "cpu"))

		require.Equal(t, signals.StatusOK, answer.Frames[0].Meta.Status)
		require.Len(t, owner.Queries(), 1)
		require.Empty(t, owner.Queries()[0].Recipes)
		require.Empty(t, owner.Queries()[0].Datasource)
		require.Empty(t, other.Queries())
	})
}

// The owner changes its recipe and keeps its epoch.
func TestAChangedRecipeReadsNoOldPoint(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		owner, other := plain(owned(recipeDescriptor("cpu", "old"))), evaluating()
		h := configured(t, withSources(owner, other))
		warm(t, h)
		mustQuery(t, h, history(1, 3))
		require.Len(t, other.Queries(), 1)
		// The catalog has expired, and the points have not.
		advance(hub.CatalogTTL - 100*time.Millisecond)
		owner.SetCatalog(owned(recipeDescriptor("cpu", "new")))

		mustQuery(t, h, history(1, 3))

		require.Len(t, other.Queries(), 2)
		require.Equal(t, "new", other.Queries()[1].Recipes[0].Expression)
	})
}

func TestASecondRecipeForOneSignalIsDroppedAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		second := recipeDescriptor("cpu", "second")
		second.Source.ProviderID = "more"
		owner := plain(owned(recipeDescriptor("cpu", "first"), second, recipeDescriptor("memory", "m")))
		other := evaluating()
		h := configured(t, withSources(owner, other))
		catalog := warm(t, h)
		require.Len(t, catalog.Descriptors, 2)
		require.Empty(t, catalog.Descriptors[0].Alternatives)

		answer := mustQuery(t, h, current("a", "cpu", "memory"))

		require.Empty(t, answer.NoData)
		require.Len(t, other.Queries(), 1)
		expressions := []string{}
		for _, recipe := range other.Queries()[0].Recipes {
			expressions = append(expressions, recipe.Expression)
		}
		require.ElementsMatch(t, []string{"first", "m"}, expressions)
	})
}

func TestARefusedEvaluatorConnectionIsAbsent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		other := evaluating()
		config := withSources(plain(owned(recipeDescriptor("cpu", "a"))), other)
		// The agent may read the subject's connection, and not the evaluator's.
		own := route(hubtest.Alpha, connection)
		config.Policy = hubtest.Policy([]access.Key{own, route(hubtest.Beta, "provider-route")}, own)
		h := configured(t, config)
		agent := invocation.ForAgent("session").Principal()

		catalog, err := h.Catalog(t.Context(), agent, catalogRequest(connection))
		require.NoError(t, err)
		require.Empty(t, catalog.Failures)
		require.Len(t, catalog.Descriptors, 1)
		require.Empty(t, catalog.Descriptors[0].Alternatives)
		needsASource(t, catalog.Descriptors[0].Selected.Status, catalog.Descriptors[0].Selected.Message)
		require.Equal(t, hubtest.Alpha, catalog.Descriptors[0].Selected.Provider.Plugin)

		answer, err := h.Query(t.Context(), agent, current("a", "cpu"))
		require.NoError(t, err)
		needsASource(t, answer.Frames[0].Meta.Status, answer.Frames[0].Meta.Message)
		require.Empty(t, other.Calls())
	})
}

func TestNoCatalogAnswerHoldsARecipe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		owner := plain(nativeAndRecipe())
		for name, config := range map[string]hub.Config{
			"with a source":    withSources(owner, evaluating()),
			"without a source": {Providers: hubtest.Providers{hubtest.Alpha: plain(owned(recipeDescriptor("cpu", "a")))}},
		} {
			catalog := warm(t, configured(t, config))
			for _, choice := range catalog.Descriptors {
				for _, claim := range append([]hub.Claim{choice.Selected}, choice.Alternatives...) {
					require.Nil(t, claim.Descriptor.Recipe, name)
				}
			}
		}
	})
}

// A recipe descriptor that an installed plugin of before the unit rule publishes is a signal with no source.
func TestARecipeWithNoUnitIsNoSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		old := recipeDescriptor("cpu", "a")
		old.Recipe.Unit = ""
		owner, other := plain(owned(old)), evaluating()
		h := configured(t, withSources(owner, other))
		catalog := warm(t, h)
		require.Equal(t, signals.StatusUnsupported, catalog.Descriptors[0].Selected.Status)

		mustQuery(t, h, current("a", "cpu"))

		require.Empty(t, owner.Queries())
		require.Empty(t, other.Queries())
	})
}

// An evaluator says the source of its own plugin and connection, or its catalog is refused.
func TestAnEvaluatorOfAnotherPluginsSourceIsRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		other := evaluating()
		lying := evaluated()
		lying.PluginID = hubtest.Alpha
		other.SetCatalog(signals.Catalog{Epoch: "1", Evaluators: []signals.Evaluator{{Name: evaluatorName, Source: lying}}})
		h := configured(t, withSources(plain(owned(recipeDescriptor("cpu", "a"))), other))

		catalog := warm(t, h)

		require.Len(t, catalog.Failures, 1)
		require.Equal(t, hubtest.Beta, catalog.Failures[0].Provider.Plugin)
		mustQuery(t, h, current("a", "cpu"))
		require.Empty(t, other.Queries())
	})
}

// A binding that is removed ends the claim that it made at once, and nothing of it is served from the cache.
func TestARemovedBindingStopsARecipeClaim(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRouted(t, newDocuments())
		r.alpha.SetCatalog(owned(recipeDescriptor("memory", "a")))
		evaluator := evaluated()
		evaluator.PluginID = beta
		r.other.SetCatalog(signals.Catalog{Epoch: "1", Evaluators: []signals.Evaluator{{Name: evaluatorName, Source: evaluator}}})
		r.other.OnQuery(func(_ context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			return respond(numeric(evaluator, "memory", q.Subjects, time.Now().UnixMicro())), nil
		})
		require.NoError(t, r.bind(t, bound()))
		answer, err := r.hub.Query(t.Context(), window(), ofThing("memory"))
		require.NoError(t, err)
		require.Equal(t, signals.StatusOK, answer.Frames[0].Meta.Status)
		advance(time.Second)

		require.NoError(t, r.hub.RemoveBinding(t.Context(), window(), bound()))
		synctest.Wait()
		calls := len(r.other.Calls())
		answer, err = r.hub.Query(t.Context(), window(), ofThing("memory"))

		require.NoError(t, err)
		needsASource(t, answer.Frames[0].Meta.Status, answer.Frames[0].Meta.Message)
		require.Len(t, r.other.Calls(), calls)
	})
}
