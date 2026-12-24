package plugin

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/keycustody"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// The lease journal is the host's record of the leases of the issuers that revoke. These tests run it over a real store in a real state
// root, and pin what it writes, what it refuses to read, what a crash leaves, and what the uninstall of an issuer leaves of it. The
// secret of an entry is made of canaries, which no meta, log, error, rendering or file of the state root may show.

const (
	// journalIssuer is the plugin whose issuer made the leases of these tests, and journalConsumer the plugin that they were served to.
	journalIssuer   = "vault-issuer"
	journalConsumer = "kubernetes-consumer"
	// journalCanaryRevocation is what the issuer gave as the revocation handle of a lease, and journalCanaryHandle the host's own handle of
	// it: 16 bytes.
	journalCanaryRevocation = "canary-revocation-handle-b17f3c0a"
	journalCanaryHandle     = "canary-handle-16"
	// journalCanaryState is what an issuer gave as the private state that renews a lease, which no record of the host holds.
	journalCanaryState = "canary-private-state-b17f3c0a"
	// journalLogin is the ID of the credential that the issuer signs in with to revoke.
	journalLogin = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
)

// journalClock is a clock that moves when a test says so.
type journalClock struct {
	mu  sync.Mutex
	now time.Time
}

func newJournalClock() *journalClock {
	return &journalClock{mu: sync.Mutex{}, now: time.Date(2030, time.March, 1, 12, 0, 0, 0, time.UTC)}
}

