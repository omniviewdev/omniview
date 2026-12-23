package mcprelay

import (
	"context"
	"encoding/json"
	"net"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	resourceplugin "github.com/omniviewdev/plugin-sdk/pkg/resource/v2/plugin"
)

// agentValueCase is what a plugin can say of a type, and whether an agent is then shown its values.
type agentValueCase struct {
	name     string
	history  *resourcev2.HistoryPolicy
	values   resourcev2.AgentValues
	withheld bool
}

// agentValueCases are each answer: what the type says of agents, and where it says nothing whether history marks it sensitive.
func agentValueCases() []agentValueCase {
	sensitive := &resourcev2.HistoryPolicy{Sensitive: true}
	return []agentValueCase{
		{name: "not said, not sensitive", history: nil, values: resourcev2.AgentValuesUnset, withheld: false},
		{name: "not said, sensitive", history: sensitive, values: resourcev2.AgentValuesUnset, withheld: true},
		{name: "sensitive, readable", history: sensitive, values: resourcev2.AgentValuesReadable, withheld: false},
		{name: "not sensitive, hidden", history: nil, values: resourcev2.AgentValuesHidden, withheld: true},
	}
}

// controllerOverTransport is generatedController with the plugin behind the SDK's server and client, so that what a type
// declares reaches the host only as the wire carries it.
func controllerOverTransport(t *testing.T, provider resourcev2.Provider) resource.Controller {
	t.Helper()
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer(resourceplugin.ServerOptions()...)
	require.NoError(t, (&resourceplugin.GRPCPlugin{Impl: provider}).GRPCServer(nil, server))
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	state := appstate.NewTestService(t)
	ctrl := resource.NewController(logging.NewNop(), nil, state.PluginStore, invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })))
	ctrl.Run(context.Background())
	require.NoError(t, ctrl.OnPluginStart("fixture", config.PluginMeta{}, plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{
		Providers: map[string]interface{}{"resource": resourceplugin.NewClient(conn)},
	})))
	shutdown, ok := ctrl.(interface{ ServiceShutdown() error })
	require.True(t, ok)
	// The SDK's client has no connection to close.
	t.Cleanup(func() {
		_ = ctrl.OnPluginStop("fixture", config.PluginMeta{})
		_ = shutdown.ServiceShutdown()
	})
	return ctrl
}

// The host's client announces that it reads what a type says of agents, so a plugin says it, and what an agent reads follows it.
func TestAnAgentReadsAsThePluginDeclaresOverTheTransport(t *testing.T) {
	body, err := resourcev2.JSONToValue([]byte(sensitiveObject))
	require.NoError(t, err)
	for _, declared := range agentValueCases() {
		t.Run(declared.name, func(t *testing.T) {
			epoch, epochErr := resourcev2.NewCatalogBindingEpoch()
			require.NoError(t, epochErr)
			source := &generatedNativeSource{epoch: epoch, revision: "one", gets: true, history: declared.history, agentValues: declared.values, body: &body}
			ctrl := controllerOverTransport(t, source)
			tool := findGenerated(t, generatedTools(t, ctrl), "route-a", opGet)
			value, callErr := DispatchResource(invocation.HostContext(t.Context()), ctrl, tool, mustJSON(t, map[string]any{"reference": laneReference(tool, tool.Resource.Type)}))
			require.NoError(t, callErr)
			encoded, marshalErr := json.Marshal(value)
			require.NoError(t, marshalErr)
			require.Contains(t, string(encoded), "tls.key", "every name is sent")
			for _, held := range []string{hiddenKeyValue, hiddenDSNValue, hiddenPlainValue, hiddenLabelValue, hiddenNumber} {
				if declared.withheld {
					require.NotContains(t, string(encoded), held)
				} else {
					require.Contains(t, string(encoded), held)
				}
			}
		})
	}
}
