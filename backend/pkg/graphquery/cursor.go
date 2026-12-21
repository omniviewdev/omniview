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
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The cursors of the hub. A cursor of the seam is the seam's own: it names where the history left off, and it may hold an environment handle, which no window is
// ever told. The hub never hands one on as it is. It seals every cursor it gives, with a key that is random for the process and an authenticated cipher whose
// associated data is the holder of the caller the cursor was given to, the read it continues and the request it continues, and it opens every cursor it is sent, for the holder
// and the request that sends it. A cursor that does not open is not one this call gave: the one answer to a forged cursor, to a cursor of another caller, of
// another read and of another request, so that a window learns nothing from the way a cursor fails.
//
// The holder, and not the owner of the principal: an agent is a new principal, with a new owner, for each of its calls, and its holder is its session (see [invocation.Principal.Holder]). A cursor
// that an agent was given in one call opens in the next call of its session, and in no other caller's: it is a capability of the session. For every other kind the holder is the owner, and a
// cursor opens for the principal it was given to, as it always did.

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
type cursors struct {
	aead cipher.AEAD
	// tagKey makes the tags that name the environment a cursor continues in.
	tagKey [cursorKeyBytes]byte
}

func newCursors() cursors {
	var key, tagKey [cursorKeyBytes]byte
	// crypto/rand.Read fills the keys or terminates the process.
	_, _ = rand.Read(key[:])
	_, _ = rand.Read(tagKey[:])
	// A key of 32 bytes is a size of AES, and the block of AES is the size GCM needs: neither can fail.
	block, _ := aes.NewCipher(key[:])
	aead, _ := cipher.NewGCM(block)
	return cursors{aead: aead, tagKey: tagKey}
}

// The tag that names an environment in a cursor of a read that spans them: the first bytes of a keyed digest of its handle, written in base 64 without padding.
const (
	tagBytes = 9
	tagChars = 12
)

// tagOf names an environment for the cursors of a read that spans environments: a keyed digest of the binding of the call and the handle of the environment, with a key that is
// random for the process. The tag of one environment is another for every caller and every request, so that no two cursors say that they go on in the same one. It tells a window
// nothing of the handle, and only this hub can make it. A cursor is held to it after it opens: the environment a page goes on in is the one whose tag it carries.
func (k *cursors) tagOf(bound *binding, environment graphhistory.Environment) string {
	mac := hmac.New(sha256.New, k.tagKey[:])
	_, _ = mac.Write(bound[:])
	_, _ = io.WriteString(mac, string(environment))
	var sum [sha256.Size]byte
	return cursorEncoding.EncodeToString(mac.Sum(sum[:0])[:tagBytes])
}

// seal turns a cursor of the seam into the cursor a window is given: the nonce, the cursor, and the tag, in one buffer, written as text. A cursor longer than the seam
// allows, or that is not text, is the history's fault: it is never shown.
func (k cursors) seal(seam string, bound *binding) (string, error) {
	if len(seam) > graphhistory.MaxCursorBytes || !utf8.ValidString(seam) {
		return "", resourcev2.NewError("INTERNAL", "Graph history returned a cursor that cannot be shown.")
	}
	return k.sealText(seam, bound), nil
}

// sealText seals text that the caller has bounded and checked: the cursor of the seam when it is one, and the position of a watch, which holds the cursors of two feeds of the seam.
func (k cursors) sealText(text string, bound *binding) string {
	nonce, body := sealBuffer(k.aead, len(text))
	copy(body, text)
	return sealInPlace(k.aead, nonce, body, bound)
}

// sealBuffer prepares a single buffer for a cursor or handle: a fresh
// nonce, a zeroed plaintext of the requested size and room for the tag.
func sealBuffer(aead cipher.AEAD, size int) ([]byte, []byte) {
	n := aead.NonceSize()
	nonce := make([]byte, n, n+size+aead.Overhead())
	// crypto/rand.Read fills the nonce or terminates the process.
	_, _ = rand.Read(nonce)
	return nonce, nonce[n : n+size : n+size]
}

// sealInPlace appends the ciphertext and tag after the nonce, reusing
// the plaintext storage supplied by sealBuffer.
func sealInPlace(aead cipher.AEAD, nonce, body []byte, bound *binding) string {
	sealed := aead.Seal(nonce, nonce, body, bound[:])
	return cursorEncoding.EncodeToString(sealed)
}

