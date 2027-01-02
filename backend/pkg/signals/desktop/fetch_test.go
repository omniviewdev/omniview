package desktop_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/signals/desktop"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// watch and open start a session and leave its key out.
func (f *fixture) watch(ctx context.Context, request string) error {
	_, err := f.service.Watch(ctx, request)
	return err
}

func (f *fixture) open(ctx context.Context, request string) error {
	_, err := f.service.Open(ctx, request)
	return err
}

func (f *fixture) openLog(ctx context.Context, request string) error {
	_, err := f.service.OpenLog(ctx, request)
	return err
}

const fetchOver = 8 << 10

func fetching(request string) string {
	return strings.Replace(request, "{", `{"transport":"fetch",`, 1)
}

// notice is what a window is told of a payload that the session holds.
type notice struct {
	Seq   uint64 `json:"seq"`
	Type  string `json:"type"`
	Bytes int    `json:"bytes"`
}

func noticeOf(t *testing.T, payload string) notice {
	t.Helper()
	var out notice
	require.NoError(t, json.Unmarshal([]byte(payload), &out))
	return out
}

// emitted is what was sent to a window by a queue of its own.
type emitted struct {
	mu   sync.Mutex
	sent []string
}

func (e *emitted) emit(payload string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.sent = append(e.sent, payload)
}

func (e *emitted) all() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string{}, e.sent...)
}

func framesOfOne(frame signals.Frame) []signals.Frame { return []signals.Frame{frame} }

// topicsAndPayloads is everything that was sent to every window, as it was sent.
func (e *events) topicsAndPayloads() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []string
	for _, sent := range e.sent {
		out = append(out, sent.topic, sent.raw)
	}
	return out
}

func fetchQueue(t *testing.T) (*desktop.Queue, *emitted) {
	t.Helper()
	window := &emitted{}
	queue, err := desktop.NewQueue(desktop.QueueConfig{Emit: window.emit, Fetch: true})
	require.NoError(t, err)
	t.Cleanup(func() { queue.Close(); queue.Wait() })
	return queue, window
}

func TestOnlyALargePayloadIsFetched(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// size is the length of the payload of one answer of a line of n bytes, and what was sent of it.
		send := func(n int) (string, *desktop.Queue) {
			queue, window := fetchQueue(t)
			f := &feed{}
			require.True(t, queue.Answer(framesOfOne(f.one(t, strings.Repeat("x", n))), nil))
			synctest.Wait()
			sent := window.all()
			require.Len(t, sent, 1)
			return sent[0], queue
		}
		base, _ := send(100)
		at := 100 + fetchOver - len(base)

		small, queue := send(at)

		require.Len(t, small, fetchOver, "8 KiB goes as it is")
		assert.Contains(t, small, `"type":"answer"`)
		_, held := queue.Held(1)
		assert.False(t, held)

		large, queue := send(at + 1)

		assert.Equal(t, notice{Seq: 1, Type: "fetch", Bytes: fetchOver + 1}, noticeOf(t, large))
		assert.JSONEq(t, `{"seq":1,"type":"fetch","bytes":8193}`, large)
		payload, held := queue.Held(1)
		require.True(t, held)
		assert.Len(t, payload, fetchOver+1)
		assert.Contains(t, string(payload), `"type":"answer"`)
	})
}

func TestHeldPayloadsCountInTheBounds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := fetchQueue(t)
		f := &feed{}
		for range 30 {
			require.True(t, queue.Frame(longEvents(t, f, 900<<10)))
			synctest.Wait()
		}

		total, fetched := 0, 0
		for _, sent := range window.all() {
			if told := noticeOf(t, sent); told.Type == "fetch" {
				total, fetched = total+told.Bytes, fetched+1
			} else {
				require.LessOrEqual(t, len(sent), fetchOver)
			}
		}
		require.Positive(t, fetched)
		assert.LessOrEqual(t, total, 8<<20, "what is held and not acknowledged is bounded")
		assert.Less(t, fetched, 30)
		before := len(window.all())
		queue.Ack(noticeOf(t, window.all()[before-1]).Seq)
		synctest.Wait()
		assert.Greater(t, len(window.all()), before)
	})
}

func TestAnAckedPayloadIsGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := fetchQueue(t)
		f := &feed{}
		for _, text := range []string{"x", "y"} {
			require.True(t, queue.Frame(f.one(t, strings.Repeat(text, 2<<20))))
			synctest.Wait() // Or both may go in one payload.
		}
		var held []uint64
		for _, sent := range window.all() {
			if told := noticeOf(t, sent); told.Type == "fetch" {
				held = append(held, told.Seq)
			}
		}
		require.Len(t, held, 2)

		queue.Ack(held[0])

		_, first := queue.Held(held[0])
		_, second := queue.Held(held[1])
		assert.False(t, first)
		assert.True(t, second)
		queue.Close()
		_, second = queue.Held(held[1])
		assert.False(t, second, "a closed queue holds nothing")
	})
}

