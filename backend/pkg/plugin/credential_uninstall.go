package plugin

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/keycustody"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// credentialLeftBehind is the log line of an uninstall that completed without erasing what the credential store may
// hold for the plugin, with the erasure recorded as owed; its fields are the plugin's ID and a fixed reason code, the
// store's name of its state.
const credentialLeftBehind = "plugin uninstalled; its credential records, if any, stay in a store this host cannot open, and their erasure is owed"

// credentialNotRecorded is the log line of an uninstall that stays incomplete because the erasure it owes could not be
// recorded; its fields are the plugin's ID and a fixed reason code: owedReasonListUnreadable or owedReasonNotRecorded.
const credentialNotRecorded = "plugin uninstall incomplete; the erasure of its credential records could not be recorded as owed"

// recordStore is what the host asks of the credential store: *credentialstore.Store has all of it, and a test puts a
// fault in front of one.
type recordStore interface {
	EraseOwner(ctx context.Context, owner string) error
	State() credentialstore.State
	Advice() string
	List(ctx context.Context, owner string, kind credentialstore.Kind) ([]credentialstore.Summary, error)
	ListWithDamaged(ctx context.Context, owner string, kind credentialstore.Kind) ([]credentialstore.Summary, error)
	UnauthenticatedIndex(ctx context.Context, owner string, kind credentialstore.Kind) ([]credentialstore.IndexEntry, error)
	Get(ctx context.Context, id string) (credentialstore.Record, error)
	Put(ctx context.Context, record credentialstore.Record) error
	Delete(ctx context.Context, id string) error
	Reset(ctx context.Context, beside ...string) (credentialstore.ResetResult, error)
}

