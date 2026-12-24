package signals_test

import (
	"context"
	"strconv"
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

const (
	loadSessions = 50
	loadPollers  = 20
	privateRoute = "private"
)

// Half the readers share a window's allowance. The other half share the background allowance
// across 50 sessions. Each session asks for the same subjects as the window but can read only c1.
func loadCallers() func(int) invocation.Principal {
	window := invocation.NewScope(invocation.KindWindow).Principal()
	var sessions [loadSessions]invocation.Principal
	for i := range sessions {
		sessions[i] = invocation.ForAgent(strconv.Itoa(i)).Principal()
	}
	return func(i int) invocation.Principal {
		if i%2 != 0 {
			return window
		}
		return sessions[i/2%len(sessions)]
	}
}

type loadPolicy struct {
	hub.Policy
	revoked atomic.Bool
}

func (p *loadPolicy) Permits(caller invocation.Principal, key access.Key) bool {
	return (caller.Session() != "0" || !p.revoked.Load()) && p.Policy.Permits(caller, key)
}

func loadQuery(i int) hub.QueryRequest {
	id := strconv.Itoa(i / 2)
	q := current(id, "cpu")
	q.Subjects = append(q.Subjects, hubtest.Subject(hubtest.Alpha, privateRoute, "pods", id))
	return q
}

func checkLoadAnswer(t *testing.T, i int, answer hub.Answer, tick bool) {
	t.Helper()
	want := loadQuery(i).Subjects
	if i%2 == 0 || tick {
		require.Len(t, answer.NoData, 1)
		missing := answer.NoData[0]
		require.Equal(t, 1, missing.Subject)
		status := signals.StatusDenied
		if i%2 != 0 {
			status = signals.StatusFailed // The provider answered for a different subject.
		}
		require.Equal(t, status, answer.Frames[missing.Frame].Meta.Status)
		want = want[:1]
	} else {
		require.Empty(t, answer.NoData)
	}
	var got []signals.QuerySubject
	for _, frame := range answer.Frames {
		for _, entry := range frame.Meta.Subjects {
			got = append(got, signals.QuerySubject{PluginID: entry.PluginID, Subject: entry.Subject})
		}
	}
	require.ElementsMatch(t, want, got)
}

func TestHubLoadAcrossSessions(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: 512 concurrent interests with 50 sessions and 20 pollers")
	}
	synctest.Test(t, func(t *testing.T) {
		policy := &loadPolicy{Policy: hubtest.Policy(nil, route(hubtest.Alpha, connection))}
		f := hubtest.NewFake()
		f.SetCatalog(catalogOf(hubtest.Alpha, "cpu"))
		f.OnQuery(echo)
		h := configured(t, hub.Config{Providers: hubtest.Providers{hubtest.Alpha: f}, Policy: policy})
		_, err := h.Catalog(t.Context(), host(), catalogRequest(privateRoute))
		require.NoError(t, err)
		warm(t, h)
		release := f.Hold()
		defer release()
		var updates [loadPollers]<-chan hub.Answer
		var reads [hub.MaxInterests - loadPollers]<-chan queryReply
		caller := loadCallers()
		queue := func(i int) {
			if i < loadPollers {
				_, updates[i] = observe(t, h, caller(i), loadQuery(i), 0)
			} else {
				reads[i-loadPollers] = start(t.Context(), h, caller(i), loadQuery(i))
			}
		}
		for i := 1; i < hub.MaxInterests; i += 2 {
			queue(i)
		}
		synctest.Wait()
		require.Equal(t, hub.MaxPrincipalInterests, h.Diagnostics().Interests)
		_, err = h.Query(t.Context(), caller(1), loadQuery(1))
		require.ErrorIs(t, err, hub.NewError(hub.ClassTooLarge), "one window cannot consume both halves")
		for i := 0; i < hub.MaxInterests; i += 2 {
			queue(i)
		}
		synctest.Wait()
		advance(hub.CoalesceDelay + hub.DispatchInterval)
		d := h.Diagnostics()
		require.Equal(t, hub.MaxInterests, d.Interests)
		require.Equal(t, loadPollers, d.Pollers)
		require.Equal(t, 2*hub.MaxInterests, d.RequestedPairs)
		require.Equal(t, 2, d.RunningJobs)
		require.Zero(t, d.PollWorkers)
		_, err = h.Query(t.Context(), host(), loadQuery(0))
		require.ErrorIs(t, err, hub.NewError(hub.ClassTooLarge))
		_, err = h.Catalog(t.Context(), caller(0), catalogRequest(privateRoute))
		require.ErrorIs(t, err, access.ErrNotPermitted, "reach precedes even the full queue")
		policy.revoked.Store(true)
		release()
		synctest.Wait()
		for n, ch := range reads {
			i := n + loadPollers
			reply := <-ch
			if caller(i).Session() == "0" {
				require.ErrorIs(t, reply.err, access.ErrNotPermitted)
				require.Empty(t, reply.answer)
				continue
			}
			require.NoError(t, reply.err)
			checkLoadAnswer(t, i, reply.answer, false)
		}
		require.Len(t, f.Queries(), 2)
		for _, q := range f.Queries() {
			require.Len(t, q.Subjects, signals.MaxSubjects)
			require.NoError(t, q.Validate())
		}
		require.Equal(t, loadPollers-1, h.Diagnostics().Interests)
		// Both routes are now warm. The agent still gets only its own row.
		hit, err := h.Query(t.Context(), caller(2), loadQuery(2))
		require.NoError(t, err)
		checkLoadAnswer(t, 2, hit, false)
		require.Len(t, f.Queries(), 2)
		checkLoadTick(t, h, f, updates[:])
	})
}

