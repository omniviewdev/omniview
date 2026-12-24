package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/plugin"
)

// backstop is how long a test waits for a call that should have been refused at once, or for a dialog that should have been put, before it
// says that it was not. It decides no result: it only keeps a fault from being a wait that never ends.
const backstop = 10 * time.Second

// grantRequestFixture is the question of a plugin that wants to read a credential.
func grantRequestFixture() plugin.GrantRequest {
	return plugin.GrantRequest{
		Purpose: plugin.GrantToBind, Plugin: "atlas", PluginName: "Atlas", Credential: "cred-1", Label: "ci token", Type: "core.bearer/v1",
	}
}

// grantRequestAnother is the same plugin's question about another credential.
func grantRequestAnother() plugin.GrantRequest {
	request := grantRequestFixture()
	request.Credential = "cred-2"
	return request
}

// shownQuestion is a question that the dialog was asked to show, with the two buttons that a person can press.
type shownQuestion struct {
	title, message string
	allow, deny    func()
}

// questionStub is the native dialog of a test: it says what it was asked to show, and counts what stands on the screen as a dialog that cannot
// be taken down does: a dialog stands until a button of it is pressed, and the test presses the buttons. A dialog is answered once, by the
// first button that is pressed.
type questionStub struct {
	shows chan shownQuestion
	fail  error

	mu       sync.Mutex
	put      int
	standing int
	most     int
}

func newQuestionStub() *questionStub {
	return &questionStub{shows: make(chan shownQuestion, 64), fail: nil, mu: sync.Mutex{}, put: 0, standing: 0, most: 0}
}

func (s *questionStub) show(title, message string, allow, deny func()) error {
	if s.fail != nil {
		return s.fail
	}
	s.mu.Lock()
	s.put++
	s.standing++
	s.most = max(s.most, s.standing)
	s.mu.Unlock()
	var gone sync.Once
	pressed := func(press func()) func() {
		return func() {
			gone.Do(func() {
				s.mu.Lock()
				s.standing--
				s.mu.Unlock()
			})
			press()
		}
	}
	s.shows <- shownQuestion{title: title, message: message, allow: pressed(allow), deny: pressed(deny)}
	return nil
}

// next is the dialog that the approver put next.
func (s *questionStub) next(t *testing.T) shownQuestion {
	t.Helper()
	select {
	case question := <-s.shows:
		return question
	case <-time.After(backstop):
		t.Fatal("no dialog was put")
		return shownQuestion{title: "", message: "", allow: nil, deny: nil}
	}
}

// counts is how many dialogs were put, and the most that stood at once.
func (s *questionStub) counts() (int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.put, s.most
}

// testClock is the clock of a test: a cool-down ends when the test says so, and not when the time that the test takes has passed.
type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func newTestClock() *testClock { return &testClock{mu: sync.Mutex{}, now: time.Unix(1_700_000_000, 0)} }

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) advance(by time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(by)
}

// approverOver is the approver over the stub, with a window to ask in, all the time that a person needs, and a clock that stands still.
func approverOver(stub *questionStub) *dialogApprover {
	approver := newDialogApprover(func() error { return nil }, stub.show)
	approver.timeout = time.Hour
	approver.now = newTestClock().Now
	return approver
}

// ask puts the question to the approver and says what it answered.
func ask(ctx context.Context, approver plugin.GrantApprover, request plugin.GrantRequest) <-chan error {
	answered := make(chan error, 1)
	go func() { answered <- approver.ApproveGrant(ctx, request) }()
	return answered
}

// within is what a call that was asked answered.
func within(t *testing.T, answered <-chan error) error {
	t.Helper()
	select {
	case err := <-answered:
		return err
	case <-time.After(backstop):
		t.Fatal("the call did not return")
		return nil
	}
}

// refused is what a question that is refused at once is told: the call has a deadline, so that one that was not refused, and waits for a
// person, ends as a failure and not as a wait.
func refused(t *testing.T, approver *dialogApprover, request plugin.GrantRequest) error {
	t.Helper()
	ctx, stop := context.WithTimeout(t.Context(), backstop)
	defer stop()
	return approver.ApproveGrant(ctx, request)
}

