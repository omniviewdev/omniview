package desktop

import (
	"cmp"
	"context"
	"encoding/base64"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/problems"
)

// maxPage is the most rows of one page, as of a search.
const maxPage = 500

type resolvedRequest struct {
	// Since asks for what came to be listed at this time or later, and is no earlier than the application's start.
	Since  time.Time `json:"since"`
	Cursor string    `json:"cursor"`
	Limit  int       `json:"limit"`
}

func (r *resolvedRequest) check() error {
	if r.Limit < 0 || len(r.Cursor) > maxIDBytes {
		return errInvalid()
	}
	return nil
}

// Resolved is one problem that resolved. Its row has no state: it is in the list no more.
type Resolved struct {
	Row Row `json:"row"`
	// At is when it resolved, and where After is set the latest it can have: it was last seen open at After.
	At    time.Time `json:"at"`
	After time.Time `json:"after,omitzero"`
	Times int       `json:"times"`
}

// Gap is a time in which a connection was not read. To is absent while it lasts.
type Gap struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to,omitzero"`
	Why  string    `json:"why"`
}

// ConnectionGaps are the gaps of one connection, the oldest first.
type ConnectionGaps struct {
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
	Gaps       []Gap  `json:"gaps"`
}

// ResolvedAnswer is one page of what resolved, the latest first, and the gaps of the same time.
type ResolvedAnswer struct {
	Rows []Resolved `json:"rows"`
	// Cursor asks for the next page, and is empty on the last.
	Cursor string `json:"cursor"`
	Total  int    `json:"total"`
	// Since is what Rows and Gaps are from.
	Since    time.Time        `json:"since"`
	Gaps     []ConnectionGaps `json:"gaps"`
	Revision uint64           `json:"revision"`
}

// place is where an entry stands in the order: the latest first, and by id where two are of one time.
type place struct {
	at int64
	id string
}

func (p place) compare(other place) int {
	return cmp.Or(cmp.Compare(other.at, p.at), cmp.Compare(p.id, other.id))
}

func (p place) cursor() string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(p.at, 10) + " " + p.id))
}

func placeOf(cursor string) (place, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return place{}, errInvalid()
	}
	at, id, _ := strings.Cut(string(decoded), " ")
	nanos, err := strconv.ParseInt(at, 10, 64)
	if err != nil {
		return place{}, errInvalid()
	}
	return place{nanos, id}, nil
}

// Resolved answers one page of what has resolved.
func (s *Service) Resolved(ctx context.Context, encoded string) (*ResolvedAnswer, error) {
	var in resolvedRequest
	if _, err := s.admit(ctx, encoded, maxRequestBytes, &in); err != nil {
		return nil, err
	}
	var after *place
	if in.Cursor != "" {
		from, err := placeOf(in.Cursor)
		if err != nil {
			return nil, err
		}
		after = &from
	}
	since := s.started
	if in.Since.After(since) {
		since = in.Since
	}
	limit := in.Limit
	if limit == 0 || limit > maxPage {
		limit = maxPage
	}
	entries, revision := s.config.Registry.Resolved(since)
	type placed struct {
		place
		entry *problems.Resolved
	}
	ordered := make([]placed, len(entries))
	for i, entry := range entries {
		ordered[i] = placed{place{entry.At.UnixNano(), idOf(entry.Record)}, entry}
	}
	slices.SortFunc(ordered, func(a, b placed) int { return a.compare(b.place) })
	answer := &ResolvedAnswer{
		Rows: []Resolved{}, Cursor: "", Total: len(ordered), Since: since, Gaps: s.gaps(since), Revision: revision,
	}
	var last place
	for _, one := range ordered {
		if after != nil && one.compare(*after) <= 0 {
			continue
		}
		if len(answer.Rows) == limit {
			answer.Cursor = last.cursor()
			break
		}
		row := rowOf(one.entry.Record)
		row.State = ""
		answer.Rows = append(answer.Rows, Resolved{Row: row, At: one.entry.At, After: one.entry.After, Times: one.entry.Times})
		last = one.place
	}
	return answer, nil
}

// gaps are the times since since in which a connection that was read before was not. What was never read since the
// application started has no gap to say: the whole answer is from that start.
func (s *Service) gaps(since time.Time) []ConnectionGaps {
	out := []ConnectionGaps{}
	for of, gaps := range s.config.Registry.Gaps(since) {
		one := ConnectionGaps{Plugin: of.Plugin, Connection: of.ID, Gaps: nil}
		for _, g := range gaps {
			if g.Why != problems.NotStarted {
				one.Gaps = append(one.Gaps, Gap{From: g.From, To: g.To, Why: string(g.Why)})
			}
		}
		if len(one.Gaps) != 0 {
			out = append(out, one)
		}
	}
	slices.SortFunc(out, func(a, b ConnectionGaps) int {
		return cmp.Or(cmp.Compare(a.Plugin, b.Plugin), cmp.Compare(a.Connection, b.Connection))
	})
	return out
}
