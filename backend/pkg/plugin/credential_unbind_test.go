package plugin

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/keycustody"
)

// The removals that a removed connection leaves owed (credential_unbind.go): the list that they are written down on, which is a file with
// a form of its own beside the list of erasures owed, and what the host does with it, over a real store in a real state root and a
// custody that answers as the keychain does, with the plugin's process faked. The same through the real controller and a real plugin
// process is in credential_unbind_child_test.go.

// canonicalUnbind is the bytes of the list of these lines, in byte order and each once, made without the code that writes it, so that
// these tests do not share a mistake of it.
func canonicalUnbind(lines ...string) []byte {
	sorted := slices.Compact(slices.Sorted(slices.Values(lines)))
	return owedWithDigest(unbindTestHeader + strings.Join(append(sorted, ""), "\n"))
}

// removalLine is a line that the list may hold: the owner, and the id of a record of bindings that the number makes.
func removalLine(owner string, n int) string { return fmt.Sprintf("%s bind-%048x", owner, n) }

// removalOf is the line that the list holds for the record of the plugin's connection.
func removalOf(plugin, connection string) string {
	return plugin + " " + bindingRecordID(plugin, connection)
}

func TestAListOfRemovalsOwedHasOneForm(t *testing.T) {
	const want = "omniview-credentials-unbind 1\n" +
		"flux bind-000102030405060708090a0b0c0d0e0f1011121314151617\n" +
		"other bind-ffeeddccbbaa99887766554433221100ffeeddccbbaa9988\n" +
		"sha256 4f6e787f18cb8bfe275ff8d58f617fa8b4a75fc2bd51d57402f3b3cb10bf1a4b\n"
	lines := []string{
		"flux bind-000102030405060708090a0b0c0d0e0f1011121314151617",
		"other bind-ffeeddccbbaa99887766554433221100ffeeddccbbaa9988",
	}

	assert.Equal(t, want, string(encodeList(lines, unbindForm())), "what the host writes, byte for byte")
	assert.Equal(t, want, string(canonicalUnbind(lines[1], lines[0], lines[1])), "and what the helper of these tests makes, which shares no code with it")
	read, err := parseList([]byte(want), unbindForm())
	require.NoError(t, err)
	assert.Equal(t, lines, read)
	assert.True(t, validUnbindEntry(removalOf("flux", "a connection")), "and the line that the host makes for a record is one")
}

// Whatever the host puts on the list, and takes off it, the file is the form of the lines that are then on it, and a list that
// becomes empty is no file.
func TestWhatTheHostWritesIsTheFormOfTheLinesOnTheListOfRemovalsOwed(t *testing.T) {
	svc := appstate.NewTestService(t)
	list := &owedList{root: svc.RootDir(), fault: nil, unsynced: false, bindings: true}
	var owed []string

	for _, line := range []string{removalLine("zeta", 3), removalLine("alpha", 9), removalLine("a.b-c_d", 1), removalLine("alpha", 2), removalLine("alpha", 9)} {
		require.NoError(t, list.add(line))
		owed = append(owed, line)
		assert.Equal(t, canonicalUnbind(owed...), mustRead(t, filepath.Join(svc.Root(), unbindFile)), "after %s was added", line)
	}
	require.NoError(t, list.removeIf(func(line string) bool { return strings.HasPrefix(line, "alpha ") }))
	owed = slices.DeleteFunc(owed, func(line string) bool { return strings.HasPrefix(line, "alpha ") })
	assert.Equal(t, canonicalUnbind(owed...), mustRead(t, filepath.Join(svc.Root(), unbindFile)))
	require.NoError(t, list.removeIf(func(string) bool { return true }))
	assert.NoFileExists(t, filepath.Join(svc.Root(), unbindFile), "a list with nothing on it is not written: the file is removed")
	assert.NoFileExists(t, filepath.Join(svc.Root(), owedFile), "and the list of erasures owed was never touched")
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return data
}

// damagedRemovalLists are contents that a list of removals owed must not have, each damaged in one way, and most with the digest that
// fits what they hold, so that what is refused is what they say and not the digest.
func damagedRemovalLists() []damagedList {
	flux := canonicalUnbind(removalLine("flux", 1))
	longest := canonicalUnbind(longestRemovalLines()...)
	tooMany := make([]string, maxUnbind+1)
	for i := range tooMany {
		tooMany[i] = removalLine("p", i)
	}
	digestAt := len(flux) - (len(owedTestDigest) + owedDigestHex + 1)
	id := removalLine("flux", 1)[len("flux "):]
	return []damagedList{
		{"an empty file", nil},
		{"garbage", []byte("garbage")},
		{"a list in JSON", []byte(`{"version":1,"removals":["flux"]}` + "\n")},
		{"cut after the header", flux[:len(unbindTestHeader)]},
		{"cut inside a line", flux[:len(unbindTestHeader)+7]},
		{"cut inside the digest", flux[:len(flux)-10]},
		{"without its last line feed", flux[:len(flux)-1]},
		{"text after the digest", append(bytes.Clone(flux), "text"...)},
		{"a second list after the first", slices.Concat(flux, canonicalUnbind(removalLine("other", 1)))},
		{"another version", owedWithDigest("omniview-credentials-unbind 2\n" + removalLine("flux", 1) + "\n")},
		{"no header", owedWithDigest(removalLine("flux", 1) + "\n")},
		{"the header of the list of erasures owed", owedWithDigest(owedTestHeader + removalLine("flux", 1) + "\n")},
		{"the list of erasures owed that the host has always written", canonicalOwed("flux")},
		{"a bit turned in an id", turnedBit(flux, len(unbindTestHeader)+len("flux bind-")+3, 0)},
		{"a bit turned in the digest", turnedBit(flux, len(flux)-2, 0)},
		{"a digest that is not the list's", slices.Concat(flux[:digestAt], canonicalUnbind(removalLine("other", 1))[len(unbindTestHeader)+len(removalLine("other", 1))+1:])},
		{"a line with no owner", owedWithDigest(unbindTestHeader + " " + id + "\n")},
		{"a line with no id", owedWithDigest(unbindTestHeader + "flux \n")},
		{"a line with no space", owedWithDigest(unbindTestHeader + "flux" + id + "\n")},
		{"a line with two spaces", owedWithDigest(unbindTestHeader + "flux  " + id + "\n")},
		{"an owner of 129 bytes", owedWithDigest(unbindTestHeader + removalLine(strings.Repeat("a", credentialstore.MaxOwnerBytes+1), 1) + "\n")},
		{"an owner that is a path", owedWithDigest(unbindTestHeader + removalLine("../flux", 1) + "\n")},
		{"an owner with a NUL in it", owedWithDigest(unbindTestHeader + removalLine("flux\x00", 1) + "\n")},
		{"an id that is too short", owedWithDigest(unbindTestHeader + "flux " + id[:len(id)-1] + "\n")},
		{"an id that is too long", owedWithDigest(unbindTestHeader + "flux " + id + "0\n")},
		{"an id in capitals", owedWithDigest(unbindTestHeader + "flux bind-" + strings.ToUpper(fmt.Sprintf("%048x", 0xabcdef)) + "\n")},
		{"an id that is not hexadecimal", owedWithDigest(unbindTestHeader + "flux " + id[:len(id)-1] + "g\n")},
		{"the id of a credential", owedWithDigest(unbindTestHeader + "flux 01HZX0000000000000000000000\n")},
		{"lines out of order", owedWithDigest(unbindTestHeader + removalLine("other", 1) + "\n" + removalLine("flux", 1) + "\n")},
		{"a line named twice", owedWithDigest(unbindTestHeader + removalLine("flux", 1) + "\n" + removalLine("flux", 1) + "\n")},
		{"no line", canonicalUnbind()},
		{"more lines than a list holds", owedWithDigest(unbindTestHeader + strings.Join(tooMany, "\n") + "\n")},
		{"the line ends of another system", bytes.ReplaceAll(flux, []byte("\n"), []byte("\r\n"))},
		{"the longest list and a byte after it", append(bytes.Clone(longest), '\n')},
		{"a file many times larger than any list", bytes.Repeat(longest, 4)},
	}
}

// longestRemovalLines are the lines of the longest list there is: as many as a list holds, each as long as a line is.
func longestRemovalLines() []string {
	lines := make([]string, maxUnbind)
	for i := range lines {
		lines[i] = fmt.Sprintf("%0*d bind-%048x", credentialstore.MaxOwnerBytes, i, i)
	}
	return lines
}

func TestNothingButTheFormOfTheListOfRemovalsOwedIsOne(t *testing.T) {
	for _, damaged := range damagedRemovalLists() {
		t.Run(damaged.name, func(t *testing.T) {
			_, err := parseList(damaged.data, unbindForm())

			require.ErrorIs(t, err, ErrRemovalListUnusable)
			require.NotErrorIs(t, err, ErrOwedListUnreadable, "it is not told as the list of erasures is")
		})
	}
}

