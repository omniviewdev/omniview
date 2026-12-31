package plugin

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkhostgraph "github.com/omniviewdev/plugin-sdk/pkg/v1/hostgraph"
	pb "github.com/omniviewdev/plugin-sdk/proto/v1/hostgraph"
)

// hostGraphLifecycle is the lifecycle client of a plugin process that the host binds the host graph to.
type hostGraphLifecycle struct {
	mu      sync.Mutex
	served  []*resource.HostGraphProcess
	options []grpc.ServerOption
	stopped int
	failure error
}

func (l *hostGraphLifecycle) ServeHostGraph(_ context.Context, service sdkhostgraph.Service, options ...grpc.ServerOption) (func(), error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.failure != nil {
		return nil, l.failure
	}
	process, isProcess := service.(*resource.HostGraphProcess)
	if !isProcess {
		return nil, errors.New("the service is not the one of a process generation")
	}
	l.served = append(l.served, process)
	l.options = options
	return func() {
		l.mu.Lock()
		l.stopped++
		l.mu.Unlock()
	}, nil
}

type hostGraphBackend struct{ lifecycle any }

func (b hostGraphBackend) Dispense(name string) (interface{}, error) {
	if name != "lifecycle" {
		return nil, errors.New("no such capability")
	}
	return b.lifecycle, nil
}
func (hostGraphBackend) Healthy() bool          { return true }
func (hostGraphBackend) Stop() error            { return nil }
func (hostGraphBackend) Kill()                  {}
func (hostGraphBackend) Exited() bool           { return false }
func (hostGraphBackend) NegotiatedVersion() int { return 0 }

func hostGraphManager() *pluginManager {
	admission := resource.NewGraphHistoryAdmission(nil, invocation.NewScope(invocation.KindHost), invocation.NewBoundary(nil), nil, nil, logging.NewNop())
	return joined(&pluginManager{hostGraph: &hostGraphBinding{server: resource.NewHostGraphServer(admission, nil, nil), processes: make(map[string]hostGraphProcess)}})
}

func retired(t *testing.T, process *resource.HostGraphProcess) bool {
	t.Helper()
	_, err := process.Info(t.Context(), sdkhostgraph.InfoRequest{PluginID: "", Connection: ""})
	return errors.Is(err, sdkhostgraph.ErrUnavailable)
}

func TestHostGraphIsServedToEachProcessGenerationAndRetiredBeforeItsServerStops(t *testing.T) {
	pm := hostGraphManager()
	lifecycle := &hostGraphLifecycle{}
	backend := hostGraphBackend{lifecycle: lifecycle}

	require.NoError(t, pm.bindHostGraph("p1", backend))
	require.Len(t, lifecycle.served, 1)
	first := lifecycle.served[0]
	assert.Zero(t, lifecycle.stopped)

	// The plugin starts again: the generation before it is retired and its server stopped, and the next is served.
	require.NoError(t, pm.bindHostGraph("p1", backend))
	require.Len(t, lifecycle.served, 2)
	second := lifecycle.served[1]
	assert.Equal(t, 1, lifecycle.stopped)
	assert.True(t, retired(t, first), "the generation that was replaced answers nothing")

	pm.retireHostGraph("p1")
	assert.Equal(t, 2, lifecycle.stopped)
	assert.True(t, retired(t, second), "the generation that ended answers nothing")
	pm.retireHostGraph("p1")
	assert.Equal(t, 2, lifecycle.stopped, "a generation is retired once")
}

// The server that carries a generation's service is built with the options the host gives it: a request over the bound that the SDK sends is refused by gRPC, and that refusal is audited as every call is.
func TestHostGraphIsServedWithTheServerOptionsOfItsGeneration(t *testing.T) {
	rows := make(chan resource.HostGraphEvent, 1)
	admission := resource.NewGraphHistoryAdmission(nil, invocation.NewScope(invocation.KindHost), invocation.NewBoundary(nil), nil, nil, logging.NewNop())
	server := resource.NewHostGraphServer(admission, nil, func(event resource.HostGraphEvent) { rows <- event })
	pm := joined(&pluginManager{hostGraph: &hostGraphBinding{server: server, processes: make(map[string]hostGraphProcess)}})
	lifecycle := &hostGraphLifecycle{}
	require.NoError(t, pm.bindHostGraph("p1", hostGraphBackend{lifecycle: lifecycle}))
	require.Len(t, lifecycle.served, 1)

	listener := bufconn.Listen(1 << 20)
	carrier := grpc.NewServer(lifecycle.options...)
	sdkhostgraph.RegisterServer(carrier, lifecycle.served[0])
	go func() { _ = carrier.Serve(listener) }()
	t.Cleanup(carrier.Stop)
	conn, err := grpc.NewClient("passthrough:///hostgraph", grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
		return listener.DialContext(ctx)
	}), grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	huge := &pb.InfoRequest{Connection: strings.Repeat("x", sdkhostgraph.MaxRequestBytes+1)}
	err = conn.Invoke(t.Context(), "/omniview.hostgraph.v1.HostGraph/Info", huge, &pb.InfoResponse{})
	assert.Equal(t, codes.ResourceExhausted, status.Code(err))
	row := <-rows
	assert.Equal(t, graphquery.OperationInfo, row.Operation)
	assert.Equal(t, "p1", row.PluginID)
}

func TestHostGraphIsBoundToNoProcessThatDeclinesIt(t *testing.T) {
	pm := hostGraphManager()

	// A plugin built on an SDK that has no host graph answers Unimplemented to the bind.
	older := &hostGraphLifecycle{failure: status.Error(codes.Unimplemented, "no host graph binding")}
	require.NoError(t, pm.bindHostGraph("older", hostGraphBackend{lifecycle: older}))
	assert.Empty(t, pm.hostGraph.processes, "nothing is bound for it")

	// A native backend declines it too.
	native := plugintypes.NewNativeLifecycle("native", "1", nil, nil)
	require.NoError(t, pm.bindHostGraph("native", hostGraphBackend{lifecycle: native}))
	_, err := native.ServeHostGraph(t.Context(), nil)
	assert.Equal(t, codes.Unimplemented, status.Code(err))
	assert.Empty(t, pm.hostGraph.processes)

	// Any other failure of the bind fails the process and binds nothing, as the activity reporter's does.
	broken := &hostGraphLifecycle{failure: status.Error(codes.FailedPrecondition, "Unsupported host graph binding.")}
	require.Error(t, pm.bindHostGraph("broken", hostGraphBackend{lifecycle: broken}))
	assert.Empty(t, pm.hostGraph.processes)

	// A lifecycle provider that has no such method is not a plugin the host can bind.
	require.Error(t, pm.bindHostGraph("odd", hostGraphBackend{lifecycle: struct{}{}}))
}

func TestHostGraphBindsNothingWhenTheHostDoesNotConfigureIt(t *testing.T) {
	pm := joined(&pluginManager{})
	lifecycle := &hostGraphLifecycle{}
	require.NoError(t, pm.bindHostGraph("p1", hostGraphBackend{lifecycle: lifecycle}))
	pm.retireHostGraph("p1")
	assert.Empty(t, lifecycle.served)
}
