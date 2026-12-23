package desktop_test

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// code is the code of an error that a window is answered with.
func code(t *testing.T, err error) string {
	t.Helper()
	var refused *apperror.AppError
	require.ErrorAs(t, err, &refused)
	return refused.Code
}

// realm is a transport of several windows, each of which can be retired.
type realm struct {
	mu      sync.Mutex
	retired map[*invocation.Scope]bool
	told    []func(*invocation.Scope)
	// answers are what the next calls are answered with, one each, before the window is looked at.
	answers []error
}

type windowKey struct{}

func newRealm() *realm { return &realm{retired: map[*invocation.Scope]bool{}} }

func (r *realm) AdmitCaller(ctx context.Context) (invocation.WindowIdentity, *invocation.Scope, error) {
	var none invocation.WindowIdentity
	scope, ok := ctx.Value(windowKey{}).(*invocation.Scope)
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.answers) > 0 {
		answer := r.answers[0]
		r.answers = r.answers[1:]
		if answer != nil {
			return none, nil, answer
		}
	}
	if !ok || r.retired[scope] {
		return none, nil, invocation.ErrWindowUnavailable
	}
	return none, scope, nil
}

// CallerCurrent says whether the window of ctx is still the one of principal and is not retired.
func (r *realm) CallerCurrent(ctx context.Context, principal invocation.Principal) bool {
	scope, ok := ctx.Value(windowKey{}).(*invocation.Scope)
	r.mu.Lock()
	defer r.mu.Unlock()
	return ok && !r.retired[scope] && scope.Principal() == principal
}

func (r *realm) onRetire(told func(*invocation.Scope)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.told = append(r.told, told)
}

// window is a new window, and the context of its calls.
func (r *realm) window(t *testing.T) (context.Context, *invocation.Scope) {
	t.Helper()
	scope := invocation.NewScope(invocation.KindWindow)
	return context.WithValue(t.Context(), windowKey{}, scope), scope
}

func (r *realm) retire(scope *invocation.Scope) {
	r.mu.Lock()
	r.retired[scope] = true
	told := append([]func(*invocation.Scope){}, r.told...)
	r.mu.Unlock()
	for _, fn := range told {
		fn(scope)
	}
}

// events is what was sent to every window.
type events struct {
	mu   sync.Mutex
	sent []sentEvent
	held map[string]chan struct{}
}

// hold keeps every payload of the session from being sent until the returned step is taken.
func (e *events) hold(session string) func() {
	gate := make(chan struct{})
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.held == nil {
		e.held = map[string]chan struct{}{}
	}
	e.held["signals/"+session] = gate
	return sync.OnceFunc(func() { close(gate) })
}

type sentEvent struct {
	topic   string
	payload map[string]any
	// raw is the payload as it was sent, whose frames are read in the order that they were written in.
	raw string
}

func (e *events) emit(topic, payload string) {
	var read map[string]any
	if err := json.Unmarshal([]byte(payload), &read); err != nil {
		panic(err)
	}
	e.mu.Lock()
	gate := e.held[topic]
	e.mu.Unlock()
	if gate != nil {
		<-gate
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.sent = append(e.sent, sentEvent{topic: topic, payload: read, raw: payload})
}

// of is the payloads that were sent on the topic of a session.
func (e *events) of(session string) []map[string]any {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []map[string]any
	for _, sent := range e.sent {
		if sent.topic == "signals/"+session {
			out = append(out, sent.payload)
		}
	}
	return out
}

func (e *events) count() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.sent)
}

// end is the cause of the end of the session, and empty while the last payload of it is no end.
func (e *events) end(session string) string {
	sent := e.of(session)
	if len(sent) == 0 || sent[len(sent)-1]["type"] != "event" {
		return ""
	}
	event, _ := sent[len(sent)-1]["event"].(map[string]any)
	cause, _ := event["cause"].(string)
	return cause
}

// watching is a fixture whose windows are those of a realm.
type watching struct {
	*fixture
	realm  *realm
	events *events
}

func newWatching(t *testing.T) watching {
	t.Helper()
	r, sent := newRealm(), &events{}
	f := newFixture(t, options{windows: r, retired: r.onRetire, emit: sent.emit})
	return watching{fixture: f, realm: r, events: sent}
}

const (
	sessionOne = "00000000-0000-4000-8000-000000000001"
	sessionTwo = "00000000-0000-4000-8000-000000000002"
)

