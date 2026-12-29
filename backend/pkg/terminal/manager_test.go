//go:build !windows

package terminal

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/internal/shellenv"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// recorder keeps what the host read of each session, in order, and notes any output that arrives after the session's end.
type recorder struct {
	mu     sync.Mutex
	output map[string][]byte
	ends   map[string][]End
	late   map[string]int
}

func newRecorder() *recorder {
	return &recorder{mu: sync.Mutex{}, output: map[string][]byte{}, ends: map[string][]End{}, late: map[string]int{}}
}

func (r *recorder) Output(id string, data []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.ends[id]) > 0 {
		r.late[id]++
	}
	r.output[id] = append(r.output[id], data...)
}

func (r *recorder) Closed(id string, end End) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ends[id] = append(r.ends[id], end)
}

func (r *recorder) text(id string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return string(r.output[id])
}

func (r *recorder) closes(id string) []End {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]End(nil), r.ends[id]...)
}

func (r *recorder) afterClose(id string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.late[id]
}

// waitFor waits until what the session printed contains want, and returns everything it printed.
func (r *recorder) waitFor(t *testing.T, id, want string) string {
	t.Helper()
	require.Eventually(t, func() bool { return strings.Contains(r.text(id), want) }, 20*time.Second, 5*time.Millisecond,
		"session %s never printed %q; it printed %q", id, want, r.text(id))
	return r.text(id)
}

// waitEnd waits for the session's CLOSE and returns how it ended.
func (r *recorder) waitEnd(t *testing.T, id string) End {
	t.Helper()
	require.Eventually(t, func() bool { return len(r.closes(id)) > 0 }, 20*time.Second, 5*time.Millisecond,
		"session %s never closed; it printed %q", id, r.text(id))
	ends := r.closes(id)
	require.Len(t, ends, 1, "exactly one CLOSE for session %s", id)
	return ends[0]
}

// sh is the shell the tests start: every system the host runs on has it. Its login startup files are
// the tests' own: HOME is an empty directory.
func sh(t *testing.T) string {
	t.Helper()
	path, err := exec.LookPath("sh")
	require.NoError(t, err)
	return path
}

func newTestManager(t *testing.T) (*Manager, *recorder) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	rec := newRecorder()
	m := watchWith(liveEnvironment(NewManager(ctx, logging.NewNop())), rec)
	t.Cleanup(func() {
		for _, s := range m.running() {
			_ = m.closeByID(s)
		}
		cancel()
	})
	return m, rec
}

func (m *Manager) running() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ids := make([]string, 0, len(m.sessions))
	for id := range m.sessions {
		ids = append(ids, id)
	}
	return ids
}

func (m *Manager) session(t *testing.T, id string) *session {
	t.Helper()
	m.mu.RLock()
	defer m.mu.RUnlock()
	s := m.sessions[id]
	require.NotNil(t, s, "no session %s", id)
	return s
}

// run starts the shell with a script for it to run (`sh -i -l -c script`).
func (m *Manager) run(t *testing.T, script string, opts Options) Session {
	t.Helper()
	opts.Command = []string{sh(t), "-c", script}
	info, err := m.Start(opts)
	require.NoError(t, err)
	return info
}

func appErr(t *testing.T, err error) *apperror.AppError {
	t.Helper()
	var app *apperror.AppError
	require.ErrorAs(t, err, &app)
	return app
}

func gone(pid int) bool {
	return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}

func requireGone(t *testing.T, pid int, what string) {
	t.Helper()
	require.Eventually(t, func() bool { return gone(pid) }, 10*time.Second, 5*time.Millisecond, "%s (pid %d) is still alive", what, pid)
}

var sizeLine = regexp.MustCompile(`(?m)^(\d+) (\d+)\r?$`)

// 1. INITIAL SIZE.

