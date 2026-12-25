package credentialstore

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/keycustody"
)

// Store is an encrypted store of records in one file of a state root. It is safe
// for concurrent use, by many goroutines and by more than one Store on the same
// root: every operation takes an advisory lock on a lock file beside the store
// file, settles what an interrupted write left, and reads the file again, through
// the same authenticated path as Open, if another Store changed it. A commit is so
// always the generation on disk plus one, and a Store never writes from a stale
// image: before a mutation signs the next generation it checks the tag of the file on
// disk with the same key, and writes nothing over a file that is not the generation it
// holds. The lock is advisory: a program that does not take it, a backup tool for
// one, can read the file in the middle of a replacement, and one that has the file
// open while it is wiped can read some of its old bytes and some zeros. A second
// process on the state root is excluded by the root lock of the state service, not by
// this lock. A Store holds no key and no plaintext between calls: it asks its
// custody for the key when an operation needs it and destroys the key when the
// operation ends.
type Store struct {
	root    *appstate.ScopedRoot
	custody keycustody.Custody
	clock   func() time.Time
	// fault is called before each step that changes a file, and may stop it there
	// by returning an error. Tests use it to fail a step and to capture the
	// directory as a crash at that step would leave it. It is nil in the host.
	fault func(step string) error
	// flushFn replaces the flush of the directory, so that a test can make it say that
	// the file system cannot flush a directory, or that the flush failed. It is nil in
	// the host.
	flushFn func() (flushed bool, err error)
	// writeThrough says that a rename returns only when it is on the disk, so that no
	// flush is needed to know that it is. It is the platform's, and a test can set it.
	writeThrough bool
	// maxFile is the size of the largest file the store writes, and the most that it reads of a file before it is
	// authenticated. It is maxFileBytes, and a test can set it lower.
	maxFile int

	mu    sync.RWMutex
	state State
	// advice is what the custody said is missing, when its failure made the state, or "" (see lockError).
	advice string
	// image is the authenticated file, ciphertext only, while the state is Ready.
	image *fileImage
	// lockFile is the lock file while the directory's lock is held, and nil otherwise:
	// the record of a first write is in it. lockSingle says that it has no other name: a
	// lock file that has another name is shared, and a record is neither trusted from it
	// nor written to it, because writing would reach the other names.
	lockFile   *os.File
	lockSingle bool
	// unflushed says that the directory may hold a change that is not on the disk,
	// because a write answered ErrCommitIncomplete: the next operation flushes it first.
	unflushed bool
	// owed says that a settlement did not finish, or left a record to remove: the next
	// operation settles again, whatever the directory looks like.
	owed bool
	// unfinished is the ids of the keys that a Reset read from the files it was erasing and could not finish: the next Reset deletes
	// them once the files are gone, which the files can no longer say.
	unfinished []keycustody.KeyID
}

// Open returns the store in root, whose key comes from custody and whose records
// are stamped by clock. It creates the lock file, which is empty unless a first
// write left a record in it, and no store file and no key. It settles what a failed
// or interrupted write left beside the store file, as settle describes, and answers
// ErrIO if it cannot make the newest generation the store's. A leftover that it cannot
// remove does not fail Open: the store is returned in the state its content dictates (Ready
// when the store file authenticates, Empty when nothing is a generation), the settlement
// stays owed, and the next call tries again: a read goes on, and a change answers ErrIO
// until the leftover is gone. A store that cannot be unlocked is still returned, with its
// State; Open again, with the cause gone, to try again.
func Open(ctx context.Context, root *appstate.ScopedRoot, custody keycustody.Custody, clock func() time.Time) (*Store, error) {
	return open(ctx, root, custody, clock, nil)
}

// storeOption changes how a Store is made. Tests use it; the host does not.
type storeOption func(*Store)