// A bit turned inside an id would owe the removal of another record, and one turned in the digest owes nothing wrong either: every bit
// of a list is turned, one at a time, and no file that results is a list.
func TestEverySingleBitTurnedInAListOfRemovalsOwedIsFound(t *testing.T) {
	valid := canonicalUnbind(removalLine("flux", 1), removalLine("other", 2))
	for index := range valid {
		for bit := range 8 {
			_, err := parseList(turnedBit(valid, index, bit), unbindForm())

			require.ErrorIs(t, err, ErrRemovalListUnusable, "byte %d, bit %d", index, bit)
		}
	}
}

// The two lists are two files and two forms: a list that a host wrote before this one had a second kind of line is read as it always was,
// and one is never taken for the other, so that neither can owe what the other says.
func TestTheListOfErasuresOwedIsReadAsItAlwaysWasAndNeitherListIsTakenForTheOther(t *testing.T) {
	erasures := canonicalOwed("flux", "other")
	removals := canonicalUnbind(removalLine("flux", 1))

	owners, err := parseOwed(erasures)
	require.NoError(t, err)
	assert.Equal(t, []string{"flux", "other"}, owners)
	_, err = parseList(erasures, unbindForm())
	require.ErrorIs(t, err, ErrRemovalListUnusable)
	_, err = parseOwed(removals)
	require.ErrorIs(t, err, ErrOwedListUnreadable)
	assert.NotEqual(t, owedFile, unbindFile)
	assert.False(t, strings.HasPrefix(unbindFile, owedFile), "the temporary file of the list of erasures is found by its prefix")
}

// The longest list is read, and a line more than it holds is not written.
func TestTheLongestListOfRemovalsOwedIsReadAndOneLineMoreIsNotWritten(t *testing.T) {
	svc := appstate.NewTestService(t)
	longest := canonicalUnbind(longestRemovalLines()...)
	require.Len(t, longest, maxUnbindBytes, "precondition: this is the longest list")
	require.NoError(t, os.WriteFile(filepath.Join(svc.Root(), unbindFile), longest, 0o600))
	list := &owedList{root: svc.RootDir(), fault: nil, unsynced: false, bindings: true}

	lines, err := list.read()

	require.NoError(t, err)
	require.Len(t, lines, maxUnbind)
	require.ErrorIs(t, list.add(removalLine("zzz", 1)), errOwedNotWritten)
	assert.Equal(t, longest, mustRead(t, filepath.Join(svc.Root(), unbindFile)), "and the list is as it was")
}

// keychainFixture is a host over a real store whose key custody is a keychain that a test locks.
func newKeychainFixture(t *testing.T) (*bindingFixture, *keychainCustody) {
	t.Helper()
	cf := newCredentialStoreFixtureFor(t)
	keychain := &keychainCustody{Custody: cf.custody, mu: sync.Mutex{}, locked: false, answers: false, dialogs: 0}
	f := &bindingFixture{t: t, cf: cf, custody: keychain, fakes: make(map[string]*credentialClientFake)}
	f.wire(cf.pm)
	return f, keychain
}

// removalFixture is a host whose plugin has a connection bound to two slots and another bound to one, and that has started again, so
// that nothing of the plugin's bindings is in memory, with the keychain locked or not.
type removalFixture struct {
	*bindingFixture
	keychain      *keychainCustody
	removed, kept string
	token, login  credentialhost.CredentialID
	other         credentialhost.CredentialID
}

func newRemovalFixture(t *testing.T, locked bool) *removalFixture {
	t.Helper()
	f, keychain := newKeychainFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	r := &removalFixture{
		bindingFixture: f, keychain: keychain, removed: bindingConnection("removed"), kept: bindingConnection("kept"),
		token: f.createToken(bindingPluginA, "secret-a"), login: f.createLogin(bindingPluginA), other: f.createToken(bindingPluginA, "secret-other"),
	}
	f.set(bindingPluginA, r.removed, api, r.token)
	f.set(bindingPluginA, r.removed, bindingSlotNarrow, r.login)
	f.set(bindingPluginA, r.kept, api, r.token)
	if locked {
		keychain.lock()
	}
	f.restart()
	keychain.forgetDialogs() // The start opens the store as a person's request would, which the host does not.
	return r
}

// holdsBinding says whether the store holds a record of bindings of the plugin A that names the connection, by a scan of what the store
// keeps: the connection is in the secret of the record, which is sealed, so that no file can be scanned for it.
func (r *removalFixture) holdsBinding(connection string) bool {
	return r.holdsBindingOf(bindingPluginA, connection)
}

func (r *removalFixture) holdsBindingOf(plugin, connection string) bool {
	r.t.Helper()
	store := r.cf.open(r.t, r.cf.custody)
	summaries, err := store.ListWithDamaged(r.t.Context(), plugin, credentialstore.KindBinding)
	require.NoError(r.t, err)
	holds := false
	for _, summary := range summaries {
		record, getErr := store.Get(r.t.Context(), summary.ID)
		require.NoError(r.t, getErr)
		holds = holds || bytes.Contains(record.Secret(), []byte(connection))
		record.Wipe()
	}
	return holds
}

// onList puts a fault in front of the list of removals owed, which is called before each step that changes a file, until the function
// that it returns is called.
func (r *removalFixture) onList(fault func(step string) error) func() {
	r.records.unbindMu.Lock()
	defer r.records.unbindMu.Unlock()
	list := r.records.unbindList()
	list.fault = fault
	return func() {
		r.records.unbindMu.Lock()
		defer r.records.unbindMu.Unlock()
		list.fault = nil
	}
}

// failListAt makes the list of removals owed fail at the step, as it does when the host dies there, until the function that it returns
// is called.
func (r *removalFixture) failListAt(step string) func() {
	return r.onList(func(at string) error {
		if at == step {
			return errors.New("the host died here")
		}
		return nil
	})
}

// logged says whether the host logged the message, and the fields that it logged it with, printed.
func (r *removalFixture) logged(message string) (string, bool) {
	for _, record := range r.cf.sink.Records() {
		if record.Message == message {
			return fmt.Sprint(record.Fields), true
		}
	}
	return "", false
}

// did says whether the host logged the message.
func (r *removalFixture) did(message string) bool {
	_, logged := r.logged(message)
	return logged
}

func (r *removalFixture) looseRemovals() int {
	r.records.unbindMu.Lock()
	defer r.records.unbindMu.Unlock()
	return len(r.records.loose)
}

// hinted says whether the host remembers, for this run, that the removal of the record of the plugin's connection is owed.
func (r *removalFixture) hinted(plugin, connection string) bool {
	r.pm.credentialBinds.mu.Lock()
	defer r.pm.credentialBinds.mu.Unlock()
	return r.pm.credentialBinds.owedLocked(plugin, connection)
}

// raiseDialog is raiseDialogIn for the records of this host.
func (r *removalFixture) raiseDialog() (<-chan struct{}, func()) {
	return raiseDialogIn(r.t, r.records)
}

// raiseDialogIn makes the next open of the store that a person's request makes (a context under which a keychain may prompt) wait inside
// the records, which hold their lock across that open, as the keychain's dialog does, until the person answers: the function that it
// returns is the answer, and the channel is closed when the dialog is raised.
func raiseDialogIn(t *testing.T, records *CredentialRecords) (<-chan struct{}, func()) {
	t.Helper()
	raised, answered := make(chan struct{}), make(chan struct{})
	var armed atomic.Bool
	armed.Store(true)
	inner := records.storeFor
	records.storeFor = func(ctx context.Context) (recordStore, error) {
		if keycustody.PromptsAllowed(ctx) && armed.CompareAndSwap(true, false) {
			close(raised)
			<-answered
		}
		return inner(ctx)
	}
	var once sync.Once
	answer := func() { once.Do(func() { close(answered) }) }
	t.Cleanup(answer)
	return raised, answer
}

