package plugin

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/credentialstore"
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

			require.ErrorIs(t, err, ErrOwedListUnreadable)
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

			require.ErrorIs(t, err, ErrOwedListUnreadable, "byte %d, bit %d", index, bit)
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
	require.ErrorIs(t, err, ErrOwedListUnreadable)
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

// holdsBinding says whether the store holds a record of bindings of the plugin that names the connection, by a scan of what the store
// keeps: the connection is in the secret of the record, which is sealed, so that no file can be scanned for it.
func (r *removalFixture) holdsBinding(connection string) bool {
	r.t.Helper()
	store := r.cf.open(r.t, r.cf.custody)
	summaries, err := store.ListWithDamaged(r.t.Context(), bindingPluginA, credentialstore.KindBinding)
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

// failListAt makes the list of removals owed fail at the step, as it does when the host dies there, until the function that it returns
// is called.
func (r *removalFixture) failListAt(step string) func() {
	r.records.mu.Lock()
	defer r.records.mu.Unlock()
	list := r.records.unbindList()
	list.fault = func(at string) error {
		if at == step {
			return errors.New("the host died here")
		}
		return nil
	}
	return func() {
		r.records.mu.Lock()
		defer r.records.mu.Unlock()
		list.fault = nil
	}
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
	r.records.mu.Lock()
	defer r.records.mu.Unlock()
	return len(r.records.loose)
}

// hinted says whether the host remembers, for this run, that the removal of the record of the plugin's connection is owed.
func (r *removalFixture) hinted(plugin, connection string) bool {
	r.pm.credentialBinds.mu.Lock()
	defer r.pm.credentialBinds.mu.Unlock()
	return r.pm.credentialBinds.owedLocked(plugin, connection)
}

// A connection is removed while the store cannot be read: the removal of its bindings is owed, written down where no store is needed, and
// made before anything reads the plugin's bindings, so that a connection created under the ID is not started on them while the store
// cannot be read, and starts with none when it can. The plugin's other connection is bound as it was, and the keychain was not asked to
// prompt.
func TestARemovalThatTheStoreCouldNotMakeIsOwedAndMadeBeforeTheNextReadOfTheBindings(t *testing.T) {
	r := newRemovalFixture(t, true)
	root := r.cf.svc.Root()

	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)

	require.Equal(t, []string{removalOf(bindingPluginA, r.removed)}, unbindOnDisk(t, root), "owed, and written down with no use of the store")
	requireNoCredentialFileHolds(t, root, storedSentinel)
	require.Contains(t, r.said(), string(StoredReasonCustodyLocked), "the log says why, by a fixed reason")
	require.NotContains(t, r.said(), storedSentinel, "and names no connection")
	require.False(t, r.pm.BindsCredentialSources(bindingPluginA, r.removed))
	require.ErrorIs(t, r.attach(bindingPluginA, r.removed, 0), resource.ErrCredentialStoreUnreadable,
		"a connection created under the ID is not started on what the removed one was bound to")
	require.True(t, r.holdsBinding(r.removed), "the record is still in the store, which nothing could read")

	r.keychain.unlock()
	require.NoError(t, r.attach(bindingPluginA, r.removed, 0))
	require.Empty(t, r.attached(bindingPluginA)[0].slots, "it starts with none of what the removed connection was bound to")
	require.False(t, r.holdsBinding(r.removed), "the record is gone")
	require.Empty(t, unbindOnDisk(t, root), "and nothing is owed")
	require.NoError(t, r.attach(bindingPluginA, r.kept, 0))
	require.Equal(t, []string{api}, r.attached(bindingPluginA)[1].slots, "the other connection is bound as it was")
	require.Zero(t, r.keychain.raised(), "and the keychain was not asked to prompt")
	r.openErr = errors.New("the store cannot be had") // Nothing is owed any more, so a start of the connection asks nothing of the store.
	require.NoError(t, r.attach(bindingPluginA, r.removed, 1))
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

// The table of the plugin's bindings was read before the removal failed, so that no read of the records comes before the write of the
// binding: the write makes the removal first all the same, and binds the new credential alone.
func TestTheWriteOfABindingForAnIDOwedARemovalMakesTheRemovalFirstWhenTheTableWasRead(t *testing.T) {
	r := newRemovalFixture(t, false)
	root := r.cf.svc.Root()
	require.NoError(t, r.attach(bindingPluginA, r.kept, 0), "the plugin's bindings are read")
	hooked := r.hooked()
	hooked.hookDelete(func(string, func() error) error { return credentialstore.ErrIO })
	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)
	hooked.hookDelete(nil)
	require.Equal(t, []string{removalOf(bindingPluginA, r.removed)}, unbindOnDisk(t, root))
	require.True(t, r.holdsBinding(r.removed))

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
	hooked.hookDelete(func(string, func() error) error { return credentialstore.ErrIO })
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

// A removal is remembered only once it is written down: while the list is written it is not, so that a settlement that covers what was
// remembered covers this removal as well.
func TestARemovalIsRememberedOnlyOnceItIsWrittenDown(t *testing.T) {
	r := newRemovalFixture(t, true)
	var rememberedWhileWriting []bool
	r.records.mu.Lock()
	r.records.unbindList().fault = func(step string) error {
		if step == owedStepDirSync {
			rememberedWhileWriting = append(rememberedWhileWriting, r.hinted(bindingPluginA, r.removed))
		}
		return nil
	}
	r.records.mu.Unlock()

	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)

	require.Equal(t, []bool{false}, rememberedWhileWriting)
	require.True(t, r.hinted(bindingPluginA, r.removed), "and it is remembered when it is")
}

