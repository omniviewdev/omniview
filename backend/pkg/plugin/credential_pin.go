package plugin

import (
	"context"
	"maps"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/internal/keycustody"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The pin of a binding. A credential is bound to a slot of a connection, and the connection's ID follows its name and not its server:
// whoever can edit what the plugin finds its connections in can point the same connection at another server, and the credential that
// the binding serves would be sent there. So a consumer says where it will send what it is served (credential.WithTarget: the origins of
// its servers, which the SDK passes with every Get and Watch of a source when the host negotiated the target feature), and the host
// holds the binding to the target that was approved. What approves a target, for the binding of one slot of one connection:
//
//	the issuer attested an audience   An issued credential whose lease names the origins it is for (credentialhost.Issued.Audience):
//	                                  the consumer's target must be among them, and nothing else decides. Such a binding is not pinned,
//	                                  because the audience is what approves.
//	the first use that has a target   Otherwise the target of the first Get or Watch of the binding that carries one is its pin, which is
//	                                  recorded with the binding's record (credential_binding_records.go) before anything is served. A later
//	                                  use must carry the same target, and once the binding is pinned a use that carries none is refused too.
//
// A use that is not approved is refused with credentialhost.ErrTargetMismatch, which the plugin is told as the access that is required,
// and the connection's start, if that is what failed, is refused with the host's own words (TakeTargetRefusal). For a pin that is
// CREDENTIAL_TARGET_MISMATCH: the connection now points somewhere else than the server that its credential was approved for, and
// binding the credential to it again approves the new one. For an audience it is CREDENTIAL_AUDIENCE_MISMATCH, which says that the
// credential is not valid for the server and does not suggest binding again, because that cannot change what the issuer attested.
// Nothing of the target, the pin or the audience is in the refusal, in a log or in an error: the sentences are fixed.
//
// What clears a pin. A pin is part of what a person approved when they bound the credential, so a binding that a person creates or
// changes has none: setting the slot to a credential, the one that it is bound to already included, and clearing it both drop it
// (writeBinding), and that is how the new server is approved. A pin goes with its binding's record when the record goes: the plugin's
// uninstall, the settlement of an erasure that the uninstall owed, the removal of the connection and a reset of the store.
//
// The compatibility window. A consumer that never reports a target, which is every plugin built before the SDK had the feature, is
// served as it always was until a pin exists, and a pin exists only once a use carried a target. A plugin that reports one closes the
// window for its bindings with its first use (the Kubernetes plugin reports the server of the connection's context); one that reports
// none leaves it open for good, and is never refused for it.
//
// A set that a person's change has ended. A person's change of a connection's bindings made for the next start leaves the client that
// runs on the set it has, as it always did, and the set no longer is the approval of what the person approved: it is served for the
// target that its source reported first and for no other, and it writes no pin (holdsTarget). That holds for a change that bound the
// same credential again, whose approval is the next start's, and for one that bound the slot to another credential, whose table no
// longer binds the set's. A set that reported no target is served for none after the change: nothing shows what it was approved for.
//
// First uses of one connection take turns (pinning), so that the one that comes second finds the pin that the first recorded, and is
// served if its target is that one and refused if it is not, and neither is refused as unavailable for the other.
//
// Where a pin is decided. At every Get and Watch of the registry of a bind (credentialRouter), which is the one lease source of all
// of them, so that credentials a person entered and credentials a plugin issues are held to one rule. The first use writes the binding's
// record, which a store that is locked or fails cannot take, and then the use is not served: a locked store at use fails as every other
// use of the store does (leaseFailure). A pinned binding is decided from the table, which holds the pins as it holds the bindings and
// needs no store.

// bindingPin is the target that a binding is pinned to: the origins that the consumer reported, in byte order, which is the form that
// is compared and the form that the record keeps. A target compares as a set: another order of the same origins is the same target.
type bindingPin []string

// bindingPins is the pin of each pinned slot of one connection.
type bindingPins map[string]bindingPin

// pinOfTarget is the pin that a target makes, or none for no target.
func pinOfTarget(target []credential.Claim) bindingPin {
	if len(target) == 0 {
		return nil
	}
	pin := make(bindingPin, len(target))
	for i, claim := range target {
		pin[i] = claim.Value
	}
	slices.Sort(pin)
	return pin
}

// withinAudience says whether every origin of the target is one that the issuer attested. No target is not within any audience: a
// consumer that does not say where it sends the credential has not shown that it sends it where it is for.
func withinAudience(target bindingPin, audience []credential.Claim) bool {
	if len(target) == 0 {
		return false
	}
	for _, origin := range target {
		if !slices.ContainsFunc(audience, func(claim credential.Claim) bool { return claim.Value == origin }) {
			return false
		}
	}
	return true
}

// pinOf says what the table holds of the pin of the plugin's binding of the slot, for the use of the credential: the pin and whether
// there is one, and whether the table binds the slot to that credential at all. A slot that it binds to another credential, or to none, is
// the slot of a set that a running client holds and a person has changed since: it has no pin to hold the use to.
func (b *credentialBinds) pinOf(pluginID, connectionID, slot string, id credentialhost.CredentialID) (bindingPin, bool, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.desired[pluginID][connectionID][slot] != id {
		return nil, false, false
	}
	pin, pinned := b.pins[pluginID][connectionID][slot]
	return pin, pinned, true
}

// admitTarget decides whether a use of the binding that the call is made for (Requester) may be served for the target that the consumer
// reported with it, under the rules above. audience is what the issuer attested for the lease of the credential, and known says whether
// that is known at all: a credential that a person entered has no issuer, so none is attested, and that is known; a credential that
// a plugin issues has an audience only once a lease of it is served. It answers nil when the use may be served, credentialhost.ErrTargetMismatch
// when it was not approved (and notes it, with why, for the start that it fails, refuseTarget), credentialhost.ErrUnavailable when
// nothing shows that the set that made the use was approved for the target (holdsTarget), and a failure of the lease source's own words
// when the pin of a first use could not be recorded.
//
// A use of a set that a person's change has ended, whether the change bound the same credential again or another, is served for the
// target that the set already reported and for no other: the set is not the approval of what the person has approved since, and it does
// not write a pin, and what it was approved for before is what it keeps (holdsTarget). A change made for the next start leaves the
// running client as it is, as it always did, and the client that a second source of the set opens for another target is refused.
func (b *credentialBinds) admitTarget(
	ctx context.Context, who credentialhost.Requester, id credentialhost.CredentialID, audience []credential.Claim, known bool,
) error {
	target := pinOfTarget(who.Target)
	if len(audience) != 0 {
		if withinAudience(target, audience) {
			b.holdTarget(who, target)
			return nil
		}
		return b.refuseTarget(who, resource.TargetRefusedByAudience)
	}
	pin, pinned, current := b.pinOf(who.Plugin, who.Connection, who.Slot, id)
	switch {
	case pinned:
		if slices.Equal(pin, target) {
			b.holdTarget(who, target)
			return nil
		}
		return b.refuseTarget(who, resource.TargetRefusedByPin)
	case len(target) == 0:
		// Nothing to hold the use to: a consumer that reports no target (the compatibility window above).
		return nil
	case !current || !b.currentUse(who):
		return b.holdsTarget(who, target)
	case !known:
		// A credential that a plugin issues and that has no lease yet, whose audience is not known: its first Get decides.
		return nil
	}
	return b.pinFirstUse(ctx, who, id, target)
}

// refuseTarget notes that the host refused a use of the connection's credential for its target, and why, for the start that it fails to
// say so, and answers the refusal. A refusal of a use that came through no set that is attached now is answered and not noted: a call
// that began under a set that a new attach has replaced, or through the bind of a process that was replaced, is no refusal of the start
// that is running, which a failure of its own would be told as if it were (attachedSetLocked).
func (b *credentialBinds) refuseTarget(who credentialhost.Requester, why resource.TargetRefusal) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.attachedSetLocked(who) == nil {
		return credentialhost.ErrTargetMismatch
	}
	if b.targetRefused == nil {
		b.targetRefused = make(map[string]map[string]resource.TargetRefusal)
	}
	if b.targetRefused[who.Plugin] == nil {
		b.targetRefused[who.Plugin] = make(map[string]resource.TargetRefusal)
	}
	b.targetRefused[who.Plugin][who.Connection] = why
	return credentialhost.ErrTargetMismatch
}

