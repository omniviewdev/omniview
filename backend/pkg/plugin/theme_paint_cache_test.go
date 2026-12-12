package plugin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"maps"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/settings"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/themepack"
)

func TestCompiledThemeCacheCommittedRoundTrip(t *testing.T) {
	pm := newTestManager(t)
	selected := "void"
	store := cacheThemeService(pm, func() string { return selected })
	family := strings.Replace(themeFamily("#81A1C1"), `"scheme":"dark"`, `"scheme":"dark","presets":{"shape":"round"},"material":"opaque-only","syntaxStyle":{"syntax-keyword":"italic"}`, 1)
	_, err := pm.InstallPluginFromPath(themeArchive(t, "1.0.0", family))
	require.NoError(t, err)
	paint, revision := cacheThemeCandidate(t, pm)
	require.ErrorIs(t, store.SetCompiledCache(t.Context(), themeID, revision, paint.Colors), errStaleThemePaint)

	selected = themeID
	require.ErrorIs(t, store.SetCompiledCache(t.Context(), themeID, revision, paint.Colors), errStaleThemePaint, "current candidate was not confirmed")
	require.True(t, pm.ConfirmThemeAppearance(themeID, revision, settings.ThemeSelection{ID: themeID}, true))
	require.NoError(t, store.SetCompiledCache(t.Context(), themeID, revision, paint.Colors))
	actual, err := store.GetCompiledCache()
	require.NoError(t, err)
	require.NotNil(t, actual)
	require.Equal(t, "#81A1C1", actual.Colors["accent"])
	require.Equal(t, "#81A1C1", actual.Colors["focus-ring"])
	require.Equal(t, "round", actual.Shape)
	require.Equal(t, "opaque-only", actual.Material)
	require.Equal(t, "italic", actual.SyntaxStyle["syntax-keyword"])

	restarted := restartCacheThemeManager(t, pm)
	store = cacheThemeService(restarted, func() string { return selected })
	_, newRevision := cacheThemeCandidate(t, restarted)
	require.NotEqual(t, revision, newRevision)
	actual, err = store.GetCompiledCache()
	require.NoError(t, err)
	require.Equal(t, &paint, actual, "a matching admitted paint survives a host restart without a renderer confirmation")
	require.ErrorIs(t, store.DropCompiledCache(t.Context(), themeID, revision), errStaleThemePaint)

	selected = "void"
	assertCompiledThemeCacheMiss(t, store)
	require.ErrorIs(t, store.DropCompiledCache(t.Context(), themeID, newRevision), errStaleThemePaint)
	require.NoError(t, store.DropCompiledCache(t.Context(), "void", newRevision))
	selected = themeID
	assertCompiledThemeCacheMiss(t, store)
}

