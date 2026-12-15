package graphhistorytest

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strconv"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// actionHistory is the terminal records of action attempts that a reference holds, apart from the history of resources, as the seam keeps
// them: one record for each run, found by the exact identity and incarnation of a resource that it links.
type actionHistory struct {
	runs    map[string]*recordedRun
	clears  map[graphhistory.Environment]actionClear
	expired int64
	// restorable are the runs that a pass of a clear removed, which a reference that is broken to give them back to an environment whose pass was abandoned keeps.
	restorable []*recordedRun
}

type actionClear struct {
	active, completed, droppedThrough int64
}

// recordedRun is a run as it was recorded, with the stamps of the clock of the reference that fence what is read and cleared.
type recordedRun struct {
	run      graphhistory.ActionRun
	admitted int64
	finished int64
	recorded int64
}

func newActionHistory() actionHistory {
	return actionHistory{runs: make(map[string]*recordedRun), clears: make(map[graphhistory.Environment]actionClear), expired: 0, restorable: nil}
}

func (r *Reference) EnsureEnvironment(ctx context.Context, spec graphhistory.EnvironmentSpec) (graphhistory.Environment, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := spec.Validate(); err != nil {
		return "", err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return "", graphhistory.ErrClosed
	}
	var handle graphhistory.Environment
	for _, f := range spec.Fingerprints {
		if !f.Strong {
			continue
		}
		if known := r.graph.fingerprints[fingerprint{scheme: f.Scheme, value: f.Value}]; known != "" {
			if handle != "" && handle != known {
				return "", graphhistory.ErrInvalid
			}
			handle = known
		}
	}
	if handle == "" {
		handle = graphhistory.Environment(fmt.Sprintf("env-ref-%d", len(r.graph.environments)+1))
		r.graph.environments[handle] = &environment{start: 0, cut: 0}
	} else if r.is(mutActionForgetOnReconnect) {
		r.actions.removeRuns(len(r.actions.runs), func(run *recordedRun) bool { return run.run.Environment == handle }, nil)
	}
	for _, f := range spec.Fingerprints {
		if f.Strong {
			r.graph.fingerprints[fingerprint{scheme: f.Scheme, value: f.Value}] = handle
		}
	}
	return handle, nil
}

func (r *Reference) RecordActionRun(ctx context.Context, run graphhistory.ActionRun) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	validation := run.Validate()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return graphhistory.ErrClosed
	}
	if validation != nil {
		return validation
	}
	if !r.servesLocked(run.Environment) {
		return graphhistory.ErrNotFound
	}
	if run.Admitted == run.Started {
		run.Admitted = ""
	}
	// The sink stamps the run, so that one that comes with a stamp of another clock is recorded with its own.
	run.Recorded = ""
	if previous := r.actions.runs[run.RunID]; previous != nil {
		if !equalActionRuns(previous.run, run) {
			return graphhistory.ErrInvalid
		}
		return nil
	}
	admitted, _ := run.Admitted.Micros()
	if admitted == 0 || r.is(mutActionUsesWallStart) {
		admitted, _ = run.Started.Micros()
	}
	finished, _ := run.Finished.Micros()
	if finished <= r.actions.expired || admitted <= r.actions.clears[run.Environment].droppedThrough {
		return graphhistory.ErrInvalid
	}
	if r.is(mutActionSkipDenied) && run.Outcome == "denied" {
		return nil
	}
	run.Links = slices.Clone(run.Links)
	if r.is(mutActionLosesOrigin) {
		run.Origin = nil
	} else if run.Origin != nil {
		run.Origin = new(*run.Origin)
	}
	stamp := r.tickLocked()
	r.actions.runs[run.RunID] = &recordedRun{run: run, admitted: admitted, finished: finished, recorded: stamp}
	var changed []graphhistory.Population
	for _, link := range run.Links {
		population := graphhistory.Population{Environment: link.Node.Environment, Type: link.Node.Type, Scope: link.Node.Scope}
		if !slices.Contains(changed, population) {
			changed = append(changed, population)
		}
	}
	for _, population := range changed {
		if !r.is(mutActionSettledIgnoresRuns) {
			// An answer for a list that holds the population is complete up to the last run recorded for it, as it is up to the last frame given to it.
			r.last[population] = stamp
		}
	}
	at := stamp
	if r.is(mutActionEventAtBeforeRecorded) {
		at = stamp - 1
	}
	r.announce(commit{populations: changed, overflow: nil, at: r.commitAtLocked(at)})
	return nil
}

