package plugin

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/internal/credentialstore"
)

// unsure is a store that makes each write and then answers that it cannot tell whether it did.
type unsure struct{ recordStore }

func (s unsure) Put(ctx context.Context, record credentialstore.Record) error {
	if err := s.recordStore.Put(ctx, record); err != nil {
		return err
	}
	return credentialstore.ErrIO
}

func (s unsure) Delete(ctx context.Context, id string) error {
	if err := s.recordStore.Delete(ctx, id); err != nil {
		return err
	}
	return credentialstore.ErrIO
}

func TestAWriteTheStoreCannotVouchForIsTold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newBindingFixture(t)
		f.install(factsPlugin, bindingInventory(factsPlugin))
		told := hookCount(t, f.pm, nil)
		f.held = unsure{recordStore: f.held}

		id := f.createLogin(factsPlugin)
		assert.Positive(t, told(), "a credential")

		f.set(factsPlugin, "conn-1", bindingSlotNarrow, id)
		assert.Positive(t, told(), "a binding")

		require.Error(t, f.pm.StoredCredentials().Delete(t.Context(), id))
		assert.Positive(t, told(), "a person's delete")
	})
}

func TestARemovalThatAReadSettlesAndCannotVouchForWakesNobody(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newBindingFixture(t)
		f.install(factsPlugin, bindingInventory(factsPlugin))
		f.set(factsPlugin, "conn-1", bindingSlotNarrow, f.createLogin(factsPlugin))
		require.True(t, f.records.oweRemoval(t.Context(), factsPlugin, bindingRecordID(factsPlugin, "conn-1")))
		var reads atomic.Int32
		told := hookCount(t, f.pm, func() {
			// The bound ends a test that would not end.
			if reads.Add(1) < 20 {
				f.pm.CredentialFacts(t.Context())
			}
		})
		f.held = unsure{recordStore: f.held}

		f.pm.credentialDeclarationsChanged()

		assert.Equal(t, 1, told())
	})
}

func TestNoHookRunsAfterTheEnd(t *testing.T) {
	// A wake and the end are both waiting when the hook returns, and a select picks either.
	for range 100 {
		synctest.Test(t, func(t *testing.T) {
			f := newBindingFixture(t)
			release := make(chan struct{})
			told := hookCount(t, f.pm, func() { <-release })
			f.pm.credentialDeclarationsChanged()
			synctest.Wait()
			f.pm.credentialDeclarationsChanged()
			f.records.stopChanges()

			close(release)

			require.Equal(t, 1, told(), "the one that was under way")
		})
		if t.Failed() {
			return
		}
	}
}

func TestAPanicInTheHookIsContained(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newBindingFixture(t)
		told := hookCount(t, f.pm, func() { panic("boom") })

		f.pm.credentialDeclarationsChanged()
		assert.Equal(t, 1, told())
		f.pm.credentialDeclarationsChanged()
		assert.Equal(t, 1, told(), "the hook is still run")
	})
}

func TestAStopOfAPluginIsTold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newBindingFixture(t)
		f.install(factsPlugin, bindingInventory(factsPlugin))
		told := hookCount(t, f.pm, nil)

		f.pm.retireCredential(factsPlugin)

		assert.Positive(t, told())
	})
}

// halfReset is a store whose reset begins and fails.
type halfReset struct{ recordStore }

func (halfReset) Reset(context.Context, ...string) (credentialstore.ResetResult, error) {
	var result credentialstore.ResetResult
	result.Begun = true
	return result, errors.New("no space left")
}

func TestAWriteThatOwesStepsAndAResetThatBeganAreTold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newBindingFixture(t)
		view, err := f.records.HostView(t.Context())
		require.NoError(t, err)
		told := hookCount(t, f.pm, nil)
		front := f.hooked()
		front.onPut = func(_ credentialstore.Record, next func() error) error {
			require.NoError(t, next())
			return credentialstore.ErrCommitIncomplete
		}
		record := credentialstore.Record{
			ID: "crd-owing", Owner: "", Kind: credentialstore.KindCredential, Meta: map[string]string{}, Updated: time.Time{},
		}.WithSecret(nil)

		require.ErrorIs(t, view.Put(t.Context(), record), credentialstore.ErrCommitIncomplete)
		assert.Positive(t, told(), "a write that is made and owes its last steps")

		f.held = halfReset{recordStore: f.held}
		_, err = f.pm.ResetCredentialStore(t.Context())
		require.Error(t, err)
		assert.Positive(t, told(), "a reset that began")
	})
}

