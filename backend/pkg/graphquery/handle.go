package graphquery

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"math"
	"strings"
	"sync/atomic"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The handles of the hub. A plugin, and the UI of a plugin, reads the graph and is told, of every resource of an answer, a handle: the resource sealed for the caller that was told it, which the caller gives
// back to name the resource again and can do nothing else with. A handle holds no address in clear, so that a resource of another plugin is named without being told, and it is sealed afresh every time, so
// that two handles of one resource are never equal and no caller can tell that two answers, or two callers, were told of one resource.
//
// It is sealed as a cursor is, with an authenticated cipher whose key belongs to one holder, and not the key of the cursors: what opens a cursor never opens a handle. Its associated data is the holder
// of the caller that was told it and the kind of the caller (see [invocation.Principal.Holder]), so that a handle opens for the one holder it was given to, in the one kind, and for no other: not another
// window, not another plugin in the same window, not the backend of the plugin, not an agent. A handle outlives the call and not the holder: the holder of a plugin's backend is a new one when the process
// of the plugin starts again, and a window's is gone when the window closes, and the handles that were sealed for them open for nobody afterwards. A handle that does not open for the caller is told in one
// answer whatever the reason: it was forged, it was another caller's, it was sealed by another hub, its holder is gone. A resource that no longer is, is told as a resource that is not found when the handle
// is read, and in the words of a handle that does not open.
//
// Only the callers that [handlesFor] names are told handles: the plugins and the UIs of plugins. A window, an agent and an automation are told the references that name resources, as they always were.

// Handle is a resource of an answer, sealed for the caller that was told it. It is text that a caller carries and gives back.
type Handle string

const (
	// The encrypted payload starts with its length (including the length field), then the versioned target.
	handleVersion     = 1
	handleLengthBytes = 2
	// Own resources use 256 B, 1 KiB, 4 KiB or 8 KiB. Every foreign resource uses 8 KiB:
	// not even a size class may disclose the length of a private address or incarnation.
	smallHandle    = 256
	mediumHandle   = 1 << 10
	largeHandle    = 4 << 10
	maxHandlePlain = 8 << 10
	// maxHandleScope is the most identity dimensions of an address that a handle holds.
	maxHandleScope = 256
	// MaxHandleBytes is the longest handle a caller is given or gives back: a resource of the most bytes a handle holds, sealed (the nonce and the tag are added to it) and written in base 64 without padding.
	MaxHandleBytes = ((sealedNonceBytes+maxHandlePlain+sealedTagBytes)*bitsPerByte + bitsPerCharacter - 1) / bitsPerCharacter
)

// handlesFor says whether a kind of caller is told handles: the plugins and the UIs of plugins, which name the resources of other plugins through them. The switch names every kind, so that one added to
// the invocation package without a case here is told none.
func handlesFor(kind invocation.Kind) bool {
	switch kind {
	case invocation.KindPluginUI, invocation.KindPlugin:
		return true
	case invocation.KindHost, invocation.KindWindow, invocation.KindAgent, invocation.KindAutomation:
		return false
	}
	return false
}

// The registry lock orders key creation with retirement. A call takes its
// holder's key once; individual nonces need no registry lock.
type handles struct {
	master [cursorKeyBytes]byte
	keys   map[binding]*handleKey
}

type handleKey struct {
	owner   string
	bound   binding
	aead    cipher.AEAD
	counter atomic.Uint32
}

func newHandles() *handles {
	keys := &handles{master: [cursorKeyBytes]byte{}, keys: make(map[binding]*handleKey)}
	_, _ = rand.Read(keys.master[:])
	return keys
}