// The instance's own kind decides who answers, as it decides the key custody (TestCredentialCustodyFollowsTheKindOfTheInstance): a
// development instance, which has a workspace and a key in a file, asks nobody and needs no window; every other instance asks a person, and
// where there is no window to ask in it refuses, and never says yes.
func TestTheApproverOfAnInstanceFollowsItsKind(t *testing.T) {
	home := t.TempDir()
	noWindow := func() error { return errors.New("no window") }
	handWritten := resolveDevelopment(t, home).Descriptor
	handWritten.Channel = "stable"
	cases := map[string]struct {
		approver plugin.GrantApprover
		answer   error
	}{
		"a development instance":                        {credentialApprover(resolveDevelopment(t, home).Descriptor, noWindow), nil},
		"a stable production instance":                  {credentialApprover(resolveProduction(t, home, "stable").Descriptor, noWindow), plugin.ErrCredentialGrantNoWindow},
		"a nightly production instance":                 {credentialApprover(resolveProduction(t, home, "nightly").Descriptor, noWindow), plugin.ErrCredentialGrantNoWindow},
		"a feature-channel production instance":         {credentialApprover(resolveProduction(t, home, "feature-abc").Descriptor, noWindow), plugin.ErrCredentialGrantNoWindow},
		"a descriptor that says development and is not": {credentialApprover(handWritten, noWindow), plugin.ErrCredentialGrantNoWindow},
	}
	for name, row := range cases {
		t.Run(name, func(t *testing.T) {
			require.ErrorIs(t, row.approver.ApproveGrant(t.Context(), grantRequestFixture()), row.answer)
		})
	}
}

// The dialog is the host's words, as the request says them, with the two buttons: a person's yes is a yes, and a no is a no, and the first
// button that is pressed decides.
func TestTheDialogApproverAnswersWhatThePersonPressed(t *testing.T) {
	title, message := grantRequestFixture().Prompt()
	for name, row := range map[string]struct {
		press  func(shownQuestion)
		answer error
	}{
		"allow":                      {func(q shownQuestion) { q.allow() }, nil},
		"don't allow":                {func(q shownQuestion) { q.deny() }, plugin.ErrCredentialGrantDenied},
		"don't allow and then allow": {func(q shownQuestion) { q.deny(); q.allow() }, plugin.ErrCredentialGrantDenied},
		"allow and then don't allow": {func(q shownQuestion) { q.allow(); q.deny() }, nil},
	} {
		t.Run(name, func(t *testing.T) {
			stub := newQuestionStub()
			answered := ask(t.Context(), approverOver(stub), grantRequestFixture())

			question := stub.next(t)
			require.Equal(t, title, question.title)
			require.Equal(t, message, question.message, "what the person reads is what the request says, and nothing else")
			row.press(question)

			require.Equal(t, row.answer, within(t, answered))
		})
	}
}

// A dialog that is modal in the call that shows it (Windows) is answered before the call returns: the answer is told all the same, the turn
// is free afterwards, and a yes starts no cool-down.
func TestTheDialogApproverAnswersADialogThatIsAnsweredInsideTheCallThatShowsIt(t *testing.T) {
	approver := newDialogApprover(func() error { return nil }, func(_, _ string, allow, _ func()) error {
		allow()
		return nil
	})
	approver.timeout = time.Hour

	for range 3 {
		require.NoError(t, refused(t, approver, grantRequestFixture()))
	}
}

