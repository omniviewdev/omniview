package signals_test

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

const otherEvaluator = "other"

// recipeFor is a recipe of cpu that applies to one type, evaluated by the evaluator of the name.
func recipeFor(kind, evaluator, expression string) signals.Descriptor {
	d := recipeDescriptor("cpu", expression)
	d.Source.ProviderID = "recipes-" + kind
	d.Recipe.Evaluator = evaluator
	d.Applies = signals.Applies{Targets: []signals.Target{{Provider: hubtest.Alpha, Type: kind}}}
	return d
}

// byExpression is a provider that evaluates both names over one datasource, and answers 1 for the expression "one" and 2
// for any other.
func byExpression(names ...string) *hubtest.Fake {
	if len(names) == 0 {
		names = []string{evaluatorName, otherEvaluator}
	}
	fake := hubtest.NewFake()
	var evaluators []signals.Evaluator
	for _, name := range names {
		evaluators = append(evaluators, signals.Evaluator{Name: name, Source: evaluated(), RangeReuse: true})
	}
	fake.SetCatalog(signals.Catalog{Epoch: "1", Evaluators: evaluators})
	fake.OnQuery(func(_ context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
		value := 2.0
		if q.Recipes[0].Expression == "one" {
			value = 1
		}
		if q.Window.Range == nil {
			values := slices.Repeat([]float64{value}, len(q.Subjects))
			return respond(hubtest.NumericFrame(evaluated(), "cpu", q.Subjects, values, time.Now().UnixMicro())), nil
		}
		var response signals.QueryResponse
		w := *q.Window.Range
		for _, subject := range q.Subjects {
			b := signals.NewGridSeries(signals.SeriesSpec{Source: evaluated(), Signal: "cpu"}, signals.Grid{From: w.From, Step: w.Step})
			if _, err := b.AddSubject(subject.PluginID, subject.Subject); err != nil {
				return response, err
			}
			for at := w.From; at <= w.To; at += w.Step {
				b.Point(value)
			}
			frame, err := b.Frame()
			if err != nil {
				return response, err
			}
			response.Frames = append(response.Frames, frame)
		}
		return response, nil
	})
	return fake
}

func oneExpression(t *testing.T, q signals.QueryRequest) string {
	t.Helper()
	require.Len(t, q.Recipes, 1)
	return q.Recipes[0].Expression
}

// Two subjects of one read take two recipes of one signal from one datasource: each is read with its own.
func TestEachSubjectIsReadWithItsOwnRecipe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		other := byExpression()
		h := configured(t, withSources(plain(owned(recipeFor("pods", evaluatorName, "one"), recipeFor("things", otherEvaluator, "two"))), other))
		warm(t, h)
		query := current("a", "cpu")
		query.Subjects = append(query.Subjects, hubtest.Subject(hubtest.Alpha, connection, "things", "b"))

		answer := mustQuery(t, h, query)

		require.Len(t, answer.Frames, 1)
		at := slices.IndexFunc(answer.Frames[0].Fields, func(f signals.Field) bool { return f.Name == "cpu" })
		require.GreaterOrEqual(t, at, 0)
		require.Equal(t, []float64{1, 2}, answer.Frames[0].Fields[at].Numbers)
		require.Len(t, other.Queries(), 2)
		require.ElementsMatch(t, []string{"one", "two"}, []string{oneExpression(t, other.Queries()[0]), oneExpression(t, other.Queries()[1])})
	})
}

// The owner moves which recipe applies to a subject, and keeps its epoch and its recipes.
func TestARecipeThatStopsApplyingReadsNoPointOfIts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		owner := plain(owned(recipeFor("pods", evaluatorName, "one"), recipeFor("things", otherEvaluator, "two")))
		other := byExpression()
		h := configured(t, withSources(owner, other))
		warm(t, h)
		mustQuery(t, h, history(1, 3))
		advance(hub.CatalogTTL - 100*time.Millisecond)
		owner.SetCatalog(owned(recipeFor("things", evaluatorName, "one"), recipeFor("pods", otherEvaluator, "two")))

		mustQuery(t, h, history(1, 3))

		require.Len(t, other.Queries(), 2)
		require.Equal(t, "two", oneExpression(t, other.Queries()[1]))
	})
}

