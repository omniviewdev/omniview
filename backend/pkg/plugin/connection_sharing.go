package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/connshare"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/tools"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	v2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
	"github.com/omniviewdev/plugin-sdk/pkg/v1/hostconnections"
	sdklifecycle "github.com/omniviewdev/plugin-sdk/pkg/v1/lifecycle"
)

type sharingProcess struct {
	service *connshare.Service
	stop    func()
}
type sharingState struct {
	mu        sync.Mutex
	processes map[string]*sharingProcess
	resources resource.Controller
	boundary  *invocation.Boundary
}

// delegating is the resource controller's hub, which runs a connection action that names a ConnectionOwner and asks for the
// grant of the borrowed connection after the person's consent, on the instance of the owner's connection the person approved.
type delegating interface {
	SetDelegator(actions.Delegator)
}

type sharingTools interface {
	SetDelegator(func(context.Context, string, sdkaction.Descriptor, string) ([]byte, func(), error))
	InvocationBoundary() *invocation.Boundary
}

func (pm *pluginManager) configureConnectionSharing(resources resource.Controller, controller tools.Controller) {
	setter, ok := controller.(sharingTools)
	if !ok || resources == nil {
		return
	}
	pm.sharing = &sharingState{resources: resources, boundary: setter.InvocationBoundary(), processes: make(map[string]*sharingProcess)}
	setter.SetDelegator(pm.beginDelegation)
	if hub, delegates := resources.(delegating); delegates {
		hub.SetDelegator(pm.beginPinnedDelegation)
	}
	if source, ok := resources.(interface{ AddConnectionChangeHook(func(string, string)) }); ok {
		source.AddConnectionChangeHook(pm.retireConnectionRoute)
	}
}

func ownerUnavailable() error {
	return v2.NewError("OWNER_UNAVAILABLE", "The connection owner is unavailable.")
}
func grantDenied() error {
	return v2.NewError("GRANT_DENIED", "Cross-plugin connection access is not permitted.")
}
func connectionNotStarted() error {
	return v2.NewError("CONNECTION_NOT_STARTED", "The owner connection is not started.")
}

// validateDependencies detects cycles before starting any owner. It never starts a connection.
func (pm *pluginManager) validateDependencies(root config.PluginMeta) error {
	visiting := map[string]bool{}
	done := map[string]bool{}
	var visit func(config.PluginMeta) error
	visit = func(meta config.PluginMeta) error {
		if visiting[meta.ID] {
			return grantDenied()
		}
		if done[meta.ID] {
			return nil
		}
		if err := meta.Validate(); err != nil {
			return grantDenied()
		}
		visiting[meta.ID] = true
		if meta.Requires != nil {
			for _, requirement := range meta.Requires.Connections {
				var owner config.PluginMeta
				var err error
				if entry, builtin := pm.builtin(requirement.Plugin); builtin {
					owner = entry.Metadata
				} else {
					owner, err = pm.installedMetadata(requirement.Plugin)
				}
				if err != nil || !slices.Contains(owner.Capabilities, string(capability.Resource)) {
					return ownerUnavailable()
				}
				if _, err := config.GrantConnections(meta, owner); err != nil {
					return grantDenied()
				}
				if err := visit(owner); err != nil {
					return err
				}
			}
		}
		delete(visiting, meta.ID)
		done[meta.ID] = true
		return nil
	}
	return visit(root)
}

func (pm *pluginManager) startRequiredOwners(meta config.PluginMeta) error {
	if meta.Requires == nil || len(meta.Requires.Connections) == 0 {
		return nil
	}
	if pm.sharing == nil {
		return ownerUnavailable()
	}
	if err := pm.validateDependencies(meta); err != nil {
		return err
	}
	states, err := pm.readPluginStateJSON()
	if err != nil {
		return ownerUnavailable()
	}
	for _, req := range meta.Requires.Connections {
		opts := &LoadPluginOptions{dependencyOwner: true}
		for i := range states {
			if states[i].ID == req.Plugin {
				opts.ExistingState = &states[i]
				break
			}
		}
		if _, err := pm.LoadPlugin(req.Plugin, opts); err != nil {
			return ownerUnavailable()
		}
		pm.recordsMu.RLock()
		owner := pm.records[req.Plugin]
		ready := owner != nil && owner.Phase == lifecycle.PhaseRunning && slices.Contains(owner.Capabilities, capability.Resource)
		var grantErr error
		if ready {
			_, grantErr = config.GrantConnections(meta, owner.Metadata)
		}
		pm.recordsMu.RUnlock()
		if !ready {
			return ownerUnavailable()
		}
		if grantErr != nil {
			return grantDenied()
		}
	}
	return nil
}

