// Package keycustody is the one place the host obtains a long-lived key.
//
// A [Custody] keeps one 32-byte key for each scope, and a scope is named by a
// [KeyID]: an opaque, non-secret, random identifier that the caller generates and
// records next to what the key protects. A key is created once for a scope and
// never replaced: Create refuses a scope that has one, and Delete is the only way
// to be rid of it.
//
// A custody never falls back to another. A build or session that has none uses
// [Unavailable], whose every answer is [ErrUnavailable]; the operating-system
// keystores of later releases are further implementations of the same interface.
// [DevelopmentFile], which keeps a key in a private file, exists for development
// instances only: its constructor needs a [DevelopmentMarker], which only a
// development instance's descriptor yields.
//
// Key bytes never appear in an error, a log or a formatted value. A [Key] renders
// as a placeholder in every fmt verb, in JSON, in slog and in gob, and its bytes
// leave it only inside the callback of [Key.With], as a copy that is wiped when
// the callback returns.
package keycustody

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
)

// Kind names a custody. A store file records the kind of the custody that keyed
// it, and only a custody of the same kind opens that file again, so a store keyed
// in development is never read in production and the reverse. Each custody has
// one constant: the operating-system keystores add macos-keychain,
// windows-credential-manager and linux-secret-service when they exist.
type Kind string

const (
	// KindUnavailable is the kind of [Unavailable]: no custody.
	KindUnavailable Kind = "unavailable"
	// KindDevelopmentFile is the kind of [DevelopmentFile].
	KindDevelopmentFile Kind = "development-file"
)

// PrivateToStateRoot reports whether a custody of this kind keeps its keys inside the state root of the instance that uses it, so that
// a key that it holds is the key of that state root's store and of no other. [DevelopmentFile] does: its key files are in the root.
// The keystores of the operating system keep a user's keys for the user, and one of them serves every state root that the user has,
// and every copy of one, so a key that it holds may be the key of another store: the answer is false for them, and for every kind
// that is not known to be private, present or future. A custody that is added is shared until this says that it is not. The answer
// holds for a custody that is made over the state root that its store is opened on, as the application makes it, in one place; a
// custody made over another root than its store's is a wiring error that a kind cannot reveal. What destroys a key on the strength of
// a file that sits in a state root (credentialstore.Store.Reset) asks this first.
func PrivateToStateRoot(kind Kind) bool { return kind == KindDevelopmentFile }

const (
	// KeySize is the size of every key, in bytes.
	KeySize = 32
	// keyIDBytes is the number of random bytes a KeyID encodes.
	keyIDBytes = 16
	// KeyIDLength is the length of every KeyID, in characters.
	KeyIDLength = 2 * keyIDBytes
)

// Errors a custody answers with. They are fixed values: none carries a key, a path
// or the text of an operating-system error.
var (
	// ErrNoKey reports that the scope has no key.
	ErrNoKey = errors.New("keycustody: no key for the scope")
	// ErrKeyExists reports that Create found a key for the scope. It never replaces one.
	ErrKeyExists = errors.New("keycustody: a key for the scope exists")
	// ErrUnavailable reports that there is no custody on this build or in this session,
	// or that it cannot be reached.
	ErrUnavailable = errors.New("keycustody: no key custody is available")
	// ErrLocked reports a custody that is present but locked, or that refuses access.
	ErrLocked = errors.New("keycustody: the key custody is locked or access is denied")
	// ErrDamaged reports a stored key that cannot be trusted: it has the wrong size, is
	// all zeros, or sits in a file that is not private to the user.
	ErrDamaged = errors.New("keycustody: the stored key is damaged")
	// ErrInvalidKeyID reports a scope that is not a KeyID.
	ErrInvalidKeyID = errors.New("keycustody: invalid key id")
	// ErrInvalidKey reports key material that is not KeySize bytes.
	ErrInvalidKey = errors.New("keycustody: invalid key material")
	// ErrDestroyed reports the use of a Key that is destroyed, or was never made.
	ErrDestroyed = errors.New("keycustody: the key is destroyed")
	// ErrNotDevelopment reports a refusal to build the development custody: its
	// marker is missing, or the key directory is not in the development instance's
	// state root.
	ErrNotDevelopment = errors.New("keycustody: the development key custody requires a development instance")
)

// KeyID names the scope of one key. It is random, so that Create never meets a
// scope by accident; it is not secret, and it may be stored, logged and used in
// file names: its charset is lowercase hexadecimal and its length KeyIDLength.
type KeyID string

// NewKeyID returns a new random KeyID.
func NewKeyID() KeyID {
	var raw [keyIDBytes]byte
	_, _ = rand.Read(raw[:]) // Read never fails: it ends the program if the system cannot provide random bytes.
	return KeyID(hex.EncodeToString(raw[:]))
}

// ParseKeyID returns s as a KeyID, or ErrInvalidKeyID.
func ParseKeyID(s string) (KeyID, error) {
	id := KeyID(s)
	if !id.Valid() {
		return "", ErrInvalidKeyID
	}
	return id, nil
}

// Valid reports whether id has the charset and the length of a KeyID.
func (id KeyID) Valid() bool {
	if len(id) != KeyIDLength {
		return false
	}
	for i := range len(id) {
		c := id[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// String returns the identifier.
func (id KeyID) String() string { return string(id) }

// Custody holds the long-lived keys of the host.
//
// Every method that takes a scope answers ErrInvalidKeyID for one that is not a
// KeyID, and the context's error when the context is done before it starts.
// Callers pass what they get through errors.Is: an implementation answers with the
// errors above and nothing else, and no answer carries a key.
type Custody interface {
	// Kind names the custody.
	Kind() Kind
	// Open returns the existing key of the scope, or ErrNoKey. The caller destroys it.
	Open(ctx context.Context, scope KeyID) (Key, error)
	// Create makes a fresh random key for a scope that has none and returns it. It
	// answers ErrKeyExists, and changes nothing, for a scope that has one: it never
	// overwrites. The caller destroys the key it gets.
	Create(ctx context.Context, scope KeyID) (Key, error)
	// Delete destroys the key of the scope. A scope with no key is not an error.
	Delete(ctx context.Context, scope KeyID) error
}

// Unavailable is the custody of a build or session that has none: it answers
// ErrUnavailable to everything. Production builds use it until a platform custody
// exists, so that nothing a store needs a key for is ever kept without one.
type Unavailable struct{}

var _ Custody = Unavailable{}

// Kind returns KindUnavailable.
func (Unavailable) Kind() Kind { return KindUnavailable }

// Open answers ErrUnavailable.
func (Unavailable) Open(context.Context, KeyID) (Key, error) { return Key{}, ErrUnavailable }

// Create answers ErrUnavailable.
func (Unavailable) Create(context.Context, KeyID) (Key, error) { return Key{}, ErrUnavailable }

// Delete answers ErrUnavailable.
func (Unavailable) Delete(context.Context, KeyID) error { return ErrUnavailable }