func (c *journalClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *journalClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// testJournalEntry is a lease that is served at the instant, made by the issuer for the consumer, with the canaries as its secret. The
// serial names the operation of its issue.
func testJournalEntry(at time.Time, serial int, label string) *journalEntry {
	return &journalEntry{
		protectedValue: protectedValue{}, operation: fmt.Sprintf("%032x", serial), state: leaseServing, cause: "", reason: reasonNone,
		issuerPlugin: journalIssuer, issuer: "kubernetes", consumer: journalConsumer, recipe: "issue-0123456789abcdefghijklmnop",
		typeID: "core.bearer/v1", label: label, created: at, ended: time.Time{}, notAfter: at.Add(time.Hour + 5*time.Minute),
		last: time.Time{}, next: time.Time{}, settled: time.Time{}, attempts: 0,
		secret: &journalSecret{
			protectedValue: protectedValue{}, handle: []byte(journalCanaryHandle), revision: 1, revocation: []byte(journalCanaryRevocation),
			inputs: map[string]credentialhost.CredentialID{"vault": journalLogin},
		},
	}
}

// journalFixture is a journal over a real store, with a clock that a test moves.
type journalFixture struct {
	*storedFixture
	clock   *journalClock
	journal *leaseJournal
	serial  int
}

func newJournalFixture(t *testing.T, bind ...string) *journalFixture {
	t.Helper()
	f := &journalFixture{storedFixture: newStoredFixture(t, bind...), clock: newJournalClock(), journal: nil, serial: 0}
	f.journal = newLeaseJournal(f.records, f.clock.Now)
	return f
}

// entry is a lease that is served now.
func (f *journalFixture) entry(label string) *journalEntry {
	f.serial++
	return testJournalEntry(f.clock.Now(), f.serial, label)
}

// served writes a new entry that is served, and requires that it is written.
func (f *journalFixture) served(label string) *journalEntry {
	f.t.Helper()
	entry := f.entry(label)
	require.NoError(f.t, f.journal.create(context.Background(), entry))
	return entry
}

// owe makes the entry owed, for the cause, as the retirement of the lease does.
func (f *journalFixture) owe(operation string, cause credentialhost.RetireCause) {
	f.t.Helper()
	require.NoError(f.t, f.journal.update(context.Background(), operation, func(e *journalEntry) error {
		e.state, e.cause, e.ended = leaseOwed, cause, f.clock.Now()
		e.secret.revision = 7
		return nil
	}))
}

// settleAs makes the entry reach an end.
func (f *journalFixture) settleAs(operation string, state leaseState, reason leaseReason) {
	f.t.Helper()
	require.NoError(f.t, f.journal.update(context.Background(), operation, func(e *journalEntry) error {
		if e.state == leaseServing {
			e.cause, e.ended = credentialhost.CauseWithdrawn, f.clock.Now()
		}
		e.settle(state, reason, f.clock.Now())
		return nil
	}))
}

// states is the state of every entry that the journal lists, by operation.
func (f *journalFixture) states() map[string]leaseState {
	f.t.Helper()
	return statesOf(f.t, f.journal)
}

func statesOf(t *testing.T, journal *leaseJournal) map[string]leaseState {
	t.Helper()
	entries, err := journal.list(context.Background())
	require.NoError(t, err)
	states := make(map[string]leaseState, len(entries))
	for _, entry := range entries {
		states[entry.operation] = entry.state
	}
	return states
}

// journalCanaries are the shapes in which the bytes of the secret could be found, in a file or in a rendering.
func journalCanaries() []string {
	var shapes []string
	for _, canary := range []string{journalCanaryRevocation, journalCanaryHandle} {
		shapes = append(shapes,
			canary, hex.EncodeToString([]byte(canary)), base64.StdEncoding.EncodeToString([]byte(canary)),
			base64.RawStdEncoding.EncodeToString([]byte(canary)), base64.URLEncoding.EncodeToString([]byte(canary)),
		)
	}
	return shapes
}

// requireNoCanaryOnDisk requires that no file of the state root holds the canaries in any shape.
func requireNoCanaryOnDisk(t *testing.T, root, what string) {
	t.Helper()
	for _, shape := range journalCanaries() {
		require.Empty(t, filesHolding(t, root, shape), what)
	}
}

// shapesOf are the shapes in which the bytes of the text could be found, in a file, a record or a rendering.
func shapesOf(text string) []string {
	raw := []byte(text)
	return []string{
		text, hex.EncodeToString(raw), base64.StdEncoding.EncodeToString(raw), base64.RawStdEncoding.EncodeToString(raw),
		base64.URLEncoding.EncodeToString(raw), base64.RawURLEncoding.EncodeToString(raw),
	}
}

// whereHeld says where the text is held, in any shape: which records of the store hold it in their ID, their meta or their secret, which
// are read through the store's key (the files hold a record sealed, so that a scan of the files alone says nothing of what the records
// hold), and which files of the state root hold it, which is whatever was written in the clear.
func whereHeld(t *testing.T, store *credentialstore.Store, root, text string) ([]string, []string) {
	t.Helper()
	var records, files []string
	summaries, err := store.List(t.Context(), "", "")
	require.NoError(t, err)
	for _, summary := range summaries {
		record, getErr := store.Get(t.Context(), summary.ID)
		require.NoError(t, getErr)
		held := slices.ContainsFunc(shapesOf(text), func(shape string) bool {
			if bytes.Contains(record.Secret(), []byte(shape)) || strings.Contains(record.ID, shape) {
				return true
			}
			for key, value := range record.Meta {
				if strings.Contains(key, shape) || strings.Contains(value, shape) {
					return true
				}
			}
			return false
		})
		record.Wipe()
		if held {
			records = append(records, summary.ID)
		}
	}
	for _, shape := range shapesOf(text) {
		files = append(files, filesHolding(t, root, shape)...)
	}
	return records, files
}

// requireHeldNowhere requires that the text, in any shape, is in no record of the store and no file of the state root.
func requireHeldNowhere(t *testing.T, store *credentialstore.Store, root, text, what string) {
	t.Helper()
	records, files := whereHeld(t, store, root, text)
	require.Empty(t, records, what+": records")
	require.Empty(t, files, what+": files")
}

// legacyJournalSecret is the secret of a lease in layout 1, which this host wrote before it kept only the revocation handle: the layout
// byte, the host's handle, the revision, the issuer's private state, and no inputs. This host reads none.
func legacyJournalSecret(state string) []byte {
	out := []byte{1, storedHandleBytes}
	out = append(out, journalCanaryHandle...)
	out = binary.BigEndian.AppendUint64(out, 1)
	out = binary.BigEndian.AppendUint32(out, uint32(len(state)))
	out = append(out, state...)
	return append(out, 0)
}

func mustList(t *testing.T, journal *leaseJournal) []*journalEntry {
	t.Helper()
	entries, err := journal.list(t.Context())
	require.NoError(t, err)
	return entries
}

// An entry is written whole and read back whole. What the issuer gave is in the sealed secret and nowhere else: the meta that the store
// seals too, but that is not secret in memory, holds only IDs, words and times.
func TestLeaseJournalAnEntryRoundTripsAndWhatTheIssuerGaveIsInTheSecretAlone(t *testing.T) {
	f := newJournalFixture(t)
	written := f.served("the kubernetes lease")

	read, err := f.journal.read(t.Context(), written.operation)
	require.NoError(t, err)
	defer read.wipe()
	require.Equal(t, written.operation, read.operation)
	require.Equal(t, leaseServing, read.state)
	require.Equal(t, journalIssuer, read.issuerPlugin)
	require.Equal(t, journalConsumer, read.consumer)
	require.Equal(t, written.recipe, read.recipe)
	require.Equal(t, "the kubernetes lease", read.label)
	require.True(t, written.created.Equal(read.created))
	require.True(t, written.notAfter.Equal(read.notAfter))
	require.Equal(t, []byte(journalCanaryHandle), read.secret.handle)
	require.Equal(t, uint64(1), read.secret.revision)
	require.Equal(t, []byte(journalCanaryRevocation), read.secret.revocation)
	require.Equal(t, map[string]credentialhost.CredentialID{"vault": journalLogin}, read.secret.inputs)

	record, err := f.store.Get(t.Context(), journalID(written.operation))
	require.NoError(t, err)
	defer record.Wipe()
	require.Equal(t, credentialstore.HostOwner, record.Owner)
	require.Equal(t, credentialstore.KindCredential, record.Kind)
	require.Len(t, record.Meta, journalMetaEntries)
	for key, value := range record.Meta {
		for _, shape := range journalCanaries() {
			require.NotContains(t, value, shape, "the meta entry %s", key)
		}
	}
	require.NotEmpty(t, record.Secret())

	listed := mustList(t, f.journal)
	require.Len(t, listed, 1)
	require.Nil(t, listed[0].secret, "a list reads no secret")
	requireNoCanaryOnDisk(t, f.svc.Root(), "the state root")
}

// A rendering of an entry or its secret says a fixed word, whatever the verb, and an error of the journal says nothing of what an entry
// holds.
func TestLeaseJournalNothingItHoldsRendersWhatTheIssuerGave(t *testing.T) {
	f := newJournalFixture(t)
	written := f.served("a lease")
	read, err := f.journal.read(t.Context(), written.operation)
	require.NoError(t, err)
	defer read.wipe()

	for _, v := range []any{read, read.secret, *read, *read.secret} {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x"} {
			text := fmt.Sprintf(verb, v)
			for _, shape := range journalCanaries() {
				require.NotContains(t, text, shape, "%T %s", v, verb)
			}
		}
	}
	invalid := f.entry("a lease")
	invalid.operation = "not an operation, with a canary: " + journalCanaryRevocation
	err = f.journal.create(t.Context(), invalid)
	require.ErrorIs(t, err, errLeaseEntryInvalid)
	require.NotContains(t, err.Error(), journalCanaryRevocation)
	_, err = f.journal.read(t.Context(), "0123456789abcdef0123456789abcdef")
	require.ErrorIs(t, err, errLeaseNotJournaled)
	require.Empty(t, f.logs.rendered(), "the journal logs nothing")
}

