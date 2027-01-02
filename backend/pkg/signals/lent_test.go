package signals_test

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// hubtest.Alpha is the plugin of the subjects here and hubtest.Beta evaluates over a datasource of its connection. The
// plugins below define signals for Alpha's types and have nothing of their own in these reads.
const (
	lender = "gamma"
	second = "delta"
)

// grants are who is lent which types of a connection of Alpha.
type grants struct {
	mu        sync.Mutex
	borrowers []string
	lent      map[string]bool
}

func granted(lenders ...string) *grants {
	g := &grants{borrowers: lenders, lent: map[string]bool{}}
	for _, plugin := range lenders {
		g.lent[plugin+"/pods"] = true
	}
	return g
}

func (g *grants) Borrowers(plugin string) []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if plugin != hubtest.Alpha {
		return nil
	}
	return slices.Clone(g.borrowers)
}

func (g *grants) MayRead(_ context.Context, contributor invocation.Principal, owner access.Key, typ, operation string) access.Lending {
	g.mu.Lock()
	defer g.mu.Unlock()
	if owner.Plugin != hubtest.Alpha || operation != "get" || !g.lent[contributor.Plugin()+"/"+typ] {
		return access.Lending{State: access.LendingRefused}
	}
	return access.Lending{State: access.Lent}
}

func (g *grants) revoke(plugin string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.lent, plugin+"/pods")
}

// lentDescriptor is a recipe that plugin defines for Alpha's types.
func lentDescriptor(plugin, signal string) signals.Descriptor {
	d := recipeDescriptor(signal, "of-"+plugin)
	d.Source.PluginID = plugin
	d.Recipe.Params = d.Recipe.Params[:1]
	return d
}

func lends(descriptors ...signals.Descriptor) *hubtest.Fake {
	fake := hubtest.NewFake()
	fake.SetCatalog(owned(descriptors...))
	return fake
}

// contributed is a hub over Alpha's own catalog, Beta as the evaluator of its connection, and the lenders.
func contributed(t *testing.T, own signals.Catalog, lending hub.Lending, lenders map[string]*hubtest.Fake) (*hub.Hub, *hubtest.Fake) {
	t.Helper()
	other := evaluating()
	config := withSources(plain(own), other)
	providers, ok := config.Providers.(hubtest.Providers)
	require.True(t, ok)
	for plugin, fake := range lenders {
		providers[plugin] = fake
	}
	config.Lending = lending
	return configured(t, config), other
}

func listed(catalog hub.Catalog) []string {
	out := make([]string, len(catalog.Descriptors))
	for i, choice := range catalog.Descriptors {
		out[i] = choice.Selected.Descriptor.ID + " " + choice.Selected.By
	}
	return out
}

func TestARecipeOfALentTypeIsReadUnderTheLendersName(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		from := lends(lentDescriptor(lender, "gamma.cpu"))
		h, other := contributed(t, owned(), granted(lender), map[string]*hubtest.Fake{lender: from})

		catalog := warm(t, h)

		require.Equal(t, []string{"gamma.cpu gamma"}, listed(catalog))
		claim := catalog.Descriptors[0].Selected
		require.Equal(t, signals.StatusOK, claim.Status)
		require.Equal(t, route(hubtest.Beta, "provider-route"), claim.Provider)
		require.Equal(t, evaluated(), claim.Descriptor.Source)
		require.Nil(t, claim.Descriptor.Recipe)

		answer := mustQuery(t, h, current("a", "gamma.cpu"))

		require.Len(t, answer.Frames, 1)
		require.Equal(t, signals.StatusOK, answer.Frames[0].Meta.Status)
		require.Len(t, other.Queries(), 1)
		require.Equal(t, "of-gamma", other.Queries()[0].Recipes[0].Expression)
		// The plugin is asked for its definitions only, and is told no connection, subject or value.
		require.Empty(t, from.Queries())
		require.Len(t, from.Describes(), 1)
		require.Equal(t, signals.DescribeRequest{Connection: hub.LentConnection}, from.Describes()[0])
	})
}

