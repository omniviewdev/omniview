package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/diagnostics"
)

func TestDiagnosticsDeleteCapture(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", root)
	state := filepath.Join(root, "state")
	dir := filepath.Join(state, "diagnostics", "captures")
	service, err := diagnostics.New(diagnostics.Options{Directory: dir, Identity: diagnostics.Identity{InstanceID: "stable"}})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	options := diagnostics.HTTPOptions{RuntimeDirectory: filepath.Join(state, "runtime"), StateRoot: state}
	server, err := diagnostics.StartHTTP(context.Background(), service, options)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	c, err := service.StartCapture(diagnostics.CaptureRequest{Name: "retain", DurationSeconds: 30})
	if err != nil {
		t.Fatal(err)
	}
	remove := func(id string, want int) {
		t.Helper()
		var out, stderr strings.Builder
		code := run([]string{"diagnostics", "delete", id, "--channel", "stable", "--state-root", state, "--json"}, &out, &stderr)
		if code != want || !json.Valid([]byte(out.String())) || strings.Contains(out.String()+stderr.String(), "private-value") {
			t.Fatalf("exit %d, want %d: %s %s", code, want, out.String(), stderr.String())
		}
		if want == 0 && !strings.Contains(out.String(), `"removed":true`) {
			t.Fatalf("missing confirmation: %s", out.String())
		}
	}
	remove("../private-value", 2)
	remove(c.ID+"?remove=0", 2)
	remove(c.ID, 4)
	if current, checkErr := service.GetCapture(c.ID); checkErr != nil || current.Status != "running" {
		t.Fatalf("delete canceled running job: %s %v", current.Status, checkErr)
	}
	if _, checkErr := service.CancelCapture(c.ID); checkErr != nil {
		t.Fatal(checkErr)
	}
	path := filepath.Join(dir, c.ID+".json")
	if _, checkErr := os.Stat(path); checkErr != nil {
		t.Fatal(checkErr)
	}
	remove(c.ID, 0)
	if _, checkErr := os.Stat(path); !errors.Is(checkErr, os.ErrNotExist) {
		t.Fatalf("capture file not removed: %v", checkErr)
	}
	remove(c.ID, 3)
}

func TestCaptureTerminalFailureReportsEndpoints(t *testing.T) {
	c := diagnostics.Capture{ID: "capture", Status: "incomplete"}
	c.Coverage.Endpoints.Added = diagnostics.EndpointIssue{Metric: "requests", Count: 4}
	result, err := waitDiagnosticsCapture(context.Background(), nil, c, time.Second)
	failure, ok := result.(captureWaitFailure)
	if err == nil || !ok || failure.Endpoints != c.Coverage.Endpoints {
		t.Fatalf("missing endpoint breakdown: %+v %v", result, err)
	}
}

func TestDiagnosticsCommandErrorExitCodes(t *testing.T) {
	for _, test := range []struct {
		err  error
		exit int
	}{
		{errors.New("diagnostics target unreachable"), 3},
		{errors.New("capture not found"), 3},
		{errors.New("diagnostics target generation is stale"), 4},
		{errors.New("capture conflicts with existing state"), 4},
		{errors.New("diagnostics authentication rejected"), 6},
		{context.Canceled, 7},
		{context.DeadlineExceeded, 7},
		{errors.New("invalid capture name, duration, workload, or identifier"), 2},
		{errors.New("capture storage failed; check profile permissions and disk space"), 5},
	} {
		if got := devcontract.ExitCode(diagnosticsCommandError(test.err)); got != test.exit {
			t.Errorf("%s: exit %d, want %d", test.err, got, test.exit)
		}
	}
	typed := devcontract.Fail(exitUsage, "invalid_target", "safe selected target error")
	if got := diagnosticsCommandError(typed); got != typed {
		t.Fatal("typed selection error replaced")
	}
}

func TestCaptureTerminalStatesFailHonestly(t *testing.T) {
	for _, test := range []struct {
		status string
		exit   int
	}{{"complete", 0}, {"error", 5}, {"incomplete", 4}, {"interrupted", 4}, {"reset", 4}, {"canceled", 7}, {"unknown", 5}} {
		result, err := waitDiagnosticsCapture(context.Background(), nil, diagnostics.Capture{ID: "persisted-id", Status: test.status}, time.Second)
		if test.exit == 0 {
			if err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err == nil || devcontract.ExitCode(diagnosticsCommandError(err)) != test.exit {
			t.Fatalf("%s: %v", test.status, err)
		}
		details, ok := result.(captureWaitFailure)
		if !ok || details.CaptureID != "persisted-id" || details.Status != test.status {
			t.Fatalf("missing capture details: %#v", result)
		}
	}
}

func TestCapturePollingFailurePreservesPrimaryExit(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: dev CLI over real workspaces and child processes")
	}
	for _, test := range []struct {
		status int
		exit   int
	}{{0, 3}, {401, 6}, {409, 4}, {404, 3}} {
		name := http.StatusText(test.status)
		if test.status == 0 {
			name = "unreachable"
		}
		t.Run(name, func(t *testing.T) {
			var deleted atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodDelete {
					deleted.Store(true)
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				if test.status == 0 {
					connection, _, err := w.(http.Hijacker).Hijack()
					if err == nil {
						connection.Close()
					}
					return
				}
				w.WriteHeader(test.status)
			}))
			defer server.Close()
			client, err := diagnostics.NewClient(diagnostics.EndpointIdentity{Endpoint: server.URL, Generation: "test"}, []byte(strings.Repeat("x", 43)))
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			result, err := waitDiagnosticsCapture(context.Background(), client, diagnostics.Capture{ID: "persisted-id", Status: "running"}, time.Second)
			if err == nil || devcontract.ExitCode(diagnosticsCommandError(err)) != test.exit {
				t.Fatalf("primary poll failure lost: %v", err)
			}
			details := result.(captureWaitFailure)
			if !deleted.Load() || details.Cancellation == nil || details.Cancellation.Confirmed || details.Cancellation.ErrorCode == "" {
				t.Fatalf("cancellation outcome missing: %#v", details)
			}
			if details.CaptureID != "persisted-id" {
				t.Fatal("capture ID lost")
			}
		})
	}
}

func TestCanceledWaitCancelsRealPersistedCapture(t *testing.T) {
	root := t.TempDir()
	service, err := diagnostics.New(diagnostics.Options{Directory: filepath.Join(root, "captures"), Identity: diagnostics.Identity{InstanceID: "test"}})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	options := diagnostics.HTTPOptions{RuntimeDirectory: filepath.Join(root, "runtime"), StateRoot: filepath.Join(root, "state")}
	server, err := diagnostics.StartHTTP(context.Background(), service, options)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client, err := diagnostics.DiscoverClient(context.Background(), options)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	var capture diagnostics.Capture
	if err := client.Request(context.Background(), http.MethodPost, "/diagnostics/v1/captures", diagnostics.CaptureRequest{Name: "cancel-test", DurationSeconds: 30}, &capture); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result, err := waitDiagnosticsCapture(ctx, client, capture, 30*time.Second)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("lost cancellation: %v", err)
	}
	details := result.(captureWaitFailure)
	if details.Cancellation == nil || !details.Cancellation.Confirmed {
		t.Fatalf("cleanup not confirmed: %#v", details)
	}
	persisted, err := service.GetCapture(capture.ID)
	if err != nil || persisted.Status != "canceled" {
		t.Fatalf("server capture still active: %#v %v", persisted, err)
	}
	data, err := json.Marshal(details)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), capture.ID) {
		t.Fatal("missing safe capture ID")
	}
}
