package credentialhost

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The lease cache is the lease source (LeaseSource) of the credentials that issuer plugins make, as the stored source is the
// one of the credentials that a person entered. It asks an issuer for a lease when a plugin first needs one, shares it between
// the callers that need the same one, renews it before it runs out, withdraws it when it does, and tells those who watch it.
// What it knows of an issuer is the IssuerBackend it is given, and what it knows of a recipe is what the RecipeBook it is given
// says. It belongs to the host and not to a bind: one cache serves every Generation, its timers and attempts outlive any of
// them, and nothing of it is persisted.
//
// Whose lease. A credential ID is a recipe of the host, which any number of plugins may be bound to, and the cache has one entry for
// each plugin that asks for it, keyed by the plugin (Requester.Plugin) and the ID. Every connection and slot of a plugin that is bound to a
// recipe shares its one lease, and no lease is served to another plugin than the one that asked for it: N plugins bound to one recipe make N
// entries and N calls of the issuer, which is never told whom it makes the lease for (IssueCall has no consumer), and a rejection that parks one
// plugin's entry leaves the others' as they are. The recipe book is asked only to make an entry that does not exist, with no lock held, and its
// answer is kept for the life of the entry. Every call of Lease returns a separate copy of the lease, which Release wipes: the lease that the
// cache keeps is never handed out.
//
// What a lease is. The host stamps what it serves: the type and the issuer of the recipe, a handle of its own, a revision, the
// expiry that the issuer gave, and the revocation class of the recipe (ttl-bound when it names none). A handle is random and 16
// bytes long where a reference is longer, so it is never a reference, and no issuer chooses one. The cache makes it when it starts
// an issue and gives it to the backend with the call (IssueCall.Handle), so that the backend knows the lease by it before it is
// served. A renewal in place keeps the handle and takes a new revision; an issue takes a new handle and retires the lease it
// replaces. What an issuer returns is checked
// before any of it is used, and a lease that fails the check is refused and delivered to nobody:
//
//	the expiry is an instant (not static, not unknown, not unset)
//	the type is the recipe's
//	there is material
//	the life it has left when it is received is at least minLeaseLife and at most the cap
//
// The cap is the recipe's MaxTTL, DefaultLeaseTTL (1 hour) when it names none, and MaxLeaseTTL (24 hours) at most. Every call to
// the backend carries it as a positive MaxTTL, and a lease beyond it is refused, never shortened.
//
// One flight. For each entry at most one attempt (an issue or a renewal) is in progress. A caller that needs a lease while it
// runs waits for it with its own context, and one whose context ends stops waiting and leaves the attempt alone. The attempt
// runs under the cache's own context, which only Close ends, with a deadline of its own, a fresh operation ID, and none of the
// cache's locks held. A lease that lands serves whoever asks next, whether anybody waited for it or not. An attempt that fails
// is not made again before a backoff, and a call that comes in meanwhile is answered with the failure at once, so that a plugin
// that asks for a lease with every request does not make an issuer issue for each of them.
//
// Time, all of it on the cache's clock:
//
//	a lease is received with life L     its renewal starts at a random point between 0.6 L and 0.8 L. It is a Renew when the
//	                                    issuer said the lease is renewable, and an Issue when it did not and after a renewal
//	                                    that failed. The issuer's RenewAfter, when it is earlier, brings the point forward, but
//	                                    never before 0.6 L
//	a renewal succeeds                  a newer revision (ACTIVE) is published, before the lease that it extends is over
//	an attempt fails                    it is made again after 2 s, then 4, 8, 16 and 32 s, and every 60 s after that, each wait
//	                                    changed by up to 20 % either way and never beyond 60 s; a success starts the count again
//	an attempt has run for 30 s         its context ends
//	a lease reaches its expiry          it is not served any more and EXPIRED is published. A renewal in place that is under way
//	                                    is ended and an issue follows; an issue that is under way goes on
//	nothing has used an entry for 10 m  it is evicted (see Eviction)
//
// Failures. What a failure comes to is decided by what the backend answered, matched with errors.Is. The text of an error is
// never kept, wrapped or logged: the cache keeps one of five fixed answers.
//
//	ErrSignInRequired    the issuer needs a person. No attempt is made until Reset. With no lease the status is NEEDS_INTERACTION
//	                     at once. A lease that is served is served until it expires, and then NEEDS_INTERACTION is published.
//	                     Lease answers ErrSignInRequired
//	ErrPermanent         what the issuer made, or what it was asked, is refused for good: the same attempt will be refused again,
//	                     and every attempt that the issuer carries out makes a lease upstream that nothing serves. The entry is
//	                     parked at the first such failure, and is as an entry that needs a person (ErrSignInRequired) in every
//	                     other way: it needs attention
//	ErrAccessRequired    the issuer needs a grant or an approval that a person gives elsewhere. Attempted again after a backoff, in
//	                     case it was given. Lease answers ErrAccessRequired
//	ErrNotConfigured     the issuer cannot issue the recipe (it no longer has it). Attempted again after a backoff. Lease
//	                     answers ErrNotConfigured
//	anything else        the issuer failed or did not answer in time, the cache refused what it returned, or the backend panicked.
//	                     Attempted again after a backoff. Lease answers ErrUnavailable
//
// An input of the recipe (Recipe.Inputs) fails an attempt in one of two ways that the backend tells with an InputError, which says which
// input. The credential that it names is gone (InputGone), which is for good, because an id is never made again: the entry is parked
// (ParkInputGone), and Lease answers as for a credential that is not configured. The credential cannot be used until a person acts
// (InputSignIn): it needs attention, or the store that holds it is locked. That ends of itself when the person has, so the entry is
// not parked: it is attempted again after a backoff, and Lease answers as for an issuer that needs a sign-in.
//
// An entry that needs a person is parked, as is one whose replacement the target rejected (see Rejection). A lease that is still
// good is served while the attempts to renew it fail, and what Lease answers once it has run out, and EXPIRED has been published,
// is the answer of the table. An entry that has no lease because its lease was withdrawn is ISSUING until the next lease lands.
// A recipe whose cap is below the least cap that can be served (MinLeaseTTL) is refused as ErrNotConfigured when its entry is made: no
// lease of it could ever be served.
//
// Parking. A parked entry answers ErrSignInRequired to every caller, whatever parked it, but the one that is parked for a credential
// that is gone, which answers as a credential that is not configured; what a person is told is why (ParkReason): the issuer needs a
// person, the issuer refused what it was asked or what it made for good, the target rejected a lease and then its replacement, or the
// credential of an input is gone. What parked the entry stays its reason until Reset, but for the last: a credential that is deleted takes
// the place of whatever parked the entry, as no person can put right for the recipe what the issuer wanted or refused once its input is gone.
//
// Rejection. Reject acts only when the lease it names (by its revision and its handle) is the current one: a lease that has run
// out is not, whether or not the function of its expiry has run. The first rejection of an entry withdraws that lease (ISSUING
// is published) and makes one new issue. A second rejection within 2 minutes of the first, which is a rejection of the
// replacement, parks the entry: NEEDS_INTERACTION is published, nothing is issued, and Lease answers ErrSignInRequired until
// Reset, which is how the host acts on what a person did (a later change calls it). A rejection after the 2 minutes is a first
// one again. The rejection of the lease that a parked entry still serves withdraws it and leaves the entry parked. A Reset ends
// an attempt that was under way when the entry was parked, and makes one of its own: what an attempt that began before the
// person acted found cannot park the entry again.
//
// Eviction. An entry that nothing has used for 10 minutes is evicted, unless it has a subscriber, a copy of its lease out or an
// attempt in progress, or is parked. A use is a call of Lease, Subscribe (and the end of its subscription), Release or Reset; a
// lease that the cache renews of itself is not one. A parked entry stays until Reset: forgetting it would let the rejections that
// parked it begin again.
//
// Forget. Forget ends the entries that a match picks out, as Close ends all of them, and leaves the cache running: the recipe was
// deleted, or the plugin that has it, or the issuer that it names, was uninstalled. Their subscribers are told that the credential
// is gone (UNBOUND), a lease that is served is withdrawn and retired once the copies that are out are given back, and an attempt
// that is under way is ended and what it returns is dropped. A call of Lease that follows asks the recipe book again, and so does
// one that is asking it when Forget runs: what the book said may be the recipe that Forget has just ended, which is no entry yet
// for Forget to find. InputGone ends the lease of the entries whose recipes name a credential that is being deleted, or was, in the same way,
// and keeps them, parked; InputRestored takes the parking back when the credential was not deleted after all. InputReplaced starts again
// the entries that a replacement of it can help: those parked because the issuer refused (ParkRefused), and those whose last attempt failed
// because the input needs a sign-in (InputSignIn), which would wait for their backoff.
//
// Retirements that wait. A lease that ended while a copy of it is out is retired once the last copy is given back, and the issue of a recipe
// that revokes that is under way when its entry ends lands later and is retired then (Recipes that revoke): a caller that needs the backend
// told before it goes on cannot know the time of either. It is the removal of an issuer's plugin, which must have its leases revoked before
// the plugin stops, and the delete of a credential that issuers sign in with, and the reset of the store, which must have them revoked
// before the credentials that revoke them are gone. AwaitRetired waits until the leases of the recipes that it is given that are in either
// state have been retired (the backend's Retire has returned), or its context ends, and Pending says what it leaves behind. Abandon gives up
// those that wait for a copy when the plugin that issued them is gone: a copy that is given back after that is wiped and tells the backend
// of nothing, so that nothing of a removed issuer is handed to a plugin installed under its ID. The retirement that has begun when Abandon
// runs is the backend's to refuse, which Abandon makes possible by saying which they are.
//
// Revisions. Every change that a subscriber is told of takes the next revision of one counter that the cache owns and nothing
// lowers, for every entry: an entry that is evicted and made again takes revisions above those of the one it replaces, which a
// plugin's SDK remembers for the credential's reference. The revision of a lease is the one it was published at.
//
// Subscribers. Subscribe takes an entry's revision and status and registers the notify function in one step, under the cache's
// lock, and every change after that is passed to notify, in the order of its revision, under the same lock: notify never blocks
// and never calls into the source, which is what lets it be called there. The function Subscribe returns ends the subscription
// and is idempotent. A subscription does not start an attempt: a lease is made when something asks for it.
//
// State and observers. State says where the lease of a recipe stands (LeaseState): whether the cache has an entry for it, which
// status it last told, when the lease that is served ends, whether a renewal is under way, whether the entry needs a person and how
// the last attempt failed. It asks nobody and starts nothing. Observe makes a function be told of each recipe whose state changed,
// from a goroutine of the cache's own with no lock held, so that a window can be told to read the state again.
//
// Memory. The material of a lease is wiped at once when the lease is replaced, withdrawn or expired (the copies that were handed
// out are the callers'). The handle, the issuer's private state and the revocation handle are kept until nothing holds a copy of the
// lease any more, which is when the backend is told that the lease is retired (Retire), and are wiped after that. A lease that was
// made and not served (refused, or not wanted any more when it landed) is retired at once. What Retire is told is who the lease was
// made for, by which issue and why it ended (RetireCause), and how the issuer said that the lease is revoked (its revocation handle,
// or that it is unrevocable), so that a backend that revokes knows what to revoke and whether to. It is never told the private state:
// that goes to the issuer with a renewal and nowhere else, since it may hold the credential that renews the lease and no durable record
// of a lease may hold that (credential.revocation-handle.v1). The result of a renewal that is not served is the lease that the entry
// serves or served, which is retired where that ends: it is wiped, and not retired again. Every type here that holds a lease, a handle
// or a state renders as a fixed word.
//
// Close. Close ends the context of the attempts, stops every timer, tells the subscribers that their credential is gone
// (UNBOUND), wipes and retires every lease, and returns when no goroutine of the cache is left and every retirement that a Release,
// a Reject or a Forget began has returned. It is idempotent, and the cache answers ErrUnavailable afterwards. A copy that was
// handed out before is still its holder's, and is wiped by its Release. Close retires the leases that still have copies out and
// does not wait for the copies: it is the end of the host, where the Generations were closed and fenced before, so that no plugin
// is served a lease of it again. A lease that ends of itself loses nothing by it, and a backend that revokes does so here, whoever
// still holds a copy (CauseShutdown).
//
// Recipes that revoke. An issuer that revokes what it makes (Recipe.Revocation is not ttl-bound) leaves a lease upstream that only
// a revocation ends. An issue of such a recipe that is under way is therefore not ended by what ends the entry (Withdraw, Forget,
// InputGone, Reset) but is left to land, as a lease that was made and is not wanted: it is retired at once, under the handle that
// the call was given, which is how the backend learns that it exists. Only the attempt's own deadline ends it, and Close, which cancels it at once (CloseWithin gives it time to land). A renewal
// is the lease that the entry serves, and is ended as for any recipe.
//
// A backend that panics does not end the host: the attempt fails as any other that the backend failed (ErrUnavailable, with a
// backoff), and a panic of Retire is dropped. Nothing of what was raised is kept.
//
// Later changes. A recipe, a call to the backend and what comes back from it are structs, and the backend has three methods, so
// that what a later change adds is a field and not a signature: an attempt that a person started and that may ask questions. It is a
// field of the call (which the cache fills from the recipe and its own state) and of Issued, and the zero value of it is what this
// version does: silent. The Generation and whatever routes to the cache call LeaseSource as they do today, and a backend that does
// not read a new field does not change.

