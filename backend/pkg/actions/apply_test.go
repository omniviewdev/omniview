package actions

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func applyTestString(text string) resourcev2.Value {
	return resourcev2.Value{Kind: "string", String: text}
}

func applyTestMap(entries map[string]resourcev2.Value) resourcev2.Value {
	return resourcev2.Value{Kind: "map", Map: entries}
}

func applyTestInput(object resourcev2.Value, revision string) resourcev2.Value {
	return applyTestMap(map[string]resourcev2.Value{"object": object, "expectedRevision": applyTestString(revision)})
}

func applyTestRequest(input resourcev2.Value) ApplyRequest {
	return ApplyRequest{
		Route: resourcev2.AccessRoute{Connection: "conn-1"},
		Reference: resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
			Provider: "native", Authority: "bound", Type: "widgets", Scope: []resourcev2.ScopeEntry{}, ID: "widget-1",
		}, Incarnation: new("uid-1")},
		Input: input,
	}
}

// applyTestScope is a privacy rule as the controller supplies one: a member whose name holds "token" or "password", and all beneath it. It counts the
// scopes it is asked for.
type applyTestScope struct {
	hidden bool
	asked  *int
}

func (s applyTestScope) Member(token string) ApplyScope {
	if s.asked != nil {
		*s.asked++
	}
	return applyTestScope{hidden: s.hidden || strings.Contains(token, "token") || strings.Contains(token, "password"), asked: s.asked}
}

func (s applyTestScope) Hidden() bool { return s.hidden }

func applyTestList(values ...resourcev2.Value) resourcev2.Value {
	return resourcev2.Value{Kind: "list", List: values}
}

func TestApplyActionIDIsTheHostIDForm(t *testing.T) {
	parsed, err := ident.ParseHostActionID(ApplyActionID)
	require.NoError(t, err)
	require.Equal(t, ident.HostActionID{Area: "resource", Verb: "apply", Major: 1}, parsed)
	require.Equal(t, ApplyActionID, parsed.String())
}

// One call lists the apply entry beside the delete, and its descriptor passes the checks a plugin's does.
func TestOneCallListsTheApplyEntryBesideDelete(t *testing.T) {
	catalog := NewHostCatalog()
	t.Cleanup(catalog.Close)
	require.NoError(t, catalog.RegisterHub(DeleteHubEntry()))
	require.NoError(t, catalog.RegisterHub(ApplyHubEntry()))

	entries, _, err := catalog.Visible(invocation.KindWindow)
	require.NoError(t, err)
	require.Equal(t, []string{DeleteActionID, ApplyActionID}, listedIDs(entries))

	d := entries[1].Descriptor
	require.Equal(t, sdkaction.ScopeInstance, d.Scope)
	require.Equal(t, sdkaction.EffectWrite, d.Effect)
	require.NotNil(t, d.Confirmation)
	require.True(t, DescriptorRequiresConfirmation(d))
	require.Equal(t, sdkaction.PreviewDryRun, d.Preview)
	require.False(t, d.Streaming)
	require.False(t, d.Bulk)
	require.NotNil(t, d.Presentation)
	require.Equal(t, new(false), d.Presentation.Agent, "the apply entry is not offered to agents")
	require.Nil(t, d.Presentation.Palette)
	require.Equal(t, new(false), d.ParamsSchema.AdditionalProperties)
	require.ElementsMatch(t, []string{"object", "expectedRevision"}, d.ParamsSchema.Required)
	require.Len(t, d.ParamsSchema.Properties, 3)
	require.Equal(t, sdkaction.SchemaObject, d.ParamsSchema.Properties["representation"].Type)
	require.Equal(t, sdkaction.SchemaObject, d.ParamsSchema.Properties["object"].Type)
	require.Equal(t, sdkaction.SchemaString, d.ParamsSchema.Properties["expectedRevision"].Type)

	// A family's tool cannot take the apply id from the hub.
	family := newCatalogFamily(ident.HostPlugin, catalogTool(ApplyActionID))
	shadowed := NewHostCatalog(family)
	t.Cleanup(shadowed.Close)
	require.NoError(t, shadowed.RegisterHub(ApplyHubEntry()))
	listed, _ := shadowed.List()
	require.Equal(t, []string{ApplyActionID}, listedIDs(listed))
	require.Equal(t, RunnerHub, listed[0].Runner)
}

