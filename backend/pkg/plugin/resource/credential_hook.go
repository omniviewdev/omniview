package resource

import (
	"context"
	"errors"
	"maps"
	"slices"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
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

	// CredentialSourcesAttachment says what AttachCredentialSources would do for the connection under epoch, without doing
	// it. It makes no call to the plugin or the controller. StartConnection asks it of a plugin that holds credential
	// sources, before the attach: a replacement ends the sources of a client of the connection that is running, so the
	// controller stops that client first, and the host's record of what it attached decides which connections the attach is
	// for (CredentialAttachment).
	CredentialSourcesAttachment(pluginID, connectionID string, epoch uint64) CredentialAttachment

	// AttachCredentialSources makes the credential sources of the connection current, and acknowledged by its plugin, or
	// says why it cannot. epoch is the lifecycle epoch the start is admitted under, which moves when the connection is
	// stopped or its profile is retired: a start under the epoch its sources were attached under finds them current, and
	// is not made to replace them (a replacement ends the sources of a client that is running).
	//
	// StartConnection calls it after it released the profile lock and before it asks the provider to start the
	// connection, for a plugin that holds credential sources and a connection that it lists or that the host has sources
	// for or binds some to, under the registration of that start, so that it is the only call for its connection, with the
	// start's context and with no lock of the controller held: it may call the plugin. The provider is not asked to start
	// the connection unless it returns nil. It returns nil or a CredentialRefusalError; any other error is taken as
	// ErrCredentialRequired, and no text of it is kept. A refusal fails the start and does nothing else: the controller
	// does not retire the plugin for it.
	AttachCredentialSources(ctx context.Context, pluginID, connectionID string, epoch uint64) error

	// RevokeCredentialSources revokes, in the host, every reference of the sources of the connections. It is called
	// before the plugin sees what retires them: a profile that is replaced or removed, a configuration that the plugin
	// changed itself, or sources that the plugin has lost and the host took for current. It runs under profilesMu where a
	// transaction calls it, so it makes no call to the plugin or the controller and does not wait for anything. It does
	// not keep connectionIDs.
	RevokeCredentialSources(pluginID string, connectionIDs []string)
}

// CredentialAttachment is what attaching the credential sources of a connection for a start would do to what its plugin
// holds. The controller reads it to decide whether to stop the connection first, and which connections to attach.
type CredentialAttachment uint8

const (
	// CredentialAttachmentNone: the attach sends the plugin the empty set where the host holds none or an empty one, or is
	// refused, or has no bind to be made to. No client that is running holds anything of it, so nothing is stopped, and a
	// connection that nobody lists is left to its provider, as it always was. Every connection of a plugin with nothing
	// bound is in this state whatever its epoch does, which is what keeps such a plugin as it was.
	CredentialAttachmentNone CredentialAttachment = iota
	// CredentialAttachmentCurrent: a set that binds a credential is on record, attached under this epoch to what the
	// connection is bound to now. The attach leaves it alone: the plugin is taken to hold it.
	CredentialAttachmentCurrent
	// CredentialAttachmentReplaced: the attach sends the plugin a set that binds a credential, or a set in place of one that
	// did. The SDK ends the sources of a client of the connection that is running with the set they came from, so the
	// connection is stopped before the attach, whatever the connection's list says.
	CredentialAttachmentReplaced
)

// unauthorizedCode is the class of a start that fails for want of a credential the plugin could use: the plugin answers it when
// it has no source for the client it makes, and the host answers it for a connection whose sources could not be attached.
const unauthorizedCode = "UNAUTHORIZED"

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