func checkLoadTick(t *testing.T, h *hub.Hub, f *hubtest.Fake, updates []<-chan hub.Answer) {
	t.Helper()
	f.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
		if q.Connection == privateRoute {
			return respond(numeric(hubtest.Source(hubtest.Alpha), "cpu", pods("stranger"), micro(0))), nil
		}
		return echo(ctx, q)
	})
	advance(hub.PollFloor + hub.CoalesceDelay + hub.DispatchInterval)
	require.Empty(t, updates[0], "revoked during the first shared call")
	for i, ch := range updates[1:] {
		require.Len(t, ch, 2)
		checkLoadAnswer(t, i+1, <-ch, false)
		checkLoadAnswer(t, i+1, <-ch, true)
	}
	require.Len(t, f.Queries(), 4)
	h.Close()
	idle(t, h)
}

func TestHubLastInterestCancelsCoalescedCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f := setup(t, "cpu")
		warm(t, h)
		stopped := make(chan struct{})
		f.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			<-ctx.Done()
			close(stopped)
			return echo(ctx, q)
		})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		first, a := observe(t, h, host(), current("a", "cpu"), 0)
		reader := start(ctx, h, host(), current("b", "cpu"))
		last, b := observe(t, h, invocation.ForPlugin(hubtest.Alpha).Principal(), current("b", "cpu"), 0)
		synctest.Wait()
		advance(hub.CoalesceDelay)
		require.Len(t, f.Queries(), 1)
		require.ElementsMatch(t, pods("a", "b"), f.Queries()[0].Subjects)
		first.Close()
		synctest.Wait()
		require.Equal(t, 2, h.Diagnostics().RequestedPairs)
		require.Equal(t, 1, h.Diagnostics().RunningJobs)
		cancel()
		require.ErrorIs(t, (<-reader).err, context.Canceled)
		synctest.Wait()
		require.Equal(t, 1, h.Diagnostics().RequestedPairs)
		require.Equal(t, 1, h.Diagnostics().RunningJobs)
		last.Close()
		<-stopped
		idle(t, h)
		require.Empty(t, a)
		require.Empty(t, b)
		require.Zero(t, h.Diagnostics().CacheEntries)
	})
}