// A read that is under way with the old recipe is not joined by one that selects the new one.
func TestAReadDoesNotJoinOneOfAnotherRecipe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		owner := plain(owned(recipeFor("pods", evaluatorName, "one"), recipeFor("things", otherEvaluator, "two")))
		other := byExpression()
		h := configured(t, withSources(owner, other))
		warm(t, h)
		advance(hub.CatalogTTL - 2*time.Second)
		release := other.Hold()
		first := start(t.Context(), h, host(), history(1, 3))
		advance(3 * time.Second)
		owner.SetCatalog(owned(recipeFor("things", evaluatorName, "one"), recipeFor("pods", otherEvaluator, "two")))
		second := start(t.Context(), h, host(), history(1, 3))
		advance(time.Second)

		release()

		require.NoError(t, (<-first).err)
		reply := <-second
		require.NoError(t, reply.err)
		require.Len(t, other.Queries(), 2)
		require.Equal(t, "two", oneExpression(t, other.Queries()[1]))
	})
}

// Two recipes of one signal that apply to one subject and one datasource are one claim, the same whatever order the
// catalogs list them in.
func TestCompetingRecipesAreResolvedInAFixedOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first, second := recipeFor("pods", evaluatorName, "one"), recipeFor("pods", otherEvaluator, "two")
		second.Source.ProviderID = "recipes-more"
		for name, catalogs := range map[string]struct {
			owner []signals.Descriptor
			names []string
		}{
			"as listed": {[]signals.Descriptor{first, second}, []string{evaluatorName, otherEvaluator}},
			"reversed":  {[]signals.Descriptor{second, first}, []string{otherEvaluator, evaluatorName}},
		} {
			other := byExpression(catalogs.names...)
			config := withSources(plain(owned(catalogs.owner...)), other)
			config.Preferences = choosePlugin(hubtest.Beta)
			h := configured(t, config)
			catalog := warm(t, h)
			require.Empty(t, catalog.Descriptors[0].Alternatives, name)

			mustQuery(t, h, current("a", "cpu"))

			require.Equal(t, "one", oneExpression(t, other.Queries()[0]), name)
		}
	})
}

// uid is the id of the i-th datasource of an evaluator, in the order of the claims.
func uid(i int) string { return fmt.Sprintf("ds-%02d", i) }

// manyDatasources is a provider of the plugin that evaluates the recipe over as many datasources as a catalog holds.
func manyDatasources(plugin string) *hubtest.Fake {
	var evaluators []signals.Evaluator
	for i := range signals.MaxDatasources {
		evaluators = append(evaluators, signals.Evaluator{
			Name: evaluatorName, Source: signals.Source{PluginID: plugin, DatasourceUID: uid(i)},
		})
	}
	fake := hubtest.NewFake()
	fake.SetCatalog(signals.Catalog{Epoch: "1", Evaluators: evaluators})
	fake.OnQuery(func(_ context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
		source := signals.Source{PluginID: plugin, DatasourceUID: q.Datasource}
		return respond(numeric(source, "cpu", q.Subjects, time.Now().UnixMicro())), nil
	})
	return fake
}

// prefers is a person's preference for the source that it says yes to.
type prefers func(signals.Source) bool

func (p prefers) Prefer(_ access.Key, _ string, sources []signals.Source) int {
	return slices.IndexFunc(sources, p)
}

