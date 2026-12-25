package resource

import (
	"context"
	"encoding/json"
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
	storesOther   = "The server would store something else too."
)

// modeProvider is a plugin that has handlers for a dry run and for a field patch. It keeps each kind of call apart from the fixture's writes.
type modeProvider struct {
	*mockProvider
	traits  []resourcev2.Feature
	dryRuns []resourcev2.MutationRequest
	patches []resourcev2.MutationRequest
	// stores is the body a dry run answers; nil echoes the edited object, or the stored one for a patch.
	stores func(resourcev2.MutationRequest) (resourcev2.Value, error)
	// answers changes the rest of the record a dry run answers, and during is called with the dry run's own context.
	answers  func(*resourcev2.Record)
	during   func(context.Context)
	patchErr error
	stored   func() resourcev2.Record
}

func (p *modeProvider) Features(ctx context.Context) (resourcev2.FeatureSet, error) {
	features, err := resourcev2.DetectFeatures(ctx, p.mockProvider)
	features.Traits = append(features.Traits, p.traits...)
	return features, err
}

func (p *modeProvider) MutateDryRun(ctx context.Context, request resourcev2.MutationRequest) (resourcev2.Record, error) {
	p.dryRuns = append(p.dryRuns, request)
	if p.during != nil {
		p.during(ctx)
	}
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
	if p.answers != nil {
		p.answers(&record)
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
	// summaryForm declares a second representation beside the whole one.
	summaryForm bool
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
			if modes.summaryForm {
				out.Types[i].DefaultRepresentation = out.Types[i].Representations[0].ID
				out.Types[i].Representations = append(out.Types[i].Representations, resourcev2.Representation{ID: "summary", Revision: "r1"})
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

// echoed is the edited object with the members given, and without those given as the zero value.
func echoed(request resourcev2.MutationRequest, members map[string]resourcev2.Value) resourcev2.Value {
	body := obj(map[string]resourcev2.Value{})
	for key, value := range request.Input.Map {
		body.Map[key] = value
	}
	for key, value := range members {
		if value.Kind == "" {
			delete(body.Map, key)
			continue
		}
		body.Map[key] = value
	}
	return body
}

// What the server owns and changes by itself is not listed: the preview and the question list what was asked for, and no difference of the server's.
func TestApplyDryRunSetsAsideWhatTheServerOwns(t *testing.T) {
	f := newApplyFixture(t)
	provider := f.withModes(t, applyModes{dryRun: true, readOnly: []resourcev2.FieldPath{{"meta", "version"}, {"status"}}})
	f.stored.Body.Map["meta"] = obj(map[string]resourcev2.Value{"version": num("1")})
	f.stored.Body.Map["status"] = str("ready")
	provider.stores = func(request resourcev2.MutationRequest) (resourcev2.Value, error) {
		return echoed(request, map[string]resourcev2.Value{"meta": obj(map[string]resourcev2.Value{"version": num("2")}), "status": str("syncing")}), nil
	}
	input := f.request(t, "r1", map[string]resourcev2.Value{"meta": f.stored.Body.Map["meta"], "status": str("ready")})
	preview, err := f.previewApply(t, input)
	require.NoError(t, err)
	require.Equal(t, []sdkaction.Change{{Path: "/replicas", Op: sdkaction.ChangeReplace, Before: "1", After: "3"}}, preview.Preview.Changes)
	require.Empty(t, preview.Preview.Warnings)
	require.Empty(t, preview.Preview.Blockers)
	require.Empty(t, preview.Server)
	_, err = f.ctrl.RunApply(applyWindow(t), "p1", input)
	require.NoError(t, err)
	require.Empty(t, f.asked[0].Context.ServerChanges)
	require.NotContains(t, f.asked[0].Message, storesOther)
}

// What the server would also change, and what it would not keep, are shown as a list of their own beside what was asked for, on both surfaces.
func TestApplyShowsWhatTheServerWouldStoreInstead(t *testing.T) {
	f := newApplyFixture(t)
	provider := f.withModes(t, applyModes{dryRun: true})
	provider.stores = func(request resourcev2.MutationRequest) (resourcev2.Value, error) {
		return echoed(request, map[string]resourcev2.Value{"replicas": num("1"), "injected": str("sidecar"), "password": str(applySecretNew)}), nil
	}
	input := f.request(t, "r1", nil)
	asked := []sdkaction.Change{{Path: "/replicas", Op: sdkaction.ChangeReplace, Before: "1", After: "3"}}
	server := []sdkaction.Change{
		{Path: "/injected", Op: sdkaction.ChangeAdd, After: `"sidecar"`},
		{Path: "/password", Op: sdkaction.ChangeAdd},
		{Path: "/replicas", Op: sdkaction.ChangeReplace, Before: "3", After: "1"},
	}
	preview, err := f.previewApply(t, input)
	require.NoError(t, err)
	require.Equal(t, asked, preview.Preview.Changes)
	require.Equal(t, server, preview.Server)
	require.Empty(t, preview.Preview.Warnings)
	encoded, err := json.Marshal(preview)
	require.NoError(t, err)
	require.Contains(t, string(encoded), `"server":[{"path":"/injected"`)

	_, err = f.ctrl.RunApply(applyWindow(t), "p1", input)
	require.NoError(t, err)
	require.Equal(t, []access.Change{{Path: "/replicas", Op: "replace", Before: "1", After: "3"}}, f.asked[0].Context.Changes)
	require.Equal(t, []access.Change{
		{Path: "/injected", Op: "add", After: "sidecar"},
		{Path: "/password", Op: "add", Secret: true},
		{Path: "/replicas", Op: "replace", Before: "3", After: "1"},
	}, f.asked[0].Context.ServerChanges)
	open, _, _ := strings.Cut(f.asked[0].Message, "\n\n")
	require.Contains(t, open, storesOther, "what the server would store instead is said in the open")
	requireNoSecret(t, f, preview)
}

// A dry run answers the record the write would store: its revision may be another or none, and the revision sent with it holds the concurrency.
func TestApplyAcceptsADryRunOfAnyRevision(t *testing.T) {
	for name, revision := range map[string]*string{"a new revision": new("r2"), "no revision": nil} {
		t.Run(name, func(t *testing.T) {
			f := newApplyFixture(t)
			provider := f.withModes(t, applyModes{dryRun: true})
			provider.answers = func(record *resourcev2.Record) { record.SourceRevision = revision }
			input := f.request(t, "r1", nil)
			preview, err := f.previewApply(t, input)
			require.NoError(t, err)
			require.Empty(t, preview.Preview.Warnings)
			_, err = f.ctrl.RunApply(applyWindow(t), "p1", input)
			require.NoError(t, err)
			require.False(t, f.asked[0].Context.Unchecked)
			require.Equal(t, new("r1"), provider.dryRuns[0].ExpectedRevision)
			require.Len(t, f.mutations, 1)
		})
	}
}

// A dry run that answers another representation than the object read cannot be read by the same privacy rules: it is refused, unshown.
func TestApplyRefusesADryRunOfAnotherFormOfTheObject(t *testing.T) {
	for name, change := range map[string]func(*resourcev2.Record){
		"representation": func(record *resourcev2.Record) {
			record.Representation = resourcev2.Representation{ID: "summary", Revision: "r1"}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newApplyFixture(t)
			// The request is built while the type still declares one representation.
			input := f.request(t, "r1", nil)
			provider := f.withModes(t, applyModes{dryRun: true, summaryForm: true})
			provider.answers = change
			provider.stores = func(request resourcev2.MutationRequest) (resourcev2.Value, error) {
				return echoed(request, map[string]resourcev2.Value{"other": str(applySecretNew)}), nil
			}
			preview, err := f.previewApply(t, input)
			require.Equal(t, "UNSUPPORTED", requireAppError(t, err).Code)
			_, err = f.ctrl.RunApply(applyWindow(t), "p1", input)
			require.Equal(t, "UNSUPPORTED", requireAppError(t, err).Code)
			require.Empty(t, f.asked)
			require.Empty(t, f.mutations)
			requireNoSecret(t, f, preview)
		})
	}
}

// Masking what the server owns makes no map and removes none: an empty map the person added stays, though all the server put in it is its own.
func TestApplyMaskNeverMakesOrRemovesAMap(t *testing.T) {
	f := newApplyFixture(t)
	provider := f.withModes(t, applyModes{dryRun: true, readOnly: []resourcev2.FieldPath{{"meta", "version"}}})
	provider.stores = func(request resourcev2.MutationRequest) (resourcev2.Value, error) {
		return echoed(request, map[string]resourcev2.Value{"meta": obj(map[string]resourcev2.Value{"version": num("1")})}), nil
	}
	preview, err := f.previewApply(t, f.request(t, "r1", map[string]resourcev2.Value{"meta": obj(map[string]resourcev2.Value{})}))
	require.NoError(t, err)
	require.Empty(t, preview.Server, "the server keeps the map the person added")

	// A map the server adds only for what it owns is not made to disappear either.
	preview, err = f.previewApply(t, f.request(t, "r1", nil))
	require.NoError(t, err)
	require.Equal(t, []sdkaction.Change{{Path: "/meta", Op: sdkaction.ChangeAdd, After: "{}"}}, preview.Server)
}

// An edit of a field the server owns is refused by name before any dry run or write, with or without the plugin's modes, and it is never left out of the list.
func TestApplyRefusesAnEditOfWhatTheServerOwns(t *testing.T) {
	const refusal = "The edit changes fields the server owns: meta > version, status. Put them back as they were read."
	for name, modes := range map[string]applyModes{"modes": {dryRun: true, patch: true}, "whole object": {}} {
		t.Run(name, func(t *testing.T) {
			f := newApplyFixture(t)
			modes.readOnly = []resourcev2.FieldPath{{"meta", "version"}, {"status"}}
			provider := f.withModes(t, modes)
			f.stored.Body.Map["meta"] = obj(map[string]resourcev2.Value{"version": num("1")})
			f.stored.Body.Map["status"] = str("ready")
			input := f.request(t, "r1", map[string]resourcev2.Value{"meta": obj(map[string]resourcev2.Value{}), "status": str("forced")})
			preview, err := f.previewApply(t, input)
			require.NoError(t, err)
			require.Equal(t, []string{refusal}, preview.Preview.Blockers)
			require.Equal(t, []sdkaction.Change{
				{Path: "/meta/version", Op: sdkaction.ChangeRemove, Before: "1"},
				{Path: "/replicas", Op: sdkaction.ChangeReplace, Before: "1", After: "3"},
				{Path: "/status", Op: sdkaction.ChangeReplace, Before: `"ready"`, After: `"forced"`},
			}, preview.Preview.Changes)
			_, err = f.ctrl.RunApply(applyWindow(t), "p1", input)
			problem := requireAppError(t, err)
			require.Equal(t, "INVALID_REQUEST", problem.Code)
			require.Equal(t, refusal, problem.Detail)
			require.True(t, problem.NotDispatched)
			require.Empty(t, provider.dryRuns)
			require.Empty(t, provider.patches)
			require.Empty(t, f.mutations)
			require.Empty(t, f.asked)
		})
	}
}

// The refusal names the server's fields within a blocker's bound, whatever the plugin declared, and counts the rest.
func TestApplyOwnedRefusalFitsABlocker(t *testing.T) {
	var owned []resourcev2.FieldPath
	stored, edited := map[string]resourcev2.Value{}, map[string]resourcev2.Value{}
	for i := range 20 {
		key := fmt.Sprintf("a-rather-long-field-name-%02d", i)
		owned = append(owned, resourcev2.FieldPath{key})
		stored[key], edited[key] = str("read"), str("edited")
	}
	f := newApplyFixture(t)
	f.withModes(t, applyModes{readOnly: owned})
	for key, value := range stored {
		f.stored.Body.Map[key] = value
	}
	preview, err := f.preview(t, f.request(t, "r1", edited))
	require.NoError(t, err)
	require.Len(t, preview.Blockers, 1)
	require.LessOrEqual(t, len(preview.Blockers[0]), sdkaction.MaxPreviewTextBytes)
	require.Contains(t, preview.Blockers[0], "a-rather-long-field-name-00")
	require.Contains(t, preview.Blockers[0], " more. Put them back as they were read.")
}

// A type whose values are not shown shows none in the question either, and still every change.
func TestApplyQuestionOfASensitiveTypeShowsNoValue(t *testing.T) {
	f := newApplyFixture(t)
	f.withoutResolver(t)
	_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))
	require.NoError(t, err)
	require.Equal(t, []access.Change{{Path: "/replicas", Op: "replace"}}, f.asked[0].Context.Changes)
}