func TestCompiledThemeBootKeepsFixedAndSystemPaintSeparate(t *testing.T) {
	pm := newTestManager(t)
	const dayID = "plugin:arctic/arctic/day"
	request := settings.AppearanceRequest{Theme: dayID, ThemeDark: themeID, ThemeLight: dayID}
	fixed := settings.ThemeSelection{ID: dayID}
	dark := settings.ThemeSelection{ID: themeID, Scheme: "dark"}
	light := settings.ThemeSelection{ID: dayID, Scheme: "light"}
	high := settings.ThemeSelection{ID: themeID, Scheme: "dark", HighContrast: true}
	// Read the current request; a bound value receiver would capture the initial mode.
	store := NewCompiledThemeStore(pm, func(selection settings.ThemeSelection) bool {
		return settings.AppearanceRequest.MatchesThemeSelection(request, selection)
	})
	family := strings.Replace(themeFamily("#81A1C1"), `}]}`, `},{"id":"day","name":"Day","scheme":"light","extends":"builtin:light"}]}`, 1)
	_, err := pm.InstallPluginFromPath(themeArchive(t, "1.0.0", family))
	require.NoError(t, err)
	revision := pm.ListThemeFamilies().Revision
	save := func(selection settings.ThemeSelection) {
		t.Helper()
		pm.recordsMu.RLock()
		current, _ := pm.themeCandidatesLocked(selection.ID)
		pm.recordsMu.RUnlock()
		require.NotNil(t, current.variant)
		require.True(t, pm.ConfirmThemeAppearance(selection.ID, revision, selection, true))
		require.NoError(t, store.set(t.Context(), selection.ID, revision, selection, compileThemePaint(current.variant.Paint, nil).Colors))
	}

	save(fixed)
	request.ThemeMode = "system"
	save(dark)
	settingsSnapshot := settings.AppearanceSnapshot{Preferences: settings.AppearancePreferences{
		ThemeMode: "system", Theme: dayID, ThemeDark: themeID, ThemeLight: dayID,
	}}
	initial := store.Boot(settingsSnapshot)
	require.Equal(t, themeID, initial.Paints["dark"].ThemeID)
	require.NotContains(t, initial.Paints, "light", "a fixed light receipt is not a system light receipt")
	require.NotContains(t, initial.Paints, "dark-high", "normal system paint is not a high-contrast receipt")
	require.Len(t, initial.Catalog.Owners, 1)
	require.Len(t, initial.Catalog.Owners[0].Families, 1, "sibling slots share one bounded source document")
	save(light)
	save(high)
	system := store.Boot(settingsSnapshot)
	require.Equal(t, dayID, system.Paints["light"].ThemeID)
	require.Equal(t, themeID, system.Paints["dark"].ThemeID)
	require.Equal(t, themeID, system.Paints["dark-high"].ThemeID)
	require.NoError(t, store.drop(t.Context(), themeID, revision, dark))
	require.NotContains(t, store.Boot(settingsSnapshot).Paints, "dark")
	require.Contains(t, store.Boot(settingsSnapshot).Paints, "dark-high")

	request.ThemeMode = "fixed"
	settingsSnapshot.Preferences.ThemeMode = "fixed"
	require.Equal(t, dayID, store.Boot(settingsSnapshot).Paints["fixed"].ThemeID)
	_, err = pm.UninstallPlugin(themeOwner)
	require.NoError(t, err)
	retired := store.Boot(settingsSnapshot)
	require.Empty(t, retired.Paints)
	require.Empty(t, retired.Catalog.Owners)
	require.Equal(t, &ThemeLastSelected{ID: dayID, Scheme: "light"}, retired.Catalog.LastSelected)
}

func TestCompiledThemeCacheRejectsForgedPaint(t *testing.T) {
	pm := newTestManager(t)
	store := cacheThemeService(pm, func() string { return themeID })
	_, err := pm.InstallPluginFromPath(themeArchive(t, "1.0.0", themeFamily("#81A1C1")))
	require.NoError(t, err)
	paint, revision := cacheThemeCandidate(t, pm)
	require.True(t, pm.ConfirmThemeAppearance(themeID, revision, settings.ThemeSelection{ID: themeID}, true))

	badColors := maps.Clone(paint.Colors)
	badColors["accent"] = "#81A1C2"
	require.Error(t, store.SetCompiledCache(t.Context(), themeID, revision, badColors), "valid hex is not evidence of the selected paint")
	badColors["accent"] = "url(https://example.test/theme)"
	require.Error(t, store.SetCompiledCache(t.Context(), themeID, revision, badColors))
	delete(badColors, "accent")
	badColors["spacing-8"] = "#000000"
	require.Error(t, store.SetCompiledCache(t.Context(), themeID, revision, badColors))
	assertCompiledThemeCacheMiss(t, store)

	require.NoError(t, store.SetCompiledCache(t.Context(), themeID, revision, paint.Colors))
	original, err := pm.stateRoot.ReadFile(compiledThemeCacheFile)
	require.NoError(t, err)
	var altered compiledThemeRecord
	require.NoError(t, json.Unmarshal(original, &altered))
	altered.Paint.Colors["accent"] = "#81A1C2"
	payload, err := json.Marshal(altered)
	require.NoError(t, err)
	require.NoError(t, pm.stateRoot.WriteFile(compiledThemeCacheFile, payload, 0o600))
	assertCompiledThemeCacheMiss(t, store)

	writeCacheTestReceipt(t, pm, payload)
	assertCompiledThemeCacheMiss(t, store)

	original = append(original, bytes.Repeat([]byte{' '}, maxCompiledThemeCacheBytes)...)
	require.NoError(t, pm.stateRoot.WriteFile(compiledThemeCacheFile, original, 0o600))
	writeCacheTestReceipt(t, pm, original)
	assertCompiledThemeCacheMiss(t, store)
}