// Never create a key for an attempted open. A fresh salt also prevents a
// key from being re-created after the registry forgets an old retirement.
func (h *Hub) handleKey(principal invocation.Principal, issue bool) *handleKey {
	bound := handleBinding(principal)
	r := h.watches
	r.mu.Lock()
	defer r.mu.Unlock()
	if key := h.handles.keys[bound]; key != nil || !issue {
		return key
	}
	owner := principal.Holder()
	if principal.Kind() == invocation.KindPluginUI {
		// All the plugin UI holders of a window retire with the window.
		owner = strings.TrimSuffix(owner, "/"+principal.Plugin())
	}
	if r.admissionErrorLocked(owner) != nil {
		return nil
	}
	var salt [cursorKeyBytes]byte
	_, _ = rand.Read(salt[:])
	// A single SHA-256 block is within HKDF's limit and is an AES-256 key.
	secret, _ := hkdf.Key(sha256.New, h.handles.master[:], salt[:], string(bound[:]), cursorKeyBytes)
	block, _ := aes.NewCipher(secret)
	aead, _ := cipher.NewGCM(block)
	key := &handleKey{owner: owner, bound: bound, aead: aead, counter: atomic.Uint32{}}
	h.handles.keys[bound] = key
	return key
}

func (k *handles) retire(owner string) {
	for bound, key := range k.keys {
		if key.owner == owner {
			delete(k.keys, bound)
		}
	}
}

// handleBinding is what a handle is bound to: a digest of the holder of the caller and its kind, which are what a handle opens for.
func handleBinding(principal invocation.Principal) binding {
	f := &fields{sum: sha256.New()}
	f.text("handle", principal.Holder(), string(principal.Kind()))
	return f.digest()
}

// Random 96-bit nonces permit at most 2^32 messages per GCM key.
func (k *handleKey) reserve() bool {
	for {
		previous := k.counter.Load()
		if previous == math.MaxUint32 {
			return false
		}
		if k.counter.CompareAndSwap(previous, previous+1) {
			return true
		}
	}
}

func handleClass(size int, foreign bool) int {
	if !foreign {
		for _, class := range [...]int{smallHandle, mediumHandle, largeHandle} {
			if size <= class {
				return class
			}
		}
	}
	return maxHandlePlain
}

// seal pads the length and target with zeros, then encrypts in place. Only the nonce precedes the ciphertext.
func (k *handleKey) seal(target *Target, foreign bool) (Handle, error) {
	size := handleLengthBytes + sizeOfTarget(target)
	if size > maxHandlePlain || len(target.Reference.Address.Scope) > maxHandleScope {
		return "", resourcev2.NewError("INTERNAL", "A resource is too large to be given a handle.")
	}
	if !k.reserve() {
		return "", resourcev2.NewError("RESOURCE_LIMIT", "This caller has reached its graph handle limit.")
	}
	nonce, body := sealBuffer(k.aead, handleClass(size, foreign))
	plain := appendTarget(body[:handleLengthBytes], target)
	binary.PutUvarint(plain[:handleLengthBytes], uint64(len(plain)))
	return Handle(sealInPlace(k.aead, nonce, body, &k.bound)), nil
}

// open turns a handle a caller gave back into what it names, and says false for one that this hub did not seal for this binding. The length is bounded before anything is decoded, and the handle is
// decrypted where it was decoded.
func (k *handleKey) open(sealed Handle) (Target, bool) {
	var none Target
	// Strict raw URL base64 rejects every byte outside its alphabet except CR and LF.
	if len(sealed) > MaxHandleBytes || strings.ContainsAny(string(sealed), "\r\n") {
		return none, false
	}
	raw, err := cursorEncoding.DecodeString(string(sealed))
	if err != nil || len(raw) < k.aead.NonceSize()+k.aead.Overhead()+handleLengthBytes {
		return none, false
	}
	nonce, body := raw[:k.aead.NonceSize()], raw[k.aead.NonceSize():]
	plain, err := k.aead.Open(body[:0], nonce, body, k.bound[:])
	if err != nil {
		return none, false
	}
	end, n := binary.Uvarint(plain[:handleLengthBytes])
	if n <= 0 || end < handleLengthBytes || end > uint64(len(plain)) {
		return none, false
	}
	return parseTarget(plain[handleLengthBytes:end])
}

// notFound is the answer to a read of a resource that is not found and to a handle that does not open, in the words of a history that holds nothing for the request: the one answer to a
// resource that was never recorded, one that the caller may not read, one that was replaced by another and a handle that is not the caller's, so that none can be told from another.
func notFound() error {
	return resourcev2.NewError(codeNotFound, "No history was found for this request.")
}

