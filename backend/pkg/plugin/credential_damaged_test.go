package plugin

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/keycustody"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// recordDamage is the ids of the records that a test makes fail authentication, as a record fails it that the file is intact for.
type recordDamage struct {
	mu  sync.Mutex
	ids map[string]struct{}
}

func (d *recordDamage) mark(ids ...string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, id := range ids {
		d.ids[id] = struct{}{}
	}
}

func (d *recordDamage) has(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, damaged := d.ids[id]
	return damaged
}

func (d *recordDamage) clear(id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.ids, id)
}

// damagingStore is a store in which the records that the damage names fail authentication, as the real store tells them: Get answers
// credentialstore.ErrRecordDamaged and nothing of the record, List fails for them, ListWithDamaged lists them as damaged with what the
// store keeps in the clear, and a Put or a Delete replaces or removes one without opening it.
type damagingStore struct {
	recordStore
	damage *recordDamage
}

func (s *damagingStore) Get(ctx context.Context, id string) (credentialstore.Record, error) {
	if s.damage.has(id) {
		return credentialstore.Record{}, credentialstore.ErrRecordDamaged
	}
	return s.recordStore.Get(ctx, id)
}

func (s *damagingStore) List(ctx context.Context, owner string, kind credentialstore.Kind) ([]credentialstore.Summary, error) {
	listed, err := s.recordStore.List(ctx, owner, kind)
	if err != nil {
		return nil, err
	}
	for _, summary := range listed {
		if s.damage.has(summary.ID) {
			return nil, credentialstore.ErrRecordDamaged
		}
	}
	return listed, nil
}

func (s *damagingStore) ListWithDamaged(ctx context.Context, owner string, kind credentialstore.Kind) ([]credentialstore.Summary, error) {
	listed, err := s.recordStore.ListWithDamaged(ctx, owner, kind)
	if err != nil {
		return nil, err
	}
	for i, summary := range listed {
		if s.damage.has(summary.ID) {
			listed[i] = credentialstore.Summary{ID: summary.ID, Owner: summary.Owner, Kind: summary.Kind, Damaged: true}
		}
	}
	return listed, nil
}

func (s *damagingStore) Put(ctx context.Context, record credentialstore.Record) error {
	err := s.recordStore.Put(ctx, record)
	if err == nil {
		s.damage.clear(record.ID)
	}
	return err
}

func (s *damagingStore) Delete(ctx context.Context, id string) error {
	err := s.recordStore.Delete(ctx, id)
	if err == nil {
		s.damage.clear(id)
	}
	return err
}

// damagingOver puts the damage in front of the store that the fixture's host holds.
func damagingOver(f *bindingFixture) *recordDamage {
	damage := &recordDamage{ids: map[string]struct{}{}}
	f.held = &damagingStore{recordStore: f.held, damage: damage}
	return damage
}

// damagingOverChain puts the damage in front of the stores that the chain's host reads its records from.
func damagingOverChain(c *bindingChain) *recordDamage {
	damage := &recordDamage{ids: map[string]struct{}{}}
	inner := c.records.storeFor
	c.records.storeFor = func(ctx context.Context) (recordStore, error) {
		store, err := inner(ctx)
		if err != nil {
			return nil, err
		}
		return &damagingStore{recordStore: store, damage: damage}, nil
	}
	return damage
}

// The record of one connection's bindings fails authentication: the start of that connection is refused with a class of its own (not
// the class of a credential that is required, and not that of a store that cannot be read), the start of every other connection of the
// plugin goes on as it did, and the connection is never attached as one that is bound to nothing.
func TestADamagedRecordOfBindingsRefusesTheStartOfItsConnectionAloneAndWithAClassOfItsOwn(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	token := f.createToken(bindingPluginA, "secret-a")
	bound, damaged, unbound := bindingConnection("bound"), bindingConnection("damaged"), bindingConnection("unbound")
	f.set(bindingPluginA, bound, api, token)
	f.set(bindingPluginA, damaged, api, token)
	f.restart()
	damagingOver(f).mark(bindingRecordID(bindingPluginA, damaged))

	require.Equal(t, resource.ErrCredentialRecordDamaged, f.attach(bindingPluginA, damaged, 0))
	require.Equal(t, resource.ErrCredentialRecordDamaged, f.attach(bindingPluginA, damaged, 1), "and at every epoch")
	require.NoError(t, f.attach(bindingPluginA, bound, 0), "a connection that is bound starts on what it is bound to")
	require.NoError(t, f.attach(bindingPluginA, unbound, 0), "and one that is bound to nothing starts as it did")

	attached := f.attached(bindingPluginA)
	require.Len(t, attached, 2, "the damaged connection was attached nothing: it is not started as one that is bound to nothing")
	require.Equal(t, []string{api}, attached[0].slots)
	require.Empty(t, attached[1].slots)
}

