// Package query reads a search of the problems list and answers it. The grammar is in docs/problems/SEARCH.md.
package query

import (
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/omniview/backend/pkg/querylex"
	"github.com/omniviewdev/omniview/backend/pkg/textfold"
)

// The bounds of a query.
const (
	maxQueryBytes = 2048
	maxTerms      = 32
)

// The errors of a search. Their texts hold no value of a query.
var (
	ErrTooLong  = errors.New("the query is too long")
	ErrTerms    = errors.New("the query has too many terms")
	ErrSyntax   = errors.New("the query cannot be read")
	ErrCursor   = errors.New("the cursor is not one of a search")
	ErrNoAccess = errors.New("a search needs the rules of what its caller sees")
)

// UnknownKeyError is a key that the search does not have.
type UnknownKeyError struct{ Key string }

func (e *UnknownKeyError) Error() string {
	return "there is no search key " + e.Key + "; text with a colon needs quotes"
}

// ValueError is a value that a key does not take.
type ValueError struct{ Key string }

// Error says what the key takes, and nothing of what was given.
func (e *ValueError) Error() string {
	const comparisons = ", after >=, >, <=, < or nothing"
	switch e.Key {
	case "is":
		return "is takes open, suppressed, resolving, snoozed, stale, unknown, flapping, root, symptom or note"
	case keySeverity:
		return "severity takes trace, debug, info, warning, error or fatal" + comparisons
	case keyCount:
		return "count takes a number" + comparisons
	case keySince, keyUntil:
		return e.Key + " takes a time, a date or how long ago as 30m, 3h, 2d or 1w"
	default:
		return e.Key + " takes a value"
	}
}

// pred says one thing of a record.
type pred func(*problems.Record) bool

// causal says one thing of what a record is linked to.
type causal func(*problems.Record, *problems.Causes) bool

// Query is a search as read: every one of all holds, one of each group, and none of the excluded.
type Query struct {
	// Fold makes one row of the problems of one check that are about things of one owner. Group asks for the members of
	// one such row, by the [problems.Record.Group] of its members, for the problems under a cause, by the
	// [problems.Group.ID], or for one such row under a cause, by the [Fold.Group] of that row, which also holds only the
	// members that are there. AsOf is the revision that the list was first asked for: a link that was made after it moves
	// no problem that was listed by then, and zero is the list now. No text of a query says any of them.
	Fold  bool
	Group string
	AsOf  uint64
	// Causes counts the problems under a cause with it. A window that does not ask for this has every problem as a
	// row of its own.
	Causes bool
	// Whole answers every row at once, whatever limit is asked for: for who arranges the rows anew.
	Whole bool
	// Shown is what the list that is asked for again has had as rows, which stay rows. It is filled as it is read, and
	// is nil where nothing is remembered.
	Shown *Shown

	all, none []pred
	groups    map[string][]pred
	// The terms of causes: every one of linked holds, none of unlinked, and one of by where there is any.
	linked, unlinked, by []causal
	// losses says of which sources the records that the list left out are counted: of all where it is nil.
	losses func(problems.Source) bool
}

// everything says that the query has no term.
func (q *Query) everything() bool {
	return len(q.all)+len(q.none)+len(q.groups) == 0 && !q.causal()
}

// causal says that a term asks what is linked.
func (q *Query) causal() bool { return len(q.linked)+len(q.unlinked)+len(q.by) > 0 }

// matchCauses says whether the terms of causes hold of a record.
func (q *Query) matchCauses(record *problems.Record, causes *problems.Causes) bool {
	for _, term := range q.linked {
		if !term(record, causes) {
			return false
		}
	}
	for _, term := range q.unlinked {
		if term(record, causes) {
			return false
		}
	}
	return len(q.by) == 0 || slices.ContainsFunc(q.by, func(term causal) bool { return term(record, causes) })
}