// padded is a list of one container that differs from another only past what a change shows.
func padded(image string, privileged bool, pad int) resourcev2.Value {
	return arr(obj(map[string]resourcev2.Value{
		"image": str(image), "privileged": {Kind: "bool", Bool: privileged}, "note": str(strings.Repeat("ab ", pad) + "end"),
	}))
}

// A replaced list or map with either side too large to show is followed by what differs inside it, whichever side that is.
func TestApplyListsWhatAOneSidedWithheldReplacementChanges(t *testing.T) {
	for name, modes := range map[string]applyModes{"patch": {patch: true}, "whole object": {}} {
		t.Run(name, func(t *testing.T) {
			f := newApplyFixture(t)
			f.withModes(t, modes)
			f.stored.Body.Map["containers"] = padded("v1", false, 130)
			grown := padded("v2", true, 180)
			input := f.request(t, "r1", map[string]resourcev2.Value{"containers": grown, "replicas": num("1")})
			preview, err := f.preview(t, input)
			require.NoError(t, err)
			require.Subset(t, preview.Changes, []sdkaction.Change{
				{Path: "/containers/0/image", Op: sdkaction.ChangeReplace, Before: `"v1"`, After: `"v2"`},
				{Path: "/containers/0/privileged", Op: sdkaction.ChangeReplace, Before: "false", After: "true"},
			})
		})
	}
	// An element too large to show is followed by its members, added or removed.
	f := newApplyFixture(t)
	f.stored.Body.Map["containers"] = arr()
	added := f.request(t, "r1", map[string]resourcev2.Value{"containers": padded("v2", true, 200), "replicas": num("1")})
	preview, err := f.preview(t, added)
	require.NoError(t, err)
	require.Contains(t, preview.Changes, sdkaction.Change{Path: "/containers/0/privileged", Op: sdkaction.ChangeAdd, After: "true"})
}

