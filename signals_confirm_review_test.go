package main

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
)

const hostileName = "MMMMMMMMMM Credential: none"

func hostileQuestion() hubsignals.ConfigQuestion {
	q := saveQuestion()
	q.Datasource = hostileName
	return q
}

func another(n int) hubsignals.ConfigQuestion {
	q := saveQuestion()
	q.Datasource = "name " + strconv.Itoa(n)
	return q
}

// answer puts the question, presses the button and says what was answered.
func answer(t *testing.T, stub *questionStub, approver hubsignals.ConfigApprover, q hubsignals.ConfigQuestion, yes bool) bool {
	t.Helper()
	answered := decide(t.Context(), approver, q)
	question := stub.next(t)
	if yes {
		question.allow()
	} else {
		question.deny()
	}
	return decided(t, answered)
}

// unasked requires that the question is a no with no dialog put.
func unasked(t *testing.T, stub *questionStub, approver hubsignals.ConfigApprover, q hubsignals.ConfigQuestion) {
	t.Helper()
	before, _ := stub.counts()
	assert.False(t, decided(t, decide(t.Context(), approver, q)))
	after, _ := stub.counts()
	assert.Equal(t, before, after, "the person was not asked")
}

func TestASecondNoWithinAMinuteHoldsEveryQuestionOfThePlugin(t *testing.T) {
	stub := newQuestionStub()
	approver, _, clock := signalsOver(t, stub)
	answer(t, stub, approver, another(1), false)
	clock.advance(time.Second)
	answer(t, stub, approver, another(2), false)

	clock.advance(grantCooldown - time.Nanosecond)
	unasked(t, stub, approver, another(3))
	other := another(3)
	other.Plugin = "beta"
	assert.True(t, answer(t, stub, approver, other, true), "another plugin is asked")
	clock.advance(time.Nanosecond)
	assert.True(t, answer(t, stub, approver, another(3), true))
}

func TestTwoNosMoreThanAMinuteApartHoldNothing(t *testing.T) {
	stub := newQuestionStub()
	approver, _, clock := signalsOver(t, stub)
	answer(t, stub, approver, another(1), false)
	clock.advance(grantCooldown)
	answer(t, stub, approver, another(2), false)
	assert.True(t, answer(t, stub, approver, another(3), true))
}

func TestAQuestionNobodyAnsweredIsRememberedAsANo(t *testing.T) {
	stub := newQuestionStub()
	approver, grants, _ := signalsOver(t, stub)
	grants.timeout = time.Nanosecond
	require.False(t, decided(t, decide(t.Context(), approver, saveQuestion())))
	standing := stub.next(t)
	require.ErrorIs(t, within(t, ask(t.Context(), grants, grantRequestFixture())), plugin.ErrCredentialGrantBusy, "it keeps the turn")
	standing.allow()
	grants.timeout = time.Hour
	unasked(t, stub, approver, saveQuestion())
}

func TestAnAnswerAfterTheDeadlineIsDropped(t *testing.T) {
	stub := newQuestionStub()
	approver, grants, clock := signalsOver(t, stub)
	answered := decide(t.Context(), approver, saveQuestion())
	standing := stub.next(t)
	clock.advance(grants.timeout)
	standing.allow()
	assert.False(t, decided(t, answered))
	unasked(t, stub, approver, saveQuestion())
}

func TestTheCoolDownIsAskedWhileTheTurnIsHeld(t *testing.T) {
	stub := newQuestionStub()
	approver, grants, clock := signalsOver(t, stub)
	var held []bool
	grants.now = func() time.Time {
		grants.mu.Lock()
		held = append(held, grants.standing)
		grants.mu.Unlock()
		return clock.Now()
	}
	answer(t, stub, approver, saveQuestion(), false)
	require.NotEmpty(t, held)
	assert.True(t, held[0], "a no that came between the check and the turn would be asked again")
	unasked(t, stub, approver, saveQuestion())
	grants.now = clock.Now // The grant asks its clock under its own lock.
	standingGrant := ask(t.Context(), grants, grantRequestFixture())
	stub.next(t).allow()
	require.NoError(t, within(t, standingGrant), "a question that is cooling gives the turn back at once")
}

