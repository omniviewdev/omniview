package signals_test

import (
	"context"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

func observe(t *testing.T, h *hub.Hub, who invocation.Principal, q hub.QueryRequest, interval time.Duration) (*hub.Interest, <-chan hub.Answer) {
	t.Helper()
	ch := make(chan hub.Answer, 2)
	interest, err := h.Observe(who, hub.ObserveRequest{QueryRequest: q, Interval: interval}, func(ctx context.Context, answer hub.Answer) {
		select {
		case ch <- answer:
		case <-ctx.Done():
		}
	})
	require.NoError(t, err)
	return interest, ch
}

func idle(t *testing.T, h *hub.Hub) {
	t.Helper()
	synctest.Wait()
	d := h.Diagnostics()
	require.Zero(t, d.Pollers)
	require.Zero(t, d.PollWorkers)
	require.Zero(t, d.Interests)
	require.Zero(t, d.RequestedPairs)
	require.Zero(t, d.RunningJobs)
	require.Zero(t, d.QueuedJobs)
	require.True(t, d.NextWake.IsZero())
}

func TestPollUsesEarliestDueAndLargestOfAllIntervals(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f := setup(t)
		catalog := catalogOf(hubtest.Alpha, "cpu", "memory", "slow")
		catalog.Descriptors[1].MinInterval = 20 * time.Second
		catalog.Descriptors[2].MinInterval = 5 * time.Minute
		f.SetCatalog(catalog)
		idle(t, h)
		warm(t, h)
		fast, updates := observe(t, h, host(), current("a", "cpu"), time.Second)
		<-updates
		synctest.Wait()
		first := time.Now()
		require.Equal(t, first.Add(hub.PollFloor), h.Diagnostics().NextWake)
		several, combined := observe(t, h, host(), current("b", "cpu", "slow", "memory"), time.Minute)
		<-combined
		synctest.Wait()
		slow := time.Now().Add(5 * time.Minute)
		requested, byRequest := observe(t, h, host(), current("c", "memory"), time.Minute)
		<-byRequest
		synctest.Wait()
		minute := time.Now().Add(time.Minute)
		require.Equal(t, first.Add(hub.PollFloor), h.Diagnostics().NextWake)
		advance(time.Until(first.Add(hub.PollFloor)) - time.Nanosecond)
		require.Len(t, f.Queries(), 3)
		advance(time.Nanosecond + hub.CoalesceDelay)
		require.Len(t, updates, 1)
		require.Len(t, f.Queries(), 4)
		require.Greater(t, f.Queries()[3].Window.Current.At, f.Queries()[0].Window.Current.At)
		fast.Close()
		fast.Close()
		require.Equal(t, minute, h.Diagnostics().NextWake)
		requested.Close()
		require.Equal(t, slow, h.Diagnostics().NextWake)
		several.Close()
		idle(t, h)
		advance(10 * time.Minute)
		require.Len(t, f.Queries(), 4)
	})
}

func TestPollRefreshHonorsANewMinimumBeforeAskingForAnotherSample(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake := setup(t, "cpu")
		interest, ch := observe(t, h, host(), current("a", "cpu"), hub.CatalogTTL)
		<-ch
		synctest.Wait()
		next := time.Now().Add(time.Minute)
		catalog := catalogOf(hubtest.Alpha, "cpu")
		catalog.Epoch = "slower"
		catalog.Descriptors[0].MinInterval = time.Minute
		fake.SetCatalog(catalog)
		advance(hub.CatalogTTL + hub.CoalesceDelay)
		require.Len(t, fake.Describes(), 2)
		require.Len(t, fake.Queries(), 1)
		require.Equal(t, next, h.Diagnostics().NextWake)
		advance(time.Until(next) + hub.CoalesceDelay)
		require.Len(t, ch, 1)
		require.Len(t, fake.Queries(), 2)
		require.Equal(t, micro(time.Minute), fake.Queries()[1].Window.Current.At)
		interest.Close()
		idle(t, h)
	})
}

