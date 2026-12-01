package plugin

import (
	"context"
	"errors"
	"maps"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The credential sources of a connection are attached to its plugin, and acknowledged by it, before the connection is
// started: the resource controller calls AttachCredentialSources between the checks of a start and the call that starts
// the connection, for a plugin that holds sources (HoldsCredentialSources) and a connection that it lists, and calls
// RevokeCredentialSources before a profile change becomes visible to the plugin. Everything a source is lives in the
// credential registry of the plugin's bind (package credentialhost); this file only sequences it with the SDK's client of
// that bind. Nothing a plugin says reaches an error, a log or an event: an attach ends in a class and in nothing else
// (resource.CredentialRefusalError).

// maxCredentialSources is how many sources one attach carries at most. It is the SDK's own limit, which the host cannot
// import: the SDK refuses a set of more, and the host must not revoke a connection's previous set to find that out.
const maxCredentialSources = 32

// credentialAttachment is what the host attached to a connection and the plugin acknowledged: the slots, each bound to a
// credential, and the lifecycle epoch of the connection that they were attached under.
type credentialAttachment struct {
	epoch uint64
	slots map[string]credentialhost.CredentialID
}

var _ resource.CredentialSources = (*pluginManager)(nil)

// configureCredentialSources gives the resource controller the manager's credential hook, as configureConnectionSharing
// gives it the manager's retirement of shared routes. It is installed before any plugin is loaded, and a controller with
// no such hook (a test's fake) is left alone.
func (pm *pluginManager) configureCredentialSources(resources resource.Controller) {
	if source, ok := resources.(interface {
		SetCredentialSources(resource.CredentialSources)
	}); ok {
		source.SetCredentialSources(pm)
	}
}

// declaredCredentialSlots is the names of the slots a plugin declared, as the bind pinned them.
func declaredCredentialSlots(inventory credential.Inventory) map[string]struct{} {
	slots := make(map[string]struct{}, len(inventory.Slots))
	for _, slot := range inventory.Slots {
		slots[slot.Name] = struct{}{}
	}
	return slots
}

// HoldsCredentialSources reports whether the connections of the plugin are attached credential sources: it has a bind and
// declares a slot for a source to take. It is all that a start of any other plugin asks of this file.
func (pm *pluginManager) HoldsCredentialSources(pluginID string) bool {
	pm.credentialBinds.mu.Lock()
	process, bound := pm.credentialBinds.processes[pluginID]
	pm.credentialBinds.mu.Unlock()
	return bound && len(process.slots) != 0
}

// AttachCredentialSources makes the credential sources of the connection current, and acknowledged by its plugin, before
// the connection is started. It returns nil at once for a plugin that has no bind, or declares no slot: nothing is
// attached and the start is as it was.
//
// What is attached is what the connection is bound to (credentialBinds.desired), which is nothing yet: the plugin is
// attached the empty set, its SourceFor answers that a credential is required, and the start of a connection that needs
// one fails through its own unauthorized path. The set is checked against the declarations the bind pinned before the
// registry is touched, so that a set the SDK would refuse never revokes the previous set or spends a revision.
//
// A set that was attached under the epoch of this start, bound to the same credentials, is current and is left alone: a
// replacement ends the sources of a client that is running, and a start of a running connection (the agents' relay makes
// one for every call it makes) must not do that. The epoch moves when the connection is stopped or its profile is
// retired, so that the first start after either attaches a set of fresh references under a greater revision; the
// previous set is revoked in the registry before the new one is minted, and replaced in the plugin when it is
// acknowledged. A plain stop revokes nothing.
//
// The attach is Prepare, AttachSources and Commit, and every other end of it is Abandon: a refusal, a context that ended,
// a deadline, a transport error and a reply that never came all leave the references revoked and the revision spent
// (the plugin may have applied the set), and fail the start. The next start prepares a greater revision, which the
// plugin takes over the one it may hold. At most one attach is in flight for a connection: the controller calls this
// under the registration of its start, which no other start or stop of the connection and no profile transaction of the
// plugin overlaps, and for any other caller the registry refuses a second prepare (credentialhost.ErrPrepareInFlight).
//
// A failed attach is a failed start and nothing more, whatever the class of the failure. The SDK answers that the caller
// is not authenticated when either side of the bind is gone, and it answers so for a plugin that closed its side, for a
// process that died and for a bind the host itself retired (a crash, a stop, a reload) alike: the host cannot tell them
// apart by the class, and each of them is dealt with where it is found, so the attach neither retires the plugin, nor
// closes the registry, nor calls off a recovery. A plugin whose bind is lost while its process lives keeps failing the
// starts of its connections, which is to fail closed, until it is reloaded.
func (pm *pluginManager) AttachCredentialSources(ctx context.Context, pluginID, connectionID string, epoch uint64) error {
	pm.credentialBinds.mu.Lock()
	process, bound := pm.credentialBinds.processes[pluginID]
	if !bound || len(process.slots) == 0 {
		pm.credentialBinds.mu.Unlock()
		return nil
	}
	desired := maps.Clone(pm.credentialBinds.desired[pluginID][connectionID])
	held, attached := process.attached[connectionID]
	pm.credentialBinds.mu.Unlock()

	if attached && held.epoch == epoch && maps.Equal(held.slots, desired) {
		return nil
	}
	if !credentialSetValid(process.slots, desired) {
		return resource.ErrCredentialRequired
	}
	return pm.attachCredentialSet(ctx, process, connectionID, epoch, desired)
}

// credentialSetValid reports whether the SDK takes desired for a plugin that declared slots: bound to declared slots
// only, and no more of them than one attach carries. (A slot is named once in a map, and the registry mints each
// reference once, which is what the SDK requires of the names and the references of a set.)
func credentialSetValid(slots map[string]struct{}, desired map[string]credentialhost.CredentialID) bool {
	if len(desired) > maxCredentialSources {
		return false
	}
	for slot := range desired {
		if _, declared := slots[slot]; !declared {
			return false
		}
	}
	return true
}

func (pm *pluginManager) attachCredentialSet(
	ctx context.Context, process credentialProcess, connectionID string, epoch uint64,
	desired map[string]credentialhost.CredentialID,
) error {
	// Preparing a set revokes the connection's previous one, whatever becomes of the attach: from here the host holds no
	// set of it that it could call current.
	pm.credentialBinds.mu.Lock()
	delete(process.attached, connectionID)
	pm.credentialBinds.mu.Unlock()

	set, err := process.credentials.Prepare(connectionID, desired)
	if err != nil {
		if errors.Is(err, credentialhost.ErrConnectionLimit) {
			return resource.ErrCredentialDenied
		}
		return resource.ErrCredentialRequired
	}
	acknowledged := false
	defer func() {
		if !acknowledged {
			process.credentials.Abandon(set)
		}
	}()
	attachCtx, cancel := context.WithTimeout(ctx, pm.credentialBinds.bindTimeout())
	defer cancel()
	if err = process.client.AttachSources(attachCtx, connectionID, set.Revision(), set.Sources()); err != nil {
		return credentialAttachRefusal(err)
	}
	if err = process.credentials.Commit(set); err != nil {
		return resource.ErrCredentialRequired
	}
	acknowledged = true
	pm.credentialBinds.mu.Lock()
	process.attached[connectionID] = credentialAttachment{epoch: epoch, slots: desired}
	pm.credentialBinds.mu.Unlock()
	return nil
}

// credentialAttachRefusal is the class of an attach the SDK's client failed with err: the host's refusal to bind the
// connection (the plugin answered permission denied) or, for every other end of the attach, that the connection has no
// credential the host could give it. Only the class of err is read, never its text, and nothing else is done about the
// failure: the plugin, its bind and the registry of the bind are left as they were.
func credentialAttachRefusal(err error) error {
	if attachClass(err) == codes.PermissionDenied {
		return resource.ErrCredentialDenied
	}
	return resource.ErrCredentialRequired
}

// attachClass is the gRPC class of an answer of the SDK's client, read from the status the answer carries and never from
// its text: the SDK has already reduced what a plugin said to a class, and the host does not rely on that. An answer that
// carries none is unknown.
func attachClass(err error) codes.Code {
	var carrier interface{ GRPCStatus() *status.Status }
	if errors.As(err, &carrier) {
		if answer := carrier.GRPCStatus(); answer != nil {
			return answer.Code()
		}
	}
	return codes.Unknown
}

// RevokeCredentialSources revokes in the registry every reference of the connections' sources, and forgets that they
// were attached, so that the next start of each attaches a new set under a greater revision. The resource controller
// calls it before the plugin sees what retires the connections, under its profile lock: it calls nothing but the
// registry, and waits for nothing.
func (pm *pluginManager) RevokeCredentialSources(pluginID string, connectionIDs []string) {
	pm.credentialBinds.mu.Lock()
	process, bound := pm.credentialBinds.processes[pluginID]
	if bound {
		for _, id := range connectionIDs {
			delete(process.attached, id)
		}
	}
	pm.credentialBinds.mu.Unlock()
	if !bound {
		return
	}
	for _, id := range connectionIDs {
		process.credentials.Remove(id)
	}
}
