package plugin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/keycustody"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The credentials that users enter by hand (credential_stored.go) and the lease source over them
// (credential_stored_source.go), over a real credential store in a real state root, opened with the development custody, and
// with what each plugin pinned of its declarations given by the test. The same API and source are run against the declarations
// of a real plugin process in credential_stored_child_test.go.

const (
	storedPluginA = "stored-a"
	storedPluginB = "stored-b"
	// storedSentinel is put into material, labels and the names of fields: what nothing that is logged, returned as an error,
	// listed or printed may hold, and what no file of the state root may hold in the clear. It is not a secret's shape, so
	// that the host's own redaction does not hide it.
	storedSentinel = "stored-sentinel-5f1c7e2a9b"
)

// storedInventory is what a plugin that declares a type with one required secret field (token), a type with a required, a
// secret and an optional field (login), and a type that extends a canonical one and adds an optional field (jwt), and takes
// them and two canonical types in a slot, pinned of its declarations.
func storedInventory(owner string) credential.Inventory {
	return credential.Inventory{
		Types: []credential.TypeDeclaration{
			{ID: owner + ".token/v1", Fields: []credential.Field{{Name: "token", Secret: true, Required: true}}},
			{ID: owner + ".login/v1", Fields: []credential.Field{
				{Name: "user", Required: true}, {Name: "secret", Secret: true, Required: true}, {Name: "note"},
			}},
			{ID: owner + ".jwt/v1", Extends: credential.TypeBearer, Fields: []credential.Field{{Name: "audience"}}},
		},
		Slots: []credential.Slot{{Name: "api", Accepts: []string{
			owner + ".token/v1", owner + ".login/v1", owner + ".jwt/v1", credential.TypeBearer, credential.TypeBasic,
		}}},
	}
}

func tokenOf(owner string) string { return owner + ".token/v1" }
func loginOf(owner string) string { return owner + ".login/v1" }
func jwtOf(owner string) string   { return owner + ".jwt/v1" }

// material makes a material of the text values.
func material(fields map[string]string) credential.Material {
	m := make(credential.Material, len(fields))
	for name, value := range fields {
		m[name] = []byte(value)
	}
	return m
}

func tokenMaterial(token string) credential.Material {
	return material(map[string]string{"token": token})
}

// storedFixture is the stored credentials over a real store in a real state root.
type storedFixture struct {
	t *testing.T
	// cf is the state root, the key custody and the manager that the store is over.
	cf  *credentialStoreFixture
	svc *appstate.Service
	// flaky is the key custody that a test makes fail; custody is what the store is opened with now, which is that custody or
	// what a test puts in its place.
	flaky   *flakyCustody
	custody keycustody.Custody
	logs    *rawLogs

	mu    sync.Mutex
	bound map[string]credential.Inventory

	store   *credentialstore.Store
	records *CredentialRecords
	stored  *StoredCredentials
}

// newStoredFixture is a host that has started over an empty state root. The plugins that it binds are those of bind.
func newStoredFixture(t *testing.T, bind ...string) *storedFixture {
	t.Helper()
	return storedOver(t, newCredentialStoreFixtureFor(t), bind...)
}

// storedOver is a host that has started over the state root of the fixture, with its key custody.
func storedOver(t *testing.T, cf *credentialStoreFixture, bind ...string) *storedFixture {
	t.Helper()
	f := &storedFixture{
		t: t, cf: cf, svc: cf.svc, flaky: cf.custody, custody: cf.custody, logs: &rawLogs{}, bound: map[string]credential.Inventory{},
	}
	f.bind(bind...)
	f.start()
	return f
}

// start is what the host does at its start over the state root: it opens the store and makes the records and the stored
// credentials over it. What an earlier start made is left as it is, which is what a restart leaves.
func (f *storedFixture) start() {
	f.t.Helper()
	store, err := credentialstore.Open(context.Background(), f.svc.RootDir(), f.custody, time.Now)
	require.NoError(f.t, err)
	logger := logging.New(logging.Config{Name: "omniview", Backend: f.logs, Level: logging.NewLevelController(logging.LevelDebug)})
	f.store = store
	f.records = NewCredentialRecords(f.svc.RootDir(), storeOf(store), f.custody.Kind(), logger)
	f.stored = newStoredCredentials(f.records, f.pinned)
}

// through puts a store in front of the real one: the records and the stored credentials are made over it, as they are over the
// real one at a start. What was stored stays where it is.
func (f *storedFixture) through(wrap func(*credentialstore.Store) recordStore) {
	f.t.Helper()
	front := wrap(f.store)
	f.records = recordsOver(f.svc.RootDir(), func(context.Context) (recordStore, error) { return front, nil }, f.custody.Kind(), f.records.logger)
	f.stored = newStoredCredentials(f.records, f.pinned)
}