const (
	// DefaultLeaseTTL is the longest that a lease of a recipe may live when the recipe names no cap.
	DefaultLeaseTTL = time.Hour
	// MaxLeaseTTL is the longest that a lease of any recipe may live, whatever the recipe asks for.
	MaxLeaseTTL = 24 * time.Hour
	// minLeaseLife is the shortest life a lease may have left when it is received: a shorter one cannot be delivered and used,
	// and renewing it would make the issuer issue without a pause.
	minLeaseLife = time.Second
	// leaseRoom is what a cap leaves the issuer to make its lease in. The issuer's SDK counts the cap from the moment that the
	// issuer received the request, and the cache counts the life of a lease from the moment that it received the lease, so that a
	// lease never has all of its cap left when it is received: the issuer's work and the calls take the rest.
	leaseRoom = time.Second
	// MinLeaseTTL is the shortest cap that a recipe may have: the life that a lease must have left when it is received
	// (minLeaseLife) and the room that the issuer is left to make it in (leaseRoom). A cap of minLeaseLife or less could never be
	// served, however fast the issuer is, because the lease is received with less life than its cap.
	MinLeaseTTL = minLeaseLife + leaseRoom
	// renewFrom and renewTo are the fractions of a lease's life between which its renewal starts.
	renewFrom = 0.6
	renewTo   = 0.8
	// backoffBase, backoffMax and backoffFactor are the wait after the first failed attempt, the one it never grows beyond and
	// how much it grows by; backoffLow and backoffHigh are the factors that the wait is changed by, at random, within.
	backoffBase   = 2 * time.Second
	backoffMax    = time.Minute
	backoffFactor = 2
	backoffLow    = 0.8
	backoffHigh   = 1.2
	// attemptTimeout is how long an attempt runs before its context ends.
	attemptTimeout = 30 * time.Second
	// idleTimeout is how long an entry that nothing uses is kept.
	idleTimeout = 10 * time.Minute
	// rejectWindow is how long after a rejection another one of the entry parks it.
	rejectWindow = 2 * time.Minute
	// leaseHandleBytes is the length of the handle of a lease: random, and shorter than a reference (refBytes), so that the
	// two are never equal.
	leaseHandleBytes = 16
	// operationBytes is the length of the random number an operation ID is made of.
	operationBytes = 16
	// mantissaBits is how many random bits make the fraction that unitRandom returns, of the 64 that it draws.
	mantissaBits = 53
	wordBits     = 64
)

// A handle is shorter than a reference, so that it is never equal to one: this does not compile when it is not.
const _ = uint(refBytes - leaseHandleBytes - 1)

// ErrUnavailable is what the cache answers when it cannot serve a credential now and nothing a person could do ends that: the
// issuer failed or did not answer in time, the cache refused what the issuer returned, the recipe book could not say, or the
// cache is closed. The registry reports it to the plugin as an internal failure, as it does any error that is not one of its
// classes.
var ErrUnavailable = errors.New("the credential cannot be issued now")

// errRefused is the failure of an attempt whose lease the cache refused. It is never returned: a plugin is told ErrUnavailable.
var errRefused = errors.New("the issued lease was refused")

// ErrAccessRequired is what the cache answers when the issuer needs a grant or an approval that a person gives elsewhere. The
// registry reports it to the plugin as the access that is required.
var ErrAccessRequired = errors.New("the credential needs access to be granted")

// errBackendPanic is the failure of an attempt whose backend panicked. It is never returned: a plugin is told ErrUnavailable.
var errBackendPanic = errors.New("the issuer backend failed")

// ErrPermanent is what a backend answers when nothing that is attempted again could be served: the issuer's answer was refused as
// data that cannot be used (the SDK's data loss), or the request that the issuer was sent was refused. The cache parks the entry,
// and the registry tells the plugin, as it does for a recipe that needs a person, that attention is needed.
var ErrPermanent = errors.New("the issuer's answer cannot be used")

// Recipe is what an issuer is asked to issue for one credential ID: the issuer, the type of the credential that comes out, the
// candidate that the issuer is asked for, the typed parameters that it is asked with, the credentials that it reads as its inputs, and
// how long a lease of it may live. It is host metadata, with no material in it. A recipe is the host's and no plugin's: each plugin that
// is bound to it has an entry of its own (see Whose lease).
type Recipe struct {
	// Issuer is the issuer plugin and the issuer within it. The lease the cache serves names it.
	Issuer credential.IssuerRef
	// Type is the type of the credential. A lease of another type is refused.
	Type string
	// Candidate is the candidate key that the issuer is asked for.
	Candidate string
	// Parameters are the values of the parameters that the issuer declares, by name, which every issue of the recipe is given: the
	// same for the life of the recipe, and none for an issuer that declares none. They are never secret, and the cache never changes
	// them.
	Parameters map[string]string
	// Inputs are the credentials that the issuer reads while it makes a lease, by the name of the input that the issuer declares: the
	// ID of each is of a credential of the host, which a person picked for the input. They are the same for the life of the recipe, and none
	// for an issuer that declares none. The cache never changes them, and it never reads them: the backend resolves them (an InputError
	// says which one failed), and the cache ends the entry when one of them is gone (InputGone).
	Inputs map[string]CredentialID
	// MaxTTL is the longest that a lease of the recipe may live, from the moment it was received. Zero is DefaultLeaseTTL, and
	// no recipe gets more than MaxLeaseTTL. A cap that is not zero and is below MinLeaseTTL is refused: no lease could be served.
	MaxTTL time.Duration
	// Revocation is the class of the issuer's declaration when the recipe was read: whether what the issuer makes ends of itself
	// (ttl-bound, which is also what the empty class means) or is ended by a revocation (explicit, verified). The entry keeps it for
	// its life.
	Revocation credential.RevocationClass
	// Label is the person's name for the recipe, which a record of a lease keeps for when the recipe is gone.
	Label string
}

// class is the revocation class of the recipe: ttl-bound when it names none.
func (r Recipe) class() credential.RevocationClass {
	if r.Revocation == "" {
		return credential.TTLBound
	}
	return r.Revocation
}

// revokes says whether what the issuer of the recipe makes is ended by a revocation and does not end of itself.
func (r Recipe) revokes() bool { return r.class() != credential.TTLBound }

// input says which input of the recipe names the credential, and whether one does. When several do, which is not something that a
// recipe is made with, it is the first by name.
func (r Recipe) input(id CredentialID) (string, bool) {
	for _, name := range slices.Sorted(maps.Keys(r.Inputs)) {
		if r.Inputs[name] == id {
			return name, true
		}
	}
	return "", false
}

// Reads says whether the recipe names the credential as one of its inputs.
func (r Recipe) Reads(id CredentialID) bool {
	_, named := r.input(id)
	return named
}

// readsAny says whether the recipe names one of the credentials as an input.
func (r Recipe) readsAny(ids map[CredentialID]bool) bool {
	for _, id := range r.Inputs {
		if ids[id] {
			return true
		}
	}
	return false
}

// InputFailure says how an input of a recipe failed an attempt, as a fixed word.
type InputFailure string

const (
	// InputGone: the credential that the input names is not there any more. It was deleted, and an id is never made again, so that this
	// is for good.
	InputGone InputFailure = "gone"
	// InputSignIn: the credential that the input names cannot be used until a person acts: it needs attention, because the service that
	// it is for rejected it, or the store that holds it is locked. It ends of itself when the person has.
	InputSignIn InputFailure = "sign-in"
)

// InputError is the failure of an attempt that an input of the recipe caused, with or without a call to the issuer: the issuer
// named the input in its failure, or the backend found, before it called the issuer, that the input cannot be read. Slot is the name of
// the input, which is the issuer's declaration and not text that the issuer said at the time. It matches ErrNotConfigured for a
// credential that is gone and ErrSignInRequired for one that needs a person, which is what the plugin that is served the lease is told,
// and the cache tells the two apart (see Failures).
type InputError struct {
	Slot    string
	Failure InputFailure
}

func (e *InputError) Error() string {
	return "the credential of an input of the recipe cannot be used: " + string(e.Failure)
}

// Is makes an InputError match the answer that the plugin that asked for the lease is told.
func (e *InputError) Is(target error) bool {
	if e.Failure == InputGone {
		return target == ErrNotConfigured
	}
	return target == ErrSignInRequired
}

// InputCap is the cap of a lease of a recipe whose inputs are served for the time that is left of the shortest of them, which is the
// longest that a lease made with them may live: the recipe's cap, or what the inputs have left less the room that the issuer is left to
// make its lease in, whichever is less. It says false when that is less than a lease can be served for (MinLeaseTTL): the inputs end
// too soon for any lease, which is a wait for them to be replaced and not a refusal of the recipe.
func InputCap(limit, remaining time.Duration) (time.Duration, bool) {
	capped := min(limit, remaining-leaseRoom)
	return capped, capped >= MinLeaseTTL
}

// RecipeBook says what a credential ID of a plugin is a recipe of. The cache asks it for an entry that it does not have, and
// never with a lock held. It answers ErrNotConfigured for an ID that is not a recipe of that plugin (another plugin's ID is
// not found either), ErrSignInRequired when the store of recipes needs the user, and a cancelled or expired context keeps its
// class; any other error is reported as ErrUnavailable.
type RecipeBook interface {
	Recipe(ctx context.Context, who Requester, id CredentialID) (Recipe, error)
}

// IssueCall is one attempt to issue a lease of a recipe. The attempt is silent: the backend never prompts, opens or asks
// anything of the user, and answers ErrSignInRequired for an issuer that would have. A later change adds fields (inputs, a
// target, an attempt a person started) that a backend that does not read them does not need to know of.
type IssueCall struct {
	protected
	Recipe Recipe
	// Consumer is the plugin that the lease is made for, and Credential the ID of the recipe: the host's own account of whose lease it is,
	// which the issuer is never told. A backend that notes the lease when it is made keeps them.
	Consumer   string
	Credential CredentialID
	// Operation is the operation ID of the attempt, fresh for each: never the same for two attempts, a renewal included.
	Operation string
	// MaxTTL is the cap of the lease, always positive: the lease must have no more life left than this when it is received.
	MaxTTL time.Duration
	// Handle is the handle that the lease of the attempt has when it is served, which the cache made when it started the attempt: the
	// backend knows the lease by it before the cache serves it, and a lease that is retired without having been served has it too. The
	// slice is the cache's copy, wiped when the call returns: a backend that keeps it copies it.
	Handle []byte
}

