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
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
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

// holdEverySlot leaves a canceled read in each place of the hub. One source may hold only [hub.MaxSourceJobs] of them, so it takes two.
func holdEverySlot(t *testing.T, h *hub.Hub) {
	t.Helper()
	_, err := h.Catalog(t.Context(), host(), catalogRequest("other"))
	require.NoError(t, err)
	for i := range hub.MaxJobs {
		q := current("a", "cpu")
		q.Subjects = []signals.QuerySubject{hubtest.Subject(hubtest.Alpha, []string{connection, "other"}[i%2], "pods", strconv.Itoa(i))}
		ctx, cancel := context.WithCancel(t.Context())
		read := start(ctx, h, host(), q)
		synctest.Wait()
		advance(hub.DispatchInterval)
		cancel()
		require.ErrorIs(t, (<-read).err, context.Canceled)
	}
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
		holdEverySlot(t, h)
		require.Len(t, fake.Queries(), hub.MaxJobs)
		oldest := discover(t.Context(), h, "waiting")
		synctest.Wait()
		next := discover(t.Context(), h, "after")
		synctest.Wait()
		advance(hub.MetricDeadline + 2*hub.DeadlineGrace)
		require.Len(t, fake.Describes(), 2, "a hung provider holds its slot beyond cancellation and deadline")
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
		holdEverySlot(t, h)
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
		advance(hub.MetricDeadline + hub.DeadlineGrace - time.Nanosecond)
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
		require.Equal(t, hub.RowsDeadline+hub.DeadlineGrace+hub.CoalesceDelay, time.Since(startTime))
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

func TestPackedHitsOwnTheirMetadataAndPreserveNullsAcrossBytes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake := setup(t, "cpu")
		q := current("0", "cpu")
		q.Subjects = pods("0", "1", "2", "3", "4", "5", "6", "7", "8")
		builder := signals.NewNumeric(signals.NumericSpec{Signal: "cpu", Source: hubtest.Source(hubtest.Alpha)})
		for i, subject := range q.Subjects {
			ref := subject.Subject.Reference
			ref.Incarnation = new("uid-" + strconv.Itoa(i))
			ref.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "ns", Value: "default"}}
			n, err := builder.AddSubject(subject.PluginID, subject.Subject)
			require.NoError(t, err)
			if i == 0 || i == 8 {
				builder.NoValue(n, signals.StatusMissing, 0)
			} else {
				builder.Value(n, float64(i), micro(0))
			}
		}
		frame, err := builder.Frame()
		require.NoError(t, err)
		fake.OnQuery(func(context.Context, signals.QueryRequest) (signals.QueryResponse, error) {
			return respond(frame), nil
		})
		first := mustQuery(t, h, q).Frames[0]
		require.Equal(t, frame, first)
		owned := first.Meta.Subjects[0].Subject.Reference
		*owned.Incarnation = "other"
		owned.Address.Scope[0].Value = "private"
		owned.Address.Scope = append(owned.Address.Scope, resourcev2.ScopeEntry{Dimension: "cluster", Value: "elsewhere"})
		require.Equal(t, "default", first.Meta.Subjects[1].Subject.Reference.Address.Scope[0].Value)
		first.Fields[1].Valid[1] = 1
		first.Fields[3].Valid[0] = 0
		hit := mustQuery(t, h, q).Frames[0]
		require.Equal(t, frame, hit)
		require.Len(t, fake.Queries(), 1)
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
			for i := range signals.MaxSubjects {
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
		advance(hub.CacheTTL - 3*time.Second)
		mustQuery(t, h, page(0))
		require.Equal(t, page(0).Subjects, fake.Queries()[2].Subjects)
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

func TestUnionCannotExhaustAnotherReadersPointBudget(t *testing.T) {
	const points = signals.MaxPoints/2 + 1
	for _, tc := range []struct {
		name  string
		step  int64
		calls int
	}{
		{"grid fits one series per call", time.Millisecond.Microseconds(), 2},
		{"unknown density splits after admission", 0, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, fake := setup(t, "cpu")
				warm(t, h)
				frames := map[string]signals.Frame{"a": seriesOf(t, pods("a")[0], points), "b": seriesOf(t, pods("b")[0], points)}
				fake.OnQuery(func(_ context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
					var answer signals.QueryResponse
					for _, s := range q.Subjects {
						answer.Frames = append(answer.Frames, frames[s.Subject.Reference.Address.ID])
					}
					return answer, nil
				})
				ask := func(id string) <-chan queryReply {
					q := current(id, "cpu")
					from := micro(-time.Hour)
					to := from + (points-1)*time.Millisecond.Microseconds()
					q.Window = signals.ReadWindow{Range: &signals.Window{From: from, To: to, Step: tc.step}}
					return start(t.Context(), h, host(), q)
				}
				a, b := ask("a"), ask("b")
				synctest.Wait()
				for _, ch := range []<-chan queryReply{a, b} {
					got := <-ch
					require.NoError(t, got.err)
					require.Equal(t, points, got.answer.Frames[0].Rows)
				}
				require.Len(t, fake.Queries(), tc.calls)
			})
		})
	}
}