// The history digest of an apply run is the hash of the native action namespace and the apply id, and of nothing a catalog pins or the object holds.
func TestApplyRunDigestIsTheHashOfTheApplyID(t *testing.T) {
	sum := sha256.Sum256([]byte("omniview/native/action/v1:" + ApplyActionID))
	require.Equal(t, applyRunDigest, hex.EncodeToString(sum[:]))

	history := &keyedRunHistory{params: sync.OnceValue(newRunParamsHasher)}
	request := resourcev2.ActionRequest{Action: ApplyActionID}
	digest, params := history.digests(&request, nil)
	require.Equal(t, applyRunDigest, digest)
	require.Equal(t, history.params().empty, params)

	request.Input = applyTestInput(applyTestMap(map[string]resourcev2.Value{"token": applyTestString("private-value")}), "r1")
	digest, params = history.digests(&request, nil)
	require.Equal(t, applyRunDigest, digest)
	require.Equal(t, history.params().empty, params, "the record carries no hash of the object")
	require.Equal(t, "Apply resource", actionRecordTitle(&request))
}

func TestApplyTakesOnlyAWholeObjectAndItsRevision(t *testing.T) {
	object := applyTestMap(map[string]resourcev2.Value{"name": applyTestString("widget-1")})
	request, err := ownApply(applyTestRequest(applyTestInput(object, "r1")))
	require.NoError(t, err)
	require.Equal(t, "update", request.Operation)
	require.Equal(t, object, request.Input)
	require.Equal(t, new("r1"), request.ExpectedRevision)

	// The object the person saw is named by its incarnation: an object re-created under the same name is another object.
	unnamed := applyTestRequest(applyTestInput(object, "r1"))
	unnamed.Reference.Incarnation = nil
	_, err = ownApply(unnamed)
	require.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))

	for name, input := range map[string]resourcev2.Value{
		"not an object":    applyTestString("{}"),
		"no revision":      applyTestMap(map[string]resourcev2.Value{"object": object}),
		"no object":        applyTestMap(map[string]resourcev2.Value{"expectedRevision": applyTestString("r1")}),
		"empty revision":   applyTestInput(object, ""),
		"revision number":  applyTestMap(map[string]resourcev2.Value{"object": object, "expectedRevision": {Kind: "int64", Int: "1"}}),
		"object not a map": applyTestInput(applyTestString("name: widget-1"), "r1"),
		"a field patch": applyTestMap(map[string]resourcev2.Value{
			"object": object, "expectedRevision": applyTestString("r1"), "patch": {Kind: "list", List: []resourcev2.Value{}},
		}),
		"an unknown parameter": applyTestMap(map[string]resourcev2.Value{
			"object": object, "expectedRevision": applyTestString("r1"), "force": {Kind: "bool", Bool: true},
		}),
	} {
		t.Run(name, func(t *testing.T) {
			_, refused := ownApply(applyTestRequest(input))
			require.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(refused))
		})
	}
}

// A caller may say which representation it read the object in: its id and revision and nothing else. The write it builds is the same.
func TestApplyTakesTheRepresentationTheObjectWasReadIn(t *testing.T) {
	object := applyTestMap(map[string]resourcev2.Value{"name": applyTestString("widget-1")})
	pinned := func(representation resourcev2.Value) ApplyRequest {
		return applyTestRequest(applyTestMap(map[string]resourcev2.Value{
			"object": object, "expectedRevision": applyTestString("r1"), "representation": representation,
		}))
	}
	request, err := ownApply(pinned(applyTestMap(map[string]resourcev2.Value{"id": applyTestString("raw"), "revision": applyTestString("2")})))
	require.NoError(t, err)
	require.Equal(t, object, request.Input)

	for name, representation := range map[string]resourcev2.Value{
		"not an object":     applyTestString("raw"),
		"no revision":       applyTestMap(map[string]resourcev2.Value{"id": applyTestString("raw")}),
		"an empty id":       applyTestMap(map[string]resourcev2.Value{"id": applyTestString(""), "revision": applyTestString("2")}),
		"a revision number": applyTestMap(map[string]resourcev2.Value{"id": applyTestString("raw"), "revision": {Kind: "int64", Int: "2"}}),
		"an unknown member": applyTestMap(map[string]resourcev2.Value{"id": applyTestString("raw"), "revision": applyTestString("2"), "as": applyTestString("x")}),
		"nothing in it":     applyTestMap(map[string]resourcev2.Value{}),
	} {
		t.Run(name, func(t *testing.T) {
			_, refused := ownApply(pinned(representation))
			require.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(refused))
		})
	}
}