// forgetTargetRefusal forgets the refusal that was noted for the connection, because a start of it begins and what was refused before it
// is not what that start meets.
func (b *credentialBinds) forgetTargetRefusal(pluginID, connectionID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.targetRefused[pluginID], connectionID)
}

var _ resource.CredentialRefusals = (*pluginManager)(nil)

// TakeTargetRefusal says whether the host refused, since the connection's start began (AttachCredentialSources), a use of its credential
// for its target, and why, and forgets it (resource.CredentialRefusals). The controller asks it of a start that the plugin failed as
// forbidden: the plugin is told that access is required and says nothing more, and the person is told what the host knows.
func (pm *pluginManager) TakeTargetRefusal(pluginID, connectionID string) resource.TargetRefusal {
	b := &pm.credentialBinds
	b.mu.Lock()
	defer b.mu.Unlock()
	why := b.targetRefused[pluginID][connectionID]
	delete(b.targetRefused[pluginID], connectionID)
	return why
}

// boundAndPinned is what the table holds of the plugin's connection: what each slot is bound to and what each pinned slot is pinned to,
// copies that the caller may change.
func (b *credentialBinds) boundAndPinned(pluginID, connectionID string) (map[string]credentialhost.CredentialID, bindingPins) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return maps.Clone(b.desired[pluginID][connectionID]), maps.Clone(b.pins[pluginID][connectionID])
}

