package settings

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/visualassets"
	categories "github.com/omniviewdev/omniview/internal/settings"
	settingsstore "github.com/omniviewdev/omniview/internal/settings/store"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

func visualService(t *testing.T, store *settingsstore.Store) (*Service, *visualassets.Disk) {
	t.Helper()
	assets, err := visualassets.Open(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(assets.Close)
	service, err := Initialize(Options{
		Store:      store,
		Categories: []pkgsettings.Category{categories.ResourceVisuals},
		Migrations: map[string]Migration{categories.ResourceVisuals.ID: categories.MigrateResourceVisuals(assets)},
		Guards:     map[string]Guard{categories.ResourceVisualsConfiguration: categories.GuardResourceVisuals(assets)},
	})
	require.NoError(t, err)
	return service, assets
}

func visualConfiguration(t *testing.T, service *Service) string {
	t.Helper()
	live, err := service.GetSnapshot(Scope{Kind: hostScopeKind})
	require.NoError(t, err)
	value, ok := live.Categories["resourceVisuals"].Settings["configuration"].Value.(string)
	require.True(t, ok)
	return value
}

func visualRules(revision int, ids ...string) string {
	rules := make([]string, len(ids))
	for i, id := range ids {
		rules[i] = fmt.Sprintf(`{"id":%q,"target":{"provider":"example","type":"server"},"style":{"tone":"blue"}}`, id)
	}
	return fmt.Sprintf(`{"version":2,"revision":%d,"rules":[%s]}`, revision, strings.Join(rules, ","))
}

func TestVisualRulesRejectStaleWindowCommit(t *testing.T) {
	store := openStore(t)
	service, _ := visualService(t, store)
	scope := Scope{Kind: hostScopeKind}
	first := visualRules(1, "user/first")
	second := visualRules(1, "user/second") // Both windows read revision zero.
	_, err := service.Commit(scope, map[string]any{categories.ResourceVisualsConfiguration: first})
	require.NoError(t, err)
	_, err = service.Commit(scope, map[string]any{categories.ResourceVisualsConfiguration: second})
	require.Equal(t, codes.Aborted, status.Code(err))

	require.Equal(t, first, visualConfiguration(t, service))
	saved, err := store.LoadCategory("resourceVisuals")
	require.NoError(t, err)
	require.Equal(t, first, saved["configuration"])
}

func TestVisualRulesMigrateAPersistedV1Document(t *testing.T) {
	store := openStore(t)
	picture := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	picture.SetNRGBA(1, 1, color.NRGBA{B: 255, A: 255})
	var raster bytes.Buffer
	require.NoError(t, png.Encode(&raster, picture))
	oldID := "user/" + strings.Repeat("a", 64)
	require.NoError(t, store.SaveCategory("resourceVisuals", map[string]any{"configuration": fmt.Sprintf(
		`{"version":1,"revision":4,"rules":[{"id":"user/art","target":{"provider":"example","type":"server"},"all":[],"visual":{"assetId":%q}}],"packs":[],"disabledPacks":[],"assets":{%q:%q}}`,
		oldID, oldID, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(raster.Bytes()),
	)}))

	service, assets := visualService(t, store)
	require.Empty(t, service.RejectedSettingIDs())
	migrated := visualConfiguration(t, service)
	require.Contains(t, migrated, `"version":2`)
	require.NotContains(t, migrated, "data:image")
	saved, err := store.LoadCategory("resourceVisuals")
	require.NoError(t, err)
	require.Equal(t, migrated, saved["configuration"], "the migration is persisted once")

	_, id, found := strings.Cut(migrated, `"asset":"`)
	require.True(t, found)
	_, stored := assets.Lookup(id[:64])
	require.True(t, stored)

	// The next edit continues from the migrated revision.
	_, err = service.Commit(Scope{Kind: hostScopeKind}, map[string]any{categories.ResourceVisualsConfiguration: visualRules(5)})
	require.NoError(t, err)
}

func TestVisualRulesRecoverFromACorruptDocument(t *testing.T) {
	store := openStore(t)
	require.NoError(t, store.SaveCategory("resourceVisuals", map[string]any{"configuration": `{"version":2,"rules":[{"id":`}))
	service, _ := visualService(t, store)
	require.Equal(t, []string{categories.ResourceVisualsConfiguration}, service.RejectedSettingIDs())
	require.JSONEq(t, `{"version":2,"revision":0,"rules":[]}`, visualConfiguration(t, service))

	// The default is in effect, so the next write (or a reset) replaces the corrupt bytes.
	_, err := service.Commit(Scope{Kind: hostScopeKind}, map[string]any{categories.ResourceVisualsConfiguration: visualRules(1, "user/fresh")})
	require.NoError(t, err)
	saved, err := store.LoadCategory("resourceVisuals")
	require.NoError(t, err)
	require.Equal(t, visualRules(1, "user/fresh"), saved["configuration"])
}

func TestVisualRulesKeepAStoredInvalidRuleAndStillReset(t *testing.T) {
	store := openStore(t)
	withInvalid := visualRules(3, "user/ok", "missing-prefix")
	require.NoError(t, store.SaveCategory("resourceVisuals", map[string]any{"configuration": withInvalid}))
	service, _ := visualService(t, store)
	require.Empty(t, service.RejectedSettingIDs(), "one invalid rule does not discard the document")
	require.Equal(t, withInvalid, visualConfiguration(t, service))

	scope := Scope{Kind: hostScopeKind}
	_, err := service.Commit(scope, map[string]any{categories.ResourceVisualsConfiguration: visualRules(4, "user/ok", "missing-prefix", "user/new")})
	require.NoError(t, err)
	_, err = service.Commit(scope, map[string]any{categories.ResourceVisualsConfiguration: visualRules(5, "user/ok", "another-bad")})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = service.Commit(scope, map[string]any{categories.ResourceVisualsConfiguration: `{"version":2,"revision":5,"rules":[]}`})
	require.NoError(t, err)
}
