package actions

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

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
		}},
		Input: input,
	}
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
	require.Len(t, d.ParamsSchema.Properties, 2)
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
	diff := diffApply(stored, draft)
	require.Zero(t, diff.omitted)
	require.Equal(t, []sdkaction.Change{
		{Path: "/gone", Op: sdkaction.ChangeRemove, Before: "true"},
		{Path: "/labels/tier", Op: sdkaction.ChangeReplace, Before: `"web"`, After: `"api"`},
		{Path: "/ports", Op: sdkaction.ChangeReplace, Before: "[80]", After: "[80,443]"},
		{Path: "/size", Op: sdkaction.ChangeAdd, After: "3"},
	}, diff.changes)
	require.Empty(t, diffApply(stored, stored).changes, "an unchanged object lists nothing")

	pointer := diffApply(stored, applyTestMap(map[string]resourcev2.Value{
		"name": stored.Map["name"], "ports": stored.Map["ports"], "gone": stored.Map["gone"],
		"labels": applyTestMap(map[string]resourcev2.Value{"tier": applyTestString("web"), "a/b~c": applyTestString("new")}),
	}))
	require.Equal(t, []sdkaction.Change{{Path: "/labels/a~1b~0c", Op: sdkaction.ChangeReplace, Before: `"old"`, After: `"new"`}}, pointer.changes)
}

// A value too long for the bound or holding a character a person would not see is withheld: the change says where, not what.
// A key that cannot be shown moves the change to its parent.
func TestApplyDiffWithholdsWhatItCannotShow(t *testing.T) {
	long := strings.Repeat("x", sdkaction.MaxPreviewValueBytes)
	diff := diffApply(
		applyTestMap(map[string]resourcev2.Value{"note": applyTestString("short"), "spec": applyTestMap(map[string]resourcev2.Value{"a\u202eb": applyTestString("1")})}),
		applyTestMap(map[string]resourcev2.Value{"note": applyTestString(long), "spec": applyTestMap(map[string]resourcev2.Value{"a\u202eb": applyTestString("2")})}),
	)
	require.Equal(t, []sdkaction.Change{
		{Path: "/note", Op: sdkaction.ChangeReplace, Before: `"short"`},
		{Path: "/spec", Op: sdkaction.ChangeReplace},
	}, diff.changes)

	hidden := diffApply(applyTestMap(map[string]resourcev2.Value{"note": applyTestString("a")}), applyTestMap(map[string]resourcev2.Value{"note": applyTestString("b\u200b")}))
	require.Equal(t, []sdkaction.Change{{Path: "/note", Op: sdkaction.ChangeReplace, Before: `"a"`}}, hidden.changes)
}

func TestApplyDiffCountsWhatItDoesNotList(t *testing.T) {
	stored, draft := map[string]resourcev2.Value{}, map[string]resourcev2.Value{}
	const fields = sdkaction.MaxPreviewChanges + 5
	for i := range fields {
		key := fmt.Sprintf("field-%03d", i)
		stored[key] = applyTestString("before")
		draft[key] = applyTestString("after")
	}
	diff := diffApply(applyTestMap(stored), applyTestMap(draft))
	require.Len(t, diff.changes, sdkaction.MaxPreviewChanges)
	require.Equal(t, 5, diff.omitted)
	require.Equal(t, "/field-000", diff.changes[0].Path)

	preview, err := applyPreview(diff, false)
	require.NoError(t, err)
	require.NoError(t, resourcev2.ValidateActionPreview(preview))
	require.Equal(t, []string{ApplyUncheckedWarning, "5 more changes are not listed."}, preview.Warnings)
	require.Empty(t, preview.Blockers)

	sensitive, err := applyPreview(diffApply(applyTestMap(stored), applyTestMap(draft)), true)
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
		if _, err := applyPreview(diffApply(before, after), false); err != nil {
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

// Only a window runs or previews an apply. Every other kind is refused with one sentence, before the plugin is read.
func TestOnlyAWindowMayApply(t *testing.T) {
	// The authorizer admits every kind, so that the refusal is the apply's own.
	allow := invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
	hub := New(diagnosticHost{boundary: allow, source: Source{}}, nil)
	t.Cleanup(func() { stopBulkTestHub(hub) })
	hub.SetRecorder(NewRecorder(nil, nil, nil))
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
