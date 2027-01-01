package resource

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A write never removes, replaces or moves a stored write-only value, whatever the page sent: only a change at the
// marked leaf itself, a value a person typed, may change one.

const writeOnlySchema = `{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","properties":{
	"replicas":{"type":"integer"},
	"creds":{"type":"object","writeOnly":true},
	"box":{"type":"object","properties":{"code":{"type":"string","writeOnly":true},"7":{"type":"string"}}},
	"accounts":{"type":"array","items":{"type":"object","properties":{"name":{"type":"string"},"code":{"type":"string","writeOnly":true}}}}}}`

func text(s string) resourcev2.Value { return resourcev2.Value{Kind: "string", String: s} }

func object(members map[string]resourcev2.Value) resourcev2.Value {
	return resourcev2.Value{Kind: "map", Map: members}
}

// writeOnlyApply is a stored object with write-only values, and the request of a page that sends it back with changed.
func writeOnlyApply(t *testing.T, modes applyModes, changed map[string]resourcev2.Value) (*applyFixture, *modeProvider, actions.ApplyRequest) {
	t.Helper()
	f := newApplyFixture(t)
	f.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
		return inlineSchemaBinding(writeOnlySchema), nil
	}
	// The verdict the host keeps is of the type's default representation.
	catalog := f.provider.currentCatalog()
	f.provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		out, err := catalog(ctx, request)
		for i := range out.Types {
			out.Types[i].DefaultRepresentation = out.Types[i].Representations[0].ID
		}
		return out, err
	})
	provider := f.withModes(t, modes)
	stored := map[string]resourcev2.Value{
		"creds": object(map[string]resourcev2.Value{"username": text("ops"), "password": text(applySecret)}),
		"box":   object(map[string]resourcev2.Value{"code": text(applySecret), "7": text("seven")}),
		"accounts": {Kind: "list", List: []resourcev2.Value{
			object(map[string]resourcev2.Value{"name": text("one"), "code": text(applySecret)}),
		}},
		"7": text("root"),
	}
	sent := map[string]resourcev2.Value{}
	for name, value := range stored {
		f.stored.Body.Map[name] = value
		sent[name] = value
	}
	for name, value := range changed {
		sent[name] = value
	}
	return f, provider, f.request(t, "r1", sent)
}

// The host reads no write-only value, so of a newer version it cannot say that one is still what it was when the person was asked.
func TestAnApplyThatSetsAWriteOnlyValueIsNotPutOntoANewerVersion(t *testing.T) {
	f, provider, input := writeOnlyApply(t, applyModes{patch: true}, map[string]resourcev2.Value{
		"box": object(map[string]resourcev2.Value{"code": text(applySecretNew), "7": text("seven")}),
	})
	f.onAsk = func() {
		f.restore("r2", func(body map[string]resourcev2.Value) { body["ready"] = num("2") })
	}
	_, err := f.ctrl.RunApply(applyWindow(t), "p1", input)
	require.Equal(t, "The object changed. Review again.", requireAppError(t, err).Detail)
	require.Empty(t, provider.patches)
	require.Empty(t, f.mutations)
}

// A review and a save hold a moved object to the same rule.
func TestAReviewAndASaveRefuseToPutAWriteOnlyValueOntoANewerVersion(t *testing.T) {
	f, provider, input := writeOnlyApply(t, applyModes{patch: true}, map[string]resourcev2.Value{
		"box": object(map[string]resourcev2.Value{"code": text(applySecretNew), "7": text("seven")}),
	})
	input.Input.Map["base"] = obj(maps.Clone(f.stored.Body.Map))
	f.restore("r2", func(body map[string]resourcev2.Value) { body["ready"] = num("2") })

	_, reviewErr := f.preview(t, input)
	_, saveErr := f.ctrl.RunApply(applyWindow(t), "p1", input)

	for _, err := range []error{reviewErr, saveErr} {
		require.Error(t, err)
		require.Equal(t, "The object changed. Review again.", requireAppError(t, err).Detail)
	}
	require.Empty(t, f.asked)
	require.Empty(t, provider.patches)
}

