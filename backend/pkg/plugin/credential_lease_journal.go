package plugin

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/keycustody"
)

// The lease journal. A credential that an issuer makes, and that only a revocation ends (the issuer declares explicit revocation), is a
// duty of the host from the moment the issuer has made it: the host owes the service a revocation once it stops using the lease, and it
// must still owe it after a crash, an issuer that is stopped, a store that is locked or a restart. So the host writes every such lease
// down, before it serves it, with the handle that the issuer stated with it to revoke it by (credential.revocation-handle.v1), and works
// from that record afterwards. A lease that came back with nothing to revoke it by (the issuer stated that nothing ends it before it
// expires, or stated nothing) is not a duty and is not written down as one: it is recorded as one that the issuer cannot end. The host
// never writes down what renews a lease, the issuer's private state: it may hold the credential itself, and the host holds it in memory,
// for the renewal and nothing else.
//
// The record. A lease is one record of kind credentialstore.KindCredential, owned by credentialstore.HostOwner, as the recipes and the
// credentials that were entered are, and not a kind of its own: the store's kinds are closed, and a record of another kind damages the
// whole file for a host that does not know it. A host that does not know this layout lists it as unreadable, which its user can delete.
//
//	id        "lease-" and the operation ID of the issue that made the lease (a recipe's ID is "issue-" and a credential that was
//	          entered has 26 capitals and digits, so that the ID alone tells them apart, with no read of the store)
//	Meta      eighteen entries, all text, sealed at rest with the secret and not secret in memory, which is why none of what the issuer
//	          gave is in it: only IDs, fixed words and times
//	  format         "5": the layout of the record
//	  source         "lease"
//	  state          serving, owed, revoked, unknown, failed or not-needed (leaseState)
//	  cause          why the lease ended (credentialhost.RetireCause, or "restart"), and empty while it is served
//	  reason         why it stands where it does (leaseReason), and empty when nothing is to be said
//	  issuer_plugin  the plugin whose issuer made the lease, and issuer the issuer within it
//	  consumer       the plugin that the lease was served to, and recipe the ID of the recipe that it is the lease of
//	  type           the type of the credential that the lease is
//	  label          the person's name for the recipe, 1 to 256 bytes, which the record keeps for when the recipe is gone
//	  created        when the host wrote the lease down; ended when the host stopped using it; not_after the last instant that the lease
//	                 can still be alive at the service, as far as the host knows (the host's cap on a lease, and what the issuer said,
//	                 and a margin); last and next the last try to revoke it and the next; settled when the record reached an end.
//	                 RFC 3339 with nanoseconds, in UTC, and empty when unset
//	  attempts       how many times the host asked the issuer to revoke it
//	secret    sealed with the record, and the only place that holds what the issuer gave: the layout byte, 2, then
//	            u8 handle length, 16 | handle | u64 revision | u16 revocation handle length, 1 to 512 | revocation handle |
//	            u8 count of inputs | for each, in the order of the names: u8 name length | name | u8 ID length | ID
//	          The handle is the host's own and an address at the issuer, never an authority by itself. The revocation handle is what the
//	          issuer stated with the lease, which a revocation names the lease by and a renewal replaces: it is secret everywhere, held
//	          here only, and never in a log, an error, an event or the meta. The inputs are the credentials that the issuer signs in
//	          with to revoke, by the name of its input: IDs, not material. The material of the lease is never kept, and neither is the
//	          issuer's private state, which renews the lease and may hold the credential itself. Layout 1 held that state: this host reads
//	          no entry in it, and abandons one that it finds, which erases its secret.
//
// States.
//
//	serving      written before the lease is served: the host owes a revocation once it stops using it
//	owed         the host stopped using it (cause) and has not yet had the issuer confirm that it is ended
//	revoked      the issuer confirmed it
//	unknown      the host cannot say: the issuer cannot end this kind of lease, or this one (it stated it unrevocable), or gave nothing to
//	             revoke it by, or its plugin no longer agrees to name a lease by a revocation handle, or an attempt to make the lease ended
//	             in a way that may have made one
//	failed       the host stopped trying: the issuer was removed, the login that revokes was deleted, the issuer refused for good, or the
//	             lease ended of itself before it could be revoked
//	not-needed   the lease reached its expiry
//
// An entry that is serving or owed is live, holds a secret and counts against the cap (journalLiveCap). The other three are settled:
// they are rewritten with no secret at all, and kept as a history that a person can read after the recipe is gone, for a day and at most
// journalHistoryCap of them, the oldest first. A settled entry is never changed again, but for one that was written down, while its lease
// is served, as one that the issuer cannot end because it stated nothing to revoke it by: a renewal that states a handle makes it live
// again (takeBack), as the statement of a renewal replaces the earlier one.
//
// How it is written. Every change of the journal is one Put or Delete of the store, which is whole or not done, so that a crash leaves
// an entry as it was or as it is to be, and never half of either. Every change that reads a record to write it back takes the gate of
// the writes first, as every writer of the host's records does (CredentialRecords.enterWrites), so that the erase of an uninstall and
// the reset of the store cannot run in between. None of it prompts: a custody that would have is a custody that is locked.
//
// What erases it. The uninstall of an issuer's plugin settles the entries that name it, live ones into failed with no secret, in the
// same erase that removes its recipes (eraseIssuedBy), so that a plugin installed under its ID later is never handed what its
// predecessor's issuer gave. The reset of the store erases them with everything else.

