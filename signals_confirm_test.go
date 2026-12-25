package main

import (
	"context"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
)

func saveQuestion() hubsignals.ConfigQuestion {
	return hubsignals.ConfigQuestion{
		Operation: hubsignals.ConfigSave, Plugin: "atlas", Connection: "c1",
		DatasourceID: "6f1c2b9e-0000-4000-8000-000000000001", Datasource: "main",
		Settings: []hubsignals.QuestionSetting{
			{Name: "url", Value: "https://metrics.example/api", URL: true, URLOrigins: []string{"https://metrics.example:443"}},
			{Name: "tenant", Value: "blue"},
		},
		CredentialSlot: "token", Origins: []string{"https://metrics.example"},
	}
}

func replaceQuestion() hubsignals.ConfigQuestion {
	q := saveQuestion()
	q.Datasource = "renamed"
	q.Settings[0].Changed = true
	q.Replaces = &hubsignals.ReplacedDatasource{
		Name: "main", NameChanged: true, SlotChanged: true, CredentialSlot: "old-token",
		Settings: []hubsignals.QuestionSetting{
			{Name: "url", Value: "https://old.example/api", URL: true, URLOrigins: []string{"https://old.example:443"}, Changed: true},
			{Name: "tenant", Value: "blue"},
			{Name: "gone", Value: "was here", Changed: true},
		},
	}
	return q
}

func detailOf(kind hubsignals.QuestionDetailKind, name, value string) hubsignals.QuestionDetail {
	return hubsignals.QuestionDetail{Kind: kind, Name: name, Value: hubsignals.QuestionText{Text: value, Bytes: len(value)}}
}

func previewQuestion() hubsignals.ConfigQuestion {
	q := saveQuestion()
	q.Operation = hubsignals.ConfigPreview
	q.Settings = q.Settings[:1]
	q.Details = []hubsignals.QuestionDetail{
		detailOf(hubsignals.DetailRecipe, "", "cpu"),
		detailOf(hubsignals.DetailEvaluator, "", "atlas"),
		{Kind: hubsignals.DetailExpression, Value: hubsignals.QuestionText{Text: "sum(rate(x[5m]))", Bytes: 4000}},
		detailOf(hubsignals.DetailParam, "window", "5m"),
		detailOf(hubsignals.DetailSubject, "plugin", "atlas"),
		detailOf(hubsignals.DetailSubject, "authority", "a-1"),
		detailOf(hubsignals.DetailSubject, "type", "box"),
		detailOf(hubsignals.DetailSubject, "id", "one"),
		detailOf(hubsignals.DetailWindow, "", "rows since no limit until no limit, newest first, at most 5"),
	}
	return q
}

// text is the whole of a question as the dialog shows it, with the lines that were wrapped made one again.
func text(t *testing.T, q hubsignals.ConfigQuestion) string {
	t.Helper()
	title, message, fits := configQuestionText(q)
	require.True(t, fits)
	require.NotEmpty(t, title)
	joined := strings.ReplaceAll(title+"\n"+message, isolateEnd+"\n"+continuation+isolate, "")
	return strings.NewReplacer("\n"+continuation, "", isolate, "", isolateEnd, "", string(hardSpace), " ").Replace(joined)
}