// RenewCall is one attempt to extend a lease in place, which the issuer made and the cache served under Handle and Revision.
// The attempt is silent, as an IssueCall is.
type RenewCall struct {
	protected
	Recipe Recipe
	// Consumer is the plugin that the lease is for, and Credential the ID of the recipe, as an IssueCall has them: a backend that did
	// not note the lease when it was issued, or whose note of it is gone, keeps them from here.
	Consumer   string
	Credential CredentialID
	Operation  string
	// IssueOperation is the operation ID of the issue that made the lease, which a renewal in place keeps: the name of the lease for a
	// backend that noted it when it was issued.
	IssueOperation string
	MaxTTL         time.Duration
	// Handle, Revision and State name the lease that is renewed: its handle, its revision, and the private state of the issuer
	// that came back with it. A renewal is never given the revocation handle: the state names the lease for it. The slices are the
	// cache's and are wiped when the call returns.
	Handle   []byte
	Revision uint64
	State    []byte
}

// RetireCause says why a lease ended, as a fixed word. A backend that revokes upstream decides by it whether to: a lease that
// reached its expiry ended of itself, and every other end is the host's doing.
type RetireCause string

const (
	// CauseExpired: the lease reached its expiry.
	CauseExpired RetireCause = "expired"
	// CauseReplaced: an issue landed while the lease was served, because its renewal failed or it cannot be renewed, and the cache
	// serves the new lease.
	CauseReplaced RetireCause = "replaced"
	// CauseRejected: the plugin reported that the target rejected the lease.
	CauseRejected RetireCause = "rejected"
	// CauseWithdrawn: the plugin that held the lease reads the recipe no more (Withdraw).
	CauseWithdrawn RetireCause = "withdrawn"
	// CauseRecipeDeleted: the recipe was deleted.
	CauseRecipeDeleted RetireCause = "recipe-deleted"
	// CauseConsumerRemoved: the plugin that held the lease was uninstalled.
	CauseConsumerRemoved RetireCause = "consumer-removed"
	// CauseIssuerRemoved: the plugin that issued the lease was uninstalled.
	CauseIssuerRemoved RetireCause = "issuer-removed"
	// CauseStoreReset: the credential store was reset.
	CauseStoreReset RetireCause = "store-reset"
	// CauseLoginDeleted: a credential that the recipe reads as an input was deleted (InputGone).
	CauseLoginDeleted RetireCause = "login-deleted"
	// CauseIdle: nothing used the entry for idleTimeout.
	CauseIdle RetireCause = "idle"
	// CauseShutdown: the cache was closed (Close).
	CauseShutdown RetireCause = "shutdown"
	// CauseDiscarded: the lease was made and was not served: the cache refused it, or it was not wanted when it landed.
	CauseDiscarded RetireCause = "discarded"
)

// RetireCall is a lease that nothing reads any more and that the cache will not serve again. The slices are the cache's and
// are wiped when Retire returns: a backend that keeps something of them copies it.
type RetireCall struct {
	protected
	Recipe Recipe
	// Consumer is the plugin whose entry held the lease, and Credential the ID of the recipe that it is the lease of.
	Consumer   string
	Credential CredentialID
	// Operation is the operation ID of the Issue that made the lease, which a renewal in place keeps: the name of the lease for a
	// backend that noted it when it was issued.
	Operation string
	// Cause is why the lease ended.
	Cause RetireCause
	// Handle is the handle of the lease, the one that Issue was given in IssueCall.Handle, whether the lease was served or not.
	// Revision is the revision that the lease was served at, and zero for a lease that was made and never served.
	Handle   []byte
	Revision uint64
	// Expiry is when the lease ends of itself.
	Expiry time.Time
	// RevocationHandle is what the issuer said, with the last result of it that the cache took (the issue, or the renewal that said it
	// again), addresses the lease when it is revoked, and Unrevocable that it said that nothing ends the lease before it expires. A lease
	// of an issuer that revokes has one of them, and any other lease has neither. The issuer's private state is not here: it renews the
	// lease, may hold the credential itself and goes back to the issuer with a renewal and nowhere else, so that nothing that a backend
	// keeps of a lease holds it.
	RevocationHandle []byte
	Unrevocable      bool
}

// Issued is what a backend returns for a call: the lease that the issuer made, whose bytes the cache owns from then on, so that
// a backend keeps no reference to them. The cache checks it before it serves any of it.
type Issued struct {
	protected
	// Type is the type of the material, which the backend knows from the declaration of the issuer that it pinned.
	Type     string
	Material credential.Material
	// Expiry must be an instant (credential.Until): a static or unknown expiry is refused.
	Expiry credential.Expiry
	// RenewAfter is the issuer's hint of when to renew, or the zero time.
	RenewAfter time.Time
	// Renewable says that the lease can be renewed in place; a lease that cannot is replaced by a new issue.
	Renewable bool
	// State is the issuer's private state of the lease, which goes back to it with a renewal and nowhere else: it may hold the credential
	// that renews the lease, so the cache keeps it in memory, wipes it when the lease is retired, and tells no call of the backend of it
	// but the next Renew.
	State []byte
	// RevocationHandle is what an issuer that revokes says addresses the lease when it is revoked (credential.revocation-handle.v1): one
	// value of 1 to 512 bytes that holds nothing which could serve the credential again, and that a renewal replaces. Unrevocable is its
	// statement that nothing ends the lease before it expires, in place of a handle. A lease of an issuer that revokes has exactly one of
	// the two and any other lease neither. The cache hands both to Retire.
	RevocationHandle []byte
	Unrevocable      bool
	// Audience is where the issuer says the lease is for: origin claims in canonical form, which the SDK has already admitted, or none
	// when the issuer attests no audience (or its plugin did not negotiate the feature that carries it). It is the issuer's statement
	// for the host to compare with the target a consumer reports, never a grant. The cache owns the slice from then on.
	Audience []credential.Claim
}

// IssuerBackend is where the leases of the cache are made: the host's side of an issuer plugin, for one recipe at a time. The
// cache calls it from goroutines of its own with none of its locks held, under a context that only the cache's deadline for
// the attempt and Close end (a caller that stops waiting does not end it), and a backend returns when its context ends.
type IssuerBackend interface {
	// Issue makes a new lease of the recipe, with a new identity. It answers ErrSignInRequired when the issuer needs the user,
	// ErrNotConfigured when it cannot issue the recipe at all, and anything else for a failure it can say nothing of: the
	// cache keeps no text of an error.
	Issue(ctx context.Context, call IssueCall) (Issued, error)
	// Renew extends the lease that the call names in place, and answers as Issue does.
	Renew(ctx context.Context, call RenewCall) (Issued, error)
	// Retire is told once of each lease that Issue returned, when the cache will not serve it again and nothing reads it: it was
	// replaced, ended at its expiry, rejected, withdrawn because the plugin that held it reads the recipe no more, evicted,
	// forgotten, or its input was deleted, or the cache was closed, and at once for a lease that was refused or not wanted when it
	// landed. The call says which (RetireCause). The lease that a Renew returned is the lease that it extended, which is retired
	// where that ends: a renewal that is refused or not wanted is wiped, and not retired. It is the place where a later change
	// revokes a lease upstream, now or later; for a lease that ends of itself there is nothing to do. It is called with none of the
	// cache's locks held, from the goroutine that ended the lease, and must not block.
	Retire(call RetireCall)
}

// clock is the time of the cache: the wall clock, and in a test a clock that moves when the test says so.
type clock interface {
	Now() time.Time
	// AfterFunc runs f in its own goroutine once d has passed, as time.AfterFunc does, and never before it returns.
	AfterFunc(d time.Duration, f func()) timer
}

// timer is what a clock's AfterFunc returns: the part of *time.Timer that the cache uses.
type timer interface {
	// Stop prevents the function from running when it has not run yet, and says whether it did.
	Stop() bool
}

// wallClock is the time of the host.
type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() }

func (wallClock) AfterFunc(d time.Duration, f func()) timer { return time.AfterFunc(d, f) }

// entryKey says whose lease an entry is: the plugin that asks, and the recipe.
type entryKey struct {
	plugin string
	id     CredentialID
}

// attemptKind is what an attempt does: it makes a new lease or extends the one that is current.
type attemptKind uint8

const (
	issueAttempt attemptKind = iota
	renewAttempt
)

// armed is a timer of the cache, counted from the moment it is armed until its function has run or it was stopped, so that
// Close can join it. Its fields are guarded by the cache's mutex.
type armed struct {
	timer   timer
	stopped bool
}

// subscription is one registered notify function of an entry.
type subscription struct {
	notify func(credential.Replacement)
}

// grant is the lease of an entry as the cache keeps it, whose identity is its handle: a renewal in place changes its revision,
// material, expiry and audience and keeps the rest. Its fields are guarded by the cache's mutex.
type grant struct {
	protected
	entry    *entry
	handle   []byte
	digest   [sha256.Size]byte
	revision uint64
	material credential.Material
	state    []byte
	expiry   time.Time
	// audience is where the issuer said the lease is for (Issued.Audience).
	audience []credential.Claim
	// revocation is how the issuer said that the lease is revoked, with the last result of it that the cache took (Issued.RevocationHandle),
	// and unrevocable that it said that nothing ends the lease before it expires: what Retire is told of it. A renewal in place replaces
	// them.
	revocation  []byte
	unrevocable bool
	// renewable is whether the issuer said that the lease can be renewed in place.
	renewable bool
	// expiring is the timer of the grant's expiry.
	expiring *armed
	// clones is how many copies of the lease that Lease handed out are not given back yet, of any of its revisions.
	clones int
	// ended is set when the grant is not the entry's current one any more: no copy of it is made, and it is retired once the
	// copies are given back.
	ended bool
	// operation is the operation ID of the issue that made the lease, which a renewal in place keeps. cause is why the grant ended,
	// which is set when it does and is what Retire says once the copies that are out have been given back.
	operation string
	cause     RetireCause
}

// flight is an attempt in progress.
type flight struct {
	protected
	kind  attemptKind
	issue IssueCall
	renew RenewCall
	// of is the lease that a renewal extends.
	of       *grant
	cancel   context.CancelFunc
	deadline *armed
	// stale is set when the lease that the attempt renews has ended, so that what it returns is not wanted.
	stale bool
	// beforeSignIn is set when a person made the sign-in of the recipe's candidate while the attempt was under way (SignedIn).
	beforeSignIn bool
	// handle is the handle that an issue gives its lease, which is the cache's own copy of IssueCall.Handle: the grant that the lease
	// becomes takes it over, as does the lease that is retired unserved, and what no lease took is wiped when the attempt lands.
	handle []byte
}

// entry is the lease of one recipe for one plugin, and everything that is known of it. Its fields are guarded by the cache's
// mutex, but for the ones that never change after it is made.
type entry struct {
	protected
	key    entryKey
	recipe Recipe
	// limit is the cap of the lease: the recipe's, within the bounds.
	limit time.Duration

	// status and revision are what the subscribers were last told.
	status   credential.ReplacementStatus
	revision uint64
	// cur is the lease that is served, nil when there is none.
	cur *grant
	// blocked is the answer of an entry that needs a person, and nil otherwise. parked is why it is parked, and none when it is not.
	blocked error
	parked  ParkReason
	// failed is the answer for the last failed attempt, failures how many failed in a row, and retryAt when the next may be made. input
	// is the name of the input that parked the entry or that the last failed attempt ended in, and is empty when none did.
	failed   error
	failures int
	retryAt  time.Time
	input    string
	// rejectedAt is when the target last rejected a lease of the entry, and the zero time when it has not or a person has reset it.
	rejectedAt time.Time
	flight     *flight
	// attempt is the timer of the next attempt, and epoch counts the times it was set or cancelled, so that a timer that was
	// replaced and runs all the same finds that it was.
	attempt *armed
	epoch   uint64
	idle    *armed
	// activity is when something last used the entry, and clones how many copies of its leases are out.
	activity time.Time
	clones   int
	subs     map[*subscription]struct{}
	// changed is closed, and made again, whenever a caller that waits could have something to find.
	changed chan struct{}
	removed bool
	// withdrawn is set with removed when the entry was ended because its plugin reads the recipe no more (Withdraw), so that a caller
	// that waits for its lease is not answered by an entry made anew: the reference that it asked through is gone.
	withdrawn bool
}