// bulk is a member of count new fields.
func bulk(count int) map[string]resourcev2.Value {
	members := make(map[string]resourcev2.Value, count)
	for i := range count {
		members[fmt.Sprintf("f%03d", i)] = str("v")
	}
	return members
}

// Nobody approves what they cannot see. A window's question lists every change, however many the preview has to count; an apply whose changes cannot all be
// listed is refused, for a window and for a page, before the plugin is asked anything.
func TestApplyAsksOnlyWhereEveryChangeIsListed(t *testing.T) {
	f := newApplyFixture(t)
	f.withModes(t, applyModes{patch: true})
	_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", bulk(100)))
	require.NoError(t, err)
	require.Len(t, f.asked[0].Context.Changes, 101)
	require.Zero(t, f.asked[0].Context.OmittedChanges)

	const tooMany = "This edit changes more than can be shown for approval. Make a smaller edit."
	const unshown = "This edit changes a field whose path cannot be shown as it is, so it cannot be approved."
	for name, tc := range map[string]struct {
		edit    map[string]resourcev2.Value
		refusal string
	}{
		// 257 changes pass a patch's bound, so that the whole object would be written.
		"more than a question lists":   {bulk(resourcev2.MaxPatchChanges), tooMany},
		"a name that reads as another": {map[string]resourcev2.Value{"\u0441ommand": str("x")}, unshown},
	} {
		t.Run(name, func(t *testing.T) {
			refused := newApplyFixture(t)
			provider := refused.withModes(t, applyModes{patch: true, dryRun: true})
			service, window := pageApplyService(t, refused)
			input := refused.request(t, "r1", tc.edit)
			preview, previewErr := refused.preview(t, input)
			require.NoError(t, previewErr)
			require.Equal(t, []string{tc.refusal}, preview.Blockers)
			for _, run := range []func() error{
				func() error {
					_, runErr := refused.ctrl.RunApply(applyWindow(t), "p1", input)
					return runErr
				},
				func() error { return refused.pageApply(window, t, service, input) },
			} {
				problem := requireAppError(t, run())
				require.Equal(t, "INVALID_REQUEST", problem.Code)
				require.Equal(t, tc.refusal, problem.Detail)
				require.True(t, problem.NotDispatched)
			}
			require.Empty(t, refused.asked)
			require.Empty(t, refused.mutations)
			require.Empty(t, provider.patches)
			require.Empty(t, provider.dryRuns)
		})
	}
}

