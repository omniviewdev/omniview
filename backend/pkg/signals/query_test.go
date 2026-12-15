package signals_test

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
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

func current(name string, ids ...string) hub.QueryRequest {
	return hub.QueryRequest{Subjects: pods(name), Signals: ids, Window: signals.ReadWindow{Current: &signals.CurrentRead{At: micro(0)}}}
}

func mustQuery(t *testing.T, h *hub.Hub, q hub.QueryRequest) hub.Answer {
	t.Helper()
	answer, err := h.Query(t.Context(), host(), q)
	require.NoError(t, err)
	require.NoError(t, respond(answer.Frames...).Validate())
	return answer
}

type queryReply struct {
	answer hub.Answer
	err    error
}

func start(ctx context.Context, h *hub.Hub, caller invocation.Principal, q hub.QueryRequest) <-chan queryReply {
	ch := make(chan queryReply, 1)
	go func() {
		answer, err := h.Query(ctx, caller, q)
		ch <- queryReply{answer, err}
	}()
	return ch
}

func TestSubsetJoinProjectsAndOwnsValues(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake := setup(t, "cpu", "memory")
		catalog := warm(t, h)
		release := fake.Hold()
		defer release()
		q := current("a", "cpu", "memory")
		q.Subjects = pods("a", "b")
		broad := start(t.Context(), h, host(), q)
		synctest.Wait()
		advance(hub.CoalesceDelay)
		short := current("b", "cpu")
		subset := start(t.Context(), h, invocation.ForPlugin(hubtest.Alpha).Principal(), short)
		synctest.Wait()
		release()
		one, two := <-broad, <-subset
		require.NoError(t, one.err)
		require.NoError(t, two.err)
		require.Len(t, one.answer.Frames, 2)
		require.Len(t, two.answer.Frames, 1)
		frame := two.answer.Frames[0]
		require.Len(t, frame.Meta.Subjects, 1)
		require.Equal(t, "b", frame.Meta.Subjects[0].Subject.Reference.Address.ID)
		require.Equal(t, []float64{1}, frame.Fields[1].Numbers)
		frame.Fields[1].Numbers[0] = 99
		frame.Meta.Subjects[0].Subject.Reference.Address.ID = "changed"
		hit := mustQuery(t, h, short)
		require.Equal(t, []float64{1}, hit.Frames[0].Fields[1].Numbers)
		require.Equal(t, "b", hit.Frames[0].Meta.Subjects[0].Subject.Reference.Address.ID)
		require.Equal(t, catalog, warm(t, h), "collecting a subset must not narrow discovery")
		require.Len(t, fake.Queries(), 1)
	})
}

func TestCoalescingDeadlineAndExactUnion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake := setup(t, "cpu", "memory")
		warm(t, h)
		a := start(t.Context(), h, host(), current("a", "cpu", "memory"))
		synctest.Wait()
		b := start(t.Context(), h, host(), current("b", "cpu"))
		c := start(t.Context(), h, host(), current("c", "memory", "cpu"))
		joined := start(t.Context(), h, host(), current("a", "cpu"))
		synctest.Wait()
		advance(hub.CoalesceDelay - time.Nanosecond)
		require.Empty(t, fake.Queries())
		advance(time.Nanosecond)
		require.Len(t, fake.Queries(), 1)
		first := fake.Queries()[0]
		require.Equal(t, pods("a", "c"), first.Subjects)
		require.Equal(t, []string{"cpu", "memory"}, first.Signals)
		require.NoError(t, (<-a).err)
		require.NoError(t, (<-c).err)
		require.Len(t, (<-joined).answer.Frames, 1)
		advance(hub.DispatchInterval - time.Nanosecond)
		require.Len(t, fake.Queries(), 1)
		advance(time.Nanosecond)
		require.NoError(t, (<-b).err)
		require.Len(t, fake.Queries(), 2)
		require.Equal(t, pods("b"), fake.Queries()[1].Subjects)
		require.Equal(t, []string{"cpu"}, fake.Queries()[1].Signals)
	})
}

