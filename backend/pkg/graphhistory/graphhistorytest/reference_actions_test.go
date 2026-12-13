package graphhistorytest_test

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

type referenceActionHistory struct {
	environments map[graphhistory.Environment]struct{}
	fingerprints map[referenceFingerprint]graphhistory.Environment
	runs         map[string]*referenceActionRun
	clears       map[graphhistory.Environment]referenceActionClear
	expired      int64
}

type referenceActionClear struct {
	active, completed, droppedThrough int64
}

type referenceFingerprint struct{ scheme, value string }

type referenceActionRun struct {
	run      graphhistory.ActionRun
	admitted int64
	finished int64
	recorded int64
}

func newReferenceActionHistory() referenceActionHistory {
	return referenceActionHistory{
		environments: make(map[graphhistory.Environment]struct{}),
		fingerprints: make(map[referenceFingerprint]graphhistory.Environment),
		runs:         make(map[string]*referenceActionRun),
		clears:       make(map[graphhistory.Environment]referenceActionClear),
	}
}

func (r *reference) EnsureEnvironment(ctx context.Context, spec graphhistory.EnvironmentSpec) (graphhistory.Environment, error) {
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
	a := &r.actions
	var environment graphhistory.Environment
	for _, fingerprint := range spec.Fingerprints {
		if !fingerprint.Strong {
			continue
		}
		if known := a.fingerprints[referenceFingerprint{fingerprint.Scheme, fingerprint.Value}]; known != "" {
			if environment != "" && environment != known {
				return "", graphhistory.ErrInvalid
			}
			environment = known
		}
	}
	if environment == "" {
		environment = graphhistory.Environment(fmt.Sprintf("env-ref-%d", len(a.environments)+1))
		a.environments[environment] = struct{}{}
	} else if r.mutation == mutActionForgetOnReconnect {
		a.removeRuns(len(a.runs), func(run *referenceActionRun) bool { return run.run.Environment == environment }, nil)
	}
	for _, fingerprint := range spec.Fingerprints {
		if fingerprint.Strong {
			a.fingerprints[referenceFingerprint{fingerprint.Scheme, fingerprint.Value}] = environment
		}
	}
	return environment, nil
}

func (r *reference) RecordActionRun(ctx context.Context, run graphhistory.ActionRun) error {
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
	a := &r.actions
	if !a.serves(run.Environment) {
		return graphhistory.ErrNotFound
	}
	if run.Admitted == run.Started {
		run.Admitted = ""
	}
	if previous := a.runs[run.RunID]; previous != nil {
		if !equalReferenceActionRuns(previous.run, run) {
			return graphhistory.ErrInvalid
		}
		return nil
	}
	admitted, _ := run.Admitted.Micros()
	if admitted == 0 || r.mutation == mutActionUsesWallStart {
		admitted, _ = run.Started.Micros()
	}
	finished, _ := run.Finished.Micros()
	if finished <= a.expired || admitted <= a.clears[run.Environment].droppedThrough {
		return graphhistory.ErrInvalid
	}
	if r.mutation == mutActionSkipDenied && run.Outcome == "denied" {
		return nil
	}
	run.Links = slices.Clone(run.Links)
	a.runs[run.RunID] = &referenceActionRun{run: run, admitted: admitted, finished: finished, recorded: r.tickLocked()}
	var changed []graphhistory.Population
	for _, link := range run.Links {
		population := graphhistory.Population{Environment: link.Node.Environment, Type: link.Node.Type, Scope: link.Node.Scope}
		if !slices.Contains(changed, population) {
			changed = append(changed, population)
		}
	}
	r.announce(changed)
	return nil
}