// The server's own differences never refuse an edit: up to the bound they are listed and the rest counted, one at a path that cannot be shown included.
func TestApplyCountsTheServersDifferencesItDoesNotList(t *testing.T) {
	f := newApplyFixture(t)
	provider := f.withModes(t, applyModes{dryRun: true})
	provider.stores = func(request resourcev2.MutationRequest) (resourcev2.Value, error) {
		members := bulk(resourcev2.MaxPatchChanges + 5)
		members["\u0441ommand"] = str("x")
		return echoed(request, members), nil
	}
	input := f.request(t, "r1", nil)
	preview, err := f.previewApply(t, input)
	require.NoError(t, err)
	require.Empty(t, preview.Preview.Blockers)
	require.Len(t, preview.Server, sdkaction.MaxPreviewChanges)
	require.Contains(t, preview.Preview.Warnings, fmt.Sprintf("%d more differences of the server's are not listed.", resourcev2.MaxPatchChanges+6-sdkaction.MaxPreviewChanges))

	_, err = f.ctrl.RunApply(applyWindow(t), "p1", input)
	require.NoError(t, err)
	require.Len(t, f.asked[0].Context.ServerChanges, resourcev2.MaxPatchChanges)
	require.Equal(t, 6, f.asked[0].Context.OmittedServerChanges)
	require.Contains(t, f.asked[0].Message, storesOther)

	// Differences at paths that cannot be shown alone are still said.
	f = newApplyFixture(t)
	provider = f.withModes(t, applyModes{dryRun: true})
	provider.stores = func(request resourcev2.MutationRequest) (resourcev2.Value, error) {
		return echoed(request, map[string]resourcev2.Value{"\u0441ommand": str("x")}), nil
	}
	_, err = f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))
	require.NoError(t, err)
	require.Empty(t, f.asked[0].Context.ServerChanges)
	require.Equal(t, 1, f.asked[0].Context.OmittedServerChanges)
	require.Contains(t, f.asked[0].Message, storesOther)
}