// bind pins the declarations of storedInventory for each plugin, as the bind of a loaded plugin does.
func (f *storedFixture) bind(plugins ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, id := range plugins {
		f.bound[id] = storedInventory(id)
	}
}

// unbind forgets what the plugin pinned, as the retirement of its bind does.
func (f *storedFixture) unbind(plugin string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.bound, plugin)
}

func (f *storedFixture) pinned(plugin string) (credential.Inventory, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	inventory, ok := f.bound[plugin]
	return inventory, ok
}

func who(plugin string) credentialhost.Requester {
	return credentialhost.Requester{Plugin: plugin, Connection: "conn-1", Slot: "api"}
}

// create makes a credential, and requires that it is made.
func (f *storedFixture) create(plugin, typeID, label string, m credential.Material) credentialhost.CredentialID {
	f.t.Helper()
	id, err := f.stored.Create(context.Background(), plugin, NewCredential{Type: typeID, Label: label, Material: m})
	require.NoError(f.t, err)
	return id
}

func (f *storedFixture) createToken(plugin, token string) credentialhost.CredentialID {
	f.t.Helper()
	return f.create(plugin, tokenOf(plugin), "a token", tokenMaterial(token))
}

// lease is the lease the source serves to the plugin, which the test releases when it has read it with read.
func (f *storedFixture) lease(plugin string, id credentialhost.CredentialID) (credential.Lease, error) {
	return f.stored.Lease(context.Background(), who(plugin), id)
}

// leased reads the revision and the text of a field of the credential's lease, and gives the lease back.
func (f *storedFixture) leased(plugin string, id credentialhost.CredentialID, field string) (uint64, string) {
	f.t.Helper()
	lease, err := f.lease(plugin, id)
	require.NoError(f.t, err)
	revision, text := lease.Revision, string(lease.Material[field])
	f.stored.Release(lease)
	return revision, text
}

// info is the information the plugin's list has of the credential.
func (f *storedFixture) info(plugin string, id credentialhost.CredentialID) CredentialInfo {
	f.t.Helper()
	infos, err := f.stored.List(context.Background(), plugin)
	require.NoError(f.t, err)
	for _, info := range infos {
		if info.ID == id {
			return info
		}
	}
	require.FailNow(f.t, "the credential is not listed")
	return CredentialInfo{}
}

// watch subscribes to the credential as the registry does, and returns what it is told: the snapshot and a channel of the
// notifications that follow.
func (f *storedFixture) watch(plugin string, id credentialhost.CredentialID) (credential.Replacement, <-chan credential.Replacement, func()) {
	f.t.Helper()
	told := make(chan credential.Replacement, 64)
	snapshot, cancel, err := f.stored.Subscribe(context.Background(), who(plugin), id, func(r credential.Replacement) { told <- r })
	require.NoError(f.t, err)
	f.t.Cleanup(cancel)
	return snapshot, told, cancel
}

// nothingToldYet requires that nothing was told to the watcher.
func nothingToldYet(t *testing.T, told <-chan credential.Replacement, why string) {
	t.Helper()
	select {
	case r := <-told:
		require.FailNow(t, "a notification was made: "+why, "%v", r)
	default:
	}
}

func TestACredentialIsMadeListedRenamedReplacedAndDeleted(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	ctx := context.Background()

	id := f.create(storedPluginA, tokenOf(storedPluginA), "Production token", tokenMaterial("secret-one"))

	require.Len(t, id, 26, "the id is 128 random bits as text")
	info := f.info(storedPluginA, id)
	require.Equal(t, CredentialInfo{
		ID: id, Plugin: storedPluginA, Type: tokenOf(storedPluginA), Label: "Production token", Created: info.Created,
		Updated: info.Updated, Revision: 1, Status: CredentialReady, Kind: CredentialKindStored,
	}, info)
	require.False(t, info.Created.IsZero())
	require.False(t, info.Updated.IsZero())
	revision, text := f.leased(storedPluginA, id, "token")
	require.EqualValues(t, 1, revision, "a credential starts at revision 1")
	require.Equal(t, "secret-one", text)

	require.NoError(t, f.stored.Rename(ctx, storedPluginA, id, "Staging token"))
	renamed := f.info(storedPluginA, id)
	require.Equal(t, "Staging token", renamed.Label)
	require.EqualValues(t, 1, renamed.Revision, "a rename changes nothing that a lease says, so the revision stays")
	require.Equal(t, info.Created, renamed.Created)
	revision, text = f.leased(storedPluginA, id, "token")
	require.EqualValues(t, 1, revision)
	require.Equal(t, "secret-one", text)

	next, err := f.stored.Replace(ctx, storedPluginA, id, tokenMaterial("secret-two"))
	require.NoError(t, err)
	require.EqualValues(t, 2, next)
	revision, text = f.leased(storedPluginA, id, "token")
	require.EqualValues(t, 2, revision)
	require.Equal(t, "secret-two", text)
	require.Equal(t, "Staging token", f.info(storedPluginA, id).Label, "a replacement keeps the label")

	require.NoError(t, f.stored.Delete(ctx, storedPluginA, id))
	infos, err := f.stored.List(ctx, storedPluginA)
	require.NoError(t, err)
	require.Empty(t, infos)
	_, err = f.lease(storedPluginA, id)
	require.ErrorIs(t, err, credentialhost.ErrNotConfigured)
	require.ErrorIs(t, f.stored.Delete(ctx, storedPluginA, id), ErrCredentialNotFound)
	_, err = f.stored.Replace(ctx, storedPluginA, id, tokenMaterial("secret-three"))
	require.ErrorIs(t, err, ErrCredentialNotFound)
	require.ErrorIs(t, f.stored.Rename(ctx, storedPluginA, id, "again"), ErrCredentialNotFound)
}