// A schema answer that is still fresh says nothing of a later catalog revision, which may mark more write-only.
func TestAWriteIsCheckedAgainstTheSchemaOfTheCurrentRevision(t *testing.T) {
	for name, attempt := range map[string]func(t *testing.T, f *applyFixture, input actions.ApplyRequest){
		"preview": func(t *testing.T, f *applyFixture, input actions.ApplyRequest) {
			preview, err := f.preview(t, input)
			require.NoError(t, err)
			assert.Contains(t, preview.Blockers, actions.ApplyWriteOnlyRefusal)
		},
		"run": func(t *testing.T, f *applyFixture, input actions.ApplyRequest) {
			_, err := f.ctrl.RunApply(applyWindow(t), "p1", input)
			require.ErrorContains(t, err, actions.ApplyWriteOnlyRefusal)
			assert.Empty(t, f.mutations)
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f, _, input := writeOnlyApply(t, applyModes{}, nil)
				marked := f.provider.ResolveSchemaFunc
				f.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
					return inlineSchemaBinding(`{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object"}`), nil
				}
				before, err := f.preview(t, input)
				require.NoError(t, err)
				require.Empty(t, before.Blockers)

				catalog := f.provider.currentCatalog()
				f.provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
					out, readErr := catalog(ctx, request)
					out.Revision = "moved"
					return out, readErr
				})
				f.provider.ResolveSchemaFunc = marked

				attempt(t, f, f.request(t, "r1", nil))
			})
		})
	}
}

func TestAWriteThatWouldTouchAWriteOnlyValueIsRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		modes   applyModes
		changed map[string]resourcev2.Value
	}{
		"a member of a write-only object is dropped": {applyModes{patch: true}, map[string]resourcev2.Value{
			"creds": object(map[string]resourcev2.Value{"password": text(applySecretNew)}),
		}},
		"a write-only object is emptied": {applyModes{patch: true}, map[string]resourcev2.Value{"creds": object(map[string]resourcev2.Value{})}},
		"a map with a withheld member is set whole for a member with no patch path": {applyModes{patch: true}, map[string]resourcev2.Value{
			"box": object(map[string]resourcev2.Value{"code": text(applySecret), "7": text("eight")}),
		}},
		"the object is sent whole for a root member with no patch path": {applyModes{patch: true}, map[string]resourcev2.Value{"7": text("other")}},
		"a list that holds one is set": {applyModes{patch: true}, map[string]resourcev2.Value{"accounts": {Kind: "list", List: []resourcev2.Value{
			object(map[string]resourcev2.Value{"name": text("two"), "code": text(applySecret)}),
		}}}},
		"the plugin takes only the whole object": {applyModes{}, nil},
		"a write-only value is taken away": {applyModes{patch: true}, map[string]resourcev2.Value{
			"box": object(map[string]resourcev2.Value{"7": text("seven")}),
		}},
	} {
		t.Run(name, func(t *testing.T) {
			f, provider, input := writeOnlyApply(t, tc.modes, tc.changed)

			preview, err := f.preview(t, input)
			require.NoError(t, err)
			assert.Contains(t, preview.Blockers, actions.ApplyWriteOnlyRefusal)
			_, err = f.ctrl.RunApply(applyWindow(t), "p1", input)

			require.ErrorContains(t, err, actions.ApplyWriteOnlyRefusal)
			assert.Empty(t, f.asked)
			assert.Empty(t, f.mutations)
			assert.Empty(t, provider.patches)
			requireNoSecret(t, f, preview)
		})
	}
}

// A schema that was read and then cannot be takes back nothing of what it marked.
func TestASchemaThatCanNoLongerBeReadStillKeepsItsWriteOnlyValues(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, _, input := writeOnlyApply(t, applyModes{}, nil)
		_, err := f.preview(t, input)
		require.NoError(t, err)

		time.Sleep(resourcecatalog.Freshness)
		f.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
			return resourcev2.SchemaBinding{}, resourcev2.NewError("UNAVAILABLE", "no schema now")
		}
		preview, err := f.preview(t, input)
		require.NoError(t, err)

		assert.Contains(t, preview.Blockers, actions.ApplyWriteOnlyRefusal)
	})
}

func unreadableSchema(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
	return resourcev2.SchemaBinding{}, resourcev2.NewError("UNAVAILABLE", "no schema now")
}

func requireRefusedUnchecked(t *testing.T, f *applyFixture, input actions.ApplyRequest) {
	t.Helper()
	_, err := f.preview(t, input)
	require.ErrorContains(t, err, "The schema could not be read, so this write cannot be checked. Try again.")
	_, err = f.ctrl.RunApply(applyWindow(t), "p1", input)
	require.ErrorContains(t, err, "The schema could not be read, so this write cannot be checked. Try again.")
	assert.Empty(t, f.asked)
	assert.Empty(t, f.mutations)
}