// routed is a live session over the payload route.
type routed struct {
	living
	handler http.Handler
	passed  int
}

func newRouted(t *testing.T) *routed {
	t.Helper()
	l := &routed{living: newLiving(t), handler: nil, passed: 0}
	l.handler = desktop.PayloadMiddleware(l.service)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		l.passed++
		w.WriteHeader(http.StatusTeapot)
	}))
	return l
}

// written keeps what it was given to write, itself and not a copy. It has no WriteString, as Wails' writer has none.
type written struct {
	http.ResponseWriter
	given [][]byte
}

func (w *written) Write(body []byte) (int, error) {
	w.given = append(w.given, body)
	return len(body), nil
}

// A held payload is as long as a payload may be, and Wails' writer has no WriteString: io.WriteString would copy it for each request.
func TestAHeldPayloadIsNotCopiedForARequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newRouted(t)
		window, _ := l.realm.window(t)
		key := l.hold(window, t, sessionOne)
		var given [][]byte
		for range 2 {
			request := httptest.NewRequest(http.MethodGet, pathOf(sessionOne, heldSeq), nil)
			request.Header.Add("X-Omniview-Signals-Key", key)
			recorded := httptest.NewRecorder()
			response := &written{ResponseWriter: recorded, given: nil}
			l.handler.ServeHTTP(response, request)
			require.Equal(t, http.StatusOK, recorded.Code)
			require.Len(t, response.given, 1)
			given = append(given, response.given[0])
		}
		assert.Same(t, &given[0][0], &given[1][0], "each request is given the payload that is held")
	})
}

// heldSeq is the number of the payload that a session of hold holds: the one before it has a line that goes in its event.
const heldSeq = 2

// hold opens a session for the window that has one payload to be fetched, and returns its key.
func (l *routed) hold(window context.Context, t *testing.T, session string) string {
	t.Helper()
	key, err := l.service.OpenLog(window, fetching(linesOpen(session)))
	require.NoError(t, err)
	settle()
	sessions := l.stream.Sessions()
	send(t, sessions[len(sessions)-1], "short")
	settle()
	send(t, sessions[len(sessions)-1], strings.Repeat("l", 2<<20))
	settle()
	told := l.events.of(session)
	require.GreaterOrEqual(t, len(told), heldSeq)
	require.Equal(t, "fetch", told[heldSeq-1]["type"])
	return key.Key
}

func (l *routed) ask(method, target string, keys ...string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, target, nil)
	for _, key := range keys {
		request.Header.Add("X-Omniview-Signals-Key", key)
	}
	response := httptest.NewRecorder()
	l.handler.ServeHTTP(response, request)
	return response
}

func pathOf(session string, seq uint64) string {
	return "/_/signals/" + session + "/" + strconv.FormatUint(seq, 10)
}

// same asserts that the answer is the one that says nothing: it is the same for everything that is not held for the asker.
func (l *routed) refused(t *testing.T, name string, response *httptest.ResponseRecorder) {
	t.Helper()
	nothing := l.ask(http.MethodGet, pathOf(sessionNamed(999), 1))
	assert.Equal(t, http.StatusNotFound, response.Code, name)
	assert.Equal(t, nothing.Body.String(), response.Body.String(), name)
	assert.Equal(t, nothing.Header(), response.Header(), name)
}

func TestAHeldPayloadIsReadWithTheSessionsKey(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newRouted(t)
		window, _ := l.realm.window(t)
		key := l.hold(window, t, sessionOne)

		response := l.ask(http.MethodGet, pathOf(sessionOne, heldSeq), key)

		require.Equal(t, http.StatusOK, response.Code)
		body, err := io.ReadAll(response.Body)
		require.NoError(t, err)
		var read logPayload
		require.NoError(t, json.Unmarshal(body, &read))
		assert.Len(t, read.Lines.Texts, 1)
		told, isNumber := l.events.of(sessionOne)[heldSeq-1]["bytes"].(float64)
		require.True(t, isNumber)
		assert.Len(t, body, int(told))
		assert.Equal(t, http.Header{
			"Cache-Control": {"no-store"}, "X-Content-Type-Options": {"nosniff"}, "Content-Type": {"application/json"},
			"Content-Length": {strconv.Itoa(len(body))},
		}, response.Header())
		assert.Equal(t, http.StatusOK, l.ask(http.MethodGet, pathOf(sessionOne, heldSeq), key).Code, "it is held until it is acknowledged")
		assert.Len(t, key, 43, "32 bytes, in the address-safe alphabet of base64")
		require.NoError(t, l.service.Close(window, sessionOne))
	})
}

