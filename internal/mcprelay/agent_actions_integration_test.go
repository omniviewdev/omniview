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
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/encoding/prototext"
	"google.golang.org/protobuf/types/known/wrapperspb"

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
	"github.com/omniviewdev/plugin-sdk/pkg/v1/hostconnections"
)

// The halves of an agent's call of a borrowing action, joined for real: the relay's MCP session, authority and consent, the hub, the
// real connshare service that mints the grant, and a plugin built on the SDK's resource server and controller over gRPC, which binds
// the grant to the call with the SDK's own hostconnections binding and clears it before its handler runs. The handler reads the
// owner's connection back through the SDK's hostconnections client, over gRPC, into the connshare service, whose read of the owner is
// admitted by the relay's authority as a delegated read (actions.DelegatedResourceAllowed).
//
// Stood in for: the owner's resource controller (itResources: its catalog, read through the real boundary, and an observation that a
// test cannot make distinct, because only the resource controller of a running plugin makes one), the plugin manager's delegator
// (the rig's: the manifest grant and the phase of the two plugins, checked on every read as beginDelegation's validate does), and the
// hub's host (itHost).

// itResources is the owner's resource controller as the connshare service reads it. A catalog read is admitted by the real boundary,
// as the controller's is, so the relay's authority decides it.
type itResources struct {
	connshare.Resources
	boundary *invocation.Boundary
	reads    *atomic.Int32
	catalog  resourcev2.Catalog
}

// itCatalog is the owner's catalog: one type that the manifest grants the borrower, and one that it does not.
func itCatalog(t *testing.T) resourcev2.Catalog {
	t.Helper()
	epoch, err := resourcev2.NewCatalogBindingEpoch()
	require.NoError(t, err)
	revision, err := resourcev2.BindCatalogRevision(epoch, "owner")
	require.NoError(t, err)
	typ := func(name string) resourcev2.ResourceType {
		return resourcev2.ResourceType{
			Type: name, DisplayName: name, IdentityDimensions: []resourcev2.Dimension{}, QueryDimensions: []resourcev2.Dimension{},
			Representations: []resourcev2.Representation{{ID: "native", Revision: "one"}}, DefaultRepresentation: "native", ModelRepresentation: "native",
			Capabilities: []resourcev2.Capability{{Operation: resourcev2.OperationGet, Scope: resourcev2.QueryScope{}}},
		}
	}
	return resourcev2.Catalog{
		Provider: "widgets", Revision: revision, Coverage: resourcev2.Coverage{Kind: "complete", Paths: []string{}},
		Types: []resourcev2.ResourceType{typ("opaque/items"), typ("secret/keys")},
	}
}

func (r itResources) ObserveCatalog(context.Context, string, resourcev2.AccessRoute) (resourcev2.Catalog, resource.Observation, error) {
	return r.catalog, resource.Observation{}, nil
}

func (r itResources) Catalog(ctx context.Context, owner string, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	if _, err := r.boundary.Admit(ctx, "resource.Catalog", invocation.Target{Provider: owner, Connection: request.Route.Connection}); err != nil {
		return resourcev2.Catalog{}, err
	}
	r.reads.Add(1)
	return r.catalog, nil
}

// itHost is the hub's host over the real boundary, with one plugin: the one the SDK server runs.
type itHost struct {
	boundary *invocation.Boundary
	client   *resourceplugin.Client
	lifetime context.Context
	mu       sync.Mutex
	logs     []string
	routes   []string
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

func (h *itHost) Acquire(ctx context.Context, plugin string, route resourcev2.AccessRoute) (actions.Source, func(), error) {
	if plugin != "gadgets" {
		return actions.Source{}, nil, resourcev2.NewError("NOT_FOUND", "The plugin is not running.")
	}
	h.mu.Lock()
	lifetime := h.lifetime
	h.routes = append(h.routes, route.Connection)
	h.mu.Unlock()
	return actions.Source{Context: ctx, Lifetime: lifetime, Provider: h.client}, func() {}, nil
}

// PreviewWithholds tells no value of a dry run: this host reads no object that could judge one.
func (*itHost) PreviewWithholds(context.Context, string, resourcev2.ActionRequest, resourcev2.ResourceType) (func(sdkaction.Preview) []bool, error) {
	return func(sdkaction.Preview) []bool { return nil }, nil
}

func (h *itHost) Log(_ context.Context, level logging.Level, message string, fields ...logging.Field) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.logs = append(h.logs, fmt.Sprint(level, message, fields))
}