const (
	// journalFormat is the layout of the meta of a lease record, and journalSource the value of its source entry.
	journalFormat = "5"
	journalSource = "lease"
	// journalIDPrefix begins the ID of every lease record.
	journalIDPrefix = "lease-"
	// journalSecretLayout is the first byte of the secret of a lease record. Layout 1 held the issuer's private state, which no record of a
	// lease may hold: this host reads no entry in it.
	journalSecretLayout byte = 2
	// The keys of the meta of a lease record, beside the ones that a recipe has too (storedMetaFormat, issuedMetaSource,
	// storedMetaType, storedMetaLabel, storedMetaCreated, issuedMetaIssuerPlugin, issuedMetaIssuer): no others.
	journalMetaState    = "state"
	journalMetaCause    = "cause"
	journalMetaReason   = "reason"
	journalMetaConsumer = "consumer"
	journalMetaRecipe   = "recipe"
	journalMetaEnded    = "ended"
	journalMetaNotAfter = "not_after"
	journalMetaAttempts = "attempts"
	journalMetaLast     = "last"
	journalMetaNext     = "next"
	journalMetaSettled  = "settled"
	journalMetaEntries  = 18
	// journalLiveCap is the most live entries that the journal holds: a lease that would make more is refused rather than served with
	// nothing to revoke it by. journalHistoryCap is the most settled entries that it keeps, and journalHistoryAge how long it keeps one.
	journalLiveCap    = 128
	journalHistoryCap = 32
	journalHistoryAge = 24 * time.Hour
	// maxJournalHandleBytes is the most that a revocation handle has (credentialwire.MaxRevocationHandleBytes), and maxJournalAttempts
	// the most attempts that a record is read with.
	maxJournalHandleBytes = 512
	maxJournalAttempts    = 1 << 20
	// journalRevisionBytes is the size of a revision in the secret, and journalHandleLenBytes the size of the length of the revocation
	// handle.
	journalRevisionBytes  = 8
	journalHandleLenBytes = 2
	// causeRestart is why a lease is owed that the host found written down as served when it started: the host did not end cleanly, so
	// it does not know whether the lease was still in use, and revokes it.
	causeRestart credentialhost.RetireCause = "restart"
)

var (
	// errLeaseJournalFull refuses a lease to be written down: the journal holds as many live leases as it may, or the store as many
	// records as it can. The lease is not served.
	errLeaseJournalFull = errors.New("plugin: the lease journal holds as many leases as it can")
	// errLeaseNotJournaled is the answer for an operation that no record names.
	errLeaseNotJournaled = errors.New("plugin: no lease is written down for that operation")
	// errLeaseSettled refuses a change of an entry that reached an end.
	errLeaseSettled = errors.New("plugin: the lease journal entry is settled")
	// errLeaseEntryInvalid refuses to write an entry that no record of the journal could be.
	errLeaseEntryInvalid = errors.New("plugin: the lease journal entry is not valid")
	// errLeaseUnchanged is what a change answers when there is nothing to write: the entry stays as it is.
	errLeaseUnchanged = errors.New("plugin: the lease journal entry needs no change")
)

// leaseState is where a lease stands in the journal, as a fixed word.
type leaseState string

const (
	leaseServing   leaseState = "serving"
	leaseOwed      leaseState = "owed"
	leaseRevoked   leaseState = "revoked"
	leaseUnknown   leaseState = "unknown"
	leaseFailed    leaseState = "failed"
	leaseNotNeeded leaseState = "not-needed"
)

// valid says whether the state is one of the six.
func (s leaseState) valid() bool {
	switch s {
	case leaseServing, leaseOwed, leaseRevoked, leaseUnknown, leaseFailed, leaseNotNeeded:
		return true
	}
	return false
}

// live says whether the entry is one that the host still owes a revocation for.
func (s leaseState) live() bool { return s == leaseServing || s == leaseOwed }

// leaseReason is why an entry stands where it does, as a fixed word. Nothing of what an issuer said is in one.
type leaseReason string

