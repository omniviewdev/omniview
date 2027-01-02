package desktop_test

import (
	"context"
	"encoding/json"
	"net"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	signalsplugin "github.com/omniviewdev/plugin-sdk/pkg/signals/plugin"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/signalstest/minimal"
)

// ofTheConnection is the SDK's smallest provider, with its live lines claimed for the connection itself, which needs no reference.
type ofTheConnection struct{ *minimal.Provider }

func (p ofTheConnection) Describe(_ context.Context, request signals.DescribeRequest) (signals.Catalog, error) {
	return signals.Catalog{Epoch: "1", Descriptors: []signals.Descriptor{{
		ID: minimal.Logs, Kind: signals.KindLogs, Display: "Lines", Applies: signals.Applies{Connection: true}, Stream: true,
		Source: signals.Source{PluginID: minimal.PluginID, ConnectionID: request.Connection, Native: true},
	}}}, nil
}

// wire is the host's service over a plugin that is served on a real gRPC connection in the process. Its tests wait for payloads, never for a time.
type wire struct {
	lines   *minimal.LineSource
	server  *grpc.Server
	service *desktop.Service
	window  context.Context //nolint:containedctx // The context of the window's calls.
	sent    chan string
}

func newWire(t *testing.T) wire {
	t.Helper()
	provider := minimal.New()
	listener := bufconn.Listen(1 << 16)
	server := grpc.NewServer()
	signalsplugin.RegisterServer(server, ofTheConnection{provider})
	var serving sync.WaitGroup
	serving.Go(func() { _ = server.Serve(listener) })
	connection, err := grpc.NewClient("passthrough:///signals",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	client := signalsplugin.NewClient(connection)
	h, err := hub.New(hub.Config{Providers: hubtest.Providers{minimal.PluginID: client}, Policy: hubtest.Policy(nil)})
	require.NoError(t, err)
	windows := accesstest.NewWindows()
	w := wire{lines: provider.Lines, server: server, service: nil, window: windows.Authenticate(t.Context()), sent: make(chan string, 64)}
	w.service, err = desktop.New(desktop.Config{
		Hub: h, Windows: windows,
		Admit: func(
			ctx context.Context, _, _ string, _ resourcev2.AccessRoute, _ resourcev2.ResourceReference,
		) (context.Context, error) {
			return ctx, nil
		},
		Batch:   func(ctx context.Context) (context.Context, func()) { return ctx, func() {} },
		Current: func(context.Context) error { return nil },
		Emit:    func(_, payload string) { w.sent <- payload },
		Retired: func(func(*invocation.Scope)) {},
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		assert.NoError(t, w.service.ServiceShutdown())
		h.Close()
		assert.NoError(t, client.Close(context.Background()))
		assert.NoError(t, connection.Close())
		server.Stop()
		serving.Wait()
	})
	_, err = w.service.OpenLog(w.window,
		`{"session":"`+sessionOne+`","subject":{"pluginId":"`+minimal.PluginID+`","route":{"connection":"a"}},"signal":"`+minimal.Logs+`","follow":true}`)
	require.NoError(t, err)
	return w
}

// next is the next payload.
func (w wire) next(t *testing.T) logPayload {
	t.Helper()
	select {
	case payload := <-w.sent:
		var read logPayload
		require.NoError(t, json.Unmarshal([]byte(payload), &read))
		return read
	case <-t.Context().Done():
		t.Fatal("no payload")
		return logPayload{}
	}
}

func TestLinesOfARealPluginArriveWithTheirSourceDescribedFirst(t *testing.T) {
	w := newWire(t)

	w.lines.Feed("hello \x1b[31mred\x1b[0m token=plugin-secret")

	known := map[uint32]string{}
	for {
		sent := w.next(t)
		if sent.State != nil {
			for _, source := range sent.State.Sources {
				known[source.N] = source.ID
			}
		}
		if sent.Lines == nil {
			continue
		}
		assert.Equal(t, []string{"hello red token=plugin-secret"}, sent.Lines.Texts)
		assert.Equal(t, "main", known[sent.Lines.Sources[0]], "the source that a line names is described by then")
		return
	}
}

func TestAKilledPluginEndsTheSessionAsRestarted(t *testing.T) {
	w := newWire(t)
	w.lines.Feed("taken")
	for sent := w.next(t); sent.Lines == nil; sent = w.next(t) { //nolint:revive // Until the line came.
	}

	w.server.Stop()

	for sent := w.next(t); ; sent = w.next(t) {
		if sent.State != nil && sent.State.Status == "ended" {
			assert.Equal(t, "restarted", sent.State.Cause)
			return
		}
	}
}

// What the SDK's client and server say of a plugin that has neither half is an answer to the window, and what it is told to do is refused.
func TestARealPluginWithoutDataSourcesSaysSo(t *testing.T) {
	w := newWire(t)
	of := `{"pluginId":"` + minimal.PluginID + `","connection":"a"`

	form, err := w.service.Settings(w.window, of+`}`)
	require.NoError(t, err)
	assert.False(t, form.TakesSources)
	found, err := w.service.FoundSources(w.window, of+`}`)
	require.NoError(t, err)
	assert.False(t, found.Served)

	_, err = w.service.ListDatasources(w.window, of+`}`)
	code, _ := problem(t, err)
	assert.Equal(t, "UNSUPPORTED", code)
}