// Every kind of end is written and read back, an entry that reached an end holds no secret at all, and no file of the state root holds what
// the issuer gave once the entry was rewritten: the store overwrites the generation that it supersedes.
func TestLeaseJournalAnEntryThatReachesAnEndIsRewrittenWithNoSecret(t *testing.T) {
	for name, end := range map[string]struct {
		state  leaseState
		reason leaseReason
	}{
		"revoked":                    {leaseRevoked, reasonNone},
		"unknown, the issuer cannot": {leaseUnknown, reasonIssuerCannot},
		"failed, it was refused":     {leaseFailed, reasonRefused},
		"not needed":                 {leaseNotNeeded, reasonNone},
	} {
		t.Run(name, func(t *testing.T) {
			f := newJournalFixture(t)
			written := f.served("a lease")
			requireNoCanaryOnDisk(t, f.svc.Root(), "while it is served")
			f.owe(written.operation, credentialhost.CauseWithdrawn)
			owed, err := f.journal.read(t.Context(), written.operation)
			require.NoError(t, err)
			require.Equal(t, leaseOwed, owed.state)
			require.Equal(t, credentialhost.CauseWithdrawn, owed.cause)
			require.Equal(t, uint64(7), owed.secret.revision, "the revision that the lease was served at")
			require.Equal(t, []byte(journalCanaryRevocation), owed.secret.revocation, "an entry that is owed holds its secret")
			owed.wipe()

			f.clock.advance(time.Minute)
			f.settleAs(written.operation, end.state, end.reason)

			settled, err := f.journal.read(t.Context(), written.operation)
			require.NoError(t, err)
			require.Equal(t, end.state, settled.state)
			require.Equal(t, end.reason, settled.reason)
			require.Nil(t, settled.secret, "a settled entry holds no secret")
			require.True(t, f.clock.Now().Equal(settled.settled))
			record, err := f.store.Get(t.Context(), journalID(written.operation))
			require.NoError(t, err)
			require.Empty(t, record.Secret())
			record.Wipe()
			requireNoCanaryOnDisk(t, f.svc.Root(), "after it reached an end")
			require.Empty(t, f.logs.rendered())
		})
	}
}

// A settled entry is never changed again, a change that says there is nothing to write writes nothing, and an entry that no record of the
// journal could be is not written.
func TestLeaseJournalASettledEntryIsNeverChangedAndAnUnchangedOneIsNotWritten(t *testing.T) {
	f := newJournalFixture(t)
	written := f.served("a lease")
	f.settleAs(written.operation, leaseRevoked, reasonNone)

	err := f.journal.update(t.Context(), written.operation, func(e *journalEntry) error {
		e.attempts = 99
		return nil
	})
	require.ErrorIs(t, err, errLeaseSettled)
	read, err := f.journal.read(t.Context(), written.operation)
	require.NoError(t, err)
	require.Zero(t, read.attempts)

	other := f.served("another lease")
	before, err := f.store.Get(t.Context(), journalID(other.operation))
	require.NoError(t, err)
	defer before.Wipe()
	require.NoError(t, f.journal.update(t.Context(), other.operation, func(*journalEntry) error { return errLeaseUnchanged }))
	after, err := f.store.Get(t.Context(), journalID(other.operation))
	require.NoError(t, err)
	defer after.Wipe()
	require.True(t, before.Updated.Equal(after.Updated), "nothing was written")

	err = f.journal.update(t.Context(), other.operation, func(e *journalEntry) error {
		e.reason = reasonRefused // A served entry has no reason.
		return nil
	})
	require.ErrorIs(t, err, errLeaseEntryInvalid)
	err = f.journal.update(t.Context(), "0123456789abcdef0123456789abcdef", func(*journalEntry) error { return nil })
	require.ErrorIs(t, err, errLeaseNotJournaled)
}