// Both runs have been validated, so their link lists have no duplicates.
func equalReferenceActionRuns(a, b graphhistory.ActionRun) bool {
	left, right := a.Links, b.Links
	if len(left) != len(right) {
		return false
	}
	a.Links, b.Links = nil, nil
	if !reflect.DeepEqual(a, b) {
		return false
	}
	if slices.Equal(left, right) {
		return true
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

func (a *referenceActionHistory) serves(environment graphhistory.Environment) bool {
	_, known := a.environments[environment]
	return known && a.clears[environment].active == 0
}

func (r *reference) ActionRuns(ctx context.Context, query graphhistory.ActionRunsQuery) (graphhistory.ActionRunsResult, error) {
	if err := ctx.Err(); err != nil {
		return graphhistory.ActionRunsResult{}, err
	}
	validation := query.Validate()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return graphhistory.ActionRunsResult{}, graphhistory.ErrClosed
	}
	if validation != nil {
		return graphhistory.ActionRunsResult{}, validation
	}
	a := &r.actions
	if _, known := a.environments[query.Node.Environment]; !known || (r.mutation != mutActionClearExposesPartial && a.clears[query.Node.Environment].active != 0) {
		return graphhistory.ActionRunsResult{}, graphhistory.ErrNotFound
	}
	matches := func(link graphhistory.ActionLink) bool {
		return link.Node == query.Node && link.Incarnation == query.Incarnation
	}
	matching, err := r.matchingActionRunsLocked(query, matches)
	if err != nil {
		return graphhistory.ActionRunsResult{}, err
	}
	return r.pageActionRuns(query, matching, matches), nil
}

func (r *reference) matchingActionRunsLocked(query graphhistory.ActionRunsQuery, matches func(graphhistory.ActionLink) bool) ([]*referenceActionRun, error) {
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
		cursorTime, cursorID, err = referenceDecodeActionCursor(query)
		if err != nil {
			return nil, err
		}
	}
	var matching []*referenceActionRun
	for _, record := range r.actions.runs {
		finished := record.finished
		if finished <= lower || finished > upper ||
			(cursorTime != 0 && (finished > cursorTime || (finished == cursorTime && record.run.RunID >= cursorID))) {
			continue
		}
		if slices.ContainsFunc(record.run.Links, matches) {
			matching = append(matching, record)
		}
	}
	slices.SortFunc(matching, r.compareActionRuns)
	return matching, nil
}

func (r *reference) compareActionRuns(a, b *referenceActionRun) int {
	if a.finished != b.finished {
		return cmp.Compare(b.finished, a.finished)
	}
	if r.mutation == mutActionPageTiesReverse {
		return cmp.Compare(a.run.RunID, b.run.RunID)
	}
	return cmp.Compare(b.run.RunID, a.run.RunID)
}

func (r *reference) pageActionRuns(query graphhistory.ActionRunsQuery, matching []*referenceActionRun, matches func(graphhistory.ActionLink) bool) graphhistory.ActionRunsResult {
	limit := query.Limit
	if limit == 0 {
		limit = graphhistory.DefaultActionRuns
	}
	pageSize := min(len(matching), limit)
	page := graphhistory.ActionRunsResult{Runs: make([]graphhistory.ActionRun, 0, pageSize)}
	bounded := r.mutation != mutActionIgnoresPageBytes
	var runBytes int
	var sizes [graphhistory.MaxActionRuns]int
	for _, record := range matching[:pageSize] {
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
			page.Next = referenceEncodeActionCursor(query, matching[last])
			if !bounded || last == 0 || graphhistory.ActionRunsPageBytes(last+1, runBytes, page.Next) <= graphhistory.MaxActionRunsPageBytes {
				break
			}
			runBytes -= sizes[last]
			page.Runs[last] = graphhistory.ActionRun{}
			page.Runs = page.Runs[:last]
		}
	}
	return page
}