func TestApplyDiffListsWhatTheEditChanges(t *testing.T) {
	stored := applyTestMap(map[string]resourcev2.Value{
		"name":   applyTestString("widget-1"),
		"labels": applyTestMap(map[string]resourcev2.Value{"tier": applyTestString("web"), "a/b~c": applyTestString("old")}),
		"ports":  {Kind: "list", List: []resourcev2.Value{{Kind: "int64", Int: "80"}}},
		"gone":   {Kind: "bool", Bool: true},
	})
	draft := applyTestMap(map[string]resourcev2.Value{
		"name":   applyTestString("widget-1"),
		"labels": applyTestMap(map[string]resourcev2.Value{"tier": applyTestString("api"), "a/b~c": applyTestString("old")}),
		"ports":  {Kind: "list", List: []resourcev2.Value{{Kind: "int64", Int: "80"}, {Kind: "int64", Int: "443"}}},
		"size":   {Kind: "int64", Int: "3"},
	})
	diff := diffApply(stored, draft, nil)
	require.Zero(t, diff.omitted)
	require.Equal(t, []sdkaction.Change{
		{Path: "/gone", Op: sdkaction.ChangeRemove, Before: "true"},
		{Path: "/labels/tier", Op: sdkaction.ChangeReplace, Before: `"web"`, After: `"api"`},
		{Path: "/ports/1", Op: sdkaction.ChangeAdd, After: "443"},
		{Path: "/size", Op: sdkaction.ChangeAdd, After: "3"},
	}, diff.changes)
	require.Empty(t, diffApply(stored, stored, nil).changes, "an unchanged object lists nothing")

	pointer := diffApply(stored, applyTestMap(map[string]resourcev2.Value{
		"name": stored.Map["name"], "ports": stored.Map["ports"], "gone": stored.Map["gone"],
		"labels": applyTestMap(map[string]resourcev2.Value{"tier": applyTestString("web"), "a/b~c": applyTestString("new")}),
	}), nil)
	require.Equal(t, []sdkaction.Change{{Path: "/labels/a~1b~0c", Op: sdkaction.ChangeReplace, Before: `"old"`, After: `"new"`}}, pointer.changes)
}

// A list of equal length is compared element by element, and a longer or shorter one at its tail, so that one changed member of a large list is shown
// by itself rather than as two withheld lists.
func TestApplyDiffComparesListsElementByElement(t *testing.T) {
	container := func(image string) resourcev2.Value {
		return applyTestMap(map[string]resourcev2.Value{"image": applyTestString(image), "args": applyTestString(strings.Repeat("a", 600))})
	}
	stored := applyTestMap(map[string]resourcev2.Value{"containers": applyTestList(container("web:1"), container("db:1"), container("cache:1"))})
	draft := applyTestMap(map[string]resourcev2.Value{"containers": applyTestList(container("web:1"), container("db:2"), container("cache:1"))})
	require.Equal(t, []sdkaction.Change{
		{Path: "/containers/1/image", Op: sdkaction.ChangeReplace, Before: `"db:1"`, After: `"db:2"`},
	}, diffApply(stored, draft, nil).changes)

	grown := applyTestMap(map[string]resourcev2.Value{"containers": applyTestList(container("web:1"), container("db:1"), container("cache:1"), applyTestString("sidecar"))})
	require.Equal(t, []sdkaction.Change{{Path: "/containers/3", Op: sdkaction.ChangeAdd, After: `"sidecar"`}}, diffApply(stored, grown, nil).changes)
	shrunk := applyTestMap(map[string]resourcev2.Value{"containers": applyTestList(container("web:1"))})
	require.Equal(t, []sdkaction.Change{
		{Path: "/containers/1", Op: sdkaction.ChangeRemove},
		{Path: "/containers/1/args", Op: sdkaction.ChangeRemove},
		{Path: "/containers/1/image", Op: sdkaction.ChangeRemove, Before: `"db:1"`},
		{Path: "/containers/2", Op: sdkaction.ChangeRemove},
		{Path: "/containers/2/args", Op: sdkaction.ChangeRemove},
		{Path: "/containers/2/image", Op: sdkaction.ChangeRemove, Before: `"cache:1"`},
	}, diffApply(stored, shrunk, nil).changes, "a removed element over the bound is withheld, and its members say what is removed")
}

