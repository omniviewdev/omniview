package credentialstore

import (
	"context"
	"errors"
)

// IndexEntry is what the store file says in the clear of one record: its id, its owner and its kind, and nothing else (format.go says
// what the clear part of a record is). Nothing of it is authenticated by being listed.
type IndexEntry struct {
	ID    string
	Owner string
	Kind  Kind
}

// UnauthenticatedIndex lists, in order of id, the clear index of the store file: the id, the owner and the kind of each record of the
// owner and the kind (an empty owner matches every owner, and an empty kind every kind). It is for a caller that has to decide something
// about records while the key that opens them is not available, and that can bear an answer that nothing authenticates: its own read
// failed with ErrLocked and one of ErrNoCustody, ErrCustodyLocked, ErrKeyMissing and ErrKindMismatch. A store that is Ready answers as
// well, because its key was there when it was opened and a keychain can lock after that: what it lists is the image that the Store
// authenticated when it read or wrote the file, so long as the file on the disk is still that generation (below). A store that is locked
// as damaged or of a format that this build does not know answers that lock, and one that is Empty answers ErrInvalid.
//
// What it is worth. Without the key the file authenticates nothing: its tag, which covers every clear field, can only be checked with the
// key. What this lists for a store that was opened without its key is the framing that the parser has checked (the lengths, the character
// sets, the order of the ids) and nothing more. So someone who can write the state root can have it leave a record out, or put one in, and
// so can damage that nobody did: one bit flipped in the id of a record can leave a valid id, and the list then has the record under another
// one. The store accepts the same of the deletion of the whole file, which reads as Empty: a writer that has the user's own rights is
// outside what it defends against. This returns what the file says and holds no opinion on whether the file is the one that the store wrote:
// which ids are well formed for the records that a caller makes is the caller's to say, and the caller refuses a list that has one that is
// not. A caller therefore uses the list for a decision that it makes again at its next call, once the key is back, and never keeps what it
// concluded as if it were known; it never lets the list choose what a record holds, or open, replace or remove one. An entry is all that
// this returns: no wrapped key, no payload and not the length of either, which would say more of a secret than the clear part of the file
// does.
//
// Which generation. The recovery rules (settle in settle.go) choose among the files by a tag, and only the key can check one, so this
// answers only for a directory in which they cannot choose another file than the store file: it has the structure of a generation, and
// neither the temporary file nor the old file has (what they are otherwise, zeros or junk, is what a settlement removes, and is left
// alone here). A directory with two generations in it is between two writes, and one with none, with a store file that is zeros or
// junk, with a name that is not a private regular file, or with a file over the size bound is not one that a write leaves: each is the
// error of LockedDamaged, and a file of another format version is the error of LockedUnsupportedVersion, whatever the key would have
// made of it. The files are read as a settlement reads them, through the root and never through a link, each at most one byte beyond
// the bound of a file before anything is parsed. A Ready store holds a generation that it authenticated, and its answer is that one's
// entries, whatever the clear bytes of the file are now: the key vouched for the image and cannot vouch for the file. The store file must
// be that generation (the same store id and generation number); a file that is another one, which another Store wrote or damage made, is the
// error of LockedDamaged, since the Store cannot say without the key which is the newer.
//
// What it does. It takes the Store's lock and then the directory's, as every operation does, so that no other Store is inside a
// replacement or wipes the old file while it reads. It writes nothing and removes nothing but for what taking the directory's lock makes when
// it is not there, the lock file, as every operation does (a state root that cannot make it answers ErrIO, and the caller is refused): it does
// not settle, repair or wipe, and a leftover is for the next Open that has the key. It never asks the custody, and it changes nothing of the
// Store: not its image, and not its state, which a name of the lock that is not a file (the error of LockedDamaged) leaves as it was.
func (s *Store) UnauthenticatedIndex(ctx context.Context, owner string, kind Kind) ([]IndexEntry, error) {
	if owner != "" && !validOwner(owner) {
		return nil, fieldError(ErrInvalid, "owner")
	}
	if kind != "" && !kind.valid() {
		return nil, fieldError(ErrInvalid, "kind")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	leave, err := s.enterWithoutKey(ctx)
	if err != nil {
		return nil, err
	}
	defer leave()
	cands, err := s.inspect()
	if err != nil {
		return nil, ErrIO
	}
	disk, err := generationWithoutKey(&cands)
	if err != nil {
		return nil, err
	}
	image, err := s.listed(disk)
	if err != nil {
		return nil, err
	}
	entries := make([]IndexEntry, 0, len(image.entries))
	for i := range image.entries {
		e := &image.entries[i]
		if (owner == "" || e.owner == owner) && (kind == "" || e.kind == kind) {
			entries = append(entries, IndexEntry{ID: e.id, Owner: e.owner, Kind: e.kind})
		}
	}
	return entries, nil
}

// enterWithoutKey starts UnauthenticatedIndex: it takes the Store's lock and then the directory's, and refuses a Store whose state is not
// one that the operation answers for. It settles nothing and reads nothing, it never asks the custody, and it leaves the Store as it is. The
// function that it returns ends the operation.
func (s *Store) enterWithoutKey(ctx context.Context) (func(), error) {
	s.mu.Lock()
	if err := s.indexable(); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	unlock, err := s.lockDirectory(ctx)
	if errors.Is(err, errLockBlocked) {
		// Something that is not a regular file is where the lock is: nothing can be looked at, and the Store is left as it is.
		s.mu.Unlock()
		return nil, LockedDamaged.lockError()
	}
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	return func() {
		unlock()
		s.mu.Unlock()
	}, nil
}

// indexable says whether the state is one that UnauthenticatedIndex answers for: Ready, and every state of a store that is locked for want
// of its key. The other locks are answered with their own error, and an Empty store has no index.
func (s *Store) indexable() error {
	switch s.state {
	case Ready, LockedNoCustody, LockedCustodyLocked, LockedKeyMissing, LockedKindMismatch:
		return nil
	case Empty:
		return fieldError(ErrInvalid, "state")
	case LockedDamaged, LockedUnsupportedVersion:
	}
	return s.state.lockError()
}

// generationWithoutKey is the image that the store file holds when no other file could be the store's, which is the one case in which the
// recovery rules choose without the key, and the error of the lock that the directory amounts to when it is not.
func generationWithoutKey(cands *[slots]*candidate) (*fileImage, error) {
	if state, locked := lockedBy(cands); locked {
		return nil, state.lockError()
	}
	if cands[slotStore].class != classWhole || cands[slotNew].class == classWhole || cands[slotOld].class == classWhole {
		return nil, LockedDamaged.lockError()
	}
	return cands[slotStore].image, nil
}

// listed is the image whose entries the index lists: the file's own for a store that was opened without its key, and for a Ready store the
// image that it holds, which it authenticated, so long as the file is that generation of it. Any other file is one that the Store cannot
// vouch for.
func (s *Store) listed(disk *fileImage) (*fileImage, error) {
	if s.state != Ready {
		return disk, nil
	}
	held := s.image
	if held == nil || disk.header.storeID != held.header.storeID || disk.header.generation != held.header.generation {
		return nil, LockedDamaged.lockError()
	}
	return held, nil
}