// A host that dies after it wrote the removal down and before it removed the record has the removal made when it starts again.
func TestARemovalThatTheHostDiedBeforeMakingIsMadeWhenItStartsAgain(t *testing.T) {
	r := newRemovalFixture(t, false)
	root := r.cf.svc.Root()
	r.hooked().hookDelete(func(string, func() error) error { // The host dies at the removal of the record.
		require.Equal(t, []string{removalOf(bindingPluginA, r.removed)}, unbindOnDisk(t, root), "the obligation is on the disk before the store is touched")
		return credentialstore.ErrIO
	})

	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)

	require.Equal(t, []string{removalOf(bindingPluginA, r.removed)}, unbindOnDisk(t, root), "the obligation was written down first")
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

// A host that dies after it removed the record and before it ended the obligation leaves a duplicate: the next use of the plugin's bindings
// settles it first, and finds nothing to remove, so that it can never remove what a connection of the same ID was bound to afterwards.
// Until it can be taken off the list nothing reads or writes the plugin's bindings.
func TestAnObligationThatStaysAfterItsRecordWasRemovedIsAHarmlessDuplicate(t *testing.T) {
	r := newRemovalFixture(t, false)
	root := r.cf.svc.Root()
	restore := r.failListAt(owedStepRemove) // The host dies between the removal of the record and the end of the obligation.

	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)

	require.False(t, r.holdsBinding(r.removed), "the record is removed")
	require.Equal(t, []string{removalOf(bindingPluginA, r.removed)}, unbindOnDisk(t, root), "and the obligation is still on the list")
	_, err := r.pm.SetCredentialBinding(t.Context(), bindingPluginA, r.removed, api, r.other, BindingApplyAtNextStart)
	require.Error(t, err, "while it cannot be taken off the list nothing is written over the record that it names")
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

// What is kept for the run is made as well when the removal can be made at once: the record is removed, and nothing is left on the disk.
func TestARemovalThatCannotBeWrittenDownIsMadeAtOnceWhenTheStoreCanBeRead(t *testing.T) {
	r := newRemovalFixture(t, false)
	restore := r.failListAt(owedStepCreate)
	defer restore()

	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)

	require.True(t, r.did(bindingRemovalNotRecorded))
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
		require.False(t, r.holdsBinding(bindingConnection("b")))
	})
}

