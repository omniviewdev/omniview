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

// LeaseIdentity says which lease of a credential is the current one: its revision and the SHA-256 of its handle. The
// handle itself does not travel for this.
type LeaseIdentity struct {
	Revision     uint64
	HandleDigest [sha256.Size]byte
}

// Requester says for whom a call of a LeaseSource is made: the plugin whose bind it is, and the connection and the slot of
// the binding whose reference the plugin presented. It is host metadata with no reference, handle or material in it, for
// a source to decide on, to account for the call by or to log.
type Requester struct {
	Plugin     string
	Connection string
	Slot       string
}

// LeaseSource is where the credentials the host holds come from. A Generation calls it for each use of a reference, and
// never with one of its own locks held, so an implementation may block and may call any part of the host; the only thing
// it may call back into a Generation is the notify function it is given. Every call says who is asking and carries the
// context of the plugin's call, which a source that waits stops waiting on when it ends. A Generation holds nothing of a
// lease: what a source returns belongs to the caller, which wipes it when it does not pass it on.
//
// An error of a source reaches the plugin as a class and nothing else: ErrNotConfigured and ErrSignInRequired (matched
// with errors.Is) say what the plugin is told, a cancelled or expired context keeps its class, and any other error is
// reported as an internal failure. Its text is never kept, wrapped or logged.
type LeaseSource interface {
	// Lease returns the credential's current lease, acquiring one if the source has none. The lease's bytes belong to the
	// caller.
	Lease(ctx context.Context, who Requester, id CredentialID) (credential.Lease, error)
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
