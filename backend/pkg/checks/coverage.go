package checks

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/check"
)

// rowKey names one row of coverage: a type of a connection and a check that targets it.
type rowKey struct {
	typ     string
	checkID string
}

// unknownCounts counts unknown evaluations by their reason.
type unknownCounts struct {
	missing, forbidden, overBudget, unavailable, invalid uint64
}

// add counts one unknown evaluation. A reason that is not one of the five is counted as invalid: an unknown evaluation
// is never dropped from the count.
func (u *unknownCounts) add(reason check.Reason) {
	switch reason {
	case check.ReasonMissing:
		u.missing++
	case check.ReasonForbidden:
		u.forbidden++
	case check.ReasonOverBudget:
		u.overBudget++
	case check.ReasonUnavailable:
		u.unavailable++
	case check.ReasonInvalid:
		u.invalid++
	default:
		u.invalid++
	}
}

func (u unknownCounts) total() uint64 {
	return u.missing + u.forbidden + u.overBudget + u.unavailable + u.invalid
}

// byReason returns the counts that are not zero, or nil if there is none.
func (u unknownCounts) byReason() map[check.Reason]uint64 {
	if u.total() == 0 {
		return nil
	}
	counts := make(map[check.Reason]uint64)
	set := func(reason check.Reason, n uint64) {
		if n > 0 {
			counts[reason] = n
		}
	}
	set(check.ReasonMissing, u.missing)
	set(check.ReasonForbidden, u.forbidden)
	set(check.ReasonOverBudget, u.overBudget)
	set(check.ReasonUnavailable, u.unavailable)
	set(check.ReasonInvalid, u.invalid)
	return counts
}

// coverageRow holds the counts of one row since its pass began. It knows its own type and check, so that a run of
// verdicts for one row finds it without a lookup.
type coverageRow struct {
	typ, checkID                            string
	fired, cleared, skipped, evidenceErrors uint64
	unknown                                 unknownCounts
	refused                                 []string
	// first says no pass of the check over the type has ended.
	first bool
}

func newCoverageRow(typ, checkID string) *coverageRow {
	row := new(coverageRow)
	row.typ = typ
	row.checkID = checkID
	return row
}

// CoverageRow is what the engine did for one type of a connection and one check that targets it, since the latest pass
// of that type and check began: the evaluations it made and how each ended, and the subjects it did not reach. The
// changes that follow a pass add to the counts until the next pass starts them again, so a row says what was done and
// how it ended, not how many subjects are in each state now.
type CoverageRow struct {
	// Type is the type of the subjects.
	Type string
	// Check is the id of the check.
	Check string
	// Evaluated counts the evaluations. It is Fired, Cleared and every Unknown together.
	Evaluated uint64
	// Fired counts the evaluations that fired.
	Fired uint64
	// Cleared counts the evaluations that cleared.
	Cleared uint64
	// Unknown counts the evaluations that could not decide, for each reason that was given. A reason with none is absent.
	Unknown map[check.Reason]uint64
	// Skipped counts the subjects a pass did not reach because the check was over its budget.
	Skipped uint64
	// EvidenceErrors counts the evidence expressions that failed on a finding that fired.
	EvidenceErrors uint64
	// Quarantined says the check does not run on the connection.
	Quarantined bool
	// First says no pass of the check over the type has ended.
	First bool
	// Refused says why the check judges no object of the type: each fact it reads that the type does not declare. It is
	// empty for a check that runs.
	Refused []string
}

// Coverage says what the engine covered for one connection and what it could not: the Problems panel, the settings page
// of the checks and the tools of an agent show it.
type Coverage struct {
	// Connection is the connection.
	Connection string
	// Passes counts the passes that completed on the connection.
	Passes uint64
	// Stale says a population of the connection was relisted and has not had its next full pass: what its findings say
	// is not confirmed yet.
	Stale bool
	// Rows are the rows ordered by type and then check.
	Rows []CoverageRow
	// Quarantines are the checks that do not run on the connection, ordered by check id.
	Quarantines []Quarantine
}

// BeginPass starts the counts of a type and a check again. A pass is one scan of one type on one connection for one
// check: the first scan, a relist, a change of the check or of its settings. The quarantine of the check stays.
func (s *Store) BeginPass(connection, typ, checkID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.partition(connection)
	key := rowKey{typ: typ, checkID: checkID}
	row := newCoverageRow(typ, checkID)
	row.first = p.rows[key] == nil || p.rows[key].first
	p.rows[key] = row
}

// PassDone counts one pass completed on a connection, over the objects of a type, which ends the first pass of the
// checks that it covered from its start. A check that was switched on while it ran is not among them: it has not judged
// what the pass did before that.
func (s *Store) PassDone(connection, typ string, checkIDs ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.partition(connection)
	p.passes++
	ended := false
	for _, checkID := range checkIDs {
		if row := p.rows[rowKey{typ: typ, checkID: checkID}]; row != nil {
			ended, row.first = ended || row.first, false
		}
	}
	if ended {
		s.enqueue(p.connection, FirstPass{Connection: p.connection, Type: typ})
	}
}

// Refuse records the checks that do not judge the objects of a type, by their ids, each with why: the facts it reads
// that the type does not declare. A refused check confirms nothing, so the live findings it has on the type are marked
// stale. That counts no evaluation, since none was made.
func (s *Store) Refuse(connection, typ string, refused map[string][]check.Issue) {
	now := s.clock.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.partition(connection)
	for checkID, issues := range refused {
		p.row(typ, checkID).refuse(issues)
	}
	p.each(func(f *Finding) {
		if _, ok := refused[f.Check]; ok && f.Type == typ {
			s.markStale(p, f, Cause(check.ReasonInvalid), detailRefused, now)
		}
	})
}