func TestAListHasMetadataOnlyAndATypeThatCannotHoldAnythingElse(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	id := f.create(storedPluginA, tokenOf(storedPluginA), "label-"+storedSentinel, tokenMaterial("secret-"+storedSentinel))

	infos, err := f.stored.List(context.Background(), storedPluginA)
	require.NoError(t, err)
	require.Len(t, infos, 1)

	// No field of the type, nor of a type that it holds, can hold bytes, a handle or material: only text, numbers and times.
	typ := reflect.TypeFor[CredentialInfo]()
	requireMetadataOnly(t, typ)
	require.Equal(t, reflect.TypeFor[time.Time](), typ.FieldByIndex([]int{4}).Type)
	require.Equal(t, reflect.TypeFor[time.Time](), typ.FieldByIndex([]int{5}).Type)

	// What the list says of the credential, in every rendering, has its label and nothing of its material.
	encoded, err := json.Marshal(infos)
	require.NoError(t, err)
	rendered := fmt.Sprintf("%v|%+v|%#v|%s", infos, infos, infos, encoded)
	require.Contains(t, rendered, "label-"+storedSentinel, "a control: the label is listed")
	require.Contains(t, rendered, string(id))
	require.NotContains(t, rendered, "secret-"+storedSentinel)
	require.NotContains(t, rendered, "handle")
}

// requireMetadataOnly requires that no field of the struct type, nor of a struct type that it holds (directly or through a pointer), could
// hold more than text, a number, a time, or a map from text to text: the values of the typed parameters of an issuer, which the SDK holds
// to printable text and never makes secret.
func requireMetadataOnly(t *testing.T, typ reflect.Type) {
	t.Helper()
	for i := range typ.NumField() {
		field := typ.Field(i)
		held := field.Type
		if held.Kind() == reflect.Pointer {
			held = held.Elem()
		}
		kind := held.Kind()
		if kind == reflect.Struct && held != reflect.TypeFor[time.Time]() {
			requireMetadataOnly(t, held)
			continue
		}
		if kind == reflect.Map && held.Key().Kind() == reflect.String && held.Elem().Kind() == reflect.String {
			continue
		}
		if kind != reflect.String && kind != reflect.Uint64 && kind != reflect.Int64 && kind != reflect.Struct {
			require.FailNow(t, "a field of "+typ.Name()+" could hold more than text, a number or a time", "%s is a %s", field.Name, kind)
		}
	}
}

func TestAnIdIsNeverMadeUnderARecordThatIsThereAndAConflictIsAnotherId(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	probe := &idProbeStore{Store: f.store}
	f.through(func(*credentialstore.Store) recordStore { return probe })

	// The first id that Create reads is held by a record already (the record of a credential of the plugin's own), and the
	// second is refused by the store as another owner's: neither is made again, and a third is.
	probe.occupied, probe.conflicts = 1, 1
	id := f.createToken(storedPluginA, "secret-one")

	require.Len(t, probe.probed, 3, "three ids were tried")
	require.Equal(t, string(id), probe.probed[2])
	require.Len(t, probe.written, 2, "the first was not written to at all, and the second was refused")
	require.NotEqual(t, probe.probed[0], string(id))
	require.NotContains(t, probe.written, probe.probed[0], "an id that is taken is never written to")
	require.Len(t, map[string]bool{probe.probed[0]: true, probe.probed[1]: true, probe.probed[2]: true}, 3)
}

// idProbeStore is a store that says what Create asks of it: the first reads of an id say that a record is there, and the first
// writes say that the id is another owner's.
type idProbeStore struct {
	*credentialstore.Store
	mu        sync.Mutex
	occupied  int
	conflicts int
	probed    []string
	written   []string
}

