package plugin

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/keycustody"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// hookCount installs a hook that counts, and answers how often it ran since it was last asked, once everything that the test
// started has come to rest. It is for a test in a synctest bubble.
func hookCount(t *testing.T, pm *pluginManager, listener func()) func() int {
	t.Helper()
	var ran atomic.Int32
	pm.OnCredentialChange(func() {
		ran.Add(1)
		if listener != nil {
			listener()
		}
	})
	t.Cleanup(pm.Shutdown)
	return func() int {
		synctest.Wait()
		return int(ran.Swap(0))
	}
}

func TestTheChangeHookIsToldOfEveryChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newBindingFixture(t)
		told := hookCount(t, f.pm, nil)
		once := func(name string, change func()) {
			t.Helper()
			change()
			assert.Positive(t, told(), name)
		}
		var fake *credentialClientFake
		once("a plugin's declarations are bound", func() { fake = f.install(factsPlugin, bindingInventory(factsPlugin)) })
		var id credentialhost.CredentialID
		once("a credential is entered", func() { id = f.createLogin(factsPlugin) })
		once("a slot is bound", func() { f.set(factsPlugin, "conn-1", bindingSlotNarrow, id) })
		once("the slot is cleared", func() { f.clear(factsPlugin, "conn-1", bindingSlotNarrow) })
		once("the credential is deleted", func() { require.NoError(t, f.pm.StoredCredentials().Delete(t.Context(), id)) })
		once("a built-in declares", func() { f.pm.declareBuiltinCredentials("builtin-facts", bindingInventory("builtin-facts")) })
		once("a plugin ends its own bind", func() { fake.endBind() })
		once("the store is reset", func() {
			_, err := f.pm.ResetCredentialStore(t.Context())
			require.NoError(t, err)
		})
		f.pm.CredentialFacts(t.Context())
		assert.Zero(t, told(), "a read changes nothing")
	})
}

func TestARemovedConnectionIsToldOfWhenItsRemovalIsOwed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newBindingFixture(t)
		f.install(factsPlugin, bindingInventory(factsPlugin))
		f.set(factsPlugin, "conn-1", bindingSlotNarrow, f.createLogin(factsPlugin))
		told := hookCount(t, f.pm, nil)
		unlock, err := f.pm.credentialBinds.writers.lock(t.Context(), factsPlugin, "conn-1")
		require.NoError(t, err)

		go f.pm.ForgetCredentialBindings(t.Context(), factsPlugin, "conn-1")

		assert.Positive(t, told(), "while a person's change of the connection is still under way")
		unlock()
		synctest.Wait()
	})
}

// failingErase is a store that cannot erase a plugin's records, as one on a full disk.
type failingErase struct{ recordStore }

func (failingErase) EraseOwner(context.Context, string) error { return errors.New("no space left") }

func TestAnErasureThatKeepsFailingDoesNotWakeItsOwnListener(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newBindingFixture(t)
		f.install(factsPlugin, bindingInventory(factsPlugin))
		f.set(factsPlugin, "conn-1", bindingSlotNarrow, f.createLogin(factsPlugin))
		whole := f.held
		f.held = failingErase{recordStore: whole}
		require.NoError(t, f.records.record(factsPlugin), "an erasure of the plugin is owed")
		var reads atomic.Int32
		told := hookCount(t, f.pm, func() {
			// The listener reads what changed, which has the owed erasure tried again. The bound ends a test that would not end.
			if reads.Add(1) < 20 {
				f.pm.CredentialFacts(t.Context())
			}
		})

		f.pm.credentialDeclarationsChanged()

		assert.Equal(t, 1, told(), "the listener's own reads wake nobody")

		f.held = whole
		f.pm.CredentialFacts(t.Context())
		assert.Equal(t, 1, told(), "the erasure that succeeds is told")
	})
}

func TestADeletedDamagedRecordAndAnUninstallAreTold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newBindingFixture(t)
		f.install(factsPlugin, bindingInventory(factsPlugin))
		id := f.createLogin(factsPlugin)
		told := hookCount(t, f.pm, nil)
		damage := &recordDamage{ids: map[string]struct{}{}}
		damage.mark(string(id))
		f.held = &damagingStore{recordStore: f.held, damage: damage}

		require.NoError(t, f.pm.StoredCredentials().Delete(t.Context(), id))
		assert.Positive(t, told(), "a damaged record that was deleted")

		_, err := f.pm.UninstallPlugin(factsPlugin)
		require.NoError(t, err)
		assert.Positive(t, told(), "the uninstall")
	})
}

func TestAWriteOfTheLeaseJournalIsNoChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newBindingFixture(t)
		view, err := f.records.HostView(t.Context())
		require.NoError(t, err)
		told := hookCount(t, f.pm, nil)
		record := credentialstore.Record{
			ID: journalIDPrefix + "one", Owner: "", Kind: credentialstore.KindCredential, Meta: map[string]string{"format": journalFormat}, Updated: time.Time{},
		}.WithSecret(nil)

		require.NoError(t, view.Put(t.Context(), record))
		assert.Zero(t, told(), "written")
		require.NoError(t, view.Delete(t.Context(), record.ID))
		assert.Zero(t, told(), "deleted")
	})
}