// attachCredentialSources is the step of a start between its checks and the call to the provider. It does nothing for a
// plugin that holds no credential sources, and for a connection that the controller does not list when the host holds no
// sources for it and binds none (a start of a connection that nobody listed is the provider's to answer, as it always was,
// and must not leave a trace in the manager). A connection that the controller does not list but the host holds sources
// for, or binds some to, is attached all the same: the list can be empty because a load failed, and the plugin holds, and
// the host serves, whatever was attached before.
//
// When the attach would replace sources that a client of the connection may be running on, that client is stopped first
// (stopRunningGeneration), which moves the lifecycle epoch: the epoch the start goes on under is returned, with an error
// that is the stop's own when it failed. It also returns what the attach was, as the manager said before it
// (CredentialSourcesAttachment). Current: the host took the plugin to hold the connection's sources already and the attach
// left them alone, so a plugin that then fails the start as unauthorized has lost them (dropBelievedCredentialSources).
// Replaced: the attach sent a set, and the record of the set that it replaced is forgotten. What the plugin took the new one
// under is not known until it answers the start, which records it (rememberCredentialAttachment). The error is nil, the
// caller's own context error when the caller gave up, or the error of the class the refusal names (no text of the refusal
// reaches it). Call it with no lock held and under the registration of the start.
func (c *controller) attachCredentialSources(
	ctx context.Context, sources CredentialSources, generation *pluginState, provider resourcev2.ConnectionLifecycle,
	pluginID, connectionID string, epoch uint64,
) (uint64, CredentialAttachment, error) {
	if !sources.HoldsCredentialSources(pluginID) {
		return epoch, CredentialAttachmentNone, nil
	}
	attachment := sources.CredentialSourcesAttachment(pluginID, connectionID, epoch)
	if attachment == CredentialAttachmentNone && !c.connectionListed(pluginID, connectionID) {
		return epoch, attachment, nil
	}
	if attachment == CredentialAttachmentReplaced {
		var stopErr error
		if epoch, stopErr = c.stopRunningGeneration(ctx, generation, provider, pluginID, connectionID, epoch); stopErr != nil {
			return epoch, attachment, stopErr
		}
	}
	attachErr := sources.AttachCredentialSources(ctx, pluginID, connectionID, epoch)
	if attachment == CredentialAttachmentReplaced {
		c.forgetCredentialAttachments(pluginID, []string{connectionID})
	}
	if attachErr != nil {
		return epoch, attachment, credentialRefusal(ctx, attachErr)
	}
	return epoch, attachment, nil
}

// credentialRefusal is the error of the class that a failed attach of credential sources names, or the caller's own context
// error when the caller gave up. No text of attachErr reaches it.
func credentialRefusal(ctx context.Context, attachErr error) error {
	refusal := ErrCredentialRequired
	_ = errors.As(attachErr, &refusal)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if refusal == ErrCredentialDenied {
		return resourcev2.NewError("FORBIDDEN", "")
	}
	return resourcev2.NewError(unauthorizedCode, "")
}

// connectionListed reports whether the controller lists the connection of the plugin, as it does for a connection the plugin
// discovered and for one a profile created.
func (c *controller) connectionListed(pluginID, connectionID string) bool {
	c.connsMu.RLock()
	defer c.connsMu.RUnlock()
	return slices.ContainsFunc(c.connections[pluginID], func(connection types.Connection) bool {
		return connection.ID == connectionID
	})
}

// stopRunningGeneration stops the native generation of the connection when the plugin has one, or cannot say whether it
// has, before the attach replaces the sources that generation was made from. The SDK does not redirect a running client to
// a new set: it ends the client's sources, and a start that finds the client running joins it and answers connected.
//
// It is the stop of StopConnection (the same fence, the same call to the provider, the same events) under the registration
// of the start, which holds the connection against every other start and stop of it and every profile transaction of the
// plugin, and with no lock of the controller held across the calls to the plugin. The stop moves the lifecycle epoch of the
// connection before the plugin is asked, so the epoch the start goes on under is returned, with the stop's own error when
// it failed. A stop that fails fails the start and nothing is attached or revoked: the plugin may still run the generation
// on the set it holds, which is the set the host serves, and the next start stops it again before it attaches anything.
func (c *controller) stopRunningGeneration(
	ctx context.Context, generation *pluginState, provider resourcev2.ConnectionLifecycle,
	pluginID, connectionID string, epoch uint64,
) (uint64, error) {
	if !c.generationMayRun(ctx, provider, pluginID, connectionID) {
		return epoch, nil
	}
	c.retireConnectionCalls(pluginID, connectionID)
	stopErr := c.stopFromStart(ctx, provider, pluginID, connectionID)
	c.pluginsMu.RLock()
	moved := generation.connectionLifecycleEpoch[connectionID]
	c.pluginsMu.RUnlock()
	if stopErr == nil {
		stopErr = c.checkBorrowableStart(ctx, pluginID, connectionID, generation, moved)
	}
	return moved, stopErr
}

