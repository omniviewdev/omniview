package plugin

import (
	"context"
	"errors"
	"maps"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/keycustody"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// A binding says that a slot of a plugin, for one of its connections, is served by one credential of the host (credential_stored.go), which
// a person chose for that slot and let the plugin read. A connection has a binding for each of the slots that its plugin's declarations
// define, a slot has at most one credential, and one credential may serve any number of connections and slots, of any number of plugins. A
// binding is host metadata, the ids of the plugin, the connection, the slot and the credential, and holds no material, no handle and no
// reference: the references that a plugin presents are minted when the set of a connection is attached at its start
// (credential_attach.go), and are none of the binding's. The binding is the grant: it is the one record that says that this plugin may read
// that credential, it belongs to the plugin and goes with it when the plugin is uninstalled, and the credential does not.
//
// What a slot takes. The SDK's slots take types and nothing else: a slot names the exact type IDs that it accepts, and the SDK
// refuses a lease whose type is not one of them, never guessing at a subtype. It does not look at who issued the lease. A
// credential that a user entered is served as a lease of its own type, issued by the issuer that the host reserves under the
// plugin's ID (storedLeaseIssuer), which no declaration can take (bindIssuerReserved), so it fits a slot by its type alone, as a
// lease of any issuer does: a slot that lists a type takes the credentials of that type and no other, whichever plugin declared the
// type. The rule is applied when a binding is set and again at every start (admitCredential, bindingsAdmitted, slotAccepts), against
// the declarations that the plugin's current bind pinned, and once more when a lease is served, on the lease's own type
// (credentialRouter).
//
// Where bindings live (credential_binding_records.go). In the credential store, through the one door to a plugin's records, as
// records of their own kind, and the credentials that they name are the host's, in the same store (credential_owed.go). So they are
// erased with the plugin at its uninstall, and the credentials stay; while an uninstall's erasure is owed and cannot
// be settled the door refuses them (ErrErasureOwed), and a plugin installed again under the ID never reads what the one before it bound;
// and they are unreadable while the store is locked, which is as it is for the credentials they name, and a locked store serves no lease.
//
// What a start needs of them. A connection is never started as one that is bound to nothing because the host could not find out
// whether it is bound. The SDK has no notion of a slot that must be served: a plugin whose slot overrides something that it can
// find for itself would run on that, the host would say that the connection is connected, and nothing would heal it short of a
// stop. So the controller asks the manager to read the plugin's bindings before it registers a start (LoadCredentialBindings, the
// optional resource.CredentialBinder), and a start that cannot be told what its connection is bound to is refused, with nothing
// attached and the plugin not asked to start the connection. It is refused with the class of a credential that is required
// (resource.ErrCredentialRequired: the connection's own record is in a layout that the host does not read, or a credential that it
// is bound to is gone or is of a type that its slot no longer takes), with the class of a damaged record
// (resource.ErrCredentialRecordDamaged) when the connection's own record, or a credential that it is bound to, fails authentication,
// and with the class of a credential store that cannot be read (resource.ErrCredentialStoreUnreadable) when the store is what could
// not be read, so that a person who has only to wait for the store is not asked to sign in, and one who has a record to remove is not
// asked to wait:
//
//	what the host finds                                                        the start
//	no store file (state Empty, whatever the custody)                          nothing can be bound: attached the empty set, as it was
//	the records are read, and none that cannot be read is the connection's     attached what it is bound to (a bound set is checked first)
//	the connection's record is there and cannot be read                        refused: another layout, a secret that is not one that
//	                                                                           was made, or another connection's (a credential is required)
//	the connection's record, or a credential that it is bound to, fails        refused as damaged, and no other connection of the plugin:
//	authentication                                                             the damaged record is removed by deleting the credential
//	                                                                           or clearing the connection's binding
//	the key of the store file is not available (no custody, the custody is     the connection that the clear index of the file lists no
//	locked, the key is missing, another custody)                               record of bindings for is attached the empty set, and is
//	                                                                           decided again at its next start; one that it lists is refused
//	the store file cannot be read otherwise (damaged, unsupported version,     refused, and read again at the next start
//	not one generation), cannot be opened, or the owed list cannot be read
//	the plugin's erasure is owed                                               nothing can be bound (the records are the previous
//	                                                                           installation's and the door refuses them): the empty set
//
// A host with no store file is every production host today (a custody that is unavailable can create none), and starts exactly as
// it did before bindings existed.
//
// A store file whose key is not available (a keychain that is locked, a key that is gone, a custody of another kind, a build with no custody)
// does not take every connection of the plugin with it. The file says in the clear the id and the owner of each of its records
// (credentialstore.Store.UnauthenticatedIndex), and the id of the record of a connection's bindings is a digest of the plugin and the
// connection (bindingRecordID): the file shows that a record of the connection's bindings is there, and nothing of what it binds, or of the
// connection's own ID, which only the key opens. So the start is decided for its connection alone (startWithoutTheKey): a connection that the
// index lists no record for is attached the empty set, as an unbound connection is, and one that it lists is refused as it was, because the host
// cannot read what it is bound to.
//
// What that is worth, and the only thing decided from it. Without the key nothing in the file is authenticated: someone who can write the state
// root can take the entry of a record out of it, and a connection that is bound then starts unbound, on whatever its plugin finds for itself. The
// store accepts the same of the deletion of the whole file, which reads as Empty (a writer that has the user's own rights is outside what it
// defends against), and nothing else is decided from the index: never which credential a slot is given, which only the table says, and the
// table is read only with the key; never a lease; never the erasure or the removal of a record, which a locked store does not make; and not the
// removals and the erasures that are owed, which the host's own lists say and which are decided first. The decision is provisional: it is made
// again at every start, so that the first start with the key reads the records and the table says. Nothing derived from it is kept as if it were
// known: the plugin's bindings are not marked as read (credentialBinds.read), the owners that are known to hold a record of bindings are not
// narrowed by it (CredentialRecords.holds), and the one thing that asks for it is the attach of the start that it decided
// (credentialBinds.provisional).
//
// Damage that nobody did reads as a writer here, and is dealt with as far as the host can (startWithoutTheKey): an index that has an entry which
// is not well formed is not taken for the store's, a table that was read with the key decides without the index, and what is left is accepted
// and stated there.
//
// Ordering (resource.Controller.ChangeConnectionCredentials). The table is changed under the registration of its connection, the
// one that every start and stop of the connection and every profile transaction of its plugin is made under, and only there: a start
// therefore sees the bindings of its connection as they were when it began, from the question whether its set is current to the
// answer that the connection is started, and a change never lands inside one. A change is made in two steps, and the slow one holds
// nothing of the controller. First it is written to the credential records, with the registration not taken: the writers' lock of
// the connection (bindingLocks), the gate of the writes of the records and the calls of the store are all behind it, so a store
// that is slow or waits for a person stalls that change and nothing else. Then the table is changed under the registration, which
// takes no store call and no gate: it waits for the start that is in flight, and a start that comes after it sees the change. A change
// whose caller gives up while it waits for the registration is made all the same: the caller is told that the change is saved and that
// it gave up, and a goroutine of the change's own, which has the writers' lock of the connection until the table is made, waits for
// the registration without the caller's context and makes the table (applyBinding). So a change is in the records and in the table,
// or in neither (a host that is stopped between the two steps reads the records at its next run), and no start is ever failed for it:
// the start that holds the registration, the ones that wait for it and those of the plugin's other connections go on as they were.
// A start of the connection that begins after its caller was told so waits for that goroutine before it reads the bindings
// (LoadCredentialBindings), so that it takes the change and not the binding that the table still has; one that was under way before
// takes it at its next start, as it does for any change that was made after it began.
//
// Applying. What the caller asks for decides what becomes of a connection that runs (BindingApply). By default the binding is only
// saved: a connection that runs keeps the sources it was started with, and the next start of the connection that finds its bindings
// changed, whether the caller asked for that or not, stops the connection and replaces its set (resource.CredentialAttachmentReplaced):
// the SDK does not redirect a running client to a new set, it ends the client's sources. BindingApplyNow does the same at once for a
// connection that the host takes to be running, by starting it again, and only if the host still takes it to be running when the
// start is due: a stop that a user asks for meanwhile wins, and the binding is applied at the next start. The stop is the stop of
// StopConnection and ends what a user's stop of the connection ends. The host closes the connection's source interests (the lists
// and watches that windows opened on it) and retires its calls that are in flight, and the plugin cancels the connection's client
// generation, drains what runs on it and destroys the client, which ends whatever the plugin ties to that generation (its terminal
// sessions, port forwards and watches are the plugin's own, and end with the client when the plugin ties them to it); the windows are
// told DISCONNECTED and then what the start came to. A restart that fails leaves the binding saved, as it was written: the stop that
// failed changed nothing, and the next start stops the connection again before it attaches anything.

// BindingApply says when a connection that is running takes a change of its bindings.
type BindingApply uint8

const (
	// BindingApplyAtNextStart saves the change and leaves a connection that is running as it is. It is the zero value, the
	// choice that ends nothing.
	BindingApplyAtNextStart BindingApply = iota
	// BindingApplyNow saves the change and, when the host takes the connection to be running, starts it again at once, which
	// stops it first and attaches the new set (see above). A connection that is not running is left for its next start, and so is
	// one that was stopped between the change and the start. A binding that is in the table already, which is what a retry of a
	// change whose caller gave up finds, starts a connection that runs on another set all the same.
	BindingApplyNow
)

// BindingApplied says what became of the connection when a binding of it was set or cleared.
type BindingApplied uint8

const (
	// BindingUnchanged: the binding was as asked already, and nothing was written or restarted: a connection that runs on another
	// set than the one the table binds is started again only for a caller that asks to apply it now (BindingRestarted).
	BindingUnchanged BindingApplied = iota + 1
	// BindingSavedForNextStart: the binding was saved and the connection has not taken it. The caller asked for the change to
	// wait, or the connection was not running (it takes the binding when it is started), or it was stopped after the change was
	// made and before it was started again (a stop that a user asked for wins), or the restart that the caller asked for was not
	// made (BindingOutcome.Restart says why): the connection may be stopped, and the next start attaches the binding.
	BindingSavedForNextStart
	// BindingRestarted: the connection was running, and was stopped and started again on the set of the new binding. How that
	// start ended is BindingOutcome.Restart: clearing the binding of a slot that its plugin needs ends it as a start that
	// fails for want of a credential.
	BindingRestarted
)

// BindingOutcome is what a change of a binding that was accepted came to.
type BindingOutcome struct {
	Applied BindingApplied
	// Restart is the error that the start the change asked for answered with, when it answered one: a restart whose stop failed,
	// the host's own refusal to attach a set, or the plugin's failure to start the connection on it. It is the error of the
	// host's resource boundary, with a code and nothing a plugin said. The binding is saved whatever it is. A start that the
	// plugin answered with a status that is a failure, and not with an error, is told as every start's answer is (the connection's
	// status events) and is not here.
	Restart error
	// StoppedMeanwhile says that the caller asked for the connection to be started again, and that the host took it to be running
	// when the change was applied but no longer when the restart was due: a stop that a user asked for since, a crash of the plugin
	// and the retirement of the connection's profile all end the connection in between, and the host does not tell them apart. The
	// connection was not started again, and takes the binding when it is next started. It is true only with BindingSavedForNextStart.
	StoppedMeanwhile bool
}

// CredentialBinding is a binding as it is listed: the ids of a plugin's connection, slot and credential, and nothing that
// could carry a secret, a handle or a reference. The connection may be one that the plugin no longer lists: a binding of a
// connection that is gone is kept until the connection is removed, and ignored. A record of bindings that fails authentication is
// listed as one entry with Damaged set, the connection that the list was asked for (none when it was asked for every connection of
// the plugin: the record names its connection by a digest), and no slot and no credential: nothing says what it binds.
type CredentialBinding struct {
	Plugin     string                      `json:"plugin"`
	Connection string                      `json:"connection"`
	Slot       string                      `json:"slot"`
	Credential credentialhost.CredentialID `json:"credential"`
	Damaged    bool                        `json:"damaged"`
}

// BindingReason is why a binding was refused, as a fixed code and nothing more.
type BindingReason string

// The reasons of a CredentialBindingError. A credential that the plugin does not have, and one that is another plugin's, are
// told alike as ErrCredentialNotFound, and a plugin that has no bind as ErrCredentialPluginNotBound; a store that cannot be used,
// and a change that is too large for it, are told as every operation on the credential records tells them
// (CredentialsUnavailableError, CredentialInvalidError).
const (
	// BindingReasonConnection: the connection's ID is empty, longer than the registry of a bind remembers, or not text.
	BindingReasonConnection BindingReason = "connection"
	// BindingReasonSlot: the plugin's declarations define no such slot.
	BindingReasonSlot BindingReason = "slot"
	// BindingReasonType: the credential's type is not one that the slot takes.
	BindingReasonType BindingReason = "type"
	// BindingReasonTooManySlots: the connection would be bound to more slots than one attach carries.
	BindingReasonTooManySlots BindingReason = "too-many-slots"
)

// ErrCredentialBinding is what every CredentialBindingError matches.
var ErrCredentialBinding = errors.New("plugin: the credential binding is not valid")

// CredentialBindingError is the refusal of a binding that the plugin's declarations or the limits of an attach do not admit. It
// says which rule, as a fixed code: nothing that was given is in it.
type CredentialBindingError struct {
	Reason BindingReason
}

func (e *CredentialBindingError) Error() string {
	return "plugin: the credential binding is not valid: " + string(e.Reason)
}

// Is makes every CredentialBindingError match ErrCredentialBinding.
func (*CredentialBindingError) Is(target error) bool { return target == ErrCredentialBinding }

// connectionCredentialChanges is what the manager asks of the resource controller to order a change of a connection's bindings
// with the starts, stops and profile transactions of the connection (resource.Controller.ChangeConnectionCredentials), and to start
// the connection again once the change is in the table (RestartRunningConnection). A controller that does not have them (a test's
// fake) leaves the change unordered, and says nothing of what runs.
type connectionCredentialChanges interface {
	ChangeConnectionCredentials(
		ctx context.Context, pluginID, connectionID string, change func(context.Context) error,
	) (running bool, err error)
	RestartRunningConnection(ctx context.Context, pluginID, connectionID string) (declined bool, err error)
	// ConnectionStarted says whether the host takes the connection to be running now, by the controller's own account.
	ConnectionStarted(pluginID, connectionID string) bool
}

var _ resource.CredentialBinder = (*pluginManager)(nil)

// bindingWrite is what a change of a binding made in the records: whether it changed anything, the credentials the connection is
// bound to afterwards and what its slots are pinned to, ErrCredentialCommitIncomplete when the store owes its last steps for a change
// that it has, and the mark of the plugin's table that the change was made under.
type bindingWrite struct {
	changed bool
	next    map[string]credentialhost.CredentialID
	pins    bindingPins
	owed    error
	dropped uint64
}

// refusedBinding is the answer of a change that was refused: nothing was changed, and nothing restarted.
func refusedBinding(err error) (BindingOutcome, error) {
	return BindingOutcome{Applied: 0, Restart: nil, StoppedMeanwhile: false}, err
}

// SetCredentialBinding binds the plugin's credential to the slot of its connection, in place of the one the slot was bound to.
// The plugin must be loaded and bound, the slot must be one that its pinned declarations define, and the credential must be one
// that the plugin has, of a type that the slot takes; otherwise nothing is changed, and the answer is ErrCredentialPluginNotBound,
// a CredentialBindingError, ErrCredentialNotFound or a store's refusal, each a fixed code. The binding is saved, to the store and
// to the table that the next start reads, and then applied as apply says (BindingApply); the outcome says which happened. A
// binding that was saved and whose restart failed is still saved: the outcome says so, and holds the failure of the start.
// ErrCredentialCommitIncomplete comes with the outcome when the store has the change and owes its last steps. A caller whose
// context ended after the change was saved is told so, with the outcome that says it is saved: the change is made to the table all
// the same, and the connection is not started again for it, whatever the caller asked for.
func (pm *pluginManager) SetCredentialBinding(
	ctx context.Context, pluginID, connectionID, slot string, id credentialhost.CredentialID, apply BindingApply,
) (BindingOutcome, error) {
	if id == "" {
		return refusedBinding(ErrCredentialNotFound)
	}
	return pm.changeBinding(ctx, pluginID, connectionID, slot, id, apply)
}

// ClearCredentialBinding unbinds the slot of the plugin's connection. A slot that is bound to nothing is left as it is
// (BindingUnchanged), and so is a slot that the plugin no longer declares, which a binding may still name after the plugin was
// updated: it can always be cleared. The plugin must be bound, as for a set, because a clear that leaves other slots of the
// connection bound writes its record again, and a plugin that is not bound has none written (ErrCredentialPluginNotBound). A
// connection whose record cannot be read is unbound by it: the record is removed.
func (pm *pluginManager) ClearCredentialBinding(
	ctx context.Context, pluginID, connectionID, slot string, apply BindingApply,
) (BindingOutcome, error) {
	return pm.changeBinding(ctx, pluginID, connectionID, slot, "", apply)
}

// CredentialBindings lists the bindings of the plugin, or of one of its connections when connectionID is not empty, by
// connection and slot: ids, and nothing else. They are what the credential records hold, and a store that cannot be read is the
// error of the credential records (CredentialsUnavailableError).
func (pm *pluginManager) CredentialBindings(ctx context.Context, pluginID, connectionID string) ([]CredentialBinding, error) {
	stored := pm.credentialBinds.stored
	if stored == nil {
		return nil, &CredentialsUnavailableError{Reason: StoredReasonUnavailable, Advice: ""}
	}
	view, err := stored.records.OwnerView(ctx, pluginID)
	if err != nil {
		return nil, storedFailure(err)
	}
	listed, err := listBindings(ctx, view, pluginID, connectionID)
	if err != nil {
		return nil, storedFailure(err)
	}
	return listed, nil
}

// CheckCredentialBinding says whether SetCredentialBinding would admit the binding of the plugin's slot to the credential now, and changes
// nothing: it is the check that the change makes under the gate (admitCredential), read without it, so that what the service asks before it
// puts a grant to a person is the host's own rule and not a copy of it. The answer is one moment's, and the change checks again. It
// answers what a change answers for a binding that is refused: ErrCredentialPluginNotBound, a CredentialBindingError, ErrCredentialNotFound,
// or a store's refusal, each a fixed code.
func (pm *pluginManager) CheckCredentialBinding(ctx context.Context, pluginID, slot string, id credentialhost.CredentialID) error {
	stored := pm.credentialBinds.stored
	if stored == nil {
		return &CredentialsUnavailableError{Reason: StoredReasonUnavailable, Advice: ""}
	}
	if id == "" {
		return ErrCredentialNotFound
	}
	host, err := stored.records.HostView(ctx)
	if err != nil {
		return storedFailure(err)
	}
	return pm.admitCredential(ctx, host, pluginID, slot, id)
}

// changeBinding is SetCredentialBinding and ClearCredentialBinding: an empty id clears the slot. The connection's writers take turns
// (bindingLocks); each writes the records with nothing of the controller held, and then puts the change in the table under the
// registration of the connection, or has that done for it when its caller gives up while it waits (applyBinding). A change that an
// uninstall overtook between the two steps is made again from its start, which finds the plugin gone. A change that finds the binding
// as it was asked is not made, and a caller that asks to apply it now has the connection started again if it runs on another set
// than the table binds (unchangedBinding).
func (pm *pluginManager) changeBinding(
	ctx context.Context, pluginID, connectionID, slot string, id credentialhost.CredentialID, apply BindingApply,
) (BindingOutcome, error) {
	stored := pm.credentialBinds.stored
	switch {
	case stored == nil:
		return refusedBinding(&CredentialsUnavailableError{Reason: StoredReasonUnavailable, Advice: ""})
	case !validBindingConnection(connectionID):
		return refusedBinding(&CredentialBindingError{Reason: BindingReasonConnection})
	}
	if id != "" {
		// What cannot be admitted is refused before the change waits for anything; it is checked again under the gate.
		if _, err := pm.admitSlot(pluginID, slot); err != nil {
			return refusedBinding(err)
		}
	}
	unlock, err := pm.credentialBinds.writers.lock(ctx, pluginID, connectionID)
	if err != nil {
		return refusedBinding(storedFailure(err))
	}
	turn := &bindingTurn{unlock: unlock, left: false}
	// A built-in is not started again for a change: what was read with the token before is dropped instead, once the
	// connection's writers wait for this change no more.
	tell := false
	defer func() {
		turn.let()
		if tell {
			// A built-in's connections are its datasources.
			pm.boundSecretChanged(pluginID, "", connectionID)
		}
	}()
	for range bindingChangeAttempts {
		wrote, writeErr := pm.writeBinding(ctx, stored, pluginID, connectionID, slot, id)
		switch {
		case writeErr != nil:
			return refusedBinding(writeErr)
		case !wrote.changed:
			return pm.unchangedBinding(ctx, pluginID, connectionID, wrote, apply, turn)
		}
		tell = tell || pm.boundSecretChanged != nil && pm.takesBuiltinCredentials(pluginID)
		outcome, applyErr := pm.applyBinding(ctx, pluginID, connectionID, wrote, apply, turn)
		if !errors.Is(applyErr, errBindingsMoved) {
			return outcome, applyErr
		}
	}
	return refusedBinding(&CredentialsUnavailableError{Reason: StoredReasonUnavailable, Advice: ""})
}

// unchangedBinding is the answer of a change that found the binding as it was asked. A caller that asks to apply it now is not told
// that nothing is to be done while the connection runs on another set than the one the table binds: the change of a caller that gave
// up is in the table and not in the connection, which the goroutine that made the table does not start again, and so is one whose
// restart failed. The connection is started again, as it is for any change that applies now, when the host takes it to be running and
// the set that the plugin acknowledged for it (credentialAttachment) is not the set that the table binds, as seen under the
// registration of the connection, where the attachment moves; the outcome says whether it was. The registration is not asked for when
// the attachment is the table's already, which is every change that is made again for nothing. The turn is let go before the restart, as
// applyBinding lets it go.
func (pm *pluginManager) unchangedBinding(
	ctx context.Context, pluginID, connectionID string, wrote bindingWrite, apply BindingApply, turn *bindingTurn,
) (BindingOutcome, error) {
	b := &pm.credentialBinds
	unchanged := BindingOutcome{Applied: BindingUnchanged, Restart: nil, StoppedMeanwhile: false}
	if apply != BindingApplyNow || b.changes == nil || !b.runsOnAnotherSet(pluginID, connectionID) {
		return unchanged, nil
	}
	behind := false
	running, err := pm.underConnectionCall(ctx, pluginID, connectionID, func(context.Context) error {
		behind = b.runsOnAnotherSet(pluginID, connectionID)
		return nil
	})
	switch {
	case err != nil:
		return unchanged, storedFailure(err)
	case !running || !behind:
		return unchanged, nil
	}
	turn.let()
	return pm.restartForBinding(ctx, pluginID, connectionID, wrote), nil
}

// underConnectionCall runs change under the registration of the plugin's connection, and says whether the host takes the
// connection to be running when it is done. A manager that has no controller runs it as it is, and takes nothing to run; so
// does a change for a built-in, whose ids are its datasources': no connection is started again for it, and its port reads
// the binding at the next request.
func (pm *pluginManager) underConnectionCall(
	ctx context.Context, pluginID, connectionID string, change func(context.Context) error,
) (bool, error) {
	if changes := pm.credentialBinds.changes; changes != nil && !pm.takesBuiltinCredentials(pluginID) {
		return changes.ChangeConnectionCredentials(ctx, pluginID, connectionID, change)
	}
	return false, change(ctx)
}

// admitSlot checks what a binding needs of the plugin before it is looked up in the store: that it is bound, and that its pinned
// declarations define the slot. It returns those declarations.
func (pm *pluginManager) admitSlot(pluginID, slot string) (credential.Inventory, error) {
	inventory, bound := pm.pinnedCredentialDeclarations(pluginID)
	switch {
	case !bound:
		return credential.Inventory{}, ErrCredentialPluginNotBound
	case !slotDeclared(inventory, slot):
		return credential.Inventory{}, &CredentialBindingError{Reason: BindingReasonSlot}
	}
	return inventory, nil
}

// writeBinding makes the change in the records, with nothing of the controller held, under the gate of the writes so that no
// credential is deleted or replaced between the check of the credential and the write of the binding, and no erase of the plugin's
// records overlaps it: it reads the plugin's bindings if they were not read, checks the plugin's bind (for a clear as for a set) and the
// credential, and saves the new set of the connection to the store. The slot that the change is of has no pin afterwards, whatever it
// is bound to: the pin is part of what a person approved, so a person who binds the credential that the slot is bound to already
// approves the target that its connection reports now, and that is a change (credential_pin.go). The table is not touched: the change
// reaches it under the registration of the connection (applyBinding). It answers an error only for a change that was not made.
func (pm *pluginManager) writeBinding(
	ctx context.Context, stored *StoredCredentials, pluginID, connectionID, slot string, id credentialhost.CredentialID,
) (bindingWrite, error) {
	none := bindingWrite{changed: false, next: nil, pins: nil, owed: nil, dropped: 0}
	b := &pm.credentialBinds
	view, err := stored.records.OwnerView(ctx, pluginID)
	if err != nil {
		return none, storedFailure(err)
	}
	host, err := stored.records.HostView(ctx)
	if err != nil {
		return none, storedFailure(err)
	}
	if err = pm.readBindings(ctx, stored, pluginID); err != nil {
		return none, storedFailure(err)
	}
	if err = stored.enter(ctx); err != nil {
		return none, storedFailure(err)
	}
	defer stored.leave()
	if id == "" {
		// A clear that leaves other slots of the connection bound writes its record again, so it is a write of the plugin's records as
		// a set is, and a plugin that is not bound has none made: an uninstall retires the bind and then erases the records under this
		// gate, so that a clear that waited for the gate finds the plugin not bound and writes nothing.
		if _, bound := pm.pinnedCredentialDeclarations(pluginID); !bound {
			return none, ErrCredentialPluginNotBound
		}
	} else if err = pm.admitCredential(ctx, host, pluginID, slot, id); err != nil {
		return none, err
	}
	// A person's change of the slot, whatever it comes to, ends what a target's rejection of the credential that it was served stopped:
	// the person chose what it is served from now on (StoredCredentials.unreject).
	stored.unreject(pluginID, connectionID, slot)
	dropped, _ := b.marks(pluginID)
	current := b.boundTo(pluginID, connectionID)
	next := maps.Clone(current)
	switch {
	case id == "":
		delete(next, slot)
	case next == nil:
		next = map[string]credentialhost.CredentialID{slot: id}
	default:
		next[slot] = id
	}
	pins := b.pinsOf(pluginID, connectionID)
	_, wasPinned := pins[slot]
	delete(pins, slot)
	// A record that cannot be read says nothing of what it binds, so a change is always made over it.
	switch {
	case maps.Equal(current, next) && !wasPinned && !b.unreadable(pluginID, connectionID):
		return bindingWrite{changed: false, next: current, pins: pins, owed: nil, dropped: dropped}, nil
	case len(next) > maxCredentialSources:
		return none, &CredentialBindingError{Reason: BindingReasonTooManySlots}
	}
	owed := persistBinding(ctx, view, pluginID, connectionID, next, pins)
	if !made(owed) {
		return none, storedFailure(owed)
	}
	return bindingWrite{changed: true, next: next, pins: pins, owed: owed, dropped: dropped}, nil
}

// admitCredential checks a binding against the plugin's bind and the store, under the gate: the plugin must be bound, its pinned
// declarations must define the slot, and the credential must be one that the host has, of a type that the slot takes, read by its id
// and no other. A recipe of a credential that a plugin issues must name an issuer plugin that is installed: it is not running at every
// moment, and the start of a connection bound to it asks that (bindingsAdmitted), but a recipe whose plugin is gone is a credential that
// is not there. That the plugin may read the credential, which is the person's grant, is not asked here: the service asked it before it
// called (credential_grant.go), and this record is what lets it be read.
func (pm *pluginManager) admitCredential(
	ctx context.Context, host *OwnerRecords, pluginID, slot string, id credentialhost.CredentialID,
) error {
	inventory, err := pm.admitSlot(pluginID, slot)
	if err != nil {
		return err
	}
	found, err := credentialAt(ctx, host, id)
	if err != nil {
		return storedFailure(err)
	}
	switch {
	case found.finding == credentialDamaged:
		return storedFailure(credentialstore.ErrRecordDamaged)
	case found.finding == credentialGone:
		return ErrCredentialNotFound
	case !slotAccepts(inventory, slot, found.typeID):
		return &CredentialBindingError{Reason: BindingReasonType}
	case found.finding == credentialRecipe && !pm.pluginKnown(found.recipe.issuerPlugin):
		return ErrCredentialNotFound
	}
	return nil
}

// pluginKnown says whether the manager has a record of the plugin: it is installed, whether or not it is running.
func (pm *pluginManager) pluginKnown(pluginID string) bool {
	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	_, known := pm.records[pluginID]
	return known
}

// applyBinding puts a change that is in the records into the table, under the registration of the connection, and restarts the
// connection if the caller asked for that and the host takes it to be running. It answers errBindingsMoved for a change that an
// uninstall overtook, which the caller makes again. A caller that gave up while the change waited for the registration is told that
// the change is saved, and the change is made to the table all the same, without a restart (finishLater).
func (pm *pluginManager) applyBinding(
	ctx context.Context, pluginID, connectionID string, wrote bindingWrite, apply BindingApply, turn *bindingTurn,
) (BindingOutcome, error) {
	b := &pm.credentialBinds
	land, ended := pm.landingOf(pluginID, connectionID, func() error {
		return b.apply(pluginID, connectionID, wrote.next, wrote.pins, wrote.dropped)
	})
	running, err := pm.underConnectionCall(ctx, pluginID, connectionID, land)
	if err == nil {
		// What the change took out of the table may be read by no connection now, and a lease that nothing reads ends with it.
		ended()
	}
	switch {
	case errors.Is(err, errBindingsMoved):
		return refusedBinding(err)
	case err != nil:
		// The change is in the records and the connection could not be reached: the caller's context ended while it waited for the
		// connection's registration, or the controller refused it. The table is made all the same, and the caller is told that the
		// change is saved.
		pm.finishLater(ctx, pluginID, connectionID, land, ended, turn.leave())
		return BindingOutcome{Applied: BindingSavedForNextStart, Restart: nil, StoppedMeanwhile: false}, storedFailure(err)
	case apply != BindingApplyNow || !running || b.changes == nil:
		return BindingOutcome{Applied: BindingSavedForNextStart, Restart: nil, StoppedMeanwhile: false}, wrote.owed
	}
	// The change is in the table, which is what the turn is held for: no other change of the connection can read the table before it has
	// this one. The restart is a start of the connection, whose first use of the binding records its pin under the same turn and would
	// find it held (credential_pin.go): the turn is let go before it.
	turn.let()
	return pm.restartForBinding(ctx, pluginID, connectionID, wrote), wrote.owed
}

// finishLater makes the table of a change whose caller gave up while it waited for the registration of its connection. It waits for the
// registration without the caller's context, puts the change in the table under it as any change is, and then lets go the writers'
// lock of the connection, which it has in the caller's stead so that no other change of the connection reads the table before it has
// the change. The starts of the connection that begin meanwhile wait for it (LoadCredentialBindings), so that none that comes after
// the caller was told that the change is saved runs on the binding that the table still has. The change is not applied to a connection
// that runs, whatever its caller asked for: nobody is left to be told of a restart, and a caller that asks again to apply it now has
// the connection started again if it runs on another set (unchangedBinding). A table that an uninstall dropped meanwhile has nothing
// to make: the uninstall erased the change with the rest of the plugin's records. A controller that cannot be reached by a context
// that does not end (it orders nothing, or the change was made from inside a start of its own connection, which would wait for
// itself) is not asked again: the table is made as a manager with no controller makes it.
func (pm *pluginManager) finishLater(
	ctx context.Context, pluginID, connectionID string, land func(context.Context) error, ended func(), unlock func(),
) {
	b := &pm.credentialBinds
	ctx = context.WithoutCancel(ctx)
	made := b.beginFinishing(pluginID, connectionID)
	b.landing.Add(1)
	go func() {
		defer b.landing.Done()
		defer unlock()
		defer made()
		_, err := pm.underConnectionCall(ctx, pluginID, connectionID, land)
		if err != nil && !errors.Is(err, errBindingsMoved) {
			err = land(ctx)
		}
		if err == nil {
			ended()
		}
	}()
}

// restartForBinding starts the connection again, which stops it and attaches the set of its new binding first (the controller
// does both when it finds the attach would replace sources a running client holds), and says how that went. The start is made only
// if the host still takes the connection to be running when it is due: a connection that was stopped since the change was applied
// (by a user, by a crash, by the retirement of its profile) is not started again, the outcome says so (StoppedMeanwhile), and the
// binding is applied at the next start. The binding is saved whatever it says. A start that failed after the new set was
// acknowledged is a restart all the same: the set is attached, and the connection ended up as the binding makes it; one that failed
// before (the stop did not go through, the attach was refused) left the set that was attached, and the binding for the next start.
func (pm *pluginManager) restartForBinding(
	ctx context.Context, pluginID, connectionID string, wrote bindingWrite,
) BindingOutcome {
	declined, err := pm.credentialBinds.changes.RestartRunningConnection(invocation.HostContext(ctx), pluginID, connectionID)
	switch {
	case declined:
		return BindingOutcome{Applied: BindingSavedForNextStart, Restart: nil, StoppedMeanwhile: true}
	case err == nil:
		return BindingOutcome{Applied: BindingRestarted, Restart: nil, StoppedMeanwhile: false}
	case pm.attachedAs(pluginID, connectionID, wrote.next):
		return BindingOutcome{Applied: BindingRestarted, Restart: err, StoppedMeanwhile: false}
	default:
		return BindingOutcome{Applied: BindingSavedForNextStart, Restart: err, StoppedMeanwhile: false}
	}
}

// attachedAs says whether the plugin's process holds, for the connection, the set that binds exactly slots, which the host
// attached and the plugin acknowledged.
func (pm *pluginManager) attachedAs(pluginID, connectionID string, slots map[string]credentialhost.CredentialID) bool {
	b := &pm.credentialBinds
	b.mu.Lock()
	defer b.mu.Unlock()
	held, attached := b.processes[pluginID].attached[connectionID]
	return attached && maps.Equal(held.slots, slots)
}

// BindsCredentialSources says whether the table binds credentials to the plugin's connection, or the host holds a record of its
// bindings that it cannot read: it reads the table, and nothing else (resource.CredentialBinder). A start of such a connection is
// attached even when the controller does not list it, so that a binding that the attach refuses fails the start.
func (pm *pluginManager) BindsCredentialSources(pluginID, connectionID string) bool {
	b := &pm.credentialBinds
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.desired[pluginID][connectionID]) != 0 || b.unreadableLocked(pluginID, connectionID)
}

