package desktop_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf16"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/logengine"
	"github.com/omniviewdev/omniview/backend/pkg/signals/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// resuming asks for the log of another session.
func resuming(session, of string, from int) string {
	return `{"session":"` + session + `","resume":{"session":"` + of + `","from":` + strconv.Itoa(from) + `}}`
}

func selecting(request, id string) string {
	return strings.Replace(request, "{", `{"selection":{"include":["`+id+`"]},`, 1)
}

// numbered are n lines that say their number, from the number on.
func numbered(from, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = "l" + strconv.Itoa(from+i)
	}
	return out
}

// take acknowledges what the window was sent until it is sent nothing more.
func (l living) take(window context.Context, t *testing.T, session string) {
	t.Helper()
	for taken := 0; ; {
		settle()
		sent := l.events.logOf(t, session)
		if len(sent) == taken {
			return
		}
		taken = len(sent)
		require.NoError(t, l.service.Ack(window, session, sent[taken-1].Seq))
	}
}

func TestSessionsThatAskForTheSameLogShareOneStream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		require.NoError(t, l.openLog(window, linesOpen(sessionOne)))
		send(t, l.provided(t, 0), "first")
		settle()

		require.NoError(t, l.openLog(window, linesOpen(sessionTwo)))
		send(t, l.provided(t, 0), "second")
		settle()

		assert.Len(t, l.stream.Sessions(), 1)
		assert.Equal(t, []string{"first", "second"}, l.events.texts(t, sessionOne))
		assert.Equal(t, []string{"first", "second"}, l.events.texts(t, sessionTwo), "one that comes later reads what is held")
		require.NoError(t, l.service.Close(window, sessionOne))
		send(t, l.provided(t, 0), "third")
		settle()
		assert.Equal(t, []string{"first", "second", "third"}, l.events.texts(t, sessionTwo), "the log stays for the other")
		assert.Zero(t, l.provided(t, 0).Closes())
		require.NoError(t, l.service.Close(window, sessionTwo))
		settle()
		assert.Equal(t, 1, l.provided(t, 0).Closes(), "the last one ends the stream")
	})
}

func TestALogIsNotSharedWithAnotherWindowNorWithARequestForAnother(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		other, _ := l.realm.window(t)
		require.NoError(t, l.openLog(window, linesOpen(sessionOne)))

		require.NoError(t, l.openLog(other, linesOpen(sessionTwo)))
		require.NoError(t, l.openLog(window, strings.Replace(linesOpen(sessionNamed(3)), "{", `{"tail":5,`, 1)))
		require.NoError(t, l.openLog(window, selecting(linesOpen(sessionNamed(4)), "main")))

		assert.Len(t, l.stream.Sessions(), 4)
	})
}

func TestALogThatEndedIsNotTheAnswerToANewRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		require.NoError(t, l.openLog(window, linesOpen(sessionOne)))
		l.hub.Retire(hubtest.Alpha, "")
		settle()

		require.NoError(t, l.openLog(window, linesOpen(sessionTwo)))

		assert.Len(t, l.stream.Sessions(), 2)
	})
}

// The second of two opens waits for the answer that the first one asked for. The first call may be given up meanwhile.
func TestAnOpenThatIsGivenUpDoesNotTakeTheLogFromAnother(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		answer := make(chan struct{})
		l.stream.OnOpen(func(ctx context.Context, _ *hubtest.Session) error {
			select {
			case <-answer:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
		call, giveUp := context.WithCancel(window)
		first := inBackground(func() error { return l.openLog(call, linesOpen(sessionOne)) })
		require.False(t, finished(first))
		second := inBackground(func() error { return l.openLog(window, linesOpen(sessionTwo)) })
		require.False(t, finished(second))

		giveUp()
		assert.Equal(t, "CANCELLED", code(t, <-first))
		close(answer)

		require.NoError(t, <-second)
		assert.Len(t, l.stream.Sessions(), 1)
	})
}

func TestASelectionChangesALogInPlaceWhenNoOtherSessionHoldsIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		require.NoError(t, l.openLog(window, linesOpen(sessionOne)))

		_, err := l.service.UpdateSelection(window, sessionOne, `{"selection":{"include":["main"]}}`)
		require.NoError(t, err)

		require.Len(t, l.stream.Sessions(), 1)
		require.NoError(t, l.openLog(window, linesOpen(sessionTwo)))
		require.Len(t, l.stream.Sessions(), 2, "what it was before is asked for anew")
		require.NoError(t, l.openLog(window, selecting(linesOpen(sessionNamed(3)), "main")))
		assert.Len(t, l.stream.Sessions(), 2, "and what it is now is shared")
	})
}