func TestSubjectTableBytesBoundTheUnionBeforeCallingTheProvider(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ids := make([]string, signals.MaxSignals)
		for i := range ids {
			ids[i] = "id" + strconv.Itoa(i)
		}
		h, fake := setup(t, ids...)
		warm(t, h)
		// The ID occurs in both the address and its key, once per signal. Each reader's table fits,
		// but sending the combined tables would already exceed the cap without a single value.
		const subjects = 40
		read := func(prefix string) <-chan queryReply {
			stem := prefix + strings.Repeat("x", 980)
			q := current(stem, ids...)
			for i := 1; i < subjects; i++ {
				name := stem + strconv.Itoa(i)
				q.Subjects = append(q.Subjects, hubtest.Subject(hubtest.Alpha, connection, "pods", name))
			}
			return start(t.Context(), h, host(), q)
		}
		a, b := read("a"), read("b")
		synctest.Wait()
		for _, ch := range []<-chan queryReply{a, b} {
			got := <-ch
			require.NoError(t, got.err)
			require.Len(t, got.answer.Frames, len(ids))
			for _, frame := range got.answer.Frames {
				require.Equal(t, subjects, frame.Rows)
			}
		}
		require.Len(t, fake.Queries(), 2, "a predictable oversize union should never be sent")
	})
}

func TestUnexpectedUnionOverflowSplitsAndIsolatesOneBadPair(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake := setup(t, "cpu")
		warm(t, h)
		one := seriesOf(t, pods("a")[0], 1)
		bad := seriesOf(t, pods("b")[0], 1)
		fake.OnQuery(func(_ context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			if len(q.Subjects) == 1 && q.Subjects[0].Subject.Reference.Address.ID == "a" {
				return respond(one), nil
			}
			return respond(slices.Repeat([]signals.Frame{bad}, signals.MaxSeriesPerSubject+1)...), nil
		})
		q := current("a", "cpu")
		q.Window = rangeAsk(q.Subjects...).Request.Window
		a := start(t.Context(), h, host(), q)
		q.Subjects = pods("b")
		b := start(t.Context(), h, host(), q)
		synctest.Wait()
		good := <-a
		require.NoError(t, good.err)
		require.Equal(t, []signals.Frame{one}, good.answer.Frames)
		require.ErrorIs(t, (<-b).err, hub.NewError(hub.ClassTooLarge))
		require.Len(t, fake.Queries(), 3, "split strictly shrinks and stops at one pair")
		require.Len(t, fake.Queries()[0].Subjects, 2)
	})
}

// A provider that cannot say which signal of a response a gap is of asks for it in parts: the parts are by signal, so
// that the reads stay few however many subjects there are.
func TestASplitBatchAsksForOneSignalAtATime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake := setup(t, "cpu", "memory")
		warm(t, h)
		fake.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			if len(q.Signals) > 1 {
				// What the SDK's transport makes of a provider's refusal of a size.
				return signals.QueryResponse{}, status.Error(codes.ResourceExhausted, "ask in parts")
			}
			return echo(ctx, q)
		})
		q := current("0", "cpu")
		for i := 1; i < 100; i++ {
			q.Subjects = append(q.Subjects, pods(strconv.Itoa(i))[0])
		}
		q.Signals = []string{"cpu", "memory"}

		reply := <-start(t.Context(), h, host(), q)

		require.NoError(t, reply.err)
		require.Len(t, fake.Queries(), 3, "the refused read, and one for each signal")
	})
}