func TestPollEpochFencesRunningReadAndRetireIgnoresDeniedOwners(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake := setup(t, "cpu")
		warm(t, h)
		advance(hub.CatalogTTL - 2*time.Second)
		q := current("a", "cpu")
		q.Subjects = append(q.Subjects, hubtest.Subject(hubtest.Beta, "unreadable", "pods", "b"))
		gate := make(chan struct{})
		fake.OnQuery(func(ctx context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
			<-gate
			return echo(ctx, request)
		})
		interest, ch := observe(t, h, invocation.ForPlugin(hubtest.Alpha).Principal(), q, 0)
		synctest.Wait()
		advance(hub.CoalesceDelay)
		require.Len(t, fake.Queries(), 1)
		h.Retire(hubtest.Beta, "unreadable")
		require.Equal(t, 1, h.Diagnostics().Pollers)
		advance(2 * time.Second)
		catalog := catalogOf(hubtest.Alpha, "cpu")
		catalog.Epoch = "changed"
		fake.SetCatalog(catalog)
		warm(t, h)
		<-interest.Done()
		require.Equal(t, hub.EndReconfigured, interest.Cause(), "another catalog is another configuration")
		close(gate)
		idle(t, h)
		require.Empty(t, ch)
		require.Zero(t, h.Diagnostics().CacheEntries)
	})
}

func TestPollCoalescesWithQueriesAndOwnsItsRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake := setup(t, "cpu")
		warm(t, h)
		q := current("a", "cpu")
		first, a := observe(t, h, host(), q, 0)
		q.Subjects[0].Subject.Reference.Address.ID = "changed"
		q.Signals[0] = "other"
		q.Window.Current.At++
		second, b := observe(t, h, invocation.ForPlugin(hubtest.Alpha).Principal(), current("b", "cpu"), 0)
		oneShot := start(t.Context(), h, host(), current("c", "cpu"))
		synctest.Wait()
		advance(hub.CoalesceDelay)
		require.NoError(t, (<-oneShot).err)
		require.Len(t, fake.Queries(), 1)
		require.ElementsMatch(t, pods("a", "b", "c"), fake.Queries()[0].Subjects)
		for _, ch := range []<-chan hub.Answer{a, b} {
			answer := <-ch
			require.Len(t, answer.Frames, 1)
			require.Len(t, answer.Frames[0].Meta.Subjects, 1)
		}
		advance(hub.PollFloor + hub.CoalesceDelay)
		require.Len(t, fake.Queries(), 2)
		require.ElementsMatch(t, pods("a", "b"), fake.Queries()[1].Subjects)
		first.Close()
		second.Close()
		idle(t, h)
	})
}

func TestPollRechecksReachBetweenTicksAndBeforeDelivery(t *testing.T) {
	for _, when := range []string{"between", "in flight", "cache hit"} {
		t.Run(when, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				policy, fake := new(countPolicy), hubtest.NewFake()
				fake.SetCatalog(catalogOf(hubtest.Alpha, "cpu"))
				fake.OnQuery(echo)
				h := configured(t, hub.Config{Providers: hubtest.Providers{hubtest.Alpha: fake}, Policy: policy})
				policy.left.Store(100)
				warm(t, h)
				q := current("a", "cpu")
				if when == "cache hit" {
					mustQuery(t, h, q)
					policy.left.Store(2) // Registration and tick pass, delivery does not.
				}
				release := fake.Hold()
				interest, answers := observe(t, h, host(), q, 0)
				synctest.Wait()
				advance(hub.CoalesceDelay)
				if when == "in flight" {
					policy.left.Store(0)
				}
				release()
				synctest.Wait()
				if when == "between" {
					require.Len(t, answers, 1)
					<-answers
					policy.left.Store(0)
					advance(hub.PollFloor)
				}
				select {
				case <-interest.Done():
				default:
					t.Fatal("revoked interest still open")
				}
				require.Empty(t, answers)
				require.Len(t, fake.Queries(), 1)
				idle(t, h)
			})
		})
	}
}

