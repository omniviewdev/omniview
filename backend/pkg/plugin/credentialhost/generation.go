// Package credentialhost is the host's authorization core for the SDK's credential capability: which source references a
// bound plugin process may present, what each of them refers to, and what the host answers when one is presented. It
// holds no credential and no storage. Leases come from a LeaseSource that the host gives it, and nothing here is
// persisted: the state is in memory, owned by this package, and guarded by this package's own locks. The one thing here
// that does keep leases is a lease source of its own, the LeaseCache of the credentials that issuer plugins make
// (lease_cache.go), which a Generation uses as it uses any other.
//
// A Generation is the state of one bind of one plugin process. It is opened when the host's bind succeeds and closed when
// the bind is retired, and everything below hangs off it and dies with it: the bindings of (connection, slot) to a
// credential, the source references minted for them, the revision of each connection, and the open watches. A Generation
// is also the callback service of its bind (credential.HostService): the SDK's adapter has already admitted the call, the
// peer and the channel, and what is left to the host is to authorize the reference on every use.
//
// References. A reference is minted by Prepare from crypto/rand, with a counter in front of it so that no two are equal
// within a Generation whatever the random source returns: one reference for each binding of each attachment, never the
// same bytes for the same slot twice, never a reference that was revoked. A reference is revoked when its set is replaced
// or removed and when its Generation is closed, and a revoked reference is refused for Get, Invalidate and Watch alike,
// including a Watch that is open. References and lease handles are separate namespaces: a lease whose handle, or whose
// parent's handle, equals a reference of the Generation is refused, and nothing here ever mints a reference from a
// handle.
//
// Revisions. Each connection has a revision that Prepare raises by one for each set it mints, and nothing lowers: not
// removing a connection, not recreating it, not an abandoned attachment (whose revision is spent, because the plugin may
// have applied it). The revisions of a connection are therefore strictly increasing for the life of the Generation, as
// the SDK requires of a bind. Memory is bounded by remembering the revisions of at most maxConnections connection IDs,
// each at most maxConnectionIDBytes long: a Generation never forgets a revision it has handed out, because forgetting one
// would let a stale set be accepted again, and refuses a new connection ID beyond the limit (ErrConnectionLimit). The way
// out of the limit is to retire the plugin process, which ends the Generation together with the SDK's own state for the
// bind.
//
// Locks. A Generation has one mutex, and each watch has one that nothing else is guarded by. The order is the Generation's
// first, then a watch's, and nothing is called while either is held: not the lease source, not the SDK, not a stream's
// consumer. A handler takes the Generation's lock for a short snapshot, releases it, calls the lease source, and takes it
// again to check that its reference is still the Generation's before it returns; the source's subscriptions are ended
// after the lock is released. No handler needs a lock of any other package, the plugin manager's and a resource
// controller's included, so a callback can run while the host waits on a call to the same plugin.
package credentialhost

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"maps"
	"slices"
	"sync"
	"unicode/utf8"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

const (
	// maxConnections is how many different connection IDs one Generation remembers a revision for.
	maxConnections = 1024
	// maxConnectionIDBytes is the SDK's limit of the length of a connection ID.
	maxConnectionIDBytes = 4096
	// refCounterBytes and refRandomBytes make up a reference: a counter, then bytes from crypto/rand.
	refCounterBytes = 8
	refRandomBytes  = 32
	refBytes        = refCounterBytes + refRandomBytes
)

// The errors of a Generation's own API. Each is a fixed sentence: none carries a reference, a handle or anything a
// plugin said.
var (
	// ErrClosed: the Generation has been closed, which is what retiring its bind does.
	ErrClosed = errors.New("the credential bind is retired")
	// ErrNoLeaseSource: the host gave the Generation no lease source, so no credential can be bound. A set of no slots
	// binds none, and is prepared all the same.
	ErrNoLeaseSource = errors.New("no lease source is configured")
	// ErrInvalidBinding: the connection ID, a slot name or a credential ID is empty, or the connection ID is too long
	// or not text.
	ErrInvalidBinding = errors.New("the connection, slot or credential is not valid")
	// ErrPrepareInFlight: a set for the connection has been prepared and neither committed nor abandoned.
	ErrPrepareInFlight = errors.New("a source set for the connection is already being prepared")
	// ErrConnectionLimit: the Generation remembers the revisions of as many connections as it may.
	ErrConnectionLimit = errors.New("the credential bind has met as many connections as it may remember")
	// ErrStaleAttachment: the attachment is no longer the connection's pending one: it was removed, replaced or its
	// Generation was closed.
	ErrStaleAttachment = errors.New("the source set is no longer the connection's pending one")
)