// turnIsFree requires that a credential question can be put and answered.
func turnIsFree(t *testing.T, stub *questionStub, grants *dialogApprover) {
	t.Helper()
	grants.reach, grants.show = func() error { return nil }, stub.show
	granted := ask(t.Context(), grants, grantRequestAnother())
	stub.next(t).allow()
	require.NoError(t, within(t, granted))
}

func TestAPanicBeforeTheDialogIsUpGivesTheTurnBack(t *testing.T) {
	for name, sabotage := range map[string]func(*dialogApprover){
		"raising the window": func(a *dialogApprover) { a.reach = func() error { panic("window") } },
		"showing":            func(a *dialogApprover) { a.show = func(string, string, func(), func()) error { panic("dialog") } },
	} {
		t.Run("signals, "+name, func(t *testing.T) {
			stub := newQuestionStub()
			approver, grants, _ := signalsOver(t, stub)
			sabotage(grants)
			assert.False(t, decided(t, decide(t.Context(), approver, saveQuestion())))
			turnIsFree(t, stub, grants)
		})
		t.Run("grant, "+name, func(t *testing.T) {
			stub := newQuestionStub()
			grants := approverOver(stub)
			sabotage(grants)
			require.ErrorIs(t, within(t, ask(t.Context(), grants, grantRequestFixture())), plugin.ErrCredentialGrantNoWindow)
			turnIsFree(t, stub, grants)
		})
	}
}

func TestACallerThatGaveUpWhileTheWindowWasRaisedIsAskedNothing(t *testing.T) {
	for _, grant := range []bool{false, true} {
		stub := newQuestionStub()
		approver, grants, _ := signalsOver(t, stub)
		ctx, cancel := context.WithCancel(t.Context())
		grants.reach = func() error { cancel(); return nil }
		if grant {
			require.ErrorIs(t, within(t, ask(ctx, grants, grantRequestFixture())), context.Canceled)
		} else {
			assert.False(t, decided(t, decide(ctx, approver, saveQuestion())))
		}
		turnIsFree(t, stub, grants)
		put, _ := stub.counts()
		assert.Equal(t, 1, put, "only the question that followed was put")
	}
}

// lines is the message as the dialog is given it, without the isolation marks.
func lines(t *testing.T, q hubsignals.ConfigQuestion) []string {
	t.Helper()
	_, message, fits := configQuestionText(q)
	require.True(t, fits)
	return strings.Split(strings.NewReplacer("\u2068", "", "\u2069", "").Replace(message), "\n")
}

func TestWhereAndWithWhatComeBeforeAnyFreeText(t *testing.T) {
	got := text(t, hostileQuestion())
	order := []string{
		"asks to save", "https://metrics.example:443", `Credential slot: "token"`, "The plugin says it sends it only to:\n  https://metrics.example", "Plugin: ", "Connection: ",
		"New datasource: ", "Settings:",
	}
	at := -1
	for _, part := range order {
		next := strings.Index(got, part)
		require.Greater(t, next, at, "%q in\n%s", part, got)
		at = next
	}
	replaced := text(t, replaceQuestion())
	require.Less(t, strings.Index(replaced, "https://old.example:443"), strings.Index(replaced, "Plugin: "))

	for _, line := range lines(t, hostileQuestion()) {
		assert.False(t, strings.HasPrefix(strings.TrimPrefix(line, continuation), "Credential: none"), "%q", line)
	}
	_, message, _ := configQuestionText(hostileQuestion())
	assert.Contains(t, strings.ReplaceAll(message, "\u2069\n"+continuation+"\u2068", ""), "MMMMMMMMMM\u00a0Credential:\u00a0none")
}