func (s *idProbeStore) Get(ctx context.Context, id string) (credentialstore.Record, error) {
	s.mu.Lock()
	s.probed = append(s.probed, id)
	occupied := s.occupied > 0
	if occupied {
		s.occupied--
	}
	s.mu.Unlock()
	if occupied {
		return credentialstore.Record{ID: id, Owner: storedPluginA, Kind: credentialstore.KindCredential}.WithSecret([]byte("occupied")), nil
	}
	return s.Store.Get(ctx, id)
}

func (s *idProbeStore) Put(ctx context.Context, record credentialstore.Record) error {
	s.mu.Lock()
	s.written = append(s.written, record.ID)
	conflict := s.conflicts > 0
	if conflict {
		s.conflicts--
	}
	s.mu.Unlock()
	if conflict {
		return credentialstore.ErrConflict
	}
	return s.Store.Put(ctx, record)
}

func TestAPluginCanNeitherLeaseListChangeNorDeleteAnotherPluginsCredentialWithItsExactId(t *testing.T) {
	f := newStoredFixture(t, storedPluginA, storedPluginB)
	ctx := context.Background()
	id := f.createToken(storedPluginA, "secret-of-a")
	other := f.createToken(storedPluginB, "secret-of-b")
	unknown := credentialhost.CredentialID("abcdefghijklmnopqrstuvwxyz")

	// The source: another plugin's id is an id that was never configured, whatever the call, and what an unknown id is.
	for name, target := range map[string]credentialhost.CredentialID{"another plugin's": id, "unknown": unknown} {
		_, err := f.lease(storedPluginB, target)
		require.ErrorIs(t, err, credentialhost.ErrNotConfigured, name)
		_, ok := f.stored.Current(ctx, who(storedPluginB), target)
		require.False(t, ok, name)
		_, _, err = f.stored.Subscribe(ctx, who(storedPluginB), target, func(credential.Replacement) {})
		require.ErrorIs(t, err, credentialhost.ErrNotConfigured, name)
	}
	lease, errOwn := f.lease(storedPluginA, id)
	require.NoError(t, errOwn)
	f.stored.Release(lease)

	// A rejection that plugin B reports of plugin A's credential, with the very handle and revision of its lease, does nothing.
	lease, err := f.lease(storedPluginA, id)
	require.NoError(t, err)
	handle, revision := bytes.Clone(lease.Handle), lease.Revision
	f.stored.Release(lease)
	require.NoError(t, f.stored.Reject(ctx, who(storedPluginB), id, handle, revision))
	require.Equal(t, CredentialReady, f.info(storedPluginA, id).Status)
	require.EqualValues(t, 1, f.info(storedPluginA, id).Revision)

	// The API: another plugin cannot list, replace, rename or delete it, and what it is told is what an unknown id is told.
	infos, err := f.stored.List(ctx, storedPluginB)
	require.NoError(t, err)
	require.Len(t, infos, 1, "plugin B lists its own credential")
	require.Equal(t, other, infos[0].ID)
	_, replaceErr := f.stored.Replace(ctx, storedPluginB, id, tokenMaterial("stolen"))
	_, unknownReplaceErr := f.stored.Replace(ctx, storedPluginB, unknown, tokenMaterial("stolen"))
	renameErr := f.stored.Rename(ctx, storedPluginB, id, "stolen")
	deleteErr := f.stored.Delete(ctx, storedPluginB, id)
	for _, err := range []error{replaceErr, renameErr, deleteErr} {
		require.ErrorIs(t, err, ErrCredentialNotFound)
	}
	require.Equal(t, unknownReplaceErr.Error(), replaceErr.Error(), "nothing tells another plugin's id from an unknown one")

	// It is all as it was.
	revision, text := f.leased(storedPluginA, id, "token")
	require.EqualValues(t, 1, revision)
	require.Equal(t, "secret-of-a", text)
	require.Equal(t, "a token", f.info(storedPluginA, id).Label)
	_, text = f.leased(storedPluginB, other, "token")
	require.Equal(t, "secret-of-b", text)
}

