package query

import (
	"cmp"
	"encoding/base64"
	"encoding/binary"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// Count is how many matching records have one value.
type Count struct {
	Value string
	Count int
}

// Facets count the evaluated matches by what a person narrows by: what a narrowed search lists.
type Facets struct {
	Severity, Category, Connection, Class, Scope []Count
}

// Fold is what one row stands for: how many records, and where they stand. Records that stand differently make an open
// row.
type Fold struct {
	Count int
	State problems.State
	// Cause is what the problems of the row have for a cause, where all of them have the same one.
	Cause *problems.Cause
	// Under is how many problems are counted under a row that is a cause, and Group is what they are asked for by. Thing
	// is set for a row that is a cause and no record.
	Under int
	Group string
	Thing *problems.Thing
}

// Answer is one page of a search.

type Answer struct {
	// Rows are the records listed; of a folded search the first of each row. Folds say beside each what it stands for.
	Rows  []*problems.Record
	Folds []Fold
	// Cursor asks for the next page, and is "" when there is none.
	Cursor string
	Facets Facets
	// Total counts the matching problems of all pages: a cause with those under it is one.
	Total int
	// UnderTotal counts the matching records that are under a cause, which Total does not.
	UnderTotal int
	// Unsure counts the ones of Total that are stale or unknown, which are listed after all the others.
	Unsure int
	// PutAway counts the ones of Total that somebody snoozed or suppressed, the unsure ones left out: they are none of Open.
	PutAway int
	// Open counts the open problems of the whole list, whatever was asked for, a cause with those under it as one, and
	// Worst is the worst severity among them.
	Open  int
	Worst severity.Severity
	// LeftOut counts the records that the bounds of the list left out.
	LeftOut  int
	Revision uint64
}

// The bounds of a page, of a cursor and of the values of a facet.
const (
	defaultLimit = 50
	maxLimit     = 500
	// maxCursorBytes is past the longest cursor that is given: the order of a record is of its bounded texts.
	maxCursorBytes = 16 << 10
	maxFacetValues = 50
)

// Access is the caller's rule of what it may see: which records, and of which sources the losses. Both are required.
type Access struct {
	Record func(*problems.Record) bool
	Source func(problems.Source) bool
}

// Search answers one page of the records of snapshot that q asks for, after the cursor of the page before. A cursor is a
// place in the order of the list, so that records that leave make no other one skipped or given twice.
func Search(snapshot problems.Snapshot, access Access, q Query, cursor string, limit int) (Answer, error) {
	var none Answer
	if access.Record == nil || access.Source == nil {
		return none, ErrNoAccess
	}
	if len(cursor) > maxCursorBytes {
		return none, ErrCursor
	}
	from, err := readCursor(cursor)
	if err != nil {
		return none, err
	}
	if limit <= 0 {
		limit = defaultLimit
	}
	s := search{ //nolint:exhaustruct // Filled as the list is read.
		snapshot: snapshot, access: access, q: q, from: from, limit: min(limit, maxLimit),
		out: Answer{Revision: snapshot.Revision, Rows: []*problems.Record{}}, //nolint:exhaustruct // Filled below.
	}
	// A page is as of the revision of the one before it, so that no link made between them moves a row.
	s.asOf = cmp.Or(q.AsOf, from.asOf)
	if s.asOf == 0 || s.asOf > snapshot.Revision {
		s.asOf = snapshot.Revision
	}
	for source, lost := range snapshot.Lost {
		if access.Source(source) {
			s.out.LeftOut += lost
		}
	}
	s.arrange()
	for _, record := range snapshot.Records {
		s.read(record)
	}
	s.flush("")
	s.countCauses()
	return s.answer(), nil
}

// search is the answering of one page.
type search struct {
	snapshot problems.Snapshot
	access   Access
	q        Query
	from     place
	asOf     uint64
	limit    int
	out      Answer

	causes *problems.Causes
	// matches says what the query asks for.
	matches func(*problems.Record) bool
	// whole is the arrangement of the whole list, which the tab counts; now that of what the query asks for; and view
	// that of the rows, as of the revision that the list was asked for.
	whole, now, view problems.Arrangement
	// heads are the causes that are rows apart from their records' places, in the order of their places, and next the
	// one that comes next.
	heads []*problems.Group
	next  int
	// held is the groups of now by id.
	held map[string]*problems.Group

	seen facets
	// The list has what was evaluated first and then what was not, each in the order of the records: a place in it is the
	// section and the order.
	evaluated, unsure section
	following         int
}

// arrange finds what stands under what.
func (s *search) arrange() {
	s.causes = problems.CausesOf(s.snapshot, s.access.Record)
	s.matches = s.q.Match
	if s.q.causal() {
		s.matches = func(r *problems.Record) bool { return s.q.Match(r) && s.q.matchCauses(r, s.causes) }
	}
	s.whole = problems.Arrange(s.snapshot, s.access.Record, 0)
	s.now = s.whole
	asked := func(r *problems.Record) bool { return s.access.Record(r) && s.matches(r) }
	if !s.q.everything() {
		s.now = problems.Arrange(s.snapshot, asked, 0)
	}
	// The members of one owner are listed as they are, whatever causes them.
	if s.q.Group != "" && !problems.IsGroup(s.q.Group) {
		return
	}
	s.view = s.now
	if s.asOf < s.snapshot.Revision {
		s.view = problems.Arrange(s.snapshot, asked, s.asOf)
	}
	if s.q.Group != "" {
		return
	}
	s.held = make(map[string]*problems.Group, len(s.now.Groups))
	for _, group := range s.now.Groups {
		s.held[group.ID] = group
	}
	s.heads = s.view.Groups
	if s.asOf == s.snapshot.Revision {
		return
	}
	// A cause that is no record and that was linked since is a new row, with what it has under it now.
	listed := make(map[string]bool, len(s.heads))
	for _, group := range s.heads {
		listed[group.ID] = true
	}
	s.heads = slices.Clone(s.heads)
	for _, group := range s.now.Groups {
		if group.Thing != nil && !listed[group.ID] {
			s.heads = append(s.heads, group)
		}
	}
	slices.SortFunc(s.heads, func(a, b *problems.Group) int { return strings.Compare(a.Place, b.Place) })
}

// read takes one record, which follows in the order every one taken before.
func (s *search) read(record *problems.Record) {
	// What the caller may not see is in nothing of the answer.
	if !s.access.Record(record) {
		return
	}
	if isOpen(record) {
		if s.whole.Under(record) == nil && s.whole.Heading(record) == nil {
			s.out.Open++
		}
		if s.out.Worst == "" || record.Severity.Rank() > s.out.Worst.Rank() {
			s.out.Worst = record.Severity
		}
	}
	listed := s.q.Group != ""
	switch {
	case !listed:
	case problems.IsGroup(s.q.Group):
		if group := s.view.Under(record); group == nil || group.ID != s.q.Group {
			return
		}
	case record.Group != s.q.Group || s.now.Heading(record) != nil:
		return
	}
	if !s.matches(record) {
		return
	}
	evaluated := !isUnsure(record)
	if evaluated {
		s.seen.add(record)
	}
	heading := s.now.Heading(record)
	switch {
	case listed:
		s.count(!evaluated, record)
		s.add(record, false, Fold{Count: 1, State: record.State}) //nolint:exhaustruct // A member heads nothing.
		return
	case s.now.Under(record) != nil:
		s.out.UnderTotal++
	case heading != nil:
		s.count(heading.Unsure, record)
	default:
		s.count(!evaluated, record)
	}
	// Under a cause, or a row of its own where the causes are.
	if s.view.Under(record) != nil || s.view.Heading(record) != nil {
		return
	}
	s.flush(record.Order)
	row := Fold{Count: 1, State: record.State} //nolint:exhaustruct // Set below for a cause.
	alone := heading != nil
	if alone {
		// One that became a cause since: a row of its own, where it stood.
		row.Group, row.Under = heading.ID, len(heading.Members)
	}
	s.add(record, alone, row)
}

// count takes one problem into the counts.
func (s *search) count(unsure bool, record *problems.Record) {
	s.out.Total++
	switch {
	case unsure:
		s.out.Unsure++
	case record.State == problems.StateSnoozed || record.State == problems.StateSuppressed:
		s.out.PutAway++
	}
}

// flush lists the causes whose places come before order, all that are left for an empty one.
func (s *search) flush(order string) {
	for ; s.next < len(s.heads); s.next++ {
		group := s.heads[s.next]
		if order != "" && group.Place >= order {
			return
		}
		under := len(group.Members)
		if now := s.held[group.ID]; now != nil {
			under = len(now.Members)
		}
		row := Fold{Count: 1, State: group.Head.State, Cause: nil, Under: under, Group: group.ID, Thing: group.Thing}
		s.place(group.Unsure, group.Place, group.Head, true, row)
	}
}

// add lists a record in its own place.
func (s *search) add(record *problems.Record, alone bool, row Fold) {
	s.place(isUnsure(record), record.Order, record, alone, row)
}

// place puts one record into its section, after the cursor.
func (s *search) place(unsure bool, order string, record *problems.Record, alone bool, row Fold) {
	part, page := placeEvaluated, &s.evaluated
	if unsure {
		part, page = placeUnsure, &s.unsure
	}
	folded := s.q.Fold && !alone && record.Group != ""
	// Also past every member of the folded row that the page before ended with, those that join later among them.
	if !s.from.isBefore(part, order) || folded && part == s.from.part && record.Group == s.from.group {
		return
	}
	group := ""
	if folded {
		group = record.Group
	}
	// The cause of a record is looked up for one that is on the page. A cause can name one of its own, where the
	// search left that one out.
	if row.Thing == nil && (len(page.rows) < s.limit || group != "" && group == page.last) {
		if cause, ok := s.causes.Of(record); ok {
			row.Cause = &cause
		}
	}
	if page.add(record, order, group, alone, row, s.limit) {
		s.following++
	}
}

// countCauses adds what the causes themselves add to the counts: a group counts once for the tab, and a cause that is
// no record is one problem.
func (s *search) countCauses() {
	for _, group := range s.whole.Groups {
		if isOpen(group.Head) || slices.ContainsFunc(group.Members, isOpen) {
			s.out.Open++
		}
	}
	if s.q.Group != "" {
		return
	}
	for _, group := range s.now.Groups {
		if group.Thing == nil {
			continue
		}
		s.out.Total++
		if group.Unsure {
			s.out.Unsure++
		}
	}
}

func (s *search) answer() Answer {
	out, evaluated, unsure := s.out, &s.evaluated, &s.unsure
	rest := min(len(unsure.rows), s.limit-len(evaluated.rows))
	out.Rows = append(append(out.Rows, evaluated.rows...), unsure.rows[:rest]...)
	out.Folds = append(append(make([]Fold, 0, len(out.Rows)), evaluated.folds...), unsure.folds[:rest]...)
	if s.following > len(out.Rows) {
		last := place{part: placeEvaluated, asOf: s.asOf, group: "", order: ""}
		if rest > 0 {
			last.part, last.order, last.group = placeUnsure, unsure.orders[rest-1], unsure.groups[rest-1]
		} else {
			last.order, last.group = evaluated.orders[len(evaluated.rows)-1], evaluated.groups[len(evaluated.rows)-1]
		}
		out.Cursor = last.cursor()
	}
	out.Facets = s.seen.facets()
	return out
}

// section is the rows of a page that are of one of the two parts of the list.
type section struct {
	rows  []*problems.Record
	folds []Fold
	// orders and groups are where each row stands, and the folded row that it is.
	orders, groups []string
	// last is the group of the folded row that was begun last, and at where that row is on the page, or -1.
	last string
	at   int
}

// add takes one record, which follows in the order every one taken before, and says whether it begins a row. A record
// of the group of the folded row before it is of that row: the order has the members of a group together. One that is
// alone is a row whose members are not beside it, and ends no folded row.
func (s *section) add(record *problems.Record, order, group string, alone bool, row Fold, limit int) bool {
	if group != "" && group == s.last {
		s.join(record, row.Cause)
		return false
	}
	shown := len(s.rows) < limit
	if !alone {
		s.last, s.at = group, -1
		if shown {
			s.at = len(s.rows)
		}
	}
	if shown {
		s.rows, s.folds = append(s.rows, record), append(s.folds, row)
		s.orders, s.groups = append(s.orders, order), append(s.groups, group)
	}
	return true
}

// join counts one record to the folded row that is on the page, if it is.
func (s *section) join(record *problems.Record, cause *problems.Cause) {
	if s.at < 0 {
		return
	}
	held := &s.folds[s.at]
	held.Count++
	if record.State != held.State {
		held.State = problems.StateOpen
	}
	if !sameCause(held.Cause, cause) {
		held.Cause = nil
	}
}

// sameCause says that two rows name one cause.
func sameCause(a, b *problems.Cause) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Head == b.Head && a.Weak == b.Weak
}

