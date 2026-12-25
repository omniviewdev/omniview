package actions

import (
	"slices"
	"strconv"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The list the question draws of a write. It says what the change list of the write says, field by field: every map and list that is set whole is followed
// into, the items of a list stand by their names, and a plain string reads as it is. A path of it names an item, so it is for reading and addresses nothing.

// words is that list of a write. What it does not list it counts, and the question then carries the change list as well.
func (w applyWrite) words(plan ApplyPlan) applyDiff {
	var diff applyDiff
	diff.readable, diff.sensitive = true, plan.Sensitive
	if w.sent.Patch != nil {
		diff.patch(w.sent.Patch, plan.Privacy)
	} else {
		diff.walk("", plan.Privacy, plan.Stored, w.sent.Input)
	}
	return diff
}

// serverWords is that list of what the server would store instead of what was asked for.
func (plan ApplyPlan) serverWords(asked, would resourcev2.Value) applyDiff {
	var diff applyDiff
	diff.readable, diff.sensitive, diff.server = true, plan.Sensitive, true
	diff.walk("", plan.Privacy, asked, would)
	return diff
}

// declare holds the path where its last segment is a field of the type.
func (d *applyDiff) declare(path string, scope ApplyScope, segment string) {
	if !d.readable || scope == nil || !scope.Declares(segment) {
		return
	}
	if d.declared == nil {
		d.declared = map[string]bool{}
	}
	d.declared[path] = true
}

// rows is the list as the question carries it, each row with the places on its path that are fields of the type.
func (d *applyDiff) rows() []access.Change {
	rows := applyRows(d.changes)
	for i := range rows {
		path := rows[i].Path
		for at, end := 0, 1; end <= len(path) && path != ""; end++ {
			if end < len(path) && path[end] != '/' {
				continue
			}
			if d.declared[path[:end]] {
				rows[i].Fields = append(rows[i].Fields, at)
			}
			at++
		}
	}
	return rows
}

// itemNames are the names of the items of a list, or nothing where an item has none that reads as one, or two have the same.
func itemNames(items []resourcev2.Value) []string {
	names := make([]string, len(items))
	seen := make(map[string]bool, len(items))
	for i := range items {
		name := items[i].Map["name"]
		if name.Kind != applyStringKind || !plainKey(name.String) || agentout.Redact(name.String) != name.String || seen[name.String] {
			return nil
		}
		names[i], seen[name.String] = name.String, true
	}
	return names
}

// walkItems compares two lists item by item: by name where every item of both has one, and by place where not. Items that are kept and stand in another
// order are one change, of the order.
func (d *applyDiff) walkItems(path string, scope ApplyScope, before, after []resourcev2.Value) {
	was, now := itemNames(before), itemNames(after)
	named := was != nil && now != nil
	if !named {
		was, now = make([]string, len(before)), make([]string, len(after))
		for i := range was {
			was[i] = "item " + strconv.Itoa(i+1)
		}
		for i := range now {
			now[i] = "item " + strconv.Itoa(i+1)
		}
	}
	stored := make(map[string]int, len(was))
	for i, name := range was {
		stored[name] = i
	}
	kept := make(map[string]bool, len(now))
	var order []string
	for _, name := range now {
		kept[name] = true
		if _, ok := stored[name]; ok {
			order = append(order, name)
		}
	}
	old := slices.DeleteFunc(slices.Clone(was), func(name string) bool { return !kept[name] })
	if !slices.Equal(old, order) {
		d.add(sdkaction.Change{Path: path, Op: sdkaction.ChangeReplace, Before: strings.Join(old, ", "), After: strings.Join(order, ", ")})
	}
	for i, name := range was {
		if !kept[name] {
			d.item(path, name, named, scope, i, before[i], noValue(), true, false)
		}
	}
	for i, name := range now {
		at, ok := stored[name]
		switch {
		case !ok:
			d.item(path, name, named, scope, i, noValue(), after[i], false, true)
		case !sameValue(before[at], after[i]):
			d.item(path, name, named, scope, i, before[at], after[i], true, true)
		}
	}
}

// item lists the change of one item. An item of a name and a value, matched by its name, is its value: the path says the name.
func (d *applyDiff) item(path, name string, named bool, scope ApplyScope, at int, before, after resourcev2.Value, stored, kept bool) {
	child, ok := childPointer(path, name)
	if !ok {
		d.unshown++
		return
	}
	token := strconv.Itoa(at)
	if named && (!stored || isPair(before)) && (!kept || isPair(after)) {
		if within := d.memberScope(scope, token); within == nil || !within.Hidden() {
			d.member(child, within, "value", before.Map["value"], after.Map["value"], stored, kept)
			return
		}
	}
	d.member(child, scope, token, before, after, stored, kept)
}

func isPair(value resourcev2.Value) bool {
	_, named := value.Map["name"]
	_, valued := value.Map["value"]
	return len(value.Map) == 2 && named && valued
}