func TestAWrongKeyAnUnknownSessionAndAnUnknownSeqAreOneAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newRouted(t)
		window, _ := l.realm.window(t)
		key := l.hold(window, t, sessionOne)
		other := l.hold(window, t, sessionTwo)
		require.NoError(t, l.watch(window, loadWatch(sessionNamed(7))))
		settle()
		assert.NotEqual(t, key, other)
		path := pathOf(sessionOne, heldSeq)
		require.Equal(t, http.StatusOK, l.ask(http.MethodGet, path, key).Code)

		for name, response := range map[string]*httptest.ResponseRecorder{
			"no key":                     l.ask(http.MethodGet, path),
			"an empty key":               l.ask(http.MethodGet, path, ""),
			"a wrong key":                l.ask(http.MethodGet, path, strings.Repeat("A", 43)),
			"a part of the key":          l.ask(http.MethodGet, path, key[:42]),
			"the key of another session": l.ask(http.MethodGet, path, other),
			"two keys":                   l.ask(http.MethodGet, path, key, key),
			"an unknown session":         l.ask(http.MethodGet, pathOf(sessionNamed(8), heldSeq), key),
			"a seq that was not held":    l.ask(http.MethodGet, pathOf(sessionOne, 1), key),
			"an unknown seq":             l.ask(http.MethodGet, pathOf(sessionOne, 3), key),
			"an inline session":          l.ask(http.MethodGet, pathOf(sessionNamed(7), 1), ""),
			"seq zero":                   l.ask(http.MethodGet, pathOf(sessionOne, 0), key),
			"a padded seq":               l.ask(http.MethodGet, "/_/signals/"+sessionOne+"/02", key),
			"a signed seq":               l.ask(http.MethodGet, "/_/signals/"+sessionOne+"/+2", key),
			"a negative seq":             l.ask(http.MethodGet, "/_/signals/"+sessionOne+"/-2", key),
			"a long seq":                 l.ask(http.MethodGet, "/_/signals/"+sessionOne+"/99999999999999999999", key),
			"no seq":                     l.ask(http.MethodGet, "/_/signals/"+sessionOne, key),
			"a trailing slash":           l.ask(http.MethodGet, path+"/", key),
			"something after":            l.ask(http.MethodGet, path+"/x", key),
			"an encoded slash":           l.ask(http.MethodGet, "/_/signals/"+sessionOne+"%2F2", key),
			"an encoded digit":           l.ask(http.MethodGet, "/_/signals/"+sessionOne+"/%32", key),
			"a doubled slash":            l.ask(http.MethodGet, "/_/signals//"+sessionOne+"/2", key),
			"a path with dots":           l.ask(http.MethodGet, "/_/plugins/../signals/"+sessionOne+"/2", key),
			"a query":                    l.ask(http.MethodGet, path+"?x=1", key),
			"an empty query":             l.ask(http.MethodGet, path+"?", key),
			"the route alone":            l.ask(http.MethodGet, "/_/signals", key),
		} {
			l.refused(t, name, response)
		}
		assert.Zero(t, l.passed, "nothing of the route is left to another handler")
		require.NoError(t, l.service.ServiceShutdown())
	})
}

func TestOtherMethodsAreRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newRouted(t)
		window, _ := l.realm.window(t)
		key := l.hold(window, t, sessionOne)

		for _, method := range []string{
			http.MethodHead, http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch, http.MethodOptions, http.MethodTrace,
		} {
			response := l.ask(method, pathOf(sessionOne, heldSeq), key)
			assert.Equal(t, http.StatusNotFound, response.Code, method)
			assert.Empty(t, response.Header().Get("Access-Control-Allow-Origin"), method)
			assert.NotContains(t, response.Body.String(), "llll", method)
		}
		ranged := httptest.NewRequest(http.MethodGet, pathOf(sessionOne, heldSeq), nil)
		ranged.Header.Set("X-Omniview-Signals-Key", key)
		ranged.Header.Set("Range", "bytes=0-9")
		ranged.Header.Set("If-None-Match", "*")
		ranged.Header.Set("Origin", "http://elsewhere")
		response := httptest.NewRecorder()
		l.handler.ServeHTTP(response, ranged)
		assert.Equal(t, http.StatusOK, response.Code, "no range and no condition is honoured")
		assert.Greater(t, response.Body.Len(), fetchOver)
		assert.Empty(t, response.Header().Get("Access-Control-Allow-Origin"))

		assert.Equal(t, http.StatusTeapot, l.ask(http.MethodGet, "/_/plugins/alpha/assets/a.js").Code)
		assert.Equal(t, http.StatusTeapot, l.ask(http.MethodGet, "/_/signalsother").Code)
		assert.Equal(t, 2, l.passed)
		require.NoError(t, l.service.Close(window, sessionOne))
	})
}

