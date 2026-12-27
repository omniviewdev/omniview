// Package problemsource says to the list of problems what the checks of each connection found and what they could not
// see. It is told that a connection changed, and rebuilds what it says of it, at most once in a while.
//
// A finding that was cleared cools down in the list. Everything else that stops being said leaves at once: it was
// withdrawn, its subject is gone, or its connection is not checked any more.
package problemsource

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// Name is the source's name in the list.
const Name = "checks"

// FindingKey begins the key of a record that is a finding, as against one that says what was not checked.
const FindingKey = "f:"

// quiet is the least time between two rebuilds.
const quiet = 100 * time.Millisecond

// Host is what the source asks about connections. [resource.CheckHost] implements it.
type Host interface {
	Connected(pluginID, connection string) bool
	Findings(pluginID, connection string, query checks.Query) checks.Snapshot
	Coverage(pluginID, connection string) resource.CheckConnectionCoverage
	TypeNames(pluginID, connection, typ string) [3]string
	// TypeNamed is the one type of a connected connection that has a display name, or "".
	TypeNamed(pluginID, connection, name string) string
	// Suggestible are the actions of a connection's plugin that a check of borrower may suggest on a type of it.
	Suggestible(pluginID, connection, borrower, typ string) []string
}

// Registry is the list the source publishes into.
type Registry interface {
	Publish(source problems.Source, records []problems.Record, gone []string)
	Keys(source problems.Source) []string
	Proofs(source problems.Source, proofs map[string]problems.Proof)
	Answered(source problems.Source, gone func(typ, check string) bool)
	Link(source problems.Source, links []problems.Link, unread map[string]int)
}

// Config is what the source stands on. Every member is required.
type Config struct {
	Host     Host
	Registry Registry
	// Checks lists the loaded checks.
	Checks func() []checks.LoadedCheck
	// Damaged says the check settings of a connection cannot be read.
	Damaged func(pluginID, connection string) bool
	// Background says a person lets checks run in the background.
	Background func() bool
	// Holding says which new findings of a connection, of those that are live, to list a little later, because their
	// causes are being read. It may be nil, and so may what it answers.
	Holding func(pluginID, connection string, live checks.Snapshot) func(*checks.Finding) bool
}

type connection struct{ plugin, id string }

// held is what was last said of one key. finding is nil for what is not a finding, and cause the thing its evidence names.
type held struct {
	finding *checks.Finding
	record  problems.Record
	cause   cause
}

// Source publishes what the checks say.
type Source struct {
	config Config

	mu     sync.Mutex
	dirty  map[connection]bool
	timer  *time.Timer
	closed bool
	// rebuilding are the connections of the rebuild that runs, nil while none does, and followers are told when it has ended.
	rebuilding map[connection]bool
	// linked says of which connections something was linked. flushing is held.
	linked map[connection]bool
	// withheld are the connections whose last rebuild left a finding out for a while.
	withheld  map[connection]bool
	followers []*func()

	// flushing is held by the one rebuild that runs, and guards said.
	flushing sync.Mutex
	said     map[connection]map[string]held
	// unread are, by the key of its record, the findings that were cleared by nothing the list takes as read.
	unread map[connection]map[string]string
}

// New returns a source over the ports of config. It says nothing until it is told of a change.
func New(config Config) *Source {
	return &Source{ //nolint:exhaustruct // The zero values are those of nothing said.
		config: config, dirty: map[connection]bool{}, said: map[connection]map[string]held{},
		unread: map[connection]map[string]string{},
	}
}

// Changed says that what the checks say of a connection may be another: with no connection, only what is of no
// connection. It returns at once and does not ask the host.
func (s *Source) Changed(pluginID, connectionID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	if connectionID != "" {
		s.dirty[connection{plugin: pluginID, id: connectionID}] = true
	}
	// What is of no connection, whether background checks run, is looked at with every change.
	s.dirty[connection{plugin: "", id: ""}] = true
	if s.timer == nil {
		s.timer = time.AfterFunc(quiet, s.flush)
	}
}