// A verdict goes with its catalog revision: after it, a failed read leaves nothing known of the type.
func TestAWriteIsRefusedWhenTheSchemaCannotBeReadUnderANewRevision(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, _, input := writeOnlyApply(t, applyModes{}, nil)
		_, err := f.preview(t, input)
		require.NoError(t, err)

		catalog := f.provider.currentCatalog()
		f.provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			out, readErr := catalog(ctx, request)
			out.Revision = "moved"
			return out, readErr
		})
		time.Sleep(resourcecatalog.Freshness)
		f.provider.ResolveSchemaFunc = unreadableSchema
		input = f.request(t, "r1", nil)

		requireRefusedUnchecked(t, f, input)
	})
}

func TestAWriteOfATypeWhoseSchemaWasNeverReadIsRefused(t *testing.T) {
	f, _, input := writeOnlyApply(t, applyModes{patch: true}, nil)
	f.provider.ResolveSchemaFunc = unreadableSchema

	requireRefusedUnchecked(t, f, input)
}

// resolverless is a plugin that states it resolves no schema.
type resolverless struct{ ResourceProvider }

func (r resolverless) Features(ctx context.Context) (resourcev2.FeatureSet, error) {
	features, err := resourcev2.DetectFeatures(ctx, r.ResourceProvider)
	features.Traits = slices.DeleteFunc(features.Traits, func(f resourcev2.Feature) bool { return f == resourcev2.FeatureSchemaResolver })
	return features, err
}

func (f *applyFixture) withoutResolver(t *testing.T) {
	t.Helper()
	f.provider.ResolveSchemaFunc = unreadableSchema
	f.ctrl.pluginsMu.Lock()
	defer f.ctrl.pluginsMu.Unlock()
	state := f.ctrl.plugins["p1"]
	state.provider = struct {
		resolverless
		resourcev2.Getter
		resourcev2.Mutator
	}{resolverless{state.provider}, f.provider, f.provider}
	state.featuresReady = false
}

func TestAPluginThatResolvesNoSchemaStillWrites(t *testing.T) {
	f := newApplyFixture(t)
	f.withoutResolver(t)

	_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))

	require.NoError(t, err)
	assert.Len(t, f.mutations, 1)
}

func TestTheApplyOfAPluginWithoutSchemasShowsWhatIsNoSecret(t *testing.T) {
	const shaped = "ghp_0123456789abcdefghijklmnopqrstuvwxyz"
	f := newApplyFixture(t)
	f.withoutResolver(t)
	f.stored.Body.Map["login"] = object(map[string]resourcev2.Value{"user": text("ops"), "password": text(applySecret)})
	f.stored.Body.Map["note"] = text("plain")
	input := f.request(t, "r1", map[string]resourcev2.Value{
		"login": object(map[string]resourcev2.Value{"user": text("admin"), "password": text(applySecretNew)}), "note": text(shaped),
	})

	preview, err := f.preview(t, input)

	require.NoError(t, err)
	require.Contains(t, preview.Changes, sdkaction.Change{Path: "/replicas", Op: sdkaction.ChangeReplace, Before: "1", After: "3"})
	require.Contains(t, preview.Changes, sdkaction.Change{Path: "/login/user", Op: sdkaction.ChangeReplace, Before: `"ops"`, After: `"admin"`})
	require.Contains(t, preview.Changes, sdkaction.Change{Path: "/login/password", Op: sdkaction.ChangeReplace, Before: "", After: ""})
	require.NotContains(t, fmt.Sprint(preview), shaped)
	requireNoSecret(t, f, preview)

	marked, _, whole := writeOnlyApply(t, applyModes{}, nil)
	for _, owner := range []struct {
		f        *applyFixture
		in       actions.ApplyRequest
		unmarked bool
	}{{f, input, true}, {marked, whole, false}} {
		plan, refused := owner.f.ctrl.prepareApply(testInvocationContext(), "p1", resourcev2.MutationRequest{Route: owner.in.Route, Reference: owner.in.Reference, Operation: "update", Input: owner.f.stored.Body})
		require.NoError(t, refused)
		plan.Release()
		require.Equal(t, owner.unmarked, plan.Unmarked, "whether the hub may save what it shows")
	}
}

