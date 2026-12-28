package signalshost

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/instance"
)

// backstop is how long a test waits for what happens at once, so that a failure does not hang the run.
const backstop = 10 * time.Second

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
// grantWindow is a native window that keeps what is to run when it closes.
type grantWindow struct {
	application.Window
	mu    sync.Mutex
	close func(*application.WindowEvent)
}

func (*grantWindow) ID() uint { return 1 }

func (w *grantWindow) OnWindowEvent(_ events.WindowEventType, callback func(*application.WindowEvent)) func() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.close = callback
	return func() {}
}

func (w *grantWindow) shut() {
	w.mu.Lock()
	closed := w.close
	w.mu.Unlock()
	closed(nil)
}

// grantHarness is the approver of grants over a consent window, the window that asks and what it watches.
type grantHarness struct {
	approver *GrantApprover
	consent  *windowStub
	asking   *grantWindow
	clock    *testClock
	closed   *Closings
}

func newGrantHarness(t *testing.T) grantHarness {
	t.Helper()
	consent := &windowStub{asked: make(chan access.Confirmation, 8), answer: make(chan bool), down: make(chan struct{}, 8)}
	window := &grantWindow{}
	scope, err := invocation.NewWindowRealm(nil).AdmitWindow(window)
	require.NoError(t, err)
	clock := newTestClock()
	closed := NewClosings()
	approver := newGrantApprover(actions.NewBroker(consent), func(context.Context) (invocation.Principal, error) { return scope.Principal(), nil })
	approver.now = clock.Now
	approver.Watch = closed.Watch
	approver.About = func(_ context.Context, request *plugin.GrantRequest) error {
		request.ConnectionName = "prod"
		return nil
	}
	return grantHarness{approver: approver, consent: consent, asking: window, clock: clock, closed: closed}
}

func (h grantHarness) takenDown(t *testing.T) {
	t.Helper()
	select {
	case <-h.consent.down:
	case <-time.After(backstop):
		t.Fatal("the question stayed up")
	}
}

func boundRequest() plugin.GrantRequest {
	request := grantRequestFixture()
	request.ConnectionID = "c-1"
	return request
}

// The instance's own kind decides who answers, as it decides the key custody (TestCredentialCustodyFollowsTheKindOfTheInstance): a
// development instance, which has a workspace and a key in a file, asks nobody and needs no window; every other instance asks a person, and
// where there is no window to ask in it refuses, and never says yes.
func TestTheApproverOfAnInstanceFollowsItsKind(t *testing.T) {
	home := t.TempDir()
	windows := func(context.Context) (invocation.Principal, error) {
		return invocation.NewScope(invocation.KindWindow).Principal(), nil
	}
	handWritten := approverDevelopmentDescriptor(t, home)
	handWritten.Channel = "stable"
	broker := actions.NewBroker(nil)
	cases := map[string]struct {
		approver plugin.GrantApprover
		answer   error
	}{
		"a development instance":                        {CredentialApprover(approverDevelopmentDescriptor(t, home), broker, windows), nil},
		"a stable production instance":                  {CredentialApprover(approverProductionDescriptor(t, home, "stable"), broker, windows), plugin.ErrCredentialGrantNoWindow},
		"a nightly production instance":                 {CredentialApprover(approverProductionDescriptor(t, home, "nightly"), broker, windows), plugin.ErrCredentialGrantNoWindow},
		"a feature-channel production instance":         {CredentialApprover(approverProductionDescriptor(t, home, "feature-abc"), broker, windows), plugin.ErrCredentialGrantNoWindow},
		"a descriptor that says development and is not": {CredentialApprover(handWritten, broker, windows), plugin.ErrCredentialGrantNoWindow},
	}
	for name, row := range cases {
		t.Run(name, func(t *testing.T) {
			require.ErrorIs(t, row.approver.ApproveGrant(t.Context(), grantRequestFixture()), row.answer)
		})
	}
}

func TestAGrantIsAskedInTheConsentWindowAndAnsweredByThePerson(t *testing.T) {
	for _, yes := range []bool{true, false} {
		h := newGrantHarness(t)
		answered := ask(t.Context(), h.approver, boundRequest())
		question := h.consent.next(t)
		named := boundRequest()
		named.ConnectionName = "prod"
		parts, facts, reach := named.Rows()
		_, message := named.Prompt()
		assert.Equal(t, titleText(parts), question.Title)
		assert.Equal(t, parts, question.TitleParts)
		assert.Equal(t, facts, question.Facts)
		assert.Equal(t, reach, question.Message)
		assert.Equal(t, message, question.Detail)
		assert.Equal(t, "settings", question.Stage)
		assert.Equal(t, "window", question.Kind)
		assert.NotEmpty(t, question.SessionID)
		assert.Equal(t, "write", question.Effect)
		assert.Equal(t, "Allow", question.Label)
		h.consent.answer <- yes
		if yes {
			require.NoError(t, within(t, answered))
		} else {
			require.ErrorIs(t, within(t, answered), plugin.ErrCredentialGrantDenied)
		}
	}
}

