package credentialstore

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"slices"
)

// Reown makes the credentials of the store the host's. In one new generation it rewrites the store in the version that this build writes
// (formatVersion) and gives every record of kind credential the owner HostOwner, whoever owned it; records of kind binding keep their
// owners. Nothing else of a record changes: its id, kind, meta, secret and time of update are what they were, so that everything that
// names a record by its id goes on naming it. It answers the number of records whose owner it changed: 0 when it changed none, and when
// it failed before the new generation was committed.
//
// What it rewrites. The version is in the associated data of both seals of a record (format.go), so each record is opened under the
// version of the file that holds it and sealed again under the new one, with a new data key and new nonces. A record that fails
// authentication cannot be opened, and is copied as it is: the same bytes, under the same id, owner and kind, still damaged, still
// listed by ListWithDamaged and removed by Delete, and counted as nothing. Nothing is dropped and nothing is made up. The records that
// it opens are wiped when they have been sealed again.
//
// What it checks before it commits. The bytes of the new generation are parsed again, their tag is verified, and every record in them is
// opened and compared with the record that it replaces: the same id, kind, time of update, meta and secret, the owner that it is to have,
// and for a record that did not open, the same bytes. The number of records is the same, and so are their ids. Anything else is
// ErrNotVerified, and nothing has been written: the file that is there is still the store.
//
// How it commits. As every change of this package does (see the package documentation): the new file is written beside the store and
// flushed, the store file is set aside, the new one is renamed into its place and the directory is flushed, and then the generation that
// it supersedes, which is of the older version, is overwritten with zeros and removed. A failure or a crash at any step leaves the
// generation that was there or the new one, whole: the answer is ErrIO or ErrCommitIncomplete as for any change, and Open settles what a
// crash leaves, two generations of two versions, by their numbers and their tags. Where the directory cannot be flushed, the limit that
// the package documents holds for this change as for any. No copy of the old generation is kept, so there is no way back: a build that
// knows version 1 alone takes the new store for one of a newer version.
//
// When it writes nothing. A store that is Empty has nothing to own, and a store that is locked answers the error of its lock. A store of
// version 2 whose clear part names no credential of a plugin has nothing to move: the answer is 0 and no key is asked for, so that a
// second call is a no-op. So has one whose credentials of plugins all fail authentication: the key is asked for, and nothing is written.
// A store of version 1 is always rewritten, whatever it holds, and so is one of version 2 that holds a credential of a plugin that
// opens, as a store that this build made before the host owned its credentials may.
//
// What the caller settles first. Whether a plugin's credentials should become the host's now is not for Reown to say: an erasure that an
// uninstall of the plugin left owed is made by EraseOwner, which does not find a credential once this has moved it. An id that was moved
// is held by HostOwner: a Put of it as another owner's is ErrConflict, as for any record that another owner holds. Reown wraps a data key
// for each record in the one generation that it makes, where the limit of rewrites (maxGeneration) counts one for a generation: at most
// MaxRecords, for a store that is reowned once.
func (s *Store) Reown(ctx context.Context) (int, error) {
	return s.reown(ctx, reownRecords)
}

// errNothingToMove is the answer of the fill of a Reown that opened the records of a store that is of version 2 already and found no
// credential to move: the call is done, and writes nothing.
var errNothingToMove = errors.New("credentialstore: no credential to move")