func TestASelectionThatTheOtherSessionsOfALogDoNotHaveIsALogOfItsOwn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		require.NoError(t, l.openLog(window, linesOpen(sessionOne)))
		require.NoError(t, l.openLog(window, linesOpen(sessionTwo)))
		send(t, l.provided(t, 0), "both")
		settle()

		applied, err := l.service.UpdateSelection(window, sessionTwo, `{"selection":{"include":["main"],"limit":3}}`)
		require.NoError(t, err)
		assert.Equal(t, &desktop.SelectionAnswer{Revision: 1, Limit: 3}, applied)
		require.Len(t, l.stream.Sessions(), 2)
		send(t, l.provided(t, 0), "the one")
		send(t, l.provided(t, 1), "the other")
		settle()

		assert.Equal(t, []string{"both", "the one"}, l.events.texts(t, sessionOne))
		assert.Equal(t, []string{"both", "another log", "the other"}, l.events.texts(t, sessionTwo))
		assert.Equal(t, signals.Selection{Include: []string{"main"}, Limit: 3}, l.provided(t, 1).Request.Selection)
		require.NoError(t, l.service.Close(window, sessionTwo))
		settle()
		assert.Zero(t, l.provided(t, 0).Closes())
		assert.Equal(t, 1, l.provided(t, 1).Closes())
	})
}

// The first line after a quiet time goes at once, and the lines that follow it wait for company, but never for longer than 50 ms. A hundred of them are company enough.
func TestLinesWaitForCompanyNoLongerThanTheyMust(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		require.NoError(t, l.openLog(window, linesOpen(sessionOne)))
		settle()
		sizes := func() []int {
			synctest.Wait()
			var out []int
			for _, payload := range l.events.logOf(t, sessionOne) {
				if payload.Lines != nil {
					out = append(out, len(payload.Lines.Texts))
				}
			}
			return out
		}

		send(t, l.provided(t, 0), "one")
		assert.Equal(t, []int{1}, sizes())
		send(t, l.provided(t, 0), "two")
		send(t, l.provided(t, 0), "three")
		time.Sleep(49 * time.Millisecond)
		assert.Equal(t, []int{1}, sizes())
		time.Sleep(time.Millisecond)
		assert.Equal(t, []int{1, 2}, sizes())
		send(t, l.provided(t, 0), numbered(1, 100)...)
		assert.Equal(t, []int{1, 2, 100}, sizes())
	})
}

func TestAWindowThatAcknowledgesNothingIsSentABoundedPartAndTheRestOnceItDoes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		require.NoError(t, l.openLog(window, linesOpen(sessionOne)))
		const frames = 300
		for i := range frames {
			send(t, l.provided(t, 0), numbered(i*100+1, 100)...)
			synctest.Wait()
		}

		sent := len(l.events.logOf(t, sessionOne))
		assert.LessOrEqual(t, sent, 224)
		// What else there is to say has places of its own.
		report(t, l.provided(t, 0), signals.SessionEvent{Kind: signals.SessionSummary, Summary: signals.Summary{Streaming: 7, Limit: 20, Revision: 1}})
		settle()
		payloads := l.events.logOf(t, sessionOne)
		require.Len(t, payloads, sent+1)
		assert.Nil(t, payloads[sent].Lines)
		assert.EqualValues(t, 7, payloads[sent].State.Summary["streaming"])

		l.take(window, t, sessionOne)

		assert.Equal(t, numbered(1, frames*100), l.events.texts(t, sessionOne), "no line was lost")
	})
}

