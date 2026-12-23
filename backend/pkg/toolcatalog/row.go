package toolcatalog

import (
	"bytes"
	"encoding/json"
	"slices"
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

// rowOf is the row of a hit. Its connections are those that the view left of the entry, never the entry's own.
func rowOf(found *hit) Row {
	entry := found.entry
	var kind string
	var unlisted bool
	if r := entry.Resource; r != nil {
		kind, unlisted = r.Kind, !r.ActionsIndexed
	}
	return Row{
		ID: entry.ID, Title: entry.Title, Summary: entry.Summary, Plugin: entry.Plugin, Kind: kind, Effect: entry.Effect,
		Connections:     slices.Clone(found.connections[:min(len(found.connections), maxRowConnections)]),
		ConnectionCount: len(found.connections), ConnectionCountAtLeast: entry.MoreConnections > 0,
		NeedsConnection: len(found.connections) > 1, ActionsUnlisted: unlisted,
	}
}

// shorten cuts text by about over bytes, and by a rune at least.
func shorten(text string, over int) string {
	return cutRunes(text, max(utf8.RuneCountInString(text)-max(over/utf8.UTFMax, 1), 0))
}

// fit cuts a row to its budget and returns its size: the summary first, then the title, then connection ids, whose count
// stays, then the kind. The id is never cut.
func (r *Row) fit(out *bytes.Buffer) int {
	for {
		size := rowSize(out, r)
		over := size - maxRowBytes
		switch {
		case over <= 0:
			return size
		case r.Summary != "":
			r.Summary = shorten(r.Summary, over)
		case r.Title != "":
			r.Title = shorten(r.Title, over)
		case len(r.Connections) > 0:
			r.Connections = r.Connections[:len(r.Connections)-1]
		case r.Kind != "":
			r.Kind = shorten(r.Kind, over)
		default:
			return size
		}
	}
}

// page is the rows of the first hits: at most limit of them, and no more than the budget of a page of that limit holds, so
// that a page can have fewer rows than asked. It is the one rule of what fits.
func page(hits []hit, limit int) []Row {
	budget := smallPageBytes
	if limit > defaultRows {
		budget = largePageBytes
	}
	var rows []Row
	var out bytes.Buffer
	// The brackets of the list, and a comma before every row but the first.
	used := len("[]")
	for i := range hits[:min(len(hits), limit)] {
		row := rowOf(&hits[i])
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