func TestOldestDemandIncludesCatalogsAndSurvivesChurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake := setup(t, "cpu", "memory")
		warm(t, h)
		old := start(t.Context(), h, host(), current("old", "cpu"))
		synctest.Wait()
		catalog := discover(t.Context(), h, "second")
		synctest.Wait()
		last := start(t.Context(), h, host(), current("new", "memory"))
		synctest.Wait()
		advance(hub.CoalesceDelay)
		require.NoError(t, (<-old).err)
		for range 3 {
			ctx, cancel := context.WithCancel(t.Context())
			churn := start(ctx, h, host(), current("churn", "cpu"))
			synctest.Wait()
			cancel()
			require.ErrorIs(t, (<-churn).err, context.Canceled)
		}
		advance(hub.DispatchInterval)
		require.NoError(t, (<-catalog).err)
		require.Len(t, fake.Queries(), 1)
		require.Empty(t, last)
		advance(hub.DispatchInterval)
		require.NoError(t, (<-last).err)
		require.Equal(t, pods("new"), fake.Queries()[1].Subjects)
	})
}

func TestCancellationStopsOnlyLastReaderAndDetachesEveryJob(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake := setup(t, "cpu", "memory")
		warm(t, h)
		stopped := make(chan string, 2)
		fake.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			<-ctx.Done()
			stopped <- q.Signals[0]
			return respond(), ctx.Err()
		})
		one, cancelOne := context.WithCancel(t.Context())
		two, cancelTwo := context.WithCancel(t.Context())
		cpu := start(one, h, host(), current("a", "cpu"))
		synctest.Wait()
		advance(hub.CoalesceDelay)
		memory := start(one, h, host(), current("a", "memory"))
		synctest.Wait()
		advance(hub.DispatchInterval)
		joined := start(two, h, host(), current("a", "cpu", "memory"))
		synctest.Wait()
		cancelOne()
		require.ErrorIs(t, (<-cpu).err, context.Canceled)
		require.ErrorIs(t, (<-memory).err, context.Canceled)
		synctest.Wait()
		require.Empty(t, stopped)
		cancelTwo()
		require.ErrorIs(t, (<-joined).err, context.Canceled)
		require.ElementsMatch(t, []string{"cpu", "memory"}, []string{<-stopped, <-stopped})
		require.Len(t, fake.Queries(), 2)
	})
}

func TestPartiallyAbandonedJobCachesOnlyLivePairs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake := setup(t, "cpu")
		warm(t, h)
		release := fake.Hold()
		defer release()
		ctx, cancel := context.WithCancel(t.Context())
		q := current("a", "cpu")
		q.Subjects = pods("a", "b")
		broad := start(ctx, h, host(), q)
		synctest.Wait()
		advance(hub.CoalesceDelay)
		survivor := start(t.Context(), h, host(), current("a", "cpu"))
		synctest.Wait()
		cancel()
		require.ErrorIs(t, (<-broad).err, context.Canceled)
		release()
		require.NoError(t, (<-survivor).err)
		mustQuery(t, h, current("a", "cpu"))
		require.Len(t, fake.Queries(), 1)
		mustQuery(t, h, current("b", "cpu"))
		require.Len(t, fake.Queries(), 2)
		require.Equal(t, pods("b"), fake.Queries()[1].Subjects)
	})
}