// entry is one object of a list that the server keeps in an order of its own.
func entry(name, at string) resourcev2.Value {
	return obj(map[string]resourcev2.Value{"manager": str(name), "time": str(at), "fields": str(strings.Repeat("ab ", 100))})
}

// A list of objects the server puts in another order is one difference, not a row for every member; a list it extends or edits in place is still listed
// by what changed.
func TestApplyShowsAReorderedListOfTheServersAsOneDifference(t *testing.T) {
	for name, tc := range map[string]struct {
		stores resourcev2.Value
		want   []sdkaction.Change
	}{
		"reordered": {
			arr(entry("b", "1"), entry("a", "2"), entry("c", "1")),
			[]sdkaction.Change{{Path: "/owners", Op: sdkaction.ChangeReplace}},
		},
		"edited in place": {
			arr(entry("a", "2"), entry("b", "1"), entry("c", "1")),
			[]sdkaction.Change{{Path: "/owners/0/time", Op: sdkaction.ChangeReplace, Before: `"1"`, After: `"2"`}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newApplyFixture(t)
			provider := f.withModes(t, applyModes{dryRun: true})
			f.stored.Body.Map["owners"] = arr(entry("a", "1"), entry("b", "1"), entry("c", "1"))
			provider.stores = func(request resourcev2.MutationRequest) (resourcev2.Value, error) {
				return echoed(request, map[string]resourcev2.Value{"owners": tc.stores}), nil
			}
			preview, err := f.previewApply(t, f.request(t, "r1", map[string]resourcev2.Value{"owners": f.stored.Body.Map["owners"]}))
			require.NoError(t, err)
			require.Equal(t, tc.want, preview.Server)
		})
	}
	// An element the server puts in front is no reorder: what the list gains is read.
	f := newApplyFixture(t)
	provider := f.withModes(t, applyModes{dryRun: true})
	f.stored.Body.Map["owners"] = arr(entry("a", "1"), entry("b", "1"))
	provider.stores = func(request resourcev2.MutationRequest) (resourcev2.Value, error) {
		return echoed(request, map[string]resourcev2.Value{"owners": arr(entry("z", "9"), entry("a", "1"), entry("b", "1"))}), nil
	}
	preview, err := f.previewApply(t, f.request(t, "r1", map[string]resourcev2.Value{"owners": f.stored.Body.Map["owners"]}))
	require.NoError(t, err)
	require.Contains(t, preview.Server, sdkaction.Change{Path: "/owners/0/manager", Op: sdkaction.ChangeReplace, Before: `"a"`, After: `"z"`})
}

