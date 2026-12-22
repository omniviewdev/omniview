package resource

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	cannotPreview = "This plugin cannot preview a write."
	notChecked    = "The server has not checked this change."
	storesOther   = "The server's dry run stores something other than these changes."
)

// modeProvider is a plugin that has handlers for a dry run and for a field patch. It keeps each kind of call apart from the fixture's writes.
type modeProvider struct {
	*mockProvider
	traits  []resourcev2.Feature
	dryRuns []resourcev2.MutationRequest
	patches []resourcev2.MutationRequest
	// stores is the body a dry run answers; nil echoes the edited object, or the stored one for a patch.
	stores   func(resourcev2.MutationRequest) (resourcev2.Value, error)
	patchErr error
	stored   func() resourcev2.Record
}

func (p *modeProvider) Features(ctx context.Context) (resourcev2.FeatureSet, error) {
	features, err := resourcev2.DetectFeatures(ctx, p.mockProvider)
	features.Traits = append(features.Traits, p.traits...)
	return features, err
}

func (p *modeProvider) MutateDryRun(_ context.Context, request resourcev2.MutationRequest) (resourcev2.Record, error) {
	p.dryRuns = append(p.dryRuns, request)
	record := p.stored()
	record.Reference = request.Reference
	if request.Patch == nil {
		record.Body = request.Input
	}
	if p.stores != nil {
		body, err := p.stores(request)
		if err != nil {
			return resourcev2.Record{}, err
		}
		record.Body = body
	}
	return record, nil
}

func (p *modeProvider) MutatePatch(_ context.Context, request resourcev2.MutationRequest) (resourcev2.Record, error) {
	p.patches = append(p.patches, request)
	if p.patchErr != nil {
		return resourcev2.Record{}, p.patchErr
	}
	record := p.stored()
	record.Reference = request.Reference
	return record, nil
}

type applyModes struct {
	dryRun, patch bool
	// noTraits keeps the capability flags and states neither trait, as no plugin of a real SDK does: the host trusts neither alone.
	noTraits bool
	readOnly []resourcev2.FieldPath
}

// withModes serves the plugin of a new fixture with handlers for both modes, a catalog that declares the named ones and the traits that go with them.
func (f *applyFixture) withModes(t *testing.T, modes applyModes) *modeProvider {
	t.Helper()
	provider := &modeProvider{mockProvider: f.provider, stored: func() resourcev2.Record { return f.stored }}
	if !modes.noTraits {
		if modes.dryRun {
			provider.traits = append(provider.traits, resourcev2.FeatureMutationDryRun)
		}
		if modes.patch {
			provider.traits = append(provider.traits, resourcev2.FeatureMutationPatch)
		}
	}
	catalog := f.provider.currentCatalog()
	f.provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		out, err := catalog(ctx, request)
		for i := range out.Types {
			for j := range out.Types[i].Capabilities {
				if out.Types[i].Capabilities[j].Operation == resourcev2.OperationMutationUpdate {
					out.Types[i].Capabilities[j].DryRun = modes.dryRun
					out.Types[i].Capabilities[j].Patch = modes.patch
				}
			}
			if modes.readOnly != nil {
				out.Types[i].Presentation = &resourcev2.TypePresentation{ReadOnlyPaths: modes.readOnly}
			}
		}
		return out, err
	})
	f.ctrl.pluginsMu.Lock()
	f.ctrl.plugins["p1"].provider = provider
	f.ctrl.pluginsMu.Unlock()
	return provider
}

func str(text string) resourcev2.Value { return resourcev2.Value{Kind: "string", String: text} }

func num(digits string) resourcev2.Value { return resourcev2.Value{Kind: "int64", Int: digits} }

func obj(members map[string]resourcev2.Value) resourcev2.Value {
	return resourcev2.Value{Kind: "map", Map: members}
}

func arr(elements ...resourcev2.Value) resourcev2.Value {
	return resourcev2.Value{Kind: "list", List: elements}
}