// A connection is removed while the store cannot be read: the removal of its bindings is owed, written down where no store is needed,
// and made before anything reads the plugin's bindings, so that a connection created under the ID is not started on them while the
// store cannot be read, and starts with none when it can. The removal itself asks nothing of the store. The plugin's other connection is
// bound as it was, and the keychain was not asked to prompt.
func TestARemovalThatTheStoreCouldNotMakeIsOwedAndMadeBeforeTheNextReadOfTheBindings(t *testing.T) {
	r := newRemovalFixture(t, true)
	root := r.cf.svc.Root()
	r.probe = &registrationProbe{}

	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)

	require.Equal(t, []string{removalOf(bindingPluginA, r.removed)}, unbindOnDisk(t, root), "owed, and written down with no use of the store")
	requireNoCredentialFileHolds(t, root, storedSentinel)
	require.Zero(t, r.probe.calls.Load(), "the removal asked nothing of the store")
	require.Empty(t, r.said(), "so nothing failed, and the host says nothing")
	require.False(t, r.pm.BindsCredentialSources(bindingPluginA, r.removed))
	require.ErrorIs(t, r.attach(bindingPluginA, r.removed, 0), resource.ErrCredentialStoreUnreadable,
		"a connection created under the ID is not started on what the removed one was bound to")
	require.NotContains(t, r.said(), storedSentinel, "and the refusal names no connection")
	require.True(t, r.holdsBinding(r.removed), "the record is still in the store, which nothing could read")

	r.keychain.unlock()
	require.NoError(t, r.attach(bindingPluginA, r.removed, 0))
	require.Empty(t, r.attached(bindingPluginA)[0].slots, "it starts with none of what the removed connection was bound to")
	require.False(t, r.holdsBinding(r.removed), "the record is gone")
	require.Empty(t, unbindOnDisk(t, root), "and nothing is owed")
	require.NoError(t, r.attach(bindingPluginA, r.kept, 0))
	require.Equal(t, []string{api}, r.attached(bindingPluginA)[1].slots, "the other connection is bound as it was")
	require.Zero(t, r.keychain.raised(), "and the keychain was not asked to prompt")
}

// What is owed is made by whatever reads the plugin's bindings first when the store can be read, a start of any of its connections as
// well as the start of the host, so that the record is gone before anything can read it.
func TestAnOwedRemovalIsMadeByTheFirstReadOfThePluginsBindingsThatTheStoreAllows(t *testing.T) {
	for name, read := range map[string]func(*testing.T, *removalFixture){
		"a start of another connection": func(t *testing.T, r *removalFixture) { require.NoError(t, r.attach(bindingPluginA, r.kept, 0)) },
		"a listing of the bindings":     func(_ *testing.T, r *removalFixture) { _ = r.listed(bindingPluginA, "") },
		"the start of the host":         func(t *testing.T, r *removalFixture) { r.pm.settleOwedAtStart(t.Context()) },
		"a listing of every kind of record": func(t *testing.T, r *removalFixture) {
			view, err := r.records.OwnerView(t.Context(), bindingPluginA)
			require.NoError(t, err)
			_, err = view.List(t.Context(), "")
			require.NoError(t, err)
		},
		"a listing of one connection's bindings": func(_ *testing.T, r *removalFixture) { _ = r.listed(bindingPluginA, r.kept) },
		"a change of another binding": func(_ *testing.T, r *removalFixture) {
			r.set(bindingPluginA, r.kept, bindingSlotNarrow, r.login)
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRemovalFixture(t, true)
			r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)
			r.restart() // The host starts again with the keychain locked: what is owed is on the disk, and nothing is in memory.
			r.keychain.forgetDialogs()
			r.keychain.unlock()

			read(t, r)

			require.False(t, r.holdsBinding(r.removed))
			require.Empty(t, unbindOnDisk(t, r.cf.svc.Root()))
			require.Zero(t, r.keychain.raised())
		})
	}
}

// The start of the host settles what is owed when the store can be read, leaves it when it cannot, and never lets the keychain prompt
// for it; what could not be settled is not logged as a failure, as an erasure owed that the store cannot make is not.
func TestTheStartOfTheHostSettlesAnOwedRemovalWhenItCanAndNeverPrompts(t *testing.T) {
	r := newRemovalFixture(t, true)
	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)

	r.pm.settleOwedAtStart(t.Context())

	require.Equal(t, []string{removalOf(bindingPluginA, r.removed)}, unbindOnDisk(t, r.cf.svc.Root()), "a locked keychain leaves it owed")
	require.False(t, r.did(startupSettleFailed))
	require.False(t, r.did(removalsNotSettledAtStart))
	r.keychain.unlock()
	r.pm.settleOwedAtStart(t.Context())
	require.Empty(t, unbindOnDisk(t, r.cf.svc.Root()))
	require.False(t, r.holdsBinding(r.removed))
	require.Zero(t, r.keychain.raised())
}

// A person's set of a binding for the ID that is owed a removal makes the removal first, and binds the new credential alone: what the
// removed connection was bound to is not merged with it. A person's request may prompt, and the removal is made under it.
func TestASetOfABindingForAnIDOwedARemovalMakesTheRemovalFirstAndBindsTheNewCredentialAlone(t *testing.T) {
	for name, personAnswers := range map[string]bool{"the keychain was unlocked meanwhile": false, "the person unlocks the keychain for it": true} {
		t.Run(name, func(t *testing.T) {
			r := newRemovalFixture(t, true)
			r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)
			if personAnswers {
				r.keychain.answers = true
			} else {
				r.keychain.unlock()
			}

			r.set(bindingPluginA, r.removed, api, r.other)

			require.Equal(t, []CredentialBinding{{Plugin: bindingPluginA, Connection: r.removed, Slot: api, Credential: r.other}},
				r.listed(bindingPluginA, r.removed), "the connection is bound to the new credential and to nothing else")
			require.Empty(t, unbindOnDisk(t, r.cf.svc.Root()))
			require.Equal(t, map[string]credentialhost.CredentialID{api: r.other}, r.table(bindingPluginA, r.removed))
			if personAnswers {
				require.Equal(t, 1, r.keychain.raised(), "the person was asked once")
			} else {
				require.Zero(t, r.keychain.raised())
			}
		})
	}
}

// The table of the plugin's bindings was read before the removal, so that no read of the records comes before the write of the binding:
// the write makes the removal first all the same, and binds the new credential alone.
func TestTheWriteOfABindingForAnIDOwedARemovalMakesTheRemovalFirstWhenTheTableWasRead(t *testing.T) {
	r := newRemovalFixture(t, false)
	root := r.cf.svc.Root()
	require.NoError(t, r.attach(bindingPluginA, r.kept, 0), "the plugin's bindings are read")
	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)
	require.Equal(t, []string{removalOf(bindingPluginA, r.removed)}, unbindOnDisk(t, root))
	require.True(t, r.holdsBinding(r.removed), "the removal left the record to the next read")

	r.set(bindingPluginA, r.removed, api, r.other)

	require.Equal(t, []CredentialBinding{{Plugin: bindingPluginA, Connection: r.removed, Slot: api, Credential: r.other}},
		r.listed(bindingPluginA, r.removed), "the connection is bound to the new credential and to nothing else")
	require.Empty(t, unbindOnDisk(t, root))
}

// A start that settles what was owed when it began releases that and no more: a removal that is written down while it runs keeps its hint
// until its own record is removed, so that a later start of that ID has it made first, and is refused while it cannot be.
func TestAStartThatSettlesARemovalReleasesOnlyWhatWasOwedWhenItBegan(t *testing.T) {
	r := newRemovalFixture(t, false)
	require.NoError(t, r.attach(bindingPluginA, r.kept, 0), "the plugin's bindings are read")
	hooked := r.hooked()
	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)
	require.True(t, r.hinted(bindingPluginA, r.removed))
	later := bindingConnection("later")
	hooked.hookDelete(func(_ string, next func() error) error {
		r.pm.credentialBinds.owe(bindingPluginA, later) // Another removal is written down and remembered while the settlement runs.
		return next()
	})

	require.NoError(t, r.attach(bindingPluginA, r.removed, 1))

	require.False(t, r.hinted(bindingPluginA, r.removed), "what the settlement covered is released")
	require.True(t, r.hinted(bindingPluginA, later), "and what was written down while it ran is not")
}

// A start of an ID whose removal something else has made since is not refused while the store cannot be read: nothing is owed, the
// records say so from the list and from memory, and the store is not asked. What the host remembers of the removal is let go.
func TestAStartOfAnIDWhoseRemovalWasSettledElsewhereIsNotRefusedWhileTheStoreCannotBeRead(t *testing.T) {
	r := newRemovalFixture(t, false)
	require.NoError(t, r.attach(bindingPluginA, r.kept, 0), "the plugin's bindings are read")
	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)
	require.True(t, r.hinted(bindingPluginA, r.removed))
	require.Empty(t, r.listed(bindingPluginA, r.removed), "the next read of the plugin's bindings made the removal")
	require.Empty(t, unbindOnDisk(t, r.cf.svc.Root()))
	r.openErr = errors.New("the store cannot be had now")
	r.probe = &registrationProbe{}

	require.NoError(t, r.attach(bindingPluginA, r.removed, 0), "the start is not refused for a removal that nothing owes")

	require.Empty(t, r.attached(bindingPluginA)[1].slots, "the removed connection's ID starts with none")
	require.Zero(t, r.probe.calls.Load(), "and the store was not asked")
	require.False(t, r.hinted(bindingPluginA, r.removed), "the host no longer remembers the removal")
}