// itConnections is the host's resource service as the relay and the hub's run see it.
type itConnections struct {
	*fakeConnections
	hub   *actions.Hub
	owner itResources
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

func (c *itConnections) ListTypeActions(ctx context.Context, plugin string, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
	return c.hub.ListTypeActions(ctx, plugin, route, typ)
}

func (c *itConnections) Action(ctx context.Context, plugin string, request resourcev2.ActionRequest) (resourcev2.Value, error) {
	return c.hub.Action(ctx, plugin, request)
}

func (c *itConnections) ObserveCatalog(ctx context.Context, plugin string, route resourcev2.AccessRoute) (resourcev2.Catalog, resource.Observation, error) {
	return c.owner.ObserveCatalog(ctx, plugin, route)
}

type itRig struct {
	retire   func() // ends the plugin instance that the host started with
	h        *harness
	host     *itHost
	service  *connshare.Service
	reads    atomic.Int32
	running  atomic.Bool // the owner plugin runs: the delegator's validate reads it, as beginDelegation reads the phase
	logs     *logtest.RecordingSink
	handled  chan resourcev2.ActionRequest
	minted   [][]byte
	mintedMu sync.Mutex
}

// lastMinted is the token of the last grant.
func (r *itRig) lastMinted(t *testing.T) []byte {
	t.Helper()
	r.mintedMu.Lock()
	defer r.mintedMu.Unlock()
	require.NotEmpty(t, r.minted)
	return r.minted[len(r.minted)-1]
}

// requireRetired says that token works no more: the owner's connection refuses it at once.
func (r *itRig) requireRetired(t *testing.T, token []byte) {
	t.Helper()
	_, err := r.service.Catalog(t.Context(), token, "widgets", resourcev2.CatalogRequest{Route: resourcev2.AccessRoute{Connection: "c1"}})
	require.Equal(t, "DELEGATION_NOT_ACTIVE", resourcev2.ErrorCode(err), "the call's own token still works after the call")
}

func newITRig(t *testing.T) *itRig {
	t.Helper()
	rig := &itRig{logs: &logtest.RecordingSink{}, handled: make(chan resourcev2.ActionRequest, 8)}
	rig.running.Store(true)

	// The plugin: the SDK's controller and server, with a connection action that borrows the connection of widgets. Its handler
	// reads the owner's catalog back through the SDK's hostconnections client, during the call.
	descriptor := actionDescriptor("borrow", sdkaction.ScopeConnection, sdkaction.EffectWrite, new(true), "widgets")
	handler := func(ctx context.Context, client *string, request resourcev2.ActionRequest) (resourcev2.Value, error) {
		rig.handled <- request
		if client != nil {
			return resourcev2.Value{}, resourcev2.NewError("INTERNAL", "the handler got a client")
		}
		if request.Input.Map["name"].String == "fail" {
			return resourcev2.Value{}, resourcev2.NewError("FORBIDDEN", "plugin-private-words")
		}
		owner, err := hostconnections.FromContext(ctx)
		if err != nil {
			return resourcev2.Value{}, err
		}
		catalog, err := owner.Catalog(ctx, "widgets", resourcev2.CatalogRequest{Route: request.Route})
		if err != nil {
			return resourcev2.Value{}, err
		}
		types := make([]resourcev2.Value, 0, len(catalog.Types))
		for _, typ := range catalog.Types {
			types = append(types, resourcev2.Value{Kind: "string", String: typ.Type})
		}
		return resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
			"owner": {Kind: "string", String: catalog.Provider}, "route": {Kind: "string", String: request.Route.Connection},
			"types":    {Kind: "list", List: types},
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
	// The relay's authority is the host's boundary, as in the app, and the hub runs over it.
	authority := NewAuthority()
	boundary := invocation.NewBoundary(authority)
	consumer := config.PluginMeta{ID: "gadgets", Requires: &config.RequiresSpec{Connections: []config.ConnectionRequirement{{Plugin: "widgets", Operations: []string{"catalog", "get"}, ResourceTypes: []string{"opaque/*"}}}}}
	owner := config.PluginMeta{ID: "widgets", Exports: &config.ExportsSpec{Connections: &config.ConnectionExport{Operations: []string{"catalog", "get"}, ResourceTypes: []string{"opaque/*"}}}}
	lender := itResources{boundary: boundary, reads: &rig.reads, catalog: itCatalog(t)}
	rig.service = connshare.New("gadgets", lender, boundary)
	t.Cleanup(rig.service.Close)
	binding := itCallbacks(t, rig.service)

	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer(resourceplugin.ServerOptions()...)
	plug := &resourceplugin.GRPCPlugin{Impl: controller}
	plug.BindConnections(binding)
	require.NoError(t, plug.GRPCServer(nil, server))
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	lifetime, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	rig.retire = stop
	rig.host = &itHost{boundary: boundary, client: resourceplugin.NewClient(conn), lifetime: lifetime}
	hub := actions.New(rig.host, nil)
	t.Cleanup(hub.Runs().StopAll)
	hub.SetDelegator(rig.delegator(t, consumer, owner))

	connections := &itConnections{hub: hub, owner: lender, fakeConnections: &fakeConnections{connections: map[string][]sdktypes.Connection{"widgets": {{ID: "c1", Name: "Widgets one"}}}}}
	logger := logging.New(logging.Config{Backend: logging.NewSinkBackend(rig.logs), Level: logging.NewLevelController(logging.LevelTrace)})
	rig.h = newHarnessWith(t, func(o *Options) {
		o.Log, o.Connections, o.Authority = logger, connections, authority
		o.WatchBorrowedRoute = func(ctx context.Context, _, lender, connection string) context.Context {
			return rig.service.WatchRoute(ctx, lender, resourcev2.AccessRoute{Connection: connection})
		}
		o.BorrowedConnections = func(_ context.Context, consumer, owner string, _ bool) ([]sdktypes.Connection, error) {
			if consumer == "gadgets" && owner == "widgets" {
				return []sdktypes.Connection{{ID: "c1", Name: "Widgets one"}}, nil
			}
			return nil, resourcev2.NewError("GRANT_DENIED", "Cross-plugin connection access is not permitted.")
		}
	})
	enableTools(t, rig.h, "gadgets_borrow")
	require.NoError(t, rig.h.service.SetConnectionAccess(rig.h.settingsCtx, "gadgets", "widgets", "c1", actions.AccessAllowed))
	rediscover(rig.h.relay)
	return rig
}

// itCallbacks is the host's side of a plugin's callbacks: the SDK's hostconnections server over the connshare service, and the
// plugin's binding that dials it, as the plugin process dials the host's broker.
func itCallbacks(t *testing.T, service *connshare.Service) *hostconnections.Binding {
	t.Helper()
	callbacks := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	hostconnections.RegisterServer(server, service)
	go func() { _ = server.Serve(callbacks) }()
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///callbacks", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return callbacks.Dial() }))
	require.NoError(t, err)
	binding := &hostconnections.Binding{}
	require.NoError(t, binding.Bind(conn))
	t.Cleanup(func() { _ = binding.Close() })
	return binding
}

// delegator is the plugin manager's pinned delegation as far as this harness reaches: the pin the relay carried is required and
// compared by Begin, and every read checks the manifest grant and that the owner runs.
func (r *itRig) delegator(t *testing.T, consumer, owner config.PluginMeta) actions.Delegator {
	return func(ctx context.Context, plugin string, d sdkaction.Descriptor, connection string) ([]byte, func(), error) {
		require.Equal(t, "gadgets", plugin)
		pinned, pinnedOK := connshare.OwnerPin(ctx)
		if !pinnedOK {
			return nil, nil, resourcev2.DelegationNotActive()
		}
		grant, grantErr := config.GrantConnections(consumer, owner)
		if grantErr != nil {
			return nil, nil, resourcev2.NewError("GRANT_DENIED", "Cross-plugin connection access is not permitted.")
		}
		validate := func() error {
			if !r.running.Load() {
				return resourcev2.NewError("OWNER_UNAVAILABLE", "The connection owner is unavailable.")
			}
			_, current := config.GrantConnections(consumer, owner)
			return current
		}
		token, release, beginErr := r.service.Begin(ctx, d.ConnectionOwner, resourcev2.AccessRoute{Connection: connection}, grant, d.Effect == sdkaction.EffectRead, &pinned, validate)
		if beginErr != nil {
			return nil, nil, beginErr
		}
		r.mintedMu.Lock()
		r.minted = append(r.minted, bytes.Clone(token))
		r.mintedMu.Unlock()
		return token, release, nil
	}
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
	// Go's protobuf prints the bytes of a message in its text form, escaped: the request that carries a token would show it so.
	text := prototext.Format(wrapperspb.Bytes(token))
	escaped := strings.Trim(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), "value:")), `"`)
	for name, form := range map[string]string{
		"raw": string(token), "hex": hex.EncodeToString(token), "HEX": strings.ToUpper(hex.EncodeToString(token)),
		"base64": base64.StdEncoding.EncodeToString(token), "base64url": base64.URLEncoding.EncodeToString(token),
		"base64raw": base64.RawStdEncoding.EncodeToString(token), "%q": fmt.Sprintf("%q", token), "%v": fmt.Sprintf("%v", token),
		"prototext": escaped,
	} {
		require.NotEmpty(t, form, name)
		require.NotContains(t, said, form, "the token shows as %s", name)
	}
}

