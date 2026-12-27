package toolcatalog

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// The errors of a search. Their texts are fixed: nothing of a query is in them.
var (
	ErrNoView         = errors.New("a search needs a view")
	ErrQueryTooLong   = errors.New("the query is too long")
	ErrQuerySyntax    = errors.New("the query cannot be read")
	ErrQueryValue     = errors.New("a key needs a value right after the colon, and \"-\" something to leave out")
	ErrQueryEffect    = errors.New("an effect is one of read, write, destructive or open-ui")
	ErrQueryLane      = errors.New("a lane is one of op, action, connection-action, plugin-action or host")
	ErrCursor         = errors.New("the cursor is not one of a search")
	ErrCatalogChanged = errors.New("the catalog changed, search again")
	ErrQueryTerms     = errors.New("the query holds more than 16 -words and keys")
	ErrStopped        = errors.New("the search was stopped")
)

// The bounds of a search.
const (
	// maxQueryTerms is how many words a query leaves out and keys it holds, together: every entry is held to each.
	maxQueryTerms = 16
	defaultRows   = 8
	maxRows       = 20
	maxRecent     = 32
)

// Query is one search. Text holds free words and keys; the other fields hold for every hit too.
type Query struct {
	// Text is at most 256 characters: words, "quoted phrases", keys (plugin, connection or conn, kind, effect, lane,
	// category) as key:value, and "-" before what is to be left out.
	Text string
	// Plugin, Connection and Kind, Effects and Lane are the arguments of the tool; each holds besides the keys of Text.
	Plugin, Connection, Kind string
	Effects                  []sdkaction.Effect
	Lane                     Lane
	Hint                     Hint
	// Recent are the ids of the entries used lately, newest first; past 32 are not looked at.
	Recent []string
	// Limit is how many rows a page holds at most: 8 when zero, never more than 20.
	Limit int
	// Cursor is that of the page before, or "" for the first page.
	Cursor string
	// Done, where set and closed, ends the search: it answers ErrStopped.
	Done <-chan struct{}
}

// Result is one page of a search, or, with no words and no filter, the overview.
type Result struct {
	// Total counts the hits of all pages.
	Total int
	Rows  []Row
	// Cursor asks for the next page, and is "" when there is none.
	Cursor string
	// Complete is false where there may be more than is listed, and Reading says that asking again later can bring more.
	Complete bool
	Reading  bool
	Overview *Overview
	// Unmatched are the words of the query that nothing that the caller sees matches: the hits are of the others.
	Unmatched []string

	// ranked are the hits of the pages before and of this one, offset those before it, and asked what was searched for:
	// a shorter page is cut from them.
	ranked []hit
	offset int
	asked  parsedQuery
}

// Search ranks for q the entries of s that the caller may see by access. It reads nothing but its arguments: no source and
// no plugin, and it takes no lock. access.Entry is asked once for each entry, before anything else, access.Runs about the
// connections of those it allows, and access.Connection about what is missing; what they hide is in no row, count or
// overview. Complete and Reading are of the connections that the caller may be told of: what a limit left out on one of
// them shows there also where the caller would not see it, since a gap does not say which entry is missing.
func Search(s Snapshot, access Access, q Query) (Result, error) {
	var none Result
	if !access.whole() {
		return none, ErrNoView
	}

	asked, err := parseQuery(&q)
	if err != nil {
		return none, err
	}
	offset, mark, err := parseCursor(q.Cursor)
	if err != nil {
		return none, err
	}
	if asked.empty() {
		if q.Cursor != "" {
			return none, ErrCursor
		}
		overview := overviewOf(&s, access, q.Done)
		if stopped(q.Done) {
			return none, ErrStopped
		}
		return overviewResult(overview), nil
	}
	limit := rowsOfPage(q.Limit)
	// No search gives more hits than there are entries, so such a cursor is refused before anything is ranked.
	if offset > len(s.Entries) {
		return none, ErrCatalogChanged
	}
	plugins, unlistable := map[string]bool{}, false
	known := uint16(0)
	hits, total := rank(s.Entries, until(q.Done, asked.allowing(access.view(plugins), &unlistable)), ranking{
		words: asked.words, hint: q.Hint, recent: q.Recent[:min(len(q.Recent), maxRecent)], first: asked.wanted(q.Hint),
		keep: offset + limit, compared: nil, matched: &known,
	})
	if stopped(q.Done) {
		return none, ErrStopped
	}
	if offset > 0 && (offset > len(hits) || asked.mark(hits[:offset]) != mark) {
		return none, ErrCatalogChanged
	}
	proof := s.proof(access, plugins)
	proof.Complete = proof.Complete && !unlistable
	rows := page(hits[offset:], limit, func(entry *Entry) (bool, bool) { return s.lacks(access, entry) })
	out := Result{
		Total: total, Rows: rows, Cursor: "", Complete: proof.Complete, Reading: proof.Reading, Overview: nil,
		Unmatched: nil, ranked: hits, offset: offset, asked: asked,
	}
	for i, word := range asked.words {
		if known&(1<<i) == 0 {
			out.Unmatched = append(out.Unmatched, word)
		}
	}
	out.Cursor = out.cursor()
	return out, nil
}