// LeaseCache is the lease source of the credentials that issuers make. The zero value is not usable: make one with
// NewLeaseCache.
type LeaseCache struct {
	protected
	backend IssuerBackend
	recipes RecipeBook
	clock   clock
	// jitter is a random number in [0, 1), which a test replaces.
	jitter func() float64
	// ctx is the context of every attempt, which Close ends.
	ctx    context.Context
	cancel context.CancelFunc
	// flying counts the attempts that are running, and firing the timers that are armed and have not run or been stopped.
	flying sync.WaitGroup
	firing sync.WaitGroup
	// retiring counts the retirements that the goroutine of a caller is making (Release, Reject, Forget), which Close waits for.
	retiring sync.WaitGroup
	// closing makes the calls of Close one at a time, so that a call that finds the cache closed returns when the first is done.
	closing sync.Mutex
	// telling counts the goroutine that tells the observer of the recipes whose state changed (Observe), which Close waits for.
	telling sync.WaitGroup
	// keep is the parent of the issue attempts of the recipes that revoke, which CloseWithin lets land before it cancels them, and
	// keeping counts them: a lease that such an attempt makes and the host never learns of is one that nothing can revoke.
	keep       context.Context //nolint:containedctx // The life of the attempts that are left to land: CloseWithin ends it.
	keepCancel context.CancelFunc
	keeping    sync.WaitGroup
	// wake wakes that goroutine when a recipe is waiting to be told of.
	wake chan struct{}

	mu     sync.Mutex
	closed bool
	// revision is the last revision that was published, for any entry.
	revision uint64
	entries  map[entryKey]*entry
	// grants holds the grants that are current and those that have ended and have copies out, by the digest of their handle.
	grants map[[sha256.Size]byte]*grant
	// unretired holds the grants that ended while copies of them were out, until the backend has been told of each (Retire has returned), and
	// landing the issues of recipes that revoke that are under way (they are left to land when their entries end, and what they made is
	// retired as a lease that was not wanted). retiredChanged is closed, and made again, whenever one of either leaves: AwaitRetired waits
	// on it, and Abandon gives the grants up.
	unretired      map[*grant]struct{}
	landing        map[*flight]struct{}
	retiredChanged chan struct{}
	// forgets counts the calls of Forget, so that the lookup of a recipe that one overtook is made again (entryFor).
	forgets uint64
	// observer is told of the recipes whose state changed, and pending are the ones it has not been told of yet, once each, until
	// the goroutine that tells it has taken them (Observe). watching says that the goroutine runs.
	observer func(plugin string, id CredentialID)
	pending  map[entryKey]struct{}
	watching bool
}

var _ LeaseSource = (*LeaseCache)(nil)

// NewLeaseCache makes the cache of the leases that backend issues for the recipes that recipes names, on the wall clock. It
// holds nothing and runs nothing until a lease is asked for.
func NewLeaseCache(backend IssuerBackend, recipes RecipeBook) *LeaseCache {
	return newLeaseCache(backend, recipes, wallClock{})
}

func newLeaseCache(backend IssuerBackend, recipes RecipeBook, clk clock) *LeaseCache {
	ctx, cancel := context.WithCancel(context.Background())
	keep, keepCancel := context.WithCancel(context.Background())
	return &LeaseCache{
		protected: protected{},
		backend:   backend,
		recipes:   recipes,
		clock:     clk,
		jitter:    unitRandom,
		ctx:       ctx,
		cancel:    cancel,
		flying:    sync.WaitGroup{},
		firing:    sync.WaitGroup{},
		retiring:  sync.WaitGroup{},
		closing:   sync.Mutex{},
		telling:   sync.WaitGroup{},
		keep:      keep, keepCancel: keepCancel, keeping: sync.WaitGroup{},
		unretired: make(map[*grant]struct{}), landing: make(map[*flight]struct{}), retiredChanged: make(chan struct{}),
		wake:     make(chan struct{}, 1),
		mu:       sync.Mutex{},
		closed:   false,
		revision: 0,
		entries:  make(map[entryKey]*entry),
		grants:   make(map[[sha256.Size]byte]*grant),
		forgets:  0,
		observer: nil,
		pending:  make(map[entryKey]struct{}),
		watching: false,
	}
}

// Lease returns a copy of the recipe's current lease, which Release wipes. It makes the lease when there is none: the caller
// waits for the attempt in progress, or starts one, until its own context ends, and an attempt that was started goes on without
// it. A caller that has gone starts none, whether it went before the recipe was asked for or while it was. A lease that is served
// is not waited for, and one that failed lately is not tried again before its backoff: the failure is answered at once (see
// Failures).
func (c *LeaseCache) Lease(ctx context.Context, who Requester, id CredentialID) (credential.Lease, error) {
	var waited *entry
	for {
		if err := ctx.Err(); err != nil {
			// A caller that has gone is not worth an attempt.
			return credential.Lease{}, err
		}
		e, withdrawn := c.waitedEntry(waited)
		if withdrawn {
			return credential.Lease{}, ErrUnavailable
		}
		var err error
		if e == nil {
			if e, err = c.entryFor(ctx, who, id); err != nil {
				return credential.Lease{}, err
			}
		}
		now := c.clock.Now()
		e.activity = now
		if g := e.cur; g != nil && now.Before(g.expiry) {
			lease := g.clone()
			g.clones++
			e.clones++
			c.mu.Unlock()
			return lease, nil
		}
		if refusal := e.refusal(now); refusal != nil {
			c.mu.Unlock()
			return credential.Lease{}, refusal
		}
		if e.flight == nil {
			if err = ctx.Err(); err != nil {
				// The caller went while the recipe was asked for, or while it waited for the lock: nothing is issued for it.
				c.mu.Unlock()
				return credential.Lease{}, err
			}
			c.startFlightLocked(e, issueAttempt)
		}
		changed := e.changed
		c.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
			return credential.Lease{}, ctx.Err()
		}
		waited = e
	}
}

// waitedEntry is the entry that a caller waited for, locked, when it is still the cache's, and nil with no lock held when it was evicted,
// so that the caller looks the recipe up again. It says that the entry was withdrawn, which is decided under the lock that finds it, so
// that no withdrawal falls between and the caller does not make an entry anew for what it asked through, which is gone.
func (c *LeaseCache) waitedEntry(waited *entry) (*entry, bool) {
	if waited == nil {
		return nil, false
	}
	c.mu.Lock()
	switch {
	case waited.withdrawn:
		c.mu.Unlock()
		return nil, true
	case !c.closed && c.entries[waited.key] == waited:
		return waited, false
	}
	c.mu.Unlock()
	return nil, false
}

// refusal is the answer of an entry that has no lease to serve and is not to be asked for one now: it needs a person, or
// its last attempt failed and its backoff has not run out. It is nil when an attempt is to be made, or is being made.
func (e *entry) refusal(now time.Time) error {
	switch {
	case e.blocked != nil:
		return e.blocked
	case e.flight == nil && e.failed != nil && now.Before(e.retryAt):
		return e.failed
	default:
		return nil
	}
}

// keepsFlight says whether the attempt that is under way is left to land when something ends the entry, which is the issue of a
// recipe that revokes (see Recipes that revoke).
func (e *entry) keepsFlight(fl *flight) bool { return fl.kind == issueAttempt && e.recipe.revokes() }

// clone is a copy of the grant's lease, which shares nothing with it.
func (g *grant) clone() credential.Lease {
	material := make(credential.Material, len(g.material))
	for name, value := range g.material {
		material[name] = bytes.Clone(value)
	}
	recipe := g.entry.recipe
	return credential.Lease{
		Type: recipe.Type, Issuer: recipe.Issuer, Handle: bytes.Clone(g.handle), Revision: g.revision,
		Expiry: credential.Until(g.expiry), RenewAfter: time.Time{}, Renewable: g.renewable, MaxTTL: g.entry.limit,
		Revocation: g.entry.recipe.class(), ParentLeases: nil, Material: material,
	}
}

// Release gives back a copy that Lease returned: nothing reads it any more, and it is wiped. The cache counts the copies that
// are out of a lease, and retires a lease that ended once the last of them is given back. A lease it did not hand out, or
// one that was given back already (its handle was wiped), is wiped and counts for nothing.
func (c *LeaseCache) Release(lease credential.Lease) {
	var drop []*grant
	if len(lease.Handle) > 0 {
		digest := sha256.Sum256(lease.Handle)
		c.mu.Lock()
		if g := c.grants[digest]; g != nil && g.clones > 0 {
			g.clones--
			g.entry.clones--
			g.entry.activity = c.clock.Now()
			if g.ended && g.clones == 0 {
				delete(c.grants, digest)
				drop = append(drop, g)
			}
		}
		c.retiring.Add(len(drop))
		c.mu.Unlock()
	}
	lease.Wipe()
	c.retireCounted(drop)
}

// Current says which lease is the current one: the one that Lease would serve, and none when there is none to serve.
func (c *LeaseCache) Current(_ context.Context, who Requester, id CredentialID) (LeaseIdentity, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entries[entryKey{plugin: who.Plugin, id: id}]
	if e == nil || e.cur == nil || !c.clock.Now().Before(e.cur.expiry) {
		return LeaseIdentity{Revision: 0, HandleDigest: [sha256.Size]byte{}}, false
	}
	return LeaseIdentity{Revision: e.cur.revision, HandleDigest: e.cur.digest}, true
}

// AudienceOf is the audience that the issuer attested for the lease that is served now, a copy that the caller may keep, and whether it
// is known: with no lease served (the recipe was never asked for, or its lease expired, was rejected or was withdrawn) the audience is
// not known, which is not the same as the issuer attesting none. A revision other than zero names the lease that the caller was handed,
// and the audience is known only while that very lease is the one that is served, so that an audience is never read for a lease that
// replaced it. It asks nobody and starts nothing, and it is no use of the entry.
func (c *LeaseCache) AudienceOf(plugin string, id CredentialID, revision uint64) ([]credential.Claim, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entries[entryKey{plugin: plugin, id: id}]
	if e == nil || e.cur == nil || !c.clock.Now().Before(e.cur.expiry) || (revision != 0 && e.cur.revision != revision) {
		return nil, false
	}
	return slices.Clone(e.cur.audience), true
}

// ParkReason says why an entry is parked, as a fixed word and nothing of what the issuer said.
type ParkReason string

const (
	// ParkNone: the entry is not parked.
	ParkNone ParkReason = ""
	// ParkSignIn: the issuer needs a person (ErrSignInRequired).
	ParkSignIn ParkReason = "sign-in"
	// ParkRefused: the issuer refused what it was asked, or what it made, for good (ErrPermanent).
	ParkRefused ParkReason = "refused"
	// ParkRejected: the target rejected a lease and then its replacement.
	ParkRejected ParkReason = "rejected"
	// ParkInputGone: the credential that an input of the recipe names is gone, which no person can undo for this recipe: its inputs are
	// the same for its life. A Reset asks the backend again, and the entry is parked again.
	ParkInputGone ParkReason = "input-gone"
)