// A shell whose first act is `stty size` reports the size the caller asked for: the pty had it before
// the shell started.
func TestShellStartsAtTheRequestedSize(t *testing.T) {
	m, rec := newTestManager(t)
	info := m.run(t, "stty size", Options{Cols: 117, Rows: 33})
	assert.Equal(t, 117, info.Cols)
	assert.Equal(t, 33, info.Rows)
	text := rec.waitFor(t, info.ID, "33 117")
	assert.Regexp(t, sizeLine, text)
	assert.Equal(t, "33", sizeLine.FindStringSubmatch(text)[1])
	assert.Equal(t, "117", sizeLine.FindStringSubmatch(text)[2])
}

func TestShellStartsAtTheDefaultSizeWhenNoneIsGiven(t *testing.T) {
	m, rec := newTestManager(t)
	info := m.run(t, "stty size", Options{})
	assert.Equal(t, DefaultCols, info.Cols, "the answer states the size that was applied")
	assert.Equal(t, DefaultRows, info.Rows)
	rec.waitFor(t, info.ID, fmt.Sprintf("%d %d", DefaultRows, DefaultCols))
	one := m.run(t, "stty size", Options{Cols: 100})
	assert.Equal(t, 100, one.Cols)
	assert.Equal(t, DefaultRows, one.Rows, "a dimension that is not given takes its own default")
	rec.waitFor(t, one.ID, fmt.Sprintf("%d 100", DefaultRows))
}

func TestStartRefusesAnAbsurdSizeBeforeAnythingStarts(t *testing.T) {
	m, _ := newTestManager(t)
	before := openDescriptors(t)
	for name, tc := range map[string]struct {
		opts  Options
		field string
	}{
		"too many columns": {Options{Cols: MaxDimension + 1}, "cols"},
		"too many rows":    {Options{Rows: 65535}, "rows"},
		"negative columns": {Options{Cols: -1}, "cols"},
		"negative rows":    {Options{Rows: -80}, "rows"},
	} {
		_, err := m.Start(Options{Command: []string{sh(t)}, Cols: tc.opts.Cols, Rows: tc.opts.Rows})
		require.ErrorIs(t, err, ErrInvalid, name)
		app := appErr(t, err)
		assert.Equal(t, apperror.TypeValidation, app.Type, name)
		assert.Equal(t, "INVALID_REQUEST", app.Code, name)
		assert.Contains(t, app.Detail, tc.field, name+": the detail names the field")
	}
	assert.Empty(t, m.Running(), "a refused size starts nothing")
	assert.Equal(t, before, openDescriptors(t), "a refused size leaks no descriptor")
	_, err := m.Start(Options{Command: []string{sh(t)}, Cols: MaxDimension, Rows: MaxDimension})
	require.NoError(t, err, "the largest size is a size")
}

// The size the shell sees is what `stty size` prints: "rows cols" and a line end. It is told from what the terminal
// echoes of what is typed, and from the shell's prompt, by that shape and by a marker that the shell computes after it.
// The echo of a line that was typed ahead of the shell comes before its prompt on a busy machine and after it on an
// idle one, so a test that looks for the answer at the start of a line finds the second answer only on the idle one
// (seen in CI: the transcript was "stty size\r\n# 33 117\r\n").
var sizeAnswer = regexp.MustCompile(`(\d+) (\d+)\r\n`)

func TestResizeAppliesInOrderAndRefusesWhatIsNotASize(t *testing.T) {
	m, rec := newTestManager(t)
	info, err := m.Start(Options{Command: []string{sh(t)}, Cols: 80, Rows: 24})
	require.NoError(t, err)
	say := func(line, marker string) string {
		t.Helper()
		require.NoError(t, m.writeTo(info.ID, []byte(line+"\n")))
		return rec.waitFor(t, info.ID, marker)
	}
	answers := func(text string) []string {
		var out []string
		for _, found := range sizeAnswer.FindAllStringSubmatch(text, -1) {
			out = append(out, found[1]+" "+found[2])
		}
		return out
	}
	say("echo ready-$((1000+12))", "ready-1012")
	require.NoError(t, m.resizeTo(info.ID, 33, 117))
	assert.Equal(t, []string{"33 117"}, answers(say("stty size; echo end-$((40+1))", "end-41")), "the shell sees the size that was asked for")
	for _, bad := range [][2]int{{0, 80}, {24, 0}, {-1, 80}, {MaxDimension + 1, 80}, {24, MaxDimension + 1}} {
		resizeErr := m.resizeTo(info.ID, bad[0], bad[1])
		require.ErrorIs(t, resizeErr, ErrInvalid, "rows %d cols %d", bad[0], bad[1])
	}
	assert.Equal(t, []string{"33 117", "33 117"}, answers(say("stty size; echo end-$((40+2))", "end-42")), "a refused resize leaves the size as it was")
}

