package plugin

import (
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

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/keycustody"
)

// What a start of a connection needs of the host's bindings before the controller registers it (LoadCredentialBindings), what it
// does when the host cannot tell what the connection is bound to, and what the host does with the records and the registration
// of a connection while a change is made: over a real store in a real state root, with the plugins' processes faked.

// registrationProbe stands in for the registration of a connection, which the controller holds while it asks the manager's hook
// the question of a start and for its attach, and while a change is made to the table. It notes every store that the credential
// records are asked for, and how many of those were asked while a registration was held, which is none that may be: a registration
// is what every start and stop of a connection and every load of its plugin waits for.
type registrationProbe struct {
	held     atomic.Int32
	calls    atomic.Int64
	under    atomic.Int64
	restarts atomic.Int64
	running  bool
}

func (p *registrationProbe) storeCall() {
	p.calls.Add(1)
	if p.held.Load() != 0 {
		p.under.Add(1)
	}
}

// registered says that a registration is held, and returns what says that it is not any more.
func (p *registrationProbe) registered() func() {
	p.held.Add(1)
	return func() { p.held.Add(-1) }
}

// ChangeConnectionCredentials is the controller's, as far as the manager sees it.
func (p *registrationProbe) ChangeConnectionCredentials(ctx context.Context, _, _ string, change func(context.Context) error) (bool, error) {
	defer p.registered()()
	return p.running, change(ctx)
}

func (p *registrationProbe) RestartRunningConnection(context.Context, string, string) (bool, error) {
	p.restarts.Add(1)
	return false, nil
}

func (p *registrationProbe) ConnectionStarted(string, string) bool { return false }

// probedChanges is the controller's own ordering of a change, with a note that the registration is held while the change runs.
type probedChanges struct {
	connectionCredentialChanges
	probe *registrationProbe
}

func (p *probedChanges) ChangeConnectionCredentials(
	ctx context.Context, pluginID, connectionID string, change func(context.Context) error,
) (bool, error) {
	return p.connectionCredentialChanges.ChangeConnectionCredentials(ctx, pluginID, connectionID, func(ctx context.Context) error {
		defer p.probe.registered()()
		return change(ctx)
	})
}

// unreachableConnection is a controller that cannot be asked for the registration of a connection: the caller's context ended while
// it waited for it.
type unreachableConnection struct{ err error }

func (u *unreachableConnection) ChangeConnectionCredentials(context.Context, string, string, func(context.Context) error) (bool, error) {
	return false, u.err
}

func (*unreachableConnection) RestartRunningConnection(context.Context, string, string) (bool, error) {
	return false, nil
}

func (*unreachableConnection) ConnectionStarted(string, string) bool { return false }

// pausingConnection is a controller that holds the changes that it is given, once they were written to the records and before they
// are made to the table, until a test lets them go.
type pausingConnection struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
	freed   sync.Once
}

func newPausingConnection() *pausingConnection {
	return &pausingConnection{entered: make(chan struct{}), release: make(chan struct{})}
}

// let lets every change go that it holds, and every later one.
func (p *pausingConnection) let() { p.freed.Do(func() { close(p.release) }) }

func (p *pausingConnection) ChangeConnectionCredentials(ctx context.Context, _, _ string, change func(context.Context) error) (bool, error) {
	p.once.Do(func() { close(p.entered) })
	<-p.release
	return false, change(ctx)
}

func (*pausingConnection) RestartRunningConnection(context.Context, string, string) (bool, error) {
	return false, nil
}

func (*pausingConnection) ConnectionStarted(string, string) bool { return false }

// said is what the host logged of the bindings, with the fields, as one text.
func (f *bindingFixture) said() string {
	var said []string
	for _, record := range f.cf.sink.Records() {
		if strings.HasPrefix(record.Message, "credential bindings") {
			said = append(said, record.Message+" "+fmt.Sprint(record.Fields))
		}
	}
	return strings.Join(said, "\n")
}

// parkBindingWrites makes the store hold the write of any record of a binding until the function that it returns is called, and
// closes the channel that it returns when the first is held.
func parkBindingWrites(hooked *hookedStore) (<-chan struct{}, func()) {
	reached, free := make(chan struct{}), make(chan struct{})
	var once, freed sync.Once
	hooked.hooks(nil, func(record credentialstore.Record, next func() error) error {
		if record.Kind == credentialstore.KindBinding {
			once.Do(func() { close(reached) })
			<-free
		}
		return next()
	})
	return reached, func() { freed.Do(func() { close(free) }) }
}