// LeaseState is what the cache holds of the lease of one recipe of one plugin when State read it: what a person is told of a
// credential that a plugin issues. There is no material, handle or reference in it, and reading it changes nothing and starts no
// attempt.
type LeaseState struct {
	// Entry says that the cache has an entry for the recipe. It has none until something asks for a lease of it (Lease, Subscribe)
	// and none once the entry was evicted for being idle, and every other field is then its zero value.
	Entry bool
	// Status is what the subscribers were last told of the entry. A lease that has reached its expiry is told as EXPIRED, whether or
	// not the function of its expiry has run, as Lease does not serve it either.
	Status credential.ReplacementStatus
	// Served says that a lease is served now, and Expires is when it ends of itself. A lease is served until Expires, also while a
	// renewal of it fails.
	Served  bool
	Expires time.Time
	// Renewing says that the lease that is served is being extended in place now.
	Renewing bool
	// Parked is why the entry needs a person, and nothing is attempted for it until Reset: it is ParkNone for an entry that is not parked.
	Parked ParkReason
	// Failure is how the last attempt failed when it did and the entry is not parked: ErrAccessRequired, ErrNotConfigured or
	// ErrUnavailable, matched with errors.Is, or an InputError for an input that needs a sign-in. It is nil after an attempt that
	// succeeded, and before any.
	Failure error
	// Input is the name of the input that the entry is parked for or whose failure the last attempt ended in, and is empty when no input
	// is to blame.
	Input string
}

// State says where the lease of the recipe stands (see LeaseState), without asking the recipe book or the backend: a recipe whose
// entry the cache does not have is a recipe that nothing has asked a lease of.
func (c *LeaseCache) State(plugin string, id CredentialID) LeaseState {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entries[entryKey{plugin: plugin, id: id}]
	if e == nil {
		return LeaseState{
			Entry: false, Status: "", Served: false, Expires: time.Time{}, Renewing: false, Parked: ParkNone, Failure: nil, Input: "",
		}
	}
	state := LeaseState{
		Entry: true, Status: e.status, Served: false, Expires: time.Time{}, Renewing: false, Parked: e.parked, Failure: nil, Input: e.input,
	}
	if e.blocked == nil {
		state.Failure = e.failed
	}
	if g := e.cur; g != nil {
		if c.clock.Now().Before(g.expiry) {
			state.Served, state.Expires = true, g.expiry
			state.Renewing = e.flight != nil && e.flight.kind == renewAttempt
		} else {
			state.Status = credential.StatusExpired
		}
	}
	return state
}

// ConsumerState is where the lease of a recipe stands for one plugin that reads it.
type ConsumerState struct {
	Plugin string
	State  LeaseState
}

// StatesOf says where the lease of the recipe stands for each plugin that has an entry of it, in the order of the plugins' IDs: a recipe is
// the host's and a lease is the consumer's, so there is one for each plugin that reads it. A recipe that nothing has asked a lease of has none.
func (c *LeaseCache) StatesOf(id CredentialID) []ConsumerState {
	c.mu.Lock()
	var plugins []string
	for key := range c.entries {
		if key.id == id {
			plugins = append(plugins, key.plugin)
		}
	}
	c.mu.Unlock()
	slices.Sort(plugins)
	states := make([]ConsumerState, 0, len(plugins))
	for _, plugin := range plugins {
		states = append(states, ConsumerState{Plugin: plugin, State: c.State(plugin, id)})
	}
	return states
}

// Observe makes f the function that is told of each recipe whose state changed, with the plugin that has it and its ID, from now on
// (nil ends it): its entry was made or evicted, a lease was published (a new one, a renewal, a withdrawal, the expiry), an attempt
// failed, or the recipe was parked or reset. It is not told when a renewal of a lease that is served begins or ends, which is not
// a change of what a lease is, and a recipe whose state changed more than once before f ran is told once. f is called from a
// goroutine of the cache's own with none of its locks held, so it may call the cache and may take its time, and it is not called
// after Close returns; the recipes that were waiting to be told of when the cache was closed are not told of at all.
func (c *LeaseCache) Observe(f func(plugin string, id CredentialID)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	c.observer = f
	if f == nil {
		clear(c.pending)
		return
	}
	if !c.watching {
		c.watching = true
		c.telling.Add(1)
		go c.tell()
	}
}

// tell is the goroutine that calls the observer: it takes the recipes that are waiting and tells the observer of each, with no lock
// held, until the cache is closed. An observer that panics does not end it, or the host.
func (c *LeaseCache) tell() {
	defer c.telling.Done()
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-c.wake:
		}
		c.mu.Lock()
		observer := c.observer
		batch := make([]entryKey, 0, len(c.pending))
		for key := range c.pending {
			batch = append(batch, key)
		}
		clear(c.pending)
		c.mu.Unlock()
		if observer == nil {
			continue
		}
		for _, key := range batch {
			if c.ctx.Err() != nil {
				return
			}
			c.observed(observer, key)
		}
	}
}

// observed tells the observer of a recipe, and recovers an observer that panics: nothing of what it raised is kept.
func (c *LeaseCache) observed(observer func(plugin string, id CredentialID), key entryKey) {
	defer func() { _ = recover() }()
	observer(key.plugin, key.id)
}

// noteLocked makes the observer, when there is one, be told that the state of the entry's recipe changed. It does no more than put
// the recipe in a set and wake the goroutine that tells, so that it is called with the cache's lock held and never blocks.
func (c *LeaseCache) noteLocked(e *entry) {
	if c.observer == nil {
		return
	}
	c.pending[e.key] = struct{}{}
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// Reject acts only when the lease with this handle and revision is the current one (see Rejection), whatever the caller found
// before it called, and keeps nothing of the handle. It does not wait for the new issue that it starts.
func (c *LeaseCache) Reject(_ context.Context, who Requester, id CredentialID, handle []byte, revision uint64) error {
	c.mu.Lock()
	e := c.entries[entryKey{plugin: who.Plugin, id: id}]
	var g *grant
	if e != nil {
		g = e.cur
	}
	now := c.clock.Now()
	if g == nil || g.revision != revision || !bytes.Equal(g.handle, handle) || !now.Before(g.expiry) {
		c.mu.Unlock()
		return nil
	}
	e.activity = now
	e.cur = nil
	c.endFlightLocked(e, g)
	drop := c.endLocked(g, CauseRejected)
	if e.blocked != nil || (!e.rejectedAt.IsZero() && now.Sub(e.rejectedAt) < rejectWindow) {
		c.blockLocked(e, ParkRejected, ErrSignInRequired)
	} else {
		e.rejectedAt = now
		c.cancelAttemptLocked(e)
		c.publishLocked(e, credential.StatusIssuing)
		if e.flight == nil {
			c.startFlightLocked(e, issueAttempt)
		}
	}
	c.wakeLocked(e)
	c.retiring.Add(len(drop))
	c.mu.Unlock()
	c.retireCounted(drop)
	return nil
}

// Subscribe takes the entry's revision and status and registers notify for every change after it (see Subscribers). It makes
// the entry when there is none, and starts no attempt.
func (c *LeaseCache) Subscribe(
	ctx context.Context, who Requester, id CredentialID, notify func(credential.Replacement),
) (credential.Replacement, func(), error) {
	if err := ctx.Err(); err != nil {
		return credential.Replacement{}, nil, err
	}
	e, err := c.entryFor(ctx, who, id)
	if err != nil {
		return credential.Replacement{}, nil, err
	}
	defer c.mu.Unlock()
	sub := &subscription{notify: notify}
	e.subs[sub] = struct{}{}
	e.activity = c.clock.Now()
	return credential.Replacement{Revision: e.revision, Status: e.status}, func() { c.unsubscribe(e, sub) }, nil
}

// unsubscribe ends a subscription. It is idempotent and takes only the cache's lock, which is the one that notify is called
// under: notify never blocks and calls nothing, and the Generation ends a subscription with none of its own locks held, so what
// it waits for is the end of one critical section of the cache, which makes no call that can wait. No notification is made
// after it returns.
func (c *LeaseCache) unsubscribe(e *entry, sub *subscription) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := e.subs[sub]; !ok {
		return
	}
	delete(e.subs, sub)
	e.activity = c.clock.Now()
}

// Reset ends the parking of a recipe that needs a person: it forgets its failures and rejections and starts an attempt now. An
// attempt that was under way when the recipe was parked began before the person acted, and what it finds does not answer what
// they did: it is ended, and the attempt that Reset makes follows it. Reset reports whether the recipe was parked. It is how
// the host acts on what a person did (IssuedCredentials.Reset).
func (c *LeaseCache) Reset(plugin string, id CredentialID) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entries[entryKey{plugin: plugin, id: id}]
	if e == nil || e.blocked == nil {
		return false
	}
	c.resetLocked(e)
	return true
}

// ResetAll is Reset for every plugin that has an entry of the recipe, and reports whether it was parked for any of them: a recipe that a rejection
// or a person's input parked for one plugin is parked for that plugin alone, and the host acts on what a person did for the recipe as a whole.
func (c *LeaseCache) ResetAll(id CredentialID) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	reset := false
	for key, e := range c.entries {
		if key.id == id && e.blocked != nil {
			c.resetLocked(e)
			reset = true
		}
	}
	return reset
}

// SignedIn is Reset for what a person's sign-in has just answered: the entries, for every plugin that reads them, of the recipes that ask the plugin's
// issuers for the candidate and that are parked because an issuer needs a person (ParkSignIn). An entry that is parked for anything else stays: a sign-in
// changes neither a refusal, nor a target's rejection, nor an input that is gone.
//
// What is made from such a recipe follows, up the chain: an entry whose last attempt failed because an input that is one of them needs a sign-in is
// reset too, and not left to its backoff. An attempt that is under way for any of them began before the sign-in was made: when it finds that a sign-in
// is needed, by its issuer or by an input, it is made again and does not park the entry or wait.
func (c *LeaseCache) SignedIn(plugin, candidate string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	answered := make(map[CredentialID]bool)
	for key, e := range c.entries {
		if e.recipe.Issuer.Plugin != plugin || e.recipe.Candidate != candidate {
			continue
		}
		switch {
		case e.parked == ParkSignIn:
			c.resetLocked(e)
		case e.blocked == nil && e.flight != nil:
			e.flight.beforeSignIn = true
		default:
			continue
		}
		answered[key.id] = true
	}
	// Each entry is reset once, as a reset forgets the failure that asked for it, and its attempt is marked once, so the passes end.
	for found := len(answered) > 0; found; {
		found = false
		for key, e := range c.entries {
			input, waits := e.awaitedInput()
			switch {
			case waits && answered[input]:
				c.resetLocked(e)
			case e.blocked == nil && e.flight != nil && !e.flight.beforeSignIn && e.recipe.readsAny(answered):
				e.flight.beforeSignIn = true
			default:
				continue
			}
			answered[key.id], found = true, true
		}
	}
}

// resetLocked is Reset for an entry that is parked, and what InputReplaced does for one that waits for its input.
func (c *LeaseCache) resetLocked(e *entry) {
	e.blocked, e.failed, e.failures, e.retryAt, e.rejectedAt = nil, nil, 0, time.Time{}, time.Time{}
	e.parked, e.input = ParkNone, ""
	c.noteLocked(e)
	now := c.clock.Now()
	e.activity = now
	if e.cur == nil && e.status != credential.StatusIssuing {
		c.publishLocked(e, credential.StatusIssuing)
	}
	if fl := e.flight; fl != nil {
		fl.stale = true
		if !e.keepsFlight(fl) {
			fl.cancel()
		}
	} else {
		c.startFlightLocked(e, e.nextKind(now))
	}
	c.wakeLocked(e)
}

// Forget ends the entries that match picks out (see Forget): match is called with the cache's lock held, once for each entry, with
// the plugin the entry is for, the ID of its recipe and the issuer that the recipe names, and must not call the cache. It says
// whether the entry is forgotten and why, which is what its lease is retired for.
func (c *LeaseCache) Forget(match func(plugin string, id CredentialID, issuer credential.IssuerRef) (RetireCause, bool)) {
	c.mu.Lock()
	c.forgets++
	var drop []*grant
	for _, e := range c.entries {
		if cause, forgotten := match(e.key.plugin, e.key.id, e.recipe.Issuer); forgotten {
			drop = append(drop, c.endEntryLocked(e, cause)...)
		}
	}
	c.retiring.Add(len(drop))
	c.mu.Unlock()
	c.retireCounted(drop)
}