const (
	reasonNone leaseReason = ""
	// Why a revocation is still owed, and was not confirmed by the last attempt.
	reasonUnreachable      leaseReason = "unreachable"
	reasonPluginNotRunning leaseReason = "plugin-not-running"
	reasonSignIn           leaseReason = "sign-in"
	reasonAccess           leaseReason = "access"
	reasonNotNow           leaseReason = "not-now"
	reasonStoreLocked      leaseReason = "store-locked"
	// Why the host cannot say whether the lease is ended.
	reasonIssuerCannot   leaseReason = "issuer-cannot"
	reasonNoState        leaseReason = "no-state"
	reasonAttemptUnknown leaseReason = "attempt-unknown"
	// Why the host stopped trying.
	reasonIssuerRemoved leaseReason = "issuer-removed"
	reasonLoginDeleted  leaseReason = "login-deleted"
	reasonRefused       leaseReason = "refused"
	reasonExpiredFirst  leaseReason = "expired-first"
	// reasonUnreadable: what the entry held to revoke the lease by cannot be read by this host, so that nothing can be tried.
	reasonUnreadable leaseReason = "unreadable"
)

// allowedFor says whether the reason can be the reason of an entry in the state.
func (r leaseReason) allowedFor(state leaseState) bool {
	switch state {
	case leaseServing, leaseRevoked, leaseNotNeeded:
		return r == reasonNone
	case leaseOwed:
		return r == reasonNone || slices.Contains([]leaseReason{
			reasonUnreachable, reasonPluginNotRunning, reasonSignIn, reasonAccess, reasonNotNow, reasonStoreLocked,
		}, r)
	case leaseUnknown:
		return slices.Contains([]leaseReason{reasonIssuerCannot, reasonNoState, reasonAttemptUnknown}, r)
	case leaseFailed:
		return slices.Contains([]leaseReason{
			reasonIssuerRemoved, reasonLoginDeleted, reasonRefused, reasonExpiredFirst, reasonUnreadable,
		}, r)
	}
	return false
}

// validJournalCause says whether the cause is one that an entry has: one that the lease cache gives, or the restart.
func validJournalCause(cause credentialhost.RetireCause) bool {
	return slices.Contains([]credentialhost.RetireCause{
		credentialhost.CauseExpired, credentialhost.CauseReplaced, credentialhost.CauseRejected, credentialhost.CauseWithdrawn,
		credentialhost.CauseRecipeDeleted, credentialhost.CauseConsumerRemoved, credentialhost.CauseIssuerRemoved,
		credentialhost.CauseStoreReset, credentialhost.CauseLoginDeleted, credentialhost.CauseIdle, credentialhost.CauseShutdown,
		credentialhost.CauseDiscarded, causeRestart,
	}, cause)
}

// journalSecret is what only the sealed part of a record holds: what the issuer needs to find the lease, which is secret wherever it is.
// Its bytes are copies, which wipe wipes.
type journalSecret struct {
	protectedValue
	// handle is the host's own handle of the lease, revision the revision that the lease was last served at (1 until it is retired,
	// which is the least that the SDK admits), and revocation the revocation handle that the issuer stated with the lease, which a
	// renewal replaces and which a revocation names the lease by. inputs are the credentials that the issuer signs in with to revoke the
	// lease, by the name of its input.
	handle     []byte
	revision   uint64
	revocation []byte
	inputs     map[string]credentialhost.CredentialID
}

// wipe overwrites the bytes that the secret holds.
func (s *journalSecret) wipe() {
	if s == nil {
		return
	}
	clear(s.handle)
	clear(s.revocation)
}

// valid says whether the secret is one that the journal writes.
func (s *journalSecret) valid() bool {
	if s == nil || len(s.handle) != storedHandleBytes || s.revision == 0 || len(s.revocation) == 0 || len(s.revocation) > maxJournalHandleBytes ||
		len(s.inputs) > maxIssuerInputs {
		return false
	}
	for name, id := range s.inputs {
		if !validIssuedText(name) || !validInputID(string(id)) {
			return false
		}
	}
	return true
}

// journalEntry is one lease of the journal. The secret of a live entry is held while it is read whole and is nil for one that was listed
// (a list reads no secret) and for one that is settled.
type journalEntry struct {
	protectedValue
	// operation is the operation ID of the issue that made the lease, which names its record.
	operation string
	state     leaseState
	cause     credentialhost.RetireCause
	reason    leaseReason
	// issuerPlugin and issuer say who made the lease, consumer whom it was served to, recipe which recipe it is the lease of, typeID the
	// type of the credential that it is, and label the person's name for the recipe at the time.
	issuerPlugin string
	issuer       string
	consumer     string
	recipe       credentialhost.CredentialID
	typeID       string
	label        string
	// created, ended, notAfter, last, next and settled are the instants of the meta, and the zero time when unset.
	created, ended, notAfter, last, next, settled time.Time
	attempts                                      int
	secret                                        *journalSecret
}

// wipe overwrites what the entry holds of the issuer's.
func (e *journalEntry) wipe() { e.secret.wipe() }

// journalID is the ID of the record of the lease that the issue of the operation made.
func journalID(operation string) string { return journalIDPrefix + operation }