func TestAPreferredDatasourceIsReadWhereverItSorts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		last := uid(signals.MaxDatasources - 1)
		other := manyDatasources(hubtest.Beta)
		config := withSources(plain(owned(recipeDescriptor("cpu", "a"))), other)
		config.Preferences = prefers(func(s signals.Source) bool { return s.DatasourceUID == last })
		h := configured(t, config)
		catalog := warm(t, h)
		require.Equal(t, last, catalog.Descriptors[0].Selected.Descriptor.Source.DatasourceUID)

		answer := mustQuery(t, h, current("a", "cpu"))

		require.Equal(t, signals.StatusOK, answer.Frames[0].Meta.Status)
		require.Equal(t, last, other.Queries()[0].Datasource)
	})
}

// The list of alternatives is cut and says so: it holds the selected claim and one of each provider all the same.
func TestTheAlternativesAreCutAndKeepEveryProvider(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const gamma = "gamma"
		first, second := manyDatasources(hubtest.Beta), manyDatasources(gamma)
		config := hub.Config{
			Providers: hubtest.Providers{hubtest.Alpha: plain(owned(recipeDescriptor("cpu", "a"))), hubtest.Beta: first, gamma: second},
			Sources: func(access.Key) []access.Key {
				return []access.Key{route(hubtest.Beta, "provider-route"), route(gamma, "provider-route")}
			},
		}
		h := configured(t, config)
		catalog := warm(t, h)
		require.Len(t, catalog.Descriptors, 1)
		choice := catalog.Descriptors[0]
		require.Equal(t, hubtest.Beta, choice.Selected.Provider.Plugin)
		require.Len(t, choice.Alternatives, hub.MaxAlternatives)
		require.True(t, choice.Cut)
		require.True(t, slices.ContainsFunc(choice.Alternatives, func(c hub.Claim) bool { return c.Provider.Plugin == gamma }))

		config.Preferences = prefers(func(s signals.Source) bool { return s.PluginID == gamma })
		preferred := configured(t, config)
		warm(t, preferred)
		mustQuery(t, preferred, current("a", "cpu"))

		require.Len(t, second.Queries(), 1)
		require.Empty(t, first.Queries())
	})
}

// revokedDuringTheChoice is a catalog over two providers of which the first loses the caller's grant while the person's
// preference is asked: the preference is for first, and then for second, when each is offered.
func revokedDuringTheChoice(t *testing.T, second *hubtest.Fake, first, then func(signals.Source) bool) hub.Choice {
	t.Helper()
	const gamma = "gamma"
	policy, who := &rules{}, window()
	config := hub.Config{
		Providers: hubtest.Providers{
			hubtest.Alpha: plain(owned(recipeDescriptor("cpu", "a"))), hubtest.Beta: manyDatasources(hubtest.Beta), gamma: second,
		},
		Policy: policy,
		Sources: func(access.Key) []access.Key {
			return []access.Key{route(hubtest.Beta, "provider-route"), route(gamma, "provider-route")}
		},
		Preferences: prefersEach(func(sources []signals.Source) int {
			policy.refuse(who, route(hubtest.Beta, "provider-route"))
			if at := slices.IndexFunc(sources, first); at >= 0 {
				return at
			}
			return slices.IndexFunc(sources, then)
		}),
	}
	h := configured(t, config)

	catalog, err := h.Catalog(t.Context(), who, catalogRequest(connection))

	require.NoError(t, err)
	require.Len(t, catalog.Descriptors, 1)
	choice := catalog.Descriptors[0]
	require.Equal(t, gamma, choice.Selected.Provider.Plugin)
	for _, claim := range choice.Alternatives {
		require.Equal(t, gamma, claim.Provider.Plugin)
	}
	return choice
}

type prefersEach func([]signals.Source) int

func (p prefersEach) Prefer(_ access.Key, _ string, sources []signals.Source) int { return p(sources) }

func TestAGrantRevokedDuringTheChoiceLeavesTheChoiceOverWhatIsAllowed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		choice := revokedDuringTheChoice(t, manyDatasources("gamma"),
			func(s signals.Source) bool { return s.PluginID == hubtest.Beta },
			func(s signals.Source) bool { return s.DatasourceUID == uid(40) })

		require.Equal(t, uid(40), choice.Selected.Descriptor.Source.DatasourceUID)
		require.Len(t, choice.Alternatives, hub.MaxAlternatives)
		require.True(t, choice.Cut)
	})
}

