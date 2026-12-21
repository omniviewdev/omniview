package mcprelay

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/connshare"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/log/logtest"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	resourceplugin "github.com/omniviewdev/plugin-sdk/pkg/resource/v2/plugin"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

// The halves of an agent's call of a borrowing action, joined for real: the relay's MCP session, authority and consent, the hub, the
// real connshare service that mints the grant, and a plugin built on the SDK's resource server and controller over gRPC, which binds
// the grant to the call and clears it before its handler runs. Only the owner's inventory and the binding of the plugin process to the
// owner's connection are stood in for.

type itBound struct{ owner, route string }
type itBoundKey struct{}

// itBinder stands for the process-wide binding of a plugin to the connections it borrows. It accepts the token that the host minted
// for the call and no other.
type itBinder struct {
	mu       sync.Mutex
	minted   []byte
	binds    int
	rejected int
}

func (b *itBinder) Context(ctx context.Context, owner string, route resourcev2.AccessRoute, token []byte) (context.Context, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(token) == 0 || !bytes.Equal(token, b.minted) {
		b.rejected++
		return nil, resourcev2.DelegationNotActive()
	}
	b.binds++
	return context.WithValue(ctx, itBoundKey{}, itBound{owner: owner, route: route.Connection}), nil
}

// itResources is the owner's inventory as the connshare service reads it.
type itResources struct{ connshare.Resources }

func (itResources) ObserveCatalog(context.Context, string, resourcev2.AccessRoute) (resourcev2.Catalog, resource.Observation, error) {
	return resourcev2.Catalog{}, resource.Observation{}, nil
}

// itHost is the hub's host over the real boundary, with one plugin: the one the SDK server runs.
type itHost struct {
	boundary *invocation.Boundary
	client   *resourceplugin.Client
	lifetime context.Context
	mu       sync.Mutex
	logs     []string
}

func (h *itHost) Admit(ctx context.Context, operation string, target invocation.Target) (context.Context, error) {
	ctx, err := h.boundary.Admit(ctx, operation, target)
	if err != nil {
		return ctx, err
	}
	request, _ := invocation.FromContext(ctx)
	return resourcev2.WithSession(ctx, resourcev2.Session{
		RequestID: request.ID(), RequesterID: string(request.Principal().Kind()), PluginID: target.Provider,
		Connection: &sdktypes.Connection{ID: target.Connection},
	}), nil
}

func (*itHost) Finish(ctx context.Context, err *error) {
	if *err == nil {
		*err = ctx.Err()
	}
	if *err != nil {
		request, _ := invocation.FromContext(ctx)
		*err = apperror.ForResource(*err, request.ID())
	}
}

func (h *itHost) Acquire(ctx context.Context, plugin string, _ resourcev2.AccessRoute) (actions.Source, func(), error) {
	if plugin != "gadgets" {
		return actions.Source{}, nil, resourcev2.NewError("NOT_FOUND", "The plugin is not running.")
	}
	h.mu.Lock()
	lifetime := h.lifetime
	h.mu.Unlock()
	return actions.Source{Context: ctx, Lifetime: lifetime, Provider: h.client}, func() {}, nil
}

func (h *itHost) Log(_ context.Context, level logging.Level, message string, fields ...logging.Field) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.logs = append(h.logs, fmt.Sprint(level, message, fields))
}

// itConnections is the host's resource service as the relay and the hub's run see it.
type itConnections struct {
	*fakeConnections
	hub *actions.Hub
}

func (c *itConnections) ListPlugins(context.Context) ([]string, error) {
	return []string{"gadgets", "widgets"}, nil
}

func (c *itConnections) ObserveAgentActions(ctx context.Context, plugin string, route resourcev2.AccessRoute) ([]sdkaction.Descriptor, actions.ActionObservation, error) {
	return c.hub.ObserveAgentActions(ctx, plugin, route)
}

func (c *itConnections) ObserveActions(ctx context.Context, plugin string, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, actions.ActionObservation, error) {
	return c.hub.ObserveActions(ctx, plugin, route, typ)
}