// validJournalOperation says whether the text can be the operation ID of an entry: it makes a valid ID of the store with the prefix.
func validJournalOperation(operation string) bool {
	return operation != "" && len(journalIDPrefix)+len(operation) <= credentialstore.MaxIDBytes && indexOwnerValid(operation)
}

// journalOperationOf is the operation that the ID of a record names, and whether the ID is one of a lease record.
func journalOperationOf(id string) (string, bool) {
	operation, found := strings.CutPrefix(id, journalIDPrefix)
	return operation, found && validJournalOperation(operation)
}

// metaValid says whether what the meta of an entry says is what the journal writes: the fields that every entry has, and the ones that
// its state has. A record that is listed is held to no more, because a list reads no secret and no ID of the record's name.
func (e *journalEntry) metaValid() bool {
	if !e.state.valid() || !e.reason.allowedFor(e.state) || (e.cause != "" && !validJournalCause(e.cause)) || !e.namesValid() ||
		e.created.IsZero() || e.notAfter.IsZero() || e.attempts < 0 || e.attempts > maxJournalAttempts {
		return false
	}
	if !e.state.live() {
		return !e.settled.IsZero() && e.next.IsZero() && (e.cause == "" || !e.ended.IsZero())
	}
	if !e.settled.IsZero() {
		return false
	}
	if e.state == leaseServing {
		// A lease that is served has not ended, nothing was tried and nothing is planned.
		return e.cause == "" && e.ended.IsZero() && e.attempts == 0 && e.last.IsZero() && e.next.IsZero()
	}
	return e.cause != "" && !e.ended.IsZero()
}

// namesValid says whether the IDs and the words of the entry are of the shapes that the host makes them in.
func (e *journalEntry) namesValid() bool {
	return indexOwnerValid(e.issuerPlugin) && validIssuedText(e.issuer) && indexOwnerValid(e.consumer) && validInputID(string(e.recipe)) &&
		e.typeID != "" && len(e.typeID) <= maxStoredTypeBytes && validCredentialLabel(e.label)
}

// valid says whether the entry is one that the journal writes: a record that names an operation and, for a live entry, holds what the
// issuer gave, and for a settled one holds nothing.
func (e *journalEntry) valid() bool {
	if !validJournalOperation(e.operation) || !e.metaValid() {
		return false
	}
	if e.state.live() {
		return e.secret.valid()
	}
	return e.secret == nil
}

// settle makes the entry one that reached an end, with the reason, at the instant: nothing is to be tried again, and the secret goes
// when the entry is written.
func (e *journalEntry) settle(state leaseState, reason leaseReason, at time.Time) {
	e.state, e.reason, e.settled, e.next = state, reason, at.UTC(), time.Time{}
}

// encodeJournalMeta is the meta of the record of the entry.
func encodeJournalMeta(e *journalEntry) map[string]string {
	return map[string]string{
		storedMetaFormat:       journalFormat,
		issuedMetaSource:       journalSource,
		journalMetaState:       string(e.state),
		journalMetaCause:       string(e.cause),
		journalMetaReason:      string(e.reason),
		issuedMetaIssuerPlugin: e.issuerPlugin,
		issuedMetaIssuer:       e.issuer,
		journalMetaConsumer:    e.consumer,
		journalMetaRecipe:      string(e.recipe),
		storedMetaType:         e.typeID,
		storedMetaLabel:        e.label,
		storedMetaCreated:      journalTime(e.created),
		journalMetaEnded:       journalTime(e.ended),
		journalMetaNotAfter:    journalTime(e.notAfter),
		journalMetaAttempts:    strconv.Itoa(e.attempts),
		journalMetaLast:        journalTime(e.last),
		journalMetaNext:        journalTime(e.next),
		journalMetaSettled:     journalTime(e.settled),
	}
}

// journalTime is an instant as the meta says it: RFC 3339 with nanoseconds, in UTC, and nothing for the zero time.
func journalTime(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.UTC().Format(time.RFC3339Nano)
}

// parseJournalTime reads an instant of the meta, which is as journalTime writes it and nothing else.
func parseJournalTime(text string) (time.Time, bool) {
	if text == "" {
		return time.Time{}, true
	}
	at, err := time.Parse(time.RFC3339Nano, text)
	return at.UTC(), err == nil && at.UTC().Format(time.RFC3339Nano) == text
}