// The way out of a damaged record of bindings: it is listed as damaged, with the connection that was asked for and nothing else, and
// clearing the connection's binding removes it, whatever slot is named, after which the connection is bound to nothing and can be
// bound again.
func TestTheBindingsOfAConnectionWhoseRecordIsDamagedAreListedAsDamagedAndClearingThemRemovesTheRecord(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	token := f.createToken(bindingPluginA, "secret-a")
	bound, damaged := bindingConnection("bound"), bindingConnection("damaged")
	f.set(bindingPluginA, bound, api, token)
	f.set(bindingPluginA, damaged, api, token)
	f.restart()
	damage := damagingOver(f)
	damagedID := bindingRecordID(bindingPluginA, damaged)
	damage.mark(damagedID)

	require.Equal(t, []CredentialBinding{{Plugin: bindingPluginA, Connection: damaged, Damaged: true}}, f.listed(bindingPluginA, damaged),
		"the connection that was asked for, and no slot and no credential, which nothing says")
	require.Equal(t, []CredentialBinding{{Plugin: bindingPluginA, Connection: bound, Slot: api, Credential: token}}, f.listed(bindingPluginA, bound),
		"a healthy record is listed as it was")
	require.Equal(t, []CredentialBinding{
		{Plugin: bindingPluginA, Damaged: true},
		{Plugin: bindingPluginA, Connection: bound, Slot: api, Credential: token},
	}, f.listed(bindingPluginA, ""), "all of them: the damaged record names no connection, its id being a digest")

	outcome := f.clear(bindingPluginA, damaged, "a slot that the plugin never defined")
	require.Equal(t, BindingSavedForNextStart, outcome.Applied)
	require.False(t, damage.has(damagedID), "the record is removed")
	require.Empty(t, f.listed(bindingPluginA, damaged))
	require.NoError(t, f.attach(bindingPluginA, damaged, 0), "the connection is bound to nothing, and starts as such")
	require.Equal(t, []CredentialBinding{{Plugin: bindingPluginA, Connection: bound, Slot: api, Credential: token}}, f.listed(bindingPluginA, ""))

	f.set(bindingPluginA, damaged, api, token)
	require.NoError(t, f.attach(bindingPluginA, damaged, 1), "and it can be bound again")
	require.Equal(t, []string{api}, f.attached(bindingPluginA)[1].slots)
}

// A binding can also be made over a damaged record, which replaces it: the change of a connection's binding is always made over a
// record that cannot be read.
func TestABindingMadeOverADamagedRecordReplacesIt(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	token := f.createToken(bindingPluginA, "secret-a")
	damaged := bindingConnection("damaged")
	f.set(bindingPluginA, damaged, api, token)
	f.restart()
	damage := damagingOver(f)
	damage.mark(bindingRecordID(bindingPluginA, damaged))

	f.set(bindingPluginA, damaged, api, token)

	require.False(t, damage.has(bindingRecordID(bindingPluginA, damaged)))
	require.NoError(t, f.attach(bindingPluginA, damaged, 0))
	require.Equal(t, []string{api}, f.attached(bindingPluginA)[0].slots)
}

