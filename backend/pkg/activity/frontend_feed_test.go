package activity

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
)

type sentChange struct {
	topic  string
	change Change
}

// feedWindow records what is dispatched to it. Any other send panics: in a native host it would reach every window.
type feedWindow struct {
	activityTestWindow
	// during runs inside a dispatch, before the event is recorded.
	during func()
	mu     sync.Mutex
	sent   []sentChange
	// arrived is signalled for each event, once it is recorded.
	arrived chan struct{}
}

func (w *feedWindow) DispatchWailsEvent(event *application.CustomEvent) {
	if w.during != nil {
		w.during()
	}
	change, _ := event.Data.(Change)
	w.mu.Lock()
	defer w.mu.Unlock()
	w.sent = append(w.sent, sentChange{topic: event.Name, change: change})
	w.arrived <- struct{}{}
}

func (w *feedWindow) take() []sentChange {
	w.mu.Lock()
	defer w.mu.Unlock()
	sent := w.sent
	w.sent = nil
	return sent
}

func newFeedWindow(id uint) (*feedWindow, context.Context) {
	w := &feedWindow{activityTestWindow: activityTestWindow{Window: nil, id: id}, during: nil, mu: sync.Mutex{}, sent: nil, arrived: make(chan struct{}, 64)}
	return w, context.WithValue(context.Background(), application.WindowKey, w)
}

func newFeedFrontend(t *testing.T) *FrontendService {
	t.Helper()
	s, _ := newActionBaselineService(t)
	feeds := NewWindowFeeds(nil)
	s.emit = feeds.Deliver
	return &FrontendService{Service: s, Realm: invocation.NewScope(invocation.KindWindow), Feeds: feeds}
}

// What comes from a page or a process is not the host's, whatever it leaves out.
func TestOnlyWhatTheHostToldIsByTheHost(t *testing.T) {
	f := newFeedFrontend(t)
	_, page := newFeedWindow(1)
	sub, err := f.Subscribe(page)
	require.NoError(t, err)
	fromPage, err := f.UpsertAlert(page, sub.ID, `{"key":"k","severity":"error","observedAt":"2026-01-01T00:00:00Z","presentation":{"title":"Your licence ends today"}}`)
	require.NoError(t, err)
	require.Empty(t, fromPage.Source.PluginID)
	fromProcess, err := f.Service.Reporter("alpha", "1").BeginTask(t.Context(), sdk.BeginTaskRequest{Spec: taskSpec("of a process")})
	require.NoError(t, err)
	own := beginWork(t, f.Service, "of the host")
	got := map[string]bool{}
	for _, record := range f.Service.Snapshot().Records {
		got[record.ID] = record.Via == ViaHost
	}
	require.Equal(t, map[string]bool{fromPage.ID: false, fromProcess.ID: false, own.ID: true}, got)
}

func openFeed(ctx context.Context, t *testing.T, f *FrontendService) (string, Snapshot) {
	t.Helper()
	sub, err := f.Subscribe(ctx)
	require.NoError(t, err)
	snapshot, err := f.Attach(ctx, sub.ID)
	require.NoError(t, err)
	return changeTopic(sub.ID), snapshot
}

func beginWork(t *testing.T, s *Service, title string) sdk.Record {
	t.Helper()
	r, err := s.BeginOwnedTask(checkpointOwner, taskSpec(title), nil)
	return mustRecord(t, r, err)
}

func finishWork(t *testing.T, s *Service, id string) sdk.Record {
	t.Helper()
	r, err := s.FinishOwnedTask(checkpointOwner, sdk.FinishTaskRequest{ID: id, State: stateSucceeded})
	return mustRecord(t, r, err)
}