// Withdraw ends the lease that the plugin has of the recipe because the plugin reads the recipe no more: the last binding of a connection
// of it to the recipe was cleared and no running connection holds it. It does what Forget does for the entry (the lease is retired, an
// attempt that is under way is ended, nothing is renewed or issued for it, and its subscribers are told that it is unbound), and a caller
// that waits for a lease of the entry is answered ErrUnavailable and not served another: it asked through what is gone. A caller that asks
// afterwards, through a reference that a new binding minted, makes the entry anew and the issuer is asked afresh. wanted is called with
// the cache's lock held, once the entry is found, and must not call the cache: an entry that it says is wanted (a binding was made since
// the caller looked) is left as it is. Withdraw reports whether it ended an entry.
func (c *LeaseCache) Withdraw(plugin string, id CredentialID, wanted func() bool) bool {
	c.mu.Lock()
	e := c.entries[entryKey{plugin: plugin, id: id}]
	if e == nil || wanted() {
		c.mu.Unlock()
		return false
	}
	e.withdrawn = true
	drop := c.endEntryLocked(e, CauseWithdrawn)
	c.retiring.Add(len(drop))
	c.mu.Unlock()
	c.retireCounted(drop)
	return true
}

// endEntryLocked takes the entry out of the cache and ends what it serves: an attempt that is under way is cancelled, but for the
// issue of a recipe that revokes, which lands (see Recipes that revoke), the lease is withdrawn, and the subscribers are told that
// the recipe is unbound. It returns the grants to retire, which are retired for the cause.
func (c *LeaseCache) endEntryLocked(e *entry, cause RetireCause) []*grant {
	c.removeLocked(e)
	if fl := e.flight; fl != nil && !e.keepsFlight(fl) {
		fl.cancel()
	}
	cur := e.cur
	e.cur = nil
	drop := c.endLocked(cur, cause)
	c.publishLocked(e, credential.StatusUnbound)
	clear(e.subs)
	return drop
}

// InputGone is told that the credential is being deleted or was: the recipes of every plugin that name it as one of their inputs cannot be
// issued without it, and nothing makes it again, because an id is not made twice. The entries of those recipes lose their lease, which is
// withdrawn as Forget withdraws it, and an attempt that is under way is ended (an issue of a recipe that revokes is left to land, and is
// retired as a lease that nobody wanted); their subscribers are told that the credential is unbound; and the entries are parked for it
// (ParkInputGone), so that the recipe is kept, and says what it waits for. An entry that was parked already is parked for this instead,
// whatever it was parked for: a sign-in that the issuer wanted or a refusal that it made cannot be put right once the credential that the
// recipe reads is gone, and what a person is told is which input is gone. A recipe that has no entry is not touched: its first attempt
// finds the input gone, and parks it then, and so does an entry that a lookup of the recipe that this call overtook makes (forgets, as
// Forget has it).
//
// It is told twice of a delete that revokes first: before the credential is deleted, so that the leases that were made with it are retired
// while the issuer can still sign in with it to revoke them, and when it is gone, which finds nothing more to end. A delete that did not
// happen is told by InputRestored.
func (c *LeaseCache) InputGone(id CredentialID) {
	c.mu.Lock()
	c.forgets++
	var drop []*grant
	for _, e := range c.entries {
		slot, named := e.recipe.input(id)
		if !named {
			continue
		}
		if fl := e.flight; fl != nil && !e.keepsFlight(fl) {
			fl.cancel()
		}
		cur := e.cur
		e.cur = nil
		drop = append(drop, c.endLocked(cur, CauseLoginDeleted)...)
		c.publishLocked(e, credential.StatusUnbound)
		clear(e.subs)
		e.parked, e.blocked, e.input = ParkNone, nil, slot
		c.blockLocked(e, ParkInputGone, &InputError{Slot: slot, Failure: InputGone})
		c.wakeLocked(e)
	}
	c.retiring.Add(len(drop))
	c.mu.Unlock()
	c.retireCounted(drop)
}

// InputRestored is told that the credential that InputGone was told of before it was deleted was not: the entries of the recipes that read
// it and that were parked for it (ParkInputGone) are made again as entries with nothing to wait for. They have no lease, their subscribers
// were told that the credential is unbound and are no more, and the first caller that asks for a lease makes the issuer be asked, as for
// any recipe that nothing has asked for. No attempt is made until then.
func (c *LeaseCache) InputRestored(id CredentialID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, e := range c.entries {
		if e.parked != ParkInputGone || !e.recipe.Reads(id) {
			continue
		}
		e.blocked, e.failed, e.failures, e.retryAt, e.rejectedAt = nil, nil, 0, time.Time{}, time.Time{}
		e.parked, e.input = ParkNone, ""
		c.noteLocked(e)
	}
}

// InputReplaced is told that the credential that recipes name as an input was replaced, so that what the issuer reads of it
// is other than it was. A recipe that is parked because the issuer refused what it was asked or what it made for good, which may have
// been what it read, is reset, as a person who found the cause would reset it. So is one whose last attempt failed because this input needs
// a sign-in, whether or not its lease has run out: it is attempted at once, and not when its backoff ends, which may be a minute off.
// Any other entry is left as it is: a lease that is served is not made again, and one whose attempts fail for another reason is
// attempted again at its own time.
func (c *LeaseCache) InputReplaced(id CredentialID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, e := range c.entries {
		if _, named := e.recipe.input(id); named && e.helpedByReplacement(id) {
			c.resetLocked(e)
		}
	}
}

// helpedByReplacement says whether a replacement of the credential of an input could end what the entry waits for: the issuer refused
// the recipe for good, or the last attempt failed because that credential needs a sign-in, which a replacement ends.
func (e *entry) helpedByReplacement(id CredentialID) bool {
	if e.parked == ParkRefused {
		return true
	}
	input, waits := e.awaitedInput()
	return waits && input == id
}

// awaitedInput is the credential that the entry's last attempt failed for, as it needs a sign-in, and false for an entry that did not fail so.
func (e *entry) awaitedInput() (CredentialID, bool) {
	var input *InputError
	if e.blocked != nil || !errors.As(e.failed, &input) || input.Failure != InputSignIn {
		return "", false
	}
	id, named := e.recipe.Inputs[input.Slot]
	return id, named
}

// Close ends the cache (see Close). It returns when no goroutine of the cache is left, and a call that finds the cache closed
// returns when the one that closed it has finished. A backend or an observer must not call it from a call that the cache is making.
func (c *LeaseCache) Close() {
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	c.CloseWithin(ended)
}

// CloseWithin ends the cache as Close does, except that the issue attempts of the recipes that revoke are not cancelled: they are given
// until the context ends to land, and what they made is retired as a lease that was not wanted, so that it is revoked.
func (c *LeaseCache) CloseWithin(ctx context.Context) {
	c.closing.Lock()
	defer c.closing.Unlock()
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	c.cancel()
	for _, e := range c.entries {
		c.removeLocked(e)
		e.cur = nil
		c.publishLocked(e, credential.StatusUnbound)
		clear(e.subs)
	}
	drop := make([]*grant, 0, len(c.grants))
	for _, g := range c.grants {
		if !g.ended {
			g.cause = CauseShutdown
		}
		g.ended = true
		c.stopLocked(g.expiring)
		g.expiring = nil
		drop = append(drop, g)
	}
	clear(c.grants)
	c.mu.Unlock()
	c.retireAll(drop)
	landed := make(chan struct{})
	go func() {
		c.keeping.Wait()
		close(landed)
	}()
	select {
	case <-landed:
	case <-ctx.Done():
	}
	c.keepCancel()
	c.join()
}

// join waits for every attempt, every timer function that is running, every retirement that a caller began and the goroutine that
// tells the observer. Nothing is started once the cache is closed.
func (c *LeaseCache) join() {
	c.flying.Wait()
	c.firing.Wait()
	c.retiring.Wait()
	c.telling.Wait()
}

// entryFor returns the entry of a recipe, which it makes from the recipe book's answer when there is none. It returns with the
// cache's lock held, and with none when it fails. The book is asked with no lock held, and a call of Forget can run meanwhile and
// find no entry to end, for the recipe that the book is saying may be the one that was deleted: the book is asked again then.
func (c *LeaseCache) entryFor(ctx context.Context, who Requester, id CredentialID) (*entry, error) {
	key := entryKey{plugin: who.Plugin, id: id}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, ErrUnavailable
	}
	if e := c.entries[key]; e != nil {
		return e, nil
	}
	forgets := c.forgets
	c.mu.Unlock()
	recipe, err := c.recipes.Recipe(ctx, who, id)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, failureOf(err)
	}
	if recipe.MaxTTL > 0 && recipe.MaxTTL < MinLeaseTTL {
		// No lease of a cap that is below the least that can be served is ever made.
		return nil, ErrNotConfigured
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, ErrUnavailable
	}
	if e := c.entries[key]; e != nil {
		return e, nil
	}
	if c.forgets != forgets {
		c.mu.Unlock()
		return c.entryFor(ctx, who, id)
	}
	return c.newEntryLocked(key, recipe), nil
}

// newEntryLocked makes the entry of a recipe, which has no lease and is ISSUING at a revision of its own.
func (c *LeaseCache) newEntryLocked(key entryKey, recipe Recipe) *entry {
	c.revision++
	e := &entry{
		protected: protected{}, key: key, recipe: recipe, limit: leaseLimit(recipe),
		status: credential.StatusIssuing, revision: c.revision, cur: nil, blocked: nil, parked: ParkNone, failed: nil, failures: 0, input: "",
		retryAt: time.Time{}, rejectedAt: time.Time{}, flight: nil, attempt: nil, epoch: 0, idle: nil,
		activity: c.clock.Now(), clones: 0, subs: make(map[*subscription]struct{}), changed: make(chan struct{}), removed: false, withdrawn: false,
	}
	c.entries[key] = e
	c.noteLocked(e)
	c.armIdleLocked(e, idleTimeout)
	return e
}

// leaseLimit is the cap of the leases of a recipe: what it asks for, DefaultLeaseTTL when it asks for nothing, and never more
// than MaxLeaseTTL.
func leaseLimit(recipe Recipe) time.Duration {
	if recipe.MaxTTL <= 0 {
		return DefaultLeaseTTL
	}
	return min(recipe.MaxTTL, MaxLeaseTTL)
}

// nextKind is what the next attempt for the entry does at now: it renews a lease that is still good and that the issuer said
// can be renewed, unless an attempt to renew has failed, and issues in every other case. A lease that has run out is not
// extended, whether or not the function of its expiry has run.
func (e *entry) nextKind(now time.Time) attemptKind {
	if g := e.cur; g != nil && g.renewable && e.failures == 0 && now.Before(g.expiry) {
		return renewAttempt
	}
	return issueAttempt
}

// publishLocked takes the next revision for an entry and tells its subscribers of it, in the order of the revisions: it is the
// only place that does, and the cache's lock is held across it. It returns the revision.
func (c *LeaseCache) publishLocked(e *entry, status credential.ReplacementStatus) uint64 {
	c.revision++
	e.revision, e.status = c.revision, status
	c.noteLocked(e)
	next := credential.Replacement{Revision: e.revision, Status: status}
	for sub := range e.subs {
		sub.notify(next)
	}
	return e.revision
}

// wakeLocked wakes the callers that wait for the entry to change.
func (c *LeaseCache) wakeLocked(e *entry) {
	close(e.changed)
	e.changed = make(chan struct{})
}