// An action that is revoked after the relay admitted its call and before the hub admits the run is cancelled: the plugin's handler never runs, the agent is told that
// its authorization expired, and the record and the audit say cancelled, never unknown.
func TestAnActionRevokedBeforeTheHubAdmitsItIsCancelled(t *testing.T) {
	rig := newITRig(t)
	session := rig.h.connect(t, nil)
	relay := rig.h.relay
	relay.mu.Lock()
	revoked := relay.cfg.clone()
	relay.mu.Unlock()
	revoked.PluginEnabled["gadgets"] = false
	events := make(chan AuditEvent, 16)
	relay.authority.SetAudit(func(event AuditEvent) {
		if event.Tool == "gadgets_borrow" && event.Outcome == "dispatched" {
			// The relay admitted the call, but the hub has not admitted it. Revoke synchronously at this boundary.
			relay.authority.UpdatePolicy(revoked)
		}
		events <- event
	})
	done := asyncRelayTool(t.Context(), session, borrowCall("c1"))
	shown := rig.h.presenter.next(t)
	shown.decide <- true

	reply := receiveRelay(t, done)
	text, failed := toolText(t, reply.result, reply.err)
	require.True(t, failed)
	require.Equal(t, toolAuthorizationExpired, text)
	require.Empty(t, rig.handled, "the plugin's handler never ran")
	requireAgentActivity(t, rig.h, sdkaction.OutcomeCancelled)
	outcomes := auditOutcomes(t, events, shown.request.InvocationID, shown.request.SessionID)
	require.Contains(t, outcomes, "cancelled")
	require.NotContains(t, outcomes, "unknown")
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
		require.Empty(t, rig.handled)
	})

	t.Run("an owner that stopped while the person decided gets no grant", func(t *testing.T) {
		rig.running.Store(false)
		defer rig.running.Store(true)
		result, err := rig.h.presenter.call(t.Context(), t, session, borrowCall("c1"), true)
		text, failed := toolText(t, result, err)
		require.True(t, failed)
		require.Equal(t, ownerUnavailable, text, "the delegation's refusal is the closed sentence")
		rig.mintedMu.Lock()
		require.Empty(t, rig.minted)
		rig.mintedMu.Unlock()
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
		rediscover(rig.h.relay)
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
		require.Contains(t, text, `"owner":{"kind":"string","value":"widgets"}`, "the handler read the owner's catalog through its callback")
		require.Contains(t, text, `"route":{"kind":"string","value":"c1"}`)
		require.Contains(t, text, `opaque/items`)
		require.NotContains(t, text, `secret/keys`, "the callback answers only what the manifest grants")
		require.Contains(t, text, `"hadToken":{"kind":"bool","value":false}`)
		require.NotContains(t, text, "hunter2-credential", "a credential-keyed value of the answer is redacted")
		require.Positive(t, rig.reads.Load(), "the owner's connection was read, admitted by the relay's authority as a delegated read")
		rig.host.mu.Lock()
		require.Contains(t, rig.host.routes, "c1", "the hub acquired the plugin on the borrowed route")
		rig.host.mu.Unlock()
		rig.requireRetired(t, rig.lastMinted(t))
	})

	t.Run("a token outside its call reads nothing of the owner", func(t *testing.T) {
		reads := rig.reads.Load()
		forged := bytes.Repeat([]byte{7}, 32)
		_, err := rig.service.Catalog(t.Context(), forged, "widgets", resourcev2.CatalogRequest{Route: resourcev2.AccessRoute{Connection: "c1"}})
		require.Equal(t, "DELEGATION_NOT_ACTIVE", resourcev2.ErrorCode(err))
		require.Equal(t, reads, rig.reads.Load())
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
		rig.requireRetired(t, rig.lastMinted(t))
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
}

// A rule of something else that is saved while an agent's action runs leaves the run: it ends as it would have, and its record says so.
func TestARuleSavedWhileAnActionRunsLeavesIt(t *testing.T) {
	rig := newITRig(t)
	session := rig.h.connect(t, nil)
	relay := rig.h.relay
	relay.mu.Lock()
	saved := relay.cfg.clone()
	relay.mu.Unlock()
	saved.PluginEnabled["unrelated"] = false
	relay.authority.SetAudit(func(event AuditEvent) {
		if event.Tool == "gadgets_borrow" && event.Outcome == "dispatched" {
			relay.authority.UpdatePolicy(saved)
		}
	})
	done := asyncRelayTool(t.Context(), session, borrowCall("c1"))
	rig.h.presenter.next(t).decide <- true

	reply := receiveRelay(t, done)
	text, failed := toolText(t, reply.result, reply.err)
	require.False(t, failed, text)
	require.Len(t, rig.handled, 1)
	requireAgentActivity(t, rig.h, sdkaction.OutcomeSucceeded)
}