// decodeJournalMeta reads the meta of a record, and is strict: it is the meta that encodeJournalMeta makes, and nothing else is. It does
// not say the operation, which the ID of the record does, or the secret.
func decodeJournalMeta(kind credentialstore.Kind, meta map[string]string) (journalEntry, bool) {
	var none journalEntry
	if kind != credentialstore.KindCredential || len(meta) != journalMetaEntries || meta[storedMetaFormat] != journalFormat ||
		meta[issuedMetaSource] != journalSource {
		return none, false
	}
	attempts, err := strconv.Atoi(meta[journalMetaAttempts])
	if err != nil || strconv.Itoa(attempts) != meta[journalMetaAttempts] {
		return none, false
	}
	entry := journalEntry{
		protectedValue: protectedValue{}, operation: "", state: leaseState(meta[journalMetaState]),
		cause: credentialhost.RetireCause(meta[journalMetaCause]), reason: leaseReason(meta[journalMetaReason]),
		issuerPlugin: meta[issuedMetaIssuerPlugin], issuer: meta[issuedMetaIssuer], consumer: meta[journalMetaConsumer],
		recipe: credentialhost.CredentialID(meta[journalMetaRecipe]), typeID: meta[storedMetaType], label: meta[storedMetaLabel],
		created: time.Time{}, ended: time.Time{}, notAfter: time.Time{}, last: time.Time{}, next: time.Time{}, settled: time.Time{},
		attempts: attempts, secret: nil,
	}
	times := map[string]*time.Time{
		storedMetaCreated: &entry.created, journalMetaEnded: &entry.ended, journalMetaNotAfter: &entry.notAfter, journalMetaLast: &entry.last,
		journalMetaNext: &entry.next, journalMetaSettled: &entry.settled,
	}
	for key, into := range times {
		at, ok := parseJournalTime(meta[key])
		if !ok {
			return none, false
		}
		*into = at
	}
	if !entry.metaValid() {
		return none, false
	}
	return entry, true
}

// isJournalSummary says whether the listed record is a lease of the journal.
func isJournalSummary(summary credentialstore.Summary) bool {
	if summary.Damaged {
		return false
	}
	_, journaled := decodeJournalMeta(summary.Kind, summary.Meta)
	return journaled
}

// encodeJournalSecret is the secret of a live entry, which decodeJournalSecret reads.
func encodeJournalSecret(s *journalSecret) []byte {
	out := make([]byte, 0, 1+1+len(s.handle)+journalRevisionBytes+journalHandleLenBytes+len(s.revocation)+1)
	out = append(out, journalSecretLayout, byte(len(s.handle))) //nolint:gosec // G115: the handle is storedHandleBytes long.
	out = append(out, s.handle...)
	out = binary.BigEndian.AppendUint64(out, s.revision)
	out = binary.BigEndian.AppendUint16(out, uint16(len(s.revocation))) //nolint:gosec // G115: a revocation handle has at most maxJournalHandleBytes bytes.
	out = append(out, s.revocation...)
	out = append(out, byte(len(s.inputs))) //nolint:gosec // G115: an entry has at most maxIssuerInputs inputs.
	for _, name := range slices.Sorted(maps.Keys(s.inputs)) {
		id := s.inputs[name]
		out = append(out, byte(len(name))) //nolint:gosec // G115: a name has at most maxIssuedTextBytes bytes.
		out = append(out, name...)
		out = append(out, byte(len(id))) //nolint:gosec // G115: an ID has at most credentialstore.MaxIDBytes bytes.
		out = append(out, id...)
	}
	return out
}

// decodeJournalSecret reads the secret of a live entry, and is strict: it is a secret that encodeJournalSecret could have made, and
// nothing else is. What it returns is copies, which the caller wipes.
func decodeJournalSecret(secret []byte) (*journalSecret, bool) {
	cur := storedCursor{b: secret, bad: false}
	if cur.u8() != int(journalSecretLayout) {
		return nil, false
	}
	handle := bytes.Clone(cur.take(cur.u8()))
	revision := uint64(0)
	if raw := cur.take(journalRevisionBytes); len(raw) == journalRevisionBytes {
		revision = binary.BigEndian.Uint64(raw)
	}
	revocation := bytes.Clone(cur.take(bindingU16(&cur)))
	count := cur.u8()
	if cur.bad || count > maxIssuerInputs {
		clear(handle)
		clear(revocation)
		return nil, false
	}
	decoded := &journalSecret{protectedValue: protectedValue{}, handle: handle, revision: revision, revocation: revocation, inputs: nil}
	if count > 0 {
		decoded.inputs = make(map[string]credentialhost.CredentialID, count)
	}
	previous := ""
	for range count {
		name := string(cur.take(cur.u8()))
		id := string(cur.take(cur.u8()))
		if cur.bad || (len(decoded.inputs) > 0 && name <= previous) {
			decoded.wipe()
			return nil, false
		}
		previous = name
		decoded.inputs[name] = credentialhost.CredentialID(id)
	}
	if cur.bad || len(cur.b) != 0 || !decoded.valid() {
		decoded.wipe()
		return nil, false
	}
	return decoded, true
}

// record is the record of the entry, which the caller wipes once it is put.
func (e *journalEntry) record() credentialstore.Record {
	record := credentialstore.Record{
		ID: journalID(e.operation), Owner: "", Kind: credentialstore.KindCredential, Meta: encodeJournalMeta(e), Updated: time.Time{},
	}
	if e.secret == nil {
		return record.WithSecret(nil)
	}
	return record.WithSecret(encodeJournalSecret(e.secret))
}