func TestWithNoGrantNothingSaysThatARecipeExists(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		from := lends(lentDescriptor(lender, "gamma.cpu"))
		lending := granted(lender)
		lending.revoke(lender)
		h, other := contributed(t, owned(), lending, map[string]*hubtest.Fake{lender: from})

		require.Empty(t, warm(t, h).Descriptors)
		asked := mustQuery(t, h, current("a", "gamma.cpu"))
		unknown := mustQuery(t, h, current("a", "gamma.nothing"))

		require.Equal(t, unknown.Frames[0].Meta.Status, asked.Frames[0].Meta.Status)
		require.Equal(t, unknown.Frames[0].Meta.Message, asked.Frames[0].Meta.Message)
		require.Empty(t, from.Calls())
		require.Empty(t, other.Queries())
	})
}

func TestTheNextReadAfterTheGrantGoesHasNone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lending := granted(lender)
		h, other := contributed(t, owned(), lending, map[string]*hubtest.Fake{lender: lends(lentDescriptor(lender, "gamma.cpu"))})
		require.Len(t, warm(t, h).Descriptors, 1)
		require.Equal(t, signals.StatusOK, mustQuery(t, h, current("a", "gamma.cpu")).Frames[0].Meta.Status)

		lending.revoke(lender)
		advance(hub.DispatchInterval)

		require.Empty(t, warm(t, h).Descriptors)
		require.NotEqual(t, signals.StatusOK, mustQuery(t, h, current("a", "gamma.cpu")).Frames[0].Meta.Status)
		require.Len(t, other.Queries(), 1, "a sample that is held is not served either")
	})
}

func TestAWatchStopsReadingARecipeWhoseGrantWent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lending := granted(lender)
		h, _ := contributed(t, owned(), lending, map[string]*hubtest.Fake{lender: lends(lentDescriptor(lender, "gamma.cpu"))})
		answers := make(chan hub.Answer, 16)
		interest, err := h.Observe(host(), hub.ObserveRequest{QueryRequest: current("a", "gamma.cpu"), Interval: time.Minute},
			func(_ context.Context, answer hub.Answer) { answers <- answer })
		require.NoError(t, err)
		defer interest.Close()
		advance(time.Second)
		require.Equal(t, signals.StatusOK, (<-answers).Frames[0].Meta.Status)

		lending.revoke(lender)
		advance(time.Minute)

		require.NotEqual(t, signals.StatusOK, (<-answers).Frames[0].Meta.Status)
	})
}

func TestTwoPluginsWithOneLocalIDAreTwoSignals(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		own := owned(recipeDescriptor("cpu", "of-alpha"))
		own.Descriptors[0].Recipe.Params = own.Descriptors[0].Recipe.Params[:1]
		h, other := contributed(t, own, granted(second, lender), map[string]*hubtest.Fake{
			// A lender takes no signal of the subject's plugin or of another lender.
			lender: lends(lentDescriptor(lender, "cpu"), lentDescriptor(lender, "delta.cpu"), lentDescriptor(lender, "gamma.cpu")),
			second: lends(lentDescriptor(second, "delta.cpu")),
		})

		// The first list may give up on the second lender, whose start is as late as its patience; the next has both.
		warm(t, h)
		require.Equal(t, []string{"cpu ", "delta.cpu delta", "gamma.cpu gamma"}, listed(warm(t, h)))
		mustQuery(t, h, current("a", "cpu", "gamma.cpu", "delta.cpu"))

		asked := map[string]string{}
		for _, q := range other.Queries() {
			for _, recipe := range q.Recipes {
				asked[recipe.ID] = recipe.Expression
			}
		}
		require.Equal(t, map[string]string{"cpu": "of-alpha", "gamma.cpu": "of-gamma", "delta.cpu": "of-delta"}, asked)
	})
}

func TestASignalThatTheConnectionsSourcesPublishIsNotTakenByALender(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		native := catalogOf(hubtest.Alpha, "gamma.cpu")
		native.Epoch = "1"
		native.Descriptors[0].Applies.Targets[0].Type = "nodes"
		h, other := contributed(t, native, granted(lender), map[string]*hubtest.Fake{lender: lends(lentDescriptor(lender, "gamma.cpu"))})

		require.Empty(t, warm(t, h).Descriptors)
		require.NotEqual(t, signals.StatusOK, mustQuery(t, h, current("a", "gamma.cpu")).Frames[0].Meta.Status)
		require.Empty(t, other.Queries())
	})
}