func TestAGrantWithNobodyToAskIsNotAsked(t *testing.T) {
	// A server build has no consent window.
	none := newGrantApprover(actions.NewBroker(nil), func(context.Context) (invocation.Principal, error) {
		return invocation.NewScope(invocation.KindWindow).Principal(), nil
	})
	require.ErrorIs(t, none.ApproveGrant(t.Context(), grantRequestFixture()), plugin.ErrCredentialGrantNoWindow)

	h := newGrantHarness(t)
	h.approver.asker = func(context.Context) (invocation.Principal, error) {
		return invocation.Principal{}, errors.New("no window")
	}
	require.ErrorIs(t, h.approver.ApproveGrant(t.Context(), grantRequestFixture()), plugin.ErrCredentialGrantNoWindow)
	assert.Empty(t, h.consent.asked)
}

// What the question is about can go while it stands: the question goes with it, which is no refusal, and can be asked again at once.
func TestAGrantQuestionIsWithdrawnWithWhatAsksIt(t *testing.T) {
	for name, gone := range map[string]func(h grantHarness, cancel context.CancelFunc){
		"the caller gives up":           func(_ grantHarness, cancel context.CancelFunc) { cancel() },
		"the window closes":             func(h grantHarness, _ context.CancelFunc) { h.asking.shut() },
		"the plugin ends":               func(h grantHarness, _ context.CancelFunc) { h.closed.Closed(boundRequest().Plugin, "") },
		"the connection is closed":      func(h grantHarness, _ context.CancelFunc) { h.closed.Closed(boundRequest().Plugin, "c-1") },
		"everything is retired at once": func(h grantHarness, _ context.CancelFunc) { h.closed.Closed("", "") },
	} {
		t.Run(name, func(t *testing.T) {
			h := newGrantHarness(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			answered := ask(ctx, h.approver, boundRequest())
			h.consent.next(t)
			h.closed.Closed(boundRequest().Plugin, "another")
			h.closed.Closed("another", "")
			require.Empty(t, h.consent.down, "what is not of the question takes nothing down")

			gone(h, cancel)

			err := within(t, answered)
			require.ErrorIs(t, err, context.Canceled)
			require.NotErrorIs(t, err, plugin.ErrCredentialGrantDenied)
			h.takenDown(t)
		})
	}
}

func TestOneGrantQuestionStandsAndAPairRefusedTwiceIsHeld(t *testing.T) {
	h := newGrantHarness(t)
	answered := ask(t.Context(), h.approver, boundRequest())
	h.consent.next(t)
	require.ErrorIs(t, h.approver.ApproveGrant(t.Context(), grantRequestAnother()), plugin.ErrCredentialGrantBusy)
	h.consent.answer <- false
	require.ErrorIs(t, within(t, answered), plugin.ErrCredentialGrantDenied)

	// One no holds nothing: the person may try again.
	answered = ask(t.Context(), h.approver, boundRequest())
	h.consent.next(t)
	h.consent.answer <- false
	require.ErrorIs(t, within(t, answered), plugin.ErrCredentialGrantDenied)

	require.ErrorIs(t, h.approver.ApproveGrant(t.Context(), boundRequest()), plugin.ErrCredentialGrantRefusedRecently)
	assert.Empty(t, h.consent.asked)
	h.clock.advance(cooldown)
	answered = ask(t.Context(), h.approver, boundRequest())
	h.consent.next(t)
	h.consent.answer <- true
	require.NoError(t, within(t, answered))
}

func TestAGrantNobodyAnswersIsSaidSo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newGrantHarness(t)
		require.ErrorIs(t, h.approver.ApproveGrant(t.Context(), boundRequest()), plugin.ErrCredentialGrantUnanswered)
		<-h.consent.asked
		<-h.consent.down
	})
}

// What a yes already named is bound without another.
func TestAGrantThatIsCoveredPutsNoQuestion(t *testing.T) {
	h := newGrantHarness(t)
	h.approver.About = func(_ context.Context, request *plugin.GrantRequest) error {
		request.Covered = true
		return nil
	}
	require.NoError(t, h.approver.ApproveGrant(t.Context(), boundRequest()))
	assert.Empty(t, h.consent.asked)
}