func (r *reference) projectActionRun(record *referenceActionRun, matches func(graphhistory.ActionLink) bool) graphhistory.ActionRun {
	projected := record.run
	if r.mutation == mutActionLeakyLinks {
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

func referenceActionCursorKey(q graphhistory.ActionRunsQuery) [sha256.Size]byte {
	subject, _ := json.Marshal(struct {
		Node        graphhistory.Ref     `json:"node"`
		Incarnation string               `json:"incarnation"`
		From        graphhistory.Instant `json:"from"`
		To          graphhistory.Instant `json:"to"`
	}{Node: q.Node, Incarnation: q.Incarnation, From: q.From, To: q.To})
	return sha256.Sum256(subject)
}

const referenceCursorPrefix = sha256.Size + 8

func referenceEncodeActionCursor(q graphhistory.ActionRunsQuery, r *referenceActionRun) string {
	var token [referenceCursorPrefix + graphhistory.MaxNameBytes]byte
	key := referenceActionCursorKey(q)
	copy(token[:], key[:])
	binary.BigEndian.PutUint64(token[sha256.Size:referenceCursorPrefix], uint64(r.finished))
	n := copy(token[referenceCursorPrefix:], r.run.RunID)
	return base64.RawURLEncoding.EncodeToString(token[:referenceCursorPrefix+n])
}

func referenceDecodeActionCursor(q graphhistory.ActionRunsQuery) (int64, string, error) {
	token, err := base64.RawURLEncoding.Strict().DecodeString(q.Cursor)
	if err != nil || len(token) <= referenceCursorPrefix {
		return 0, "", graphhistory.ErrInvalid
	}
	key := referenceActionCursorKey(q)
	finished := int64(binary.BigEndian.Uint64(token[sha256.Size:referenceCursorPrefix]))
	id := string(token[referenceCursorPrefix:])
	if !bytes.Equal(token[:sha256.Size], key[:]) || finished <= 0 || !graphhistory.ValidLabelValue(id) {
		return 0, "", graphhistory.ErrInvalid
	}
	return finished, id, nil
}

func (r *reference) Expire(ctx context.Context, request graphhistory.ExpireRequest) (graphhistory.ExpireResult, error) {
	if err := ctx.Err(); err != nil {
		return graphhistory.ExpireResult{}, err
	}
	horizon, err := request.Horizon.Micros()
	if err != nil || request.MaxRows < 0 {
		return graphhistory.ExpireResult{}, graphhistory.ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return graphhistory.ExpireResult{}, graphhistory.ErrClosed
	}
	if horizon > r.now {
		return graphhistory.ExpireResult{}, graphhistory.ErrInvalid
	}
	if r.mutation == mutActionKeepsExpired {
		return graphhistory.ExpireResult{}, nil
	}
	a := &r.actions
	a.expired = max(horizon, a.expired)
	limit := request.MaxRows
	if limit == 0 {
		limit = graphhistory.DefaultExpireRows
	}
	removed, more := a.removeRuns(min(limit, graphhistory.MaxExpireRows), func(run *referenceActionRun) bool {
		return run.finished <= a.expired
	}, nil)
	return graphhistory.ExpireResult{HistoryStart: instant(a.expired), Removed: removed, More: more}, nil
}

func (r *reference) Clear(ctx context.Context, request graphhistory.ClearRequest) (graphhistory.ClearResult, error) {
	if err := ctx.Err(); err != nil {
		return graphhistory.ClearResult{}, err
	}
	if err := request.Validate(); err != nil {
		return graphhistory.ClearResult{}, err
	}
	before, _ := request.Before.Micros()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return graphhistory.ClearResult{}, graphhistory.ErrClosed
	}
	a := &r.actions
	if _, known := a.environments[request.Environment]; !known {
		return graphhistory.ClearResult{}, graphhistory.ErrNotFound
	}
	pass := a.clears[request.Environment]
	if request.Abandon {
		if pass.active != 0 && (before == 0 || before == pass.active) {
			stamp := pass.active
			pass.active = 0
			a.clears[request.Environment] = pass
			return graphhistory.ClearResult{Before: instant(stamp), Removed: 0, More: false}, nil
		}
		return graphhistory.ClearResult{}, nil
	}
	fence, completed, err := r.clearFenceLocked(request.Environment, pass, before)
	if err != nil {
		return graphhistory.ClearResult{}, err
	}
	if completed {
		return graphhistory.ClearResult{Before: instant(fence), Removed: 0, More: false}, nil
	}
	limit := request.MaxRows
	if limit == 0 {
		limit = graphhistory.DefaultClearRows
	}
	removed, more := a.removeRuns(min(limit, graphhistory.MaxClearRows), func(run *referenceActionRun) bool {
		return run.run.Environment == request.Environment && run.recorded < fence
	}, func(run *referenceActionRun) {
		pass.droppedThrough = max(pass.droppedThrough, fence-1, run.admitted)
	})
	if more {
		pass.active = fence
	} else {
		pass.active, pass.completed = 0, fence
		pass.droppedThrough = max(pass.droppedThrough, fence-1)
	}
	a.clears[request.Environment] = pass
	return graphhistory.ClearResult{Before: instant(fence), Removed: removed, More: more}, nil
}

func (r *reference) clearFenceLocked(environment graphhistory.Environment, pass referenceActionClear, before int64) (int64, bool, error) {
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
	case before != pass.active && r.mutation != mutActionClearAcceptsOldFence:
		for _, run := range r.actions.runs {
			if run.run.Environment == environment && run.recorded >= before {
				return 0, false, graphhistory.ErrInvalid
			}
		}
	}
	return before, false, nil
}

func (a *referenceActionHistory) removeRuns(limit int, selects func(*referenceActionRun) bool, onDelete func(*referenceActionRun)) (int, bool) {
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
