package checks

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

// library is the set of loaded checks, by plugin. It is safe for concurrent use.
type library struct {
	// kinds are the kinds of binding that the port of the engine answers.
	kinds    []check.Kind
	mu       sync.RWMutex
	byPlugin map[string][]*eval.Check
}

func newLibrary(kinds ...check.Kind) *library {
	return &library{kinds: slices.Clone(kinds), mu: sync.RWMutex{}, byPlugin: make(map[string][]*eval.Check)}
}

// load compiles the checks of the packs of a plugin and replaces with them what the plugin had loaded. A check that
// cannot be loaded is reported and left out, and never stops the others of its pack; an issue that is AuthorOnly is
// advice about a check that is loaded. The id of a check is unique across plugins: a check whose id another plugin has
// loaded is refused. A check that is the same as the one the plugin had loaded is that one, with the programs it has
// compiled, so that a plugin that loads its pack again changes nothing.
func (l *library) load(plugin string, packs []check.Pack) []check.Issue {
	packs, issues := bounded(packs)
	issues = append(issues, unsupported(plugin, packs, l.kinds)...)
	loaded, more := compile(plugin, packs, l.kinds)
	issues = append(issues, more...)
	loaded, more = readable(plugin, packs, loaded, l.kinds)
	issues = append(issues, more...)
	l.mu.Lock()
	defer l.mu.Unlock()
	previous := l.byPlugin[plugin]
	kept := loaded[:0]
	for _, one := range loaded {
		data := one.Data()
		if holder := l.holder(data.ID, plugin); holder != "" {
			issues = append(issues, check.Issue{
				Check: labelOf(plugin, packs, data, l.kinds), Field: "id",
				Message: "the plugin " + holder + " has loaded a check with this id", AuthorOnly: false,
			})
			continue
		}
		kept = append(kept, same(previous, one))
	}
	l.byPlugin[plugin] = kept
	return capped(issues)
}

// userOwner is the owner of a check that a person wrote. The evaluator takes the checks of one owner at a time.
const userOwner = "user"

// bounded cuts the packs of a plugin to what a set and a pack hold, before anything else reads them.
func bounded(packs []check.Pack) ([]check.Pack, []check.Issue) {
	var issues []check.Issue
	refuse := func(field, message string) {
		issues = append(issues, check.Issue{Check: "", Field: field, Message: message, AuthorOnly: false})
	}
	if len(packs) > config.MaxCheckPacks {
		refuse("packs", fmt.Sprintf("a set has at most %d packs", config.MaxCheckPacks))
		packs = packs[:config.MaxCheckPacks]
	}
	cloned := false
	for i := range packs {
		if len(packs[i].Checks) <= check.MaxChecksPerPack {
			continue
		}
		if !cloned {
			packs, cloned = slices.Clone(packs), true
		}
		refuse(fmt.Sprintf("packs[%d].checks", i), fmt.Sprintf("a pack has at most %d checks", check.MaxChecksPerPack))
		packs[i].Checks = packs[i].Checks[:check.MaxChecksPerPack]
	}
	return packs, issues
}

func ownerOf(plugin string, c *check.Check) string {
	if strings.HasPrefix(c.ID, userOwner+"/") {
		return userOwner
	}
	return plugin
}

// computable says the engine can compute what the check declares it reads: every binding of it is of one of the kinds
// that the port answers. A check with another kind would be unknown for good. A binding that is not of one kind is for
// the format to refuse.
func computable(c *check.Check, kinds []check.Kind) bool {
	answered := true
	for name, binding := range c.Bind {
		kind, ok := binding.Kind()
		if !ok {
			return true
		}
		answered = answered && (slices.Contains(kinds, kind) || explaining(c, name, kind))
	}
	return answered
}

// explaining says that a binding is one that the explains of its check reach their findings by. No port answers it: the
// linker reads it, where nothing else uses it (see readable).
func explaining(c *check.Check, name string, kind check.Kind) bool {
	return kind == check.KindRelated && slices.ContainsFunc(c.Explains, func(e check.Explain) bool { return e.Via == name })
}

