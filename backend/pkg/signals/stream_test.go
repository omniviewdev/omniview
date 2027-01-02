package signals_test

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

const (
	logsSignal   = "app.logs"
	eventsSignal = "app.events"
)

func streamed(plugin, id string, kind signals.Kind) signals.Descriptor {
	return signals.Descriptor{
		ID: id, Kind: kind, Source: hubtest.Source(plugin), Stream: true,
		Applies: signals.Applies{Targets: []signals.Target{{Provider: hubtest.Alpha, Type: "*"}}},
	}
}

func streamer(plugin string) *hubtest.StreamFake {
	fake := hubtest.NewStreamFake()
	fake.SetCatalog(signals.Catalog{Descriptors: []signals.Descriptor{
		streamed(plugin, logsSignal, signals.KindLogs), streamed(plugin, eventsSignal, signals.KindEvents),
	}})
	return fake
}

// rules is a policy whose answers a test changes: it refuses a connection to a caller, and runs a hook for every question, after its answer is decided.
type rules struct {
	mu      sync.Mutex
	refused map[invocation.Principal]map[access.Key]bool
	asked   func()
}

func (r *rules) Permits(caller invocation.Principal, key access.Key) bool {
	r.mu.Lock()
	asked, refused := r.asked, r.refused[caller][key]
	r.mu.Unlock()
	if asked != nil {
		asked()
	}
	return !refused
}

func (r *rules) onAsk(hook func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.asked = hook
}

func (r *rules) refuse(caller invocation.Principal, key access.Key) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.refused == nil {
		r.refused = make(map[invocation.Principal]map[access.Key]bool)
	}
	if r.refused[caller] == nil {
		r.refused[caller] = make(map[access.Key]bool)
	}
	r.refused[caller][key] = true
}

// recorder is a sink that keeps what it was given, in order.
type recorder struct {
	mu      sync.Mutex
	got     []string
	frames  []signals.Frame
	reports []signals.SessionEvent
	ends    []hub.EndCause
	onFrame func()
}

func (r *recorder) Frame(frame signals.Frame) {
	r.mu.Lock()
	r.frames = append(r.frames, frame)
	r.got = append(r.got, "frame")
	hook := r.onFrame
	r.mu.Unlock()
	if hook != nil {
		hook()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.got = append(r.got, "taken")
}

func (r *recorder) Report(event signals.SessionEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reports = append(r.reports, event)
	r.got = append(r.got, "report")
}

func (r *recorder) End(cause hub.EndCause) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ends = append(r.ends, cause)
	r.got = append(r.got, "end")
}

func (r *recorder) ended() []hub.EndCause {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]hub.EndCause(nil), r.ends...)
}

func (r *recorder) taken() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.frames)
}

func window() invocation.Principal { return invocation.NewScope(invocation.KindWindow).Principal() }

func thing(connectionID string) signals.QuerySubject {
	return hubtest.Subject(hubtest.Alpha, connectionID, "things", "a")
}

func liveLogs(connectionID string) hub.LiveRequest {
	return hub.LiveRequest{Origin: thing(connectionID), Signal: logsSignal, Selection: signals.DefaultSelection(), Follow: true}
}

// live is one hub with the streaming provider of alpha, and the rules it asks.
type live struct {
	hub    *hub.Hub
	alpha  *hubtest.StreamFake
	policy *rules
}

func newLive(t *testing.T) live {
	t.Helper()
	out := live{alpha: streamer(hubtest.Alpha), policy: &rules{}}
	out.hub = configured(t, hub.Config{Providers: hubtest.Providers{hubtest.Alpha: out.alpha}, Policy: out.policy})
	return out
}

// open opens a logs session and returns it with its sink and the provider's side of it.
func (l live) open(t *testing.T, who invocation.Principal, connectionID string) (*hub.Live, *recorder, *hubtest.Session) {
	t.Helper()
	sink := &recorder{}
	session, err := l.hub.Open(t.Context(), who, liveLogs(connectionID), sink)
	require.NoError(t, err)
	opened := l.alpha.Sessions()
	return session, sink, opened[len(opened)-1]
}

// send sends the next logs frame of the session, about the thing of the connection the provider was asked on.
func send(t *testing.T, s *hubtest.Session, bodies ...string) error {
	t.Helper()
	at := s.Sink.Next()
	return s.Sink.Send(t.Context(), hubtest.LogsFrame(
		hubtest.Source(hubtest.Alpha), at, s.Request.Origin, "source-"+strconv.FormatUint(at.Seq, 10), bodies...))
}

func report(t *testing.T, s *hubtest.Session, event signals.SessionEvent) error {
	t.Helper()
	return s.Sink.Report(t.Context(), event)
}

func endedBy(cause signals.EndCause) signals.SessionEvent {
	return signals.SessionEvent{Kind: signals.SessionEnded, Cause: cause, Message: "the provider's words"}
}

func TestTheOpenLogsAreThoseOfWindowsThatHaveNotEnded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t)
		require.Empty(t, l.hub.OpenLogs())
		closed, _, _ := l.open(t, window(), connection)
		_, _, ended := l.open(t, window(), connection)
		_, err := l.hub.Open(t.Context(), window(), liveLogs(connection), &recorder{})
		require.NoError(t, err)
		// Events, and a log that the host itself reads, are nobody's view.
		events := liveLogs(connection)
		events.Signal = eventsSignal
		_, err = l.hub.Open(t.Context(), window(), events, &recorder{})
		require.NoError(t, err)
		_, err = l.hub.Open(t.Context(), invocation.NewScope(invocation.KindHost).Principal(), liveLogs(connection), &recorder{})
		require.NoError(t, err)
		require.Equal(t, []string{"a", "a", "a"}, l.hub.OpenLogs())

		closed.Close()
		require.NoError(t, report(t, ended, endedBy(signals.EndCompleted)))
		require.Equal(t, []string{"a"}, l.hub.OpenLogs())
	})
}

func TestALiveSessionPassesFramesAndReportsInOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t)
		session, sink, at := l.open(t, window(), connection)
		require.Equal(t, connection, at.Request.Connection)
		require.Equal(t, []string{logsSignal}, at.Request.Signals)
		require.Equal(t, signals.DefaultSelection(), at.Request.Selection)
		require.True(t, at.Request.Follow)
		require.Equal(t, signals.Stream{Seq: 1}, at.Sink.Next())

		require.NoError(t, send(t, at, "one"))
		require.Equal(t, signals.Stream{Seq: 2, FirstSubject: 1, FirstSource: 1}, at.Sink.Next())
		require.NoError(t, report(t, at, signals.SessionEvent{Kind: signals.SessionCaughtUp, SourceID: "source-1"}))
		require.NoError(t, send(t, at, "two"))
		require.NoError(t, report(t, at, signals.SessionEvent{Kind: signals.SessionReady}))

		require.Equal(t, []string{"frame", "taken", "report", "frame", "taken", "report"}, sink.got)
		require.Equal(t, "two", string(sink.frames[1].Fields[1].Bytes(0)))
		require.Equal(t, 1, l.hub.Diagnostics().LiveSessions)
		session.Close()
		synctest.Wait()
		require.Zero(t, l.hub.Diagnostics().LiveSessions)
	})
}