func sessionNamed(n int) string {
	return "00000000-0000-4000-8000-" + strings.Repeat("0", 12-len(strconv.Itoa(n))) + strconv.Itoa(n)
}

func watchOf(session, subjects, signalIDs, window string) string {
	return `{"session":"` + session + `",` + strings.TrimPrefix(queryOf(subjects, signalIDs, window), "{")
}

func loadWatch(session string) string { return watchOf(session, subjectOne, `"load"`, currentWindow) }

func (w watching) pollers() int { return w.hub.Diagnostics().Pollers }

// settle lets the hub make the reads that are due and waits until nothing runs.
func settle() {
	time.Sleep(time.Second)
	synctest.Wait()
}

// cadence is longer than the interval of the fixture's series.
const cadence = 31 * time.Second

func TestAWatchDeliversAndAcks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatching(t)
		window, _ := w.realm.window(t)

		require.NoError(t, w.service.Watch(window, loadWatch(sessionOne)))
		settle()

		sent := w.events.of(sessionOne)
		require.Len(t, sent, 1)
		assert.EqualValues(t, 1, sent[0]["seq"])
		assert.Equal(t, "answer", sent[0]["type"])
		assert.Len(t, sent[0]["frames"], 1)

		require.NoError(t, w.service.Ack(window, sessionOne, 1))
		time.Sleep(cadence)
		settle()

		sent = w.events.of(sessionOne)
		require.Len(t, sent, 2)
		assert.EqualValues(t, 2, sent[1]["seq"])
		listed, err := w.service.ListSessions(window)
		require.NoError(t, err)
		assert.Equal(t, []desktop.Session{{ID: sessionOne}}, listed)
		golden(t, "sessions.json", listed)
		require.NoError(t, w.service.Close(window, sessionOne))
	})
}

func TestAWindowThatNeverAcksIsSentOneAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatching(t)
		window, _ := w.realm.window(t)
		require.NoError(t, w.service.Watch(window, loadWatch(sessionOne)))

		time.Sleep(10 * cadence)
		settle()

		assert.Len(t, w.events.of(sessionOne), 1)
		assert.Greater(t, len(w.provider.Queries()), 5, "the watch goes on")
		require.NoError(t, w.service.Close(window, sessionOne))
	})
}

// The admission of a reference is for the run of the plugin, not for the call that asked: a watch goes on after its call.
func TestAWatchOutlivesTheCallThatStartedIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatching(t)
		window, _ := w.realm.window(t)
		call, cancel := context.WithCancel(window)

		require.NoError(t, w.service.Watch(call, loadWatch(sessionOne)))
		cancel()
		settle()
		require.NoError(t, w.service.Ack(window, sessionOne, 1))
		time.Sleep(cadence)
		settle()

		sent := w.events.of(sessionOne)
		require.Len(t, sent, 2)
		assert.Equal(t, "answer", sent[1]["type"], "not an end")
		require.NoError(t, w.service.Close(window, sessionOne))
	})
}

func TestAnotherWindowsSessionDoesNotExist(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatching(t)
		owner, _ := w.realm.window(t)
		other, _ := w.realm.window(t)
		require.NoError(t, w.service.Watch(owner, loadWatch(sessionOne)))
		settle()

		foreignAck, unknownAck := w.service.Ack(other, sessionOne, 1), w.service.Ack(other, sessionTwo, 1)
		foreignClose, unknownClose := w.service.Close(other, sessionOne), w.service.Close(other, sessionTwo)
		listed, err := w.service.ListSessions(other)

		assert.Equal(t, "NOT_FOUND", code(t, foreignAck))
		assert.Equal(t, unknownAck.Error(), foreignAck.Error())
		assert.Equal(t, "NOT_FOUND", code(t, foreignClose))
		assert.Equal(t, unknownClose.Error(), foreignClose.Error())
		require.NoError(t, err)
		assert.NotNil(t, listed)
		assert.Empty(t, listed)
		time.Sleep(cadence)
		settle()
		assert.Len(t, w.events.of(sessionOne), 1, "the ack of another window changed nothing")
		require.NoError(t, w.service.Close(owner, sessionOne))
	})
}

func TestATakenSessionIDIsRefusedWhoeverHoldsIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatching(t)
		owner, _ := w.realm.window(t)
		other, _ := w.realm.window(t)
		require.NoError(t, w.service.Watch(owner, loadWatch(sessionOne)))

		own, foreign := w.service.Watch(owner, loadWatch(sessionOne)), w.service.Watch(other, loadWatch(sessionOne))

		assert.Equal(t, "INVALID_REQUEST", code(t, own))
		assert.Equal(t, own.Error(), foreign.Error())
		require.NoError(t, w.service.Close(owner, sessionOne))
		require.NoError(t, w.service.Watch(other, loadWatch(sessionOne)), "a closed session's id is free")
		require.NoError(t, w.service.Close(other, sessionOne))
	})
}