func TestCanceledProvidersKeepSlotsAndQueuedCatalogsWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake := setup(t, "cpu")
		warm(t, h)
		gate := make(chan struct{})
		fake.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			<-gate // Deliberately ignores cancellation.
			return echo(ctx, q)
		})
		for i := range hub.MaxJobs {
			ctx, cancel := context.WithCancel(t.Context())
			read := start(ctx, h, host(), current(strconv.Itoa(i), "cpu"))
			synctest.Wait()
			advance(hub.DispatchInterval)
			cancel()
			require.ErrorIs(t, (<-read).err, context.Canceled)
		}
		require.Len(t, fake.Queries(), hub.MaxJobs)
		oldest := discover(t.Context(), h, "waiting")
		synctest.Wait()
		next := discover(t.Context(), h, "after")
		synctest.Wait()
		advance(2 * hub.MetricDeadline)
		require.Len(t, fake.Describes(), 1, "a hung provider holds its slot beyond cancellation and deadline")
		close(gate)
		require.NoError(t, (<-oldest).err)
		advance(hub.DispatchInterval - time.Nanosecond)
		require.Empty(t, next, "no catch-up burst")
		advance(time.Nanosecond)
		require.NoError(t, (<-next).err)
		mustQuery(t, h, current("0", "cpu"))
		require.Len(t, fake.Queries(), hub.MaxJobs+1)
	})
}

func TestPendingExpiryDoesNotBorrowHungSlots(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake := setup(t, "cpu")
		warm(t, h)
		gate := make(chan struct{})
		defer close(gate)
		fake.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			<-gate
			return echo(ctx, q)
		})
		for i := range hub.MaxJobs {
			ctx, cancel := context.WithCancel(t.Context())
			read := start(ctx, h, host(), current(strconv.Itoa(i), "cpu"))
			synctest.Wait()
			advance(hub.DispatchInterval)
			cancel()
			require.ErrorIs(t, (<-read).err, context.Canceled)
		}
		read := start(t.Context(), h, host(), current("waiting", "cpu"))
		synctest.Wait()
		advance(hub.PendingTTL - time.Nanosecond)
		require.Empty(t, read)
		advance(time.Nanosecond)
		reply := <-read
		require.NoError(t, reply.err)
		require.Equal(t, hub.NewError(hub.ClassDeadline).GRPCStatus().Message(), reply.answer.Frames[0].Meta.Message)
		require.Len(t, fake.Queries(), hub.MaxJobs)
	})
}

func TestCoalescingSplitsAtProviderCaps(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ids := make([]string, signals.MaxSignals+1)
		for i := range ids {
			ids[i] = "id" + strconv.Itoa(i)
		}
		h, fake := setup(t, ids...)
		warm(t, h)
		first := start(t.Context(), h, host(), current("a", ids[:signals.MaxSignals]...))
		synctest.Wait()
		last := start(t.Context(), h, host(), current("a", ids[signals.MaxSignals]))
		synctest.Wait()
		require.NoError(t, (<-first).err)
		require.NoError(t, (<-last).err)
		require.Len(t, fake.Queries(), 2)
		require.ElementsMatch(t, ids[:signals.MaxSignals], fake.Queries()[0].Signals)
		require.Equal(t, ids[signals.MaxSignals:], fake.Queries()[1].Signals)
		q := current("b", ids[0])
		for i := range signals.MaxSubjects - 1 {
			q.Subjects = append(q.Subjects, pods(strconv.Itoa(i))[0])
		}
		first = start(t.Context(), h, host(), q)
		synctest.Wait()
		last = start(t.Context(), h, host(), current("last", ids[0]))
		synctest.Wait()
		require.NoError(t, (<-first).err)
		require.NoError(t, (<-last).err)
		require.Len(t, fake.Queries(), 4)
		require.Len(t, fake.Queries()[2].Subjects, signals.MaxSubjects)
		require.Equal(t, pods("last"), fake.Queries()[3].Subjects)
		for _, query := range fake.Queries() {
			require.NoError(t, query.Validate())
		}
	})
}