// A record that is not one that the journal writes is not read: not listed when its meta is not what the journal writes, and never read
// whole when its secret is not either, whatever its meta says. A live entry that is listed and cannot be read is abandoned, so that it
// is not owed for ever. Each row changes one thing of a good record.
func TestLeaseJournalARecordThatTheJournalDoesNotWriteIsNotRead(t *testing.T) {
	f := newJournalFixture(t)
	type row struct {
		change func(record *credentialstore.Record)
		// listed says that the meta is one that the journal writes, so that a list shows the entry although it cannot be read whole.
		listed bool
	}
	for name, tc := range map[string]row{
		"another layout":                  {func(r *credentialstore.Record) { r.Meta[storedMetaFormat] = "6" }, false},
		"another source":                  {func(r *credentialstore.Record) { r.Meta[issuedMetaSource] = "issued" }, false},
		"a state that is not one":         {func(r *credentialstore.Record) { r.Meta[journalMetaState] = "revoking" }, false},
		"a reason that the state has not": {func(r *credentialstore.Record) { r.Meta[journalMetaReason] = string(reasonRefused) }, false},
		"a cause that is not one":         {func(r *credentialstore.Record) { r.Meta[journalMetaCause] = "tired" }, false},
		"a served entry that has a cause": {func(r *credentialstore.Record) {
			r.Meta[journalMetaCause] = string(credentialhost.CauseWithdrawn)
		}, false},
		"a time that is not canonical": {func(r *credentialstore.Record) { r.Meta[journalMetaNotAfter] = "2030-03-01 12:00:00" }, false},
		"no time not after":            {func(r *credentialstore.Record) { r.Meta[journalMetaNotAfter] = "" }, false},
		"attempts with a leading zero": {func(r *credentialstore.Record) { r.Meta[journalMetaAttempts] = "00" }, false},
		"an entry more":                {func(r *credentialstore.Record) { r.Meta["extra"] = "x" }, false},
		"an entry less":                {func(r *credentialstore.Record) { delete(r.Meta, journalMetaConsumer) }, false},
		"a label that is not text":     {func(r *credentialstore.Record) { r.Meta[storedMetaLabel] = "a\x00label" }, false},
		"a served entry with no secret": {func(r *credentialstore.Record) {
			*r = r.WithSecret(nil)
		}, true},
		"a secret with another layout": {func(r *credentialstore.Record) {
			secret := bytes.Clone(r.Secret())
			secret[0] = journalSecretLayout + 1
			*r = r.WithSecret(secret)
		}, true},
		"a secret in layout 1, which held the issuer's private state": {func(r *credentialstore.Record) {
			*r = r.WithSecret(legacyJournalSecret(journalCanaryState))
		}, true},
		"a revocation handle that is empty": {func(r *credentialstore.Record) {
			*r = r.WithSecret(encodeJournalSecret(&journalSecret{
				protectedValue: protectedValue{}, handle: []byte(journalCanaryHandle), revision: 1, revocation: nil, inputs: nil,
			}))
		}, true},
		"a revocation handle that is over its limit": {func(r *credentialstore.Record) {
			*r = r.WithSecret(encodeJournalSecret(&journalSecret{
				protectedValue: protectedValue{}, handle: []byte(journalCanaryHandle), revision: 1,
				revocation: bytes.Repeat([]byte{'h'}, maxJournalHandleBytes+1), inputs: nil,
			}))
		}, true},
		"a secret that is cut short": {func(r *credentialstore.Record) {
			*r = r.WithSecret(bytes.Clone(r.Secret()[:len(r.Secret())-1]))
		}, true},
		"a secret with something after it": {func(r *credentialstore.Record) {
			*r = r.WithSecret(append(bytes.Clone(r.Secret()), 0))
		}, true},
		"a secret whose handle is not the host's": {func(r *credentialstore.Record) {
			secret := bytes.Clone(r.Secret())
			secret[1] = storedHandleBytes - 1
			*r = r.WithSecret(secret)
		}, true},
		"a settled entry that holds a secret": {func(r *credentialstore.Record) {
			r.Meta[journalMetaState] = string(leaseRevoked)
			r.Meta[journalMetaSettled] = journalTime(f.clock.Now())
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			entry := f.entry("a lease")
			record := entry.record()
			tc.change(&record)
			record.Owner = credentialstore.HostOwner
			require.NoError(t, f.store.Put(t.Context(), record))
			record.Wipe()

			_, err := f.journal.read(t.Context(), entry.operation)
			require.ErrorIs(t, err, errLeaseNotJournaled)
			listed := slices.ContainsFunc(mustList(t, f.journal), func(e *journalEntry) bool { return e.operation == entry.operation })
			require.Equal(t, tc.listed, listed)
			if !listed {
				require.ErrorIs(t, f.journal.abandon(t.Context(), entry.operation), errLeaseNotJournaled, "nothing of it is the journal's to settle")
			} else if state := f.states()[entry.operation]; state.live() {
				require.NoError(t, f.journal.abandon(t.Context(), entry.operation))
				settled, readErr := f.journal.read(t.Context(), entry.operation)
				require.NoError(t, readErr, "what was abandoned is an entry that reached an end")
				require.Equal(t, leaseFailed, settled.state)
				require.Equal(t, reasonUnreadable, settled.reason)
				require.Nil(t, settled.secret)
			} else {
				require.ErrorIs(t, f.journal.abandon(t.Context(), entry.operation), errLeaseSettled)
			}
			require.NoError(t, f.store.Delete(t.Context(), journalID(entry.operation)))
		})
	}
}

// A lease of the journal is not a credential: the list of credentials has none, and nothing that reads, renames or deletes one by its ID
// finds it. A binding to it is no binding of a credential that the host has.
func TestLeaseJournalTheListsOfCredentialsAndTheBindingsIgnoreItsEntries(t *testing.T) {
	f := newJournalFixture(t, storedPluginA)
	id := f.createToken(storedPluginA, storedSentinel)
	written := f.served("a lease")
	f.settleAs(f.served("a lease that ended").operation, leaseRevoked, reasonNone)
	leaseID := credentialhost.CredentialID(journalID(written.operation))

	infos, err := f.stored.List(t.Context())
	require.NoError(t, err)
	require.Len(t, infos, 1, "only the credential that was entered")
	require.Equal(t, id, infos[0].ID)
	_, err = f.stored.Info(t.Context(), leaseID)
	require.ErrorIs(t, err, ErrCredentialNotFound)
	require.ErrorIs(t, f.stored.Delete(t.Context(), leaseID), ErrCredentialNotFound)
	require.ErrorIs(t, f.stored.Rename(t.Context(), leaseID, "another name"), ErrCredentialNotFound)
	_, err = f.lease(storedPluginA, leaseID)
	require.Error(t, err, "no plugin is served a lease of the journal")

	view, err := f.records.HostView(t.Context())
	require.NoError(t, err)
	found, err := credentialAt(t.Context(), view, leaseID)
	require.NoError(t, err)
	require.NotEqual(t, credentialStored, found.finding, "a binding cannot name it as a credential")
	require.NotEqual(t, credentialRecipe, found.finding)

	read, err := f.journal.read(t.Context(), written.operation)
	require.NoError(t, err, "and every attempt to delete it left it where it was")
	read.wipe()
}

// The caps of the journal are what its doc says, which the tests below make smaller so that they cross them with a few writes.
func TestLeaseJournalHasTheCapsItsDocSays(t *testing.T) {
	journal := newLeaseJournal(&CredentialRecords{}, newJournalClock().Now)
	require.Equal(t, 128, journal.liveCap)
	require.Equal(t, 32, journal.historyCap)
	require.Equal(t, 24*time.Hour, journal.historyAge)
}

// The journal holds as many live entries as it may, and a lease that would make one more is refused rather than served with nothing to
// revoke it by. Settling one makes room.
func TestLeaseJournalRefusesALiveEntryBeyondItsCapAndSettlingOneMakesRoom(t *testing.T) {
	f := newJournalFixture(t)
	f.journal.liveCap = 3
	var operations []string
	for range f.journal.liveCap {
		operations = append(operations, f.served("a lease").operation)
	}

	err := f.journal.create(t.Context(), f.entry("one too many"))
	require.ErrorIs(t, err, errLeaseJournalFull)
	require.Len(t, mustList(t, f.journal), f.journal.liveCap, "nothing was written")

	f.settleAs(operations[0], leaseRevoked, reasonNone)
	require.NoError(t, f.journal.create(t.Context(), f.entry("room")), "an entry that reached an end does not count")
	require.ErrorIs(t, f.journal.create(t.Context(), f.entry("full again")), errLeaseJournalFull)
}

