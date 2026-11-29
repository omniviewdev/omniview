//go:build !windows

package terminal

import (
	"bufio"
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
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

// recordingScript is a bash script that records the signals it is sent in the file `record` and says it is ready in `ready`. Its sleep
// ignores them, so that only the script's own traps are seen. bash, because dash defers a trap until its wait ends.
func recordingScript(record, ready string) string {
	return `trap "echo QUIT >> ` + record + `" QUIT; trap "echo TERM >> ` + record + `; exit 0" TERM; (trap "" QUIT TERM; exec sleep 60030) & echo up > ` + ready + `; while :; do wait; done`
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
	record, ready := filepath.Join(dir, "signals"), filepath.Join(dir, "ready")
	info, err := m.Start(Options{Command: []string{sh(t)}}, nil)
	require.NoError(t, err)
	send(t, m, info.ID, bashPath(t)+" -c '"+recordingScript(record, ready)+"'")
	waitFile(t, ready)

	require.NoError(t, m.Write(info.ID, 1, []byte{0x1c}))
	waitFileLines(t, record, "QUIT")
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
	_, err := m.Start(Options{Command: []string{bashPath(t), "-c", recordingScript(filepath.Join(dir, "signals"), filepath.Join(dir, "ready"))}}, nil)
	require.NoError(t, err)
	waitFile(t, filepath.Join(dir, "ready"))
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
		for scanner.Scan() { //nolint:revive // drains the pipe so the host never blocks on it
		}
		done <- cmd.Wait()
	}()
	return cmd, stderr, done
}

// A host that is sent SIGQUIT writes the goroutine dump and exits with status 2, which is Go's answer when no one has asked for the signal.
func TestAHostSentSigquitWritesAGoroutineDumpAndExits(t *testing.T) {
	dir := t.TempDir()
	cmd, stderr, done := startSignalHost(t, dir)
	// The manager registers its signals on a goroutine of its own: a SIGTERM that is forwarded to the shell says that it has, and
	// the signals are registered together, so no SIGQUIT is sent before the manager would have asked for it.
	require.NoError(t, cmd.Process.Signal(syscall.SIGTERM))
	waitFileLines(t, filepath.Join(dir, "signals"), "TERM")
	require.NoError(t, cmd.Process.Signal(syscall.SIGQUIT))
	select {
	case err := <-done:
		var exit *exec.ExitError
		require.ErrorAs(t, err, &exit)
		assert.Equal(t, 2, exit.ExitCode(), "Go's exit status for SIGQUIT")
	case <-time.After(20 * time.Second):
		require.FailNow(t, "the host did not exit on SIGQUIT: something has registered the signal")
	}
	assert.Contains(t, stderr.String(), "SIGQUIT: quit")
	assert.Regexp(t, `goroutine \d+ gp=`, stderr.String(), "the dump of the goroutines")
}

// SIGTERM sent to the host still goes on to the shells (SIGINT is the same path).
func TestAHostSentSigtermStillForwardsItToTheShells(t *testing.T) {
	dir := t.TempDir()
	cmd, _, _ := startSignalHost(t, dir)
	require.NoError(t, cmd.Process.Signal(syscall.SIGTERM))
	waitFileLines(t, filepath.Join(dir, "signals"), "TERM")
}