// Another start of the plugin, which resolves no schema, comes while the schema of this one is read.
func TestASchemaThatFailsIsJudgedByThePluginThatWasAsked(t *testing.T) {
	f, _, input := writeOnlyApply(t, applyModes{}, nil)
	provider, generation, ctx, release, err := f.ctrl.operationGeneration(testInvocationContext(), "p1", input.Route)
	require.NoError(t, err)
	defer release()
	f.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
		f.ctrl.pluginsMu.Lock()
		defer f.ctrl.pluginsMu.Unlock()
		f.ctrl.plugins["p1"] = &pluginState{provider: resolverless{generation.provider}, ctx: generation.ctx, cancel: func() {}, featuresReady: true, generationID: "next"}
		return resourcev2.SchemaBinding{}, resourcev2.NewError("UNAVAILABLE", "it was replaced")
	}
	request := resourcev2.MutationRequest{Route: input.Route, Reference: input.Reference}

	schema, withheld, cause := f.ctrl.applySchema(ctx, "p1", provider, generation, request, f.stored.Representation, nil)

	require.False(t, f.ctrl.resolvesSchemas(ctx, "p1"), "the one that runs now")
	require.Nil(t, schema)
	require.True(t, withheld)
	require.Error(t, cause)
}

// The marks of an earlier reading keep the write possible, and still nothing is shown.
func TestTheApplyOfAPluginWhoseSchemaCannotBeReadHidesAll(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, _, input := writeOnlyApply(t, applyModes{}, nil)
		_, err := f.preview(t, input)
		require.NoError(t, err)
		time.Sleep(resourcecatalog.Freshness)
		f.provider.ResolveSchemaFunc = unreadableSchema

		preview, err := f.preview(t, input)

		require.NoError(t, err)
		require.NotEmpty(t, preview.Changes)
		for _, change := range preview.Changes {
			require.Empty(t, change.Before+change.After, change.Path)
		}
	})
}

// What is stored may be empty: a typed value still replaces it.
func TestATypedValueReplacesAStoredEmptyWriteOnlyValue(t *testing.T) {
	f, provider, _ := writeOnlyApply(t, applyModes{patch: true}, nil)
	f.stored.Body.Map["box"] = object(map[string]resourcev2.Value{"code": text(""), "7": text("seven")})
	input := f.request(t, "r1", map[string]resourcev2.Value{
		"creds": f.stored.Body.Map["creds"], "accounts": f.stored.Body.Map["accounts"], "7": text("root"),
		"box": object(map[string]resourcev2.Value{"code": text(applySecretNew), "7": text("seven")}),
	})

	_, err := f.ctrl.RunApply(applyWindow(t), "p1", input)

	require.NoError(t, err)
	assert.Len(t, provider.patches, 1)
}

// Where the places cannot be listed the refusal does not claim to know what the field holds.
func TestAnUnlistableTypeSaysWhichChangeItRefuses(t *testing.T) {
	f, _, _ := writeOnlyApply(t, applyModes{patch: true}, nil)
	f.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
		return inlineSchemaBinding(`{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","properties":{"spec":{"$ref":"https://example.test/s.json"}}}`), nil
	}
	input := f.request(t, "r1", map[string]resourcev2.Value{
		"creds": f.stored.Body.Map["creds"], "accounts": f.stored.Body.Map["accounts"], "7": text("root"),
		"box": object(map[string]resourcev2.Value{"code": text(applySecret)}),
	})

	preview, err := f.preview(t, input)

	require.NoError(t, err)
	assert.Equal(t, []string{"The write-only values of this type cannot be listed, so /box cannot be changed here. Change the object outside Omniview."}, preview.Blockers)
}

func TestATypedWriteOnlyValueAndAChangeElsewhereAreSentAsAPatch(t *testing.T) {
	for name, changed := range map[string]map[string]resourcev2.Value{
		"a member of a write-only object": {"creds": object(map[string]resourcev2.Value{"username": text("ops"), "password": text(applySecretNew)})},
		"a write-only field":              {"box": object(map[string]resourcev2.Value{"code": text(applySecretNew), "7": text("seven")})},
		"a field beside them":             nil, // the fixture changes replicas
	} {
		t.Run(name, func(t *testing.T) {
			f, provider, input := writeOnlyApply(t, applyModes{patch: true}, changed)

			preview, err := f.preview(t, input)
			require.NoError(t, err)
			require.Empty(t, preview.Blockers)
			_, err = f.ctrl.RunApply(applyWindow(t), "p1", input)
			require.NoError(t, err)

			require.Len(t, provider.patches, 1)
			for _, change := range provider.patches[0].Patch {
				assert.False(t, change.Remove, "%v", change.Path)
				if change.Path[0] != "replicas" {
					assert.Len(t, change.Path, 2, "only the typed leaf is sent: %v", change.Path)
				}
			}
			requireNoSecret(t, f, preview)
		})
	}
}
