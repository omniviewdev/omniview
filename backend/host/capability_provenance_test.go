package host

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	pluginlogsv2 "github.com/omniviewdev/omniview/backend/pkg/plugin/logsv2"
	pluginmetric "github.com/omniviewdev/omniview/backend/pkg/plugin/metric"
	hostresource "github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/writegate"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	sdkresource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v1/logs"
	sdkmetric "github.com/omniviewdev/plugin-sdk/pkg/v1/metric"
)

type capabilityWindow struct{ application.Window }

func (*capabilityWindow) ID() uint { return 1 }
func (*capabilityWindow) OnWindowEvent(events.WindowEventType, func(*application.WindowEvent)) func() {
	return func() {}
}

// This invokes the production composition's metric consumer and the real
// resource admission boundary. The SDK callback samples the Go runtime, not
// a supplied principal/connection label. No Wails application is launched.
func TestCapabilityConnectionAdmissionPreservesUIAndNativeOrigins(t *testing.T) {
	const pluginID = "native-runtime"
	const connectionID = "account/a::opaque"
	const resourceKey = "native/runtime"
	for _, tc := range []struct {
		name string
		ui   bool
		kind invocation.Kind
	}{{"ui-capability", true, invocation.KindWindow}, {"native-capability", false, invocation.KindHost}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			logger := logging.NewNop()
			state := appstate.NewTestService(t)
			realm := invocation.NewWindowRealm(nil)
			window := &capabilityWindow{}
			uiScope := realm.ScopeForWindow(window)
			type admission struct {
				principal invocation.Principal
				target    invocation.Target
			}
			seen := make(chan admission, 1)
			boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(principal invocation.Principal, operation string, target invocation.Target) error {
				if operation != "resource.GetConnection" {
					return nil
				}
				seen <- admission{principal: principal, target: target}
				if principal.Kind() != tc.kind {
					return errors.New("connection lookup has wrong invocation kind")
				}
				return nil
			}))
			provider, err := sdkresource.NewController(sdkresource.Config[int]{
				Catalog: func(context.Context, sdkresource.CatalogRequest) (sdkresource.Catalog, error) {
					return sdkresource.Catalog{Provider: pluginID, Revision: "runtime-v1", Types: []sdkresource.ResourceType{}, Coverage: sdkresource.Coverage{Kind: "complete", Paths: []string{}}}, nil
				},
				Lifecycle: &sdkresource.Lifecycle[int]{
					LoadConnections: func(context.Context) ([]sdktypes.Connection, error) {
						return []sdktypes.Connection{{ID: connectionID, Data: map[string]any{"sampler": "gomaxprocs"}}}, nil
					},
					CreateClient: func(context.Context, sdktypes.Connection) (*int, error) {
						sample := runtime.GOMAXPROCS(0)
						return &sample, nil
					},
					DestroyClient: func(_ context.Context, sample *int) error {
						*sample = 0
						return nil
					},
				},
			})
			require.NoError(t, err)
			t.Cleanup(func() { _ = provider.Close() })
			manager := sdkmetric.NewManager(logger, nil, sdkmetric.ProviderInfo{ID: pluginID}, nil,
				func(query *sdkmetric.QueryContext, _ sdkmetric.QueryRequest) (*sdkmetric.QueryResponse, error) {
					if query.Connection == nil || query.Connection.Data["sampler"] != "gomaxprocs" {
						return nil, fmt.Errorf("native sampler requires admitted selected connection")
					}
					return &sdkmetric.QueryResponse{Success: true, Results: []sdkmetric.MetricResult{{CurrentValue: &sdkmetric.CurrentValue{MetricID: "gomaxprocs", Value: float64(runtime.GOMAXPROCS(0))}}}}, nil
				}, nil)
			manager.BindConnectionContextProvider(provider)
			backend := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": provider, "metric": manager}})
			resources := hostresource.NewController(logger, nil, state.PluginStore, boundary)
			resources.Run(ctx)
			t.Cleanup(func() {
				_ = resources.OnPluginStop(pluginID, config.PluginMeta{})
				_ = resources.(interface{ ServiceShutdown() error }).ServiceShutdown()
			})
			resources.OnPluginInit(pluginID, config.PluginMeta{})
			require.NoError(t, resources.OnPluginStart(pluginID, config.PluginMeta{}, backend))
			status, startErr := resources.StartConnection(invocation.HostContext(ctx), pluginID, connectionID)
			require.NoError(t, startErr)
			require.Equal(t, sdktypes.ConnectionStatusConnected, status.Status)

			var metrics pluginmetric.Controller
			if tc.ui {
				_, _, _, _, metrics = newUICapabilityControllers(logger, nil, resources, realm)
			} else {
				metrics = pluginmetric.NewController(logger, nil, resources)
			}
			require.NoError(t, metrics.ServiceStartup(ctx, application.ServiceOptions{}))
			require.NoError(t, metrics.OnPluginStart(pluginID, config.PluginMeta{}, backend))
			t.Cleanup(func() { cancel(); _ = metrics.OnPluginStop(pluginID, config.PluginMeta{}) })
			caller := invocation.HostContext(ctx)
			if tc.ui {
				caller = realm.Context(context.WithValue(ctx, application.WindowKey, window))
			}
			response, queryErr := metrics.Query(caller, pluginID, connectionID, sdkmetric.QueryRequest{ResourceKey: resourceKey})
			select {
			case observed := <-seen:
				require.Equal(t, tc.kind, observed.principal.Kind())
				require.Equal(t, pluginID, observed.target.Provider)
				require.Equal(t, connectionID, observed.target.Connection)
				if tc.ui {
					require.Equal(t, uiScope.Principal().Owner(), observed.principal.Owner())
				} else {
					require.NotEqual(t, uiScope.Principal().Owner(), observed.principal.Owner())
				}
			case <-time.After(time.Second):
				t.Fatal("capability bypassed real resource connection admission")
			}
			require.NoError(t, queryErr)
			require.True(t, response.Success)
			require.Len(t, response.Results, 1)
			require.Equal(t, float64(runtime.GOMAXPROCS(0)), response.Results[0].CurrentValue.Value)
		})
	}
}

