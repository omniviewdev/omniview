package exec

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/log/logtest"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	sdkexec "github.com/omniviewdev/plugin-sdk/pkg/v1/exec"
	"github.com/omniviewdev/plugin-sdk/pkg/v1/exec/exectest"
)

// A provider that cannot start the command of a shell (a runtime that has no such program) ends the process within milliseconds of creating it, and says why in the error it
// ends it with: a title and a suggestion, sent before the CLOSE. These tests run the SDK's own exec manager, with a terminal of pipes, under the controller, so that what the provider does
// (the process leaves GetSession BEFORE its last frames are sent) is the SDK's order and not a double's.
const (
	refusedTitle      = "Shell not found"
	refusedSuggestion = `The executable "sh" is not available in this environment.`
	managerPlugin     = "canonical"
	managerResource   = "thing"
)

// refusal is the error a provider ends a shell with when its runtime refuses the command: the SDK's classified error, whose text is the provider's own.
func refusal(title, suggestion string) error {
	return &sdkexec.ExecError{
		Err: errors.New("exec session failed"), Title: title, Message: title, Suggestion: suggestion,
		Retryable: true, RetryCommands: []string{"sh", "/bin/sh"},
	}
}

type managerOptions struct {
	// failure is what the command of the shell fails with, once the test says so (refuse).
	failure error
	// hold keeps every frame of the stream from the controller until the test lets them go.
	hold bool
	// logger is the controller's.
	logger logging.Logger
}

// managerShell is a controller whose provider is the SDK's exec manager.
type managerShell struct {
	*shellTest
	manager  *sdkexec.Manager
	terminal *exectest.FakeTerminal
	fail     chan struct{}
	failOnce sync.Once
	hold     chan struct{}
	// frames is closed once the controller has been given the CLOSE of the process.
	frames chan struct{}
	// afterCreate, afterAttach and beforeGet run in the provider's calls of the same name, once the manager has answered (before it, for beforeGet). They run in the goroutine of the call.
	afterCreate, afterAttach, beforeGet func(process string)
	// honorsCancel makes the provider answer a call whose context is done with that context's error, as a provider across gRPC does.
	honorsCancel bool
	// inFlight makes the provider's create call still be in flight when its process ends: once the manager has made the process, the call waits for its context to be done (the refusal's frames end the shell, which cancels it) and answers inFlight,
	// as a call across gRPC answers a context that is done before the answer was read.
	inFlight error
}

func newManagerShell(t *testing.T, o managerOptions) *managerShell {
	t.Helper()
	terminal, err := exectest.NewFakeTerminal()
	require.NoError(t, err)
	m := &managerShell{shellTest: newShellTest(t), terminal: terminal, fail: make(chan struct{}), frames: make(chan struct{})}
	if o.hold {
		m.hold = make(chan struct{})
	}
	if o.logger != nil {
		m.ctrl.logger = o.logger
	}
	handler := sdkexec.Handler{Plugin: managerPlugin, Resource: managerResource, TTYHandler: func(pc *sdktypes.PluginContext, _ sdkexec.SessionOptions, _ *os.File, stop chan error, _ <-chan sdkexec.SessionResizeInput) error {
		go func() {
			select {
			case <-m.fail:
			case <-pc.Context.Done():
				return
			}
			select {
			case stop <- o.failure:
			case <-pc.Context.Done():
			}
		}()
		return nil
	}}
	m.manager = sdkexec.NewManager(sdkexec.ManagerConfig{
		Handlers:        map[string]sdkexec.Handler{handler.ID(): handler},
		TerminalFactory: exectest.FakeTerminalFactory(terminal),
	})
	t.Cleanup(m.manager.Close)
	m.install(endedFixturePlugin, &managerProvider{shell: m})
	ctx := t.Context()
	out, err := m.manager.Stream(ctx, make(chan sdkexec.StreamInput))
	require.NoError(t, err)
	go m.forward(ctx, out, m.ctrl.streams[endedFixturePlugin].done)
	return m
}

// forward gives the controller the frames of the SDK's stream, in order and once the test lets them go (hold), and closes frames once it has given it the CLOSE of the process. The SDK never closes the
// channel of its output, so the goroutine ends with the test's context and not at the channel's end.
func (m *managerShell) forward(ctx context.Context, out <-chan sdkexec.StreamOutput, done <-chan struct{}) {
	var closed sync.Once
	for {
		var output sdkexec.StreamOutput
		select {
		case output = <-out:
		case <-ctx.Done():
			return
		}
		if m.hold != nil {
			select {
			case <-m.hold:
			case <-ctx.Done():
				return
			}
		}
		m.ctrl.dispatchProviderOutput(execProviderOutput{StreamOutput: output, pluginID: endedFixturePlugin, done: done})
		if output.Signal == sdkexec.StreamSignalClose {
			closed.Do(func() { close(m.frames) })
		}
	}
}