// heldSink is a sink whose end does not return until it is let go.
type heldSink struct {
	*recorder
	free chan struct{}
}

func (s heldSink) End(cause hub.EndCause) {
	<-s.free
	s.recorder.End(cause)
}

func TestCloseWaitsForASinkThatIsToldOffTheCallersLock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t)
		sink := heldSink{recorder: &recorder{}, free: make(chan struct{})}
		_, err := l.hub.Open(t.Context(), window(), liveLogs(connection), sink)
		require.NoError(t, err)

		l.hub.RetireOffLock(hubtest.Alpha, connection)
		closed := make(chan struct{})
		go func() {
			defer close(closed)
			l.hub.Close()
		}()
		synctest.Wait()
		select {
		case <-closed:
			t.Error("the hub closed while a sink was still to be told")
		default:
		}
		close(sink.free)
		<-closed
		require.Equal(t, []hub.EndCause{hub.EndReconfigured}, sink.ended())
	})
}

// orderSink notes, under its name, the order in which the sinks of several sessions are told that they ended.
type orderSink struct {
	*recorder
	name  string
	order *endOrder
}

type endOrder struct {
	mu    sync.Mutex
	names []string
}

func (t *endOrder) all() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]string(nil), t.names...)
}

func (s orderSink) End(cause hub.EndCause) {
	s.order.mu.Lock()
	s.order.names = append(s.order.names, s.name)
	s.order.mu.Unlock()
	s.recorder.End(cause)
}

// busyThenRetired opens two sessions, holds the first inside its permission check with a frame of its provider, and retires the first and then the second off the lock.
// It answers what is noted of their ends, and what lets the first go and waits for its delivery to return.
func busyThenRetired(t *testing.T, l live) (*endOrder, func()) {
	t.Helper()
	const other = "other"
	order := &endOrder{mu: sync.Mutex{}, names: nil}
	open := func(name, connectionID string) *hubtest.Session {
		_, err := l.hub.Open(t.Context(), window(), liveLogs(connectionID), orderSink{recorder: &recorder{}, name: name, order: order})
		require.NoError(t, err)
		opened := l.alpha.Sessions()
		return opened[len(opened)-1]
	}
	first := open("first", connection)
	open("second", other)
	gate := make(chan struct{})
	var once sync.Once
	l.policy.onAsk(func() { once.Do(func() { <-gate }) })
	sent := make(chan struct{})
	at := first.Sink.Next()
	frame := hubtest.LogsFrame(hubtest.Source(hubtest.Alpha), at, first.Request.Origin, "source-1", "held")
	go func() {
		defer close(sent)
		assert.ErrorIs(t, first.Sink.Send(t.Context(), frame), signals.ErrSessionEnded)
	}()
	synctest.Wait()
	l.hub.RetireOffLock(hubtest.Alpha, connection)
	l.hub.RetireOffLock(hubtest.Alpha, other)
	synctest.Wait()
	return order, sync.OnceFunc(func() {
		close(gate)
		<-sent
	})
}

func closingHub(h *hub.Hub) <-chan struct{} {
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		h.Close()
	}()
	synctest.Wait()
	return closed
}

func TestABusySessionKeepsItsPlaceAmongTheEndsToldOffTheLock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t)
		order, release := busyThenRetired(t, l)
		defer release()
		assert.Empty(t, order.all(), "the second is not told before the first")
		closed := closingHub(l.hub)
		select {
		case <-closed:
			t.Error("the hub closed while an end was still to be told")
		default:
		}
		release()
		<-closed
		assert.Equal(t, []string{"first", "second"}, order.all())
	})
}

func TestNoEndIsToldOnceCloseHasGivenItUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t)
		order, release := busyThenRetired(t, l)
		defer release()
		started := time.Now()
		<-closingHub(l.hub)
		assert.Equal(t, hub.DrainTimeout, time.Since(started))
		before := order.all()
		release()
		synctest.Wait()
		assert.Equal(t, before, order.all(), "an end is told after Close returned")
	})
}

func TestAnEndThatNeverReturnsHoldsCloseNoLongerThanTheDrain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t)
		stuck := heldSink{recorder: &recorder{}, free: make(chan struct{})}
		_, err := l.hub.Open(t.Context(), window(), liveLogs(connection), stuck)
		require.NoError(t, err)
		_, after, _ := l.open(t, window(), "other")
		l.hub.RetireOffLock(hubtest.Alpha, connection)
		synctest.Wait()
		l.hub.RetireOffLock(hubtest.Alpha, "other")

		started := time.Now()
		closed := closingHub(l.hub)
		time.Sleep(hub.DrainTimeout)
		synctest.Wait()
		select {
		case <-closed:
			assert.Equal(t, hub.DrainTimeout, time.Since(started))
		default:
			t.Error("Close waits for an end that does not return")
		}
		close(stuck.free)
		<-closed
		synctest.Wait()
		assert.Empty(t, after.ended(), "what waited behind it is given up with it")
	})
}

func TestTheProvidersEndIsSaidInTheHostsCauses(t *testing.T) {
	for from, want := range map[signals.EndCause]hub.EndCause{
		signals.EndCompleted:      hub.EndCompleted,
		signals.EndClosed:         hub.EndClosed,
		signals.EndFailed:         hub.EndFailed,
		signals.EndCauseUnknown:   hub.EndFailed,
		signals.EndPluginStopped:  hub.EndRestarted,
		signals.EndConnectionLost: hub.EndRestarted,
	} {
		t.Run(string(from), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newLive(t)
				_, sink, at := l.open(t, window(), connection)
				require.NoError(t, send(t, at, "one"))

				err := report(t, at, endedBy(from))
				// A cause that the SDK does not know is a report that breaks its contract, and is refused as one.
				require.Equal(t, from == signals.EndCauseUnknown, errors.Is(err, signals.ErrSessionEnded), "%v", err)
				synctest.Wait()

				require.Equal(t, []hub.EndCause{want}, sink.ended())
				require.Empty(t, sink.reports, "the end of the provider, and its words, are not passed on")
				require.ErrorIs(t, send(t, at, "after"), signals.ErrSessionEnded)
				require.ErrorIs(t, report(t, at, signals.SessionEvent{Kind: signals.SessionReady}), signals.ErrSessionEnded)
				require.Equal(t, 1, sink.taken())
				require.Equal(t, 1, at.Closes())
				require.Error(t, at.Context.Err(), "the context of the session ends with it")

				l.hub.Retire(hubtest.Alpha, "")
				require.Len(t, sink.ended(), 1, "a session that ended is not ended again")
				require.Zero(t, l.hub.Diagnostics().LiveSessions)
			})
		})
	}
}