// A removal is remembered only once it is written down: while the list is written it is not, so that a settlement that covers what was
// remembered covers this removal as well.
func TestARemovalIsRememberedOnlyOnceItIsWrittenDown(t *testing.T) {
	r := newRemovalFixture(t, true)
	var rememberedWhileWriting []bool
	r.onList(func(step string) error {
		if step == owedStepDirSync {
			rememberedWhileWriting = append(rememberedWhileWriting, r.hinted(bindingPluginA, r.removed))
		}
		return nil
	})

	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)

	require.NotEmpty(t, rememberedWhileWriting)
	require.False(t, rememberedWhileWriting[0], "it is not remembered while it is being written")
	require.True(t, r.hinted(bindingPluginA, r.removed), "and it is remembered when it is")
}

// A host that dies after it wrote the removal down and before the record was removed has the removal made when it starts again; the
// removal itself never touched the store.
func TestARemovalThatTheHostDiedBeforeMakingIsMadeWhenItStartsAgain(t *testing.T) {
	r := newRemovalFixture(t, false)
	root := r.cf.svc.Root()
	r.probe = &registrationProbe{}

	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)

	require.Equal(t, []string{removalOf(bindingPluginA, r.removed)}, unbindOnDisk(t, root), "the obligation was written down")
	require.Zero(t, r.probe.calls.Load(), "with no use of the store")
	require.True(t, r.holdsBinding(r.removed), "and the record was still there")
	r.restart()
	r.pm.settleOwedAtStart(t.Context())
	require.Empty(t, unbindOnDisk(t, root))
	require.False(t, r.holdsBinding(r.removed))
	require.NoError(t, r.attach(bindingPluginA, r.removed, 0))
	require.Empty(t, r.attached(bindingPluginA)[0].slots)
	require.NoError(t, r.attach(bindingPluginA, r.kept, 0))
	require.Equal(t, []string{api}, r.attached(bindingPluginA)[1].slots, "and the other connection is bound as it was")
}

// requireRemovalListUnusable requires that err is the refusal of a list of removals that cannot be used, and that the frontend is told
// it by the words of its own: the store can be used, and it is not told as one that cannot.
func requireRemovalListUnusable(t *testing.T, err error, msgAndArgs ...any) {
	t.Helper()
	require.ErrorIs(t, err, ErrRemovalListUnusable, msgAndArgs...)
	require.NotErrorIs(t, err, ErrCredentialsUnavailable, "it is not told as a store that cannot be used")
	app := asAppError(t, frontendError(err))
	require.Equal(t, apperror.CodeCredentialRemovalListUnusable, app.Code)
	require.Equal(t, apperror.TypeCredentialStoreUnavailable, app.Type)
	require.NotContains(t, app.Detail, "store cannot be", "the sentence does not say that the store cannot be used or read")
}

// A host that dies after it removed the record and before it ended the obligation leaves a duplicate: the next use of the plugin's bindings
// settles it first, and finds nothing to remove, so that it can never remove what a connection of the same ID was bound to afterwards.
// Until it can be taken off the list nothing reads or writes the plugin's bindings, and what is told is that the list cannot be used.
func TestAnObligationThatStaysAfterItsRecordWasRemovedIsAHarmlessDuplicate(t *testing.T) {
	r := newRemovalFixture(t, false)
	root := r.cf.svc.Root()
	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)
	restore := r.failListAt(owedStepRemove) // The host dies between the removal of the record and the end of the obligation.

	_, err := r.pm.CredentialBindings(t.Context(), bindingPluginA, "")

	requireRemovalListUnusable(t, err, "the read that settled it is told that the list cannot be used")
	require.False(t, r.holdsBinding(r.removed), "the record is removed")
	require.Equal(t, []string{removalOf(bindingPluginA, r.removed)}, unbindOnDisk(t, root), "and the obligation is still on the list")
	_, err = r.pm.SetCredentialBinding(t.Context(), bindingPluginA, r.removed, api, r.other, BindingApplyAtNextStart)
	requireRemovalListUnusable(t, err, "while it cannot be taken off the list nothing is written over the record that it names")
	require.False(t, r.holdsBinding(r.removed))
	restore()

	r.set(bindingPluginA, r.removed, api, r.other)

	require.Empty(t, unbindOnDisk(t, root))
	r.restart()
	r.pm.settleOwedAtStart(t.Context())
	require.Equal(t, []CredentialBinding{{Plugin: bindingPluginA, Connection: r.removed, Slot: api, Credential: r.other}},
		r.listed(bindingPluginA, r.removed), "the new binding is not removed by what was owed for the old one")
}

// A removal that cannot be written down (whichever step of the write fails, and whatever is left of it on the disk is a whole list) is kept
// for the run: the host says so by a fixed reason, refuses a start of the ID while it cannot be made, and writes it down when it can.
func TestARemovalThatCannotBeWrittenDownIsKeptForTheRunAndRefusesTheStartOfItsIDUntilItIsMade(t *testing.T) {
	for _, step := range []string{owedStepCreate, owedStepWrite, owedStepSync, owedStepRename, owedStepDirSync} {
		t.Run(step, func(t *testing.T) {
			r := newRemovalFixture(t, true)
			root := r.cf.svc.Root()
			restore := r.failListAt(step)

			r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)
			restore()

			require.True(t, r.did(bindingRemovalNotRecorded), "the host says that it could not write it down")
			require.NotContains(t, r.said(), storedSentinel)
			require.False(t, r.pm.BindsCredentialSources(bindingPluginA, r.removed))
			_ = unbindOnDisk(t, root) // What is there, if anything, is a whole list.
			require.ErrorIs(t, r.attach(bindingPluginA, r.removed, 0), resource.ErrCredentialStoreUnreadable)
			require.Equal(t, []string{removalOf(bindingPluginA, r.removed)}, unbindOnDisk(t, root), "the refused start wrote it down")
			require.Zero(t, r.looseRemovals())

			r.keychain.unlock()
			require.NoError(t, r.attach(bindingPluginA, r.removed, 0))
			require.Empty(t, r.attached(bindingPluginA)[0].slots)
			require.False(t, r.holdsBinding(r.removed))
			require.Empty(t, unbindOnDisk(t, root))
		})
	}
}

// A removal that could not be written down, while the store can be read, is made by the next read of the plugin's bindings from what was
// kept for the run: the record goes, and nothing is left on the disk.
func TestARemovalThatCouldNotBeWrittenDownIsMadeByTheNextReadWhenTheStoreCanBeRead(t *testing.T) {
	r := newRemovalFixture(t, false)
	restore := r.failListAt(owedStepCreate)

	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)
	restore()

	require.True(t, r.did(bindingRemovalNotRecorded))
	require.Equal(t, 1, r.looseRemovals())
	require.True(t, r.holdsBinding(r.removed))
	require.Empty(t, r.listed(bindingPluginA, r.removed))
	require.False(t, r.holdsBinding(r.removed))
	require.Zero(t, r.looseRemovals())
	require.Empty(t, unbindOnDisk(t, r.cf.svc.Root()))
	require.NoError(t, r.attach(bindingPluginA, r.removed, 0))
	require.Empty(t, r.attached(bindingPluginA)[0].slots)
}

// A list that stays unwritable until the store can be read still has the removal made, from what was kept for the run: the record goes, and
// nothing is ever written.
func TestARemovalThatCannotBeWrittenDownIsMadeFromMemoryWhenTheListStaysUnwritable(t *testing.T) {
	r := newRemovalFixture(t, true)
	restore := r.failListAt(owedStepCreate)
	defer restore()
	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)
	require.ErrorIs(t, r.attach(bindingPluginA, r.removed, 0), resource.ErrCredentialStoreUnreadable)
	require.Equal(t, 1, r.looseRemovals())
	r.keychain.unlock()

	require.NoError(t, r.attach(bindingPluginA, r.removed, 0))

	require.Empty(t, r.attached(bindingPluginA)[0].slots)
	require.False(t, r.holdsBinding(r.removed))
	require.Zero(t, r.looseRemovals())
	require.NoFileExists(t, filepath.Join(r.cf.svc.Root(), unbindFile))
}