func TestTheDialogTextNamesWhatIsAsked(t *testing.T) {
	got := text(t, saveQuestion())
	for _, line := range []string{
		"Save a new datasource?", `Plugin: "atlas"`, `Connection: "c1"`, `New datasource: "main"`,
		`"url" = "https://metrics.example/api"`, "It sends to:\n  https://metrics.example:443\n  (setting \"url\")", `"tenant" = "blue"`,
		`Credential slot: "token"`, "The plugin says it sends it only to:\n  https://metrics.example",
	} {
		assert.Contains(t, got, line)
	}
	assert.NotContains(t, got, "6f1c2b9e", "a new datasource's id says nothing to a person")

	got = text(t, replaceQuestion())
	for _, line := range []string{
		"Replace a datasource?", `Datasource: "renamed"`, `It replaces "main". The name changes.`,
		`"url" (changed) = "https://metrics.example/api"`, `was "https://old.example/api"`, "Until now it sent to:\n  https://old.example:443\n  (setting \"url\")",
		`Removed: "gone" = "was here"`, `Credential slot: "token" (was "old-token")`,
	} {
		assert.Contains(t, got, line)
	}

	got = text(t, previewQuestion())
	for _, line := range []string{
		"Run a query preview?", `Recipe: "cpu"`, `Evaluator: "atlas"`, `Expression: "sum(rate(x[5m]))" (cut: 4000 bytes in all)`, `Parameter "window": "5m"`,
		"Subject:", `  "plugin": "atlas"`, `  "authority": "a-1"`, `  "type": "box"`, `  "id": "one"`, "Window: ", "newest first",
	} {
		assert.Contains(t, got, line)
	}

	unpinned := saveQuestion()
	unpinned.Origins = nil
	assert.Contains(t, strings.ReplaceAll(text(t, unpinned), "\n"+continuation, ""), "pinned to no address: it goes where the settings say.")
	untested := saveQuestion()
	untested.Operation, untested.DatasourceID, untested.CredentialSlot, untested.Replaces = hubsignals.ConfigTest, "", "", nil
	assert.Contains(t, strings.ReplaceAll(text(t, untested), "\n"+continuation, ""), "No credential is sent. None is tested.")
	none := saveQuestion()
	none.CredentialSlot, none.Origins = "", nil
	assert.Contains(t, text(t, none), "Credential: none")

	unsaved := saveQuestion()
	unsaved.Operation, unsaved.DatasourceID, unsaved.CredentialSlot, unsaved.Origins = hubsignals.ConfigTest, "", "", nil
	got = text(t, unsaved)
	assert.Contains(t, got, `Settings that are not saved: "main"`)
	assert.Contains(t, got, "No credential is sent.")

	own := hubsignals.ConfigQuestion{Operation: hubsignals.ConfigDiscover, Plugin: "atlas", Connection: "c1", Details: []hubsignals.QuestionDetail{
		detailOf(hubsignals.DetailMetric, "", "up"), detailOf(hubsignals.DetailLabel, "", "job"), detailOf(hubsignals.DetailMatcher, "zone", "a"),
	}}
	got = text(t, own)
	for _, line := range []string{"the connection's own source", `Metric: "up"`, `Label: "job"`, `Matching "zone": "a"`} {
		assert.Contains(t, got, line)
	}

	removal := saveQuestion()
	removal.Operation = hubsignals.ConfigDelete
	got = text(t, removal)
	assert.Contains(t, got, "Delete a datasource?")
	assert.Contains(t, got, "6f1c2b9e-0000-4000-8000-000000000001")
	assert.NotContains(t, got, "stop reading")

	removal.Stops = []hubsignals.NamedConnection{{Plugin: "beta", PluginName: "Beta", Connection: "kind-ds8", ConnectionName: "kind-ds8"}}
	got = text(t, removal)
	assert.Contains(t, got, "These connections stop reading from it:")
	assert.Contains(t, got, "kind-ds8")
}

func TestASettingThatCanDeceiveIsMarked(t *testing.T) {
	q := saveQuestion()
	q.Settings = append(q.Settings, hubsignals.QuestionSetting{Name: "host", Value: "m\u0435trics.example"},
		hubsignals.QuestionSetting{Name: "note", Value: "see http://x.example", URL: true})
	got := text(t, q)
	assert.Contains(t, got, "WARNING: not all of this is plain ASCII, and no address could be read from it.")
	assert.Equal(t, 1, strings.Count(got, "WARNING"), "a value with an address is told by the address")
	assert.Contains(t, got, `It sends to an address that cannot be named (setting "note")`)
}