// codeNotFound is the class of a resource that is not there, or may not be told apart from one that is not.
const codeNotFound = "NOT_FOUND"

// OpenHandle names the resource that a handle was sealed for, for the caller it was sealed for: the holder and the kind of the principal must be the ones the handle was given to, and the UI of a
// window that has closed has none. It answers the target of a read, which the read then holds to the reach of its moment as it holds every target: a handle grants nothing, and the resource that it names may be
// one that the caller may no longer read, or one that is gone. A handle that does not open, one that was given to another caller and one that no hub sealed are answered alike, in the words of a resource that is not
// found; and so is a caller that is told no handles. It rechecks admission and the window, but never reads history.
func (h *Hub) OpenHandle(ctx context.Context, principal invocation.Principal, handle Handle) (Target, error) {
	var none Target
	// Opening a handle is not an agent read operation. Only handle holders
	// can resolve one, and the ensuing read checks its own operation.
	if !handlesFor(principal.Kind()) {
		return none, notFound()
	}
	if err := h.admits(ctx, principal, ""); err != nil {
		return none, notFound()
	}
	if err := ctx.Err(); err != nil {
		return none, h.Words(ctx, "", err)
	}
	if invocation.Recheck(ctx) != nil {
		return none, notFound()
	}
	key := h.handleKey(principal, false)
	if key == nil {
		return none, notFound()
	}
	target, opened := key.open(handle)
	if !opened {
		return none, notFound()
	}
	return h.PageAnchor(principal, target), nil
}

// OpenPageHandle names the resource that a handle of a row was sealed for, for the UI of a plugin whose window makes the call: principal is that window, admitted, and contributor the plugin UI
// in it that the row was given to (see [Hub.Contributed]). It names a resource of that plugin, or of a type that the plugin is lent now. A handle that does not open, one given to another plugin
// or window and one of a resource that the plugin is not lent are answered alike, as a resource that is not found. It grants nothing: what reads the resource afterwards is held to the reach of
// its own call.
func (h *Hub) OpenPageHandle(ctx context.Context, principal, contributor invocation.Principal, handle Handle) (Target, error) {
	var none Target
	if contributor.Kind() != invocation.KindPluginUI || contributor.Plugin() == "" || h.admits(ctx, principal, OperationLinked) != nil {
		return none, notFound()
	}
	key := h.handleKey(contributor, false)
	if key == nil {
		return none, notFound()
	}
	target, opened := key.open(handle)
	if !opened || h.policy.MayRead(ctx, contributor, access.Key{Plugin: target.PluginID, Connection: target.Route.Connection}, target.Reference.Address.Type, "get").State != access.Lent {
		return none, notFound()
	}
	return target, nil
}

// shown is what a caller is told of a resource of an answer. A caller that is told handles gets one with every resource, sealed afresh; and what it is told of a resource of another plugin than its own is that
// plugin alone, and the handle: no route, no reference and no key, so that the address of what it may not read is never in an answer. Every other caller is told the resource as it was named. A resource that
// cannot be given a handle fails the call: it is never shown without one.
func (c *call) shown(resource Resource) (Resource, error) {
	if !handlesFor(c.principal.Kind()) || resource.Reference == nil {
		return resource, nil
	}
	if c.handleKey == nil {
		c.handleKey = c.hub.handleKey(c.principal, true)
		if c.handleKey == nil {
			return Resource{}, notFound()
		}
	}
	target := Target{PluginID: resource.PluginID, Route: resource.Route, Reference: resource.Reference, page: nil}
	foreign := resource.PluginID != c.principal.Plugin()
	handle, err := c.handleKey.seal(&target, foreign)
	if err != nil {
		return Resource{}, err
	}
	if foreign {
		return Resource{PluginID: resource.PluginID, Subject: resourcev2.Subject{Route: resourcev2.AccessRoute{Connection: ""}, Reference: nil, Part: nil}, AddressKey: "", Handle: handle}, nil
	}
	resource.Handle = handle
	return resource, nil
}