// A plugin that states neither trait, or declares neither flag, is sent exactly what it was sent before: one whole-object update with no new member. Its
// preview is the host's own list, which says that the plugin cannot preview a write and that nothing was checked.
func TestApplySendsNoNewMemberToAPluginWithoutTheModes(t *testing.T) {
	for name, modes := range map[string]applyModes{
		"no flag":          {},
		"flags, no traits": {dryRun: true, patch: true, noTraits: true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newApplyFixture(t)
			provider := f.withModes(t, modes)
			input := f.request(t, "r1", nil)
			preview, err := f.preview(t, input)
			require.NoError(t, err)
			require.Equal(t, []string{cannotPreview, notChecked}, preview.Warnings)
			require.Equal(t, []sdkaction.Change{{Path: "/replicas", Op: sdkaction.ChangeReplace, Before: "1", After: "3"}}, preview.Changes)

			_, err = f.ctrl.RunApply(applyWindow(t), "p1", input)
			require.NoError(t, err)
			require.Empty(t, provider.dryRuns)
			require.Empty(t, provider.patches)
			require.Len(t, f.mutations, 1)
			require.False(t, f.mutations[0].DryRun)
			require.Nil(t, f.mutations[0].Patch)
			require.Equal(t, input.Input.Map["object"], f.mutations[0].Input)
			require.True(t, f.asked[0].Context.Unchecked)
		})
	}
}

// A preview of a plugin that declares a dry run makes exactly one dry-run call and nothing else: no write, no question, no record. What it lists is what the
// plugin answers it would store.
func TestApplyPreviewMakesOneDryRunAndWritesNothing(t *testing.T) {
	f := newApplyFixture(t)
	provider := f.withModes(t, applyModes{dryRun: true})
	input := f.request(t, "r1", nil)
	preview, err := f.preview(t, input)
	require.NoError(t, err)
	require.Len(t, provider.dryRuns, 1)
	sent := provider.dryRuns[0]
	require.True(t, sent.DryRun)
	require.Equal(t, input.Input.Map["object"], sent.Input)
	require.Equal(t, new("r1"), sent.ExpectedRevision)
	require.Equal(t, []sdkaction.Change{{Path: "/replicas", Op: sdkaction.ChangeReplace, Before: "1", After: "3"}}, preview.Changes)
	require.Empty(t, preview.Warnings)
	require.Empty(t, f.mutations)
	require.Empty(t, provider.patches)
	require.Empty(t, f.asked)
	require.Empty(t, f.activity.Snapshot().Records)
}

// What the server owns and changes by itself is not listed. What a person changed is never dropped: the question lists it as sent, and both the preview and
// the question say that the server would store something else.
func TestApplyDryRunDropsOnlyWhatTheServerOwnsAndNobodyEdited(t *testing.T) {
	f := newApplyFixture(t)
	provider := f.withModes(t, applyModes{dryRun: true, readOnly: []resourcev2.FieldPath{{"meta", "version"}, {"status"}}})
	f.stored.Body.Map["meta"] = obj(map[string]resourcev2.Value{"version": num("1")})
	f.stored.Body.Map["status"] = str("ready")
	provider.stores = func(request resourcev2.MutationRequest) (resourcev2.Value, error) {
		body := obj(map[string]resourcev2.Value{})
		for key, value := range request.Input.Map {
			body.Map[key] = value
		}
		body.Map["meta"] = obj(map[string]resourcev2.Value{"version": num("2")})
		body.Map["status"] = str("ready")
		return body, nil
	}
	untouched := f.request(t, "r1", map[string]resourcev2.Value{"meta": f.stored.Body.Map["meta"], "status": str("ready")})
	preview, err := f.preview(t, untouched)
	require.NoError(t, err)
	require.Equal(t, []sdkaction.Change{{Path: "/replicas", Op: sdkaction.ChangeReplace, Before: "1", After: "3"}}, preview.Changes)
	require.Empty(t, preview.Warnings)

	edited := f.request(t, "r1", map[string]resourcev2.Value{"meta": f.stored.Body.Map["meta"], "status": str("forced")})
	preview, err = f.preview(t, edited)
	require.NoError(t, err)
	require.Equal(t, []string{storesOther}, preview.Warnings)
	_, err = f.ctrl.RunApply(applyWindow(t), "p1", edited)
	require.NoError(t, err)
	require.Equal(t, []access.Change{
		{Path: "/replicas", Op: "replace", Before: "1", After: "3"},
		{Path: "/status", Op: "replace", Before: `"ready"`, After: `"forced"`},
	}, f.asked[0].Context.Changes)
	require.Contains(t, f.asked[0].Message, storesOther)
}