// unsortedBindingSecret is a secret that holds two slots in the order that encodeBindingSecret never makes: the layout has them in
// the byte order of their names, and nothing else is a secret that this host reads.
func unsortedBindingSecret(
	connection, first string, firstID credentialhost.CredentialID, second string, secondID credentialhost.CredentialID,
) []byte {
	head := 1 + 2 + len(connection) + 1
	a := encodeBindingSecret(connection, map[string]credentialhost.CredentialID{first: firstID}, nil)
	b := encodeBindingSecret(connection, map[string]credentialhost.CredentialID{second: secondID}, nil)
	out := slices.Clone(a[:head])
	out[head-1] = 2
	out = append(out, a[head:]...)
	return append(out, b[head:]...)
}

// A start is attached what its connection is bound to only once the plugin's bindings were read, and a start that was not preceded by
// that read is never attached the empty set for want of it: the controller reads them before it asks the question, so that the first
// start of a run behaves as any other, and the attach refuses a connection whose bindings the host does not know.
func TestAStartIsNeverAttachedTheEmptySetForWantOfTheReadOfItsConnectionsBindings(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	token := f.createToken(bindingPluginA, "secret-a")
	one := bindingConnection("one")
	f.set(bindingPluginA, one, api, token)
	f.restart()
	ctx := t.Context()

	require.Equal(t, resource.CredentialAttachmentNone, f.pm.CredentialSourcesAttachment(bindingPluginA, one, 0),
		"a question that finds the bindings unknown does not say that a set is current")
	require.Equal(t, resource.ErrCredentialRequired, f.pm.AttachCredentialSources(ctx, bindingPluginA, one, 0),
		"and the attach that follows it refuses, so that nothing is stopped or attached for it")
	require.False(t, f.pm.BindsCredentialSources(bindingPluginA, one))
	require.Empty(t, f.attached(bindingPluginA))

	require.NoError(t, f.pm.LoadCredentialBindings(ctx, bindingPluginA, one))
	require.Equal(t, resource.CredentialAttachmentReplaced, f.pm.CredentialSourcesAttachment(bindingPluginA, one, 0),
		"the first question of the run is answered from what the records hold")
	require.True(t, f.pm.BindsCredentialSources(bindingPluginA, one))
	require.NoError(t, f.pm.AttachCredentialSources(ctx, bindingPluginA, one, 0))
	require.Equal(t, []string{api}, f.attached(bindingPluginA)[0].slots)
}