// What a plugin is owed for its bindings ends with its records: when it is uninstalled, when the installation that never committed
// rolls back, and when an erasure that was owed is settled; what another plugin is owed stays.
func TestWhatAPluginIsOwedForItsBindingsEndsWithItsRecordsAndWhatAnotherIsOwedStays(t *testing.T) {
	const other = bindingPluginB
	setup := func(t *testing.T) *removalFixture {
		t.Helper()
		f, keychain := newKeychainFixture(t)
		f.install(bindingPluginA, bindingInventory(bindingPluginA))
		f.install(other, bindingInventory(other))
		f.set(bindingPluginA, bindingConnection("a"), api, f.createToken(bindingPluginA, "secret-a"))
		f.set(other, bindingConnection("b"), api, f.createToken(other, "secret-b"))
		keychain.lock()
		f.restart()
		keychain.forgetDialogs()
		r := &removalFixture{bindingFixture: f, keychain: keychain, removed: bindingConnection("a"), kept: bindingConnection("b")}
		f.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, bindingConnection("a"))
		f.pm.ForgetCredentialBindings(t.Context(), other, bindingConnection("b"))
		require.Len(t, unbindOnDisk(t, f.cf.svc.Root()), 2)
		return r
	}
	remaining := []string{removalOf(other, bindingConnection("b"))}

	t.Run("an uninstall", func(t *testing.T) {
		r := setup(t)
		r.keychain.unlock()

		_, err := r.pm.UninstallPlugin(bindingPluginA)

		require.NoError(t, err)
		require.Equal(t, remaining, unbindOnDisk(t, r.cf.svc.Root()))
		require.False(t, r.hinted(bindingPluginA, bindingConnection("a")), "what the host remembers of it goes with the plugin's records")
		require.True(t, r.hinted(bindingPluginB, bindingConnection("b")), "and what it remembers of another plugin's does not")
	})
	t.Run("the rollback of an installation", func(t *testing.T) {
		r := setup(t)
		r.keychain.unlock()

		require.NoError(t, r.pm.eraseFailedInstall(t.Context(), bindingPluginA))

		require.Equal(t, remaining, unbindOnDisk(t, r.cf.svc.Root()))
	})
	t.Run("the settlement of an erasure that was owed", func(t *testing.T) {
		r := setup(t)
		require.NoError(t, r.pm.oweFailedInstall(t.Context(), bindingPluginA, errors.New("the candidate could not be stopped")))
		require.Equal(t, []string{bindingPluginA}, owedOnDisk(t, r.cf.svc.Root()))
		require.Len(t, unbindOnDisk(t, r.cf.svc.Root()), 2, "nothing was erased yet, and nothing that was owed has ended")
		r.keychain.unlock()

		require.NoError(t, r.pm.settleOwedBeforeInstall(t.Context(), bindingPluginA))

		require.Empty(t, owedOnDisk(t, r.cf.svc.Root()))
		require.Equal(t, remaining, unbindOnDisk(t, r.cf.svc.Root()))
	})
	t.Run("an obligation that could not be kept on the list", func(t *testing.T) {
		r := setup(t)
		r.keychain.unlock()
		restore := r.failListAt(owedStepCreate) // The list cannot be rewritten, which is the one thing that an uninstall does not need.
		defer restore()

		_, err := r.pm.UninstallPlugin(bindingPluginA)

		require.NoError(t, err, "the uninstall is not held up by it: the obligation is a duplicate that no record answers to")
		require.Len(t, unbindOnDisk(t, r.cf.svc.Root()), 2)
		restore()
		r.pm.settleOwedAtStart(t.Context())
		require.Empty(t, unbindOnDisk(t, r.cf.svc.Root()), "and the start settles it, with the other plugin's, which had a record to remove")
		require.False(t, r.holdsBindingOf(other, bindingConnection("b")))
	})
}

// A list that cannot be relied on refuses the reads and writes of the records of bindings of every plugin, and nothing else: the
// credentials, a start whose plugin's bindings were read, the uninstall. It is told by an error and a code of its own, and not as a
// store that cannot be read. The host never repairs or removes it, and the reset of the store ends it.
func TestAListOfRemovalsOwedThatCannotBeReliedOnRefusesTheBindingsOfEveryPluginAndNothingElse(t *testing.T) {
	r := newRemovalFixture(t, false)
	root := r.cf.svc.Root()
	r.install(bindingPluginB, bindingInventory(bindingPluginB))
	require.NoError(t, r.attach(bindingPluginA, r.kept, 0), "the plugin's bindings were read, while the list could be relied on")
	damaged := []byte("not a list")
	require.NoError(t, os.WriteFile(filepath.Join(root, unbindFile), damaged, 0o600))

	_, err := r.pm.CredentialBindings(t.Context(), bindingPluginA, "")
	requireRemovalListUnusable(t, err, "the bindings of the plugin cannot be listed")
	_, err = r.pm.SetCredentialBinding(t.Context(), bindingPluginA, r.kept, bindingSlotNarrow, r.login, BindingApplyAtNextStart)
	requireRemovalListUnusable(t, err, "or changed")
	startErr := r.attach(bindingPluginB, "any", 0)
	require.ErrorIs(t, startErr, resource.ErrCredentialRemovalListUnusable, "and no start reads the bindings of another plugin, and is told why")
	require.NotErrorIs(t, startErr, resource.ErrCredentialStoreUnreadable, "not as a store that cannot be read: it can")
	refused, logged := r.logged("credential bindings of a plugin could not be read, so the start of its connection is refused")
	require.True(t, logged, "the refused start is logged")
	require.Contains(t, refused, owedReasonRemovalListUnusable, "by the fixed reason of that list, and not as a store that cannot be used")

	require.NoError(t, r.attach(bindingPluginA, r.kept, 1), "a start that reads no binding is not held up")
	require.NoError(t, r.attach(bindingPluginA, "unbound", 0))
	_ = r.createToken(bindingPluginA, "another")
	infos, err := r.pm.StoredCredentials().List(t.Context(), bindingPluginA)
	require.NoError(t, err, "nor are the credentials")
	require.NotEmpty(t, infos)

	r.pm.settleOwedAtStart(t.Context())
	fields, logged := r.logged(removalsNotSettledAtStart)
	require.True(t, logged, "the start of the host says that it could not settle the removals")
	require.Contains(t, fields, owedReasonRemovalListUnusable)
	require.False(t, r.did(startupSettleFailed), "and does not say that an erasure could not be settled")

	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.kept)
	fields, logged = r.logged(bindingRemovalNotRecorded)
	require.True(t, logged, "a removal says that it could not be written down")
	require.Contains(t, fields, owedReasonRemovalListUnusable, "and why, by a fixed reason")
	require.Equal(t, 1, r.looseRemovals(), "it is kept for the run")
	require.True(t, r.holdsBinding(r.kept), "and its record stays where nothing reads it, as no read of a binding is allowed")
	_, err = r.pm.UninstallPlugin(bindingPluginA)
	require.NoError(t, err, "the uninstall is not held up by it")
	require.Equal(t, damaged, mustRead(t, filepath.Join(root, unbindFile)), "the host never repairs or removes the list")

	require.NoError(t, r.records.EndOwedBindingRemovals(), "the reset of the store is what ends it")
	require.NoFileExists(t, filepath.Join(root, unbindFile))
	require.NoError(t, r.attach(bindingPluginB, "any", 0))
}

// The reset of the store ends every removal that is owed, those on the list and those kept for the run.
func TestTheResetOfTheStoreEndsEveryRemovalOwed(t *testing.T) {
	r := newRemovalFixture(t, true)
	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)
	restore := r.failListAt(owedStepCreate)
	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.kept)
	restore()
	require.Len(t, unbindOnDisk(t, r.cf.svc.Root()), 1)
	require.Equal(t, 1, r.looseRemovals())

	require.NoError(t, r.records.EndOwedBindingRemovals())

	require.Empty(t, unbindOnDisk(t, r.cf.svc.Root()))
	require.Zero(t, r.looseRemovals())
	require.NoError(t, r.records.EndOwedBindingRemovals(), "and a reset that finds nothing owed is not an error")
}

// The file that the removals look for to tell whether the store may hold a record is the store's own.
func TestTheStoreFileThatTheRemovalsLookForIsTheStoresOwn(t *testing.T) {
	f, _ := newKeychainFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	require.False(t, f.records.storeMayHoldRecords(), "a state root with no store file holds no record")

	f.createToken(bindingPluginA, "secret-a")

	require.FileExists(t, filepath.Join(f.cf.svc.Root(), storeFileName))
	require.Equal(t, credentialStoreFile, storeFileName)
	require.True(t, f.records.storeMayHoldRecords())
}

// onListFault fails the test when the list of removals owed is written.
func (f *bindingFixture) onListFault(t *testing.T) {
	t.Helper()
	f.records.unbindMu.Lock()
	defer f.records.unbindMu.Unlock()
	f.records.unbindList().fault = func(step string) error {
		t.Errorf("the list of removals owed was written (%s)", step)
		return nil
	}
}