// A plugin that stops may take its connections with it before it says that its sessions ended. The end carries no data, so it is not held to the rules.
func TestAProvidersEndIsSaidAsItIsAlsoWhenTheRuleIsGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t)
		who := window()
		_, sink, at := l.open(t, who, connection)
		l.policy.refuse(who, route(hubtest.Alpha, connection))

		require.NoError(t, report(t, at, endedBy(signals.EndConnectionLost)))

		require.Equal(t, []hub.EndCause{hub.EndRestarted}, sink.ended())
	})
}

func TestASessionThatEndsWhileItIsOpenedIsReturnedEnded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t)
		l.alpha.OnOpen(func(_ context.Context, s *hubtest.Session) error {
			if err := send(t, s, "all of it"); err != nil {
				return err
			}
			return report(t, s, endedBy(signals.EndCompleted))
		})

		who := window()
		session, sink, at := l.open(t, who, connection)
		synctest.Wait()

		require.Equal(t, []string{"frame", "taken", "end"}, sink.got)
		require.Equal(t, 1, at.Closes())
		_, err := session.Update(t.Context(), who, signals.DefaultSelection())
		require.ErrorIs(t, err, hub.NewError(hub.ClassNotFound))
	})
}

// A provider that ends its session while it opens does not answer for what the host did meanwhile.
func TestAProvidersEndDoesNotHideWhatTheHostDidDuringTheOpen(t *testing.T) {
	for name, c := range map[string]struct {
		host func(*live, invocation.Principal)
		want hub.Class
	}{
		"the plugin is retired": {func(l *live, _ invocation.Principal) { l.hub.Retire(hubtest.Alpha, "") }, hub.ClassUnavailable},
		"the rule changed": {
			func(l *live, who invocation.Principal) { l.policy.refuse(who, route(hubtest.Alpha, connection)) }, hub.ClassDenied,
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l, who := newLive(t), window()
				l.alpha.OnOpen(func(_ context.Context, s *hubtest.Session) error {
					err := report(t, s, endedBy(signals.EndCompleted))
					c.host(&l, who)
					return err
				})

				session, err := l.hub.Open(t.Context(), who, liveLogs(connection), &recorder{})

				require.ErrorIs(t, err, hub.NewError(c.want))
				require.Nil(t, session)
				synctest.Wait()
				require.Equal(t, 1, l.alpha.Sessions()[0].Closes())
				require.Zero(t, l.hub.Diagnostics().LiveSessions)
			})
		})
	}
}

// The context of the open is the session's: the caller that gives it up ends the session and the plugin's stream, as Close does.
func TestTheCallersCancellationEndsTheSessionAndThePluginStream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t)
		ctx, cancel := context.WithCancel(t.Context())
		sink, who := &recorder{}, window()
		session, err := l.hub.Open(ctx, who, liveLogs(connection), sink)
		require.NoError(t, err)
		at := l.alpha.Sessions()[0]

		cancel()
		synctest.Wait()

		require.Error(t, at.Context.Err())
		require.Equal(t, 1, at.Closes())
		require.ErrorIs(t, send(t, at, "after"), signals.ErrSessionEnded)
		require.Empty(t, sink.got, "a holder that gives the session up is told nothing")
		_, err = session.ListSources(t.Context(), who, signals.SourcesRequest{})
		require.ErrorIs(t, err, signals.ErrSessionEnded)
		require.Zero(t, l.hub.Diagnostics().LiveSessions)
	})
}

// A rule that changes while a frame is being admitted keeps the frame from the sink: the rules are asked again when it is about to be handed over.
func TestARuleThatChangesWhileAFrameIsAdmittedKeepsItBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l, who := newLive(t), window()
		_, sink, at := l.open(t, who, connection)
		l.policy.onAsk(func() { l.policy.refuse(who, route(hubtest.Alpha, connection)) })

		require.ErrorIs(t, send(t, at, "a"), signals.ErrSessionEnded)

		require.Zero(t, sink.taken())
		require.Equal(t, []hub.EndCause{hub.EndDenied}, sink.ended())
	})
}

// ownedStream is a streaming provider that owns the stream of its sessions, as the SDK's client does. The stream is every session's of the plugin.
type ownedStream struct {
	*hubtest.StreamFake
	closed *atomic.Bool
}

func (o ownedStream) Close(context.Context) error {
	o.closed.Store(true)
	return nil
}

// holds scripts a close that does not let go until the channel is closed, or its time is out.
func holds(letGo <-chan struct{}) func(context.Context) error {
	return func(ctx context.Context) error {
		select {
		case <-letGo:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// One session that hangs takes nothing from the plugin's others: the stream is theirs too.
func TestACloseThatRunsOutOfTimeKeepsThePlaceAndLeavesTheTransport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		owner := ownedStream{StreamFake: streamer(hubtest.Alpha), closed: new(atomic.Bool)}
		h := configured(t, hub.Config{Providers: hubtest.Providers{hubtest.Alpha: owner}, Policy: &rules{}})
		hung, err := h.Open(t.Context(), window(), liveLogs(connection), &recorder{})
		require.NoError(t, err)
		other := &recorder{}
		_, err = h.Open(t.Context(), window(), liveLogs(connection), other)
		require.NoError(t, err)
		letGo := make(chan struct{})
		at := owner.Sessions()[0]
		at.OnClose = holds(letGo)

		hung.Close()
		advance(hub.CloseDeadline)

		require.False(t, owner.closed.Load(), "the stream of the plugin is not the hung session's to end")
		require.Empty(t, other.ended())
		require.NoError(t, send(t, owner.Sessions()[1], "still streaming"))
		require.Equal(t, 2, h.Diagnostics().LiveSessions)
		require.Equal(t, 2, at.Closes(), "one more close waits, with no time of its own")
		advance(time.Hour)
		require.Equal(t, 2, at.Closes())
		require.Equal(t, 2, h.Diagnostics().LiveSessions)

		close(letGo)
		synctest.Wait()

		require.Equal(t, 1, h.Diagnostics().LiveSessions)
		h.Close()
	})
}

func TestASessionThatNeverLetsGoKeepsItsPlaceUntilItDoes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l, who := newLive(t), window()
		letGo := make(chan struct{})
		var sessions []*hub.Live
		for range hub.MaxPrincipalLiveSessions {
			session, _, at := l.open(t, who, connection)
			at.OnClose = holds(letGo)
			sessions = append(sessions, session)
		}
		for _, session := range sessions {
			session.Close()
		}
		advance(hub.CloseDeadline)

		_, err := l.hub.Open(t.Context(), who, liveLogs(connection), &recorder{})
		require.ErrorIs(t, err, hub.NewError(hub.ClassTooLarge), "the places are taken while the provider holds them")

		close(letGo) // The plugin stops and its client is closed, which ends every session of its stream.
		synctest.Wait()

		require.Zero(t, l.hub.Diagnostics().LiveSessions)
		l.hub.Close()
	})
}