// Generation is the credential state of one bind of one plugin process, and the callback service of that bind. The zero
// value is not usable: make one with NewGeneration.
type Generation struct {
	protected
	// plugin is the plugin whose bind this is, which the lease source is told on every call.
	plugin string
	// id tells this bind from every other of the process of this host, and from the bind of the plugin's process before and after it: the
	// revisions of the sets of a connection are counted within a Generation, so a set of this one and a set of the next can have one. It
	// is random, and the lease source is told it on every call (Requester.Bind).
	id uint64
	// source is where leases come from. It is nil when the host gave none, and then nothing can be bound.
	source LeaseSource
	// prompts presents the prompts of the plugin's issuers. It is nil when the host gave none, and then every prompt is refused.
	prompts Prompter

	mu sync.Mutex
	// closed is set once, by Close.
	closed bool
	// done is closed by Close, once.
	done chan struct{}
	// minted counts the references minted, and is the counter in front of each.
	minted uint64
	// connections holds every connection ID the Generation has handed a revision to, with its watermark. Never shrinks.
	connections map[string]*connection
	// refs holds the digest of every reference that is neither revoked nor spent: those of committed sets and of the
	// pending ones. A reference is looked up by its digest, so that the Generation keeps no second copy of it.
	refs map[[sha256.Size]byte]*binding
}

// connection is what a Generation remembers of one connection ID.
type connection struct {
	// revision is the last revision handed out for the connection: its watermark.
	revision uint64
	// live is the committed set, pending the one being attached. Either can be nil.
	live    []*binding
	pending *Attachment
}

// binding is one slot of one connection bound to a credential, under one reference. Its fields are guarded by the
// Generation's mutex, but for the ones that never change after it is made.
type binding struct {
	connection   string
	slot         string
	credentialID CredentialID
	revision     uint64
	digest       [sha256.Size]byte
	// live is set when the set is committed: a pending binding refers to nothing yet.
	live bool
	// watches are the open streams on the reference.
	watches map[*watch]struct{}
	// rejected is the report of the newest lease that was reported on the reference, and its outcome.
	rejected *rejection
	// operation is the operation that the reference was minted for, for an input of an issuer plugin's operation (BeginOperation), and nil
	// for a binding of a connection. Such a reference can be used for a Get, and for nothing else.
	operation *Operation
}

// Attachment is a source set that Prepare has minted for a connection and that the plugin has not acknowledged yet: the
// references to hand to the SDK's AttachSources, with the revision to attach them under. Commit it when the plugin has
// acknowledged the set, and Abandon it when the attach failed or its outcome is unknown. It holds references, so every
// rendering of it is a fixed word.
type Attachment struct {
	protected
	connection string
	revision   uint64
	sources    []credential.SourceRef
	bindings   []*binding
}

// Connection is the connection the set is for.
func (a *Attachment) Connection() string { return a.connection }

// Revision is the binding revision to attach the set under.
func (a *Attachment) Revision() uint64 { return a.revision }

// Sources are the references of the set, one for each slot, in the order of the slots' names. They are the SDK's own
// type, which renders as a fixed word. Pass them to AttachSources and keep them nowhere.
func (a *Attachment) Sources() []credential.SourceRef { return a.sources }

// bindIDBytes is the size of the identity that a Generation takes.
const bindIDBytes = 8