// trigger makes the command of the shell fail now.
func (m *managerShell) trigger() { m.failOnce.Do(func() { close(m.fail) }) }

// refuse makes the command of the shell fail now, and returns once the controller has been given the last frame of the process. A test that holds the frames does not use it.
func (m *managerShell) refuse() {
	m.t.Helper()
	m.trigger()
	select {
	case <-m.frames:
	case <-time.After(10 * time.Second):
		m.t.Error("the provider's last frame did not reach the controller")
	}
}

// endProcess makes the command of the shell fail, and returns once the manager has dropped the process from its sessions: the next GetSession is told it is gone. The manager sends the frames
// after that, and a test that holds them back keeps them from the controller.
func (m *managerShell) endProcess(process string) {
	m.t.Helper()
	m.trigger()
	assert.Eventually(m.t, func() bool {
		_, err := m.manager.GetSession(nil, process)
		return err != nil
	}, 5*time.Second, time.Millisecond)
}

type managerProvider struct {
	Provider // the calls a test does not make are nil
	shell    *managerShell
}

func (p *managerProvider) answerable(pc *sdktypes.PluginContext) error {
	if p.shell.honorsCancel {
		return pc.Context.Err()
	}
	return nil
}

func (p *managerProvider) CreateSession(pc *sdktypes.PluginContext, opts sdkexec.SessionOptions) (*sdkexec.Session, error) {
	// The host sends the resource's address, which the manager admits through a registry of connections that this test has not: the handler is the one the resource names, and no connection is bound.
	opts.ResourcePlugin, opts.ResourceKey, opts.Reference, opts.Route = managerPlugin, managerResource, nil, nil
	unbound := *pc
	unbound.Connection = nil
	session, err := p.shell.manager.CreateResourceSession(&unbound, opts)
	if err == nil && p.shell.afterCreate != nil {
		p.shell.afterCreate(opts.ID)
	}
	if err == nil && p.shell.inFlight != nil {
		select {
		case <-pc.Context.Done():
			return nil, p.shell.inFlight
		case <-time.After(10 * time.Second):
			return nil, errors.New("the context of the create call was not cancelled by the provider's frames")
		}
	}
	return session, err
}

func (p *managerProvider) AttachSession(pc *sdktypes.PluginContext, id string) (*sdkexec.Session, []byte, error) {
	if err := p.answerable(pc); err != nil {
		return nil, nil, err
	}
	session, replay, err := p.shell.manager.AttachSession(pc, id)
	if p.shell.afterAttach != nil {
		p.shell.afterAttach(id)
	}
	return session, replay, err
}

func (p *managerProvider) GetSession(pc *sdktypes.PluginContext, id string) (*sdkexec.Session, error) {
	if p.shell.beforeGet != nil {
		p.shell.beforeGet(id)
	}
	if err := p.answerable(pc); err != nil {
		return nil, err
	}
	return p.shell.manager.GetSession(pc, id)
}

func (p *managerProvider) CloseSession(pc *sdktypes.PluginContext, id string) error {
	return p.shell.manager.CloseSession(pc, id)
}

func (m *managerShell) create() (*ResourceShellAttachment, error) {
	return m.w.CreateResourceShell(m.ctx, endedFixturePlugin, m.encoded(map[string]string{"target": "a"}))
}

// read is the next frame of the private read, as the page receives it: its JSON.
func (m *managerShell) read(a *ResourceShellAttachment) string {
	m.t.Helper()
	frame, err := m.w.ReadResourceShell(m.ctx, m.id, a.Attachment)
	require.NoError(m.t, err)
	wire, err := json.Marshal(frame)
	require.NoError(m.t, err)
	return string(wire)
}

func frameOf(text string, state string) string {
	return `{"data":"` + base64.StdEncoding.EncodeToString([]byte(text)) + `","state":"` + state + `"}`
}

// requireRefusedWith says the error is the host's account of a shell the provider ended, in the provider's words and in none of the host's identifiers.
func requireRefusedWith(t *testing.T, err error, title, detail string) {
	t.Helper()
	var app *apperror.AppError
	require.ErrorAs(t, err, &app, "the host answers in its own error")
	require.Equal(t, apperror.TypeSessionFailed, app.Type)
	require.Equal(t, http.StatusBadGateway, app.Status)
	require.Equal(t, title, app.Title)
	require.Equal(t, detail, app.Detail)
	require.Empty(t, app.Suggestions)
	wire := app.Error()
	require.NotContains(t, wire, resourceProcessPrefix, "the private process id stays private")
	require.NotContains(t, wire, "exec session failed", "the provider's diagnostic text stays private")
}