// A question is refused, never allowed, when nobody can be asked or nobody answers: a host that has no window to put it in, a dialog that
// cannot be shown, the time that it stands, and a caller that gives up. A button that is pressed once the question was refused changes
// nothing, and does not wait.
func TestTheDialogApproverRefusesWhatNobodyAnswers(t *testing.T) {
	// The first needs no answer and no time: nothing is ever pressed, and a question that is put anyway ends as unanswered at once, so that a
	// refusal that is lost is a failure and not a wait.
	t.Run("there is no window to ask in", func(t *testing.T) {
		stub := newQuestionStub()
		approver := approverOver(stub)
		approver.timeout = time.Nanosecond
		approver.reach = func() error { return errors.New("no window") }

		require.ErrorIs(t, approver.ApproveGrant(t.Context(), grantRequestFixture()), plugin.ErrCredentialGrantNoWindow)
		put, _ := stub.counts()
		require.Zero(t, put, "no question was put")
		require.ErrorIs(t, approver.ApproveGrant(t.Context(), grantRequestFixture()), plugin.ErrCredentialGrantNoWindow,
			"and the turn was given back, so that the next one is refused for the same reason and not as one that has to wait")
	})
	t.Run("the dialog cannot be shown", func(t *testing.T) {
		stub := newQuestionStub()
		stub.fail = errNoQuestionDialog
		approver := approverOver(stub)

		require.ErrorIs(t, refused(t, approver, grantRequestFixture()), plugin.ErrCredentialGrantNoWindow)
		require.ErrorIs(t, refused(t, approver, grantRequestFixture()), plugin.ErrCredentialGrantNoWindow,
			"and nothing stands, so that the next one is refused for the same reason and not as one that has to wait")
	})
	t.Run("a dialog that could not be shown, after the caller gave up, gives the turn back", func(t *testing.T) {
		entered, release := make(chan struct{}), make(chan struct{})
		var first sync.Once
		approver := newDialogApprover(func() error { return nil }, func(_, _ string, _, _ func()) error {
			first.Do(func() {
				close(entered)
				<-release
			})
			return errNoQuestionDialog
		})
		approver.timeout = time.Hour
		ctx, giveUp := context.WithCancel(t.Context())
		answered := ask(ctx, approver, grantRequestFixture())
		<-entered
		giveUp()
		require.ErrorIs(t, within(t, answered), context.Canceled)

		close(release)

		require.Eventually(t, func() bool {
			return !errors.Is(refused(t, approver, grantRequestFixture()), plugin.ErrCredentialGrantBusy)
		}, backstop, time.Millisecond, "nothing stands, so the turn is free once the failure is known")
	})
	t.Run("nobody answers in time", func(t *testing.T) {
		stub := newQuestionStub()
		approver := approverOver(stub)
		approver.timeout = time.Nanosecond

		require.ErrorIs(t, approver.ApproveGrant(t.Context(), grantRequestFixture()), plugin.ErrCredentialGrantUnanswered)
		late := stub.next(t)
		late.allow()
		late.deny()
	})
	t.Run("the caller gives up", func(t *testing.T) {
		stub := newQuestionStub()
		ctx, giveUp := context.WithCancel(t.Context())
		answered := ask(ctx, approverOver(stub), grantRequestFixture())

		stub.next(t)
		giveUp()

		require.ErrorIs(t, within(t, answered), context.Canceled)
	})
	t.Run("the caller has given up already", func(t *testing.T) {
		stub := newQuestionStub()
		ctx, giveUp := context.WithCancel(t.Context())
		giveUp()

		require.ErrorIs(t, approverOver(stub).ApproveGrant(ctx, grantRequestFixture()), context.Canceled)
		put, _ := stub.counts()
		require.Zero(t, put, "no dialog is put for a call that is gone")
	})
}

