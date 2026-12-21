//go:build darwin || linux

package devworkspace

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devsession"
)

func BenchmarkLaunchProgress(b *testing.B) {
	s := &workspaceSupervisor{status: Status{Phase: "starting", WaitStage: "host"}}
	b.ReportAllocs()
	for b.Loop() {
		if progress := s.launchProgress(); progress.Phase != "starting" || progress.WaitStage != "host" {
			b.Fatal("progress lost the active launch stage")
		}
	}
}

func TestLaunchProgressTracksOnlyThePublishedChild(t *testing.T) {
	t.Parallel()
	s := supervisorEdgeFixture(t)
	w := s.workspace
	owner := devsession.ProcessOwner{WorkspaceID: w.Manifest.WorkspaceID, Generation: s.generation, Role: "supervisor", Source: w.Root}
	identity, err := devsession.CaptureProcess(os.Getpid(), owner)
	require.NoError(t, err)
	token := []byte("launch-progress-test-only-local-supervisor-token")
	var connection string
	handler := supervisorHandler(owner.WorkspaceID, s.generation, token, s.execute)
	server := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, req *http.Request) {
		if connection == "" {
			connection = req.RemoteAddr
		} else if connection != req.RemoteAddr {
			t.Error("progress did not reuse the launch connection")
		}
		handler.ServeHTTP(out, req)
	}))
	defer server.Close()
	record := supervisorRecord{WorkspaceID: owner.WorkspaceID, Generation: s.generation, Process: identity, Endpoint: server.URL + "/v1/supervisor", TokenFile: launchPath(w, "supervisor-"+s.generation+".secret")}
	require.NoError(t, os.WriteFile(record.TokenFile, token, 0600))
	path := launchPath(w, "supervisor.json")
	require.NoError(t, rawSaveLaunchJSON(path, record))
	client := supervisorClient(supervisorProgressCommand, supervisorStatusClientTimeout)
	defer client.CloseIdleConnections()
	observer := launchAttempt{client: client, workspace: w, pid: identity.PID, previous: s.generation}
	ctx := context.Background()
	progress, err := observer.observe(ctx)
	require.NoError(t, err)
	require.Empty(t, progress.Generation, "the previous launch cannot satisfy a new start")
	observer.previous = ""
	s.noteLaunchWait("browser-probe")
	s.status.Checkouts = map[string]CheckoutStatus{"host": {Dirty: true}}
	s.status.Instance = &devcontract.InstanceDescriptor{Generation: s.generation}
	s.sourceMu.Lock()
	defer s.sourceMu.Unlock()
	for range 20 {
		progress, err = observer.observe(ctx)
		require.NoError(t, err)
		require.Equal(t, "browser-probe", progress.WaitStage)
		require.Equal(t, "building", progress.Phase)
		require.Nil(t, progress.Checkouts)
		require.Nil(t, progress.Instance)
	}
	record.Generation = NewGeneration()
	require.NoError(t, rawSaveLaunchJSON(path, record))
	_, err = observer.observe(ctx)
	var refusal *devcontract.Error
	require.ErrorAs(t, err, &refusal)
	require.Equal(t, "stale_target", refusal.Code)
}

func TestInterruptedProbeKeepsPreviousPredicatePrivate(t *testing.T) {
	t.Parallel()
	s := supervisorEdgeFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	attempts := 0
	err := s.waitForService(ctx, "host", &ownedChild{done: make(chan struct{})}, func(context.Context) error {
		attempts++
		if attempts == 1 {
			s.noteLaunchWait("browser-probe")
			return devcontract.Fail(3, "host_not_ready", "sensitive transport value")
		}
		s.noteLaunchWait("host-control")
		cancel()
		return context.Canceled
	})
	require.ErrorContains(t, err, "host-control")
	require.ErrorContains(t, err, "browser-probe")
	require.NotContains(t, err.Error(), "sensitive transport value")
	require.Equal(t, "browser-probe: not ready", s.launchProgress().LastProbeFailure)
}

func TestProgressRejectsTruncatedEOF(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, req *http.Request) {
		_, _ = out.Write([]byte(`{"status":{}}` + strings.Repeat(" ", 4<<20) + `{}`))
	}))
	defer server.Close()
	_, err := callSupervisor(context.Background(), supervisorRecord{Endpoint: server.URL}, nil, supervisorProgressCommand)
	var refusal *devcontract.Error
	require.ErrorAs(t, err, &refusal)
	require.Equal(t, "invalid_response", refusal.Code)
}

func TestRepeatedDownRequiresMatchingStoppedHistory(t *testing.T) {
	t.Parallel()
	s := supervisorEdgeFixture(t)
	status := s.status
	status.Phase = "stopped"
	for _, tt := range []struct{ generation, phase, want string }{
		{s.generation, "stopped", "stopped"},
		{NewGeneration(), "stopped", "crashed"},
		{s.generation, "ready", "crashed"},
	} {
		saved := Status{Workspace: s.workspace, Generation: tt.generation, Phase: tt.phase}
		require.NoError(t, rawSaveLaunchJSON(launchPath(s.workspace, "launch-status.json"), saved))
		require.Equal(t, tt.want, supervisorHistory(status).Phase)
	}
}

func TestLaunchEnvironmentUsesResolvedUIAndDropsAttempt(t *testing.T) {
	t.Parallel()
	w := Workspace{ResolvedWorkspace: devcontract.ResolvedWorkspace{Root: "/selected", Manifest: devcontract.WorkspaceManifest{WorkspaceID: NewGeneration()}}}
	for _, ui := range []string{"current", "next"} {
		env, err := workspaceEnvironment([]string{"OMNIVIEW_UI=foreign", "OMNIVIEW_LAUNCH_ATTEMPT=foreign", "omniview_kit_hmr=foreign"}, w, "generation", LaunchOptions{UI: ui})
		require.NoError(t, err)
		require.Contains(t, env, "OMNIVIEW_UI="+ui)
		require.NotContains(t, strings.Join(env, "\n"), "foreign")
	}
}