// CredentialRecords is the host's side of the credential store's records, by plugin. As an uninstall observer it erases
// the records the store holds for a plugin whose uninstall is durable; it keeps the list of the erasures that it could not
// make, and settles them when the store can be read (credential_owed.go); and it is the one place that hands records to
// code that acts for a plugin (OwnerView). It is not a controller; the application registers it with AddUninstallObserver.
// It holds no lock of the manager while it calls the store: EraseOwner takes file locks and does I/O.
//
// What an uninstall does depends on the store this attempt has, and on the state it is in once the erase was tried:
//
//   - No store could be had for this attempt (the application could not open one: a file system failure, or the
//     context of the attempt ended): an error, and the uninstall stays incomplete. That cause can end by itself, and
//     the manager tries the erase again at the next start and whenever the plugin is uninstalled again.
//   - Empty: there is nothing to erase, and the uninstall completes. Nothing is owed.
//   - Ready: the plugin's records are erased, and the uninstall completes only when EraseOwner answers nil. Any other
//     answer keeps it incomplete and retried, whatever its class: a Ready store is not locked, and a custody that did
//     not answer the erase (which EraseOwner reports as the error of a locked store, leaving the store Ready) may
//     answer the next time.
//   - Locked because the key custody is locked or denies access, or because a custody that exists did not answer when
//     the store was opened: an error, likewise.
//   - Locked in a way that this installation cannot leave without a person's action (the key is missing, the file is
//     damaged or was keyed by another kind of custody, its version is not supported, or the build has no custody at
//     all, keycustody.KindUnavailable, and a store file exists): the plugin's ID is recorded on the list of erasures
//     owed, durably, and then the uninstall completes, and a fixed reason is logged. If the ID cannot be recorded (the
//     list cannot be written, or cannot be read: ErrOwedListUnreadable), the uninstall stays incomplete, likewise,
//     because completing would lose what is owed. The plugin's records are ciphertext that this host cannot open,
//     erasing them takes the reset of the store by a person or a store that can be read again, and holding the
//     uninstall until then would keep the plugin's ID from ever being installed again, which is why it completes. What
//     it leaves on disk is the store file, with the plugin's records in it, and the ID on the list. The records are
//     erased when the host next has the store Ready: at the start before any plugin loads, when the plugin is
//     installed again, and before any read or write of its records, which waits for that (OwnerView). The same ID
//     installed again therefore never reads or owns them.
//
// A first installation that rolls back is told to these records as an uninstall is, because a plugin that does not end up
// installed owns none: a user could enter a credential for it while its process ran. The manager calls OnPluginUninstalled once
// that process is gone and its bind retired, and before any file of the installation is moved, and the answer is the table above
// with one difference: a rollback cannot stay incomplete and be retried from a marker, so what would keep an uninstall incomplete
// (no store, a custody that did not answer, an erase that failed, a context that ended) is recorded as owed by the manager
// instead (eraseFailedInstall), and a rollback whose erasure cannot be recorded either ends as one that requires recovery. An
// update that rolls back erases nothing: the plugin stays installed, and its records are the user's. A rollback that cannot stop
// its candidate cannot erase: the manager has the erasure owed without erasing (oweFailedInstall), and the installation of the ID
// that follows settles it first, as it does after an uninstall that owed.
//
// An erase and a write of the plugin's records never overlap, and a write never lands after the erase. The erase takes the gate of
// the writes (writeGate) for the store's erase and for nothing else, and every write that StoredCredentials makes takes the same
// gate for the whole of its read-modify-write. A write that is under way when a plugin is uninstalled is therefore finished
// first, and what it wrote is erased with the rest; a write that comes after the erase finds the plugin's records gone; and a
// plugin that is not bound can have none made (an uninstall unloads the plugin, which retires its bind, before it erases). So
// once OnPluginUninstalled has answered nil, nothing writes a record of that plugin until it is installed and bound again. The gate
// is one for all plugins, not one for each: every call of the store takes the store's own lock for as long as it runs, and a
// write rewrites the whole sealed file, so that the store lets one call at a time through and a gate for each plugin would keep
// no concurrency that the store gives. A read (a lease, the current lease, the snapshot of a subscription) never takes it. The reset
// of the store takes it for the whole of its length (credential_reset.go), so that nothing is written while the store is erased, and a
// write that was under way when it began is finished first and erased with the rest.
//
// The bindings of a plugin's connections are writes of its records and obey the same rule (credential_binding.go): a change of one
// takes the gate and checks under it that the plugin is bound, a clear as well as a set, because a clear that leaves other slots of a
// connection bound writes its record again. What the manager holds of them in memory, which a writer reads under the gate, is dropped
// under the gate too, right after the store's erase and whatever it answered (erased), so that to a writer the erase of a plugin's
// records and the end of the table that described them are one step.
//
// The records of the bindings of a connection that was removed are removed with it, or owed a removal until the store can be read
// (credential_unbind.go): what is owed is a second list, kept beside the list of erasures and settled at the same door, and an erase
// of a plugin's records ends what it owed for them.
//
// Prompts. Only an operation that a person asked for through the credential service (CredentialService: to enter, replace, rename,
// delete or list a credential, to set or clear a binding, and to reset the store, which opens the store without prompts because
// its erase needs no key) may let the key custody prompt. A keychain prompts when it is locked or
// does not admit this program, and a prompt waits for as long as the person takes, while the store's lock, this type's and the
// connection's are held, so that the status, every other plugin's reads, installs and the start of a connection wait behind it.
// Everything else that reaches the records runs under keycustody.WithoutPrompts, and a custody that would have prompted is a
// custody that is locked: the open of the store at the start of the host, the status, the settle of erasures that are owed (at the
// start and before an install), the uninstall observer (which serves the rollback of an install as well), the read of a
// connection's bindings at its start, the settlement of the removals of bindings that are owed (the removal of a connection itself asks
// nothing of the store: it writes the removal down, credential_unbind.go), and every read that a plugin
// makes of its own credentials (Lease, Current, Subscribe and Reject of StoredCredentials, which answer
// credentialhost.ErrSignInRequired). A new way into the records is of the second kind unless a person's request reaches it.
type CredentialRecords struct {
	storeFor func(ctx context.Context) (recordStore, error)
	custody  keycustody.Kind
	// startUnanswered says that the store did not answer the start within its budget, which the start's later reads of it
	// take for a store that cannot be read, and do not wait for again.
	startUnanswered bool
	logger          logging.Logger
	// mu is held for every use of the list and for each settlement of an owner, so that checking the list and acting on
	// the answer is one step. It is held while the store is called, and is not the manager's. A wait for it ends with the context of
	// the waiter, which then holds nothing: the reset of the store holds it for the whole of its length, and what waits behind that
	// gives up when its own context ends.
	mu   writeGate
	owed owedList
	// resets counts the resets of the store that erased it (credential_reset.go). It is added to under mu, once the store has erased
	// everything, and read with no lock by an operation that is going to decide that an erasure is owed, before it looks at the store:
	// record puts the owner on the list only while the count is what it was then. What the decision was made over went with the reset,
	// the list with it, and nothing of the world that was erased is put back on a list after it.
	resets atomic.Uint64
	// unfinished is the store that a reset began on and did not finish, held under mu until a reset does: the store keeps on its handle the
	// ids of the keys that the files it erased named, and the repeat deletes them only through that handle. A repeat on another handle finds
	// the directory empty and deletes none of them. It is nil when no reset is unfinished.
	unfinished recordStore
	// legacyClean says that the store was listed once and holds no record of kind credential that a plugin owns (legacyLocked). It is
	// guarded by mu, and the reset of the store, which erases everything, takes it back.
	legacyClean bool
	// unbind is the list of the records of bindings that are owed a removal, and loose the removals that could not be put on it, which
	// are kept for this run (credential_unbind.go). unbindMu guards both and is a leaf: it is held for the file operations of the list
	// and for nothing else, never while the store, the key custody or another lock is waited for, so that a removal is written down
	// without waiting for what a person's keychain dialog holds (mu among it).
	unbindMu sync.Mutex
	unbind   owedList
	loose    map[string]struct{}
	// holds is the owners that hold, or may hold, a record of bindings in the store, and holdsKnown says that it is all of them: they are
	// learned from one listing when the host starts (learnBindingOwners) and kept current by every write of a binding, the end of an
	// owner's records and the reset of the store (knowsNoBindings, credential_unbind.go). unbindMu guards both.
	holds      map[string]struct{}
	holdsKnown bool
	// writes is the gate of the writes of the records and of the erase of them.
	writes writeGate
	// erased is called with the gate of the writes held, once the store's erase of a plugin's records was made, whatever it answered:
	// the manager drops what it holds of the plugin's bindings there (SetCredentialRecords). It is set before plugin operations begin,
	// and is nil for records that no manager holds.
	erased func(pluginID string)
	// deleted is called with the ID of a credential or a recipe that the store deleted through the host's view (OwnerRecords.Delete), or
	// deleted and owes its last steps for, whichever caller deleted it, a record that fails authentication included: what the host holds of
	// a credential, which a recipe may read as an input, or of a credential that a plugin issues, is forgotten there (newIssuedCredentials).
	// It is not called for a record that was not deleted, or for a binding. It is set before plugin operations begin, and is nil for
	// records that nothing holds a credential of.
	deleted func(id string)
	// observed counts the reads of the store's status that could tell (credential_status.go), under mu: the order in which the store
	// was looked at.
	observed uint64
	// wake and quit are of the goroutine that runs the hook of the changes of the records (credential_change.go). They are set
	// before plugin operations begin, and are nil for records that nothing watches.
	wake, quit chan struct{}
	stop       sync.Once
}