// stopFromStart is the stop of a connection that runs inside its own start: the part of StopConnection after the call is
// registered and the profile lock is let go.
func (c *controller) stopFromStart(
	ctx context.Context, provider resourcev2.ConnectionLifecycle, pluginID, connectionID string,
) error {
	releaseObservation, err := c.fenceStoppedRoute(pluginID, connectionID)
	if err != nil {
		return err
	}
	defer releaseObservation()
	_, err = c.stopNative(ctx, provider, pluginID, connectionID)
	return err
}

// generationMayRun reports whether the plugin may have a native generation of the connection: it says that one is
// registered or starting, or it cannot be asked (the provider reports no readiness, or the call fails). Only a plain "no"
// is a no, which is the plugin's own account of its registry (readiness means registration, never network health): a stop of
// a connection that is not running changes nothing in the plugin, so a doubt costs a stop and nothing more. A connection
// that the plugin does not have has no generation.
func (c *controller) generationMayRun(
	ctx context.Context, provider resourcev2.ConnectionLifecycle, pluginID, connectionID string,
) bool {
	readiness, ok := provider.(resourcev2.ConnectionReadinessProvider)
	if !ok {
		return true
	}
	raw, err := c.getProvider(pluginID)
	if err != nil {
		return true
	}
	features, err := c.providerFeatures(ctx, pluginID, raw)
	if err != nil || !features.Has(resourcev2.FeatureConnectionReadiness) {
		return true
	}
	answer, err := readiness.GetConnectionStatus(ctx, connectionID)
	if err != nil {
		return resourcev2.ErrorCode(err) != "NOT_FOUND"
	}
	return answer.Status != types.ConnectionStatusDisconnected && answer.Status != types.ConnectionStatusFailed
}

// rememberCredentialAttachment records the client configuration that the credential sources of a connection were attached
// under: the connection that the plugin answered a start with, which is what its client was made from. It is never the
// controller's own list entry, which the plugin may be ahead of (a configuration it changed and the host has not been told
// of). A start that attached the sources has just forgotten the record of the set it replaced, and one that found them current
// records only where the host has none (the start that attached them did not end in an answer): the answer of a start that left
// the sources alone says what the plugin is now, so it is never put over a record there is, which would hide a change that the
// next refresh owes a revoke for. A start that answers no configuration records none: a watch refresh then finds nothing to
// compare and revokes nothing for the connection, and a load judges it by the list, as it did before sources were recorded. The
// record lasts as long as the generation of the plugin and the sources are not revoked. A load or a watch refresh judges the
// sources by it (credentialRetirements): what the plugin lists later is compared with what the sources were attached under, and
// not with the controller's list, which a failed load or refresh empties while the plugin goes on running its clients.
func (c *controller) rememberCredentialAttachment(pluginID string, generation *pluginState, connection types.Connection) {
	configured := resourcev2.CloneConnection(connection)
	c.pluginsMu.Lock()
	defer c.pluginsMu.Unlock()
	if c.plugins[pluginID] != generation {
		return
	}
	if generation.credentialConfigs == nil {
		generation.credentialConfigs = make(map[string]types.Connection)
	}
	if _, recorded := generation.credentialConfigs[connection.ID]; !recorded {
		generation.credentialConfigs[connection.ID] = configured
	}
}

// forgetCredentialAttachments drops the records of connections whose sources were revoked, or whose attach failed.
func (c *controller) forgetCredentialAttachments(pluginID string, connectionIDs []string) {
	c.pluginsMu.Lock()
	defer c.pluginsMu.Unlock()
	if state := c.plugins[pluginID]; state != nil {
		for _, id := range connectionIDs {
			delete(state.credentialConfigs, id)
		}
	}
}

// attachedCredentialConfigs is the records of the plugin, which the caller may read and never change.
func (c *controller) attachedCredentialConfigs(pluginID string) map[string]types.Connection {
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	state := c.plugins[pluginID]
	if state == nil || len(state.credentialConfigs) == 0 {
		return nil
	}
	return maps.Clone(state.credentialConfigs)
}

