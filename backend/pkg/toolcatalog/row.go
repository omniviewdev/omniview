package toolcatalog

import (
	"bytes"
	"encoding/json"
	"unicode/utf8"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// The budgets of a page, in bytes of the JSON of its rows.
const (
	maxRowBytes       = 512
	smallPageBytes    = 3072
	largePageBytes    = 10_240
	maxRowConnections = 5
)

// Row is one hit as a caller is told of it.
type Row struct {
	ID                     string           `json:"id"`
	Title                  string           `json:"title"`
	Summary                string           `json:"summary"`
	Plugin                 string           `json:"plugin"`
	Kind                   string           `json:"kind"`
	Effect                 sdkaction.Effect `json:"effect"`
	Connections            []string         `json:"connections"`
	ConnectionCount        int              `json:"connection_count"`
	ConnectionCountAtLeast bool             `json:"connection_count_at_least"`
	NeedsConnection        bool             `json:"needs_connection"`
	ActionsUnlisted        bool             `json:"actions_unlisted"`
}

// rowSize is the bytes of the JSON of v, with no HTML escaping, as a reply holds it.
func rowSize(out *bytes.Buffer, v any) int {
	out.Reset()
	encoder := json.NewEncoder(out)
	encoder.SetEscapeHTML(false)
	// A row and an overview are texts, numbers and lists of them, which always encode.
	_ = encoder.Encode(v)
	return out.Len() - 1
}

// neverFits says that no row of e is within its budget with its ids whole, which are never cut: it is then not listed,
// and the answer says that more may be.
func neverFits(e *Entry) bool {
	var out bytes.Buffer
	return rowSize(&out, &Row{
		ID: e.ID, Title: "", Summary: "", Plugin: e.Plugin, Kind: "", Effect: e.Effect, Connections: []string{},
		ConnectionCount: maxEntryConnections, ConnectionCountAtLeast: false, NeedsConnection: false, ActionsUnlisted: false,
	}) > maxRowBytes
}

// rowOf is the row of a hit. Its connections are those that the view left of the entry, never the entry's own.
func rowOf(found *hit, unlisted, more bool) Row {
	entry := found.entry
	var kind string
	if r := entry.Resource; r != nil {
		kind = r.Kind
	}
	return Row{
		ID: entry.ID, Title: entry.Title, Summary: entry.Summary, Plugin: entry.Plugin, Kind: kind, Effect: entry.Effect,
		Connections:     append([]string{}, found.connections...),
		ConnectionCount: found.count, ConnectionCountAtLeast: more,
		// An entry that runs on connections of which none is named still needs one.
		NeedsConnection: found.count > 1 || found.count == 0 && more, ActionsUnlisted: unlisted,
	}
}

// shorten cuts text by about over bytes, and by a rune at least.
func shorten(text string, over int) string {
	return cutRunes(text, max(utf8.RuneCountInString(text)-max(over/utf8.UTFMax, 1), 0))
}

// fit cuts a row to its budget and returns its size: connection ids first, whose count stays, down to one, then the
// summary, the title, the kind and the last connection id. No id is ever cut, and what is left then fits every entry that
// is listed.
func (r *Row) fit(out *bytes.Buffer) int {
	for {
		size := rowSize(out, r)
		over := size - maxRowBytes
		switch {
		case over <= 0:
			return size
		case len(r.Connections) > 1:
			r.Connections = r.Connections[:len(r.Connections)-1]
		case r.Summary != "":
			r.Summary = shorten(r.Summary, over)
		case r.Title != "":
			r.Title = shorten(r.Title, over)
		case r.Kind != "":
			r.Kind = shorten(r.Kind, over)
		case len(r.Connections) > 0:
			r.Connections = r.Connections[:0]
		default:
			return size
		}
	}
}

// page is the rows of the first hits: at most limit of them, and no more than the budget of a page of that limit holds, so
// that a page can have fewer rows than asked. It is the one rule of what fits.
func page(hits []hit, limit int, lacks func(*Entry) (bool, bool)) []Row {
	budget := pageBytes(limit)
	rows := make([]Row, 0, min(len(hits), limit))
	var out bytes.Buffer
	// The brackets of the list, and a comma before every row but the first.
	used := len("[]")
	for i := range hits[:min(len(hits), limit)] {
		unlisted, more := lacks(hits[i].entry)
		row := rowOf(&hits[i], unlisted, more)
		size := row.fit(&out)
		if len(rows) > 0 {
			size += len(",")
		}
		if len(rows) > 0 && used+size > budget {
			break
		}
		used += size
		rows = append(rows, row)
	}
	return rows
}

// pageBytes is the budget of a page of at most limit rows.
func pageBytes(limit int) int {
	if limit > defaultRows {
		return largePageBytes
	}
	return smallPageBytes
}

// rowsThatFit is how many of rows, which are cut to their budget, a page of at most limit holds: as page counts them.
func rowsThatFit(rows []Row, limit int) int {
	var out bytes.Buffer
	budget, used, kept := pageBytes(limit), len("[]"), 0
	for i := range rows[:min(len(rows), limit)] {
		size := rowSize(&out, &rows[i])
		if i > 0 {
			size += len(",")
		}
		if i > 0 && used+size > budget {
			break
		}
		used, kept = used+size, kept+1
	}
	return kept
}
