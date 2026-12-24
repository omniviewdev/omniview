// Package keyhash stores the values of the keys of a sensitive kind as keyed hashes.
//
// A key joins two resources of two plugins when both carry the same value of a kind (backend/pkg/graphextract). A value of a sensitive kind must not
// reach the history, a log or a window, and the history joins by comparing bytes, so the host sends the keyed hash of the value in its place: the same
// value of the same kind gives the same hash for as long as the key lasts, and nothing but the host can make or check one. The key is a key of the host's
// custody (internal/keycustody), 32 bytes made once for one scope, that never leaves it: [keycustody.Key.With] lends a copy of the bytes to one call and
// wipes it. The hash is HMAC-SHA-256 over the kind and the value, so that a hash is compared only with the hash of its own kind: the same text under
// two kinds is two hashes.
//
// The scope is a [keycustody.KeyID], which is no secret and is kept in a small record next to what the key protects: the history of the same state
// root. It is made when the first hash is asked for: the id is recorded first and the key made after it, so that a crash between the two leaves a record
// with no key, which the next start makes a key for, and never a key that nothing names. The record is written whole, to a file of its own in the same
// directory, flushed to the disk and renamed into place, so that a crash leaves no record or the whole of one, and never a part of an id.
//
// A scope is made only when the state root has no record: the file is not there. A record that cannot be read now (the process is out of file descriptors,
// the disk fails, access is refused) and a record that is not exactly an id (a disk that tore a write, a program or a person that changed the file) are
// no reason to make another scope. Every hash that the history holds was made under the key of the scope that the record named, and a new scope would
// leave all of them matching nothing for good. The hasher is not available, writes nothing, and reads the record again at its next call: a record that
// could not be read is found when it can be. A record that is not an id stays as it is, and the hasher stays not available (the keys of sensitive kinds
// are withheld, and the coverage says so) until the person decides. The person restores the file graph-key-scope of the state root from a copy, which gives back the
// scope that the hashes of the history were made under; or deletes it, which gives those hashes up: the host then makes a scope of its own at its next call,
// the hashes that the history holds of the old one match nothing new, and the history of the keys is cleared and the types are listed again, as for any new key.
//
// A custody that is not available is a state, and no error: a build with no keystore, a keystore that is locked or that refuses, a key that is damaged, a
// record that cannot be used. [Hasher.Prepare] says so, [Hasher.Hash] has no hash to give, and the host sends no key of that kind (the coverage says why). Nothing is retried on a timer:
// the host asks again when it next lists the type. It asks only when it holds a kind that is sensitive: a hasher that is made and never prepared asks the custody for nothing and
// writes no record. A call never waits for a person, and waits for nothing longer than its context lets it. A keystore that is locked answers at once, but one that another call holds, as the call that
// shows a person the dialog that unlocks it does, does not: the caller gives its call a deadline, and a call that waits for its turn behind another ends with its context as well.
// The key is never replaced: a key that is lost from the custody is made again under the scope, and the
// hashes that the history holds of the old one match nothing new. Rotation is not built; a new key means that the history of the keys is cleared and the
// types are listed again.
package keyhash

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"runtime"
	"sync/atomic"

	"github.com/omniviewdev/omniview/internal/keycustody"
)

const (
	// Prefix begins every hash this package makes, so that a value in the history is known for a hash and the form can change.
	Prefix = "h1:"
	// recordName is the file of the record, in the root it is given.
	recordName = "graph-key-scope"
	// domain separates what this package hashes from what any other use of the same key could.
	domain = "omniview/graph/key-hash/v1\x00"
	// recordPerm keeps the record private to the user, as everything else the host keeps in its state root.
	recordPerm fs.FileMode = 0o600
)

// errNoRecord says that the state root holds no record of a scope. It is the only state in which the hasher makes a scope.
var errNoRecord = errors.New("keyhash: no record of the scope")

// Record is the place the id of the scope is kept: a small file in the state root of the instance. The host's scoped root is one. Names are relative to the root, and what is renamed stays in it, so that a
// rename is one the disk makes whole.
type Record interface {
	ReadFile(name string) ([]byte, error)
	OpenFile(name string, flag int, perm fs.FileMode) (*os.File, error)
	Rename(oldname, newname string) error
	Remove(name string) error
}

// Hasher makes the hash of a value of a sensitive kind. It is safe for concurrent use. It holds the key from the first [Hasher.Prepare] that finds one, until [Hasher.Close].
type Hasher struct {
	custody keycustody.Custody
	record  Record

	// turn orders the attempts to take the key and holds nothing else; Hash never takes it. It is a channel and not a mutex, so that a call waits for its turn no longer than its context lets it.
	turn chan struct{}
	key  atomic.Pointer[keycustody.Key]
}

// New makes the hasher of a custody, with the record that keeps the id of its scope. It reads and writes nothing until the first call of Prepare.
func New(custody keycustody.Custody, record Record) *Hasher {
	return &Hasher{custody: custody, record: record, turn: make(chan struct{}, 1), key: atomic.Pointer[keycustody.Key]{}}
}

