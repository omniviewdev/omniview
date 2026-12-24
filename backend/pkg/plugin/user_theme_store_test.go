package plugin

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/settings"
	"github.com/omniviewdev/omniview/internal/themepack"
	"github.com/omniviewdev/plugin-sdk/pkg/theme"
)

const userTestThemeID = "user:studio/night"

func userTestFamily(id, name, parent, accent string) string {
	return fmt.Sprintf(`{"schema":"omniview.theme/v1","contract":3,"id":%q,"name":%q,"variants":[{"id":"night","name":"Night","scheme":"dark","extends":%q,"colors":{"accent":%q}}]}`, id, name, parent, accent)
}

func userTestService(t *testing.T, pm *pluginManager) *ThemeService {
	t.Helper()
	store, err := NewUserThemeStore(pm)
	require.NoError(t, err)
	return &ThemeService{Mgr: pm, UserThemes: store, AuthorizeUserThemes: func(context.Context) bool { return true }}
}

func TestUserThemesPersistCRUDAndRejectStaleClients(t *testing.T) {
	pm := newTestManager(t)
	service := userTestService(t, pm)
	ctx := t.Context()
	file := filepath.Join(userThemeDirectory, "studio.theme.json")
	initial := userTestFamily("studio", "Studio", "builtin:void", "#81A1C1")
	var events []string
	pm.emitter = extensionEventFunc(func(event string, data ...any) {
		if event == EventThemesChanged {
			require.Equal(t, []any{"user"}, data)
			// Event consumers can read the newly committed snapshot immediately.
			snapshot := service.ListThemeFamilies(t.Context())
			if len(snapshot.Owners) == 0 {
				events = append(events, "deleted")
			} else {
				require.Equal(t, "user", snapshot.Owners[0].OwnerKind)
				require.Contains(t, snapshot.Owners[0].VariantLifetimes, userTestThemeID)
				events = append(events, string(snapshot.Owners[0].Families[0]))
			}
		}
	})

	created, err := service.SaveUserTheme(ctx, initial, "")
	require.NoError(t, err)
	clients, err := service.ListUserThemes(ctx)
	require.NoError(t, err)
	require.Equal(t, []UserThemeRecord{created}, clients)
	_, err = service.SaveUserTheme(ctx, initial, "")
	require.ErrorIs(t, err, errUserThemeConflict)

	firstEdit := userTestFamily("studio", "Studio", "builtin:void", "#6F91B6")
	updated, err := service.SaveUserTheme(ctx, firstEdit, created.Revision)
	require.NoError(t, err)
	_, err = service.SaveUserTheme(ctx, userTestFamily("studio", "Studio", "builtin:void", "#931234"), clients[0].Revision)
	require.ErrorIs(t, err, errUserThemeConflict)
	onDisk, err := pm.stateRoot.ReadFile(file)
	require.NoError(t, err)
	require.JSONEq(t, firstEdit, string(onDisk))

	renamed, err := service.RenameUserTheme(ctx, "studio", "Night Studio", updated.Revision)
	require.NoError(t, err)
	require.Equal(t, "studio", renamed.ID)
	require.ErrorIs(t, service.DeleteUserTheme(ctx, "studio", updated.Revision), errUserThemeConflict)
	onDisk, err = pm.stateRoot.ReadFile(file)
	require.NoError(t, err)
	require.JSONEq(t, userTestFamily("studio", "Night Studio", "builtin:void", "#6F91B6"), string(onDisk))
	require.Equal(t, []string{initial, firstEdit, string(onDisk)}, events)

	// Bring up a fresh store from the same profile without using the prior
	// store's entries or revisions.
	restarted := newTestManager(t)
	restarted.stateRoot = pm.stateRoot
	service = userTestService(t, restarted)
	records, err := service.ListUserThemes(ctx)
	require.NoError(t, err)
	require.Len(t, records, 1)
	require.Equal(t, renamed.Family, records[0].Family)
	require.ErrorIs(t, service.DeleteUserTheme(ctx, "studio", renamed.Revision), errUserThemeConflict)
	boot := service.Mgr.ListThemeFamilies()
	require.Contains(t, boot.Owners[0].VariantLifetimes, userTestThemeID)

	restarted.emitter = pm.emitter
	require.NoError(t, service.DeleteUserTheme(ctx, "studio", records[0].Revision))
	_, err = pm.stateRoot.ReadFile(file)
	require.ErrorIs(t, err, os.ErrNotExist)
	require.Equal(t, "deleted", events[len(events)-1])
	final := newTestManager(t)
	final.stateRoot = pm.stateRoot
	service = userTestService(t, final)
	require.Empty(t, service.ListThemeFamilies(t.Context()).Owners)
}