func TestWhatALeaseCarriesAndThatEachLeaseIsACopyThatReleaseWipes(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	id := f.create(storedPluginA, loginOf(storedPluginA), "login", material(map[string]string{"user": "ana", "secret": "pw-1", "note": "n"}))

	first, err := f.lease(storedPluginA, id)
	require.NoError(t, err)
	second, err := f.lease(storedPluginA, id)
	require.NoError(t, err)

	require.Equal(t, loginOf(storedPluginA), first.Type)
	require.Equal(t, credential.IssuerRef{Plugin: storedPluginA, Issuer: storedLeaseIssuer}, first.Issuer)
	require.EqualValues(t, 1, first.Revision)
	require.True(t, first.Expiry.IsStatic(), "a pasted secret has no deadline")
	require.Equal(t, credential.TTLBound, first.Revocation)
	require.False(t, first.Renewable)
	require.True(t, first.RenewAfter.IsZero())
	require.Zero(t, first.MaxTTL)
	require.Empty(t, first.ParentLeases)
	require.Len(t, first.Handle, storedHandleBytes)
	require.Equal(t, credential.Material{"user": []byte("ana"), "secret": []byte("pw-1"), "note": []byte("n")}, first.Material)
	require.Equal(t, first.Handle, second.Handle, "one revision has one handle")

	// Each lease has bytes of its own: wiping one leaves the other as it is.
	firstSecret, firstHandle := first.Material["secret"], first.Handle
	f.stored.Release(first)
	require.True(t, allZero(firstSecret), "a lease that was given back is wiped")
	require.True(t, allZero(firstHandle))
	require.Empty(t, first.Material)
	require.Equal(t, "pw-1", string(second.Material["secret"]))
	require.NotZero(t, second.Handle)
	f.stored.Release(second)
	require.True(t, allZero(second.Handle))
}

func TestAReplacementChangesTheHandleAndTheNumberAndNeverWhatAnOldLeaseHolds(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	id := f.createToken(storedPluginA, "secret-one")
	old, err := f.lease(storedPluginA, id)
	require.NoError(t, err)
	oldIdentity, ok := f.stored.Current(context.Background(), who(storedPluginA), id)
	require.True(t, ok)
	require.Equal(t, credentialhost.LeaseIdentity{Revision: 1, HandleDigest: sha256.Sum256(old.Handle)}, oldIdentity)
	oldHandle := bytes.Clone(old.Handle)

	_, err = f.stored.Replace(context.Background(), storedPluginA, id, tokenMaterial("secret-two"))
	require.NoError(t, err)

	require.Equal(t, "secret-one", string(old.Material["token"]), "a lease is not changed under its reader by a replacement")
	require.Equal(t, oldHandle, old.Handle)
	fresh, err := f.lease(storedPluginA, id)
	require.NoError(t, err)
	require.EqualValues(t, 2, fresh.Revision)
	require.Equal(t, "secret-two", string(fresh.Material["token"]))
	require.NotEqual(t, oldHandle, fresh.Handle, "a new material has a new handle")
	identity, ok := f.stored.Current(context.Background(), who(storedPluginA), id)
	require.True(t, ok)
	require.Equal(t, credentialhost.LeaseIdentity{Revision: 2, HandleDigest: sha256.Sum256(fresh.Handle)}, identity)

	oldToken := old.Material["token"]
	f.stored.Release(old)
	require.True(t, allZero(oldToken), "and the old lease is wiped when it is given back")
	require.Equal(t, "secret-two", string(fresh.Material["token"]), "which leaves the new one")
	f.stored.Release(fresh)
}

func TestARejectionOfTheCurrentLeaseMarksTheCredentialAndNothingServesItUntilItIsReplaced(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	ctx := context.Background()
	id := f.createToken(storedPluginA, "secret-one")
	lease, err := f.lease(storedPluginA, id)
	require.NoError(t, err)
	handle, revision := bytes.Clone(lease.Handle), lease.Revision
	f.stored.Release(lease)
	snapshot, told, _ := f.watch(storedPluginA, id)
	require.Equal(t, credential.Replacement{Revision: 1, Status: credential.StatusActive}, snapshot)

	// A rejection of another handle, and of another revision, is not of the current lease.
	require.NoError(t, f.stored.Reject(ctx, who(storedPluginA), id, []byte("another-handle-0123"), revision))
	require.NoError(t, f.stored.Reject(ctx, who(storedPluginA), id, handle, revision+1))
	require.NoError(t, f.stored.Reject(ctx, who(storedPluginA), id, handle, revision-1))
	nothingToldYet(t, told, "a rejection of a lease that is not the current one")
	require.Equal(t, CredentialReady, f.info(storedPluginA, id).Status)

	require.NoError(t, f.stored.Reject(ctx, who(storedPluginA), id, handle, revision))

	require.Equal(t, credential.Replacement{Revision: 2, Status: credential.StatusNeedsInteraction}, <-told)
	_, err = f.lease(storedPluginA, id)
	require.ErrorIs(t, err, credentialhost.ErrSignInRequired)
	_, ok := f.stored.Current(ctx, who(storedPluginA), id)
	require.False(t, ok, "no lease is the current one")
	info := f.info(storedPluginA, id)
	require.Equal(t, CredentialNeedsAttention, info.Status)
	require.EqualValues(t, 2, info.Revision, "a status that changes is a new revision")
	again, againTold, _ := f.watch(storedPluginA, id)
	require.Equal(t, credential.Replacement{Revision: 2, Status: credential.StatusNeedsInteraction}, again, "a new watcher is told")
	nothingToldYet(t, againTold, "the snapshot is the only thing told")

	// The same report again, and the report of the lease that came before the marking, change nothing: the credential is never
	// deleted and nothing is asked of it again.
	require.NoError(t, f.stored.Reject(ctx, who(storedPluginA), id, handle, revision))
	nothingToldYet(t, told, "a report that was acted on already")
	require.Equal(t, CredentialNeedsAttention, f.info(storedPluginA, id).Status)
	require.EqualValues(t, 2, f.info(storedPluginA, id).Revision)

	// The user replaces what the target rejected: the credential is served again, under a new handle and number.
	next, err := f.stored.Replace(ctx, storedPluginA, id, tokenMaterial("secret-two"))
	require.NoError(t, err)
	require.EqualValues(t, 3, next)
	require.Equal(t, credential.Replacement{Revision: 3, Status: credential.StatusActive}, <-told)
	revision, text := f.leased(storedPluginA, id, "token")
	require.EqualValues(t, 3, revision)
	require.Equal(t, "secret-two", text)
	require.Equal(t, CredentialReady, f.info(storedPluginA, id).Status)

	// And a rejection of the lease that was current before the replacement is dropped: it never marks the new material.
	require.NoError(t, f.stored.Reject(ctx, who(storedPluginA), id, handle, 1))
	require.Equal(t, CredentialReady, f.info(storedPluginA, id).Status)
	nothingToldYet(t, told, "a late rejection")
}