// Follow calls rebuilt after each rebuild, until the function it answers is called: the list then holds what a change
// that was told before the rebuild began is about. rebuilt must not block.
func (s *Source) Follow(rebuilt func()) func() {
	added := &rebuilt
	s.mu.Lock()
	defer s.mu.Unlock()
	s.followers = append(s.followers, added)
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.followers = slices.DeleteFunc(s.followers, func(one *func()) bool { return one == added })
	}
}

// Behind says that a change of a connection waits for a rebuild, that one runs, or that the last one held a finding
// back: the list may lack what the checks say of it now. With no connection it is a change of any.
func (s *Source) Behind(pluginID, connectionID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if connectionID == "" {
		return s.timer != nil || s.rebuilding != nil || len(s.withheld) > 0
	}
	of := connection{plugin: pluginID, id: connectionID}
	return s.dirty[of] || s.rebuilding[of] || s.withheld[of]
}

func (s *Source) withhold(of connection, held bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !held {
		delete(s.withheld, of)
		return
	}
	if s.withheld == nil {
		s.withheld = map[connection]bool{}
	}
	s.withheld[of] = true
}

// Close stops the rebuilds. It waits for one that runs.
func (s *Source) Close() {
	s.mu.Lock()
	s.closed = true
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	s.mu.Unlock()
	s.flushing.Lock()
	defer s.flushing.Unlock()
}

func (s *Source) flush() {
	s.flushing.Lock()
	defer s.flushing.Unlock()
	s.mu.Lock()
	dirty := s.dirty
	s.dirty, s.timer = map[connection]bool{}, nil
	closed := s.closed
	if closed {
		s.mu.Unlock()
		return
	}
	// Read by Behind from here, and written by nothing.
	s.rebuilding = dirty
	s.mu.Unlock()
	var loaded map[string]checks.LoadedCheck
	// An id begins with its plugin's, which is not the connection's for a check of a plugin it lends to.
	check := func(id string) checks.LoadedCheck {
		if loaded == nil {
			loaded = map[string]checks.LoadedCheck{}
			for _, one := range s.config.Checks() {
				loaded[one.Data.ID] = one
			}
		}
		return loaded[id]
	}
	for of := range dirty {
		s.rebuild(of, check)
	}
	s.mu.Lock()
	s.rebuilding = nil
	followers := slices.Clone(s.followers)
	s.mu.Unlock()
	for _, rebuilt := range followers {
		(*rebuilt)()
	}
}

// rebuild publishes all that is said of one connection. flushing is held.
func (s *Source) rebuild(of connection, check func(id string) checks.LoadedCheck) {
	s.withhold(of, false)
	before := s.said[of]
	next := map[string]held{}
	// kept says the findings of the connection are still looked at, so that one that is cleared may cool down.
	kept := false
	var knows func(typ, check string) bool
	switch {
	case of.id == "":
		if !s.config.Background() {
			say(next, "background", uncertain("Background checks are off: nothing is checked.", "background-off"))
		}
	case s.config.Host.Connected(of.plugin, of.id):
		kept, knows = s.connectionRows(of, before, next, check)
	}

	records := make([]problems.Record, 0, len(next))
	for _, one := range next {
		records = append(records, one.record)
	}
	slices.SortFunc(records, func(a, b problems.Record) int { return strings.Compare(a.Key, b.Key) })
	source := problems.Source{Name: Name, Plugin: of.plugin, Connection: of.id, Window: ""}
	// The resolved findings are read once for a rebuild, and only where one is asked for.
	resolved := s.resolvedOf(of)
	gone, cleared := s.leaving(of, source, before, next, kept, resolved)
	if len(next) == 0 {
		delete(s.said, of)
	} else {
		s.said[of] = next
	}
	if len(records) != 0 || len(before) != 0 || len(gone) != 0 {
		s.config.Registry.Publish(source, records, gone)
	}
	// After what was published: it is what that knows.
	s.config.Registry.Answered(source, knows)
	s.prove(of, source, next, kept, cleared, resolved)
	// The links are of the findings: with each what it was, they are what they were.
	if !maps.EqualFunc(before, next, func(a, b held) bool { return a.finding == b.finding }) {
		s.link(of, source, next)
	}
}