func TestARetiredWindowLeavesNoSessionAndNoInterest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatching(t)
		window, scope := w.realm.window(t)
		kept, _ := w.realm.window(t)
		require.NoError(t, w.service.Watch(window, loadWatch(sessionOne)))
		require.NoError(t, w.service.Watch(kept, loadWatch(sessionTwo)))
		settle()

		w.realm.retire(scope)
		settle()

		assert.Equal(t, 1, w.pollers())
		before := len(w.events.of(sessionOne))
		time.Sleep(3 * cadence)
		settle()
		assert.Len(t, w.events.of(sessionOne), before)
		require.NoError(t, w.service.Watch(kept, loadWatch(sessionOne)), "its id is free")
		require.NoError(t, w.service.Close(kept, sessionOne))
		require.NoError(t, w.service.Close(kept, sessionTwo))
	})
}

// The window goes while its watch is being made: the watch is not made.
func TestAWindowRetiredWhileItsWatchStartsLeavesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatching(t)
		window, scope := w.realm.window(t)
		w.admitting = func(string) { w.realm.retire(scope) }

		err := w.service.Watch(window, loadWatch(sessionOne))
		settle()

		require.Error(t, err)
		assert.Zero(t, w.pollers())
		assert.Zero(t, w.events.count())
		other, _ := w.realm.window(t)
		w.admitting = nil
		require.NoError(t, w.service.Watch(other, loadWatch(sessionOne)))
		require.NoError(t, w.service.Close(other, sessionOne))
	})
}

func TestARestartedPluginEndsTheWatchAsRestarted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatching(t)
		window, _ := w.realm.window(t)
		require.NoError(t, w.service.Watch(window, loadWatch(sessionOne)))
		settle()

		w.hub.Retire(hubtest.Alpha, "")
		settle()

		sent := w.events.of(sessionOne)
		require.Len(t, sent, 2, "what was accepted, and then the end")
		assert.Equal(t, "answer", sent[0]["type"])
		assert.Equal(t, "restarted", w.events.end(sessionOne))
		assert.Zero(t, w.pollers())
		listed, err := w.service.ListSessions(window)
		require.NoError(t, err)
		assert.Len(t, listed, 1, "the session is the window's until it closes it")
		require.NoError(t, w.service.Close(window, sessionOne))
	})
}

func TestCloseSendsTheWindowNothingMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatching(t)
		window, _ := w.realm.window(t)
		require.NoError(t, w.service.Watch(window, loadWatch(sessionOne)))
		settle()

		require.NoError(t, w.service.Close(window, sessionOne))
		require.NoError(t, w.service.Watch(window, loadWatch(sessionTwo)))
		time.Sleep(3 * cadence)
		settle()

		assert.Len(t, w.events.of(sessionOne), 1, "no end is sent to a window that closed")
		assert.Equal(t, 1, w.pollers())
		assert.Equal(t, "NOT_FOUND", code(t, w.service.Close(window, sessionOne)))
		require.NoError(t, w.service.Close(window, sessionTwo))
	})
}

func TestTheSessionCapAnswersResourceLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatching(t)
		window, _ := w.realm.window(t)
		other, _ := w.realm.window(t)
		for i := range desktop.MaxSessions {
			require.NoError(t, w.service.Watch(window, loadWatch(sessionNamed(i))))
		}
		settle()
		admitted := len(w.admissions())

		err := w.service.Watch(window, loadWatch(sessionNamed(desktop.MaxSessions)))

		assert.Equal(t, "RESOURCE_LIMIT", code(t, err))
		assert.Len(t, w.admissions(), admitted, "the cap is asked before a plugin is")
		require.NoError(t, w.service.Watch(other, loadWatch(sessionNamed(desktop.MaxSessions))), "each window has its own")
		require.NoError(t, w.service.Close(window, sessionNamed(0)))
		require.NoError(t, w.service.Watch(window, loadWatch(sessionNamed(0))))
		require.NoError(t, w.service.ServiceShutdown())
		assert.Zero(t, w.pollers())
	})
}

