package main

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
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

// answer puts the question, answers it and says what was answered.
func answer(t *testing.T, window *windowStub, approver hubsignals.ConfigApprover, q hubsignals.ConfigQuestion, yes bool) bool {
	t.Helper()
	answered := decide(t.Context(), approver, q)
	window.next(t)
	window.answer <- yes
	return decided(t, answered)
}

// unasked requires that the question is a no with no question put.
func unasked(t *testing.T, window *windowStub, approver hubsignals.ConfigApprover, q hubsignals.ConfigQuestion) {
	t.Helper()
	assert.False(t, decided(t, decide(t.Context(), approver, q)))
	assert.Empty(t, window.asked, "the person was not asked")
}

func TestASecondNoWithinAMinuteHoldsEveryQuestionOfThePlugin(t *testing.T) {
	approver, window, clock, _ := signalsOver(t)
	answer(t, window, approver, another(1), false)
	clock.advance(time.Second)
	answer(t, window, approver, another(2), false)

	clock.advance(grantCooldown - time.Nanosecond)
	unasked(t, window, approver, another(3))
	other := another(3)
	other.Plugin = "beta"
	assert.True(t, answer(t, window, approver, other, true), "another plugin is asked")
	clock.advance(time.Nanosecond)
	assert.True(t, answer(t, window, approver, another(3), true))
}

func TestTwoNosMoreThanAMinuteApartHoldNothing(t *testing.T) {
	approver, window, clock, _ := signalsOver(t)
	answer(t, window, approver, another(1), false)
	clock.advance(grantCooldown)
	answer(t, window, approver, another(2), false)
	assert.True(t, answer(t, window, approver, another(3), true))
}

func TestAQuestionNobodyAnsweredIsRememberedAsANo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		approver, window, _, _ := signalsOver(t)
		// The broker's time passes on the bubble's clock, which would also pass the backstop of the helpers.
		require.ErrorIs(t, approver.ApproveConfig(t.Context(), saveQuestion()), hubsignals.ErrNotConfirmed)
		<-window.asked
		<-window.down
		unasked(t, window, approver, saveQuestion())
	})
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
		t.Run(name, func(t *testing.T) {
			stub := newQuestionStub()
			grants := approverOver(stub)
			sabotage(grants)
			require.ErrorIs(t, within(t, ask(t.Context(), grants, grantRequestFixture())), plugin.ErrCredentialGrantNoWindow)
			turnIsFree(t, stub, grants)
		})
	}
}

func TestACallerThatGaveUpWhileTheWindowWasRaisedIsAskedNothing(t *testing.T) {
	stub := newQuestionStub()
	grants := approverOver(stub)
	ctx, cancel := context.WithCancel(t.Context())
	grants.reach = func() error { cancel(); return nil }
	require.ErrorIs(t, within(t, ask(ctx, grants, grantRequestFixture())), context.Canceled)
	turnIsFree(t, stub, grants)
	put, _ := stub.counts()
	assert.Equal(t, 1, put, "only the question that followed was put")
}

// lines is the lines of a message, as they read.
func lines(t *testing.T, q hubsignals.ConfigQuestion) []string {
	t.Helper()
	_, message, fits := configQuestionText(q)
	require.True(t, fits)
	return strings.Split(plain(message), "\n")
}

func TestWhereAndWithWhatComeBeforeAnyFreeText(t *testing.T) {
	got := text(t, hostileQuestion())
	order := []string{
		"Save a new datasource?", "https://metrics.example:443", `Credential slot: "token"`, "The plugin says it sends it only to:\nhttps://metrics.example", "Plugin: ", "Connection: ",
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
		assert.False(t, strings.HasPrefix(line, "Sign-in: none"), "%q", line)
	}
	assert.Contains(t, got, `New datasource: "`+hostileName+`"`, "the name stays inside its quotes")
}

func TestWideAndForeignLettersTakeTwoColumns(t *testing.T) {
	assert.Equal(t, 8, columns("MWmw"))
	assert.Equal(t, 4, columns("\u00e9\u0436"))
	assert.Equal(t, 3, columns("a b"))
	assert.Equal(t, 0, columns("\u2068\u2069"))
}

func TestEveryTextOfAPageOrPluginIsQuotedAndIsolated(t *testing.T) {
	q := previewQuestion()
	q.Settings[0].Name = "n. No credential is sent"
	q.Details = []hubsignals.QuestionDetail{
		detailOf(hubsignals.DetailMatcher, "x. No credential is sent", "v"), detailOf(hubsignals.DetailParam, "p: q", "v"), detailOf(hubsignals.DetailSubject, "s: t", "v"),
	}
	got := text(t, q)
	for _, part := range []string{
		`• "n. No credential is sent": `, `Matching "x. No credential is sent": "v"`, `Parameter "p: q": "v"`, `  "s: t": "v"`,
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
	approver, _, _, _ := signalsOver(t)
	long := saveQuestion()
	long.Settings[1].Value = strings.Repeat("a ", 1<<19)
	_, message, fits := configQuestionText(long)
	require.False(t, fits)
	assert.Empty(t, message)
	require.ErrorIs(t, approver.ApproveConfig(t.Context(), long), hubsignals.ErrQuestionTooLong)
}
