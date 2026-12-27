package query

import (
	"cmp"
	"encoding/base64"
	"encoding/binary"
	"slices"
	"strconv"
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
	// Under is how many problems are counted under a row that is a cause, and Group is what they are asked for by, or
	// the members of a folded row that is under one. Thing
	// is set for a row that is a cause and no record.
	Under int
	Group string
	Thing *problems.Thing
	// Worst is the worst severity under a cause, where that is worse than the cause's own.
	Worst severity.Severity
}

// ownerWithin parts the id of a cause from the group of a folded row under it: no id holds it.
const ownerWithin = "/"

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
	// PutAway counts the ones of Total that somebody snoozed or suppressed, the unsure ones left out.
	PutAway int
	// Open counts the open problems of the whole list, whatever was asked for, a cause with those under it as one, and
	// Worst is the worst severity among them.
	Open int
	// OpenUnder counts the open problems of the whole list that are under a cause, which Open does not.
	OpenUnder int
	Worst     severity.Severity
	// Notes counts the rows that a search of the notes lists, the stale ones among them.
	Notes int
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
	// The members of one owner under a cause are asked for by both.
	group, owner, _ := strings.Cut(q.Group, ownerWithin)
	q.Group = group
	if owner != "" {
		q.Fold = false
	}
	s := search{ //nolint:exhaustruct // Filled as the list is read.
		snapshot: snapshot, access: access, q: q, owner: owner, from: from, limit: min(limit, maxLimit),
		out: Answer{Revision: snapshot.Revision, Rows: []*problems.Record{}}, //nolint:exhaustruct // Filled below.
	}
	// A page is as of the revision of the one before it, so that no link made between them moves a row.
	s.asOf = cmp.Or(q.AsOf, from.asOf)
	if s.asOf == 0 || s.asOf > snapshot.Revision {
		s.asOf = snapshot.Revision
	}
	for source, lost := range snapshot.Lost {
		if access.Source(source) && (q.losses == nil || q.losses(source)) {
			s.out.LeftOut += lost
		}
	}
	s.evaluated.open(placeEvaluated, from)
	s.unsure.open(placeUnsure, from)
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
	// owner is the folded row under the cause of q.Group that is asked for, or empty.
	owner string
	from  place
	asOf  uint64
	limit int
	out   Answer

	causes *problems.Causes
	// matches says what the query asks for.
	matches func(*problems.Record) bool
	// whole is the arrangement of the whole list, which the tab counts; now that of what the query asks for; and view
	// that of the rows, as of the revision that the list was asked for.
	whole, now, view problems.Arrangement
	// linked says that the list has causes, which can make one row of several records.
	linked bool
	// heads are the causes that are rows apart from their records' places, in the order of their places, and next the
	// one that comes next.
	heads []*problems.Group
	next  int
	// joined are the causes of severity info that a problem stands under, each as the problem that it therefore is.
	joined map[*problems.Record]*problems.Record
	// opened are the problems under the cause that is asked for.
	opened map[*problems.Record]bool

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
	// Who does not ask for causes has every problem as a row: an empty arrangement.
	if !s.q.Causes {
		return
	}
	// Also where the whole list folds nothing: a circle has no cause there, and a search of a part of it can.
	s.linked = s.snapshot.Linked()
	s.whole = problems.Arrange(s.snapshot, s.access.Record, 0)
	s.now = s.whole
	s.join()
	asked := func(r *problems.Record) bool { return s.access.Record(r) && s.matches(r) }
	if !s.q.everything() {
		s.now = s.whole.Search(s.snapshot, asked, 0, nil)
	}
	s.view = s.now
	if s.asOf < s.snapshot.Revision {
		var kept func(*problems.Record) bool
		if s.q.Shown != nil {
			kept = s.q.Shown.has
		}
		s.view = s.whole.Search(s.snapshot, asked, s.asOf, kept)
	}
	if problems.IsGroup(s.q.Group) {
		// A cause is opened for what its row counts.
		under := s.counted(s.q.Group, s.view.Group(s.q.Group))
		s.opened = make(map[*problems.Record]bool, len(under))
		for _, record := range under {
			s.opened[record] = true
		}
	}
	if s.q.Group != "" {
		return
	}
	s.heads = s.view.Groups
}