// What a start does for each state of the store and its file when the host loads the bindings of its connection:
//
//	no store file (state Empty, whatever the custody)     nothing can be bound: the empty set, as it was
//	the key of the store file is not available            a connection that the clear index of the file lists no record of bindings
//	                                                       for: the empty set; one that it lists a record for: refused
//	a store file that cannot be read otherwise            refused, for each state a store can be locked in
//	a store that cannot be opened                          refused
//	a list of owed erasures that cannot be read            refused
//
// and, in other tests, the connection whose own record cannot be read (refused), the plugin whose erasure is owed (nothing can be
// bound), and a store that is read (the connection is attached what it is bound to).
func TestWhatAStartDoesForEachStateOfTheStoreAndItsFileWhenItsConnectionsBindingsAreLoaded(t *testing.T) {
	t.Run("no store file", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			custody func(f *bindingFixture) keycustody.Custody
		}{
			{"the development custody", func(f *bindingFixture) keycustody.Custody { return f.cf.custody }},
			{"no custody, which is every host in production today", func(*bindingFixture) keycustody.Custody { return keycustody.Unavailable{} }},
		} {
			t.Run(tc.name, func(t *testing.T) {
				f := newBindingFixture(t)
				f.install(bindingPluginA, bindingInventory(bindingPluginA))
				f.custody = tc.custody(f)
				f.held = f.open(t.Context())
				require.Equal(t, credentialstore.Empty, f.held.State())

				require.NoError(t, f.attach(bindingPluginA, bindingConnection("one"), 0))

				require.Empty(t, f.attached(bindingPluginA)[0].slots, "nothing can be bound: the connection is attached the empty set, as it was")
				require.Empty(t, f.said(), "and nothing is said of it")
				require.Equal(t, []string{credentialStoreFile + ".lock"}, credentialFilesOf(t, f.cf.svc.Root()), "and nothing was written")
			})
		}
	})
	t.Run("a store file that cannot be read", func(t *testing.T) {
		for _, row := range unreadableStoreRows() {
			t.Run(row.name, func(t *testing.T) {
				f := newBindingFixture(t)
				f.install(bindingPluginA, bindingInventory(bindingPluginA))
				token := f.createToken(bindingPluginA, "secret-a")
				bound, unbound := bindingConnection("bound"), bindingConnection("unbound")
				f.set(bindingPluginA, bound, api, token)
				custody, restore := row.damage(t, f.cf)
				f.custody = custody
				f.restart()
				require.Equal(t, row.want, f.held.State())

				started := 0 // The sets that the plugin was attached.
				require.Equal(t, resource.ErrCredentialStoreUnreadable, f.attach(bindingPluginA, bound, 0), "the bound connection is refused")
				if keyIsUnavailable(row.want) {
					require.NoError(t, f.attach(bindingPluginA, unbound, 0), "and one that the host can say is not bound, by the index of the file, is started")
					started = 1
				} else {
					require.Equal(t, resource.ErrCredentialStoreUnreadable, f.attach(bindingPluginA, unbound, 0),
						"and so is one that the host cannot say is not bound")
				}
				require.Len(t, f.attached(bindingPluginA), started, "nothing was attached for the bound connection")
				require.False(t, f.pm.BindsCredentialSources(bindingPluginA, bound))
				_, err := f.pm.CredentialBindings(t.Context(), bindingPluginA, "")
				reason := unavailableOf(t, err)
				said := f.said()
				require.Contains(t, said, "so the start of its connection is refused")
				require.Contains(t, said, string(reason), "the log gives a fixed reason")
				require.NotContains(t, said, storedSentinel, "and no connection")

				f.custody = restore()
				f.held = f.open(t.Context())
				require.NoError(t, f.attach(bindingPluginA, bound, 1), "the store that can be read again, the connection takes its binding")
				require.Equal(t, []string{api}, f.attached(bindingPluginA)[started].slots)
				require.NoError(t, f.attach(bindingPluginA, unbound, 0))
				require.Empty(t, f.attached(bindingPluginA)[1-started].slots, "the connection that is bound to nothing was attached the empty set")
			})
		}
	})
	t.Run("a store that cannot be opened", func(t *testing.T) {
		f := newBindingFixture(t)
		f.install(bindingPluginA, bindingInventory(bindingPluginA))
		f.openErr = errors.New("the store cannot be opened")

		require.Equal(t, resource.ErrCredentialStoreUnreadable, f.attach(bindingPluginA, bindingConnection("one"), 0))

		require.Empty(t, f.attached(bindingPluginA))
		require.Contains(t, f.said(), string(StoredReasonUnavailable))
		f.openErr = nil
		require.NoError(t, f.attach(bindingPluginA, bindingConnection("one"), 0))
	})
	t.Run("a list of owed erasures that cannot be read", func(t *testing.T) {
		f := newBindingFixture(t)
		f.install(bindingPluginA, bindingInventory(bindingPluginA))
		list := filepath.Join(f.cf.svc.Root(), owedFile)
		require.NoError(t, os.WriteFile(list, []byte("this is not a list"), 0o600))

		require.Equal(t, resource.ErrCredentialStoreUnreadable, f.attach(bindingPluginA, bindingConnection("one"), 0))

		require.Empty(t, f.attached(bindingPluginA))
		require.Contains(t, f.said(), string(StoredReasonOwedListUnreadable))
		require.NoError(t, os.Remove(list))
		require.NoError(t, f.attach(bindingPluginA, bindingConnection("one"), 0))
	})
	t.Run("a caller that gave up", func(t *testing.T) {
		f := newBindingFixture(t)
		f.install(bindingPluginA, bindingInventory(bindingPluginA))
		f.openErr = errors.New("the store cannot be opened")
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		err := f.pm.LoadCredentialBindings(ctx, bindingPluginA, bindingConnection("one"))

		require.ErrorIs(t, err, context.Canceled, "the start is told that its caller gave up, and the host logs nothing of it")
		require.Empty(t, f.said())
	})
}