// prove tells the list what the clears stand on: those of now, and those before that nothing was read for.
func (s *Source) prove(
	of connection, source problems.Source, next map[string]held, kept bool, cleared map[string]*checks.Finding,
	resolved func(id string) *checks.Finding,
) {
	for key, id := range s.unread[of] {
		if _, back := next[key]; back || !kept {
			delete(s.unread[of], key)
		} else if f := resolved(id); f == nil {
			delete(s.unread[of], key)
		} else {
			cleared[key] = f
		}
	}
	proofs := make(map[string]problems.Proof, len(cleared))
	for key, f := range cleared {
		proofs[key] = problems.Proof{Fresh: f.Reread, ClearReadAt: f.ClearReadAt(), ReadAt: f.ReadAt(), Never: !f.Versioned()}
		// One that may yet be read anew, or later than it was, is asked about again.
		if !f.Versioned() {
			delete(s.unread[of], key)
			continue
		}
		if s.unread[of] == nil {
			s.unread[of] = map[string]string{}
		}
		s.unread[of][key] = f.ID
	}
	if len(proofs) != 0 {
		s.config.Registry.Proofs(source, proofs)
	}
	if len(s.unread[of]) == 0 {
		delete(s.unread, of)
	}
}

// leaving are the keys that leave the list at once, and the findings that were cleared, by the key of their record.
func (s *Source) leaving(
	of connection, source problems.Source, before, next map[string]held, kept bool, resolved func(id string) *checks.Finding,
) ([]string, map[string]*checks.Finding) {
	var gone []string
	cleared := map[string]*checks.Finding{}
	for key, was := range before {
		if _, still := next[key]; still {
			continue
		}
		if kept && was.finding != nil {
			if f := resolved(was.finding.ID); f != nil {
				cleared[key] = f
				continue
			}
		}
		gone = append(gone, key)
	}
	// Of a connection that is not checked nothing is left, what cools down among it: the keys that were said before and
	// no longer are have just been taken.
	if !kept && of.id != "" {
		for _, key := range s.config.Registry.Keys(source) {
			_, was := before[key]
			if _, still := next[key]; !still && !was {
				gone = append(gone, key)
			}
		}
	}
	return gone, cleared
}

// resolvedOf answers a finding of a connection that is live no longer because it was cleared, as against withdrawn or
// its subject gone, or nil. The first that is asked for reads them all.
func (s *Source) resolvedOf(of connection) func(id string) *checks.Finding {
	var cleared map[string]*checks.Finding
	return func(id string) *checks.Finding {
		if cleared == nil {
			var query checks.Query
			query.State = checks.StateResolved
			cleared = map[string]*checks.Finding{}
			for f := range s.config.Host.Findings(of.plugin, of.id, query).All() {
				if steps := f.Transitions; len(steps) != 0 && steps[len(steps)-1].Kind == checks.TransitionCleared {
					cleared[f.ID] = f
				}
			}
		}
		return cleared[id]
	}
}

// userChecks owns the checks that a person wrote, which run on any connection without a loan.
const userChecks = "user"

// partly are the reasons of a type that was not read, or not all of it.
var partly = []resource.CheckCoverageReason{ //nolint:gochecknoglobals // Read alone.
	resource.CheckCoverageWaiting, resource.CheckCoverageDenied, resource.CheckCoverageUnavailable,
	resource.CheckCoverageOverLimit, resource.CheckCoverageIncomplete, resource.CheckCoverageNotLent,
	resource.CheckCoverageNotFollowed,
}