// NewGeneration opens the state of the bind of a plugin's process. A nil source opens a Generation that can bind nothing,
// so that every reference presented to it is refused. prompts presents the prompts of the plugin's issuers (Prompter); a nil
// one refuses every prompt.
func NewGeneration(plugin string, source LeaseSource, prompts Prompter) *Generation {
	var identity [bindIDBytes]byte
	_, _ = rand.Read(identity[:]) // Read never returns an error and always fills the slice.
	return &Generation{
		protected:   protected{},
		plugin:      plugin,
		source:      source,
		prompts:     prompts,
		id:          binary.BigEndian.Uint64(identity[:]),
		mu:          sync.Mutex{},
		closed:      false,
		done:        make(chan struct{}),
		minted:      0,
		connections: make(map[string]*connection),
		refs:        make(map[[sha256.Size]byte]*binding),
	}
}

// ID is what tells this bind from every other (Requester.Bind). It is no reference and gives no access to anything.
func (g *Generation) ID() uint64 { return g.id }

// Prepare mints the source set of a connection: one fresh reference for each slot, and the revision to attach them under.
// The connection's previous set is revoked before Prepare returns, and the new references refer to nothing until Commit:
// a connection has no usable reference from here until its set is committed. An empty set prepares the connection's
// revision for a clear, and is the only set a Generation with no lease source prepares. Only one set of a connection can
// be prepared at a time.
func (g *Generation) Prepare(id string, slots map[string]CredentialID) (*Attachment, error) {
	if g.source == nil && len(slots) != 0 {
		return nil, ErrNoLeaseSource
	}
	if !validConnection(id) || !validSlots(slots) {
		return nil, ErrInvalidBinding
	}
	names := slices.Sorted(maps.Keys(slots))
	entropy := make([]byte, len(names)*refRandomBytes)
	_, _ = rand.Read(entropy) // Read never returns an error and always fills the slice.
	defer clear(entropy)

	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		return nil, ErrClosed
	}
	c := g.connections[id]
	if c == nil {
		if len(g.connections) >= maxConnections {
			g.mu.Unlock()
			return nil, ErrConnectionLimit
		}
		c = &connection{revision: 0, live: nil, pending: nil}
		g.connections[id] = c
	}
	if c.pending != nil {
		g.mu.Unlock()
		return nil, ErrPrepareInFlight
	}
	ended := g.revokeLocked(c.live)
	c.live = nil
	c.revision++
	set := &Attachment{
		protected:  protected{},
		connection: id,
		revision:   c.revision,
		sources:    make([]credential.SourceRef, 0, len(names)),
		bindings:   make([]*binding, 0, len(names)),
	}
	for i, slot := range names {
		g.minted++
		ref := make([]byte, refBytes)
		binary.BigEndian.PutUint64(ref, g.minted)
		copy(ref[refCounterBytes:], entropy[i*refRandomBytes:(i+1)*refRandomBytes])
		b := &binding{
			connection:   id,
			slot:         slot,
			credentialID: slots[slot],
			revision:     c.revision,
			digest:       sha256.Sum256(ref),
			live:         false,
			watches:      nil,
			rejected:     nil,
			operation:    nil,
		}
		g.refs[b.digest] = b
		set.bindings = append(set.bindings, b)
		set.sources = append(set.sources, credential.SourceRef{Slot: slot, Ref: ref})
	}
	c.pending = set
	g.mu.Unlock()

	releaseAll(ended)
	return set, nil
}

// Commit makes the references of a prepared set usable, once the plugin has acknowledged the set. It fails with
// ErrStaleAttachment when the set is no longer the connection's pending one (it was committed already, abandoned, or its
// connection was removed, or there is no set), and with ErrClosed when the Generation is closed. A failed Commit makes no
// reference usable.
func (g *Generation) Commit(set *Attachment) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return ErrClosed
	}
	if set == nil {
		return ErrStaleAttachment
	}
	c := g.connections[set.connection]
	if c == nil || c.pending != set {
		return ErrStaleAttachment
	}
	for _, b := range set.bindings {
		b.live = true
	}
	c.live, c.pending = set.bindings, nil
	return nil
}

// Abandon revokes the references of a prepared set that was not committed: the attach failed, or its outcome is unknown
// and the plugin may have applied it. The set's revision stays spent, so that the next Prepare for the connection uses a
// greater one. Abandoning a set that is not the connection's pending one does nothing: a committed set is removed with
// Remove. There is nothing to abandon of no set.
func (g *Generation) Abandon(set *Attachment) {
	if set == nil {
		return
	}
	g.mu.Lock()
	c := g.connections[set.connection]
	if g.closed || c == nil || c.pending != set {
		g.mu.Unlock()
		return
	}
	c.pending = nil
	ended := g.revokeLocked(set.bindings)
	g.mu.Unlock()
	releaseAll(ended)
}