// No goroutine of the hub outlives its close, also one that waits for a provider that never lets go.
func TestTheHubsCloseJoinsTheWaitForASessionThatNeverLetsGo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l, who := newLive(t), window()
		var waiting atomic.Int32
		never := func(ctx context.Context) error {
			waiting.Add(1)
			defer waiting.Add(-1)
			return holds(nil)(ctx)
		}
		long, _, first := l.open(t, who, connection)
		first.OnClose = never
		_, _, second := l.open(t, who, connection)
		second.OnClose = never
		long.Close()
		advance(time.Hour)
		require.Equal(t, int32(1), waiting.Load())
		started := time.Now()

		l.hub.Close() // It closes the second, and gives it its time.

		require.Equal(t, hub.CloseDeadline, time.Since(started))
		require.Zero(t, waiting.Load(), "the hub waits for no close after its own")
		require.Zero(t, l.hub.Diagnostics().LiveSessions, "a closed hub keeps no session, and with it no sink")
	})
}

// A holder that gives up cancels what the provider is asked under, so a provider that honours it lets go at once. One that does not keeps the place until it has returned,
// and what it returns is closed.
func TestAnOpenThatIsGivenUpCancelsTheProvider(t *testing.T) {
	for name, c := range map[string]struct {
		give func(context.CancelFunc, *hub.Hub)
		want error
		took time.Duration
	}{
		"the caller cancels": {func(cancel context.CancelFunc, _ *hub.Hub) { cancel() }, context.Canceled, 0},
		"its time is out": {
			func(context.CancelFunc, *hub.Hub) { advance(hub.OpenDeadline) }, hub.NewError(hub.ClassDeadline), hub.OpenDeadline,
		},
		"the plugin retires": {
			func(_ context.CancelFunc, h *hub.Hub) { h.Retire(hubtest.Alpha, "") }, hub.NewError(hub.ClassUnavailable), 0,
		},
	} {
		for provider, honours := range map[string]bool{"a provider that honours it": true, "a provider that does not": false} {
			t.Run(name+", "+provider, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					l := newLive(t)
					warm(t, l.hub)
					reply := make(chan struct{})
					l.alpha.OnOpen(func(ctx context.Context, s *hubtest.Session) error {
						if honours {
							<-ctx.Done()
							return ctx.Err()
						}
						<-reply
						frame := hubtest.LogsFrame(hubtest.Source(hubtest.Alpha), s.Sink.Next(), s.Request.Origin, "s", "late")
						assert.ErrorIs(t, s.Sink.Send(context.Background(), frame), signals.ErrSessionEnded)
						return nil
					})
					ctx, cancel := context.WithCancel(t.Context())
					defer cancel()
					sink, answer := &recorder{}, make(chan error, 1)
					started := time.Now()
					go func() {
						_, err := l.hub.Open(ctx, window(), liveLogs(connection), sink)
						answer <- err
					}()
					synctest.Wait()

					c.give(cancel, l.hub)

					require.ErrorIs(t, <-answer, c.want)
					require.Equal(t, c.took, time.Since(started))
					synctest.Wait()
					require.Error(t, l.alpha.Sessions()[0].Context.Err(), "the provider is told")
					if !honours {
						advance(time.Hour)
						require.Equal(t, 1, l.hub.Diagnostics().LiveSessions, "the provider still holds the place")
						close(reply)
						synctest.Wait()
						require.Equal(t, 1, l.alpha.Sessions()[0].Closes(), "what comes late is closed at once")
					}
					require.Zero(t, l.hub.Diagnostics().LiveSessions)
					require.Empty(t, sink.got)
				})
			})
		}
	}
}

func TestARetiredPluginEndsItsSessionsAsRestarted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		alpha, beta := streamer(hubtest.Alpha), streamer(hubtest.Beta)
		h := configured(t, hub.Config{Providers: hubtest.Providers{hubtest.Alpha: alpha, hubtest.Beta: beta}, Policy: &rules{}})
		first, second, theirs := &recorder{}, &recorder{}, &recorder{}
		_, err := h.Open(t.Context(), window(), liveLogs("c1"), first)
		require.NoError(t, err)
		_, err = h.Open(t.Context(), host(), liveLogs("c2"), second)
		require.NoError(t, err)
		other := liveLogs("c1")
		other.Origin = hubtest.Subject(hubtest.Beta, "c1", "things", "a")
		beta.SetCatalog(signals.Catalog{Descriptors: []signals.Descriptor{{
			ID: logsSignal, Kind: signals.KindLogs, Source: hubtest.Source(hubtest.Beta), Stream: true,
			Applies: signals.Applies{Targets: []signals.Target{{Provider: hubtest.Beta, Type: "*"}}},
		}}})
		_, err = h.Open(t.Context(), window(), other, theirs)
		require.NoError(t, err)

		h.Retire(hubtest.Alpha, "")

		require.Equal(t, []hub.EndCause{hub.EndRestarted}, first.ended(), "the sink is told at once")
		require.Equal(t, []hub.EndCause{hub.EndRestarted}, second.ended())
		require.Empty(t, theirs.ended())
		synctest.Wait()
		for _, s := range alpha.Sessions() {
			require.Equal(t, 1, s.Closes())
			require.ErrorIs(t, send(t, s, "late"), signals.ErrSessionEnded)
		}
		require.Zero(t, first.taken())
		require.Zero(t, beta.Sessions()[0].Closes())
		require.Equal(t, 1, h.Diagnostics().LiveSessions)
		h.Close()
		require.Equal(t, []hub.EndCause{hub.EndClosed}, theirs.ended())
		require.Equal(t, 1, beta.Sessions()[0].Closes())
		require.Zero(t, h.Diagnostics().LiveSessions)
	})
}

func TestARetiredConnectionEndsOnlyItsSessionsAsReconfigured(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t)
		_, gone, _ := l.open(t, window(), "c1")
		_, kept, at := l.open(t, window(), "c2")

		l.hub.Retire(hubtest.Alpha, "c1")

		require.Equal(t, []hub.EndCause{hub.EndReconfigured}, gone.ended())
		require.Empty(t, kept.ended())
		require.NoError(t, send(t, at, "still here"))
		require.Equal(t, 1, kept.taken())
		l.hub.Close()
	})
}