// equalActionRuns reports whether two runs are the same record. Both runs have been validated, so their link lists have no duplicates, and
// the order of the links does not matter.
func equalActionRuns(a, b graphhistory.ActionRun) bool {
	left, right := a.Links, b.Links
	if len(left) != len(right) {
		return false
	}
	a.Links, b.Links = nil, nil
	if !reflect.DeepEqual(a, b) {
		return false
	}
	links := make(map[graphhistory.ActionLink]struct{}, len(left))
	for _, link := range left {
		links[link] = struct{}{}
	}
	for _, link := range right {
		if _, ok := links[link]; !ok {
			return false
		}
	}
	return true
}

// servesLocked reports whether the environment was ensured and is not being cleared.
func (r *Reference) servesLocked(handle graphhistory.Environment) bool {
	return r.graph.environments[handle] != nil && r.actions.clears[handle].active == 0
}

func (r *Reference) ActionRuns(ctx context.Context, query graphhistory.ActionRunsQuery) (graphhistory.ActionRunsResult, error) {
	if err := ctx.Err(); err != nil {
		return graphhistory.ActionRunsResult{Runs: nil, Next: ""}, err
	}
	validation := query.Validate()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return graphhistory.ActionRunsResult{Runs: nil, Next: ""}, graphhistory.ErrClosed
	}
	if validation != nil {
		return graphhistory.ActionRunsResult{Runs: nil, Next: ""}, validation
	}
	if r.graph.environments[query.Node.Environment] == nil || (!r.is(mutActionClearExposesPartial) && r.actions.clears[query.Node.Environment].active != 0) {
		return graphhistory.ActionRunsResult{Runs: nil, Next: ""}, graphhistory.ErrNotFound
	}
	matches := func(link graphhistory.ActionLink) bool {
		return link.Node == query.Node && link.Incarnation == query.Incarnation
	}
	matching, err := r.matchingActionRunsLocked(query, matches)
	if err != nil {
		return graphhistory.ActionRunsResult{Runs: nil, Next: ""}, err
	}
	return r.pageActionRuns(query, matching, matches), nil
}

func (r *Reference) matchingActionRunsLocked(query graphhistory.ActionRunsQuery, matches func(graphhistory.ActionLink) bool) ([]*recordedRun, error) {
	from, _ := query.From.Micros()
	to, _ := query.To.Micros()
	lower, upper := max(r.actions.expired, from-1), r.now
	if to != 0 {
		upper = to - 1
	}
	var cursorTime int64
	var cursorID string
	if query.Cursor != "" {
		var err error
		cursorTime, cursorID, err = decodeActionCursor(query)
		if err != nil {
			return nil, err
		}
	}
	var matching []*recordedRun
	for _, record := range r.actions.runs {
		finished := record.finished
		if finished <= lower || finished > upper || (cursorTime != 0 && (finished > cursorTime || (finished == cursorTime && record.run.RunID >= cursorID))) {
			continue
		}
		if slices.ContainsFunc(record.run.Links, matches) {
			matching = append(matching, record)
		}
	}
	slices.SortFunc(matching, r.compareActionRuns)
	return matching, nil
}

func (r *Reference) compareActionRuns(a, b *recordedRun) int {
	if a.finished != b.finished {
		return cmp.Compare(b.finished, a.finished)
	}
	if r.is(mutActionPageTiesReverse) {
		return cmp.Compare(a.run.RunID, b.run.RunID)
	}
	return cmp.Compare(b.run.RunID, a.run.RunID)
}

func (r *Reference) pageActionRuns(query graphhistory.ActionRunsQuery, matching []*recordedRun, matches func(graphhistory.ActionLink) bool) graphhistory.ActionRunsResult {
	limit := query.Limit
	if limit == 0 {
		limit = graphhistory.DefaultActionRuns
	}
	pageLen := min(len(matching), limit)
	page := graphhistory.ActionRunsResult{Runs: make([]graphhistory.ActionRun, 0, pageLen), Next: ""}
	bounded := !r.is(mutActionIgnoresPageBytes)
	var runBytes int
	var sizes [graphhistory.MaxActionRuns]int
	for _, record := range matching[:pageLen] {
		projected := r.projectActionRun(record, matches)
		if bounded {
			count := len(page.Runs)
			size := projected.EncodedBytes()
			if count != 0 && graphhistory.ActionRunsPageBytes(count+1, runBytes+size, "") > graphhistory.MaxActionRunsPageBytes {
				break
			}
			sizes[count] = size
			runBytes += size
		}
		page.Runs = append(page.Runs, projected)
	}
	if len(matching) > len(page.Runs) {
		for {
			last := len(page.Runs) - 1
			page.Next = encodeActionCursor(query, matching[last])
			if !bounded || last == 0 || graphhistory.ActionRunsPageBytes(last+1, runBytes, page.Next) <= graphhistory.MaxActionRunsPageBytes {
				break
			}
			runBytes -= sizes[last]
			clear(page.Runs[last : last+1])
			page.Runs = page.Runs[:last]
		}
	}
	return page
}

