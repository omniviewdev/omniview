//go:build darwin && fieldproof

// Run after OMNIVIEW_UI=next pnpm build with GOWORK=off GOTOOLCHAIN=local
// go test -tags fieldproof -count=1 -timeout=5m ./scripts/ui-next-telemetry/native.
package native

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	colmetricpb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	"google.golang.org/protobuf/proto"

	"github.com/omniviewdev/omniview/internal/settings/store"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/identity"
)

// TestInstalledFieldDelivery launches the desktop, not a server or a Vite page.
// Use a private bundle identifier, HOME, state directory and loopback receiver.
func TestInstalledFieldDelivery(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: builds and launches the native UI Next desktop")
	}
	root, err := filepath.Abs("../../..")
	require.NoError(t, err)
	html, err := os.ReadFile(filepath.Join(root, "dist/index.html"))
	require.NoError(t, err)
	require.Contains(t, string(html), "<title>Omniview</title>", "build UI Next first")
	require.Contains(t, string(html), "data-ov-boot-pending", "build UI Next first")
	var calls, registrations atomic.Int32
	var session, interactive, channel, binding, durations atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		t.Logf("gateway %s", r.URL.Path)
		if r.URL.Path == "/v1/register" {
			registrations.Add(1)
			var req map[string]string
			if json.NewDecoder(r.Body).Decode(&req) != nil || req["install_id"] == "" {
				w.WriteHeader(400)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"install_id": req["install_id"], "token": "isolated", "expires_at": time.Now().Add(30 * 24 * time.Hour), "refresh_after": time.Now().Add(15 * 24 * time.Hour)})
			return
		}
		if r.Header.Get("Authorization") != "Bearer isolated" {
			w.WriteHeader(401)
			return
		}
		if r.URL.Path != "/v1/otlp/metrics" {
			return
		}
		z, err := gzip.NewReader(r.Body)
		if err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		defer z.Close()
		data, err := io.ReadAll(z)
		if err != nil {
			t.Error(err)
			return
		}
		var req colmetricpb.ExportMetricsServiceRequest
		if err = proto.Unmarshal(data, &req); err != nil {
			t.Error(err)
			return
		}
		for _, rs := range req.ResourceMetrics {
			field := false
			for _, a := range rs.Resource.Attributes {
				if a.Key == "omniview.channel" && a.Value.GetStringValue() == "feature-ui-next" {
					channel.Store(true)
					field = true
				}
			}
			for _, sm := range rs.ScopeMetrics {
				for _, m := range sm.Metrics {
					switch m.Name {
					case "omniview.binding.duration":
						for _, point := range m.GetHistogram().GetDataPoints() {
							if field && point.Count > 0 && len(point.ExplicitBounds) > 0 {
								binding.Store(true)
							}
						}
					case "omniview.span.duration":
						for _, point := range m.GetExponentialHistogram().GetDataPoints() {
							for _, label := range point.Attributes {
								if field && label.GetKey() == "omniview.span.operation" && label.GetValue().GetStringValue() == "binding.handle" && point.GetCount() > 0 {
									durations.Store(true)
								}
							}
						}
					case "omniview.session.count":
						session.Store(true)
					case "omniview.startup.phase.duration":
						if strings.Contains(m.String(), "ui_interactive") {
							interactive.Store(true)
						}
					}
				}
			}
		}
	}))
	defer srv.Close()
	home := t.TempDir()
	state := filepath.Join(home, ".omniview-feature-ui-next")
	contents := filepath.Join(home, "Applications", "Omniview.app", "Contents")
	bin := filepath.Join(contents, "MacOS", "Omniview")
	require.NoError(t, os.MkdirAll(filepath.Dir(bin), 0700))
	plist, err := os.ReadFile(filepath.Join(root, "build/darwin/Info.plist"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(strings.Replace(string(plist), "dev.omniview.app", "dev.omniview.fieldproof", 1)), 0600))
	flags := "-X main.fieldGateway=" + srv.URL + " -X github.com/omniviewdev/omniview/internal/instance.buildChannel=feature-ui-next -X github.com/omniviewdev/omniview/internal/version.Development=true -X github.com/omniviewdev/omniview/internal/version.Version=0.21.3-feature-ui-next.176.1"
	// Wails keys single-instance activation by channel, not HOME or bundle ID.
	// Use a private activation namespace so no running user's window receives it.
	entry := filepath.Join(root, "main.go")
	src, err := os.ReadFile(entry)
	require.NoError(t, err)
	const activation = `"com.omniview." + profile.Descriptor.Channel`
	require.Equal(t, 1, strings.Count(string(src), activation))
	isolated := filepath.Join(home, "main.go")
	proof := strings.Replace(string(src), activation, `"dev.omniview.fieldproof." + profile.Descriptor.Channel`, 1)
	// Keep the first opted-in window alive through the page's five-second batch interval.
	const quit = `diagnostics.QuitIfStartupExit()`
	require.Equal(t, 1, strings.Count(proof, quit))
	proof = strings.Replace(proof, quit, `if os.Getenv("FIELD_PROOF_PAGE") == "1" { time.Sleep(6*time.Second) }; `+quit, 1)
	require.NoError(t, os.WriteFile(isolated, []byte(proof), 0600))
	overlay := filepath.Join(home, "overlay.json")
	mapping, err := json.Marshal(map[string]map[string]string{"Replace": {entry: isolated}})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(overlay, mapping, 0600))
	build := exec.CommandContext(t.Context(), "go", "build", "-overlay", overlay, "-tags", "production,ui_next", "-ldflags", flags, "-o", bin, ".")
	build.Dir = root
	out, err := build.CombinedOutput()
	require.NoError(t, err, "%s", out)
	launch := func(expected string) {
		ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin)
		cmd.Dir = home
		cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin:/usr/sbin:/sbin", "TMPDIR=" + home, "OMNIVIEW_STATE_DIR=" + state, "OMNIVIEW_STARTUP_EXIT=1", "NATIVE_NEXT_LAUNCH_CHANNEL=feature-ui-next"}
		if expected == "all" && registrations.Load() == 0 {
			cmd.Env = append(cmd.Env, "FIELD_PROOF_PAGE=1")
		}
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		for _, line := range strings.Split(string(out), "\n") {
			if strings.Contains(line, "telemetry") || strings.Contains(line, "warning:") {
				t.Log(line)
			}
		}
		files, _ := filepath.Glob(filepath.Join(state, "telemetry/spool/field/*/*"))
		t.Logf("pending batches after quit: %d", len(files))
		consent, err := identity.Peek(filepath.Join(state, "telemetry"))
		require.NoError(t, err)
		require.Equal(t, expected, string(consent.Level))
		require.FileExists(t, filepath.Join(state, "settings.db"))
	}
	launch("local")
	require.Zero(t, calls.Load(), "fresh install must remain local")
	save := func(level string) {
		db, err := store.Open(filepath.Join(state, "settings.db"))
		require.NoError(t, err)
		require.NoError(t, db.SaveCategory("telemetry", map[string]any{"level": level}))
		require.NoError(t, db.Close())
	}
	save("all")
	launch("all")
	require.DirExists(t, filepath.Join(state, "telemetry/spool/field/all"))
	launch("all")
	require.Positive(t, calls.Load(), "no traffic after opt-in")
	require.True(t, session.Load(), "no session count")
	require.True(t, durations.Load(), "no host dispatch histogram")
	require.True(t, interactive.Load(), "no UI Next interactive startup phase")
	require.True(t, channel.Load(), "no channel label")
	require.True(t, binding.Load(), "no frontend binding histogram on the hosted channel")
	require.Equal(t, int32(1), registrations.Load(), "restart must reuse registration")
	save("local")
	before := calls.Load()
	launch("local")
	require.Equal(t, before, calls.Load())
	require.NoDirExists(t, filepath.Join(state, "telemetry/spool/field"))
}