func open(
	ctx context.Context, root *appstate.ScopedRoot, custody keycustody.Custody, clock func() time.Time, fault func(string) error,
	options ...storeOption,
) (*Store, error) {
	if root == nil || custody == nil || clock == nil || !validCustodyKind(custody.Kind()) {
		return nil, fieldError(ErrInvalid, "open")
	}
	store := &Store{
		root: root, custody: custody, clock: clock, fault: fault, flushFn: nil, writeThrough: renameWritesThrough, maxFile: maxFileBytes,
		mu: sync.RWMutex{}, state: Empty, advice: "", image: nil, lockFile: nil, lockSingle: false, unflushed: false, owed: false,
		unfinished: nil,
	}
	for _, option := range options {
		option(store)
	}
	unlock, err := store.lockDirectory(ctx)
	if errors.Is(err, errLockBlocked) {
		// Something that is not a regular file is where the lock is: nothing can be looked at.
		store.state = LockedDamaged
		return store, nil
	}
	if err != nil {
		return nil, err
	}
	defer unlock()
	if err = store.settle(ctx); err != nil && !errors.Is(err, errCleanUp) {
		return nil, err
	}
	return store, nil
}

// Advice is what the custody said is missing, when its failure locked the store
// (keycustody.Advice), or "".
func (s *Store) Advice() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return keycustody.Advice(s.lockError())
}

// State returns the state this Store last saw: the one Open left it in, as its own
// operations changed it. A change that another Store made to the files is seen by
// the next operation.
func (s *Store) State() State {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state
}

// enter starts an operation. It takes the Store's own lock, and then the directory's,
// and makes the Store hold the files as they are now. The function it returns ends the
// operation: the caller defers it. Both locks are released if anything after them
// fails or panics, a custody that panics included, so that no handle is left locked.
// A locked Store stays locked until Open again, and touches nothing.
func (s *Store) enter(ctx context.Context, reading bool) (func(), error) {
	s.mu.Lock()
	if s.state != Empty && s.state != Ready {
		return s.mu.Unlock, nil
	}
	unlock, err := s.lockDirectory(ctx)
	if errors.Is(err, errLockBlocked) {
		s.state, s.image = LockedDamaged, nil
		s.mu.Unlock()
		return nil, LockedDamaged.lockError()
	}
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	released := false
	release := func() {
		if !released {
			released = true
			unlock()
			s.mu.Unlock()
		}
	}
	entered := false
	defer func() {
		if !entered {
			release()
		}
	}()
	if err = s.refresh(ctx, reading); err != nil {
		return nil, err
	}
	entered = true
	return release, nil
}

// refresh makes the Store hold the files as they are now. The caller holds the
// directory's lock, so no other Store is in the middle of a write. If a write left the
// directory unflushed it is flushed first. Then, unless the directory is as the Store
// left it, what an earlier write left is settled and the store file is read again,
// through the authenticated path of Open: a Store that was Empty sees the file that
// another Store made, and a Store never builds the next generation on an image that is
// behind the file. A leftover that cannot be removed fails a change and not a read: once
// the newest generation is in place and authenticated, a read has what it needs, and the
// settlement is owed again for the next operation.
func (s *Store) refresh(ctx context.Context, reading bool) error {
	if s.unflushed {
		if _, err := s.flushDir(); err != nil {
			return ErrIO
		}
		// The flush is done and the settlement that it makes safe is not: it is owed until it finishes, so
		// that a look that fails now does not leave a change that was committed and not finished looking
		// finished to the next call (an erase that answered nil with the erased generation still there).
		s.unflushed, s.owed = false, true
		if err := s.step(stepLook); err != nil {
			return ErrIO
		}
	}
	found, err := s.look()
	if err != nil {
		return ErrIO
	}
	if !s.owed && s.unchanged(&found) {
		return nil
	}
	err = s.settle(ctx)
	if errors.Is(err, errCleanUp) {
		if reading && (s.state == Ready || s.state == Empty) {
			return nil
		}
		return ErrIO
	}
	return err
}

// unchanged reports whether the directory is what the Store last saw, as far as a look
// and the start of the files say: for an Empty store nothing at all; for a Ready one the
// store file it holds, and either no other file or an older generation of the same store
// at the old name, which no change of this package leaves behind and which the next change
// overwrites and removes before it sets the store file aside.
func (s *Store) unchanged(found *[slots]seen) bool {
	if found[slotNew].present {
		return false
	}
	if s.state == Empty {
		return !found[slotStore].present && !found[slotOld].present
	}
	return s.state == Ready && found[slotStore].regular && s.holds(storeName, false) &&
		(!found[slotOld].present || s.keeps(found[slotOld]))
}

// keeps says that the old file is an older generation of the store.
func (s *Store) keeps(old seen) bool {
	return old.regular && s.holds(oldName, true)
}