// afterLocked arms a timer whose function runs on the clock's goroutine with no lock held. It is counted until it has run or
// been stopped.
func (c *LeaseCache) afterLocked(d time.Duration, f func()) *armed {
	a := &armed{timer: nil, stopped: false}
	c.firing.Add(1)
	a.timer = c.clock.AfterFunc(max(d, 0), func() {
		defer c.firing.Done()
		f()
	})
	return a
}

// stopLocked stops a timer, and stops counting it when its function will not run. A timer that has run, or that is running, is
// counted by its own function.
func (c *LeaseCache) stopLocked(a *armed) {
	if a == nil || a.stopped {
		return
	}
	a.stopped = true
	if a.timer.Stop() {
		c.firing.Done()
	}
}

// scheduleLocked sets the timer of the next attempt of an entry to the instant at, in place of the one that was set.
func (c *LeaseCache) scheduleLocked(e *entry, at time.Time) {
	c.stopLocked(e.attempt)
	e.epoch++
	epoch := e.epoch
	e.attempt = c.afterLocked(at.Sub(c.clock.Now()), func() { c.attempt(e, epoch) })
}

// cancelAttemptLocked cancels the timer of the next attempt of an entry.
func (c *LeaseCache) cancelAttemptLocked(e *entry) {
	c.stopLocked(e.attempt)
	e.attempt = nil
	e.epoch++
}

// attempt is the function of the timer of the next attempt. A timer that was replaced since (its epoch is not the entry's) or
// whose entry is gone, parked, or attempting already, does nothing.
func (c *LeaseCache) attempt(e *entry, epoch uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || e.removed || e.epoch != epoch || e.blocked != nil || e.flight != nil {
		return
	}
	c.startFlightLocked(e, e.nextKind(c.clock.Now()))
}

// armIdleLocked arms the timer that finds out whether the entry is idle.
func (c *LeaseCache) armIdleLocked(e *entry, d time.Duration) {
	e.idle = c.afterLocked(d, func() { c.idleCheck(e) })
}

// idleCheck evicts the entry when nothing has used it for idleTimeout, and otherwise looks again when it could be. An entry
// that has a subscriber, a copy out, an attempt in progress or a person to wait for is not idle.
func (c *LeaseCache) idleCheck(e *entry) {
	c.mu.Lock()
	if c.closed || e.removed {
		c.mu.Unlock()
		return
	}
	wait := idleTimeout
	if e.blocked == nil && e.flight == nil && len(e.subs) == 0 && e.clones == 0 {
		wait = idleTimeout - c.clock.Now().Sub(e.activity)
		if wait <= 0 {
			c.removeLocked(e)
			c.noteLocked(e)
			cur := e.cur
			e.cur = nil
			drop := c.endLocked(cur, CauseIdle)
			c.mu.Unlock()
			c.retireAll(drop)
			return
		}
	}
	c.armIdleLocked(e, wait)
	c.mu.Unlock()
}

// removeLocked takes the entry out of the cache: its timers are stopped, and the callers that wait for it find that it is
// gone. The caller deals with its lease.
func (c *LeaseCache) removeLocked(e *entry) {
	e.removed = true
	delete(c.entries, e.key)
	c.cancelAttemptLocked(e)
	c.stopLocked(e.idle)
	e.idle = nil
	c.wakeLocked(e)
}

// endLocked ends the service of a grant: no copy of it is made any more, its timer stops and its material is wiped (the copies
// that were handed out are the callers'). It returns the grant when no copy of it is out, which is then to be retired, and
// nothing when one is, which retires it when the last is given back (it is unretired until then). The grant is retired for the cause.
// The caller has taken the grant out of the entry.
func (c *LeaseCache) endLocked(g *grant, cause RetireCause) []*grant {
	if g == nil {
		return nil
	}
	g.ended, g.cause = true, cause
	c.stopLocked(g.expiring)
	g.expiring = nil
	g.material.Wipe()
	g.material = nil
	if g.clones > 0 {
		c.unretired[g] = struct{}{}
		return nil
	}
	delete(c.grants, g.digest)
	return []*grant{g}
}

// endFlightLocked ends the attempt that is renewing a grant that has just ended, which is cancelled: what it returns is not
// wanted, and an issue follows when it lands.
func (c *LeaseCache) endFlightLocked(e *entry, g *grant) {
	if fl := e.flight; fl != nil && fl.of == g {
		fl.stale = true
		fl.cancel()
	}
}

// retireAll retires the grants, with no lock held.
func (c *LeaseCache) retireAll(grants []*grant) {
	for _, g := range grants {
		c.retire(g)
	}
}

// retireCounted retires grants that the caller counted in retiring, with the lock held, and stops counting them as they are done.
func (c *LeaseCache) retireCounted(grants []*grant) {
	for _, g := range grants {
		c.retire(g)
		c.retiring.Done()
	}
}

// retire tells the backend that a lease is retired, and wipes what is left of it. A backend that panics does not end the host,
// and the lease is wiped all the same. A lease that was waiting for its copies is no longer unretired once the backend has returned.
func (c *LeaseCache) retire(g *grant) {
	defer c.retired(g)
	defer func() {
		g.material.Wipe()
		clear(g.handle)
		clear(g.state)
		clear(g.revocation)
	}()
	defer func() { _ = recover() }()
	c.backend.Retire(RetireCall{
		protected: protected{}, Recipe: g.entry.recipe, Consumer: g.entry.key.plugin, Credential: g.entry.key.id, Operation: g.operation,
		Cause: g.cause, Handle: g.handle, Revision: g.revision, Expiry: g.expiry, RevocationHandle: g.revocation, Unrevocable: g.unrevocable,
	})
}

// retired says that the backend has been told of the grant, and wakes what waits for the retirements of leases that had copies out.
func (c *LeaseCache) retired(g *grant) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, waiting := c.unretired[g]; waiting {
		delete(c.unretired, g)
		c.retiredChangedLocked()
	}
}

// retiredChangedLocked wakes the callers of AwaitRetired.
func (c *LeaseCache) retiredChangedLocked() {
	close(c.retiredChanged)
	c.retiredChanged = make(chan struct{})
}

// AwaitRetired waits until the backend has been told of every lease of the recipes that match and that is neither served nor about to be:
// the leases that ended while copies of them were out, and the leases of the issues that are under way, which land after their entries
// ended and are retired as leases that nobody wanted (see Retirements that wait). It returns when there is none, which is at once for
// recipes whose leases have no copy out and no issue under way, or when ctx ends. match is called with the cache's lock held, and must
// not call the cache.
func (c *LeaseCache) AwaitRetired(ctx context.Context, match func(Recipe) bool) {
	for {
		c.mu.Lock()
		_, _, waiting := c.pendingLocked(match)
		changed := c.retiredChanged
		c.mu.Unlock()
		if !waiting {
			return
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return
		}
	}
}

// Pending says how many leases of the recipes that match are not retired yet, as AwaitRetired counts them, and the latest instant that one of
// them can be valid: the expiry that the cache holds of a lease that ended while a copy of it is out, and, for an issue that is under way,
// the cap that the issuer was given counted from now, since what it may make is not known yet. A lease that has ended by itself is not
// counted. It is what a caller that stopped waiting (AwaitRetired) leaves behind. match is called with the cache's lock held, and must not
// call the cache.
func (c *LeaseCache) Pending(match func(Recipe) bool) (int, time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	count, until, _ := c.pendingLocked(match)
	return count, until
}

// pendingLocked counts the leases of the recipes that match that are not retired yet, and says the latest instant that one of them can be
// valid, and whether there is any, which is whether a lease that has ended by itself is among them or not (AwaitRetired waits for it all the
// same: the backend is told of it).
func (c *LeaseCache) pendingLocked(match func(Recipe) bool) (int, time.Time, bool) {
	now := c.clock.Now()
	count, found := 0, false
	var until time.Time
	for g := range c.unretired {
		if !match(g.entry.recipe) {
			continue
		}
		found = true
		if g.expiry.After(now) {
			count++
			until = laterOf(until, g.expiry)
		}
	}
	for fl := range c.landing {
		if !match(fl.issue.Recipe) {
			continue
		}
		found = true
		count++
		until = laterOf(until, now.Add(fl.issue.MaxTTL))
	}
	return count, until, found
}

// laterOf is the later of two instants.
func laterOf(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// landed says that an issue of a recipe that revokes has landed, and that what it made was retired if it was not wanted: AwaitRetired does
// not wait for it any more.
func (c *LeaseCache) landed(fl *flight) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.landing, fl)
	c.retiredChangedLocked()
}

// Abandon gives up the retirements of the leases of the plugin's issuers that are waiting for their copies: the plugin is gone, with its
// records, and nobody is left to revoke them. What the cache holds of such a lease (its handle and private state) is wiped now, and a copy
// that is given back afterwards counts for nothing, so that a plugin installed under the same ID is never told of a lease that the first
// one made. A retirement whose last copy was given back already, and whose backend call is under way, cannot be taken back: Abandon says
// the operation of each (the operation of the issue that made the lease, as RetireCall has it), so that the caller can refuse the call when
// it comes.
func (c *LeaseCache) Abandon(issuerPlugin string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var underWay []string
	abandoned := false
	for g := range c.unretired {
		switch {
		case g.entry.recipe.Issuer.Plugin != issuerPlugin:
		case c.grants[g.digest] != g:
			underWay = append(underWay, g.operation)
		default:
			delete(c.unretired, g)
			delete(c.grants, g.digest)
			clear(g.handle)
			clear(g.state)
			clear(g.revocation)
			abandoned = true
		}
	}
	if abandoned {
		c.retiredChangedLocked()
	}
	return underWay
}

// blockLocked parks the entry for the reason: it needs a person, nothing is attempted until Reset, and its subscribers are told when it
// has no lease to serve (one that is served is withdrawn when it expires, and they are told then). Lease answers what the entry was parked
// with, which is that the issuer needs a person for every reason but the credential of an input being gone. An entry that is parked
// already keeps the reason that it was parked for, and the answer, unless the caller clears them first (InputGone does).
func (c *LeaseCache) blockLocked(e *entry, why ParkReason, answer error) {
	if e.blocked == nil {
		e.parked, e.blocked = why, answer
	}
	e.failed = e.blocked
	c.cancelAttemptLocked(e)
	if e.cur == nil {
		c.publishLocked(e, credential.StatusNeedsInteraction)
	}
	c.noteLocked(e)
}

// startFlightLocked starts an attempt for the entry, which has none. A renewal names the lease it extends, and carries copies of
// its handle and its state that it wipes when the call returns.
func (c *LeaseCache) startFlightLocked(e *entry, kind attemptKind) {
	parent, keeps := c.ctx, kind == issueAttempt && e.recipe.revokes()
	if keeps {
		parent = c.keep
	}
	ctx, cancel := context.WithCancel(parent)
	operation := newOperation()
	fl := &flight{
		protected: protected{}, kind: kind,
		issue: IssueCall{
			protected: protected{}, Recipe: e.recipe, Consumer: e.key.plugin, Credential: e.key.id, Operation: operation, MaxTTL: e.limit,
			Handle: nil,
		},
		renew: RenewCall{
			protected: protected{}, Recipe: e.recipe, Consumer: e.key.plugin, Credential: e.key.id, Operation: operation, IssueOperation: "", MaxTTL: e.limit,
			Handle: nil, Revision: 0, State: nil,
		},
		of: nil, cancel: cancel, deadline: nil, stale: false, handle: nil,
	}
	if g := e.cur; kind == renewAttempt && g != nil {
		fl.of = g
		fl.renew.Handle, fl.renew.Revision, fl.renew.State = bytes.Clone(g.handle), g.revision, bytes.Clone(g.state)
		fl.renew.IssueOperation = g.operation
	} else {
		fl.handle = newLeaseHandle()
		fl.issue.Handle = bytes.Clone(fl.handle)
	}
	c.cancelAttemptLocked(e)
	e.flight = fl
	fl.deadline = c.afterLocked(attemptTimeout, cancel)
	c.flying.Add(1)
	if keeps {
		c.keeping.Add(1)
		c.landing[fl] = struct{}{}
	}
	go func() {
		if keeps {
			defer c.keeping.Done()
			defer c.landed(fl)
		}
		c.fly(ctx, e, fl)
	}()
}