func TestAWatchRequestIsRefusedBeforeAnyPluginIsAsked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatching(t)
		window, _ := w.realm.window(t)
		for name, test := range map[string]struct{ request, code string }{
			"no session":               {strings.Replace(loadWatch(sessionOne), `"session":"`+sessionOne+`",`, "", 1), "INVALID_REQUEST"},
			"a session that is no id":  {loadWatch("signals/../x"), "INVALID_REQUEST"},
			"a long session":           {loadWatch(strings.Repeat("0", 4096)), "RESOURCE_LIMIT"},
			"an interval below zero":   {strings.Replace(loadWatch(sessionOne), "{", `{"intervalMs":-1,`, 1), "INVALID_REQUEST"},
			"an interval past the cap": {strings.Replace(loadWatch(sessionOne), "{", `{"intervalMs":86400000001,`, 1), "INVALID_REQUEST"},
			"an unknown member":        {strings.Replace(loadWatch(sessionOne), "{", `{"transport":"inline",`, 1), "INVALID_REQUEST"},
		} {
			assert.Equal(t, test.code, code(t, w.service.Watch(window, test.request)), name)
		}
		assert.Empty(t, w.admissions())
		assert.Zero(t, w.pollers())
	})
}

func TestACallThatNoWindowMadeStartsAndReachesNoSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatching(t)
		window, _ := w.realm.window(t)
		require.NoError(t, w.service.Watch(window, loadWatch(sessionOne)))
		settle()

		_, list := w.service.ListSessions(t.Context())
		for name, err := range map[string]error{
			"Watch": w.service.Watch(t.Context(), loadWatch(sessionTwo)), "Ack": w.service.Ack(t.Context(), sessionOne, 1),
			"Close": w.service.Close(t.Context(), sessionOne), "ListSessions": list,
		} {
			assert.Equal(t, "FORBIDDEN", code(t, err), name)
		}
		assert.Equal(t, 1, w.pollers())
		require.NoError(t, w.service.Close(window, sessionOne))
	})
}

func TestARefusedWatchHoldsNoPlaceAndNoID(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatching(t)
		window, _ := w.realm.window(t)
		w.refused["two"] = apperror.ForResource(resourcev2.NewError("FORBIDDEN", "token=plugin-secret"), "request")

		for i := range desktop.MaxSessions + 1 {
			err := w.service.Watch(window, watchOf(sessionNamed(i), subjectNamed("two"), `"load"`, currentWindow))
			require.Equal(t, "FORBIDDEN", code(t, err))
			assert.NotContains(t, err.Error(), "plugin-secret")
		}

		listed, err := w.service.ListSessions(window)
		require.NoError(t, err)
		assert.Empty(t, listed)
		delete(w.refused, "two")
		require.NoError(t, w.service.Watch(window, loadWatch(sessionNamed(0))))
		require.NoError(t, w.service.Close(window, sessionNamed(0)))
	})
}

// Sessions are made, acknowledged, listed and closed while their window retires and the service shuts down.
func TestWatchesThatStartAndEndTogetherLeaveNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatching(t)
		window, scope := w.realm.window(t)
		kept, _ := w.realm.window(t)
		var calls sync.WaitGroup
		for i := range 8 {
			calls.Go(func() {
				// Each call may find that its window or the service is already gone.
				_ = w.service.Watch(window, loadWatch(sessionNamed(i)))
				_ = w.service.Ack(window, sessionNamed(i), 1)
				_, _ = w.service.ListSessions(window)
				_ = w.service.Close(window, sessionNamed(i))
				_ = w.service.Watch(window, loadWatch(sessionNamed(i)))
				_ = w.service.Watch(kept, loadWatch(sessionNamed(100+i)))
			})
		}
		calls.Go(func() { w.realm.retire(scope) })
		calls.Go(func() { w.hub.Retire(hubtest.Alpha, "") })
		calls.Go(func() { assert.NoError(t, w.service.ServiceShutdown()) })
		calls.Wait()
		settle()

		assert.Zero(t, w.pollers())
		before := w.events.count()
		time.Sleep(3 * cadence)
		settle()
		assert.Equal(t, before, w.events.count())
		assert.Equal(t, "UNAVAILABLE", code(t, w.service.Watch(kept, loadWatch(sessionOne))))
	})
}

// finished says whether the call that answers on done has returned, once nothing runs.
func finished(done <-chan error) bool {
	synctest.Wait()
	return len(done) > 0
}

func inBackground(call func() error) <-chan error {
	done := make(chan error, 1)
	go func() { done <- call() }()
	return done
}