// A host that bound nothing, or whose store has no file, or that knows the connection to be bound to nothing, writes nothing and asks
// nothing of the store for the removal of a connection, whether or not the plugin's bindings were read.
func TestNothingIsWrittenOrAskedForTheRemovalOfAConnectionThatHasNothingBound(t *testing.T) {
	f, _ := newKeychainFixture(t)
	root := f.cf.svc.Root()
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	f.onListFault(t)
	f.probe = &registrationProbe{}

	f.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, bindingConnection("never-bound"))

	require.Equal(t, []string{credentialLockFile}, credentialFilesOf(t, root), "the store has no file, and nothing was made")
	require.NoFileExists(t, filepath.Join(root, unbindFile))
	require.Zero(t, f.probe.calls.Load(), "the table was not read, and the store was not asked about it either")
	f.probe = nil

	f.set(bindingPluginA, bindingConnection("bound"), api, f.createToken(bindingPluginA, "secret-a"))
	require.NoError(t, f.attach(bindingPluginA, "unbound", 0))
	f.probe = &registrationProbe{}

	f.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, "unbound")

	require.Zero(t, f.probe.calls.Load(), "the table knows that nothing is bound to it, so the store is not asked")
	require.NoFileExists(t, filepath.Join(root, unbindFile))
	require.Equal(t, []string{credentialStoreFile, credentialLockFile}, credentialFilesOf(t, root))
}

// A removal is skipped only when the host knows that the plugin holds no record of bindings (knowsNoBindings), which it learned from the
// listing that it made when it started and keeps current by the writes and the ends of an owner's records: with the listing made, a plugin
// that holds none owes nothing when a connection of it is removed, with a store file present and the keychain locked since, and a plugin
// that holds one owes the removal. When the listing could not be made the host does not know, and every removal is written down, a
// plugin that does not declare the credential capability among them.
func TestARemovalIsSkippedOnlyWhenTheHostKnowsThatThePluginHoldsNoRecordOfBindings(t *testing.T) {
	const plain = "plain-plugin"
	t.Run("the listing was made", func(t *testing.T) {
		r := newRemovalFixture(t, false)
		installLoadedUIPluginAs(t, r.pm, plain)
		r.pm.settleOwedAtStart(t.Context())
		r.probe = &registrationProbe{}

		r.pm.ForgetCredentialBindings(t.Context(), plain, "any-connection")

		require.NoFileExists(t, filepath.Join(r.cf.svc.Root(), unbindFile), "the store has a file, and the plugin holds no record in it")
		require.False(t, r.hinted(plain, "any-connection"))
		require.Empty(t, r.said(), "and the host says nothing")
		require.False(t, r.did(bindingRemovalNotRecorded))
		require.Zero(t, r.probe.calls.Load())
		r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)
		require.Equal(t, []string{removalOf(bindingPluginA, r.removed)}, unbindOnDisk(t, r.cf.svc.Root()), "while a plugin that holds one owes the removal")
	})
	t.Run("the listing could not be made", func(t *testing.T) {
		r := newRemovalFixture(t, true)
		installLoadedUIPluginAs(t, r.pm, plain)
		r.pm.settleOwedAtStart(t.Context()) // the keychain is locked: the store gives no listing

		r.pm.ForgetCredentialBindings(t.Context(), plain, "any-connection")

		require.Equal(t, []string{removalOf(plain, "any-connection")}, unbindOnDisk(t, r.cf.svc.Root()), "the host does not know, so the removal is written down")
	})
	t.Run("a binding is written, and an owner's records are ended", func(t *testing.T) {
		r := newRemovalFixture(t, false)
		r.install(bindingPluginB, bindingInventory(bindingPluginB))
		r.pm.settleOwedAtStart(t.Context())
		require.True(t, r.records.knowsNoBindings(bindingPluginB), "it held none when the host started")
		connection := bindingConnection("late")
		r.set(bindingPluginB, connection, api, r.createToken(bindingPluginB, "secret-b"))
		require.False(t, r.records.knowsNoBindings(bindingPluginB), "a write of a binding makes it one that holds a record")

		r.pm.ForgetCredentialBindings(t.Context(), bindingPluginB, connection)

		require.Equal(t, []string{removalOf(bindingPluginB, connection)}, unbindOnDisk(t, r.cf.svc.Root()))
		r.keychain.unlock()
		_, err := r.pm.UninstallPlugin(bindingPluginB)
		require.NoError(t, err)
		require.True(t, r.records.knowsNoBindings(bindingPluginB), "an uninstall ends its records, and the host knows it holds none")
	})
}

// A plugin whose newer version dropped the credential capability keeps the records of bindings of the version before: when one of its
// connections is removed in that version, and a later version declares the capability again, the connection that is created under the ID
// starts with none of them. The capability that the plugin declares now is no part of whether the removal is owed.
func TestAConnectionRemovedWhileItsPluginDeclaredNoCredentialCapabilityStillLosesItsBindings(t *testing.T) {
	r := newRemovalFixture(t, false)
	r.pm.settleOwedAtStart(t.Context())
	restore := r.declareCapabilities(bindingPluginA, nil)

	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)

	require.Equal(t, []string{removalOf(bindingPluginA, r.removed)}, unbindOnDisk(t, r.cf.svc.Root()), "the removal is owed all the same")
	restore() // a later version declares the capability again
	require.NoError(t, r.attach(bindingPluginA, r.removed, 0), "the connection that is created under the ID")
	require.Empty(t, r.attached(bindingPluginA)[0].slots, "starts with none of what the removed one was bound to")
	require.False(t, r.holdsBinding(r.removed))
}

// declareCapabilities changes the capabilities that the manager's record of the plugin declares, and returns what puts them back.
func (r *removalFixture) declareCapabilities(plugin string, capabilities []string) func() {
	r.t.Helper()
	r.pm.recordsMu.Lock()
	defer r.pm.recordsMu.Unlock()
	record := r.pm.records[plugin]
	require.NotNil(r.t, record, "the manager holds a record of the plugin")
	previous := record.Metadata.Capabilities
	record.Metadata.Capabilities = capabilities
	return func() {
		r.pm.recordsMu.Lock()
		defer r.pm.recordsMu.Unlock()
		record.Metadata.Capabilities = previous
	}
}

// A connection that is removed while the store can be read has its record removed by the next read of the plugin's bindings, and the
// removal leaves nothing owed after that: the connection that is created under the ID starts with none.
func TestAConnectionRemovedWhileTheStoreCanBeReadHasItsRecordRemovedByTheNextReadAndLeavesNothingOwed(t *testing.T) {
	r := newRemovalFixture(t, false)

	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)

	require.Equal(t, []string{removalOf(bindingPluginA, r.removed)}, unbindOnDisk(t, r.cf.svc.Root()), "it is written down, and the store was not asked")
	require.True(t, r.holdsBinding(r.removed))
	require.Empty(t, r.said())
	require.Empty(t, r.listed(bindingPluginA, r.removed), "the next read of the plugin's bindings makes it")
	require.False(t, r.holdsBinding(r.removed))
	require.NoFileExists(t, filepath.Join(r.cf.svc.Root(), unbindFile))
	require.NoError(t, r.attach(bindingPluginA, r.removed, 0))
	require.Empty(t, r.attached(bindingPluginA)[0].slots)
}

// A person's keychain dialog holds the credential records for as long as it is open, for any plugin. The removal of a connection is not
// held up by it: it asks nothing of the store, so that it returns, and what it owes is on the disk before the dialog is answered, which
// a host that quits then does not lose. The next read settles it, once the person has answered.
func TestTheRemovalOfAConnectionIsNotHeldUpByAPersonsKeychainDialogAndIsOnTheDiskBeforeItIsAnswered(t *testing.T) {
	r := newRemovalFixture(t, true)
	r.keychain.answers = true
	raised, answer := r.raiseDialog()
	listed := make(chan error, 1)
	go func() {
		_, err := r.pm.CredentialBindings(t.Context(), bindingPluginA, r.removed)
		listed <- err
	}()
	receive(t, raised, "the dialog of the person's request")
	removed := make(chan struct{})

	go func() {
		r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)
		close(removed)
	}()

	receive(t, removed, "the removal of the connection, while the dialog is open")
	require.Equal(t, []string{removalOf(bindingPluginA, r.removed)}, unbindOnDisk(t, r.cf.svc.Root()))
	answer()
	require.NoError(t, receive(t, listed, "the listing that the person asked for"), "the removal was settled by the read that waited for the dialog")
	require.Empty(t, r.listed(bindingPluginA, r.removed))
	require.Empty(t, unbindOnDisk(t, r.cf.svc.Root()))
	require.False(t, r.holdsBinding(r.removed))
}

