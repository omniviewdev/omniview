package plugin

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	goplugin "github.com/hashicorp/go-plugin"
	"google.golang.org/grpc"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	"github.com/omniviewdev/plugin-sdk/pkg/credential/protocol"
)

// A plugin whose installed manifest declares the credential capability is bound to the host before any controller
// starts: the host negotiates the capability, pins the plugin's declarations to the installed plugin and serves the
// SDK's authenticated callback service from its credential registry (package credentialhost), one generation of the
// registry for each bind. Before a connection of a bound plugin is started the host attaches the set of its credential
// sources to the plugin (credential_attach.go). Nothing creates a binding yet and no lease source is wired, so that set
// is empty, every call of a bound plugin is refused with the permission-denied class, and a plugin that cannot be bound
// is not run. Nothing the plugin says in this exchange (its declarations, the text of an error) is logged or stored: a
// failure carries a fixed reason code and nothing else.
//
// The manifest is the source of truth, and the only one. It is the host's own installed data, so what a process
// advertises when it runs cannot widen what the installed plugin was declared to do, and the host does nothing of this
// for a plugin that does not declare the capability: it is not launched with a transport for it, dispensed a client of
// it, or asked anything about it. It is launched and spoken to as it was before the host could bind one.

// credentialBindTimeout bounds the whole of a credential bind: its negotiation, the pin of the plugin's declarations
// and the handshake of the callback service.
const credentialBindTimeout = 10 * time.Second

// declaresCredential reports whether the installed manifest of a plugin declares the credential capability.
func declaresCredential(metadata config.PluginMeta) bool {
	return slices.Contains(metadata.Capabilities, credential.PluginID)
}

// credentialLaunch adds what a process needs to be bound to the host to the plugin set and the dial options its client
// is made with when the installed manifest of the plugin declares the credential capability, and returns both as it was
// given them when it does not.
//
// The transport is one for each process and is never shared or reused: the plugin set dispenses its client, and the dial
// option observes the lifetime of the process's primary connection, which the SDK's authenticated bind requires of the
// very same instance.
func credentialLaunch(
	metadata config.PluginMeta, plugins map[int]goplugin.PluginSet, dial []grpc.DialOption,
) (map[int]goplugin.PluginSet, []grpc.DialOption) {
	if !declaresCredential(metadata) {
		return plugins, dial
	}
	transport := new(credential.Plugin)
	accepted := plugintypes.AcceptedProtocols()
	for number, set := range plugins {
		if accepted.Contains(number) {
			set[credential.PluginID] = transport
		}
	}
	return plugins, append(dial, transport.GRPCDialOption())
}

// credentialClient is what a bind uses of the SDK's host-side client of one plugin process (*credential.PluginClient).
type credentialClient interface {
	Negotiate(ctx context.Context, supported []protocol.Feature) ([]protocol.Feature, error)
	Declarations(ctx context.Context, owner string) (credential.Inventory, error)
	ServeCredentials(ctx context.Context, service credential.HostService) (func(), error)
	AttachSources(ctx context.Context, connection string, revision uint64, sources []credential.SourceRef) error
}

var _ credentialClient = (*credential.PluginClient)(nil)

// credentialOffer is what the host offers a plugin: the material and the host callback, which the SDK requires of both
// peers before it binds, and the slots, whose sources the host attaches before it starts a connection. No other role is
// offered because the host issues and imports nothing yet, and no prompt is offered because the host has no surface to
// present one.
func credentialOffer() []protocol.Feature {
	return []protocol.Feature{protocol.FeatureMaterial, protocol.FeatureHostCallback, protocol.FeatureSlots}
}

// credentialReason is why a credential bind failed, or why the stop of a retired one did. It is one of the codes below
// and nothing else.
type credentialReason string