// sizeOfTarget bounds the bytes appendTarget writes, reserving the largest varint for each length.
func sizeOfTarget(target *Target) int {
	size := 1 + sizeOfText(target.PluginID) + sizeOfText(target.Route.Connection)
	reference := target.Reference
	address := &reference.Address
	size += sizeOfText(address.Provider) + sizeOfText(address.Authority) + sizeOfText(address.Type) + sizeOfText(address.ID)
	size += binary.MaxVarintLen32
	for _, entry := range address.Scope {
		size += sizeOfText(entry.Dimension) + sizeOfText(entry.Value)
	}
	size++
	if reference.Incarnation != nil {
		size += sizeOfText(*reference.Incarnation)
	}
	return size
}

func sizeOfText(text string) int { return binary.MaxVarintLen32 + len(text) }

// appendTarget writes a target after the version: each text with its length, the identity dimensions with their count, and the incarnation with a mark that says whether there is one. The reference of
// the target is required: a resource that is named has one.
func appendTarget(buffer []byte, target *Target) []byte {
	buffer = append(buffer, handleVersion)
	buffer = appendText(buffer, target.PluginID)
	buffer = appendText(buffer, target.Route.Connection)
	reference := target.Reference
	address := &reference.Address
	for _, text := range [...]string{address.Provider, address.Authority, address.Type, address.ID} {
		buffer = appendText(buffer, text)
	}
	buffer = binary.AppendUvarint(buffer, uint64(len(address.Scope)))
	for _, entry := range address.Scope {
		buffer = appendText(appendText(buffer, entry.Dimension), entry.Value)
	}
	if reference.Incarnation == nil {
		return append(buffer, 0)
	}
	return appendText(append(buffer, 1), *reference.Incarnation)
}

func appendText(buffer []byte, text string) []byte {
	return append(binary.AppendUvarint(buffer, uint64(len(text))), text...)
}

// handleReader reads what appendTarget wrote, and remembers that something did not fit. The texts of a target are cut from one string that holds all of it, so that they are one allocation and not one for each.
type handleReader struct {
	data   []byte
	whole  string
	at     int
	failed bool
}

func (r *handleReader) byteOf() byte {
	if r.at >= len(r.data) {
		r.failed = true
		return 0
	}
	value := r.data[r.at]
	r.at++
	return value
}

func (r *handleReader) number() int {
	value, read := binary.Uvarint(r.data[r.at:])
	if read <= 0 || value > maxHandlePlain {
		r.failed = true
		return 0
	}
	r.at += read
	return int(value)
}

func (r *handleReader) text() string {
	length := r.number()
	if r.failed || length > len(r.data)-r.at {
		r.failed = true
		return ""
	}
	text := r.whole[r.at : r.at+length]
	r.at += length
	return text
}

// parseTarget reads a target that appendTarget wrote, and says false for anything else: a layout it does not know, a text that is cut, a count it does not take, bytes after the end.
func parseTarget(data []byte) (Target, bool) {
	var none Target
	r := handleReader{data: data, whole: string(data), at: 0, failed: false}
	if r.byteOf() != handleVersion {
		return none, false
	}
	plugin, connection := r.text(), r.text()
	address := resourcev2.ResourceAddress{Provider: r.text(), Authority: r.text(), Type: r.text(), Scope: nil, ID: ""}
	address.ID = r.text()
	count := r.number()
	if count > maxHandleScope {
		return none, false
	}
	address.Scope = make([]resourcev2.ScopeEntry, 0, count)
	for range count {
		dimension := r.text()
		address.Scope = append(address.Scope, resourcev2.ScopeEntry{Dimension: dimension, Value: r.text()})
	}
	reference := resourcev2.ResourceReference{Address: address, Incarnation: nil}
	switch r.byteOf() {
	case 0:
	case 1:
		incarnation := r.text()
		reference.Incarnation = &incarnation
	default:
		return none, false
	}
	if r.failed || r.at != len(data) {
		return none, false
	}
	return Target{PluginID: plugin, Route: resourcev2.AccessRoute{Connection: connection}, Reference: &reference, page: nil}, true
}