// A list that cannot be relied on refuses the reads and writes of the records of bindings of every plugin, and nothing else: the
// credentials, a start whose plugin's bindings were read, the uninstall. The host never repairs or removes it, and a person's reset of
// the store does.
func TestAListOfRemovalsOwedThatCannotBeReliedOnRefusesTheBindingsOfEveryPluginAndNothingElse(t *testing.T) {
	r := newRemovalFixture(t, false)
	root := r.cf.svc.Root()
	r.install(bindingPluginB, bindingInventory(bindingPluginB))
	require.NoError(t, r.attach(bindingPluginA, r.kept, 0), "the plugin's bindings were read, while the list could be relied on")
	damaged := []byte("not a list")
	require.NoError(t, os.WriteFile(filepath.Join(root, unbindFile), damaged, 0o600))

	_, err := r.pm.CredentialBindings(t.Context(), bindingPluginA, "")
	require.Equal(t, StoredReasonOwedListUnreadable, unavailableOf(t, err), "the bindings of the plugin cannot be listed")
	_, err = r.pm.SetCredentialBinding(t.Context(), bindingPluginA, r.kept, bindingSlotNarrow, r.login, BindingApplyAtNextStart)
	require.Equal(t, StoredReasonOwedListUnreadable, unavailableOf(t, err), "or changed")
	require.ErrorIs(t, r.attach(bindingPluginB, "any", 0), resource.ErrCredentialStoreUnreadable, "and no start reads the bindings of another plugin")

	require.NoError(t, r.attach(bindingPluginA, r.kept, 1), "a start that reads no binding is not held up")
	require.NoError(t, r.attach(bindingPluginA, "unbound", 0))
	_ = r.createToken(bindingPluginA, "another")
	infos, err := r.pm.StoredCredentials().List(t.Context(), bindingPluginA)
	require.NoError(t, err, "nor are the credentials")
	require.NotEmpty(t, infos)

	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.kept)
	fields, logged := r.logged(bindingRemovalNotRecorded)
	require.True(t, logged, "a removal says that it could not be written down")
	require.Contains(t, fields, owedReasonListUnreadable, "and why, by a fixed reason")
	require.False(t, r.holdsBinding(r.kept), "and is made all the same: the store can be read")
	_, err = r.pm.UninstallPlugin(bindingPluginA)
	require.NoError(t, err)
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

// A host that bound nothing, or whose store has no file, or that knows the connection to be bound to nothing, writes nothing and asks
// nothing of the store for the removal of a connection.
func TestNothingIsWrittenOrAskedForTheRemovalOfAConnectionThatHasNothingBound(t *testing.T) {
	f, _ := newKeychainFixture(t)
	root := f.cf.svc.Root()
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	f.records.mu.Lock()
	f.records.unbindList().fault = func(step string) error {
		t.Errorf("the list of removals owed was written (%s)", step)
		return nil
	}
	f.records.mu.Unlock()

	f.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, bindingConnection("never-bound"))

	require.Equal(t, []string{credentialLockFile}, credentialFilesOf(t, root), "the store has no file, and nothing was made")
	require.NoFileExists(t, filepath.Join(root, unbindFile))

	f.set(bindingPluginA, bindingConnection("bound"), api, f.createToken(bindingPluginA, "secret-a"))
	require.NoError(t, f.attach(bindingPluginA, "unbound", 0))
	f.probe = &registrationProbe{}

	f.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, "unbound")

	require.Zero(t, f.probe.calls.Load(), "the table knows that nothing is bound to it, so the store is not asked")
	require.NoFileExists(t, filepath.Join(root, unbindFile))
	require.Equal(t, []string{credentialStoreFile, credentialLockFile}, credentialFilesOf(t, root))
}

// A removal that can be made is made, and leaves no file: a connection removed while the store can be read has its binding removed as
// it always did.
func TestARemovalThatCanBeMadeLeavesNothingOwed(t *testing.T) {
	r := newRemovalFixture(t, false)

	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)

	require.False(t, r.holdsBinding(r.removed))
	require.NoFileExists(t, filepath.Join(r.cf.svc.Root(), unbindFile))
	require.Empty(t, r.said())
	require.NoError(t, r.attach(bindingPluginA, r.removed, 0))
	require.Empty(t, r.attached(bindingPluginA)[0].slots)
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