// A record of bindings that this host cannot read says that its connection is bound, and not to what: the start of that connection is
// refused, and no other is. The record is unreadable when it is of another layout, when its secret is not one that this host could have
// made (the slots are not in the order of their names), and when it is the record of another connection than its id says. A set over it
// replaces it, and a clear removes it.
func TestARecordOfBindingsThatCannotBeReadRefusesTheStartsOfItsConnectionAndOfNoOther(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	token, login := f.createToken(bindingPluginA, "secret-a"), f.createLogin(bindingPluginA)
	readable, foreign, mismatched, unsorted := bindingConnection("readable"), bindingConnection("foreign"), bindingConnection("mismatched"), bindingConnection("unsorted")
	elsewhere, absent := bindingConnection("elsewhere"), bindingConnection("absent")
	f.set(bindingPluginA, readable, api, token)
	ctx := t.Context()
	view, err := f.records.OwnerView(ctx, bindingPluginA)
	require.NoError(t, err)
	put := func(id string, meta map[string]string, secret []byte) {
		t.Helper()
		require.NoError(t, view.Put(ctx, credentialstore.Record{ID: id, Kind: credentialstore.KindBinding, Meta: meta}.WithSecret(secret)))
	}
	layout := map[string]string{"format": "1"}
	put(bindingRecordID(bindingPluginA, foreign), map[string]string{"format": "3"}, encodeBindingSecret(foreign, map[string]credentialhost.CredentialID{api: token}, nil))
	put(bindingRecordID(bindingPluginA, mismatched), layout, encodeBindingSecret(elsewhere, map[string]credentialhost.CredentialID{api: token}, nil))
	put(bindingRecordID(bindingPluginA, unsorted), layout, unsortedBindingSecret(unsorted, bindingSlotNarrow, login, api, token))
	f.restart()

	for name, connection := range map[string]string{"another layout": foreign, "the record of another connection": mismatched, "slots out of order": unsorted} {
		require.Equal(t, resource.ErrCredentialRequired, f.attach(bindingPluginA, connection, 0), name)
		require.True(t, f.pm.BindsCredentialSources(bindingPluginA, connection), "%s: and the host says that the connection is bound, so that one nobody lists is refused too", name)
		require.Equal(t, resource.ErrCredentialRequired, f.pm.AttachCredentialSources(t.Context(), bindingPluginA, connection, 0),
			"%s: the attach alone refuses it as well, the plugin being read", name)
	}
	require.Empty(t, f.attached(bindingPluginA), "nothing was attached for any of them")
	require.NoError(t, f.attach(bindingPluginA, readable, 0), "a connection whose record can be read is attached what it is bound to")
	require.Equal(t, []string{api}, f.attached(bindingPluginA)[0].slots)
	require.NoError(t, f.attach(bindingPluginA, absent, 0), "a connection that has no record is bound to nothing")
	require.NoError(t, f.attach(bindingPluginA, elsewhere, 0), "and the connection that the mismatched record names is not bound by it: its own record is not there")
	require.Empty(t, f.attached(bindingPluginA)[2].slots)
	require.Equal(t, []CredentialBinding{{Plugin: bindingPluginA, Connection: readable, Slot: api, Credential: token}}, f.listed(bindingPluginA, ""),
		"none of them is listed")

	f.set(bindingPluginA, foreign, api, token)
	require.NoError(t, f.attach(bindingPluginA, foreign, 1), "a set over a record that cannot be read replaces it")
	require.Equal(t, []string{api}, f.attached(bindingPluginA)[3].slots)
	require.Equal(t, BindingSavedForNextStart, f.clear(bindingPluginA, mismatched, api).Applied, "and a clear removes it, though what it bound is not known")
	require.NoError(t, f.attach(bindingPluginA, mismatched, 1))
	require.Empty(t, f.attached(bindingPluginA)[4].slots)
	require.Len(t, f.summaries(bindingPluginA), 3, "the readable record, the replaced one, and the one of the connection it named by mistake is not there")
}