func openDescriptors(t *testing.T) int {
	t.Helper()
	waitForNoScan()
	count := func() int {
		entries, err := os.ReadDir("/dev/fd")
		require.NoError(t, err)
		return len(entries)
	}
	// The terminal of an earlier test is closed by its cleanup, and the host closes its master a moment after the shell has been reaped: a reading
	// taken in that moment counts descriptors that are on their way out. The reading is the one that stood still for several readings in a row.
	last, steady := count(), 0
	for deadline := time.Now().Add(5 * time.Second); steady < 5 && time.Now().Before(deadline); {
		time.Sleep(2 * time.Millisecond)
		if now := count(); now == last {
			steady++
		} else {
			last, steady = now, 0
		}
	}
	return last
}

// 2. HOW A SESSION ENDED.

func TestExitedWithACodeIsTypedAndFollowsTheLastOutput(t *testing.T) {
	m, rec := newTestManager(t)
	info := m.run(t, "echo goodbye-$((1000+3)); exit 3", Options{})
	end := rec.waitEnd(t, info.ID)
	assert.Equal(t, EndExited, end.Reason)
	require.NotNil(t, end.ExitCode)
	assert.Equal(t, 3, *end.ExitCode)
	assert.Empty(t, end.Signal)
	assert.Nil(t, end.Failure)
	assert.Contains(t, rec.text(info.ID), "goodbye-1003", "the output is delivered before the end")
	assert.Zero(t, rec.afterClose(info.ID))
	requireGone(t, info.PID, "the shell")
}

func TestExitedWithCodeZeroStatesZero(t *testing.T) {
	m, rec := newTestManager(t)
	info := m.run(t, "exit 0", Options{})
	end := rec.waitEnd(t, info.ID)
	assert.Equal(t, EndExited, end.Reason)
	require.NotNil(t, end.ExitCode, "zero is a status: the field is there")
	assert.Equal(t, 0, *end.ExitCode)
}

// Interactive shells ignore SIGTERM and SIGQUIT, so these end by the signals they do not ignore, or by
// the process the shell became: `exec` replaces the shell with a program that is killed from outside.
func TestKilledBySignalsIsTypedWithNameAndNumber(t *testing.T) {
	for _, tc := range []struct {
		name   string
		script string
		from   func(pid int) error
		signal string
		number syscall.Signal
	}{
		{"kill -KILL $$ in the shell", "kill -KILL $$; sleep 5", func(int) error { return nil }, "SIGKILL", syscall.SIGKILL},
		{"kill -HUP $$ in the shell", "kill -HUP $$; sleep 5", func(int) error { return nil }, "SIGHUP", syscall.SIGHUP},
		{"SIGTERM from outside", "echo up-$((1000+4)); exec sleep 300", func(pid int) error { return syscall.Kill(pid, syscall.SIGTERM) }, "SIGTERM", syscall.SIGTERM},
		{"SIGKILL from outside", "echo up-$((1000+4)); exec sleep 300", func(pid int) error { return syscall.Kill(pid, syscall.SIGKILL) }, "SIGKILL", syscall.SIGKILL},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, rec := newTestManager(t)
			info := m.run(t, tc.script, Options{})
			if strings.Contains(tc.script, "exec sleep") {
				rec.waitFor(t, info.ID, "up-1004")
				if runtime.GOOS == "linux" || runtime.GOOS == "darwin" {
					require.Eventually(t, func() bool { return processName(info.PID) == "sleep" }, 10*time.Second, time.Millisecond)
				} else {
					time.Sleep(100 * time.Millisecond) // No process names on this platform.
				}
			}
			require.NoError(t, tc.from(info.PID))
			end := rec.waitEnd(t, info.ID)
			assert.Equal(t, EndSignaled, end.Reason)
			assert.Equal(t, tc.signal, end.Signal)
			assert.Equal(t, int(tc.number), end.SignalNumber)
			assert.Nil(t, end.ExitCode, "a process that was killed has no exit code")
			assert.Zero(t, rec.afterClose(info.ID))
			requireGone(t, info.PID, "the shell")
		})
	}
}