// holds reports whether the file at name starts as the image of the Store does: the same
// store id, and the same generation, or with older set an older one.
func (s *Store) holds(name string, older bool) bool {
	if s.image == nil {
		return false
	}
	id, generation, ok := s.identityOf(name)
	if !ok || id != s.image.header.storeID {
		return false
	}
	if older {
		return generation < s.image.header.generation
	}
	return generation == s.image.header.generation
}

// identityOf reads the store id and the generation from the start of a file. It says
// no for a file it cannot read or that does not start as a file of this format: the
// caller then settles, which reads the whole of it and classifies it.
func (s *Store) identityOf(name string) ([storeIDSize]byte, uint64, bool) {
	var id [storeIDSize]byte
	file, _, err := s.root.OpenPrivateFile(name, os.O_RDONLY)
	if err != nil {
		return id, 0, false
	}
	defer file.Close()
	var head [identityBytes]byte
	if _, err = io.ReadFull(file, head[:]); err != nil {
		return id, 0, false
	}
	if string(head[:len(fileMagic)]) != fileMagic || binary.BigEndian.Uint16(head[len(fileMagic):]) != formatVersion {
		return id, 0, false
	}
	copy(id[:], head[len(fileMagic)+lenSize16:])
	return id, binary.BigEndian.Uint64(head[len(fileMagic)+lenSize16+storeIDSize:]), true
}

// structureOf parses a file's bytes: the image, and Ready, or no image and the lock that
// the file's structure amounts to.
func structureOf(data []byte, limit int) (*fileImage, State) {
	image, err := parseFile(data, limit)
	switch {
	case errors.Is(err, errUnsupportedVersion):
		return nil, LockedUnsupportedVersion
	case err != nil:
		return nil, LockedDamaged
	}
	return image, Ready
}

// evaluate decides what a file's bytes mean for this custody. It returns an error
// only if ctx is done.
//
// The order is the contract: the structure and the version first, because nothing
// else can be read of a file that has neither; then the custody kind, because a key
// of another custody is not this custody's to ask for; then the key; then the tag.
func (s *Store) evaluate(ctx context.Context, data []byte) (State, *fileImage, error) {
	image, state := structureOf(data, s.maxFile)
	if state != Ready {
		return state, nil, nil
	}
	state, err := s.authenticate(ctx, []*candidate{{name: storeName, class: classWhole, data: data, image: image, authentic: false}})
	if err != nil {
		return Empty, nil, err
	}
	if state != Ready {
		return state, nil, nil
	}
	return Ready, image, nil
}

// stateOfCustodyError says which lock a failure of the custody is. An error that
// is none of the custody's is treated as an unavailable custody: failing closed.
func stateOfCustodyError(err error) State {
	switch {
	case errors.Is(err, keycustody.ErrNoKey):
		return LockedKeyMissing
	case errors.Is(err, keycustody.ErrLocked):
		return LockedCustodyLocked
	case errors.Is(err, keycustody.ErrDamaged):
		return LockedDamaged
	default:
		return LockedNoCustody
	}
}

// custodyFailure is the error of an operation whose custody failed: the context's
// error if the context is done, else the error of the lock the failure amounts to,
// with what the custody said is missing.
func custodyFailure(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	return withAdvice(stateOfCustodyError(err).lockError(), keycustody.Advice(err))
}

// withAdvice gives the error of a locked state what the custody said is missing.
func withAdvice(err error, advice string) error {
	var locked *lockedError
	if errors.As(err, &locked) {
		locked.advice = advice
	}
	return err
}

// lockError is the error of the state of the store, or nil when the state is not a locked one.
func (s *Store) lockError() error { return withAdvice(s.state.lockError(), s.advice) }

// withKeys opens the custody key of the file image, runs fn with the keys derived
// from it, and destroys everything on the way out.
func (s *Store) withKeys(ctx context.Context, image *fileImage, fn func(*keySet) error) error {
	key, err := s.custody.Open(ctx, image.header.keyID)
	if err != nil {
		return custodyFailure(ctx, err)
	}
	defer key.Destroy()
	return key.With(func(material []byte) error {
		keys, keyErr := newKeySet(material, image.header.storeID)
		if keyErr != nil {
			return ErrNoCustody
		}
		defer keys.wipe()
		return fn(keys)
	})
}