func (r *Reference) projectActionRun(record *recordedRun, matches func(graphhistory.ActionLink) bool) graphhistory.ActionRun {
	projected := record.run
	projected.Recorded = instant(record.recorded)
	if projected.Origin != nil {
		projected.Origin = new(*projected.Origin)
	}
	if r.is(mutActionLeakyLinks) {
		projected.Links = slices.Clone(projected.Links)
		return projected
	}
	projected.Links = nil
	for _, link := range record.run.Links {
		if matches(link) {
			projected.Links = append(projected.Links, link)
		}
	}
	return projected
}

func actionCursorKey(q graphhistory.ActionRunsQuery) [sha256.Size]byte {
	subject, _ := json.Marshal(struct {
		Node        graphhistory.Ref     `json:"node"`
		Incarnation string               `json:"incarnation"`
		From        graphhistory.Instant `json:"from"`
		To          graphhistory.Instant `json:"to"`
	}{Node: q.Node, Incarnation: q.Incarnation, From: q.From, To: q.To})
	return sha256.Sum256(subject)
}

// finishedDigits is how many digits the instant a run finished is written with in a cursor: the most that a signed 64-bit integer has, and
// zeros before the rest.
const finishedDigits = 20

const actionCursorPrefix = sha256.Size + finishedDigits

func encodeActionCursor(q graphhistory.ActionRunsQuery, record *recordedRun) string {
	key := actionCursorKey(q)
	token := append(key[:], fmt.Sprintf("%0*d", finishedDigits, record.finished)...)
	token = append(token, record.run.RunID...)
	return base64.RawURLEncoding.EncodeToString(token)
}

func decodeActionCursor(q graphhistory.ActionRunsQuery) (int64, string, error) {
	token, err := base64.RawURLEncoding.Strict().DecodeString(q.Cursor)
	if err != nil || len(token) <= actionCursorPrefix {
		return 0, "", graphhistory.ErrInvalid
	}
	key := actionCursorKey(q)
	finished, parseErr := strconv.ParseInt(string(token[sha256.Size:actionCursorPrefix]), 10, 64)
	id := string(token[actionCursorPrefix:])
	if parseErr != nil || !bytes.Equal(token[:sha256.Size], key[:]) || finished <= 0 || !graphhistory.ValidLabelValue(id) {
		return 0, "", graphhistory.ErrInvalid
	}
	return finished, id, nil
}

func (r *Reference) Expire(ctx context.Context, request graphhistory.ExpireRequest) (graphhistory.ExpireResult, error) {
	if err := ctx.Err(); err != nil {
		return graphhistory.ExpireResult{HistoryStart: "", Removed: 0, More: false}, err
	}
	horizon, err := request.Horizon.Micros()
	if err != nil || request.MaxRows < 0 {
		return graphhistory.ExpireResult{HistoryStart: "", Removed: 0, More: false}, graphhistory.ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return graphhistory.ExpireResult{HistoryStart: "", Removed: 0, More: false}, graphhistory.ErrClosed
	}
	if horizon > r.now {
		return graphhistory.ExpireResult{HistoryStart: "", Removed: 0, More: false}, graphhistory.ErrInvalid
	}
	if r.is(mutActionKeepsExpired) {
		return graphhistory.ExpireResult{HistoryStart: "", Removed: 0, More: false}, nil
	}
	a := &r.actions
	raised := horizon > a.expired
	a.expired = max(horizon, a.expired)
	if raised && !r.is(mutExpireKeepsGraph) {
		// The horizon is taken at once: no read sees what expired, as no read sees a half-expired past. The calls of the pass count the rows
		// that it deleted a bound at a time.
		r.graph.owed += r.graph.expire(a.expired, "")
		if r.is(mutExpireCountsNothing) {
			r.graph.owed = 0
		}
	}
	limit := request.MaxRows
	if limit == 0 {
		limit = graphhistory.DefaultExpireRows
	}
	limit = min(limit, graphhistory.MaxExpireRows)
	counted := min(r.graph.owed, limit)
	r.graph.owed -= counted
	removed, more := a.removeRuns(limit-counted, func(run *recordedRun) bool { return run.finished <= a.expired }, nil)
	return graphhistory.ExpireResult{HistoryStart: r.historyStartLocked(), Removed: counted + removed, More: more || r.graph.owed > 0}, nil
}

