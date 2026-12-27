// Package history is the window service of what resolved. It is a service of its own so that a window loads its
// bindings only where there is something to read. It serves as the open list does: alerts and the states of connections
// stay readable while their connection is off.
package history

import (
	"cmp"
	"context"
	"encoding/base64"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/omniview/backend/pkg/problems/desktop"
)

// Service is the Wails service of what resolved.
type Service struct {
	registry *problems.Registry
	windows  desktop.Windows
	host     desktop.Host
	// started is when the service was made, with the application: nothing that resolved is older.
	started time.Time
}

// New returns the service over the list.
func New(registry *problems.Registry, windows desktop.Windows, host desktop.Host) *Service {
	return &Service{registry: registry, windows: windows, host: host, started: time.Now()}
}

func (s *Service) admit(ctx context.Context, encoded string, in *resolvedRequest) error {
	if _, err := desktop.Admit(ctx, s.windows, encoded, in); err != nil {
		return err
	}
	return in.check()
}

// maxCursorBytes is the longest cursor: a time and the id of a row.
const maxCursorBytes = 8 << 10

// maxPage is the most rows of one page, as of a search, and maxPageGaps the most gaps of one, over all connections.
const (
	maxPage     = 500
	maxPageGaps = 500
)

type resolvedRequest struct {
	// Since asks for what came to be listed at this time or later, and is no earlier than the application's start.
	Since  time.Time `json:"since"`
	Cursor string    `json:"cursor"`
	Limit  int       `json:"limit"`
}

func (r *resolvedRequest) check() error {
	if r.Limit < 0 || len(r.Cursor) > maxCursorBytes {
		return desktop.Refused()
	}
	return nil
}

// Resolved is one problem that resolved. Its row has no state: it is in the list no more.
type Resolved struct {
	Row desktop.Row `json:"row"`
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
		return place{}, desktop.Refused()
	}
	at, id, _ := strings.Cut(string(decoded), " ")
	nanos, err := strconv.ParseInt(at, 10, 64)
	if err != nil {
		return place{}, desktop.Refused()
	}
	return place{nanos, id}, nil
}

// Resolved answers one page of what has resolved.
func (s *Service) Resolved(ctx context.Context, encoded string) (*ResolvedAnswer, error) {
	var in resolvedRequest
	if err := s.admit(ctx, encoded, &in); err != nil {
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
	entries, revision := s.registry.Resolved(since)
	type placed struct {
		place
		line problems.ResolvedGroup
	}
	// What the open list would not serve now is not served here: the rows come back when it does.
	access := desktop.AccessOf(s.host)
	served := slices.DeleteFunc(entries, func(entry *problems.Resolved) bool { return !access.Record(entry.Record) })
	lines := problems.Grouped(served, access.Record)
	ordered := make([]placed, len(lines))
	for i, line := range lines {
		id := desktop.RowOf(line.Record).ID
		if line.Thing != nil {
			// A thing can have resolved more than once: each time is a row. No id of a problem holds a colon.
			id = "thing:" + id + ":" + strconv.FormatInt(line.At.UnixNano(), 10)
		}
		ordered[i] = placed{place{line.At.UnixNano(), id}, line}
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
		row := desktop.RowOf(one.line.Record)
		row.State, row.Under = "", one.line.Under
		if thing := one.line.Thing; thing != nil {
			row.ID, row.Thing = one.id, &desktop.RowThing{TypeName: thing.TypeName, State: thing.State}
		}
		answer.Rows = append(answer.Rows, Resolved{Row: row, At: one.line.At, After: one.line.After, Times: one.line.Times})
		last = one.place
	}
	return answer, nil
}

// gaps are the times since since in which a connection that was read before was not. What was never read since the
// application started has no gap to say: the whole answer is from that start.
func (s *Service) gaps(since time.Time) []ConnectionGaps {
	out := []ConnectionGaps{}
	for of, gaps := range s.registry.Lines(since) {
		one := ConnectionGaps{Plugin: of.Plugin, Connection: of.ID, Gaps: nil}
		for _, g := range gaps {
			one.Gaps = append(one.Gaps, Gap{From: g.From, To: g.To, Why: string(g.Why)})
		}
		out = append(out, one)
	}
	slices.SortFunc(out, func(a, b ConnectionGaps) int {
		return cmp.Or(cmp.Compare(a.Plugin, b.Plugin), cmp.Compare(a.Connection, b.Connection))
	})
	return latest(out)
}

// latest keeps maxPageGaps gaps over all connections: those that still last, then those that began last.
func latest(all []ConnectionGaps) []ConnectionGaps {
	var held []Gap
	for _, one := range all {
		held = append(held, one.Gaps...)
	}
	if len(held) <= maxPageGaps {
		return all
	}
	slices.SortFunc(held, before)
	last, out := held[maxPageGaps-1], []ConnectionGaps{}
	kept := 0
	for _, one := range all {
		one.Gaps = slices.DeleteFunc(one.Gaps, func(g Gap) bool { return before(g, last) > 0 })
		// Gaps that began at one time may be more than there is room for.
		one.Gaps = one.Gaps[:min(len(one.Gaps), maxPageGaps-kept)]
		if len(one.Gaps) != 0 {
			kept += len(one.Gaps)
			out = append(out, one)
		}
	}
	return out
}

// before orders the gaps by which is kept first.
func before(a, b Gap) int {
	if a.To.IsZero() != b.To.IsZero() {
		if a.To.IsZero() {
			return -1
		}
		return 1
	}
	return b.From.Compare(a.From)
}