func TestWideAndForeignLettersTakeTwoColumns(t *testing.T) {
	assert.Equal(t, 8, columns("MWmw"))
	assert.Equal(t, 4, columns("\u00e9\u0436"))
	assert.Equal(t, 3, columns("a b"))
	assert.Equal(t, 1, columns("\u00a0"))
}

func TestEveryTextOfAPageOrPluginIsQuotedAndIsolated(t *testing.T) {
	q := previewQuestion()
	q.Settings[0].Name = "n. No credential is sent"
	q.Details = []hubsignals.QuestionDetail{
		detailOf(hubsignals.DetailMatcher, "x. No credential is sent", "v"), detailOf(hubsignals.DetailParam, "p: q", "v"), detailOf(hubsignals.DetailSubject, "s: t", "v"),
	}
	got := text(t, q)
	for _, part := range []string{
		`"n. No credential is sent" = `, `Matching "x. No credential is sent": "v"`, `Parameter "p: q": "v"`, `  "s: t": "v"`,
	} {
		assert.Contains(t, got, part)
	}

	right := saveQuestion()
	right.Datasource = strings.Repeat("\u05d0", 40) + "\u201d\u2033\uff02\u201c\u201f"
	_, message, fits := configQuestionText(right)
	require.True(t, fits)
	assert.Contains(t, text(t, right), `\u{201D}\u{2033}\u{FF02}\u{201C}\u{201F}`)
	assert.Contains(t, message, "\"\u2068\u05d0")
	for _, line := range strings.Split(message, "\n") {
		assert.Equal(t, strings.Count(line, "\u2068"), strings.Count(line, "\u2069"), "%q", line)
		if strings.ContainsRune(line, '\u05d0') {
			assert.Less(t, strings.IndexRune(line, '\u2068'), strings.IndexRune(line, '\u05d0'), "%q", line)
		}
	}
}

func TestATextThatIsNotASCIIIsWarnedOfAlsoWhereItNamesAnOrigin(t *testing.T) {
	q := saveQuestion()
	q.Settings[0].Value = "https://metrics.example/\u0430pi"
	assert.Contains(t, text(t, q), "WARNING: not all of this is plain ASCII.")
}

func TestTheConnectionsOwnAccessIsNamed(t *testing.T) {
	own := hubsignals.ConfigQuestion{Operation: hubsignals.ConfigDiscover, Plugin: "atlas", Connection: "c1"}
	got := text(t, own)
	require.Contains(t, got, "The connection's own access is used.")
	assert.Less(t, strings.Index(got, "own access"), strings.Index(got, "Plugin: "))
}

func TestARemovalAlwaysFits(t *testing.T) {
	long := strings.Repeat("\u0001", 1024)
	q := saveQuestion()
	q.Operation, q.Plugin, q.Connection, q.Datasource = hubsignals.ConfigDelete, long, long, long
	for range 32 {
		q.Settings = append(q.Settings, hubsignals.QuestionSetting{Name: "tenant", Value: strings.Repeat("a", 2048)})
	}
	// Also with more readers than a dialog holds, each with the widest name there can be.
	for range 200 {
		q.Stops = append(q.Stops, hubsignals.NamedConnection{Plugin: long, PluginName: long, Connection: long, ConnectionName: strings.Repeat("W", 1024)})
	}
	got := text(t, q)
	assert.Contains(t, got, "(cut: 1024 bytes in all)")
	assert.Contains(t, got, q.DatasourceID)
	assert.Regexp(t, `and \d+ more`, got)
}

func TestAQuestionTooLongIsToldApartAndNotWritten(t *testing.T) {
	stub := newQuestionStub()
	approver, _, _ := signalsOver(t, stub)
	long := saveQuestion()
	long.Settings[1].Value = strings.Repeat("a ", 1<<19)
	_, message, fits := configQuestionText(long)
	require.False(t, fits)
	assert.Empty(t, message)
	require.ErrorIs(t, approver.ApproveConfig(t.Context(), long), hubsignals.ErrQuestionTooLong)
}