func TestAWatcherIsToldEachChangeInOrderWithAGreaterRevisionAndADeletionEndsIt(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	ctx := context.Background()
	id := f.createToken(storedPluginA, "secret-one")
	snapshot, told, cancel := f.watch(storedPluginA, id)
	require.Equal(t, credential.Replacement{Revision: 1, Status: credential.StatusActive}, snapshot)

	_, err := f.stored.Replace(ctx, storedPluginA, id, tokenMaterial("secret-two"))
	require.NoError(t, err)
	require.NoError(t, f.stored.Rename(ctx, storedPluginA, id, "renamed"))
	lease, err := f.lease(storedPluginA, id)
	require.NoError(t, err)
	handle := bytes.Clone(lease.Handle)
	f.stored.Release(lease)
	require.NoError(t, f.stored.Reject(ctx, who(storedPluginA), id, handle, 2))
	_, err = f.stored.Replace(ctx, storedPluginA, id, tokenMaterial("secret-three"))
	require.NoError(t, err)
	require.NoError(t, f.stored.Delete(ctx, storedPluginA, id))

	require.Equal(t, []credential.Replacement{
		{Revision: 2, Status: credential.StatusActive},
		{Revision: 3, Status: credential.StatusNeedsInteraction},
		{Revision: 4, Status: credential.StatusActive},
		{Revision: 5, Status: credential.StatusUnbound},
	}, drain(told), "a rename is not told, and a deletion is the revision after the last")
	cancel()
	cancel() // Ending a subscription twice does nothing.

	// Nothing is told after a deletion, and a credential that was deleted has no one to watch it.
	_, _, err = f.stored.Subscribe(ctx, who(storedPluginA), id, func(credential.Replacement) {})
	require.ErrorIs(t, err, credentialhost.ErrNotConfigured)
	f.stored.mu.Lock()
	require.Empty(t, f.stored.watching, "no subscription is left behind")
	f.stored.mu.Unlock()
}

// drain reads what is in the channel now.
func drain[T any](ch <-chan T) []T {
	var all []T
	for {
		select {
		case v := <-ch:
			all = append(all, v)
		default:
			return all
		}
	}
}

func TestASubscriptionThatEndedIsToldNothingMoreAndEndingItIsIdempotent(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	id := f.createToken(storedPluginA, "secret-one")
	_, kept, _ := f.watch(storedPluginA, id)
	_, ended, end := f.watch(storedPluginA, id)

	end()
	end()
	_, err := f.stored.Replace(context.Background(), storedPluginA, id, tokenMaterial("secret-two"))
	require.NoError(t, err)

	require.Equal(t, []credential.Replacement{{Revision: 2, Status: credential.StatusActive}}, drain(kept))
	require.Empty(t, drain(ended), "nothing is told to a subscription that ended")
	f.stored.mu.Lock()
	require.Len(t, f.stored.watching[id], 1, "and only the one that is open is kept")
	f.stored.mu.Unlock()
}