// readable drops the checks of loaded that have a related binding in their verdict where the port answers none: whether
// one does only the compiled check says.
func readable(plugin string, packs []check.Pack, loaded []*eval.Check, kinds []check.Kind) ([]*eval.Check, []check.Issue) {
	if slices.Contains(kinds, check.KindRelated) {
		return loaded, nil
	}
	var issues []check.Issue
	decides := func(read eval.Read) bool {
		kind, _ := read.Binding.Kind()
		return kind == check.KindRelated && !read.LinkOnly
	}
	kept := slices.DeleteFunc(loaded, func(c *eval.Check) bool {
		if !slices.ContainsFunc(c.Reads(eval.Params{}), decides) {
			return false
		}
		issues = append(issues, check.Issue{
			Check: labelOf(plugin, packs, c.Data(), kinds), Field: "bind",
			Message: "unsupported binding kind " + string(check.KindRelated), AuthorOnly: false,
		})
		return true
	})
	return kept, issues
}

// unsupported is the refusals of the checks that the engine cannot compute.
func unsupported(plugin string, packs []check.Pack, kinds []check.Kind) []check.Issue {
	var issues []check.Issue
	for i := range packs {
		if packs[i].Schema != check.PackSchema {
			continue
		}
		for j := range packs[i].Checks {
			c := &packs[i].Checks[j]
			if computable(c, kinds) {
				continue
			}
			refused := make(map[check.Kind]struct{})
			for name, binding := range c.Bind {
				if kind, _ := binding.Kind(); !slices.Contains(kinds, kind) && !explaining(c, name, kind) {
					refused[kind] = struct{}{}
				}
			}
			label := label(ownerOf(plugin, c), c, i, j)
			for _, kind := range slices.Sorted(maps.Keys(refused)) {
				issues = append(issues, check.Issue{
					Check: label, Field: "bind", Message: "unsupported binding kind " + string(kind), AuthorOnly: false,
				})
			}
		}
	}
	return issues
}

// label is what an issue of the check at a position calls it, as check.Validate does: its id when the id is well formed,
// and its position otherwise.
func label(owner string, c *check.Check, pack, at int) string {
	alone := check.Pack{Schema: check.PackSchema, Checks: []check.Check{*c}}
	for _, issue := range check.Validate(owner, alone) {
		if issue.Check == "packs[0].checks[0]" {
			return fmt.Sprintf("packs[%d].checks[%d]", pack, at)
		}
		if issue.Check != "" {
			return issue.Check
		}
	}
	return c.ID
}

// labelOf is the label of the check of the packs that was compiled to data: the first that the engine can compute and
// that is it, not only one of its id. An earlier check of the id was left out, or refused and so differs.
func labelOf(plugin string, packs []check.Pack, data check.Check, kinds []check.Kind) string {
	for i := range packs {
		if packs[i].Schema != check.PackSchema {
			continue
		}
		for j := range packs[i].Checks {
			if c := &packs[i].Checks[j]; computable(c, kinds) && reflect.DeepEqual(*c, data) {
				return label(ownerOf(plugin, c), c, i, j)
			}
		}
	}
	return ""
}

// compile compiles the packs of a plugin, whose checks are its own or a person's, into checks ordered by id.
func compile(plugin string, packs []check.Pack, kinds []check.Kind) ([]*eval.Check, []check.Issue) {
	loaded, issues := compileFor(plugin, plugin, packs, kinds)
	if plugin == userOwner {
		return loaded, issues
	}
	theirs, more := compileFor(userOwner, plugin, packs, kinds)
	if len(theirs) > 0 {
		loaded = append(loaded, theirs...)
		slices.SortFunc(loaded, func(a, b *eval.Check) int { return compareCheckID(a, b.Data().ID) })
	}
	return loaded, append(issues, more...)
}