// decodeJournalRecord reads a record of the journal whole, and takes it over: the secret that it returns holds copies, and the record is
// wiped. A record that is not a lease of this layout, or is not one that valid accepts, is errLeaseNotJournaled.
func decodeJournalRecord(record credentialstore.Record) (*journalEntry, error) {
	defer record.Wipe()
	operation, named := journalOperationOf(record.ID)
	entry, decoded := decodeJournalMeta(record.Kind, record.Meta)
	if !named || !decoded {
		return nil, errLeaseNotJournaled
	}
	entry.operation = operation
	if entry.state.live() {
		secret, ok := decodeJournalSecret(record.Secret())
		if !ok {
			return nil, errLeaseNotJournaled
		}
		entry.secret = secret
	} else if len(record.Secret()) != 0 {
		return nil, errLeaseNotJournaled
	}
	if !entry.valid() {
		entry.wipe()
		return nil, errLeaseNotJournaled
	}
	return &entry, nil
}

// leaseJournal is the host's side of the journal: what the engine that revokes writes its duties in, and reads them from.
type leaseJournal struct {
	records *CredentialRecords
	// now is the host's clock, which decides how old a settled entry is.
	now func() time.Time
	// liveCap, historyCap and historyAge are journalLiveCap, journalHistoryCap and journalHistoryAge, which a test makes smaller.
	liveCap, historyCap int
	historyAge          time.Duration
}

func newLeaseJournal(records *CredentialRecords, now func() time.Time) *leaseJournal {
	return &leaseJournal{
		records: records, now: now, liveCap: journalLiveCap, historyCap: journalHistoryCap, historyAge: journalHistoryAge,
	}
}

// write puts the record of the entry in the store, and answers nil when the store has it, whatever the store still owes.
func (j *leaseJournal) write(ctx context.Context, view *OwnerRecords, entry *journalEntry) error {
	record := entry.record()
	defer record.Wipe()
	if err := owesSteps(view.Put(ctx, record)); !made(err) {
		return err
	}
	return nil
}

// enter is the host's records and the gate of their writes, which the caller leaves with the function it returns, and a context under
// which no custody prompts.
func (j *leaseJournal) enter(ctx context.Context) (context.Context, *OwnerRecords, func(), error) {
	ctx = keycustody.WithoutPrompts(ctx)
	view, err := j.records.HostView(ctx)
	if err != nil {
		return ctx, nil, nil, err
	}
	if err = j.records.enterWrites(ctx); err != nil {
		return ctx, nil, nil, err
	}
	return ctx, view, j.records.leaveWrites, nil
}

// create writes a new entry: a lease that is served, before it is, or an entry that has reached an end, for a lease that the host knows
// it cannot revoke (it has the history of it). A live entry is refused with errLeaseJournalFull when the journal holds as many live
// entries as it may, or the store as many records as it can once the history is gone, and nothing is written.
func (j *leaseJournal) create(ctx context.Context, entry *journalEntry) error {
	if !entry.valid() || (entry.state != leaseServing && entry.state.live()) {
		return errLeaseEntryInvalid
	}
	ctx, view, leave, err := j.enter(ctx)
	if err != nil {
		return err
	}
	defer leave()
	entries, err := j.listIn(ctx, view)
	if err != nil {
		return err
	}
	if entry.state.live() && countLive(entries) >= j.liveCap {
		return errLeaseJournalFull
	}
	err = j.write(ctx, view, entry)
	if errors.Is(err, credentialstore.ErrStoreFull) {
		// The history is what the store gives up before a lease that has to be revoked is refused.
		j.purgeIn(ctx, view, entries, journalPurgeAll)
		if err = j.write(ctx, view, entry); errors.Is(err, credentialstore.ErrStoreFull) {
			return errLeaseJournalFull
		}
	}
	if err != nil {
		return err
	}
	if !entry.state.live() {
		j.purgeHistory(ctx, view)
	}
	return nil
}

// read is the entry of the operation whole, with its secret, which the caller wipes.
func (j *leaseJournal) read(ctx context.Context, operation string) (*journalEntry, error) {
	ctx = keycustody.WithoutPrompts(ctx)
	view, err := j.records.HostView(ctx)
	if err != nil {
		return nil, err
	}
	return j.fetch(ctx, view, operation)
}

// fetch is read for a view that the caller has.
func (j *leaseJournal) fetch(ctx context.Context, view *OwnerRecords, operation string) (*journalEntry, error) {
	if !validJournalOperation(operation) {
		return nil, errLeaseNotJournaled
	}
	record, err := view.Get(ctx, journalID(operation))
	if errors.Is(err, credentialstore.ErrNotFound) {
		return nil, errLeaseNotJournaled
	}
	if err != nil {
		return nil, err
	}
	return decodeJournalRecord(record)
}

// list is every entry of the journal that can be read, oldest first, with no secret: a list reads none. A record that fails
// authentication is not one of them.
func (j *leaseJournal) list(ctx context.Context) ([]*journalEntry, error) {
	ctx = keycustody.WithoutPrompts(ctx)
	view, err := j.records.HostView(ctx)
	if err != nil {
		return nil, err
	}
	return j.listIn(ctx, view)
}

