// Package grafana evaluates PromQL recipes against the Grafana and Prometheus-compatible servers that a person saved.
package grafana

import (
	"context"
	"errors"
	"net"
	"os"
	"sync/atomic"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	grpcstatus "google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	signalsplugin "github.com/omniviewdev/plugin-sdk/pkg/signals/plugin"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

const (
	// ID is the plugin's id, and Name what a person knows it by.
	ID   = "grafana"
	Name = "Grafana"
	// ConnectionID is the one connection of the plugin, which the host fixes: it has no resource connections.
	ConnectionID = "default"

	// maxMessageBytes holds a response of the most that the SDK allows and what frames it on the wire.
	maxMessageBytes = signals.MaxResponseBytes + 1<<20
	pipeBytes       = 1 << 20
)

// CatalogEntry is metadata-only until activation. The opener grants only this plugin's private store and returns an
// independently owned handle on each call.
func CatalogEntry(openState func() (*os.Root, error)) plugin.CatalogEntry {
	meta := config.PluginMeta{
		ID: ID, Name: Name, Icon: "SiGrafana", Version: "1.0.0",
		Description: "Metrics from a Grafana or a Prometheus-compatible server", Capabilities: []string{"signals", "ui"},
	}
	unread := func() (string, error) { return takeUnreadSetup(openState) }
	return plugin.CatalogEntry{Metadata: meta, FrontendModule: ID, NewBackend: nil, TakeUnreadSetup: unread, Credentials: &plugin.BuiltinCredentials{
		Declarations: credential.Inventory{Types: nil, Issuers: nil, Slots: []credential.Slot{{
			Name: Slot, Title: "Datasource token", Description: "The bearer token that is sent to a datasource.", Accepts: []string{credential.TypeBearer},
		}}},
		NewBackend: func(_ context.Context, port plugintypes.CredentialPort) (plugintypes.PluginBackend, error) {
			served, err := serve(NewProvider(openState, port))
			if err != nil {
				return nil, err
			}
			var backend *plugintypes.InProcessBackend
			lifecycle := plugintypes.NewNativeLifecycle(meta.ID, meta.Version, meta.Capabilities, func() bool {
				return backend != nil && backend.Healthy()
			})
			backend, err = plugintypes.ComposeNativeBackend(plugintypes.NativeProviders{
				Resource: nil, Exec: nil, Logs: nil, Metric: nil, Signals: served.client, Networker: nil, Settings: nil,
				Lifecycle: lifecycle, HealthCheck: nil, Shutdown: served.close,
			})
			if err != nil {
				return nil, errors.Join(err, served.close())
			}
			return backend, nil
		},
	}}
}

// served is the provider behind the SDK's server and client over a connection in memory, so that the host sees what it
// sees of a plugin's process: the same caps, checks and errors.
type served struct {
	provider *Provider
	server   *grpc.Server
	conn     *grpc.ClientConn
	client   *signalsplugin.Client
	stopped  chan error
}

func serve(provider *Provider) (*served, error) {
	listener := bufconn.Listen(pipeBytes)
	server := grpc.NewServer(
		grpc.MaxRecvMsgSize(maxMessageBytes), grpc.MaxSendMsgSize(maxMessageBytes), grpc.UnaryInterceptor(sayUnreadable),
	)
	signalsplugin.RegisterServer(server, provider, signalsplugin.WithConnections(fixedConnection{}),
		signalsplugin.WithCredentialSlots(func() []string { return []string{Slot} }))
	conn, err := grpc.NewClient("passthrough:///"+ID,
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(maxMessageBytes), grpc.MaxCallSendMsgSize(maxMessageBytes)),
	)
	if err != nil {
		return nil, errors.Join(err, provider.Close(), listener.Close())
	}
	out := &served{provider: provider, server: server, conn: conn, client: signalsplugin.NewClient(conn), stopped: make(chan error, 1)}
	go func() { out.stopped <- server.Serve(listener) }()
	return out, nil
}

// close stops the client, the server and the provider, and waits for them. It is called once.
func (s *served) close() error {
	ctx := context.Background()
	err := errors.Join(s.client.Close(ctx), s.conn.Close())
	// The provider's requests are cancelled first, which the server's stop would wait for.
	err = errors.Join(err, s.provider.Close())
	s.server.Stop()
	if served := <-s.stopped; !errors.Is(served, grpc.ErrServerStopped) {
		err = errors.Join(err, served)
	}
	return err
}

// unreadableKey holds, in the context of a call, whether the stored credential that it needed could not be read.
type unreadableKey struct{}

// sayUnreadable has such a call that failed answer Unauthenticated, which the SDK gives to no error of a provider and
// which its client keeps. The host reads it as a source that was not asked, and not as one that refused the sign-in.
func sayUnreadable(ctx context.Context, request any, _ *grpc.UnaryServerInfo, handle grpc.UnaryHandler) (any, error) {
	unread := new(atomic.Bool)
	answer, err := handle(context.WithValue(ctx, unreadableKey{}, unread), request)
	if err != nil && unread.Load() {
		return nil, grpcstatus.Error(codes.Unauthenticated, errCredential.Error())
	}
	return answer, err
}

func markUnreadable(ctx context.Context) {
	if unread, ok := ctx.Value(unreadableKey{}).(*atomic.Bool); ok {
		unread.Store(true)
	}
}

// fixedConnection admits the one connection that the host fixes.
type fixedConnection struct{}

func (fixedConnection) WithConnection(
	ctx context.Context, route resourcev2.AccessRoute, run func(context.Context, types.Connection) error,
) error {
	if route.Connection != ConnectionID {
		return resourcev2.NewError("NOT_FOUND", "There is no connection of that id.")
	}
	return run(ctx, types.Connection{ID: route.Connection, Name: Name})
}