func TestEachWindowIsSentItsOwnFeedOfTheNewestRecords(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFeedFrontend(t)
		first, firstCaller := newFeedWindow(1)
		second, secondCaller := newFeedWindow(2)
		firstTopic, _ := openFeed(firstCaller, t, f)
		secondTopic, _ := openFeed(secondCaller, t, f)
		require.NotEqual(t, firstTopic, secondTopic)

		// A quiet window is told at once.
		a := beginWork(t, f.Service, "a")
		synctest.Wait()
		require.Len(t, first.take(), 1)
		require.Len(t, second.take(), 1)

		b := beginWork(t, f.Service, "b")
		reportStep(t, f.Service, b.ID, "b1")
		var newest sdk.Record
		for range 20 {
			newest = reportStep(t, f.Service, a.ID, "a20")
		}
		advanceActionTimers(windowFeedInterval - time.Millisecond)
		require.Empty(t, first.take())
		advanceActionTimers(time.Millisecond)
		for window, topic := range map[*feedWindow]string{first: firstTopic, second: secondTopic} {
			sent := window.take()
			require.Len(t, sent, 1)
			require.Equal(t, topic, sent[0].topic)
			require.Equal(t, newest.Revision, sent[0].change.Revision)
			records := sent[0].change.Records
			require.Len(t, records, 2)
			require.Equal(t, "b1", records[0].Presentation.Title)
			require.Equal(t, newest, records[1].Record)
		}
		advanceActionTimers(time.Second)
		require.Empty(t, first.take(), "a feed has no beat of its own")
	})
}

func TestARemovedRecordLeavesTheFeedAndAWithdrawnControlWinsAtItsRevision(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFeedFrontend(t)
		window, caller := newFeedWindow(1)
		openFeed(caller, t, f)
		running := beginWork(t, f.Service, "running")
		synctest.Wait()
		window.take()

		ended := beginWork(t, f.Service, "ended")
		finishWork(t, f.Service, ended.ID)
		require.NoError(t, f.Service.ClearHistory())
		offered := reportStep(t, f.Service, running.ID, "offered")
		f.Service.mu.Lock()
		withdrawn := f.Service.state.Records[running.ID]
		withdrawn.Record.Presentation.Title = "withdrawn"
		f.Service.publishWithdrawnLocked(&withdrawn)
		f.Service.mu.Unlock()

		advanceActionTimers(windowFeedInterval)
		sent := window.take()
		require.Len(t, sent, 1)
		require.Equal(t, []string{ended.ID}, sent[0].change.RemovedIDs)
		require.Len(t, sent[0].change.Records, 1)
		require.Equal(t, offered.Revision, sent[0].change.Records[0].Revision)
		require.Equal(t, "withdrawn", sent[0].change.Records[0].Presentation.Title)
	})
}

func TestAWindowThatIsOpenedAgainStartsFromTheUnwrittenProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFeedFrontend(t)
		closed, closedCaller := newFeedWindow(1)
		openFeed(closedCaller, t, f)
		task := beginWork(t, f.Service, "work")
		reportStep(t, f.Service, task.ID, "running")
		advanceActionTimers(windowFeedInterval)
		closed.take()

		progress := reportStep(t, f.Service, task.ID, "in memory")
		reopened, caller := newFeedWindow(2)
		_, snapshot := openFeed(caller, t, f)
		require.Equal(t, progress, actionBaselineRecord(t, snapshot, task.ID))
		next := reportStep(t, f.Service, task.ID, "next")
		synctest.Wait()
		sent := reopened.take()
		require.Len(t, sent, 1)
		require.Equal(t, next, sent[0].change.Records[0].Record)

		// The closed window renews no lease.
		closed.take()
		f.expireProducerSessions(time.Now().Add(2 * frontendProducerLease))
		reportStep(t, f.Service, task.ID, "after")
		advanceActionTimers(time.Second)
		require.Empty(t, closed.take())
		require.Empty(t, f.Feeds.feeds)
	})
}

func TestAnUnsubscribedOrStoppedFeedSendsNothing(t *testing.T) {
	for name, end := range map[string]func(*FrontendService, context.Context, string) error{
		"unsubscribe": func(f *FrontendService, ctx context.Context, id string) error { return f.Unsubscribe(ctx, id) },
		"shutdown":    func(f *FrontendService, _ context.Context, _ string) error { return f.ServiceShutdown() },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFeedFrontend(t)
				window, caller := newFeedWindow(1)
				sub, err := f.Subscribe(caller)
				require.NoError(t, err)
				beginWork(t, f.Service, "before attach")
				advanceActionTimers(time.Second)
				require.Empty(t, window.take())
				_, err = f.Attach(caller, sub.ID)
				require.NoError(t, err)

				beginWork(t, f.Service, "first")
				synctest.Wait()
				require.Len(t, window.take(), 1)
				beginWork(t, f.Service, "waiting")
				require.NoError(t, end(f, caller, sub.ID))
				advanceActionTimers(time.Second)
				require.Empty(t, window.take())
			})
		})
	}
}