func (r *Reference) Clear(ctx context.Context, request graphhistory.ClearRequest) (graphhistory.ClearResult, error) {
	none := graphhistory.ClearResult{Removed: 0, More: false, Before: ""}
	if err := ctx.Err(); err != nil {
		return none, err
	}
	if err := request.Validate(); err != nil {
		return none, err
	}
	before, _ := request.Before.Micros()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return none, graphhistory.ErrClosed
	}
	if r.graph.environments[request.Environment] == nil {
		return none, graphhistory.ErrNotFound
	}
	if request.Abandon {
		return r.abandonLocked(request.Environment, before), nil
	}
	a := &r.actions
	pass := a.clears[request.Environment]
	fence, completed, err := r.clearFenceLocked(request.Environment, pass, before)
	if err != nil {
		return none, err
	}
	if completed {
		return graphhistory.ClearResult{Before: instant(fence), Removed: 0, More: false}, nil
	}
	if pass.active != fence {
		r.discardLocked(request.Environment)
	}
	limit := request.MaxRows
	if limit == 0 {
		limit = graphhistory.DefaultClearRows
	}
	limit = min(limit, graphhistory.MaxClearRows)
	// The records of actions go first, and then the graph: the rows of one step are counted together.
	removed, more := a.removeRuns(limit, func(run *recordedRun) bool {
		return run.run.Environment == request.Environment && run.recorded < fence
	}, func(run *recordedRun) {
		pass.droppedThrough = max(pass.droppedThrough, fence-1, run.admitted)
		a.keepToRestore(run, r.is(mutAbandonRestoresRuns))
	})
	if !more && !r.is(mutClearKeepsGraph) {
		var cleared int
		cleared, more = r.graph.clear(request.Environment, fence, limit-removed)
		removed += cleared
		if !more {
			r.graph.begin(request.Environment, fence)
		}
	}
	if more {
		pass.active = fence
	} else {
		pass.active, pass.completed = 0, fence
		pass.droppedThrough = max(pass.droppedThrough, fence-1)
	}
	a.clears[request.Environment] = pass
	return graphhistory.ClearResult{Before: instant(fence), Removed: removed, More: more}, nil
}

func (r *Reference) clearFenceLocked(handle graphhistory.Environment, pass actionClear, before int64) (int64, bool, error) {
	if before > r.now {
		return 0, false, graphhistory.ErrInvalid
	}
	switch {
	case before == 0:
		if pass.active != 0 {
			return pass.active, false, nil
		}
		return r.tickLocked(), false, nil
	case before == pass.completed && pass.active == 0:
		return before, true, nil
	case before != pass.active && !r.is(mutActionClearAcceptsOldFence):
		for _, run := range r.actions.runs {
			if run.run.Environment == handle && run.recorded >= before {
				return 0, false, graphhistory.ErrInvalid
			}
		}
	}
	return before, false, nil
}

// abandonLocked ends the unfinished pass of an environment when the call names it, or names none, and says which pass it ended: the instant of the pass that ended,
// and none when no pass was under way. What the pass removed stays removed.
func (r *Reference) abandonLocked(handle graphhistory.Environment, before int64) graphhistory.ClearResult {
	a := &r.actions
	pass := a.clears[handle]
	if pass.active == 0 || (before != 0 && before != pass.active) {
		return graphhistory.ClearResult{Removed: 0, More: false, Before: ""}
	}
	ended := instant(pass.active)
	pass.active = 0
	a.clears[handle] = pass
	if r.is(mutAbandonRestoresRuns) {
		a.restoreRuns()
	}
	if r.is(mutAbandonForgetsFence) {
		ended = ""
	}
	return graphhistory.ClearResult{Before: ended, Removed: 0, More: false}
}

// keepToRestore remembers a run that a pass removed when the reference is broken to give the runs back to an environment whose pass was abandoned.
func (a *actionHistory) keepToRestore(run *recordedRun, broken bool) {
	if broken {
		a.restorable = append(a.restorable, run)
	}
}

// restoreRuns gives back the runs that a pass removed, as a reference does that is broken to undo what an abandoned pass did.
func (a *actionHistory) restoreRuns() {
	for _, run := range a.restorable {
		a.runs[run.run.RunID] = run
	}
	a.restorable = nil
}

func (a *actionHistory) removeRuns(limit int, selects func(*recordedRun) bool, onDelete func(*recordedRun)) (int, bool) {
	removed := 0
	for id, run := range a.runs {
		if selects(run) {
			if removed == limit {
				return removed, true
			}
			delete(a.runs, id)
			if onDelete != nil {
				onDelete(run)
			}
			removed++
		}
	}
	return removed, false
}