// The history is the entries that reached an end, kept for a day and at most a few of them, the oldest going first, and no live entry
// is ever taken for history.
func TestLeaseJournalTheHistoryIsAtMostAFewAndAtMostADayOld(t *testing.T) {
	f := newJournalFixture(t)
	f.journal.historyCap = 3
	live := f.served("a lease that is served")
	f.owe(f.served("a lease that is owed").operation, credentialhost.CauseWithdrawn)
	var settled []string
	for i := range f.journal.historyCap + 2 {
		entry := f.served(fmt.Sprintf("lease %d", i))
		f.clock.advance(time.Second)
		f.settleAs(entry.operation, leaseRevoked, reasonNone)
		settled = append(settled, entry.operation)
	}

	history := func() []string {
		var ended []string
		for operation, state := range f.states() {
			if !state.live() {
				ended = append(ended, operation)
			}
		}
		return ended
	}
	require.Len(t, history(), f.journal.historyCap)
	for _, gone := range settled[:2] {
		require.NotContains(t, history(), gone, "the oldest went first")
	}
	require.Contains(t, f.states(), live.operation, "a live entry is not history")

	// Every entry that is a day old or more is gone when the next one reaches an end, but for the one that is exactly a day old.
	f.clock.advance(f.journal.historyAge)
	f.settleAs(f.served("a lease that ends a day later").operation, leaseNotNeeded, reasonNone)
	require.Len(t, history(), 2, "the one that is a day old, and the new one")
	require.Equal(t, 2, countLive(mustList(t, f.journal)), "and the live entries are still there")
}

// cappedStore is a store that holds as many records as it is told to, so that the history is what the journal gives up when the store is
// full.
type cappedStore struct {
	*credentialstore.Store
	limit int
}

func (s *cappedStore) Put(ctx context.Context, record credentialstore.Record) error {
	summaries, err := s.List(ctx, "", "")
	if err != nil {
		return err
	}
	exists := slices.ContainsFunc(summaries, func(summary credentialstore.Summary) bool { return summary.ID == record.ID })
	if !exists && len(summaries) >= s.limit {
		return credentialstore.ErrStoreFull
	}
	return s.Store.Put(ctx, record)
}

// When the store holds as many records as it can, the history goes before a lease that has to be revoked is refused, and the lease is
// refused only when nothing but live entries is left.
func TestLeaseJournalTheHistoryIsWhatTheStoreGivesUpBeforeALeaseIsRefused(t *testing.T) {
	f := newJournalFixture(t)
	capped := &cappedStore{Store: f.store, limit: 5}
	records := recordsOver(f.svc.RootDir(), func(context.Context) (recordStore, error) { return capped, nil }, f.custody.Kind(), f.records.logger)
	journal := newLeaseJournal(records, f.clock.Now)
	for range 4 {
		entry := f.entry("a lease")
		require.NoError(t, journal.create(t.Context(), entry))
		require.NoError(t, journal.update(t.Context(), entry.operation, func(e *journalEntry) error {
			e.cause, e.ended = credentialhost.CauseIdle, f.clock.Now()
			e.settle(leaseRevoked, reasonNone, f.clock.Now())
			return nil
		}))
	}
	require.Len(t, mustList(t, journal), 4, "the store holds four entries of history")

	require.NoError(t, journal.create(t.Context(), f.entry("first live")))
	require.NoError(t, journal.create(t.Context(), f.entry("second live")), "the history made room")
	require.Equal(t, 2, countLive(mustList(t, journal)))
	require.Len(t, mustList(t, journal), 2, "and nothing else is left")

	capped.limit = 2
	err := journal.create(t.Context(), f.entry("no room"))
	require.ErrorIs(t, err, errLeaseJournalFull, "nothing but live entries is left")
	require.Equal(t, 2, countLive(mustList(t, journal)), "and none of them was given up")
}

// What a restart finds written down as served is owed, for the cause that the host did not end cleanly: the host does not know whether the
// lease was in use. Entries that were owed or settled are as they were, and a second recovery changes nothing.
func TestLeaseJournalAServedEntryIsOwedWhenTheJournalIsOpened(t *testing.T) {
	f := newJournalFixture(t)
	served := []string{f.served("one").operation, f.served("two").operation}
	owed := f.served("three").operation
	f.owe(owed, credentialhost.CauseRejected)
	ended := f.served("four").operation
	f.settleAs(ended, leaseRevoked, reasonNone)
	f.clock.advance(time.Minute)

	recovered, err := f.journal.recover(t.Context(), func(string) bool { return false })

	require.NoError(t, err)
	require.Equal(t, 2, recovered)
	for _, operation := range served {
		entry, readErr := f.journal.read(t.Context(), operation)
		require.NoError(t, readErr)
		require.Equal(t, leaseOwed, entry.state)
		require.Equal(t, causeRestart, entry.cause)
		require.True(t, f.clock.Now().Equal(entry.ended))
		require.Equal(t, []byte(journalCanaryRevocation), entry.secret.revocation, "what it is revoked by is kept")
		require.Equal(t, uint64(1), entry.secret.revision)
		entry.wipe()
	}
	require.Equal(t, leaseOwed, f.states()[owed])
	require.Equal(t, leaseRevoked, f.states()[ended])
	again, err := f.journal.recover(t.Context(), func(string) bool { return false })
	require.NoError(t, err)
	require.Zero(t, again)
	kept, err := f.journal.read(t.Context(), owed)
	require.NoError(t, err)
	require.Equal(t, credentialhost.CauseRejected, kept.cause, "an entry that was owed keeps its cause")
	kept.wipe()
}

