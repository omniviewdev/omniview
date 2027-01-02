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

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// living is a watching fixture whose provider serves live sessions.
type living struct {
	watching
	stream *hubtest.StreamFake
}

func newLiving(t *testing.T) living {
	t.Helper()
	r, sent, stream := newRealm(), &events{}, hubtest.NewStreamFake()
	f := newFixture(t, options{windows: r, retired: r.onRetire, emit: sent.emit, stream: stream})
	t.Cleanup(func() { assert.NoError(t, f.service.ServiceShutdown()) }) // Each log that is open has a goroutine that reads it.
	return living{watching: watching{fixture: f, realm: r, events: sent}, stream: stream}
}

func openOf(session, subject, signal string) string {
	return `{"session":"` + session + `","subject":` + subject + `,"signal":"` + signal + `","follow":true}`
}

func linesOpen(session string) string { return openOf(session, subjectOne, "lines") }

// session is the provider's side of the n'th session that was opened.
func (l living) provided(t *testing.T, n int) *hubtest.Session {
	t.Helper()
	sessions := l.stream.Sessions()
	require.Greater(t, len(sessions), n)
	return sessions[n]
}

// send has the provider send a frame of lines of one source.
func send(t *testing.T, provided *hubtest.Session, bodies ...string) {
	t.Helper()
	frame := hubtest.LogsFrame(hubtest.Source(hubtest.Alpha), provided.Sink.Next(), provided.Request.Origin, "main", bodies...)
	require.NoError(t, provided.Sink.Send(provided.Context, frame))
}

// logPayload is a payload of a log as the window reads it.
type logPayload struct {
	Seq   uint64 `json:"seq"`
	Type  string `json:"type"`
	Late  bool   `json:"late"`
	State *struct {
		Fresh   bool   `json:"fresh"`
		Status  string `json:"status"`
		Cause   string `json:"cause"`
		Opening *struct {
			Ready int `json:"ready"`
			Of    int `json:"of"`
		} `json:"opening"`
		Sources []struct {
			N       uint32 `json:"n"`
			ID      string `json:"id"`
			State   string `json:"state"`
			Replay  string `json:"replay"`
			Retired bool   `json:"retired"`
		} `json:"sources"`
		Gone    []uint32       `json:"gone"`
		Summary map[string]any `json:"summary"`
	} `json:"state"`
	Lines *logLines `json:"lines"`
}

type logLines struct {
	First   uint64   `json:"first"`
	Levels  string   `json:"levels"`
	Flags   string   `json:"flags"`
	Sources []uint32 `json:"sources"`
	Times   []*int64 `json:"times"`
	Texts   []string `json:"texts"`
	Spans   []string `json:"spans"`
}

// logOf are the payloads of a log that were sent on the session's topic, a notice of one that is held left out.
func (e *events) logOf(t *testing.T, session string) []logPayload {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	var payloads []logPayload
	for _, one := range e.sent {
		if one.topic != "signals/"+session || one.payload["type"] != "log" {
			continue
		}
		var read logPayload
		require.NoError(t, json.Unmarshal([]byte(one.raw), &read), one.raw)
		payloads = append(payloads, read)
	}
	return payloads
}

// texts are those of the lines that were sent on the session's topic, each behind its number when it is not the next.
func (e *events) texts(t *testing.T, session string) []string {
	t.Helper()
	var texts []string
	next := uint64(1)
	for _, payload := range e.logOf(t, session) {
		if payload.State != nil && payload.State.Fresh {
			next = 1
			texts = append(texts, "another log")
		}
		if payload.Lines == nil {
			continue
		}
		for i, text := range payload.Lines.Texts {
			if number := payload.Lines.First + uint64(i); number != next {
				text = strconv.FormatUint(number, 10) + " " + text
				next = number
			}
			next++
			texts = append(texts, text)
		}
	}
	return texts
}

// logEnd is why the window was told that the log ended, and empty when it was not.
func (e *events) logEnd(t *testing.T, session string) string {
	t.Helper()
	cause := ""
	for _, payload := range e.logOf(t, session) {
		if payload.State != nil {
			require.Equal(t, payload.State.Cause != "", payload.State.Status == "ended")
			cause = payload.State.Cause
		}
	}
	return cause
}

