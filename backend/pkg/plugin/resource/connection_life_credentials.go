package resource

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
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
	// changed itself, or sources that the plugin has lost and the host took for current. It runs under a profile lock where a
	// transaction calls it, so it makes no call to the plugin, and none to the controller but the read of whether a
	// connection runs (ConnectionStarted), and does not wait for anything. It does not keep connectionIDs.
	RevokeCredentialSources(pluginID string, connectionIDs []string)
}

// CredentialBinder is what a CredentialSources may also be, as the plugin manager's is: the controller asks it three things that
// the interface above does not, and does not ask them of a CredentialSources that is not one (a test's fake).
type CredentialBinder interface {
	// BindsCredentialSources reports whether the host binds credentials to the connection of the plugin. A start of such a
	// connection is attached whether or not the controller lists it, so that a binding that the host refuses fails the start
	// at the attach and the start does not go on to a plugin that holds the set the connection had. It reads the host's own
	// table, and makes no call to the plugin or to the controller.
	BindsCredentialSources(pluginID, connectionID string) bool

	// ForgetCredentialBindings removes the bindings of a connection that was removed. The controller calls it once the removal
	// is made and the profile lock is let go, with no lock of the controller held, and with a context that does not end with
	// the caller's. It answers nothing: a removal that cannot be made now (the credential store cannot be read) is owed, and is
	// made before the host starts a connection of that ID again or reads or changes the plugin's bindings, so that a connection
	// created under the ID never starts on what the removed one was bound to.
	ForgetCredentialBindings(ctx context.Context, pluginID, connectionID string)

	// LoadCredentialBindings makes the host's bindings of the connection known to the start that is about to be made of it, and
	// says whether the start may go on: it reads the credential records, so the controller calls it before it registers the start,
	// with no lock of its own held and no registration, and never from a path that holds either. A start that it refuses is a
	// start whose connection the host could not find out the bindings of (or whose bindings it cannot serve), and fails as the
	// attach that refuses it would, with the class of its error (ErrCredentialRequired, ErrCredentialDenied): nothing is
	// attached or stopped for it and the provider is not asked. It answers the context's own error when the caller gave up.
	LoadCredentialBindings(ctx context.Context, pluginID, connectionID string) error
}

// TargetRefusal is why the host refused a use of a connection's credential for the target that its plugin reported, as the controller
// tells it to the person.
type TargetRefusal uint8

const (
	// TargetNotRefused: the host refused no use of the connection's credential for its target.
	TargetNotRefused TargetRefusal = iota
	// TargetRefusedByPin: the credential was approved for another server than the one that the connection points at now, which a person
	// approves again by binding the credential to the connection again.
	TargetRefusedByPin
	// TargetRefusedByAudience: the issuer made the credential for other servers than the one that the connection points at, or the plugin
	// reported none. Binding it again does not change what the issuer attested.
	TargetRefusedByAudience
)

// CredentialRefusals is what a CredentialSources may also be, as the plugin manager's is: what the controller asks of a start that its
// plugin failed as forbidden, to tell the person what the host knows of why, and does not ask of a CredentialSources that is not one.
type CredentialRefusals interface {
	// TakeTargetRefusal says whether the host refused, since the attach of the start that is ending, a use of a credential of the
	// connection because the target that its plugin reported is not one that the credential was approved for (the connection now
	// points at another server), and why, and forgets the refusal, so that it is told of once. The plugin was told that access is
	// required, which is all that the SDK lets a host say to it, and fails its start as forbidden; the host is what knows better. It
	// reads the host's own table, and makes no call to the plugin or to the controller.
	TakeTargetRefusal(pluginID, connectionID string) TargetRefusal
	// TakeUnusableCredential says whether, since the attach of the start that is ending, a credential of the connection could not be
	// served at a use of it for a reason that no start of the plugin ends: its issuer refused for good, an input that it is made from is
	// gone or was rejected, the issuer needs a person's sign-in or access of its own, no credential is configured under the id that the
	// connection is bound to, or the keychain that holds it is locked. The plugin was told that a credential is required, which is all
	// that the SDK lets a host say to it, and fails its start as unauthorized or forbidden: the host is what knows better. It forgets
	// the refusal, so that it is told of once, and reads the host's own table, as TakeTargetRefusal does.
	TakeUnusableCredential(pluginID, connectionID string) bool
}