func TestUserThemesImportOnlyCanonicalBoundedOrdinaryFiles(t *testing.T) {
	pm := newTestManager(t)
	state := pm.stateRoot
	require.NoError(t, state.MkdirAll(userThemeDirectory, 0o700))
	write := func(file, data string) {
		t.Helper()
		require.NoError(t, state.WriteFile(filepath.Join(userThemeDirectory, file), []byte(data), 0o644))
	}
	portable := userTestFamily("studio", "Copied Studio", "builtin:void", "#81A1C1")
	write("studio.theme.json", portable+"\n")
	write("different.theme.json", portable)
	write("oversize.theme.json", userTestFamily("oversize", "Large", "builtin:void", "#81A1C1")+strings.Repeat(" ", theme.MaxFileSize))
	write("partial.theme.json", "{")
	require.NoError(t, state.MkdirAll(filepath.Join(userThemeDirectory, "folder.theme.json"), 0o700))

	service := userTestService(t, pm)
	records, err := service.ListUserThemes(t.Context())
	require.NoError(t, err)
	require.Len(t, records, 1)
	require.Equal(t, "studio", records[0].ID)
	require.Equal(t, portable+"\n", string(records[0].Family))
	for _, bad := range []string{"../linked", `a\b`, "aux", "con", "lpt1", "studio/child", "Studio", "studio.theme.json"} {
		_, err = service.SaveUserTheme(t.Context(), userTestFamily(bad, "Bad", "builtin:void", "#81A1C1"), "")
		require.ErrorIs(t, err, errUserThemeInvalid, bad)
		require.ErrorIs(t, service.DeleteUserTheme(t.Context(), bad, records[0].Revision), errUserThemeInvalid, bad)
	}

	// An external editor's replacement wins over an open editor's revision.
	changed := userTestFamily("studio", "Changed on disk", "builtin:void", "#8191B1")
	write("studio.theme.json", changed)
	_, err = service.SaveUserTheme(t.Context(), portable, records[0].Revision)
	require.ErrorIs(t, err, errUserThemeConflict)
	current, err := service.UserThemes.Get("studio")
	require.NoError(t, err)
	require.JSONEq(t, changed, string(current.Family))
}

func TestUserThemesDoNotFollowOrReplaceSymlink(t *testing.T) {
	pm := newTestManager(t)
	service := userTestService(t, pm)
	outside := filepath.Join(t.TempDir(), "studio.theme.json")
	doc := userTestFamily("studio", "External", "builtin:void", "#81A1C1")
	require.NoError(t, os.WriteFile(outside, []byte(doc), 0o600))
	link := pm.stateRoot.ResolvePath(filepath.Join(userThemeDirectory, "studio.theme.json"))
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	records, err := service.ListUserThemes(t.Context())
	require.NoError(t, err)
	require.Empty(t, records)
	_, err = service.SaveUserTheme(t.Context(), doc, "")
	require.ErrorIs(t, err, errUserThemeConflict)
	_, err = service.RenameUserTheme(t.Context(), "studio", "Do not change", "some-revision")
	require.ErrorIs(t, err, errUserThemeConflict)
	require.ErrorIs(t, service.DeleteUserTheme(t.Context(), "studio", "some-revision"), errUserThemeConflict)
	info, err := os.Lstat(link)
	require.NoError(t, err)
	require.NotZero(t, info.Mode()&os.ModeSymlink)
	actual, err := os.ReadFile(outside)
	require.NoError(t, err)
	require.Equal(t, doc, string(actual))
}