// A page can make the host ask, and can ask in a loop: one dialog stands at a time, and every question that comes while one stands is
// refused, not queued. Fifty calls at once put one dialog and are forty-nine refusals; and once the person has said no, fifty more put none.
func TestAFloodOfQuestionsPutsOneDialogAndRefusesTheRest(t *testing.T) {
	stub := newQuestionStub()
	approver := approverOver(stub)
	const calls = 50
	answers := make(chan error, calls)
	ctx, stop := context.WithTimeout(t.Context(), backstop)
	defer stop()
	flood := func() {
		for range calls {
			go func() { answers <- approver.ApproveGrant(ctx, grantRequestFixture()) }()
		}
	}

	flood()
	for range calls - 1 {
		require.ErrorIs(t, within(t, answers), plugin.ErrCredentialGrantBusy, "refused at once, and not waiting for the turn")
	}
	question := stub.next(t)
	put, most := stub.counts()
	require.Equal(t, 1, put, "one dialog for fifty calls")
	require.Equal(t, 1, most)

	question.deny()
	require.ErrorIs(t, within(t, answers), plugin.ErrCredentialGrantDenied, "and the call that put it is told what the person pressed")

	flood()
	for range calls {
		require.ErrorIs(t, within(t, answers), plugin.ErrCredentialGrantRefusedRecently, "the pair that the person did not allow is not asked again")
	}
	put, most = stub.counts()
	require.Equal(t, 1, put, "none of the fifty put a dialog")
	require.Equal(t, 1, most)
}

// The native dialog cannot be taken down, so a question that nobody answered in time, or whose caller gave up, still stands on the screen,
// and holds its turn: no other question is put over it, whether about the same pair or another, and what a person presses on it, late as
// it is, is discarded and frees the turn for the next question, which is asked, and is not allowed by it.
func TestAQuestionNobodyAnsweredStillStandsAndKeepsItsTurnUntilAPersonPressesAButton(t *testing.T) {
	requireTheDialogKeepsItsTurn := func(t *testing.T, stub *questionStub, approver *dialogApprover, standing shownQuestion) {
		t.Helper()
		approver.timeout = time.Hour
		for _, request := range []plugin.GrantRequest{grantRequestFixture(), grantRequestAnother()} {
			require.ErrorIs(t, refused(t, approver, request), plugin.ErrCredentialGrantBusy)
		}
		put, most := stub.counts()
		require.Equal(t, 1, put, "no other dialog was put over the one that stands")
		require.Equal(t, 1, most)

		standing.allow()
		next := ask(t.Context(), approver, grantRequestFixture())
		question := stub.next(t)
		put, _ = stub.counts()
		require.Equal(t, 2, put, "the turn is free, and the question is put: the late yes allowed nothing")
		question.deny()
		require.ErrorIs(t, within(t, next), plugin.ErrCredentialGrantDenied)
	}

	t.Run("its time is up", func(t *testing.T) {
		stub := newQuestionStub()
		approver := approverOver(stub)
		approver.timeout = time.Nanosecond
		require.ErrorIs(t, approver.ApproveGrant(t.Context(), grantRequestFixture()), plugin.ErrCredentialGrantUnanswered)

		requireTheDialogKeepsItsTurn(t, stub, approver, stub.next(t))
	})
	t.Run("its caller gives up", func(t *testing.T) {
		stub := newQuestionStub()
		approver := approverOver(stub)
		ctx, giveUp := context.WithCancel(t.Context())
		answered := ask(ctx, approver, grantRequestFixture())
		standing := stub.next(t)
		giveUp()
		require.ErrorIs(t, within(t, answered), context.Canceled)

		requireTheDialogKeepsItsTurn(t, stub, approver, standing)
	})
	t.Run("a no that comes late is still a no", func(t *testing.T) {
		stub := newQuestionStub()
		approver := approverOver(stub)
		approver.timeout = time.Nanosecond
		require.ErrorIs(t, approver.ApproveGrant(t.Context(), grantRequestFixture()), plugin.ErrCredentialGrantUnanswered)

		stub.next(t).deny()

		require.ErrorIs(t, refused(t, approver, grantRequestFixture()), plugin.ErrCredentialGrantRefusedRecently)
	})
}