// place is what a cursor holds: the section and the order of the last row of a page, the folded row that it was, and
// the revision that the list was asked for.
type place struct {
	part  byte
	asOf  uint64
	group string
	order string
}

// The bytes of a cursor before the group: the section, the revision and the length of the group.
const cursorHead = 1 + 8 + 1

func (p place) cursor() string {
	out := make([]byte, 0, cursorHead+len(p.group)+len(p.order))
	out = binary.BigEndian.AppendUint64(append(out, p.part), p.asOf)
	// The group of a folded row is a hash of 24 bytes.
	out = append(append(append(out, byte(len(p.group))), p.group...), p.order...) //nolint:gosec // See above.
	return base64.RawURLEncoding.EncodeToString(out)
}

// readCursor reads a cursor, which is empty before the first row.
func readCursor(cursor string) (place, error) {
	none := place{part: 0, asOf: 0, group: "", order: ""}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(cursor)
	if err != nil {
		return none, ErrCursor
	}
	if len(raw) == 0 {
		return none, nil
	}
	if len(raw) < cursorHead || len(raw) < cursorHead+int(raw[cursorHead-1]) {
		return none, ErrCursor
	}
	end := cursorHead + int(raw[cursorHead-1])
	return place{
		part: raw[0], asOf: binary.BigEndian.Uint64(raw[1:]), group: string(raw[cursorHead:end]), order: string(raw[end:]),
	}, nil
}

