package plugin

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/internal/credentialstore"
)

const factsPlugin = "facts-consumer"

// readIDs is a store that keeps the ids of the records that were read whole.
type readIDs struct {
	recordStore
	ids *[]string
}

func (s readIDs) Get(ctx context.Context, id string) (credentialstore.Record, error) {
	*s.ids = append(*s.ids, id)
	return s.recordStore.Get(ctx, id)
}

func TestCredentialFactsSayWhatIsBoundAndBy(t *testing.T) {
	f := newBindingFixture(t)
	f.install(factsPlugin, bindingInventory(factsPlugin))
	id := f.createToken(factsPlugin, "a-token")
	f.set(factsPlugin, "conn-1", bindingSlotNarrow, f.createLogin(factsPlugin))
	login := f.pm.CredentialFacts(t.Context()).Bindings[0].Credential
	var read []string
	f.held = readIDs{recordStore: f.held, ids: &read}

	facts := f.pm.CredentialFacts(t.Context())

	require.True(t, facts.Known)
	assert.ElementsMatch(t, []resource.CredentialFact{{ID: string(id)}, {ID: login}}, facts.Credentials)
	assert.Equal(t, []resource.CredentialBindingFact{{Plugin: factsPlugin, Connection: "conn-1", Slot: bindingSlotNarrow, Credential: login}}, facts.Bindings)
	assert.Equal(t, []string{factsPlugin}, facts.BoundPlugins)
	assert.False(t, facts.Damaged(factsPlugin, "conn-1"))
	assert.NotContains(t, read, string(id), "the record of a credential that was entered holds material")
	assert.NotContains(t, read, login)
}

func TestCredentialFactsTellADamagedRecordOfBindingsApart(t *testing.T) {
	f := newBindingFixture(t)
	f.install(factsPlugin, bindingInventory(factsPlugin))
	f.set(factsPlugin, "conn-1", bindingSlotNarrow, f.createLogin(factsPlugin))
	damage := &recordDamage{ids: map[string]struct{}{}}
	damage.mark(bindingRecordID(factsPlugin, "conn-1"))
	f.held = &damagingStore{recordStore: f.held, damage: damage}

	facts := f.pm.CredentialFacts(t.Context())

	require.True(t, facts.Known)
	assert.Empty(t, facts.Bindings)
	assert.True(t, facts.Damaged(factsPlugin, "conn-1"))
	assert.False(t, facts.Damaged(factsPlugin, "conn-2"))
}

func TestCredentialFactsOfAHostWithNoStoreFileAreKnownAndEmpty(t *testing.T) {
	f := newBindingFixture(t)

	facts := f.pm.CredentialFacts(t.Context())

	require.True(t, facts.Known)
	assert.Empty(t, facts.Credentials)
	assert.Empty(t, facts.Bindings)
}

func TestCredentialFactsAreNotKnownWhileTheStoreCannotBeRead(t *testing.T) {
	f := newBindingFixture(t)
	f.install(factsPlugin, bindingInventory(factsPlugin))
	f.createToken(factsPlugin, "a-token")
	expired, cancel := context.WithCancel(t.Context())
	cancel()
	assert.False(t, f.pm.CredentialFacts(expired).Known, "past the deadline")

	f.openErr = errors.New("no store")
	f.held = &notReady{recordStore: f.held}
	facts := f.pm.CredentialFacts(t.Context())
	assert.False(t, facts.Known, "no store can be had")
	assert.Empty(t, facts.Credentials)
}

// notReady is a store that is not usable, so that another is asked for.
type notReady struct{ recordStore }

func (notReady) State() credentialstore.State { return credentialstore.LockedKeyMissing }

func TestCredentialFactsHoldTheRecipesAndTheirInputsAndAreNotKnownWhileLocked(t *testing.T) {
	cf := newChainedFixture(t)
	cf.chain()
	parent := cf.parent("a-secret")
	recipe := cf.create(recipeOver(parent))

	facts, err := cf.records.credentialFacts(t.Context())

	require.NoError(t, err)
	at := slices.IndexFunc(facts, func(fact resource.CredentialFact) bool { return fact.ID == string(recipe) })
	require.GreaterOrEqual(t, at, 0)
	assert.True(t, facts[at].Issued)
	assert.Equal(t, issuerOne, facts[at].IssuerPlugin)
	assert.Equal(t, "k8s", facts[at].Issuer)
	assert.Equal(t, []string{string(parent)}, facts[at].Inputs)

	cf.lock()
	_, err = cf.records.credentialFacts(t.Context())
	assert.Error(t, err, "a locked store says nothing")
}

func TestTheChangeHookRunsOnceAfterEachChangeAndUnderNoLockOfTheRecords(t *testing.T) {
	f := newBindingFixture(t)
	calls := 0
	f.pm.OnCredentialChange(func() {
		calls++
		assert.False(t, f.records.mu.held() || f.records.writes.held(), "the hook runs under a lock of the records")
	})
	once := func(name string, change func()) {
		t.Helper()
		before := calls
		change()
		assert.Equal(t, before+1, calls, name)
	}

	once("a plugin's declarations are bound", func() { f.install(factsPlugin, bindingInventory(factsPlugin)) })
	id := f.createLogin(factsPlugin)
	require.Equal(t, 2, calls, "a credential is entered")
	once("a slot is bound", func() { f.set(factsPlugin, "conn-1", bindingSlotNarrow, id) })
	once("the slot is cleared", func() { f.clear(factsPlugin, "conn-1", bindingSlotNarrow) })
	once("the credential is deleted", func() { require.NoError(t, f.pm.StoredCredentials().Delete(t.Context(), id)) })
	once("the declarations are unbound", func() { require.NoError(t, f.pm.UnloadPlugin(factsPlugin)) })
	once("the store is reset", func() {
		_, err := f.pm.ResetCredentialStore(t.Context())
		require.NoError(t, err)
	})
	quiet := calls
	f.pm.CredentialFacts(t.Context())
	assert.Equal(t, quiet, calls, "a read changes nothing")
}
