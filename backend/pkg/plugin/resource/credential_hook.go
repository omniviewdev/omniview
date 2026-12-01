package resource

import (
	"context"
	"errors"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// CredentialSources is what the plugin manager gives the controller so that no start of a connection reaches a plugin
// before the plugin holds the credential sources of that connection, and no profile change becomes visible to a plugin
// before the references of the sources it replaces are revoked. The controller knows nothing of what a source is: for a
// plugin that holds none (every plugin that does not declare the credential capability) a start asks one question,
// HoldsCredentialSources, and nothing else, and a profile change revokes nothing. A controller with no CredentialSources,
// which is what it has until SetCredentialSources gives it one, takes none of these steps.
type CredentialSources interface {
	// HoldsCredentialSources reports whether the connections of the plugin are attached credential sources. It makes no
	// call to the plugin or to the controller.
	HoldsCredentialSources(pluginID string) bool

	// AttachCredentialSources makes the credential sources of the connection current, and acknowledged by its plugin, or
	// says why it cannot. epoch is the lifecycle epoch the start is admitted under, which moves when the connection is
	// stopped or its profile is retired: a start under the epoch its sources were attached under finds them current, and
	// is not made to replace them (a replacement ends the sources of a client that is running).
	//
	// StartConnection calls it after it released the profile lock and before it asks the provider to start the
	// connection, for a plugin that holds credential sources and a connection that it lists, under the registration of
	// that start, so that it is the only call for its connection, with the start's context and with no lock of the
	// controller held: it may call the plugin. The provider is not asked to start the connection unless it returns nil.
	// It returns nil or a CredentialRefusalError; any other error is taken as ErrCredentialRequired, and no text of it is
	// kept. A refusal fails the start and does nothing else: the controller does not retire the plugin for it.
	AttachCredentialSources(ctx context.Context, pluginID, connectionID string, epoch uint64) error

	// RevokeCredentialSources revokes, in the host, every reference of the sources of the connections. It is called
	// before the plugin sees what retires them: a profile that is replaced or removed. It runs under profilesMu, as
	// the transaction does, so it makes no call to the plugin or the controller and does not wait for anything. It does
	// not keep connectionIDs.
	RevokeCredentialSources(pluginID string, connectionIDs []string)
}

// CredentialRefusalError is why the credential sources of a connection could not be made current: a class, and nothing a
// plugin said. The controller fails the start with the error of that class (UNAUTHORIZED or FORBIDDEN, with the text of
// the class) and never hands the refusal itself on.
type CredentialRefusalError uint8

const (
	// ErrCredentialRequired fails the start as UNAUTHORIZED: the plugin has no source of the connection that the host
	// could give it.
	ErrCredentialRequired CredentialRefusalError = iota + 1
	// ErrCredentialDenied fails the start as FORBIDDEN: the host refuses to bind the connection.
	ErrCredentialDenied
)

// Error is a fixed sentence of the class.
func (r CredentialRefusalError) Error() string {
	if r == ErrCredentialDenied {
		return "The credential sources of the connection were refused."
	}
	return "The credential sources of the connection are not available."
}

// SetCredentialSources installs the manager's CredentialSources. Registration occurs before plugin loading. The field is
// guarded by profilesMu, like the connection change hook beside it, and is read only under it.
func (c *controller) SetCredentialSources(sources CredentialSources) {
	c.profilesMu.Lock()
	defer c.profilesMu.Unlock()
	c.credentialSources = sources
}

// attachCredentialSources is the step of a start between its checks and the call to the provider. It returns nil when
// the plugin holds no credential sources, or the controller does not list the connection (a start of a connection that
// nobody listed is the provider's to answer, as it always was, and must not leave a trace in the manager); else it
// returns nil, the caller's own context error when the caller gave up, or the error of the class the refusal names (no
// text of the refusal reaches it). Call it with no lock held and under the registration of the start.
func (c *controller) attachCredentialSources(
	ctx context.Context, sources CredentialSources, pluginID, connectionID string, epoch uint64,
) error {
	if !sources.HoldsCredentialSources(pluginID) || !c.connectionListed(pluginID, connectionID) {
		return nil
	}
	attachErr := sources.AttachCredentialSources(ctx, pluginID, connectionID, epoch)
	if attachErr == nil {
		return nil
	}
	refusal := ErrCredentialRequired
	_ = errors.As(attachErr, &refusal)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if refusal == ErrCredentialDenied {
		return resourcev2.NewError("FORBIDDEN", "")
	}
	return resourcev2.NewError("UNAUTHORIZED", "")
}

// connectionListed reports whether the controller lists the connection of the plugin, as it does for a connection the
// plugin discovered and for one a profile created.
func (c *controller) connectionListed(pluginID, connectionID string) bool {
	c.connsMu.RLock()
	defer c.connsMu.RUnlock()
	connections := c.connections[pluginID]
	for i := range connections {
		if connections[i].ID == connectionID {
			return true
		}
	}
	return false
}

// revokeCredentialSources tells the manager which connections a profile change turns away from their plugin, before the
// plugin sees the change. Caller holds profilesMu, which guards the hook field.
func (c *controller) revokeCredentialSources(pluginID string, connections []string) {
	if sources := c.credentialSources; sources != nil && len(connections) != 0 {
		sources.RevokeCredentialSources(pluginID, connections)
	}
}