// After a no, a pair is not asked about again for the cool-down, down to its last second; every other pair is asked, one at a time; and a
// yes starts no cool-down.
func TestAfterANoThePairIsNotAskedAgainForAMinuteAndEveryOtherPairIsAsked(t *testing.T) {
	stub := newQuestionStub()
	approver := approverOver(stub)
	clock := newTestClock()
	approver.now = clock.Now

	no := ask(t.Context(), approver, grantRequestFixture())
	stub.next(t).deny()
	require.ErrorIs(t, within(t, no), plugin.ErrCredentialGrantDenied)

	clock.advance(grantCooldown - time.Second)
	require.ErrorIs(t, refused(t, approver, grantRequestFixture()), plugin.ErrCredentialGrantRefusedRecently)
	put, _ := stub.counts()
	require.Equal(t, 1, put, "no dialog for a pair that is cooling down")

	elsewhere := ask(t.Context(), approver, grantRequestAnother())
	stub.next(t).allow()
	require.NoError(t, within(t, elsewhere), "another credential of the plugin is another pair")
	otherPlugin := grantRequestFixture()
	otherPlugin.Plugin = "boreal"
	another := ask(t.Context(), approver, otherPlugin)
	stub.next(t).allow()
	require.NoError(t, within(t, another), "and so is the credential for another plugin")

	clock.advance(time.Second)
	again := ask(t.Context(), approver, grantRequestFixture())
	stub.next(t).allow()
	require.NoError(t, within(t, again), "the pair is asked again when the minute is out")
	next := ask(t.Context(), approver, grantRequestFixture())
	stub.next(t).deny()
	require.ErrorIs(t, within(t, next), plugin.ErrCredentialGrantDenied, "a yes did not start a cool-down: it is asked at once")
}

// The refusing button is the default, which Return presses, and the one that cancels, which Escape or the close box presses where the
// platform gives the dialog one, whatever the platform: a stray key on a question that nobody asked for must never allow it. It is checked
// on the dialog's options, which Wails reads on every platform; the native check of the dialog (macOS) covered the keys themselves.
func TestTheRefusingButtonIsTheDefaultAndTheCancelOfTheDialogOnEveryPlatform(t *testing.T) {
	for _, goos := range []string{"darwin", "linux", "windows"} {
		t.Run(goos, func(t *testing.T) {
			var allowed, refusedCount int
			buttons := buttonsFor(goos)
			dialog := grantDialog(new(application.DialogManager), "a title", "a message", buttons,
				func() { allowed++ }, func() { refusedCount++ })

			require.Equal(t, application.QuestionDialogType, dialog.DialogType)
			require.Equal(t, "a title", dialog.Title)
			require.Equal(t, "a message", dialog.Message)
			require.Len(t, dialog.Buttons, 2)
			var keys, plain []*application.Button
			for _, button := range dialog.Buttons {
				if button.IsDefault || button.IsCancel {
					keys = append(keys, button)
				} else {
					plain = append(plain, button)
				}
			}
			require.Len(t, keys, 1, "one button takes both keys")
			require.True(t, keys[0].IsDefault && keys[0].IsCancel)
			require.Equal(t, buttons.deny, keys[0].Label)
			keys[0].Callback()
			require.Equal(t, [2]int{0, 1}, [2]int{allowed, refusedCount}, "the button of the keys refuses")
			require.Len(t, plain, 1)
			require.Equal(t, buttons.allow, plain[0].Label)
			plain[0].Callback()
			require.Equal(t, [2]int{1, 1}, [2]int{allowed, refusedCount}, "and the other allows")
		})
	}
}

// On Windows, Wails shows the question in a message box when it cannot have a task dialog, and a message box has Yes and No: its default is
// No only when the default button's caption is "No", and it answers the buttons that carry the captions "Yes" and "No" (Wails v3.1.0,
// calculateMessageDialogFlags and messageBoxButtonFor). With "Don't Allow" the default was Yes, and Return allowed.
func TestOnWindowsTheButtonsAreYesAndNoSoTheFallbackMessageBoxDefaultsToNo(t *testing.T) {
	windows := buttonsFor("windows")
	require.Equal(t, "no", strings.ToLower(strings.TrimSpace(windows.deny)))
	require.Equal(t, "yes", strings.ToLower(strings.TrimSpace(windows.allow)))
	for _, goos := range []string{"darwin", "linux"} {
		require.Equal(t, grantButtons{allow: "Allow", deny: "Don't Allow"}, buttonsFor(goos), goos)
	}
}