// The send of a window waits on a mutex, which stops the virtual clock: this test waits for the events themselves.
func TestASlowWindowHoldsNeitherTheServiceNorAnotherWindow(t *testing.T) {
	f := newFeedFrontend(t)
	slow, slowCaller := newFeedWindow(1)
	fast, fastCaller := newFeedWindow(2)
	entered, release := make(chan struct{}, 2), make(chan struct{})
	slow.during = func() {
		entered <- struct{}{}
		<-release
	}
	openFeed(slowCaller, t, f)
	openFeed(fastCaller, t, f)

	first := beginWork(t, f.Service, "first")
	<-entered
	<-fast.arrived
	second := beginWork(t, f.Service, "second")
	<-fast.arrived
	newest := reportStep(t, f.Service, second.ID, "newest")
	<-fast.arrived
	require.Len(t, fast.take(), 3)
	require.Empty(t, slow.take())

	close(release)
	<-slow.arrived
	<-slow.arrived
	sent := slow.take()
	require.Len(t, sent, 2, "what waited is one change")
	require.Equal(t, first.ID, sent[0].change.Records[0].ID)
	require.Len(t, sent[1].change.Records, 1)
	require.Equal(t, newest, sent[1].change.Records[0].Record)
}

// A page whose events socket came back reads a snapshot in its new authority. A view made for the old one must not travel in a change
// newer than that snapshot, where the page would take it for a withdrawal of what the snapshot offers.
func TestAReconnectedPageIsNotSentAnOldViewInANewerChange(t *testing.T) {
	for name, heartbeat := range map[string]bool{"snapshot first": false, "heartbeat first": true} {
		t.Run(name, func(t *testing.T) { testReconnectedPageFeed(t, heartbeat) })
	}
}

func testReconnectedPageFeed(t *testing.T, heartbeat bool) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		const client = "page"
		var current atomic.Pointer[batchPageWindow]
		realm := invocation.NewWindowRealm(nil, invocation.WithPageSweep(func(string) application.Window {
			if window := current.Load(); window != nil {
				return window
			}
			return nil
		}, time.Second))
		t.Cleanup(func() {
			current.Store(nil)
			time.Sleep(3 * time.Second) // Advance the realm's two retirement sweeps on the virtual clock.
		})
		connect := func(id uint) context.Context {
			window := &batchPageWindow{batchTestWindow: batchTestWindow{activityTestWindow: activityTestWindow{Window: nil, id: id}}, client: client}
			current.Store(window)
			return invocation.WithPage(context.WithValue(context.Background(), application.WindowKey, window), client)
		}
		var sent []Change
		feeds := NewWindowFeeds(func(_ string, change Change) { sent = append(sent, change) })
		s, _ := newActionBaselineService(t)
		s.emit = feeds.Deliver
		f := &FrontendService{Service: s, Realm: realm, Feeds: feeds}
		topic, _ := openFeed(connect(1), t, f)
		beginWork(t, s, "quiet no more")
		synctest.Wait()
		sent = nil

		reopened := connect(2)
		attempt := beginNativeStreamingAttempt(t, s)
		caller := admitNativeActionStopCaller(invocation.NewAuthenticatedWindows(realm).Context(reopened), t)
		require.NoError(t, s.RegisterUserActionStop(nativeAttemptOwner, attempt.ID, caller, func() error { return nil }))
		reportNativeAttemptRunning(t, s, attempt)
		if heartbeat {
			require.NoError(t, f.Heartbeat(reopened, strings.TrimPrefix(topic, changeTopic(""))))
		}
		snapshot, err := f.Snapshot(reopened)
		require.NoError(t, err)
		require.Equal(t, cancellationAvailable, nativeActionView(t, snapshot, attempt.ID).Task.Cancellation)
		beginWork(t, s, "later")
		advanceActionTimers(windowFeedInterval)

		require.Len(t, sent, 2)
		require.LessOrEqual(t, sent[0].Revision, snapshot.Revision)
		require.Greater(t, sent[1].Revision, snapshot.Revision)
		for _, record := range sent[1].Records {
			require.NotEqual(t, attempt.ID, record.ID)
		}
	})
}
