//go:build !windows

package exec

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/terminal"
	"github.com/omniviewdev/omniview/internal/shellenv"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	execsdk "github.com/omniviewdev/plugin-sdk/pkg/v1/exec"
)

// terminalFixture is the host's exec lane for the terminals of this machine: the wrapper the pages call, the controller and the manager
// under it. A terminal has no window, so there is none.
type terminalFixture struct {
	t       *testing.T
	ctrl    *controller
	wrapper *ServiceWrapper
}

func newTerminalFixture(t *testing.T) *terminalFixture {
	t.Helper()
	return newTerminalFixtureLogged(t, logging.NewNop())
}

// newTerminalFixtureLogged is newTerminalFixture with a logger of the test's choice: a test that reads what the host logs.
func newTerminalFixtureLogged(t *testing.T, logger logging.Logger) *terminalFixture {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	ctrl, ok := NewController(logger, nil, nil).(*controller)
	require.True(t, ok)
	ctrl.startTerminals(t.Context())
	t.Cleanup(ctrl.terminalManager.Shutdown)
	return &terminalFixture{t: t, ctrl: ctrl, wrapper: &ServiceWrapper{Ctrl: ctrl}}
}

func shell(t *testing.T) []string {
	t.Helper()
	path, err := exec.LookPath("sh")
	require.NoError(t, err)
	return []string{path}
}

func (fx *terminalFixture) create(options execsdk.SessionOptions, launch terminal.Launch) (*terminal.Session, error) {
	fx.t.Helper()
	return fx.wrapper.CreateTerminal(fx.t.Context(), options, launch)
}

// open opens a terminal that runs script.
func (fx *terminalFixture) open(script string) *terminal.Session {
	fx.t.Helper()
	return fx.openWithID("", script)
}

// openWithID opens a terminal with the id the test chooses.
func (fx *terminalFixture) openWithID(id, script string) *terminal.Session {
	fx.t.Helper()
	info, err := fx.create(execsdk.SessionOptions{ID: id, Command: append(shell(fx.t), "-c", script)}, terminal.Launch{})
	require.NoError(fx.t, err)
	require.NotEmpty(fx.t, info.Cap, "a terminal is answered its capability")
	return info
}

func gone(pid int) bool { return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) }

func requireInUse(t *testing.T, err error) {
	t.Helper()
	require.ErrorIs(t, err, terminal.ErrIDInUse)
	var app *apperror.AppError
	require.ErrorAs(t, err, &app)
	assert.Equal(t, apperror.TypeResourceConflict, app.Type)
}

// The create answer states what the host knows, through the wrapper a page calls, and the stream carries what the shell wrote and then how
// it ended.
func TestCreateTerminalAnswersWhatTheHostKnows(t *testing.T) {
	fx := newTerminalFixture(t)
	info, err := fx.create(execsdk.SessionOptions{Command: append(shell(t), "-c", "stty size; echo done-$((1000+1)); exit 7")}, terminal.Launch{Cols: 133, Rows: 41})
	require.NoError(t, err)
	assert.Equal(t, 133, info.Cols)
	assert.Equal(t, 41, info.Rows)
	assert.Equal(t, shell(t)[0], info.Shell.Path)
	assert.NotEmpty(t, info.Shell.Name)
	assert.Equal(t, os.Getenv("HOME"), info.Cwd)
	stream := fx.serve(info.Cap)
	stream.waitEnded(t)
	text := stream.waitText(t, "done-1001")
	assert.Contains(t, text, "41 133", "the shell started at the size the answer states")
	listed, err := fx.wrapper.ListChannelTerminals([]string{info.Cap})
	require.NoError(t, err)
	require.Len(t, listed, 1)
	require.NotNil(t, listed[0].Ended)
	assert.Equal(t, 7, *listed[0].Ended.ExitCode)
}

// What the page sends is checked before anything starts: a local terminal runs no resource request, a size that is not a size is refused in
// words that name the field, and a program that is not a shell is refused, never replaced by one.
func TestCreateTerminalRefusesWhatIsNotATerminalBeforeAnythingStarts(t *testing.T) {
	fx := newTerminalFixture(t)
	_, err := fx.create(execsdk.SessionOptions{Command: shell(t), ResourcePlugin: "plugin", ResourceKey: "pods"}, terminal.Launch{})
	assert.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))

	_, err = fx.create(execsdk.SessionOptions{Command: shell(t)}, terminal.Launch{Cols: 5000, Rows: 24})
	require.ErrorIs(t, err, terminal.ErrInvalid)
	var app *apperror.AppError
	require.ErrorAs(t, err, &app)
	assert.Contains(t, app.Detail, "cols")

	_, err = fx.create(execsdk.SessionOptions{Command: []string{"/bin/cat"}}, terminal.Launch{})
	require.ErrorIs(t, err, shellenv.ErrUnsupported)
	require.ErrorAs(t, err, &app)
	assert.Equal(t, "SHELL_UNSUPPORTED", app.Code)
	assert.Empty(t, fx.ctrl.terminalManager.Running())
}