const (
	// bindUnavailable: the plugin's manifest declares the capability but the host holds no client for it.
	bindUnavailable credentialReason = "credential_unavailable"
	// bindNegotiationRefused: the plugin and the host could not agree on the capability, or the plugin does not serve it.
	bindNegotiationRefused credentialReason = "credential_negotiation_refused"
	// bindDeclarationsRefused: the host did not accept the plugin's declarations as those of the installed plugin.
	bindDeclarationsRefused credentialReason = "credential_declarations_refused"
	// bindRefused: the plugin or the host refused the callback service, or its handshake failed.
	bindRefused credentialReason = "credential_bind_refused"
	// bindTimedOut: an answer did not come in time, so that the plugin may have bound even though the host does
	// not know it.
	bindTimedOut credentialReason = "credential_bind_timed_out"
	// stopPanicked: the stop of a retired bind panicked. The host recovers it and keeps nothing of what was raised.
	stopPanicked credentialReason = "credential_stop_panicked"
)

// credentialBindError is the failure of a credential bind: a fixed sentence and its reason code. It holds nothing the
// plugin said, and no error of the SDK: the load that fails with it keeps this text as the cause on the plugin's page.
type credentialBindError struct{ reason credentialReason }

func (e *credentialBindError) Error() string {
	return "The credential capability of the plugin could not be bound to Omniview (" + string(e.reason) + ")."
}

// Timeout reports that the bind ran out of time, which is what the cause of the failed load is read from.
func (e *credentialBindError) Timeout() bool { return e.reason == bindTimedOut }

// credentialFailure is the error of a bind that failed for reason, as the load reports it.
func credentialFailure(id string, reason credentialReason) error {
	return apperror.Wrap(
		&credentialBindError{reason: reason}, apperror.TypePluginLoadFailed, http.StatusInternalServerError,
		"Failed to bind plugin credentials",
	).WithInstance(id)
}

// credentialRefusal is the failure of a step of the bind that the peer answered or did not answer with err. Only the
// kind of the answer is read from err (a deadline or not), never its text: the SDK has already reduced the plugin's
// answer to a gRPC class, and the host does not rely on that.
func credentialRefusal(id string, step credentialReason, err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return credentialFailure(id, bindTimedOut)
	}
	return credentialFailure(id, step)
}

// credentialProcess is the bind of one plugin process: the generation of the bind, the client it was made with (the
// process's only one: the SDK keeps the negotiation, the pin and the bind in it), the credential registry that serves
// the bind's callbacks, the stop of its callback service, the names of the slots the plugin declared (the declarations
// the bind pinned) and what the host has attached to its connections. attached is guarded by credentialBinds.mu.
type credentialProcess struct {
	generation  string
	client      credentialClient
	credentials *credentialhost.Generation
	stop        func()
	slots       map[string]struct{}
	attached    map[string]credentialAttachment
}

// credentialBinds holds the bind of every plugin process that has one. Its mutex guards the map and is never held
// across a call to a plugin or into a credential registry, whose locks are its own (package credentialhost).
type credentialBinds struct {
	mu        sync.Mutex
	processes map[string]credentialProcess
	// stopping counts the stops of retired binds that have not returned: only a test waits for it.
	stopping sync.WaitGroup
	// timeout is how long a bind may take. Zero is credentialBindTimeout: only a test holds another.
	timeout time.Duration
	// source is where the registry of each bind gets its leases. It is nil: nothing creates a binding yet, so the
	// registry refuses every call, as the callback service of a bind did before it had one. Only a test sets it.
	source credentialhost.LeaseSource
	// desired is what each connection of each plugin is to be bound to: plugin, connection, slot, credential. It is what the
	// attach of a start reads (credential_attach.go). Nothing writes it yet, so that in production every connection of a
	// plugin that declares slots is attached the empty set; only a test writes it. It is guarded by mu.
	desired map[string]map[string]map[string]credentialhost.CredentialID
}

func (b *credentialBinds) bindTimeout() time.Duration {
	if b.timeout > 0 {
		return b.timeout
	}
	return credentialBindTimeout
}

