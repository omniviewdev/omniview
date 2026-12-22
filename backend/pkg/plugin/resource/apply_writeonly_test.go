package resource

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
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