// A run dry-runs once before it asks, asks with the changes it sends marked as previewed, and writes once.
func TestApplyRunDryRunsOnceThenAsksThenWritesOnce(t *testing.T) {
	f := newApplyFixture(t)
	provider := f.withModes(t, applyModes{dryRun: true})
	var askedAfter [2]int
	f.onAsk = func() { askedAfter = [2]int{len(provider.dryRuns), len(f.mutations)} }
	_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))
	require.NoError(t, err)
	require.Equal(t, [2]int{1, 0}, askedAfter, "one dry run and no write before the question")
	require.Len(t, provider.dryRuns, 1)
	require.Len(t, f.mutations, 1)
	require.False(t, f.mutations[0].DryRun)
	require.False(t, f.asked[0].Context.Unchecked)
	require.NotNil(t, f.asked[0].Context.PreviewedAt)
	require.Equal(t, []access.Change{{Path: "/replicas", Op: "replace", Before: "1", After: "3"}}, f.asked[0].Context.Changes)
	require.NotContains(t, f.asked[0].Message, storesOther)
}

// A dry run the plugin refuses ends the run before anyone is asked, in the host's own words.
func TestApplyDryRunRefusalAsksNoOneAndWritesNothing(t *testing.T) {
	f := newApplyFixture(t)
	provider := f.withModes(t, applyModes{dryRun: true})
	provider.stores = func(resourcev2.MutationRequest) (resourcev2.Value, error) {
		return resourcev2.Value{}, resourcev2.NewError("INVALID_REQUEST", "denied: "+applySecret)
	}
	input := f.request(t, "r1", nil)
	for _, run := range []func() error{
		func() error { _, err := f.preview(t, input); return err },
		func() error { _, err := f.ctrl.RunApply(applyWindow(t), "p1", input); return err },
	} {
		problem := requireAppError(t, run())
		require.Equal(t, "INVALID_REQUEST", problem.Code)
		require.Equal(t, "The plugin refused the edited object.", problem.Detail)
		require.True(t, problem.NotDispatched)
	}
	require.Empty(t, f.asked)
	require.Empty(t, f.mutations)
	requireNoSecret(t, f)
}

// A build whose window cannot show a change list sends the plugin no dry run either.
func TestApplyPreviewOfABuildThatRefusesApplyMakesNoDryRun(t *testing.T) {
	f := newApplyFixture(t)
	provider := f.withModes(t, applyModes{dryRun: true, patch: true})
	f.ctrl.SetChangeListConsent(false)
	input := f.request(t, "r1", nil)
	preview, err := f.preview(t, input)
	require.NoError(t, err)
	require.Equal(t, []string{notChecked}, preview.Warnings)
	_, err = f.ctrl.RunApply(applyWindow(t), "p1", input)
	require.Equal(t, "UNSUPPORTED", requireAppError(t, err).Code)
	require.Empty(t, provider.dryRuns)
	require.Empty(t, provider.patches)
	require.Empty(t, f.mutations)
}

// The stored body and the edit of the patch tests: a new field, a map whose member has no patch path (digits alone), a nested replace and removal, a list
// and a number. The credential is not edited.
func patchEdit(f *applyFixture, t *testing.T) actions.ApplyRequest {
	t.Helper()
	f.stored.Body.Map["ids"] = obj(map[string]resourcev2.Value{"7": str("x"), "keep": str("k")})
	f.stored.Body.Map["labels"] = obj(map[string]resourcev2.Value{"app": str("a"), "tier": str("web")})
	f.stored.Body.Map["ports"] = arr(num("80"), num("81"))
	return f.request(t, "r1", map[string]resourcev2.Value{
		"extra":  str("new"),
		"ids":    obj(map[string]resourcev2.Value{"7": str("y"), "keep": str("k")}),
		"labels": obj(map[string]resourcev2.Value{"app": str("b")}),
		"ports":  arr(num("80"), num("82")),
	})
}