// An extra source of a connection serves the session from its own connection, and what it says of the subject is given back the origin's route.
func TestAnExtraSourceIsAskedOnItsOwnConnectionAndAnsweredOnTheOrigins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		alpha, beta := streamer(hubtest.Alpha), streamer(hubtest.Beta)
		alpha.SetCatalog(signals.Catalog{})
		extra := route(hubtest.Beta, "store")
		h := configured(t, hub.Config{
			Providers: hubtest.Providers{hubtest.Alpha: alpha, hubtest.Beta: beta}, Policy: &rules{},
			Sources: func(access.Key) []access.Key { return []access.Key{extra} },
		})
		sink := &recorder{}
		_, err := h.Open(t.Context(), window(), liveLogs("c1"), sink)
		require.NoError(t, err)
		require.Empty(t, alpha.Sessions())
		at := beta.Sessions()[0]
		require.Equal(t, "store", at.Request.Connection)
		require.Equal(t, "store", at.Request.Origin.Subject.Route.Connection)
		require.Equal(t, hubtest.Alpha, at.Request.Origin.PluginID)

		frame := hubtest.LogsFrame(hubtest.Source(hubtest.Beta), at.Sink.Next(), at.Request.Origin, "s", "line")
		require.NoError(t, at.Sink.Send(t.Context(), frame))

		require.Equal(t, "c1", sink.frames[0].Meta.Subjects[0].Subject.Route.Connection)
		require.Equal(t, "store", frame.Meta.Subjects[0].Subject.Route.Connection, "the provider's frame is not changed")

		h.Retire(hubtest.Beta, "store")
		require.Equal(t, []hub.EndCause{hub.EndReconfigured}, sink.ended())
	})
}

func TestACallerWhoseRuleChangedGetsNoFurtherFrame(t *testing.T) {
	for name, next := range map[string]func(t *testing.T, s *hub.Live, who invocation.Principal, at *hubtest.Session){
		"a frame": func(t *testing.T, _ *hub.Live, _ invocation.Principal, at *hubtest.Session) {
			require.ErrorIs(t, send(t, at, "after"), signals.ErrSessionEnded)
		},
		"a report": func(t *testing.T, _ *hub.Live, _ invocation.Principal, at *hubtest.Session) {
			require.ErrorIs(t, report(t, at, signals.SessionEvent{Kind: signals.SessionReady}), signals.ErrSessionEnded)
		},
		"an update": func(t *testing.T, s *hub.Live, who invocation.Principal, at *hubtest.Session) {
			at.OnUpdate = func(context.Context, signals.Selection) (signals.SelectionResult, error) {
				t.Error("a refused caller reaches no provider")
				return signals.SelectionResult{}, nil
			}
			_, err := s.Update(t.Context(), who, signals.DefaultSelection())
			require.ErrorIs(t, err, hub.NewError(hub.ClassDenied))
		},
		"a page of sources": func(t *testing.T, s *hub.Live, who invocation.Principal, _ *hubtest.Session) {
			_, err := s.ListSources(t.Context(), who, signals.SourcesRequest{})
			require.ErrorIs(t, err, hub.NewError(hub.ClassDenied))
		},
		"a page of values": func(t *testing.T, s *hub.Live, who invocation.Principal, _ *hubtest.Session) {
			_, err := s.ListFacetValues(t.Context(), who, signals.FacetValuesRequest{Key: "zone"})
			require.ErrorIs(t, err, hub.NewError(hub.ClassDenied))
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newLive(t)
				who := window()
				session, sink, at := l.open(t, who, connection)
				require.NoError(t, send(t, at, "before"))

				l.policy.refuse(who, route(hubtest.Alpha, connection))
				next(t, session, who, at)

				require.Equal(t, []hub.EndCause{hub.EndDenied}, sink.ended())
				require.Equal(t, 1, sink.taken())
				require.Empty(t, sink.reports)
				synctest.Wait()
				require.Equal(t, 1, at.Closes())
			})
		})
	}
}

// A rule that changes while the provider answers keeps the answer from the caller.
func TestAPageIsNotHandedToACallerRefusedWhileItWasRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t)
		who := window()
		session, sink, at := l.open(t, who, connection)
		at.OnListSources = func(context.Context, signals.SourcesRequest) (signals.SourcePage, error) {
			l.policy.refuse(who, route(hubtest.Alpha, connection))
			return signals.SourcePage{Sources: []signals.SourceInfo{{ID: "s", State: signals.StateStreaming}}}, nil
		}

		page, err := session.ListSources(t.Context(), who, signals.SourcesRequest{})

		require.ErrorIs(t, err, hub.NewError(hub.ClassDenied))
		require.Empty(t, page.Sources)
		require.Equal(t, []hub.EndCause{hub.EndDenied}, sink.ended())
	})
}

// The connection of the provider is asked too, and not only the origin's.
func TestLosingTheProvidersConnectionEndsTheSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		alpha, beta := streamer(hubtest.Alpha), streamer(hubtest.Beta)
		alpha.SetCatalog(signals.Catalog{})
		policy := &rules{}
		h := configured(t, hub.Config{
			Providers: hubtest.Providers{hubtest.Alpha: alpha, hubtest.Beta: beta}, Policy: policy,
			Sources: func(access.Key) []access.Key { return []access.Key{route(hubtest.Beta, "store")} },
		})
		sink, who := &recorder{}, window()
		_, err := h.Open(t.Context(), who, liveLogs("c1"), sink)
		require.NoError(t, err)
		at := beta.Sessions()[0]

		policy.refuse(who, route(hubtest.Beta, "store"))
		frame := hubtest.LogsFrame(hubtest.Source(hubtest.Beta), at.Sink.Next(), at.Request.Origin, "s", "line")

		require.ErrorIs(t, at.Sink.Send(t.Context(), frame), signals.ErrSessionEnded)
		require.Equal(t, []hub.EndCause{hub.EndDenied}, sink.ended())
		require.Zero(t, sink.taken())
	})
}

func TestOneRefusalEndsOneSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t)
		refused, allowed := window(), window()
		_, gone, first := l.open(t, refused, connection)
		session, kept, second := l.open(t, allowed, connection)

		l.policy.refuse(refused, route(hubtest.Alpha, connection))
		require.ErrorIs(t, send(t, first, "a"), signals.ErrSessionEnded)
		require.NoError(t, send(t, second, "b"))
		_, err := session.ListSources(t.Context(), allowed, signals.SourcesRequest{})
		require.NoError(t, err)

		require.Equal(t, []hub.EndCause{hub.EndDenied}, gone.ended())
		require.Empty(t, kept.ended())
		require.Equal(t, 1, kept.taken())
		session.Close()
	})
}

func TestACallerOnlyTouchesItsOwnSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t)
		who, stranger := window(), window()
		session, sink, at := l.open(t, who, connection)
		at.OnUpdate = func(context.Context, signals.Selection) (signals.SelectionResult, error) {
			t.Error("another caller reaches no provider")
			return signals.SelectionResult{}, nil
		}

		_, updateErr := session.Update(t.Context(), stranger, signals.DefaultSelection())
		_, sourcesErr := session.ListSources(t.Context(), stranger, signals.SourcesRequest{})
		_, valuesErr := session.ListFacetValues(t.Context(), stranger, signals.FacetValuesRequest{Key: "zone"})

		for _, err := range []error{updateErr, sourcesErr, valuesErr} {
			require.ErrorIs(t, err, hub.NewError(hub.ClassNotFound))
		}
		require.Empty(t, sink.ended(), "a refusal is of the caller that was refused")
		require.NoError(t, send(t, at, "a"))
		session.Close()
	})
}