// A body that differs from the stored object in any way lists at least one change, and no change shows two sides that read the same.
func TestApplyDiffNeverHidesOrBlursADifference(t *testing.T) {
	zero := resourcev2.Value{Kind: "double", Double: 0}
	negativeZero := resourcev2.Value{Kind: "double", Double: math.Copysign(0, -1)}
	for name, tc := range map[string]struct {
		before, after resourcev2.Value
		want          sdkaction.Change
	}{
		"signed zero": {zero, negativeZero, sdkaction.Change{Path: "/v", Op: sdkaction.ChangeReplace, Before: "0", After: "-0"}},
		"signed zero in a list": {
			applyTestList(zero), applyTestList(negativeZero), sdkaction.Change{Path: "/v/0", Op: sdkaction.ChangeReplace, Before: "0", After: "-0"},
		},
		"integer and double": {
			resourcev2.Value{Kind: "int64", Int: "1"}, resourcev2.Value{Kind: "double", Double: 1}, sdkaction.Change{Path: "/v", Op: sdkaction.ChangeReplace},
		},
		"signed and unsigned": {
			resourcev2.Value{Kind: "int64", Int: "1"}, resourcev2.Value{Kind: "uint64", Uint: "1"}, sdkaction.Change{Path: "/v", Op: sdkaction.ChangeReplace},
		},
		"timestamp and string": {
			resourcev2.Value{Kind: "timestamp", Timestamp: "2026-12-21T00:00:00Z"}, applyTestString("2026-12-21T00:00:00Z"), sdkaction.Change{Path: "/v", Op: sdkaction.ChangeReplace},
		},
		"two spaces":       {applyTestString("a  b"), applyTestString("a b"), sdkaction.Change{Path: "/v", Op: sdkaction.ChangeReplace, Before: `"a \u0020b"`, After: `"a b"`}},
		"no-break space":   {applyTestString("a\u00a0b"), applyTestString("a b"), sdkaction.Change{Path: "/v", Op: sdkaction.ChangeReplace, Before: `"a\u00a0b"`, After: `"a b"`}},
		"private-use mark": {applyTestString("x"), applyTestString("x\uE000"), sdkaction.Change{Path: "/v", Op: sdkaction.ChangeReplace, Before: `"x"`, After: `"x\ue000"`}},
		"zero-width space": {applyTestString("a"), applyTestString("b\u200b"), sdkaction.Change{Path: "/v", Op: sdkaction.ChangeReplace, Before: `"a"`, After: `"b\u200b"`}},
	} {
		t.Run(name, func(t *testing.T) {
			diff := diffApply(applyTestMap(map[string]resourcev2.Value{"v": tc.before}), applyTestMap(map[string]resourcev2.Value{"v": tc.after}), nil)
			require.Equal(t, []sdkaction.Change{tc.want}, diff.changes)
		})
	}
}

// A credential-named member, all beneath it, and any shown value that holds one are listed as changed with their values withheld.
func TestApplyDiffWithholdsPrivateValues(t *testing.T) {
	stored := applyTestMap(map[string]resourcev2.Value{
		"token": applyTestString("old-secret"),
		"spec":  applyTestMap(map[string]resourcev2.Value{"user": applyTestString("a")}),
		"auth":  applyTestString("none"),
		"creds": applyTestList(applyTestMap(map[string]resourcev2.Value{"token": applyTestString("old-item")})),
	})
	draft := applyTestMap(map[string]resourcev2.Value{
		"token": applyTestString("new-secret"),
		"spec":  applyTestMap(map[string]resourcev2.Value{"user": applyTestString("a"), "password": applyTestString("new-password")}),
		"auth":  applyTestMap(map[string]resourcev2.Value{"password": applyTestString("nested-password")}),
		"creds": applyTestList(applyTestMap(map[string]resourcev2.Value{"token": applyTestString("new-item")})),
	})
	require.Equal(t, []sdkaction.Change{
		{Path: "/auth", Op: sdkaction.ChangeReplace, Before: `"none"`},
		{Path: "/auth/password", Op: sdkaction.ChangeAdd},
		{Path: "/creds/0/token", Op: sdkaction.ChangeReplace},
		{Path: "/spec/password", Op: sdkaction.ChangeAdd},
		{Path: "/token", Op: sdkaction.ChangeReplace},
	}, diffApply(stored, draft, applyTestScope{}).changes)
}