// A plugin that takes a patch is sent the fields that differ, each with what the person saw: the value or its absence. A change under a segment no patch
// path can name moves up to its map, and a list is set whole. The question lists exactly the changes that are sent.
func TestApplySendsAPatchOfExactlyWhatTheQuestionShows(t *testing.T) {
	f := newApplyFixture(t)
	provider := f.withModes(t, applyModes{patch: true})
	input := patchEdit(f, t)
	_, err := f.ctrl.RunApply(applyWindow(t), "p1", input)
	require.NoError(t, err)

	require.Empty(t, f.mutations, "a patch never reaches Mutate")
	require.Empty(t, provider.dryRuns)
	require.Len(t, provider.patches, 1)
	sent := provider.patches[0]
	require.Equal(t, resourcev2.Value{}, sent.Input)
	require.Equal(t, "update", sent.Operation)
	require.Equal(t, new("r1"), sent.ExpectedRevision)
	require.Equal(t, new("uid-1"), sent.Reference.Incarnation)
	require.Equal(t, []resourcev2.FieldChange{
		{Path: resourcev2.FieldPath{"extra"}, Value: new(str("new")), ExpectAbsent: true},
		{Path: resourcev2.FieldPath{"ids"}, Value: new(input.Input.Map["object"].Map["ids"]), Expected: new(f.stored.Body.Map["ids"])},
		{Path: resourcev2.FieldPath{"labels", "app"}, Value: new(str("b")), Expected: new(str("a"))},
		{Path: resourcev2.FieldPath{"labels", "tier"}, Remove: true, Expected: new(str("web"))},
		{Path: resourcev2.FieldPath{"ports"}, Value: new(arr(num("80"), num("82"))), Expected: new(arr(num("80"), num("81")))},
		{Path: resourcev2.FieldPath{"replicas"}, Value: new(num("3")), Expected: new(num("1"))},
	}, sent.Patch)
	require.NoError(t, resourcev2.ValidateMutationRequest(sent))

	require.Equal(t, []access.Change{
		{Path: "/extra", Op: "add", After: `"new"`},
		{Path: "/ids", Op: "replace", Before: `{"7":"x","keep":"k"}`, After: `{"7":"y","keep":"k"}`},
		{Path: "/labels/app", Op: "replace", Before: `"a"`, After: `"b"`},
		{Path: "/labels/tier", Op: "remove", Before: `"web"`},
		{Path: "/ports", Op: "replace", Before: `[80,81]`, After: `[80,82]`},
		{Path: "/replicas", Op: "replace", Before: "1", After: "3"},
	}, f.asked[0].Context.Changes)
	require.Equal(t, "This changes only the listed fields of the resource.", f.asked[0].Message)
	require.Contains(t, f.asked[0].ArgumentsJSON, `"patch":{"sha256":"`)
	require.NotContains(t, f.asked[0].ArgumentsJSON, `"object"`)
	requireNoSecret(t, f)
}

// A wider change too large to show says what differs inside it, after the changes that are sent.
func TestApplyListsWhatDiffersInsideAWiderChangeItCannotShow(t *testing.T) {
	f := newApplyFixture(t)
	f.withModes(t, applyModes{patch: true})
	long := strings.Repeat("ab ", 100) + "end"
	f.stored.Body.Map["containers"] = arr(obj(map[string]resourcev2.Value{"image": str(long)}), obj(map[string]resourcev2.Value{"image": str("v1"), "note": str(long)}))
	input := f.request(t, "r1", map[string]resourcev2.Value{
		"containers": arr(obj(map[string]resourcev2.Value{"image": str(long)}), obj(map[string]resourcev2.Value{"image": str("v2"), "note": str(long)})),
	})
	preview, err := f.preview(t, input)
	require.NoError(t, err)
	require.Equal(t, []sdkaction.Change{
		{Path: "/containers", Op: sdkaction.ChangeReplace},
		{Path: "/replicas", Op: sdkaction.ChangeReplace, Before: "1", After: "3"},
		{Path: "/containers/1/image", Op: sdkaction.ChangeReplace, Before: `"v1"`, After: `"v2"`},
	}, preview.Changes)
}

