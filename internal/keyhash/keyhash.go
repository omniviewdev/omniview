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
// with no key, which the next start makes a key for, and never a key that nothing names.
//
// A custody that is not available is a state, and no error: a build with no keystore, a keystore that is locked or that refuses, a key that is damaged.
// [Hasher.Prepare] says so, [Hasher.Hash] has no hash to give, and the host sends no key of that kind (the coverage says why). Nothing is retried on a timer:
// the host asks again when it next lists the type. The key is never replaced: a key that is lost from the custody is made again under the scope, and the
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
	"sync"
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

// Record is the place the id of the scope is kept: a small file in the state root of the instance. The host's scoped root is one.
type Record interface {
	ReadFile(name string) ([]byte, error)
	WriteFile(name string, data []byte, perm fs.FileMode) error
}

// Hasher makes the hash of a value of a sensitive kind. It is safe for concurrent use. It holds the key from the first [Hasher.Prepare] that finds one, until [Hasher.Close].
type Hasher struct {
	custody keycustody.Custody
	record  Record

	// mu orders the attempts to take the key and holds nothing else; Hash never takes it.
	mu  sync.Mutex
	key atomic.Pointer[keycustody.Key]
}

// New makes the hasher of a custody, with the record that keeps the id of its scope. It reads and writes nothing until the first call of Prepare.
func New(custody keycustody.Custody, record Record) *Hasher {
	return &Hasher{custody: custody, record: record, mu: sync.Mutex{}, key: atomic.Pointer[keycustody.Key]{}}
}

// Prepare takes the key of the scope from the custody, makes it when the scope has none, and reports whether the hasher can hash now. It never waits for a person: a keystore that
// is locked, or that wants the say of its user, answers at once, and the hasher is not available until a later call finds it open. It is cheap once the key is held.
func (h *Hasher) Prepare(ctx context.Context) bool {
	if h.key.Load() != nil {
		return true
	}
	if h.custody.Kind() == keycustody.KindUnavailable {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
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

// acquire opens the key of the recorded scope, or makes it: a scope that has no record gets one first.
func (h *Hasher) acquire(ctx context.Context) (keycustody.Key, error) {
	id, recorded := h.scope()
	if recorded {
		key, err := h.custody.Open(ctx, id)
		if err == nil || !errors.Is(err, keycustody.ErrNoKey) {
			return key, err
		}
	} else {
		id = keycustody.NewKeyID()
		if err := h.record.WriteFile(recordName, []byte(id), recordPerm); err != nil {
			return keycustody.Key{}, err
		}
	}
	key, err := h.custody.Create(ctx, id)
	if errors.Is(err, keycustody.ErrKeyExists) {
		return h.custody.Open(ctx, id)
	}
	return key, err
}

// scope returns the id the record holds. A record that is not exactly an id (a torn write, another content, a file that cannot be read) is no record.
func (h *Hasher) scope() (keycustody.KeyID, bool) {
	content, err := h.record.ReadFile(recordName)
	if err != nil {
		return "", false
	}
	id, err := keycustody.ParseKeyID(string(content))
	return id, err == nil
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