func TestARecipeThatNamesASourceOrTakesAPersonsValueIsNotRead(t *testing.T) {
	for name, change := range map[string]func(*signals.Descriptor){
		"another connection":      func(d *signals.Descriptor) { d.Source.ConnectionID = "other" },
		"a datasource":            func(d *signals.Descriptor) { d.Source.DatasourceUID, d.Source.DatasourceKind = evaluatorUID, "store" },
		"a datasource by address": func(d *signals.Descriptor) { d.Recipe.Params[0].Value = "https://metrics.example:9090" },
		"a value a person gives":  func(d *signals.Descriptor) { d.Recipe.Params[0].Value = "" },
		"no recipe, its own data": func(d *signals.Descriptor) { d.Recipe, d.Source.Native = nil, true },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				refused := lentDescriptor(lender, "gamma.cpu")
				change(&refused)
				from := lends(refused)
				h, other := contributed(t, owned(), granted(lender), map[string]*hubtest.Fake{lender: from})

				require.Empty(t, warm(t, h).Descriptors)
				require.NotEqual(t, signals.StatusOK, mustQuery(t, h, current("a", "gamma.cpu")).Frames[0].Meta.Status)
				require.Empty(t, other.Queries())
				require.Empty(t, from.Queries())
			})
		})
	}
}

func TestTheConnectionsOwnSignalsKeepTheirOrderAndRoom(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		own := catalogOf(hubtest.Alpha, "zz", "aa")
		own.Epoch = "1"
		h, _ := contributed(t, own, granted(lender), map[string]*hubtest.Fake{lender: lends(lentDescriptor(lender, "gamma.cpu"))})
		require.Equal(t, []string{"zz ", "aa ", "gamma.cpu gamma"}, listed(warm(t, h)))
	})
	synctest.Test(t, func(t *testing.T) {
		ids := make([]string, signals.MaxDescriptors)
		for i := range ids {
			ids[i] = "own." + string(rune('a'+i/26)) + string(rune('a'+i%26))
		}
		full := catalogOf(hubtest.Alpha, ids...)
		full.Epoch = "1"
		h, _ := contributed(t, full, granted(lender), map[string]*hubtest.Fake{lender: lends(lentDescriptor(lender, "gamma.cpu"))})

		catalog := warm(t, h)

		require.Len(t, catalog.Descriptors, signals.MaxDescriptors)
		require.NotContains(t, listed(catalog), "gamma.cpu gamma")
	})
}

func TestALenderThatFailsOrStopsCostsTheSubjectNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		own := catalogOf(hubtest.Alpha, "cpu")
		own.Epoch = "1"
		from := lends()
		from.FailDescribe(context.DeadlineExceeded)
		h, _ := contributed(t, own, granted(lender), map[string]*hubtest.Fake{lender: from})

		catalog := warm(t, h)

		require.Equal(t, []string{"cpu "}, listed(catalog))
		require.Empty(t, catalog.Failures)
	})
	synctest.Test(t, func(t *testing.T) {
		lending := granted(lender)
		h, _ := contributed(t, owned(), lending, map[string]*hubtest.Fake{lender: lends(lentDescriptor(lender, "gamma.cpu"))})
		require.Len(t, warm(t, h).Descriptors, 1)

		// What the host does when the plugin stops.
		lending.mu.Lock()
		lending.borrowers = nil
		lending.mu.Unlock()
		h.Retire(lender, "")

		require.Empty(t, warm(t, h).Descriptors)
	})
}

func TestTheSourcesOfAConnectionIncludeWhatIsLent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		own := catalogOf(hubtest.Alpha, "zz")
		own.Epoch = "1"
		of := lentDescriptor(lender, "gamma.cpu")
		of.Applies.Targets = []signals.Target{{Provider: hubtest.Alpha, Type: "pods"}}
		lending := granted(lender)
		h, _ := contributed(t, own, lending, map[string]*hubtest.Fake{lender: lends(of)})
		key := route(hubtest.Alpha, connection)

		catalog, err := h.ConnectionCatalog(t.Context(), host(), key, nil, nil)
		require.NoError(t, err)
		require.Equal(t, []string{"zz ", "gamma.cpu gamma"}, listed(catalog))

		lending.revoke(lender)
		advance(hub.DispatchInterval)
		catalog, err = h.ConnectionCatalog(t.Context(), host(), key, nil, nil)
		require.NoError(t, err)
		require.Equal(t, []string{"zz "}, listed(catalog))
	})
}