func (c *itConnections) Action(ctx context.Context, plugin string, request resourcev2.ActionRequest) (resourcev2.Value, error) {
	return c.hub.Action(ctx, plugin, request)
}

func (c *itConnections) ObserveCatalog(ctx context.Context, plugin string, route resourcev2.AccessRoute) (resourcev2.Catalog, resource.Observation, error) {
	return itResources{}.ObserveCatalog(ctx, plugin, route)
}

type itRig struct {
	retire   func() // ends the plugin instance that the host started with
	h        *harness
	binder   *itBinder
	host     *itHost
	logs     *logtest.RecordingSink
	handled  chan resourcev2.ActionRequest
	minted   [][]byte
	mintedMu sync.Mutex
}

func newITRig(t *testing.T) *itRig {
	t.Helper()
	rig := &itRig{binder: &itBinder{}, logs: &logtest.RecordingSink{}, handled: make(chan resourcev2.ActionRequest, 8)}

	// The plugin: the SDK's controller and server, with a connection action that borrows the connection of widgets.
	descriptor := actionDescriptor("borrow", sdkaction.ScopeConnection, sdkaction.EffectWrite, new(true), "widgets")
	handler := func(ctx context.Context, client *string, request resourcev2.ActionRequest) (resourcev2.Value, error) {
		rig.handled <- request
		bound, _ := ctx.Value(itBoundKey{}).(itBound)
		if client != nil {
			return resourcev2.Value{}, resourcev2.NewError("INTERNAL", "the handler got a client")
		}
		if request.Input.Map["name"].String == "fail" {
			return resourcev2.Value{}, resourcev2.NewError("FORBIDDEN", "plugin-private-words")
		}
		return resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
			"owner": {Kind: "string", String: bound.owner}, "route": {Kind: "string", String: bound.route},
			"hadToken": {Kind: "bool", Bool: request.DelegationToken != nil},
			"password": {Kind: "string", String: "hunter2-credential"},
		}}, nil
	}
	epoch, err := resourcev2.NewCatalogBindingEpoch()
	require.NoError(t, err)
	controller, err := resourcev2.NewController(resourcev2.Config[string]{
		Catalog: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			revision, bindErr := resourcev2.BindCatalogRevision(epoch, "one")
			return resourcev2.Catalog{
				Provider: "fixture-it", Revision: revision, Coverage: resourcev2.Coverage{Kind: "complete", Paths: []string{}},
				Types: []resourcev2.ResourceType{{
					Type: "opaque/items", DisplayName: "Items", IdentityDimensions: []resourcev2.Dimension{}, QueryDimensions: []resourcev2.Dimension{},
					Representations: []resourcev2.Representation{{ID: "native", Revision: "one"}}, DefaultRepresentation: "native", ModelRepresentation: "native",
					Capabilities: []resourcev2.Capability{{Operation: resourcev2.OperationGet, Scope: resourcev2.QueryScope{}}},
				}},
			}, bindErr
		},
		ConnectionActions: &resourcev2.ConnectionActionRegistration[string]{Actions: []sdkaction.Descriptor{descriptor}, Action: handler},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, controller.Close()) })
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer(resourceplugin.ServerOptions()...)
	plug := &resourceplugin.GRPCPlugin{Impl: controller}
	plug.BindConnections(rig.binder)
	require.NoError(t, plug.GRPCServer(nil, server))
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	// The relay's authority is the host's boundary, as in the app, and the hub runs over it.
	authority := NewAuthority()
	boundary := invocation.NewBoundary(authority)
	lifetime, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	rig.retire = stop
	rig.host = &itHost{boundary: boundary, client: resourceplugin.NewClient(conn), lifetime: lifetime}
	hub := actions.New(rig.host, nil)
	t.Cleanup(hub.Runs().StopAll)
	consumer := config.PluginMeta{ID: "gadgets", Requires: &config.RequiresSpec{Connections: []config.ConnectionRequirement{{Plugin: "widgets", Operations: []string{"catalog", "get"}, ResourceTypes: []string{"opaque/*"}}}}}
	owner := config.PluginMeta{ID: "widgets", Exports: &config.ExportsSpec{Connections: &config.ConnectionExport{Operations: []string{"catalog", "get"}, ResourceTypes: []string{"opaque/*"}}}}
	grant, err := config.GrantConnections(consumer, owner)
	require.NoError(t, err)
	service := connshare.New("gadgets", itResources{}, boundary)
	t.Cleanup(service.Close)
	hub.SetDelegator(func(ctx context.Context, plugin string, d sdkaction.Descriptor, connection string) ([]byte, func(), error) {
		require.Equal(t, "gadgets", plugin)
		token, release, beginErr := service.Begin(ctx, d.ConnectionOwner, resourcev2.AccessRoute{Connection: connection}, grant, d.Effect == sdkaction.EffectRead, func() error { return nil })
		if beginErr != nil {
			return nil, nil, beginErr
		}
		rig.binder.mu.Lock()
		rig.binder.minted = bytes.Clone(token)
		rig.binder.mu.Unlock()
		rig.mintedMu.Lock()
		rig.minted = append(rig.minted, bytes.Clone(token))
		rig.mintedMu.Unlock()
		return token, release, nil
	})

	connections := &itConnections{hub: hub, fakeConnections: &fakeConnections{connections: map[string][]sdktypes.Connection{"widgets": {{ID: "c1", Name: "Widgets one"}}}}}
	logger := logging.New(logging.Config{Backend: logging.NewSinkBackend(rig.logs), Level: logging.NewLevelController(logging.LevelTrace)})
	rig.h = newHarnessWith(t, func(o *Options) {
		o.Log, o.Connections, o.Authority = logger, connections, authority
		o.BorrowedConnections = func(_ context.Context, consumer, owner string, _ bool) ([]sdktypes.Connection, error) {
			if consumer == "gadgets" && owner == "widgets" {
				return []sdktypes.Connection{{ID: "c1", Name: "Widgets one"}}, nil
			}
			return nil, resourcev2.NewError("GRANT_DENIED", "Cross-plugin connection access is not permitted.")
		}
	})
	enableTools(t, rig.h, "gadgets_borrow")
	return rig
}