// knows says what the publication of a connection knows of a cause that it does not hold, as [problems.Registry.Answered]
// takes it, or nil where the checks of the connection are not there to be read: nothing of it was listed, or no check has
// begun. A type that is listed anew says so itself until it is judged again. waiting are the types of the findings that
// are held back, and before the checks that were loaded before the coverage was read.
//
// A cause is gone where its check is loaded, for a plugin that stops or crashes takes its checks first, its type was read
// in full, and the check is off or has ended its first pass over the type. A check of a plugin that the connection lends
// to is to count for the type too: once the grant is taken it judges nothing, which says nothing of what it found. A
// connection that checks are turned off for has no findings.
func (s *Source) knows(of connection, before []checks.LoadedCheck, coverage resource.CheckConnectionCoverage, waiting []string) func(typ, check string) bool {
	if coverage.Unread != "" || len(coverage.Reads) != 0 && len(coverage.Engine.Rows) == 0 {
		return nil
	}
	loaded, own := s.loadedSince(of.plugin, before)
	types, judged := judgedOf(&coverage, waiting)
	return func(typ, check string) bool {
		owner, known := loaded[check]
		if check == "" && !own || check != "" && !known {
			return false
		}
		if lent := check != "" && owner != of.plugin && owner != userChecks; lent && !coverage.Counts(check, typ) {
			return false
		}
		if typ == "" {
			return len(types) == 0
		}
		// A check that is on has judged the type once it has its row there.
		on := slices.ContainsFunc(coverage.Readers(typ), func(one checks.Target) bool { return one.Check.ID == check })
		return !slices.Contains(types, typ) && (!on || judged[[2]string{typ, check}])
	}
}

// loadedSince are the plugins of the checks that are loaded now and were loaded before, by their ids, and whether one is of
// plugin. One that loaded or left while a connection was read may be among neither what is on nor what was found.
func (s *Source) loadedSince(plugin string, before []checks.LoadedCheck) (map[string]string, bool) {
	was := make(map[string]bool, len(before))
	for _, one := range before {
		was[one.Data.ID] = true
	}
	loaded, own := map[string]string{}, false
	for _, one := range s.config.Checks() {
		if was[one.Data.ID] {
			loaded[one.Data.ID], own = one.Owner, own || one.Owner == plugin
		}
	}
	return loaded, own
}

// judgedOf are the types of a connection that are not read in full, those of waiting among them, and the types and
// checks that have been judged.
func judgedOf(coverage *resource.CheckConnectionCoverage, waiting []string) ([]string, map[[2]string]bool) {
	types, judged := waiting, map[[2]string]bool{}
	for _, one := range coverage.Types {
		if slices.Contains(partly, one.Reason) {
			types = append(types, one.Type)
		}
	}
	for _, row := range coverage.Engine.Rows {
		if row.First && !row.Quarantined && len(row.Refused) == 0 {
			types = append(types, row.Type)
			continue
		}
		judged[[2]string{row.Type, row.Check}] = true
	}
	return types, judged
}

// connectionRows puts what is said of a connected connection, and says whether it is checked and what is known of what it
// does not say.
func (s *Source) connectionRows(of connection, before, next map[string]held, check func(id string) checks.LoadedCheck) (bool, func(typ, check string) bool) {
	unsure := func(key, title, reason string) {
		record := uncertain(title, reason)
		record.Subject = problems.Subject{ //nolint:exhaustruct // Of the connection.
			Kind: problems.SubjectConnection, Plugin: of.plugin, Connection: of.id,
		}
		record.SourceName, record.ConnectionName = of.plugin, of.id
		say(next, key, record)
	}
	if s.config.Damaged(of.plugin, of.id) {
		unsure("settings", "Not checked: the check settings of the connection cannot be read.", "settings-unreadable")
	}
	loaded := s.config.Checks()
	coverage := s.config.Host.Coverage(of.plugin, of.id)
	if coverage.Off {
		if s.config.Damaged(of.plugin, of.id) {
			return false, nil
		}
		return false, s.knows(of, loaded, coverage, nil)
	}
	var query checks.Query
	live := s.config.Host.Findings(of.plugin, of.id, query)
	var holds func(*checks.Finding) bool
	if s.config.Holding != nil {
		holds = s.config.Holding(of.plugin, of.id, live)
	}
	// The types of those that wait for their cause: they are there and not listed.
	var waiting []string
	for f := range live.All() {
		key := FindingKey + f.ID
		// A finding that is the same is not made into a record again.
		was, listed := before[key]
		if listed && was.finding == f {
			next[key] = was
			continue
		}
		// A new one whose cause is being read is listed once, under it.
		if !listed && holds != nil && holds(f) {
			s.withhold(of, true)
			waiting = append(waiting, f.Type)
			continue
		}
		next[key] = held{finding: f, record: s.finding(of, f, check(f.Check)), cause: causeOf(f)}
	}
	s.gaps(of, coverage, unsure, check, next)
	// Asked again: a connection that stopped since its coverage was read has no findings to read.
	if s.config.Damaged(of.plugin, of.id) || !s.config.Host.Connected(of.plugin, of.id) {
		return true, nil
	}
	return true, s.knows(of, loaded, coverage, waiting)
}