func TestLinesArriveWithTheirSourceDescribedFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		require.NoError(t, l.openLog(window, linesOpen(sessionOne)))

		send(t, l.provided(t, 0), "first", "second")
		settle()

		sent := l.events.logOf(t, sessionOne)
		require.Len(t, sent, 1)
		require.Len(t, sent[0].State.Sources, 1, "the first payload describes the source that its lines name")
		assert.Equal(t, "main", sent[0].State.Sources[0].ID)
		assert.Equal(t, []uint32{sent[0].State.Sources[0].N, sent[0].State.Sources[0].N}, sent[0].Lines.Sources)
		assert.Equal(t, []string{"first", "second"}, sent[0].Lines.Texts)
		listed, err := l.service.ListSessions(window)
		require.NoError(t, err)
		assert.Equal(t, []desktop.Session{{ID: sessionOne}}, listed)
		require.NoError(t, l.service.Close(window, sessionOne))
	})
}

func TestALineIsTheTextTheSourceWroteWithoutItsColorCodes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		require.NoError(t, l.openLog(window, linesOpen(sessionOne)))
		// Nothing else is escaped away or redacted for a window. What is not UTF-8 is replaced.
		send(t, l.provided(t, 0), "<script>\x1b[31m token=plugin-secret\x1b[0m\t\xff")
		settle()

		assert.Equal(t, []string{"<script> token=plugin-secret\t\ufffd"}, l.events.texts(t, sessionOne))
		require.NoError(t, l.service.Close(window, sessionOne))
	})
}

func TestASessionOutlivesTheCallThatOpenedIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		call, cancel := context.WithCancel(window)

		require.NoError(t, l.openLog(call, linesOpen(sessionOne)))
		cancel()
		settle()
		require.NoError(t, l.provided(t, 0).Context.Err())
		send(t, l.provided(t, 0), "after")
		settle()

		assert.Equal(t, []string{"after"}, l.events.texts(t, sessionOne))
		require.NoError(t, l.service.Close(window, sessionOne))
	})
}

func TestCloseSendsTheWindowNothingMoreOfALiveSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		require.NoError(t, l.openLog(window, linesOpen(sessionOne)))
		provided := l.provided(t, 0)

		require.NoError(t, l.service.Close(window, sessionOne))
		frame := hubtest.LogsFrame(hubtest.Source(hubtest.Alpha), provided.Sink.Next(), provided.Request.Origin, "main", "late")
		require.ErrorIs(t, provided.Sink.Send(t.Context(), frame), signals.ErrSessionEnded)
		settle()

		assert.Zero(t, l.events.count())
		require.Error(t, provided.Context.Err())
		assert.Equal(t, 1, provided.Closes())
	})
}

func TestARetiredWindowLosesItsLiveSessions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, scope := l.realm.window(t)
		require.NoError(t, l.openLog(window, linesOpen(sessionOne)))

		l.realm.retire(scope)
		settle()

		assert.Equal(t, 1, l.provided(t, 0).Closes())
		assert.Zero(t, l.events.count())
		other, _ := l.realm.window(t)
		require.NoError(t, l.openLog(other, linesOpen(sessionOne)))
		require.NoError(t, l.service.Close(other, sessionOne))
	})
}

func TestAResetOrAChangedConnectionEndsTheSessionAfterWhatWasTaken(t *testing.T) {
	for connection, cause := range map[string]string{"": "restarted", "a": "reconfigured"} {
		t.Run(cause, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newLiving(t)
				window, _ := l.realm.window(t)
				require.NoError(t, l.openLog(window, linesOpen(sessionOne)))
				send(t, l.provided(t, 0), "taken")

				l.hub.Retire(hubtest.Alpha, connection)
				settle()

				assert.Equal(t, []string{"taken"}, l.events.texts(t, sessionOne))
				assert.Equal(t, cause, l.events.logEnd(t, sessionOne))
				require.NoError(t, l.service.Close(window, sessionOne))
			})
		})
	}
}

func TestTheProvidersEndMessageIsNotSent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		require.NoError(t, l.openLog(window, linesOpen(sessionOne)))
		provided := l.provided(t, 0)

		require.NoError(t, provided.Sink.Report(provided.Context, signals.SessionEvent{
			Kind: signals.SessionEnded, Cause: signals.EndFailed, Message: "plugin-said-this",
		}))
		settle()

		sent, err := json.Marshal(l.events.of(sessionOne))
		require.NoError(t, err)
		assert.Equal(t, "failed", l.events.logEnd(t, sessionOne))
		assert.NotContains(t, string(sent), "plugin-said-this")
		require.NoError(t, l.service.Close(window, sessionOne))
	})
}

