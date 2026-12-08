package credentialhost

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// CredentialID names a credential the host holds. It is host metadata, never material.
type CredentialID string

// ErrNotConfigured is what a LeaseSource answers when the host holds no credential of that ID (it was never configured,
// or was deleted). The plugin is told that a credential is required, naming its slot.
var ErrNotConfigured = errors.New("no credential is configured")

// ErrSignInRequired is what a LeaseSource answers when the credential cannot be served until the user signs in again.
// The host has no surface to present a sign-in in this version, so the plugin is told that reauthentication is required,
// naming its slot, and nothing is presented.
var ErrSignInRequired = errors.New("the credential needs a sign-in")

// ErrTargetMismatch is what a LeaseSource answers when the target that the consumer reported with the call (Requester.Target) is not
// the one the binding was approved for: the connection now points somewhere else than the server that the credential was bound to. The
// plugin is told that access is required, naming its slot, and is served nothing.
var ErrTargetMismatch = errors.New("the credential is not approved for that target")

// LeaseIdentity says which lease of a credential is the current one: its revision and the SHA-256 of its handle. The
// handle itself does not travel for this.
type LeaseIdentity struct {
	Revision     uint64
	HandleDigest [sha256.Size]byte
}

// Requester says for whom a call of a LeaseSource is made: the plugin whose bind it is, and the connection and the slot of
// the binding whose reference the plugin presented, and, for a Get or a Watch, the target that the plugin reported with it. It is
// host metadata with no reference, handle or material in it, for a source to decide on, to account for the call by or to log.
type Requester struct {
	Plugin     string
	Connection string
	Slot       string
	// Revision is the revision of the source set whose reference the plugin presented (Generation.Prepare). A source that has to tell a
	// use of the set that the host holds now from a use of an older one compares it with the revision that it attached. It is zero for a
	// call that is made for no set.
	Revision uint64
	// Bind is the identity of the Generation that the call came through (Generation.ID): the process of the plugin that made it, and no
	// other, since the revision above is counted within one Generation. It is zero for a call that comes through none.
	Bind uint64
	// Target is where the plugin said it will send the credential: origin claims in canonical form, which the SDK has already
	// admitted (at most 32, none repeated). It is nil when the plugin reported none (an older plugin never does) and for a call that
	// carries none (Current, Reject). It is the plugin's own statement, never proof and never a grant: a source compares it with what
	// the host approved and widens nothing for it. The slice is the Generation's, and a source does not change it.
	Target []credential.Claim
	// Input says that the call is an issuer plugin's read of an input of the operation that it is serving (Generation.BeginOperation) and
	// not the use of a binding: there is no connection, no set revision and no target, and what a source holds the use of a binding to (the
	// pin of a slot of a connection) does not apply to it. The credential is one of the plugin that the call is made for, and the issuer
	// is served it for the one operation.
	Input bool
}

// LeaseSource is where the credentials the host holds come from. A Generation calls it for each use of a reference, and
// never with one of its own locks held, so an implementation may block and may call any part of the host; the only thing
// it may call back into a Generation is the notify function it is given. Every call says who is asking and carries the
// context of the plugin's call, which a source that waits stops waiting on when it ends. A Generation holds nothing of a
// lease and wipes none: a lease stays the source's, which is told when nothing will read it again (Release).
//
// An error of a source reaches the plugin as a class and nothing else: ErrNotConfigured and ErrSignInRequired (matched
// with errors.Is) say what the plugin is told, a cancelled or expired context keeps its class, and any other error is
// reported as an internal failure. Its text is never kept, wrapped or logged.
type LeaseSource interface {
	// Lease returns the credential's current lease, acquiring one if the source has none. The lease stays the source's: the
	// Generation hands it on and gives it back through Release. A call that fails returns no lease, and a source that had
	// made one before it failed wipes it itself. A lease that comes back with an error all the same is given back, as if
	// the call had not failed, so that its bytes are not left for nobody to wipe.
	Lease(ctx context.Context, who Requester, id CredentialID) (credential.Lease, error)
	// Release gives back a lease that Lease returned: nothing reads it any more, and its bytes are the source's to wipe, or
	// to unpin when it served them from a cache. It is called exactly once for each call of Lease that returned a lease (one
	// with no error or, which a source is not to do, one that carries bytes with an error), with the very value that call
	// returned. The Generation calls it when it refuses the lease itself: its reference was revoked, or the Generation was
	// closed, while the source worked, the lease carried a handle that is a reference, or the call failed. The SDK has it
	// called (credential.LeaseReleaser) when it has finished with a lease the Generation returned, whether it delivered the
	// lease, refused it or withheld it because the bind was fenced. It is never called for a call of Lease that failed and
	// returned no lease. Like every call to the source it is made with none of the Generation's locks held, so it may wait
	// for anything; it may be called from any goroutine, concurrently with any other call and after the Generation was closed.
	Release(lease credential.Lease)
	// Current says which lease is the current one, without acquiring any: it reports false when the source has no lease
	// of the credential.
	Current(ctx context.Context, who Requester, id CredentialID) (LeaseIdentity, bool)
	// Reject reports that the target rejected the lease with this handle and revision. It acts only if that lease is
	// still the current one, whatever a caller checked before it called, and must not keep the handle's bytes.
	Reject(ctx context.Context, who Requester, id CredentialID, handle []byte, revision uint64) error
	// Subscribe takes the credential's current revision and status, and the replacements that follow it, in one step:
	// every replacement after the returned snapshot is passed to notify, in order and with a strictly greater revision.
	// ctx is the context of the Watch: a Subscribe that waits (for the credential to become ready, say) stops when it ends
	// and returns its error, and a registration that was made when it ended is released by the caller before the Watch
	// returns. notify may be called from any goroutine, never blocks and never calls into the source. The returned
	// function ends the subscription: it is idempotent, a notify that is already running when it is called is ignored, and
	// it is called synchronously by whoever ends the binding (a replacement, a removal, the retirement of the bind), so it
	// must not block.
	Subscribe(
		ctx context.Context, who Requester, id CredentialID, notify func(credential.Replacement),
	) (credential.Replacement, func(), error)
}

// protected is embedded by the types that hold, or stand next to, references and leases: it makes every rendering of
// them a fixed word, whatever the verb and whatever the encoder, so that a print or a log of one cannot show what it
// holds.
type protected struct{}

const redacted = "[REDACTED]"

func (protected) String() string   { return redacted }
func (protected) GoString() string { return redacted }

func (protected) Format(s fmt.State, _ rune) { _, _ = io.WriteString(s, redacted) }

func (protected) MarshalJSON() ([]byte, error) { return []byte(`"` + redacted + `"`), nil }

func (protected) LogValue() slog.Value { return slog.StringValue(redacted) }
