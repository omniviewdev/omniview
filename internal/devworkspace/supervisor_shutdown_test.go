//go:build darwin || linux

package devworkspace

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devsession"
	"github.com/omniviewdev/omniview/internal/instance"
)

func TestSupervisorRetiresFreshRefusalWithAttemptReceipt(t *testing.T) {
	t.Parallel()
	s := supervisorEdgeFixture(t)
	w := s.workspace
	attempt := NewGeneration()
	require.NoError(t, saveLaunchJSON(launchPath(w, "launch.json"), LaunchOptions{Mode: "browser", Timeout: 5 * time.Second}))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSupervisorShutdownEdgesHelper$")
	cmd.Env = append(os.Environ(), "OMNIVIEW_LAUNCH_ATTEMPT="+attempt, "OMNIVIEW_SHUTDOWN_EDGE_HELPER=1",
		"OMNIVIEW_SHUTDOWN_EDGE_ROOT="+s.manager.Root, "OMNIVIEW_SHUTDOWN_EDGE_HOME="+s.manager.options.Home,
		"OMNIVIEW_SHUTDOWN_EDGE_WORKSPACE="+w.Manifest.WorkspaceID)
	detachSupervisor(cmd)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", out)
	failure, err := readSupervisorFailure(w, attempt)
	require.NoError(t, err)
	require.NotNil(t, failure.LastError)
	require.NotEmpty(t, failure.FailedStage)
	require.Positive(t, failure.LastError.Exit)
	var terminal Status
	require.NoError(t, readLaunchJSON(launchPath(w, "launch-status.json"), &terminal))
	require.Equal(t, "stopped", terminal.Phase)
	require.Equal(t, failure.Generation, terminal.Generation)
	require.Equal(t, failure.LastError.Code, terminal.LastError.Code)
	require.NoError(t, RequireStopped(ctx, w.ResolvedWorkspace))
	_, err = readSupervisorFailure(w, NewGeneration())
	require.Equal(t, 4, devcontract.ExitCode(err))
	require.NoError(t, os.WriteFile(launchPath(w, supervisorFailureFile), []byte("{}"), 0600))
	_, err = readSupervisorFailure(w, attempt)
	require.Error(t, err)
}

func TestSupervisorStatusWriteFailureSurvivesDrain(t *testing.T) {
	t.Parallel()
	w := generatedFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &workspaceSupervisor{workspace: w, output: io.Discard, sessionContext: ctx, sessionCancel: cancel,
		status: Status{Workspace: w, Generation: NewGeneration(), Phase: "starting"}}
	path := launchPath(w, "launch-status.json")
	require.NoError(t, os.WriteFile(path, []byte("foreign"), 0600))
	s.persist()
	require.ErrorIs(t, ctx.Err(), context.Canceled)
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "foreign", string(raw))
	require.NoError(t, os.Remove(path))
	s.setPhase("stopped", nil)
	var stopped Status
	require.NoError(t, readLaunchJSON(path, &stopped))
	require.Equal(t, "stopped", stopped.Phase)
	require.Equal(t, "launch-status", stopped.FailedStage)
	require.NotNil(t, stopped.LastError)
	require.Equal(t, "generated_conflict", stopped.LastError.Code)
}

func TestSupervisorNativeQuitBridge(t *testing.T) {
	w := generatedFixture(t)
	source := filepath.Join(w.Root, "omniview")
	require.NoError(t, os.Mkdir(source, 0700))
	generation := NewGeneration()
	identity, err := devsession.CaptureProcess(os.Getpid(), devsession.ProcessOwner{
		WorkspaceID: w.Manifest.WorkspaceID, Generation: generation, Role: "host", Source: source,
	})
	require.NoError(t, err)
	host := &ownedChild{identity: identity, done: make(chan struct{})}
	s := &workspaceSupervisor{workspace: w, generation: generation, options: LaunchOptions{Mode: "native"},
		children: map[string]*ownedChild{}, hostCaptureReady: make(chan struct{}),
		status: Status{Phase: "ready", Instance: &devcontract.InstanceDescriptor{Process: identity}}}
	s.addChild("host", host)
	token, err := devsession.GenerateToken()
	require.NoError(t, err)
	path := launchPath(w, "supervisor-"+generation+".secret")
	require.NoError(t, writeLaunchSecret(path, token))
	server := httptest.NewServer(s.processHandler(token))
	defer server.Close()
	config := devsession.ProcessBridgeConfig{Endpoint: server.URL + "/v1/process", TokenFile: path,
		WorkspaceFile: w.ManifestPath, WorkspaceID: w.Manifest.WorkspaceID, Generation: generation, Host: identity}
	var quit instance.NativeQuit
	quit.Start(config)
	defer quit.Close()
	require.True(t, quit.ShouldQuit())
	require.False(t, host.nativeQuit)
	quit.PostShutdown()
	s.mu.Lock()
	confirmed := host.nativeQuit
	s.mu.Unlock()
	require.True(t, confirmed)
	require.False(t, s.sessionCanceled(), "notification must not trigger disposal before exit")

	replacement := &ownedChild{identity: identity, done: make(chan struct{})}
	replacement.identity.PID++
	s.mu.Lock()
	s.children["host"] = replacement
	s.status.Instance.Process = replacement.identity
	s.mu.Unlock()
	client, err := devsession.NewProcessBridgeClient(config)
	require.NoError(t, err)
	defer client.Close()
	require.Error(t, client.ConfirmNativeQuit(context.Background()))
	require.False(t, replacement.nativeQuit)
}

