// Package rail keeps the order of the window's rail: the place of every plugin among the others, as the person arranged it, and the plugins they took off the
// rail. The host owns the order, so it is one for every window and the same on every run; a window only draws what it is told.
//
// The rules, all of them here and none of them in a window:
//
//   - A plugin the order does not hold yet is placed after every plugin it does hold. Several that arrive together are placed in the order they were installed in
//     (a plugin with no known time first, then by id), so the same plugins give the same order whichever way the host happens to list them.
//   - A plugin that goes away keeps its place, so one that is being updated or reinstalled, and one that comes back later, is where the person left it. The places
//     of plugins that are gone are kept up to a limit (MaxRemembered): the oldest are forgotten first.
//   - The person moves a plugin to the place before another, or to the end, and takes it off the rail or puts it back. A plugin that is off the rail keeps its place.
package rail

import (
	"errors"
	"slices"
	"strings"
	"time"
)

// MaxRemembered is how many plugins that are not installed keep their place in the order. Each one is a few dozen bytes: the limit only stops an order that
// is rewritten again and again from growing for ever.
const MaxRemembered = 64

// ErrUnknown is answered when a move or a change of visibility names a plugin the order does not hold.
var ErrUnknown = errors.New("the rail holds no place for that plugin")

// Entry is the place of one plugin on the rail.
type Entry struct {
	// ID is the plugin's id.
	ID string `json:"id"`
	// Hidden is set when the person took the plugin off the rail: the window does not draw its entry there, and lists it in the rail's overflow menu.
	Hidden bool `json:"hidden"`
}

// Layout is the rail: the plugins the host has placed, in the order the rail draws them. It lists plugins that are not installed now as well, so that a plugin
// that is being updated finds its place again. A window draws an entry for the plugins it has an interface of and ignores the others.
type Layout struct {
	Entries []Entry `json:"entries"`
}

// Candidate is a plugin the rail may place: what the host knows of an installed plugin.
type Candidate struct {
	// ID is the plugin's id.
	ID string
	// InstalledAt is when the plugin was installed, zero when that is not known.
	InstalledAt time.Time
}

// arrivals orders the candidates the order does not hold: by the time they were installed (none known first), then by id, compared as plain text so that
// no locale moves one.
func arrivals(candidates []Candidate, held map[string]struct{}) []Candidate {
	fresh := make([]Candidate, 0, len(candidates))
	seen := make(map[string]struct{}, len(candidates))
	for _, candidate := range candidates {
		if candidate.ID == "" {
			continue
		}
		if _, ok := held[candidate.ID]; ok {
			continue
		}
		if _, ok := seen[candidate.ID]; ok {
			continue
		}
		seen[candidate.ID] = struct{}{}
		fresh = append(fresh, candidate)
	}
	slices.SortFunc(fresh, func(a, b Candidate) int {
		if byTime := a.InstalledAt.Compare(b.InstalledAt); byTime != 0 {
			return byTime
		}
		return strings.Compare(a.ID, b.ID)
	})
	return fresh
}

func indexOf(order []Entry, id string) int {
	return slices.IndexFunc(order, func(entry Entry) bool { return entry.ID == id })
}

// extended is the order with the candidates it does not hold placed after it, and with the places of plugins that are gone beyond MaxRemembered forgotten,
// the earliest in the order first.
func extended(order []Entry, candidates []Candidate) []Entry {
	held := make(map[string]struct{}, len(order)+len(candidates))
	for _, entry := range order {
		held[entry.ID] = struct{}{}
	}
	next := slices.Clone(order)
	for _, arrival := range arrivals(candidates, held) {
		next = append(next, Entry{ID: arrival.ID, Hidden: false})
	}

	present := make(map[string]struct{}, len(candidates))
	for _, candidate := range candidates {
		present[candidate.ID] = struct{}{}
	}
	gone := 0
	for _, entry := range next {
		if _, ok := present[entry.ID]; !ok {
			gone++
		}
	}
	forget := gone - MaxRemembered
	if forget <= 0 {
		return next
	}

	kept := make([]Entry, 0, len(next)-forget)
	for _, entry := range next {
		if _, ok := present[entry.ID]; !ok && forget > 0 {
			forget--
			continue
		}
		kept = append(kept, entry)
	}
	return kept
}

// moved is the order with `id` placed before `before`, or last when `before` is empty. An order that already has it there is returned as it is.
func moved(order []Entry, id, before string) ([]Entry, error) {
	from := indexOf(order, id)
	if from < 0 || (before != "" && indexOf(order, before) < 0) {
		return nil, ErrUnknown
	}
	if id == before {
		return order, nil
	}
	rest := slices.Delete(slices.Clone(order), from, from+1)
	at := len(rest)
	if before != "" {
		at = indexOf(rest, before)
	}
	next := slices.Insert(rest, at, order[from])
	if slices.Equal(next, order) {
		return order, nil
	}
	return next, nil
}

// shown is the order with the visibility of `id` set. An order that already has it so is returned as it is.
func shown(order []Entry, id string, hidden bool) ([]Entry, error) {
	at := indexOf(order, id)
	if at < 0 {
		return nil, ErrUnknown
	}
	if order[at].Hidden == hidden {
		return order, nil
	}
	next := slices.Clone(order)
	next[at].Hidden = hidden
	return next, nil
}

// same reports whether two orders are one: the same places, the same visibility.
func same(a, b []Entry) bool {
	return slices.Equal(a, b)
}