// Every port is asked with no lock held: each of them here calls back into the hub, which would not return otherwise.
func TestNoPortIsCalledUnderTheLock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		alpha, beta := streamer(hubtest.Alpha), streamer(hubtest.Beta)
		policy := &rules{}
		var h *hub.Hub
		back := func() {
			h.Diagnostics()
			h.Retire("gamma", "")
		}
		policy.asked = back
		h = configured(t, hub.Config{
			Providers: providersFunc(func(plugin string) (signals.Provider, bool) {
				back()
				p, ok := hubtest.Providers{hubtest.Alpha: alpha, hubtest.Beta: beta}[plugin]
				return p, ok
			}),
			Policy: policy,
			Sources: func(access.Key) []access.Key {
				back()
				return []access.Key{route(hubtest.Beta, "store")}
			},
			Preferences: preferFunc(func(_ access.Key, _ string, _ []signals.Source) int {
				back()
				return 0
			}),
		})
		alpha.OnOpen(func(_ context.Context, s *hubtest.Session) error {
			back()
			s.OnUpdate = func(context.Context, signals.Selection) (signals.SelectionResult, error) {
				back()
				return signals.SelectionResult{Revision: 1, Limit: 1}, nil
			}
			s.OnClose = func(context.Context) error {
				back()
				return nil
			}
			return send(t, s, "while it opens")
		})
		who, sink := window(), &recorder{}
		sink.onFrame = back

		session, err := h.Open(t.Context(), who, liveLogs(connection), sink)
		require.NoError(t, err)
		require.NoError(t, report(t, alpha.Sessions()[0], signals.SessionEvent{Kind: signals.SessionReady}))
		_, err = session.Update(t.Context(), who, signals.DefaultSelection())
		require.NoError(t, err)
		session.Close()
		synctest.Wait()
		require.Equal(t, 1, sink.taken())
		require.Zero(t, h.Diagnostics().LiveSessions)
	})
}

type providersFunc func(string) (signals.Provider, bool)

func (f providersFunc) Provider(plugin string) (signals.Provider, bool) { return f(plugin) }

type preferFunc func(access.Key, string, []signals.Source) int

func (f preferFunc) Prefer(key access.Key, signal string, candidates []signals.Source) int {
	return f(key, signal, candidates)
}

// A sink is never entered twice at once, and the end is the last call, also for an end that comes while a frame is being taken.
func TestAnEndThatComesDuringADeliveryFollowsIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t)
		_, sink, at := l.open(t, window(), connection)
		sink.onFrame = func() {
			l.hub.Retire(hubtest.Alpha, "")
			require.Empty(t, sink.ended(), "the sink is not entered while it takes a frame")
		}

		require.NoError(t, send(t, at, "a"))

		require.Equal(t, []string{"frame", "taken", "end"}, sink.got)
		require.Equal(t, []hub.EndCause{hub.EndRestarted}, sink.ended())
	})
}

// The SDK sends on one goroutine. A provider that does not has broken its contract, and the sink is still entered once at a time.
func TestAProviderThatSendsTwiceAtOnceEndsAsFailed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t)
		_, sink, at := l.open(t, window(), connection)
		release := make(chan struct{})
		sink.onFrame = func() { <-release }
		done := make(chan error, 1)
		first := hubtest.LogsFrame(hubtest.Source(hubtest.Alpha), at.Sink.Next(), at.Request.Origin, "s", "a")
		go func() { done <- at.Sink.Send(context.Background(), first) }()
		synctest.Wait()

		require.ErrorIs(t, report(t, at, signals.SessionEvent{Kind: signals.SessionReady}), signals.ErrSessionEnded)
		require.Empty(t, sink.ended())
		close(release)
		require.NoError(t, <-done)

		require.Equal(t, []string{"frame", "taken", "end"}, sink.got)
		require.Equal(t, []hub.EndCause{hub.EndFailed}, sink.ended())
	})
}

func TestCloseTellsTheSinkNothingMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l, who := newLive(t), window()
		session, sink, at := l.open(t, who, connection)
		at.OnClose = func(context.Context) error {
			require.ErrorIs(t, send(t, at, "while it closes"), signals.ErrSessionEnded)
			require.ErrorIs(t, report(t, at, endedBy(signals.EndClosed)), signals.ErrSessionEnded)
			return nil
		}

		session.Close()
		session.Close()
		synctest.Wait()

		require.Equal(t, 1, at.Closes())
		require.Empty(t, sink.got)
		_, err := session.ListSources(t.Context(), who, signals.SourcesRequest{})
		require.ErrorIs(t, err, hub.NewError(hub.ClassNotFound))
	})
}

// The close of a provider's session outlives the caller that opened it, has its own bound, and holds nobody up but the hub's own close.
func TestTheProvidersCloseHasItsOwnTimeAndBlocksNoRetirement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t)
		ctx, cancel := context.WithCancel(t.Context())
		sink := &recorder{}
		_, err := l.hub.Open(ctx, window(), liveLogs(connection), sink)
		require.NoError(t, err)
		var allowed time.Duration
		l.alpha.Sessions()[0].OnClose = func(closing context.Context) error {
			deadline, _ := closing.Deadline()
			allowed = time.Until(deadline)
			<-time.After(hub.CloseDeadline / 2)
			return closing.Err()
		}

		started := time.Now()
		cancel()
		synctest.Wait()
		l.hub.Retire(hubtest.Alpha, "")
		require.Zero(t, time.Since(started))
		require.Equal(t, hub.CloseDeadline, allowed)
		require.Equal(t, 1, l.hub.Diagnostics().LiveSessions, "a session counts until its provider has let go of it")

		l.hub.Close()
		require.Equal(t, hub.CloseDeadline/2, time.Since(started), "the hub's close waits for the closes it started")
		require.Zero(t, l.hub.Diagnostics().LiveSessions)
	})
}

func TestCloseLeavesNoGoroutine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t)
		_, sink, at := l.open(t, window(), connection)
		l.alpha.OnOpen(func(ctx context.Context, _ *hubtest.Session) error {
			<-ctx.Done()
			return ctx.Err()
		})
		waiting := make(chan error, 1)
		unopened := &recorder{}
		go func() {
			_, err := l.hub.Open(context.Background(), window(), liveLogs(connection), unopened)
			waiting <- err
		}()
		synctest.Wait()
		require.Len(t, l.alpha.Sessions(), 2)

		l.hub.Close()
		l.hub.Close()

		require.Equal(t, 1, at.Closes())
		require.Equal(t, []hub.EndCause{hub.EndClosed}, sink.ended())
		require.ErrorIs(t, <-waiting, hub.NewError(hub.ClassUnavailable))
		require.Empty(t, unopened.got)
		require.Zero(t, l.hub.Diagnostics().LiveSessions)
		_, err := l.hub.Open(t.Context(), window(), liveLogs(connection), &recorder{})
		require.ErrorIs(t, err, hub.NewError(hub.ClassUnavailable))
	})
}