func report(t *testing.T, provided *hubtest.Session, event signals.SessionEvent) {
	t.Helper()
	require.NoError(t, provided.Sink.Report(provided.Context, event))
}

func TestAReaderThatFellBehindWhatIsHeldGoesOnWithWhatIs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		desktop.HoldLogs(l.service, 2<<20, 1000)
		window, _ := l.realm.window(t)
		require.NoError(t, l.openLog(window, linesOpen(sessionOne)))
		send(t, l.provided(t, 0), "first")
		l.take(window, t, sessionOne)
		require.NoError(t, l.service.SetShown(window, sessionOne, false))
		for i := range 8 {
			send(t, l.provided(t, 0), strings.Repeat(strconv.Itoa(i), 1<<20))
		}

		require.NoError(t, l.service.SetShown(window, sessionOne, true))
		l.take(window, t, sessionOne)

		texts := l.events.texts(t, sessionOne)
		require.Greater(t, len(texts), 1)
		assert.Less(t, len(texts), 9)
		first, _, _ := strings.Cut(texts[1], " ")
		lost, err := strconv.Atoi(first)
		require.NoError(t, err, "the number of the line says how many are missing before it")
		assert.Equal(t, 9, lost+len(texts)-2, "and the last one came")
	})
}

func TestAReaderThatIsFarBehindPassesOverTheOlderLines(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		desktop.HoldLogs(l.service, logengine.DefaultBudget, 3)
		window, _ := l.realm.window(t)
		require.NoError(t, l.openLog(window, linesOpen(sessionOne)))
		require.NoError(t, l.service.SetShown(window, sessionOne, false))
		send(t, l.provided(t, 0), numbered(1, 10)...)
		settle()

		require.NoError(t, l.service.SetShown(window, sessionOne, true))
		settle()

		assert.Equal(t, []string{"8 l8", "l9", "l10"}, l.events.texts(t, sessionOne))
	})
}

func TestALogThatNobodyLooksAtFillsAndIsReadOnWhenSomebodyDoes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		require.NoError(t, l.openLog(window, linesOpen(sessionOne)))
		settle()
		send(t, l.provided(t, 0), "seen")
		settle()
		require.NoError(t, l.service.SetShown(window, sessionOne, false))

		send(t, l.provided(t, 0), "unseen")
		report(t, l.provided(t, 0), signals.SessionEvent{Kind: signals.SessionEnded, Cause: signals.EndCompleted})
		settle()

		assert.Equal(t, []string{"seen"}, l.events.texts(t, sessionOne))
		assert.Equal(t, "completed", l.events.logEnd(t, sessionOne), "how it stands is told all the same")
		require.NoError(t, l.service.SetShown(window, sessionOne, true))
		settle()
		assert.Equal(t, []string{"seen", "unseen"}, l.events.texts(t, sessionOne))
		sent := l.events.logOf(t, sessionOne)
		assert.False(t, sent[0].Late)
		assert.True(t, sent[len(sent)-1].Late, "the lines that came meanwhile are not news")
	})
}

func TestTheEndIsToldAfterTheLastLine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		require.NoError(t, l.openLog(window, linesOpen(sessionOne)))
		for i := range 300 {
			send(t, l.provided(t, 0), numbered(i*100+1, 100)...)
			synctest.Wait()
		}
		report(t, l.provided(t, 0), signals.SessionEvent{Kind: signals.SessionEnded, Cause: signals.EndCompleted})
		settle()
		assert.Empty(t, l.events.logEnd(t, sessionOne), "the window is still owed lines")

		l.take(window, t, sessionOne)

		assert.Equal(t, "completed", l.events.logEnd(t, sessionOne))
		sent := l.events.logOf(t, sessionOne)
		for _, payload := range sent[:len(sent)-1] {
			assert.True(t, payload.State == nil || payload.State.Cause == "")
		}
		assert.Len(t, l.events.texts(t, sessionOne), 30_000)
	})
}