// usable returns the image of a store that has records to read: nil for an empty
// one, an error for a locked one.
func (s *Store) usable() (*fileImage, error) {
	if err := s.lockError(); err != nil {
		return nil, err
	}
	return s.image, nil
}

// Get returns the record with the id, or ErrNotFound. A record that fails
// authentication is ErrRecordDamaged, and nothing of it is returned.
func (s *Store) Get(ctx context.Context, id string) (Record, error) {
	if !validID(id) {
		return Record{}, fieldError(ErrInvalid, "id")
	}
	if err := ctx.Err(); err != nil {
		return Record{}, err
	}
	leave, err := s.enter(ctx, true)
	if err != nil {
		return Record{}, err
	}
	defer leave()
	image, err := s.usable()
	if err != nil {
		return Record{}, err
	}
	if image == nil {
		return Record{}, ErrNotFound
	}
	index, found := image.find(id)
	if !found {
		return Record{}, ErrNotFound
	}
	var record Record
	err = s.withKeys(ctx, image, func(keys *keySet) error {
		var openErr error
		record, openErr = keys.open(&image.header, &image.entries[index])
		return openErr
	})
	if err != nil {
		return Record{}, err
	}
	return record, nil
}

// List returns the records of an owner and a kind, in order of id, without their
// secrets. An empty owner matches every owner, and an empty kind every kind. A record
// that fails authentication fails the call: a list does not skip what it cannot
// authenticate.
func (s *Store) List(ctx context.Context, owner string, kind Kind) ([]Summary, error) {
	return s.list(ctx, owner, kind, false)
}

// ListWithDamaged is List for a caller that has to tell a record that it cannot read from
// one that is not there, and that must be able to remove it (Delete): a record that fails
// authentication does not fail the call. It is listed as a Summary with Damaged set, and
// nothing of it is known but what the store keeps in the clear, its id, its owner and its
// kind. Every other record is listed as List lists it, and any other failure is still the
// call's.
func (s *Store) ListWithDamaged(ctx context.Context, owner string, kind Kind) ([]Summary, error) {
	return s.list(ctx, owner, kind, true)
}

