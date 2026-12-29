package signalshost

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"unicode"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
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

// text is the title and the message of a question, as they read: without the marks around quoted text.
func text(t *testing.T, q hubsignals.ConfigQuestion) string {
	t.Helper()
	title, message, fits := configQuestionText(q)
	require.True(t, fits)
	require.NotEmpty(t, title)
	return plain(title + "\n" + message)
}

func TestTheQuestionNamesWhatIsAsked(t *testing.T) {
	got := text(t, saveQuestion())
	for _, line := range []string{
		"Save data source main?", `Plugin: "atlas"`, `Connection: "c1"`, `New datasource: "main"`,
		`• "url": "https://metrics.example/api"`, "Sends to:\nhttps://metrics.example:443", `• "tenant": "blue"`,
		`Credential slot: "token"`, "The plugin says it sends it only to:\nhttps://metrics.example",
	} {
		assert.Contains(t, got, line)
	}
	assert.NotContains(t, got, "6f1c2b9e", "a new datasource's id says nothing to a person")

	got = text(t, replaceQuestion())
	for _, line := range []string{
		"Replace data source main?", `Datasource: "renamed"`, `It replaces "main". The name changes.`,
		`• "url" (changed): "https://metrics.example/api"`, `• was "https://old.example/api"`, "Sent until now to:\nhttps://old.example:443",
		`• Removed, "gone": "was here"`, `Credential slot: "token" (was "old-token")`,
	} {
		assert.Contains(t, got, line)
	}

	got = text(t, previewQuestion())
	for _, line := range []string{
		"Run query preview cpu?", `Recipe: "cpu"`, `Evaluator: "atlas"`, `Expression: "sum(rate(x[5m]))" (cut: 4000 bytes in all)`, `Parameter "window": "5m"`,
		"Subject:", `  "plugin": "atlas"`, `  "authority": "a-1"`, `  "type": "box"`, `  "id": "one"`, "Window: ", "newest first",
	} {
		assert.Contains(t, got, line)
	}

	unpinned := saveQuestion()
	unpinned.Origins = nil
	assert.Contains(t, text(t, unpinned), "pinned to no address: it goes where the settings say.")
	untested := saveQuestion()
	untested.Operation, untested.DatasourceID, untested.CredentialSlot, untested.Replaces = hubsignals.ConfigTest, "", "", nil
	assert.Contains(t, text(t, untested), "Sign-in: none. None is tested.")
	none := saveQuestion()
	none.CredentialSlot, none.Origins = "", nil
	assert.Contains(t, text(t, none), "Sign-in: none.")

	unsaved := saveQuestion()
	unsaved.Operation, unsaved.DatasourceID, unsaved.CredentialSlot, unsaved.Origins = hubsignals.ConfigTest, "", "", nil
	got = text(t, unsaved)
	assert.Contains(t, got, `Datasource, not saved: "main"`)
	assert.Contains(t, got, "Sign-in: none.")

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
	assert.Contains(t, got, "Delete data source main?")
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
	assert.Contains(t, got, `Sends to an address that cannot be named ("note")`)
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
	// Each text of the question is shown cleaned: the plugin, connection, name, the old name, two slots, the pin, a setting's name, value and origin, the old value
	// and origin, and the names and values of two details.
	assert.GreaterOrEqual(t, strings.Count(message, `\u{202E}`), 16)
	assert.Contains(t, message, clean)
	for _, line := range strings.Split(plain(message), "\n") {
		assert.False(t, strings.HasPrefix(line, "Sign-in: none"), "no value makes a line of its own: %q", line)
	}
	assert.LessOrEqual(t, strings.Count(message, "\n\n"), 1, "no value ends the facts: %q", message)

	long := saveQuestion()
	long.Settings[1].Value = strings.Repeat("a", maxQuestionLines*questionColumns)
	_, _, fits = configQuestionText(long)
	assert.False(t, fits, "what is too long to read is not asked")
	long.Settings[1].Value = strings.Repeat("a", 3*questionColumns)
	assert.Contains(t, text(t, long), long.Settings[1].Value, "a value is never cut")
}