// writeGate is the gate that a write of a plugin's records and the erase of them take, one holder at a time, so that they do
// not overlap. Its zero value is open, and a wait for it ends with the context of the waiter, which then holds nothing.
type writeGate struct {
	once sync.Once
	slot chan struct{}
}

func (g *writeGate) enter(ctx context.Context) error {
	g.once.Do(func() { g.slot = make(chan struct{}, 1) })
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case g.slot <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// hold takes the gate and waits for it for as long as its holders take: for what must be done whatever has become of the caller's
// context, which is what puts an erasure on the list of those that are owed.
func (g *writeGate) hold() {
	g.once.Do(func() { g.slot = make(chan struct{}, 1) })
	g.slot <- struct{}{}
}

func (g *writeGate) leave() { <-g.slot }

// enterWrites takes the gate of the writes of the records, or fails with the error of the context when it ends first. A caller
// that writes a plugin's record takes it before it reads what it will write from, and keeps it until it has written: that is
// what keeps the erase of an uninstall from running in between. Every call is paired with leaveWrites.
func (c *CredentialRecords) enterWrites(ctx context.Context) error { return c.writes.enter(ctx) }

func (c *CredentialRecords) leaveWrites() { c.writes.leave() }

var (
	_ UninstallObserver = (*CredentialRecords)(nil)
	_ owedSettler       = (*CredentialRecords)(nil)
)

// NewCredentialRecords returns the host's side of the credential store's records. root is the state root, where the list
// of erasures owed lives beside the store. storeFor gives the store for one attempt: the one the host holds, or one
// opened for the attempt when the host has none that can be used. It answers an error when no store can be had right now,
// and that keeps an uninstall incomplete. custody is the kind of key custody the host wired: a store file that a build
// with no custody (keycustody.KindUnavailable) cannot open is a state that only a person can end, while a custody that
// exists and did not answer may answer the next time.
func NewCredentialRecords(
	root *appstate.ScopedRoot, storeFor func(ctx context.Context) (*credentialstore.Store, error), custody keycustody.Kind,
	logger logging.Logger,
) *CredentialRecords {
	return &CredentialRecords{
		storeFor: func(ctx context.Context) (recordStore, error) {
			store, err := storeFor(ctx)
			if err != nil {
				return nil, err
			}
			return store, nil
		},
		custody:         custody,
		startUnanswered: false,
		logger:          logger,
		mu:              writeGate{once: sync.Once{}, slot: nil},
		resets:          atomic.Uint64{},
		unfinished:      nil,
		legacyClean:     false,
		observed:        0,
		owed:            owedList{root: root, fault: nil, unsynced: false, bindings: false},
		unbindMu:        sync.Mutex{},
		unbind:          owedList{root: nil, fault: nil, unsynced: false, bindings: false},
		loose:           nil,
		holds:           nil,
		holdsKnown:      false,
		writes:          writeGate{once: sync.Once{}, slot: nil},
		erased:          nil,
		deleted:         nil,
	}
}

// OnPluginUninstalled erases the plugin's records, or records the erasure as owed. The errors it returns are the store's
// own fixed values, this package's and the context's: none carries a record, a key or a path. The store's erase runs under the
// gate of the writes, so that a write of the plugin's records that is under way is finished first; a wait for the gate that
// the context ends is an error, and keeps the uninstall incomplete as a store that cannot be had does. A reset of the store that
// runs while the uninstall is under way, after the count of resets is read and before the plugin is put on the list, has erased
// everything that the erasure would have been owed over: the plugin is not put on a list that the reset had erased, and the
// uninstall completes.
func (c *CredentialRecords) OnPluginUninstalled(ctx context.Context, pluginID string) error {
	// Not a person's request: it never prompts, and an erasure that cannot be made now is owed (see CredentialRecords).
	ctx = keycustody.WithoutPrompts(ctx)
	// What an erasure is owed over is the store as it is from here on: the count is read before the store is looked at, so that a reset
	// that has run by the time the plugin would be put on the list is known to have run after this look.
	resets := c.resetCount()
	store, err := c.storeFor(ctx)
	if err != nil {
		return err
	}
	err = c.erase(ctx, store, pluginID)
	if err == nil || errors.Is(err, credentialstore.ErrInvalid) {
		// ErrInvalid is the store's refusal of an owner it cannot name: the one argument EraseOwner has, and what eraseOwnerOf answers for the
		// host's own owner, which no plugin is. A plugin ID that is not 1 to credentialstore.MaxOwnerBytes of its alphabet can own no
		// record, so nothing is owed. What the plugin was owed for the records of its bindings ends with its records, for records that a
		// manager holds.
		if c.erased != nil {
			c.endUnbinds(pluginID)
		}
		return nil
	}
	state := store.State()
	if !c.needsAPerson(state) {
		return err
	}
	if err = c.recordSince(pluginID, resets); err != nil {
		if errors.Is(err, errOwedErasedByReset) {
			return nil
		}
		reason := owedReasonNotRecorded
		if errors.Is(err, ErrOwedListUnreadable) {
			reason = owedReasonListUnreadable
		}
		c.logger.Warnw(ctx, credentialNotRecorded, "pluginID", pluginID, "reason", reason)
		return err
	}
	c.logger.Warnw(ctx, credentialLeftBehind, "pluginID", pluginID, "reason", string(state))
	return nil
}

// erase has the store erase the plugin's records with no write of them under way and none starting: the gate of the writes is held
// for that call, for the erase of the recipes of other plugins that name the plugin as their issuer (eraseIssuedBy), which is made
// once the plugin's own records are erased, and for the manager's drop of what it holds of the plugin's bindings in memory (erased),
// which is made whatever the erase answered, and for nothing else, not for the owed list that a failed erase leads to.
func (c *CredentialRecords) erase(ctx context.Context, store recordStore, pluginID string) error {
	if err := c.enterWrites(ctx); err != nil {
		return err
	}
	defer c.leaveWrites()
	defer c.noteChange()
	// Once, whatever becomes of the erase: the uninstall ends the plugin's part of the records either way.
	err := eraseOwnerOf(ctx, store, pluginID)
	if err == nil {
		err = eraseIssuedBy(ctx, store, pluginID)
	}
	if c.erased != nil {
		c.erased(pluginID)
	}
	return err
}

// eraseOwnerOf has the store erase the records of the owner, for the uninstall of a plugin and for what an uninstall left owed. The host's own
// owner (credentialstore.HostOwner) is no plugin: its records are the host's credentials and the recipes of the credentials that plugins
// issue, which no uninstall erases, so it is refused as the store refuses an owner that it cannot name (ErrInvalid), and nothing is erased,
// whatever ID reaches this point. The door refuses it in the same way (OwnerView).
func eraseOwnerOf(ctx context.Context, store recordStore, owner string) error {
	if owner == credentialstore.HostOwner {
		return fmt.Errorf("%w: owner", credentialstore.ErrInvalid)
	}
	return store.EraseOwner(ctx, owner)
}

// resetCount is the number of resets that have erased the store: what an operation that may owe an erasure reads before it looks at
// the store, and gives to recordSince (see CredentialRecords.resets).
func (c *CredentialRecords) resetCount() uint64 { return c.resets.Load() }

// record puts the plugin on the list of erasures owed, and answers nil only when that is on the disk. The decision to owe it is made
// as of now: a reset that has erased the store by the time the list is changed has erased what was owed, and the answer is
// errOwedErasedByReset (recordSince).
func (c *CredentialRecords) record(pluginID string) error {
	return c.recordSince(pluginID, c.resetCount())
}

// recordSince puts the plugin on the list of erasures owed, and answers nil only when that is on the disk. since is the count of
// resets (resetCount) that was read before the decision to owe was made, over the store as it was then: when a reset has erased the
// store since, what was owed went with it, the list included, and the answer is errOwedErasedByReset, with the list as the reset left
// it. It waits for the list for as long as its holders take, whatever has become of the caller's context: an erasure that is owed is
// put on the list, or the caller says that it could not be (a rollback cannot be retried from a marker).
func (c *CredentialRecords) recordSince(pluginID string, since uint64) error {
	if pluginID == credentialstore.HostOwner {
		// The host's own owner is no plugin's: nothing is owed over it, and it is never put on a list that an erasure is made from.
		return fmt.Errorf("%w: owner", credentialstore.ErrInvalid)
	}
	c.mu.hold()
	defer c.mu.leave()
	if c.resets.Load() != since {
		return errOwedErasedByReset
	}
	return c.owed.add(pluginID)
}

// needsAPerson says whether the store, in this state, is one that this installation cannot leave without a person's
// action. An error of the erase in any other state keeps the uninstall incomplete, and so does a state this code does
// not know: it never completes over what it has not decided.
func (c *CredentialRecords) needsAPerson(state credentialstore.State) bool {
	switch state {
	case credentialstore.LockedKeyMissing, credentialstore.LockedKindMismatch, credentialstore.LockedDamaged,
		credentialstore.LockedUnsupportedVersion:
		return true
	case credentialstore.LockedNoCustody:
		// The store says "no custody" both for a build that has none and for a custody that did not answer.
		return c.custody == keycustody.KindUnavailable
	case credentialstore.Empty, credentialstore.Ready, credentialstore.LockedCustodyLocked:
		return false
	}
	return false
}