// A closed session's id is held until its last payload has been sent, so that no other window's payload comes before it on the topic.
func TestAClosingSessionKeepsItsIDUntilItHasSentItsLast(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatching(t)
		owner, _ := w.realm.window(t)
		other, _ := w.realm.window(t)
		release := w.events.hold(sessionOne)
		defer release()
		require.NoError(t, w.service.Watch(owner, loadWatch(sessionOne)))
		settle()

		closing := inBackground(func() error { return w.service.Close(owner, sessionOne) })
		require.False(t, finished(closing), "Close waits for what is being sent")

		taken := w.service.Watch(other, loadWatch(sessionOne))
		assert.Equal(t, "INVALID_REQUEST", code(t, taken))
		assert.Equal(t, "NOT_FOUND", code(t, w.service.Ack(owner, sessionOne, 1)))
		assert.Equal(t, "NOT_FOUND", code(t, w.service.Close(owner, sessionOne)))
		listed, err := w.service.ListSessions(owner)
		require.NoError(t, err)
		assert.Empty(t, listed)

		release()
		require.NoError(t, <-closing)
		require.NoError(t, w.service.Watch(other, loadWatch(sessionOne)))
		require.NoError(t, w.service.Close(other, sessionOne))
	})
}

func TestShutdownWaitsForASessionThatIsBeingClosed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatching(t)
		window, _ := w.realm.window(t)
		release := w.events.hold(sessionOne)
		defer release()
		require.NoError(t, w.service.Watch(window, loadWatch(sessionOne)))
		settle()
		closing := inBackground(func() error { return w.service.Close(window, sessionOne) })
		require.False(t, finished(closing))

		shutting := inBackground(w.service.ServiceShutdown)

		assert.False(t, finished(shutting), "a payload is still being sent")
		release()
		require.NoError(t, <-shutting)
		sent := w.events.count()
		require.NoError(t, <-closing)
		settle()
		assert.Equal(t, sent, w.events.count())
	})
}

func TestShutdownWaitsForAWatchThatIsStarting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatching(t)
		window, _ := w.realm.window(t)
		gate := make(chan struct{})
		release := sync.OnceFunc(func() { close(gate) })
		defer release()
		desktop.WrapObserve(w.service, func(observe desktop.Observe) desktop.Observe {
			return func(caller invocation.Principal, request hub.ObserveRequest, sink hub.Sink) (*hub.Interest, error) {
				interest, err := observe(caller, request, sink)
				<-gate
				return interest, err
			}
		})
		starting := inBackground(func() error { return w.service.Watch(window, loadWatch(sessionOne)) })
		require.False(t, finished(starting))

		shutting := inBackground(w.service.ServiceShutdown)

		assert.False(t, finished(shutting), "the watch's interest is not closed yet")
		release()
		require.NoError(t, <-shutting)
		assert.Zero(t, w.pollers())
		assert.Equal(t, "NOT_FOUND", code(t, <-starting))
	})
}

// The window closes the session, or is retired, while the watch is being made.
func TestASessionEndedWhileItsWatchStartsLeavesNothing(t *testing.T) {
	for name, test := range map[string]struct {
		during  string
		retired bool
	}{
		"closed during admission":  {during: "admission"},
		"closed during observe":    {during: "observe"},
		"retired during observe":   {during: "observe", retired: true},
		"retired during admission": {during: "admission", retired: true},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWatching(t)
				window, scope := w.realm.window(t)
				end := func() {
					if test.retired {
						w.realm.retire(scope)
						return
					}
					assert.NoError(t, w.service.Close(window, sessionOne))
				}
				if test.during == "admission" {
					w.admitting = func(string) { end() }
				} else {
					desktop.WrapObserve(w.service, func(observe desktop.Observe) desktop.Observe {
						return func(caller invocation.Principal, request hub.ObserveRequest, sink hub.Sink) (*hub.Interest, error) {
							interest, err := observe(caller, request, sink)
							end()
							return interest, err
						}
					})
				}

				err := w.service.Watch(window, loadWatch(sessionOne))
				settle()

				assert.Equal(t, "NOT_FOUND", code(t, err))
				assert.Zero(t, w.pollers())
				assert.Zero(t, w.events.count())
				other, _ := w.realm.window(t)
				listed, err := w.service.ListSessions(other)
				require.NoError(t, err)
				assert.Empty(t, listed)
			})
		})
	}
}