// approveLocked moves the generation of the plugin's connection's bindings: a person made or changed them, so the set that is attached
// to the connection is no longer current, whatever its slots are bound to, and the source of that set records no pin from here on
// (currentUse). The caller holds mu.
func (b *credentialBinds) approveLocked(pluginID, connectionID string) {
	b.generation++
	if b.approvedAt == nil {
		b.approvedAt = make(map[string]map[string]uint64)
	}
	if b.approvedAt[pluginID] == nil {
		b.approvedAt[pluginID] = make(map[string]uint64)
	}
	b.approvedAt[pluginID][connectionID] = b.generation
}

// currentUse says whether a use is of the set that the plugin's process holds attached to the connection, and whether no change that a
// person made to the connection's bindings is newer than that set: the only use that may record a pin. The use of an older set (a
// person bound the connection for its next start, and a client of the set before still runs) has the approval of what the person had
// before the change, and writes nothing of what the person approves now. So does the use of a process that was replaced, whose sets are
// counted from the start again: a use is of the set only if it came through the bind that holds it (Requester.Bind).
func (b *credentialBinds) currentUse(who credentialhost.Requester) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	process, bound := b.processes[who.Plugin]
	// A built-in's bind has no registry, and nothing is attached through it.
	if !bound || process.inProcess || process.credentials.ID() != who.Bind {
		return false
	}
	held, attached := process.attached[who.Connection]
	return attached && held.revision == who.Revision && b.approvedAt[who.Plugin][who.Connection] <= held.generation
}

// attachedSetLocked is what the set that a use came through has held to, for each of its slots (credentialAttachment.held), and nil
// when no set that the plugin acknowledged is the use's: it came through the bind of a process that was replaced, or through a set that
// is not the connection's attached one, or that is not attached yet. The caller holds mu.
func (b *credentialBinds) attachedSetLocked(who credentialhost.Requester) bindingPins {
	process, bound := b.processes[who.Plugin]
	if !bound || process.inProcess || process.credentials.ID() != who.Bind {
		return nil
	}
	attached, ok := process.attached[who.Connection]
	if !ok || attached.revision != who.Revision {
		return nil
	}
	return attached.held
}

// holdTarget records the target of an admitted use as the first that its set reported for the slot, unless the set has reported one: it
// is what the set is held to once a person's change has ended it (holdsTarget). A use of no set that the plugin acknowledged records
// nothing.
func (b *credentialBinds) holdTarget(who credentialhost.Requester, target bindingPin) {
	if len(target) == 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	held := b.attachedSetLocked(who)
	if held == nil {
		return
	}
	if _, reported := held[who.Slot]; !reported {
		held[who.Slot] = target
	}
}

