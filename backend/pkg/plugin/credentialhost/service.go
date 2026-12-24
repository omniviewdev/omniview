package credentialhost

import (
	"context"
	"crypto/sha256"
	"errors"
	"sync"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// A Generation is the callback service of its bind. The SDK's adapter has admitted the call, the peer and the channel
// before it gets here, and checks the lease again before it sends it; what the Generation decides is whether the
// reference presented is one it has minted, committed and not revoked, and what it answers when the lease source cannot
// serve it. Every answer is a class, or one of the SDK's own requirement errors with a slot: nothing a lease source said
// is in it.
var _ credential.HostService = (*Generation)(nil)

func errDenied() error   { return status.Error(codes.PermissionDenied, "") }
func errInternal() error { return status.Error(codes.Internal, "") }

// failure is what the plugin is told when the lease source could not serve a binding: the reason, with the slot, for the
// three it can act on (a target that the binding was not approved for is told as the access that is required), the class of an
// interrupted context, the unavailable class for a credential that cannot be issued now and that nothing a person does ends
// (ErrUnavailable), and an internal failure for everything else.
func failure(b *binding, err error) error {
	switch {
	case errors.Is(err, ErrNotConfigured):
		return &credential.FailureError{Kind: credential.ErrCredentialRequired, Slot: b.slot, SuggestedIssuer: nil}
	case errors.Is(err, ErrSignInRequired):
		return &credential.FailureError{Kind: credential.ErrInteractionRequired, Slot: b.slot, SuggestedIssuer: nil}
	case errors.Is(err, ErrAccessRequired), errors.Is(err, ErrTargetMismatch):
		return &credential.FailureError{Kind: credential.ErrAccessRequired, Slot: b.slot, SuggestedIssuer: nil}
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	case errors.Is(err, ErrUnavailable):
		return status.Error(codes.Unavailable, "")
	default:
		return errInternal()
	}
}

// authorize returns the binding a reference presented to the callback service belongs to, or nil when it belongs to none:
// it was never minted here, it is of a set that is not committed, or it was revoked. It holds the lock for the lookup only.
func (g *Generation) authorize(ref []byte) *binding {
	digest := sha256.Sum256(ref)
	g.mu.Lock()
	defer g.mu.Unlock()
	if b := g.refs[digest]; b != nil && b.live {
		return b
	}
	return nil
}

// stillBound reports whether the binding's reference is still the Generation's, for a handler that has been waiting on the
// lease source.
func (g *Generation) stillBound(b *binding) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.refs[b.digest] == b
}

// requester is who a call of the lease source is made for: the plugin of this bind, and the connection, the slot and the set revision
// of the binding whose reference was presented, with the target that the plugin reported with the call, when it made one. For an input of
// an operation (BeginOperation) it is the plugin and the input, with no connection, no set and no target: the SDK passes none for an
// input, and what a plugin says of one would not be looked at.
func (g *Generation) requester(b *binding, target []credential.Claim) Requester {
	if b.operation != nil {
		return Requester{Plugin: g.plugin, Connection: "", Slot: b.slot, Revision: 0, Bind: g.id, Target: nil, Input: true}
	}
	return Requester{Plugin: g.plugin, Connection: b.connection, Slot: b.slot, Revision: b.revision, Bind: g.id, Target: target, Input: false}
}

// Get returns the current lease of the credential the reference is bound to. The reference is authorized when the call
// arrives and again when the lease source has answered, because it can be revoked while the source works: a lease that
// was obtained for a reference that is no longer the Generation's is given back to the source, which wipes it, and the
// call is refused.
//
// The Generation keeps no copy of a lease and wipes none: a lease stays the source's. The one it returns is read, copied
// and given back by the SDK (ReleaseLease); the one it refuses never reaches the SDK, so it gives that one back itself.
// Each lease the source returns is given back once, by one of the two, and the source is the only owner of its bytes.
//
// The target is the origin that a consumer reports it will send the credential to, which the SDK passes when the host negotiated the
// target feature and the consumer reports one, and nil otherwise. The lease source is given it with the call (Requester.Target) and
// decides what a target that the binding was not approved for comes to; the Generation passes it on and does not read it.
func (g *Generation) Get(ctx context.Context, ref []byte, target []credential.Claim) (credential.Lease, error) {
	b := g.authorize(ref)
	if b == nil {
		return credential.Lease{}, errDenied()
	}
	lease, err := g.source.Lease(ctx, g.requester(b, target), b.credentialID)
	if verdict := g.recheck(b, &lease); verdict != nil {
		g.refuse(lease, err)
		return credential.Lease{}, verdict
	}
	if err != nil {
		g.refuse(lease, err)
		return credential.Lease{}, failure(b, err)
	}
	if b.operation != nil {
		b.operation.served(b.slot, b.credentialID, &lease)
	}
	return lease, nil
}