// What the removal needs is the list's lock, the table's and the connection's: it needs neither the records' lock, nor the gate of the
// writes, nor the turn that the starts take to read the records, which what a person's request or a start holds across a store call.
func TestTheRemovalOfAConnectionNeedsNeitherTheRecordsLockNorTheGateOfTheWritesNorTheTurnOfTheStarts(t *testing.T) {
	r := newRemovalFixture(t, true)
	require.NoError(t, r.records.mu.enter(t.Context()))
	released := sync.OnceFunc(r.records.mu.leave)
	t.Cleanup(released)
	require.NoError(t, r.records.enterWrites(t.Context()))
	gate := sync.OnceFunc(r.records.leaveWrites)
	t.Cleanup(gate)
	require.NoError(t, r.pm.credentialBinds.reading.enter(t.Context()))
	turn := sync.OnceFunc(r.pm.credentialBinds.reading.leave)
	t.Cleanup(turn)
	removed := make(chan struct{})

	go func() {
		r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)
		close(removed)
	}()

	receive(t, removed, "the removal of the connection, while the records, the gate and the turn are held")
	require.Equal(t, []string{removalOf(bindingPluginA, r.removed)}, unbindOnDisk(t, r.cf.svc.Root()))
	turn()
	gate()
	released()
}

// A person's change of the same connection holds the connection's writers' lock across its keychain dialog. The removal is on the disk
// before it waits for that, and when the change is done what it wrote is removed with the rest: the connection that is created under the
// ID starts with none.
func TestARemovalThatWaitsForAChangeOfItsConnectionIsOnTheDiskAndRemovesWhatTheChangeWrote(t *testing.T) {
	r := newRemovalFixture(t, false)
	root := r.cf.svc.Root()
	park := r.hooked().parkWrite(t, "put")
	changed := make(chan error, 1)
	go func() {
		_, err := r.pm.SetCredentialBinding(t.Context(), bindingPluginA, r.removed, api, r.other, BindingApplyAtNextStart)
		changed <- err
	}()
	receive(t, park.entered, "the change to be inside the store")
	removed := make(chan struct{})

	go func() {
		r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)
		close(removed)
	}()

	require.Eventually(t, func() bool { return r.pm.credentialBinds.writers.users(bindingPluginA, r.removed) == 2 }, 30*time.Second, time.Millisecond,
		"the removal to wait for the change, which holds the writers' lock of the connection")
	require.Equal(t, []string{removalOf(bindingPluginA, r.removed)}, unbindOnDisk(t, root), "it is on the disk while the removal waits")
	park.release()
	require.NoError(t, receive(t, changed, "the change"))
	receive(t, removed, "the removal of the connection")
	require.Nil(t, r.table(bindingPluginA, r.removed))
	require.True(t, r.holdsBinding(r.removed), "what the change wrote is still in the store")
	require.NoError(t, r.attach(bindingPluginA, r.removed, 0), "and the connection that is created under the ID is not started on it")
	require.Empty(t, r.attached(bindingPluginA)[0].slots)
	require.False(t, r.holdsBinding(r.removed))
	require.Empty(t, unbindOnDisk(t, root))
}

// The same, when the change settles the removal that is on the list before it writes: what it writes is not covered by that entry any
// more, and the removal writes itself down again when it has the connection's lock, which is what removes what the change wrote.
func TestARemovalThatWaitsForAChangeWhichSettledItsEntryIsWrittenDownAgain(t *testing.T) {
	r := newRemovalFixture(t, false)
	root := r.cf.svc.Root()
	raised, answer := r.raiseDialog()
	changed := make(chan error, 1)
	go func() {
		_, err := r.pm.SetCredentialBinding(t.Context(), bindingPluginA, r.removed, api, r.other, BindingApplyAtNextStart)
		changed <- err
	}()
	receive(t, raised, "the change to wait for the store")
	removed := make(chan struct{})

	go func() {
		r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)
		close(removed)
	}()

	require.Eventually(t, func() bool { return r.pm.credentialBinds.writers.users(bindingPluginA, r.removed) == 2 }, 30*time.Second, time.Millisecond,
		"the removal to wait for the change, which holds the writers' lock of the connection")
	require.Equal(t, []string{removalOf(bindingPluginA, r.removed)}, unbindOnDisk(t, root))
	answer()
	require.NoError(t, receive(t, changed, "the change"))
	receive(t, removed, "the removal of the connection")
	require.Equal(t, []string{removalOf(bindingPluginA, r.removed)}, unbindOnDisk(t, root), "the entry that the change settled is written again")
	require.True(t, r.holdsBinding(r.removed), "for what the change wrote is in the store")
	require.NoError(t, r.attach(bindingPluginA, r.removed, 0))
	require.Empty(t, r.attached(bindingPluginA)[0].slots, "and the connection that is created under the ID is not started on it")
	require.False(t, r.holdsBinding(r.removed))
	require.Empty(t, unbindOnDisk(t, root))
}

// Removals, starts and changes of connections that share their IDs, made together while the store cannot be read and again once it can:
// no start is ever attached what a removed connection was bound to, and when it is over nothing is owed and nothing of the removed
// connections is in the store.
func TestRemovalsStartsAndChangesMadeTogetherNeverStartAnIDOnWhatARemovedConnectionWasBoundTo(t *testing.T) {
	const connections = 6
	f, keychain := newKeychainFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	token, replacement := f.createToken(bindingPluginA, "secret-a"), f.createToken(bindingPluginA, "secret-b")
	ids := make([]string, connections)
	for i := range ids {
		ids[i] = bindingConnection(fmt.Sprintf("conn-%d", i))
		f.set(bindingPluginA, ids[i], api, token)
	}
	keychain.lock()
	f.restart()
	keychain.forgetDialogs()
	each := func(do func(i int)) {
		var done sync.WaitGroup
		for i := range ids {
			done.Add(1)
			go func() {
				defer done.Done()
				do(i)
			}()
		}
		done.Wait()
	}

	each(func(i int) {
		f.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, ids[i])
		assert.ErrorIs(t, f.attach(bindingPluginA, ids[i], 0), resource.ErrCredentialStoreUnreadable)
	})
	keychain.unlock()
	each(func(i int) {
		if i%2 == 0 {
			assert.NoError(t, f.attach(bindingPluginA, ids[i], 0))
			return
		}
		_, err := f.pm.SetCredentialBinding(t.Context(), bindingPluginA, ids[i], api, replacement, BindingApplyAtNextStart)
		assert.NoError(t, err)
		assert.NoError(t, f.attach(bindingPluginA, ids[i], 0))
	})

	for _, attached := range f.attached(bindingPluginA) {
		index := slices.Index(ids, attached.connection)
		require.GreaterOrEqual(t, index, 0)
		if index%2 == 0 {
			assert.Empty(t, attached.slots, "%d was never attached what it was bound to before it was removed", index)
		} else {
			assert.Equal(t, []string{api}, attached.slots)
		}
	}
	for i, id := range ids {
		listed := f.listed(bindingPluginA, id)
		if i%2 == 0 {
			assert.Empty(t, listed, "%d was created again and bound to nothing", i)
			continue
		}
		assert.Equal(t, []CredentialBinding{{Plugin: bindingPluginA, Connection: id, Slot: api, Credential: replacement}}, listed)
	}
	require.Empty(t, unbindOnDisk(t, f.cf.svc.Root()))
	require.Zero(t, keychain.raised())
}

// A removal that the store cannot make when the host starts, because the store fails and not because it is locked, is said by the line of
// the removals, with a reason of its own, and is not said as an erasure that could not be settled: the answer of the settlement is the
// erasures', and a person who reads the log is not told that an uninstall is not finished. The removal stays owed.
func TestAStartOfTheHostThatCannotMakeAnOwedRemovalSaysSoAsARemovalAndNotAsAnErasure(t *testing.T) {
	r := newRemovalFixture(t, false)
	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)
	r.hooked().hookDelete(func(string, func() error) error { return credentialstore.ErrIO })

	r.pm.settleOwedAtStart(t.Context())

	fields, logged := r.logged(removalsNotSettledAtStart)
	require.True(t, logged, "the start says that the removals could not be settled")
	require.Contains(t, fields, owedReasonSettleFailed)
	require.False(t, r.did(startupSettleFailed), "and does not say that an erasure could not be settled")
	require.Equal(t, []string{removalOf(bindingPluginA, r.removed)}, unbindOnDisk(t, r.cf.svc.Root()), "the removal stays owed")
}