// holdsTarget decides a use of a set that a person's change has ended, or of a binding that the table binds to another credential since:
// it is served for the target that the set reported before the change and for no other (credentialhost.ErrTargetMismatch), and it is
// served for none when nothing shows that it was approved for any, because the set reported none, or is not attached
// (credentialhost.ErrUnavailable: what the plugin asks for next, from the set that the next start attaches, is decided afresh). It
// writes nothing, and it notes no refusal for a start: it is no start that is refused.
func (b *credentialBinds) holdsTarget(who credentialhost.Requester, target bindingPin) error {
	b.mu.Lock()
	held := b.attachedSetLocked(who)[who.Slot]
	b.mu.Unlock()
	switch {
	case held == nil:
		return credentialhost.ErrUnavailable
	case slices.Equal(held, target):
		return nil
	}
	return credentialhost.ErrTargetMismatch
}

// pinFirstUse records the target of the first use of the binding as its pin, in the binding's record and then in the table, and answers
// nil when it is in both: nothing is served for a use whose pin is not recorded. It is a write of the connection's record as a change
// of its bindings is, and it takes what that takes in the same order, the writers' lock of the connection and the gate of the writes, so
// that the record is rewritten from what the table holds, which no change of the connection is making meanwhile.
//
// First uses take turns (pinning), and the one that waits for the use before it finds the pin that it recorded and is served if its target
// is that one, and refused for the pin if it is not: two first uses of a binding at once are never refused as unavailable for each other.
// The writers' lock is tried and not waited for: a change of the connection that holds it may be waiting for the registration of a start
// that this very call is inside, and the use is refused as one that cannot be served now (credentialhost.ErrUnavailable), as the lease
// cache answers a failure that ends, and the plugin's next start tries again. So is a use of a set that a change of the connection's
// bindings has ended or that is not the one that is attached now (currentUse): it writes nothing, and holdsTarget decides it.
func (b *credentialBinds) pinFirstUse(
	ctx context.Context, who credentialhost.Requester, id credentialhost.CredentialID, target bindingPin,
) error {
	stored := b.stored
	// A plugin's call is not a person's request: it never prompts, and a keychain that would have is a custody that is locked.
	ctx = keycustody.WithoutPrompts(ctx)
	unlockTurn, err := b.pinning.lock(ctx, who.Plugin, who.Connection)
	if err != nil {
		return leaseFailure(err)
	}
	defer unlockTurn()
	if pin, pinned, _ := b.pinOf(who.Plugin, who.Connection, who.Slot, id); pinned {
		// The use that had the turn before this one recorded the pin, and the target is the one that it recorded or it is not.
		if slices.Equal(pin, target) {
			b.holdTarget(who, target)
			return nil
		}
		return b.refuseTarget(who, resource.TargetRefusedByPin)
	}
	unlock, free := b.writers.tryLock(who.Plugin, who.Connection)
	if !free {
		return credentialhost.ErrUnavailable
	}
	defer unlock()
	view, err := stored.records.OwnerView(ctx, who.Plugin)
	if err != nil {
		return leaseFailure(err)
	}
	if err = stored.enter(ctx); err != nil {
		return leaseFailure(err)
	}
	defer stored.leave()
	if !b.currentUse(who) {
		return b.holdsTarget(who, target)
	}
	dropped, _ := b.marks(who.Plugin)
	slots, pins := b.boundAndPinned(who.Plugin, who.Connection)
	if slots[who.Slot] != id {
		// A person changed the binding while this use waited for the connection's lock: it is the set of a running client now.
		return b.holdsTarget(who, target)
	}
	if held, pinned := pins[who.Slot]; pinned {
		// Another use of the binding recorded its pin while this one waited, and the target is the one that it recorded or it is not.
		if slices.Equal(held, target) {
			b.holdTarget(who, target)
			return nil
		}
		return b.refuseTarget(who, resource.TargetRefusedByPin)
	}
	if pins == nil {
		pins = make(bindingPins, 1)
	}
	pins[who.Slot] = target
	if owed := persistBinding(ctx, view, who.Plugin, who.Connection, slots, pins); !made(owed) {
		return leaseFailure(owed)
	}
	if err = b.setPins(who.Plugin, who.Connection, pins, dropped); err != nil {
		return credentialhost.ErrUnavailable
	}
	b.holdTarget(who, target)
	return nil
}
