// Package healthsource says to page context what the checks found on one resource: what the findings section of its page
// shows, without the sentence and the evidence of any finding.
package healthsource

import (
	"cmp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/agentcontext"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/problemsource"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// quiet is the least time between two words that something changed. What follows computes its answers again at each
// word, which reads the coverage of a connection and the whole list.
const quiet = 100 * time.Millisecond

// The words of the host for an object that is not checked, beside those of the coverage.
const (
	whyGone          = "gone"
	whyNotYet        = "not-yet"
	whyCouldNotJudge = "could-not-judge"
)

// Host is what the source asks about connections. [resource.CheckHost] implements it.
type Host interface {
	Serves(pluginID, connection string) bool
	Coverage(pluginID, connection string) resource.CheckConnectionCoverage
	Subject(pluginID, connection, typ, addressKey, incarnation string) (string, resource.CheckPresence)
	Findings(pluginID, connection string, query checks.Query) checks.Snapshot
	Undecided(pluginID, connection, typ, subject string) int
}

// Registry is the list of problems. [problems.Registry] implements it.
type Registry interface {
	ForSubject(plugin, connection, addressKey string) []*problems.Record
	Snapshot() problems.Snapshot
	SnoozeOf(source problems.Source, key string) (time.Time, bool)
	Subscribe(changed func(revision uint64)) func()
}

// Published is what takes up into the list of problems what the checks of the connections say.
// [problemsource.Source] implements it, and follows the changes of the host.
type Published interface {
	// Follow calls rebuilt after each rebuild of the list, until the function it answers is called.
	Follow(rebuilt func()) func()
	// Behind says that a change waits for a rebuild.
	Behind(pluginID, connectionID string) bool
}

// Config is what the source stands on. Every member is required.
type Config struct {
	Host      Host
	Registry  Registry
	Published Published
	// Checks lists the loaded checks.
	Checks func() []checks.LoadedCheck
	// Causes reads the causes of a list, and answers what one record of it has for a cause. Without it [Source.Rows]
	// names none.
	Causes func(problems.Snapshot) func(*problems.Record) (Cause, bool)
}

// CausesOf is [Config.Causes] as a caller who sees what access allows reads them. An owner is no cause.
func CausesOf(access func() func(*problems.Record) bool) func(problems.Snapshot) func(*problems.Record) (Cause, bool) {
	return func(list problems.Snapshot) func(*problems.Record) (Cause, bool) {
		causes := problems.CausesOf(list, access())
		return func(record *problems.Record) (Cause, bool) {
			cause, found := causes.Because(record)
			if !found {
				return Cause{Name: "", Probable: false}, false
			}
			return Cause{Name: cmp.Or(cause.Head.TargetName, cause.Head.Title), Probable: cause.Weak}, true
		}
	}
}

// Cause is what a problem of a row is because of. A probable one is not sure.
type Cause struct {
	Name     string `json:"name"`
	Probable bool   `json:"probable"`
}

// Source is the [agentcontext.Health] of the host.
type Source struct{ config Config }

var _ agentcontext.Health = (*Source)(nil)

// New returns a source over the ports of config.
func New(config Config) *Source { return &Source{config: config} }

// Findings is what the checks say of one object. It reads the records that the findings section of the object's page
// reads, and serves them under the same rules: none of a connection that checks do not serve. Of a record it reads the
// state, the severity and the check's id, never its sentence; a check's name is the one of the loaded check.
//
// No open finding is said only of an object that was checked: one that was held and is gone, one of a type that no check
// looks at or that none could judge, and one that has not reached the checks, of which a check has not finished or the
// list has not caught up, each say so.
//
// A finding of another object under the same address, one that was there before the object that the page knows by
// incarnation, is not said, nor waited for.
func (s *Source) Findings(plugin, connection, typ, addressKey, incarnation string, named func(owner string) bool) agentcontext.Findings {
	coverage := s.config.Host.Coverage(plugin, connection)
	listed := func() []*problems.Record { return s.config.Registry.ForSubject(plugin, connection, addressKey) }
	return s.of(&coverage, plugin, connection, typ, addressKey, incarnation, listed, named, nil)
}

// Row names one object of a list by its address and, where the list knows it, its incarnation.
type Row struct {
	Key         string `json:"key"`
	Incarnation string `json:"incarnation"`
}

// RowFindings is what the checks say of one row of a list: its findings, the ones that are resolving among the open
// ones, when a snoozed one ends and what the open ones are because of.
type RowFindings struct {
	agentcontext.Findings

	// SnoozedUntil is zero where nothing is snoozed, or the snooze ends when the finding says something else.
	SnoozedUntil time.Time
	Causes       []Cause
}

// Rows is [Source.Findings] of many objects of one type, from one reading of the coverage of their connection, with why
// the type as a whole is not checked: empty where it is. A row that a check could not judge says so, and a finding that
// is resolving counts until it is gone.
func (s *Source) Rows(plugin, connection, typ string, rows []Row) (string, []RowFindings) {
	coverage := s.config.Host.Coverage(plugin, connection)
	why := string(coverage.Uncovered(typ))
	if why == "" && !s.config.Host.Serves(plugin, connection) {
		why = string(resource.CheckCoverageWaiting)
	}
	out := make([]RowFindings, len(rows))
	// The list is read once, and each row looks its records up.
	list := s.config.Registry.Snapshot()
	records := bySubject(list, plugin, connection)
	// The engine does not know which objects a check over its budget did not reach: any may be one.
	skipped := skippedChecks(&coverage, typ)
	read := &rowReading{source: s, list: list, causeOf: nil, loaded: nil}
	every := func(string) bool { return true }
	for i, row := range rows {
		one := &out[i]
		var resolving []*problems.Record
		listed := func() []*problems.Record { return records[row.Key] }
		one.Findings = s.of(&coverage, plugin, connection, typ, row.Key, row.Incarnation, listed, every, func(record *problems.Record) {
			switch record.State {
			case problems.StateResolving:
				resolving = append(resolving, record)
			case problems.StateSnoozed:
				if until, ok := s.config.Registry.SnoozeOf(record.Source, record.Key); ok {
					one.SnoozedUntil = until
				}
			case problems.StateOpen:
				read.cause(one, record)
			case problems.StateSuppressed:
				// Counted, and nothing more is said of it.
			}
		})
		for _, record := range resolving {
			read.resolving(one, record)
		}
		if one.Uncovered != "" {
			continue
		}
		if one.Open == 0 {
			one.CouldNotJudge = max(one.CouldNotJudge, skipped)
		}
		if subject, _ := s.config.Host.Subject(plugin, connection, typ, row.Key, row.Incarnation); subject != "" {
			one.CouldNotJudge = max(one.CouldNotJudge, s.config.Host.Undecided(plugin, connection, typ, subject))
		}
	}
	return why, out
}

// bySubject are the records of the resources of one connection, by their address keys, in the order of the list.
func bySubject(list problems.Snapshot, plugin, connection string) map[string][]*problems.Record {
	records := map[string][]*problems.Record{}
	for _, record := range list.Records {
		if of := &record.Subject; of.Kind == problems.SubjectResource && of.Plugin == plugin && of.Connection == connection {
			records[of.AddressKey] = append(records[of.AddressKey], record)
		}
	}
	return records
}

// skippedChecks counts the checks of a type that went over their budget and did not reach every object.
func skippedChecks(coverage *resource.CheckConnectionCoverage, typ string) int {
	count := 0
	for i := range coverage.Engine.Rows {
		if row := &coverage.Engine.Rows[i]; row.Type == typ && row.Skipped > 0 && coverage.Counts(row.Check, typ) {
			count++
		}
	}
	return count
}

// rowReading holds what one call of [Source.Rows] reads once for all its rows, when a row first needs it.
type rowReading struct {
	source  *Source
	list    problems.Snapshot
	causeOf func(*problems.Record) (Cause, bool)
	loaded  []checks.LoadedCheck
}

// cause names what an open problem of a row is because of.
func (r *rowReading) cause(one *RowFindings, record *problems.Record) {
	if r.source.config.Causes == nil {
		return
	}
	if r.causeOf == nil {
		r.causeOf = r.source.config.Causes(r.list)
	}
	if cause, ok := r.causeOf(record); ok && !slices.Contains(one.Causes, cause) {
		one.Causes = append(one.Causes, cause)
	}
}

// resolving counts a finding that is resolving with the open ones: it stands until it is gone.
func (r *rowReading) resolving(one *RowFindings, record *problems.Record) {
	one.Open++
	if record.Severity.Rank() > one.Worst.Rank() {
		one.Worst = record.Severity
	}
	if len(one.Listed) == agentcontext.MaxListedFindings {
		return
	}
	if r.loaded == nil {
		r.loaded = r.source.config.Checks()
	}
	id := record.Labels["check"]
	if at := slices.IndexFunc(r.loaded, func(c checks.LoadedCheck) bool { return c.Data.ID == id }); at >= 0 {
		title := r.loaded[at].Data.Title + " (resolving)"
		one.Listed = append(one.Listed, agentcontext.Finding{Check: id, Title: title, Severity: record.Severity})
	}
}

func (s *Source) of(
	coverage *resource.CheckConnectionCoverage, plugin, connection, typ, addressKey, incarnation string,
	listedRecords func() []*problems.Record, named func(owner string) bool, seen func(*problems.Record),
) agentcontext.Findings {
	var out agentcontext.Findings
	out.Uncovered = string(coverage.Uncovered(typ))
	subject, presence := s.config.Host.Subject(plugin, connection, typ, addressKey, incarnation)
	// The engine is asked before the list is read: a finding that the list takes up meanwhile is not missing from it.
	var live checks.Snapshot
	if subject != "" {
		var query checks.Query
		query.Subject = subject
		live = s.config.Host.Findings(plugin, connection, query)
	}
	records := listedRecords()
	// Asked after the records are read: what ended meanwhile is not said.
	if !s.config.Host.Serves(plugin, connection) {
		out.Uncovered = cmp.Or(out.Uncovered, string(resource.CheckCoverageWaiting))
		return out
	}
	if presence == resource.CheckObjectGone {
		out.Uncovered = whyGone
		return out
	}
	// The checks that have a finding on the object, of any state, judged it.
	judged, listed := map[string]bool{}, map[string]bool{}
	var loaded []checks.LoadedCheck
	for _, record := range records {
		if record.Source.Name != problemsource.Name || !strings.HasPrefix(record.Key, problemsource.FindingKey) ||
			ofAnother(record.Subject.Reference, incarnation) {
			continue
		}
		id := record.Labels["check"]
		judged[id], listed[record.Key] = true, true
		if seen != nil {
			seen(record)
		}
		if !count(&out, record) || len(out.Listed) == agentcontext.MaxListedFindings {
			continue
		}
		if loaded == nil {
			loaded = s.config.Checks()
		}
		// A check that is not loaded has no known owner, and is not named.
		i := slices.IndexFunc(loaded, func(one checks.LoadedCheck) bool { return one.Data.ID == id })
		if i >= 0 && named(loaded[i].Owner) {
			out.Listed = append(out.Listed, agentcontext.Finding{Check: id, Title: loaded[i].Data.Title, Severity: record.Severity})
		}
	}
	if out.Uncovered == "" {
		behind := presence == resource.CheckObjectUnseen || unlisted(live, listed, incarnation)
		verdict(&out, coverage, typ, func(check string) bool { return judged[check] }, behind)
	}
	return out
}

// ofAnother says that a finding of reference is known to be of another object than the one of incarnation.
func ofAnother(reference *resourcev2.ResourceReference, incarnation string) bool {
	return incarnation != "" && reference != nil && reference.Incarnation != nil && *reference.Incarnation != "" &&
		*reference.Incarnation != incarnation
}

// unlisted says that the list, which is rebuilt once in a while, lacks a finding that the engine has of the object.
func unlisted(live checks.Snapshot, listed map[string]bool, incarnation string) bool {
	for f := range live.All() {
		if !listed[problemsource.FindingKey+f.ID] && !ofAnother(&f.Reference, incarnation) {
			return true
		}
	}
	return false
}

// verdict says of an object of a covered type how far its checks got, and why it is not checked where that is not far
// enough for no finding to say anything.
func verdict(out *agentcontext.Findings, coverage *resource.CheckConnectionCoverage, typ string, judged func(string) bool, behind bool) {
	out.Checks = coverage.Checks(typ)
	if behind || coverage.Pending(typ, judged) {
		out.Uncovered = whyNotYet
		return
	}
	out.CouldNotJudge = coverage.Unjudged(typ, judged)
	if out.CouldNotJudge >= out.Checks {
		out.Uncovered = whyCouldNotJudge
	}
}

// count counts one finding under where it stands, and says whether it is open and confirmed, which alone is listed.
func count(out *agentcontext.Findings, record *problems.Record) bool {
	switch {
	case record.State == problems.StateSuppressed:
		out.Suppressed++
	case record.State == problems.StateSnoozed:
		out.Snoozed++
	case record.State == problems.StateResolving:
		out.Resolving++
	case record.Stale || record.Unknown:
		out.Stale++
	default:
		out.Open++
		if record.Severity.Rank() > out.Worst.Rank() {
			out.Worst = record.Severity
		}
		return true
	}
	return false
}

// Follow tells changed of every change of the list of problems, and of every change of what the checks of a connection
// hold, which can change what is covered without changing the list. changed is not called after the function that Follow
// answers has returned.
//
// A change of the checks is told when the list has taken it up, after the rebuild: a moment earlier, an object with a new
// finding would read as not checked, and then as with the finding. The rebuilds are apart by themselves. A burst of other
// changes of the list is told once, at most once in each [quiet], and not while a rebuild is waited for, which tells.
func (s *Source) Follow(changed func()) func() {
	var (
		mu     sync.Mutex
		timer  *time.Timer
		closed bool
	)
	tell := func() {
		mu.Lock()
		defer mu.Unlock()
		timer = nil
		// changed does not block ([agentcontext.Health]), so that it is called under the lock that stop takes.
		if !closed && !s.config.Published.Behind("", "") {
			changed()
		}
	}
	rebuilt := func() {
		mu.Lock()
		defer mu.Unlock()
		if !closed {
			changed()
		}
	}
	gather := func() {
		mu.Lock()
		defer mu.Unlock()
		if !closed && timer == nil {
			timer = time.AfterFunc(quiet, tell)
		}
	}
	list := s.config.Registry.Subscribe(func(uint64) { gather() })
	published := s.config.Published.Follow(rebuilt)
	return func() {
		list()
		published()
		mu.Lock()
		defer mu.Unlock()
		closed = true
		if timer != nil {
			timer.Stop()
		}
	}
}