func TestHubSlowConnectionKeepsAdmittedFramesAtDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f := setup(t, "cpu", "memory")
		_, err := h.Catalog(t.Context(), host(), catalogRequest("slow"))
		require.NoError(t, err)
		warm(t, h)
		gate := make(chan struct{})
		f.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			if q.Connection == "slow" {
				<-gate // Even a provider ignoring cancellation cannot publish late.
				return echo(ctx, q)
			}
			source := hubtest.Source(hubtest.Alpha)
			return respond(numeric(source, "cpu", q.Subjects, time.Now().Add(10*time.Second).UnixMicro()),
				numeric(source, "memory", q.Subjects, time.Now().Add(5*time.Minute).UnixMicro())), nil
		})
		q := current("a", "cpu", "memory")
		q.Subjects = append(q.Subjects, hubtest.Subject(hubtest.Alpha, "slow", "pods", "b"))
		read := start(t.Context(), h, host(), q)
		interest, answers := observe(t, h, host(), q, 0)
		synctest.Wait()
		advance(hub.CoalesceDelay)
		received := time.Now()
		advance(hub.DispatchInterval + hub.MetricDeadline - time.Nanosecond)
		require.Empty(t, read)
		require.Empty(t, answers)
		advance(time.Nanosecond)
		reply := <-read
		require.NoError(t, reply.err)
		require.Equal(t, reply.answer, <-answers)
		require.Len(t, reply.answer.NoData, 2)
		for _, missing := range reply.answer.NoData {
			require.Equal(t, 1, missing.Subject)
			meta := reply.answer.Frames[missing.Frame].Meta
			require.Equal(t, signals.StatusFailed, meta.Status)
			require.Equal(t, hub.NewError(hub.ClassDeadline).GRPCStatus().Message(), meta.Message)
		}
		interest.Close()
		require.Equal(t, 1, h.Diagnostics().RunningJobs, "the late provider keeps one of the four slots")
		close(gate)
		idle(t, h)
		require.Equal(t, 2, h.Diagnostics().CacheEntries)
		q.Subjects = q.Subjects[:1]
		hit := mustQuery(t, h, q)
		require.Len(t, f.Queries(), 2)
		require.Equal(t, hit.Frames, reply.answer.Frames[2:])
		require.Equal(t, []int64{received.Add(10 * time.Second).UnixMicro()}, hit.Frames[0].Fields[3].Times)
		require.False(t, hit.Frames[0].Meta.Truncated.Truncated)
		require.Equal(t, []int64{received.UnixMicro()}, hit.Frames[1].Fields[3].Times)
		require.Equal(t, signals.Cut(signals.CauseClockSkew), hit.Frames[1].Meta.Truncated)
	})
}

func TestHubRangeBorrowersLoseLateTailOnRetireOrEpochChange(t *testing.T) {
	for _, fence := range []string{"retire", "epoch"} {
		t.Run(fence, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, f := ranges(t, "cpu")
				warm(t, h)
				advance(hub.CatalogTTL - 3*time.Second)
				end := time.Now().Add(2 * time.Second)
				q := ending(end, 4*time.Second, time.Second)
				f.OnQuery(func(ctx context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
					request.Window.Range.To = time.Now().UnixMicro()
					return squares(ctx, request)
				})
				require.Equal(t, 3, mustQuery(t, h, q).Frames[0].Rows)
				advance(2 * time.Second)
				late := make(chan struct{})
				f.OnQuery(func(ctx context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
					<-late
					return squares(ctx, request)
				})
				interest, updates := observe(t, h, host(), q, 0)
				var readers [hub.MaxJobs]<-chan queryReply
				for i := range readers {
					readers[i] = start(t.Context(), h, invocation.ForPlugin(hubtest.Alpha).Principal(), q)
				}
				synctest.Wait()
				advance(hub.CoalesceDelay)
				calls := f.Queries()
				require.Len(t, calls, 2)
				require.Equal(t, *ending(end, 2*time.Second, time.Second).Window.Range, wire(calls[1]),
					"reuse stops at the receipt grid point, not the original requested end")
				if fence == "retire" {
					h.Retire(hubtest.Alpha, connection)
				} else {
					advance(time.Second)
					next := rangeCatalog("cpu")
					next.Epoch = "replacement"
					f.SetCatalog(next)
				}
				f.OnQuery(squares)
				fresh := mustQuery(t, h, q)
				require.Equal(t, *q.Window.Range, wire(f.Queries()[2]), "the old range index cannot supply a prefix")
				<-interest.Done()
				for _, ch := range readers {
					require.ErrorIs(t, (<-ch).err, hub.NewError(hub.ClassUnavailable))
				}
				close(late)
				idle(t, h)
				require.Empty(t, updates)
				require.Equal(t, 1, h.Diagnostics().CacheEntries)
				require.Equal(t, fresh, mustQuery(t, h, q))
				require.Len(t, f.Queries(), 3)
			})
		})
	}
}

func TestHubCloseDrainsBlockedSinkProviderAndQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f := setup(t, "cpu")
		idle(t, h)
		entered, returned := make(chan struct{}), make(chan struct{})
		q := current("a", "cpu")
		blocked, err := h.Observe(host(), hub.ObserveRequest{QueryRequest: q}, func(ctx context.Context, _ hub.Answer) {
			close(entered)
			<-ctx.Done()
			close(returned)
		})
		require.NoError(t, err)
		<-entered
		waiting, answers := observe(t, h, host(), q, 0)
		<-answers
		f.Hold()
		running := start(t.Context(), h, host(), current("b", "cpu"))
		synctest.Wait()
		advance(hub.DispatchInterval)
		queued := discover(t.Context(), h, "new")
		synctest.Wait()
		d := h.Diagnostics()
		require.Equal(t, 1, d.RunningJobs)
		require.Equal(t, 1, d.QueuedJobs)
		require.Zero(t, d.PollWorkers)
		require.False(t, d.NextWake.IsZero())
		h.Close()
		<-blocked.Done()
		<-waiting.Done()
		<-returned
		require.ErrorIs(t, (<-running).err, hub.NewError(hub.ClassUnavailable))
		require.ErrorIs(t, (<-queued).err, hub.NewError(hub.ClassUnavailable))
		idle(t, h)
		require.Zero(t, h.Diagnostics())
		advance(hub.PendingTTL + hub.PollFloor)
		require.Len(t, f.Queries(), 2)
		require.Len(t, f.Describes(), 1)
		require.Empty(t, answers)
	})
}