func TestDeadlinePreservesPartialFramesAndDropsLateReply(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake := setup(t, "cpu", "memory")
		mustQuery(t, h, current("a", "cpu"))
		advance(hub.DispatchInterval)
		gate := make(chan struct{})
		fake.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			<-gate
			return echo(ctx, q)
		})
		read := start(t.Context(), h, host(), current("a", "cpu", "memory"))
		synctest.Wait()
		advance(hub.CoalesceDelay)
		require.Equal(t, []string{"memory"}, fake.Queries()[1].Signals)
		require.Equal(t, hub.MetricDeadline, fake.Queries()[1].Deadline)
		advance(hub.MetricDeadline - time.Nanosecond)
		require.Empty(t, read)
		advance(time.Nanosecond)
		reply := <-read
		require.NoError(t, reply.err)
		require.Len(t, reply.answer.Frames, 2)
		require.Len(t, reply.answer.NoData, 1)
		missing := reply.answer.NoData[0]
		require.Equal(t, 1, missing.Signal)
		failed := reply.answer.Frames[missing.Frame]
		require.Equal(t, signals.StatusFailed, failed.Meta.Status)
		require.Equal(t, hub.NewError(hub.ClassDeadline).GRPCStatus().Message(), failed.Meta.Message)
		require.Equal(t, "cpu", reply.answer.Frames[1].Fields[1].Name)
		close(gate)
		synctest.Wait()
		mustQuery(t, h, current("a", "memory"))
		require.Len(t, fake.Queries(), 3)
	})
}

func TestRowsUseTheirDeadlineAndRejectUnsealedCursor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake := setup(t)
		catalog := catalogOf(hubtest.Alpha, "lines")
		catalog.Descriptors[0].Kind = signals.KindLogs
		catalog.Descriptors[0].Unit = ""
		fake.SetCatalog(catalog)
		warm(t, h)
		fake.Hold()
		q := current("a", "lines")
		q.Window = rowsAsk(q.Subjects[0]).Request.Window
		startTime := time.Now()
		answer := mustQuery(t, h, q)
		require.Equal(t, hub.RowsDeadline+hub.CoalesceDelay, time.Since(startTime))
		require.Equal(t, hub.RowsDeadline, fake.Queries()[0].Deadline)
		require.Equal(t, signals.StatusFailed, answer.Frames[0].Meta.Status)
		q.Window.Rows.Cursor = "untrusted"
		_, err := h.Query(t.Context(), host(), q)
		require.ErrorIs(t, err, hub.NewError(hub.ClassInvalid))
		require.Len(t, fake.Queries(), 1)
	})
}

func TestRetireFencesLateResultsAndCloseStopsReaders(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake := setup(t, "cpu")
		warm(t, h)
		gate := make(chan struct{})
		fake.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			<-gate
			return echo(ctx, q)
		})
		read := start(t.Context(), h, host(), current("a", "cpu"))
		synctest.Wait()
		advance(hub.CoalesceDelay)
		h.Retire(hubtest.Alpha, "other")
		require.Empty(t, read)
		h.Retire(hubtest.Alpha, connection)
		require.ErrorIs(t, (<-read).err, hub.NewError(hub.ClassUnavailable))
		close(gate)
		synctest.Wait()
		mustQuery(t, h, current("a", "cpu"))
		require.Len(t, fake.Queries(), 2)
		require.Len(t, fake.Describes(), 2)
		queued := start(t.Context(), h, host(), current("b", "cpu"))
		synctest.Wait()
		h.Close()
		h.Close()
		require.ErrorIs(t, (<-queued).err, hub.NewError(hub.ClassUnavailable))
		require.Len(t, fake.Queries(), 2)
	})
}

type countPolicy struct{ left atomic.Int32 }

func (p *countPolicy) Permits(invocation.Principal, access.Key) bool { return p.left.Add(-1) >= 0 }

func TestDeliveryRechecksEverySubscriberIncludingCacheHits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		policy, fake := new(countPolicy), hubtest.NewFake()
		fake.SetCatalog(catalogOf(hubtest.Alpha, "cpu"))
		fake.OnQuery(echo)
		h := configured(t, hub.Config{Providers: hubtest.Providers{hubtest.Alpha: fake}, Policy: policy})
		policy.left.Store(2)
		mustQuery(t, h, current("a", "cpu"))
		for _, name := range []string{"a", "b"} {
			policy.left.Store(1)
			answer, err := h.Query(t.Context(), host(), current(name, "cpu"))
			require.ErrorIs(t, err, access.ErrNotPermitted)
			require.Empty(t, answer)
		}
		require.Len(t, fake.Queries(), 2)
	})
}