func TestAShellTheProviderRefusesWhileItIsLaunchedSaysWhy(t *testing.T) {
	for _, tc := range []struct {
		name string
		// when is the provider's call after which the runtime's refusal reaches the controller.
		when string
		// honors is whether the provider answers a call whose context is done with that context's error.
		honors bool
	}{
		{"before the host attaches", "create", false},
		{"before the host attaches, to a provider that honors cancellation", "create", true},
		{"after the host attached", "attach", false},
		{"after the host attached, to a provider that honors cancellation", "attach", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newManagerShell(t, managerOptions{failure: refusal(refusedTitle, refusedSuggestion)})
			m.honorsCancel = tc.honors
			refuse := func(string) { m.refuse() }
			if tc.when == "create" {
				m.afterCreate = refuse
			} else {
				m.afterAttach = refuse
			}
			attachment, err := m.create()
			require.Nil(t, attachment)
			requireRefusedWith(t, err, refusedTitle, refusedSuggestion)
			m.ctrl.mu.RLock()
			defer m.ctrl.mu.RUnlock()
			require.Empty(t, m.ctrl.resourceShells, "a shell that did not start is not kept")
		})
	}
}

// The SDK drops a process from GetSession before it sends its last frames, so a launch that asks whether the process lives can be told "no" first: it waits for the frames, and then says why.
func TestALaunchWaitsForTheProvidersFramesWhenTheProviderSaysTheProcessIsGone(t *testing.T) {
	sink := &logtest.RecordingSink{}
	m := newManagerShell(t, managerOptions{failure: refusal(refusedTitle, refusedSuggestion), hold: true, logger: aDebugLogger(sink)})
	m.ctrl.shellEndWait = time.Hour // only the frames, which this test lets go, end the wait: it never depends on the real default
	var first sync.Once
	m.beforeGet = func(process string) { first.Do(func() { m.endProcess(process) }) } // the launch asks first; the host's cleanup asks again
	type result struct {
		attachment *ResourceShellAttachment
		err        error
	}
	answered := make(chan result, 1)
	go func() {
		attachment, err := m.create()
		answered <- result{attachment, err}
	}()
	require.Eventually(t, func() bool { return launchWaited(sink) }, 10*time.Second, time.Millisecond, "the launch waits for the provider's last frames, and says that it does")
	close(m.hold)
	got := <-answered
	require.Nil(t, got.attachment)
	requireRefusedWith(t, got.err, refusedTitle, refusedSuggestion)
}

// A provider that never sends the frames ends the wait: the launch says the session is gone, as it did before it asked why.
func TestALaunchGivesUpWaitingForFramesThatDoNotComeAndSaysTheSessionIsGone(t *testing.T) {
	m := newManagerShell(t, managerOptions{failure: refusal(refusedTitle, refusedSuggestion), hold: true})
	m.ctrl.shellEndWait = 20 * time.Millisecond
	t.Cleanup(func() { close(m.hold) })
	var first sync.Once
	m.beforeGet = func(process string) { first.Do(func() { m.endProcess(process) }) }
	attachment, err := m.create()
	require.Nil(t, attachment)
	requireSessionNotFound(t, err, "")
}

// A refusal that comes after the launch was answered is the final frame of the private read: it says why, and carries none of the provider's diagnostic bytes.
func TestAShellTheProviderRefusesAfterItIsLaunchedSaysWhyInItsFinalFrame(t *testing.T) {
	m := newManagerShell(t, managerOptions{failure: refusal(refusedTitle, refusedSuggestion)})
	a, err := m.create()
	require.NoError(t, err)
	require.Empty(t, a.Replay)
	m.refuse()
	require.JSONEq(t, `{"data":"","state":"failed","reason":{"title":"Shell not found","detail":"The executable \"sh\" is not available in this environment."}}`, m.read(a))
	gone, err := m.w.ReadResourceShell(m.ctx, m.id, a.Attachment)
	require.NoError(t, err)
	require.Equal(t, shellDetached, gone.State)
	require.Empty(t, m.window.events, "the reason stays on the private read")
}