// A page that was loaded again reads on the log that the page before it read, in a session of its own.
func TestALogIsReadOnFromALineByAnotherSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		require.NoError(t, l.openLog(window, linesOpen(sessionOne)))
		send(t, l.provided(t, 0), numbered(1, 5)...)
		settle()

		require.NoError(t, l.openLog(window, resuming(sessionTwo, sessionOne, 4)))
		send(t, l.provided(t, 0), "l6")
		settle()

		assert.Len(t, l.stream.Sessions(), 1)
		assert.Zero(t, l.provided(t, 0).Closes())
		assert.Equal(t, []string{"4 l4", "l5", "l6"}, l.events.texts(t, sessionTwo))
		sent := l.events.logOf(t, sessionTwo)
		assert.Equal(t, "streaming", sent[0].State.Status)
		assert.NotEmpty(t, sent[0].State.Sources, "a session is told how the log stands from nothing")
		assert.Equal(t, "NOT_FOUND", code(t, l.service.Ack(window, sessionOne, 1)), "the one before it ended")
		require.NoError(t, l.service.Close(window, sessionTwo))
		settle()
		assert.Equal(t, 1, l.provided(t, 0).Closes())
	})
}

func TestALogThatEndedIsReadOnToo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		require.NoError(t, l.openLog(window, linesOpen(sessionOne)))
		send(t, l.provided(t, 0), "last words")
		l.hub.Retire(hubtest.Alpha, "")
		settle()

		require.NoError(t, l.openLog(window, resuming(sessionTwo, sessionOne, 0)))
		settle()

		assert.Equal(t, []string{"last words"}, l.events.texts(t, sessionTwo))
		assert.Equal(t, "restarted", l.events.logEnd(t, sessionTwo))
	})
}

func TestALogThatIsNotTheWindowsCannotBeReadOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		other, _ := l.realm.window(t)
		require.NoError(t, l.openLog(window, linesOpen(sessionOne)))
		require.NoError(t, l.watch(window, loadWatch(sessionTwo)))

		for name, asked := range map[string]struct {
			window  context.Context //nolint:containedctx // The window that asks.
			request string
			code    string
		}{
			"of another window":     {other, resuming(sessionNamed(3), sessionOne, 0), "NOT_FOUND"},
			"of nobody":             {window, resuming(sessionNamed(3), sessionNamed(9), 0), "NOT_FOUND"},
			"a watch":               {window, resuming(sessionNamed(3), sessionTwo, 0), "NOT_FOUND"},
			"and another at a time": {window, strings.Replace(resuming(sessionNamed(3), sessionOne, 0), "{", `{"signal":"lines",`, 1), "INVALID_REQUEST"},
		} {
			assert.Equal(t, asked.code, code(t, l.openLog(asked.window, asked.request)), name)
		}
		send(t, l.provided(t, 0), "still there")
		settle()
		assert.Equal(t, []string{"still there"}, l.events.texts(t, sessionOne))
		for _, err := range l.readings(other, sessionOne) {
			assert.Equal(t, "NOT_FOUND", code(t, err))
		}
		assert.Equal(t, "NOT_FOUND", code(t, l.service.SetShown(other, sessionOne, false)))
	})
}

// revocable permits everything until it is told not to.
type revocable struct{ revoked atomic.Bool }

func (r *revocable) Permits(caller invocation.Principal, key access.Key) bool {
	return !r.revoked.Load() && hubtest.Policy(nil).Permits(caller, key)
}

func newRevocable(t *testing.T) (living, *revocable) {
	t.Helper()
	rules, r, sent, stream := &revocable{}, newRealm(), &events{}, hubtest.NewStreamFake()
	f := newFixture(t, options{windows: r, retired: r.onRetire, emit: sent.emit, stream: stream, policy: rules})
	t.Cleanup(func() { assert.NoError(t, f.service.ServiceShutdown()) })
	return living{watching: watching{fixture: f, realm: r, events: sent}, stream: stream}, rules
}