// The session closes done after its output pump has finished and released its resources.
func waitSessionDone(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("session did not finish after CLOSE")
	}
}

// What a close of the session by its caller did, and nothing else, is what it says.
func TestClosedByCloseSessionIsTypedAndNothingFollowsTheCall(t *testing.T) {
	m, rec := newTestManager(t)
	info := m.run(t, "yes flood-$((1000+5))", Options{})
	rec.waitFor(t, info.ID, "flood-1005")
	done := m.session(t, info.ID).done
	require.NoError(t, m.closeByID(info.ID))
	ends := rec.closes(info.ID)
	require.Len(t, ends, 1, "the CLOSE has been delivered when the call returns")
	assert.Equal(t, EndClosed, ends[0].Reason)
	assert.Equal(t, ClosedByRequest, ends[0].ClosedBy)
	assert.Nil(t, ends[0].ExitCode)
	requireGone(t, info.PID, "the shell")
	delivered := len(rec.text(info.ID))
	waitSessionDone(t, done)
	assert.Len(t, rec.text(info.ID), delivered, "no output follows the call, even from a flood")
	assert.Zero(t, rec.afterClose(info.ID))
	assert.Len(t, rec.closes(info.ID), 1, "one CLOSE only")
	err := m.closeByID(info.ID)
	require.Error(t, err)
	assert.Equal(t, apperror.TypeSessionNotFound, appErr(t, err).Type, "a closed session is not found")
	assert.Empty(t, m.Running())
}

// The pty is the session's: when it fails under a shell that is still running, the session says it
// failed and the shell does not outlive it.
func TestAFailedPtyIsTypedAndTheShellIsEnded(t *testing.T) {
	m, rec := newTestManager(t)
	info, err := m.Start(Options{Command: []string{sh(t)}})
	require.NoError(t, err)
	require.NoError(t, m.writeTo(info.ID, []byte("echo ready-$((1000+13))\n")))
	rec.waitFor(t, info.ID, "ready-1013")
	require.NoError(t, m.session(t, info.ID).master.Close(), "something closes the pty under the session")
	end := rec.waitEnd(t, info.ID)
	assert.Equal(t, EndFailed, end.Reason)
	require.NotNil(t, end.Failure)
	assert.Equal(t, StageRead, end.Failure.Stage)
	assert.NotEmpty(t, end.Failure.Message)
	assert.Nil(t, end.ExitCode)
	requireGone(t, info.PID, "the shell of a failed pty")
}

// The shell dies of the closed pty (the kernel hangs it up) and is reaped before the reader has told the session what its read said.
// Whatever order the two come in, the pty failed under a shell that was running: that is the end, not the shell's exit.
// (The reader is held where it is until the shell has gone, so that the order is the one that went wrong about one run in a hundred.)
func TestAFailedPtyIsTypedWhenTheShellIsReapedBeforeTheReadSaysSo(t *testing.T) {
	m, rec := newTestManager(t)
	pause := newPauser(rec, "held-2007")
	watchWith(m, pause)
	info, err := m.Start(Options{Command: []string{sh(t)}})
	require.NoError(t, err)
	require.NoError(t, m.writeTo(info.ID, []byte("echo ready-$((1000+13))\n")))
	rec.waitFor(t, info.ID, "ready-1013")
	s := m.session(t, info.ID)
	require.NoError(t, m.writeTo(info.ID, []byte("echo held-$((2000+7))\n")))
	<-pause.reached
	require.NoError(t, s.master.Close(), "something closes the pty under the session")
	<-s.exited
	close(pause.letGo)
	end := rec.waitEnd(t, info.ID)
	assert.Equal(t, EndFailed, end.Reason)
	require.NotNil(t, end.Failure)
	assert.Equal(t, StageRead, end.Failure.Stage)
	assert.Nil(t, end.ExitCode)
	requireGone(t, info.PID, "the shell of a failed pty")
}