func TestDroppedIsAbsentWhenUnknown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		require.NoError(t, l.openLog(window, linesOpen(sessionOne)))
		provided, none := l.provided(t, 0), 0
		summary := signals.Summary{Streaming: 1, Limit: 20, Ceiling: 100, Revision: 1}

		require.NoError(t, provided.Sink.Report(provided.Context, signals.SessionEvent{Kind: signals.SessionSummary, Summary: summary}))
		settle()
		require.NoError(t, l.service.Ack(window, sessionOne, 1))
		summary.Dropped, summary.Revision = &none, 2
		require.NoError(t, provided.Sink.Report(provided.Context, signals.SessionEvent{Kind: signals.SessionSummary, Summary: summary}))
		settle()

		sent := l.events.logOf(t, sessionOne)
		require.Len(t, sent, 2)
		assert.NotContains(t, sent[0].State.Summary, "dropped")
		assert.Contains(t, sent[1].State.Summary, "dropped", "a source that knows that nothing was dropped says so")
		require.NoError(t, l.service.Close(window, sessionOne))
	})
}

func TestAnUnstreamedSignalIsUnsupported(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)

		err := l.openLog(window, openOf(sessionOne, subjectOne, "load"))

		assert.Equal(t, "UNSUPPORTED", code(t, err))
		_, err = l.service.Open(window, linesOpen(sessionOne))
		assert.Equal(t, "UNSUPPORTED", code(t, err), "a log is read through OpenLog alone")
		assert.Empty(t, l.stream.Sessions())
		require.NoError(t, l.openLog(window, linesOpen(sessionOne)), "nothing of the refused one is held")
		require.NoError(t, l.service.Close(window, sessionOne))
	})
}

func TestASessionOvertakenDuringOpenIsNotFound(t *testing.T) {
	for name, during := range map[string]func(living, context.Context, *invocation.Scope){
		"closed":  func(l living, window context.Context, _ *invocation.Scope) { _ = l.service.Close(window, sessionOne) },
		"retired": func(l living, _ context.Context, scope *invocation.Scope) { l.realm.retire(scope) },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newLiving(t)
				window, scope := l.realm.window(t)
				l.stream.OnOpen(func(ctx context.Context, _ *hubtest.Session) error {
					during(l, window, scope)
					<-ctx.Done()
					return ctx.Err()
				})

				err := l.openLog(window, linesOpen(sessionOne))
				settle()

				assert.Equal(t, "NOT_FOUND", code(t, err))
				assert.Zero(t, l.events.count())
				other, _ := l.realm.window(t)
				listed, err := l.service.ListSessions(other)
				require.NoError(t, err)
				assert.Empty(t, listed)
			})
		})
	}
}

// The provider may answer all the same: what it made is closed.
func TestASessionClosedWhileTheProviderAnswersIsClosedAtTheProvider(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		l.stream.OnOpen(func(context.Context, *hubtest.Session) error {
			return l.service.Close(window, sessionOne)
		})

		err := l.openLog(window, linesOpen(sessionOne))
		settle()

		assert.Equal(t, "NOT_FOUND", code(t, err))
		assert.Equal(t, 1, l.provided(t, 0).Closes())
	})
}

func TestACancelledOpenStartsNoSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		call, cancel := context.WithCancel(window)
		l.stream.OnOpen(func(ctx context.Context, _ *hubtest.Session) error {
			cancel()
			<-ctx.Done()
			return ctx.Err()
		})

		err := l.openLog(call, linesOpen(sessionOne))
		settle()

		assert.Equal(t, "CANCELLED", code(t, err))
		listed, err := l.service.ListSessions(window)
		require.NoError(t, err)
		assert.Empty(t, listed)
	})
}

func TestShutdownEndsAnOpenThatWaitsForItsProvider(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		l.stream.OnOpen(func(ctx context.Context, _ *hubtest.Session) error {
			<-ctx.Done()
			return ctx.Err()
		})
		opening := inBackground(func() error { return l.openLog(window, linesOpen(sessionOne)) })
		require.False(t, finished(opening))

		require.NoError(t, l.service.ServiceShutdown())

		assert.Equal(t, "NOT_FOUND", code(t, <-opening))
		assert.Equal(t, "UNAVAILABLE", code(t, l.openLog(window, linesOpen(sessionTwo))))
	})
}