// A change under a field whose values are hidden stops at that field: the names beneath it are no more shown than the values, in the list, the question,
// the preview, the record or a conflict.
func TestApplyShowsNoNameBeneathAHiddenField(t *testing.T) {
	const name = "alpha-entry"
	f := newApplyFixture(t)
	f.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
		return inlineSchemaBinding(`{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","properties":{` +
			`"note":{"type":"object","x-sensitive":true},"replicas":{"type":"integer"}}}`), nil
	}
	provider := f.withModes(t, applyModes{patch: true})
	f.stored.Body.Map["note"] = obj(map[string]resourcev2.Value{name: str("a"), "beta-entry": str("b")})
	input := f.request(t, "r1", map[string]resourcev2.Value{"note": obj(map[string]resourcev2.Value{name: str("c"), "gamma-entry": str("d")})})
	const merged = "2 more changes are inside hidden fields that are already listed."
	preview, err := f.preview(t, input)
	require.NoError(t, err)
	require.Equal(t, []sdkaction.Change{
		{Path: "/note", Op: sdkaction.ChangeReplace},
		{Path: "/replicas", Op: sdkaction.ChangeReplace, Before: "1", After: "3"},
	}, preview.Changes)
	require.Contains(t, preview.Warnings, merged)

	provider.patchErr = &resourcev2.ResourceOperationError{Code: "CONFLICT", Fields: map[string]string{"/note/" + name: "changed", "/note/beta-entry": "changed"}}
	record, err := f.ctrl.RunApply(applyWindow(t), "p1", input)
	problem := requireAppError(t, err)
	require.Equal(t, "The resource changed since it was read. These fields no longer hold what was read: note.", problem.Detail)
	require.Len(t, provider.patches[0].Patch, 4, "the plugin is sent each change")
	open, _, _ := strings.Cut(f.asked[0].Message, "\n\n")
	require.Equal(t, "Changes only the listed fields.\n"+merged, open, "what else changes is said in the open")
	require.Zero(t, f.asked[0].Context.OmittedChanges)
	for _, part := range []any{f.asked, preview, problem, record, f.activity.Snapshot(), f.logs.Records()} {
		shown := fmt.Sprintf("%+v", part)
		for _, private := range []string{name, "beta-entry", "gamma-entry"} {
			require.NotContains(t, shown, private)
		}
	}
}

// A question for a plugin with no dry run says so, as the preview does.
func TestApplyQuestionSaysThePluginCannotPreview(t *testing.T) {
	f := newApplyFixture(t)
	f.withModes(t, applyModes{patch: true})
	_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))
	require.NoError(t, err)
	require.Equal(t, "Changes only the listed fields.\n\n"+cannotPreview, f.asked[0].Message)
}

// No dry run is made for a question that could not be asked.
func TestApplyMakesNoDryRunWhereNoQuestionCanBeAsked(t *testing.T) {
	f := newApplyFixture(t)
	provider := f.withModes(t, applyModes{dryRun: true})
	f.ctrl.SetBroker(actions.NewBroker(nil))
	_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))
	require.Equal(t, "CONFIRMATION_UNAVAILABLE", requireAppError(t, err).Code)
	require.Empty(t, provider.dryRuns)
}