func TestTheFactsSayWhatIsNoCredentialAndWhatCannotBeRead(t *testing.T) {
	cf := newChainedFixture(t)
	cf.chain()
	entered := cf.parent("a-secret")
	recipe := cf.create(recipeOver(entered))
	gone := cf.create(recipeOver(entered))
	broken := cf.create(recipeOver(entered))
	damaged := cf.parent("another")
	damage := &recordDamage{ids: map[string]struct{}{}}
	damage.mark(string(damaged))
	view, err := cf.records.HostView(t.Context())
	require.NoError(t, err)
	put := func(id string, meta map[string]string) {
		record := credentialstore.Record{ID: id, Owner: "", Kind: credentialstore.KindCredential, Meta: meta, Updated: time.Time{}}
		require.NoError(t, view.Put(t.Context(), record.WithSecret(nil)))
	}
	put("crd-unknown-form", map[string]string{"format": "from-a-later-build"})
	put(journalIDPrefix+"one", encodeJournalMeta(testJournalEntry(time.Now(), 1, "a lease")))
	var failing atomic.Bool
	cf.front = func(store *credentialstore.Store) recordStore {
		return &damagingStore{damage: damage, recordStore: &hookedStore{Store: store, onGet: func(
			id string, next func() (credentialstore.Record, error),
		) (credentialstore.Record, error) {
			switch {
			case id == string(gone):
				return credentialstore.Record{}, credentialstore.ErrNotFound
			case id == string(recipe) && failing.Load():
				return credentialstore.Record{}, errors.New("the disk is gone")
			}
			record, readErr := next()
			if id == string(broken) {
				record = record.WithSecret([]byte{9})
			}
			return record, readErr
		}}}
	}
	cf.reopen(credentialstore.Ready)

	facts, err := cf.records.credentialFacts(t.Context())

	require.NoError(t, err)
	unreadable := make(map[string]bool)
	for _, fact := range facts {
		unreadable[fact.ID] = fact.Unreadable
	}
	assert.Equal(t, map[string]bool{
		string(entered): false, string(recipe): false, string(broken): true, string(damaged): true, "crd-unknown-form": true,
	}, unreadable,
		"the journal is no credential and a recipe that is gone is left out")

	failing.Store(true)
	_, err = cf.records.credentialFacts(t.Context())
	require.Error(t, err, "a recipe that cannot be read, which leaves the facts unknown")
}

// failingDelete is a store on a disk that deletes nothing and cannot say so.
type failingDelete struct{ recordStore }

func (failingDelete) Delete(context.Context, string) error { return credentialstore.ErrIO }

func TestADamagedRecordThatCannotBeRemovedWakesNobody(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newBindingFixture(t)
		f.install(factsPlugin, bindingInventory(factsPlugin))
		f.set(factsPlugin, "conn-1", bindingSlotNarrow, f.createLogin(factsPlugin))
		record := bindingRecordID(factsPlugin, "conn-1")
		require.True(t, f.records.oweRemoval(t.Context(), factsPlugin, record))
		var reads atomic.Int32
		told := hookCount(t, f.pm, func() {
			// The bound ends a test that would not end.
			if reads.Add(1) < 20 {
				f.pm.CredentialFacts(t.Context())
			}
		})
		damage := &recordDamage{ids: map[string]struct{}{}}
		damage.mark(record)
		f.held = &damagingStore{recordStore: failingDelete{f.held}, damage: damage}

		f.pm.credentialDeclarationsChanged()

		assert.Equal(t, 1, told())
	})
}

func TestARemovalThatAReadSettlesIsTold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newBindingFixture(t)
		f.install(factsPlugin, bindingInventory(factsPlugin))
		f.set(factsPlugin, "conn-1", bindingSlotNarrow, f.createLogin(factsPlugin))
		require.True(t, f.records.oweRemoval(t.Context(), factsPlugin, bindingRecordID(factsPlugin, "conn-1")))
		told := hookCount(t, f.pm, nil)

		f.pm.CredentialFacts(t.Context())

		assert.Positive(t, told())
	})
}

// countedList is a stuckList that counts the lists that reached it.
type countedList struct {
	stuckList
	lists *atomic.Int32
}

func (s countedList) ListWithDamaged(ctx context.Context, owner string, kind credentialstore.Kind) ([]credentialstore.Summary, error) {
	s.lists.Add(1)
	return s.stuckList.ListWithDamaged(ctx, owner, kind)
}

func TestTheFactsAreReadOneAtATime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newBindingFixture(t)
		release := make(chan struct{})
		var lists atomic.Int32
		f.held = countedList{stuckList: stuckList{recordStore: f.held, release: release}, lists: &lists}
		answered := make(chan resource.CredentialFacts, 2)

		for range 2 {
			go func() { answered <- f.pm.CredentialFacts(t.Context()) }()
		}
		synctest.Wait()

		assert.Equal(t, int32(1), lists.Load())
		close(release)
		<-answered
		<-answered
	})
}