func (pm *pluginManager) bindConnectionSharing(meta config.PluginMeta, backend plugintypes.PluginBackend) error {
	if meta.Requires == nil || len(meta.Requires.Connections) == 0 {
		return nil
	}
	if pm.sharing == nil {
		return ownerUnavailable()
	}
	resources, ok := pm.sharing.resources.(connshare.Resources)
	if !ok {
		return ownerUnavailable()
	}
	raw, err := backend.Dispense("lifecycle")
	if err != nil {
		return ownerUnavailable()
	}
	client, ok := raw.(*sdklifecycle.Client)
	if !ok {
		return ownerUnavailable()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	info, err := client.GetInfo(ctx)
	if err != nil || info.GetPluginId() != meta.ID || info.GetHostConnectionsVersion() != hostconnections.Version {
		return ownerUnavailable()
	}
	service := connshare.New(meta.ID, resources, pm.sharing.boundary)
	stop, err := client.ServeHostConnections(ctx, service)
	if err != nil {
		service.Close()
		return err
	}
	pm.sharing.mu.Lock()
	old := pm.sharing.processes[meta.ID]
	pm.sharing.processes[meta.ID] = &sharingProcess{service: service, stop: stop}
	pm.sharing.mu.Unlock()
	if old != nil {
		old.service.Close()
		old.stop()
	}
	return nil
}

func (pm *pluginManager) retireConnectionSharing(id string) {
	pm.detachConnectionSharing(id).stop()
}

func (pm *pluginManager) detachConnectionSharing(id string) callbackServer {
	if pm.sharing == nil {
		return nil
	}
	pm.sharing.mu.Lock()
	own := pm.sharing.processes[id]
	delete(pm.sharing.processes, id)
	others := make([]*sharingProcess, 0, len(pm.sharing.processes))
	for _, process := range pm.sharing.processes {
		others = append(others, process)
	}
	pm.sharing.mu.Unlock()
	if own != nil {
		own.service.Close()
	}
	for _, process := range others {
		process.service.RetireOwner(id)
	}
	if own == nil {
		return nil
	}
	return own.stop
}

func (pm *pluginManager) retireConnectionRoute(owner, connection string) {
	if pm.sharing == nil {
		return
	}
	pm.sharing.mu.Lock()
	processes := make([]*sharingProcess, 0, len(pm.sharing.processes))
	for _, process := range pm.sharing.processes {
		processes = append(processes, process)
	}
	pm.sharing.mu.Unlock()
	for _, process := range processes {
		process.service.RetireConnection(owner, connection)
	}
}

func (pm *pluginManager) ownerStates(ctx context.Context, owner string) ([]resource.BorrowableConnection, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	reader, ok := pm.sharing.resources.(interface {
		BorrowableConnections(string) []resource.BorrowableConnection
	})
	if !ok {
		return nil, ownerUnavailable()
	}
	return reader.BorrowableConnections(owner), nil
}

// beginDelegation is the tools controller's delegation.
func (pm *pluginManager) beginDelegation(ctx context.Context, consumer string, desc sdkaction.Descriptor, connection string) ([]byte, func(), error) {
	return pm.delegate(ctx, consumer, desc, connection, nil)
}

// beginPinnedDelegation is the hub's delegation. The call carries the instance of the owner's connection that the person approved
// it on (connshare.WithOwnerPin), and the grant is made on that instance or not at all: a call that carries none is refused.
func (pm *pluginManager) beginPinnedDelegation(ctx context.Context, consumer string, desc sdkaction.Descriptor, connection string) ([]byte, func(), error) {
	pinned, ok := connshare.OwnerPin(ctx)
	if !ok {
		return nil, nil, v2.DelegationNotActive()
	}
	return pm.delegate(ctx, consumer, desc, connection, &pinned)
}

// WatchBorrowedRoute answers a context that ends with ctx, or when consumer can no longer borrow connection of owner: the
// connection changes or stops, the owner or the consumer stops. A consumer that borrows nothing now answers an ended context.
func (pm *pluginManager) WatchBorrowedRoute(ctx context.Context, consumer, owner, connection string) context.Context {
	var process *sharingProcess
	if pm.sharing != nil {
		pm.sharing.mu.Lock()
		process = pm.sharing.processes[consumer]
		pm.sharing.mu.Unlock()
	}
	if process == nil {
		ended, cancel := context.WithCancel(ctx)
		cancel()
		return ended
	}
	return process.service.WatchRoute(ctx, owner, v2.AccessRoute{Connection: connection})
}

func (pm *pluginManager) delegate(ctx context.Context, consumer string, desc sdkaction.Descriptor, connection string, pinned *resource.Observation) ([]byte, func(), error) {
	if pm.sharing == nil {
		return nil, nil, ownerUnavailable()
	}
	pm.sharing.mu.Lock()
	process := pm.sharing.processes[consumer]
	pm.sharing.mu.Unlock()
	if process == nil {
		return nil, nil, ownerUnavailable()
	}
	pm.recordsMu.RLock()
	source := pm.records[consumer]
	owner := pm.records[desc.ConnectionOwner]
	if source == nil || owner == nil || source.Phase != lifecycle.PhaseRunning || owner.Phase != lifecycle.PhaseRunning {
		pm.recordsMu.RUnlock()
		return nil, nil, ownerUnavailable()
	}
	consumerMeta, ownerMeta := source.Metadata, owner.Metadata
	consumerDeclaration, consumerErr := json.Marshal(consumerMeta.Requires)
	ownerDeclaration, ownerErr := json.Marshal(ownerMeta.Exports)
	pm.recordsMu.RUnlock()
	if consumerErr != nil || ownerErr != nil {
		return nil, nil, grantDenied()
	}
	grant, err := config.GrantConnections(consumerMeta, ownerMeta)
	if err != nil {
		return nil, nil, grantDenied()
	}
	validate := func() error {
		pm.sharing.mu.Lock()
		current := pm.sharing.processes[consumer] == process
		pm.sharing.mu.Unlock()
		pm.recordsMu.RLock()
		current = current && pm.records[consumer] == source && pm.records[desc.ConnectionOwner] == owner && source.Phase == lifecycle.PhaseRunning && owner.Phase == lifecycle.PhaseRunning
		currentConsumer, consumerErr := json.Marshal(source.Metadata.Requires)
		currentOwner, ownerErr := json.Marshal(owner.Metadata.Exports)
		pm.recordsMu.RUnlock()
		current = current && consumerErr == nil && ownerErr == nil && bytes.Equal(currentConsumer, consumerDeclaration) && bytes.Equal(currentOwner, ownerDeclaration)
		if !current {
			return ownerUnavailable()
		}
		states, err := pm.ownerStates(ctx, desc.ConnectionOwner)
		if err != nil {
			return ownerUnavailable()
		}
		index := slices.IndexFunc(states, func(state resource.BorrowableConnection) bool {
			return state.ID == connection
		})
		if index < 0 || !states[index].Started {
			return connectionNotStarted()
		}
		return nil
	}
	// A read declaration only narrows the manifest grant; no effect expands it.
	return process.service.Begin(ctx, desc.ConnectionOwner, v2.AccessRoute{Connection: connection}, grant, desc.Effect == sdkaction.EffectRead, pinned, validate)
}

// BorrowedConnections is a sanitized, grant-aware owner inventory for relay presentation.
func (pm *pluginManager) BorrowedConnections(ctx context.Context, consumer, owner string, startedOnly bool) ([]types.Connection, error) {
	if pm.sharing == nil {
		return nil, ownerUnavailable()
	}
	pm.recordsMu.RLock()
	source, provider := pm.records[consumer], pm.records[owner]
	if source == nil || provider == nil || source.Phase != lifecycle.PhaseRunning || provider.Phase != lifecycle.PhaseRunning {
		pm.recordsMu.RUnlock()
		return nil, ownerUnavailable()
	}
	_, err := config.GrantConnections(source.Metadata, provider.Metadata)
	consumerDecl, consumerErr := json.Marshal(source.Metadata.Requires)
	ownerDecl, ownerErr := json.Marshal(provider.Metadata.Exports)
	pm.recordsMu.RUnlock()
	if consumerErr != nil || ownerErr != nil {
		return nil, grantDenied()
	}
	if err != nil {
		return nil, grantDenied()
	}
	states, err := pm.ownerStates(ctx, owner)
	if err != nil {
		return nil, fmt.Errorf("owner inventory unavailable: %w", err)
	}
	pm.recordsMu.RLock()
	current := pm.records[consumer] == source && pm.records[owner] == provider && source.Phase == lifecycle.PhaseRunning && provider.Phase == lifecycle.PhaseRunning
	currentConsumer, consumerErr := json.Marshal(source.Metadata.Requires)
	currentOwner, ownerErr := json.Marshal(provider.Metadata.Exports)
	pm.recordsMu.RUnlock()
	if !current || consumerErr != nil || ownerErr != nil || !bytes.Equal(consumerDecl, currentConsumer) || !bytes.Equal(ownerDecl, currentOwner) {
		return nil, ownerUnavailable()
	}
	out := make([]types.Connection, 0, len(states))
	for _, state := range states {
		if !startedOnly || state.Started {
			out = append(out, types.Connection{ID: state.ID, Name: state.Name})
		}
	}
	return out, nil
}