// The host had already decided to close the session when the pty failed under it: the close stands, whoever asked for it.
func TestARequestedCloseStandsOverAFailedPty(t *testing.T) {
	for _, by := range []ClosedBy{ClosedByRequest, ClosedByShutdown, ClosedByDetachTimeout} {
		t.Run(string(by), func(t *testing.T) {
			m, rec := newTestManager(t)
			pause := newPauser(rec, "held-2008")
			watchWith(m, pause)
			info, err := m.Start(Options{Command: []string{sh(t)}})
			require.NoError(t, err)
			require.NoError(t, m.writeTo(info.ID, []byte("echo ready-$((1000+13))\n")))
			rec.waitFor(t, info.ID, "ready-1013")
			s := m.session(t, info.ID)
			require.NoError(t, m.writeTo(info.ID, []byte("echo held-$((2000+8))\n")))
			<-pause.reached
			require.True(t, s.decide(fate{set: true, closedBy: by, failure: nil}))
			require.NoError(t, s.master.Close(), "something closes the pty under the session")
			close(pause.letGo)
			end := rec.waitEnd(t, info.ID)
			assert.Equal(t, EndClosed, end.Reason)
			assert.Equal(t, by, end.ClosedBy)
			assert.Nil(t, end.Failure)
			requireGone(t, info.PID, "the shell of a closed session")
		})
	}
}

// The shell binary is missing: nothing starts, the caller is told in typed words, and nothing is left behind.
func TestAMissingShellIsRefusedTypedAndLeavesNothing(t *testing.T) {
	m, _ := newTestManager(t)
	before := openDescriptors(t)
	// A machine where no shell of the stated order exists: the refusal names the path that was asked for.
	m.resolve = func(command []string) (string, []string, error) {
		return "", nil, fmt.Errorf("%w: tried the shell asked for %q: not found; $SHELL \"/x/fish\": not found", shellenv.ErrUnavailable, command[0])
	}
	_, err := m.Start(Options{Command: []string{"/nonexistent/bin/zsh"}})
	require.ErrorIs(t, err, shellenv.ErrUnavailable)
	app := appErr(t, err)
	assert.Equal(t, TypeShellUnavailable, app.Type)
	assert.Equal(t, "SHELL_UNAVAILABLE", app.Code)
	assert.Equal(t, 422, app.Status)
	assert.Contains(t, app.Detail, "/nonexistent/bin/zsh", "the refusal names the path it tried")
	m.resolve = shellenv.Resolve

	_, err = m.Start(Options{Command: []string{"/bin/cat"}})
	require.ErrorIs(t, err, shellenv.ErrUnsupported)
	assert.Equal(t, TypeShellUnsupported, appErr(t, err).Type)
	assert.Equal(t, "SHELL_UNSUPPORTED", appErr(t, err).Code)

	assert.Empty(t, m.Running())
	assert.Equal(t, before, openDescriptors(t), "a shell that does not start leaks no pty")
	m.mu.RLock()
	assert.Empty(t, m.starting, "its id is not held")
	m.mu.RUnlock()
}

// What the shell wrote before it exited is all delivered, then the CLOSE, then nothing: not once in 25.
func TestTheLastOutputIsDeliveredBeforeTheCloseWhateverTheShellDoes(t *testing.T) {
	m, rec := newTestManager(t)
	for i := range 25 {
		info := m.run(t, "i=0; while [ $i -lt 400 ]; do echo line-$i; i=$((i+1)); done; echo tail-end; exit 4", Options{})
		end := rec.waitEnd(t, info.ID)
		require.NotNil(t, end.ExitCode, "run %d", i)
		assert.Equal(t, 4, *end.ExitCode)
		assert.Contains(t, rec.text(info.ID), "line-399\r\ntail-end\r\n", "run %d lost the tail of its output", i)
		assert.Zero(t, rec.afterClose(info.ID), "run %d delivered output after its CLOSE", i)
	}
}