// A credential whose record fails authentication is listed with its id and a status of its own, which is all that is known of it. It
// does not take the others with it: a connection bound to another credential starts as before, and another binding can be made. The
// connection bound to it is refused with the class of a damaged record, not of a credential that is required; it cannot be bound to
// anything new; and deleting it, the way out, works, after which the connection is refused as one whose credential is gone.
func TestADamagedCredentialIsListedWithItsIdRefusesOnlyTheConnectionsBoundToItAndCanBeDeleted(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	good, bad := f.createToken(bindingPluginA, "secret-good"), f.createToken(bindingPluginA, "secret-bad")
	one, two, three := bindingConnection("one"), bindingConnection("two"), bindingConnection("three")
	f.set(bindingPluginA, one, api, good)
	f.set(bindingPluginA, two, api, bad)
	f.restart()
	damage := damagingOver(f)
	damage.mark(string(bad))
	stored := f.pm.StoredCredentials()
	ctx := t.Context()

	infos, err := stored.List(ctx, bindingPluginA)
	require.NoError(t, err)
	require.Len(t, infos, 2)
	require.Equal(t, CredentialInfo{ID: bad, Plugin: bindingPluginA, Status: CredentialDamaged}, infos[0],
		"a damaged credential is its id and its status, and nothing else is known of it")
	require.Equal(t, good, infos[1].ID)
	require.Equal(t, CredentialReady, infos[1].Status)

	require.Equal(t, resource.ErrCredentialRecordDamaged, f.attach(bindingPluginA, two, 0), "the connection bound to the damaged credential")
	require.NoError(t, f.attach(bindingPluginA, one, 0), "a connection bound to a healthy credential starts as before")
	f.set(bindingPluginA, three, api, good)
	require.NoError(t, f.attach(bindingPluginA, three, 0), "and a new binding to a healthy credential is made and starts")

	_, err = f.pm.SetCredentialBinding(ctx, bindingPluginA, three, api, bad, BindingApplyAtNextStart)
	var unavailable *CredentialsUnavailableError
	require.ErrorAs(t, err, &unavailable, "nothing is bound to a damaged credential")
	require.Equal(t, StoredReasonRecordUnreadable, unavailable.Reason)
	_, err = stored.Info(ctx, bindingPluginA, bad)
	require.ErrorAs(t, err, &unavailable)
	require.Equal(t, StoredReasonRecordUnreadable, unavailable.Reason)
	require.Len(t, f.attached(bindingPluginA), 2, "the connection that the damaged credential refused was attached nothing")
	require.Equal(t, []string{api}, f.attached(bindingPluginA)[1].slots, "and the refusals changed nothing of a healthy connection's binding")

	require.NoError(t, stored.Delete(ctx, bindingPluginA, bad), "the way out")
	require.False(t, damage.has(string(bad)))
	infos, err = stored.List(ctx, bindingPluginA)
	require.NoError(t, err)
	require.Len(t, infos, 1)
	require.Equal(t, good, infos[0].ID)
	require.Equal(t, resource.ErrCredentialRequired, f.attach(bindingPluginA, two, 0),
		"its credential is gone now: credential required, as it is for any binding whose credential was deleted")
}

// An owner removes a record that fails authentication only if the store lists it as the owner's: the owner of such a record cannot be
// read from it, and the store's list keeps it in the clear.
func TestAnOwnerCannotRemoveAnotherOwnersDamagedRecord(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	token := f.createToken(bindingPluginA, "secret-a")
	one := bindingConnection("one")
	f.set(bindingPluginA, one, api, token)
	damage := damagingOver(f)
	id := bindingRecordID(bindingPluginA, one)
	damage.mark(id)
	ctx := t.Context()
	other, err := f.records.OwnerView(ctx, bindingPluginB)
	require.NoError(t, err)
	owner, err := f.records.OwnerView(ctx, bindingPluginA)
	require.NoError(t, err)

	require.ErrorIs(t, other.Delete(ctx, id), credentialstore.ErrNotFound, "it is not found for another owner")
	listed, err := owner.ListWithDamaged(ctx, credentialstore.KindBinding)
	require.NoError(t, err)
	require.Len(t, listed, 1, "and it is still there")
	require.True(t, listed[0].Damaged)

	require.NoError(t, owner.Delete(ctx, id))
	listed, err = owner.ListWithDamaged(ctx, credentialstore.KindBinding)
	require.NoError(t, err)
	require.Empty(t, listed)
}

// A read of the plugin's bindings that a change overtook every time it was made is not a store that cannot be read: the store was
// readable, and the start is refused as one that cannot be told what its connection is bound to, which waiting for the store does not
// end and a credential is not asked for.
func TestAReadOfBindingsThatWasOvertakenEveryTimeIsNotAStoreThatCannotBeRead(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	token := f.createToken(bindingPluginA, "secret-a")
	one := bindingConnection("one")
	f.set(bindingPluginA, one, api, token)
	f.restart()
	f.hooked().hooks(func(_ string, next func() (credentialstore.Record, error)) (credentialstore.Record, error) {
		b := &f.pm.credentialBinds
		b.mu.Lock()
		b.movedLocked(bindingPluginA, false)
		b.mu.Unlock()
		return next()
	}, nil)

	err := f.attach(bindingPluginA, one, 0)

	require.Equal(t, resource.ErrCredentialRequired, err)
	require.NotEqual(t, resource.ErrCredentialStoreUnreadable, err)
}

