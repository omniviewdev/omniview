package main

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/keycustody"
)

// grantAnswerTimeout is how long the call that put a question whether a plugin may read a credential waits for the answer before it is
// refused: the time that the MCP relay gives the confirmations that it asks of a person (internal/mcprelay). The dialog is not taken down
// then, because it cannot be: it stands until a person presses one of its buttons, and its question holds its turn until then
// (dialogApprover).
const grantAnswerTimeout = 2 * time.Minute

// grantCooldown is how long a pair of a plugin and a credential is not asked about again after a person did not allow it. A page can make
// the host ask, and without this it could make it ask again at each no. The Credentials page cannot end it early: the host cannot tell that
// page's calls from a plugin's, the windows of the plugins being in its realm, which is why a person is asked at all. It is kept in memory,
// so that a restart of the host clears it.
const grantCooldown = time.Minute

// errNoQuestionDialog is why a question could not be shown: there is no application to show it from, or the build has no native window.
var errNoQuestionDialog = errors.New("there is no dialog to ask in")

// autoApprover answers every question with a yes, without asking: the approver of a development instance, which a developer runs from a
// workspace, with credentials that are the developer's own and a key in a file beside them (keycustody.DevelopmentFile), and which the
// development CLI drives with no person at the window. No other instance has one.
type autoApprover struct{}

func (autoApprover) ApproveGrant(context.Context, plugin.GrantRequest) error { return nil }

// credentialApprover selects who answers the question whether a plugin may read a credential, from the descriptor that instance.Resolve
// made for the instance and from nothing else, as credentialCustody selects the key custody: a development instance is the one whose
// descriptor keycustody.DevelopmentFrom accepts (Kind "development" on the "local" channel, with a workspace), and it gets the
// autoApprover. Every other instance, a production one and one that is neither, gets a person: the native question dialog, after reach has
// raised the main window (dialogApprover).
func credentialApprover(descriptor devcontract.InstanceDescriptor, reach func() error) plugin.GrantApprover {
	if _, err := keycustody.DevelopmentFrom(descriptor); err == nil {
		return autoApprover{}
	}
	return newDialogApprover(reach, nativeQuestion)
}

// questionDialog shows a question with two buttons, and has allow or deny called, once, when a person presses one of them. It returns
// when the question is up, and does not wait for the answer (a platform whose dialog is modal in the call answers in it): allow and deny are
// called from the window system, and must not wait for anything. It fails when the question cannot be shown.
type questionDialog func(title, message string, allow, deny func()) error

// goosWindows is the name that runtime.GOOS has on Windows.
const goosWindows = "windows"

// grantButtons are the captions of the two buttons of a question.
type grantButtons struct{ allow, deny string }

// buttonsFor is the captions of the buttons on the platform that goos names. They are Allow and Don't Allow, as a permission prompt words
// them, and Yes and No on Windows, for more than looks. Wails shows a question in a task dialog, with the captions that it is given, and in
// a message box when it cannot have one (no Common Controls 6 manifest, or the call fails). A message box has Yes and No and no other
// captions, and its default is No only when the default button's caption is "No" (calculateMessageDialogFlags in Wails v3.1.0): with
// Don't Allow it was Yes, and Return allowed. Yes and No answer the buttons of those captions (messageBoxButtonFor), so with these Return
// refuses on both.
func buttonsFor(goos string) grantButtons {
	if goos == goosWindows {
		return grantButtons{allow: "Yes", deny: "No"}
	}
	return grantButtons{allow: "Allow", deny: "Don't Allow"}
}

// grantDialog is the question as a Wails dialog, not shown yet. The refusing button is the default, which Return presses, and the one that
// cancels, which Escape or the close box presses where the platform gives the dialog one: a stray key that lands on a question that nobody
// asked for must never allow it. (On macOS Wails gives a default button no key but Return, so Escape does nothing there, and the question
// stands until a button is pressed.) The other button is neither.
func grantDialog(
	dialogs *application.DialogManager, title, message string, buttons grantButtons, allow, deny func(),
) *application.MessageDialog {
	question := dialogs.Question().SetTitle(title).SetMessage(message)
	refuse := question.AddButton(buttons.deny).OnClick(deny)
	question.AddButton(buttons.allow).OnClick(allow)
	return question.SetDefaultButton(refuse).SetCancelButton(refuse)
}

// nativeQuestion is questionDialog over Wails' Dialog.Question, which the host draws and no page can: a dialog that stops the application's
// windows until it is answered (grantDialog). The build that has no native window (the server build, whose dialogs show nothing) cannot
// ask, and says so at once rather than let the question stand unanswered.
func nativeQuestion(title, message string, allow, deny func()) error {
	app := application.Get()
	if app == nil || serverBuild {
		return errNoQuestionDialog
	}
	grantDialog(app.Dialog, title, message, buttonsFor(runtime.GOOS), allow, deny).Show()
	return nil
}

// grantPair is the pair of a plugin and a credential that a question is about.
type grantPair struct{ plugin, credential string }