// reown is Reown with the function that makes the records of the next generation as a parameter, so that a test can have it make what the
// check must find wrong.
func (s *Store) reown(ctx context.Context, remake func(keys *keySet, from, next *fileImage) (int, error)) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	leave, err := s.enter(ctx, false)
	if err != nil {
		return 0, err
	}
	defer leave()
	if s.state == Empty {
		return 0, nil
	}
	if err = s.state.lockError(); err != nil {
		return 0, err
	}
	from := s.image
	if from.header.version == formatVersion && !from.hasPluginCredentials() {
		return 0, nil
	}
	next := from.next()
	next.header.version = formatVersion
	moved := 0
	err = s.finish(ctx, next, func(keys *keySet) error {
		var remakeErr error
		if moved, remakeErr = remake(keys, from, next); remakeErr != nil {
			return remakeErr
		}
		if moved == 0 && from.header.version == formatVersion {
			return errNothingToMove
		}
		return nil
	}, func(keys *keySet, data []byte) error {
		return verifyReown(keys, from, data, s.maxFile)
	})
	switch {
	case err == nil || errors.Is(err, ErrCommitIncomplete):
		return moved, err
	case errors.Is(err, errNothingToMove):
		return 0, nil
	}
	return 0, err
}

// hasPluginCredentials says whether the clear part of the image, which the tag of the file authenticated, names a record of kind credential whose
// owner is not HostOwner. That a record is named there does not say that it opens: it is a reason to look, and no more.
func (f *fileImage) hasPluginCredentials() bool {
	return slices.ContainsFunc(f.entries, func(e entry) bool { return e.kind == KindCredential && e.owner != HostOwner })
}

// reownRecords makes the records of next, which is from with the version that this build writes and the records of from still in it: each
// record that opens is sealed again under the version of next, owned by HostOwner if it is a credential, and each that does not open is
// left as it is, which is what next holds of it already. It answers the number of records whose owner it changed.
func reownRecords(keys *keySet, from, next *fileImage) (int, error) {
	moved := 0
	for i := range from.entries {
		record, err := keys.open(&from.header, &from.entries[i])
		if err != nil {
			continue
		}
		if record.Kind == KindCredential && record.Owner != HostOwner {
			record.Owner = HostOwner
			moved++
		}
		sealed, sealErr := keys.seal(&next.header, &record)
		record.Wipe()
		if sealErr != nil {
			return 0, sealErr
		}
		next.entries[i] = sealed
	}
	return moved, nil
}

// verifyReown checks the bytes of the next generation, which is to replace the generation from, as Reown documents: it is the same store one
// generation on, in the version that this build writes, whose tag verifies, with a record for each record of from, in the same order, and each
// of them what reowned says.
func verifyReown(keys *keySet, from *fileImage, data []byte, limit int) error {
	image, err := parseFile(data, limit)
	split := len(data) - fileTagSize
	if err != nil || !keys.verify(data[:split], data[split:]) {
		return ErrNotVerified
	}
	was, now := &from.header, &image.header
	if now.version != formatVersion || now.storeID != was.storeID || now.generation != was.generation+1 || now.custody != was.custody ||
		now.keyID != was.keyID || len(image.entries) != len(from.entries) {
		return ErrNotVerified
	}
	for i := range from.entries {
		if !reowned(keys, was, &from.entries[i], now, &image.entries[i]) {
			return ErrNotVerified
		}
	}
	return nil
}

// reowned says that the entry made of the entry old holds what Reown is to make of it: for a record that opens, the same id, kind, time of
// update, meta and secret, owned by HostOwner if it is a credential and by its owner if not; for one that does not open, the same bytes.
func reowned(keys *keySet, was *header, old *entry, now *header, made *entry) bool {
	if made.id != old.id || made.kind != old.kind {
		return false
	}
	before, err := keys.open(was, old)
	if err != nil {
		return made.owner == old.owner && bytes.Equal(made.wrapped, old.wrapped) && bytes.Equal(made.payload, old.payload)
	}
	defer before.Wipe()
	after, err := keys.open(now, made)
	if err != nil {
		return false
	}
	defer after.Wipe()
	owner := before.Owner
	if before.Kind == KindCredential {
		owner = HostOwner
	}
	return after.Owner == owner && after.Updated.Equal(before.Updated) && maps.Equal(after.Meta, before.Meta) &&
		bytes.Equal(after.Secret(), before.Secret())
}