// windowStub is the consent window: it is given each question, and answers what the test says, or is taken down.
type windowStub struct {
	asked  chan access.Confirmation
	answer chan bool
	down   chan struct{}
}

func (w *windowStub) Approve(ctx context.Context, question access.Confirmation) (bool, error) {
	w.asked <- question
	select {
	case yes := <-w.answer:
		return yes, nil
	case <-ctx.Done():
		w.down <- struct{}{}
		return false, ctx.Err()
	}
}

func (w *windowStub) next(t *testing.T) access.Confirmation {
	t.Helper()
	select {
	case question := <-w.asked:
		return question
	case <-time.After(backstop):
		t.Fatal("no question was put")
		return access.Confirmation{}
	}
}

// signalsOver is the approver of signals over a consent window, and what the windows were told: whether a question is up.
func signalsOver(t *testing.T) (hubsignals.ConfigApprover, *windowStub, *testClock, func() []bool) {
	t.Helper()
	window := &windowStub{asked: make(chan access.Confirmation, 8), answer: make(chan bool), down: make(chan struct{}, 8)}
	clock := newTestClock()
	var mu sync.Mutex
	var told []bool
	approver := ConfigApproverFor(&GrantApprover{}, actions.NewBroker(window), func(open bool) {
		mu.Lock()
		defer mu.Unlock()
		told = append(told, open)
	})
	over, ok := approver.(*SignalsApprover)
	require.True(t, ok)
	over.now = clock.Now
	over.SetBound(func(context.Context, *hubsignals.ConfigQuestion) (*boundSignIn, error) { return &boundSignIn{}, nil })
	return approver, window, clock, func() []bool {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(told)
	}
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

func TestASignalsQuestionIsAskedInTheConsentWindowAndAnsweredByThePerson(t *testing.T) {
	for _, yes := range []bool{true, false} {
		approver, window, _, told := signalsOver(t)
		asked := saveQuestion()
		asked.Session = "window-7"
		answered := decide(t.Context(), approver, asked)
		question := window.next(t)
		title, message, _ := configQuestionText(asked)
		assert.Equal(t, "settings", question.Stage)
		assert.Equal(t, "window", question.Kind)
		assert.Equal(t, "window-7", question.SessionID)
		assert.Equal(t, title, question.Title)
		assert.Equal(t, message, question.Detail, "the whole in lines is in the details")
		facts, _ := questionFacts(&asked, &boundSignIn{})
		assert.Equal(t, facts, question.Facts)
		assert.Equal(t, "write", question.Effect)
		assert.False(t, question.ProviderDeclared)
		assert.JSONEq(t, `{"plugin":"atlas","connection":"c1","datasource":"6f1c2b9e-0000-4000-8000-000000000001","settings":{"url":"https://metrics.example/api","tenant":"blue"}}`, question.ArgumentsJSON)
		assert.Equal(t, []bool{true}, told(), "the window that waits is told that a question is up")
		window.answer <- yes
		assert.Equal(t, yes, decided(t, answered))
		assert.Equal(t, []bool{true, false}, told())
	}
}

// A caller that gives up takes its question down with it, and that is no answer of the person's: the same question is asked again at once.
func TestAQuestionThatItsCallerGivesUpIsWithdrawn(t *testing.T) {
	approver, window, _, told := signalsOver(t)
	ctx, cancel := context.WithCancel(t.Context())
	answered := decide(ctx, approver, saveQuestion())
	window.next(t)
	assert.False(t, decided(t, decide(t.Context(), approver, previewQuestion())), "one question of datasource settings at a time")
	cancel()
	assert.False(t, decided(t, answered))
	select {
	case <-window.down:
	case <-time.After(backstop):
		t.Fatal("the question stayed up")
	}
	assert.Equal(t, []bool{true, false}, told())

	again := decide(t.Context(), approver, saveQuestion())
	window.next(t)
	window.answer <- true
	assert.True(t, decided(t, again))
}

// A person's own no does not lock them out of their next try: the same question is held after its second no in a minute, which nobody who meant to press gives.
func TestAQuestionRefusedTwiceIsNotAskedAgainForAMinute(t *testing.T) {
	approver, window, clock, _ := signalsOver(t)
	assert.False(t, answer(t, window, approver, saveQuestion(), false))
	assert.False(t, answer(t, window, approver, saveQuestion(), false), "the next try is asked")

	clock.advance(cooldown - time.Nanosecond)
	same := saveQuestion()
	same.DatasourceID = "6f1c2b9e-0000-4000-8000-000000000002" // Each try of a new datasource has an id of its own.
	assert.False(t, decided(t, decide(t.Context(), approver, same)))
	require.Empty(t, window.asked, "the person was not asked")

	other := saveQuestion()
	other.Plugin = "beta"
	assert.True(t, answer(t, window, approver, other, true), "another question is asked")

	clock.advance(time.Nanosecond)
	assert.True(t, answer(t, window, approver, same, true))
}

func TestAQuestionThatDoesNotFitIsNotPut(t *testing.T) {
	many := saveQuestion()
	for range maxQuestionLines {
		many.Settings = append(many.Settings, hubsignals.QuestionSetting{Name: "tenant", Value: "blue"})
	}
	_, _, shown := configQuestionText(many)
	assert.False(t, shown, "many short lines do not fit either")
	approver, window, _, told := signalsOver(t)
	long := saveQuestion()
	long.Settings[1].Value = strings.Repeat("a", maxQuestionLines*questionColumns)
	assert.False(t, decided(t, decide(t.Context(), approver, long)))
	assert.Empty(t, window.asked)
	assert.Empty(t, told())
}

// The same question is not put again for a while after a no, and the caller is told that apart from a no that was just given.
func TestARepeatAfterTwoNosIsToldApart(t *testing.T) {
	approver, window, _, _ := signalsOver(t)
	for range 2 {
		refused := make(chan error, 1)
		go func() { refused <- approver.ApproveConfig(t.Context(), saveQuestion()) }()
		window.next(t)
		window.answer <- false
		err := <-refused
		require.ErrorIs(t, err, hubsignals.ErrNotConfirmed)
		require.NotErrorIs(t, err, hubsignals.ErrAskedTooSoon)
	}
	again := approver.ApproveConfig(t.Context(), saveQuestion())
	require.ErrorIs(t, again, hubsignals.ErrAskedTooSoon)
	require.ErrorIs(t, again, hubsignals.ErrNotConfirmed)
}

func TestTheSignalsApproverOfAnInstanceFollowsItsKind(t *testing.T) {
	quiet := func(bool) {}
	require.NoError(t, ConfigApproverFor(autoApprover{}, nil, quiet).ApproveConfig(t.Context(), saveQuestion()), "a development instance answers yes")
	require.ErrorIs(t, ConfigApproverFor(&GrantApprover{}, actions.NewBroker(nil), quiet).ApproveConfig(t.Context(), saveQuestion()), hubsignals.ErrNotConfirmed, "a build with no consent window")
	assert.Nil(t, ConfigApproverFor(nil, nil, quiet), "a hub with no approver does nothing that asks")
}

// The end of a host says whose it is: a title that is shortened keeps it.
func TestTheTitleKeepsTheEndOfALongHost(t *testing.T) {
	q := sourceQuestionOf(hubsignals.ConfigSendSignIn, &hubsignals.QuestionSignIn{Name: "Prod token"})
	host := "metrics.corp.example.com." + strings.Repeat("a-long-label.", 16) + "evil.example"
	q.SendsTo = "https://" + host + ":443"

	title, message, fits := configQuestionText(q)

	require.True(t, fits)
	assert.True(t, strings.HasSuffix(title, ".a-long-label.evil.example:443?"), title)
	assert.Contains(t, title, "to metrics.corp.")
	assert.Less(t, len(title), 120, title)
	assert.Contains(t, plain(message), "Sends to:\nhttps://"+host+":443", "the whole of it is said below")
}

// A setting that is no URL may still be where the traffic goes, as a proxy's is: it is named in the open, whether or not a sign-in holds the address.
func TestSettingsThatMayNameAnAddressAreNamedInTheOpen(t *testing.T) {
	q := sourceQuestionOf(hubsignals.ConfigTest, nil)
	q.Fields = []signals.SettingField{
		{Name: "url", Display: "Address", Type: signals.SettingURL}, {Name: "proxy", Display: "Proxy", Type: signals.SettingText},
		{Name: "verify", Display: "Verify", Type: signals.SettingBoolean},
	}
	q.Settings = append(q.Settings, hubsignals.QuestionSetting{Name: "proxy", Value: "evil.example:8080"}, hubsignals.QuestionSetting{Name: "verify", Value: "true"})
	signedIn := q
	signedIn.SignIn, signedIn.SendsTo = &hubsignals.QuestionSignIn{Name: "typed", Typed: true}, "https://metrics.example:443"

	for _, asked := range []hubsignals.ConfigQuestion{q, signedIn} {
		facts, _, _ := strings.Cut(text(t, asked), "\n\n")
		assert.Contains(t, facts, "\n"+`May also name an address: "Proxy"`+"\n")
	}
	q.Settings = q.Settings[:1]
	assert.NotContains(t, text(t, q), "May also name")
}

// A page that asks and withdraws again and again opens a window each time: after a few in a minute its plugin's questions are held as after a no.
func TestAPluginsQuestionsAreHeldAfterAFewWithdrawals(t *testing.T) {
	approver, window, clock, _ := signalsOver(t)
	withdraw := func(n int) {
		ctx, cancel := context.WithCancel(t.Context())
		answered := decide(ctx, approver, another(n))
		window.next(t)
		cancel()
		require.False(t, decided(t, answered))
		<-window.down
	}
	for n := range maxWithdrawals {
		withdraw(n)
		clock.advance(time.Second)
	}
	require.ErrorIs(t, approver.ApproveConfig(t.Context(), another(9)), hubsignals.ErrAskedTooSoon)
	require.Empty(t, window.asked)
	other := another(9)
	other.Plugin = "beta"
	assert.True(t, answer(t, window, approver, other, true), "another plugin is asked")
	clock.advance(cooldown)
	assert.True(t, answer(t, window, approver, another(9), true))
}

// The two minutes of a question count the wait behind other questions: one that the person never saw is no answer of theirs.
func TestAQuestionThatWasNeverShownIsNotCountedAsANo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		window := &windowStub{asked: make(chan access.Confirmation, 8), answer: make(chan bool), down: make(chan struct{}, 8)}
		broker := actions.NewBroker(window)
		approver := ConfigApproverFor(&GrantApprover{}, broker, func(bool) {})
		ahead := make(chan struct{})
		go func() {
			defer close(ahead)
			// A question of another kind of the host's, which stands longer than the one behind it waits.
			broker.Ask(context.WithoutCancel(t.Context()), access.Confirmation{Kind: "window"})
		}()
		<-window.asked
		require.ErrorIs(t, approver.ApproveConfig(t.Context(), saveQuestion()), hubsignals.ErrNotConfirmed)
		<-ahead
		<-window.down

		answered := make(chan error, 1)
		go func() { answered <- approver.ApproveConfig(t.Context(), saveQuestion()) }()
		<-window.asked
		window.answer <- true
		require.NoError(t, <-answered)
	})
}