func TestAWindowThatMayNoLongerReadIsToldSoWhateverItOwes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l, rules := newRevocable(t)
		window, _ := l.realm.window(t)
		require.NoError(t, l.openLog(window, linesOpen(sessionOne)))
		for i := range 300 {
			send(t, l.provided(t, 0), numbered(i*100+1, 100)...)
			synctest.Wait()
		}
		provided := l.provided(t, 0)
		rules.revoked.Store(true)
		frame := hubtest.LogsFrame(hubtest.Source(hubtest.Alpha), provided.Sink.Next(), provided.Request.Origin, "main", "secret")
		require.Error(t, provided.Sink.Send(provided.Context, frame))
		settle()

		assert.Equal(t, "denied", l.events.end(sessionOne))
		assert.NotContains(t, l.events.texts(t, sessionOne), "secret")
		for _, err := range l.readings(window, sessionOne) {
			assert.Equal(t, "FORBIDDEN", code(t, err))
		}
		assert.Equal(t, "FORBIDDEN", code(t, l.openLog(window, resuming(sessionTwo, sessionOne, 0))))
	})
}

// A log that ended is read by no hub that would notice: the rules are asked again when somebody asks for its lines.
func TestALogThatEndedIsNotGivenToAWindowThatMayNoLongerRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l, rules := newRevocable(t)
		window, _ := l.realm.window(t)
		require.NoError(t, l.openLog(window, linesOpen(sessionOne)))
		send(t, l.provided(t, 0), "once allowed")
		l.hub.Retire(hubtest.Alpha, "")
		settle()
		rules.revoked.Store(true)

		assert.Equal(t, "FORBIDDEN", code(t, l.openLog(window, resuming(sessionTwo, sessionOne, 0))))
		settle()
		assert.Empty(t, l.events.texts(t, sessionTwo))
	})
}

func TestTheFirstLinesOfSeveralSourcesComeWithHowManyAreReady(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		require.NoError(t, l.openLog(window, linesOpen(sessionOne)))
		provided := l.provided(t, 0)
		for _, id := range []string{"a", "b"} {
			report(t, provided, sourceState(id, signals.StateStreaming))
		}
		settle()
		report(t, provided, caughtUp("a"))
		settle()
		report(t, provided, caughtUp("b"))
		settle()

		var opening []string
		for _, payload := range l.events.logOf(t, sessionOne) {
			said, err := json.Marshal(payload.State.Opening)
			require.NoError(t, err)
			opening = append(opening, string(said))
		}
		assert.Equal(t, []string{`{"ready":0,"of":2}`, `{"ready":1,"of":2}`, `null`}, opening)
	})
}

func TestTheLinesBeforeANumber(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		require.NoError(t, l.openLog(window, linesOpen(sessionOne)))
		send(t, l.provided(t, 0), numbered(1, 5)...)
		settle()

		answer, err := l.service.LinesBefore(window, sessionOne, 3)
		require.NoError(t, err)
		var read logLines
		require.NoError(t, json.Unmarshal(answer.Lines, &read))
		assert.Equal(t, uint64(1), read.First)
		assert.Equal(t, []string{"l1", "l2"}, read.Texts)
		answer, err = l.service.LinesBefore(window, sessionOne, 1)
		require.NoError(t, err)
		assert.Equal(t, "null", string(answer.Lines))
	})
}

// readings are the errors of the calls that answer with something of the lines of a log.
func (l living) readings(window context.Context, session string) []error {
	_, before := l.service.LinesBefore(window, session, 9)
	_, line := l.service.ReadLine(window, session, 1)
	_, counts := l.service.CountLines(window, session, `{}`)
	return []error{before, line, counts}
}

func TestWhatALineSays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		require.NoError(t, l.openLog(window, linesOpen(sessionOne)))
		send(t, l.provided(t, 0), `{"level":"error","msg":"took \"long\"","http":{"path":"/a","status":502},"id":"f3c1"}`, "just \x1b[31mwords\x1b[0m")
		settle()

		line, err := l.service.ReadLine(window, sessionOne, 1)
		require.NoError(t, err)
		assert.Equal(t, &desktop.LineAnswer{Format: "json", Message: `took "long"`, Cut: false, Fields: []desktop.LineField{
			{Name: "level", Value: "error", Color: 2}, {Name: "msg", Value: `took "long"`, Color: 2},
			{Name: "http.path", Value: "/a", Color: 2}, {Name: "http.status", Value: "502", Color: 3}, {Name: "id", Value: "f3c1", Color: 2},
		}}, line)
		line, err = l.service.ReadLine(window, sessionOne, 2)
		require.NoError(t, err)
		assert.Equal(t, &desktop.LineAnswer{Format: "plain", Message: "just words", Cut: false, Fields: []desktop.LineField{}}, line)
		line, err = l.service.ReadLine(window, sessionOne, 3)
		require.NoError(t, err)
		assert.Nil(t, line, "a line that the log does not hold")
	})
}

func TestTheLinesOfALogCountedByTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		require.NoError(t, l.openLog(window, linesOpen(sessionOne)))
		counted, err := l.service.CountLines(window, sessionOne, `{}`)
		require.NoError(t, err)
		assert.Equal(t, &desktop.CountsAnswer{From: 0, Step: 0, Steps: [][]int{}}, counted, "no line yet")
		send(t, l.provided(t, 0), "2027-01-02T10:00:00Z level=info a", "2027-01-02T10:00:01Z level=error b", "2027-01-02T10:00:03Z c")
		settle()

		byLevel := func(request string) []int {
			answer, countErr := l.service.CountLines(window, sessionOne, request)
			require.NoError(t, countErr)
			sum := make([]int, 7)
			for _, step := range answer.Steps {
				for level, n := range step {
					sum[level] += n
				}
			}
			return sum
		}
		counted, err = l.service.CountLines(window, sessionOne, `{}`)
		require.NoError(t, err)
		assert.Equal(t, time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC).UnixMicro(), counted.From)
		assert.Equal(t, int64(100_000), counted.Step)
		assert.Len(t, counted.Steps, 31)
		assert.Equal(t, []int{1, 0, 0, 1, 0, 1, 0}, byLevel(`{}`))
		assert.Equal(t, []int{1, 0, 0, 0, 0, 0, 0}, byLevel(`{"from":3}`))
		assert.Equal(t, []int{0, 0, 0, 0, 0, 0, 0}, byLevel(`{"exclude":["main"]}`))
		for name, request := range map[string]string{"another member": `{"step":5}`, "a negative number": `{"from":-1}`, "another spelling": `{"From":1}`, "no request": ``} {
			_, err = l.service.CountLines(window, sessionOne, request)
			assert.Equal(t, "INVALID_REQUEST", code(t, err), name)
		}
	})
}

// colored writes the places to color of a line into its text, as [color text].
func colored(t *testing.T, text, spans string) string {
	t.Helper()
	const digits = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	units := utf16.Encode([]rune(text))
	var numbers []int
	n, shift := 0, 0
	for _, digit := range spans {
		value := strings.IndexRune(digits, digit)
		require.GreaterOrEqual(t, value, 0)
		n, shift = n|value&31<<shift, shift+5
		if value < 32 {
			numbers = append(numbers, n)
			n, shift = 0, 0
		}
	}
	require.Zero(t, len(numbers)%3)
	var out strings.Builder
	at := 0
	for i := 0; i < len(numbers); i += 3 {
		from := at + numbers[i]
		fmt.Fprintf(&out, "%s[%d %s]", string(utf16.Decode(units[at:from])), numbers[i+2], string(utf16.Decode(units[from:from+numbers[i+1]])))
		at += numbers[i] + numbers[i+1]
	}
	return out.String() + string(utf16.Decode(units[at:]))
}

