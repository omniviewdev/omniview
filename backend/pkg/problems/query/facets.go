package query

import (
	"cmp"
	"encoding/base64"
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

// Fold is what one row of a folded search stands for: how many records, and where they stand. Records that stand
// differently make an open row.
type Fold struct {
	Count int
	State problems.State
}

// Answer is one page of a search.

type Answer struct {
	// Rows are the records listed; of a folded search the first of each row, Folds saying beside each what it stands for.
	Rows  []*problems.Record
	Folds []Fold
	// Cursor asks for the next page, and is "" when there is none.
	Cursor string
	Facets Facets
	// Total counts the matching records of all pages.
	Total int
	// Unsure counts the ones of Total that are stale or unknown, which are listed after all the others.
	Unsure int
	// PutAway counts the ones of Total that somebody snoozed or suppressed, the unsure ones left out: they are none of Open.
	PutAway int
	// Open counts the open records of the whole list, whatever was asked for, and Worst is the worst severity among them.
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
	after, err := base64.RawURLEncoding.Strict().DecodeString(cursor)
	if err != nil {
		return none, ErrCursor
	}
	if limit <= 0 {
		limit = defaultLimit
	}
	limit = min(limit, maxLimit)
	out := Answer{Revision: snapshot.Revision, Rows: []*problems.Record{}} //nolint:exhaustruct // Filled below.
	for source, lost := range snapshot.Lost {
		if access.Source(source) {
			out.LeftOut += lost
		}
	}
	var seen facets
	// The list has what was evaluated first and then what was not, each in the order of the records: a place in it is the
	// group and the order.
	var evaluated, unsure section
	following := 0
	for _, record := range snapshot.Records {
		// What the caller may not see is in nothing of the answer.
		if !access.Record(record) {
			continue
		}
		if isOpen(record) {
			out.Open++
			if out.Worst == "" || record.Severity.Rank() > out.Worst.Rank() {
				out.Worst = record.Severity
			}
		}
		if (q.Group != "" && record.Group != q.Group) || !q.Match(record) {
			continue
		}
		out.Total++
		group, page := placeEvaluated, &evaluated
		if record.Stale || record.Unknown {
			out.Unsure++
			group, page = placeUnsure, &unsure
		} else {
			seen.add(record)
			if !isOpen(record) {
				out.PutAway++
			}
		}
		if !isAfter(group, record.Order, after) {
			continue
		}
		if page.add(record, q.Fold, limit) {
			following++
		}
	}
	rest := min(len(unsure.rows), limit-len(evaluated.rows))
	out.Rows = append(append(out.Rows, evaluated.rows...), unsure.rows[:rest]...)
	if q.Fold {
		out.Folds = append(append(make([]Fold, 0, len(out.Rows)), evaluated.folds...), unsure.folds[:rest]...)
	}
	if following > len(out.Rows) {
		last := out.Rows[len(out.Rows)-1]
		group := placeEvaluated
		if last.Stale || last.Unknown {
			group = placeUnsure
		}
		order := last.Order
		// Past every member of a folded row, those among them that join later.
		if q.Fold && last.Group != "" {
			order = order[:strings.Index(order, last.Group)+len(last.Group)] + "\xff"
		}
		out.Cursor = base64.RawURLEncoding.EncodeToString(append([]byte{group}, order...))
	}
	out.Facets = seen.facets()
	return out, nil
}

// section is the rows of a page that are of one of the two parts of the list.
type section struct {
	rows  []*problems.Record
	folds []Fold
	// last is the group of the row that was begun last, and held says that the row is on the page.
	last string
	held bool
}

// add takes one record, which follows in the order every one taken before, and says whether it begins a row. Folded, a
// record of the group of the row before it is of that row: the order has the members of a group together.
func (s *section) add(record *problems.Record, fold bool, limit int) bool {
	if fold && record.Group != "" && record.Group == s.last {
		if s.held {
			row := &s.folds[len(s.folds)-1]
			row.Count++
			if record.State != row.State {
				row.State = problems.StateOpen
			}
		}
		return false
	}
	s.last, s.held = record.Group, len(s.rows) < limit
	if s.held {
		s.rows = append(s.rows, record)
		if fold {
			s.folds = append(s.folds, Fold{Count: 1, State: record.State})
		}
	}
	return true
}

// The groups of the list, in their order.
const (
	placeEvaluated byte = '0'
	placeUnsure    byte = '1'
)

// isAfter says that the record of a group and an order is listed after the place of a cursor, which is empty before the
// first.
func isAfter(group byte, order string, place []byte) bool {
	switch {
	case len(place) == 0:
		return true
	case group != place[0]:
		return group > place[0]
	default:
		return order > string(place[1:])
	}
}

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

// isOpen says that a record is one of those listed while nothing is searched: evaluated, and put away by nobody.
func isOpen(r *problems.Record) bool {
	return r.State != problems.StateSnoozed && r.State != problems.StateSuppressed && !r.Stale && !r.Unknown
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
