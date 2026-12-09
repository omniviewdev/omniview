package resource

import (
	"encoding/json"
	"math/rand/v2"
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
type clearModel struct {
	record *GraphHistoryDetailsRecord
	pass   clearPass
	taken  bool
	tick   int
}

func newClearModel() *clearModel {
	record := NewGraphHistoryDetailsRecord(nil, logging.NewNop())
	for _, connection := range []string{"east", "west", "old"} {
		recordsInto(record, "acme", connection, "env-1", GraphHistoryDetailsRecorded, "secrets")
	}
	// One that a person removed without clearing its history, which the record keeps with the others until the history is cleared.
	record.forget("acme", "old", "Old cluster", detailsAt(-30))
	return &clearModel{record: record, pass: clearPass{environment: "", before: "", stop: false}, taken: false, tick: 0}
}

func (m *clearModel) at() time.Time {
	m.tick++
	return detailsAt(m.tick)
}

// restart is what the host does when it starts again: it reads the record it wrote.
func (m *clearModel) restart(t *testing.T) {
	t.Helper()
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
			_ = m.record.claimClear("acme", "east", shown, m.at())
		}},
		{"the loop takes a pass", func(_ *testing.T, m *clearModel) { m.pass, m.taken = m.record.nextClear(nil) }},
		{"its step deletes some", func(_ *testing.T, m *clearModel) {
			if m.taken {
				m.record.clearStepped(m.pass, graphhistory.ClearResult{Removed: 5, More: true, Before: "1700000000000000"}, m.at())
			}
		}},
		{"its step deletes the last", func(_ *testing.T, m *clearModel) {
			if m.taken {
				m.record.clearStepped(m.pass, graphhistory.ClearResult{Removed: 5, More: false, Before: "1700000000000000"}, m.at())
			}
		}},
		{"its step fails", func(_ *testing.T, m *clearModel) {
			if m.taken {
				m.record.clearFailed(m.pass, GraphHistoryRemovalTimedOut)
			}
		}},
		{"a look finds the history unavailable", func(_ *testing.T, m *clearModel) { m.record.clearFailedAll() }},
		{"the person chooses to stop", func(_ *testing.T, m *clearModel) { _ = m.record.claimStop("acme", "east") }},
		{"the history abandons the pass", func(_ *testing.T, m *clearModel) {
			if m.taken {
				m.record.clearStopped(m.pass, m.at())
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

// replay does what a sequence says to a record whose history was chosen to be cleared, and says what it did.
func replay(t *testing.T, ops []clearOp, tail []int) (*clearModel, string) {
	t.Helper()
	m := newClearModel()
	ops[0].do(t, m)
	trail := []string{ops[0].name}
	for _, index := range tail {
		ops[index].do(t, m)
		trail = append(trail, ops[index].name)
	}
	return m, strings.Join(trail, ", then ")
}

func TestWhateverOrderAPersonsChoiceTheLoopsStepsAndARestartComeInTheRecordIsOneTheHostReadsAgain(t *testing.T) {
	ops := clearOps()
	// A choice to stop that comes between a pass and the step that ends the clearing is the order the first of them was found in.
	walk(ops, 4, func(tail []int) {
		m, trail := replay(t, ops, tail)
		m.readsAgain(t, trail)
	})
}

func TestARandomWalkOfAClearingNeverLeavesARecordTheHostCannotRead(t *testing.T) {
	ops := clearOps()
	random := rand.New(rand.NewPCG(7, 11))
	for range 400 {
		m := newClearModel()
		ops[0].do(t, m)
		trail := ops[0].name
		for range 14 {
			op := ops[random.IntN(len(ops))]
			op.do(t, m)
			trail += ", then " + op.name
			m.readsAgain(t, trail)
		}
	}
}