// gaps says what of a checked connection was not checked, and why.
func (s *Source) gaps(
	of connection, coverage resource.CheckConnectionCoverage, unsure func(key, title, reason string),
	check func(id string) checks.LoadedCheck, next map[string]held,
) {
	if coverage.Unread != "" {
		unsure("unread", "Not checked: what the connection holds is not read ("+string(coverage.Unread)+").", string(coverage.Unread))
	}
	types := map[resource.CheckCoverageReason][]string{} //nolint:exhaustive // Holds the reasons that there are.
	for _, one := range coverage.Types {
		types[one.Reason] = append(types[one.Reason], one.Type)
	}
	for reason, ids := range types {
		key := "types:" + string(reason)
		title, held, notes, quotes := s.notChecked(of, &coverage, reason, ids, check)
		unsure(key, title, string(reason))
		one := next[key]
		one.record.Quotes = quotes
		// What only note checks would have said is a note itself, and stands with the notes.
		one.record.Unknown = !notes
		// A snooze holds while the same is not checked, however its types and checks come to be called.
		one.record.Tie = &problems.Tie{Timed: held, Open: held, Shown: held}
		next[key] = one
	}
	stopped := map[string]bool{}
	for _, one := range coverage.Engine.Quarantines {
		stopped[one.Check] = true
		unsure("quarantine:"+one.Check, "A check was stopped: it took too much.", "quarantined")
	}
	undecided := map[string]bool{}
	for i := range coverage.Engine.Rows {
		row := &coverage.Engine.Rows[i]
		if (len(row.Unknown) != 0 || len(row.Refused) != 0) && !stopped[row.Check] {
			undecided[row.Check] = true
		}
	}
	for id := range undecided {
		unsure("unknown:"+id, "A check could not decide for some objects.", "undecided")
	}
	// What a row is about is read under its check.
	for key, one := range next {
		if _, id, ok := strings.Cut(key, ":"); ok && one.finding == nil && (stopped[id] || undecided[id]) {
			one.record.Label, one.record.Labels = clean(cmp.Or(check(id).Data.Title, id)), map[string]string{"check": id}
			next[key] = one
		}
	}
}

// reasonWords says why types are not checked: for the two reasons of a loan in the words that the window says it in
// (ui-next/plugins/host/checks/words.ts), and else by the code of the reason.
func reasonWords(reason resource.CheckCoverageReason) string {
	switch reason { //nolint:exhaustive // Every other reason is its code.
	case resource.CheckCoverageNotLent:
		return "not shared with the plugin of the check"
	case resource.CheckCoverageNotFollowed:
		return "nothing else reads what the check needs"
	default:
		return string(reason)
	}
}

// The bounds of what a record names of what was not checked: how many names of types and of checks, how many bytes of
// each list, so that the sentence of a record holds both, and how long one name is. A row draws the start of the
// sentence, and holds the whole of it where a reader opens it. The names of the security checks may take more than a
// list does: all that the sentence of a record holds, which the list bounds to titleBytes, the types giving way.
const (
	maxNamed     = 100
	maxListBytes = 320
	maxNameRunes = 48
	titleBytes   = 768
	// The room of the words around the lists, and of how many more there are.
	aroundBytes = 120
	// Of that, what follows the names of the checks.
	suffixBytes = 60
)