func TestUserThemesRejectRedirectedDirectory(t *testing.T) {
	pm := newTestManager(t)
	outside := t.TempDir()
	path := filepath.Join(outside, "studio.theme.json")
	doc := userTestFamily("studio", "External", "builtin:void", "#81A1C1")
	require.NoError(t, os.WriteFile(path, []byte(doc), 0o600))
	if err := os.Symlink(outside, pm.stateRoot.ResolvePath(userThemeDirectory)); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	store, err := NewUserThemeStore(pm)
	require.ErrorIs(t, err, errUserThemeStorage)
	_, err = store.save(t.Context(), doc, "")
	require.ErrorIs(t, err, errUserThemeStorage)
	require.Empty(t, pm.ListThemeFamilies().Owners)
	actual, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, doc, string(actual))
}

func TestUserThemeBindingsRequireEnabledAuthorizedWindow(t *testing.T) {
	pm := newTestManager(t)
	service := &ThemeService{Mgr: pm}
	ctx := t.Context()
	doc := userTestFamily("studio", "Studio", "builtin:void", "#81A1C1")
	_, err := service.SaveUserTheme(ctx, doc, "")
	require.ErrorIs(t, err, errUserThemesDisabled)
	service = userTestService(t, pm)
	record, err := service.SaveUserTheme(ctx, doc, "")
	require.NoError(t, err)
	service.AuthorizeUserThemes = nil
	_, err = service.ListUserThemes(ctx)
	require.ErrorIs(t, err, errUserThemePermission)
	_, err = service.SaveUserTheme(ctx, userTestFamily("studio", "Intrusion", "builtin:void", "#000000"), record.Revision)
	require.ErrorIs(t, err, errUserThemePermission)
	_, err = service.RenameUserTheme(ctx, record.ID, "Intrusion", record.Revision)
	require.ErrorIs(t, err, errUserThemePermission)
	require.ErrorIs(t, service.DeleteUserTheme(ctx, record.ID, record.Revision), errUserThemePermission)
	current, err := service.UserThemes.Get(record.ID)
	require.NoError(t, err)
	require.Equal(t, record, current)
}

func TestUserThemeExternalInheritanceIsUserOnly(t *testing.T) {
	doc := userTestFamily("studio", "Studio", "theme:plugin:my%2Fpack/arctic/night", "#81A1C1")
	id, family, err := themepack.ParseUserFamily([]byte(doc))
	require.NoError(t, err)
	require.Equal(t, "studio", id)
	require.Equal(t, userTestThemeID, family.Variants[0].ID)
	require.Equal(t, "plugin:my%2Fpack/arctic/night", family.Variants[0].Paint.ThemeParent)
	_, err = theme.ParseFamily("user", []byte(doc))
	require.Error(t, err, "a plugin called user must not gain external parents")

	for _, parent := range []string{"theme:user:another/night", "theme:plugin:a/b", "theme:plugin:a%2fp/b/c", "theme:void"} {
		doc = userTestFamily("studio", "Studio", parent, "#81A1C1")
		_, _, err = themepack.ParseUserFamily([]byte(doc))
		require.Error(t, err, parent)
	}
}

func TestUserThemeCatalogKeepsPluginNamedUserSeparate(t *testing.T) {
	pm := newTestManager(t)
	service := userTestService(t, pm)
	source := userTestFamily("studio", "Installed Studio", "builtin:void", "#81A1C1")
	archive := writeTestTarball(t, []tarEntry{
		{name: "plugin.yaml", mode: 0o644, body: "id: user\nname: User\nversion: 1.0.0\ncapabilities: [themes]\nthemes:\n  families: [themes/studio.theme.json]\n"},
		{name: "themes/", dir: true, mode: 0o755},
		{name: "themes/studio.theme.json", mode: 0o644, body: source},
	})
	_, err := pm.InstallPluginFromPath(archive)
	require.NoError(t, err)
	personal := userTestFamily("studio", "My Studio", "theme:plugin:user/studio/night", "#6F91B6")
	record, err := service.SaveUserTheme(t.Context(), personal, "")
	require.NoError(t, err)
	snapshot := service.ListThemeFamilies(t.Context())
	require.Len(t, snapshot.Owners, 2)
	require.Empty(t, snapshot.Owners[0].OwnerKind)
	require.Contains(t, snapshot.Owners[0].VariantLifetimes, "plugin:user/studio/night")
	require.Equal(t, "user", snapshot.Owners[1].OwnerID)
	require.Equal(t, "user", snapshot.Owners[1].OwnerKind)
	require.Contains(t, snapshot.Owners[1].VariantLifetimes, userTestThemeID)
	require.NoError(t, service.DeleteUserTheme(t.Context(), "studio", record.Revision))
	require.Equal(t, snapshot.Owners[:1], service.ListThemeFamilies(t.Context()).Owners)
	installed, err := pm.pluginsRoot.ReadFile(filepath.Join("user", "themes", "studio.theme.json"))
	require.NoError(t, err)
	require.Equal(t, source, string(installed))
}