// list is List and ListWithDamaged: keepDamaged says whether a record that fails authentication is listed as damaged, or fails the call.
func (s *Store) list(ctx context.Context, owner string, kind Kind, keepDamaged bool) ([]Summary, error) {
	if owner != "" && !validOwner(owner) {
		return nil, fieldError(ErrInvalid, "owner")
	}
	if kind != "" && !kind.valid() {
		return nil, fieldError(ErrInvalid, "kind")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	leave, err := s.enter(ctx, true)
	if err != nil {
		return nil, err
	}
	defer leave()
	image, err := s.usable()
	if err != nil {
		return nil, err
	}
	summaries := []Summary{}
	if image == nil {
		return summaries, nil
	}
	err = s.withKeys(ctx, image, func(keys *keySet) error {
		for i := range image.entries {
			e := &image.entries[i]
			if (owner != "" && e.owner != owner) || (kind != "" && e.kind != kind) {
				continue
			}
			summary, openErr := summarize(keys, &image.header, e, keepDamaged)
			if openErr != nil {
				return openErr
			}
			summaries = append(summaries, summary)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return summaries, nil
}

// summarize opens an entry and returns its summary, without the secret. An entry that fails authentication is a damaged summary when
// keepDamaged says so, and the failure of the call otherwise.
func summarize(keys *keySet, h *header, e *entry, keepDamaged bool) (Summary, error) {
	record, err := keys.open(h, e)
	switch {
	case err == nil:
		defer record.Wipe()
		return record.summary(), nil
	case keepDamaged && errors.Is(err, ErrRecordDamaged):
		return Summary{ID: e.id, Owner: e.owner, Kind: e.kind, Meta: nil, Updated: time.Time{}, Damaged: true}, nil
	}
	return Summary{}, err
}

// Put stores a record, replacing the one with the same id: with a new data key,
// whatever it held. The first Put of an empty store creates the key, through the
// custody, and the file. A Put for an id that is in the store under another owner
// or kind is ErrConflict.
func (s *Store) Put(ctx context.Context, record Record) error {
	if err := record.validate(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	leave, err := s.enter(ctx, false)
	if err != nil {
		return err
	}
	defer leave()
	if s.state == Empty {
		record.Updated = s.clock().UTC()
		return s.putFirst(ctx, &record)
	}
	if err = s.lockError(); err != nil {
		return err
	}
	record.Updated = s.clock().UTC()
	next := s.image.next()
	if err = next.admit(&record, s.maxFile); err != nil {
		return err
	}
	return s.finish(ctx, next, func(keys *keySet) error { return next.put(keys, &record) })
}

// Delete removes the record with the id. A record that is not there is not an error.
func (s *Store) Delete(ctx context.Context, id string) error {
	if !validID(id) {
		return fieldError(ErrInvalid, "id")
	}
	return s.remove(ctx, func(next *fileImage) bool { return next.remove(id) })
}

// EraseOwner removes every record of an owner, for the uninstall of a plugin. It
// is idempotent, and it succeeds on an empty store, and on one that has no record
// of the owner, without opening a key to rewrite the store: a call that finds no
// record of the owner changes nothing. The refresh that every call starts with, and
// the recovery that it may do, can still need the custody.
//
// What it erases: the records are gone from the new file, and the generations that
// held them are overwritten with zeros, flushed and removed, as the generation that any
// change supersedes is. Where the directory can be flushed that waits until the new file's
// name is known to be on the disk. Where it cannot, the new file is opened again and read
// back, compared with what was written, and the overwrite follows at once: when EraseOwner
// answers, the bytes of the erased records are zeros in the files that held them, and this
// package never restores them. It never answers nil while a generation that held an erased
// record still exists under the root: where the overwrite or the removal fails, or the look
// at the directory that would show it fails, the answer is ErrCommitIncomplete or ErrIO, the
// erase is owed, and the next call (a retry of the same call included) and the next Open
// finish it. The price is stated in the package documentation: where the directory flush
// cannot be confirmed, a power loss after the call can cost the whole store. What it does not
// erase: the custody key. The store keeps its file, with no record in it if that was the
// last owner, and its key; nothing here rotates or deletes the key, so ciphertext of the
// erased records that is still anywhere is decryptable by whoever gets the key. It makes
// no promise about copies that the file system, a snapshot, a backup or the storage
// medium keep (a file system that never writes in place, an SSD that remaps blocks), or
// about a file that had another name, which is unlinked and not overwritten. The erase
// is not cryptographic, and a uninstall that must be is a rotation of the key, which is
// for a later slice.
//
// Removing records needs the key: the tag over the file cannot be made again
// without it, so a rewrite of a file that cannot be opened would either break the
// tag or give anyone who can write the file a way to drop chosen records and have
// the store accept it; and the rule that nothing here rewrites a file it cannot
// read holds for this call as well. So on a locked store EraseOwner changes nothing
// and answers the error of the lock (errors.Is(err, ErrLocked)), which the caller
// treats as "retry": Open again once the cause is gone, then call it again. A
// failure part way, ErrIO or ErrCommitIncomplete, is retried the same way, and the
// retry of an owner that has no records left still finishes the steps that were left.
func (s *Store) EraseOwner(ctx context.Context, owner string) error {
	if !validOwner(owner) {
		return fieldError(ErrInvalid, "owner")
	}
	return s.remove(ctx, func(next *fileImage) bool { return next.removeOwner(owner) })
}

// remove is Delete and EraseOwner: a rewrite that only drops records, which drop does
// from the image of the next generation and says whether it dropped any. A drop of
// nothing writes nothing, and needs no key, but still finishes what an earlier write left.
func (s *Store) remove(ctx context.Context, drop func(*fileImage) bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	leave, err := s.enter(ctx, false)
	if err != nil {
		return err
	}
	defer leave()
	if s.state == Empty {
		return nil
	}
	if err = s.lockError(); err != nil {
		return err
	}
	next := s.image.next()
	if !drop(next) {
		return nil
	}
	return s.finish(ctx, next, func(*keySet) error { return nil })
}

// admit refuses a record that the next generation cannot hold: one whose id is in
// the image under another owner or kind, or a new one when the image is full, or one
// that would make the file larger than limit (an estimate, which finish checks against the file itself). A smaller record in place of a
// larger one always fits.
func (f *fileImage) admit(record *Record, limit int) error {
	index, found := f.find(record.ID)
	size := f.size() + record.entrySize()
	if found {
		size -= f.entries[index].size()
	}
	switch {
	case found && (f.entries[index].owner != record.Owner || f.entries[index].kind != record.Kind):
		return ErrConflict
	case !found && len(f.entries) >= MaxRecords, size > limit:
		return ErrStoreFull
	}
	return nil
}

// put seals the record and adds it to the image, in the place of the one with its id.
func (f *fileImage) put(keys *keySet, record *Record) error {
	sealed, err := keys.seal(&f.header, record)
	if err != nil {
		return err
	}
	if index, found := f.find(record.ID); found {
		f.entries[index] = sealed
	} else {
		f.entries = slices.Insert(f.entries, index, sealed)
	}
	return nil
}

// remove drops the record with the id, and reports whether there was one.
func (f *fileImage) remove(id string) bool {
	index, found := f.find(id)
	if found {
		f.entries = slices.Delete(f.entries, index, index+1)
	}
	return found
}

// removeOwner drops the records of the owner, and reports whether there were any.
func (f *fileImage) removeOwner(owner string) bool {
	before := len(f.entries)
	f.entries = slices.DeleteFunc(f.entries, func(e entry) bool { return e.owner == owner })
	return len(f.entries) != before
}

// errChanged is verifyLive's answer for a file that is not the generation the Store holds.
var errChanged = errors.New("credentialstore: the store file is not the generation this store holds")

// finish puts the next generation in the place of the file: fill, which has the keys, makes
// it what it is to be, and the file tag is made with the same keys. The key is not needed after
// that: the file is replaced without it. Before either, the file that is there is checked with
// those keys: see verifyLive.
func (s *Store) finish(ctx context.Context, next *fileImage, fill func(*keySet) error) error {
	if next.header.generation > maxGeneration {
		return ErrStoreExhausted
	}
	var data []byte
	err := s.withKeys(ctx, s.image, func(keys *keySet) error {
		if liveErr := s.verifyLive(keys); liveErr != nil {
			return liveErr
		}
		if fillErr := fill(keys); fillErr != nil {
			return fillErr
		}
		data = next.file(keys)
		if len(data) > s.maxFile {
			// The estimate of admit is the usual guard; this one is the file itself. Nothing has been written: the
			// custody key is released, the sealed record is only in next, and the store keeps its image.
			return ErrStoreFull
		}
		return nil
	})
	if errors.Is(err, errChanged) {
		// Someone changed the file under this Store, or the key is not the one it was made
		// with. Nothing is written over it: the store is locked as damaged, with the file as
		// it is, until Open looks at it again.
		s.state, s.image = LockedDamaged, nil
		return LockedDamaged.lockError()
	}
	if err != nil {
		return err
	}
	result, err := s.replace(data, true)
	switch result {
	case replaced:
		s.image = next
	case kept:
	case lost:
		s.state, s.image = LockedDamaged, nil
	}
	return err
}

// verifyLive checks, with the keys that the next generation is about to be signed with,
// that the file at the store's name is the generation the Store holds: it has the store id
// and the generation of the image, and its tag verifies. The look at the start of the file
// that decides whether to settle says only that the file has not been replaced; a file whose
// body or tag was changed, or a key that is not the one the file was made with, shows only
// here, and a Store must not write the next generation over a file it never authenticated.
func (s *Store) verifyLive(keys *keySet) error {
	file, _, err := s.root.OpenPrivateFile(storeName, os.O_RDONLY)
	if err != nil {
		return ErrIO
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, int64(s.maxFile)+1))
	if err != nil {
		return ErrIO
	}
	image, err := parseFile(data, s.maxFile)
	if err != nil {
		return errChanged
	}
	split := len(data) - fileTagSize
	if image.header.storeID != s.image.header.storeID || image.header.generation != s.image.header.generation ||
		!keys.verify(data[:split], data[split:]) {
		return errChanged
	}
	return nil
}

// putFirst makes the first file of an empty store: the key, then the file. The key of a
// first write that did not finish is used again, and a new one is recorded before it is
// made (see pending.go). If the file is not in place the key is deleted again and the
// record removed, but only a key that this call made, and only when no temporary file that
// names it may be left (abandonFirst).
func (s *Store) putFirst(ctx context.Context, record *Record) error {
	keyID, key, made, err := s.firstKey(ctx)
	if err != nil {
		return err
	}
	defer key.Destroy()
	image := &fileImage{
		header: header{
			version:    formatVersion,
			storeID:    [storeIDSize]byte{},
			generation: 1,
			custody:    s.custody.Kind(),
			keyID:      keyID,
		},
		entries: nil,
	}
	_, _ = rand.Read(image.header.storeID[:]) // Read never fails.
	var data []byte
	err = key.With(func(material []byte) error {
		keys, keyErr := newKeySet(material, image.header.storeID)
		if keyErr != nil {
			return ErrNoCustody
		}
		defer keys.wipe()
		if putErr := image.put(keys, record); putErr != nil {
			return putErr
		}
		data = image.file(keys)
		if len(data) > s.maxFile {
			return ErrStoreFull
		}
		return nil
	})
	if err == nil {
		var result outcome
		result, err = s.replace(data, false)
		if result == replaced {
			s.state, s.image = Ready, image
			if err == nil && s.clearPendingKey() != nil {
				// The file is in place and the record of the key is not yet gone: the next
				// operation removes it.
				s.owed = true
				return ErrCommitIncomplete
			}
			return err
		}
	}
	s.abandonFirst(ctx, keyID, made)
	return err
}

// firstKey returns the key of a first write, its id, and whether this call made it: the key
// that an earlier first write recorded and did not finish with, or a new one, recorded before
// it is made. A recorded key that exists is used as it is, whoever made it, and is not this
// call's to delete. One that the custody does not have is made again under the same id. One
// that is damaged, or that may be behind a lock that the write does not open
// (keycustody.ErrNotSeen), is left where it is, and the write goes on under a new id. A custody that
// is not there is refused before anything is recorded.
//
// The record is in a file that anyone who can write the state root can write, and so can name
// a key that another store needs. The worst that can follow is that this store is made under
// that key: it is used, never deleted, because only a key that a call made is one it deletes.
// Writing the record needs the rights of the user, which are the rights to delete the file of
// that store, and that is outside what this store protects against.
func (s *Store) firstKey(ctx context.Context) (keycustody.KeyID, keycustody.Key, bool, error) {
	if s.custody.Kind() == keycustody.KindUnavailable {
		return "", keycustody.Key{}, false, LockedNoCustody.lockError()
	}
	if id, recorded := s.pendingKey(); recorded {
		key, err := s.custody.Open(ctx, id)
		switch {
		case err == nil:
			return id, key, false, nil
		case errors.Is(err, keycustody.ErrNoKey):
			return s.createKey(ctx, id)
		case errors.Is(err, keycustody.ErrDamaged), errors.Is(err, keycustody.ErrNotSeen):
			// No file refers to it; it stays where it is, if it is there at all.
		default:
			return "", keycustody.Key{}, false, custodyFailure(ctx, err)
		}
	}
	id := keycustody.NewKeyID()
	if err := s.recordPendingKey(id); err != nil {
		return "", keycustody.Key{}, false, ErrIO
	}
	return s.createKey(ctx, id)
}

// createKey makes the key with the id in the custody. This call made it.
func (s *Store) createKey(ctx context.Context, id keycustody.KeyID) (keycustody.KeyID, keycustody.Key, bool, error) {
	key, err := s.custody.Create(ctx, id)
	if err != nil {
		return "", keycustody.Key{}, false, custodyFailure(ctx, err)
	}
	return id, key, true, nil
}

// abandonFirst ends a first write whose file is not in place. A key that this call made is
// deleted, and the record of it removed, when nothing can be left that needs it: a temporary
// file that is still there is a generation that the next Open or change makes the store's,
// and it needs the key, so then both stay. A key that this call did not make is never deleted:
// it was recorded by an earlier first write, or by someone else, and its record stays, so that
// the next first write uses it again. If the key cannot be deleted its record stays too. The
// context may be done, and the key that was made must go all the same.
func (s *Store) abandonFirst(ctx context.Context, keyID keycustody.KeyID, made bool) {
	if !made {
		return
	}
	found, err := s.look()
	if err != nil || found[slotNew].present {
		return
	}
	if s.custody.Delete(context.WithoutCancel(ctx), keyID) != nil {
		return
	}
	_ = s.clearPendingKey()
}