// notChecked words the types of a connection that are not read for one reason, with the checks that read them, the
// ones of security first. held is what stays the same while the same is not checked, and notes says that checks are
// known to read them and that each one is of notes.
func (s *Source) notChecked(
	of connection, coverage *resource.CheckConnectionCoverage, reason resource.CheckCoverageReason, types []string,
	loaded func(id string) checks.LoadedCheck,
) (string, string, bool, string) {
	read := map[string]severity.Severity{}
	notes := true
	for _, typ := range types {
		readers := coverage.Readers(typ)
		// What nobody is known to read is not said to matter to notes alone.
		notes = notes && len(readers) != 0
		for i := range readers {
			id := readers[i].Check.ID
			step := cmp.Or(readers[i].Severity, loaded(id).Data.Severity)
			notes = notes && step == severity.Info
			read[id] = step
		}
	}
	ids := slices.Sorted(maps.Keys(read))
	// Security first, by what a check declares of itself, and then what is counted.
	security := func(id string) int {
		if loaded(id).Data.Category == check.CategorySecurity {
			return 0
		}
		return 1
	}
	first := slices.Clone(ids)
	slices.SortStableFunc(first, func(a, b string) int {
		return cmp.Or(cmp.Compare(security(a), security(b)), cmp.Compare(read[b].Rank(), read[a].Rank()))
	})
	var titles []string
	// The first secure titles are of security, and securityBytes is the room that they take together.
	secure, securityBytes := 0, 0
	seen := map[string]bool{}
	for _, id := range first {
		if one := cut(clean(cmp.Or(loaded(id).Data.Title, id))); !seen[one] {
			seen[one] = true
			titles = append(titles, one)
			if security(id) == 0 {
				secure, securityBytes = secure+1, securityBytes+len(one)+len(", ")
			}
		}
	}
	noun := "types"
	if len(types) == 1 {
		noun = "type"
	}
	// A name is looked up in the catalog only where it is shown.
	names := listed(len(types), 0, min(maxListBytes, titleBytes-aroundBytes-securityBytes), 0, func(i int) string {
		return cut(clean(cmp.Or(s.config.Host.TypeNames(of.plugin, of.id, types[i])[0], types[i])))
	})
	title := fmt.Sprintf("Not checked: %d %s (%s): %s.", len(types), noun, reasonWords(reason), names)
	if reason == resource.CheckCoverageIncomplete {
		// What such a type listed was checked.
		title = fmt.Sprintf("Only partly checked: %d %s: %s.", len(types), noun, names)
	}
	if len(titles) != 0 {
		room := titleBytes - len(title) - suffixBytes
		title += " Checks: " + listed(len(titles), secure, min(maxListBytes, room), room, func(i int) string { return titles[i] }) + "."
	}
	return title, strings.Join(types, "\x00") + "\x01" + strings.Join(ids, "\x00"), notes, quoted(of.plugin, ids)
}

// quoted are the plugins, besides the connection's, whose checks a record of it names: see [problems.Record.Quotes].
func quoted(plugin string, checkIDs []string) string {
	var out []string
	for _, id := range checkIDs {
		if owner, _, ok := strings.Cut(id, "/"); ok && owner != plugin && owner != userChecks && !slices.Contains(out, owner) {
			out = append(out, owner)
		}
	}
	return strings.Join(out, " ")
}

// listed is the first of count names, as many as the bounds hold, and how many more there are. The first secure of them
// are of security: each may go up to securityBound, the others to bound, and those of security that are left out are
// counted apart. The first name is always given.
func listed(count, secure, bound, securityBound int, name func(int) string) string {
	var out strings.Builder
	for i := range count {
		one := name(i)
		limit := bound
		if i < secure {
			limit = securityBound
		}
		if i == maxNamed || i != 0 && out.Len()+len(", ")+len(one) > limit {
			fmt.Fprintf(&out, " and %d more", count-i)
			if hidden := secure - i; hidden > 0 {
				fmt.Fprintf(&out, ", %d of security", hidden)
			}
			break
		}
		if i != 0 {
			out.WriteString(", ")
		}
		out.WriteString(one)
	}
	return out.String()
}

// cut bounds a name that a plugin gave.
func cut(name string) string {
	count := 0
	for i := range name {
		if count++; count > maxNameRunes {
			return name[:i] + "\u2026"
		}
	}
	return name
}

func say(next map[string]held, key string, record problems.Record) {
	record.Key = key
	next[key] = held{finding: nil, record: record, cause: cause{}} //nolint:exhaustruct // Nothing is named.
}