// fly is an attempt: it calls the backend, checks what it returned, and lands the result.
func (c *LeaseCache) fly(ctx context.Context, e *entry, fl *flight) {
	defer c.flying.Done()
	issued, err := c.call(ctx, fl)
	now := c.clock.Now()
	var drop []*grant
	if err == nil && !admit(&issued, e, now) {
		err = errRefused
	}
	if err != nil && (len(issued.Material) > 0 || len(issued.State) > 0 || len(issued.RevocationHandle) > 0) {
		drop = append(drop, discarded(e, fl, issued)...)
	}
	c.mu.Lock()
	drop = append(drop, c.landLocked(e, fl, issued, err, now)...)
	c.mu.Unlock()
	clear(fl.handle) // What no lease took.
	c.retireAll(drop)
}

// call makes the call of an attempt to the backend. A backend that panics fails the attempt, whatever it was doing.
func (c *LeaseCache) call(ctx context.Context, fl *flight) (Issued, error) {
	var issued Issued
	err := errBackendPanic // what is left of an attempt that panicked
	func() {
		defer func() { _ = recover() }()
		issued, err = c.callBackend(ctx, fl)
	}()
	return issued, err
}

// callBackend is the backend call of an attempt, which wipes the copies of what the call was given once it returns or panics.
func (c *LeaseCache) callBackend(ctx context.Context, fl *flight) (Issued, error) {
	if fl.kind == renewAttempt {
		defer clear(fl.renew.Handle)
		defer clear(fl.renew.State)
		return c.backend.Renew(ctx, fl.renew)
	}
	defer clear(fl.issue.Handle)
	return c.backend.Issue(ctx, fl.issue)
}

// admit says whether a lease that the backend returned may be served (see What a lease is), by the life it has left at now.
func admit(issued *Issued, e *entry, now time.Time) bool {
	at, finite := issued.Expiry.ExpiresAt()
	if !finite || issued.Type != e.recipe.Type || len(issued.Material) == 0 {
		return false
	}
	life := at.Sub(now)
	return life >= minLeaseLife && life <= e.limit
}

// discarded is what is to be retired of a lease that was made and will not be served: the lease that an issue made, at once, under
// the handle that the issue was given. The result of a renewal is the lease that the entry serves or served, which is retired
// where that ends: it is wiped, and nothing is retired for it.
func discarded(e *entry, fl *flight, issued Issued) []*grant {
	if fl.kind == renewAttempt {
		issued.Material.Wipe()
		clear(issued.State)
		clear(issued.RevocationHandle)
		return nil
	}
	at, _ := issued.Expiry.ExpiresAt()
	handle := fl.handle
	fl.handle = nil
	return []*grant{{
		protected: protected{}, entry: e, handle: handle, digest: [sha256.Size]byte{}, revision: 0, material: issued.Material,
		state: issued.State, expiry: at, audience: nil, revocation: issued.RevocationHandle, unrevocable: issued.Unrevocable, renewable: false,
		expiring: nil, clones: 0, ended: true, operation: fl.issue.Operation, cause: CauseDiscarded,
	}}
}

// unwanted is what is to be retired of a lease that landed and is not wanted: it, unless the attempt failed.
func unwanted(e *entry, fl *flight, issued Issued, err error) []*grant {
	if err != nil {
		return nil
	}
	return discarded(e, fl, issued)
}

// landLocked is what becomes of the result of an attempt, with the cache's lock held. It returns the grants to retire.
func (c *LeaseCache) landLocked(e *entry, fl *flight, issued Issued, err error, now time.Time) []*grant {
	e.flight = nil
	c.stopLocked(fl.deadline)
	fl.cancel()
	switch {
	case c.closed || e.removed:
		return unwanted(e, fl, issued, err)
	case e.blocked != nil:
		c.wakeLocked(e)
		return unwanted(e, fl, issued, err)
	case fl.stale:
		c.startFlightLocked(e, issueAttempt)
		return unwanted(e, fl, issued, err)
	case fl.beforeSignIn && err != nil && needsSignIn(failureOf(err)):
		c.startFlightLocked(e, e.nextKind(c.clock.Now()))
		return nil
	case err != nil:
		c.failLocked(e, err, c.clock.Now())
		return nil
	default:
		landed := c.clock.Now()
		if at, _ := issued.Expiry.ExpiresAt(); !landed.Before(at) {
			// It was admitted, and its life ended while the attempt waited for the lock: it is not served, and not published as
			// active, and it fails as any lease that is refused does, with its backoff counted from now.
			c.failLocked(e, errRefused, landed)
			return unwanted(e, fl, issued, nil)
		}
		return c.installLocked(e, fl, issued, now)
	}
}

// failLocked is what comes of a failed attempt (see Failures).
func (c *LeaseCache) failLocked(e *entry, err error, now time.Time) {
	e.failed, e.input = failureOf(err), ""
	e.failures++
	var input *InputError
	if errors.As(e.failed, &input) {
		e.input = input.Slot
	}
	switch why := parkReason(e.failed); why {
	case ParkNone:
		e.retryAt = now.Add(c.backoff(e.failures))
		c.scheduleLocked(e, e.retryAt)
	case ParkInputGone:
		c.blockLocked(e, why, e.failed)
	case ParkSignIn, ParkRefused, ParkRejected:
		c.blockLocked(e, why, ErrSignInRequired)
	}
	c.wakeLocked(e)
	c.noteLocked(e)
}

// parkReason is what a failed attempt parks its entry for, from the fixed answer that stands for its failure (failureOf), and ParkNone for a failure
// that may end of itself.
func parkReason(failed error) ParkReason {
	var input *InputError
	switch {
	case errors.As(failed, &input):
		if input.Failure == InputGone {
			return ParkInputGone
		}
		return ParkNone
	case errors.Is(failed, ErrSignInRequired):
		return ParkSignIn
	case errors.Is(failed, ErrPermanent):
		return ParkRefused
	}
	return ParkNone
}

// needsSignIn says that a failed attempt ended because a person has to sign in: for the recipe's issuer, or for one of its inputs.
func needsSignIn(failed error) bool {
	var input *InputError
	if errors.As(failed, &input) {
		return input.Failure == InputSignIn
	}
	return errors.Is(failed, ErrSignInRequired)
}

// failureOf is the fixed answer that stands for an error of a backend or of the recipe book: nothing of the error is kept but the
// input that failed, which is the issuer's declaration.
func failureOf(err error) error {
	var input *InputError
	switch {
	case errors.As(err, &input):
		return &InputError{Slot: input.Slot, Failure: input.Failure}
	case errors.Is(err, ErrSignInRequired):
		return ErrSignInRequired
	case errors.Is(err, ErrPermanent):
		return ErrPermanent
	case errors.Is(err, ErrAccessRequired):
		return ErrAccessRequired
	case errors.Is(err, ErrNotConfigured):
		return ErrNotConfigured
	default:
		return ErrUnavailable
	}
}

// installLocked makes a lease that was admitted the entry's current one, and returns the grants it replaced, which are to be
// retired. A renewal changes the grant it extends in place. Anything else makes a new grant with a handle of its own, and ends
// the one that was current.
func (c *LeaseCache) installLocked(e *entry, fl *flight, issued Issued, now time.Time) []*grant {
	at, _ := issued.Expiry.ExpiresAt()
	var drop []*grant
	g := fl.of
	if fl.kind == renewAttempt && g != nil {
		g.material.Wipe()
		clear(g.state)
		clear(g.revocation)
		g.material, g.state, g.expiry, g.renewable, g.audience = issued.Material, issued.State, at, issued.Renewable, issued.Audience
		g.revocation, g.unrevocable = issued.RevocationHandle, issued.Unrevocable
	} else {
		old := e.cur
		e.cur = nil
		drop = c.endLocked(old, CauseReplaced)
		handle := fl.handle
		fl.handle = nil
		g = &grant{
			protected: protected{}, entry: e, handle: handle, digest: sha256.Sum256(handle), revision: 0, material: issued.Material,
			state: issued.State, expiry: at, audience: issued.Audience, revocation: issued.RevocationHandle, unrevocable: issued.Unrevocable,
			renewable: issued.Renewable, expiring: nil, clones: 0, ended: false, operation: fl.issue.Operation, cause: "",
		}
		c.grants[g.digest] = g
		e.cur = g
	}
	g.revision = c.publishLocked(e, credential.StatusActive)
	e.failed, e.failures, e.retryAt, e.input = nil, 0, time.Time{}, ""
	c.stopLocked(g.expiring)
	g.expiring = c.afterLocked(at.Sub(c.clock.Now()), func() { c.expire(e, g, at) })
	c.scheduleLocked(e, now.Add(c.renewDelay(at.Sub(now), issued.RenewAfter, now)))
	c.wakeLocked(e)
	return drop
}

// expire is the function of the timer of a grant's expiry: the lease is not served any more, EXPIRED is published (NEEDS_INTERACTION
// when the entry is parked: what it waits for is a person), and a renewal that is under way is ended. A timer for an expiry that
// the grant does not have any more (it was renewed), or for a grant that is not current, does nothing.
func (c *LeaseCache) expire(e *entry, g *grant, at time.Time) {
	c.mu.Lock()
	if c.closed || e.removed || e.cur != g || !g.expiry.Equal(at) {
		c.mu.Unlock()
		return
	}
	e.cur = nil
	c.endFlightLocked(e, g)
	drop := c.endLocked(g, CauseExpired)
	status := credential.StatusExpired
	if e.blocked != nil {
		status = credential.StatusNeedsInteraction
	}
	c.publishLocked(e, status)
	c.wakeLocked(e)
	c.mu.Unlock()
	c.retireAll(drop)
}

// renewDelay is how long after a lease with this life was received its renewal starts: a random point between renewFrom and
// renewTo of its life, or the issuer's hint when that is earlier and not before renewFrom.
func (c *LeaseCache) renewDelay(life time.Duration, hint time.Time, now time.Time) time.Duration {
	earliest := time.Duration(float64(life) * renewFrom)
	delay := earliest + time.Duration(float64(life)*(renewTo-renewFrom)*c.jitter())
	if !hint.IsZero() {
		delay = min(delay, max(hint.Sub(now), earliest))
	}
	return delay
}

// backoff is how long to wait after this many attempts have failed in a row: backoffBase, grown by backoffFactor for each failure
// after the first until it reaches backoffMax, then changed by a random factor between backoffLow and backoffHigh, and never
// beyond backoffMax.
func (c *LeaseCache) backoff(failures int) time.Duration {
	wait := backoffBase
	for range failures - 1 {
		if wait >= backoffMax {
			break
		}
		wait *= backoffFactor
	}
	wait = time.Duration(float64(min(wait, backoffMax)) * (backoffLow + (backoffHigh-backoffLow)*c.jitter()))
	return min(wait, backoffMax)
}

// newLeaseHandle is the handle of a new lease: random, and not a reference.
func newLeaseHandle() []byte {
	handle := make([]byte, leaseHandleBytes)
	_, _ = rand.Read(handle) // Read never returns an error and always fills the slice.
	return handle
}

// newOperation is an operation ID that no other attempt has had.
func newOperation() string {
	var raw [operationBytes]byte
	_, _ = rand.Read(raw[:]) // Read never returns an error and always fills the slice.
	return hex.EncodeToString(raw[:])
}

// unitRandom is a uniformly random number in [0, 1).
func unitRandom() float64 {
	var raw [wordBits / 8]byte
	_, _ = rand.Read(raw[:]) // Read never returns an error and always fills the slice.
	return float64(binary.BigEndian.Uint64(raw[:])>>(wordBits-mantissaBits)) / (1 << mantissaBits)
}