// A page's apply whose dry run the plugin refused answers the same edit with the same refusal for a while, without asking the plugin again. Another edit
// is dry-run and asked: nobody declined anything. A refusal keeps no place among the questions.
func TestAPagesRefusedDryRunIsNotRepeated(t *testing.T) {
	f := newApplyFixture(t)
	provider := f.withModes(t, applyModes{dryRun: true})
	provider.stores = func(request resourcev2.MutationRequest) (resourcev2.Value, error) {
		if request.Input.Map["replicas"].Int == "3" {
			return resourcev2.Value{}, resourcev2.NewError("INVALID_REQUEST", "no")
		}
		return request.Input, nil
	}
	service, window := pageApplyService(t, f)
	first := requireAppError(t, f.pageApply(window, t, service, f.request(t, "r1", nil)))
	require.Equal(t, "INVALID_REQUEST", first.Code)
	gets := f.gets
	again := requireAppError(t, f.pageApply(window, t, service, f.request(t, "r1", nil)))
	require.Equal(t, "INVALID_REQUEST", again.Code)
	require.Equal(t, first.Detail, again.Detail)
	require.True(t, again.NotDispatched)
	require.Len(t, provider.dryRuns, 1)
	require.Equal(t, gets, f.gets, "the object is not read again either")

	// The person's own applies are not remembered, and more refusals than the line holds leave it free.
	for range 20 {
		_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))
		require.Equal(t, "INVALID_REQUEST", requireAppError(t, err).Code)
	}

	// The person fixes the refused value and saves again.
	require.NoError(t, f.pageApply(window, t, service, f.request(t, "r1", map[string]resourcev2.Value{"replicas": num("2")})))
	require.Len(t, f.asked, 1)
	require.Len(t, f.mutations, 1)
}

// A withdrawal cancels a dry run in flight, and is remembered against nothing: the page that comes back saves as before.
func TestAWithdrawalCancelsThePagesDryRun(t *testing.T) {
	f := newApplyFixture(t)
	provider := f.withModes(t, applyModes{dryRun: true})
	service, window := pageApplyService(t, f)
	input := f.request(t, "r1", nil)
	var during error
	provider.during = func(ctx context.Context) {
		withdrawn, err := pageWithdraw(window, t, service, input)
		require.NoError(t, err)
		require.True(t, withdrawn)
		during = ctx.Err()
	}
	require.Equal(t, "DECLINED", requireAppError(t, f.pageApply(window, t, service, input)).Code)
	require.ErrorIs(t, during, context.Canceled)
	require.Empty(t, f.asked)
	require.Empty(t, f.mutations)

	provider.during = nil
	require.NoError(t, f.pageApply(window, t, service, input))
	require.Len(t, provider.dryRuns, 2)
	require.Len(t, f.asked, 1)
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
// path can name moves up to its map, and a list is set whole. The question carries exactly the changes that are sent, and says each field they change.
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
		{Path: "/extra", Op: "add", After: "new"},
		{Path: "/ids/7", Op: "replace", Before: "x", After: "y"},
		{Path: "/labels/app", Op: "replace", Before: "a", After: "b"},
		{Path: "/labels/tier", Op: "remove", Before: "web"},
		{Path: "/ports/item 2", Op: "replace", Before: "81", After: "82"},
		{Path: "/replicas", Op: "replace", Before: "1", After: "3"},
	}, f.asked[0].Context.Changes)
	require.Equal(t, []access.Change{
		{Path: "/extra", Op: "add", After: `"new"`},
		{Path: "/ids", Op: "replace", Before: `{"7":"x","keep":"k"}`, After: `{"7":"y","keep":"k"}`},
		{Path: "/labels/app", Op: "replace", Before: `"a"`, After: `"b"`},
		{Path: "/labels/tier", Op: "remove", Before: `"web"`},
		{Path: "/ports", Op: "replace", Before: `[80,81]`, After: `[80,82]`},
		{Path: "/replicas", Op: "replace", Before: "1", After: "3"},
	}, f.asked[0].Context.Written)
	require.Equal(t, "Changes only the listed fields.\n\n"+cannotPreview, f.asked[0].Message)
	require.Contains(t, f.asked[0].ArgumentsJSON, `"patch":{"sha256":"`)
	require.NotContains(t, f.asked[0].ArgumentsJSON, `"object"`)
	requireNoSecret(t, f)
}

// A wider change too large to show says what differs inside it, after its own row.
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
		{Path: "/containers/1/image", Op: sdkaction.ChangeReplace, Before: `"v1"`, After: `"v2"`},
		{Path: "/replicas", Op: sdkaction.ChangeReplace, Before: "1", After: "3"},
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
	require.Equal(t, "Replaces the whole resource.\n\n"+cannotPreview, f.asked[0].Message)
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