// 3. WHAT HOLDS THE TERMINAL.

func busyState(m *Manager, id string) Foreground {
	got, err := m.busyByID(id)
	if err != nil {
		return Foreground{State: "error", Cause: "", Name: err.Error(), PGID: 0, Jobs: 0, Stopped: 0, Reason: ""}
	}
	return got
}

func TestForegroundIsIdleForAShellAtItsPromptBusyForAProgramAndBusyForItsChildrenForABackgroundJob(t *testing.T) {
	m, rec := newTestManager(t)
	info, err := m.Start(Options{Command: []string{sh(t)}})
	require.NoError(t, err)
	require.NoError(t, m.writeTo(info.ID, []byte("echo ready-$((1000+6))\n")))
	rec.waitFor(t, info.ID, "ready-1006")
	assert.Equal(t, StateIdle, busyState(m, info.ID).State, "a shell at its prompt")

	// Hold the foreground before exec until we have observed the child shell, whatever its executable is named.
	require.NoError(t, m.writeTo(info.ID, []byte("sh -c 'echo child-$((1000+7)); read gate; exec sleep 59'\n")))
	rec.waitFor(t, info.ID, "child-1007")
	before := busyState(m, info.ID)
	require.Equal(t, CauseForeground, before.Cause)
	require.NotEqual(t, "sleep", before.Name)
	require.NoError(t, m.writeTo(info.ID, []byte("go\n")))
	// Busy comes first and the name follows the exec: wait for the program by its name.
	require.True(t, busyAs(m, info.ID, "sleep", 10*time.Second), "the platform names the foreground program")
	got := busyState(m, info.ID)
	assert.Equal(t, StateBusy, got.State, "the program in the foreground")
	assert.Positive(t, got.PGID)
	assert.NotEqual(t, info.PID, got.PGID, "the foreground group is not the shell's")
	assert.Empty(t, got.Reason)
	assert.Equal(t, CauseForeground, got.Cause)

	require.NoError(t, m.writeTo(info.ID, []byte{3})) // ^C ends it
	require.Eventually(t, func() bool { return busyState(m, info.ID).State == StateIdle }, 10*time.Second, 10*time.Millisecond,
		"the shell has the terminal back")

	require.NoError(t, m.writeTo(info.ID, []byte("sleep 58 & echo bg-$!\n")))
	// The typed command contains "bg-$!": only the shell's own output is "bg-" and a number.
	bgPid := regexp.MustCompile(`bg-(\d+)`)
	require.Eventually(t, func() bool { return bgPid.MatchString(rec.text(info.ID)) }, 20*time.Second, 5*time.Millisecond)
	background, err := strconv.Atoi(bgPid.FindStringSubmatch(rec.text(info.ID))[1])
	require.NoError(t, err)
	t.Cleanup(func() { _ = syscall.Kill(background, syscall.SIGKILL) }) // it outlives its shell: stop it by its pid
	// A background job does not hold the foreground, and it is a live child of the shell: a close would end it.
	for range 10 {
		held := busyState(m, info.ID)
		assert.Equal(t, StateBusy, held.State, "a background job is something a close ends")
		assert.Equal(t, CauseChildren, held.Cause)
		assert.Zero(t, held.PGID, "and it does not hold the foreground")
		time.Sleep(20 * time.Millisecond)
	}
}

func TestForegroundOfASessionThatIsGoneIsNotFound(t *testing.T) {
	m, rec := newTestManager(t)
	info := m.run(t, "exit 0", Options{})
	rec.waitEnd(t, info.ID)
	_, err := m.busyByID(info.ID)
	require.Error(t, err)
	assert.Equal(t, apperror.TypeSessionNotFound, appErr(t, err).Type)
}