// asking is the access rules, with a step before each answer.
type asking struct{ before func() }

func (a asking) Permits(caller invocation.Principal, key access.Key) bool {
	a.before()
	return hubtest.Policy(nil).Permits(caller, key)
}

// A plugin that starts again after the admission of the reference, and before the hub holds its reader, is told nothing of it.
func TestAReferenceThatIsNoLongerCurrentOpensNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, sent, stream := newRealm(), &events{}, hubtest.NewStreamFake()
		var restart sync.Once
		var f *fixture
		admitted := false
		f = newFixture(t, options{
			windows: r, retired: r.onRetire, emit: sent.emit, stream: stream,
			policy: asking{before: func() {
				if admitted {
					restart.Do(func() {
						f.restart()
						f.hub.Retire(hubtest.Alpha, "")
					})
				}
			}},
		})
		f.admitting = func(string) { admitted = true }
		stream.OnOpen(func(ctx context.Context, provided *hubtest.Session) error {
			frame := hubtest.LogsFrame(hubtest.Source(hubtest.Alpha), provided.Sink.Next(), provided.Request.Origin, "main", "stale")
			_ = provided.Sink.Send(ctx, frame)
			return nil
		})
		window, _ := r.window(t)

		err := f.openLog(window, linesOpen(sessionOne))
		settle()

		assert.Equal(t, "UNAVAILABLE", code(t, err))
		assert.Empty(t, stream.Sessions(), "the provider is not told of the reference")
		assert.Zero(t, sent.count())
	})
}

// nobody is access rules that permit nothing.
type nobody struct{}

func (nobody) Permits(invocation.Principal, access.Key) bool { return false }

// A window that may not read the connection is refused before the provider is asked.
func TestAConnectionThatIsNotPermittedIsNeverOpened(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, stream := newRealm(), hubtest.NewStreamFake()
		f := newFixture(t, options{windows: r, retired: r.onRetire, stream: stream, policy: nobody{}})
		window, _ := r.window(t)

		err := f.openLog(window, linesOpen(sessionOne))

		assert.Equal(t, "FORBIDDEN", code(t, err))
		assert.Empty(t, stream.Sessions())
	})
}

// The admission of a reference reads a catalog, which may not answer. Whatever ends the session ends that read, and so does the time that an open has.
func TestASessionThatIsBeingAdmittedIsEndedByWhatEndsIt(t *testing.T) {
	for name, test := range map[string]struct {
		end  func(living, context.Context, *invocation.Scope)
		code string
	}{
		"close":    {func(l living, window context.Context, _ *invocation.Scope) { _ = l.service.Close(window, sessionOne) }, "NOT_FOUND"},
		"retire":   {func(l living, _ context.Context, scope *invocation.Scope) { l.realm.retire(scope) }, "NOT_FOUND"},
		"shutdown": {func(l living, _ context.Context, _ *invocation.Scope) { _ = l.service.ServiceShutdown() }, "NOT_FOUND"},
		"deadline": {func(living, context.Context, *invocation.Scope) {}, "TIMEOUT"},
	} {
		for method, start := range map[string]func(living, context.Context) error{
			"open":  func(l living, ctx context.Context) error { return l.openLog(ctx, linesOpen(sessionOne)) },
			"watch": func(l living, ctx context.Context) error { return l.watch(ctx, loadWatch(sessionOne)) },
		} {
			t.Run(method+" "+name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					l := newLiving(t)
					window, scope := l.realm.window(t)
					l.reading = func(ctx context.Context) error {
						<-ctx.Done()
						return ctx.Err()
					}
					call, giveUp := context.WithCancel(window)
					defer giveUp()
					starting := inBackground(func() error { return start(l, call) })
					require.False(t, finished(starting))

					ending := inBackground(func() error { test.end(l, window, scope); return nil })
					if test.code == "TIMEOUT" {
						time.Sleep(hub.OpenDeadline)
					}

					require.True(t, finished(starting), "the call still waits for its admission")
					assert.Equal(t, test.code, code(t, <-starting))
					require.NoError(t, <-ending)
					assert.Zero(t, l.pollers())
					assert.Empty(t, l.stream.Sessions())
				})
			})
		}
	}
}