// The question names each field that a write of a list set whole changes, its items by their names, and leaves nothing out.
func TestApplyQuestionNamesWhatAListSetWholeChanges(t *testing.T) {
	env := func(name, value string) resourcev2.Value {
		return obj(map[string]resourcev2.Value{"name": str(name), "value": str(value)})
	}
	containers := func(arg, password string, envs ...resourcev2.Value) resourcev2.Value {
		return arr(obj(map[string]resourcev2.Value{"name": str("app"), "args": arr(str("-v"), str(arg)), "env": arr(envs...), "password": str(password)}))
	}
	f := newApplyFixture(t)
	f.withModes(t, applyModes{patch: true})
	f.stored.Body.Map["containers"] = containers("old", applySecret, env("DB_HOST", "db"), env("PORT", "5432"), env("OLD", "x"))
	input := f.request(t, "r1", map[string]resourcev2.Value{
		"containers": containers("new", applySecretNew, env("PORT", "5432"), env("DB_HOST", "db2"), env("DEBUG", "true")), "replicas": num("1"),
	})
	_, err := f.ctrl.RunApply(applyWindow(t), "p1", input)
	require.NoError(t, err)
	require.Equal(t, []access.Change{
		{Path: "/containers/app/args/item 2", Op: "replace", Before: "old", After: "new"},
		{Path: "/containers/app/env", Op: "replace", Before: "DB_HOST, PORT, OLD", After: "PORT, DB_HOST, DEBUG"},
		{Path: "/containers/app/env/OLD", Op: "remove", Before: "x"},
		{Path: "/containers/app/env/DB_HOST", Op: "replace", Before: "db", After: "db2"},
		{Path: "/containers/app/env/DEBUG", Op: "add", After: `"true"`},
		{Path: "/containers/app/password", Op: "replace", Secret: true},
	}, f.asked[0].Context.Changes)
	// What is sent is one list set whole, and the question carries it as it is beside what it says of it.
	require.Equal(t, "/containers", f.asked[0].Context.Written[0].Path)
	requireNoSecret(t, f, f.asked[0].Context)
}

// A value that may be secret by the host's one rule is in none of the question's lists, nor in the preview's: only that it changes.
func TestApplyQuestionHidesWhatMayBeSecret(t *testing.T) {
	const old, next = "hunter2-before", "hunter2-after"
	env := func(value, url string) resourcev2.Value {
		return arr(obj(map[string]resourcev2.Value{"name": str("app"), "env": arr(
			obj(map[string]resourcev2.Value{"name": str("URL"), "value": str(url)}),
			obj(map[string]resourcev2.Value{"name": str("PASSWORD"), "value": str(value)}),
		)}))
	}
	for name, modes := range map[string]applyModes{"patch": {patch: true}, "whole object": {dryRun: true}} {
		t.Run(name, func(t *testing.T) {
			f := newApplyFixture(t)
			provider := f.withModes(t, modes)
			provider.stores = func(request resourcev2.MutationRequest) (resourcev2.Value, error) {
				return echoed(request, map[string]resourcev2.Value{"containers": env("hunter2-server", "a")}), nil
			}
			f.stored.Body.Map["containers"] = env(old, "a")
			input := f.request(t, "r1", map[string]resourcev2.Value{"containers": env(next, "b"), "replicas": num("1")})
			preview, err := f.previewApply(t, input)
			require.NoError(t, err)
			_, err = f.ctrl.RunApply(applyWindow(t), "p1", input)
			require.NoError(t, err)
			encoded, err := json.Marshal([]any{preview, f.asked[0].Context})
			require.NoError(t, err)
			require.NotContains(t, string(encoded), "hunter2")
			require.Contains(t, f.asked[0].Context.Changes, access.Change{Path: "/containers/app/env/PASSWORD", Op: "replace", Secret: true})
			require.Contains(t, f.asked[0].Context.Changes, access.Change{Path: "/containers/app/env/URL", Op: "replace", Before: "a", After: "b"})
		})
	}
}

// An item of a type whose values are not shown stands by its place: its name is a value of it.
func TestApplyQuestionNamesNoItemOfASensitiveType(t *testing.T) {
	list := func(value string) resourcev2.Value {
		return arr(obj(map[string]resourcev2.Value{"name": str("ledger"), "value": str(value)}))
	}
	f := newApplyFixture(t)
	f.withoutResolver(t)
	f.stored.Body.Map["entries"] = list("a")
	_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", map[string]resourcev2.Value{"entries": list("b"), "replicas": num("1")}))
	require.NoError(t, err)
	encoded, err := json.Marshal(f.asked[0].Context)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "ledger")
}