// everythingSaid is every place a token could be written down by the host that this test reaches: the log lines at every level, the
// hub's own log, the Activity rows, the agent's replies and the errors. The spans of the hub are held by the test of the hub, which has
// the tracer (a test cannot take the process-wide one without changing what the other tests of the package see).
func (r *itRig) everythingSaid(replies ...string) string {
	var said strings.Builder
	for _, record := range r.logs.Records() {
		fmt.Fprintf(&said, "%v %s %v\n", record.Level, record.Message, record.Fields)
	}
	r.host.mu.Lock()
	said.WriteString(strings.Join(r.host.logs, "\n"))
	r.host.mu.Unlock()
	encoded, _ := json.Marshal(r.h.activity.Snapshot().Records)
	said.Write(encoded)
	for _, reply := range replies {
		said.WriteString("\n" + reply)
	}
	return said.String()
}

func requireNoToken(t *testing.T, token []byte, said string) {
	t.Helper()
	for name, form := range map[string]string{
		"raw": string(token), "hex": hex.EncodeToString(token), "HEX": strings.ToUpper(hex.EncodeToString(token)),
		"base64": base64.StdEncoding.EncodeToString(token), "base64url": base64.URLEncoding.EncodeToString(token),
		"base64raw": base64.RawStdEncoding.EncodeToString(token), "%q": fmt.Sprintf("%q", token), "%v": fmt.Sprintf("%v", token),
	} {
		require.NotContains(t, said, form, "the token shows as %s", name)
	}
}

