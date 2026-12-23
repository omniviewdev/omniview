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
)

// The bounds of a search.
const (
	defaultRows = 8
	maxRows     = 20
	maxRecent   = 32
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
}

// ConnectionRule is the caller's rule of the connections it may see, "" being what is of a plugin and of no connection:
// what is missing of another is said nowhere.
type ConnectionRule func(plugin, connection string) bool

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
}

// Search ranks the entries of s that view allows for q. It reads nothing but its arguments: no source and no plugin, and it
// takes no lock. view is asked once for each entry, before anything else; what it hides is in no row, count or overview,
// and what is missing of a connection that sees hides does not show in Complete or Reading.
func Search(s Snapshot, view View, sees ConnectionRule, q Query) (Result, error) {
	var none Result
	if view == nil || sees == nil {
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
		return overviewResult(overviewOf(&s, view, sees)), nil
	}
	limit := q.Limit
	if limit <= 0 {
		limit = defaultRows
	}
	limit = min(limit, maxRows)
	// No search gives more hits than there are entries, so such a cursor is refused before anything is ranked.
	if offset > len(s.Entries) {
		return none, ErrCatalogChanged
	}
	proof := s.proof(sees)
	hits, total := rank(s.Entries, asked.allowing(view, &proof), ranking{
		words: asked.words, hint: q.Hint, recent: q.Recent[:min(len(q.Recent), maxRecent)], first: asked.wanted(q.Hint),
		keep: offset + limit, compared: nil,
	})
	if offset > 0 && (offset > len(hits) || asked.mark(hits[:offset]) != mark) {
		return none, ErrCatalogChanged
	}
	rows := page(hits[offset:], limit)
	out := Result{Total: total, Rows: rows, Cursor: "", Complete: proof.Complete, Reading: proof.Reading, Overview: nil}
	if next := offset + len(rows); next < total && len(rows) > 0 {
		out.Cursor = formatCursor(next, asked.mark(hits[:next]))
	}
	return out, nil
}

// allowing is view narrowed to what the query filters by. It takes from proof what a shown entry left out: it may be a
// hit that is not there, as may an entry that no row holds.
func (p *parsedQuery) allowing(view View, proof *Proof) View {
	byConnection := p.filtersConnections()
	return func(entry *Entry) ([]string, bool) {
		connections, visible := view(entry)
		if !visible {
			return nil, false
		}
		if byConnection && entry.MoreConnections > 0 || entry.words.unlistable {
			proof.Complete = false
		}
		if entry.words.unlistable {
			return nil, false
		}
		return connections, p.passes(entry, connections)
	}
}

// overviewResult is the result of a query that asks nothing.
func overviewResult(overview *Overview) Result {
	return Result{Total: 0, Rows: []Row{}, Cursor: "", Complete: overview.Complete, Reading: overview.Reading, Overview: overview}
}

// proof is what s proves to a caller of the host and of the connections it may see, of which alone anything is said:
// what is not read of them, and what was left out of them.
func (s *Snapshot) proof(sees ConnectionRule) Proof {
	out := s.ResourcesHost
	for of, proof := range s.ResourcesByConnection {
		if sees(of.Plugin, of.Connection) {
			out = out.and(proof)
		}
	}
	for of := range s.OmittedOn {
		if sees(of.Plugin, of.Connection) {
			out.Complete = false
		}
	}
	return out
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