// LoadCredentialBindings makes the bindings of the plugin's connection known to the start that is about to be made of it, and says
// whether the start may go on (resource.CredentialBinder). The controller calls it before it registers the start, with no lock of its
// own held, because it calls the credential records: it reads the plugin's bindings if they were not read, and checks what the
// connection is bound to against the records. A plugin that holds no credential sources, and a manager that has no records, are
// nothing to read for. It answers resource.ErrCredentialStoreUnreadable when the store cannot be read (the table above),
// resource.ErrCredentialRecordDamaged when the connection's own record, or a credential that it is bound to, fails authentication, and
// resource.ErrCredentialRequired when it cannot say what the connection is bound to for another reason (the connection's own record
// cannot be read) and when a credential that the connection is bound to is gone, is not the plugin's, or is of a type that its slot
// no longer takes, and the context's error when the caller gave up, whatever it waits for: the records are read with the turn of the
// starts (readRecords), and no start is held up past its own deadline by another. A start of a connection whose change a goroutine is
// making the table of, for a caller that gave up (finishLater), waits for it first, with its own context: the connection is not started
// on the binding that the table still has by a start that came after its caller was told that the change is saved. A start made from
// inside a call of its own connection (resource.InsideConnectionCall) does not wait: the goroutine waits for the registration that its
// call holds, and the controller refuses such a start at once. Nothing is attached by it, and nothing is stopped: a refused start
// leaves a client that runs as it was.
// A store whose key is not available does not refuse the start of a connection that the clear index of its file lists no record of
// bindings for: the start is decided for the connection alone, and provisionally (startWithoutTheKey).
// A connection that was removed in this run, whose removal of its record of bindings the credential records still owe, has the removal
// made first, and is refused, as for a store that cannot be read, where it cannot be (ForgetCredentialBindings).
// A connection that is bound to a recipe whose issuer plugin is not running is refused as resource.ErrCredentialIssuerUnavailable,
// and one whose issuer no longer declares what the recipe was made for as resource.ErrCredentialUnusable, as is a credential that the
// connection is bound to that is gone, is not the plugin's, or is of a type that its slot no longer takes (credential_issued.go).
func (pm *pluginManager) LoadCredentialBindings(ctx context.Context, pluginID, connectionID string) error {
	// Not a person's request: it never prompts, and the start is refused as it is for a locked store (see CredentialRecords).
	ctx = keycustody.WithoutPrompts(ctx)
	b := &pm.credentialBinds
	b.mu.Lock()
	process, bound := b.processes[pluginID]
	stored := b.stored
	var finishing chan struct{}
	if len(b.finishing) != 0 {
		finishing = b.finishing[connectionKey(pluginID, connectionID)]
	}
	owing := b.owedLocked(pluginID, connectionID)
	b.mu.Unlock()
	if stored == nil || !bound || len(process.slots) == 0 {
		return nil
	}
	if finishing != nil && !resource.InsideConnectionCall(ctx, pluginID, connectionID) {
		select {
		case <-finishing:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if owing {
		// A connection created under the ID of one that was removed is never started on what the removed one was bound to: the removal of
		// its record is made first, and the start is refused while it cannot be.
		if err := pm.settleRemovals(ctx, stored, pluginID, connectionID); err != nil {
			return pm.refuseStart(ctx, pluginID, err, resource.ErrCredentialStoreUnreadable)
		}
	}
	if !b.bindingsRead(pluginID) {
		err := b.readRecords(ctx, func() error { return pm.readBindings(ctx, stored, pluginID) })
		if lockedForWantOfItsKey(err) {
			// The plugin's bindings cannot be read because the key of the store file is not available: the start is decided for its
			// connection alone, from what the file says in the clear, and nothing of the plugin's table is installed for it.
			return pm.startWithoutTheKey(ctx, stored, pluginID, connectionID, err)
		}
		if err != nil {
			refusal := resource.ErrCredentialStoreUnreadable
			if errors.Is(err, errBindingsMoved) {
				// The store was readable: the plugin's table was overtaken, which no wait for the store ends.
				refusal = resource.ErrCredentialRequired
			}
			return pm.refuseStart(ctx, pluginID, err, refusal)
		}
	}
	if b.damaged(pluginID, connectionID) {
		// The connection's own record fails authentication: it says nothing of what the connection is bound to, and a person has to
		// remove it, which a connection that is not bound to anything does not need.
		return pm.refuseStart(ctx, pluginID, credentialstore.ErrRecordDamaged, resource.ErrCredentialRecordDamaged)
	}
	if b.unreadable(pluginID, connectionID) {
		return pm.refuseStart(ctx, pluginID, errStoredUnreadable, resource.ErrCredentialRequired)
	}
	desired := b.boundTo(pluginID, connectionID)
	if len(desired) == 0 {
		return nil
	}
	return b.readRecords(ctx, func() error {
		admitted, err := pm.bindingsAdmitted(ctx, stored, process.declarations, desired)
		switch {
		case err != nil:
			// A caller that gave up is told so, as readRecords tells it; a credential that fails authentication is told as the
			// damaged record that it is; the store's refusal is for a store that cannot be read.
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			if errors.Is(err, credentialstore.ErrRecordDamaged) {
				return resource.ErrCredentialRecordDamaged
			}
			if errors.Is(err, ErrCredentialIssuerNotBound) {
				return resource.ErrCredentialIssuerUnavailable
			}
			return resource.ErrCredentialStoreUnreadable
		case !admitted:
			return resource.ErrCredentialUnusable
		}
		return nil
	})
}

// refuseStart is the refusal of a start whose connection's bindings could not be read, as the class that says why (refusal): the
// store could not be read, or the connection's own record could not; and the list of the removals that are owed cannot be used
// (ErrRemovalListUnusable), whatever class the caller gave, because the store can be read and what is wrong is that list. It is the
// caller's own error when the caller gave up, and logs a line that names the plugin and a fixed reason, never a connection or an id.
func (pm *pluginManager) refuseStart(
	ctx context.Context, pluginID string, cause error, refusal resource.CredentialRefusalError,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if errors.Is(cause, ErrRemovalListUnusable) {
		refusal = resource.ErrCredentialRemovalListUnusable
	}
	pm.logger.Warnw(ctx, "credential bindings of a plugin could not be read, so the start of its connection is refused",
		"pluginID", pluginID, "reason", refusalReason(cause))
	return refusal
}

// lockedForWantOfItsKey says whether err is the answer of a credential store that could not be read because the key of its file is not
// available now, or at all: the custody is locked, there is none, the key is gone, or it is another kind of custody's. It is the store's lock,
// told by its own errors, and not any of the failures that name one of the host's lists, which refuse as they did, or a file that is damaged or
// of a format that this build does not know, whose index nothing says to trust. The list of the removals that are owed is one of them even when
// the answer is also a lock: a settlement that could not make a removal for want of the key, and could not take the removals that it did make off
// the list, answers both, and what is not to be relied on is the list, so that the start is refused as that. It holds for a store that was
// opened without its key and for one whose key was there when it was opened and is not now (a keychain that locked).
func lockedForWantOfItsKey(err error) bool {
	if !errors.Is(err, credentialstore.ErrLocked) || errors.Is(err, ErrRemovalListUnusable) {
		return false
	}
	reason := unavailableReason(err)
	return reason == StoredReasonCustodyLocked || reason == StoredReasonNoCustody || reason == StoredReasonKeyMissing || reason == StoredReasonKindMismatch
}

// startWithoutTheKey decides the start of the plugin's connection when the plugin's bindings cannot be read because the key of the store
// file is not available (lockedForWantOfItsKey, which is the cause of the failure of that read). It is made for the connection alone, from
// the clear index of the store file, and it is provisional:
//
//   - The index lists no record of bindings under the id that the plugin and the connection make (bindingRecordID): the connection is
//     attached the empty set, as an unbound connection is. The decision is granted to this start's attach and to nothing else
//     (credentialBinds.provisional); the plugin's bindings are not marked as read, so the next start reads them again, with the key if it is
//     there then, and decides again.
//   - The index lists one, or it cannot be had, or is not to be taken for the store's (a directory that is between two generations, a file that is
//     damaged, of another version or too large, a failure of the file system, or an entry that is not well formed: indexTrusted): the start is
//     refused as it was, for the cause of the read that failed. A connection that was removed is not started on what the removed one was bound
//     to: the removal that is owed could not be made, and its record is in the file, which the index lists.
//
// The removals and the erasures that are owed were decided by the read that failed, before the index: it refuses for a list that cannot be
// relied on, settles the erasure that an uninstall owes or, where it cannot, takes the plugin to be bound to nothing, and has the removals that
// are owed made, which it cannot where the key is not available.
//
// What the index is worth. Without the key it is the framing of the file and nothing authenticates it: someone who can write the state root
// can take the entry of a record out, and a connection that is bound then starts unbound, on what its plugin finds for itself. The credential
// store accepts the same of the deletion of its whole file, which reads as Empty, and a writer with the user's own rights is outside what it
// defends against; the host takes no more than that, and decides nothing else from the index. Which credential a slot is given is the table's
// to say, and the table is read only with the key; no lease is served; no record is read, replaced, erased or removed, a locked store being
// read-only here; the removals and the erasures that are owed are the host's own lists' to say; the owners that are known to hold a record of
// bindings are not narrowed (a false "no record" there would skip a removal that is owed), and the table is not marked as read.
//
// Damage is the same as a writer, and not all of it is found. One bit of the id of a record, flipped by nothing that anyone did, can leave
// another id that the framing accepts: the index then lists the record under it and not under the connection's, and with the key the file would
// read as damaged and every start would be refused. What is done, from the more certain to what is accepted:
//   - An index with an entry that is not well formed for its kind is not taken for the store's (indexTrusted): the id of a record of bindings has
//     exactly the shape that bindingRecordID gives it, a prefix and the right number of digits of lower case hexadecimal, its owner is a name that
//     a plugin has, its kind is one that the store knows, and no id is listed twice. Most flips of a bit of such an id leave a character that is
//     not of that shape, and the start is refused for them.
//   - What the host has authenticated wins over the index. A plugin whose bindings were read in this run with the key, which is the ordinary case
//     of a keychain that locks after the host began, is decided from the table, and the index is not asked. A store that was opened with its key
//     and holds the generation of the file lists what it authenticated and not the clear bytes of the file now
//     (credentialstore.Store.UnauthenticatedIndex). The owners that are known to hold a record (CredentialRecords.holds) are not evidence against
//     an index that lists none: the set grows with the writes of a record and an owner stays in it after the removal of its last one, so that
//     refusing for it would refuse starts that the index rightly allows.
//   - What is left is accepted, as the cost of not refusing every connection of every plugin while the key is not available: on a start of the
//     host with the key unavailable, where nothing was authenticated in this run, damage to the id of a record of bindings that leaves an id that
//     is well formed (a hexadecimal digit that became another one) makes that connection start unbound until the key is available, when the file
//     reads as damaged and every start is refused. Closing it takes a check of the clear index that does not need the key, which is a change of
//     the format of the file.
func (pm *pluginManager) startWithoutTheKey(
	ctx context.Context, stored *StoredCredentials, pluginID, connectionID string, cause error,
) error {
	b := &pm.credentialBinds
	id := bindingRecordID(pluginID, connectionID)
	dropped, changed := b.marks(pluginID)
	var listed bool
	err := b.readRecords(ctx, func() error {
		var indexErr error
		listed, indexErr = stored.records.clearIndexLists(ctx, id)
		return indexErr
	})
	if err == nil && !listed {
		if b.grantProvisional(pluginID, connectionID, dropped, changed) {
			return nil
		}
		// The plugin's table was read, changed or dropped, or the store was reset, while the index was read: what the index said is not what
		// the table says, and the next start decides again.
		return pm.refuseStart(ctx, pluginID, errBindingsMoved, resource.ErrCredentialRequired)
	}
	if ctx.Err() == nil {
		b.revokeProvisional(pluginID, connectionID)
	}
	return pm.refuseStart(ctx, pluginID, cause, resource.ErrCredentialStoreUnreadable)
}

// settleRemovals makes the removals that the plugin's connections are owed, for a start of a connection that was removed in this run (the
// hint of credentialBinds.owing), and refuses the start only for the removal of its own connection: the credential records say from the
// list and from memory whether the connection's own removal is still owed, and the store is asked only when it is. A removal that
// something else has made since (a read of the plugin's bindings, the start of the host) leaves nothing to wait for, so that a store that
// cannot be read refuses no start for it, and neither does a removal that another connection of the plugin is still owed: the settlement
// is the plugin's, and what it could not make of the others' leaves the start alone once its own is made. What a settlement that made
// them all covers is what was remembered when it began: a removal that is written down while it runs keeps its hint.
func (pm *pluginManager) settleRemovals(ctx context.Context, stored *StoredCredentials, pluginID, connectionID string) error {
	b := &pm.credentialBinds
	covered := b.owingOf(pluginID)
	id := bindingRecordID(pluginID, connectionID)
	owed, err := stored.records.removalOwedFor(pluginID, id)
	if err != nil {
		return err
	}
	if !owed {
		b.released(pluginID, connectionID)
		return nil
	}
	if err = b.readRecords(ctx, func() error { return stored.records.settleBindings(ctx, pluginID) }); err != nil {
		if stillOwed, listErr := stored.records.removalOwedFor(pluginID, id); listErr != nil || stillOwed {
			return err
		}
		b.released(pluginID, connectionID)
		return nil
	}
	b.released(pluginID, covered...)
	return nil
}

// ForgetCredentialBindings has the host forget the bindings of a connection that was removed (resource.CredentialBinder), with nothing of
// the controller held. The removal of the connection waits for no store, no keychain and no person's dialog: it writes down that the
// record of the connection's bindings is to be removed (credential_unbind.go), takes the connection's entry out of the table, and leaves
// the removal of the record to the next read of the plugin's bindings that the store allows: when the host starts, before any read or
// write of the plugin's records of bindings, and before a start of a connection of that ID, so that a connection created under the ID
// later never starts on what the removed one was bound to. It never lets the keychain prompt: it asks nothing of the store. A removal is
// skipped only when the host knows that the plugin holds no record of bindings (CredentialRecords.knowsNoBindings); whether the plugin
// declares the credential capability now is no part of that, because a version that dropped the capability keeps the records of the one
// before it.
func (pm *pluginManager) ForgetCredentialBindings(ctx context.Context, pluginID, connectionID string) {
	// Not a person's request, and its context never ends: it never prompts (see CredentialRecords).
	ctx = keycustody.WithoutPrompts(ctx)
	stored := pm.credentialBinds.stored
	if stored == nil {
		return
	}
	if err := pm.forgetBinding(ctx, stored, pluginID, connectionID); err != nil {
		pm.logger.Warnw(ctx, "credential bindings of a removed connection were not taken out of the table; their removal is owed",
			"pluginID", pluginID, "reason", refusalReason(err))
	}
}

// forgetBinding writes down the removal of the record of the plugin's connection and takes the connection's entry out of the table. It
// tries the connection's writers' lock without waiting, and, holding it, asks once whether there is anything to remove: the table knows
// that the connection is bound to nothing, or the host knows that the plugin holds no record of bindings; no change of the connection can
// alter either meanwhile. When a person's change of the same connection holds the lock, which it may for as long as a keychain dialog
// takes, the removal is written down before it waits, so that a host that quits then does not lose it, and again once the lock is had
// if there is then something to remove: the change may have created the store, and what it wrote is a record of the removed connection that
// an entry which a settlement took off the list meanwhile no longer covers. The connection is remembered as owed only once its removal
// is written down, so that a start that settles what was owed when it began has settled this one too. The entry goes whatever becomes of
// the connection, as it does when the connection cannot be reached. It answers the error of the wait for the connection's lock, which
// the context ended.
func (pm *pluginManager) forgetBinding(ctx context.Context, stored *StoredCredentials, pluginID, connectionID string) error {
	b := &pm.credentialBinds
	id := bindingRecordID(pluginID, connectionID)
	nothingToRemove := func() bool {
		return b.holdsNoRecord(pluginID, connectionID) || stored.records.knowsNoBindings(pluginID)
	}
	owe := func() {
		if stored.records.oweRemoval(ctx, pluginID, id) {
			b.owe(pluginID, connectionID)
			stored.records.noteChange()
		}
	}
	unlock, free := b.writers.tryLock(pluginID, connectionID)
	if !free {
		owe() // before the wait: a person's change may hold the lock for as long as a keychain dialog takes
		var err error
		if unlock, err = b.writers.lock(ctx, pluginID, connectionID); err != nil {
			return err
		}
	}
	defer unlock()
	if nothingToRemove() {
		return nil
	}
	owe()
	dropped, _ := b.marks(pluginID)
	land, ended := pm.landingOf(pluginID, connectionID, func() error { return b.apply(pluginID, connectionID, nil, nil, dropped) })
	_, err := pm.underConnectionCall(ctx, pluginID, connectionID, land)
	if err != nil && !errors.Is(err, errBindingsMoved) {
		// The connection could not be reached: the entry goes all the same, as it does for a manager with no controller.
		err = land(ctx)
	}
	if err == nil {
		ended()
	}
	return nil
}

// forgetCredentialBindings drops what the table holds of the plugin, and that it was read, once its uninstall has erased the
// plugin's records: a plugin installed again under the ID reads its own, and none of what the one before it bound.
func (pm *pluginManager) forgetCredentialBindings(pluginID string) {
	pm.credentialBinds.drop(pluginID)
}