// CredentialStops is what a CredentialSources may also be, as the plugin manager's is: the controller tells it that a connection was stopped.
type CredentialStops interface {
	// ConnectionStopped says that the host stopped the connection (StopConnection): it does not run any more, and the set of credential
	// sources that was attached to it holds nothing that a running connection serves, so that a credential that only it held is read by
	// no connection of the plugin. A plain stop revokes nothing, and the set stays attached until the next start replaces it. It is
	// called with the connection's registration held and none of the controller's locks, and makes no call to the plugin.
	ConnectionStopped(pluginID, connectionID string)
}

// credentialStops is the hook's notice of stopped connections. It is nil for a hook that does not take it.
func (l *connectionLife) credentialStops() CredentialStops {
	sources, _ := l.nativeHooks.installed()
	stops, _ := sources.(CredentialStops)
	return stops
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

// forbiddenCode is the class of a start that fails for want of an access that the plugin was refused: the plugin answers it when the
// host tells it that access is required.
const forbiddenCode = "FORBIDDEN"

// refusedTarget says whether a start that failed with the class code was failed by a refusal of the host's own: the host refused the use
// of the connection's credential for the target that the connection's plugin reported, and the plugin failed the start as forbidden
// (CredentialRefusals). It answers the class that the start is then told as, with the words of the host, and not as the plugin's access
// denied: apperror.CodeCredentialTargetMismatch, or apperror.CodeCredentialAudienceMismatch when the issuer's audience is what refused;
// and the empty string when it was not. Asking takes the refusal, so it is asked once, of a start that failed.
func refusedTarget(sources CredentialSources, pluginID, connectionID, code string) string {
	refusals, ok := sources.(CredentialRefusals)
	if !ok || code != forbiddenCode {
		return ""
	}
	switch refusals.TakeTargetRefusal(pluginID, connectionID) {
	case TargetRefusedByPin:
		return apperror.CodeCredentialTargetMismatch
	case TargetRefusedByAudience:
		return apperror.CodeCredentialAudienceMismatch
	case TargetNotRefused:
	}
	return ""
}

// refusedUnusable says whether a start that failed with the class code was failed by a credential that the host could not serve (see
// CredentialRefusals.TakeUnusableCredential): the plugin failed it as unauthorized, which asks a person to sign in to the connection, or
// as forbidden, and the cause is the credential and not the connection. Asking takes the refusal, so it is asked once, of a start that
// failed.
func refusedUnusable(sources CredentialSources, pluginID, connectionID, code string) bool {
	refusals, ok := sources.(CredentialRefusals)
	return ok && (code == unauthorizedCode || code == forbiddenCode) && refusals.TakeUnusableCredential(pluginID, connectionID)
}

// CredentialRefusalError is why the credential sources of a connection could not be made current: a class, and nothing a
// plugin said. The controller fails the start with the error of that class (UNAUTHORIZED, FORBIDDEN, CREDENTIAL_STORE_UNREADABLE,
// CREDENTIAL_RECORD_DAMAGED, CREDENTIAL_REMOVAL_LIST_UNUSABLE or CREDENTIAL_ISSUER_UNAVAILABLE, with the text of the class) and never
// hands the refusal itself on.
type CredentialRefusalError uint8

const (
	// ErrCredentialRequired fails the start as UNAUTHORIZED: the plugin has no source of the connection that the host
	// could give it.
	ErrCredentialRequired CredentialRefusalError = iota + 1
	// ErrCredentialDenied fails the start as FORBIDDEN: the host refuses to bind the connection.
	ErrCredentialDenied
	// ErrCredentialStoreUnreadable fails the start as CREDENTIAL_STORE_UNREADABLE: the host could not read the credential
	// store, so it cannot say what the connection is bound to, or serve it. Nothing a user can do at the connection ends it: the
	// store has to be readable again. It is told apart from ErrCredentialRequired, which a credential that is gone, a record
	// that cannot be read and a plugin that has no source all fail with, so that a person is not asked to sign in to a target
	// whose credentials are fine.
	ErrCredentialStoreUnreadable
	// ErrCredentialRecordDamaged fails the start as CREDENTIAL_RECORD_DAMAGED: a record that the connection needs fails
	// authentication, the record of what it is bound to or a credential that it is bound to, so that nothing can be said of what it
	// is bound to or served from it. The store can be read, and the plugin's other connections are not refused for it. A person
	// ends it by removing the damaged record: it is not a credential that is required, and waiting does not end it.
	ErrCredentialRecordDamaged
	// ErrCredentialRemovalListUnusable fails the start as CREDENTIAL_REMOVAL_LIST_UNUSABLE: the list of the removals of bindings that
	// are owed cannot be used, so that the host cannot say what the connection is bound to without the risk of telling what a removed
	// connection of the same ID was bound to. The store can be read, and the credentials with it: what is wrong is that list, and
	// waiting does not end it.
	ErrCredentialRemovalListUnusable
	// ErrCredentialIssuerUnavailable fails the start as CREDENTIAL_ISSUER_UNAVAILABLE: the connection is bound to a credential that a
	// plugin issues, and that plugin is not running, so that the host cannot ask it for a lease. The plugin has to run, and the start
	// can be made again then. It is told apart from ErrCredentialRequired, so that nobody is asked to sign in to a target whose
	// credentials are fine, and from the failures of the store, which no start of a plugin ends.
	ErrCredentialIssuerUnavailable
	// ErrCredentialUnusable fails the start as CREDENTIAL_UNUSABLE: the connection is bound to a credential that is gone, is not the
	// plugin's, is of a type that its slot no longer takes, or is a recipe whose issuer no longer declares what it was made for. The
	// binding is held, so it is the credential that is at fault and no sign-in to the connection ends it, which is what tells it from
	// ErrCredentialRequired for a plugin that lost its bind.
	ErrCredentialUnusable
)

// Error is a fixed sentence of the class.
func (r CredentialRefusalError) Error() string {
	switch r {
	case ErrCredentialDenied:
		return "The credential sources of the connection were refused."
	case ErrCredentialStoreUnreadable:
		return "The credential store cannot be read."
	case ErrCredentialRecordDamaged:
		return "A credential record of the connection is damaged."
	case ErrCredentialRemovalListUnusable:
		return "The list of removed connections whose credential bindings are still to be deleted cannot be used."
	case ErrCredentialIssuerUnavailable:
		return "The plugin that issues a credential of the connection is not running."
	case ErrCredentialUnusable:
		return "A credential of the connection cannot be used."
	case ErrCredentialRequired:
		return "The credential sources of the connection are not available."
	}
	return "The credential sources of the connection are not available."
}

// SetCredentialSources installs the manager's CredentialSources. Registration occurs before plugin loading. The field is
// kept with the connection change hook (nativeHooks).
func (l *connectionLife) SetCredentialSources(sources CredentialSources) {
	l.nativeHooks.mu.Lock()
	defer l.nativeHooks.mu.Unlock()
	l.nativeHooks.credentials = sources
}

// attachCredentialSources is the step of a start between its checks and the call to the provider. It does nothing for a
// plugin that holds no credential sources, and for a connection that the book does not list when the host holds no
// sources for it and binds none (a start of a connection that nobody listed is the provider's to answer, as it always was,
// and must not leave a trace in the manager). A connection that the book does not list but the host holds sources
// for, or binds some to (CredentialBinder), is attached all the same: the list can be empty because a load failed, and the
// plugin holds, and the host serves, whatever was attached before. A binding that the host refuses fails the start of such a
// connection at the attach, and never lets it go on to the plugin that holds the set it had.
//
// When the attach would replace sources that a client of the connection may be running on, that client is stopped first
// (stopRunningGeneration, with replacing called before it), which moves the lifecycle epoch: the epoch the start goes on under is returned, with an error
// that is the stop's own when it failed. It also returns what the attach was, as the manager said before it
// (CredentialSourcesAttachment). Current: the host took the plugin to hold the connection's sources already and the attach
// left them alone, so a plugin that then fails the start as unauthorized has lost them (dropBelievedCredentialSources).
// Replaced: the attach sent a set, and the record of the set that it replaced is forgotten. What the plugin took the new one
// under is not known until it answers the start, which records it (rememberCredentialAttachment). The error is nil, the
// caller's own context error when the caller gave up, or the error of the class the refusal names (no text of the refusal
// reaches it). bindingsErr is what the start's own load of the host's bindings of the connection answered, before the call was
// registered (loadCredentialBindings): a start that could not be told what its connection is bound to is refused here, before the
// question and the attach, so that nothing is stopped or attached for it. Call it with no lock held and under the registration of
// the start.
func (l *connectionLife) attachCredentialSources(
	ctx context.Context, sources CredentialSources, generation *pluginState, provider resourcev2.ConnectionLifecycle,
	pluginID, connectionID string, epoch uint64, bindingsErr error, replacing func(),
) (uint64, CredentialAttachment, error) {
	if !sources.HoldsCredentialSources(pluginID) {
		return epoch, CredentialAttachmentNone, nil
	}
	if bindingsErr != nil {
		return epoch, CredentialAttachmentNone, credentialRefusal(ctx, bindingsErr)
	}
	attachment := sources.CredentialSourcesAttachment(pluginID, connectionID, epoch)
	if attachment == CredentialAttachmentNone && !l.connectionBook.connectionListed(pluginID, connectionID) &&
		!bindsCredentials(sources, pluginID, connectionID) {
		return epoch, attachment, nil
	}
	if attachment == CredentialAttachmentReplaced {
		replacing()
		var stopErr error
		if epoch, stopErr = l.stopRunningGeneration(ctx, generation, provider, pluginID, connectionID, epoch); stopErr != nil {
			return epoch, attachment, stopErr
		}
	}
	attachErr := sources.AttachCredentialSources(ctx, pluginID, connectionID, epoch)
	if attachment == CredentialAttachmentReplaced {
		l.forgetCredentialAttachments(pluginID, []string{connectionID})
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
	switch refusal {
	case ErrCredentialDenied:
		return resourcev2.NewError("FORBIDDEN", "")
	case ErrCredentialStoreUnreadable:
		return resourcev2.NewError(apperror.CodeCredentialStoreUnreadable, "")
	case ErrCredentialRecordDamaged:
		return resourcev2.NewError(apperror.CodeCredentialRecordDamaged, "")
	case ErrCredentialRemovalListUnusable:
		return resourcev2.NewError(apperror.CodeCredentialRemovalListUnusable, "")
	case ErrCredentialIssuerUnavailable:
		return resourcev2.NewError(apperror.CodeCredentialIssuerUnavailable, "")
	case ErrCredentialUnusable:
		return resourcev2.NewError(apperror.CodeCredentialUnusable, "")
	case ErrCredentialRequired:
		return resourcev2.NewError(unauthorizedCode, "")
	}
	return resourcev2.NewError(unauthorizedCode, "")
}

// connectionListed reports whether the book lists the connection of the plugin, as it does for a connection the plugin
// discovered and for one a profile created.
func (b *connectionBook) connectionListed(pluginID, connectionID string) bool {
	b.connsMu.RLock()
	defer b.connsMu.RUnlock()
	return slices.ContainsFunc(b.connections[pluginID], func(connection types.Connection) bool {
		return connection.ID == connectionID
	})
}

// stopRunningGeneration stops the native generation of the connection when the plugin has one, or cannot say whether it
// has, before the attach replaces the sources that generation was made from. The SDK does not redirect a running client to
// a new set: it ends the client's sources, and a start that finds the client running joins it and answers connected.
//
// It is the stop of StopConnection (the same fence, the same call to the provider, the same events) under the registration
// of the start, which holds the connection against every other start and stop of it and every profile transaction of the
// plugin, and with no lock of the host held but that registration across the calls to the plugin. The stop moves the lifecycle epoch of the
// connection before the plugin is asked, so the epoch the start goes on under is returned, with the stop's own error when
// it failed. A stop that fails fails the start and nothing is attached or revoked: the plugin may still run the generation
// on the set it holds, which is the set the host serves, and the next start stops it again before it attaches anything. A start
// whose generation was replaced meanwhile (its plugin was reloaded) stops nothing and fails as RESET_REQUIRED: the stop would
// retire the routes of the generation that replaced its own, and fence its connection.
func (l *connectionLife) stopRunningGeneration(
	ctx context.Context, generation *pluginState, provider resourcev2.ConnectionLifecycle,
	pluginID, connectionID string, epoch uint64,
) (uint64, error) {
	if !l.generationMayRun(ctx, provider, pluginID, connectionID) {
		return epoch, nil
	}
	if err := l.generations.checkBorrowableStart(ctx, pluginID, connectionID, generation, epoch); err != nil {
		return epoch, err
	}
	l.catalogs.retireConnectionCalls(pluginID, connectionID)
	stopErr := l.stopFromStart(ctx, generation, provider, pluginID, connectionID)
	l.generations.pluginsMu.RLock()
	moved := generation.connectionLifecycleEpoch[connectionID]
	l.generations.pluginsMu.RUnlock()
	if stopErr == nil {
		stopErr = l.generations.checkBorrowableStart(ctx, pluginID, connectionID, generation, moved)
	}
	return moved, stopErr
}

// stopFromStart is the stop of a connection that runs inside its own start: the part of StopConnection after the call is
// registered and the profile lock is let go. It fences only the generation the start was admitted under.
func (l *connectionLife) stopFromStart(
	ctx context.Context, generation *pluginState, provider resourcev2.ConnectionLifecycle, pluginID, connectionID string,
) error {
	releaseObservation, err := l.catalogs.fenceStoppedRoute(generation, pluginID, connectionID, nil)
	if err != nil {
		return err
	}
	defer releaseObservation()
	_, err = l.stopNative(ctx, provider, pluginID, connectionID)
	return err
}

// generationMayRun reports whether the plugin may have a native generation of the connection: it says that one is
// registered or starting, or it cannot be asked (the provider reports no readiness, or the call fails). Only a plain "no"
// is a no, which is the plugin's own account of its registry (readiness means registration, never network health): a stop of
// a connection that is not running changes nothing in the plugin, so a doubt costs a stop and nothing more. A connection
// that the plugin does not have has no generation.
func (l *connectionLife) generationMayRun(
	ctx context.Context, provider resourcev2.ConnectionLifecycle, pluginID, connectionID string,
) bool {
	readiness, ok := provider.(resourcev2.ConnectionReadinessProvider)
	if !ok {
		return true
	}
	raw, err := l.generations.getProvider(pluginID)
	if err != nil {
		return true
	}
	features, err := l.generations.providerFeatures(ctx, pluginID, raw)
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
// book's own list entry, which the plugin may be ahead of (a configuration it changed and the host has not been told
// of). A start that attached the sources has just forgotten the record of the set it replaced, and one that found them current
// records only where the host has none (the start that attached them did not end in an answer): the answer of a start that left
// the sources alone says what the plugin is now, so it is never put over a record there is, which would hide a change that the
// next refresh owes a revoke for. A start that answers no configuration records none: a watch refresh then finds nothing to
// compare and revokes nothing for the connection, and a load judges it by the list, as it did before sources were recorded. The
// record lasts as long as the generation of the plugin and the sources are not revoked. A load or a watch refresh judges the
// sources by it (credentialRetirements): what the plugin lists later is compared with what the sources were attached under, and
// not with the book's list, which a failed load or refresh empties while the plugin goes on running its clients.
func (l *connectionLife) rememberCredentialAttachment(pluginID string, generation *pluginState, connection types.Connection) {
	configured := resourcev2.CloneConnection(connection)
	l.generations.pluginsMu.Lock()
	defer l.generations.pluginsMu.Unlock()
	if l.generations.plugins[pluginID] != generation {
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
func (l *connectionLife) forgetCredentialAttachments(pluginID string, connectionIDs []string) {
	l.generations.pluginsMu.Lock()
	defer l.generations.pluginsMu.Unlock()
	if state := l.generations.plugins[pluginID]; state != nil {
		for _, id := range connectionIDs {
			delete(state.credentialConfigs, id)
		}
	}
}

// attachedCredentialConfigs is the records of the plugin, which the caller may read and never change.
func (l *connectionLife) attachedCredentialConfigs(pluginID string) map[string]types.Connection {
	l.generations.pluginsMu.RLock()
	defer l.generations.pluginsMu.RUnlock()
	state := l.generations.plugins[pluginID]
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

// credentialRetirements is, for the caller that holds the profile lock, the connections of a load whose credential sources are
// revoked and whose routes are retired. It starts from the ones the load found new or changed against the book's list
// (retire), and judges them by what the sources were attached under. A failed load or refresh empties the list while the
// plugin runs on, so the next load finds every connection new: a connection that the list lost, and whose sources were
// attached under the configuration it is listed with now, was not changed by the plugin, and its sources, and the client that
// runs on them, are not retired. A connection the plugin changed or dropped is retired though the list did not say so. The
// sources of a connection the host has attached none for are revoked as they were, which revokes nothing.
func (l *connectionLife) credentialRetirements(pluginID string, before, loaded []types.Connection, retire []string) []string {
	if sources, _ := l.nativeHooks.installed(); sources == nil {
		return retire
	}
	attached := l.attachedCredentialConfigs(pluginID)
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

// staleCredentialAttachments is, for the caller that holds the profile lock, the connections that the host holds credential
// sources for and that a watch refresh found the plugin changed or dropped. The plugin retires the sources of a connection
// whose configuration it changes itself, and nothing else tells the host.
func (l *connectionLife) staleCredentialAttachments(pluginID string, listed []types.Connection) []string {
	if sources, _ := l.nativeHooks.installed(); sources == nil {
		return nil
	}
	attached := l.attachedCredentialConfigs(pluginID)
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
func (l *connectionLife) dropBelievedCredentialSources(
	sources CredentialSources, believed bool, generation *pluginState, pluginID, connectionID, code string,
) {
	if !believed || code != unauthorizedCode {
		return
	}
	l.generations.pluginsMu.RLock()
	current := l.generations.plugins[pluginID] == generation
	l.generations.pluginsMu.RUnlock()
	if !current {
		return
	}
	sources.RevokeCredentialSources(pluginID, []string{connectionID})
	l.forgetCredentialAttachments(pluginID, []string{connectionID})
}

// revokeCredentialSources tells the manager which connections a profile change, or a configuration that the plugin changed
// itself, turns away from their plugin, before the plugin sees the change where it can, and forgets what the sources were
// attached under. Caller holds the plugin's profile lock.
func (l *connectionLife) revokeCredentialSources(pluginID string, connections []string) {
	if l.revokeSources(pluginID, connections) {
		l.forgetCredentialAttachments(pluginID, connections)
	}
}

// revokeSources is revokeCredentialSources that keeps the records of what the sources were attached under, for a caller that
// forgets them itself once what it began is done (a refresh that retires the routes of what the plugin changed: a refresh
// that could not retire them must find the records again at the next one). It says whether the hook was told. Caller holds
// the plugin's profile lock.
func (l *connectionLife) revokeSources(pluginID string, connections []string) bool {
	sources, _ := l.nativeHooks.installed()
	if sources == nil || len(connections) == 0 {
		return false
	}
	sources.RevokeCredentialSources(pluginID, connections)
	return true
}

// bindsCredentials asks the hook whether the host binds credentials to the connection, when it can be asked.
func bindsCredentials(sources CredentialSources, pluginID, connectionID string) bool {
	binder, ok := sources.(CredentialBinder)
	return ok && binder.BindsCredentialSources(pluginID, connectionID)
}

// forgettingCredentialBindings is what the removal of a connection does about the credentials it was bound to, as a function
// for the caller to run once the profile lock is let go: the hook is read here, and the
// call is made with a context that does not end with the caller's, because the removal was made whatever the caller does. It
// is nil for a hook that is not a CredentialBinder.
func (l *connectionLife) forgettingCredentialBindings(ctx context.Context, pluginID, connectionID string) func() {
	sources, _ := l.nativeHooks.installed()
	binder, ok := sources.(CredentialBinder)
	if !ok {
		return nil
	}
	ctx = context.WithoutCancel(ctx)
	return func() { binder.ForgetCredentialBindings(ctx, pluginID, connectionID) }
}

// ChangeConnectionCredentials runs change, which alters what the connection is bound to, under the registration of the
// connection: after every start, stop and profile transaction of its plugin that was in flight, and before any that waits
// behind it, so that a start sees the bindings of its connection as they were when it began and as they are when it ends, and a
// change is never made inside one. No lock of the host is held while change runs, and change makes no call to the
// plugin, to connectionLife or to the host's credential records, and waits for nothing: whatever the change needs of those is
// done before the registration is asked for, because every start and stop of the connection, and every profile transaction of
// its plugin, waits for it. It says whether the host takes the connection to be running when change is done, by its own
// account (a start that was answered connected, which nothing has retired since) and not the plugin's. It is native
// composition for the plugin manager's binding API, not a Wails method.
func (l *connectionLife) ChangeConnectionCredentials(
	ctx context.Context, pluginID, connectionID string, change func(context.Context) error,
) (bool, error) {
	ctx, call, err := l.beginConnectionCall(ctx, pluginID, connectionID)
	if err != nil {
		return false, err
	}
	defer call.end()
	call.releaseProfiles()
	if err = change(ctx); err != nil {
		return false, err
	}
	return l.generations.connectionStarted(pluginID, connectionID), nil
}

// connectionStarted reports whether the host took the connection to be started: a start of it ended connected under the epoch
// that its source routes are at now (what BorrowableConnections reads as Started).
func (g *generations) connectionStarted(pluginID, connectionID string) bool {
	g.pluginsMu.RLock()
	defer g.pluginsMu.RUnlock()
	state := g.plugins[pluginID]
	if state == nil || state.provider == nil || state.ctx == nil || state.ctx.Err() != nil {
		return false
	}
	epoch, registered := state.borrowableStarts[connectionID]
	return registered && epoch == state.sourceEpoch[connectionID]
}

// ConnectionStarted says whether the host takes the connection to be running, by its own account, as ChangeConnectionCredentials
// says it when its change is done. It reads the host's records and waits for nothing. It is native composition for the
// plugin manager, which asks it whether a connection still holds the credentials that its set was attached with, not a Wails method.
func (g *generations) ConnectionStarted(pluginID, connectionID string) bool {
	return g.connectionStarted(pluginID, connectionID)
}

// restartGuard turns a start into the restart that a change of a connection's bindings asks for: the start is made only if the
// host still takes the connection to be running when the start is due, under the start's own registration. A user's stop that
// was asked for meanwhile wins, and the guard says that it declined.
type restartGuard struct {
	declined bool
}

// RestartRunningConnection starts the connection again if the host still takes it to be running, as StartConnection does for any
// other caller (the host's credential records are read first, the call is registered, the attach stops the client that the new set
// replaces and the provider is asked to start the connection), and says whether it declined because the connection was stopped, or
// its configuration retired, since the caller's change was applied. It is native composition for the plugin manager's binding API,
// not a Wails method.
func (l *connectionLife) RestartRunningConnection(ctx context.Context, pluginID, connectionID string) (bool, error) {
	guard := &restartGuard{declined: false}
	_, err := l.startConnection(ctx, pluginID, connectionID, guard)
	return guard.declined, err
}

// loadCredentialBindings is the first step of a start, before its call is registered: it asks the hook to make the host's bindings of
// the connection known (CredentialBinder.LoadCredentialBindings), which calls the host's credential records. No lock of the host
// and no registration is held across it, so that a store that is slow stalls this start and nothing else. What it answers is kept for the attach step, which refuses
// the start with it: the failure is then kept and announced as every refused attach's is.
func (l *connectionLife) loadCredentialBindings(ctx context.Context, pluginID, connectionID string) error {
	sources, _ := l.nativeHooks.installed()
	binder, ok := sources.(CredentialBinder)
	if !ok {
		return nil
	}
	return binder.LoadCredentialBindings(ctx, pluginID, connectionID)
}

// distrustAttachedCredentialSources is what a start does when the plugin fails it as unauthorized after the attach of this very
// start sent it a set. The plugin acknowledged the set, and the host cannot tell a plugin that lost it between the acknowledgement
// and the start (it changed the configuration of the connection inside the start, which retires the connection's sources) from one
// whose target rejected the credentials, so it does not revoke the set (dropBelievedCredentialSources is for a set that the start
// found and left alone). It moves the lifecycle epoch of the connection, as a stop does, so that the next start finds the set
// attached under another epoch and attaches a fresh one: a plugin that lost the set is attached another and goes through, one failed
// start and one retry, and one that did not lose it is attached the same credentials under a greater revision. It runs after the
// failure was announced, which is admitted under the epoch the start ran under.
func (l *connectionLife) distrustAttachedCredentialSources(
	attachment CredentialAttachment, generation *pluginState, pluginID, connectionID, code string,
) {
	if attachment != CredentialAttachmentReplaced || code != unauthorizedCode {
		return
	}
	l.generations.pluginsMu.Lock()
	defer l.generations.pluginsMu.Unlock()
	if l.generations.plugins[pluginID] != generation {
		return
	}
	if generation.connectionLifecycleEpoch == nil {
		generation.connectionLifecycleEpoch = make(map[string]uint64)
	}
	generation.connectionLifecycleEpoch[connectionID]++
}
