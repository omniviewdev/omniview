package plugin

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	sdkhostgraph "github.com/omniviewdev/plugin-sdk/pkg/v1/hostgraph"
)

// hostGraphBindTimeout bounds the negotiation of the binding with the plugin process.
const hostGraphBindTimeout = 10 * time.Second

// The host graph of a plugin's backend: the graph that the host records of the plugin's own connections, which the plugin reads and follows through the SDK's hostgraph package. The host serves it to each
// process it starts, once for each generation of the process, as it serves the activity reporter ([activityBinding]): the plugin's lifecycle client opens a callback server for the service and asks the
// plugin to dial it. A process that does not take the binding (a plugin built on an SDK that has no host graph, which answers Unimplemented, and a native backend, which declines) reads no graph, and the host
// binds nothing else for it. When the process ends, for whatever reason, its generation is retired before its callback server stops: every watch it holds ends, and what its handles and cursors name
// opens for nobody.

type hostGraphProcess struct {
	service *resource.HostGraphProcess
	stop    func()
}

type hostGraphBinding struct {
	mu        sync.Mutex
	server    *resource.HostGraphServer
	processes map[string]hostGraphProcess
}

// ConfigureHostGraph connects the host graph to the plugins that the manager starts: each process generation is served the service that the server issues for it.
func ConfigureHostGraph(manager Manager, server *resource.HostGraphServer) {
	pm, ok := manager.(*pluginManager)
	if !ok {
		panic("ConfigureHostGraph requires the plugin manager")
	}
	pm.hostGraph = &hostGraphBinding{mu: sync.Mutex{}, server: server, processes: make(map[string]hostGraphProcess)}
}

func (pm *pluginManager) bindHostGraph(id string, backend plugintypes.PluginBackend) error {
	if pm.hostGraph == nil {
		return nil
	}
	pm.retireHostGraph(id)

	raw, err := backend.Dispense("lifecycle")
	if err != nil {
		return err
	}
	client, ok := raw.(interface {
		ServeHostGraph(context.Context, sdkhostgraph.Service, ...grpc.ServerOption) (func(), error)
	})
	if !ok {
		return fmt.Errorf("plugin %s has invalid host graph lifecycle provider", id)
	}

	service := pm.hostGraph.server.Process(id, uuid.NewString())
	ctx, cancel := context.WithTimeout(context.Background(), hostGraphBindTimeout)
	defer cancel()
	stop, err := client.ServeHostGraph(ctx, service, service.ServerOptions()...)
	if err != nil {
		service.Retire()
		if status.Code(err) == codes.Unimplemented {
			return nil
		}
		return err
	}

	pm.hostGraph.mu.Lock()
	pm.hostGraph.processes[id] = hostGraphProcess{service: service, stop: stop}
	pm.hostGraph.mu.Unlock()
	return nil
}

func (pm *pluginManager) retireHostGraph(id string) {
	pm.detachHostGraph(id).stop()
}

func (pm *pluginManager) detachHostGraph(id string) callbackServer {
	if pm.hostGraph == nil {
		return nil
	}
	pm.hostGraph.mu.Lock()
	process, ok := pm.hostGraph.processes[id]
	delete(pm.hostGraph.processes, id)
	pm.hostGraph.mu.Unlock()
	if ok {
		// Retire the generation before its callback server stops: the watches end with the end of the file, and no call of it is admitted again.
		process.service.Retire()
	}
	return process.stop
}