func TestCoalescedCallersOfDifferentReachNeverShareOtherPairs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake := setup(t, "cpu")
		warm(t, h)
		grant := invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", hubtest.Alpha, connection)).Principal()
		q := current("a", "cpu")
		q.Subjects = append(q.Subjects, hubtest.Subject(hubtest.Alpha, "ungranted", "pods", "private"))
		narrow := start(t.Context(), h, grant, q)
		broad := start(t.Context(), h, host(), current("b", "cpu"))
		synctest.Wait()
		one, two := <-narrow, <-broad
		require.NoError(t, one.err)
		require.NoError(t, two.err)
		require.Len(t, fake.Queries(), 1)
		require.Len(t, fake.Queries()[0].Subjects, 2)
		require.Equal(t, signals.StatusDenied, one.answer.Frames[one.answer.NoData[0].Frame].Meta.Status)
		require.Len(t, one.answer.Frames[1].Meta.Subjects, 1)
		require.Equal(t, "a", one.answer.Frames[1].Meta.Subjects[0].Subject.Reference.Address.ID)
		require.Len(t, two.answer.Frames[0].Meta.Subjects, 1)
		require.Equal(t, "b", two.answer.Frames[0].Meta.Subjects[0].Subject.Reference.Address.ID)
	})
}

func TestProviderCannotRewriteAdmissionOrExposeDiagnostic(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake := setup(t, "cpu")
		fake.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			q.Subjects[0].Subject.Reference.Address.ID = "outside"
			q.Signals[0] = "other"
			return echo(ctx, q)
		})
		q := current("a", "cpu")
		require.Equal(t, signals.StatusFailed, mustQuery(t, h, q).Frames[0].Meta.Status)
		require.Equal(t, current("a", "cpu"), q)
		fake.FailQuery(errors.New("secret diagnostic"))
		failed := mustQuery(t, h, q).Frames[0]
		require.Equal(t, hub.NewError(hub.ClassFailed).GRPCStatus().Message(), failed.Meta.Message)
		fake.FailQuery(nil)
		fake.OnQuery(func(context.Context, signals.QueryRequest) (signals.QueryResponse, error) {
			return respond(signals.NoData(signals.KindNumeric, signals.StatusDenied, "secret diagnostic")), nil
		})
		denied := mustQuery(t, h, q).Frames[0]
		require.Equal(t, hub.NewError(hub.ClassDenied).GRPCStatus().Message(), denied.Meta.Message)
	})
}

func TestCacheAndJobMergeTruncationWithoutRepeatingCauses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake := setup(t, "cpu")
		fake.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			response, err := echo(ctx, q)
			cause := signals.CauseRows
			if q.Subjects[0].Subject.Reference.Address.ID == "b" {
				cause = signals.CauseBudget
			}
			response.Frames[0].Meta.Truncated = signals.Cut(cause, signals.CauseUTF8)
			return response, err
		})
		mustQuery(t, h, current("a", "cpu"))
		request := current("a", "cpu")
		request.Subjects = pods("a", "b")
		for range 2 {
			answer := mustQuery(t, h, request)
			require.Len(t, answer.Frames, 1)
			require.Equal(t, signals.Cut(signals.CauseRows, signals.CauseBudget, signals.CauseUTF8), answer.Frames[0].Meta.Truncated)
		}
		require.Len(t, fake.Queries(), 2)
		require.Equal(t, pods("b"), fake.Queries()[1].Subjects)
	})
}