func writeCacheTestReceipt(t *testing.T, pm *pluginManager, payload []byte) {
	t.Helper()
	forgedReceipt, err := json.Marshal(compiledThemeReceipt{ThemeID: themeID, Digest: sha256.Sum256(payload)})
	require.NoError(t, err)
	require.NoError(t, pm.stateRoot.WriteFile(compiledThemeReceiptFile, forgedReceipt, 0o600))
}

func TestCompiledThemeCacheChecksCurrentSourceBeforePublication(t *testing.T) {
	pm := newTestManager(t)
	store := cacheThemeService(pm, func() string { return themeID })
	family := themeFamily("#81A1C1")
	_, err := pm.InstallPluginFromPath(themeArchive(t, "1.0.0", family))
	require.NoError(t, err)
	paint, revision := cacheThemeCandidate(t, pm)
	require.True(t, pm.ConfirmThemeAppearance(themeID, revision, settings.ThemeSelection{ID: themeID}, true))
	require.NoError(t, store.SetCompiledCache(t.Context(), themeID, revision, paint.Colors))

	// Even an edit that resolves to the same palette is not the admitted bytes.
	path := filepath.Join(themeOwner, themePath)
	require.NoError(t, pm.pluginsRoot.WriteFile(path, []byte(family+"\n"), 0o644))
	assertCompiledThemeCacheMiss(t, store)
	require.ErrorIs(t, store.SetCompiledCache(t.Context(), themeID, revision, paint.Colors), errStaleThemePaint)

	// An identical source in a new installation must acquire a new admission.
	_, err = pm.InstallPluginFromPath(themeArchive(t, "2.0.0", family))
	require.NoError(t, err)
	assertCompiledThemeCacheMiss(t, store)
	_, newRevision := cacheThemeCandidate(t, pm)
	require.NotEqual(t, revision, newRevision)
	require.ErrorIs(t, store.SetCompiledCache(t.Context(), themeID, revision, paint.Colors), errStaleThemePaint)
	require.True(t, pm.ConfirmThemeAppearance(themeID, newRevision, settings.ThemeSelection{ID: themeID}, true))
	require.NoError(t, store.SetCompiledCache(t.Context(), themeID, newRevision, paint.Colors))

	_, err = pm.SetPluginEnabled(themeOwner, false)
	require.NoError(t, err)
	assertCompiledThemeCacheMiss(t, store)
	_, err = pm.SetPluginEnabled(themeOwner, true)
	require.NoError(t, err)
	_, err = pm.LoadPlugin(themeOwner, nil)
	require.NoError(t, err)
	assertCompiledThemeCacheMiss(t, store)
	_, newRevision = cacheThemeCandidate(t, pm)
	require.True(t, pm.ConfirmThemeAppearance(themeID, newRevision, settings.ThemeSelection{ID: themeID}, true))
	require.NoError(t, store.SetCompiledCache(t.Context(), themeID, newRevision, paint.Colors))
	_, err = pm.UninstallPlugin(themeOwner)
	require.NoError(t, err)
	assertCompiledThemeCacheMiss(t, store)
}

