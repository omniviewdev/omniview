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

// Answer is one page of a search.
type Answer struct {
	Rows []*problems.Record
	// Cursor asks for the next page, and is "" when there is none.
	Cursor string
	Facets Facets
	// Total counts the matching records of all pages.
	Total int
	// Unsure counts the ones of Total that are stale or unknown, which are listed after all the others.
	Unsure int
	// Badge counts the open errors and fatals of the whole list that are confirmed.
	Badge int
	// Warnings counts the open warnings of the whole list that are confirmed.
	Warnings int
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
	var evaluated, unsure []*problems.Record
	following := 0
	for _, record := range snapshot.Records {
		// What the caller may not see is in nothing of the answer.
		if !access.Record(record) {
			continue
		}
		switch {
		case !confirmed(record):
		case record.Severity.Rank() >= severity.Error.Rank():
			out.Badge++
		case record.Severity == severity.Warning:
			out.Warnings++
		}
		if !q.Match(record) {
			continue
		}
		out.Total++
		group, page := placeEvaluated, &evaluated
		if record.Stale || record.Unknown {
			out.Unsure++
			group, page = placeUnsure, &unsure
		} else {
			seen.add(record)
		}
		if !isAfter(group, record.Order, after) {
			continue
		}
		following++
		if len(*page) < limit {
			*page = append(*page, record)
		}
	}
	out.Rows = append(out.Rows, evaluated...)
	out.Rows = append(out.Rows, unsure[:min(len(unsure), limit-len(out.Rows))]...)
	if following > len(out.Rows) {
		last := out.Rows[len(out.Rows)-1]
		group := placeEvaluated
		if last.Stale || last.Unknown {
			group = placeUnsure
		}
		out.Cursor = base64.RawURLEncoding.EncodeToString(append([]byte{group}, last.Order...))
	}
	out.Facets = seen.facets()
	return out, nil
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

// confirmed says that a record counts on the tool's tab: an open one that is neither stale nor unknown.
func confirmed(r *problems.Record) bool {
	return r.State == problems.StateOpen && !r.Stale && !r.Unknown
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