// A patch is dry-run only when the capability declares it beside the dry run, and then it is the patch itself that is asked.
func TestApplyPatchIsDryRunOnlyWhenBothAreDeclared(t *testing.T) {
	f := newApplyFixture(t)
	provider := f.withModes(t, applyModes{patch: true})
	preview, err := f.preview(t, f.request(t, "r1", nil))
	require.NoError(t, err)
	require.Equal(t, []string{cannotPreview, notChecked}, preview.Warnings)
	require.Empty(t, provider.dryRuns)
	require.Empty(t, provider.patches)

	f = newApplyFixture(t)
	provider = f.withModes(t, applyModes{patch: true, dryRun: true})
	provider.stores = func(resourcev2.MutationRequest) (resourcev2.Value, error) {
		body := obj(map[string]resourcev2.Value{})
		for key, value := range f.stored.Body.Map {
			body.Map[key] = value
		}
		body.Map["replicas"] = num("3")
		return body, nil
	}
	preview, err = f.preview(t, f.request(t, "r1", nil))
	require.NoError(t, err)
	require.Empty(t, preview.Warnings)
	require.Len(t, provider.dryRuns, 1)
	require.True(t, provider.dryRuns[0].DryRun)
	require.Len(t, provider.dryRuns[0].Patch, 1)
	require.Empty(t, provider.patches)
	require.Empty(t, f.mutations)
}

// An edit that no patch can carry, a member of the object itself with no patch path, is sent as the whole object, and the question says so.
func TestApplyThatNoPatchCanCarryReplacesTheObjectAndSaysSo(t *testing.T) {
	f := newApplyFixture(t)
	provider := f.withModes(t, applyModes{patch: true})
	_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", map[string]resourcev2.Value{"7": str("seven")}))
	require.NoError(t, err)
	require.Empty(t, provider.patches)
	require.Len(t, f.mutations, 1)
	require.Nil(t, f.mutations[0].Patch)
	require.Equal(t, "This replaces the resource with the edited copy.", f.asked[0].Message)
}

// A conflict names fields in the host's words: only places the host sent are named, from the host's own paths, the rest are counted, and nothing of the
// plugin's text, keys or values, is shown.
func TestApplyConflictNamesOnlyTheFieldsTheHostSent(t *testing.T) {
	const marker = "plugin-authored"
	over := map[string]string{}
	for i := range resourcev2.MaxConflictFields + 1 {
		over[fmt.Sprintf("/replicas%d", i)] = marker
	}
	over["/replicas"] = marker
	for name, tc := range map[string]struct {
		fields map[string]string
		detail string
	}{
		"named": {
			map[string]string{"/replicas": marker + applySecret, "/labels/tier": marker, "/token": marker, "/" + marker: marker},
			"The resource changed since it was read. These fields no longer hold what was read: labels > tier, replicas. " +
				"Places the plugin named that this change does not touch: 2.",
		},
		"none":       {nil, "The resource changed since it was read."},
		"over bound": {over, "The resource changed since it was read."},
	} {
		t.Run(name, func(t *testing.T) {
			f := newApplyFixture(t)
			provider := f.withModes(t, applyModes{patch: true})
			provider.patchErr = &resourcev2.ResourceOperationError{Code: "CONFLICT", Message: marker + applySecret, Fields: tc.fields}
			record, err := f.ctrl.RunApply(applyWindow(t), "p1", patchEdit(f, t))
			problem := requireAppError(t, err)
			require.Equal(t, "CONFLICT", problem.Code)
			require.Equal(t, tc.detail, problem.Detail)
			require.NotContains(t, fmt.Sprint(problem, record, f.logs.Records()), marker)
			requireNoSecret(t, f, problem.Error(), record)
		})
	}
}