// Past the display bound the diff counts what differs and does no other work: no scope is asked and no value is encoded for an element it does not list.
func TestApplyDiffOnlyCountsPastTheDisplayBound(t *testing.T) {
	const elements = 10_000
	const bound = maxApplyChanges
	stored, draft := make([]resourcev2.Value, elements), make([]resourcev2.Value, elements)
	for i := range elements {
		stored[i] = resourcev2.Value{Kind: "int64", Int: "1"}
		draft[i] = resourcev2.Value{Kind: "int64", Int: "2"}
	}
	asked := 0
	diff := diffApply(applyTestMap(map[string]resourcev2.Value{"items": applyTestList(stored...)}),
		applyTestMap(map[string]resourcev2.Value{"items": applyTestList(draft...)}), applyTestScope{asked: &asked})
	require.Len(t, diff.changes, bound)
	require.Equal(t, elements-bound, diff.omitted)
	require.Equal(t, 1+bound, asked, "one scope for the list and one for each listed element")
	require.Equal(t, diff.scopes, asked)
	require.Equal(t, 2*bound, diff.encodes, "two values for each listed element")

	// Past the bound a changed object counts each change within it, as the list would have: one object more than half the bound, changing two fields
	// each, is two changes too many.
	objects := func(value string) resourcev2.Value {
		list := make([]resourcev2.Value, bound/2+1)
		for i := range list {
			list[i] = applyTestMap(map[string]resourcev2.Value{"a": applyTestString(value), "b": applyTestString(value), "c": applyTestString("same")})
		}
		return applyTestMap(map[string]resourcev2.Value{"items": applyTestList(list...)})
	}
	asked = 0
	nested := diffApply(objects("old"), objects("new"), applyTestScope{asked: &asked})
	require.Len(t, nested.changes, bound)
	require.Equal(t, 2, nested.omitted)
	require.Equal(t, 2*bound, nested.encodes)

	// A key past the bound that cannot be shown is still counted apart.
	odd := objects("old")
	changed := objects("new")
	changed.Map["items"].List[bound/2].Map["a\u0007b"] = applyTestString("added")
	counted := diffApply(odd, changed, nil)
	require.Equal(t, 2, counted.omitted)
	require.Equal(t, 1, counted.unshown)
}

// A value too long for the bound or holding a character a person would not see is withheld: the change says where, not what.
// A change at a key that cannot be shown as it is, or at a path past the bound, is counted apart.
func TestApplyDiffWithholdsWhatItCannotShow(t *testing.T) {
	long := strings.Repeat("x", sdkaction.MaxPreviewValueBytes)
	diff := diffApply(
		applyTestMap(map[string]resourcev2.Value{
			"note": applyTestString("short"),
			"spec": applyTestMap(map[string]resourcev2.Value{"a\u202eb": applyTestString("1"), "c\u202ed": applyTestString("1")}),
			"tags": applyTestMap(map[string]resourcev2.Value{"a  b": applyTestString("1"), "a b": applyTestString("1")}),
		}),
		applyTestMap(map[string]resourcev2.Value{
			"note": applyTestString(long),
			"spec": applyTestMap(map[string]resourcev2.Value{"a\u202eb": applyTestString("2"), "c\u202ed": applyTestString("2")}),
			"tags": applyTestMap(map[string]resourcev2.Value{"a  b": applyTestString("2"), "a b": applyTestString("1")}),
		}),
		nil,
	)
	require.Equal(t, []sdkaction.Change{
		{Path: "/note", Op: sdkaction.ChangeReplace, Before: `"short"`},
	}, diff.changes)
	require.Equal(t, 3, diff.unshown, "a change at a key that cannot be shown as it is is counted, and hides none of its siblings")

	// At the root, an odd key hides nothing beside it either.
	root := diffApply(
		applyTestMap(map[string]resourcev2.Value{"replicas": {Kind: "int64", Int: "1"}, "a\u0007b": applyTestString("1")}),
		applyTestMap(map[string]resourcev2.Value{"replicas": {Kind: "int64", Int: "3"}, "a\u0007b": applyTestString("2")}),
		nil,
	)
	require.Equal(t, []sdkaction.Change{{Path: "/replicas", Op: sdkaction.ChangeReplace, Before: "1", After: "3"}}, root.changes)
	require.Equal(t, 1, root.unshown)
	preview, err := applyPreview(root, false, nil, ApplyUncheckedWarning)
	require.NoError(t, err)
	require.Equal(t, []string{ApplyUncheckedWarning, "1 changes are at paths that cannot be shown."}, preview.Warnings)

	// A list index past the path bound is counted the same way: it never fails the preview.
	key := strings.Repeat("k", sdkaction.MaxPreviewPathBytes-2)
	deep := diffApply(
		applyTestMap(map[string]resourcev2.Value{key: applyTestList(applyTestString("a"))}),
		applyTestMap(map[string]resourcev2.Value{key: applyTestList(applyTestString("b"))}),
		nil,
	)
	require.Empty(t, deep.changes)
	require.Equal(t, 1, deep.unshown)
	_, err = applyPreview(deep, false, nil)
	require.NoError(t, err)
}