func TestCompiledThemeCacheRejectsUndeclaredLinkedSource(t *testing.T) {
	pm := newTestManager(t)
	t.Cleanup(pm.Shutdown)
	store := cacheThemeService(pm, func() string { return themeID })
	source, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	manifest := "id: arctic\nname: Arctic\nversion: 1.0.0\ncapabilities: [themes]\nthemes:\n  families: [" + themePath + "]\n"
	writeBundleFile(t, pm.pluginsRoot.ResolvePath(themeOwner), pluginMetaFile, manifest)
	writeBundleFile(t, source, pluginMetaFile, manifest)
	writeBundleFile(t, source, themePath, themeFamily("#81A1C1"))
	_, err = pm.LoadPlugin(themeOwner, &LoadPluginOptions{DevMode: true, DevModePath: source})
	require.NoError(t, err)
	pm.recordsMu.Lock()
	pm.stopLinkedThemeWatchLocked(themeOwner)
	pm.recordsMu.Unlock()

	paint, revision := cacheThemeCandidate(t, pm)
	require.True(t, pm.ConfirmThemeAppearance(themeID, revision, settings.ThemeSelection{ID: themeID}, true))
	require.NoError(t, store.SetCompiledCache(t.Context(), themeID, revision, paint.Colors))
	actual, err := store.GetCompiledCache()
	require.NoError(t, err)
	require.Equal(t, &paint, actual)

	// The source still has the same file and the catalog did not reconcile
	// yet. Removing its manifest entry must make the paint unusable at once.
	const replacement = "themes/other.theme.json"
	writeBundleFile(t, source, replacement, strings.Replace(themeFamily("#81A1C1"), `"id":"arctic"`, `"id":"other"`, 1))
	writeBundleFile(t, source, pluginMetaFile, strings.Replace(manifest, themePath, replacement, 1))
	assertCompiledThemeCacheMiss(t, store)
	require.ErrorIs(t, store.SetCompiledCache(t.Context(), themeID, revision, paint.Colors), errStaleThemePaint)
}

func TestCompiledThemeCacheDiscardsCoalescedVariantRetirement(t *testing.T) {
	pm := newTestManager(t)
	store := cacheThemeService(pm, func() string { return themeID })
	family := themeFamily("#81A1C1")
	sibling := `{"id":"dusk","name":"Dusk","scheme":"dark","extends":"builtin:void"}`
	both := strings.Replace(family, `}]}`, `},`+sibling+`]}`, 1)
	onlySibling := family[:strings.Index(family, `[{"id":"night"`)+1] + sibling + `]}`
	_, err := pm.InstallPluginFromPath(themeArchive(t, "1.0.0", both))
	require.NoError(t, err)
	paint, revision := cacheThemeCandidate(t, pm)
	require.True(t, pm.ConfirmThemeAppearance(themeID, revision, settings.ThemeSelection{ID: themeID}, true))
	require.NoError(t, store.SetCompiledCache(t.Context(), themeID, revision, paint.Colors))
	ownerLifetime := pm.ListThemeFamilies().Owners[0].Lifetime
	priorJSON, err := pm.stateRoot.ReadFile(compiledThemeCacheFile)
	require.NoError(t, err)

	publishCacheTestSource(t, pm, onlySibling)
	publishCacheTestSource(t, pm, both)
	require.Equal(t, ownerLifetime, pm.ListThemeFamilies().Owners[0].Lifetime, "sibling keeps the owner active")
	require.ErrorIs(t, store.SetCompiledCache(t.Context(), themeID, revision, paint.Colors), errStaleThemePaint)
	// No window read the gap, and the installed folder and resulting bytes are
	// unchanged. A restart must not re-admit the retired paint.
	restarted := restartCacheThemeManager(t, pm)
	store = cacheThemeService(restarted, func() string { return themeID })
	assertCompiledThemeCacheMiss(t, store)
	require.NoError(t, restarted.stateRoot.WriteFile(compiledThemeCacheFile, priorJSON, 0o600))
	assertCompiledThemeCacheMiss(t, store)
}