// The uninstall of an issuer's plugin settles the live entries that name it, and no others: each is failed because its issuer was
// removed, with its secret gone from the store and from the files, and the history of the plugin and the leases of another issuer are
// left as they are.
func TestLeaseJournalTheUninstallOfAnIssuerSettlesItsLiveEntriesAndNoOthers(t *testing.T) {
	f := newJournalFixture(t)
	served, owed := f.served("served").operation, f.served("owed").operation
	f.owe(owed, credentialhost.CauseWithdrawn)
	history := f.served("history").operation
	f.settleAs(history, leaseRevoked, reasonNone)
	foreign := f.entry("another issuer's")
	foreign.issuerPlugin = "another-issuer"
	require.NoError(t, f.journal.create(t.Context(), foreign))
	f.clock.advance(time.Second)

	require.NoError(t, f.records.OnPluginUninstalled(t.Context(), journalIssuer))

	for _, operation := range []string{served, owed} {
		entry, err := f.journal.read(t.Context(), operation)
		require.NoError(t, err)
		require.Equal(t, leaseFailed, entry.state)
		require.Equal(t, reasonIssuerRemoved, entry.reason)
		require.Nil(t, entry.secret)
		require.False(t, entry.settled.IsZero())
		entry.wipe()
	}
	removed, err := f.journal.read(t.Context(), served)
	require.NoError(t, err)
	require.Equal(t, credentialhost.CauseIssuerRemoved, removed.cause, "an entry that was served says why it ended")
	other, err := f.journal.read(t.Context(), owed)
	require.NoError(t, err)
	require.Equal(t, credentialhost.CauseWithdrawn, other.cause, "and one that was owed keeps its cause")
	require.Equal(t, leaseRevoked, f.states()[history], "the history of the plugin is as it was")
	require.Equal(t, leaseServing, f.states()[foreign.operation], "and another issuer's lease is untouched")
	requireNoCanaryOnDisk(t, f.svc.Root(), "after the uninstall")
}

// An uninstall over a store that cannot be opened owes the erasure, and the entries are settled before anything reads one that names the
// plugin once the store can be read: a plugin installed under the ID later is handed nothing of the issuer's.
func TestLeaseJournalTheUninstallOfAnIssuerOverAStoreThatCannotBeOpenedSettlesItsEntriesWhenItCan(t *testing.T) {
	row := unreadableStoreRows()[1] // The key is missing.
	f := newCredentialStoreFixtureFor(t)
	clock := newJournalClock()
	var operations []string
	for serial := 1; serial <= 3; serial++ {
		entry := testJournalEntry(clock.Now(), serial, "a lease")
		record := entry.record()
		record.Owner = credentialstore.HostOwner
		require.NoError(t, f.store.Put(t.Context(), record))
		record.Wipe()
		operations = append(operations, entry.operation)
	}
	s := unreadableScenarioOver(t, f, row)
	journal := newLeaseJournal(s.records, clock.Now)

	require.NoError(t, s.records.OnPluginUninstalled(t.Context(), journalIssuer))
	require.Equal(t, []string{journalIssuer}, owedOnDisk(t, s.root()), "the erasure is owed")
	s.custody = s.restore()

	listed, err := journal.list(t.Context())
	require.NoError(t, err)
	require.Len(t, listed, 3)
	for _, entry := range listed {
		require.Equal(t, leaseFailed, entry.state, "settled before the host reads the entries")
		require.Equal(t, reasonIssuerRemoved, entry.reason)
	}
	for _, operation := range operations {
		read, readErr := journal.read(t.Context(), operation)
		require.NoError(t, readErr)
		require.Nil(t, read.secret)
	}
	require.Empty(t, owedOnDisk(t, s.root()), "and the erasure is no longer owed")
	requireNoCanaryOnDisk(t, s.root(), "after the erasure")
}

// crashFront is a store that fails the call of the store that a test names, and every one after it, as a process that crashed there: no
// call is made once it has crashed. After says that the call is made and answers a failure all the same, as a store does that crashed
// after it committed.
type crashFront struct {
	*credentialstore.Store
	mu sync.Mutex
	// calls counts the Puts and the Deletes, and failAt is the number of the call to fail, counted from 1, or 0 for none.
	calls, failAt int
	after         bool
	crashed       bool
	// snapshot is called after each call that was made, with the number of it.
	snapshot func(call int)
}

var errCrashed = errors.New("the process crashed")

func (s *crashFront) call(do func() error) error {
	s.mu.Lock()
	if s.crashed {
		s.mu.Unlock()
		return errCrashed
	}
	s.calls++
	call := s.calls
	fail := call == s.failAt
	if fail {
		s.crashed = true
	}
	after := s.after
	s.mu.Unlock()
	if fail && !after {
		return errCrashed
	}
	err := do()
	if err == nil && s.snapshot != nil {
		s.snapshot(call)
	}
	if fail {
		return errCrashed
	}
	return err
}

func (s *crashFront) Put(ctx context.Context, record credentialstore.Record) error {
	return s.call(func() error { return s.Store.Put(ctx, record) })
}

func (s *crashFront) Delete(ctx context.Context, id string) error {
	return s.call(func() error { return s.Store.Delete(ctx, id) })
}

// journalScenario is what the journal does over two leases: a create of each, a change of the first to owed and then to an end, and, a day
// and an hour later, a change of the second to an end that removes what is a day old, so that every kind of call is made.
func journalScenario(f *journalFixture, journal *leaseJournal) {
	ctx := context.Background()
	first, second := f.entry("first"), f.entry("second")
	_ = journal.create(ctx, first)
	_ = journal.create(ctx, second)
	_ = journal.update(ctx, first.operation, func(e *journalEntry) error {
		e.state, e.cause, e.ended = leaseOwed, credentialhost.CauseReplaced, f.clock.Now()
		return nil
	})
	_ = journal.update(ctx, first.operation, func(e *journalEntry) error {
		e.settle(leaseRevoked, reasonNone, f.clock.Now())
		return nil
	})
	f.clock.advance(journalHistoryAge + time.Hour)
	_ = journal.update(ctx, second.operation, func(e *journalEntry) error {
		e.settle(leaseNotNeeded, reasonNone, f.clock.Now())
		return nil
	})
}