// listIn is list for a view that the caller has.
func (j *leaseJournal) listIn(ctx context.Context, view *OwnerRecords) ([]*journalEntry, error) {
	summaries, err := view.ListWithDamaged(ctx)
	if err != nil {
		return nil, err
	}
	return journalEntriesOf(summaries), nil
}

// journalEntriesOf is the entries of the journal among the host's records that were listed, oldest first, with no secret: a record that is not
// an entry of the journal, one that fails authentication and one that this host cannot read are not among them.
func journalEntriesOf(summaries []credentialstore.Summary) []*journalEntry {
	var entries []*journalEntry
	for _, summary := range summaries {
		operation, named := journalOperationOf(summary.ID)
		if !named || summary.Damaged {
			continue
		}
		entry, decoded := decodeJournalMeta(summary.Kind, summary.Meta)
		if !decoded {
			continue
		}
		entry.operation = operation
		entries = append(entries, &entry)
	}
	slices.SortFunc(entries, func(a, b *journalEntry) int {
		if c := a.created.Compare(b.created); c != 0 {
			return c
		}
		return strings.Compare(a.operation, b.operation)
	})
	return entries
}

// countLive is how many of the entries are live.
func countLive(entries []*journalEntry) int {
	live := 0
	for _, entry := range entries {
		if entry.state.live() {
			live++
		}
	}
	return live
}

// update reads the entry of the operation whole, has change make the entry what it is to be, and writes it back, with the gate of the
// writes held from the read to the write. An entry that change leaves settled has no secret, and is kept as history. A change of an
// entry that was settled is refused (errLeaseSettled), and change may answer errLeaseUnchanged to say that nothing is to be written.
func (j *leaseJournal) update(ctx context.Context, operation string, change func(*journalEntry) error) error {
	ctx, view, leave, err := j.enter(ctx)
	if err != nil {
		return err
	}
	defer leave()
	entry, err := j.fetch(ctx, view, operation)
	if err != nil {
		return err
	}
	defer entry.wipe()
	if !entry.state.live() {
		return errLeaseSettled
	}
	if err = change(entry); err != nil {
		if errors.Is(err, errLeaseUnchanged) {
			return nil
		}
		return err
	}
	if !entry.state.live() {
		entry.wipe()
		entry.secret = nil
	}
	if !entry.valid() {
		return errLeaseEntryInvalid
	}
	if err = j.write(ctx, view, entry); err != nil {
		return err
	}
	if !entry.state.live() {
		j.purgeHistory(ctx, view)
	}
	return nil
}

// takeBack makes an entry live again that was written down, while its lease was served, as one that the issuer cannot end because it stated
// nothing to revoke it by (reasonNoState, or reasonIssuerCannot with no cause: the issuer stated the lease unrevocable), for a lease that has
// something to revoke it by now: a renewal stated a revocation handle. The entry is as one that is written before its lease is served, with
// the secret, and its last instant is not before notAfter. Any other entry is refused with errLeaseSettled, as update refuses a settled one:
// a live entry has nothing to take back, and an entry that reached an end for another reason, one that has a cause among them (the host
// stopped using the lease, and an attempt to revoke it said that the issuer cannot), is never changed again. It is refused with
// errLeaseJournalFull when the journal holds as many live entries as it may. The secret stays the caller's to wipe.
func (j *leaseJournal) takeBack(ctx context.Context, operation string, secret *journalSecret, notAfter time.Time) error {
	ctx, view, leave, err := j.enter(ctx)
	if err != nil {
		return err
	}
	defer leave()
	entry, err := j.fetch(ctx, view, operation)
	if err != nil {
		return err
	}
	if entry.state != leaseUnknown || (entry.reason != reasonNoState && entry.reason != reasonIssuerCannot) || entry.cause != "" {
		entry.wipe() // A live entry holds a secret that was read for this.
		return errLeaseSettled
	}
	entries, err := j.listIn(ctx, view)
	if err != nil {
		return err
	}
	if countLive(entries) >= j.liveCap {
		return errLeaseJournalFull
	}
	entry.state, entry.reason, entry.settled, entry.secret = leaseServing, reasonNone, time.Time{}, secret
	entry.notAfter = later(entry.notAfter, notAfter.UTC())
	if !entry.valid() {
		return errLeaseEntryInvalid
	}
	return j.write(ctx, view, entry)
}