func TestCompiledThemeCacheDelayedRetirementCannotEraseReadmission(t *testing.T) {
	pm := newTestManager(t)
	store := cacheThemeService(pm, func() string { return themeID })
	_, err := pm.InstallPluginFromPath(themeArchive(t, "1.0.0", themeFamily("#81A1C1")))
	require.NoError(t, err)
	paint, revision := cacheThemeCandidate(t, pm)
	selection := settings.ThemeSelection{ID: themeID}
	require.True(t, pm.ConfirmThemeAppearance(themeID, revision, selection, true))
	require.NoError(t, store.SetCompiledCache(t.Context(), themeID, revision, paint.Colors))

	// Hold a paint transaction at the profile boundary. Inventory and catalog
	// changes must complete while the writer is stalled.
	entered, proceed := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(proceed) })
	defer release()
	writer := NewCompiledThemeStore(pm, func(settings.ThemeSelection) bool {
		close(entered)
		<-proceed
		return true
	})
	dropped := make(chan error, 1)
	go func() { dropped <- writer.drop(t.Context(), themeID, revision, selection) }()
	<-entered

	retired := make(chan themeCatalogChange, 1)
	go func() {
		if _, lookupErr := pm.GetPlugin(themeOwner); lookupErr != nil {
			t.Errorf("read inventory during paint transaction: %v", lookupErr)
		}
		pm.recordsMu.Lock()
		families := pm.themeOwners[themeOwner].families
		change := pm.replaceThemeFamiliesLocked(themeOwner, nil)
		pm.replaceThemeFamiliesLocked(themeOwner, families)
		pm.recordsMu.Unlock()
		retired <- change
	}()
	var change themeCatalogChange
	select {
	case change = <-retired:
	case <-time.After(3 * time.Second):
		t.Fatal("stalled paint transaction blocked plugin inventory or variant retirement")
	}
	release()
	require.ErrorIs(t, <-dropped, errStaleThemePaint, "recheck the revision under the paint lock")
	assertCompiledThemeCacheMiss(t, store) // Same bytes, same directory, but the old lifetime retired.

	// An I/O error must not lose that retirement. The original receipt is
	// still on disk when the profile becomes accessible again.
	profile := pm.stateRoot
	unavailable := appstate.NewTestService(t)
	pm.stateRoot = unavailable.RootDir()
	require.NoError(t, unavailable.Close())
	pm.emitThemesChanged(themeOwner, change)
	pm.stateRoot = profile
	assertCompiledThemeCacheMiss(t, store)

	_, next := cacheThemeCandidate(t, pm)
	require.True(t, pm.ConfirmThemeAppearance(themeID, next, selection, true))
	require.NoError(t, store.SetCompiledCache(t.Context(), themeID, next, paint.Colors))
	pm.emitThemesChanged(themeOwner, change) // The late cleanup must not remove the newly admitted receipt.
	actual, err := store.GetCompiledCache()
	require.NoError(t, err)
	require.Equal(t, &paint, actual)
}

func TestCompiledThemeCacheReadFencesRetiredParent(t *testing.T) {
	pm := newTestManager(t)
	service := userTestService(t, pm)
	_, err := pm.InstallPluginFromPath(themeArchive(t, "1.0.0", themeFamily("#81A1C1")))
	require.NoError(t, err)
	_, err = service.SaveUserTheme(t.Context(), userTestFamily("studio", "Studio", "theme:"+themeID, "#6F91B6"), "")
	require.NoError(t, err)
	selection := settings.ThemeSelection{ID: userTestThemeID}
	store := NewCompiledThemeStore(pm, func(s settings.ThemeSelection) bool { return s == selection })
	revision := pm.ListThemeFamilies().Revision
	require.True(t, pm.ConfirmThemeAppearance(selection.ID, revision, selection, true))
	pm.recordsMu.RLock()
	ticket := pm.compiledThemeTicketLocked(selection.ID)
	pm.recordsMu.RUnlock()
	paint := ticket.paint()
	require.NoError(t, store.set(t.Context(), selection.ID, revision, selection, paint.Colors))

	// Retire and restore the same parsed parent between source validation and
	// delivery. Neither pointer equality nor identical bytes prove this lifetime.
	var checks int
	var change themeCatalogChange
	reader := NewCompiledThemeStore(pm, func(s settings.ThemeSelection) bool {
		checks++
		if checks == 2 {
			require.True(t, pm.recordsMu.TryLock(), "reading paint must not block catalog writes")
			families := pm.themeOwners[themeOwner].families
			change = pm.replaceThemeFamiliesLocked(themeOwner, nil)
			pm.replaceThemeFamiliesLocked(themeOwner, families)
			pm.recordsMu.Unlock()
		}
		return s == selection
	})
	result, err := reader.get(selection)
	require.NoError(t, err)
	require.Equal(t, themeRetired, change)
	require.Nil(t, result)
	pm.emitThemesChanged(themeOwner, change)

	next := pm.ListThemeFamilies().Revision
	require.ErrorIs(t, store.set(t.Context(), selection.ID, next, selection, paint.Colors), errStaleThemePaint)
	require.True(t, pm.ConfirmThemeAppearance(selection.ID, next, selection, true))
	require.NoError(t, store.set(t.Context(), selection.ID, next, selection, paint.Colors))
}