// ruled is the host's policy as the one that says what is lent, over the terms of the test.
type ruled struct {
	*access.Policy
	borrowers []string
}

func (r ruled) Borrowers(string) []string { return r.borrowers }

type terms access.Terms

func (t terms) Terms(_ context.Context, _ string, _ access.Key, _ string, types []string) ([]access.Terms, error) {
	out := make([]access.Terms, len(types))
	for i := range out {
		out[i] = access.Terms(t)
	}
	return out, nil
}

func TestTheOneRuleOfWhatIsLentDecidesWhatIsDescribed(t *testing.T) {
	whole := access.Terms{Running: true, Asked: true, Exported: true, Granted: true, Listed: true, NeverLent: false}
	for name, test := range map[string]struct {
		change func(*access.Terms)
		lent   bool
	}{
		"lent":                        {change: func(*access.Terms) {}, lent: true},
		"the lender does not run":     {change: func(of *access.Terms) { of.Running = false }},
		"not asked":                   {change: func(of *access.Terms) { of.Asked = false }},
		"not exported":                {change: func(of *access.Terms) { of.Exported = false }},
		"not granted":                 {change: func(of *access.Terms) { of.Granted = false }},
		"a type that is not read yet": {change: func(of *access.Terms) { of.Listed = false }},
		"a type that is never lent":   {change: func(of *access.Terms) { of.NeverLent = true }},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				of := whole
				test.change(&of)
				from := lends(lentDescriptor(lender, "gamma.cpu"))
				lending := ruled{Policy: access.New(accesstest.NewSources(), access.WithLending(terms(of))), borrowers: []string{lender}}
				h, _ := contributed(t, owned(), lending, map[string]*hubtest.Fake{lender: from})

				require.Len(t, warm(t, h).Descriptors, map[bool]int{true: 1, false: 0}[test.lent])
				require.Equal(t, test.lent, len(from.Calls()) != 0)
			})
		})
	}
}

// hanging is a lender that answers nothing until the caller gives up.
func hangingLender() *hubtest.Fake {
	fake := hubtest.NewFake()
	fake.OnDescribe(func(ctx context.Context, _ signals.DescribeRequest) (signals.Catalog, error) {
		<-ctx.Done()
		return signals.Catalog{}, ctx.Err()
	})
	return fake
}

func ownCPU() signals.Catalog {
	own := owned(recipeDescriptor("cpu", "of-alpha"))
	own.Descriptors[0].Recipe.Params = own.Descriptors[0].Recipe.Params[:1]
	return own
}

func TestALenderThatHangsCostsTheSubjectsSignalsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		from := hangingLender()
		h, _ := contributed(t, ownCPU(), granted(lender), map[string]*hubtest.Fake{lender: from})

		start := time.Now()
		require.Equal(t, signals.StatusOK, mustQuery(t, h, current("a", "cpu")).Frames[0].Meta.Status)
		require.Less(t, time.Since(start), time.Second)
		require.Empty(t, from.Describes(), "a lender is asked only for a read of its own signals, or a list")

		start = time.Now()
		require.Equal(t, []string{"cpu "}, listed(warm(t, h)))
		require.Less(t, time.Since(start), time.Second)

		// Its failure is kept as long as an answer of it would be.
		advance(hub.DescribeDeadline + time.Second)
		warm(t, h)
		require.Len(t, from.Describes(), 1)
	})
}

func TestAWatchOfTheSubjectsSignalOutlivesALendersStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _ := contributed(t, ownCPU(), granted(lender), map[string]*hubtest.Fake{lender: lends(lentDescriptor(lender, "gamma.cpu"))})
		answers := make(chan hub.Answer, 16)
		interest, err := h.Observe(host(), hub.ObserveRequest{QueryRequest: current("a", "cpu"), Interval: time.Minute},
			func(_ context.Context, answer hub.Answer) { answers <- answer })
		require.NoError(t, err)
		defer interest.Close()
		advance(time.Second)
		<-answers

		h.Retire(lender, "")
		advance(time.Minute)

		require.NoError(t, interest.Err())
		require.Equal(t, signals.StatusOK, (<-answers).Frames[0].Meta.Status)
	})
}