// No call of the store is made while a registration of a connection is held, by a change, by a removal, by a start's question or its
// attach: whatever those need of the records is done before the registration is asked for. The probe stands in for the registration.
func TestNoCallOfTheStoreIsMadeWhileTheRegistrationOfAConnectionIsHeld(t *testing.T) {
	f := newBindingFixture(t)
	probe := &registrationProbe{running: true}
	f.probe = probe
	f.pm.credentialBinds.changes = probe
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	token, login := f.createToken(bindingPluginA, "secret-a"), f.createLogin(bindingPluginA)
	one, two := bindingConnection("one"), bindingConnection("two")
	ctx := t.Context()
	start := func(connection string, epoch uint64) error {
		if err := f.pm.LoadCredentialBindings(ctx, bindingPluginA, connection); err != nil {
			return err
		}
		defer probe.registered()()
		_ = f.pm.CredentialSourcesAttachment(bindingPluginA, connection, epoch)
		_ = f.pm.BindsCredentialSources(bindingPluginA, connection)
		return f.pm.AttachCredentialSources(ctx, bindingPluginA, connection, epoch)
	}

	require.NoError(t, start(one, 0))
	_, err := f.pm.SetCredentialBinding(ctx, bindingPluginA, one, api, token, BindingApplyNow)
	require.NoError(t, err)
	_, err = f.pm.SetCredentialBinding(ctx, bindingPluginA, one, bindingSlotNarrow, login, BindingApplyAtNextStart)
	require.NoError(t, err)
	_, err = f.pm.SetCredentialBinding(ctx, bindingPluginA, two, api, token, BindingApplyNow)
	require.NoError(t, err)
	require.NoError(t, start(one, 1))
	require.NoError(t, start(two, 0))
	_, err = f.pm.ClearCredentialBinding(ctx, bindingPluginA, one, api, BindingApplyNow)
	require.NoError(t, err)
	f.pm.ForgetCredentialBindings(ctx, bindingPluginA, two)
	require.NoError(t, start(one, 2))
	require.NoError(t, start(two, 1))

	require.EqualValues(t, 3, probe.restarts.Load(), "the three changes that asked for it restarted a connection")
	require.NotZero(t, probe.calls.Load(), "the probe saw the store calls that the changes and the loads made")
	require.Zero(t, probe.under.Load(), "and none of them was made while a registration was held")
}

// A change is made in two steps: the records, and then the table. One that is in the records and that the controller which orders the
// table could not be reached for (it answers with an error, whatever context it is given) is not left behind: the table is made all the
// same, as it is for a manager that has no controller, so that no start is told that the table is behind the records. A caller whose
// context ends while the change waits for the registration of its connection, which a controller that can be reached answers for the
// same way, is in credential_binding_giveup_child_test.go.
func TestAChangeThatIsInTheRecordsAndCouldNotBeToldToTheTableIsMadeToItAllTheSame(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	token, login := f.createToken(bindingPluginA, "secret-a"), f.createLogin(bindingPluginA)
	one := bindingConnection("one")
	ctx := t.Context()
	f.set(bindingPluginA, one, api, token)

	f.pm.credentialBinds.changes = &unreachableConnection{err: context.Canceled}
	outcome, err := f.pm.SetCredentialBinding(ctx, bindingPluginA, one, bindingSlotNarrow, login, BindingApplyNow)

	require.ErrorIs(t, err, context.Canceled, "the caller is told that the connection could not be reached")
	require.Equal(t, BindingSavedForNextStart, outcome.Applied, "and that the change is saved")
	require.Len(t, f.listed(bindingPluginA, one), 2, "the records hold it")
	awaitLanding(t, &f.pm.credentialBinds)
	require.Len(t, f.table(bindingPluginA, one), 2, "and so does the table, made as it is for a manager that has no controller")
	f.pm.credentialBinds.changes = nil

	require.NoError(t, f.attach(bindingPluginA, one, 0), "the next start")
	require.Equal(t, []string{api, bindingSlotNarrow}, f.attached(bindingPluginA)[0].slots, "and is attached the change that was saved")

	// The host that is started again over the same records reads them, whatever happened to the first one.
	f.restart()
	require.NoError(t, f.attach(bindingPluginA, one, 0))
	require.Equal(t, []string{api, bindingSlotNarrow}, f.attached(bindingPluginA)[0].slots)
}