// A retirement, a close or a lost rule that comes while the provider opens refuses the session, and what the provider made of it is closed.
func TestASessionOvertakenWhileItOpensIsRefusedAndClosedAtTheProvider(t *testing.T) {
	type overtaken struct {
		hub    *hub.Hub
		policy *rules
		who    invocation.Principal
		cancel context.CancelFunc
	}
	for name, c := range map[string]struct {
		interrupt func(overtaken)
		want      error
	}{
		"the plugin is retired":     {func(o overtaken) { o.hub.Retire(hubtest.Alpha, "") }, hub.NewError(hub.ClassUnavailable)},
		"the connection is retired": {func(o overtaken) { o.hub.Retire(hubtest.Alpha, connection) }, hub.NewError(hub.ClassUnavailable)},
		"the hub is closed":         {func(o overtaken) { go o.hub.Close() }, hub.NewError(hub.ClassUnavailable)},
		"the caller is gone":        {func(o overtaken) { o.cancel() }, context.Canceled},
		"the rule changed": {
			func(o overtaken) { o.policy.refuse(o.who, route(hubtest.Alpha, connection)) }, hub.NewError(hub.ClassDenied),
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newLive(t)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				asked, reply := make(chan struct{}), make(chan struct{})
				l.alpha.OnOpen(func(context.Context, *hubtest.Session) error {
					close(asked)
					<-reply // A provider that answers with a session although the host let go of it.
					return nil
				})
				who, sink, answer := window(), &recorder{}, make(chan error, 1)
				go func() {
					session, err := l.hub.Open(ctx, who, liveLogs(connection), sink)
					if session != nil {
						t.Error("an overtaken session was returned")
					}
					answer <- err
				}()
				<-asked

				c.interrupt(overtaken{l.hub, l.policy, who, cancel})
				synctest.Wait()
				close(reply)

				require.ErrorIs(t, <-answer, c.want)
				synctest.Wait()
				require.Equal(t, 1, l.alpha.Sessions()[0].Closes())
				require.Empty(t, sink.got, "a session that was not opened tells its sink nothing")
				require.Zero(t, l.hub.Diagnostics().LiveSessions)
			})
		})
	}
}

// The source is chosen first and the session registered after, so a retirement between the two has to be seen.
func TestARetirementWhileTheSourceIsChosenOpensNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		alpha, beta := streamer(hubtest.Alpha), streamer(hubtest.Beta)
		var h *hub.Hub
		h = configured(t, hub.Config{
			Providers: hubtest.Providers{hubtest.Alpha: alpha, hubtest.Beta: beta}, Policy: &rules{},
			Sources: func(access.Key) []access.Key { return []access.Key{route(hubtest.Beta, "store")} },
			Preferences: preferFunc(func(access.Key, string, []signals.Source) int {
				h.Retire(hubtest.Alpha, "")
				return 0
			}),
		})

		_, err := h.Open(t.Context(), window(), liveLogs(connection), &recorder{})

		require.ErrorIs(t, err, hub.NewError(hub.ClassUnavailable))
		require.Empty(t, alpha.Sessions())
		require.Empty(t, beta.Sessions())
	})
}

// A provider that lives in the host runs its session under the context it was opened with, so the deadline of the open must not end it.
func TestTheDeadlineOfTheOpenDoesNotEndTheSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t)
		session, sink, at := l.open(t, window(), connection)

		advance(2 * hub.OpenDeadline)

		require.NoError(t, at.Context.Err())
		require.NoError(t, send(t, at, "much later"))
		require.Equal(t, 1, sink.taken())
		session.Close()
		synctest.Wait()
		require.Error(t, at.Context.Err())
	})
}

func TestAnAgentCannotOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := streamer(hubtest.Alpha)
		h := configured(t, hub.Config{Providers: hubtest.Providers{hubtest.Alpha: fake}, Policy: &rules{}})
		page := invocation.NewScope(invocation.KindPlugin).Principal()
		for _, who := range []invocation.Principal{
			invocation.ForAgent("session-1").Principal(),
			invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", hubtest.Alpha, connection)).Principal(),
			invocation.ForPlugin(hubtest.Alpha).Principal(),
			page,
			{},
		} {
			_, err := h.Open(t.Context(), who, liveLogs(connection), &recorder{})
			require.ErrorIs(t, err, hub.NewError(hub.ClassDenied), "%s", who.Kind())
		}
		require.Empty(t, fake.Sessions())
		require.Empty(t, fake.Describes())
	})
}

func TestARefusedConnectionReachesNoProvider(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t)
		who := window()
		l.policy.refuse(who, route(hubtest.Alpha, connection))

		_, err := l.hub.Open(t.Context(), who, liveLogs(connection), &recorder{})

		require.ErrorIs(t, err, hub.NewError(hub.ClassDenied))
		require.Empty(t, l.alpha.Describes())
		require.Empty(t, l.alpha.Sessions())
	})
}

func TestTheSessionCapsHold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t)
		var first *hub.Live
		var who []invocation.Principal
		for range hub.MaxLiveSessions / hub.MaxPrincipalLiveSessions {
			caller := window()
			who = append(who, caller)
			for range hub.MaxPrincipalLiveSessions {
				session, err := l.hub.Open(t.Context(), caller, liveLogs(connection), &recorder{})
				require.NoError(t, err)
				if first == nil {
					first = session
				}
			}
			_, err := l.hub.Open(t.Context(), caller, liveLogs(connection), &recorder{})
			require.ErrorIs(t, err, hub.NewError(hub.ClassTooLarge))
		}
		require.Equal(t, hub.MaxLiveSessions, l.hub.Diagnostics().LiveSessions)
		_, err := l.hub.Open(t.Context(), window(), liveLogs(connection), &recorder{})
		require.ErrorIs(t, err, hub.NewError(hub.ClassTooLarge))
		require.Len(t, l.alpha.Sessions(), hub.MaxLiveSessions)

		first.Close()
		synctest.Wait()

		_, err = l.hub.Open(t.Context(), who[0], liveLogs(connection), &recorder{})
		require.NoError(t, err)
		l.hub.Close()
	})
}

