package credentialhost

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"maps"
	"slices"
	"sync"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The inputs of an operation. An issuer plugin that declares inputs (credential.Issuer.Requires) reads the credentials that they name
// while it serves an Issue or a Renew, and it is the host that says which: the recipe names the credential of each input, and the host
// mints one reference for each (BeginOperation), hands them to the issuer's SDK with the call (credential.IssueRequest.Inputs) and revokes
// them when the call returns (Operation.End). The issuer never learns which credential it is served, or whom it is for.
//
// A reference of an operation is one of the Generation of the issuer plugin's bind, in the one set of references that the Generation
// holds, and is minted as every reference is: from crypto/rand, with the Generation's counter in front, never the same twice. It is told
// from a connection's by what it can do. It is for Get, and for nothing else: the SDK refuses a Watch and an Invalidate on it, and the
// Generation refuses them as well, which does not rest on the issuer plugin's SDK. Its Get is made of the lease source for the plugin and
// the input, with no connection, no set and no target (Requester.Input), so that the credential is the issuer plugin's own, and it is
// served what the source decides. It ends with the operation (End), with the Generation (Close) and with nothing else: a Get that comes
// after it is refused, and a Get that is waiting for the source when it ends is refused when it goes on, its lease given back, as it is
// for any reference that is revoked.
//
// The operation remembers which lease each input was last served (the revision and the handle, which a rejection of the lease names, and
// no material) until it ends, so that the host can report to the source that the lease of the input that the issuer blamed was
// rejected (Reject).

// maxOperationInputs is the most inputs that an operation has: the SDK's limit of the references that an issuer's call carries.
const maxOperationInputs = 16

// servedLease is the lease that an operation's issuer was last served for an input, as far as a rejection of it needs: the credential,
// and the revision and the handle that the lease source gave it, which is a copy that the operation wipes.
type servedLease struct {
	credential CredentialID
	revision   uint64
	handle     []byte
}

// Operation is the references of the inputs of one operation of an issuer plugin, and what the issuer was served through them. It holds
// references and handles, so every rendering of it is a fixed word.
type Operation struct {
	protected
	owner    *Generation
	sources  []credential.SourceRef
	bindings []*binding

	mu sync.Mutex
	// ended is set once, by End, after which nothing is kept.
	ended bool
	// leases is what each input was last served, by the name of the input.
	leases map[string]servedLease
}

// BeginOperation mints the references of the inputs of an operation: one for each, named by the name of the input, bound to the
// credential that the recipe gives it. The references are usable at once, and until End. A Generation that is closed, or has no lease
// source, begins none; an input with no name or no credential, and more inputs than an operation has, are refused.
func (g *Generation) BeginOperation(inputs map[string]CredentialID) (*Operation, error) {
	if g.source == nil {
		return nil, ErrNoLeaseSource
	}
	if len(inputs) > maxOperationInputs || !validSlots(inputs) {
		return nil, ErrInvalidBinding
	}
	names := slices.Sorted(maps.Keys(inputs))
	entropy := make([]byte, len(names)*refRandomBytes)
	_, _ = rand.Read(entropy) // Read never returns an error and always fills the slice.
	defer clear(entropy)

	op := &Operation{
		protected: protected{}, owner: g, sources: make([]credential.SourceRef, 0, len(names)),
		bindings: make([]*binding, 0, len(names)), mu: sync.Mutex{}, ended: false, leases: make(map[string]servedLease, len(names)),
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return nil, ErrClosed
	}
	for i, name := range names {
		g.minted++
		ref := make([]byte, refBytes)
		binary.BigEndian.PutUint64(ref, g.minted)
		copy(ref[refCounterBytes:], entropy[i*refRandomBytes:(i+1)*refRandomBytes])
		b := &binding{
			connection: "", slot: name, credentialID: inputs[name], revision: 0, digest: sha256.Sum256(ref), live: true, watches: nil,
			rejected: nil, operation: op,
		}
		g.refs[b.digest] = b
		op.bindings = append(op.bindings, b)
		op.sources = append(op.sources, credential.SourceRef{Slot: name, Ref: ref})
	}
	return op, nil
}

// Sources are the references of the operation, one for each input, in the order of the names. They are the SDK's own type, which renders
// as a fixed word. Pass them to the issuer's call and keep them nowhere.
func (o *Operation) Sources() []credential.SourceRef { return o.sources }

// served notes the lease that Get has just returned for the input, in place of the one that it noted before. An operation that has ended
// notes nothing, and a lease that has no handle, which no rejection could name, is not noted.
func (o *Operation) served(name string, id CredentialID, lease *credential.Lease) {
	if len(lease.Handle) == 0 {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.ended {
		return
	}
	clear(o.leases[name].handle)
	o.leases[name] = servedLease{credential: id, revision: lease.Revision, handle: bytes.Clone(lease.Handle)}
}

// Reject reports to the lease source that the target of the input rejected the lease that the issuer was served for it in this
// operation: the issuer named the input as the one that failed. The source acts only if that lease is still the current one, as it does
// for any rejection. It does nothing for an input that the issuer was not served, which has no lease to name, and nothing once the
// operation has ended.
func (o *Operation) Reject(ctx context.Context, name string) error {
	o.mu.Lock()
	lease, ok := o.leases[name]
	handle := bytes.Clone(lease.handle)
	o.mu.Unlock()
	if !ok {
		return nil
	}
	defer clear(handle)
	who := Requester{Plugin: o.owner.plugin, Connection: "", Slot: name, Revision: 0, Bind: o.owner.id, Target: nil, Input: true}
	return o.owner.source.Reject(ctx, who, lease.credential, handle, lease.revision)
}

// End revokes the references of the operation, and wipes what it remembers of the leases. It is idempotent, and it holds when it
// returns: every Get that is made with a reference of the operation after it is refused.
func (o *Operation) End() {
	g := o.owner
	g.mu.Lock()
	ended := g.revokeLocked(o.bindings)
	g.mu.Unlock()
	releaseAll(ended)

	o.mu.Lock()
	defer o.mu.Unlock()
	o.ended = true
	for _, lease := range o.leases {
		clear(lease.handle)
	}
	clear(o.leases)
}
