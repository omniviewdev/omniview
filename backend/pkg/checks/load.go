package checks

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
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
	packs, issues := bounded(packs)
	issues = append(issues, unsupported(plugin, packs)...)
	loaded, more := compile(plugin, packs)
	issues = append(issues, more...)
	l.mu.Lock()
	defer l.mu.Unlock()
	previous := l.byPlugin[plugin]
	kept := loaded[:0]
	for _, one := range loaded {
		id := one.Data().ID
		if holder := l.holder(id, plugin); holder != "" {
			issues = append(issues, check.Issue{
				Check: labelOf(plugin, packs, id), Field: "id",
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

// computable says the engine can compute what the check declares it reads. It has nothing that computes a binding, so a
// check that declares one would be unknown for good. A binding that is not of one kind is for the format to refuse.
func computable(c *check.Check) bool {
	if len(c.Bind) == 0 {
		return true
	}
	for _, binding := range c.Bind {
		if _, ok := binding.Kind(); !ok {
			return true
		}
	}
	return false
}

// unsupported is the refusals of the checks that the engine cannot compute.
func unsupported(plugin string, packs []check.Pack) []check.Issue {
	var issues []check.Issue
	for i := range packs {
		if packs[i].Schema != check.PackSchema {
			continue
		}
		for j := range packs[i].Checks {
			c := &packs[i].Checks[j]
			if computable(c) {
				continue
			}
			kinds := make(map[check.Kind]struct{})
			for _, binding := range c.Bind {
				kind, _ := binding.Kind()
				kinds[kind] = struct{}{}
			}
			label := label(ownerOf(plugin, c), c, i, j)
			for _, kind := range slices.Sorted(maps.Keys(kinds)) {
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

// labelOf is the label of the first check of the packs that has the id.
func labelOf(plugin string, packs []check.Pack, id string) string {
	for i := range packs {
		for j := range packs[i].Checks {
			if c := &packs[i].Checks[j]; c.ID == id {
				return label(ownerOf(plugin, c), c, i, j)
			}
		}
	}
	return ""
}

// compile compiles the packs of a plugin, whose checks are its own or a person's, into checks ordered by id.
func compile(plugin string, packs []check.Pack) ([]*eval.Check, []check.Issue) {
	loaded, issues := compileFor(plugin, plugin, packs)
	person := func(p check.Pack) bool {
		return slices.ContainsFunc(p.Checks, func(c check.Check) bool { return ownerOf(plugin, &c) == userOwner })
	}
	if plugin != userOwner && slices.ContainsFunc(packs, person) {
		theirs, more := compileFor(userOwner, plugin, packs)
		loaded, issues = append(loaded, theirs...), append(issues, more...)
		slices.SortFunc(loaded, func(a, b *eval.Check) int { return compareCheckID(a, b.Data().ID) })
	}
	return loaded, issues
}

// compileFor compiles the checks of one owner that the engine can compute. Every other check gives up its place to a
// placeholder, so that the evaluator holds no id for it, and the positions its issues name are those of the packs.
func compileFor(owner, plugin string, packs []check.Pack) ([]*eval.Check, []check.Issue) {
	placeholders := make(map[string]struct{})
	placeholder := func() check.Check {
		id := owner + "/zz-placeholder." + strconv.Itoa(len(placeholders))
		placeholders[id] = struct{}{}
		return check.Check{
			ID: id, Version: "1.0.0", Title: "Placeholder", Category: check.CategoryReliability, Severity: severity.Info,
			Maturity: check.MaturityStable, Target: check.Target{Provider: owner, Type: "placeholder"}, When: "false",
			Description: "", Class: "", Params: nil, Needs: nil, Bind: nil, Each: nil, Clock: "", Evidence: nil, Message: "",
			Fixes: nil, Explains: nil, SameAs: nil, Controls: nil, Skill: "", Docs: "", Tests: nil,
		}
	}
	view := slices.Clone(packs)
	for i := range view {
		// The compile of the plugin's own checks has said what is wrong with a pack as a whole.
		if view[i].Schema != check.PackSchema || len(view[i].Checks) == 0 {
			if owner != plugin {
				view[i] = check.Pack{Schema: check.PackSchema, Checks: []check.Check{placeholder()}}
			}
			continue
		}
		cloned := false
		for j := range packs[i].Checks {
			if c := &packs[i].Checks[j]; ownerOf(plugin, c) == owner && computable(c) {
				continue
			}
			if !cloned {
				view[i].Checks, cloned = slices.Clone(view[i].Checks), true
			}
			view[i].Checks[j] = placeholder()
		}
	}
	compiled, issues := eval.Compile(owner, view...)
	loaded := slices.DeleteFunc(compiled.Checks(), func(c *eval.Check) bool {
		_, held := placeholders[c.Data().ID]
		return held
	})
	return loaded, issues
}

// capped keeps the first check.MaxIssues issues and counts the rest in a last one, as check.Validate does.
func capped(issues []check.Issue) []check.Issue {
	left := 0
	kept := issues[:0]
	for _, issue := range issues {
		var counted int
		if issue.Check == "" && issue.Field == "" {
			if _, err := fmt.Sscanf(issue.Message, "and %d more", &counted); err == nil {
				left += counted
				continue
			}
		}
		if len(kept) == check.MaxIssues {
			left++
			continue
		}
		kept = append(kept, issue)
	}
	if left > 0 {
		kept = append(kept, check.Issue{Check: "", Field: "", Message: fmt.Sprintf("and %d more", left), AuthorOnly: false})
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