// bindCredential binds the plugin of a started process to the host, and does nothing for a plugin whose manifest does
// not declare the credential capability: nothing is detected, dispensed or asked for it. For one that does, the bind is
// required: a process that does not serve the capability, and any step that is refused or whose outcome is not known,
// fails the load (the SDK ends the plugin's side of such a bind and the process must go with it, so the caller shuts
// the process down). A backend that holds no client of the capability, as a built-in plugin's does not, fails it too.
func (pm *pluginManager) bindCredential(id string, metadata config.PluginMeta, backend plugintypes.PluginBackend) error {
	if !declaresCredential(metadata) {
		return nil
	}
	pm.retireCredential(id)

	raw, err := backend.Dispense(credential.PluginID)
	if err != nil {
		return credentialFailure(id, bindUnavailable)
	}
	client, ok := raw.(credentialClient)
	if !ok {
		return credentialFailure(id, bindUnavailable)
	}

	ctx, cancel := context.WithTimeout(context.Background(), pm.credentialBinds.bindTimeout())
	defer cancel()
	if _, err = client.Negotiate(ctx, credentialOffer()); err != nil {
		return credentialRefusal(id, bindNegotiationRefused, err)
	}
	// The owner is the plugin the host installed, never an identity the plugin states.
	inventory, err := client.Declarations(ctx, id)
	if err != nil {
		return credentialRefusal(id, bindDeclarationsRefused, err)
	}
	credentials := credentialhost.NewGeneration(id, pm.credentialBinds.source)
	stop, err := client.ServeCredentials(ctx, credentials)
	if err != nil {
		credentials.Close()
		return credentialRefusal(id, bindRefused, err)
	}

	pm.credentialBinds.mu.Lock()
	if pm.credentialBinds.processes == nil {
		pm.credentialBinds.processes = make(map[string]credentialProcess)
	}
	pm.credentialBinds.processes[id] = credentialProcess{
		generation: uuid.NewString(), client: client, credentials: credentials, stop: stop,
		slots: declaredCredentialSlots(inventory), attached: make(map[string]credentialAttachment),
	}
	pm.credentialBinds.mu.Unlock()
	return nil
}

// retireCredential ends the bind of the plugin's process, if it has one. The bind leaves the holder and its credential
// registry is closed first, and both are done when it returns: every later Get, Invalidate and Watch of the bind is
// refused, every reference of it is revoked and every watch of it has ended, and a Get that is parked before it is
// authorized, or inside a lease source, is refused when it goes on and the lease it was waiting for is wiped. Only then
// is the callback service stopped, which does not wait for the plugin.
//
// One window is left, and it must be closed before a lease source is wired: a Get that has already passed its re-check
// when the registry closes is still delivered, because the registry looks at nothing after that re-check and the SDK's own
// bind, which decides whether the SDK delivers the lease, is fenced only by the asynchronous stop below, a few
// microseconds later on an idle machine and with no bound. Nothing can be in that state while no lease source is wired.
//
// The stop runs on a goroutine of its own, because stopping the callback server of a process that is alive and does not
// answer (a stopped or wedged one, as opposed to a dead one) waits on the multiplexed connection until its keepalive
// gives the connection up, about 40 seconds: closing a stream does not end a read on it until the peer closes its end
// or the session dies. The goroutine ends then, or as soon as the process is killed, which every path that retires a
// bind goes on to do. Retiring twice is safe.
func (pm *pluginManager) retireCredential(id string) {
	pm.credentialBinds.mu.Lock()
	process, ok := pm.credentialBinds.processes[id]
	delete(pm.credentialBinds.processes, id)
	pm.credentialBinds.mu.Unlock()
	if !ok {
		return
	}
	process.credentials.Close()
	pm.credentialBinds.stopping.Add(1)
	go func() {
		defer pm.credentialBinds.stopping.Done()
		defer pm.containCredentialStop(id)
		process.stop()
	}()
}

// containCredentialStop keeps a panic in the stop of a retired bind from ending the host: the stop runs on a goroutine
// that no caller can recover. It records the fixed reason and nothing of what was raised.
func (pm *pluginManager) containCredentialStop(id string) {
	if recover() != nil {
		pm.logger.Errorw(pm.ctx, "credential bind stop failed", "pluginID", id, "reason", string(stopPanicked))
	}
}