// credentialAttachmentsAgainst judges the records of the plugin by what it lists now: the connections that it no longer
// lists or lists configured otherwise than their sources were attached under (stale, sorted), and the ones it lists as
// they were (unchanged).
func credentialAttachmentsAgainst(attached map[string]types.Connection, listed []types.Connection) ([]string, map[string]bool) {
	unchanged := make(map[string]bool, len(attached))
	for _, connection := range listed {
		if config, ok := attached[connection.ID]; ok && resourcev2.SameConnectionClientConfig(config, connection) {
			unchanged[connection.ID] = true
		}
	}
	var stale []string
	for id := range attached {
		if !unchanged[id] {
			stale = append(stale, id)
		}
	}
	slices.Sort(stale)
	return stale, unchanged
}

// credentialRetirements is, for the caller that holds profilesMu, the connections of a load whose credential sources are
// revoked and whose routes are retired. It starts from the ones the load found new or changed against the controller's list
// (retire), and judges them by what the sources were attached under. A failed load or refresh empties the list while the
// plugin runs on, so the next load finds every connection new: a connection that the list lost, and whose sources were
// attached under the configuration it is listed with now, was not changed by the plugin, and its sources, and the client that
// runs on them, are not retired. A connection the plugin changed or dropped is retired though the list did not say so. The
// sources of a connection the host has attached none for are revoked as they were, which revokes nothing.
func (c *controller) credentialRetirements(pluginID string, before, loaded []types.Connection, retire []string) []string {
	if c.credentialSources == nil {
		return retire
	}
	attached := c.attachedCredentialConfigs(pluginID)
	if len(attached) == 0 {
		return retire
	}
	stale, unchanged := credentialAttachmentsAgainst(attached, loaded)
	listed := make(map[string]bool, len(before))
	for i := range before {
		listed[before[i].ID] = true
	}
	retired := make([]string, 0, len(retire)+len(stale))
	for _, id := range retire {
		if !listed[id] && unchanged[id] {
			continue
		}
		retired = append(retired, id)
	}
	for _, id := range stale {
		if !slices.Contains(retired, id) {
			retired = append(retired, id)
		}
	}
	return retired
}

// staleCredentialAttachments is, for the caller that holds profilesMu, the connections that the host holds credential
// sources for and that a watch refresh found the plugin changed or dropped. The plugin retires the sources of a connection
// whose configuration it changes itself, and nothing else tells the host.
func (c *controller) staleCredentialAttachments(pluginID string, listed []types.Connection) []string {
	if c.credentialSources == nil {
		return nil
	}
	attached := c.attachedCredentialConfigs(pluginID)
	if len(attached) == 0 {
		return nil
	}
	stale, _ := credentialAttachmentsAgainst(attached, listed)
	return stale
}

// dropBelievedCredentialSources is what a start does when the plugin fails it as unauthorized and the host took the plugin
// to hold the sources of the connection already (the attach left them alone): the plugin has lost them without telling the
// host, as it does when it changes the connection's configuration itself, and every start would go on failing on a set that
// the host takes for current. The host drops its belief: the references are revoked and the record is forgotten, so that
// the next start attaches a set again, under a greater revision. This start fails as the plugin answered. The plugin of
// another generation is left alone.
func (c *controller) dropBelievedCredentialSources(
	sources CredentialSources, believed bool, generation *pluginState, pluginID, connectionID, code string,
) {
	if !believed || code != unauthorizedCode {
		return
	}
	c.pluginsMu.RLock()
	current := c.plugins[pluginID] == generation
	c.pluginsMu.RUnlock()
	if !current {
		return
	}
	sources.RevokeCredentialSources(pluginID, []string{connectionID})
	c.forgetCredentialAttachments(pluginID, []string{connectionID})
}

// revokeCredentialSources tells the manager which connections a profile change, or a configuration that the plugin changed
// itself, turns away from their plugin, before the plugin sees the change where it can. Caller holds profilesMu, which
// guards the hook field.
func (c *controller) revokeCredentialSources(pluginID string, connections []string) {
	if sources := c.credentialSources; sources != nil && len(connections) != 0 {
		sources.RevokeCredentialSources(pluginID, connections)
		c.forgetCredentialAttachments(pluginID, connections)
	}
}
