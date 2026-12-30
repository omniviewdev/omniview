package mcprelay

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// spikeProtocolVersion pins the client to the stateful initialize handshake,
// so a session is created and keeps the server that made it.
const spikeProtocolVersion = "2025-11-25"

type spikeGeneration struct {
	server *mcp.Server
	text   string
}

func newSpikeGeneration(text string) *spikeGeneration {
	server := mcp.NewServer(
		&mcp.Implementation{Name: "spike", Version: "0"},
		&mcp.ServerOptions{Instructions: text},
	)
	mcp.AddTool(server, &mcp.Tool{Name: "ping", Description: "ping"}, spikePing)
	return &spikeGeneration{server: server, text: text}
}

func spikePing(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "pong"}}}, nil, nil
}

type spikeClient struct {
	session *mcp.ClientSession
	changed chan struct{}
}

func connectSpikeClient(t *testing.T, url string) *spikeClient {
	t.Helper()
	c := &spikeClient{changed: make(chan struct{}, 8)}
	client := mcp.NewClient(
		&mcp.Implementation{Name: "spike-client", Version: "0"},
		&mcp.ClientOptions{
			ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) {
				c.changed <- struct{}{}
			},
		},
	)
	session, err := client.Connect(
		t.Context(),
		&mcp.StreamableClientTransport{Endpoint: url},
		&mcp.ClientSessionOptions{ProtocolVersion: spikeProtocolVersion},
	)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	c.session = session
	return c
}

func (c *spikeClient) instructions() string {
	return c.session.InitializeResult().Instructions
}

// waitChanged blocks until a tools/list_changed arrives. It ends with the
// test context, never a timer.
func (c *spikeClient) waitChanged(t *testing.T, who string) {
	t.Helper()
	select {
	case <-c.changed:
	case <-t.Context().Done():
		t.Fatalf("%s: no tools/list_changed before the test ended", who)
	}
}

// discoverInstructions sends a stateless server/discover request (SEP-2575,
// protocol 2026-07-28) with no session and returns its instructions.
func discoverInstructions(t *testing.T, client *http.Client, url string) string {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "server/discover",
		"params": map[string]any{
			"_meta": map[string]any{
				"io.modelcontextprotocol/protocolVersion":    "2026-07-28",
				"io.modelcontextprotocol/clientInfo":         map[string]any{"name": "spike-discover", "version": "0"},
				"io.modelcontextprotocol/clientCapabilities": map[string]any{},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2026-07-28")
	req.Header.Set("Mcp-Method", "server/discover")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("discover status %d: %s", resp.StatusCode, raw)
	}
	payload := raw
	if i := bytes.Index(raw, []byte("data: ")); i >= 0 {
		payload = raw[i+len("data: "):]
		if j := bytes.IndexByte(payload, '\n'); j >= 0 {
			payload = payload[:j]
		}
	}
	var rpc struct {
		Result *struct {
			Instructions string `json:"instructions"`
		} `json:"result"`
		Error json.RawMessage `json:"error"`
	}
	if err = json.Unmarshal(payload, &rpc); err != nil {
		t.Fatalf("discover response %q: %v", raw, err)
	}
	if rpc.Result == nil {
		t.Fatalf("discover returned no result: %s", raw)
	}
	return rpc.Result.Instructions
}

// TestGenerationsSpike proves the seam the server generations rely on: two
// servers behind one streamable handler with a swappable getServer. It builds
// its own servers and changes no production code.
func TestGenerationsSpike(t *testing.T) {
	const text1, text2 = "instructions one", "instructions two"
	first := newSpikeGeneration(text1)
	second := newSpikeGeneration(text2)

	var newest atomic.Pointer[spikeGeneration]
	newest.Store(first)
	handler := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return newest.Load().server }, nil)
	httpServer := httptest.NewServer(handler)
	t.Cleanup(httpServer.Close)

	a := connectSpikeClient(t, httpServer.URL)
	if got := a.instructions(); got != text1 {
		t.Fatalf("session A instructions before the swap = %q, want %q", got, text1)
	}

	newest.Store(second)

	// A keeps its text after the swap, in a fresh read of its own state.
	if got := a.instructions(); got != text1 {
		t.Errorf("session A instructions after the swap = %q, want %q", got, text1)
	}

	b := connectSpikeClient(t, httpServer.URL)
	if got := b.instructions(); got != text2 {
		t.Errorf("session B instructions = %q, want %q", got, text2)
	}

	// A tool added to both servers reaches both clients.
	for _, g := range []*spikeGeneration{first, second} {
		mcp.AddTool(g.server, &mcp.Tool{Name: "extra", Description: "extra"}, spikePing)
	}
	a.waitChanged(t, "session A")
	b.waitChanged(t, "session B")

	// A new stateless discover request gets the newest text.
	if got := discoverInstructions(t, http.DefaultClient, httpServer.URL); got != text2 {
		t.Errorf("discover instructions = %q, want %q", got, text2)
	}

	// A can still call a tool, and sees both tools, on its own server.
	res, err := a.session.CallTool(t.Context(), &mcp.CallToolParams{Name: "extra"})
	if err != nil {
		t.Fatalf("session A call: %v", err)
	}
	if len(res.Content) != 1 {
		t.Fatalf("session A call result = %+v, want one block", res.Content)
	}
	if text, ok := res.Content[0].(*mcp.TextContent); !ok || !strings.Contains(text.Text, "pong") {
		t.Errorf("session A call result = %+v, want pong", res.Content)
	}
}
