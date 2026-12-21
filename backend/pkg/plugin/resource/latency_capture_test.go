//go:build latencycapture

package resource

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	goplugin "github.com/hashicorp/go-plugin"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"

	"github.com/omniviewdev/omniview/internal/telemetry"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/store"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	resourceplugin "github.com/omniviewdev/plugin-sdk/pkg/resource/v2/plugin"
	"github.com/omniviewdev/plugin-sdk/pkg/sdk"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

const captureID = "kubernetes"

// TestKubernetesLatencyCapture runs alone: the host service owns global OTel.
// Supply absolute paths in OV_CAPTURE_PLUGIN and OV_CAPTURE_DIR (a fresh directory).
func TestKubernetesLatencyCapture(t *testing.T) {
	binary, out := os.Getenv("OV_CAPTURE_PLUGIN"), os.Getenv("OV_CAPTURE_DIR")
	if testing.Short() || binary == "" || out == "" {
		t.Skip("requires an isolated capture directory and a Kubernetes plugin executable")
	}
	require.True(t, filepath.IsAbs(binary) && filepath.IsAbs(out))
	require.NoError(t, os.Mkdir(out, 0700))
	if proxy := os.Getenv("OV_CAPTURE_KIND_PROXY"); proxy != "" {
		host, port, err := net.SplitHostPort(proxy)
		require.NoError(t, err)
		require.Equal(t, "127.0.0.1", host)
		n, err := strconv.ParseUint(port, 10, 16)
		require.NoError(t, err)
		require.Positive(t, n)
		runCapture(t, binary, out, "http://"+proxy, nil, nil)
		return
	}
	var delay, requests atomic.Int64
	const groups = `{"kind":"APIGroupList","apiVersion":"v1","groups":[]}`
	body := []byte(groups + strings.Repeat(" ", (32<<10)-len(groups)))
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/apis":
			requests.Add(1)
			time.Sleep(time.Duration(delay.Load()))
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			_, _ = w.Write(body)
		case "/api":
			fmt.Fprint(w, `{"kind":"APIVersions","apiVersion":"v1","versions":["v1"]}`)
		case "/api/v1":
			fmt.Fprint(w, `{"kind":"APIResourceList","apiVersion":"v1","groupVersion":"v1","resources":[{"name":"pods","kind":"Pod","namespaced":true,"verbs":["get","list"]}]}`)
		case "/api/v1/namespaces/kube-system":
			fmt.Fprint(w, `{"kind":"Namespace","apiVersion":"v1","metadata":{"name":"kube-system","uid":"local"}}`)
		case "/version":
			fmt.Fprint(w, `{"major":"1","minor":"32","gitVersion":"v1.32.0"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()
	runCapture(t, binary, out, api.URL, &delay, &requests)
}

func runCapture(t *testing.T, binary, out, server string, delay, requests *atomic.Int64) {
	t.Helper()
	ctx := context.Background()
	dir := filepath.Join(out, "telemetry")
	var svc *telemetry.Service
	normal := os.Getenv("OV_CAPTURE_SAMPLING") == "default"
	if normal {
		svc = telemetry.New(telemetry.Config{UserLevel: privacy.LevelLocal}, "capture", "", "", true, t.TempDir())
		svc.SetHubDir(dir)
	} else {
		require.Empty(t, os.Getenv("OV_CAPTURE_SAMPLING"), "use default or leave sampling unset for full retention")
		svc = telemetry.NewLatencyCapture(dir, t.TempDir())
	}
	require.NoError(t, svc.Init(ctx))
	defer func() { require.NoError(t, svc.Shutdown(ctx)) }()
	require.NotNil(t, svc.Hub())
	receiver, err := svc.StartPluginReceiver(captureID)
	require.NoError(t, err)
	defer receiver.Close()
	provider, client := captureChild(t, binary, server, receiver)
	defer client.Kill()
	processes := []telemetry.PluginProcess{{PluginID: captureID, PID: client.ReattachConfig().Pid}}
	sampler, err := telemetry.NewProcSampler(telemetry.ProcSamplerOptions{
		Meter: otel.GetMeterProvider(), Interval: 250 * time.Millisecond,
		Plugins: func() []telemetry.PluginProcess {
			return processes
		},
	})
	require.NoError(t, err)
	sampler.SetLevel(privacy.LevelLocal)
	defer sampler.Close()
	ctrl, _ := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, captureID, provider)
	var timers healthTimers
	ctrl.health.after = timers.after
	conns, err := ctrl.LoadConnections(testInvocationContext(), captureID)
	require.NoError(t, err)
	require.Len(t, conns, 1)
	id := conns[0].ID
	status, err := ctrl.StartConnection(testInvocationContext(), captureID, id)
	require.NoError(t, err)
	require.Equal(t, types.ConnectionStatusConnected, status.Status, status.Details)
	defer func() {
		_, err := ctrl.StopConnection(testInvocationContext(), captureID, id)
		require.NoError(t, err)
	}()
	// Accelerate only the periodic timer. The callbacks, RPCs and timestamps are real.
	round := func() {
		timers.fire(t)
		checked, err := ctrl.CheckConnection(testInvocationContext(), captureID, id)
		require.NoError(t, err)
		require.Equal(t, types.ConnectionStatusConnected, checked.Status, checked.Details)
		states, err := ctrl.GetAllConnectionStates(testInvocationContext())
		require.NoError(t, err)
		require.Len(t, states[captureID], 1)
		require.Equal(t, types.ConnectionStatusConnected, states[captureID][0].Readiness)
	}
	round()
	const rounds, cadence = 24, 500 * time.Millisecond
	type window struct {
		Start time.Time `json:"start"`
		End   time.Time `json:"end"`
	}
	windows := make(map[string]window)
	metrics := otel.GetMeterProvider().(*sdkmetric.MeterProvider)
	phases := []string{"baseline", "slow", "recovery", "repeat"}
	if delay == nil {
		// No injected faults or fabricated recovery labels against a real API.
		phases = []string{"kind-1", "kind-2", "kind-3", "kind-4"}
	}
	for _, phase := range phases {
		var before int64
		if delay != nil {
			before = requests.Load()
			delay.Store(0)
			if phase == "slow" {
				delay.Store(int64(120 * time.Millisecond))
			}
		}
		start := time.Now().UTC().Truncate(time.Second).Add(time.Second)
		end := start.Add(rounds * cadence)
		time.Sleep(time.Until(start))
		require.NoError(t, metrics.ForceFlush(ctx))
		for i := range rounds {
			time.Sleep(time.Until(start.Add(time.Duration(i) * cadence)))
			round()
			if i%2 == 1 {
				require.NoError(t, metrics.ForceFlush(ctx))
			}
		}
		if requests != nil {
			require.Equal(t, int64(2*rounds), requests.Load()-before)
		}
		require.True(t, time.Now().Before(end), "missed fixed-rate capture window")
		windows[phase] = window{start, end}
		t.Log(phase, start, end)
		time.Sleep(time.Until(end))
	}
	// The SDK batches up to 30 seconds. Await the final real export, not a fixed grace period.
	since, want := windows[phases[len(phases)-1]].Start, 2*rounds
	if normal {
		// The 12-second repeat spans a full token refill. Require one actual
		// sampled chain, not an unsampled child that never left the SDK.
		want = 1
	}
	require.Eventually(t, func() bool {
		if err := svc.Hub().Flush(ctx); err != nil {
			return false
		}
		spans, err := svc.Hub().Store().Spans(ctx, store.SpanQuery{Name: "kubernetes.connection.check", Since: since, Limit: want})
		return err == nil && len(spans) == want
	}, 35*time.Second, time.Second)
	data, err := json.MarshalIndent(windows, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(out, "windows.json"), data, 0600))
}

func captureChild(t *testing.T, binary, server string, receiver *telemetry.PluginReceiver) (resource.Provider, *goplugin.Client) {
	t.Helper()
	root := t.TempDir()
	pluginDir := filepath.Join(root, "plugins", captureID)
	require.NoError(t, os.MkdirAll(pluginDir, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(pluginDir, "plugin.yaml"), []byte("id: kubernetes\nversion: 0.0.0\n"), 0600))
	require.NoError(t, os.Mkdir(filepath.Join(root, ".kube"), 0700))
	kubeconfig := fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: local
  cluster: {server: %q}
contexts:
- name: local
  context: {cluster: local, user: local}
current-context: local
users:
- name: local
  user: {}
`, server)
	require.NoError(t, os.WriteFile(filepath.Join(root, ".kube", "config"), []byte(kubeconfig), 0600))
	sockets, err := os.MkdirTemp("/tmp", "ov-latency-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(sockets) })
	meta := config.PluginMeta{ID: captureID}
	cmd := exec.Command(binary)
	cmd.Dir = root
	cmd.Env = []string{
		"HOME=" + root, "TMPDIR=" + sockets, "OMNIVIEW_STATE_DIR=" + root, "OMNIVIEW_PLUGIN_ID=" + captureID,
		"GOWORK=off", "GOMAXPROCS=3", "GOPROXY=off", "OMNIVIEW_TELEMETRY_ENABLED=true", "OMNIVIEW_TELEMETRY_PROTOCOL=2",
		"OMNIVIEW_TELEMETRY_LEVEL=local", "OMNIVIEW_TELEMETRY_OTLP_ENDPOINT=" + receiver.TracesEndpoint,
		"OMNIVIEW_TELEMETRY_AUTH_HEADER=Authorization", "OMNIVIEW_TELEMETRY_AUTH_VALUE=" + receiver.Token,
	}
	client := goplugin.NewClient(&goplugin.ClientConfig{
		HandshakeConfig: meta.GenerateHandshakeConfig(), SkipHostEnv: true, Cmd: cmd,
		VersionedPlugins: map[int]goplugin.PluginSet{1: {"resource": &resourceplugin.GRPCPlugin{}}},
		AllowedProtocols: []goplugin.Protocol{goplugin.ProtocolGRPC}, StartTimeout: 15 * time.Second,
		GRPCDialOptions: sdk.GRPCDialOptions(), AutoMTLS: true, GRPCBrokerMultiplex: true,
	})
	t.Cleanup(client.Kill)
	rpc, err := client.Client()
	require.NoError(t, err)
	provider, err := rpc.Dispense("resource")
	require.NoError(t, err)
	return provider.(resource.Provider), client
}