// join makes a problem of a note that a problem stands under, at the head of its group and at every step between: the
// list then draws the cause and counts it, and what a query says of notes does not hold of it.
func (s *search) join() {
	reached := map[*problems.Record]severity.Severity{}
	for _, group := range s.whole.Groups {
		for _, member := range group.Members {
			if !isOpen(member) {
				continue
			}
			if group.Thing == nil {
				s.raise(reached, group.Head, member.Severity)
			}
			s.raiseCauses(reached, member)
		}
	}
}

// raiseCauses raises every cause between a problem and the head of its group.
func (s *search) raiseCauses(reached map[*problems.Record]severity.Severity, member *problems.Record) {
	for r := member; s.whole.Under(r) != nil; {
		cause, ok := s.causes.Of(r)
		// One that was reached with as much already has had its own causes raised: no circle goes round twice.
		if !ok || cause.Thing != nil || cause.Weak || !s.raise(reached, cause.Head, member.Severity) {
			return
		}
		r = cause.Head
	}
}

// raise says that a problem of a severity stands under a record, and whether that is more than was known of it.
func (s *search) raise(reached map[*problems.Record]severity.Severity, r *problems.Record, under severity.Severity) bool {
	if under.Rank() <= reached[r].Rank() {
		return false
	}
	reached[r] = under
	if !r.Note() {
		return true
	}
	if s.joined == nil {
		s.joined = map[*problems.Record]*problems.Record{}
		matches := s.matches
		s.matches = func(r *problems.Record) bool {
			if as := s.joined[r]; as != nil {
				r = as
			}
			return matches(r)
		}
	}
	as := *r
	as.Severity = under
	s.joined[r] = &as
	return true
}

// countSearches counts the tab and the chip of a list with causes as the rows of the two searches that they stand for:
// what is listed while nothing is searched, and what the chip lists.
func (s *search) countSearches() {
	s.out.Open, _, s.out.OpenUnder = s.rowsOfList(false)
	// Most lists have no note, and are not arranged for their number.
	if slices.ContainsFunc(s.snapshot.Records, func(r *problems.Record) bool {
		return s.isNote(r) && !isPutAway(r) && s.access.Record(r)
	}) {
		evaluated, unsure, _ := s.rowsOfList(true)
		s.out.Notes = evaluated + unsure
	}
}

// isNote says that a record is a note that no problem stands under.
func (s *search) isNote(r *problems.Record) bool { return s.joined[r] == nil && r.Note() }

// rowsOfList arranges the list of the problems, or of the notes, and counts its rows: the evaluated ones and the others,
// and the records that are under one of them.
func (s *search) rowsOfList(notes bool) (int, int, int) {
	asked := func(r *problems.Record) bool { return s.access.Record(r) && !isPutAway(r) && s.isNote(r) == notes }
	arranged := s.whole.Search(s.snapshot, asked, 0, nil)
	var evaluated, unsure, under int
	count := func(in bool) {
		if in {
			unsure++
		} else {
			evaluated++
		}
	}
	for _, record := range s.snapshot.Records {
		if !asked(record) {
			continue
		}
		if arranged.Under(record) != nil {
			under++
			continue
		}
		if heading := arranged.Heading(record); heading != nil {
			count(heading.Unsure)
		} else {
			count(isUnsure(record))
		}
	}
	for _, group := range arranged.Groups {
		if group.Thing != nil {
			count(group.Unsure)
		}
	}
	return evaluated, unsure, under
}

// read takes one record, which follows in the order every one taken before.
func (s *search) read(record *problems.Record) {
	// What the caller may not see is in nothing of the answer.
	if !s.access.Record(record) {
		return
	}
	// Where nothing is linked each record is a row of its own, and is counted as it is read.
	linked := s.linked
	switch {
	case isOpen(record):
		if !linked {
			s.out.Open++
		}
		if s.out.Worst == "" || record.Severity.Rank() > s.out.Worst.Rank() {
			s.out.Worst = record.Severity
		}
	case !linked && record.Note() && !isPutAway(record):
		s.out.Notes++
	}
	listed := s.q.Group != ""
	if listed && !s.opens(record) || !s.matches(record) {
		return
	}
	evaluated := !isUnsure(record)
	as := cmp.Or(s.joined[record], record)
	if evaluated {
		s.seen.add(as, as.Severity != severity.Info)
	}
	heading := s.now.Heading(record)
	if listed {
		s.facetNote(as, !evaluated)
		s.member(record, !evaluated)
		return
	}
	switch {
	case s.now.Under(record) != nil:
		s.out.UnderTotal++
	case heading != nil:
		s.facetNote(as, heading.Unsure)
		s.count(heading.Unsure, record)
	default:
		s.facetNote(as, !evaluated)
		s.count(!evaluated, record)
	}
	// Under a cause, or a row of its own where the causes are.
	if s.view.Under(record) != nil || s.view.Heading(record) != nil {
		return
	}
	if s.q.Shown != nil && record.ListedAfter(s.asOf) {
		s.q.Shown.add(record)
	}
	s.flush(record.Order)
	row := Fold{Count: 1, State: record.State} //nolint:exhaustruct // Set below for a cause.
	alone := heading != nil
	if alone {
		// One that became a cause since: a row of its own, where it stood.
		row.Group, row.Under, row.Worst = heading.ID, len(heading.Members), worstOf(heading)
	}
	s.add(record, alone, row)
}