func TestUserThemeBootIncludesAndFencesInheritedPaint(t *testing.T) {
	pm := newTestManager(t)
	service := userTestService(t, pm)
	ctx := t.Context()
	parent := strings.Replace(themeFamily("#81A1C1"), `"scheme":"dark"`, `"scheme":"dark","material":"opaque-only","presets":{"shape":"round"}`, 1)
	_, err := pm.InstallPluginFromPath(themeArchive(t, "1.0.0", parent))
	require.NoError(t, err)
	personal := userTestFamily("studio", "Studio", "theme:"+themeID, "#6F91B6")
	_, err = service.SaveUserTheme(ctx, personal, "")
	require.NoError(t, err)
	selection := settings.ThemeSelection{ID: userTestThemeID}
	appearance := settings.AppearanceSnapshot{Preferences: settings.AppearancePreferences{Theme: selection.ID}}
	isSelected := func(candidate settings.ThemeSelection) bool { return candidate == selection }
	service.Cache = NewCompiledThemeStore(pm, isSelected)
	initial := service.Cache.Boot(appearance)
	require.Len(t, initial.Catalog.Owners, 2)
	require.Empty(t, initial.Paints)
	require.True(t, pm.ConfirmThemeAppearance(selection.ID, initial.Catalog.Revision, selection, true))
	pm.recordsMu.RLock()
	paint := pm.compiledThemeTicketLocked(selection.ID).paint()
	pm.recordsMu.RUnlock()
	require.Equal(t, "opaque-only", pm.ThemeAppearance(selection.ID).Material)
	require.Equal(t, "round", paint.Shape)
	require.Equal(t, "#6F91B6", paint.Colors["focus-ring"])
	require.NoError(t, service.SetCompiledCache(ctx, selection.ID, initial.Catalog.Revision, selection, paint.Colors))
	require.Equal(t, &paint, service.Cache.Boot(appearance).Paints["fixed"])

	restarted := restartCacheThemeManager(t, pm)
	service = userTestService(t, restarted)
	service.Cache = NewCompiledThemeStore(restarted, isSelected)
	afterRestart := service.Cache.Boot(appearance)
	require.Len(t, afterRestart.Catalog.Owners, 2)
	require.Equal(t, &paint, afterRestart.Paints["fixed"])

	// A parent file change must invalidate the receipt even before a watcher
	// or manager change publishes the new revision.
	parentFile := filepath.Join(themeOwner, themePath)
	require.NoError(t, restarted.pluginsRoot.WriteFile(parentFile, []byte(parent+"\n"), 0o644))
	require.Empty(t, service.Cache.Boot(appearance).Paints)
	require.NoError(t, restarted.pluginsRoot.WriteFile(parentFile, []byte(parent), 0o644))
	_, err = restarted.UninstallPlugin(themeOwner)
	require.NoError(t, err)
	fallback := service.Cache.Boot(appearance)
	require.Empty(t, fallback.Paints)
	require.Len(t, fallback.Catalog.Owners, 1)
	require.Contains(t, fallback.Catalog.Owners[0].VariantLifetimes, selection.ID)
	require.True(t, restarted.ConfirmThemeAppearance(selection.ID, fallback.Catalog.Revision, selection, false))
	require.ErrorIs(t, service.SetCompiledCache(ctx, selection.ID, fallback.Catalog.Revision, selection, paint.Colors), errStaleThemePaint)
}