// open turns a cursor a window sent back into the cursor of the seam, and says false for one that this hub did not seal for this binding. The length is bounded before
// anything is decoded, and the cursor is decrypted where it was decoded: nothing is allocated for a cursor that is refused but the buffer of its decoding.
func (k cursors) open(sealed string, bound *binding) (string, bool) {
	if len(sealed) > MaxCursorBytes {
		return "", false
	}
	return k.openText(sealed, bound)
}

// openText is open for a cursor whose length the caller has bounded.
func (k cursors) openText(sealed string, bound *binding) (string, bool) {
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
// the same. The cursor of a first page is empty, and opens to the empty cursor. A read that spans environments names the environment it goes on in: its cursor is written
// as the tag of that environment and the sealed cursor, bound to the tag as well as to the request, so that a window cannot move it to another environment. The tag is
// returned with the cursor of the seam; the read finds the environment it names among the ones it reaches. The cursor of a read that does not span environments is the
// sealed cursor alone.
func (c *call) continuesAt(sealed string, bind func(*fields) *fields, spans bool) (string, string, error) {
	tag, text, written := tagOfCursor(sealed, spans)
	if c.operation == OperationFind && len(sealed) > 0 && sealed[:1] == liveTag {
		tag, text, written = liveTag, sealed[1:], true
	}
	c.bound = bind(c.request()).digest()
	if !written {
		return "", "", refusedCursor()
	}
	if sealed == "" {
		return "", "", nil
	}
	bound := c.bound.at(tag)
	seam, ok := c.hub.cursors.open(text, &bound)
	if !ok {
		return "", "", refusedCursor()
	}
	return tag, seam, nil
}

// tagOfCursor splits the tag of an environment off the cursor a window sent to a read that spans environments: its first tagChars characters, before the sealed cursor. The
// cursor of a read that does not span environments has none, and neither has the empty cursor of a first page. It says false for a cursor too short to hold a tag, or whose
// tag is not written in its canonical form, which no cursor of the hub has.
func tagOfCursor(cursor string, spans bool) (string, string, bool) {
	if !spans || cursor == "" {
		return "", cursor, true
	}
	if len(cursor) < tagChars {
		return "", "", false
	}
	tag := cursor[:tagChars]
	if raw, err := cursorEncoding.DecodeString(tag); err != nil || len(raw) != tagBytes {
		return "", "", false
	}
	return tag, cursor[tagChars:], true
}

// at is the binding of the cursors that continue in the environment a tag names, for a read that spans environments: the binding of the request, and the tag.
func (b binding) at(tag string) binding {
	if tag == "" {
		return b
	}
	sum := sha256.New()
	_, _ = sum.Write(b[:])
	_, _ = io.WriteString(sum, tag)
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

// sealedIn turns the cursor the history returned for the page that goes on in an environment of a read that spans them into the cursor a window is given: it is the cursor
// of the seam sealed for the tag of the environment, and written after it. The cursor of the seam is empty for a page that begins the environment.
func (c *call) sealedIn(seam string, environment graphhistory.Environment) (string, error) {
	tag := c.hub.cursors.tagOf(&c.bound, environment)
	bound := c.bound.at(tag)
	sealed, err := c.hub.cursors.seal(seam, &bound)
	if err != nil {
		return "", err
	}
	return tag + sealed, nil
}

// fields is the digest of what a cursor is bound to, written one field at a time so that no two requests write the same bytes: each text is written with its
// length, and each list with its count.
type fields struct{ sum hash.Hash }

// request starts the fields of a request with what is true of every read: the holder of the caller, what kind the caller is, and the operation.
func (c *call) request() *fields {
	f := &fields{sum: sha256.New()}
	f.text(c.principal.Holder(), string(c.principal.Kind()), c.operation)
	if c.principal.Kind() == invocation.KindAgent {
		f.text(strconv.FormatUint(c.grants, decimal))
	}
	// The connections the call names besides its target are what it reads: the answer, and so the cursor, is theirs.
	f.count(len(c.extra))
	for i := range c.extra {
		f.text(c.extra[i].Provider, c.extra[i].Connection, c.extra[i].ResourceType)
	}
	return f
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
