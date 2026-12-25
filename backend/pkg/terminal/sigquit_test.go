//go:build !windows

package terminal

import (
	"bufio"
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// B-90, #698 item 4: the host does not register SIGQUIT, so Go's own answer (a dump of every goroutine and an exit) applies to a
// hung host; Ctrl+\ typed into a terminal still reaches the program in front as SIGQUIT, because the pty's line discipline sends it,
// not the host; SIGTERM and SIGINT sent to the host are still forwarded to the shells.

// recordingScript is a bash script that records the signals it is sent (QUIT, INT, TERM) in the file `record` and says it is ready in
// `ready`. Its job, a sleep, ignores QUIT and TERM, so that only the script's own traps are seen; the TERM trap kills the job and ends
// the script. The pids of the script and of the job are in `shell` and `job`, for a test to clean up with. bash, because dash defers
// a trap until its wait ends.
func recordingScript(record, ready, shell, job string) string {
	return `echo $$ > ` + shell + `; trap "echo QUIT >> ` + record + `" QUIT; trap "echo INT >> ` + record + `" INT; ` +
		`trap "echo TERM >> ` + record + `; kill -KILL \$(cat ` + job + `); exit 0" TERM; ` +
		`(trap "" QUIT TERM; exec sleep 60030) & echo $! > ` + job + `; echo up > ` + ready + `; while :; do wait; done`
}

// scriptFiles are the files a recording script writes in a directory.
type scriptFiles struct{ record, ready, shell, job string }

func filesIn(dir string) scriptFiles {
	return scriptFiles{record: filepath.Join(dir, "signals"), ready: filepath.Join(dir, "ready"), shell: filepath.Join(dir, "shell"), job: filepath.Join(dir, "job")}
}

func (f scriptFiles) script() string { return recordingScript(f.record, f.ready, f.shell, f.job) }

// killScript ends what a recording script left, by the pids it wrote: whatever a failed assertion or a host that died left behind. A pid is
// signalled only while it is still a bash or a sleep.
func (f scriptFiles) killScript(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		for _, file := range []string{f.job, f.shell} {
			pid, err := strconv.Atoi(strings.TrimSpace(strings.Join(fileLines(file), "")))
			if err != nil || pid <= 1 {
				continue
			}
			if cmdline, readErr := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline"); readErr == nil &&
				(strings.HasPrefix(string(cmdline), "sleep") || strings.Contains(string(cmdline), "bash")) {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
}

func bashPath(t *testing.T) string {
	t.Helper()
	bash, err := exec.LookPath("bash")
	require.NoError(t, err, "the program of this test is bash")
	return bash
}

// fileLines is the lines of a file a program writes: none while there is no file.
func fileLines(path string) []string {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return strings.Fields(string(data))
}

func waitFileLines(t *testing.T, path string, want ...string) {
	t.Helper()
	require.Eventually(t, func() bool { return strings.Join(fileLines(path), " ") == strings.Join(want, " ") }, 20*time.Second, 5*time.Millisecond,
		"the lines of %s are %v, not %v", path, fileLines(path), want)
}

func waitFile(t *testing.T, path string) {
	t.Helper()
	require.Eventually(t, func() bool { _, err := os.Stat(path); return err == nil }, 20*time.Second, 5*time.Millisecond, "%s never appeared", path)
}

// Ctrl+\ is the byte 0x1c; the pty turns it into SIGQUIT for the foreground group of the terminal.
func TestControlBackslashTypedIntoATerminalReachesTheForegroundProgramAsSigquit(t *testing.T) {
	m, _ := newTestManager(t)
	dir := t.TempDir()
	files := filesIn(dir)
	files.killScript(t)
	info, err := m.Start(Options{Command: []string{sh(t)}}, nil)
	require.NoError(t, err)
	// From a file: the line is typed before the shell has taken the terminal over, and a line of more than 1,024 bytes is not
	// taken whole by a macOS terminal that still edits lines itself.
	script := filepath.Join(dir, "script")
	require.NoError(t, os.WriteFile(script, []byte(files.script()), 0o600))
	send(t, m, info.ID, bashPath(t)+" "+script)
	waitFile(t, files.ready)

	require.NoError(t, m.Write(info.ID, 1, []byte{0x1c}))
	waitFileLines(t, files.record, "QUIT")
}

const signalHostEnv = "OMNIVIEW_TERMINAL_SIGNAL_HOST"

// TestAHostProcessForTheSignalTests is not a test: it is the host that the tests below start again from this test binary. It runs the
// terminal manager (which is what listened for signals), a terminal with the recording program, and waits.
func TestAHostProcessForTheSignalTests(t *testing.T) {
	dir := os.Getenv(signalHostEnv)
	if dir == "" {
		t.Skip("the host of the signal tests: run by them, with " + signalHostEnv)
	}
	m, _ := newTestManager(t)
	files := filesIn(dir)
	_, err := m.Start(Options{Command: []string{bashPath(t), "-c", files.script()}}, nil)
	require.NoError(t, err)
	waitFile(t, files.ready)
	_, _ = os.Stdout.WriteString("HOST-READY\n")
	select {}
}

// startSignalHost starts the host above and waits until it says it is ready; its stderr is kept.
func startSignalHost(t *testing.T, dir string) (*exec.Cmd, *bytes.Buffer, <-chan error) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestAHostProcessForTheSignalTests$", "-test.v")
	cmd.Env = append(os.Environ(), signalHostEnv+"="+dir)
	stderr := &bytes.Buffer{}
	cmd.Stderr = stderr
	out, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	scanner := bufio.NewScanner(out)
	for scanner.Scan() {
		if scanner.Text() == "HOST-READY" {
			break
		}
	}
	require.NoError(t, scanner.Err())
	done := make(chan error, 1)
	go func() {
		// Drain the pipe so the host never blocks on it.
		for scanner.Scan() {
		}
		done <- cmd.Wait()
	}()
	return cmd, stderr, done
}

// A host that is sent SIGQUIT writes the goroutine dump and exits with status 2, which is Go's answer when no one has asked for the signal.
// It is not forwarded to the shells: a script that records QUIT would show it, and the test fails at once on that.
func TestAHostSentSigquitWritesAGoroutineDumpAndExits(t *testing.T) {
	dir := t.TempDir()
	files := filesIn(dir)
	files.killScript(t)
	cmd, stderr, done := startSignalHost(t, dir)
	// The manager registers its signals on a goroutine of its own, together: a SIGINT that is forwarded to the shell (it records it and
	// stays) says that it has, so no SIGQUIT is sent before the manager would have asked for it.
	require.NoError(t, cmd.Process.Signal(syscall.SIGINT))
	waitFileLines(t, files.record, "INT")
	require.NoError(t, cmd.Process.Signal(syscall.SIGQUIT))
	deadline := time.Now().Add(20 * time.Second)
	for exited := false; !exited; {
		select {
		case err := <-done:
			var exit *exec.ExitError
			require.ErrorAs(t, err, &exit)
			assert.Equal(t, 2, exit.ExitCode(), "Go's exit status for SIGQUIT")
			exited = true
		case <-time.After(5 * time.Millisecond):
			require.NotContains(t, fileLines(files.record), "QUIT", "the host forwarded SIGQUIT to the shell: it has registered the signal")
			require.True(t, time.Now().Before(deadline), "the host did not exit on SIGQUIT: something has registered the signal")
		}
	}
	assert.Contains(t, stderr.String(), "SIGQUIT: quit")
	assert.Regexp(t, `goroutine \d+ gp=`, stderr.String(), "the dump of the goroutines")
}

// SIGTERM and SIGINT sent to the host still go on to the shells.
func TestAHostSentSigtermOrSigintStillForwardsThemToTheShells(t *testing.T) {
	dir := t.TempDir()
	files := filesIn(dir)
	files.killScript(t)
	cmd, _, _ := startSignalHost(t, dir)
	require.NoError(t, cmd.Process.Signal(syscall.SIGINT))
	waitFileLines(t, files.record, "INT")
	require.NoError(t, cmd.Process.Signal(syscall.SIGTERM))
	waitFileLines(t, files.record, "INT", "TERM")
}