func TestPollRetireDropsLateProviderAndReleasesShare(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f := setup(t, "cpu")
		warm(t, h)
		gate := make(chan struct{})
		f.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			<-gate
			return echo(ctx, q)
		})
		interest, ch := observe(t, h, host(), current("a", "cpu"), 0)
		synctest.Wait()
		advance(hub.CoalesceDelay)
		require.Len(t, f.Queries(), 1)
		h.Retire(hubtest.Alpha, connection)
		<-interest.Done()
		require.Zero(t, h.Diagnostics().RequestedPairs)
		require.Equal(t, 1, h.Diagnostics().RunningJobs)
		close(gate)
		idle(t, h)
		require.Empty(t, ch)
		require.Zero(t, h.Diagnostics().CacheEntries)
		mustQuery(t, h, current("a", "cpu"))
		require.Len(t, f.Queries(), 2)
	})
}

func TestPollBlockedSinkDoesNotOwnLockOrHoldUpQueries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f := setup(t, "cpu")
		entered, returned := make(chan struct{}), make(chan struct{})
		interest, err := h.Observe(host(), hub.ObserveRequest{QueryRequest: current("a", "cpu")}, func(ctx context.Context, _ hub.Answer) {
			close(entered)
			<-ctx.Done()
			close(returned)
		})
		require.NoError(t, err)
		<-entered
		mustQuery(t, h, current("b", "cpu"))
		other, ch := observe(t, h, host(), current("c", "cpu"), 0)
		<-ch
		advance(2 * hub.PollFloor)
		require.Equal(t, 2, h.Diagnostics().Pollers)
		var calls int
		for _, q := range f.Queries() {
			if q.Subjects[0].Subject.Reference.Address.ID == "a" {
				calls++
			}
		}
		require.Equal(t, 1, calls, "a blocked sink must not accumulate deliveries")
		h.Close()
		<-interest.Done()
		<-other.Done()
		<-returned
		idle(t, h)
	})
}

func TestPollBlockedAgentSinksCannotStopAWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := hubtest.NewFake()
		fake.SetCatalog(catalogOf(hubtest.Alpha, "cpu"))
		fake.OnQuery(echo)
		h := configured(t, hub.Config{
			Providers: hubtest.Providers{hubtest.Alpha: fake},
			Policy:    hubtest.Policy(nil, route(hubtest.Alpha, connection)),
		})
		warm(t, h)
		agent := invocation.ForAgent("session").Principal()
		var blocked atomic.Int32
		for i := range hub.MaxJobs {
			q := hub.ObserveRequest{QueryRequest: current(strconv.Itoa(i), "cpu")}
			_, err := h.Observe(agent, q, func(ctx context.Context, _ hub.Answer) {
				blocked.Add(1)
				<-ctx.Done()
			})
			require.NoError(t, err)
		}
		synctest.Wait()
		advance(hub.CoalesceDelay)
		require.Equal(t, int32(hub.MaxJobs), blocked.Load())
		_, updates := observe(t, h, invocation.NewScope(invocation.KindWindow).Principal(), current("window", "cpu"), 0)
		synctest.Wait()
		advance(hub.DispatchInterval)
		require.Len(t, updates, 1, "a window's first read must not wait for the agent's sinks")
		advance(hub.PollFloor + hub.CoalesceDelay)
		require.Len(t, updates, 2, "the window keeps polling")
		require.Equal(t, int32(hub.MaxJobs), blocked.Load(), "each blocked interest has only one delivery")
		require.Zero(t, h.Diagnostics().PollWorkers)
		h.Close()
		idle(t, h)
	})
}