func TestAnErrorOfTheAPICarriesNothingThatWasEnteredAndItsTypeSaysWhatWasWrong(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	ctx := context.Background()

	_, err := f.stored.Create(ctx, storedPluginA, NewCredential{
		Type: tokenOf(storedPluginA), Label: "ok", Material: material(map[string]string{"token": "secret-" + storedSentinel, storedSentinel: "x"}),
	})

	var invalid *CredentialInvalidError
	require.ErrorAs(t, err, &invalid)
	require.ErrorIs(t, err, ErrCredentialInvalid)
	require.Equal(t, &CredentialInvalidError{Reason: StoredReasonFieldUnknown, Field: ""}, invalid, "a name that was entered is not named")
	require.NotContains(t, err.Error(), storedSentinel)
	require.NotContains(t, fmt.Sprintf("%v|%+v|%#v", err, err, err), storedSentinel)

	_, err = f.stored.Create(ctx, storedPluginA, NewCredential{Type: tokenOf(storedPluginA), Label: "ok", Material: material(map[string]string{})})
	require.ErrorAs(t, err, &invalid)
	require.Equal(t, &CredentialInvalidError{Reason: StoredReasonFieldMissing, Field: "token"}, invalid, "a field that the type declares is named")
	require.Equal(t, "plugin: the credential is not valid: field-missing (token)", err.Error())
}

func TestEveryLeaseCopyThatTheRegistryGivesBackIsWipedAndNoneIsSharedWithAnother(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	id := f.createToken(storedPluginA, "secret-"+storedSentinel)
	var kept []credential.Lease
	for range 4 {
		lease, err := f.lease(storedPluginA, id)
		require.NoError(t, err)
		kept = append(kept, lease)
	}

	for i, lease := range kept {
		for _, other := range kept[i+1:] {
			require.NotSame(t, &lease.Material["token"][0], &other.Material["token"][0], "two leases share no bytes")
			require.NotSame(t, &lease.Handle[0], &other.Handle[0])
		}
	}
	bytesOf := make([][]byte, 0, len(kept)*2)
	for _, lease := range kept {
		bytesOf = append(bytesOf, lease.Material["token"], lease.Handle)
		f.stored.Release(lease)
	}
	for _, held := range bytesOf {
		require.True(t, allZero(held), "every byte of every lease is zero once it was given back")
	}
}

func TestACredentialOfTheStoreThatIsNotInTheLayoutIsListedAsUnreadableAndCanBeDeleted(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	ctx := context.Background()
	id := f.createToken(storedPluginA, "secret-one")
	view, err := f.records.OwnerView(ctx, storedPluginA)
	require.NoError(t, err)
	foreign := credentialstore.Record{
		ID: "damaged-record", Kind: credentialstore.KindCredential, Meta: map[string]string{"format": "2"},
	}.WithSecret([]byte("not-a-layout"))
	require.NoError(t, view.Put(ctx, foreign))
	foreign.Wipe()
	binding := credentialstore.Record{ID: "a-binding", Kind: credentialstore.KindBinding}.WithSecret([]byte("x"))
	require.NoError(t, view.Put(ctx, binding))
	binding.Wipe()

	infos, err := f.stored.List(ctx, storedPluginA)

	require.NoError(t, err)
	require.Len(t, infos, 2, "a record of another kind is not a credential: it is not listed")
	var unreadable CredentialInfo
	for _, info := range infos {
		if info.ID == "damaged-record" {
			unreadable = info
		}
	}
	require.Equal(t, CredentialUnreadable, unreadable.Status)
	require.Equal(t, storedPluginA, unreadable.Plugin)
	require.Zero(t, unreadable.Revision)
	require.Empty(t, unreadable.Type)
	require.Empty(t, unreadable.Label)
	require.False(t, unreadable.Updated.IsZero())

	_, err = f.lease(storedPluginA, "damaged-record")
	require.ErrorIs(t, err, errStoredInternal, "what the host does not read is not served")
	_, ok := f.stored.Current(ctx, who(storedPluginA), "damaged-record")
	require.False(t, ok)
	_, err = f.stored.Replace(ctx, storedPluginA, "damaged-record", tokenMaterial("x"))
	var unavailable *CredentialsUnavailableError
	require.ErrorAs(t, err, &unavailable)
	require.Equal(t, StoredReasonRecordUnreadable, unavailable.Reason)
	_, err = f.lease(storedPluginA, "a-binding")
	require.ErrorIs(t, err, credentialhost.ErrNotConfigured, "the record of a binding is not a credential to serve")
	require.ErrorIs(t, f.stored.Delete(ctx, storedPluginA, "a-binding"), ErrCredentialNotFound, "nor one to delete")

	require.NoError(t, f.stored.Delete(ctx, storedPluginA, "damaged-record"))
	revision, text := f.leased(storedPluginA, id, "token")
	require.EqualValues(t, 1, revision)
	require.Equal(t, "secret-one", text, "and the credential beside it is as it was")
}

