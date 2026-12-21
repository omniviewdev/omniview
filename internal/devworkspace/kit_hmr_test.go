package devworkspace

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devsession"
)

func TestKitHMRRequiresHeldOriginalListener(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: dev workspace, Git checkouts and live Vite protocol probes")
	}
	t.Parallel()
	_, s, _, _ := feedbackWatchFixture(t, graphFixtureOptions{NoUI: true})
	s.options.Mode, s.options.UI = "browser", "next"
	require.False(t, s.kitHMREnabled(), "selected plugins must still restart")
	s.workspace.Manifest.Plugins = nil
	require.False(t, s.kitHMREnabled(), "extra plugin checkout")
	s.workspace.Manifest.Repositories = s.workspace.Manifest.Repositories[:2]
	require.True(t, s.kitHMREnabled())
	for _, opt := range []LaunchOptions{
		{Mode: "native", UI: "next", LiveFrontend: true, Watch: true},
		{Mode: "browser", UI: "current", LiveFrontend: true, Watch: true},
		{Mode: "browser", UI: "next", Watch: true},
		{Mode: "browser", UI: "next", LiveFrontend: true},
	} {
		other := workspaceSupervisor{options: opt, workspace: s.workspace}
		require.False(t, other.kitHMREnabled())
	}
	var requests, probes atomic.Int32
	var reply atomic.Value
	reply.Store("prepared")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/__omniview_kit_prepare":
			requests.Add(1)
			if r.Method != http.MethodGet || r.RequestURI != r.URL.Path || r.ContentLength != 0 || r.Header.Get("Authorization") != "" {
				t.Error("preparation must be a bare GET")
			}
			switch reply.Load() {
			case "redirect":
				http.Redirect(w, r, "/redirected", http.StatusTemporaryRedirect)
				return
			case "missing":
				w.WriteHeader(http.StatusNoContent)
				return
			case "html":
				w.Header().Set("X-Omniview-Kit-Prepared", "1")
				w.WriteHeader(http.StatusOK)
				return
			}
			w.Header().Set("X-Omniview-Kit-Prepared", "1")
			w.WriteHeader(http.StatusNoContent)
		case "/@vite/client":
			probes.Add(1)
			_, _ = io.WriteString(w, "const socketProtocol = null || ''; const hmrPort = null; const socketHost = `${null || importMetaUrl.hostname}:${hmrPort || importMetaUrl.port}${\"/hmr\"}`; const wsToken = \"fixture\";")
		case "/hmr":
			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"vite-hmr"}})
			if err != nil {
				t.Error(err)
				return
			}
			defer func() { _ = conn.CloseNow() }()
			frame := `{"type":"connected"}`
			if reply.Load() == "not-ready" {
				frame = `{"type":"error"}`
			}
			_ = conn.Write(r.Context(), websocket.MessageText, []byte(frame))
			_, _, _ = conn.Read(r.Context())
		default:
			t.Errorf("unexpected request to %s", r.URL.Path)
		}
	}))
	defer server.Close()
	addr, ok := server.Listener.Addr().(*net.TCPAddr)
	require.True(t, ok)
	port := addr.Port
	s.hostFrontendPort = port
	s.leases = map[string]devsession.Lease{"vite": {Generation: s.generation, Port: port}}
	vite := &ownedChild{identity: devcontract.ProcessIdentity{Role: "vite", Generation: s.generation}}
	host := &ownedChild{identity: devcontract.ProcessIdentity{Role: "host", Generation: s.generation}}
	s.children = map[string]*ownedChild{"vite": vite, "host": host}
	defer func() { s.children, s.leases = nil, nil }()
	s.status.Phase = "ready"
	s.status.Instance = &devcontract.InstanceDescriptor{Process: host.identity}
	s.status.Services = map[string]ServiceStatus{"vite": {
		Process: vite.identity, Ready: true, URL: server.URL, HMR: strings.Replace(server.URL, "http:", "ws:", 1) + "/hmr",
	}}
	change := WatchChange{RestartHostVite: true}
	require.NoError(t, s.beginFeedback(t.Context(), change))
	for _, mode := range []string{"redirect", "missing", "html", "not-ready", "prepared"} {
		reply.Store(mode)
		require.Equal(t, mode == "prepared", s.prepareKitHMR(t.Context()), mode)
		assertFeedbackHeld(t, s, true, mode)
	}
	require.EqualValues(t, 2, probes.Load())
	s.children["vite"] = &ownedChild{identity: vite.identity}
	require.False(t, s.prepareKitHMR(t.Context()))
	s.children["vite"] = vite
	s.hostReplacementPending = true
	require.False(t, s.prepareKitHMR(t.Context()))
	s.hostReplacementPending = false
	require.NoError(t, s.beginFeedback(t.Context(), change), "retry an unfinished transaction")
	require.False(t, s.prepareKitHMR(t.Context()))
	require.EqualValues(t, 5, requests.Load())
	assertFeedbackHeld(t, s, true, "retry")
}