// dialogApprover puts a question to a person in a native dialog, and answers when the person has decided, when timeout is up, or when the
// caller gives up. reach raises the window that the question is for and fails when there is none (a host whose window is not there yet): a
// question that nobody can see is not asked, and is not taken for a yes.
//
// A page can make the host ask (the grant is its call, and only the answer is not), so three rules keep it from burying the window in
// questions:
//
//   - One dialog stands at a time, and it stands until a person presses one of its buttons. The native dialog cannot be taken down: a
//     question whose time was up, or whose caller gave up, stays on the screen and holds its turn, so that no other is put over it. What
//     it is answered with then is discarded: the call that asked is gone, and nothing is allowed by it.
//   - A question that comes while one stands is refused (ErrCredentialGrantBusy), and not kept to be put later: a queue would put a dialog
//     for each call in the end, and a refusal costs the caller nothing.
//   - A pair that a person did not allow is not asked about again for cooldown (ErrCredentialGrantRefusedRecently), so that a page cannot
//     ask it in a loop either. A pair that was allowed is not held back.
type dialogApprover struct {
	reach    func() error
	show     questionDialog
	timeout  time.Duration
	cooldown time.Duration
	now      func() time.Time

	mu sync.Mutex
	// standing is whether a dialog is on the screen: from the moment that a question takes the turn until a person presses one of its
	// buttons, or until it is known that it was never shown.
	standing bool
	// coolingDown is when each pair that a person did not allow may be asked about again.
	coolingDown map[grantPair]time.Time
}

func newDialogApprover(reach func() error, show questionDialog) *dialogApprover {
	return &dialogApprover{
		reach: reach, show: show, timeout: grantAnswerTimeout, cooldown: grantCooldown, now: time.Now,
		mu: sync.Mutex{}, standing: false, coolingDown: map[grantPair]time.Time{},
	}
}

// ApproveGrant shows request as its Prompt says it, and waits for the person, for the time to be up, or for the caller to give up. A
// question that is refused for any of the last two stands on the screen all the same (dialogApprover).
func (a *dialogApprover) ApproveGrant(ctx context.Context, request plugin.GrantRequest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	pair := grantPair{plugin: request.Plugin, credential: string(request.Credential)}
	release, err := a.take(pair)
	if err != nil {
		return err
	}
	if a.raise() != nil {
		release()
		return plugin.ErrCredentialGrantNoWindow
	}
	if err = ctx.Err(); err != nil {
		release()
		return err
	}
	return a.ask(ctx, release, pair, request)
}

// ask puts the question, whose turn the caller holds, and waits. Once the dialog is up the turn is given back by the answer of the person
// and by nothing else: not by the time being up and not by the caller giving up. A dialog that could not be shown gives it back at once,
// whether or not the caller is still waiting to be told.
func (a *dialogApprover) ask(ctx context.Context, release func(), pair grantPair, request plugin.GrantRequest) error {
	decided := make(chan error, 1)
	var once sync.Once
	answer := func(err error) func() {
		return func() {
			once.Do(func() {
				a.answered(release, pair, err != nil)
				decided <- err
			})
		}
	}
	title, message := request.Prompt()
	shown := make(chan error, 1)
	go func(done chan<- error) {
		done <- a.put(release, title, message, answer(nil), answer(plugin.ErrCredentialGrantDenied))
	}(shown)
	timer := time.NewTimer(a.timeout)
	defer timer.Stop()
	for {
		select {
		case err := <-shown:
			if err != nil {
				return plugin.ErrCredentialGrantNoWindow
			}
			// The dialog is up, or was answered inside the call that showed it (a platform whose dialog is modal in the call).
			shown = nil
		case err := <-decided:
			return err
		case <-timer.C:
			return plugin.ErrCredentialGrantUnanswered
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// take gives the caller the turn, or refuses the question: it is about a pair that a person did not allow a moment ago, or a dialog
// stands. A pair is let go of when its time is up. The turn is given back by release, which does so once.
func (a *dialogApprover) take(pair grantPair) (release func(), err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	for cooling, until := range a.coolingDown {
		if !now.Before(until) {
			delete(a.coolingDown, cooling)
		}
	}
	if _, cooling := a.coolingDown[pair]; cooling {
		return nil, plugin.ErrCredentialGrantRefusedRecently
	}
	if a.standing {
		return nil, plugin.ErrCredentialGrantBusy
	}
	a.standing = true
	return a.turn(), nil
}

// takeTurn gives the caller the one dialog's turn, and is false while a dialog stands. The questions of datasource settings share it (signals_confirm.go).
func (a *dialogApprover) takeTurn() (release func(), ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.standing {
		return nil, false
	}
	a.standing = true
	return a.turn(), true
}

// turn gives back the turn that was just taken, once: a second call could end the turn of a later question.
func (a *dialogApprover) turn() func() {
	return sync.OnceFunc(func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.standing = false
	})
}

// raise is reach, for a caller that holds the turn and must give it back whatever happens: a panic is a failure.
func (a *dialogApprover) raise() (err error) {
	defer func() {
		if recover() != nil {
			err = errNoQuestionDialog
		}
	}()
	return a.reach()
}

// put shows the question of the caller's turn. Whatever fails before the dialog is up, a panic included, gives the turn back: it is called on a goroutine of its own,
// where a panic would end the host.
func (a *dialogApprover) put(release func(), title, message string, allow, deny func()) (err error) {
	defer func() {
		if recover() != nil {
			err = errNoQuestionDialog
		}
		if err != nil {
			release()
		}
	}()
	return a.show(title, message, allow, deny)
}

// answered is a person pressing a button: the dialog is gone, so its turn is free, and a no keeps the pair from being asked about again for
// the cool-down, which is noted before the turn is given back. It is made whether or not the call that asked is still there to be told.
func (a *dialogApprover) answered(release func(), pair grantPair, refused bool) {
	if refused {
		a.mu.Lock()
		a.coolingDown[pair] = a.now().Add(a.cooldown)
		a.mu.Unlock()
	}
	release()
}