// A change that an uninstall overtook between the records and the table is made again from its start, and finds the plugin gone: it
// is refused, and nothing of the plugin is left in the records or the table.
func TestAChangeThatAnUninstallOvertookBetweenTheRecordsAndTheTableFindsThePluginGone(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	token := f.createToken(bindingPluginA, "secret-a")
	one := bindingConnection("one")
	paused := newPausingConnection()
	f.pm.credentialBinds.changes = paused
	changed := make(chan error, 1)
	go func() {
		_, err := f.pm.SetCredentialBinding(t.Context(), bindingPluginA, one, api, token, BindingApplyAtNextStart)
		changed <- err
	}()
	receive(t, paused.entered, "the change to be in the records")
	require.Len(t, f.summaries(bindingPluginA), 1)

	_, err := f.pm.UninstallPlugin(bindingPluginA)
	require.NoError(t, err)
	paused.let()

	require.ErrorIs(t, receive(t, changed, "the change"), ErrCredentialPluginNotBound)
	require.Empty(t, f.summaries(bindingPluginA), "nothing of the plugin is left in the records")
	require.Nil(t, f.table(bindingPluginA, one), "or in the table")
}

// A change takes the gate of the writes for the whole of its write, so that the erase of an uninstall waits for it and erases what it
// wrote, and a record is never left behind for a plugin that was uninstalled.
func TestAChangeTakesTheGateOfTheWritesSoThatTheEraseOfAnUninstallWaitsForIt(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	token := f.createToken(bindingPluginA, "secret-a")
	one := bindingConnection("one")
	entered, release := parkBindingWrites(f.hooked())
	t.Cleanup(release)
	changed := make(chan error, 1)
	go func() {
		_, err := f.pm.SetCredentialBinding(t.Context(), bindingPluginA, one, api, token, BindingApplyAtNextStart)
		changed <- err
	}()
	receive(t, entered, "the change to reach the store")

	uninstalled := make(chan error, 1)
	go func() {
		_, err := f.pm.UninstallPlugin(bindingPluginA)
		uninstalled <- err
	}()

	select {
	case err := <-uninstalled:
		require.FailNow(t, "the erase of the uninstall did not wait for the change that was under way", "%v", err)
	case <-time.After(bindingSettle):
	}
	release()
	if err := receive(t, changed, "the change"); err != nil {
		require.ErrorIs(t, err, ErrCredentialPluginNotBound, "a change that the uninstall overtook is refused")
	}
	require.NoError(t, receive(t, uninstalled, "the uninstall"))
	require.Empty(t, f.summaries(bindingPluginA), "and what the change wrote was erased with the rest")
}

// The changes of one connection take turns: a change reads what the connection is bound to, writes the record and has its table made
// before the next one reads, so that two that overlap do not each write a record from what the other has not written yet, and both
// slots are bound when both are done.
func TestTwoChangesOfOneConnectionTakeTurnsAndNeitherIsLost(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	token, login := f.createToken(bindingPluginA, "secret-a"), f.createLogin(bindingPluginA)
	one := bindingConnection("one")
	paused := newPausingConnection()
	t.Cleanup(paused.let)
	f.pm.credentialBinds.changes = paused
	first, second := make(chan error, 1), make(chan error, 1)
	go func() {
		_, err := f.pm.SetCredentialBinding(t.Context(), bindingPluginA, one, api, token, BindingApplyAtNextStart)
		first <- err
	}()
	receive(t, paused.entered, "the first change to be in the records")

	go func() {
		_, err := f.pm.SetCredentialBinding(t.Context(), bindingPluginA, one, bindingSlotNarrow, login, BindingApplyAtNextStart)
		second <- err
	}()

	select {
	case err := <-second:
		require.FailNow(t, "the second change was made before the first was applied", "%v", err)
	case <-time.After(bindingSettle):
	}
	require.Equal(t, []CredentialBinding{{Plugin: bindingPluginA, Connection: one, Slot: api, Credential: token}}, f.listed(bindingPluginA, one),
		"the second change has not written its record: it would write one without the slot of the first")
	paused.let()
	require.NoError(t, receive(t, first, "the first change"))
	require.NoError(t, receive(t, second, "the second change"))
	require.Len(t, f.listed(bindingPluginA, one), 2, "both are in the records")
	require.Len(t, f.table(bindingPluginA, one), 2, "and in the table")
}