func (row *coverageRow) refuse(issues []check.Issue) {
	if row.refused != nil {
		return
	}
	// One reason for each fact, whichever of the check's expressions read it: the first is the one that is named.
	said := make(map[string]struct{}, len(issues))
	for _, issue := range issues {
		if _, ok := said[issue.Message]; ok {
			continue
		}
		said[issue.Message] = struct{}{}
		reason := issue.Message
		// The count of what the evaluator left out is of no field.
		if issue.Field != "" {
			reason = issue.Field + ": " + reason
		}
		row.refused = append(row.refused, reason)
	}
}

// Skipped counts subjects of a type that a pass of a check did not reach because the check went over its budget.
func (s *Store) Skipped(connection, typ, checkID string, n uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.partition(connection).row(typ, checkID).skipped += n
}

// Relist is told when the source of a type of a connection relists. The live findings of the type are marked stale,
// and the connection is stale until Settle: the findings are neither confirmed nor resolved until the next full pass,
// and a part of a list resolves nothing.
func (s *Store) Relist(connection, typ string) {
	now := s.clock.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.partition(connection)
	p.relisting[typ] = struct{}{}
	p.each(func(f *Finding) {
		// A finding of a check that the type refuses is stale for that reason, which a relist does not change.
		if f.Type == typ && f.State.Live() && (!f.IsStale() || f.Stale.Detail != detailRefused) {
			s.markStale(p, f, CauseRelist, "", now)
		}
	})
}

// Unlisted is told when a type of a connection was listed only in part: the live findings on the subjects that listed
// does not name are not confirmed. One that is stale already keeps the reason it has.
func (s *Store) Unlisted(connection, typ string, listed func(key string) bool) {
	now := s.clock.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.partition(connection)
	p.each(func(f *Finding) {
		if f.Type == typ && f.State.Live() && !f.IsStale() && !listed(f.Key) {
			s.markStale(p, f, CauseRelist, "", now)
		}
	})
}

// Settle is told when the full pass that follows a relist of a type has ended. What the pass reached is confirmed or
// resolved. What it did not reach stays stale.
func (s *Store) Settle(connection, typ string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.parts[connection]; p != nil {
		delete(p.relisting, typ)
	}
}

// Coverage returns the coverage of a connection.
func (s *Store) Coverage(connection string) Coverage {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := Coverage{Connection: connection, Passes: 0, Stale: false, Rows: nil, Quarantines: nil}
	p := s.parts[connection]
	if p == nil {
		return out
	}
	out.Passes = p.passes
	out.Stale = len(p.relisting) > 0
	keys := slices.SortedFunc(maps.Keys(p.rows), func(a, b rowKey) int {
		return cmp.Or(strings.Compare(a.typ, b.typ), strings.Compare(a.checkID, b.checkID))
	})
	out.Rows = make([]CoverageRow, 0, len(keys))
	for _, key := range keys {
		row := p.rows[key]
		_, quarantined := p.quarantined[key.checkID]
		out.Rows = append(out.Rows, CoverageRow{
			Type:           key.typ,
			Check:          key.checkID,
			Evaluated:      row.fired + row.cleared + row.unknown.total(),
			Fired:          row.fired,
			Cleared:        row.cleared,
			Unknown:        row.unknown.byReason(),
			Skipped:        row.skipped,
			EvidenceErrors: row.evidenceErrors,
			Quarantined:    quarantined,
			First:          row.first,
			Refused:        slices.Clone(row.refused),
		})
	}
	for _, checkID := range slices.Sorted(maps.Keys(p.quarantined)) {
		out.Quarantines = append(out.Quarantines, p.quarantined[checkID])
	}
	return out
}

// quarantinedDetail is the detail of the stale mark that a quarantine puts on a finding. Like the details of the
// evaluator, it names nothing of any subject.
const quarantinedDetail = "the check is quarantined"

// Quarantine stops a check on a connection: its live findings are marked stale (over-budget), and the sink and the
// coverage say so. It is told once while the quarantine lasts. Whether a check is over a budget is the engine's to
// say. Release, or Withdraw, ends the quarantine.
func (s *Store) Quarantine(connection, checkID string, cause QuarantineCause) {
	now := s.clock.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.partition(connection)
	if _, held := p.quarantined[checkID]; held {
		return
	}
	quarantine := Quarantine{Connection: p.connection, Check: checkID, Cause: cause, At: now}
	p.quarantined[checkID] = quarantine
	s.enqueue(p.connection, quarantine)
	p.each(func(f *Finding) {
		if f.Check == checkID && f.State.Live() {
			s.markStale(p, f, Cause(check.ReasonOverBudget), quarantinedDetail, now)
		}
	})
}

// Release ends the quarantine of a check on a connection. The findings stay stale until the check runs again and fires
// on them, which confirms each one, or clears, which resolves it.
func (s *Store) Release(connection, checkID string) {
	now := s.clock.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.parts[connection]; p != nil {
		s.release(p, checkID, now)
	}
}

// release ends a quarantine, if the check has one, and tells the sink. The lock is held.
func (s *Store) release(p *partition, checkID string, now time.Time) {
	if _, held := p.quarantined[checkID]; !held {
		return
	}
	delete(p.quarantined, checkID)
	s.enqueue(p.connection, Release{Connection: p.connection, Check: checkID, At: now})
}

// Quarantined reports whether a check is quarantined on a connection.
func (s *Store) Quarantined(connection, checkID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.parts[connection]; p != nil {
		_, held := p.quarantined[checkID]
		return held
	}
	return false
}