func TestALentRecipeIsReadApartFromTheSubjectsOwn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, other := contributed(t, ownCPU(), granted(lender), map[string]*hubtest.Fake{lender: lends(lentDescriptor(lender, "gamma.cpu"))})
		warm(t, h)

		mustQuery(t, h, current("a", "cpu", "gamma.cpu"))

		require.Len(t, other.Queries(), 2)
		for _, q := range other.Queries() {
			require.Len(t, q.Signals, 1)
		}
	})
}

// "gamma" and "gamma.a" are both ids of plugins: the last dot of a signal's id says whose it is.
func TestALentSignalIsOneWordAfterItsPluginsID(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _ := contributed(t, owned(), granted(lender), map[string]*hubtest.Fake{lender: lends(lentDescriptor(lender, "gamma.a.cpu"))})
		require.Empty(t, warm(t, h).Descriptors)
	})
}

// A description that nobody waits for any longer and that has not started is found by no dispatch: were it kept, the
// hub would arm its timer for a past instant again and again.
func TestAListThatIsLeftBeforeItsDescriptionsStartLeavesNoTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _ := contributed(t, ownCPU(), granted(lender), map[string]*hubtest.Fake{lender: hangingLender()})
		ctx, cancel := context.WithCancel(t.Context())
		done := discover(ctx, h, connection)
		synctest.Wait()

		cancel()
		require.ErrorIs(t, (<-done).err, context.Canceled)

		require.Zero(t, h.Diagnostics().NextWake)
		require.Zero(t, h.Diagnostics().QueuedJobs)
	})
}

func TestALenderThatAListStopsWaitingForBeforeItIsAskedIsForgotten(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		all := []string{lender, second, "epsilon", "zeta"}
		lenders := map[string]*hubtest.Fake{}
		for _, plugin := range all {
			lenders[plugin] = lends(lentDescriptor(plugin, plugin+".cpu"))
		}
		h, _ := contributed(t, ownCPU(), granted(all...), lenders)

		// Starts are a dispatch interval apart, so that some lenders are not asked when the list is answered.
		_, err := h.Catalog(t.Context(), host(), catalogRequest(connection))
		require.NoError(t, err)

		require.Zero(t, h.Diagnostics().QueuedJobs)
		advance(time.Second)
		require.Zero(t, h.Diagnostics().NextWake)
	})
}

// mixed watches the subject's own signal beside a lender's, and answers what is delivered.
func mixed(t *testing.T, h *hub.Hub, still func() error, sink func(hub.Answer)) (*hub.Interest, <-chan hub.Answer) {
	t.Helper()
	answers := make(chan hub.Answer, 64)
	request := hub.ObserveRequest{QueryRequest: current("a", "cpu", "gamma.cpu"), Interval: time.Minute}
	request.Current = still
	interest, err := h.Observe(host(), request, func(_ context.Context, answer hub.Answer) {
		if sink != nil {
			sink(answer)
		}
		answers <- answer
	})
	require.NoError(t, err)
	t.Cleanup(interest.Close)
	return interest, answers
}

// valueOf is the value of a signal in an answer, which must have been read.
func valueOf(t *testing.T, answer hub.Answer, signal string) float64 {
	t.Helper()
	for _, frame := range answer.Frames {
		for _, field := range frame.Fields {
			if field.Name == signal {
				require.Equal(t, signals.StatusOK, frame.Meta.Status)
				return field.Numbers[0]
			}
		}
	}
	require.Fail(t, "no frame of the signal", "%s in %+v", signal, answer)
	return 0
}