// refuse gives back to the source a lease that Get does not pass on. A source that failed returned no lease, and nothing
// is given back for it. One that returned a lease together with its error, which it is not to do, has that lease given
// back all the same: nobody else would wipe it, and the Generation does not.
func (g *Generation) refuse(lease credential.Lease, err error) {
	if err == nil || holdsBytes(&lease) {
		g.source.Release(lease)
	}
}

// holdsBytes reports whether a lease carries bytes that somebody has to wipe: material, a handle or a parent's.
func holdsBytes(lease *credential.Lease) bool {
	return len(lease.Material) > 0 || len(lease.Handle) > 0 || len(lease.ParentLeases) > 0
}

var _ credential.LeaseReleaser = (*Generation)(nil)

// ReleaseLease is the SDK's tell that it has finished with a lease that Get returned: it will not read the value again,
// and what it sent is a copy of its own. The Generation gives the lease back to the source it came from, which wipes it.
// The SDK calls it once for each Get that returned a lease, whether the reply was delivered, refused or withheld, and
// after the Generation was closed as before it; it runs on the goroutine that serves the Get, with no lock of the SDK
// held. A Generation with no lease source has returned no lease, so it has nothing to give back.
func (g *Generation) ReleaseLease(lease credential.Lease) {
	if g.source != nil {
		g.source.Release(lease)
	}
}

