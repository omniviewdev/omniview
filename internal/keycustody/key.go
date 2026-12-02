package keycustody

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
)

// redacted is what a Key renders as, wherever it is rendered.
const redacted = "[REDACTED key]"

// errNotSerializable is what the serializers of a Key answer.
var errNotSerializable = errors.New("keycustody: a key is never serialized")

// Key holds one custody key: KeySize bytes.
//
// The bytes leave a Key in one way: Key.With lends a copy to a callback and wipes
// it when the callback returns. There is no method that returns the bytes. That is
// the safer of the two shapes a key accessor could have: a method that returns a
// copy leaves the caller to wipe it, and a copy that is kept in a struct, passed on
// or logged outlives every wipe; the copy of With cannot outlive its callback by
// accident, is wiped even if the callback panics, and is the only copy that exists.
//
// A Key is a handle: copying it does not copy the bytes, and Destroy on any copy
// wipes them for all. The zero Key is destroyed. A Key renders as a placeholder in
// every fmt verb, in JSON, in text, in slog and in gob.
type Key struct {
	state *keyState
}

// keyState is what the copies of a Key share. The bytes are behind a pointer: fmt, given a
// verb it cannot use, prints what a pointer points to, and one level of indirection more
// keeps the bytes out of that.
type keyState struct {
	mu       sync.Mutex
	material *[KeySize]byte
	live     bool
}

// NewKey returns a Key that holds material, which must be KeySize bytes. It takes
// material over: the slice is wiped before NewKey returns, whatever the result.
func NewKey(material []byte) (Key, error) {
	defer clear(material)
	if len(material) != KeySize {
		return Key{}, ErrInvalidKey
	}
	state := &keyState{mu: sync.Mutex{}, material: new([KeySize]byte), live: true}
	copy(state.material[:], material)
	return Key{state: state}, nil
}

// With calls fn with a copy of the key's bytes and wipes the copy when fn returns,
// or panics. fn must not keep the slice. With answers ErrDestroyed, without calling
// fn, for a Key that is destroyed.
func (k Key) With(fn func(material []byte) error) error {
	if k.state == nil {
		return ErrDestroyed
	}
	var material [KeySize]byte
	k.state.mu.Lock()
	live := k.state.live
	if live {
		material = *k.state.material
	}
	k.state.mu.Unlock()
	if !live {
		return ErrDestroyed
	}
	defer clear(material[:])
	return fn(material[:])
}

// Destroy wipes the key. Every later use of any copy of the Key answers
// ErrDestroyed. It is safe to call again, and on the zero Key.
func (k Key) Destroy() {
	if k.state == nil {
		return
	}
	k.state.mu.Lock()
	defer k.state.mu.Unlock()
	clear(k.state.material[:])
	k.state.live = false
}

// String returns a placeholder.
func (Key) String() string { return redacted }

// GoString returns a placeholder.
func (Key) GoString() string { return redacted }

// Format writes a placeholder for every verb.
func (Key) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, redacted) }

// LogValue returns a placeholder for slog.
func (Key) LogValue() slog.Value { return slog.StringValue(redacted) }

// MarshalJSON returns a placeholder.
func (Key) MarshalJSON() ([]byte, error) { return []byte(`"` + redacted + `"`), nil }

// MarshalText returns a placeholder.
func (Key) MarshalText() ([]byte, error) { return []byte(redacted), nil }

// MarshalBinary refuses: a key is never serialized.
func (Key) MarshalBinary() ([]byte, error) { return nil, errNotSerializable }

// GobEncode refuses: a key is never serialized.
func (Key) GobEncode() ([]byte, error) { return nil, errNotSerializable }