func TestALenderThatCrashesInALoopNeverEndsAMixedWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		from := lends()
		from.OnDescribe(func(context.Context, signals.DescribeRequest) (signals.Catalog, error) {
			time.Sleep(300 * time.Millisecond)
			return owned(lentDescriptor(lender, "gamma.cpu")), nil
		})
		h, other := contributed(t, ownCPU(), granted(lender), map[string]*hubtest.Fake{lender: from})
		other.OnQuery(func(_ context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			time.Sleep(time.Second)
			var response signals.QueryResponse
			for _, id := range q.Signals {
				response.Frames = append(response.Frames, numeric(evaluated(), id, q.Subjects, time.Now().UnixMicro()))
			}
			return response, nil
		})
		interest, answers := mixed(t, h, nil, nil)

		// The lender stops at every point of a cycle: while it is described, while the samples are read and between.
		delivered := 0
		for range 600 {
			advance(700 * time.Millisecond)
			h.Retire(lender, "")
			for len(answers) != 0 {
				valueOf(t, <-answers, "cpu")
				delivered++
			}
		}

		require.NoError(t, interest.Err())
		require.GreaterOrEqual(t, delivered, 6, "seven minutes of a watch of each minute")
	})
}

// numbered answers 1 for the lender's first definition and 2 for its second.
func numbered(t *testing.T, other *hubtest.Fake, hold <-chan struct{}) {
	t.Helper()
	other.OnQuery(func(_ context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
		if q.Recipes[0].Expression == "of-gamma" && hold != nil {
			<-hold
		}
		value := 1.0
		if q.Recipes[0].Expression == "of-gamma-2" {
			value = 2
		}
		var response signals.QueryResponse
		for _, id := range q.Signals {
			response.Frames = append(response.Frames,
				hubtest.NumericFrame(evaluated(), id, q.Subjects, []float64{value}, time.Now().UnixMicro()))
		}
		return response, nil
	})
}

func secondDefinition() signals.Catalog {
	d := lentDescriptor(lender, "gamma.cpu")
	d.Recipe.Expression = "of-gamma-2"
	return signals.Catalog{Descriptors: []signals.Descriptor{d}, Epoch: "2"}
}

func TestACycleUnderWayWhenALenderStopsIsReadAgainAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		from := lends(lentDescriptor(lender, "gamma.cpu"))
		h, other := contributed(t, ownCPU(), granted(lender), map[string]*hubtest.Fake{lender: from})
		hold := make(chan struct{})
		numbered(t, other, hold)
		_, answers := mixed(t, h, nil, nil)
		advance(5 * time.Second)
		require.Empty(t, answers, "the lender's samples are on the way")

		from.SetCatalog(secondDefinition())
		h.Retire(lender, "")
		close(hold)
		advance(5 * time.Second)

		require.Len(t, answers, 1)
		answer := <-answers
		valueOf(t, answer, "cpu")
		require.InDelta(t, 2, valueOf(t, answer, "gamma.cpu"), 0)
	})
}

// The host asks whether a read is current while it plans it: a lender that stops there stops in the middle of the work.
func TestALenderThatStopsWhileACycleIsPlannedIsReadAgainAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		from := lends(lentDescriptor(lender, "gamma.cpu"))
		h, other := contributed(t, ownCPU(), granted(lender), map[string]*hubtest.Fake{lender: from})
		numbered(t, other, nil)
		var stopped atomic.Bool
		interest, answers := mixed(t, h, func() error {
			if stopped.CompareAndSwap(false, true) {
				from.SetCatalog(secondDefinition())
				h.Retire(lender, "")
			}
			return nil
		}, nil)

		advance(5 * time.Second)

		require.NoError(t, interest.Err())
		require.Len(t, answers, 1)
		answer := <-answers
		valueOf(t, answer, "cpu")
		require.InDelta(t, 2, valueOf(t, answer, "gamma.cpu"), 0)
	})
}

func TestALenderThatStopsDuringADeliveryLeavesTheWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _ := contributed(t, ownCPU(), granted(lender), map[string]*hubtest.Fake{lender: lends(lentDescriptor(lender, "gamma.cpu"))})
		interest, answers := mixed(t, h, nil, func(hub.Answer) { h.Retire(lender, "") })

		advance(3 * time.Minute)

		require.NoError(t, interest.Err())
		require.GreaterOrEqual(t, len(answers), 3)
		for len(answers) != 0 {
			valueOf(t, <-answers, "cpu")
		}
	})
}