// A shell that ran (it wrote a prompt) and then failed is how a shell that is left with a status looks to the host: its final frame is what it was before a provider's reason was read.
func TestAShellThatRanAndFailsKeepsItsFinalFrameWithoutAReason(t *testing.T) {
	failure := refusal("Exec failed", "The exec session failed unexpectedly.")
	t.Run("what it wrote before the attach is the replay", func(t *testing.T) {
		s := newShellTest(t) // the provider double answers the attach with a replay
		a := s.launch()
		require.Equal(t, "before attach", string(a.Replay))
		s.frame(endedFixturePlugin, sdkexec.StreamOutput{
			SessionID: s.p.session.ID, Target: sdkexec.StreamTargetStdErr, Signal: sdkexec.StreamSignalError, Data: []byte("exec session failed"),
			Error: &sdkexec.StreamError{Title: "Exec failed", Suggestion: "The exec session failed unexpectedly."},
		})
		frame, err := s.w.ReadResourceShell(s.ctx, s.id, a.Attachment)
		require.NoError(t, err)
		wire, err := json.Marshal(frame)
		require.NoError(t, err)
		require.JSONEq(t, frameOf("exec session failed", "failed"), string(wire))
	})
	t.Run("what it wrote after the attach is a frame", func(t *testing.T) {
		m := newManagerShell(t, managerOptions{failure: failure})
		a, err := m.create()
		require.NoError(t, err)
		_, err = m.terminal.InjectOutput([]byte("$ "))
		require.NoError(t, err)
		require.JSONEq(t, frameOf("$ ", "running"), m.read(a))
		m.refuse()
		require.JSONEq(t, frameOf("exec session failed", "failed"), m.read(a))
	})
}

func TestAReasonOfAShellIsCleanedAndBoundedByTheHostsTextGate(t *testing.T) {
	words := strings.Repeat("word ", 200) // a thousand characters, in words: not an opaque run
	for _, tc := range []struct {
		name, title, suggestion string
		// reason is the frame's reason, as JSON; empty when the host keeps none, and the frame is the one of a failure that gave no reason.
		reason string
	}{
		{"terminal escapes, format and control characters go, and white space is one space", "\x1b[31mShell\u202e not\x00\t found\x1b[0m", "Try\n  another\u200b  image.", `{"title":"Shell not found","detail":"Try another image."}`},
		{"markup is text and stays so", "<img src=x onerror=alert(1)>", "<b>bold</b>", `{"title":"<img src=x onerror=alert(1)>","detail":"<b>bold</b>"}`},
		{"a title longer than the bound is cut, with an ellipsis", words, "Short.", `{"title":"` + strings.TrimSpace(strings.Repeat("word ", 51)) + `…","detail":"Short."}`},
		{"a text with a credential is left out, and the other stays", refusedTitle, "Retry with password=hunter2 set.", `{"title":"Shell not found"}`},
		{"a path in a home directory is left out, and the other stays", "Read /Users/someone/.kube/config", refusedSuggestion, `{"detail":"The executable \"sh\" is not available in this environment."}`},
		{"texts that are none are left out, and the frame says no more than it did", strings.Repeat("x ", 3000), "\u200b\u200b", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newManagerShell(t, managerOptions{failure: refusal(tc.title, tc.suggestion)})
			a, err := m.create()
			require.NoError(t, err)
			m.refuse()
			wire := m.read(a)
			if tc.reason == "" {
				require.JSONEq(t, frameOf("exec session failed", "failed"), wire)
				return
			}
			require.JSONEq(t, `{"data":"","state":"failed","reason":`+tc.reason+`}`, wire)
			var decoded ResourceShellRead
			require.NoError(t, json.Unmarshal([]byte(wire), &decoded))
			require.NotNil(t, decoded.Reason)
			require.LessOrEqual(t, len([]rune(decoded.Reason.Title)), shellReasonTitleLimit)
			require.LessOrEqual(t, len([]rune(decoded.Reason.Detail)), shellReasonDetailLimit)
		})
	}
}

// What the SDK says of an error a handler did not classify is a title and a suggestion of its own; its message is the error's text, which is not for a person.
func TestAnErrorOfTheProviderThatIsNotClassifiedGivesTheSDKsTitleAndNeverItsText(t *testing.T) {
	m := newManagerShell(t, managerOptions{failure: errors.New("write /secret/path: the text of an error")})
	a, err := m.create()
	require.NoError(t, err)
	m.refuse()
	wire := m.read(a)
	require.JSONEq(t, `{"data":"","state":"failed","reason":{"title":"Session failed","detail":"The exec session terminated unexpectedly."}}`, wire)
	require.NotContains(t, wire, "secret")
}