func checkNativeQuitConfirmation(t *testing.T, s *workspaceSupervisor, identity devcontract.ProcessIdentity, name, mode, phase string) {
	t.Helper()
	if name != "unexpected zero" {
		err := s.confirmNativeQuit(identity)
		if identity.Role == "host" && mode == "native" && phase == "ready" && name != "foreign descriptor" {
			require.NoError(t, err)
		} else {
			require.Error(t, err)
		}
	}
}

func TestSupervisorNativeQuitRequiresReadyCurrentDisposedHost(t *testing.T) {
	t.Parallel()
	w := generatedFixture(t)
	for _, tc := range []struct {
		name, role, mode, phase, command string
		clean                            bool
	}{
		{"native quit", "host", "native", "ready", "exit 0", true},
		{"unexpected zero", "host", "native", "ready", "exit 0", false},
		{"signal", "host", "native", "ready", "kill -TERM $$", false},
		{"native crash", "host", "native", "ready", "exit 17", false},
		{"pre-ready", "host", "native", "starting-plugins", "exit 0", false},
		{"browser", "host", "browser", "ready", "exit 0", false},
		{"frontend", "vite", "native", "ready", "exit 0", false},
		{"unresolved", "host", "native", "ready", "exit 0", false},
		{"foreign descriptor", "host", "native", "ready", "exit 0", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			generation := NewGeneration()
			cmd := exec.Command("/bin/sh", "-c", "echo private-stderr >&2; "+tc.command)
			err := cmd.Run()
			require.NotNil(t, cmd.ProcessState)
			identity := devcontract.ProcessIdentity{WorkspaceID: w.Manifest.WorkspaceID, Generation: generation, Role: tc.role, PID: cmd.Process.Pid}
			child := &ownedChild{command: cmd, identity: identity, done: make(chan struct{}), disposed: true, err: err}
			if tc.name == "unresolved" {
				child.disposalErr = errors.New("unproven")
			}
			descriptor := &devcontract.InstanceDescriptor{Process: identity}
			if tc.name == "foreign descriptor" {
				descriptor.Process.Generation = NewGeneration()
			}
			s := &workspaceSupervisor{workspace: w, generation: generation, output: io.Discard,
				options: LaunchOptions{Mode: tc.mode}, sessionContext: ctx, sessionCancel: cancel,
				children: map[string]*ownedChild{tc.role: child},
				status:   Status{Workspace: w, Generation: generation, Phase: tc.phase, Instance: descriptor}}
			checkNativeQuitConfirmation(t, s, identity, tc.name, tc.mode, tc.phase)
			close(child.done)
			require.Error(t, s.confirmNativeQuit(identity))
			s.monitorChildren(ctx)
			select {
			case <-ctx.Done():
			case <-time.After(3 * time.Second):
				t.Fatal("child exit failed to request drain")
			}
			status := s.snapshot()
			require.Equal(t, "stopping", status.Phase)
			if tc.clean {
				require.Nil(t, status.LastError)
				return
			}
			require.NotNil(t, status.LastError)
			require.Equal(t, tc.phase, status.FailedStage)
			require.Equal(t, tc.role, status.LastError.Details["role"])
			require.Contains(t, status.LastError.Message, launchPath(w, "supervisor.log"))
			require.NotContains(t, status.LastError.Message, "private-stderr")
			if tc.name == "native crash" {
				require.Contains(t, status.LastError.Message, "exit code 17")
			}
		})
	}
}

func TestNativeRemovalSeparatesChildLogsFromProgress(t *testing.T) {
	t.Parallel()
	w := generatedFixture(t)
	binary := filepath.Join(t.TempDir(), "purge")
	require.NoError(t, os.WriteFile(binary, []byte("#!/bin/sh\necho private-child-output >&2\nexit 4\n"), 0700))
	guard, err := os.Open(w.ManifestPath)
	require.NoError(t, err)
	defer guard.Close()
	var progress bytes.Buffer
	reporter := startRemovalProgress(&progress)
	err = runNativeRemovalCommand(context.Background(), w, []GuardFile{{Role: "uuid", File: guard}}, LaunchOptions{Mode: "native"}, binary, reporter)
	reporter.close()
	require.Equal(t, 4, devcontract.ExitCode(err))
	require.Contains(t, progress.String(), "WebKit")
	require.NotContains(t, progress.String(), "private-child-output")
	log, err := os.ReadFile(launchPath(w, "native-removal.log"))
	require.NoError(t, err)
	require.Contains(t, string(log), "private-child-output")
}