func TestPollSkipsBlockedTicksAndMarksOnlyTheNextDelivery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake := setup(t, "cpu")
		fake.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			response, err := echo(ctx, q)
			response.Frames[0].Meta.Truncated = signals.Cut(signals.CauseUTF8)
			return response, err
		})
		release := make(chan struct{})
		answers := make(chan hub.Answer, 1)
		q := hub.ObserveRequest{QueryRequest: current("a", "cpu")}
		interest, err := h.Observe(host(), q, func(ctx context.Context, answer hub.Answer) {
			answers <- answer
			select {
			case <-release:
			case <-ctx.Done():
			}
		})
		require.NoError(t, err)
		<-answers
		next := time.Now().Add(3 * hub.PollFloor)
		advance(2*hub.PollFloor + time.Second)
		require.Len(t, fake.Queries(), 1)
		close(release)
		synctest.Wait()
		require.Equal(t, next, h.Diagnostics().NextWake, "no catch-up read when a sink returns")
		resumed := <-answers
		require.Equal(t, signals.Cut(signals.CauseBudget, signals.CauseUTF8), resumed.Frames[0].Meta.Truncated)
		require.Equal(t, micro(3*hub.PollFloor), fake.Queries()[1].Window.Current.At)
		normal := <-answers
		require.Equal(t, signals.Cut(signals.CauseUTF8), normal.Frames[0].Meta.Truncated)
		interest.Close()
		idle(t, h)
	})
}

// Permit registration immediately. Hold the tick's fresh reach so the test can free one
// worker at a time, independently of provider scheduling and sink delivery order.
type pollGate struct {
	registered sync.Map
	ticks      chan string
	release    chan struct{}
}

func (g *pollGate) Permits(_ invocation.Principal, key access.Key) bool {
	if _, registered := g.registered.LoadOrStore(key, true); registered {
		g.ticks <- key.Connection
		<-g.release
	}
	return true
}

func TestPollWorkersRotatePrincipalsOldestDueFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := &pollGate{ticks: make(chan string, hub.MaxJobs), release: make(chan struct{})}
		defer close(gate.release)
		h := configured(t, hub.Config{Providers: hubtest.Providers{hubtest.Alpha: hubtest.NewFake()}, Policy: gate})
		defer h.Close()
		agent := invocation.ForAgent("session").Principal()
		window := invocation.NewScope(invocation.KindWindow).Principal()
		queue := func(who invocation.Principal, id string) {
			q := current("a", "cpu")
			q.Subjects = []signals.QuerySubject{catalogRequest(id).Subject}
			observe(t, h, who, q, 0)
			synctest.Wait()
		}
		for i := range hub.MaxJobs {
			queue(agent, strconv.Itoa(i))
			require.Equal(t, strconv.Itoa(i), <-gate.ticks)
		}
		queue(agent, "a1")
		queue(window, "w1")
		advance(time.Nanosecond)
		queue(agent, "a2")
		queue(window, "w2")
		for _, want := range []string{"w1", "a1", "w2", "a2"} {
			gate.release <- struct{}{}
			require.Equal(t, want, <-gate.ticks)
		}
	})
}

func TestPollSharesAreChargedOnceAndRotateWithOneShotReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		owner := route(hubtest.Alpha, connection)
		f := hubtest.NewFake()
		f.SetCatalog(catalogOf(hubtest.Alpha, "cpu"))
		f.OnQuery(echo)
		h := configured(t, hub.Config{Providers: hubtest.Providers{hubtest.Alpha: f}, Policy: hubtest.Policy(nil, owner)})
		warm(t, h)
		agent := invocation.ForAgent("session").Principal()
		var interests []*hub.Interest
		var delivered atomic.Int32
		for i := range hub.MaxBackgroundInterests {
			q := current(strconv.Itoa(i), "cpu")
			q.Window.Current.At = int64(i%2) + 1
			interest, err := h.Observe(agent, hub.ObserveRequest{QueryRequest: q}, func(context.Context, hub.Answer) { delivered.Add(1) })
			require.NoError(t, err)
			interests = append(interests, interest)
			synctest.Wait()
		}
		same := invocation.ForAgent(agent.Session()).Principal()
		_, err := h.Query(t.Context(), same, current("extra", "cpu"))
		require.ErrorIs(t, err, hub.NewError(hub.ClassTooLarge))
		q := current("window", "cpu")
		q.Window.Current.At = 3
		mustQuery(t, h, q)
		advance(hub.DispatchInterval)
		require.Equal(t, int32(hub.MaxBackgroundInterests), delivered.Load())
		require.Len(t, f.Queries(), 3)
		require.Equal(t, int64(3), f.Queries()[1].Window.Current.At)
		_, err = h.Observe(same, hub.ObserveRequest{QueryRequest: q}, func(context.Context, hub.Answer) { t.Error("overflow was delivered") })
		require.ErrorIs(t, err, hub.NewError(hub.ClassTooLarge))
		for _, interest := range interests {
			interest.Close()
		}
		idle(t, h)
		_, err = h.Query(t.Context(), same, q)
		require.NoError(t, err)
	})
}

