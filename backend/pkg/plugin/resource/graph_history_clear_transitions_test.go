package resource

import (
	"encoding/json"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// The record of a clearing is read again at the next start or the host sets the whole record aside, and with it every choice, every connection that
// recorded into a history and every clearing that was under way: so a clearing the host writes must be one it reads, in whatever order a person's choice,
// the loop's steps and a restart come. These tests drive the transitions of a clearing against that one rule.

// clearModel is a record, and the pass the loop took of its clearing before the step it makes: a person may choose, and the record may change, while a step runs.
// A model over a state root writes its record to a file that a restart reads, and has a disk that can refuse the writes.
type clearModel struct {
	record *GraphHistoryDetailsRecord
	pass   clearPass
	taken  bool
	tick   int
	// root is where the record is written, and nil for a record that stays in memory.
	root *appstate.ScopedRoot
	// good is the file as it was when the disk began to refuse writes, which the disk has again when it comes back. It is nil while the disk accepts writes.
	good []byte
	// stale is true from the first write the disk refused until the next restart: what the record holds may not be what the file says.
	stale bool
	// refused is true when the last thing done to the record was one it did not take: a choice it refused, or a step it gave back.
	refused bool
}

func newClearModel() *clearModel {
	record := NewGraphHistoryDetailsRecord(nil, logging.NewNop())
	for _, connection := range []string{"east", "west", "old"} {
		recordsInto(record, "acme", connection, "env-1", GraphHistoryDetailsRecorded, "secrets")
	}
	// One that a person removed without clearing its history, which the record keeps with the others until the history is cleared.
	record.forget("acme", "old", "Old cluster", detailsAt(-30))
	return &clearModel{record: record, pass: clearPass{environment: "", before: "", stop: false}, taken: false, tick: 0, root: nil, good: nil, stale: false, refused: false}
}

// newClearModelOver is a model whose record is written to the root, and begins with the file the seed is: what a model of memory begins with, as the host would read it.
func newClearModelOver(t *testing.T, root *appstate.ScopedRoot, seed []byte) *clearModel {
	t.Helper()
	require.NoError(t, root.RemoveAll(graphHistoryDetailsFile))
	require.NoError(t, root.WriteFile(graphHistoryDetailsFile, seed, graphHistoryDetailsMode))
	record := NewGraphHistoryDetailsRecord(root, logging.NewNop())
	require.Empty(t, record.unreadableSince(), "the seed is a file the host reads")
	return &clearModel{record: record, pass: clearPass{environment: "", before: "", stop: false}, taken: false, tick: 0, root: root, good: nil, stale: false, refused: false}
}

func (m *clearModel) at() time.Time {
	m.tick++
	return detailsAt(m.tick)
}

// restart is what the host does when it starts again: it reads the record it wrote, from its file when it has one, once the disk is back.
func (m *clearModel) restart(t *testing.T) {
	t.Helper()
	if m.root != nil {
		m.acceptWrites(t)
		fresh := NewGraphHistoryDetailsRecord(m.root, logging.NewNop())
		require.Empty(t, fresh.unreadableSince(), "the file the host wrote is one it reads")
		m.record, m.taken, m.stale = fresh, false, false
		return
	}
	fresh := NewGraphHistoryDetailsRecord(nil, logging.NewNop())
	_, err := fresh.adopt(m.encoded(t))
	require.NoError(t, err)
	m.record, m.taken = fresh, false
}

func (m *clearModel) encoded(t *testing.T) []byte {
	t.Helper()
	m.record.mu.Lock()
	defer m.record.mu.Unlock()
	raw, err := json.Marshal(m.record.documentLocked())
	require.NoError(t, err)
	return raw
}

// readsAgain checks that the record as the host would write it now is one it reads, and reads as what it holds.
func (m *clearModel) readsAgain(t *testing.T, trail string) {
	t.Helper()
	fresh := NewGraphHistoryDetailsRecord(nil, logging.NewNop())
	repaired, err := fresh.adopt(m.encoded(t))
	require.NoError(t, err, "the record the host wrote is one it reads again, after: "+trail)
	require.Zero(t, repaired, "and one that needs no repair, after: "+trail)
	m.record.mu.Lock()
	defer m.record.mu.Unlock()
	require.Equal(t, m.record.clears, fresh.clears, trail)
	require.Equal(t, m.record.histories, fresh.histories, trail)
	require.Equal(t, m.record.removed, fresh.removed, trail)
	for environment, held := range m.record.clears {
		require.Equal(t, held.State == GraphHistoryClearing, m.record.clearingIn(environment), "the history is closed while it is being cleared and not after, after: "+trail)
	}
}

// apply does what an op says, and checks what a record that is written to a disk that may refuse must hold to. What it refused, or gave back because it could
// not write it, leaves it as it was, with the removed connections it kept. What it holds can be read again. And so can the file, which is what the host reads at its
// next start: it needs no repair, and until the disk first refused a write it says what the record holds.
func (m *clearModel) apply(t *testing.T, op clearOp, trail string) {
	t.Helper()
	before := m.encoded(t)
	m.refused = false
	op.do(t, m)
	if m.refused {
		require.JSONEq(t, string(before), string(m.encoded(t)), "what the record refused or gave back changed it, after: "+trail)
	}
	m.readsAgain(t, trail)
	if m.root != nil {
		m.fileReadsAgain(t, trail)
	}
}

// fileReadsAgain reads the file as the host would at its next start, once the disk is back.
func (m *clearModel) fileReadsAgain(t *testing.T, trail string) {
	t.Helper()
	raw := m.good
	if raw == nil {
		var err error
		raw, err = m.root.ReadFile(graphHistoryDetailsFile)
		require.NoError(t, err, "the host wrote a file, after: "+trail)
	}
	fresh := NewGraphHistoryDetailsRecord(nil, logging.NewNop())
	repaired, err := fresh.adopt(raw)
	require.NoError(t, err, "the file the host wrote is one it reads at its next start, after: "+trail)
	require.Zero(t, repaired, "and one that needs no repair, after: "+trail)
	if m.stale {
		return
	}
	m.record.mu.Lock()
	defer m.record.mu.Unlock()
	require.Equal(t, m.record.clears, fresh.clears, "the file says what the record holds, after: "+trail)
	require.Equal(t, m.record.histories, fresh.histories, trail)
	require.Equal(t, m.record.removed, fresh.removed, trail)
}

// refuseWrites makes the disk refuse every write of the record, as a disk that is full or locked does: a directory is where the file goes. The file as it was is
// kept for the disk that comes back.
func (m *clearModel) refuseWrites(t *testing.T) {
	t.Helper()
	if m.root == nil || m.good != nil {
		return
	}
	good, err := m.root.ReadFile(graphHistoryDetailsFile)
	require.NoError(t, err)
	m.good, m.stale = good, true
	require.NoError(t, m.root.Remove(graphHistoryDetailsFile))
	require.NoError(t, m.root.MkdirAll(filepath.Join(graphHistoryDetailsFile, "held"), 0o700))
}

// acceptWrites is the disk that comes back, with the file it had.
func (m *clearModel) acceptWrites(t *testing.T) {
	t.Helper()
	if m.root == nil || m.good == nil {
		return
	}
	require.NoError(t, m.root.RemoveAll(graphHistoryDetailsFile))
	require.NoError(t, m.root.WriteFile(graphHistoryDetailsFile, m.good, graphHistoryDetailsMode))
	m.good = nil
}

// clearOp is one of the things that happen to the clearing of a history.
type clearOp struct {
	name string
	do   func(t *testing.T, m *clearModel)
}

// clearOps are the things that happen to the clearing of a history: what a person chooses, what the loop's steps and looks find, and a restart.
func clearOps() []clearOp {
	return []clearOp{
		{"the person chooses to clear", func(_ *testing.T, m *clearModel) {
			m.record.mu.Lock()
			shown := m.record.sharersLocked(detailsCover{Plugin: "acme", Connection: "east"})
			m.record.mu.Unlock()
			m.refused = m.record.claimClear("acme", "east", shown, m.at()) != nil
		}},
		{"the loop takes a pass", func(_ *testing.T, m *clearModel) { m.pass, m.taken = m.record.nextClear(nil) }},
		{"its step deletes some", func(_ *testing.T, m *clearModel) {
			if m.taken {
				m.refused = m.record.clearStepped(m.pass, graphhistory.ClearResult{Removed: 5, More: true, Before: "1700000000000000"}, m.at()) != steppedKept
			}
		}},
		{"its step deletes the last", func(_ *testing.T, m *clearModel) {
			if m.taken {
				m.refused = m.record.clearStepped(m.pass, graphhistory.ClearResult{Removed: 5, More: false, Before: "1700000000000000"}, m.at()) != steppedKept
			}
		}},
		{"its step fails", func(_ *testing.T, m *clearModel) {
			if m.taken {
				m.record.clearFailed(m.pass, GraphHistoryRemovalTimedOut)
			}
		}},
		{"a look finds the history unavailable", func(_ *testing.T, m *clearModel) { m.record.clearFailedAll() }},
		{"the person chooses to stop", func(_ *testing.T, m *clearModel) { m.refused = m.record.claimStop("acme", "east") != nil }},
		{"the history abandons the pass", func(_ *testing.T, m *clearModel) {
			if m.taken {
				m.refused = m.record.clearStopped(m.pass, m.at()) != steppedKept
			}
		}},
		{"the connections record into the history again", func(_ *testing.T, m *clearModel) {
			for _, connection := range []string{"east", "west"} {
				recordsInto(m.record, "acme", connection, "env-1", GraphHistoryDetailsRecorded, "secrets")
			}
		}},
		{"the host restarts", func(t *testing.T, m *clearModel) { m.restart(t) }},
	}
}

// diskOps are the things that happen to the clearing of a history whose record is written to a disk that may refuse the writes: the same, and a disk that refuses
// them, and one that accepts them again.
func diskOps() []clearOp {
	return append(clearOps(),
		clearOp{"the disk refuses writes", func(t *testing.T, m *clearModel) { m.refuseWrites(t) }},
		clearOp{"the disk accepts writes again", func(t *testing.T, m *clearModel) { m.acceptWrites(t) }},
	)
}

func TestAStopThatCameWhileTheLastStepOfAClearingRanLeavesAClearedClearingAndTheRecordIsReadAgain(t *testing.T) {
	record, root := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets")
	recordsInto(record, "acme", "gone", "env-1", GraphHistoryDetailsRecorded, "secrets")
	record.forget("acme", "gone", "Old cluster", detailsAt(-30))
	// What the clearing is not about, and what the record would lose with the rest of it: another history, and a connection that was removed from it.
	recordsInto(record, "acme", "north", "env-2", GraphHistoryDetailsRecorded, "secrets")
	recordsInto(record, "acme", "other", "env-2", GraphHistoryDetailsRecorded, "secrets")
	record.forget("acme", "other", "Other cluster", detailsAt(-30))
	require.NoError(t, record.claimClear("acme", "east", coversOf("acme/gone"), detailsAt(0)))
	record.clearFailedAll()
	// The loop tries the clearing again on its own: a step begins with a pass that is not to be stopped.
	pass, found := record.nextClear(nil)
	require.True(t, found)
	require.False(t, pass.stop)

	require.NoError(t, record.claimStop("acme", "east"), "the person confirms while the step runs, and the clearing failed before, so the record takes the choice")
	require.True(t, stepClear(record, pass, 25, true, detailsAt(1)), "and the step ends the clearing")

	held, found := clearStateOf(record, "env-1")
	require.True(t, found)
	assert.Equal(t, GraphHistoryCleared, held.State)
	assert.False(t, held.Stop, "a stop is the choice about a clearing that is under way")

	reopened := NewGraphHistoryDetailsRecord(root, logging.NewNop())
	assert.Empty(t, reopened.unreadableSince(), "the record is read at the next start and not set aside")
	reread, found := clearStateOf(reopened, "env-1")
	require.True(t, found)
	assert.Equal(t, held, reread)
	other := reopened.clearOf("acme", "other")
	assert.True(t, other.Gone, "what the record keeps of the connections the clearing is not about is still there")
	assert.Equal(t, "Other cluster", other.Name)
	assert.Equal(t, []graphhistory.Environment{"env-2"}, historiesKnown(reopened, "acme", "north"))
}

// endedWith makes a record whose history was cleared, or whose clearing was stopped, with the connections of another history around it, and returns it with its root.
func endedWith(t *testing.T, state GraphHistoryClearState) (*GraphHistoryDetailsRecord, *appstate.ScopedRoot) {
	t.Helper()
	record, root := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets")
	recordsInto(record, "acme", "north", "env-2", GraphHistoryDetailsRecorded, "secrets")
	recordsInto(record, "acme", "other", "env-2", GraphHistoryDetailsRecorded, "secrets")
	record.forget("acme", "other", "Other cluster", detailsAt(-30))
	require.NoError(t, record.claimClear("acme", "east", nil, detailsAt(0)))
	pass, _ := record.nextClear(nil)
	if state == GraphHistoryCleared {
		require.True(t, stepClear(record, pass, 12, true, detailsAt(1)))
		return record, root
	}
	require.Equal(t, GraphHistoryClearStopped, state, "a clearing that ended is cleared or stopped")
	require.True(t, stepClear(record, pass, 12, false, detailsAt(1)))
	record.clearFailedAll()
	require.NoError(t, record.claimStop("acme", "east"))
	next, _ := record.nextClear(nil)
	require.Equal(t, steppedKept, record.clearStopped(next, detailsAt(2)))
	return record, root
}

func TestARecordWhoseClearingEndedWithAStopOrAFailedLookInItIsRepairedAndNotSetAside(t *testing.T) {
	for name, tamper := range map[string]func(*detailsClear){
		"a stop":                 func(c *detailsClear) { c.Stop = true },
		"a failed look":          func(c *detailsClear) { c.Failure, c.Failed = GraphHistoryRemovalTimedOut, 2 },
		"a stop and a look":      func(c *detailsClear) { c.Stop, c.Failure, c.Failed = true, GraphHistoryRemovalUnavailable, 1 },
		"a failure without look": func(c *detailsClear) { c.Failure = GraphHistoryRemovalFailed },
	} {
		for _, state := range []GraphHistoryClearState{GraphHistoryCleared, GraphHistoryClearStopped} {
			t.Run(name+" of a clearing that is "+string(state), func(t *testing.T) {
				record, root := endedWith(t, state)
				before, found := clearStateOf(record, "env-1")
				require.True(t, found)
				require.Equal(t, state, before.State)
				record.mu.Lock()
				tamper(record.clears["env-1"])
				require.NoError(t, record.saveLocked(), "the file as a host that kept the flags wrote it")
				record.mu.Unlock()

				reopened := NewGraphHistoryDetailsRecord(root, logging.NewNop())

				assert.Empty(t, reopened.unreadableSince(), "one clearing that says too much does not cost the record")
				repaired, found := clearStateOf(reopened, "env-1")
				require.True(t, found)
				assert.Equal(t, before, repaired, "the clearing is the one that ended, as the host meant it")
				assert.True(t, reopened.clearOf("acme", "other").Gone, "and everything else the record held is there")
				raw, err := root.ReadFile(graphHistoryDetailsFile)
				require.NoError(t, err)
				for _, member := range []string{`"stop"`, `"failure"`, `"failed"`} {
					assert.NotContains(t, string(raw), member, "the repair is written, so that the next start reads what this host would write")
				}
			})
		}
	}
}

// walk calls visit with every sequence of up to `length` of the things that can happen, in every order.
func walk(ops []clearOp, length int, visit func(tail []int)) {
	var extend func(tail []int)
	extend = func(tail []int) {
		visit(tail)
		if len(tail) == length {
			return
		}
		for next := range ops {
			extend(append(slices.Clone(tail), next))
		}
	}
	extend(nil)
}

// replay does what a sequence says to a record whose history was chosen to be cleared. The last of the things is checked as it is done: the ones before it were,
// when the sequence that ends with each was replayed.
func replay(t *testing.T, ops []clearOp, tail []int, fresh func() *clearModel) {
	t.Helper()
	m := fresh()
	sequence := append([]int{0}, tail...)
	trail := make([]string, 0, len(sequence))
	for position, index := range sequence {
		trail = append(trail, ops[index].name)
		if position < len(sequence)-1 {
			ops[index].do(t, m)
			continue
		}
		m.apply(t, ops[index], strings.Join(trail, ", then "))
	}
}

func TestWhateverOrderAPersonsChoiceTheLoopsStepsAndARestartComeInTheRecordIsOneTheHostReadsAgain(t *testing.T) {
	ops := clearOps()
	// A choice to stop that comes between a pass and the step that ends the clearing is the order the first of them was found in.
	walk(ops, 4, func(tail []int) { replay(t, ops, tail, newClearModel) })
}

func TestARandomWalkOfAClearingNeverLeavesARecordTheHostCannotRead(t *testing.T) {
	ops := clearOps()
	random := rand.New(rand.NewPCG(7, 11))
	for range 400 {
		m := newClearModel()
		m.apply(t, ops[0], ops[0].name)
		trail := ops[0].name
		for range 14 {
			op := ops[random.IntN(len(ops))]
			trail += ", then " + op.name
			m.apply(t, op, trail)
		}
	}
}

// A write that fails gives the step back whole, and the record the host reads at its next start is the file as the last write that worked left it: so whatever order a
// choice, a step, a disk that refuses and one that comes back, and a restart come in, a record that gave a thing back holds what it held, and the file is one it reads.
func TestWhateverOrderTheDiskRefusesTheHostsWritesARecordThatCouldNotWriteIsWholeAndTheFileIsOneTheHostReadsAgain(t *testing.T) {
	// What a write that fails changes is what the host relies on: a choice, a stop, the first step and the end of a clearing. That a step fails again, and that a connection
	// records again, are written quietly, and the walk below, which is random, has them.
	quiet := []string{"its step fails", "the connections record into the history again"}
	ops := slices.DeleteFunc(diskOps(), func(op clearOp) bool { return slices.Contains(quiet, op.name) })
	seed := newClearModel().encoded(t)
	// Check the empty tail once, then give each first operation its own disk.
	replay(t, ops, nil, func() *clearModel { return newClearModelOver(t, appstate.NewTestService(t).RootDir(), seed) })
	for first, op := range ops {
		t.Run(op.name, func(t *testing.T) {
			t.Parallel()
			root := appstate.NewTestService(t).RootDir()
			var tail [3]int
			tail[0] = first
			walk(ops, len(tail)-1, func(rest []int) {
				copy(tail[1:], rest)
				replay(t, ops, tail[:1+len(rest)], func() *clearModel { return newClearModelOver(t, root, seed) })
			})
		})
	}
}

func TestARandomWalkOfAClearingOverADiskThatRefusesLeavesTheRecordWholeAndTheFileReadable(t *testing.T) {
	ops := diskOps()
	root, seed := appstate.NewTestService(t).RootDir(), newClearModel().encoded(t)
	random := rand.New(rand.NewPCG(3, 5))
	for range 120 {
		m := newClearModelOver(t, root, seed)
		m.apply(t, ops[0], ops[0].name)
		trail := ops[0].name
		for range 12 {
			op := ops[random.IntN(len(ops))]
			trail += ", then " + op.name
			m.apply(t, op, trail)
		}
	}
}

func TestAClearingWhoseEndCannotBeWrittenGivesBackTheRemovedConnectionItWouldHaveForgotten(t *testing.T) {
	m := newClearModelOver(t, appstate.NewTestService(t).RootDir(), newClearModel().encoded(t))
	require.NoError(t, m.record.claimClear("acme", "east", coversOf("acme/old", "acme/west"), m.at()))
	pass, found := m.record.nextClear(nil)
	require.True(t, found)
	last := graphhistory.ClearResult{Removed: 5, More: false, Before: "1700000000000000"}
	m.refuseWrites(t)
	before := m.encoded(t)

	require.Equal(t, steppedUnsaved, m.record.clearStepped(pass, last, m.at()), "the end of the clearing could not be written")

	assert.JSONEq(t, string(before), string(m.encoded(t)), "so the record holds what it held")
	assert.True(t, isListed(m.record.clearListing(), "acme", "old"), "the removed connection that the end forgets is there, listed for the clearing that is still going on")
	assert.True(t, m.record.clearingIn("env-1"), "and the history is still closed")

	m.acceptWrites(t)
	require.Equal(t, steppedKept, m.record.clearStepped(pass, last, m.at()), "the disk is back: the same step is taken, and ends it")
	assert.False(t, isListed(m.record.clearListing(), "acme", "old"), "and forgets the removed connection, which has nothing left")
}

// opNamed is the thing that happens with that name.
func opNamed(t *testing.T, ops []clearOp, name string) clearOp {
	t.Helper()
	index := slices.IndexFunc(ops, func(op clearOp) bool { return op.name == name })
	require.GreaterOrEqual(t, index, 0, name)
	return ops[index]
}

func TestEachWriteTheDiskRefusesIsGivenBackWholeWhateverItWasOfTheClearing(t *testing.T) {
	ops := diskOps()
	root, seed := appstate.NewTestService(t).RootDir(), newClearModel().encoded(t)
	for _, one := range []struct {
		name    string
		before  []string
		refused string
	}{
		{"the first step", []string{"the person chooses to clear", "the loop takes a pass"}, "its step deletes some"},
		{"the end", []string{"the person chooses to clear", "the loop takes a pass"}, "its step deletes the last"},
		{"a choice to stop", []string{"the person chooses to clear", "a look finds the history unavailable"}, "the person chooses to stop"},
		{"the end of a clearing that was stopped", []string{"the person chooses to clear", "a look finds the history unavailable", "the person chooses to stop", "the loop takes a pass"}, "the history abandons the pass"},
		{"a choice to clear", nil, "the person chooses to clear"},
		{"a choice to clear a history that was cleared and is recorded into again", []string{"the person chooses to clear", "the loop takes a pass", "its step deletes the last", "the connections record into the history again"}, "the person chooses to clear"},
	} {
		t.Run(one.name, func(t *testing.T) {
			m := newClearModelOver(t, root, seed)
			for _, name := range one.before {
				opNamed(t, ops, name).do(t, m)
			}
			m.refuseWrites(t)

			m.apply(t, opNamed(t, ops, one.refused), one.name)

			require.True(t, m.refused, "the record could not write it, and gave it back")
		})
	}
}