func TestForegroundStatesAreDistinctAndAPlatformThatCannotTellSaysUnknown(t *testing.T) {
	assert.Equal(t, Foreground{State: StateIdle, Cause: CauseIdle, Name: "", PGID: 0, Jobs: 0, Stopped: 0, Reason: ""}, foregroundOf(100, 100))
	assert.Equal(t, StateBusy, foregroundOf(100, 200).State)
	assert.Equal(t, 200, foregroundOf(100, 200).PGID)
	unknown := UnknownForeground(ReasonQueryFailed)
	assert.Equal(t, StateUnknown, unknown.State)
	assert.Equal(t, ReasonQueryFailed, unknown.Reason)
	assert.NotEqual(t, StateIdle, unknown.State, "unknown is not a guess of idle")
	assert.NotEqual(t, StateBusy, unknown.State, "unknown is not a guess of busy")
}

// 4. WHICH SHELL, WHERE.

func TestTheAnswerNamesTheShellAndTheDirectoryItStartedIn(t *testing.T) {
	m, rec := newTestManager(t)
	shell := sh(t)
	home := os.Getenv("HOME")
	info := m.run(t, "pwd; echo shell-$((1000+7))", Options{})
	assert.Equal(t, shell, info.Shell.Path, "the resolved executable")
	target, err := filepath.EvalSymlinks(shell)
	require.NoError(t, err)
	assert.Equal(t, filepath.Base(target), info.Shell.Name, "the shell's own name, not the name of a link to it")
	assert.Equal(t, home, info.Cwd)
	assert.Positive(t, info.PID)
	assert.Equal(t, defaultLimits(), info.Limits)
	assert.False(t, info.CreatedAt.IsZero())
	text := rec.waitFor(t, info.ID, "shell-1007")
	assert.Contains(t, strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n"), home, "the shell is in the directory the answer says")
}

func TestTheShellNameIsTheTargetOfALinkAndTheLoginShellIsNamedWhenNoCommandIsGiven(t *testing.T) {
	m, _ := newTestManager(t)
	link := filepath.Join(t.TempDir(), "my-favourite-shell")
	require.NoError(t, os.Symlink(sh(t), link))
	info, err := m.Start(Options{Command: []string{link}})
	require.NoError(t, err)
	assert.Equal(t, link, info.Shell.Path, "the path is the executable the caller named")
	target, err := filepath.EvalSymlinks(sh(t))
	require.NoError(t, err)
	assert.Equal(t, filepath.Base(target), info.Shell.Name)

	t.Setenv("SHELL", sh(t))
	login, err := m.Start(Options{})
	require.NoError(t, err)
	assert.Equal(t, sh(t), login.Shell.Path, "the account's login shell when no command is given")
}

func TestASessionIdInUseIsRefusedAndTheFirstShellIsKept(t *testing.T) {
	m, rec := newTestManager(t)
	first, err := m.Start(Options{ID: "chosen-by-the-caller", Command: []string{sh(t)}})
	require.NoError(t, err)
	assert.Equal(t, "chosen-by-the-caller", first.ID)
	_, err = m.Start(Options{ID: "chosen-by-the-caller", Command: []string{sh(t)}})
	require.ErrorIs(t, err, ErrIDInUse)
	assert.Equal(t, "ALREADY_EXISTS", appErr(t, err).Code)
	assert.False(t, gone(first.PID), "the first shell is not orphaned by the second start")
	assert.Len(t, m.Running(), 1)
	require.NoError(t, m.closeByID(first.ID))
	assert.Len(t, rec.closes(first.ID), 1)
	_, err = m.Start(Options{ID: "chosen-by-the-caller", Command: []string{sh(t)}})
	require.NoError(t, err, "the id is free once the session is gone")

	_, err = m.Start(Options{ID: strings.Repeat("x", maxIDLength+1), Command: []string{sh(t)}})
	require.ErrorIs(t, err, ErrInvalid)
}

// What runs is named for a quit and an update: every shell that runs, whether or not a page holds it, and none that ended.
func TestRunningNamesEveryTerminalThatRunsAndTheProgramInIt(t *testing.T) {
	m, rec := newTestManager(t)
	assert.Empty(t, m.Running())
	first := m.run(t, "exec sleep 60", Options{})
	second, err := m.Start(Options{Command: []string{sh(t)}}) // At its prompt.
	require.NoError(t, err)
	m.attach(t, second.Cap, nil).waitReady()
	require.Eventually(t, func() bool {
		return slices.Equal([]Named{{ID: first.ID, Name: first.Shell.Name + " (running sleep)"}, {ID: second.ID, Name: second.Shell.Name, AtPrompt: true}}, m.Running())
	}, settle, 10*time.Millisecond, "it says %v", m.Running())
	assert.Equal(t, 2, m.CountRunning())
	require.NoError(t, m.closeByID(first.ID))
	rec.waitEnd(t, first.ID)
	assert.Equal(t, []Named{{ID: second.ID, Name: second.Shell.Name, AtPrompt: true}}, m.Running())
	assert.Equal(t, 1, m.CountRunning())
}

// 5. BOUND, ON A REAL PTY.

// A shell that does not read stalls its own session's input and nothing else: another session answers,
// a third starts, a fourth closes, and the stalled session itself closes and lets its writer go.
func TestASessionWhoseShellDoesNotReadDoesNotBlockAnother(t *testing.T) {
	m, rec := newTestManager(t)
	stuck := m.run(t, "stty raw -echo; echo up-$((1000+9)); sleep 600", Options{})
	rec.waitFor(t, stuck.ID, "up-1009")
	flood := make([]byte, 16<<20)
	blocked := make(chan error, 1)
	go func() { blocked <- m.writeTo(stuck.ID, flood) }()
	select {
	case err := <-blocked:
		require.FailNow(t, "a 16 MiB write into a shell that does not read cannot complete", "%v", err)
	case <-time.After(500 * time.Millisecond):
	}

	other, err := m.Start(Options{Command: []string{sh(t)}})
	require.NoError(t, err, "a start is not blocked by another session's stalled write")
	require.NoError(t, m.writeTo(other.ID, []byte("echo alive-$((1000+10))\n")))
	rec.waitFor(t, other.ID, "alive-1010")
	require.NoError(t, m.resizeTo(other.ID, 30, 100))
	require.NoError(t, m.closeByID(other.ID), "a close is not blocked by another session's stalled write")

	stopped := m.session(t, stuck.ID).queue.stopped
	require.NoError(t, m.closeByID(stuck.ID), "the stalled session closes")
	select {
	case writeErr := <-blocked:
		require.Error(t, writeErr, "its writer is answered when the session ends, not left waiting")
	case <-time.After(10 * time.Second):
		require.FailNow(t, "the writer of a closed session was never answered")
	}
	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		require.FailNow(t, "the input goroutine of a closed session did not stop: its write is still blocked in the kernel")
	}
	requireGone(t, stuck.PID, "the stalled shell")
}