func TestALineThatArrivesBeforeTheOpenIsAnsweredIsNotLost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		l.stream.OnOpen(func(ctx context.Context, provided *hubtest.Session) error {
			frame := hubtest.LogsFrame(hubtest.Source(hubtest.Alpha), provided.Sink.Next(), provided.Request.Origin, "main", "early")
			return provided.Sink.Send(ctx, frame)
		})

		require.NoError(t, l.openLog(window, linesOpen(sessionOne)))
		settle()

		assert.Equal(t, []string{"early"}, l.events.texts(t, sessionOne))
		require.NoError(t, l.service.Close(window, sessionOne))
	})
}

func TestASelectionThatIsNotNamedChangesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		require.NoError(t, l.openLog(window, linesOpen(sessionOne)))
		var asked []signals.Selection
		l.provided(t, 0).OnUpdate = func(_ context.Context, selection signals.Selection) (signals.SelectionResult, error) {
			asked = append(asked, selection)
			return signals.SelectionResult{Revision: 2, Limit: 20}, nil
		}

		for _, request := range []string{`{}`, `{"selection":null}`} {
			_, err := l.service.UpdateSelection(window, sessionOne, request)
			assert.Equal(t, "INVALID_REQUEST", code(t, err), request)
		}
		assert.Empty(t, asked)
		_, err := l.service.UpdateSelection(window, sessionOne, `{"selection":{"include":[]}}`)
		require.NoError(t, err)
		require.Len(t, asked, 1)
		assert.Empty(t, asked[0].Include, "an empty selection selects none")
		require.NoError(t, l.service.Close(window, sessionOne))
	})
}

func TestAnOpenRequestIsBoundedBeforeAnyPluginIsAsked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		with := func(member string) string { return strings.Replace(linesOpen(sessionOne), "{", "{"+member+",", 1) }
		list := func(n int, one string) string { return strings.TrimSuffix(strings.Repeat(one+",", n), ",") }
		long := func(n int) string { return `"` + strings.Repeat("x", n) + `"` }
		for name, test := range map[string]struct{ request, code string }{
			"rules":     {with(`"selection":{"rules":[` + list(signals.MaxSelectionRules+1, `{}`) + `]}`), "RESOURCE_LIMIT"},
			"filters":   {with(`"selection":{"rules":[{"where":[` + list(signals.MaxRuleFilters+1, `{}`) + `]}]}`), "RESOURCE_LIMIT"},
			"values":    {with(`"selection":{"rules":[{"where":[{"values":[` + list(signals.MaxFilterValues+1, `""`) + `]}]}]}`), "RESOURCE_LIMIT"},
			"included":  {with(`"selection":{"include":[` + list(signals.MaxSelectionRefs+1, `"a"`) + `]}`), "RESOURCE_LIMIT"},
			"excluded":  {with(`"selection":{"exclude":[` + list(signals.MaxSelectionRefs+1, `"a"`) + `]}`), "RESOURCE_LIMIT"},
			"a long id": {with(`"selection":{"include":[` + long(signals.MaxSourceIDBytes+1) + `]}`), "RESOURCE_LIMIT"},
			"a text":    {with(`"selection":{"rules":[{"text":` + long(signals.MaxSelectionTextBytes+1) + `}]}`), "RESOURCE_LIMIT"},
			"a signal":  {openOf(sessionOne, subjectOne, strings.Repeat("x", signals.MaxNameBytes+1)), "RESOURCE_LIMIT"},
			"no id":     {openOf("x", subjectOne, "lines"), "INVALID_REQUEST"},
			"a member":  {with(`"carrier":"inline"`), "INVALID_REQUEST"},
			"a tail":    {with(`"tail":-1`), "INVALID_REQUEST"},
		} {
			assert.Equal(t, test.code, code(t, l.openLog(window, test.request)), name)
		}
		assert.Empty(t, l.stream.Sessions())
		listed, err := l.service.ListSessions(window)
		require.NoError(t, err)
		assert.Empty(t, listed)
	})
}

func TestTheSelectionThatIsAskedForIsTheProviders(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		require.NoError(t, l.openLog(window, linesOpen(sessionOne)))
		assert.Equal(t, signals.DefaultSelection(), l.provided(t, 0).Request.Selection, "a request that names none asks for the defaults")
		require.NoError(t, l.service.Close(window, sessionOne))

		request := strings.Replace(linesOpen(sessionOne), "{",
			`{"selection":{"rules":[{"text":"web","where":[{"key":"part","values":["main"],"not":true}]}],"include":["one"],"limit":3},`+
				`"since":5,"tail":7,"previous":true,`, 1)
		require.NoError(t, l.openLog(window, request))

		asked := l.provided(t, 1).Request
		assert.Equal(t, signals.Selection{
			Rules:   []signals.SourceRule{{Text: "web", Where: []signals.DimensionFilter{{Key: "part", Values: []string{"main"}, Not: true}}}},
			Include: []string{"one"}, Limit: 3,
		}, asked.Selection)
		assert.EqualValues(t, 5, asked.Since)
		assert.EqualValues(t, 7, asked.Tail)
		assert.True(t, asked.Follow)
		assert.True(t, asked.Previous)
		require.NoError(t, l.service.Close(window, sessionOne))
	})
}