func TestADelegatedCallRunsOnTheBorrowedConnectionAndLeavesNoTokenAnywhere(t *testing.T) {
	outer := t
	rig := newITRig(t)
	session := rig.h.connect(t, nil)
	require.Contains(t, toolNames(t, session), "gadgets_borrow")

	t.Run("a call the person declined mints nothing", func(t *testing.T) {
		result, err := rig.h.presenter.call(t.Context(), t, session, borrowCall("c1"), false)
		if err == nil {
			require.True(t, result.IsError)
		}
		rig.mintedMu.Lock()
		defer rig.mintedMu.Unlock()
		require.Empty(t, rig.minted)
		require.Zero(t, rig.binder.binds)
		require.Empty(t, rig.handled)
	})

	t.Run("a plugin replaced while the person decides is not the one they approved", func(t *testing.T) {
		done := asyncRelayTool(t.Context(), session, borrowCall("c1"))
		question := rig.h.presenter.nextForCall(t.Context(), t, done)
		// The same plugin, again under the same ids and the same descriptor: a new instance, which the question was not about.
		replaced, retire := context.WithCancel(context.Background())
		outer.Cleanup(retire) // the new instance lives for the rest of the test, not for this step
		rig.host.mu.Lock()
		rig.host.lifetime = replaced
		rig.host.mu.Unlock()
		rig.retire() // the old instance ends, as a replaced plugin's does: the call that waits on the person's answer ends with it
		question.decide <- true
		reply := receiveRelay(t, done)
		if reply.err == nil {
			require.True(t, reply.result.IsError)
		}
		rig.mintedMu.Lock()
		require.Empty(t, rig.minted, "no grant for a call whose consent was for another instance")
		rig.mintedMu.Unlock()
		require.Empty(t, rig.handled)
		// The relay reads the new instance as it does after any replacement, and the next call is asked afresh.
		rig.h.relay.resync()
	})

	var reply string
	t.Run("a call the person approved runs on the owner's connection", func(t *testing.T) {
		result, err := rig.h.presenter.call(t.Context(), t, session, borrowCall("c1"), true)
		text, failed := toolText(t, result, err)
		require.False(t, failed, text)
		encoded, marshalErr := json.Marshal(result)
		require.NoError(t, marshalErr)
		reply = string(encoded)
		require.Len(t, rig.handled, 1)
		request := <-rig.handled
		require.Nil(t, request.DelegationToken, "the plugin's handler never holds the token")
		rig.mintedMu.Lock()
		require.Len(t, rig.minted, 1, "one grant for the one call")
		rig.mintedMu.Unlock()
		require.Equal(t, 1, rig.binder.binds, "the SDK server bound the grant that the host minted, once")
		require.Zero(t, rig.binder.rejected)
		require.Contains(t, text, `"owner":{"kind":"string","value":"widgets"}`, "the handler ran bound to the owner's connection")
		require.Contains(t, text, `"route":{"kind":"string","value":"c1"}`)
		require.Contains(t, text, `"hadToken":{"kind":"bool","value":false}`)
		require.NotContains(t, text, "hunter2-credential", "a credential-keyed value of the answer is redacted")
	})

	t.Run("a plugin's error is the host's sentence and the plugin's words are data", func(t *testing.T) {
		call := borrowCall("c1")
		call.Arguments = map[string]any{"connection_id": "c1", "name": "fail"}
		result, err := rig.h.presenter.call(t.Context(), t, session, call, true)
		text, failed := toolText(t, result, err)
		require.True(t, failed)
		require.NotContains(t, text, "plugin-private-words", "an error is the host's sentence for its code")
		<-rig.handled
		encoded, _ := json.Marshal(result)
		reply += string(encoded)
	})

	rig.mintedMu.Lock()
	minted := append([][]byte(nil), rig.minted...)
	rig.mintedMu.Unlock()
	require.Len(t, minted, 2)
	require.NotEqual(t, minted[0], minted[1], "a grant is made for one call and not reused")
	said := rig.everythingSaid(reply)
	for _, token := range minted {
		requireNoToken(t, token, said)
	}
	require.NotEmpty(t, rig.logs.Records(), "the logs were captured, at every level")

	// The grant ended with its call: the binder no longer knows it.
	_, err := rig.binder.Context(t.Context(), "widgets", resourcev2.AccessRoute{Connection: "c1"}, minted[0])
	require.Error(t, err, "the binder refuses a token that is not the one in flight")
}
