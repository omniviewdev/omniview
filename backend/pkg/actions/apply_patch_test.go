package actions

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/resource/v2/resourcetest"
)

// Whatever keys an edit touches, the patch is one the SDK admits and its reference applier turns the stored object into the edited one.
func TestApplyPatchTurnsTheStoredObjectIntoTheEdit(t *testing.T) {
	one, two := applyTestString("1"), applyTestString("2")
	nest := func(depth int, leaf resourcev2.Value) resourcev2.Value {
		for range depth {
			leaf = applyTestMap(map[string]resourcev2.Value{"a": leaf})
		}
		return leaf
	}
	object := func(key string, value resourcev2.Value) resourcev2.Value {
		return applyTestMap(map[string]resourcev2.Value{"o": applyTestMap(map[string]resourcev2.Value{key: value, "kept": one})})
	}
	for name, tc := range map[string]struct {
		stored, draft resourcev2.Value
		paths         []resourcev2.FieldPath
	}{
		"index-like key":       {object("0", one), object("0", two), []resourcev2.FieldPath{{"o"}}},
		"end-of-list key":      {object("-", one), object("-", two), []resourcev2.FieldPath{{"o"}}},
		"wildcard key":         {object("a*", one), object("a*", two), []resourcev2.FieldPath{{"o"}}},
		"format character key": {object("a\u202eb", one), object("a\u202eb", two), []resourcev2.FieldPath{{"o"}}},
		"deeper than a path": {
			nest(resourcev2.MaxFieldPathSegments+2, one), nest(resourcev2.MaxFieldPathSegments+2, two),
			[]resourcev2.FieldPath{{"a", "a", "a", "a", "a", "a", "a", "a", "a", "a", "a", "a", "a", "a", "a", "a"}},
		},
		"map emptied": {object("x", one), applyTestMap(map[string]resourcev2.Value{"o": applyTestMap(map[string]resourcev2.Value{})}), []resourcev2.FieldPath{{"o", "kept"}, {"o", "x"}}},
		"map to text": {object("x", one), applyTestMap(map[string]resourcev2.Value{"o": two}), []resourcev2.FieldPath{{"o"}}},
	} {
		t.Run(name, func(t *testing.T) {
			patch := buildPatch(tc.stored, tc.draft)
			paths := make([]resourcev2.FieldPath, len(patch))
			for i := range patch {
				paths[i] = patch[i].Path
			}
			require.Equal(t, tc.paths, paths)
			patched, err := resourcetest.ApplyPatch(tc.stored, patch)
			require.NoError(t, err)
			require.True(t, sameValue(tc.draft, patched))
		})
	}
}

// An edit that no patch carries goes as the whole object: nothing differs, the object itself has a member with no path, or the changes pass the bound.
func TestApplyWriteIsTheWholeObjectWhenNoPatchCarriesTheEdit(t *testing.T) {
	revision := "r1"
	many := map[string]resourcev2.Value{}
	for i := range resourcev2.MaxPatchChanges + 1 {
		many["f"+strconv.Itoa(i)] = applyTestString("v")
	}
	stored := applyTestMap(map[string]resourcev2.Value{"name": applyTestString("widget-1")})
	for name, draft := range map[string]resourcev2.Value{
		"nothing differs": stored,
		"unnamable root":  applyTestMap(map[string]resourcev2.Value{"name": applyTestString("widget-1"), "7": applyTestString("x")}),
		"too many":        applyTestMap(many),
	} {
		t.Run(name, func(t *testing.T) {
			request := resourcev2.MutationRequest{Operation: applyMutation, Input: draft, ExpectedRevision: &revision}
			write := applyWriteOf(ApplyPlan{Stored: stored, Patches: true, Previews: true}, request)
			require.Nil(t, write.sent.Patch)
			require.Equal(t, draft, write.sent.Input)
			require.True(t, write.previews, "the dry run is the whole object's")
		})
	}
}