func TestTheDialogTextCleansAndBoundsPluginText(t *testing.T) {
	// A bidi override, a zero width space, a newline that would forge a line, a filler that draws nothing, a tag, bytes that are no text and a run of spaces.
	hostile := "a\u202eb\u200bc\nCredential: none\u3164\U000E0041\xff    d\""
	clean := `a\u{202E}b\u{200B}c\u{000A}Credential: none\u{3164}\u{E0041}\x{FF}\u{0020}\u{0020}\u{0020}\u{0020}d\"`
	short := "x\u202ey"
	q := replaceQuestion()
	q.Plugin, q.Connection, q.Datasource, q.CredentialSlot, q.Origins = short, short, short, short, []string{short}
	q.Settings = []hubsignals.QuestionSetting{{Name: short, Value: hostile, URL: true, URLOrigins: []string{short}, Changed: true}}
	q.Replaces.Name, q.Replaces.CredentialSlot = short, short
	q.Replaces.Settings = []hubsignals.QuestionSetting{{Name: short, Value: short, URL: true, URLOrigins: []string{short}, Changed: true}}
	q.Details = []hubsignals.QuestionDetail{detailOf(hubsignals.DetailParam, short, short), detailOf(hubsignals.DetailSubject, short, short)}
	title, message, fits := configQuestionText(q)
	require.True(t, fits)
	for _, r := range title + message {
		host := r == '\n' || string(r) == isolate || string(r) == isolateEnd // The host's own marks.
		require.True(t, host || (unicode.IsGraphic(r) && !unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r)), "%U is shown as it is", r)
	}
	got := strings.ReplaceAll(message, isolateEnd+"\n"+continuation+isolate, "")
	got = strings.NewReplacer("\n"+continuation, "", isolate, "", isolateEnd, "", string(hardSpace), " ").Replace(got)
	// Each text of the question is shown cleaned: the plugin, connection, name, the old name, two slots, the pin, a setting's name, value and origin, the old value
	// and origin, and the names and values of two details.
	assert.GreaterOrEqual(t, strings.Count(got, `\u{202E}`), 16)
	assert.Contains(t, got, clean)
	for _, line := range strings.Split(got, "\n") {
		assert.False(t, strings.HasPrefix(strings.TrimSpace(line), "Credential: none"), "no value makes a line of its own: %q", line)
	}
	for _, line := range strings.Split(message, "\n") {
		assert.LessOrEqual(t, columns(line), questionColumns, "%q", line)
	}

	long := saveQuestion()
	long.Settings[1].Value = strings.Repeat("a", maxQuestionLines*questionColumns)
	_, _, fits = configQuestionText(long)
	assert.False(t, fits, "what a dialog cannot show is not asked")
	long.Settings[1].Value = strings.Repeat("a", 3*questionColumns)
	got = text(t, long)
	assert.Contains(t, got, long.Settings[1].Value, "a value is wrapped and never cut")
}

// signalsOver is the approver of signals that shares the turn of the grants' approver over the stub.
func signalsOver(t *testing.T, stub *questionStub) (hubsignals.ConfigApprover, *dialogApprover, *testClock) {
	t.Helper()
	grants := approverOver(stub)
	clock := newTestClock()
	grants.now = clock.Now
	approver := configApproverFor(grants)
	require.NotNil(t, approver)
	return approver, grants, clock
}

func decide(ctx context.Context, approver hubsignals.ConfigApprover, q hubsignals.ConfigQuestion) <-chan bool {
	answered := make(chan bool, 1)
	go func() { answered <- approver.ApproveConfig(ctx, q) == nil }()
	return answered
}

func decided(t *testing.T, answered <-chan bool) bool {
	t.Helper()
	select {
	case yes := <-answered:
		return yes
	case <-time.After(backstop):
		t.Fatal("the question was not answered")
		return false
	}
}

func TestASignalsQuestionIsAnsweredByThePerson(t *testing.T) {
	for _, yes := range []bool{true, false} {
		stub := newQuestionStub()
		approver, _, _ := signalsOver(t, stub)
		answered := decide(t.Context(), approver, saveQuestion())
		question := stub.next(t)
		title, message, _ := configQuestionText(saveQuestion())
		assert.Equal(t, title, question.title)
		assert.Equal(t, message, question.message)
		if yes {
			question.allow()
		} else {
			question.deny()
		}
		assert.Equal(t, yes, decided(t, answered))
	}
}

func TestASignalsQuestionAndACredentialQuestionNeverStandTogether(t *testing.T) {
	stub := newQuestionStub()
	approver, grants, _ := signalsOver(t, stub)

	granted := ask(t.Context(), grants, grantRequestFixture())
	standing := stub.next(t)
	assert.False(t, decided(t, decide(t.Context(), approver, saveQuestion())))
	standing.allow()
	require.NoError(t, within(t, granted))

	ctx, cancel := context.WithCancel(t.Context())
	answered := decide(ctx, approver, saveQuestion())
	standing = stub.next(t)
	require.ErrorIs(t, within(t, ask(t.Context(), grants, grantRequestAnother())), plugin.ErrCredentialGrantBusy)
	assert.False(t, decided(t, decide(t.Context(), approver, previewQuestion())), "nor two of signals")
	// The caller gives up: the dialog stays, and keeps the turn until a person answers it.
	cancel()
	assert.False(t, decided(t, answered))
	require.ErrorIs(t, within(t, ask(t.Context(), grants, grantRequestAnother())), plugin.ErrCredentialGrantBusy)
	standing.allow()
	again := decide(t.Context(), approver, saveQuestion())
	stub.next(t).allow()
	assert.True(t, decided(t, again))
	_, most := stub.counts()
	assert.Equal(t, 1, most)
}