func TestProductionHeadlessLogsPreserveExternalAuthority(t *testing.T) {
	logger := logging.NewNop()
	state := appstate.NewTestService(t)
	var observed invocation.Kind
	boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(principal invocation.Principal, operation string, _ invocation.Target) error {
		if operation == "logs.CreateSession" {
			observed = principal.Kind()
			if observed == invocation.KindAgent {
				return fmt.Errorf("external logs denied")
			}
		}
		return nil
	}))
	resources := hostresource.NewController(logger, nil, state.PluginStore, boundary)
	_, _, logs, _, _ := newUICapabilityControllers(logger, nil, resources, invocation.NewScope(invocation.KindWindow))
	ctx := invocation.NewScope(invocation.KindAgent).Context(context.Background())
	_, err := logs.ReadResourceLogs(ctx, "plugin", sdklogs.CreateSessionOptions{
		ResourceKey: "pod", ResourceID: "pod",
		Route: &sdkresource.AccessRoute{Connection: "route"},
		Reference: &sdkresource.ResourceReference{Address: sdkresource.ResourceAddress{
			Provider: "provider", Authority: "authority", Type: "pod", ID: "pod", Scope: []sdkresource.ScopeEntry{},
		}},
	})
	require.Error(t, err)
	require.Equal(t, invocation.KindAgent, observed, "production composition must not stamp the UI realm")
}

func TestCapabilityHeadlessMetricsPreserveExternalAuthority(t *testing.T) {
	logger := logging.NewNop()
	state := appstate.NewTestService(t)
	var observed invocation.Kind
	authorize := func(principal invocation.Principal, operation string, _ invocation.Target) error {
		if operation == "metric.Query" {
			observed = principal.Kind()
			if observed == invocation.KindAgent {
				return errors.New("external metrics denied")
			}
		}
		return nil
	}
	boundary := invocation.NewBoundary(invocation.AuthorizeFunc(authorize))
	resources := hostresource.NewController(logger, nil, state.PluginStore, boundary)
	_, _, _, _, metrics := newUICapabilityControllers(logger, nil, resources, invocation.NewScope(invocation.KindWindow))
	ctx := invocation.NewScope(invocation.KindAgent).Context(context.Background())
	_, err := metrics.ReadResourceMetrics(ctx, "plugin", sdkmetric.QueryRequest{
		ResourceKey: "pod", ResourceID: "pod", MetricIDs: []string{"cpu"},
		Route: &sdkresource.AccessRoute{Connection: "route"},
		Reference: &sdkresource.ResourceReference{Address: sdkresource.ResourceAddress{
			Provider: "provider", Authority: "authority", Type: "pod", ID: "pod", Scope: []sdkresource.ScopeEntry{},
		}},
	})
	require.Error(t, err)
	require.Equal(t, invocation.KindAgent, observed, "production composition must not stamp the UI realm")
}

// A read of the host's own through log contract v2 is admitted as the caller it was made for, an agent for one, and never as the window: the production composition binds the native admission to the headless read and
// the window's to the creation of a session.
func TestProductionHeadlessLogsV2PreserveExternalAuthority(t *testing.T) {
	logger := logging.NewNop()
	state := appstate.NewTestService(t)
	var observed invocation.Kind
	boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(principal invocation.Principal, operation string, _ invocation.Target) error {
		if operation == "logs.CreateSession" {
			observed = principal.Kind()
			if observed == invocation.KindAgent {
				return errors.New("external logs denied")
			}
		}
		return nil
	}))
	resources := hostresource.NewController(logger, nil, state.PluginStore, boundary)
	_, _, _, logsV2, _ := newUICapabilityControllers(logger, nil, resources, invocation.NewScope(invocation.KindWindow))
	ctx := invocation.NewScope(invocation.KindAgent).Context(context.Background())
	_, err := logsV2.ReadResourceLogs(ctx, "plugin", pluginlogsv2.HeadlessRequest{
		ResourceKey: "pod", ResourceID: "pod",
		Route: &sdkresource.AccessRoute{Connection: "route"},
		Reference: &sdkresource.ResourceReference{Address: sdkresource.ResourceAddress{
			Provider: "provider", Authority: "authority", Type: "pod", ID: "pod", Scope: []sdkresource.ScopeEntry{},
		}},
	})
	require.Error(t, err)
	require.Equal(t, invocation.KindAgent, observed, "production composition must not stamp the UI realm")
}

// The shells and the forwards of the production composition ask the one gate that the writes ask: whoever protects a connection says so once.
func TestProductionSessionsAskTheGateOfTheWrites(t *testing.T) {
	resources := hostresource.NewController(logging.NewNop(), nil, appstate.NewTestService(t).PluginStore, invocation.NewBoundary(nil))
	execs, forwards, _, _, _ := newUICapabilityControllers(logging.NewNop(), nil, resources, invocation.NewScope(invocation.KindWindow))
	for name, controller := range map[string]interface{ WriteGate() *writegate.Gate }{"exec": execs, "networker": forwards} {
		require.Same(t, resources.WriteGate(), controller.WriteGate(), name)
	}
}