func TestTheCallsOfASessionGoToItsProvider(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		require.NoError(t, l.openLog(window, linesOpen(sessionOne)))
		provided, two := l.provided(t, 0), 2
		var selected signals.Selection
		var asked signals.SourcesRequest
		var values signals.FacetValuesRequest
		provided.OnUpdate = func(_ context.Context, selection signals.Selection) (signals.SelectionResult, error) {
			selected = selection
			return signals.SelectionResult{Revision: 4, Limit: 9}, nil
		}
		provided.OnListSources = func(_ context.Context, request signals.SourcesRequest) (signals.SourcePage, error) {
			asked = request
			return signals.SourcePage{
				Sources: []signals.SourceInfo{{ID: "main", Label: "Main", State: signals.StateStreaming, Selected: true}},
				Next:    "more", Revision: 4, Total: &two,
				Facets: []signals.Facet{{Key: "part", Values: []signals.FacetValue{{Value: "main", Count: &two}}, More: true}},
			}, nil
		}
		provided.OnListFacetValues = func(_ context.Context, request signals.FacetValuesRequest) (signals.FacetValuePage, error) {
			values = request
			return signals.FacetValuePage{Values: []signals.FacetValue{{Value: "main"}}, Next: ""}, nil
		}

		applied, err := l.service.UpdateSelection(window, sessionOne, `{"selection":{"include":["main"],"limit":9}}`)
		require.NoError(t, err)
		page, err := l.service.ListSources(window, sessionOne, `{"text":"ma","states":["streaming"],"limit":1}`)
		require.NoError(t, err)
		facets, err := l.service.ListFacetValues(window, sessionOne, `{"key":"part","text":"m","limit":1}`)
		require.NoError(t, err)

		assert.Equal(t, signals.Selection{Include: []string{"main"}, Limit: 9}, selected)
		assert.Equal(t, signals.SourcesRequest{Text: "ma", States: []signals.SourceState{signals.StateStreaming}, Limit: 1}, asked)
		assert.Equal(t, signals.FacetValuesRequest{Key: "part", Text: "m", Limit: 1}, values)
		assert.Equal(t, &desktop.SelectionAnswer{Revision: 4, Limit: 9}, applied)
		golden(t, "sources.json", page)
		golden(t, "facet_values.json", facets)
		require.NoError(t, l.service.Close(window, sessionOne))
	})
}

func TestACallOfASessionThatIsNotTheCallersLiveOneReachesNoProvider(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		other, _ := l.realm.window(t)
		require.NoError(t, l.openLog(window, linesOpen(sessionOne)))
		require.NoError(t, l.watch(window, loadWatch(sessionTwo)))
		var reached sync.Once
		called := false
		l.provided(t, 0).OnListSources = func(context.Context, signals.SourcesRequest) (signals.SourcePage, error) {
			reached.Do(func() { called = true })
			return signals.SourcePage{}, nil
		}
		calls := func(ctx context.Context, id string) map[string]error {
			_, update := l.service.UpdateSelection(ctx, id, `{"selection":{}}`)
			_, list := l.service.ListSources(ctx, id, `{}`)
			_, facets := l.service.ListFacetValues(ctx, id, `{"key":"part"}`)
			return map[string]error{"update": update, "list": list, "facets": facets}
		}

		foreign, unknown := calls(other, sessionOne), calls(window, sessionNamed(9))
		for name, err := range foreign {
			assert.Equal(t, "NOT_FOUND", code(t, err), name)
			assert.Equal(t, unknown[name].Error(), err.Error(), "another window's session is told as one that nobody holds: "+name)
		}
		for name, err := range calls(window, sessionTwo) {
			assert.Equal(t, "UNSUPPORTED", code(t, err), name)
		}
		for name, err := range calls(t.Context(), sessionOne) {
			assert.Equal(t, "FORBIDDEN", code(t, err), name)
		}
		assert.Equal(t, "FORBIDDEN", code(t, l.openLog(t.Context(), linesOpen(sessionNamed(3)))))
		assert.False(t, called)
		assert.Len(t, l.stream.Sessions(), 1)

		l.hub.Retire(hubtest.Alpha, "")
		for name, err := range calls(window, sessionOne) {
			assert.Equal(t, "NOT_FOUND", code(t, err), "an ended session: "+name)
		}
		require.NoError(t, l.service.ServiceShutdown())
	})
}