// opens says that a record is one of the members that are asked for.
func (s *search) opens(record *problems.Record) bool {
	if problems.IsGroup(s.q.Group) {
		return s.opened[record] && (s.owner == "" || record.Group == s.owner)
	}
	return record.Group == s.q.Group && s.now.Heading(record) == nil && s.view.Heading(record) == nil && s.view.Under(record) == nil
}

// member lists one of the members that are asked for. A folded row of them that is under a cause opens there only.
func (s *search) member(record *problems.Record, unsure bool) {
	s.count(unsure, record)
	row := Fold{Count: 1, State: record.State} //nolint:exhaustruct // A member heads nothing.
	if s.q.Fold && record.Group != "" && problems.IsGroup(s.q.Group) {
		row.Group = s.q.Group + ownerWithin + record.Group
	}
	s.add(record, false, row)
}

// facetNote counts a row of the severity info that was evaluated. The facet of the notes counts rows, as the foot of
// the list does, and not the records that stand under one.
func (s *search) facetNote(as *problems.Record, unsure bool) {
	if !unsure && as.Severity == severity.Info && !as.Unknown {
		s.seen.severities.add(string(severity.Info))
	}
}

// count takes one problem into the counts.
func (s *search) count(unsure bool, record *problems.Record) {
	s.out.Total++
	switch {
	case unsure:
		s.out.Unsure++
	case isPutAway(record):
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
		// Its place moves down when the worst under it leaves: it was listed all the same.
		if slices.Contains(s.from.given, causeKey(group.ID)) {
			continue
		}
		counted := *group
		counted.Members = s.counted(group.ID, group)
		row := Fold{
			Count: 1, State: group.Head.State, Cause: nil, Under: len(counted.Members), Group: group.ID, Thing: group.Thing,
			Worst: worstOf(&counted),
		}
		if s.missed(group) {
			// It is listed where the page before ended, which moves the cursor nowhere.
			s.put(s.from.part, s.from.order, "", group.Head, true, row)
			continue
		}
		s.place(group.Unsure, group.Place, group.Head, true, row)
	}
}

// missed says that a cause has come to stand before where the page before ended without having been listed: what was
// worse than its head went under it since, from a cause that left. Where its head is still to come it was not listed as
// a problem either, and it would be on no page.
func (s *search) missed(group *problems.Group) bool {
	if s.from.part == 0 || s.from.forgot || s.from.isBefore(partOf(group.Unsure), group.Place) {
		return false
	}
	// What a thing stands for is listed as a cause or not at all.
	return group.Thing != nil || s.from.isBefore(partOf(isUnsure(group.Head)), group.Head.Order)
}

// counted are the problems that the row of a cause counts and is opened for: what the list on screen has under it, and
// for one that is new to that list what is under it now too. view is its group in that list, or nil.
func (s *search) counted(id string, view *problems.Group) []*problems.Record {
	var out []*problems.Record
	if view != nil {
		if !view.Late {
			return view.Members
		}
		out = slices.Clip(view.Members)
	}
	if now := s.now.Group(id); now != nil {
		for _, record := range now.Members {
			if view == nil || s.view.Under(record) != view {
				out = append(out, record)
			}
		}
	}
	return out
}

// add lists a record in its own place.
func (s *search) add(record *problems.Record, alone bool, row Fold) {
	s.place(isUnsure(record), record.Order, record, alone, row)
}