func TestThePlacesToColorOfALine(t *testing.T) {
	bodies := []string{
		`{"level":"error","msg":"no room 💾 left","status":500,"ok":false}`,
		"method=GET path=/api/v1 took=12ms é=1.5",
		"I0102 10:00:00.123456       1 main.go:10] \"Started\" count=3",
		"\x1b[31mred\x1b[0m then \x1b[1;94mbright\x1b[0m and \x1b[1mbold\x1b[0m and \x1b[38;5;200mnone\x1b[0m " + "12ms",
		"plain words",
		strings.Repeat("x", 40) + " 7",
	}
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		require.NoError(t, l.openLog(window, linesOpen(sessionOne)))
		send(t, l.provided(t, 0), bodies...)
		settle()

		sent := l.events.logOf(t, sessionOne)[0].Lines
		var got []string
		for i, text := range sent.Texts {
			got = append(got, colored(t, text, sent.Spans[i]))
		}
		assert.Equal(t, []string{
			`[7 {][1 "level"][7 :][8 "error"][7 ,][1 "msg"][7 :]"no room 💾 left"[7 ,][1 "status"][7 :][3 500][7 ,][1 "ok"][7 :][4 false][7 }]`,
			"[1 method][7 =][2 GET] [1 path][7 =][2 /api/v1] [1 took][7 =][3 12ms] é=[3 1.5]",
			`[8 I][6 0102 10:00:00.123456]       [3 1] [2 main.go:10][7 ]] "Started" [1 count][7 =][3 3]`,
			"[18 red] then [39 bright] and [17 bold] and none [3 12ms]",
			"plain words",
			strings.Repeat("x", 40) + " [3 7]",
		}, got)
		assert.Equal(t, "503000", sent.Levels)
	})
}

// The golden is what a page's codec is written from: a log that says all that a payload can.
func TestThePayloadsOfALogMatchTheirGolden(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLiving(t)
		window, _ := l.realm.window(t)
		require.NoError(t, l.openLog(window, linesOpen(sessionOne)))
		provided, total := l.provided(t, 0), 2
		say := func(event signals.SessionEvent) {
			report(t, provided, event)
			settle()
		}
		say(sourceState("a", signals.StateStreaming))
		say(sourceState("b", signals.StateConnecting))
		say(signals.SessionEvent{Kind: signals.SessionSummary, Summary: signals.Summary{Total: &total, Streaming: 1, Limit: 20, Ceiling: 100, Revision: 1}})
		at := provided.Sink.Next()
		builder := signals.NewLogs(signals.LogsSpec{Source: hubtest.Source(hubtest.Alpha), Stream: &at})
		subject, err := builder.AddSubject(provided.Request.Origin.PluginID, provided.Request.Origin.Subject)
		require.NoError(t, err)
		numbers := map[string]uint32{}
		for _, id := range []string{"a", "b"} {
			numbers[id], err = builder.AddSource(id, subject, true, signals.Label{Key: "part", Value: id})
			require.NoError(t, err)
		}
		const written = 1_767_225_600_123_456
		builder.Line(signals.Line{Source: numbers["a"], Time: written, Body: []byte(`{"level":"warn","msg":"one <line> \"quoted\" é"}`), Replay: true})
		builder.Line(signals.Line{Source: numbers["a"], Time: written + 5, Body: []byte("\x1b[32mok\x1b[0m took=12ms"), Severity: "info"})
		builder.Line(signals.Line{Source: numbers["a"], Body: []byte("no time"), Origin: signals.OriginPrevious})
		builder.Line(signals.Line{Source: numbers["a"], Time: written + 9, Body: []byte("the container started again"), Origin: signals.OriginSystem})
		frame, err := builder.Frame()
		require.NoError(t, err)
		require.NoError(t, provided.Sink.Send(provided.Context, frame))
		settle()
		say(caughtUp("a"))
		say(caughtUp("b"))
		next := provided.Sink.Next()
		frame, err = func() (signals.Frame, error) {
			joined := signals.NewLogs(signals.LogsSpec{Source: hubtest.Source(hubtest.Alpha), Stream: &next})
			joined.Line(signals.Line{Source: numbers["b"], Time: written - 1, Body: []byte("held before"), Replay: true})
			return joined.Frame()
		}()
		require.NoError(t, err)
		require.NoError(t, provided.Sink.Send(provided.Context, frame))
		settle()
		say(caughtUp("b"))
		say(signals.SessionEvent{Kind: signals.SessionRetired, Retired: signals.Retirement{Sources: []uint32{numbers["b"]}}})
		say(signals.SessionEvent{Kind: signals.SessionEnded, Cause: signals.EndCompleted})

		var sent []json.RawMessage
		l.events.mu.Lock()
		for _, one := range l.events.sent {
			sent = append(sent, json.RawMessage(one.raw))
		}
		l.events.mu.Unlock()
		golden(t, "log_payloads.json", sent)
	})
}