// A shell that is starting when the host shuts down is not in the index yet: Shutdown waits for it and ends it
// with the others, so that when it returns no shell of the host is left.
func TestShutdownWaitsForAShellThatIsStartingAndEndsIt(t *testing.T) {
	m, _ := newTestManager(t)
	clock := withFakeClock(m)
	shellPath := sh(t)
	entered := make(chan struct{})
	gate := make(chan struct{})
	m.resolve = func(command []string) (string, []string, error) {
		close(entered)
		<-gate
		return shellenv.Resolve(command)
	}
	type started struct {
		info Session
		err  error
	}
	result := make(chan started, 1)
	go func() {
		info, err := m.Start(Options{Command: []string{shellPath, "-c", "sleep 600"}})
		result <- started{info: info, err: err}
	}()
	<-entered

	done := make(chan struct{})
	go func() {
		m.Shutdown()
		close(done)
	}()
	select {
	case <-done:
		require.FailNow(t, "Shutdown returned while a shell was starting: the shell would outlive the host")
	case <-time.After(300 * time.Millisecond):
	}

	close(gate)
	require.Eventually(t, func() bool {
		clock.Advance(HangupGrace)
		select {
		case <-done:
			return true
		default:
			return false
		}
	}, 15*time.Second, time.Millisecond, "Shutdown never returned")
	got := <-result
	if got.err == nil {
		assert.True(t, gone(got.info.PID), "the shell that was starting is gone when Shutdown returns")
	}
	assert.Empty(t, m.running(), "no session is left")
}