func TestDispatchRotatesBetweenPrincipalsAndKeepsTheirFIFO(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := hubtest.NewFake()
		fake.SetCatalog(catalogOf(hubtest.Alpha, "cpu"))
		fake.OnQuery(echo)
		owner := route(hubtest.Alpha, connection)
		h := configured(t, hub.Config{Providers: hubtest.Providers{hubtest.Alpha: fake}, Policy: hubtest.Policy(nil, owner)})
		warm(t, h)
		agent := invocation.ForAgent("session").Principal()
		window := invocation.NewScope(invocation.KindWindow).Principal()
		var reads []<-chan queryReply
		for _, item := range []struct {
			who invocation.Principal
			at  int64
		}{{agent, 1}, {agent, 2}, {agent, 3}, {window, 4}, {window, 5}} {
			q := current("a", "cpu")
			q.Window.Current.At = item.at
			reads = append(reads, start(t.Context(), h, item.who, q))
			synctest.Wait()
		}
		for _, ch := range reads {
			require.NoError(t, (<-ch).err)
		}
		var order []int64
		for _, request := range fake.Queries() {
			order = append(order, request.Window.Current.At)
		}
		require.Equal(t, []int64{1, 4, 2, 5, 3}, order)
	})
}

func TestPrincipalSharesLeaveRoomForWindowAndReleaseOnCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := hubtest.NewFake()
		fake.SetCatalog(catalogOf(hubtest.Alpha, "cpu"))
		fake.OnQuery(echo)
		owner := route(hubtest.Alpha, connection)
		h := configured(t, hub.Config{Providers: hubtest.Providers{hubtest.Alpha: fake}, Policy: hubtest.Policy(nil, owner)})
		agent := invocation.ForAgent("session").Principal()
		grant := invocation.NewGrantHandle("grant-0001", owner.Plugin, owner.Connection)
		automation := invocation.ForAutomation(grant).Principal()
		window := invocation.NewScope(invocation.KindWindow).Principal()
		full := current("a", "cpu")
		for i := 1; i < signals.MaxSubjects; i++ {
			full.Subjects = append(full.Subjects, pods(strconv.Itoa(i))[0])
		}
		for i := 1; i < signals.MaxSignals; i++ {
			full.Signals = append(full.Signals, "id"+strconv.Itoa(i))
		}
		again := invocation.ForAgent(agent.Session()).Principal()
		nextRun := invocation.ForAutomation(grant).Principal()
		ordinary := host()
		for _, test := range []struct {
			principal, next invocation.Principal
			q               hub.QueryRequest
			limit           int
		}{
			{agent, again, current("a", "cpu"), hub.MaxBackgroundInterests},
			{automation, nextRun, current("a", "cpu"), hub.MaxBackgroundInterests},
			{ordinary, ordinary, current("a", "cpu"), hub.MaxPrincipalInterests},
			{agent, again, full, 1}, {automation, nextRun, full, 1}, {ordinary, ordinary, full, 2},
		} {
			ctx, cancel := context.WithCancel(t.Context())
			var pending []<-chan queryReply
			for range test.limit {
				pending = append(pending, start(ctx, h, test.principal, test.q))
			}
			synctest.Wait()
			overflow := start(ctx, h, test.next, current("extra", "cpu"))
			person := start(ctx, h, window, current("person", "cpu"))
			synctest.Wait()
			require.Len(t, overflow, 1, "the limit must reject immediately, before I/O")
			require.ErrorIs(t, (<-overflow).err, hub.NewError(hub.ClassTooLarge))
			require.Empty(t, person)
			cancel()
			require.ErrorIs(t, (<-person).err, context.Canceled)
			for _, read := range pending {
				require.ErrorIs(t, (<-read).err, context.Canceled)
			}
			_, err := h.Query(t.Context(), test.next, current("reentered", "cpu"))
			require.NoError(t, err)
			h.Retire(owner.Plugin, owner.Connection)
		}
	})
}

