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
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	"github.com/omniviewdev/plugin-sdk/pkg/credential/protocol"
)

// A plugin whose installed manifest declares the credential capability is bound to the host before any controller
// starts: the host negotiates the capability, pins the plugin's declarations to the installed plugin and serves the
// SDK's authenticated callback service, which answers every call with the permission-denied class. The host keeps no
// source, lease or prompt surface yet, so a bound plugin can reach nothing, and a plugin that cannot be bound is not
// run. Nothing the plugin says in this exchange (its declarations, the text of an error) is logged or stored: a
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
}

var _ credentialClient = (*credential.PluginClient)(nil)

// credentialOffer is what the host offers a plugin: the material and the host callback, which the SDK requires of both
// peers before it binds, and nothing else. No role is offered because the host issues, imports and attaches nothing yet,
// and no prompt is offered because the host has no surface to present one.
func credentialOffer() []protocol.Feature {
	return []protocol.Feature{protocol.FeatureMaterial, protocol.FeatureHostCallback}
}

// credentialDenied is the callback service of every bind. The host holds no credential for a plugin to read, no
// reference to invalidate or watch and no challenge to present, so it refuses each call with the permission-denied
// class. The SDK sends the plugin that class and nothing of the error's text.
type credentialDenied struct{}

func (credentialDenied) denial() error { return status.Error(codes.PermissionDenied, "") }

func (d credentialDenied) Get(context.Context, []byte) (credential.Lease, error) {
	return credential.Lease{}, d.denial()
}

func (d credentialDenied) Invalidate(context.Context, []byte, []byte, uint64, credential.RejectionReason) error {
	return d.denial()
}

func (d credentialDenied) Watch(context.Context, []byte) (credential.Replacement, credential.ReplacementStream, error) {
	return credential.Replacement{}, nil, d.denial()
}

func (d credentialDenied) Prompt(context.Context, string, credential.Prompt) (credential.PromptDisposition, error) {
	return "", d.denial()
}

// credentialReason is why a credential bind failed. It is one of the codes below and nothing else.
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
// process's only one: the SDK keeps the negotiation, the pin and the bind in it) and the stop of its callback service.
type credentialProcess struct {
	generation string
	client     credentialClient
	stop       func()
}

// credentialBinds holds the bind of every plugin process that has one. Its mutex guards the map and is never held
// across a call to a plugin.
type credentialBinds struct {
	mu        sync.Mutex
	processes map[string]credentialProcess
	// stopping counts the stops of retired binds that have not returned: only a test waits for it.
	stopping sync.WaitGroup
	// timeout is how long a bind may take. Zero is credentialBindTimeout: only a test holds another.
	timeout time.Duration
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
	if _, err = client.Declarations(ctx, id); err != nil {
		return credentialRefusal(id, bindDeclarationsRefused, err)
	}
	stop, err := client.ServeCredentials(ctx, credentialDenied{})
	if err != nil {
		return credentialRefusal(id, bindRefused, err)
	}

	pm.credentialBinds.mu.Lock()
	if pm.credentialBinds.processes == nil {
		pm.credentialBinds.processes = make(map[string]credentialProcess)
	}
	pm.credentialBinds.processes[id] = credentialProcess{generation: uuid.NewString(), client: client, stop: stop}
	pm.credentialBinds.mu.Unlock()
	return nil
}

// retireCredential ends the bind of the plugin's process, if it has one: the bind leaves the holder at once and its
// callback service is stopped, so that the plugin is left with nothing to call. It does not wait for the plugin. The
// stop runs on a goroutine of its own, because stopping the callback server of a process that is alive and does not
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
	pm.credentialBinds.stopping.Add(1)
	go func() {
		defer pm.credentialBinds.stopping.Done()
		process.stop()
	}()
}