func TestOnlyAStreamedLogsOrEventsSignalOpens(t *testing.T) {
	polled := streamed(hubtest.Alpha, logsSignal, signals.KindLogs)
	polled.Stream = false
	series := descriptor(hubtest.Alpha, "cpu")
	series.Stream = true
	for name, c := range map[string]struct {
		catalog signals.Catalog
		signal  string
		plain   bool
		failure error
		want    hub.Class
	}{
		"a signal that is not streamed": {catalog: signals.Catalog{Descriptors: []signals.Descriptor{polled}}, signal: logsSignal, want: hub.ClassUnsupported},
		"a series":                      {catalog: signals.Catalog{Descriptors: []signals.Descriptor{series}}, signal: "cpu", want: hub.ClassUnsupported},
		"a signal nobody serves":        {signal: logsSignal, want: hub.ClassUnsupported},
		"a provider with no live half":  {catalog: signals.Catalog{Descriptors: []signals.Descriptor{streamed(hubtest.Alpha, logsSignal, signals.KindLogs)}}, signal: logsSignal, plain: true, want: hub.ClassUnsupported},
		"a source that cannot describe": {signal: logsSignal, failure: grpcstatus.Error(codes.Unavailable, "secret"), want: hub.ClassUnsupported},
		"a signal that is not a signal": {signal: "Not A Signal", want: hub.ClassInvalid},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake := hubtest.NewStreamFake()
				fake.SetCatalog(c.catalog)
				fake.FailDescribe(c.failure)
				var provider signals.Provider = fake
				if c.plain {
					provider = fake.Fake
				}
				h := configured(t, hub.Config{Providers: hubtest.Providers{hubtest.Alpha: provider}, Policy: &rules{}})
				request := liveLogs(connection)
				request.Signal = c.signal

				_, err := h.Open(t.Context(), window(), request, &recorder{})

				if c.failure != nil {
					c.want = hub.ClassUnavailable
				}
				require.ErrorIs(t, err, hub.NewError(c.want))
				require.NotContains(t, err.Error(), "secret")
				require.Empty(t, fake.Sessions())
			})
		})
	}
}

func TestALiveRequestOverItsBoundsReachesNoProvider(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t)
		rules17 := liveLogs(connection)
		rules17.Selection.Rules = make([]signals.SourceRule, signals.MaxSelectionRules+1)
		negative := liveLogs(connection)
		negative.Tail = -1
		for _, request := range []hub.LiveRequest{rules17, negative} {
			_, err := l.hub.Open(t.Context(), window(), request, &recorder{})
			require.ErrorIs(t, err, hub.NewError(hub.ClassInvalid))
		}
		_, err := l.hub.Open(t.Context(), window(), liveLogs(connection), nil)
		require.ErrorIs(t, err, hub.NewError(hub.ClassInvalid))
		require.Empty(t, l.alpha.Sessions())
	})
}

func TestAProvidersOpenErrorIsAClassAndNoText(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t)
		l.alpha.OnOpen(func(context.Context, *hubtest.Session) error {
			return grpcstatus.Error(codes.ResourceExhausted, "secret")
		})

		_, err := l.hub.Open(t.Context(), window(), liveLogs(connection), &recorder{})

		require.ErrorIs(t, err, hub.NewError(hub.ClassTooLarge))
		require.NotContains(t, err.Error(), "secret")
		require.Zero(t, l.hub.Diagnostics().LiveSessions)
	})
}

func TestTheCallsOfASessionAnswerWithTheHostsWordsOnly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t)
		who := window()
		session, sink, at := l.open(t, who, connection)
		at.OnUpdate = func(_ context.Context, s signals.Selection) (signals.SelectionResult, error) {
			return signals.SelectionResult{Revision: 7, Limit: s.Limit}, nil
		}
		selection := signals.DefaultSelection()
		selection.Limit = 3
		result, err := session.Update(t.Context(), who, selection)
		require.NoError(t, err)
		require.Equal(t, signals.SelectionResult{Revision: 7, Limit: 3}, result)

		selection.Limit = -1
		_, err = session.Update(t.Context(), who, selection)
		require.ErrorIs(t, err, hub.NewError(hub.ClassInvalid))
		_, err = session.ListSources(t.Context(), who, signals.SourcesRequest{Limit: signals.MaxPageSize + 1})
		require.ErrorIs(t, err, hub.NewError(hub.ClassInvalid))
		_, err = session.ListFacetValues(t.Context(), who, signals.FacetValuesRequest{})
		require.ErrorIs(t, err, hub.NewError(hub.ClassInvalid))

		at.OnListSources = func(context.Context, signals.SourcesRequest) (signals.SourcePage, error) {
			return signals.SourcePage{}, errors.New("secret")
		}
		_, err = session.ListSources(t.Context(), who, signals.SourcesRequest{})
		require.ErrorIs(t, err, hub.NewError(hub.ClassFailed))
		require.NotContains(t, err.Error(), "secret")

		// A page over its caps is the provider's mistake, and none of it is handed on.
		at.OnListFacetValues = func(context.Context, signals.FacetValuesRequest) (signals.FacetValuePage, error) {
			return signals.FacetValuePage{Values: make([]signals.FacetValue, signals.MaxPageSize+1)}, nil
		}
		page, err := session.ListFacetValues(t.Context(), who, signals.FacetValuesRequest{Key: "zone"})
		require.ErrorIs(t, err, hub.NewError(hub.ClassFailed))
		require.Empty(t, page.Values)
		require.Empty(t, sink.ended(), "a call that fails does not end the session")
		session.Close()
	})
}

// A call that waits on the provider is answered as ended once the session is.
func TestACallThatTheEndOvertakesIsNotAnswered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t)
		who := window()
		session, _, at := l.open(t, who, connection)
		at.OnListSources = func(context.Context, signals.SourcesRequest) (signals.SourcePage, error) {
			l.hub.Retire(hubtest.Alpha, "")
			return signals.SourcePage{Sources: []signals.SourceInfo{{ID: "s", State: signals.StateStreaming}}}, nil
		}

		page, err := session.ListSources(t.Context(), who, signals.SourcesRequest{})

		require.ErrorIs(t, err, signals.ErrSessionEnded)
		require.ErrorIs(t, err, hub.NewError(hub.ClassNotFound))
		require.Empty(t, page.Sources)
	})
}

// A retirement that is told off the caller's lock is one all the same: who keeps what it read through the hub hears of it.
func TestEveryRetirementIsToldToTheOneThatAsked(t *testing.T) {
	for name, retire := range map[string]func(*hub.Hub){
		"at once":               func(h *hub.Hub) { h.Retire(hubtest.Alpha, "a") },
		"off the caller's lock": func(h *hub.Hub) { h.RetireOffLock(hubtest.Alpha, "a") },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := configured(t, hub.Config{Providers: hubtest.Providers{hubtest.Alpha: hubtest.NewFake()}})
				var told []string
				h.OnRetired(func(plugin, connection string) { told = append(told, plugin+"/"+connection) })

				retire(h)

				require.Equal(t, []string{"alpha/a"}, told)
			})
		})
	}
}