// A connection that the table holds nothing of is removed while a change is binding it for the first time: the table cannot say that
// nothing is to be removed, because the change is about to write a record. The removal waits for the change, with the removal on the disk
// before it waits, and removes what the change wrote with the rest, so that a connection created under the ID starts with none.
func TestARemovalOfAConnectionWithNothingBoundWaitsForTheChangeThatBindsItAndRemovesWhatItWrote(t *testing.T) {
	r := newRemovalFixture(t, false)
	root := r.cf.svc.Root()
	require.NoError(t, r.attach(bindingPluginA, r.kept, 0), "the plugin's bindings are read, and the table knows that nothing is bound to the new connection")
	fresh := bindingConnection("fresh")
	park := r.hooked().parkWrite(t, "put")
	changed := make(chan error, 1)
	go func() {
		_, err := r.pm.SetCredentialBinding(t.Context(), bindingPluginA, fresh, api, r.other, BindingApplyAtNextStart)
		changed <- err
	}()
	receive(t, park.entered, "the change to be inside the store")
	removed := make(chan struct{})

	go func() {
		r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, fresh)
		close(removed)
	}()

	require.Eventually(t, func() bool { return r.pm.credentialBinds.writers.users(bindingPluginA, fresh) == 2 }, 30*time.Second, time.Millisecond,
		"the removal to wait for the change, which holds the writers' lock of the connection")
	require.Equal(t, []string{removalOf(bindingPluginA, fresh)}, unbindOnDisk(t, root), "it is on the disk while the removal waits")
	park.release()
	require.NoError(t, receive(t, changed, "the change"))
	receive(t, removed, "the removal of the connection")
	require.NoError(t, r.attach(bindingPluginA, fresh, 1), "the connection that is created under the ID is started")
	require.Empty(t, r.attached(bindingPluginA)[1].slots, "on none of what the change bound")
	require.False(t, r.holdsBinding(fresh))
	require.Empty(t, unbindOnDisk(t, root))
}

// A start is refused only for the removal of its own connection: a hint that a removal left behind, after something else made the
// removal, does not get the start refused because another connection of the plugin still has a removal owed that the store cannot make.
// The other connection's own start is refused, and its removal stays owed and remembered.
func TestAStartIsRefusedOnlyForTheRemovalOfItsOwnConnection(t *testing.T) {
	r := newRemovalFixture(t, false)
	root := r.cf.svc.Root()
	require.NoError(t, r.attach(bindingPluginA, r.kept, 0), "the plugin's bindings are read")
	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)
	require.Empty(t, r.listed(bindingPluginA, r.removed), "the next read of the plugin's bindings made the removal")
	require.True(t, r.hinted(bindingPluginA, r.removed), "and left the hint that only a start lets go of")
	r.openErr = errors.New("the store cannot be had now")
	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.kept) // another connection's removal, which needs no store to be written down
	require.True(t, r.hinted(bindingPluginA, r.kept))

	require.NoError(t, r.attach(bindingPluginA, r.removed, 1), "not refused for the removal of another connection")

	require.False(t, r.hinted(bindingPluginA, r.removed), "its own hint is let go")
	require.True(t, r.hinted(bindingPluginA, r.kept), "and the other connection's removal is still remembered")
	require.Equal(t, []string{removalOf(bindingPluginA, r.kept)}, unbindOnDisk(t, root), "and still owed")
	require.ErrorIs(t, r.attach(bindingPluginA, r.kept, 2), resource.ErrCredentialStoreUnreadable, "while a start of that connection is refused")
}

// knownOwners is whether the host knows which owners hold a record of bindings, and the owners that it has.
func (r *removalFixture) knownOwners() (bool, []string) {
	r.records.unbindMu.Lock()
	defer r.records.unbindMu.Unlock()
	owners := make([]string, 0, len(r.records.holds))
	for owner := range r.records.holds {
		owners = append(owners, owner)
	}
	slices.Sort(owners)
	return r.records.holdsKnown, owners
}

// The reset of the credential store ends every removal that was owed and what the host remembered of them, under its own exclusion: the
// list and the temporary file are named to the store's reset beside its files, the hints, the removals kept in memory and the owners that
// were known to hold a record go, and a start of an ID that was owed a removal is not refused afterwards.
func TestAResetOfTheCredentialStoreEndsTheRemovalsOwedAndWhatTheHostRemembersOfThem(t *testing.T) {
	r := newRemovalFixture(t, true)
	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)
	restore := r.failListAt(owedStepCreate)
	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.kept) // the list cannot be written: kept in memory
	defer restore()
	require.ErrorIs(t, r.attach(bindingPluginA, r.removed, 0), resource.ErrCredentialStoreUnreadable, "refused while the removal is owed and the store cannot be read")
	require.Len(t, unbindOnDisk(t, r.cf.svc.Root()), 1)
	require.Equal(t, 1, r.looseRemovals())
	require.True(t, r.hinted(bindingPluginA, r.removed))
	require.True(t, r.hinted(bindingPluginA, r.kept))
	require.Contains(t, hostStoreFiles(), unbindFile, "the reset names the list beside the store's files")
	require.Contains(t, hostStoreFiles(), unbindTemp, "and the file that its next version is written to")
	known, _ := r.knownOwners()
	require.False(t, known, "the listing at the start could not be made")

	restore() // the list could be written again; the reset ends what was kept in memory all the same
	begun, err := r.pm.ResetCredentialStore(t.Context())

	require.NoError(t, err)
	require.True(t, begun)
	require.NoFileExists(t, filepath.Join(r.cf.svc.Root(), unbindFile), "no obligation survives")
	require.NoFileExists(t, filepath.Join(r.cf.svc.Root(), storeFileName))
	require.Zero(t, r.looseRemovals())
	require.False(t, r.hinted(bindingPluginA, r.removed), "nor a hint")
	require.False(t, r.hinted(bindingPluginA, r.kept))
	known, owners := r.knownOwners()
	require.True(t, known, "the store is empty, and the host knows that no owner holds a record")
	require.Empty(t, owners)
	require.NoError(t, r.attach(bindingPluginA, r.removed, 1), "a start of the ID that was owed a removal is not refused")
	require.Empty(t, r.attached(bindingPluginA)[0].slots)
}

// A store is taken to hold no record only when none of its names exists in the state root: its file and the two that its rewrite puts
// beside it, one of which holds the records while the store's own name is absent for a moment. Any of them present, or an answer other
// than that none exists, is not known.
func TestTheStoreIsTakenToHoldNoRecordOnlyWhenNoneOfItsNamesExists(t *testing.T) {
	moved := func(to string) func(*testing.T, string) {
		return func(t *testing.T, root string) {
			require.NoError(t, os.Rename(filepath.Join(root, storeFileName), filepath.Join(root, to)))
		}
	}
	for _, c := range []struct {
		name  string
		shape func(t *testing.T, root string)
		want  bool
	}{
		{"the store file", func(*testing.T, string) {}, true},
		{"only the new file", moved(storeNewFileName), true},
		{"only the old file", moved(storeOldFileName), true},
		{"none of them", func(t *testing.T, root string) { require.NoError(t, os.Remove(filepath.Join(root, storeFileName))) }, false},
		{"a name that cannot be looked at", func(t *testing.T, root string) {
			require.NoError(t, os.Remove(filepath.Join(root, storeFileName)))
			if err := os.Symlink(storeFileName, filepath.Join(root, storeFileName)); err != nil {
				t.Skipf("no symbolic links here: %v", err)
			}
		}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRemovalFixture(t, false)
			c.shape(t, r.cf.svc.Root())

			require.Equal(t, c.want, r.records.storeMayHoldRecords())
		})
	}
}

// A removal made while the store is replacing its file, when the store's own name is absent and the records are in the old file, is
// written down: the binding is in the store, and a connection created under the ID would otherwise start on it.
func TestARemovalWhileTheStoreReplacesItsFileIsWrittenDown(t *testing.T) {
	r := newRemovalFixture(t, false)
	root := r.cf.svc.Root()
	require.NoError(t, os.Rename(filepath.Join(root, storeFileName), filepath.Join(root, storeOldFileName)), "the rewrite has renamed the file away")

	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)

	require.Equal(t, []string{removalOf(bindingPluginA, r.removed)}, unbindOnDisk(t, root))
}

// A write of a binding notes its owner among those that hold a record only after the settlement that the door makes first. When an
// erasure that was owed for the owner is settled by that write, the settlement takes the owner out of those that hold a record (its records
// are erased): noted before it, the owner is left out while the store holds the record that is written next, and a removal of one of its
// connections is taken for one with nothing to remove.
func TestAWriteOfABindingNotesItsOwnerAfterTheSettlementThatCanEndItsRecords(t *testing.T) {
	r := newRemovalFixture(t, false)
	r.pm.settleOwedAtStart(t.Context()) // the host knows which owners hold a record: the plugin does
	known, owners := r.knownOwners()
	require.True(t, known)
	require.Equal(t, []string{bindingPluginA}, owners)
	view, err := r.records.OwnerView(t.Context(), bindingPluginA)
	require.NoError(t, err)
	binding, err := view.Get(t.Context(), bindingRecordID(bindingPluginA, r.kept))
	require.NoError(t, err)
	require.NoError(t, r.records.record(bindingPluginA)) // an erasure of the owner's records becomes owed after the view was made

	require.NoError(t, view.Put(t.Context(), binding)) // its settlement erases the owner's records, and the write follows

	require.False(t, r.records.knowsNoBindings(bindingPluginA), "the owner holds the record that was just written")
}