// Where no name tells the items apart they stand by their places, each with all of itself, and what the words do not list they count.
func TestApplyWordsLeaveNothingOut(t *testing.T) {
	env := func(name, value string) resourcev2.Value {
		return applyTestMap(map[string]resourcev2.Value{"name": applyTestString(name), "value": applyTestString(value)})
	}
	object := func(items ...resourcev2.Value) resourcev2.Value {
		return applyTestMap(map[string]resourcev2.Value{"env": applyTestList(items...)})
	}
	plan := ApplyPlan{Stored: object(env("A", "1"), env("A", "2"))}
	words := applyWrite{sent: resourcev2.MutationRequest{Input: object(env("B", "1"), env("A", "3"))}}.words(plan)
	require.Equal(t, []sdkaction.Change{
		{Path: "/env/item 1/name", Op: sdkaction.ChangeReplace, Before: "A", After: "B"},
		{Path: "/env/item 2/value", Op: sdkaction.ChangeReplace, Before: `"2"`, After: `"3"`},
	}, words.changes)

	before, after := []resourcev2.Value{}, []resourcev2.Value{}
	for i := range maxApplyChanges + 5 {
		before = append(before, env("E"+strconv.Itoa(i), "old"))
		after = append(after, env("E"+strconv.Itoa(i), "new"))
	}
	plan = ApplyPlan{Stored: object(before...)}
	words = applyWrite{sent: resourcev2.MutationRequest{Input: object(after...)}}.words(plan)
	require.Len(t, words.changes, maxApplyChanges)
	require.Equal(t, 5, words.unlisted())
}

// declaring is a type whose schema declares the lists a test names: their names are fields, and every other segment is a value's own.
type declaring struct{ applyTestScope }

func (s declaring) Member(string) ApplyScope { return s }

func (declaring) Declares(name string) bool { return name == "containers" || name == "env" }

func TestApplyWordsSayWhichSegmentsAreFields(t *testing.T) {
	containers := func(value string) resourcev2.Value {
		env := applyTestMap(map[string]resourcev2.Value{"name": applyTestString("env"), "value": applyTestString(value)})
		app := applyTestMap(map[string]resourcev2.Value{"name": applyTestString("containers"), "env": applyTestList(env)})
		return applyTestMap(map[string]resourcev2.Value{"containers": applyTestList(app)})
	}
	plan := ApplyPlan{Stored: containers("old"), Privacy: declaring{}}
	words := applyWrite{sent: resourcev2.MutationRequest{Input: containers("new")}}.words(plan)
	// An item is named as it is, even where its name reads like a field of the type.
	require.Equal(t, []access.Change{{Path: "/containers/containers/env/env", Op: "replace", Before: "old", After: "new", Fields: []int{0, 2}}}, words.rows())
}

// A new item that stands before one that was there says where it goes; one added at the end needs no order.
func TestApplyWordsSayWhereANewItemGoes(t *testing.T) {
	steps := func(names ...string) resourcev2.Value {
		items := make([]resourcev2.Value, len(names))
		for i, name := range names {
			items[i] = applyTestMap(map[string]resourcev2.Value{"name": applyTestString(name)})
		}
		return applyTestMap(map[string]resourcev2.Value{"init": applyTestList(items...)})
	}
	plan := ApplyPlan{Stored: steps("fetch", "serve")}
	words := applyWrite{edit: steps("fetch", "wipe", "serve"), sent: resourcev2.MutationRequest{Input: steps("fetch", "wipe", "serve")}}.words(plan)
	require.Equal(t, sdkaction.Change{Path: "/init", Op: sdkaction.ChangeReplace, Before: "fetch, serve", After: "fetch, wipe, serve"}, words.changes[0])
	last := steps("fetch", "serve", "wipe")
	require.Len(t, applyWrite{edit: last, sent: resourcev2.MutationRequest{Input: last}}.words(plan).changes, 1)
}