func TestARefusedQuestionIsNotAskedAgainForAMinute(t *testing.T) {
	stub := newQuestionStub()
	approver, _, clock := signalsOver(t, stub)
	answered := decide(t.Context(), approver, saveQuestion())
	stub.next(t).deny()
	require.False(t, decided(t, answered))

	clock.advance(grantCooldown - time.Nanosecond)
	same := saveQuestion()
	same.DatasourceID = "6f1c2b9e-0000-4000-8000-000000000002" // Each try of a new datasource has an id of its own.
	assert.False(t, decided(t, decide(t.Context(), approver, same)))
	put, _ := stub.counts()
	require.Equal(t, 1, put, "the person was not asked")

	other := saveQuestion()
	other.Settings[0].Value = "https://metrics.example/other"
	answered = decide(t.Context(), approver, other)
	stub.next(t).allow()
	assert.True(t, decided(t, answered), "another question is asked")

	clock.advance(time.Nanosecond)
	answered = decide(t.Context(), approver, same)
	stub.next(t).allow()
	assert.True(t, decided(t, answered))
}

func TestABuildWithNoDialogRefuses(t *testing.T) {
	stub := newQuestionStub()
	stub.fail = errNoQuestionDialog
	approver, grants, _ := signalsOver(t, stub)
	assert.False(t, decided(t, decide(t.Context(), approver, saveQuestion())))
	grants.reach = func() error { return errNoQuestionDialog }
	stub.fail = nil
	assert.False(t, decided(t, decide(t.Context(), approver, saveQuestion())), "no window to ask in")
	put, _ := stub.counts()
	assert.Zero(t, put)
	grants.reach = func() error { return nil }
	answered := decide(t.Context(), approver, saveQuestion())
	stub.next(t).allow()
	assert.True(t, decided(t, answered), "the turn was given back")
}

func TestASignalsQuestionNobodyAnswersIsANo(t *testing.T) {
	stub := newQuestionStub()
	approver, grants, _ := signalsOver(t, stub)
	grants.timeout = time.Nanosecond
	assert.False(t, decided(t, decide(t.Context(), approver, saveQuestion())))
}

func TestAQuestionThatDoesNotFitIsNotPut(t *testing.T) {
	stub := newQuestionStub()
	many := saveQuestion()
	for range maxQuestionLines {
		many.Settings = append(many.Settings, hubsignals.QuestionSetting{Name: "tenant", Value: "blue"})
	}
	_, _, shown := configQuestionText(many)
	assert.False(t, shown, "many short lines do not fit either")
	approver, _, _ := signalsOver(t, stub)
	long := saveQuestion()
	long.Settings[1].Value = strings.Repeat("a", maxQuestionLines*questionColumns)
	assert.False(t, decided(t, decide(t.Context(), approver, long)))
	put, _ := stub.counts()
	assert.Zero(t, put)
}

// The same question is not put again for a while after a no, and the caller is told that apart from a no that was just given.
func TestARepeatAfterANoIsToldApart(t *testing.T) {
	stub := newQuestionStub()
	approver, _, _ := signalsOver(t, stub)
	first := make(chan error, 1)
	go func() { first <- approver.ApproveConfig(t.Context(), saveQuestion()) }()
	stub.next(t).deny()
	refused := <-first
	require.ErrorIs(t, refused, hubsignals.ErrNotConfirmed)
	require.NotErrorIs(t, refused, hubsignals.ErrAskedTooSoon)
	again := approver.ApproveConfig(t.Context(), saveQuestion())
	require.ErrorIs(t, again, hubsignals.ErrAskedTooSoon)
	require.ErrorIs(t, again, hubsignals.ErrNotConfirmed)
}

func TestTheSignalsApproverOfAnInstanceFollowsItsKind(t *testing.T) {
	require.NoError(t, configApproverFor(autoApprover{}).ApproveConfig(t.Context(), saveQuestion()), "a development instance answers yes")
	noWindow := newDialogApprover(func() error { return errNoQuestionDialog }, newQuestionStub().show)
	require.ErrorIs(t, configApproverFor(noWindow).ApproveConfig(t.Context(), saveQuestion()), hubsignals.ErrNotConfirmed)
	assert.Nil(t, configApproverFor(nil), "a hub with no approver does nothing that asks")
}
