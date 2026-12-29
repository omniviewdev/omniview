package actions

import (
	"context"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/writegate"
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

// Omniview may stop while a save that met a newer object is being made again. The save is then called off: it refused nobody.
func TestASaveThatTheStopFindsBeforeItIsSentAgainIsNotRefused(t *testing.T) {
	read, newer := "r1", "r2"
	stored := applyTestMap(map[string]resourcev2.Value{"name": applyTestString("widget-1"), "size": applyTestString("s")})
	draft := applyTestMap(map[string]resourcev2.Value{"name": applyTestString("widget-1"), "size": applyTestString("m")})
	h := &Hub{runs: newRuns(nil)}
	var sends int
	plan := ApplyPlan{
		Context: context.Background(), Stored: stored, StoredRevision: read,
		Dispatch: func(context.Context, writegate.Pass, resourcev2.MutationRequest) (resourcev2.Record, error) {
			sends++
			return resourcev2.Record{}, resourcev2.NewError(applyConflictCode, "The object changed.")
		},
		Reread: func(context.Context) (resourcev2.Record, error) {
			return resourcev2.Record{Body: stored, SourceRevision: &newer}, nil
		},
		Recheck: func(context.Context, resourcev2.MutationRequest) error {
			h.runs.StopAll()
			return nil
		},
	}
	write := applyWriteOf(plan, resourcev2.MutationRequest{Operation: applyMutation, Input: draft, ExpectedRevision: &read})
	review := &applyReview{sent: write.diff(plan)}

	sent, err := h.dispatchApply("acme", writegate.Pass{}, plan, write, write, draft, review)

	require.ErrorIs(t, err, context.Canceled)
	require.False(t, sent)
	require.Equal(t, 1, sends)
}