// place puts one record into its section, after the cursor.
func (s *search) place(unsure bool, order string, record *problems.Record, alone bool, row Fold) {
	part := partOf(unsure)
	folded := s.q.Fold && !alone && record.Group != ""
	if !s.from.isBefore(part, order) {
		return
	}
	// Nor is one that was listed as a cause on a page before listed again, as a cause no more or as one again.
	if !folded && len(s.from.given) > 0 && len(s.section(part).rows) < s.limit &&
		slices.Contains(s.from.given, causeKey(problems.CauseID(record))) {
		return
	}
	group := ""
	if folded {
		group = record.Group
	}
	s.put(part, order, group, record, alone, row)
}

// section is the rows of the page that are of one part of the list.
func (s *search) section(part byte) *section {
	if part == placeUnsure {
		return &s.unsure
	}
	return &s.evaluated
}

// put has a record on the page, or counts it as one that follows.
func (s *search) put(part byte, order, group string, record *problems.Record, alone bool, row Fold) {
	page := s.section(part)
	// The cause of a record is looked up for one that is on the page. A cause can name one of its own, where the
	// search left that one out.
	if s.q.Causes && row.Thing == nil && (len(page.rows) < s.limit || group != "" && group == page.last) {
		if cause, ok := s.causes.Of(record); ok {
			row.Cause = &cause
		}
	}
	if page.add(record, order, group, alone, row, s.limit) {
		s.following++
	}
}

// countCauses adds what the causes themselves add to the counts: a cause that is no record is one problem.
func (s *search) countCauses() {
	if s.linked {
		s.countSearches()
	}
	if s.q.Group != "" {
		return
	}
	for _, group := range s.now.Groups {
		if group.Thing == nil {
			continue
		}
		s.out.Total++
		switch {
		case group.Unsure:
			s.out.Unsure++
		case group.Head.Severity == severity.Info:
			s.seen.severities.add(string(severity.Info))
		}
	}
}

func (s *search) answer() Answer {
	out, evaluated, unsure := s.out, &s.evaluated, &s.unsure
	rest := min(len(unsure.rows), s.limit-len(evaluated.rows))
	out.Rows = append(append(out.Rows, evaluated.rows...), unsure.rows[:rest]...)
	out.Folds = append(append(make([]Fold, 0, len(out.Rows)), evaluated.folds...), unsure.folds[:rest]...)
	if s.following > len(out.Rows) {
		last := place{part: placeEvaluated, asOf: s.asOf, group: "", order: "", given: s.from.given, forgot: s.from.forgot}
		for _, fold := range out.Folds {
			if fold.Under > 0 || fold.Thing != nil {
				last.given = append(last.given, causeKey(fold.Group))
			}
		}
		if rest > 0 {
			at := furthest(unsure.orders[:rest])
			last.part, last.order, last.group = placeUnsure, unsure.orders[at], unsure.groups[at]
		} else {
			at := furthest(evaluated.orders[:len(evaluated.rows)])
			last.order, last.group = evaluated.orders[at], evaluated.groups[at]
		}
		out.Cursor = last.cursor()
	}
	out.Facets = s.seen.facets()
	return out
}

