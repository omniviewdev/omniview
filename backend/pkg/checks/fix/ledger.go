package fix

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	// maxRuns is how many runs are remembered, and maxLivePerConnection how many of one connection can be under way.
	// What a run holds is bounded, under 64 KiB: ids, a record id, a digest of the values of the params of its check, the
	// params that undo it and a digest for each path of the preview.
	maxRuns              = 256
	maxLivePerConnection = 32
)

// State is where a run of a fix stands.
type State string

const (
	// StateAsking says the person has not approved the run yet.
	StateAsking State = "asking"
	// StateRunning says the run was approved and has not ended.
	StateRunning State = "running"
	// StateVerifying says the run ended and the check has not cleared yet.
	StateVerifying State = "verifying"
	// StateCleared says the check does not fire on the object, which changed since the run was bound to it.
	StateCleared State = "cleared"
	// StateNotCleared says the check still fired when the time to clear ran out.
	StateNotCleared State = "not-cleared"
	// StateGone says the object is not there any more.
	StateGone State = "gone"
	// StateUnproven says nothing shows whether the fix cleared the finding.
	StateUnproven State = "unproven"
	// StateRolledBack says the run that undoes a fix ended. It is not verified: the check may fire again.
	StateRolledBack State = "rolled-back"
	// StateRunFailed says the run failed or was cancelled.
	StateRunFailed State = "run-failed"
)

func (s State) live() bool { return s == StateAsking || s == StateRunning || s == StateVerifying }

// bound is what a run was bound to: what a later judgement is compared with.
type bound struct {
	check, checkVersion, bodyRevision, incarnation string
	// lentTo is the plugin of the check where the type was lent to it.
	lentTo  string
	version uint64
	// params is a digest of the values of the check's params: the settings allow more of them than a run may hold.
	params [sha256.Size]byte
}

func boundTo(judged checks.Judgement) bound {
	incarnation := ""
	if judged.Reference.Incarnation != nil {
		incarnation = *judged.Reference.Incarnation
	}
	return bound{
		check: judged.Check, checkVersion: judged.CheckVersion, bodyRevision: judged.BodyRevision, incarnation: incarnation,
		lentTo:  judged.LentTo,
		version: judged.Version, params: digestOf(judged.Params),
	}
}

// digestOf tells one set of values of params from another.
func digestOf(params map[string]json.RawMessage) [sha256.Size]byte {
	digest := sha256.New()
	for _, name := range slices.Sorted(maps.Keys(params)) {
		// The lengths tell where each name and value ends.
		fmt.Fprintf(digest, "%d:%d:%s%s", len(name), len(params[name]), name, params[name])
	}
	var out [sha256.Size]byte
	digest.Sum(out[:0])
	return out
}

type entry struct {
	finding Finding
	fixID   string
	title   string
	record  string
	state   State
	// approved says that the question of several, of which this is one, has its yes, while the run still waits for its
	// own turn.
	approved bool
	bound    bound
	verify   time.Duration
	// started is when the run was asked for, ended when it ended, deadline when it has had its time to clear, and
	// finished when the entry was decided.
	started, ended, deadline, finished time.Time
	// dirty says the finding is to be judged again, and again when, zero while nothing but a change asks.
	dirty bool
	again time.Time
	// lost says the source was lost while the run was running: the finding stays held until the run ends, and what
	// became of it is not proven.
	lost bool
	// unanswered says that no answer came to the write, which may still be made.
	unanswered bool
	// revision is what the write of the run was held to.
	revision string
	// stayed are the paths that a fix wrote and of which the preview of this rollback of it showed no change back.
	stayed []string
	// partial says that the preview of the fix was shortened: nothing shows that a rollback put all of it back.
	partial bool
	// undo is what undoes the fix, nil for one that cannot be undone, and of is the record of the fix that a rollback
	// undoes, empty for a fix.
	undo *undo
	of   string
}

// told is where the run stands for a person: one that was approved with others does not ask any more.
func (e *entry) told() State {
	if e.state == StateAsking && e.approved {
		return StateRunning
	}
	return e.state
}

// undoable says a fix has ended and can be undone. A rollback is not undone, and nothing is written back to an object
// that is gone.
func (e *entry) undoable() bool {
	return e.undo != nil && !e.state.live() && e.state != StateGone && e.of == ""
}

// ledger holds the runs, oldest first. It is in memory: a restart forgets them, with the findings. Coordinator.mu guards
// it.
type ledger []*entry

// live is the entry of a run of the finding that is under way, or nil.
func (l ledger) live(f Finding) *entry {
	at := slices.IndexFunc(l, func(e *entry) bool { return e.finding == f && e.state.live() })
	if at < 0 {
		return nil
	}
	return l[at]
}

// arrivesNote is what the question of an apply says where an earlier write of the finding got no answer.
const arrivesNote = "An earlier write for this finding got no answer and may still arrive."

// mayArrive says that a run of the finding of next got no answer to its write, and that the write may still be made: the
// object still has the revision that it was held to. A finding that cleared, or a conflict that a newer write was
// answered with, says nothing of that.
func (l ledger) mayArrive(next *entry) bool {
	return slices.ContainsFunc(l, func(e *entry) bool {
		return e != next && e.finding == next.finding && e.unanswered && e.revision == next.revision
	})
}

// reserve holds the finding for one run, where the connection holds fewer than most live ones.
// No run that is remembered gives way to a reserved one yet: what is asked may be declined.
func (l *ledger) reserve(f Finding, fixID string, most int) (*entry, error) {
	if l.live(f) != nil {
		return nil, resourcev2.NewError("CONFLICT", "A run of this finding is under way.")
	}
	live, ofConnection := 0, 0
	for _, e := range *l {
		if !e.state.live() {
			continue
		}
		live++
		if e.finding.Plugin == f.Plugin && e.finding.Connection == f.Connection {
			ofConnection++
		}
	}
	if ofConnection >= most || live >= maxRuns {
		return nil, resourcev2.NewError("RESOURCE_LIMIT", "Too many fixes are under way.")
	}
	e := &entry{finding: f, fixID: fixID, state: StateAsking} //nolint:exhaustruct // The rest is set as the run goes on.
	*l = append(*l, e)
	return e, nil
}

// trim lets the oldest finished runs give way while more are held than are remembered. No live run gives way.
func (l *ledger) trim() {
	for len(*l) > maxRuns {
		oldest := -1
		for i, e := range *l {
			if !e.state.live() && (oldest < 0 || e.finished.Before((*l)[oldest].finished)) {
				oldest = i
			}
		}
		if oldest < 0 {
			return
		}
		*l = slices.Delete(*l, oldest, oldest+1)
	}
}

// forget drops one entry.
func (l *ledger) forget(dropped *entry) {
	*l = slices.DeleteFunc(*l, func(e *entry) bool { return e == dropped })
}
