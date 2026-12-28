//go:build !windows

package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/internal/shellenv"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// Fail closed (#698 item 10, owner decision): a shell never starts from an environment the host did not record at launch,
// because the process environment holds what the host added after it launched. The recording is a fact about the whole
// process and is made once, so these tests run the real manager, the real shellenv and a real started shell in a child
// process of the test binary, with the host-only secrets in its environment.

// hostOnlySecrets are what a host holds in its environment and a user's shell never may: the MCP bearer token, the
// supervisor's discovery of it, and the process bridge's token file.
var hostOnlySecrets = map[string]string{ //nolint:gochecknoglobals // Fixed canaries, read only.
	"WAILS_MCP_TOKEN":                    "CANARY",
	"WAILS_MCP_HOST":                     "CANARY-host",
	"OMNIVIEW_PROCESS_BRIDGE_TOKEN_FILE": "/canary/bridge.token",
	"OMNIVIEW_PROCESS_BRIDGE_ENDPOINT":   "CANARY-endpoint",
}

const (
	launchHelperMode   = "OMNIVIEW_TEST_LAUNCH_HELPER"
	launchHelperResult = "OMNIVIEW_TEST_LAUNCH_HELPER_RESULT"
)

// launchHelperOutcome is what the helper process reports: the answer of Start and, when a shell started, its `env`.
type launchHelperOutcome struct {
	HostHolds   map[string]string `json:"hostHolds"`
	StartError  string            `json:"startError"`
	Code        string            `json:"code"`
	Type        string            `json:"type"`
	Status      int               `json:"status"`
	Detail      string            `json:"detail"`
	ShellOutput string            `json:"shellOutput"`
}

// TestLaunchHelperProcess is the body of the child process; it does nothing in a normal run. mode "recorded" does what main
// does first (RememberLaunchEnvironment) and then adds a variable the way the host does after launch; mode "unrecorded" never
// records.
func TestLaunchHelperProcess(t *testing.T) {
	mode := os.Getenv(launchHelperMode)
	if mode == "" {
		t.Skip("runs only as the child of the launch environment tests")
	}
	if mode == "recorded" {
		shellenv.RememberLaunchEnvironment()
		t.Setenv("ADDED_AFTER_LAUNCH", "CANARY-late")
	}
	outcome := launchHelperOutcome{HostHolds: map[string]string{}}
	for name := range hostOnlySecrets {
		outcome.HostHolds[name] = os.Getenv(name)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sink := newChunkSink()
	m := watchWith(NewManager(ctx, logging.NewNop()), sink)
	info, err := m.Start(Options{Command: []string{sh(t), "-c", "env"}})
	if err != nil {
		outcome.StartError = err.Error()
		var app *apperror.AppError
		if errors.As(err, &app) {
			outcome.Code, outcome.Type, outcome.Status, outcome.Detail = app.Code, app.Type, app.Status, app.Detail
		}
	} else {
		require.Equal(t, EndExited, sink.waitEnd(t, info.ID, 20*time.Second).Reason)
		outcome.ShellOutput = string(sink.output(info.ID))
	}
	encoded, err := json.Marshal(outcome)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(os.Getenv(launchHelperResult), encoded, 0o600))
}

func runLaunchHelper(t *testing.T, mode string) launchHelperOutcome {
	t.Helper()
	result := filepath.Join(t.TempDir(), "outcome.json")
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestLaunchHelperProcess$", "-test.v")
	cmd.Env = append(os.Environ(), launchHelperMode+"="+mode, launchHelperResult+"="+result, "HOME="+t.TempDir())
	for name, value := range hostOnlySecrets {
		cmd.Env = append(cmd.Env, name+"="+value)
	}
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, string(output))
	encoded, err := os.ReadFile(result)
	require.NoError(t, err, string(output))
	var outcome launchHelperOutcome
	require.NoError(t, json.Unmarshal(encoded, &outcome))
	return outcome
}

func TestAShellStartedFromTheRecordedLaunchEnvironmentHasNoHostOnlySecret(t *testing.T) {
	outcome := runLaunchHelper(t, "recorded")
	// The control: the host process held every secret, and a real shell did start and print its environment.
	for name, value := range hostOnlySecrets {
		require.Equal(t, value, outcome.HostHolds[name], "the host process holds %s", name)
	}
	require.Empty(t, outcome.StartError)
	require.Contains(t, outcome.ShellOutput, "TERM_PROGRAM=Omniview", "the shell printed its own environment")
	require.Contains(t, outcome.ShellOutput, "PATH=")
	for name, value := range hostOnlySecrets {
		assert.NotContains(t, outcome.ShellOutput, name+"=", "the shell has no %s", name)
		assert.NotContains(t, outcome.ShellOutput, value, "the shell holds no value of %s", name)
	}
	assert.NotContains(t, outcome.ShellOutput, "ADDED_AFTER_LAUNCH", "what the host added after launch is not in the shell")
	assert.NotContains(t, outcome.ShellOutput, "CANARY")
}

func TestNoShellStartsWhenTheLaunchEnvironmentWasNeverRecorded(t *testing.T) {
	outcome := runLaunchHelper(t, "unrecorded")
	for name, value := range hostOnlySecrets {
		require.Equal(t, value, outcome.HostHolds[name], "the host process holds %s: the process environment is what must not be used", name)
	}
	assert.Equal(t, "LAUNCH_ENVIRONMENT_UNRECORDED", outcome.Code, "start error: %s", outcome.StartError)
	assert.Equal(t, TypeLaunchEnvironmentUnrecorded, outcome.Type)
	assert.Equal(t, http.StatusInternalServerError, outcome.Status)
	assert.NotEmpty(t, outcome.Detail, "the page has a reason to show")
	assert.Empty(t, outcome.ShellOutput, "no shell started")
	assert.NotContains(t, outcome.StartError, "CANARY")
}

// The refusal reaches the page as the host's typed problem: a code the page branches on and a sentence it shows.
func TestTheUnrecordedLaunchEnvironmentRefusalIsATypedProblemAndStartsNothing(t *testing.T) {
	m, rec := newTestManager(t)
	m.base = func() ([]string, error) { return nil, shellenv.ErrLaunchEnvironmentUnrecorded }
	_, err := m.Start(Options{Command: []string{sh(t), "-c", "sleep 30"}})
	require.ErrorIs(t, err, shellenv.ErrLaunchEnvironmentUnrecorded)
	app := appErr(t, err)
	assert.Equal(t, "LAUNCH_ENVIRONMENT_UNRECORDED", app.Code)
	assert.Equal(t, TypeLaunchEnvironmentUnrecorded, app.Type)
	assert.Equal(t, http.StatusInternalServerError, app.Status)
	assert.Equal(t, "Restart Omniview.", app.Detail, "the page opens with its own sentence about the code: the detail is only what the user can do")
	assert.Empty(t, m.running(), "nothing is started")
	assert.Empty(t, rec.output, "nothing is announced")
}