// Prepare takes the key of the scope from the custody, makes it when the scope has none, and reports whether the hasher can hash now. It never waits for a person, and for nothing longer than ctx lets it: a keystore that
// is locked answers at once, one that another call holds answers when ctx ends, and a call that waits behind another for its turn ends with ctx too. The hasher is not available until a later call finds the keystore open and the
// record of the scope usable. It is cheap once the key is held.
func (h *Hasher) Prepare(ctx context.Context) bool {
	if h.key.Load() != nil {
		return true
	}
	if h.custody.Kind() == keycustody.KindUnavailable {
		return false
	}
	if !h.enter(ctx) {
		return false
	}
	defer h.leave()
	if h.key.Load() != nil {
		return true
	}
	key, err := h.acquire(keycustody.WithoutPrompts(ctx))
	if err != nil {
		return false
	}
	h.key.Store(&key)
	return true
}

// enter waits for the turn to take the key, or for the end of the context, whichever is first. A context that has ended never gets in: with a free turn both cases of the select are ready and select takes
// either at random, so the context is looked at again once the turn is taken, and a call that is over makes no record of a scope that it will not make a key for.
func (h *Hasher) enter(ctx context.Context) bool {
	select {
	case h.turn <- struct{}{}:
		if ctx.Err() != nil {
			h.leave()
			return false
		}
		return true
	case <-ctx.Done():
		return false
	}
}

func (h *Hasher) leave() { <-h.turn }

// acquire opens the key of the recorded scope, or makes it: a scope that has no record gets one first. A record that is there and cannot be used is no ground to make a scope (see [Hasher.scope]).
func (h *Hasher) acquire(ctx context.Context) (keycustody.Key, error) {
	id, err := h.scope()
	switch {
	case err == nil:
		key, openErr := h.custody.Open(ctx, id)
		if openErr == nil || !errors.Is(openErr, keycustody.ErrNoKey) {
			return key, openErr
		}
	case errors.Is(err, errNoRecord):
		id = keycustody.NewKeyID()
		if writeErr := h.writeRecord(id); writeErr != nil {
			return keycustody.Key{}, writeErr
		}
	default:
		return keycustody.Key{}, err
	}
	key, createErr := h.custody.Create(ctx, id)
	if errors.Is(createErr, keycustody.ErrKeyExists) {
		return h.custody.Open(ctx, id)
	}
	return key, createErr
}

// scope returns the id the record holds. It is [errNoRecord] only when the record is not there. A record that cannot be read now, and one that is not exactly an id (a torn write, another content), answer with their
// error, and nothing is written over them: the hashes that the history holds were made under the key of the scope that the record named, and a new scope would leave them matching nothing for good.
func (h *Hasher) scope() (keycustody.KeyID, error) {
	content, err := h.record.ReadFile(recordName)
	if errors.Is(err, fs.ErrNotExist) {
		return "", errNoRecord
	}
	if err != nil {
		return "", err
	}
	return keycustody.ParseKeyID(string(content))
}

// writeRecord makes the record of a scope that has none: the id is written whole to a file of its own in the directory of the record, flushed to the disk, renamed into place and the directory flushed, so that a
// crash leaves no record or the whole of one, and never a part of an id. A file that was not put in place is removed.
func (h *Hasher) writeRecord(id keycustody.KeyID) error {
	temporary := recordName + "." + string(keycustody.NewKeyID()) + ".tmp"
	file, err := h.record.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, recordPerm)
	if err != nil {
		return err
	}
	if err = fill(file, id); err != nil {
		_ = h.record.Remove(temporary)
		return err
	}
	if err = h.record.Rename(temporary, recordName); err != nil {
		_ = h.record.Remove(temporary)
		return err
	}
	return flushDirectory(h.record)
}

// fill writes the id to the file, flushes it to the disk and closes it.
func fill(file *os.File, id keycustody.KeyID) error {
	_, err := file.WriteString(string(id))
	if err == nil {
		err = file.Sync()
	}
	return errors.Join(err, file.Close())
}

// flushDirectory flushes the directory of the record, so that the rename outlives a crash. Windows cannot open a directory to flush it.
func flushDirectory(record Record) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	directory, err := record.OpenFile(".", os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	return errors.Join(directory.Sync(), directory.Close())
}

// Hash returns the hash of a value of a kind, as the normalizer of the kind wrote it, and false when the hasher holds no key (see [Hasher.Prepare]). The same kind and value give the same
// hash while the key lasts; the same value of another kind gives another.
func (h *Hasher) Hash(kind, value string) (string, bool) {
	key := h.key.Load()
	if key == nil {
		return "", false
	}
	var hashed string
	err := key.With(func(material []byte) error {
		mac := hmac.New(sha256.New, material)
		mac.Write([]byte(domain))
		mac.Write([]byte(kind))
		mac.Write([]byte{0})
		mac.Write([]byte(value))
		var sum [sha256.Size]byte
		hashed = Prefix + hex.EncodeToString(mac.Sum(sum[:0]))
		return nil
	})
	if err != nil {
		return "", false
	}
	return hashed, true
}

// Close wipes the key the hasher holds. A hasher that is closed has none, and is prepared again with the next call of Prepare.
func (h *Hasher) Close() {
	if key := h.key.Swap(nil); key != nil {
		key.Destroy()
	}
}