// furthest is the row of a page that is latest in the list: the last one, or one before it where the last is a cause
// that was missed, which is listed where the page before ended.
func furthest(orders []string) int {
	at := 0
	for i, order := range orders {
		if order >= orders[at] {
			at = i
		}
	}
	return at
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

// open starts a section: the folded row that the page before ended in is still the one under way, so that a row that
// is alone inside it says so to the next page.
func (s *section) open(part byte, from place) {
	s.at = -1
	if from.part == part {
		s.last = from.group
	}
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
		s.orders, s.groups = append(s.orders, order), append(s.groups, s.last)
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

// place is what a cursor holds: the section and the order of the last row of a page, the folded row that it was, the
// revision that the list was asked for, and the causes that were listed, by [causeKey]. forgot says that there were more
// of those than it holds, of which the latest are kept.
type place struct {
	part   byte
	asOf   uint64
	group  string
	order  string
	given  []uint64
	forgot bool
}

const (
	// The bytes of a cursor before the group: the section, the revision and the length of the group.
	cursorHead = 1 + 8 + 1
	// What follows the group: whether causes were forgotten, and how many are held.
	givenHead = 1 + 2
	keyBytes  = 8
	// maxGiven is the most causes that a cursor holds, fewer where the order of its row is long.
	maxGiven = 1024
)

// causeKey is the id of a cause as a cursor holds it: the first 16 digits of its hash.
func causeKey(id string) uint64 {
	const from, to = 2, 2 + 2*keyBytes
	if len(id) < to {
		return 0
	}
	key, err := strconv.ParseUint(id[from:to], 16, 64)
	if err != nil {
		return 0
	}
	return key
}

func (p place) cursor() string {
	// The base64 of a cursor is no longer than maxCursorBytes.
	room := base64.RawURLEncoding.DecodedLen(maxCursorBytes) - cursorHead - len(p.group) - givenHead - len(p.order)
	if held := min(maxGiven, max(room, 0)/keyBytes); len(p.given) > held {
		p.given, p.forgot = p.given[len(p.given)-held:], true
	}
	out := make([]byte, 0, cursorHead+len(p.group)+givenHead+len(p.given)*keyBytes+len(p.order))
	out = binary.BigEndian.AppendUint64(append(out, p.part), p.asOf)
	// The group of a folded row is a hash of 24 bytes.
	out = append(append(out, byte(len(p.group))), p.group...) //nolint:gosec // See above.
	forgot := byte(0)
	if p.forgot {
		forgot = 1
	}
	out = binary.BigEndian.AppendUint16(append(out, forgot), uint16(len(p.given))) //nolint:gosec // maxGiven at most.
	for _, key := range p.given {
		out = binary.BigEndian.AppendUint64(out, key)
	}
	return base64.RawURLEncoding.EncodeToString(append(out, p.order...))
}

// readCursor reads a cursor, which is empty before the first row.
func readCursor(cursor string) (place, error) {
	none := place{part: 0, asOf: 0, group: "", order: "", given: nil, forgot: false}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(cursor)
	if err != nil {
		return none, ErrCursor
	}
	if len(raw) == 0 {
		return none, nil
	}
	if len(raw) < cursorHead || len(raw) < cursorHead+int(raw[cursorHead-1])+givenHead {
		return none, ErrCursor
	}
	end := cursorHead + int(raw[cursorHead-1])
	out := place{
		part: raw[0], asOf: binary.BigEndian.Uint64(raw[1:]), group: string(raw[cursorHead:end]), order: "", given: nil,
		forgot: raw[end] != 0,
	}
	causes := int(binary.BigEndian.Uint16(raw[end+1:]))
	rest := raw[end+givenHead:]
	if causes > maxGiven || len(rest) < causes*keyBytes {
		return none, ErrCursor
	}
	out.given = make([]uint64, causes)
	for i := range out.given {
		out.given[i], rest = binary.BigEndian.Uint64(rest), rest[keyBytes:]
	}
	out.order = string(rest)
	return out, nil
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

// partOf is the section that a row is of.
func partOf(unsure bool) byte {
	if unsure {
		return placeUnsure
	}
	return placeEvaluated
}

// The sections of the list, in their order.
const (
	placeEvaluated byte = '0'
	placeUnsure    byte = '1'
)

// facets counts records by what a person narrows by.
type facets struct{ severities, categories, connections, classes, scopes tally }

func (f *facets) add(record *problems.Record, severe bool) {
	if severe {
		f.severities.add(string(record.Severity))
	}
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

// worstOf is the worst severity under a cause, or "" where nothing under it is worse than the cause. A thing is as
// bad as the worst under it.
func worstOf(group *problems.Group) severity.Severity {
	worst := group.Head.Severity
	for _, member := range group.Members {
		if member.Severity.Rank() > worst.Rank() {
			worst = member.Severity
		}
	}
	if worst == group.Head.Severity {
		return ""
	}
	return worst
}

// isUnsure says that a record was not evaluated, which is listed after all that were.
func isUnsure(r *problems.Record) bool { return r.Stale || r.Unknown }

// isOpen says that a record is a problem that is listed while nothing is searched.
func isOpen(r *problems.Record) bool { return isListed(r) && !r.Note() }

// isListed says that a record was evaluated and is put away by nobody.
func isListed(r *problems.Record) bool { return !isPutAway(r) && !isUnsure(r) }

// isPutAway says that somebody snoozed or suppressed a record.
func isPutAway(r *problems.Record) bool {
	return r.State == problems.StateSnoozed || r.State == problems.StateSuppressed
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