func TestTheDoorDeletesOnlyTheOwnersRecord(t *testing.T) {
	f := newStoredFixture(t, storedPluginA, storedPluginB)
	ctx := context.Background()
	id := f.createToken(storedPluginA, "secret-of-a")
	viewA, err := f.records.OwnerView(ctx, storedPluginA)
	require.NoError(t, err)
	viewB, err := f.records.OwnerView(ctx, storedPluginB)
	require.NoError(t, err)

	require.ErrorIs(t, viewB.Delete(ctx, string(id)), credentialstore.ErrNotFound, "another owner's record is not found")
	_, text := f.leased(storedPluginA, id, "token")
	require.Equal(t, "secret-of-a", text, "and it is still there")
	require.ErrorIs(t, viewA.Delete(ctx, "no-such-record"), credentialstore.ErrNotFound)

	require.NoError(t, viewA.Delete(ctx, string(id)))
	_, err = viewA.Get(ctx, string(id))
	require.ErrorIs(t, err, credentialstore.ErrNotFound)
}

// Nothing that was entered reaches a log, an error, a listing, a print or a file in the clear, whatever the API is asked to do.
func TestNothingEnteredReachesALogAnErrorAFileOrAPrintWhateverTheAPIIsAskedToDo(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	ctx := context.Background()
	canary := "secret-" + storedSentinel
	id := f.create(storedPluginA, tokenOf(storedPluginA), "the-label-4f2b", tokenMaterial(canary))

	// Every way that the API refuses, with the canary in what it was given.
	var failures []error
	refuse := func(_ credentialhost.CredentialID, err error) { failures = append(failures, err) }
	refuse(f.stored.Create(ctx, storedPluginA, NewCredential{Type: "x." + storedSentinel + "/v1", Label: "label", Material: tokenMaterial(canary)}))
	refuse(f.stored.Create(ctx, storedPluginA, NewCredential{Type: tokenOf(storedPluginA), Label: "label", Material: tokenMaterial(strings.Repeat(canary, maxMaterialFieldBytes/len(canary)+1))}))
	refuse(f.stored.Create(ctx, storedPluginA, NewCredential{Type: tokenOf(storedPluginA), Label: canary + "\n", Material: tokenMaterial(canary)}))
	refuse(f.stored.Create(ctx, storedPluginA, NewCredential{
		Type: tokenOf(storedPluginA), Label: "label", Material: material(map[string]string{"token": canary, storedSentinel: canary}),
	}))
	_, err := f.stored.Replace(ctx, storedPluginA, "unknown-id", tokenMaterial(canary))
	failures = append(failures, err)
	f.unbind(storedPluginA)
	refuse(f.stored.Create(ctx, storedPluginA, NewCredential{Type: tokenOf(storedPluginA), Label: "label", Material: tokenMaterial(canary)}))
	f.bind(storedPluginA)
	_, err = f.lease(storedPluginA, "unknown-id")
	failures = append(failures, err, f.stored.Rename(ctx, storedPluginA, "unknown-id", canary))
	for _, failure := range failures {
		require.Error(t, failure)
	}

	// Every value that holds or stands next to what was entered, printed and logged in every way that a host may.
	live, err := f.lease(storedPluginA, id)
	require.NoError(t, err)
	infos, err := f.stored.List(ctx, storedPluginA)
	require.NoError(t, err)
	cur, err := f.stored.read(ctx, storedPluginA, id)
	require.NoError(t, err)
	require.Equal(t, canary, string(cur.material["token"]), "a control: the credential holds the material that its rendering hides")
	held := []any{live, infos, cur, f.stored, f.records}
	f.records.logger.Infow(ctx, "what the host holds of a credential", "lease", live, "credential", cur, "listing", infos[0], "stored", f.stored)
	f.records.logger.Errorw(ctx, "what the host was told", "error", failures[0])
	renderings := make([]string, 0, len(held)+len(failures))
	for _, v := range append(held, anySlice(failures)...) {
		renderings = append(renderings, fmt.Sprintf("%v|%+v|%#v", v, v, v))
	}
	encoded, err := json.Marshal([]any{live, cur})
	require.NoError(t, err)
	renderings = append(renderings, string(encoded))
	cur.wipe()
	f.stored.Release(live)

	for _, text := range renderings {
		require.NotContains(t, text, canary)
		require.NotContains(t, text, storedSentinel, "nor the names that were entered")
	}
	logged := strings.Join(f.logs.rendered(), "\n")
	require.Contains(t, logged, "[REDACTED]", "a control: the host logged the values, and what it logged of them is the fixed word")
	require.NotContains(t, logged, canary)
	require.Empty(t, filesHolding(t, f.svc.Root(), canary), "and no file of the state root holds it in the clear")
	require.Empty(t, filesHolding(t, f.svc.Root(), "the-label-4f2b"), "nor the label, which is sealed with the material")
	require.NotEmpty(t, filesHolding(t, f.svc.Root(), "OVCREDS"), "a control: the store file is there to be read")
}

func anySlice[T any](values []T) []any {
	all := make([]any, len(values))
	for i, v := range values {
		all[i] = v
	}
	return all
}