func TestBackgroundSessionsCannotFillAllReaderSlots(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		owner := route(hubtest.Alpha, connection)
		fake := hubtest.NewFake()
		fake.SetCatalog(catalogOf(owner.Plugin, "cpu"))
		fake.OnQuery(echo)
		h := configured(t, hub.Config{Providers: hubtest.Providers{owner.Plugin: fake}, Policy: hubtest.Policy(nil, owner)})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		for i := range hub.MaxPrincipalInterests {
			agent := invocation.ForAgent(strconv.Itoa(i)).Principal()
			start(ctx, h, agent, current("a", "cpu"))
		}
		synctest.Wait()
		other := invocation.ForAgent("extra").Principal()
		_, err := h.Query(t.Context(), other, current("b", "cpu"))
		require.ErrorIs(t, err, hub.NewError(hub.ClassTooLarge))
		window := invocation.NewScope(invocation.KindWindow).Principal()
		answer, err := h.Query(t.Context(), window, current("b", "cpu"))
		require.NoError(t, err)
		require.Equal(t, "b", answer.Frames[0].Meta.Subjects[0].Subject.Reference.Address.ID)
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

// Four pairs fit the SDK response budget exactly. Reuse one short string for all the label
// values: the SDK charges each occurrence, including those on repeated frames. Trim the last
// pair by a caller-specified amount to hit an exact cache boundary.
func pressureSeries(t *testing.T, id string, trim int) []signals.Frame {
	t.Helper()
	label := strings.Repeat("x", signals.MaxLabelValueBytes)
	var labels []signals.Label
	for i := range signals.MaxLabels {
		labels = append(labels, signals.Label{Key: "k" + strconv.Itoa(i), Value: label})
	}
	frame := seriesOf(t, pods(id)[0], 1)
	frame.Fields[1].Labels = labels
	frames := slices.Repeat([]signals.Frame{frame}, signals.MaxSeriesPerSubject)
	trim += frame.Size()*len(frames) - signals.MaxResponseBytes/4
	for i := 0; trim > 0; i++ {
		frames[i].Fields = slices.Clone(frame.Fields)
		frames[i].Fields[1].Labels = slices.Clone(labels)
		for j := range labels {
			cut := min(trim, len(label)-1)
			frames[i].Fields[1].Labels[j].Value = label[cut:]
			trim -= cut
		}
	}
	return frames
}

func cachePressure(t *testing.T) (*hub.Hub, *hubtest.Fake, func(string) hub.QueryRequest) {
	t.Helper()
	fake := hubtest.NewFake()
	fake.SetCatalog(catalogOf(hubtest.Alpha, "cpu"))
	h := configured(t, hub.Config{
		Providers: hubtest.Providers{hubtest.Alpha: fake},
		Policy:    hubtest.Policy(nil, route(hubtest.Alpha, connection)),
	})
	frames := make(map[string][]signals.Frame)
	for i := range 10 {
		name := strconv.Itoa(i)
		frames[name] = pressureSeries(t, name, 0)
	}
	extra := seriesOf(t, pods("extra")[0], 1)
	fake.OnQuery(func(_ context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
		id := request.Subjects[0].Subject.Reference.Address.ID
		if id == "extra" {
			return respond(extra), nil
		}
		return respond(frames[id]...), nil
	})
	return h, fake, func(id string) hub.QueryRequest {
		q := current(id, "cpu")
		q.Window = rangeAsk(q.Subjects...).Request.Window
		return q
	}
}

func TestCacheBytesAndAssembledResponseBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake, query := cachePressure(t)
		mustQuery(t, h, query("0"))
		charge := h.Diagnostics().CacheBytes
		require.Greater(t, charge, signals.MaxResponseBytes/4, "frame data alone omits its retained headers and key")
		entries := hub.CacheBytes / charge
		for i := 1; i < entries; i++ {
			mustQuery(t, h, query(strconv.Itoa(i)))
		}
		require.Equal(t, entries*charge, h.Diagnostics().CacheBytes)
		mustQuery(t, h, query("0")) // Make the first pair more recent than the second.
		mustQuery(t, h, query(strconv.Itoa(entries)))
		require.Equal(t, entries*charge, h.Diagnostics().CacheBytes)
		mustQuery(t, h, query("0"))
		require.Len(t, fake.Queries(), entries+1, "a hit keeps its place in the cache")
		mustQuery(t, h, query("1"))
		require.Len(t, fake.Queries(), entries+2, "one more pair evicts the least recently used")
		mustQuery(t, h, query("extra"))
		q := query("0")
		q.Subjects = pods("0", "1", "3", "4", "extra")
		answer, err := h.Query(t.Context(), host(), q)
		require.ErrorIs(t, err, hub.NewError(hub.ClassTooLarge))
		require.Empty(t, answer)
		require.Len(t, fake.Queries(), entries+3, "the response cap is independent of cache accounting")
	})
}

