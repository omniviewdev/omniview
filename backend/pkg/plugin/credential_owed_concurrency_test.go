package plugin

import (
	"errors"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rendezvous holds each caller until count of them have arrived, and then lets all of them go at once. It decides nothing
// by the clock: the callers go on when the last one is there, or when the test opens it because one of them will not come.
// The time it waits is only the backstop that ends a run in which one of them is lost, so that it fails and does not hang.
type rendezvous struct {
	count   int
	mu      sync.Mutex
	arrived int
	once    sync.Once
	opened  chan struct{}
}

func newRendezvous(count int) *rendezvous {
	return &rendezvous{count: count, mu: sync.Mutex{}, arrived: 0, once: sync.Once{}, opened: make(chan struct{})}
}

// open lets every caller go, those who are waiting and those who come.
func (r *rendezvous) open() { r.once.Do(func() { close(r.opened) }) }

func (r *rendezvous) wait(t *testing.T, what string) {
	r.mu.Lock()
	r.arrived++
	last := r.arrived == r.count
	r.mu.Unlock()
	if last {
		r.open()
	}
	select {
	case <-r.opened:
	case <-time.After(30 * time.Second):
		r.mu.Lock()
		defer r.mu.Unlock()
		t.Errorf("only %d of %d had arrived at %s", r.arrived, r.count, what)
	}
}

// Uninstalls that owe at once, each over a store that only a person can open: every one of them is on the list at the end,
// and none is lost. Each of them reads the list, adds itself, and writes the list again, so that two of them that overlap
// would both write the list as it was with only themselves added, and the one that lands last would leave the other off it.
// That is the gap itself: a plugin off the list, with its records in the store, that anything installed under its ID reads.
//
// The uninstalls are let go together at the point where each has found that it owes, and the list is changed one writer
// at a time, with the records' lock held. A change that is made without it is held until every writer is under way, so that
// the writes overlap, and then the lock that was not held shows as the IDs that are not on the list.
func TestUninstallsThatOweAtOnceAreAllOnTheList(t *testing.T) {
	const owing = 8
	ids := make([]string, owing)
	for i := range ids {
		ids[i] = "owing-" + strconv.Itoa(i)
	}
	f := newCredentialStoreFixtureFor(t, ids...)
	for _, id := range ids {
		f.put(t, id, "record-of-"+id, "secret-of-"+id)
	}
	s := unreadableScenarioOver(t, f, unreadableStoreRows()[1])
	together := newRendezvous(owing)
	s.faults.onState = func() { together.wait(t, "the record of an erasure") }
	overlap := newRendezvous(owing)
	var unlocked atomic.Int32
	s.records.owed.fault = func(step string) error {
		if step == owedStepCreate && s.records.mu.TryLock() {
			s.records.mu.Unlock() // Nothing held the lock that the list is changed under.
			unlocked.Add(1)
			overlap.wait(t, "the write of the list")
		}
		return nil
	}

	var wg sync.WaitGroup
	failures := make(chan error, owing)
	for _, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := f.pm.UninstallPlugin(id)
			if err != nil {
				together.open() // One that fails does not come to the rendezvous: the others are not held for it.
				overlap.open()
			}
			failures <- err
		}()
	}
	wg.Wait()
	close(failures)

	var stranded []error
	for err := range failures {
		if err != nil {
			stranded = append(stranded, err)
		}
	}
	assert.Zero(t, unlocked.Load(), "every change of the list was made with the records' lock held")
	assert.Equal(t, ids, owedOnDisk(t, s.root()), "every ID that owes is on the list, and none was lost")
	assert.Equal(t, []string{owedFile}, owedEntries(t, s.root()), "and the writers left nothing beside it")
	require.NoError(t, errors.Join(stranded...), "no uninstall may be stranded: each owes, and each is recorded")
	for _, id := range ids {
		recovery, err := f.pm.readUninstallRecovery(id)
		require.NoError(t, err)
		assert.Nil(t, recovery, "the uninstall of %s is complete", id)
	}
	if t.Failed() {
		return
	}

	// Each of them is erased by the first start that can read the store: none of the records stays behind.
	custody := s.restore()
	store := f.open(t, custody)
	s.faults.onState, s.records.owed.fault = nil, nil
	s.start(t, custody, nil)
	assert.Empty(t, owedOnDisk(t, s.root()), "the start settled every ID on the list")
	for _, id := range ids {
		assert.Empty(t, recordIDs(t, store, id), "the records of %s are gone", id)
	}
	assert.Empty(t, filesHolding(t, s.root(), "record-of-"), "and no file holds a record of any of them")
}