// A stale revision or a re-created object is refused before the plugin is asked anything of either mode.
func TestApplyModesKeepTheFences(t *testing.T) {
	for name, change := range map[string]func(*resourcev2.Record){
		"stale":      func(record *resourcev2.Record) { record.SourceRevision = new("r2") },
		"re-created": func(record *resourcev2.Record) { record.Reference.Incarnation = new("uid-2") },
	} {
		t.Run(name, func(t *testing.T) {
			f := newApplyFixture(t)
			provider := f.withModes(t, applyModes{patch: true, dryRun: true})
			change(&f.stored)
			input := f.request(t, "r1", nil)
			_, err := f.preview(t, input)
			require.Error(t, err)
			_, err = f.ctrl.RunApply(applyWindow(t), "p1", input)
			require.Error(t, err)
			require.Empty(t, provider.dryRuns)
			require.Empty(t, provider.patches)
			require.Empty(t, f.mutations)
			require.Empty(t, f.asked)
		})
	}
}

// No widening: neither a window nor a page chooses a mode or writes its own patch. An input that names one is refused before the plugin is asked anything.
func TestNoCallerNamesAModeOrAPatch(t *testing.T) {
	f := newApplyFixture(t)
	provider := f.withModes(t, applyModes{patch: true, dryRun: true})
	service, window := pageApplyService(t, f)
	object := f.request(t, "r1", nil).Input.Map["object"]
	for name, members := range map[string]map[string]resourcev2.Value{
		"a patch beside the object":   {"object": object, "expectedRevision": str("r1"), "patch": arr()},
		"a patch in place of it":      {"patch": arr(), "expectedRevision": str("r1")},
		"a dry run of the page's own": {"object": object, "expectedRevision": str("r1"), "dryRun": {Kind: "bool", Bool: true}},
	} {
		input := f.request(t, "r1", nil)
		input.Input = obj(members)
		_, err := f.ctrl.RunApply(applyWindow(t), "p1", input)
		require.Equal(t, "INVALID_REQUEST", requireAppError(t, err).Code, name)
		require.Equal(t, "INVALID_REQUEST", requireAppError(t, f.pageApply(window, t, service, input)).Code, name)
		_, err = f.preview(t, input)
		require.Equal(t, "INVALID_REQUEST", requireAppError(t, err).Code, name)
	}
	require.Empty(t, provider.dryRuns)
	require.Empty(t, provider.patches)
	require.Empty(t, f.mutations)
	require.Empty(t, f.asked)
}

// A page's apply of either mode is asked with what is sent, and its withdrawal while the plugin answers the dry run writes nothing.
func TestAPageApplyInTheModesIsAskedAndCanBeWithdrawn(t *testing.T) {
	f := newApplyFixture(t)
	provider := f.withModes(t, applyModes{patch: true, dryRun: true})
	service, window := pageApplyService(t, f)
	require.NoError(t, f.pageApply(window, t, service, f.request(t, "r1", nil)))
	require.Len(t, f.asked, 1)
	require.Equal(t, "p1", f.asked[0].PageOf)
	require.Len(t, provider.dryRuns, 1)
	require.Len(t, provider.patches, 1)

	f = newApplyFixture(t)
	provider = f.withModes(t, applyModes{patch: true, dryRun: true})
	service, window = pageApplyService(t, f)
	input := f.request(t, "r1", nil)
	var withdrawn bool
	provider.stores = func(resourcev2.MutationRequest) (resourcev2.Value, error) {
		var err error
		withdrawn, err = pageWithdraw(window, t, service, input)
		return f.stored.Body, err
	}
	problem := requireAppError(t, f.pageApply(window, t, service, input))
	require.True(t, withdrawn)
	require.Equal(t, "DECLINED", problem.Code)
	require.True(t, problem.NotDispatched)
	require.Empty(t, provider.patches)
	require.Empty(t, f.mutations)
}