func TestAnAnswerRefusedBeforeObserveReturnsClosesTheInterest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatching(t)
		window, _ := w.realm.window(t)
		desktop.WrapObserve(w.service, func(observe desktop.Observe) desktop.Observe {
			return func(caller invocation.Principal, request hub.ObserveRequest, sink hub.Sink) (*hub.Interest, error) {
				interest, err := observe(caller, request, sink)
				sink(t.Context(), hub.Answer{Frames: []signals.Frame{untakeableFrame(request.Subjects[0])}})
				return interest, err
			}
		})

		require.NoError(t, w.service.Watch(window, loadWatch(sessionOne)))
		assert.Zero(t, w.pollers(), "closed by the time that Watch returns, not at a later answer")
		settle()

		assert.Equal(t, "failed", w.events.end(sessionOne))
		require.NoError(t, w.service.Close(window, sessionOne))
	})
}

// A call that the page cancelled is one whose session the page does not know: nothing of it is left.
func TestAWatchCancelledAfterItsAdmissionStartsNoSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatching(t)
		window, _ := w.realm.window(t)
		call, cancel := context.WithCancel(window)
		defer cancel()
		desktop.WrapObserve(w.service, func(observe desktop.Observe) desktop.Observe {
			return func(caller invocation.Principal, request hub.ObserveRequest, sink hub.Sink) (*hub.Interest, error) {
				cancel()
				return observe(caller, request, sink)
			}
		})

		err := w.service.Watch(call, loadWatch(sessionOne))
		settle()

		assert.Equal(t, "CANCELLED", code(t, err))
		assert.Zero(t, w.pollers())
		assert.Zero(t, w.events.count())
		listed, err := w.service.ListSessions(window)
		require.NoError(t, err)
		assert.Empty(t, listed)
	})
}

// A window that cannot be admitted for the moment is told so, and may call again.
func TestAWatchKeepsTheRefusalOfItsSecondWindowCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatching(t)
		window, _ := w.realm.window(t)
		w.realm.answers = []error{nil, invocation.ErrBrowserWindowPending}

		err := w.service.Watch(window, loadWatch(sessionOne))

		assert.Equal(t, "UNAVAILABLE", code(t, err))
		require.NoError(t, w.service.Watch(window, loadWatch(sessionOne)))
		require.NoError(t, w.service.Close(window, sessionOne))
	})
}

// The admissions of a watch are kept for as long as it runs, so what their batch held is let go when they are made.
func TestAWatchReleasesItsAdmissionBatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatching(t)
		window, _ := w.realm.window(t)

		require.NoError(t, w.service.Watch(window, watchOf(sessionOne, subjectNamed("one"), `"load"`, currentWindow)))
		assert.Equal(t, 1, w.releasedBatches())
		require.NoError(t, w.service.Close(window, sessionOne))

		w.refused["two"] = apperror.ForResource(resourcev2.NewError("FORBIDDEN", "no"), "request")
		require.Error(t, w.service.Watch(window, watchOf(sessionOne, subjectNamed("two"), `"load"`, currentWindow)))
		assert.Equal(t, 2, w.releasedBatches(), "a refused call keeps nothing either")
	})
}

// untakeableFrame is a frame that the hub could give and a queue does not take: an event id that is not UTF-8.
func untakeableFrame(subject signals.QuerySubject) signals.Frame {
	frame := hubtest.EventsFrame(hubtest.Source(hubtest.Alpha), signals.Stream{}, subject, 946684800000000)
	frame.Meta.Seq = nil
	copy(frame.Fields[7].Blob, "\xff")
	return frame
}

// An answer that the queue will not take ends the session as failed and its interest with it; the session stays the window's.
func TestAnAnswerThatIsNotTakenClosesTheInterest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatching(t)
		w.provider.SetCatalog(signals.Catalog{Descriptors: []signals.Descriptor{{
			ID: "happened", Kind: signals.KindEvents, Display: "Happened", Source: hubtest.Source(hubtest.Alpha),
			Applies: signals.Applies{Connection: true, Targets: []signals.Target{{Provider: hubtest.Alpha, Type: "*"}}},
		}}})
		w.provider.OnQuery(func(_ context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
			return signals.QueryResponse{Frames: []signals.Frame{untakeableFrame(request.Subjects[0])}}, nil
		})
		window, _ := w.realm.window(t)

		require.NoError(t, w.service.Watch(window, watchOf(sessionOne, subjectOne, `"happened"`, rowsWindow)))
		settle()

		assert.Equal(t, "failed", w.events.end(sessionOne))
		assert.Zero(t, w.pollers())
		require.NoError(t, w.service.Close(window, sessionOne))
	})
}