func TestCacheExactByteLimitReclaimsExpiredBeforeLive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake, query := cachePressure(t)
		mustQuery(t, h, query("0"))
		charge := h.Diagnostics().CacheBytes
		for i := 1; i < hub.CacheBytes/charge; i++ {
			mustQuery(t, h, query(strconv.Itoa(i)))
		}
		fake.OnQuery(echo)
		expiring := current("old", "cpu")
		expiring.Window.Current.MaxSampleAge = time.Second
		mustQuery(t, h, expiring)
		left := hub.CacheBytes - h.Diagnostics().CacheBytes
		fill := pressureSeries(t, "8", charge-left)
		fake.OnQuery(func(context.Context, signals.QueryRequest) (signals.QueryResponse, error) {
			return respond(fill...), nil
		})
		mustQuery(t, h, query("8"))
		require.Equal(t, hub.CacheBytes, h.Diagnostics().CacheBytes)
		advance(time.Second)
		fake.OnQuery(echo)
		mustQuery(t, h, current("new", "cpu"))
		require.Equal(t, hub.CacheBytes, h.Diagnostics().CacheBytes)
		count := len(fake.Queries())
		mustQuery(t, h, query("0"))
		require.Len(t, fake.Queries(), count, "the newer expired row made room for the newcomer")
		mustQuery(t, h, current("one", "cpu"))
		require.Less(t, h.Diagnostics().CacheBytes, hub.CacheBytes, "one more row evicts a live pair")
	})
}

func TestCacheBackgroundReadersShareOneHalfAndRefreshHits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f, query := cachePressure(t)
		grant := invocation.NewGrantHandle("grant-0001", hubtest.Alpha, connection)
		agent, automation := invocation.ForAgent("session").Principal(), invocation.ForAutomation(grant).Principal()
		read := func(who invocation.Principal, id string) {
			answer, err := h.Query(t.Context(), who, query(id))
			require.NoError(t, err)
			require.Empty(t, answer.NoData)
			require.LessOrEqual(t, h.Diagnostics().CacheBytes, hub.CacheBytes/2)
		}
		read(agent, "0")
		read(automation, "1")
		read(invocation.ForAgent("other").Principal(), "2")
		read(automation, "0")
		read(agent, "3")
		read(agent, "0")
		require.Len(t, f.Queries(), 4, "a hit by another principal protected the first pair")
		read(automation, "1")
		require.Len(t, f.Queries(), 5, "the background classes do not have independent allowances")
	})
}

func TestCacheBackgroundInsertCannotDisplaceAWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f, query := cachePressure(t)
		warm(t, h)
		agent := invocation.ForAgent("session").Principal()
		window := invocation.NewScope(invocation.KindWindow).Principal()
		// The first pair has both classes of waiter. The agent got there first.
		first := start(t.Context(), h, agent, query("0"))
		synctest.Wait()
		joined := start(t.Context(), h, window, query("0"))
		synctest.Wait()
		require.NoError(t, (<-first).err)
		require.NoError(t, (<-joined).err)
		entries := hub.CacheBytes / h.Diagnostics().CacheBytes
		for i := 1; i < entries; i++ {
			_, err := h.Query(t.Context(), window, query(strconv.Itoa(i)))
			require.NoError(t, err)
		}
		for range 2 {
			answer, err := h.Query(t.Context(), agent, query("9"))
			require.NoError(t, err)
			require.Empty(t, answer.NoData)
		}
		require.Len(t, f.Queries(), entries+2, "return the answer without caching it when no room is available")
		_, err := h.Query(t.Context(), window, query("0"))
		require.NoError(t, err)
		require.Len(t, f.Queries(), entries+2, "the oldest window entry is still warm")
	})
}

func TestCacheAccountsForKeyTextOutsideTheFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f := setup(t, "cpu")
		q := current("a", "cpu")
		mustQuery(t, h, q)
		initial := h.Diagnostics().CacheBytes
		h.Retire(hubtest.Alpha, connection)
		catalog := catalogOf(hubtest.Alpha, "cpu")
		catalog.Epoch = "another-generation"
		f.SetCatalog(catalog)
		mustQuery(t, h, q)
		require.Equal(t, initial+len(catalog.Epoch), h.Diagnostics().CacheBytes)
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
