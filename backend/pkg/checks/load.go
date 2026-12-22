package checks

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
)

// library is the set of loaded checks, by plugin. It is safe for concurrent use.
type library struct {
	mu       sync.RWMutex
	byPlugin map[string][]*eval.Check
}

func newLibrary() *library {
	return &library{mu: sync.RWMutex{}, byPlugin: make(map[string][]*eval.Check)}
}

// load compiles the checks of the packs of a plugin and replaces with them what the plugin had loaded. A check that
// cannot be loaded is reported and left out, and never stops the others of its pack; an issue that is AuthorOnly is
// advice about a check that is loaded. The id of a check is unique across plugins: a check whose id another plugin has
// loaded is refused. A check that is the same as the one the plugin had loaded is that one, with the programs it has
// compiled, so that a plugin that loads its pack again changes nothing.
func (l *library) load(plugin string, packs []check.Pack) []check.Issue {
	loaded, issues := compile(plugin, packs)
	l.mu.Lock()
	defer l.mu.Unlock()
	previous := l.byPlugin[plugin]
	kept := loaded[:0]
	for _, one := range loaded {
		data := one.Data()
		// The engine has nothing that computes a binding, so a check that declares one would be unknown for good.
		if len(data.Bind) > 0 {
			for _, name := range slices.Sorted(maps.Keys(data.Bind)) {
				// Validate admits a binding of exactly one kind.
				kind, _ := data.Bind[name].Kind()
				issues = append(issues, check.Issue{
					Check: data.ID, Field: "bind", Message: "unsupported binding kind " + string(kind), AuthorOnly: false,
				})
			}
			continue
		}
		if holder := l.holder(data.ID, plugin); holder != "" {
			issues = append(issues, check.Issue{
				Check: data.ID, Field: "id", Message: "the plugin " + holder + " has loaded a check with this id", AuthorOnly: false,
			})
			continue
		}
		kept = append(kept, same(previous, one))
	}
	l.byPlugin[plugin] = kept
	return issues
}

// userOwner is the owner of a check that a person wrote. The evaluator takes the checks of one owner at a time.
const userOwner = "user"

// compile compiles the packs of a plugin, whose checks are its own or a person's, into checks ordered by id.
func compile(plugin string, packs []check.Pack) ([]*eval.Check, []check.Issue) {
	own, user := byOwner(packs)
	compiled, issues := eval.Compile(plugin, own...)
	loaded := compiled.Checks()
	if len(user) > 0 {
		theirs, more := eval.Compile(userOwner, user...)
		loaded, issues = append(loaded, theirs.Checks()...), append(issues, more...)
		slices.SortFunc(loaded, func(a, b *eval.Check) int { return compareCheckID(a, b.Data().ID) })
	}
	return loaded, issues
}

// byOwner returns the packs of a plugin with the checks that a person wrote taken out, and those checks in packs of their
// own. Packs without one are returned as they are.
func byOwner(packs []check.Pack) ([]check.Pack, []check.Pack) {
	var own, user []check.Pack
	theirs := func(c check.Check) bool { return strings.HasPrefix(c.ID, userOwner+"/") }
	if !slices.ContainsFunc(packs, func(p check.Pack) bool { return slices.ContainsFunc(p.Checks, theirs) }) {
		return packs, nil
	}
	for _, pack := range packs {
		mine := check.Pack{Schema: pack.Schema, Checks: nil}
		written := check.Pack{Schema: pack.Schema, Checks: nil}
		for _, c := range pack.Checks {
			if theirs(c) && pack.Schema == check.PackSchema {
				written.Checks = append(written.Checks, c)
			} else {
				mine.Checks = append(mine.Checks, c)
			}
		}
		own = append(own, mine)
		if len(written.Checks) > 0 {
			user = append(user, written)
		}
	}
	return own, user
}

func compareCheckID(c *eval.Check, id string) int { return strings.Compare(c.Data().ID, id) }

// same returns the check of previous, which is ordered by id, that has the same id and the same data as one, or one.
func same(previous []*eval.Check, one *eval.Check) *eval.Check {
	data := one.Data()
	at, found := slices.BinarySearchFunc(previous, data.ID, compareCheckID)
	if found && reflect.DeepEqual(previous[at].Data(), data) {
		return previous[at]
	}
	return one
}

// holder is the plugin, other than plugin, that has loaded a check with the id,
// or the empty text.
func (l *library) holder(id, plugin string) string {
	for _, other := range slices.Sorted(maps.Keys(l.byPlugin)) {
		if other == plugin {
			continue
		}
		if _, found := slices.BinarySearchFunc(l.byPlugin[other], id, compareCheckID); found {
			return other
		}
	}
	return ""
}

// checks returns every loaded check, ordered by id.
func (l *library) checks() []*eval.Check {
	l.mu.RLock()
	defer l.mu.RUnlock()
	var all []*eval.Check
	for _, plugin := range slices.Sorted(maps.Keys(l.byPlugin)) {
		all = append(all, l.byPlugin[plugin]...)
	}
	slices.SortFunc(all, func(a, b *eval.Check) int { return compareCheckID(a, b.Data().ID) })
	return all
}