// Which reasons a store can be unusable for end by themselves, on a host that has a keychain and on one that has none: the status says
// so, and a person is not told to wait for what only a person ends, nor to do something for what ends by itself. A reason that the
// credential API gains has to be given a row, here, to be told at all.
func TestEachReasonOfAStoreThatCannotBeUsedSaysWhetherItClearsByItself(t *testing.T) {
	retry, user := StoreRecoveryRetry, StoreRecoveryUser
	// want is the recovery on a host that has a keychain, and on one that has none.
	want := map[StoredReason][2]StoreRecovery{ //nolint:exhaustive // The table is of the reasons that a store is unusable for; the test checks it against the words.
		StoredReasonCustodyLocked:      {retry, retry},
		StoredReasonNoCustody:          {retry, user},
		StoredReasonKeyMissing:         {user, user},
		StoredReasonKindMismatch:       {user, user},
		StoredReasonDamaged:            {user, user},
		StoredReasonUnsupportedVersion: {user, user},
		StoredReasonErasureOwed:        {user, user},
		StoredReasonOwedListUnreadable: {user, user},
		StoredReasonRecordUnreadable:   {user, user},
		StoredReasonIO:                 {retry, retry},
		StoredReasonUnavailable:        {retry, retry},
	}
	var unusable, listed []StoredReason
	for reason, words := range storedReasonWords() {
		if words.kind == apperror.TypeCredentialStoreUnavailable {
			unusable = append(unusable, reason)
		}
	}
	for reason := range want {
		listed = append(listed, reason)
	}
	require.ElementsMatch(t, unusable, listed, "every reason that a store can be unusable for says whether it ends by itself")

	withKeychain := &CredentialRecords{custody: keycustody.Kind("macos-keychain")}
	withNone := &CredentialRecords{custody: keycustody.KindUnavailable}
	for reason, recoveries := range want {
		for i, records := range []*CredentialRecords{withKeychain, withNone} {
			status := records.unusable(reason)
			require.Equal(t, CredentialStoreStatus{Usable: false, Reason: reason, Recovery: recoveries[i]}, status, "%s, host %d", reason, i)
		}
	}
}

// scriptedChanges is the controller's ordering of a change for a manager that has none: the connection runs, and the restart that the
// change asks for is answered as the test says.
type scriptedChanges struct {
	declined bool
	restart  error
}

func (scriptedChanges) ChangeConnectionCredentials(
	ctx context.Context, _, _ string, change func(context.Context) error,
) (bool, error) {
	return true, change(ctx)
}

func (s scriptedChanges) RestartRunningConnection(context.Context, string, string) (bool, error) {
	return s.declined, s.restart
}

// The outcome of a change that asked for a restart says what became of the connection: restarted; saved for the next start with the
// failure of the restart; or saved for the next start because the host no longer took the connection to be running when the restart was
// due, which is true whether a user stopped it, the plugin crashed or its profile was retired, and only then.
func TestTheOutcomeOfAChangeThatAskedForARestartSaysWhetherTheConnectionStoppedMeanwhile(t *testing.T) {
	failure := errors.New("the start failed")
	for name, row := range map[string]struct {
		changes scriptedChanges
		want    BindingOutcome
	}{
		"the host no longer takes the connection to be running": {
			scriptedChanges{declined: true}, BindingOutcome{Applied: BindingSavedForNextStart, StoppedMeanwhile: true},
		},
		"the connection was started again": {
			scriptedChanges{}, BindingOutcome{Applied: BindingRestarted},
		},
		"the start failed before the set was attached": {
			scriptedChanges{restart: failure}, BindingOutcome{Applied: BindingSavedForNextStart, Restart: failure},
		},
	} {
		f := newBindingFixture(t)
		f.install(bindingPluginA, bindingInventory(bindingPluginA))
		token := f.createToken(bindingPluginA, "secret-a")
		f.pm.credentialBinds.changes = row.changes

		outcome, err := f.pm.SetCredentialBinding(t.Context(), bindingPluginA, bindingConnection("one"), api, token, BindingApplyNow)

		require.NoError(t, err, name)
		require.Equal(t, row.want, outcome, name)
	}
}

// A credential that its watchers had while it could be read, and whose record then fails authentication, is deleted all the same, and
// its watchers are told that it is gone: a connection does not go on using what the user removed because the host could no longer
// read it. The record has no revision to give, so they are told the one after the last that each was told of.
func TestDeletingACredentialWhoseRecordFailsAuthenticationEndsItsWatchersAtTheRevisionAfterTheirLast(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	damage := damagingOver(f)
	stored := f.pm.StoredCredentials()
	id := f.createToken(bindingPluginA, "secret-1")
	told := make(chan credential.Replacement, 4)
	snapshot, cancel, err := stored.Subscribe(t.Context(), credentialhost.Requester{Plugin: bindingPluginA, Connection: "conn-1", Slot: api}, id,
		func(r credential.Replacement) { told <- r })
	require.NoError(t, err)
	t.Cleanup(cancel)

	damage.mark(string(id))
	require.NoError(t, stored.Delete(t.Context(), bindingPluginA, id))

	gone := receive(t, told, "the watcher to be told that the credential is gone")
	require.Equal(t, credential.StatusUnbound, gone.Status)
	require.Equal(t, snapshot.Revision+1, gone.Revision, "at the revision after the last that it was told of")
}