// abandon settles an entry whose meta is the journal's and whose secret this host cannot read, as failed because nothing that it holds
// can be tried: it would otherwise be live for ever, with nothing to revoke it by and nothing that could end it. It is for the engine to
// call when read answers that an entry that a list showed is not one. An entry that is settled already is left, and so is a record that
// is not an entry.
func (j *leaseJournal) abandon(ctx context.Context, operation string) error {
	ctx, view, leave, err := j.enter(ctx)
	if err != nil {
		return err
	}
	defer leave()
	if !validJournalOperation(operation) {
		return errLeaseNotJournaled
	}
	record, err := view.Get(ctx, journalID(operation))
	if errors.Is(err, credentialstore.ErrNotFound) {
		return errLeaseNotJournaled
	}
	if err != nil {
		return err
	}
	defer record.Wipe()
	entry, decoded := decodeJournalMeta(record.Kind, record.Meta)
	if !decoded {
		return errLeaseNotJournaled
	}
	if !entry.state.live() {
		return errLeaseSettled
	}
	now := j.now().UTC()
	entry.operation, entry.secret = operation, nil
	if entry.cause == "" {
		entry.cause, entry.ended = causeRestart, now
	}
	entry.settle(leaseFailed, reasonUnreadable, now)
	if err = j.write(ctx, view, &entry); err != nil {
		return err
	}
	j.purgeHistory(ctx, view)
	return nil
}

// recover makes every entry that the journal holds as served owed, for the cause that the host did not end cleanly (causeRestart): it
// does not know whether the lease was in use, and revokes it. It leaves the leases that skip says are served by this run, says how many
// it changed, and leaves an entry that was changed meanwhile.
func (j *leaseJournal) recover(ctx context.Context, skip func(operation string) bool) (int, error) {
	entries, err := j.list(ctx)
	if err != nil {
		return 0, err
	}
	recovered := 0
	for _, entry := range entries {
		if entry.state != leaseServing || skip(entry.operation) {
			continue
		}
		changed := false
		err = j.update(ctx, entry.operation, func(e *journalEntry) error {
			if e.state != leaseServing {
				return errLeaseUnchanged
			}
			e.state, e.cause, e.ended, changed = leaseOwed, causeRestart, j.now().UTC(), true
			return nil
		})
		if err != nil && !errors.Is(err, errLeaseNotJournaled) && !errors.Is(err, errLeaseSettled) {
			return recovered, err
		}
		if changed {
			recovered++
		}
	}
	return recovered, nil
}

// journalPurge says what purgeIn keeps of the history.
type journalPurge int

const (
	// journalPurgeAged ends the entries that are older than journalHistoryAge, and the oldest beyond journalHistoryCap.
	journalPurgeAged journalPurge = iota
	// journalPurgeAll ends every settled entry.
	journalPurgeAll
)

// purgeHistory ends the history that is too old or too long, with the gate held. It does what it can: an entry that cannot be removed
// now is removed by a later one, and no live entry is touched.
func (j *leaseJournal) purgeHistory(ctx context.Context, view *OwnerRecords) {
	entries, err := j.listIn(ctx, view)
	if err != nil {
		return
	}
	j.purgeIn(ctx, view, entries, journalPurgeAged)
}

// purgeIn removes the settled entries among the entries that the mode says, oldest first. A removal that fails leaves the entry for a later
// purge: nothing waits on it.
func (j *leaseJournal) purgeIn(ctx context.Context, view *OwnerRecords, entries []*journalEntry, mode journalPurge) {
	var history []*journalEntry
	for _, entry := range entries {
		if !entry.state.live() {
			history = append(history, entry)
		}
	}
	slices.SortFunc(history, func(a, b *journalEntry) int { return a.settled.Compare(b.settled) })
	now := j.now()
	for i, entry := range history {
		surplus := len(history) - i
		if mode == journalPurgeAged && surplus <= j.historyCap && now.Sub(entry.settled) <= j.historyAge {
			continue
		}
		_ = view.Delete(ctx, journalID(entry.operation))
	}
}

// settleJournalIn settles the live entries that name the issuer among the summaries that the store listed, for the uninstall of its
// plugin: each is rewritten as failed because its issuer was removed, with no secret, so that nothing that the issuer gave is left for
// a plugin installed under its ID later. It reads and writes only what a record of this layout says, and answers the first failure of
// the store.
func settleJournalIn(ctx context.Context, store recordStore, summaries []credentialstore.Summary, issuer string, now time.Time) error {
	for _, summary := range summaries {
		operation, named := journalOperationOf(summary.ID)
		if !named || summary.Damaged {
			continue
		}
		entry, decoded := decodeJournalMeta(summary.Kind, summary.Meta)
		if !decoded || entry.issuerPlugin != issuer || !entry.state.live() {
			continue
		}
		entry.operation, entry.secret = operation, nil
		if entry.cause == "" {
			entry.cause, entry.ended = credentialhost.CauseIssuerRemoved, now.UTC()
		}
		entry.settle(leaseFailed, reasonIssuerRemoved, now)
		record := entry.record()
		record.Owner = credentialstore.HostOwner
		err := store.Put(ctx, record)
		record.Wipe()
		if err != nil && !errors.Is(err, credentialstore.ErrCommitIncomplete) {
			return err
		}
	}
	return nil
}