func TestAnInterestSaysWhyItEnded(t *testing.T) {
	type observed struct {
		interest *hub.Interest
		hub      *hub.Hub
		gone     *atomic.Bool
		rules    *rules
		who      invocation.Principal
	}
	for name, c := range map[string]struct {
		end   func(observed)
		want  error
		cause hub.EndCause
	}{
		"closed by its holder": {func(o observed) { o.interest.Close() }, context.Canceled, hub.EndClosed},
		"its plugin retired": {
			func(o observed) { o.hub.Retire(hubtest.Alpha, "") }, hub.NewError(hub.ClassUnavailable), hub.EndRestarted,
		},
		"its connection retired": {
			func(o observed) { o.hub.Retire(hubtest.Alpha, connection) }, hub.NewError(hub.ClassUnavailable), hub.EndReconfigured,
		},
		"the hub closed": {func(o observed) { o.hub.Close() }, hub.NewError(hub.ClassUnavailable), hub.EndClosed},
		"its rule changed": {
			func(o observed) { o.rules.refuse(o.who, route(hubtest.Alpha, connection)) }, hub.NewError(hub.ClassDenied), hub.EndDenied,
		},
		"its plugin is gone": {
			func(o observed) { o.gone.Store(true) }, hub.NewError(hub.ClassUnavailable), hub.EndRestarted,
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake, policy := hubtest.NewFake(), &rules{}
				fake.SetCatalog(catalogOf(hubtest.Alpha, "cpu"))
				fake.OnQuery(echo)
				gone := new(atomic.Bool)
				h := configured(t, hub.Config{Providers: providersFunc(func(string) (signals.Provider, bool) {
					if gone.Load() {
						return nil, false
					}
					return fake, true
				}), Policy: policy})
				who := window()
				interest, ch := observe(t, h, who, current("a", "cpu"), 0)
				<-ch
				synctest.Wait()
				require.NoError(t, interest.Err())
				require.Empty(t, interest.Cause())

				c.end(observed{interest, h, gone, policy, who})
				<-interest.Done()

				require.ErrorIs(t, interest.Err(), c.want)
				require.Equal(t, c.cause, interest.Cause())
				interest.Close()
				require.ErrorIs(t, interest.Err(), c.want, "the first reason stands")
				require.Equal(t, c.cause, interest.Cause())
				idle(t, h)
			})
		})
	}
}

func TestPollBackgroundPairShareIncludesIdleIntervals(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		owner := access.Key{Plugin: hubtest.Alpha, Connection: connection}
		grant := invocation.NewGrantHandle("grant-0001", owner.Plugin, owner.Connection)
		h, _ := setup(t, "cpu")
		var q hub.QueryRequest
		for i := range signals.MaxSubjects {
			q.Subjects = append(q.Subjects, pods(strconv.Itoa(i))[0])
		}
		for i := range signals.MaxSignals {
			q.Signals = append(q.Signals, "missing"+strconv.Itoa(i))
		}
		q.Window.Current = &signals.CurrentRead{At: micro(0)}
		interest, ch := observe(t, h, invocation.ForAutomation(grant).Principal(), q, 0)
		<-ch
		synctest.Wait()
		require.Equal(t, hub.MaxBackgroundPairs, h.Diagnostics().RequestedPairs)
		_, err := h.Read(t.Context(), invocation.ForAutomation(grant).Principal(), hub.ReadRequest{QueryRequest: current("a", "cpu")})
		require.ErrorIs(t, err, hub.NewError(hub.ClassTooLarge))
		interest.Close()
		idle(t, h)
	})
}