// A lender that is described anew with another catalog ends no watch that holds the older one.
func TestALendersNewCatalogDoesNotEndAWatchThatHoldsTheOlder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		from := lends(lentDescriptor(lender, "gamma.cpu"))
		h, other := contributed(t, ownCPU(), granted(lender), map[string]*hubtest.Fake{lender: from})
		hold := make(chan struct{})
		numbered(t, other, hold)
		warm(t, h)
		advance(hub.CatalogTTL - 3*time.Second)
		interest, answers := mixed(t, h, nil, nil)
		advance(5 * time.Second)
		require.Empty(t, answers, "the samples are on the way, and the description that was read has expired")

		from.SetCatalog(secondDefinition())
		warm(t, h)
		advance(time.Second)
		close(hold)
		advance(5 * time.Second)

		require.NoError(t, interest.Err())
		require.Len(t, answers, 1)
		answer := <-answers
		valueOf(t, answer, "cpu")
		require.InDelta(t, 2, valueOf(t, answer, "gamma.cpu"), 0)
	})
}

// Under -race: a lender that stops while reads and watches join it.
func TestALenderStopsWhileReadsJoinIt(t *testing.T) {
	h, _ := contributed(t, ownCPU(), granted(lender), map[string]*hubtest.Fake{lender: lends(lentDescriptor(lender, "gamma.cpu"))})
	stop := make(chan struct{})
	var stopping sync.WaitGroup
	stopping.Go(func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(time.Millisecond):
				h.Retire(lender, "")
			}
		}
	})
	var watches []*hub.Interest
	for range 20 {
		interest, err := h.Observe(host(), hub.ObserveRequest{QueryRequest: current("a", "cpu", "gamma.cpu")}, func(context.Context, hub.Answer) {})
		require.NoError(t, err)
		watches = append(watches, interest)
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(time.Second)
	close(stop)
	stopping.Wait()
	for _, interest := range watches {
		require.NoError(t, interest.Err())
		interest.Close()
	}
}

// restartingLender is the host's providers, with a lender that restarts while it is looked up.
type restartingLender struct {
	hubtest.Providers
	looked func()
}

func (r restartingLender) Provider(plugin string) (signals.Provider, bool) {
	provider, found := r.Providers.Provider(plugin)
	if plugin == lender {
		r.looked()
	}
	return provider, found
}

// The key is held before the provider is looked up, so that a retirement in between is seen.
func TestALenderThatRestartsWhileItIsLookedUpIsNotAskedAsItWas(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		other := evaluating()
		numbered(t, other, nil)
		config := withSources(plain(ownCPU()), other)
		providers, ok := config.Providers.(hubtest.Providers)
		require.True(t, ok)
		providers[lender] = lends(lentDescriptor(lender, "gamma.cpu"))
		var h *hub.Hub
		var once sync.Once
		config.Providers = restartingLender{Providers: providers, looked: func() {
			once.Do(func() {
				after := hubtest.NewFake()
				after.SetCatalog(secondDefinition())
				providers[lender] = after
				h.Retire(lender, "")
			})
		}}
		config.Lending = granted(lender)
		h = configured(t, config)
		_, answers := mixed(t, h, nil, nil)

		advance(5 * time.Second)

		require.Len(t, answers, 1)
		require.InDelta(t, 2, valueOf(t, <-answers, "gamma.cpu"), 0)
	})
}

// Starts are apart for the whole hub: a lender that were asked first would delay the list by its place.
func TestTheConnectionsOwnSourcesAreAskedBeforeAnyLender(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var all []string
		for _, plugin := range []string{"b1", "b2", "b3", "b4", "b5", "b6", "b7", "b8"} {
			all = append(all, "lender-"+plugin)
		}
		own, other := plain(ownCPU()), evaluating()
		config := withSources(own, other)
		providers, ok := config.Providers.(hubtest.Providers)
		require.True(t, ok)
		for _, plugin := range all {
			providers[plugin] = lends()
		}
		config.Lending = granted(all...)
		h := configured(t, config)

		done := discover(t.Context(), h, connection)
		advance(hub.CoalesceDelay + hub.DispatchInterval)

		require.Len(t, own.Describes(), 1)
		require.Len(t, other.Describes(), 1)
		require.NoError(t, (<-done).err)
	})
}
