package graphquery

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"hash"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The cursors of the hub. A cursor of the seam is the seam's own: it names where the history left off, and it may hold an environment handle, which no window is
// ever told. The hub never hands one on as it is. It seals every cursor it gives, with a key that is random for the process and an authenticated cipher whose
// associated data is the caller the cursor was given to, the read it continues and the request it continues, and it opens every cursor it is sent, for the caller
// and the request that sends it. A cursor that does not open is not one this call gave: the one answer to a forged cursor, to a cursor of another caller, of
// another read and of another request, so that a window learns nothing from the way a cursor fails.

const (
	// cursorKeyBytes is the size of the key of the cipher: AES-256.
	cursorKeyBytes = 32
	// decimal is the base the lengths of the fields of a binding are written in.
	decimal = 10
	// sealedNonceBytes and sealedTagBytes are what sealing adds to a cursor of the seam: the nonce of the cipher, and its tag. A test holds them to the cipher's own.
	sealedNonceBytes = 12
	sealedTagBytes   = 16
)

// cursorEncoding writes a sealed cursor as text a window can carry, and reads only the form it wrote.
//
//nolint:gochecknoglobals // A value computed once by the standard library, which nothing writes.
var cursorEncoding = base64.RawURLEncoding.Strict()

// binding is what a sealed cursor is bound to: a digest of the caller, the read and the request it continues.
type binding [sha256.Size]byte

// cursors seals and opens the cursors of one hub.
type cursors struct{ aead cipher.AEAD }

func newCursors() cursors {
	var key [cursorKeyBytes]byte
	// crypto/rand.Read fills the key or terminates the process.
	_, _ = rand.Read(key[:])
	// A key of 32 bytes is a size of AES, and the block of AES is the size GCM needs: neither can fail.
	block, _ := aes.NewCipher(key[:])
	aead, _ := cipher.NewGCM(block)
	return cursors{aead: aead}
}

// seal turns a cursor of the seam into the cursor a window is given: the nonce, the cursor, and the tag, in one buffer, written as text. A cursor longer than the seam
// allows, or that is not text, is the history's fault: it is never shown.
func (k cursors) seal(seam string, bound *binding) (string, error) {
	if len(seam) > graphhistory.MaxCursorBytes || !utf8.ValidString(seam) {
		return "", resourcev2.NewError("INTERNAL", "Graph history returned a cursor that cannot be shown.")
	}
	sealed := make([]byte, k.aead.NonceSize(), k.aead.NonceSize()+len(seam)+k.aead.Overhead())
	// crypto/rand.Read fills the nonce or terminates the process.
	_, _ = rand.Read(sealed)
	nonce := sealed[:k.aead.NonceSize():k.aead.NonceSize()]
	sealed = append(sealed, seam...)
	// The cursor is encrypted where it lies, after the nonce: its storage is the output's, which the cipher allows when both begin at the same place.
	sealed = k.aead.Seal(sealed[:len(nonce)], nonce, sealed[len(nonce):], bound[:])
	return cursorEncoding.EncodeToString(sealed), nil
}

// open turns a cursor a window sent back into the cursor of the seam, and says false for one that this hub did not seal for this binding. The length is bounded before
// anything is decoded, and the cursor is decrypted where it was decoded: nothing is allocated for a cursor that is refused but the buffer of its decoding.
func (k cursors) open(sealed string, bound *binding) (string, bool) {
	if len(sealed) > MaxCursorBytes {
		return "", false
	}
	raw, err := cursorEncoding.DecodeString(sealed)
	if err != nil || len(raw) < k.aead.NonceSize()+k.aead.Overhead() {
		return "", false
	}
	nonce := raw[:k.aead.NonceSize()]
	seam, err := k.aead.Open(raw[len(nonce):len(nonce)], nonce, raw[len(nonce):], bound[:])
	if err != nil {
		return "", false
	}
	return string(seam), true
}

// refusedCursor is the answer to a cursor that does not open, whatever the reason.
func refusedCursor() error { return Invalid("The cursor is not one this call gave.") }

// continuesAt opens the cursor of a page that continues an answer, for the caller, the operation and the request that bind names, and binds every cursor the read gives to
// the same. The cursor of a first page is empty, and opens to the empty cursor. A read that spans environments may go on in the n-th of the environments it reaches, and
// then the cursor is written "n." and the sealed cursor, bound to that position as well as to the request, so that a window cannot move it to another environment: the
// position is returned with the cursor of the seam, and a cursor that names none is at the first. A read that does not span environments refuses one that does.
func (c *call) continuesAt(sealed string, bind func(*fields) *fields, spans bool) (int, string, error) {
	position, text, written := positionOf(sealed)
	c.bound = bind(c.request()).digest()
	if !written || (position != 0 && !spans) {
		return 0, "", refusedCursor()
	}
	if sealed == "" {
		return 0, "", nil
	}
	bound := c.bound.at(position)
	seam, ok := c.hub.cursors.open(text, &bound)
	if !ok {
		return 0, "", refusedCursor()
	}
	return position, seam, nil
}