// rowsOfPage is how many rows a page of the limit asked for holds at most.
func rowsOfPage(limit int) int {
	if limit <= 0 {
		return defaultRows
	}
	return min(limit, maxRows)
}

// stopped says whether done is closed.
func stopped(done <-chan struct{}) bool {
	select {
	case <-done:
		return true
	default:
		return false
	}
}

// A search looks whether its caller is still there once for so many entries.
const stopEvery = 256

// until is view while done is open: once it is seen closed, no entry is judged or scored.
func until(done <-chan struct{}, view viewFunc) viewFunc {
	entries, over := 0, false
	return func(entry *Entry) ([]string, bool) {
		if !over && entries%stopEvery == 0 {
			over = stopped(done)
		}
		entries++
		if over {
			return nil, false
		}
		return view(entry)
	}
}

// cursor asks for what follows the rows of r, or is "" where nothing does.
func (r *Result) cursor() string {
	next := r.offset + len(r.Rows)
	if next >= r.Total || len(r.Rows) == 0 {
		return ""
	}
	return formatCursor(next, r.asked.mark(r.ranked[:next]))
}

// Shorter is the page of r with at most limit rows: what the search of r answers with that limit, over the same snapshot
// and access. Nothing is judged or ranked again. An overview has no rows to cut.
func (r Result) Shorter(limit int) Result {
	if kept := rowsThatFit(r.Rows, rowsOfPage(limit)); kept < len(r.Rows) {
		r.Rows = r.Rows[:kept]
		r.Cursor = r.cursor()
	}
	return r
}

// allowing is view narrowed to what the query filters by. It sets unlistable where a shown entry is one that no row holds:
// it may be a hit that is not there.
func (p *parsedQuery) allowing(view viewFunc, unlistable *bool) viewFunc {
	return func(entry *Entry) ([]string, bool) {
		connections, visible := view(entry)
		if !visible {
			return nil, false
		}
		if entry.words.unlistable {
			*unlistable = true
			return nil, false
		}
		return connections, p.passes(entry, connections)
	}
}

// overviewResult is the result of a query that asks nothing.
func overviewResult(overview *Overview) Result {
	return Result{
		Total: 0, Rows: []Row{}, Cursor: "", Complete: overview.Complete, Reading: overview.Reading, Overview: overview, Unmatched: nil,
		ranked: nil, offset: 0, asked: parsedQuery{words: nil, excluded: nil, filters: nil},
	}
}

// bounded refuses a text of a query that is too long, is not UTF-8 or holds a control character that is no white space.
func bounded(texts ...string) error {
	for _, text := range texts {
		if len(text) > maxQueryRunes*utf8.UTFMax || utf8.RuneCountInString(text) > maxQueryRunes {
			return ErrQueryTooLong
		}
	}
	for _, text := range texts {
		if !utf8.ValidString(text) || strings.ContainsFunc(text, func(r rune) bool { return unicode.IsControl(r) && !unicode.IsSpace(r) }) {
			return ErrQuerySyntax
		}
	}
	return nil
}