// origin is where a pack of a compile is among the packs of the plugin, and where its checks are in that pack: checks is
// nil for a pack that is compiled whole.
type origin struct {
	pack   int
	checks []int
}

// compileFor compiles the checks of one owner that the engine can compute, and nothing besides, so that no check that is
// left out holds an id. The positions that the issues name are those of the packs of the plugin.
func compileFor(owner, plugin string, packs []check.Pack, kinds []check.Kind) ([]*eval.Check, []check.Issue) {
	var view []check.Pack
	var origins []origin
	for i := range packs {
		pack := packs[i]
		// The compile of the plugin's own checks says what is wrong with a pack as a whole.
		if pack.Schema != check.PackSchema || len(pack.Checks) == 0 {
			if owner == plugin {
				view, origins = append(view, pack), append(origins, origin{pack: i, checks: nil})
			}
			continue
		}
		kept, at := pick(owner, plugin, pack.Checks, kinds)
		if len(kept) == 0 {
			continue
		}
		pack.Checks = kept
		view, origins = append(view, pack), append(origins, origin{pack: i, checks: at})
	}
	if len(view) == 0 {
		return nil, nil
	}
	compiled, issues := eval.Compile(owner, view...)
	for i := range issues {
		restore(&issues[i], origins)
	}
	return compiled.Checks(), issues
}

// pick returns the checks of a pack that are of an owner and that the engine can compute, and where each is in the pack:
// nil when they are all of the pack's, which is then returned as it is.
func pick(owner, plugin string, checks []check.Check, kinds []check.Kind) ([]check.Check, []int) {
	at := make([]int, 0, len(checks))
	for j := range checks {
		if c := &checks[j]; ownerOf(plugin, c) == owner && computable(c, kinds) {
			at = append(at, j)
		}
	}
	if len(at) == len(checks) {
		return checks, nil
	}
	kept := make([]check.Check, len(at))
	for k, j := range at {
		kept[k] = checks[j]
	}
	return kept, at
}

// restore rewrites the positions an issue of a compile names into those of the packs of the plugin. A well formed id has
// no bracket, so none is taken for a position.
func restore(issue *check.Issue, origins []origin) {
	var pack, at int
	if _, err := fmt.Sscanf(issue.Check, "packs[%d].checks[%d]", &pack, &at); err == nil {
		from := origins[pack]
		if from.checks != nil {
			at = from.checks[at]
		}
		issue.Check = fmt.Sprintf("packs[%d].checks[%d]", from.pack, at)
	}
	if _, err := fmt.Sscanf(issue.Field, "packs[%d]", &pack); err == nil {
		_, field, _ := strings.Cut(issue.Field, "]")
		issue.Field = fmt.Sprintf("packs[%d]%s", origins[pack].pack, field)
	}
}

// capped keeps the first check.MaxIssues issues and counts the rest in a last one, as check.Validate does: it is advice
// when every issue it counts is.
func capped(issues []check.Issue) []check.Issue {
	left, advice := 0, true
	kept := issues[:0]
	for _, issue := range issues {
		counted := 1
		summary := false
		if issue.Check == "" && issue.Field == "" {
			_, err := fmt.Sscanf(issue.Message, "and %d more", &counted)
			summary = err == nil
		}
		if !summary && len(kept) < check.MaxIssues {
			kept = append(kept, issue)
			continue
		}
		left, advice = left+counted, advice && issue.AuthorOnly
	}
	if left > 0 {
		kept = append(kept, check.Issue{Check: "", Field: "", Message: fmt.Sprintf("and %d more", left), AuthorOnly: advice})
	}
	return kept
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

// find returns the loaded check of an id, or nil.
func (l *library) find(id string) *eval.Check {
	l.mu.RLock()
	defer l.mu.RUnlock()
	for _, loaded := range l.byPlugin {
		if at, found := slices.BinarySearchFunc(loaded, id, compareCheckID); found {
			return loaded[at]
		}
	}
	return nil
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