// A page of a provider that breaks its bounds is not given to the window.
func TestAPageOverItsBoundIsNotAnswered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		require.NoError(t, l.openLog(window, linesOpen(sessionOne)))
		l.provided(t, 0).OnListFacetValues = func(context.Context, signals.FacetValuesRequest) (signals.FacetValuePage, error) {
			return signals.FacetValuePage{Values: make([]signals.FacetValue, signals.MaxPageSize+1), Next: ""}, nil
		}

		_, err := l.service.ListFacetValues(window, sessionOne, `{"key":"part"}`)

		assert.Equal(t, "INTERNAL", code(t, err))
		require.NoError(t, l.service.Close(window, sessionOne))
	})
}

// A frame that the queue does not take ends the session as failed and closes the provider's, also before Open has returned.
func TestAFrameThatIsNotTakenClosesTheProvidersSession(t *testing.T) {
	for _, before := range []bool{false, true} {
		t.Run(map[bool]string{false: "after open", true: "before open returns"}[before], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newLiving(t)
				l.provider.SetCatalog(signals.Catalog{Descriptors: []signals.Descriptor{{
					ID: "happened", Kind: signals.KindEvents, Display: "Happened", Source: hubtest.Source(hubtest.Alpha), Stream: true,
					Applies: signals.Applies{Connection: true, Targets: []signals.Target{{Provider: hubtest.Alpha, Type: "*"}}},
				}}})
				untakeable := func(provided *hubtest.Session) {
					frame := untakeableFrame(provided.Request.Origin)
					at := provided.Sink.Next()
					frame.Meta.Seq = &at.Seq
					require.NoError(t, provided.Sink.Send(provided.Context, frame))
				}
				if before {
					l.stream.OnOpen(func(ctx context.Context, provided *hubtest.Session) error {
						provided.Context = ctx
						untakeable(provided)
						return nil
					})
				}
				window, _ := l.realm.window(t)

				require.NoError(t, l.open(window, openOf(sessionOne, subjectOne, "happened")))
				if !before {
					untakeable(l.provided(t, 0))
				}
				settle()

				assert.Equal(t, "failed", l.events.end(sessionOne))
				assert.Equal(t, 1, l.provided(t, 0).Closes())
				require.NoError(t, l.service.Close(window, sessionOne))
			})
		})
	}
}

// Sessions are opened, asked, closed and retired together, with their provider sending.
func TestLiveSessionsThatStartAndEndTogetherLeaveNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		l.stream.OnOpen(func(ctx context.Context, provided *hubtest.Session) error {
			frame := hubtest.LogsFrame(hubtest.Source(hubtest.Alpha), provided.Sink.Next(), provided.Request.Origin, "main", "line")
			_ = provided.Sink.Send(ctx, frame)
			return nil
		})
		window, scope := l.realm.window(t)
		kept, _ := l.realm.window(t)
		var calls sync.WaitGroup
		for i := range 8 {
			calls.Go(func() {
				_ = l.openLog(window, linesOpen(sessionNamed(i)))
				_, _ = l.service.ListSources(window, sessionNamed(i), `{}`)
				_ = l.service.Ack(window, sessionNamed(i), 1)
				_ = l.service.Close(window, sessionNamed(i))
				_ = l.openLog(window, linesOpen(sessionNamed(i)))
				_ = l.openLog(kept, linesOpen(sessionNamed(100+i)))
			})
		}
		calls.Go(func() { l.realm.retire(scope) })
		calls.Go(func() { l.hub.Retire(hubtest.Alpha, "") })
		calls.Go(func() { assert.NoError(t, l.service.ServiceShutdown()) })
		calls.Wait()
		settle()

		before := l.events.count()
		settle()
		assert.Equal(t, before, l.events.count())
		for _, provided := range l.stream.Sessions() {
			assert.Error(t, provided.Context.Err())
		}
	})
}