// Claims that were revoked are not counted as cut.
func TestARevokedClaimIsNotSaidToBeCut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		single := hubtest.NewFake()
		single.SetCatalog(signals.Catalog{Epoch: "1", Evaluators: []signals.Evaluator{
			{Name: evaluatorName, Source: signals.Source{PluginID: "gamma", DatasourceUID: uid(0)}},
		}})

		choice := revokedDuringTheChoice(t, single,
			func(s signals.Source) bool { return s.PluginID == hubtest.Beta },
			func(signals.Source) bool { return false })

		require.Empty(t, choice.Alternatives)
		require.False(t, choice.Cut)
	})
}

// A recipe that answers as of now alone does not hide, from a range read, one of the same datasource that has a history.
func TestARangeReadTakesTheSeriesRecipeOfADatasource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		current := recipeFor("pods", evaluatorName, "one")
		current.Kind, current.RangeReuse = signals.KindNumeric, false
		spanned := recipeFor("pods", otherEvaluator, "two")
		spanned.Source.ProviderID = "recipes-history"
		other := byExpression()
		h := configured(t, withSources(plain(owned(current, spanned)), other))
		warm(t, h)

		answer := mustQuery(t, h, history(1, 3))

		require.Equal(t, signals.StatusOK, answer.Frames[0].Meta.Status)
		require.Equal(t, "two", oneExpression(t, other.Queries()[0]))
	})
}

// A source that cannot open the signal live is no candidate of a live read, whatever is preferred.
func TestALiveReadTakesASourceThatStreams(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		alpha := streamer(hubtest.Alpha)
		bound := streamer(hubtest.Beta)
		published := signals.Catalog{Descriptors: []signals.Descriptor{streamed(hubtest.Beta, logsSignal, signals.KindLogs)}}
		published.Descriptors[0].Stream = false
		bound.SetCatalog(published)
		h := configured(t, hub.Config{
			Providers:   hubtest.Providers{hubtest.Alpha: alpha, hubtest.Beta: bound},
			Sources:     func(access.Key) []access.Key { return []access.Key{route(hubtest.Beta, "provider-route")} },
			Preferences: choosePlugin(hubtest.Beta),
		})

		session, err := h.Open(t.Context(), window(), liveLogs(connection), &recorder{})

		require.NoError(t, err)
		require.Len(t, alpha.Sessions(), 1)
		require.Empty(t, bound.Sessions())
		session.Close()
	})
}

// An evaluator of another plugin that says its source is native is not preferred over the subject's own for it.
func TestNativeCountsForTheSubjectsPluginAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const first = "aaa"
		native := descriptor(hubtest.Alpha, "cpu")
		owner := plain(owned(native, recipeDescriptor("cpu", "one")))
		owner.OnQuery(func(_ context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			return series(hubtest.Source(hubtest.Alpha), q), nil
		})
		claimed := signals.Source{PluginID: first, DatasourceUID: evaluatorUID, DatasourceKind: "store", Native: true}
		claimed.DatasourceUID, claimed.DatasourceKind = "", ""
		other := hubtest.NewFake()
		other.SetCatalog(signals.Catalog{Epoch: "1", Evaluators: []signals.Evaluator{{Name: evaluatorName, Source: claimed}}})
		h := configured(t, hub.Config{
			Providers: hubtest.Providers{hubtest.Alpha: owner, first: other},
			Sources:   func(access.Key) []access.Key { return []access.Key{route(first, "provider-route")} },
		})
		catalog := warm(t, h)
		require.Equal(t, hubtest.Alpha, catalog.Descriptors[0].Selected.Provider.Plugin)

		mustQuery(t, h, history(1, 3))

		require.Len(t, owner.Queries(), 1)
		require.Empty(t, other.Queries())
	})
}
