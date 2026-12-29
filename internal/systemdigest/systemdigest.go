// Package systemdigest makes the one form in which the host keeps what a plugin says of the system behind a connection: its target
// (types.Connection.Target) and the values of its keys. The host only compares them, so it keeps no more than their digests.
package systemdigest

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
)

// Form is the version of the digest and of how the SDK writes the value of a key (link.Kind.Normalize, link.SPKIDigests). Digests of two forms
// say nothing of one another. It goes up when a value of the golden test changes.
const Form uint16 = 1

const digestBytes = 16

var (
	errPrivate = errors.New("a digest of a system is private and has no exported form")
	errNoText  = errors.New("the text is no digest of a system")
)

// Digest stands for a text that the host compares and never shows. A fingerprint of an account number can be guessed, so it is private, not
// anonymous: it has no JSON or text form, and a log that is given one says only that there is one. Its zero value stands for nothing said.
type Digest struct{ sum [digestBytes]byte }

// Of is the digest of a text: the first half of its SHA-256.
func Of(text string) Digest {
	sum := sha256.Sum256([]byte(text))
	return Digest{sum: [digestBytes]byte(sum[:digestBytes])}
}

// IsZero says that the digest is of nothing.
func (d Digest) IsZero() bool { return d == Digest{sum: [digestBytes]byte{}} }

// Hex is the digest as the host's own private files hold it.
func (d Digest) Hex() string { return hex.EncodeToString(d.sum[:]) }

// Parse reads what Hex wrote.
func Parse(text string) (Digest, error) {
	var d Digest
	if len(text) != hex.EncodedLen(digestBytes) {
		return d, errNoText
	}
	if _, err := hex.Decode(d.sum[:], []byte(text)); err != nil {
		return Digest{sum: [digestBytes]byte{}}, errNoText
	}
	return d, nil
}

// MarshalJSON refuses.
func (Digest) MarshalJSON() ([]byte, error) { return nil, errPrivate }

// MarshalText refuses.
func (Digest) MarshalText() ([]byte, error) { return nil, errPrivate }

// Format writes no part of the digest, whatever the verb.
func (Digest) Format(state fmt.State, _ rune) { _, _ = io.WriteString(state, "[private]") }