// The count of what is not listed is part of the answer while it is cut to the byte budget, at every size near the bound.
func TestApplyPreviewKeepsItsCountWithinTheByteBudget(t *testing.T) {
	for size := 380; size <= sdkaction.MaxPreviewValueBytes; size += 3 {
		diff := applyDiff{omitted: 7}
		value := `"` + strings.Repeat("v", size-2) + `"`
		for i := range sdkaction.MaxPreviewChanges {
			diff.changes = append(diff.changes, sdkaction.Change{Path: fmt.Sprintf("/f%02d", i), Op: sdkaction.ChangeReplace, Before: value, After: value})
		}
		preview, err := applyPreview(diff, false, nil, ApplyUncheckedWarning)
		require.NoError(t, err, size)
		require.NoError(t, resourcev2.ValidateActionPreview(preview), size)
		require.Equal(t, []string{ApplyUncheckedWarning, fmt.Sprintf("%d more changes are not listed.", sdkaction.MaxPreviewChanges+7-len(preview.Changes))}, preview.Warnings, size)
	}
}

func TestApplyDiffCountsWhatItDoesNotList(t *testing.T) {
	stored, draft := map[string]resourcev2.Value{}, map[string]resourcev2.Value{}
	const fields = maxApplyChanges + 5
	for i := range fields {
		key := fmt.Sprintf("field-%03d", i)
		stored[key] = applyTestString("before")
		draft[key] = applyTestString("after")
	}
	diff := diffApply(applyTestMap(stored), applyTestMap(draft), nil)
	require.Len(t, diff.changes, maxApplyChanges)
	require.Equal(t, 5, diff.omitted)
	require.Equal(t, "/field-000", diff.changes[0].Path)

	preview, err := applyPreview(diff, false, nil, ApplyUncheckedWarning)
	require.NoError(t, err)
	require.NoError(t, resourcev2.ValidateActionPreview(preview))
	require.Equal(t, []string{ApplyUncheckedWarning, fmt.Sprintf("%d more changes are not listed.", fields-sdkaction.MaxPreviewChanges)}, preview.Warnings)
	require.Empty(t, preview.Blockers)

	sensitive, err := applyPreview(diffApply(applyTestMap(stored), applyTestMap(draft), nil), true, nil)
	require.NoError(t, err)
	for _, change := range sensitive.Changes {
		require.Empty(t, change.Before)
		require.Empty(t, change.After)
	}
}

// BenchmarkApplyLocalDiff measures the host's own change list of an apply over an object of about 50 KiB with one changed member: what an apply adds to
// a plain update beside its record read.
func BenchmarkApplyLocalDiff(b *testing.B) {
	stored, draft := map[string]resourcev2.Value{}, map[string]resourcev2.Value{}
	for i := range 400 {
		entry := applyTestMap(map[string]resourcev2.Value{
			"name": applyTestString(fmt.Sprintf("entry-%03d", i)), "value": applyTestString(strings.Repeat("v", 100)),
		})
		stored[fmt.Sprintf("member-%03d", i)] = entry
		draft[fmt.Sprintf("member-%03d", i)] = entry
	}
	draft["member-200"] = applyTestMap(map[string]resourcev2.Value{"name": applyTestString("entry-200"), "value": applyTestString("changed")})
	before, after := applyTestMap(stored), applyTestMap(draft)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := applyPreview(diffApply(before, after, nil), false, nil); err != nil {
			b.Fatal(err)
		}
	}
}

// The apply lane hands the window's request to the controller as the window's, once, and answers with the run's record.
func TestApplyLaneRunsTheWindowsRequestOnce(t *testing.T) {
	controller := &wailsLaneController{}
	service, ctx, principal := newWailsLaneFixture(t, controller)
	var received []ApplyRequest
	controller.apply = func(ctx context.Context, pluginID string, input ApplyRequest) (sdkactivity.Record, error) {
		admitted, err := invocation.NewBoundary(nil).Admit(ctx, "test.action", invocation.Target{})
		require.NoError(t, err)
		request, ok := invocation.FromContext(admitted)
		require.True(t, ok)
		require.Equal(t, principal, request.Principal())
		require.Equal(t, "p1", pluginID)
		received = append(received, input)
		return sdkactivity.Record{ID: "run-1"}, nil
	}
	result, err := service.Run(ctx, "p1", laneApply, wailsTestApplyJSON)
	require.NoError(t, err)
	require.NotNil(t, result.Record)
	require.Equal(t, "run-1", result.Record.ID)
	require.Len(t, received, 1)
	require.Equal(t, "conn-1", received[0].Route.Connection)
	require.Equal(t, "opaque", received[0].Reference.Address.ID)
	require.Equal(t, "r1", received[0].Input.Map["expectedRevision"].String)
}