func TestAClosedWindowFreesItsPayloads(t *testing.T) {
	for name, end := range map[string]func(*routed, context.Context, func()){
		"ack":      func(l *routed, window context.Context, _ func()) { _ = l.service.Ack(window, sessionOne, heldSeq) },
		"close":    func(l *routed, window context.Context, _ func()) { _ = l.service.Close(window, sessionOne) },
		"retire":   func(_ *routed, _ context.Context, retire func()) { retire() },
		"shutdown": func(l *routed, _ context.Context, _ func()) { _ = l.service.ServiceShutdown() },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newRouted(t)
				window, scope := l.realm.window(t)
				key := l.hold(window, t, sessionOne)

				require.Equal(t, http.StatusOK, l.ask(http.MethodGet, pathOf(sessionOne, heldSeq), key).Code)

				end(l, window, func() { l.realm.retire(scope) })
				settle()

				l.refused(t, name, l.ask(http.MethodGet, pathOf(sessionOne, heldSeq), key))
			})
		})
	}
}

// A window that reads slowly keeps the bytes that it is reading, and nothing of the session.
func TestASlowReadHoldsNothingOfTheSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newRouted(t)
		window, _ := l.realm.window(t)
		key := l.hold(window, t, sessionOne)
		slow := &stalled{ResponseRecorder: httptest.NewRecorder(), gate: make(chan struct{})}
		request := httptest.NewRequest(http.MethodGet, pathOf(sessionOne, heldSeq), nil)
		request.Header.Set("X-Omniview-Signals-Key", key)
		reading := inBackground(func() error { l.handler.ServeHTTP(slow, request); return nil })
		require.False(t, finished(reading))

		require.NoError(t, l.service.Close(window, sessionOne))
		require.NoError(t, l.service.ServiceShutdown())
		close(slow.gate)
		require.NoError(t, <-reading)

		assert.Greater(t, slow.Body.Len(), 1<<20, "the whole payload")
	})
}

// stalled is a response whose reader takes nothing until its gate is closed.
type stalled struct {
	*httptest.ResponseRecorder
	gate chan struct{}
}

func (s *stalled) Write(p []byte) (int, error) {
	<-s.gate
	return s.ResponseRecorder.Write(p)
}

func (s *stalled) WriteString(p string) (int, error) {
	<-s.gate
	return s.ResponseRecorder.WriteString(p)
}

func TestTheKeyIsInNoEventAndNoError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newRouted(t)
		window, _ := l.realm.window(t)
		other, _ := l.realm.window(t)
		key := l.hold(window, t, sessionOne)

		_, taken := l.service.OpenLog(other, fetching(linesOpen(sessionOne)))
		ack := l.service.Ack(other, sessionOne, 1)
		listed, err := l.service.ListSessions(window)
		require.NoError(t, err)
		require.NoError(t, l.service.Close(window, sessionOne))

		sent, err := json.Marshal([]any{l.events.topicsAndPayloads(), listed, taken.Error(), ack.Error()})
		require.NoError(t, err)
		require.NotEmpty(t, key)
		assert.NotContains(t, string(sent), key)
	})
}

func TestATransportThatIsNotOneIsRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newRouted(t)
		window, _ := l.realm.window(t)
		for _, transport := range []string{"other", "FETCH", strings.Repeat("f", 4096)} {
			_, err := l.service.OpenLog(window, strings.Replace(linesOpen(sessionOne), "{", `{"transport":"`+transport+`",`, 1))
			assert.Contains(t, []string{"INVALID_REQUEST", "RESOURCE_LIMIT"}, code(t, err))
		}
		for _, transport := range []string{"", "inline"} {
			key, err := l.service.OpenLog(window, strings.Replace(linesOpen(sessionOne), "{", `{"transport":"`+transport+`",`, 1))
			require.NoError(t, err)
			assert.Empty(t, key.Key, "an inline session has no key")
			require.NoError(t, l.service.Close(window, sessionOne))
		}
	})
}