// A write that fails at any call of the store leaves every entry as it was or as it is to be, never half of either: the store makes each
// call whole or not done (its own tests fail every step of every call), so what the journal has to hold is that a change is one call, and
// that what a crash leaves can be read, recovered and written again. Each call of the scenario is failed before it is made, and after.
func TestLeaseJournalACrashAtAnyCallOfTheStoreLeavesEachEntryAsItWasOrAsItIsToBe(t *testing.T) {
	baseline := newJournalFixture(t)
	front := &crashFront{Store: baseline.store, mu: sync.Mutex{}, calls: 0, failAt: 0, after: false, crashed: false, snapshot: nil}
	snapshots := map[int]map[string]leaseState{0: {}}
	front.snapshot = func(call int) { snapshots[call] = baseline.states() }
	baseline.through(func(*credentialstore.Store) recordStore { return front })
	baseline.journal = newLeaseJournal(baseline.records, baseline.clock.Now)
	journalScenario(baseline, baseline.journal)
	total := front.calls
	require.Equal(t, 6, total, "two creates, two changes, one change to an end, and the removal of what a day has made history of")

	for call := 1; call <= total; call++ {
		for _, committed := range []bool{false, true} {
			t.Run(fmt.Sprintf("call %d, committed %t", call, committed), func(t *testing.T) {
				f := newJournalFixture(t)
				crashing := &crashFront{Store: f.store, mu: sync.Mutex{}, calls: 0, failAt: call, after: committed, crashed: false, snapshot: nil}
				f.through(func(*credentialstore.Store) recordStore { return crashing })
				journalScenario(f, newLeaseJournal(f.records, f.clock.Now))
				require.True(t, crashing.crashed, "the call was reached")

				// What a restart sees: the files as the crash left them, read by a journal of the host that starts again.
				f.start()
				restarted := newLeaseJournal(f.records, f.clock.Now)
				for _, entry := range mustList(t, restarted) {
					whole, err := restarted.read(t.Context(), entry.operation)
					require.NoError(t, err, "every entry that is there can be read whole")
					whole.wipe()
				}
				want := snapshots[call-1]
				if committed {
					want = snapshots[call]
				}
				require.Equal(t, want, statesOf(t, restarted), "the entries are as the last call that was made left them")

				// And it can be recovered and written again.
				_, err := restarted.recover(t.Context(), func(string) bool { return false })
				require.NoError(t, err)
				require.NoError(t, restarted.create(t.Context(), f.entry("after the crash")))
			})
		}
	}
}

// A change of the journal is one call of the store: a create is one Put, and so is every change of an entry, and the history that a change
// ends is what a later call removes.
func TestLeaseJournalEveryChangeOfAnEntryIsOneCallOfTheStore(t *testing.T) {
	f := newJournalFixture(t)
	front := &crashFront{Store: f.store, mu: sync.Mutex{}, calls: 0, failAt: 0, after: false, crashed: false, snapshot: nil}
	f.through(func(*credentialstore.Store) recordStore { return front })
	journal := newLeaseJournal(f.records, f.clock.Now)
	entry := f.entry("a lease")

	require.NoError(t, journal.create(t.Context(), entry))
	require.Equal(t, 1, front.calls, "a create")
	require.NoError(t, journal.update(t.Context(), entry.operation, func(e *journalEntry) error {
		e.state, e.cause, e.ended = leaseOwed, credentialhost.CauseIdle, f.clock.Now()
		return nil
	}))
	require.Equal(t, 2, front.calls, "a change to owed")
	require.NoError(t, journal.update(t.Context(), entry.operation, func(e *journalEntry) error {
		e.attempts, e.last = 1, f.clock.Now()
		e.next = f.clock.Now().Add(time.Minute)
		return nil
	}))
	require.Equal(t, 3, front.calls, "a retry that is planned")
	require.NoError(t, journal.update(t.Context(), entry.operation, func(e *journalEntry) error {
		e.settle(leaseRevoked, reasonNone, f.clock.Now())
		return nil
	}))
	require.Equal(t, 4, front.calls, "a change to an end, with nothing in the history to remove")
}

// BenchmarkLeaseJournalWrite is what one write of the journal costs: a read of the key from the custody, a read and a reseal of the whole
// store file, and its flush. The custody is the development file, which is faster than a keychain: the cost of a read of the keychain is
// the one that this does not say.
func BenchmarkLeaseJournalWrite(b *testing.B) {
	svc := appstate.NewTestService(b)
	marker, err := keycustody.DevelopmentFrom(devcontract.InstanceDescriptor{
		WorkspaceID: credentialTestWorkspace, InstanceID: credentialTestWorkspace, Kind: "development", Channel: "local", StateRoot: svc.Root(),
	})
	if err != nil {
		b.Fatal(err)
	}
	custody, err := keycustody.NewDevelopmentFile(svc.RootDir(), marker)
	if err != nil {
		b.Fatal(err)
	}
	store, err := credentialstore.Open(b.Context(), svc.RootDir(), custody, time.Now)
	if err != nil {
		b.Fatal(err)
	}
	records := NewCredentialRecords(svc.RootDir(), storeOf(store), custody.Kind(), logging.NewNop())
	clock := newJournalClock()
	journal := newLeaseJournal(records, clock.Now)
	entry := testJournalEntry(clock.Now(), 1, "a lease")
	if err = journal.create(b.Context(), entry); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := range b.N {
		err = journal.update(b.Context(), entry.operation, func(e *journalEntry) error {
			e.secret.revision = uint64(i%1024) + 1
			return nil
		})
		if err != nil {
			b.Fatal(err)
		}
	}
}