// isBefore says that the row of a section and an order is listed after the place.
func (p place) isBefore(part byte, order string) bool {
	switch {
	case p.part == 0:
		return true
	case part != p.part:
		return part > p.part
	default:
		return order > p.order
	}
}

// The sections of the list, in their order.
const (
	placeEvaluated byte = '0'
	placeUnsure    byte = '1'
)

// facets counts records by what a person narrows by.
type facets struct{ severities, categories, connections, classes, scopes tally }

func (f *facets) add(record *problems.Record) {
	f.severities.add(string(record.Severity))
	f.categories.add(record.Category)
	f.connections.add(connectionOf(record))
	f.classes.add(record.Class)
	for name, value := range record.Labels {
		if strings.HasPrefix(name, scopePrefix) {
			f.scopes.add(name + ":" + value)
		}
	}
}

func (f *facets) facets() Facets {
	return Facets{
		Severity: f.severities.counts(func(a, b Count) int {
			return cmp.Compare(severity.Severity(b.Value).Rank(), severity.Severity(a.Value).Rank())
		}),
		Category: f.categories.counts(mostFirst), Connection: f.connections.counts(mostFirst), Class: f.classes.counts(mostFirst),
		Scope: f.scopes.counts(mostFirst),
	}
}

// isUnsure says that a record was not evaluated, which is listed after all that were.
func isUnsure(r *problems.Record) bool { return r.Stale || r.Unknown }

// isOpen says that a record is one of those listed while nothing is searched: evaluated, and put away by nobody.
func isOpen(r *problems.Record) bool {
	return r.State != problems.StateSnoozed && r.State != problems.StateSuppressed && !isUnsure(r)
}

// tally counts records by a value.
type tally map[string]int

func (t *tally) add(value string) {
	if value == "" {
		return
	}
	if *t == nil {
		*t = tally{}
	}
	(*t)[value]++
}

func mostFirst(a, b Count) int {
	return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Value, b.Value))
}

// counts are the values in order, no more than a facet shows.
func (t tally) counts(order func(a, b Count) int) []Count {
	out := make([]Count, 0, len(t))
	for value, count := range t {
		out = append(out, Count{Value: value, Count: count})
	}
	slices.SortFunc(out, order)
	return out[:min(len(out), maxFacetValues)]
}