// A yes is to what was shown: an address that is another once the person has answered is not allowed by it.
func TestAYesToAnAddressThatChangedIsNoYes(t *testing.T) {
	h := newGrantHarness(t)
	reads := 0
	h.approver.About = func(_ context.Context, request *plugin.GrantRequest) error {
		reads++
		request.SendsTo = append(request.SendsTo, "https://"+strconv.Itoa(reads)+".example:443")
		return nil
	}
	answered := ask(t.Context(), h.approver, boundRequest())
	h.consent.next(t)
	h.consent.answer <- true
	require.ErrorIs(t, within(t, answered), plugin.ErrCredentialGrantTargetChanged)
}

// A question of what cannot be told is not put.
func TestAGrantOfWhatIsNotKnownPutsNoQuestion(t *testing.T) {
	h := newGrantHarness(t)
	h.approver.About = func(context.Context, *plugin.GrantRequest) error { return plugin.ErrCredentialGrantTargetUnknown }
	require.ErrorIs(t, h.approver.ApproveGrant(t.Context(), boundRequest()), plugin.ErrCredentialGrantTargetUnknown)
	assert.Empty(t, h.consent.asked)
}

// A question that the host took down, as when a connection list changes, is nothing that the asker did: it holds nothing.
func TestQuestionsThatTheHostTookDownHoldNothing(t *testing.T) {
	h := newGrantHarness(t)
	for range maxWithdrawals + 1 {
		answered := ask(t.Context(), h.approver, boundRequest())
		h.consent.next(t)
		h.closed.Closed(boundRequest().Plugin, "c-1")
		require.ErrorIs(t, within(t, answered), context.Canceled)
		h.takenDown(t)
	}
}

// phases is a plugin manager as a question watches it.
type phases struct {
	mu      sync.Mutex
	phase   map[string]string
	changed func()
}

func (p *phases) OnPluginPhaseChange(changed func()) func() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.changed = changed
	return func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.changed = func() {}
	}
}

func (p *phases) GetPlugin(id string) (plugintypes.PluginInfo, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	info := plugintypes.PluginInfo{}
	phase, ok := p.phase[id]
	if !ok {
		return info, errors.New("no record")
	}
	info.Phase = phase
	return info, nil
}

func (p *phases) set(id, phase string) {
	p.mu.Lock()
	p.phase[id] = phase
	changed := p.changed
	p.mu.Unlock()
	changed()
}

func TestAPluginThatStopsRunningEndsItsQuestion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		plugins := &phases{phase: map[string]string{"one": "Running", "two": "Running"}}
		gone := 0
		stop := PluginEnds(plugins)("one", "c", func() { gone++ })
		plugins.set("two", "Failed")
		synctest.Wait()
		assert.Zero(t, gone)
		plugins.set("one", "Failed")
		synctest.Wait()
		assert.Equal(t, 1, gone)

		stop()

		// A built-in has no record, and no phase to leave.
		stopOther := PluginEnds(plugins)("built-in", "", func() { gone++ })
		defer stopOther()
		plugins.set("two", "Stopped")
		synctest.Wait()
		assert.Equal(t, 1, gone)
	})
}

// approverProductionDescriptor is what instance.Resolve makes of a production instance of the channel.
func approverProductionDescriptor(t *testing.T, home, channel string) devcontract.InstanceDescriptor {
	t.Helper()
	profile, err := instance.Resolve(instance.Options{Home: home, CWD: t.TempDir(), Channel: channel, Version: "1.2.3"})
	require.NoError(t, err)
	return profile.Descriptor
}

// approverDevelopmentDescriptor is what instance.Resolve makes of a development instance: a workspace launch on the local channel.
func approverDevelopmentDescriptor(t *testing.T, home string) devcontract.InstanceDescriptor {
	t.Helper()
	const workspace = "9d799eef-e491-493f-942a-54ac906ca34e"
	data, err := json.Marshal(devcontract.WorkspaceManifest{
		SchemaVersion: 1, WorkspaceID: workspace, Slug: "fixture", DisplayName: "Fixture",
		Profile: devcontract.Profile{Kind: "development"}, Ports: devcontract.PortPolicy{Policy: "sticky"},
		Repositories: []devcontract.Repository{{
			ID: "omniview", Directory: "omniview", BaseRef: "main", BaseCommit: strings.Repeat("a", 40), Branch: "feature/fixture",
		}},
	})
	require.NoError(t, err)
	manifest := filepath.Join(t.TempDir(), "workspace.json")
	require.NoError(t, os.WriteFile(manifest, data, 0o600))
	profile, err := instance.Resolve(instance.Options{
		Home: home, CWD: filepath.Dir(manifest), Workspace: manifest, Channel: "local", Generation: workspace,
	})
	require.NoError(t, err)
	return profile.Descriptor
}