// A window that closes ends its shells inside resources and no terminal of this machine, which belongs to no window; and a provider that
// blocks while its shell is closed holds up nothing of them.
func TestAWindowThatClosesDoesNotEndATerminalOfThisMachine(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	s := newShellTest(t)
	t.Cleanup(s.ctrl.terminalManager.Shutdown)
	s.launch()
	local, err := s.w.CreateTerminal(s.ctx, execsdk.SessionOptions{Command: append(shell(t), "-c", "exec sleep 60")}, terminal.Launch{})
	require.NoError(t, err)

	closing, allowClose := make(chan struct{}), make(chan struct{})
	s.p.getHook = func() { close(closing); <-allowClose }
	retired := make(chan struct{})
	go func() { defer close(retired); s.page.retire(nil) }()
	select {
	case <-closing:
	case <-time.After(5 * time.Second):
		t.Fatal("the window's end did not reach the provider of the shell")
	}
	_, err = s.w.ChannelTerminalCwd(local.Cap)
	require.NoError(t, err, "a terminal answers while the provider blocks")
	s.p.getHook = nil
	close(allowClose)
	<-retired
	assert.Len(t, s.p.closes, 1, "the shell inside the resource ended with its window")
	assert.False(t, gone(local.PID))
	require.NoError(t, s.w.CloseChannelTerminal(local.Cap))
}

// The ids of terminals and of resource shells are one namespace: of two creates of one id there is one winner, and the first shell is
// untouched. The id is held from before the shell starts.
func TestAnIDThatATerminalHasIsRefusedToEveryOther(t *testing.T) {
	fx := newTerminalFixture(t)
	first := fx.openWithID("taken", "exec sleep 60")
	_, err := fx.create(execsdk.SessionOptions{ID: "taken", Command: shell(t)}, terminal.Launch{})
	requireInUse(t, err)
	_, err = fx.wrapper.ChannelTerminalCwd(first.Cap)
	require.NoError(t, err, "the first terminal is still there for its capability")

	fx.ctrl.mu.Lock()
	fx.ctrl.channelMaking["making"] = true
	fx.ctrl.resourceShells["a shell in a resource"] = &resourceShell{}
	fx.ctrl.mu.Unlock()
	for _, id := range []string{"making", "a shell in a resource"} {
		_, err = fx.create(execsdk.SessionOptions{ID: id, Command: shell(t)}, terminal.Launch{})
		requireInUse(t, err)
	}
	fx.ctrl.mu.Lock()
	delete(fx.ctrl.resourceShells, "a shell in a resource")
	fx.ctrl.mu.Unlock()
}

func TestOfManyCreatesOfOneIDAtOnceOneMakesTheTerminal(t *testing.T) {
	fx := newTerminalFixture(t)
	command := append(shell(t), "-c", "exec sleep 60")
	results := make(chan error, 8)
	start := make(chan struct{})
	for range cap(results) {
		go func() {
			<-start
			_, err := fx.wrapper.CreateTerminal(t.Context(), execsdk.SessionOptions{ID: "contested", Command: command}, terminal.Launch{})
			results <- err
		}()
	}
	close(start)
	made := 0
	for range cap(results) {
		if err := <-results; err == nil {
			made++
		} else {
			requireInUse(t, err)
		}
	}
	assert.Equal(t, 1, made)
	assert.Len(t, fx.ctrl.terminalManager.Running(), 1)
}

// The host starts no process in a plugin but the shells of resources, under ids of its own. A plugin's frame that names anything else, the id
// of a terminal of this machine or of nothing, reaches nobody and ends nothing.
func TestAPluginFrameThatNamesNoShellOfAResourceIsDropped(t *testing.T) {
	fx := newTerminalFixture(t)
	info := fx.openWithID("a-terminal", `stty -echo; printf 'up\n'; exec cat`)
	stream := fx.serve(info.Cap)
	stream.waitText(t, "up")
	plugin := &pluginFixture{t: t, ctrl: fx.ctrl}
	for _, id := range []string{info.ID, "nothing", resourceProcessPrefix, resourceProcessPrefix + "no-such-shell/process"} {
		plugin.frame("plugin", aStdoutFrame(id, "from the plugin"))
		plugin.frame("plugin", aCloseSignal(id))
	}
	stream.page(append([]byte{0x02}, "S\n"...))
	assert.NotContains(t, stream.waitText(t, "S"), "from the plugin")
	assert.False(t, gone(info.PID))
}