// positionOf splits the position of an environment off the cursor a window sent: "n." before the sealed cursor, for n from one, and no position for a cursor that has
// none, which is the first. It says false for a position that is not written in its canonical form, which no cursor of the hub has.
func positionOf(cursor string) (int, string, bool) {
	written, sealed, named := strings.Cut(cursor, ".")
	if !named {
		return 0, cursor, true
	}
	position, err := strconv.Atoi(written)
	if err != nil || position < 1 || position > MaxEnvironments || strconv.Itoa(position) != written {
		return 0, "", false
	}
	return position, sealed, true
}

// at is the binding of the cursors that continue in the n-th environment of a read that spans them: the binding of the request, and for any position after the first, the
// position.
func (b binding) at(position int) binding {
	if position == 0 {
		return b
	}
	sum := sha256.New()
	_, _ = sum.Write(b[:])
	_, _ = sum.Write(strconv.AppendInt(nil, int64(position), decimal))
	var bound binding
	sum.Sum(bound[:0])
	return bound
}

// sealed turns the cursor the history returned for the next page into the cursor a window is given.
func (c *call) sealed(next string) (string, error) {
	if next == "" {
		return "", nil
	}
	return c.hub.cursors.seal(next, &c.bound)
}

// sealedAt turns the cursor the history returned for the page that goes on in the n-th environment of a read that spans them into the cursor a window is given: it is the
// cursor of the seam sealed for that position, and written with it for any position after the first. The cursor of the seam is empty for a page that begins the environment.
func (c *call) sealedAt(seam string, position int) (string, error) {
	bound := c.bound.at(position)
	sealed, err := c.hub.cursors.seal(seam, &bound)
	if err != nil || position == 0 {
		return sealed, err
	}
	return strconv.Itoa(position) + "." + sealed, nil
}

// fields is the digest of what a cursor is bound to, written one field at a time so that no two requests write the same bytes: each text is written with its
// length, and each list with its count.
type fields struct{ sum hash.Hash }

// request starts the fields of a request with what is true of every read: the caller, who it is and what kind it is, and the operation.
func (c *call) request() *fields {
	f := &fields{sum: sha256.New()}
	return f.text(c.principal.Owner(), string(c.principal.Kind()), c.operation)
}

func (f *fields) text(values ...string) *fields {
	for _, value := range values {
		f.count(len(value))
		_, _ = io.WriteString(f.sum, value)
	}
	return f
}

// list adds a list of texts with its count.
func (f *fields) list(values []string) *fields {
	return f.count(len(values)).text(values...)
}

// count adds a number, in base ten and ended by a colon, which no text that follows can be taken for a part of.
func (f *fields) count(n int) *fields {
	var encoded [24]byte
	_, _ = f.sum.Write(append(strconv.AppendInt(encoded[:0], int64(n), decimal), ':'))
	return f
}

func (f *fields) flag(set bool) *fields {
	if set {
		return f.count(1)
	}
	return f.count(0)
}

// scope adds the entries of a scope, in the order they were named.
func (f *fields) scope(entries []resourcev2.ScopeEntry) *fields {
	f.count(len(entries))
	for _, entry := range entries {
		f.text(entry.Dimension, entry.Value)
	}
	return f
}

// target adds what a call is about: the plugin, the connection and, for a call about one resource, the resource with its incarnation, which is what the answer to a
// request is the answer of.
func (f *fields) target(target *Target) *fields {
	f.text(target.PluginID, target.Route.Connection).flag(target.Reference != nil)
	if reference := target.Reference; reference != nil {
		address := &reference.Address
		f.text(address.Provider, address.Authority, address.Type, address.ID).scope(address.Scope).flag(reference.Incarnation != nil)
		if reference.Incarnation != nil {
			f.text(*reference.Incarnation)
		}
	}
	return f
}

func (f *fields) digest() binding {
	var sum binding
	f.sum.Sum(sum[:0])
	return sum
}

// rowKeys names the runs of an action for a caller that is not shown the whole of one.
type rowKeys struct{ key [sha256.Size]byte }

func newRowKeys() rowKeys {
	var keys rowKeys
	// crypto/rand.Read fills the key or terminates the process.
	_, _ = rand.Read(keys.key[:])
	return keys
}

// rowKeyBytes is the number of bytes of the digest a row is named by, which is as many as a person's identifier of a run has and which cannot be guessed back.
const rowKeyBytes = 16

// mac returns what makes the digests of a page of runs: one keyed hash, for the caller of one read.
func (k rowKeys) mac() hash.Hash { return hmac.New(sha256.New, k.key[:]) }

// rowKeyOf names a run by a keyed digest of its identifier. The same run has the same name in every read of the process, so that a list keeps its rows when it pages,
// and no name can be told from a record that the host shows of the run, or computed from one, without the key of the process.
func rowKeyOf(mac hash.Hash, runID string) string {
	mac.Reset()
	_, _ = io.WriteString(mac, runID)
	var sum [sha256.Size]byte
	return hex.EncodeToString(mac.Sum(sum[:0])[:rowKeyBytes])
}