// uncertain is a record that says what was not checked: it never counts as healthy, and never raises the badge.
func uncertain(title, reason string) problems.Record {
	return problems.Record{ //nolint:exhaustruct // The rest is of a finding.
		Severity: severity.Info, Category: "coverage", Title: title, Reason: reason, Unknown: true,
	}
}

// finding is the record of a finding.
// evidenceText is the text that the evidence of a name holds, or "" where it holds none.
func evidenceText(items []check.EvidenceItem, name string) string {
	return clean(evidenceRaw(items, name))
}

// evidenceRaw is the text as the evidence holds it.
func evidenceRaw(items []check.EvidenceItem, name string) string {
	at := slices.IndexFunc(items, func(item check.EvidenceItem) bool { return item.Name == name })
	var text string
	if at < 0 || json.Unmarshal(items[at].Value, &text) != nil {
		return ""
	}
	return text
}

func (s *Source) finding(of connection, f *checks.Finding, loaded checks.LoadedCheck) problems.Record {
	labels := map[string]string{"check": f.Check, "type": f.Type}
	for _, entry := range f.Reference.Address.Scope {
		labels["scope."+entry.Dimension] = entry.Value
	}
	// What a check says of the owner of its subject, by which the list folds the findings of one owner into one row.
	if owner := evidenceText(f.Evidence, "ownerName"); owner != "" {
		labels["owner"], labels["ownerKind"] = owner, evidenceText(f.Evidence, "ownerKind")
	}
	state := problems.StateOpen
	if f.State == checks.StateSuppressed {
		state = problems.StateSuppressed
	}
	reference := f.Reference
	// A page asks for its problems by the key of its address. The finding's own subject key is another text for an object
	// with a durable identity. A reference that names no address has no key, and no page is of it.
	address, err := resourcev2.AddressKey(reference.Address)
	if err != nil {
		address = ""
	}
	var digest string
	if len(f.Evidence) != 0 {
		// Evidence is JSON values and words, which always encode.
		encoded, _ := json.Marshal(f.Evidence) //nolint:errchkjson // See above.
		sum := sha256.Sum256(encoded)
		digest = hex.EncodeToString(sum[:16])
	}
	// Another plugin's fix is offered only where the connection's plugin names its action for it.
	suggested := sourceOf(of.plugin, f.Plugin) != of.plugin
	var open []string
	if suggested {
		open = s.config.Host.Suggestible(of.plugin, of.id, f.Plugin, f.Type)
	}
	return problems.Record{ //nolint:exhaustruct // The registry sets the rest.
		Key: FindingKey + f.ID,
		Subject: problems.Subject{ //nolint:exhaustruct // Of a resource.
			Kind: problems.SubjectResource, Plugin: of.plugin, Connection: of.id, Reference: &reference, AddressKey: address, Part: f.Part,
		},
		Severity: f.Severity, Category: string(loaded.Data.Category), Class: loaded.Data.Class,
		Label: clean(cmp.Or(loaded.Data.Title, f.Check)), Title: clean(f.Message),
		SourceName: sourceOf(of.plugin, f.Plugin), TargetName: clean(f.Reference.Address.ID), ConnectionName: of.id,
		TypeNames: s.config.Host.TypeNames(of.plugin, of.id, f.Type), Labels: labels, EvidenceDigest: digest,
		FirstSeen: f.FirstSeen, LastSeen: f.LastSeen, Count: int(f.Count), State: state, Stale: f.Stale != nil,
		Fixable: slices.ContainsFunc(loaded.Data.Fixes, func(one check.Fix) bool {
			return one.Action != nil && (!suggested || slices.Contains(open, one.Action.ID))
		}),
	}
}

// clean is a text of a plugin as a row draws it: one line.
func clean(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) {
			return -1
		}
		return r
	}, text)
}

// sourceOf is the plugin that a finding's row is from: the plugin of its check where that is a plugin lent the type, and
// otherwise the connection's.
func sourceOf(owner, plugin string) string {
	if plugin == "" || plugin == userChecks {
		return owner
	}
	return plugin
}