type applyCountingController struct {
	*wailsLaneController
	previews int
}

func (c *applyCountingController) Preview(context.Context, string, resourcev2.ActionRequest) (sdkaction.Preview, ActionObservation, error) {
	c.previews++
	return sdkaction.Preview{Changes: []sdkaction.Change{}, Warnings: []string{}, Blockers: []string{}}, ActionObservation{}, nil
}

func (c *applyCountingController) PreviewApply(context.Context, string, resourcev2.ActionRequest) (ApplyPreview, error) {
	c.previews++
	return ApplyPreview{Preview: sdkaction.Preview{Changes: []sdkaction.Change{}, Warnings: []string{}, Blockers: []string{}}, Server: nil}, nil
}

// An authenticated browser document is a window but not one the host made: it may neither run nor preview an apply, and the controller is never reached.
func TestABrowserDocumentMayNotApply(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const sweep = time.Millisecond
		page := &wailsTestPage{id: 1, client: "browser-document"}
		var socket atomic.Pointer[wailsTestPage]
		socket.Store(page)
		realm := invocation.NewWindowRealm(nil, invocation.WithPageSweep(func(client string) application.Window {
			if current := socket.Load(); current != nil && current.client == client {
				return current
			}
			return nil
		}, sweep))
		defer func() {
			socket.Store(nil)
			time.Sleep(3 * sweep)
			synctest.Wait()
		}()
		applied := 0
		controller := &applyCountingController{wailsLaneController: &wailsLaneController{
			apply: func(context.Context, string, ApplyRequest) (sdkactivity.Record, error) {
				applied++
				return sdkactivity.Record{}, nil
			},
		}}
		service := NewService(controller, invocation.NewAuthenticatedWindows(realm), nil, NewHostCatalog())
		ctx := invocation.WithPage(context.WithValue(t.Context(), application.WindowKey, page), page.client)

		_, err := service.Run(ctx, "p1", laneApply, wailsTestApplyJSON)
		requireActionBindingCode(t, err, "FORBIDDEN")
		preview := `{"route":{"connection":"conn-1"},"reference":` + wailsTestDeleteReferenceJSON + `,"action":"` + ApplyActionID +
			`","input":{"kind":"map","value":{"object":{"kind":"map","value":{}},"expectedRevision":{"kind":"string","value":"r1"}}}}`
		_, err = service.Preview(ctx, "p1", preview)
		requireActionBindingCode(t, err, "FORBIDDEN")
		// A page of the document applies nothing either.
		_, err = service.Run(ctx, "p1", laneRun, preview)
		requireActionBindingCode(t, err, "FORBIDDEN")
		require.Zero(t, applied)
		require.Zero(t, controller.previews)

		// The same document may still preview a plugin's own action.
		_, err = service.Preview(ctx, "p1", wailsTestActionJSON)
		require.NoError(t, err)
		require.Equal(t, 1, controller.previews)
	})
}

// The question of an apply names the object's scope beside it, so that two objects of one name in two scopes never read alike before the person answers.
// A scope that cannot be shown as it is, is said to be hidden, and none of it is echoed.
func TestApplyQuestionNamesTheObjectsScope(t *testing.T) {
	target := invocation.Target{Provider: "p1", Connection: "conn-1", ResourceType: "widgets", Object: "widget-1", Action: ApplyActionID, Scope: nil}
	address := func(scope ...resourcev2.ScopeEntry) resourcev2.ResourceAddress {
		return resourcev2.ResourceAddress{Provider: "native", Authority: "bound", Type: "widgets", Scope: scope, ID: "widget-1"}
	}
	require.Equal(t, &access.Subject{Name: "widget-1", Kind: "Widget", Meta: "conn-1"}, applySubject(target, "Widget", address()))
	require.Equal(t, &access.Subject{Name: "widget-1", Kind: "Widget", Meta: "conn-1 · zone: east, rack: r1"},
		applySubject(target, "Widget", address(resourcev2.ScopeEntry{Dimension: "zone", Value: "east"}, resourcev2.ScopeEntry{Dimension: "rack", Value: "r1"})))
	for _, value := range []string{"east\u202ewest", "east\nwest", strings.Repeat("e", 200)} {
		subject := applySubject(target, "Widget", address(resourcev2.ScopeEntry{Dimension: "zone", Value: value}))
		require.Equal(t, "conn-1 · "+applyScopeHidden, subject.Meta)
	}
}