// recheck is the authorization of a Get after the lease source has answered: the reference is still the Generation's, and
// the lease does not carry a handle, its own or a parent's, that is a reference of the Generation.
func (g *Generation) recheck(b *binding, lease *credential.Lease) error {
	var handles [][sha256.Size]byte
	if len(lease.Handle) > 0 {
		handles = append(handles, sha256.Sum256(lease.Handle))
	}
	for _, parent := range lease.ParentLeases {
		handles = append(handles, sha256.Sum256(parent))
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.refs[b.digest] != b {
		return errDenied()
	}
	for _, handle := range handles {
		if g.refs[handle] != nil {
			return errInternal()
		}
	}
	return nil
}

// rejection is one report of a rejected lease that was forwarded to the lease source: the identity of the lease it names
// (its revision and the digest of its handle) and, once the forwarding is over, how it ended. A binding keeps the one of
// the newest lease that was reported on it.
type rejection struct {
	lease LeaseIdentity
	done  chan struct{}
	err   error
}

// errNotReported is the outcome of a report that its leader did not finish.
var errNotReported = errors.New("the rejection was not reported")

// Invalidate reports that the target rejected a lease the plugin was given. It reaches the lease source only if that lease
// is still the current one, so that a late rejection of revision N after N+1 was delivered evicts nothing, and only once:
// a report identical to one that is in flight, or that was forwarded, shares its outcome. The reference is authorized when
// the call arrives, when the report is admitted (the last moment before the source is told), and again when it has been
// dealt with, and a report on a revoked reference is refused whatever became of it at the source.
func (g *Generation) Invalidate(ctx context.Context, ref, handle []byte, revision uint64, reason credential.RejectionReason) error {
	b := g.authorize(ref)
	if b == nil || b.operation != nil {
		return errDenied()
	}
	if reason != credential.TargetRejected {
		return status.Error(codes.InvalidArgument, "")
	}
	lease := LeaseIdentity{Revision: revision, HandleDigest: sha256.Sum256(handle)}
	var err error
	if current, ok := g.source.Current(ctx, g.requester(b, nil), b.credentialID); ok && current == lease {
		err = g.report(ctx, b, handle, lease)
	}
	if !g.stillBound(b) {
		return errDenied()
	}
	if err != nil {
		return failure(b, err)
	}
	return nil
}

// report forwards a rejection of the current lease, or waits for the identical report that is already being forwarded, or
// has been, and returns its outcome. Reports are told apart by the lease they name, its revision and its handle, and a
// binding keeps the report of the newest lease: a report that a replacement overtook while it waited is not forwarded and
// does not displace the record of the newer lease's report. A report is admitted only for a reference that is still the
// Generation's, which is decided under the lock that revocation takes, so that the source is never told of a binding that
// was revoked before the report got here.
func (g *Generation) report(ctx context.Context, b *binding, handle []byte, lease LeaseIdentity) error {
	g.mu.Lock()
	if g.refs[b.digest] != b {
		g.mu.Unlock()
		return errDenied()
	}
	r := b.rejected
	switch {
	case r != nil && r.lease == lease:
		g.mu.Unlock()
		select {
		case <-r.done:
			return r.err
		case <-ctx.Done():
			return ctx.Err()
		}
	case r != nil && r.lease.Revision > lease.Revision:
		g.mu.Unlock()
		return nil
	}
	r = &rejection{lease: lease, done: make(chan struct{}), err: nil}
	b.rejected = r
	g.mu.Unlock()

	// The callers that joined this report are released with whatever happens in the source, a panic included, and a report
	// that failed is forgotten, so that the plugin's retry is forwarded again.
	err := errNotReported
	defer func() {
		g.mu.Lock()
		if err != nil && b.rejected == r {
			b.rejected = nil
		}
		g.mu.Unlock()
		r.err = err
		close(r.done)
	}()
	err = g.source.Reject(ctx, g.requester(b, nil), b.credentialID, handle, lease.Revision)
	return err
}

// Watch subscribes to the replacements of the credential the reference is bound to. The first thing the stream's reader
// is told, with the call's own answer, is the credential's current revision and status, taken in one step with the
// subscription; what follows is each replacement, with no material in it. The stream ends, at once, when the reference is
// revoked or the Generation is closed, and when the reader's context ends or the stream is closed. A stream that ends
// before it has been returned is answered with the class that ended it, as one that is open is: PermissionDenied for a
// revocation, ResourceExhausted for an overflow. The reader's context goes to the lease source, and a subscription that
// the source registered when the context ended is ended before the call returns. The target goes to the lease source with the call, as
// Get passes it.
func (g *Generation) Watch(ctx context.Context, ref []byte, target []credential.Claim) (credential.Replacement, credential.ReplacementStream, error) {
	b, w := g.open(ctx, ref)
	if b == nil {
		return credential.Replacement{}, nil, errDenied()
	}
	snapshot, cancel, err := g.source.Subscribe(ctx, g.requester(b, target), b.credentialID, w.notify)
	if err != nil {
		w.finish(errCanceled())
		g.forget(w)
		if !g.stillBound(b) {
			return credential.Replacement{}, nil, errDenied()
		}
		return credential.Replacement{}, nil, failure(b, err)
	}
	if ctx.Err() != nil {
		cancel()
		w.finish(contextClass(ctx))
		g.forget(w)
		return credential.Replacement{}, nil, contextClass(ctx)
	}
	if err = w.attach(snapshot, cancel); err != nil {
		cancel()
		g.forget(w)
		return credential.Replacement{}, nil, err
	}
	return snapshot, w, nil
}

// open authorizes a reference for a watch and registers the stream with its binding in the same step, so that a
// revocation that comes while the subscription is being made ends it.
func (g *Generation) open(ctx context.Context, ref []byte) (*binding, *watch) {
	digest := sha256.Sum256(ref)
	g.mu.Lock()
	defer g.mu.Unlock()
	b := g.refs[digest]
	if b == nil || !b.live || b.operation != nil {
		return nil, nil
	}
	w := &watch{
		protected: protected{},
		ctx:       ctx,
		owner:     g,
		binding:   b,
		mu:        sync.Mutex{},
		queue:     nil,
		err:       nil,
		cancel:    nil,
		wake:      make(chan struct{}, 1),
	}
	if b.watches == nil {
		b.watches = make(map[*watch]struct{})
	}
	b.watches[w] = struct{}{}
	return b, w
}

// Prompter presents the prompts of a bind's issuers: the host's surface for a challenge, which decides whether the operation that
// a prompt names is one that the host started of that plugin and asked a person about, and presents it or refuses it. The SDK has
// admitted the prompt (a declared kind, an interactive operation of the issuer that the host started with that ID, and a wire
// shape) before it gets here; that is no grant. Present must not wait for the person: it answers once the challenge is presented,
// and the issuer waits for the outcome upstream. An operation that is not one the Prompter knows of the plugin is refused with
// PermissionDenied.
type Prompter interface {
	Present(ctx context.Context, plugin, operation string, prompt credential.Prompt) (credential.PromptDisposition, error)
}

// Prompt is presented by the Prompter that the host gave the Generation, for the plugin of this bind, and refused when it gave none
// or the Generation is closed: a prompt that arrives after the bind was retired names no operation that is still the host's.
func (g *Generation) Prompt(ctx context.Context, operation string, prompt credential.Prompt) (credential.PromptDisposition, error) {
	g.mu.Lock()
	closed := g.closed
	g.mu.Unlock()
	if closed || g.prompts == nil {
		return "", errDenied()
	}
	return g.prompts.Present(ctx, g.plugin, operation, prompt)
}