func numericPage(first int, prefix string, ids []string) hub.QueryRequest {
	q := hub.QueryRequest{Signals: ids, Window: signals.ReadWindow{Current: &signals.CurrentRead{At: micro(0)}}}
	q.Subjects = make([]signals.QuerySubject, signals.MaxSubjects)
	for i := range q.Subjects {
		q.Subjects[i] = hubtest.Subject(hubtest.Alpha, connection, "pods", prefix+strconv.Itoa(first+i))
	}
	return q
}

func TestHubWindowPairShareAndCachePressure(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: fill one principal's entire 16,384-pair share and overflow the cache")
	}
	synctest.Test(t, func(t *testing.T) {
		ids := make([]string, signals.MaxSignals)
		for i := range ids {
			ids[i] = "id" + strconv.Itoa(i)
		}
		h, f := setup(t, ids...)
		warm(t, h)
		window := invocation.NewScope(invocation.KindWindow).Principal()
		const pageSize = signals.MaxSubjects * signals.MaxSignals
		var reads [hub.MaxPrincipalPairs / pageSize]<-chan queryReply
		for n := range reads {
			reads[n] = start(t.Context(), h, window, numericPage(n*signals.MaxSubjects, "", ids))
			synctest.Wait()
		}
		require.Equal(t, hub.MaxPrincipalPairs, h.Diagnostics().RequestedPairs)
		_, err := h.Query(t.Context(), window, current("outside", ids[0]))
		require.ErrorIs(t, err, hub.NewError(hub.ClassTooLarge))
		for _, ch := range reads {
			reply := <-ch
			require.NoError(t, reply.err)
			require.Empty(t, reply.answer.NoData)
		}
		d := h.Diagnostics()
		require.Less(t, d.CacheEntries, hub.CacheEntries, "the byte budget binds before the pair cap")
		require.LessOrEqual(t, d.CacheBytes, hub.CacheBytes)
		last := strconv.Itoa(len(reads)*signals.MaxSubjects - 1)
		mustQuery(t, h, current(last, ids[0]))
		require.Len(t, f.Queries(), len(reads))
		mustQuery(t, h, current("0", ids[0]))
		require.Len(t, f.Queries(), len(reads)+1)
		require.Equal(t, pods("0"), f.Queries()[len(reads)].Subjects)
	})
}

func TestHubMovingAgentReadsKeepAWindowWarm(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: read 8,192 new pairs twice while a window holds its viewport")
	}
	synctest.Test(t, func(t *testing.T) {
		ids := make([]string, signals.MaxSignals)
		for i := range ids {
			ids[i] = "id" + strconv.Itoa(i)
		}
		f := hubtest.NewFake()
		f.SetCatalog(catalogOf(hubtest.Alpha, ids...))
		f.OnQuery(echo)
		h := configured(t, hub.Config{
			Providers: hubtest.Providers{hubtest.Alpha: f},
			Policy:    hubtest.Policy(nil, route(hubtest.Alpha, connection)),
		})
		view := numericPage(0, "", ids[:2])
		window := invocation.NewScope(invocation.KindWindow).Principal()
		answer, err := h.Query(t.Context(), window, view)
		require.NoError(t, err)
		require.Empty(t, answer.NoData)
		before := h.Diagnostics()
		page := numericPage(0, "", ids)
		agent := invocation.ForAgent("moving").Principal()
		for i := range 2 {
			page.Window.Current.At--
			got, readErr := h.Query(t.Context(), agent, page)
			require.NoError(t, readErr)
			require.Empty(t, got.NoData)
			d := h.Diagnostics()
			require.LessOrEqual(t, d.CacheBytes, before.CacheBytes+hub.CacheBytes/2)
			require.LessOrEqual(t, d.CacheEntries, before.CacheEntries+hub.CacheEntries/2)
			hit, hitErr := h.Query(t.Context(), window, view)
			require.NoError(t, hitErr)
			require.Equal(t, answer, hit)
			require.Len(t, f.Queries(), i+2, "no viewport refetch")
		}
	})
}