// A build whose confirmation window cannot show a change list refuses an apply before it reads the object or asks anyone. Its preview, which asks no
// one, is still answered.
func TestApplyIsRefusedWhereTheConsentWindowCannotShowTheChanges(t *testing.T) {
	hub := New(diagnosticHost{boundary: invocation.NewBoundary(nil), source: Source{}}, nil)
	t.Cleanup(func() { stopBulkTestHub(hub) })
	hub.SetRecorder(NewRecorder(nil, nil, nil))
	window := invocation.ForWindow(func(string) application.Window { return nil }, "", nil)
	input := applyTestRequest(applyTestInput(applyTestMap(map[string]resourcev2.Value{"name": applyTestString("widget-1")}), "r1"))
	prepared := 0
	prepare := func(context.Context, resourcev2.MutationRequest) (ApplyPlan, error) {
		prepared++
		return ApplyPlan{}, resourcev2.NewError("UNAVAILABLE", "The fixture stops here.")
	}
	_, err := hub.RunNativeApply(window.Context(t.Context()), "p1", input, prepare)
	problem := requireActionBindingFailure(t, err)
	require.Equal(t, "UNSUPPORTED", problem.Code)
	require.True(t, problem.NotDispatched)
	require.Zero(t, prepared)

	_, err = hub.PreviewNativeApply(window.Context(t.Context()), "p1", resourcev2.ActionRequest{
		Route: input.Route, Reference: input.Reference, Action: ApplyActionID, Input: input.Input,
	}, prepare)
	require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
	require.Equal(t, 1, prepared)
}

// Only a window runs or previews an apply. Every other kind is refused with one sentence, before the plugin is read.
func TestOnlyAWindowMayApply(t *testing.T) {
	// The authorizer admits every kind, so that the refusal is the apply's own.
	allow := invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
	hub := New(diagnosticHost{boundary: allow, source: Source{}}, nil)
	t.Cleanup(func() { stopBulkTestHub(hub) })
	hub.SetRecorder(NewRecorder(nil, nil, nil))
	hub.SetChangeListConsent(true)
	window := invocation.ForWindow(func(string) application.Window { return nil }, "", nil)
	object := applyTestMap(map[string]resourcev2.Value{"name": applyTestString("widget-1")})
	input := applyTestRequest(applyTestInput(object, "r1"))
	preview := resourcev2.ActionRequest{Route: input.Route, Reference: input.Reference, Action: ApplyActionID, Input: input.Input}
	for _, tc := range []struct {
		kind  invocation.Kind
		scope *invocation.Scope
	}{
		{invocation.KindHost, invocation.NewScope(invocation.KindHost)},
		{invocation.KindAgent, invocation.ForAgent("session-1")},
		{invocation.KindPluginUI, invocation.ForPluginUI("p1", window.Principal())},
		{invocation.KindPlugin, invocation.ForPlugin("p1")},
		{invocation.KindAutomation, invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", "p1", "conn-1"))},
		{invocation.KindWindow, window},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			prepared := 0
			prepare := func(context.Context, resourcev2.MutationRequest) (ApplyPlan, error) {
				prepared++
				return ApplyPlan{}, resourcev2.NewError("UNAVAILABLE", "The fixture stops here.")
			}
			_, runErr := hub.RunNativeApply(tc.scope.Context(t.Context()), "p1", input, prepare)
			_, previewErr := hub.PreviewNativeApply(tc.scope.Context(t.Context()), "p1", preview, prepare)
			if tc.kind == invocation.KindWindow {
				require.Equal(t, 2, prepared)
				require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(runErr))
				require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(previewErr))
				return
			}
			require.Zero(t, prepared)
			for _, err := range []error{runErr, previewErr} {
				problem := requireActionBindingFailure(t, err)
				require.Equal(t, "FORBIDDEN", problem.Code)
				// The window sees the resource class's own sentence, the same for every kind.
				require.Equal(t, "The operation is not permitted.", problem.Detail)
				require.True(t, problem.NotDispatched)
			}
		})
	}
}