func TestAListenerThatBlocksHoldsNoWriterAndRunsOnceMoreForWhatItMissed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newBindingFixture(t)
		f.install(factsPlugin, bindingInventory(factsPlugin))
		release := make(chan struct{})
		told := hookCount(t, f.pm, func() { <-release })
		written := make(chan struct{})
		go func() {
			defer close(written)
			f.createToken(factsPlugin, "one")
			f.createToken(factsPlugin, "two")
			f.createToken(factsPlugin, "three")
		}()

		synctest.Wait()
		select {
		case <-written:
		default:
			t.Error("a writer waits for the listener")
		}
		close(release)
		<-written
		assert.Equal(t, 2, told(), "the one it was in, and one for every change that came meanwhile")
	})
}

// stuckList is a store whose list does not return and does not look at its context, as one whose mutex a keychain dialog holds.
type stuckList struct {
	recordStore
	release chan struct{}
}

func (s stuckList) ListWithDamaged(ctx context.Context, owner string, kind credentialstore.Kind) ([]credentialstore.Summary, error) {
	<-s.release
	return s.recordStore.ListWithDamaged(ctx, owner, kind)
}

func TestAReadOfTheFactsGivesUpOnAStoreThatDoesNotAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newBindingFixture(t)
		release := make(chan struct{})
		f.held = stuckList{recordStore: f.held, release: release}
		answered := make(chan resource.CredentialFacts, 2)

		for range 2 {
			go func() { answered <- f.pm.CredentialFacts(t.Context()) }()
		}
		time.Sleep(credentialFactsTimeout + time.Second)
		synctest.Wait()

		assert.Len(t, answered, 2, "both gave up")
		close(release)
		for range 2 {
			assert.False(t, (<-answered).Known)
		}
	})
}

func TestTheFirstUsesOfTheRecordsDoNotRaceWithAChange(t *testing.T) {
	f := newBindingFixture(t)
	f.pm.OnCredentialChange(func() {})
	t.Cleanup(f.pm.Shutdown)
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.pm.credentialDeclarationsChanged()
	}()
	_, err := f.records.HostView(t.Context())
	require.NoError(t, err)
	<-done
}

func TestFactsThatAreNotKnownCanStillBeAskedOfDamage(t *testing.T) {
	f := newBindingFixture(t)
	expired, cancel := context.WithCancel(t.Context())
	cancel()
	facts := f.pm.CredentialFacts(expired)

	require.False(t, facts.Known)
	assert.NotPanics(t, func() { assert.False(t, facts.Damaged(factsPlugin, "conn-1")) })
}

func TestARecipeThatCannotBeDecodedIsUnreadableAndNotGone(t *testing.T) {
	cf := newChainedFixture(t)
	cf.chain()
	recipe := cf.create(recipeOver(cf.parent("a-secret")))
	cf.front = func(store *credentialstore.Store) recordStore {
		return &hookedStore{Store: store, onGet: func(id string, next func() (credentialstore.Record, error)) (credentialstore.Record, error) {
			record, err := next()
			if id == string(recipe) {
				record = record.WithSecret([]byte{9})
			}
			return record, err
		}}
	}
	cf.reopen(credentialstore.Ready)

	facts, err := cf.records.credentialFacts(t.Context())

	require.NoError(t, err)
	at := slices.IndexFunc(facts, func(fact resource.CredentialFact) bool { return fact.ID == string(recipe) })
	require.GreaterOrEqual(t, at, 0, "it is there")
	assert.True(t, facts[at].Unreadable)
}

// watchedContexts is a store that keeps whether any read of it was allowed to prompt.
type watchedContexts struct {
	recordStore
	prompting *atomic.Bool
}

func (s watchedContexts) Get(ctx context.Context, id string) (credentialstore.Record, error) {
	s.prompting.Store(s.prompting.Load() || keycustody.PromptsAllowed(ctx))
	return s.recordStore.Get(ctx, id)
}

func (s watchedContexts) ListWithDamaged(ctx context.Context, owner string, kind credentialstore.Kind) ([]credentialstore.Summary, error) {
	s.prompting.Store(s.prompting.Load() || keycustody.PromptsAllowed(ctx))
	return s.recordStore.ListWithDamaged(ctx, owner, kind)
}

func TestAReadOfTheFactsNeverPromptsAndSaysTheIssuersOfBoundPlugins(t *testing.T) {
	f := newBindingFixture(t)
	inventory := bindingInventory(factsPlugin)
	inventory.Issuers = []credential.IssuerDeclaration{{ID: "vault", Produces: credential.TypeBearer, Revocation: credential.TTLBound}}
	f.install(factsPlugin, inventory)
	f.set(factsPlugin, "conn-1", bindingSlotNarrow, f.createLogin(factsPlugin))
	var prompting atomic.Bool
	f.held = watchedContexts{recordStore: f.held, prompting: &prompting}

	facts := f.pm.CredentialFacts(t.Context())

	require.True(t, facts.Known)
	assert.False(t, prompting.Load(), "a read of the facts may not open a keychain dialog")
	assert.Equal(t, []resource.CredentialIssuerFact{{Plugin: factsPlugin, Issuer: "vault"}}, facts.Issuers)
}

func TestARecordThatCannotBeReadLeavesTheFactsUnknown(t *testing.T) {
	f := newBindingFixture(t)
	f.install(factsPlugin, bindingInventory(factsPlugin))
	f.set(factsPlugin, "conn-1", bindingSlotNarrow, f.createLogin(factsPlugin))
	front := f.hooked()
	front.onGet = func(string, func() (credentialstore.Record, error)) (credentialstore.Record, error) {
		return credentialstore.Record{}, errors.New("the disk is gone")
	}

	assert.False(t, f.pm.CredentialFacts(t.Context()).Known)
}