// causalTerm is the term of a key that asks what is linked, or false for another key.
func causalTerm(key, value string) (causal, bool, error) {
	switch strings.ToLower(key) {
	case "is":
		switch strings.ToLower(value) {
		case "root":
			return func(r *problems.Record, c *problems.Causes) bool { return c.Root(r) }, true, nil
		case "symptom":
			return func(r *problems.Record, c *problems.Causes) bool { return c.Symptom(r) }, true, nil
		}
	case keyCausedBy:
		word := textfold.Fold(value)
		if word == "" {
			return nil, true, &ValueError{Key: keyCausedBy}
		}
		of := func(cause *problems.Record) bool { return strings.Contains(cause.Target, word) }
		return func(r *problems.Record, c *problems.Causes) bool { return c.By(word, r, of) }, true, nil
	}
	return nil, false, nil
}

// The longest label that is read as a key, and the longest name of a label or a dimension after its prefix: a longer
// "a:b" is a word.
const (
	maxKeyBytes   = 64
	maxLabelBytes = 128
)

// labelled says that a label reads as a key: a letter, then letters, digits, dots, dashes and underscores.
func labelled(label string) bool {
	limit := maxKeyBytes
	for _, prefix := range [...]string{scopePrefix, labelPrefix} {
		if len(label) > len(prefix) && strings.EqualFold(label[:len(prefix)], prefix) {
			limit = len(prefix) + maxLabelBytes
		}
	}
	if label == "" || len(label) > limit {
		return false
	}
	const lower = 'a' - 'A'
	for i := range len(label) {
		c := label[i] | lower
		letter := c >= 'a' && c <= 'z'
		if !letter && (i == 0 || !strings.ContainsRune("0123456789.-_", rune(label[i]))) {
			return false
		}
	}
	return true
}

// Parse reads text. Durations of since and until are counted back from now, and a date is a day of zone, the person's.
func Parse(text string, now time.Time, zone *time.Location) (Query, error) {
	out := Query{all: nil, none: nil, groups: map[string][]pred{}}
	if zone == nil {
		zone = time.UTC
	}
	if len(text) > maxQueryBytes {
		return out, ErrTooLong
	}
	control := func(r rune) bool { return unicode.IsControl(r) && !unicode.IsSpace(r) }
	if !utf8.ValidString(text) || strings.ContainsFunc(text, control) {
		return out, ErrSyntax
	}
	terms := 0
	for rest := text; strings.TrimSpace(rest) != ""; {
		atom, next, ok := querylex.Next(rest, labelled, true)
		if !ok {
			return out, ErrSyntax
		}
		rest = next
		if terms++; terms > maxTerms {
			return out, ErrTerms
		}
		if err := out.add(atom, now, zone); err != nil {
			return out, err
		}
	}
	return out, nil
}

// add takes one atom into the query.
func (q *Query) add(atom querylex.Atom, now time.Time, zone *time.Location) error {
	if atom.Key == "" {
		word := textfold.Fold(atom.Value)
		if word != "" {
			q.take("", atom.Negated, func(r *problems.Record) bool { return strings.Contains(r.Words, word) })
		}
		return nil
	}
	if term, ok, err := causalTerm(atom.Key, atom.Value); ok {
		switch {
		case err != nil:
			return err
		case atom.Negated:
			q.unlinked = append(q.unlinked, term)
		case strings.EqualFold(atom.Key, keyCausedBy):
			q.by = append(q.by, term)
		default:
			q.linked = append(q.linked, term)
		}
		return nil
	}
	term, group, err := compile(atom.Key, atom.Value, now, zone)
	if err != nil {
		return err
	}
	q.take(group, atom.Negated, term)
	return nil
}

// take files a term: of a group, of which one is to hold, or alone, in which case it is to hold itself.
func (q *Query) take(group string, negated bool, term pred) {
	switch {
	case negated:
		q.none = append(q.none, term)
	case group == "":
		q.all = append(q.all, term)
	default:
		q.groups[group] = append(q.groups[group], term)
	}
}

// Match says whether record is one the query asks for.
func (q Query) Match(record *problems.Record) bool {
	for _, term := range q.all {
		if !term(record) {
			return false
		}
	}
	for _, term := range q.none {
		if term(record) {
			return false
		}
	}
	for _, group := range q.groups {
		if !slices.ContainsFunc(group, func(term pred) bool { return term(record) }) {
			return false
		}
	}
	return true
}