// A lease that was never given a revision cannot be revoked (the SDK admits none below one), so the journal does not write one down, whether
// it is made so or changed so.
func TestLeaseJournalRefusesALeaseWithRevisionZero(t *testing.T) {
	f := newJournalFixture(t)
	entry := f.entry("a lease")
	entry.secret.revision = 0

	require.ErrorIs(t, f.journal.create(t.Context(), entry), errLeaseEntryInvalid)
	listed, err := f.journal.list(t.Context())
	require.NoError(t, err)
	require.Empty(t, listed, "and nothing is written")

	served := f.served("another lease")
	err = f.journal.update(t.Context(), served.operation, func(e *journalEntry) error {
		e.secret.revision = 0
		return nil
	})
	require.ErrorIs(t, err, errLeaseEntryInvalid)
	kept, err := f.journal.read(t.Context(), served.operation)
	require.NoError(t, err)
	require.EqualValues(t, 1, kept.secret.revision, "the entry is as it was")
	kept.wipe()
}

// An entry that was written down, while its lease was served, as one that the issuer cannot end (it stated nothing to revoke it by, or stated
// the lease unrevocable) is the one settled entry that is taken back: a renewal that stated a revocation handle makes the lease one that is
// served again, with its secret, so that a host that finds it so owes it. An entry that reached an end for any other reason is never changed,
// a live one has nothing to take back, and the cap of live entries holds.
func TestLeaseJournalAnEntryThatCameWithNoHandleIsTakenBackWhenARenewalStatesOne(t *testing.T) {
	brought := func() *journalSecret {
		return &journalSecret{
			protectedValue: protectedValue{}, handle: []byte(journalCanaryHandle), revision: 1, revocation: []byte("handle-that-a-renewal-stated"),
			inputs: nil,
		}
	}
	// settledWithout is an entry as the backend writes it for a lease that came with no handle: settled as it is written, while its lease is
	// served, which is why it has no cause.
	settledWithout := func(t *testing.T, f *journalFixture, reason leaseReason) *journalEntry {
		t.Helper()
		entry := f.entry("a lease")
		entry.secret = nil
		entry.settle(leaseUnknown, reason, f.clock.Now())
		require.NoError(t, f.journal.create(t.Context(), entry))
		return entry
	}
	settledNoState := func(t *testing.T, f *journalFixture) *journalEntry { return settledWithout(t, f, reasonNoState) }

	for name, reason := range map[string]leaseReason{"stated nothing": reasonNoState, "stated it unrevocable": reasonIssuerCannot} {
		t.Run("it is served again, and a host that finds it so owes it, where the issuer "+name, func(t *testing.T) {
			f := newJournalFixture(t)
			written := settledWithout(t, f, reason)
			notAfter := written.notAfter.Add(2 * time.Hour)

			require.NoError(t, f.journal.takeBack(t.Context(), written.operation, brought(), notAfter))

			read, err := f.journal.read(t.Context(), written.operation)
			require.NoError(t, err)
			defer read.wipe()
			require.Equal(t, leaseServing, read.state)
			require.Equal(t, reasonNone, read.reason)
			require.True(t, read.settled.IsZero())
			require.Equal(t, []byte("handle-that-a-renewal-stated"), read.secret.revocation)
			require.True(t, notAfter.Equal(read.notAfter))
			recovered, err := f.journal.recover(t.Context(), func(string) bool { return false })
			require.NoError(t, err)
			require.Equal(t, 1, recovered)
			require.Equal(t, map[string]leaseState{written.operation: leaseOwed}, f.states())
		})
	}
	t.Run("its last instant does not move back", func(t *testing.T) {
		f := newJournalFixture(t)
		written := settledNoState(t, f)

		require.NoError(t, f.journal.takeBack(t.Context(), written.operation, brought(), written.notAfter.Add(-time.Hour)))

		read, err := f.journal.read(t.Context(), written.operation)
		require.NoError(t, err)
		defer read.wipe()
		require.True(t, written.notAfter.Equal(read.notAfter))
	})
	for name, end := range map[string]struct {
		state  leaseState
		reason leaseReason
	}{
		"revoked":                    {leaseRevoked, reasonNone},
		"failed":                     {leaseFailed, reasonRefused},
		"not needed":                 {leaseNotNeeded, reasonNone},
		"unknown, the issuer cannot": {leaseUnknown, reasonIssuerCannot},
		"unknown, an issue that may have made it": {leaseUnknown, reasonAttemptUnknown},
	} {
		t.Run("an entry that is "+name+" is not taken back", func(t *testing.T) {
			f := newJournalFixture(t)
			written := f.served("a lease")
			f.settleAs(written.operation, end.state, end.reason)

			err := f.journal.takeBack(t.Context(), written.operation, brought(), written.notAfter.Add(time.Hour))

			require.ErrorIs(t, err, errLeaseSettled)
			read, err := f.journal.read(t.Context(), written.operation)
			require.NoError(t, err)
			require.Equal(t, end.state, read.state)
			require.Equal(t, end.reason, read.reason)
			require.Nil(t, read.secret)
		})
	}
	t.Run("a live entry has nothing to take back", func(t *testing.T) {
		f := newJournalFixture(t)
		written := f.served("a lease")

		err := f.journal.takeBack(t.Context(), written.operation, brought(), written.notAfter.Add(time.Hour))

		require.ErrorIs(t, err, errLeaseSettled)
		read, err := f.journal.read(t.Context(), written.operation)
		require.NoError(t, err)
		defer read.wipe()
		require.Equal(t, leaseServing, read.state)
		require.Equal(t, []byte(journalCanaryRevocation), read.secret.revocation, "what it holds is not replaced")
	})
	t.Run("the cap of live entries holds, and settling one makes room", func(t *testing.T) {
		f := newJournalFixture(t)
		f.journal.liveCap = 1
		live := f.served("a live lease")
		written := settledNoState(t, f)

		err := f.journal.takeBack(t.Context(), written.operation, brought(), written.notAfter)
		require.ErrorIs(t, err, errLeaseJournalFull)
		require.Equal(t, leaseUnknown, f.states()[written.operation], "it stays as it was")

		f.settleAs(live.operation, leaseRevoked, reasonNone)
		require.NoError(t, f.journal.takeBack(t.Context(), written.operation, brought(), written.notAfter))
		require.Equal(t, leaseServing, f.states()[written.operation])
	})
}