// Remove revokes every reference of the connection, the set being prepared included, and keeps its revision: the next
// Prepare for the connection uses a greater one.
func (g *Generation) Remove(id string) {
	g.mu.Lock()
	c := g.connections[id]
	if g.closed || c == nil {
		g.mu.Unlock()
		return
	}
	ended := g.revokeLocked(c.live)
	c.live = nil
	if c.pending != nil {
		ended = append(ended, g.revokeLocked(c.pending.bindings)...)
		c.pending = nil
	}
	g.mu.Unlock()
	releaseAll(ended)
}

// RemoveLive revokes the references of the connection's committed set when it is the one of the revision, and does nothing for any other:
// a set that is being prepared, or that replaced the one the caller meant, is left as it is. Like Remove, it keeps the revision, so that
// the next Prepare for the connection uses a greater one.
func (g *Generation) RemoveLive(id string, revision uint64) {
	g.mu.Lock()
	c := g.connections[id]
	if g.closed || c == nil || len(c.live) == 0 || c.live[0].revision != revision {
		g.mu.Unlock()
		return
	}
	ended := g.revokeLocked(c.live)
	c.live = nil
	g.mu.Unlock()
	releaseAll(ended)
}

// Close retires the Generation: every later Get, Invalidate and Watch is refused, every reference is revoked and every
// open watch has ended. All of that holds when Close returns, and Done is closed. A handler that has not been authorized
// yet, or that is waiting on the lease source, is refused when it goes on, and the lease it was waiting for is given back to
// the source then: a Get that is still blocked in the source when Close returns is refused at its re-check, and its lease is
// returned to the source at that point, so Close does not mean that every outstanding lease has already been returned.
//
// A Get that passed its re-check before Close took the lock is not recalled, and Close does not decide whether its lease
// is delivered: the Generation looks at nothing after that re-check, and the SDK's own bind decides. The host fences that
// bind before it closes the Generation (retireCredential in package plugin), so a reply that has not passed the SDK's last
// check by then is refused, and one that was delivered passed it while the Generation was still open. A caller that closes
// a Generation and does not fence its bind leaves that window open. Closing twice does nothing.
func (g *Generation) Close() {
	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		return
	}
	g.closed = true
	close(g.done)
	ended := g.revokeLocked(slices.Collect(maps.Values(g.refs)))
	g.connections = nil
	g.mu.Unlock()
	releaseAll(ended)
}

// Done is closed when the Generation is closed, which is what retiring its bind does, whoever retires it.
func (g *Generation) Done() <-chan struct{} { return g.done }

// revokeLocked revokes bindings: their references are no longer the Generation's, and their watches have ended. It
// returns the watches whose subscriptions at the lease source are still to be ended, which the caller does once it has
// released the lock.
func (g *Generation) revokeLocked(bindings []*binding) []*watch {
	var ended []*watch
	for _, b := range bindings {
		delete(g.refs, b.digest)
		b.live = false
		for w := range b.watches {
			w.finish(errRevoked())
			ended = append(ended, w)
		}
		clear(b.watches)
	}
	return ended
}

// releaseAll ends the subscriptions of watches at the lease source. It takes no lock of the Generation.
func releaseAll(watches []*watch) {
	for _, w := range watches {
		w.release()
	}
}

// forget takes a watch out of its binding's open streams.
func (g *Generation) forget(w *watch) {
	g.mu.Lock()
	delete(w.binding.watches, w)
	g.mu.Unlock()
}

func validConnection(id string) bool {
	return id != "" && len(id) <= maxConnectionIDBytes && utf8.ValidString(id)
}

// validSlots reports whether every slot is named and bound to a credential that is.
func validSlots(slots map[string]CredentialID) bool {
	for slot, id := range slots {
		if slot == "" || id == "" {
			return false
		}
	}
	return true
}