func TestPartialProviderDeadlineAndUnsupportedSignals(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake := setup(t, "cpu", "memory")
		fake.OnQuery(func(_ context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			return respond(numeric(hubtest.Source(hubtest.Alpha), "cpu", q.Subjects, 1)), context.DeadlineExceeded
		})
		got := mustQuery(t, h, current("a", "cpu", "memory", "unavailable"))
		require.Len(t, got.NoData, 2)
		require.Equal(t, []string{"cpu", "memory"}, fake.Queries()[0].Signals)
		require.Equal(t, hub.NewError(hub.ClassDeadline).GRPCStatus().Message(), got.Frames[got.NoData[0].Frame].Meta.Message)
		require.Equal(t, signals.StatusUnsupported, got.Frames[got.NoData[1].Frame].Meta.Status)
		require.Equal(t, "cpu", got.Frames[2].Fields[1].Name)
	})
}

func TestCatalogEpochFencesFreshPairsAndActiveWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake := setup(t, "cpu")
		warm(t, h)
		advance(hub.CatalogTTL - 2*time.Second)
		mustQuery(t, h, current("a", "cpu"))
		gate := make(chan struct{})
		fake.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			<-gate
			return echo(ctx, q)
		})
		active := start(t.Context(), h, host(), current("b", "cpu"))
		synctest.Wait()
		advance(2 * time.Second)
		next := catalogOf(hubtest.Alpha, "cpu")
		next.Epoch = "next"
		fake.SetCatalog(next)
		warm(t, h)
		require.ErrorIs(t, (<-active).err, hub.NewError(hub.ClassUnavailable))
		close(gate)
		mustQuery(t, h, current("a", "cpu"))
		require.Len(t, fake.Queries(), 3)
	})
}

func TestViewportReusesPairsWithoutExtendingExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake := setup(t, "cpu")
		page := func(offset int) hub.QueryRequest {
			q := current("a", "cpu")
			q.Subjects = nil
			for i := range hub.CacheEntries / 2 {
				name := strconv.Itoa(i + offset)
				q.Subjects = append(q.Subjects, pods(name)[0])
			}
			return q
		}
		one := mustQuery(t, h, page(0))
		mustQuery(t, h, page(10_000))
		advance(3 * time.Second)
		require.Equal(t, one, mustQuery(t, h, page(0)))
		require.Len(t, fake.Queries(), 2)
		mustQuery(t, h, current("outside", "cpu"))
		mustQuery(t, h, page(0))
		require.Equal(t, pods("0"), fake.Queries()[3].Subjects, "oldest pair alone was evicted")
		advance(hub.CacheTTL - 3*time.Second)
		mustQuery(t, h, page(0))
		require.Equal(t, page(0).Subjects[1:], fake.Queries()[4].Subjects)
	})
}

func TestMaxSampleAgeAndWindowPartitionReuse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake := setup(t, "cpu")
		q := current("a", "cpu")
		q.Window.Current.At = time.Now().UnixMicro()
		q.Window.Current.MaxSampleAge = time.Second
		mustQuery(t, h, q)
		advance(time.Second - time.Nanosecond)
		mustQuery(t, h, q)
		require.Len(t, fake.Queries(), 1)
		advance(time.Nanosecond)
		mustQuery(t, h, q)
		require.Len(t, fake.Queries(), 2)
		q.Window.Current.At++
		fake.OnQuery(func(_ context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
			return respond(numeric(hubtest.Source(hubtest.Alpha), "cpu", request.Subjects, request.Window.Current.At-2*time.Second.Microseconds())), nil
		})
		for range 2 {
			got := mustQuery(t, h, q)
			require.True(t, got.Frames[0].Fields[1].IsNull(0))
		}
		require.Len(t, fake.Queries(), 4, "a stale sample cannot seed completed reuse")
	})
}

func TestAggregatePointsAcrossCacheAndJob(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, count := range []int{signals.MaxPoints / 2, signals.MaxPoints/2 + 1} {
			h, fake := setup(t, "cpu")
			q := current("a", "cpu")
			q.Window = rangeAsk(q.Subjects...).Request.Window
			frames := map[string]signals.Frame{"a": seriesOf(t, pods("a")[0], count), "b": seriesOf(t, pods("b")[0], count)}
			fake.OnQuery(func(_ context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
				return respond(frames[request.Subjects[0].Subject.Reference.Address.ID]), nil
			})
			mustQuery(t, h, q)
			q.Subjects = pods("a", "b")
			for range 2 {
				answer, err := h.Query(t.Context(), host(), q)
				if count == signals.MaxPoints/2 {
					require.NoError(t, err)
					require.Len(t, answer.Frames, 2)
				} else {
					require.ErrorIs(t, err, hub.NewError(hub.ClassTooLarge))
					require.Empty(t, answer)
				}
			}
			require.Len(t, fake.Queries(), 2)
		}
	})
}

func TestCacheBytesAndAssembledResponseBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake := setup(t, "cpu")
		q := current("a", "cpu")
		q.Window = rangeAsk(q.Subjects...).Request.Window
		// All labels share one string. The SDK charges each occurrence, including repeated frames.
		label := strings.Repeat("x", signals.MaxLabelValueBytes)
		var labels []signals.Label
		for i := range signals.MaxLabels {
			labels = append(labels, signals.Label{Key: "k" + strconv.Itoa(i), Value: label})
		}
		frames := make(map[string]signals.Frame)
		for i := range 8 {
			name := strconv.Itoa(i)
			frame := seriesOf(t, pods(name)[0], 1)
			frame.Fields[1].Labels = labels
			frames[name] = frame
		}
		fake.OnQuery(func(_ context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
			frame := frames[request.Subjects[0].Subject.Reference.Address.ID]
			return respond(slices.Repeat([]signals.Frame{frame}, signals.MaxSeriesPerSubject)...), nil
		})
		for i := range 8 {
			q.Subjects = pods(strconv.Itoa(i))
			mustQuery(t, h, q)
		}
		q.Subjects = pods("0")
		mustQuery(t, h, q)
		require.Len(t, fake.Queries(), 9, "byte budget evicts before the entry count does")
		q.Subjects = pods("0", "5", "6", "7")
		answer, err := h.Query(t.Context(), host(), q)
		require.ErrorIs(t, err, hub.NewError(hub.ClassTooLarge))
		require.Empty(t, answer)
		require.Len(t, fake.Queries(), 9)
	})
}

func TestQueryBoundsRequestsReadersAndOutstandingPairs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake := setup(t, "cpu")
		for _, q := range []hub.QueryRequest{
			{Subjects: make([]signals.QuerySubject, signals.MaxSubjects+1), Signals: []string{"cpu"}},
			{Subjects: pods("a"), Signals: make([]string, signals.MaxSignals+1)},
			{Subjects: pods("a"), Signals: []string{"cpu"}, Window: signals.ReadWindow{Range: &signals.Window{To: signals.MaxPoints, Step: 1}}},
		} {
			_, err := h.Query(t.Context(), host(), q)
			require.ErrorIs(t, err, hub.NewError(hub.ClassTooLarge))
		}
		require.Empty(t, fake.Calls())
		full := current("a", "cpu")
		full.Subjects, full.Signals = nil, nil
		for i := range signals.MaxSubjects {
			full.Subjects = append(full.Subjects, pods(strconv.Itoa(i))[0])
		}
		for i := range signals.MaxSignals {
			full.Signals = append(full.Signals, "id"+strconv.Itoa(i))
		}
		for _, q := range []hub.QueryRequest{full, current("a", "cpu")} {
			ctx, cancel := context.WithCancel(t.Context())
			limit := min(hub.MaxInterests, hub.MaxRequestedPairs/(len(q.Subjects)*len(q.Signals)))
			waiting := make([]<-chan queryReply, limit)
			for i := range waiting {
				waiting[i] = start(ctx, h, host(), q)
			}
			synctest.Wait()
			_, err := h.Query(t.Context(), host(), current("extra", "cpu"))
			require.ErrorIs(t, err, hub.NewError(hub.ClassTooLarge))
			cancel()
			for _, result := range waiting {
				require.ErrorIs(t, (<-result).err, context.Canceled)
			}
		}
		mustQuery(t, h, current("again", "cpu"))
		require.Len(t, fake.Queries(), 1)
	})
}