type fixedThemeCache struct {
	*ThemeService
	selected func() string
}

func cacheThemeService(pm *pluginManager, selected func() string) fixedThemeCache {
	cache := NewCompiledThemeStore(pm, func(selection settings.ThemeSelection) bool {
		return selection.Scheme == "" && selection.ID == selected()
	})
	return fixedThemeCache{ThemeService: &ThemeService{Mgr: pm, Cache: cache}, selected: selected}
}

func (s fixedThemeCache) GetCompiledCache() (*CompiledThemeCache, error) {
	return s.ThemeService.GetCompiledCache(settings.ThemeSelection{ID: s.selected()})
}

func (s fixedThemeCache) SetCompiledCache(ctx context.Context, id, revision string, colors map[string]string) error {
	return s.ThemeService.SetCompiledCache(ctx, id, revision, settings.ThemeSelection{ID: id}, colors)
}

func (s fixedThemeCache) DropCompiledCache(ctx context.Context, id, revision string) error {
	return s.ThemeService.DropCompiledCache(ctx, id, revision, settings.ThemeSelection{ID: id})
}

func cacheThemeCandidate(t *testing.T, pm *pluginManager) (CompiledThemeCache, string) {
	t.Helper()
	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	current, _ := pm.themeCandidatesLocked(themeID)
	require.NotNil(t, current.variant)
	return compileThemePaint(current.variant.Paint, nil), pm.themeCatalogRevision
}

func assertCompiledThemeCacheMiss(t *testing.T, store fixedThemeCache) {
	t.Helper()
	actual, err := store.GetCompiledCache()
	require.NoError(t, err)
	require.Nil(t, actual)
}

func restartCacheThemeManager(t *testing.T, pm *pluginManager) *pluginManager {
	t.Helper()
	pm.Shutdown()
	restarted := newTestManager(t)
	restarted.stateRoot, restarted.pluginsRoot, restarted.pidTracker = pm.stateRoot, pm.pluginsRoot, pm.pidTracker
	require.NoError(t, restarted.Initialize(t.Context()))
	return restarted
}

func publishCacheTestSource(t *testing.T, pm *pluginManager, family string) {
	t.Helper()
	require.NoError(t, pm.pluginsRoot.WriteFile(filepath.Join(themeOwner, themePath), []byte(family), 0o644))
	root, err := pm.openPluginBundleRoot(themeOwner, "", false)
	require.NoError(t, err)
	defer root.Close()
	pack, err := themepack.LoadRoot(root, pm.records[themeOwner].Metadata)
	require.NoError(t, err)
	pm.recordsMu.Lock()
	changed := pm.replaceThemeFamiliesLocked(themeOwner, pack.Documents)
	pm.recordsMu.Unlock()
	require.NotEqual(t, themeUnchanged, changed)
	pm.emitThemesChanged(themeOwner, changed)
}
