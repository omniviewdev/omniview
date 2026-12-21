package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/settings"
	"github.com/omniviewdev/omniview/internal/themepack"
	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

const (
	themeOwner = "arctic"
	themeID    = "plugin:arctic/arctic/night"
	themePath  = "themes/arctic.theme.json"
)

func admitFixedTheme(pm *pluginManager, id, revision string) bool {
	return pm.ConfirmThemeAppearance(id, revision, settings.ThemeSelection{ID: id}, true)
}

func themeFamily(color string) string {
	return fmt.Sprintf(`{"schema":"omniview.theme/v1","contract":3,"id":"arctic","name":"Arctic","variants":[{"id":"night","name":"Night","scheme":"dark","extends":"builtin:void","colors":{"accent":%q}}]}`, color)
}

func themeArchive(t *testing.T, version, family string, extra ...tarEntry) string {
	t.Helper()
	entries := []tarEntry{
		{name: "./", dir: true, mode: 0755},
		{name: "./plugin.yaml", mode: 0644, body: "id: arctic\nname: Arctic\nversion: " + version + "\ncapabilities: [themes]\nthemes:\n  families: [" + themePath + "]\n"},
		{name: "./themes/", dir: true, mode: 0755},
		{name: "./" + themePath, mode: 0644, body: family},
		{name: "README.md", mode: 0644, body: "Arctic palette."},
	}
	return writeTestTarball(t, append(entries, extra...))
}

func TestThemeListBindingPhases(t *testing.T) {
	pm := newTestManager(t)
	service := &ThemeService{Mgr: pm, Cache: NewCompiledThemeStore(pm, nil)}
	_, err := pm.InstallPluginFromPath(themeArchive(t, "1.0.0", themeFamily("#81A1C1")))
	require.NoError(t, err)
	want := service.ListThemeFamilies(t.Context())
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	t.Cleanup(func() { _ = tp.Shutdown(t.Context()) })
	ctx, parent := tp.Tracer("test").Start(t.Context(), telemetrykeys.SpanBindingHandle)
	got := service.ListThemeFamilies(ctx)
	parent.End()
	require.Equal(t, want, got)
	names := []string{
		telemetrykeys.SpanBindingThemeRecordsWait, telemetrykeys.SpanBindingThemeCatalogLocked,
		telemetrykeys.SpanBindingThemeClone, telemetrykeys.SpanBindingThemeReceiptRead,
	}
	spans := rec.Ended()
	require.Len(t, spans, len(names)+1)
	handle := spans[len(names)]
	last := handle.StartTime()
	for i, name := range names {
		phase := spans[i]
		require.Equal(t, name, phase.Name())
		require.True(t, phase.Parent().Equal(handle.SpanContext()))
		require.Empty(t, phase.Attributes())
		require.False(t, phase.StartTime().Before(last))
		require.False(t, phase.EndTime().Before(phase.StartTime()))
		last = phase.EndTime()
	}
	require.False(t, handle.EndTime().Before(last))
}

func TestThemeArchiveCatalogLifecycle(t *testing.T) {
	pm := newTestManager(t)
	service := &ThemeService{Mgr: pm}
	old := themeFamily("#81A1C1")
	fresh := themeFamily("#375DA1")
	var notified []ThemeFamiliesSnapshot
	pm.emitter = extensionEventFunc(func(event string, data ...any) {
		if event == EventThemesChanged {
			require.Equal(t, []any{themeOwner}, data)
			notified = append(notified, service.ListThemeFamilies(t.Context()))
		}
	})

	_, err := pm.InstallPluginFromPath(themeArchive(t, "1.0.0", old))
	require.NoError(t, err)
	info, err := pm.GetPlugin(themeOwner)
	require.NoError(t, err)
	require.Equal(t, string(lifecycle.PhaseRunning), info.Phase)
	started := service.ListThemeFamilies(t.Context())
	require.Equal(t, old, onlyThemeDocument(t, started))
	started.Owners[0].Families[0][0] = '['
	require.Equal(t, old, onlyThemeDocument(t, service.ListThemeFamilies(t.Context())), "snapshot callers cannot change the published family")

	_, err = pm.InstallPluginFromPath(themeArchive(t, "2.0.0", fresh))
	require.NoError(t, err)
	updated := service.ListThemeFamilies(t.Context())
	require.Equal(t, fresh, onlyThemeDocument(t, updated))
	require.Len(t, notified, 2, "same-ID update replaces the published family once, without a gap")
	require.Equal(t, old, onlyThemeDocument(t, notified[0]))
	require.Equal(t, updated, notified[1])
	require.Equal(t, started.Owners[0].Lifetime, updated.Owners[0].Lifetime)
	require.Equal(t, started.Owners[0].VariantLifetimes, updated.Owners[0].VariantLifetimes)

	require.True(t, admitFixedTheme(pm, themeID, updated.Revision))
	_, err = pm.InstallPluginFromPath(themeArchive(t, "3.0.0", fresh))
	require.NoError(t, err)
	require.Len(t, notified, 3, "an identical-byte archive still changes the installation")
	reinstalled := notified[2]
	require.NotEqual(t, updated.Revision, reinstalled.Revision)
	require.Equal(t, updated.Owners[0].VariantLifetimes, reinstalled.Owners[0].VariantLifetimes)
	require.False(t, admitFixedTheme(pm, themeID, updated.Revision))
	require.True(t, admitFixedTheme(pm, themeID, reinstalled.Revision))

	pm.Shutdown()
	require.Empty(t, service.ListThemeFamilies(t.Context()).Owners)
	require.Len(t, notified, 4)
	require.Empty(t, notified[3].Owners)

	restarted := newTestManager(t)
	restarted.stateRoot, restarted.pluginsRoot, restarted.pidTracker = pm.stateRoot, pm.pluginsRoot, pm.pidTracker
	service.Mgr = restarted
	require.NoError(t, restarted.Initialize(t.Context()))
	require.Equal(t, fresh, onlyThemeDocument(t, service.ListThemeFamilies(t.Context())), "restart loads the persisted archive version")

	restarted.emitter = extensionEventFunc(func(event string, _ ...any) {
		if event == EventUnloaded {
			require.Empty(t, service.ListThemeFamilies(t.Context()).Owners, "disabled families must be retired before announcing unload")
		}
	})
	_, err = restarted.SetPluginEnabled(themeOwner, false)
	require.NoError(t, err)
	require.Empty(t, service.ListThemeFamilies(t.Context()).Owners)
	_, err = restarted.InstallPluginFromPath(themeArchive(t, "4.0.0", fresh))
	require.NoError(t, err)
	info, err = restarted.GetPlugin(themeOwner)
	require.NoError(t, err)
	require.False(t, info.Enabled, "replacement must preserve the enablement choice")
	require.Empty(t, service.ListThemeFamilies(t.Context()).Owners)
	family := filepath.Join(themeOwner, themePath)
	require.NoError(t, restarted.pluginsRoot.Remove(family))
	persisted := restarted.records[themeOwner].ToStateRecord()
	info, err = restarted.LoadPlugin(themeOwner, &LoadPluginOptions{ExistingState: &persisted})
	require.NoError(t, err, "loading disabled inventory does not require reading its theme files")
	require.Equal(t, string(lifecycle.PhaseInstalled), info.Phase)
	require.NoError(t, restarted.pluginsRoot.WriteFile(family, []byte(themeFamily("#375DA1")), 0644))
	_, err = restarted.SetPluginEnabled(themeOwner, true)
	require.NoError(t, err)
	_, err = restarted.LoadPlugin(themeOwner, nil)
	require.NoError(t, err)
	require.Equal(t, fresh, onlyThemeDocument(t, service.ListThemeFamilies(t.Context())))
	_, err = restarted.UninstallPlugin(themeOwner)
	require.NoError(t, err)
	require.Empty(t, service.ListThemeFamilies(t.Context()).Owners)
}

func onlyThemeDocument(t *testing.T, snapshot ThemeFamiliesSnapshot) string {
	t.Helper()
	require.Len(t, snapshot.Owners, 1)
	require.Len(t, snapshot.Owners[0].Families, 1)
	return string(snapshot.Owners[0].Families[0])
}

func policyFamily(variants ...string) string {
	return `{"schema":"omniview.theme/v1","contract":3,"id":"arctic","name":"Arctic","variants":[` + strings.Join(variants, ",") + `]}`
}

func admitThemeDocument(t *testing.T, owner, document string) []themepack.Family {
	t.Helper()
	meta := config.PluginMeta{ID: owner, Capabilities: []string{"themes"}, Themes: &config.ThemesSpec{Families: []string{themePath}}}
	pack, err := themepack.Validate(meta, func(string) ([]byte, error) {
		return []byte(document), nil
	})
	require.NoError(t, err)
	return pack.Documents
}

func TestThemeAppearanceUsesResolvedMetadata(t *testing.T) {
	pm := newTestManager(t)
	const encodedID = "plugin:polar%2Fice/arctic/night"
	original := admitThemeDocument(t, themeOwner, policyFamily(
		`{"id":"night","name":"Night","scheme":"dark","extends":"variant:default","contrast":"high"}`,
		`{"id":"day","name":"Day","scheme":"light","extends":"builtin:high-contrast-light","contrast":"normal","material":"opaque-only"}`,
		`{"id":"default","name":"Default","scheme":"dark","extends":"builtin:high-contrast-dark","contrast":"normal","material":"any"}`,
	))
	encoded := admitThemeDocument(t, "polar/ice", policyFamily(
		`{"id":"night","name":"Night","scheme":"dark","extends":"variant:parent","contrast":"normal"}`,
		`{"id":"parent","name":"Parent","scheme":"dark","extends":"builtin:void","contrast":"high","material":"opaque-only"}`,
	))
	pm.recordsMu.Lock()
	pm.replaceThemeFamiliesLocked(themeOwner, original)
	pm.replaceThemeFamiliesLocked("polar/ice", encoded)
	pm.recordsMu.Unlock()
	snapshot := pm.ListThemeFamilies()
	require.Len(t, snapshot.Owners, 2)
	require.Equal(t, "polar/ice", snapshot.Owners[1].OwnerID)
	require.NotEmpty(t, snapshot.Owners[1].VariantLifetimes[encodedID])
	require.True(t, admitFixedTheme(pm, themeID, snapshot.Revision))
	require.True(t, admitFixedTheme(pm, "plugin:arctic/arctic/day", snapshot.Revision))
	require.True(t, admitFixedTheme(pm, "plugin:arctic/arctic/default", snapshot.Revision))
	require.True(t, admitFixedTheme(pm, encodedID, snapshot.Revision))
	for _, tt := range []struct {
		id, contrast, material string
	}{
		{themeID, "high", "any"},
		{"plugin:arctic/arctic/day", "normal", "opaque-only"},
		{"plugin:arctic/arctic/default", "normal", "any"},
		{encodedID, "normal", "opaque-only"},
		{"plugin:arctic/arctic/missing", "", ""},
		{"high-contrast-dark", "high", ""},
		{"high-contrast-light", "high", ""},
		{"void", "", ""},
	} {
		t.Run(tt.id, func(t *testing.T) {
			require.Equal(t, ThemeMaterialPolicy{Contrast: tt.contrast, Material: tt.material}, pm.ThemeAppearance(tt.id))
		})
	}
	pm.recordsMu.Lock()
	pm.replaceThemeFamiliesLocked(themeOwner, nil)
	pm.recordsMu.Unlock()
	require.Equal(t, ThemeMaterialPolicy{}, pm.ThemeAppearance(themeID), "retiring a theme must release its native policy")
}

func TestThemeAppearancePublishesPolicyOnlyArchiveReplacement(t *testing.T) {
	pm := newTestManager(t)
	var published []ThemeFamiliesSnapshot
	pm.emitter = extensionEventFunc(func(event string, data ...any) {
		if event == EventThemesChanged {
			require.Equal(t, []any{themeOwner}, data)
			published = append(published, pm.ListThemeFamilies())
		}
	})

	policies := []ThemeMaterialPolicy{
		{Contrast: "normal", Material: "opaque-only"},
		{Contrast: "normal", Material: "any"},
		{Contrast: "normal", Material: "opaque-only"},
		{Contrast: "high", Material: "opaque-only"},
	}
	prior := ThemeMaterialPolicy{Pending: true}
	for i, policy := range policies {
		metadata := fmt.Sprintf(`"contrast":%q,"material":%q,"scheme":"dark"`, policy.Contrast, policy.Material)
		family := strings.Replace(themeFamily("#81A1C1"), `"scheme":"dark"`, metadata, 1)
		_, err := pm.InstallPluginFromPath(themeArchive(t, fmt.Sprintf("%d.0.0", i+1), family))
		require.NoError(t, err)
		require.Len(t, published, i+1, "material-only and contrast-only replacements publish new candidates")
		snapshot := published[i]
		require.Equal(t, prior, pm.ThemeAppearance(themeID), "unconfirmed candidates cannot change effective native policy")
		owner := snapshot.Owners[0]
		require.NotEmpty(t, owner.Lifetime)
		if i > 0 {
			require.Equal(t, published[0].Owners[0].Lifetime, owner.Lifetime)
			require.Equal(t, published[0].Owners[0].VariantLifetimes, owner.VariantLifetimes)
			require.Equal(t, []AcceptedThemeFamily{{Family: published[i-1].Owners[0].Families[0], Variants: []string{"night"}}},
				owner.LastAccepted, "a new window can recover the original last admitted family")
			require.False(t, admitFixedTheme(pm, themeID, published[i-1].Revision), "stale page confirmation must not admit this candidate")
		} else {
			require.Empty(t, owner.LastAccepted, "a rejected first candidate must not seed a fallback palette")
		}
		require.True(t, admitFixedTheme(pm, themeID, snapshot.Revision))
		require.Equal(t, policy, pm.ThemeAppearance(themeID))
		prior = policy
	}
}

func TestThemeAppearanceConfirmationFollowsCommittedFamilyAndScheme(t *testing.T) {
	pm := newTestManager(t)
	const highID = "plugin:arctic/arctic/night-high"
	const dayID = "plugin:arctic/arctic/day"
	const alternativeID = "plugin:arctic/arctic/alternate"
	const night = `{"id":"night","name":"Night","scheme":"dark","extends":"builtin:void"}`
	const high = `{"id":"night-high","name":"Night High","scheme":"dark","contrast":"high","extends":"builtin:void"}`
	const day = `{"id":"day","name":"Day","scheme":"light","extends":"builtin:light"}`
	const alternative = `{"id":"alternate","name":"Alternate","scheme":"dark","extends":"builtin:void"}`
	families := admitThemeDocument(t, themeOwner, policyFamily(night, high, day, alternative))
	pm.recordsMu.Lock()
	pm.replaceThemeFamiliesLocked(themeOwner, families)
	pm.recordsMu.Unlock()
	revision := pm.ListThemeFamilies().Revision
	selection := settings.ThemeSelection{ID: themeID, Scheme: "dark"}

	require.True(t, pm.ConfirmThemeAppearance(themeID, revision, selection, true))
	require.False(t, pm.ConfirmThemeAppearance(highID, revision, selection, true), "normal contrast does not admit a different high sibling")
	require.False(t, pm.ConfirmThemeAppearance(alternativeID, revision, selection, true), "an unrelated highlight cannot replace exact paint")
	require.False(t, pm.ConfirmThemeAppearance(dayID, revision, selection, true), "wrong-scheme sibling cannot confirm this slot")
	require.False(t, pm.ConfirmThemeAppearance("void", revision, selection, false), "an admitted slot must not be supplanted by its default")
	selection.HighContrast = true
	require.True(t, pm.ConfirmThemeAppearance(highID, revision, selection, true))
	require.Equal(t, "high", pm.ThemeAppearance(highID).Contrast)

	updated := strings.ReplaceAll(strings.ReplaceAll(night, `"scheme":"dark"`, `"scheme":"light"`), `"builtin:void"`, `"builtin:light"`)
	families = admitThemeDocument(t, themeOwner, policyFamily(updated, alternative))
	pm.recordsMu.Lock()
	pm.replaceThemeFamiliesLocked(themeOwner, families)
	pm.recordsMu.Unlock()
	revision = pm.ListThemeFamilies().Revision
	selection.HighContrast = false
	require.False(t, pm.ConfirmThemeAppearance(themeID, revision, selection, true), "the exact ID no longer matches the OS scheme")
	require.True(t, pm.ConfirmThemeAppearance(alternativeID, revision, selection, true), "previously accepted paint cannot fence out a live sibling after the exact scheme changes")
}

func TestThemeAppearanceDropsAcceptedPaintAcrossLifetimes(t *testing.T) {
	pm := newTestManager(t)
	const siblingID = "plugin:arctic/arctic/twilight"
	const night = `{"id":"night","name":"Night","scheme":"dark","extends":"builtin:void","material":"opaque-only"}`
	const sibling = `{"id":"twilight","name":"Twilight","scheme":"dark","extends":"builtin:void","material":"any"}`
	both := admitThemeDocument(t, themeOwner, policyFamily(night, sibling))
	onlySibling := admitThemeDocument(t, themeOwner, policyFamily(sibling))
	pm.recordsMu.Lock()
	pm.replaceThemeFamiliesLocked(themeOwner, both)
	pm.recordsMu.Unlock()
	first := pm.ListThemeFamilies()
	require.True(t, admitFixedTheme(pm, themeID, first.Revision))

	pm.recordsMu.Lock()
	pm.replaceThemeFamiliesLocked(themeOwner, onlySibling)
	pm.recordsMu.Unlock()
	removed := pm.ListThemeFamilies()
	require.Equal(t, first.Owners[0].Lifetime, removed.Owners[0].Lifetime)
	require.False(t, admitFixedTheme(pm, themeID, removed.Revision), "a removed variant must not confirm a sibling")
	require.Equal(t, ThemeMaterialPolicy{}, pm.ThemeAppearance(themeID))

	pm.recordsMu.Lock()
	pm.replaceThemeFamiliesLocked(themeOwner, both)
	pm.recordsMu.Unlock()
	readded := pm.ListThemeFamilies()
	require.Equal(t, first.Owners[0].Lifetime, readded.Owners[0].Lifetime)
	require.Equal(t, first.Owners[0].VariantLifetimes[siblingID], readded.Owners[0].VariantLifetimes[siblingID])
	require.NotEqual(t, first.Owners[0].VariantLifetimes[themeID], readded.Owners[0].VariantLifetimes[themeID])
	require.Empty(t, readded.Owners[0].LastAccepted)
	require.False(t, admitFixedTheme(pm, themeID, first.Revision))
	require.True(t, admitFixedTheme(pm, themeID, readded.Revision))

	pm.recordsMu.Lock()
	pm.replaceThemeFamiliesLocked(themeOwner, nil)
	pm.replaceThemeFamiliesLocked(themeOwner, both)
	pm.recordsMu.Unlock()
	reinstalled := pm.ListThemeFamilies()
	require.NotEqual(t, readded.Owners[0].Lifetime, reinstalled.Owners[0].Lifetime, "a remove/re-add rotates the lifetime even if no read saw the gap")
	require.Empty(t, reinstalled.Owners[0].LastAccepted)
	require.Equal(t, ThemeMaterialPolicy{Pending: true}, pm.ThemeAppearance(themeID))
	require.False(t, admitFixedTheme(pm, themeID, readded.Revision))
}

func TestThemeAppearanceConfirmsVariantsIndependently(t *testing.T) {
	pm := newTestManager(t)
	const siblingID = "plugin:arctic/arctic/twilight"
	opaque := policyFamily(
		`{"id":"night","name":"Night","scheme":"dark","extends":"builtin:void","contrast":"normal","material":"opaque-only"}`,
		`{"id":"twilight","name":"Twilight","scheme":"dark","extends":"builtin:void","contrast":"normal","material":"opaque-only"}`,
	)
	replace := func(document string) {
		families := admitThemeDocument(t, themeOwner, document)
		pm.recordsMu.Lock()
		pm.replaceThemeFamiliesLocked(themeOwner, families)
		pm.recordsMu.Unlock()
	}
	replace(opaque)
	first := pm.ListThemeFamilies()
	require.True(t, admitFixedTheme(pm, siblingID, first.Revision))

	replace(strings.ReplaceAll(opaque, "opaque-only", "any"))
	current := pm.ListThemeFamilies()
	require.True(t, admitFixedTheme(pm, themeID, current.Revision))
	require.Equal(t, ThemeMaterialPolicy{Contrast: "normal", Material: "any"}, pm.ThemeAppearance(themeID))
	require.Equal(t, ThemeMaterialPolicy{Contrast: "normal", Material: "opaque-only"}, pm.ThemeAppearance(siblingID))
	require.Equal(t, []AcceptedThemeFamily{{Family: json.RawMessage(opaque), Variants: []string{"twilight"}}}, current.Owners[0].LastAccepted)
}

func TestThemeFamilyArchivePublishesOriginalDocuments(t *testing.T) {
	fixture := "../../../ui-next/plugins/fixture/fjord-theme"
	const path = "themes/fjord.theme.json"
	yaml, err := os.ReadFile(filepath.Join(fixture, pluginMetaFile))
	require.NoError(t, err)
	family, err := os.ReadFile(filepath.Join(fixture, path))
	require.NoError(t, err)
	archive := func(meta, body string) string {
		return writeTestTarball(t, []tarEntry{
			{name: pluginMetaFile, mode: 0644, body: meta},
			{name: path, mode: 0644, body: body},
		})
	}
	pm := newTestManager(t)
	_, err = pm.InstallPluginFromPath(archive(string(yaml), string(family)))
	require.NoError(t, err)
	service := &ThemeService{Mgr: pm}
	snapshot := service.ListThemeFamilies(t.Context())
	require.Equal(t, string(family), onlyThemeDocument(t, snapshot))
	require.Equal(t, "fjord", snapshot.Owners[0].OwnerID)
	wire, err := json.Marshal(snapshot)
	require.NoError(t, err)
	var decoded struct {
		Owners []struct {
			Families []struct {
				Variants []struct {
					Extends string            `json:"extends"`
					Colors  map[string]string `json:"colors"`
				} `json:"variants"`
			} `json:"families"`
		} `json:"owners"`
	}
	require.NoError(t, json.Unmarshal(wire, &decoded))
	require.Equal(t, "variant:night", decoded.Owners[0].Families[0].Variants[0].Extends)
	require.Equal(t, "{palette.dusk}", decoded.Owners[0].Families[0].Variants[0].Colors["ansi-red"])
	for _, invalid := range []struct{ source, member string }{
		{strings.Replace(string(family), "builtin:void", "variant:dusk", 1), "cycle"},
		{strings.Replace(string(family), `"contract": 3`, `"surprise": true, "contract": 3`, 1), "surprise"},
	} {
		_, err = pm.InstallPluginFromPath(archive(strings.Replace(string(yaml), "1.2.0", "1.3.0", 1), invalid.source))
		require.ErrorContains(t, err, path)
		require.ErrorContains(t, err, invalid.member)
		require.Equal(t, snapshot, service.ListThemeFamilies(t.Context()), "rejection must preserve the running family and revision")
	}
	info, err := pm.GetPlugin("fjord")
	require.NoError(t, err)
	require.Equal(t, "1.2.0", info.Metadata.Version)
}

func TestThemeArchiveRejectedUpdateKeepsOriginalPalette(t *testing.T) {
	pm := newTestManager(t)
	_, err := pm.InstallPluginFromPath(themeArchive(t, "1.0.0", themeFamily("#81A1C1")))
	require.NoError(t, err)
	old := pm.ListThemeFamilies()
	identity, err := pm.pluginsRoot.DirectoryIdentity(themeOwner)
	require.NoError(t, err)
	var running int
	pm.emitter = extensionEventFunc(func(event string, data ...any) {
		require.NotEqual(t, EventThemesChanged, event, "the rejected variant never reaches the window")
		require.Equal(t, old, pm.ListThemeFamilies(), "the previously selected ID keeps its family during rejection")
		if event == EventStateChange {
			payload, ok := data[0].(StateChangePayload)
			require.True(t, ok)
			if payload.To == lifecycle.PhaseRunning {
				running++
			}
		}
	})

	_, err = pm.InstallPluginFromPath(themeArchive(t, "2.0.0", themeFamily("var(--ov-link)")))
	require.ErrorContains(t, err, "Plugin archive preflight rejected")
	require.Equal(t, 0, running, "bad colors must be rejected without restarting either runtime")

	// Now let a valid candidate reach Running, but prevent its durable commit.
	require.NoError(t, pm.stateRoot.MkdirAll(stateFileName+".tmp", 0700))
	_, err = pm.InstallPluginFromPath(themeArchive(t, "2.1.0", themeFamily("#375DA1")))
	require.ErrorContains(t, err, "Failed to persist plugin state")
	require.Equal(t, 2, running, "the candidate started, then rollback restored the original runtime")
	info, err := pm.GetPlugin(themeOwner)
	require.NoError(t, err)
	require.Equal(t, "1.0.0", info.Metadata.Version)
	require.Equal(t, string(lifecycle.PhaseRunning), info.Phase)
	require.Equal(t, old, pm.ListThemeFamilies())
	actual, err := pm.pluginsRoot.DirectoryIdentity(themeOwner)
	require.NoError(t, err)
	require.Equal(t, identity, actual)
}

func TestThemeArchiveRollbackRestoresCatalogAfterHostRestart(t *testing.T) {
	pm := newTestManager(t)
	installSignedExtension(t, pm, themeOwner, themeArchive(t, "1.0.0", themeFamily("#81A1C1")))
	old := onlyThemeDocument(t, pm.ListThemeFamilies())
	previous := pm.records[themeOwner].ToStateRecord()
	require.NotEmpty(t, previous.ArchiveProvenance.VerifiedSHA256)
	require.NoError(t, pm.beginArchivePersistence(themeOwner))
	stage, err := pm.pluginsRoot.MkdirTemp(".archive-arctic-")
	require.NoError(t, err)
	candidate := filepath.Join(stage, "candidate")
	require.NoError(t, pm.pluginsRoot.MkdirAll(candidate, 0700))
	candidateRoot := pm.pluginsRoot.ResolvePath(candidate)
	require.NoError(t, unpackPluginArchive(themeArchive(t, "2.0.0", themeFamily("#375DA1")), candidateRoot, "", nil))
	meta, err := parseMetadataFromPluginPath(candidateRoot)
	require.NoError(t, err)
	recovery, err := pm.prepareArchiveRecovery(themeOwner, stage, &previous, *meta)
	require.NoError(t, err)
	require.NoError(t, pm.unloadArchivePlugin(recovery))
	require.NoError(t, pm.pluginsRoot.RenameDirectoryNoReplace(themeOwner, filepath.Join(stage, "previous")))
	require.NoError(t, pm.pluginsRoot.RenameDirectoryNoReplace(candidate, themeOwner))

	restarted := newTestManager(t)
	restarted.stateRoot, restarted.pluginsRoot, restarted.pidTracker = pm.stateRoot, pm.pluginsRoot, pm.pidTracker
	require.NoError(t, restarted.Initialize(t.Context()))
	require.Empty(t, restarted.ListThemeFamilies().Owners, "an unresolved marker authorizes neither snapshot")
	pending, err := restarted.readArchiveRecovery(themeOwner)
	require.NoError(t, err)
	require.NotNil(t, pending)
	require.NoError(t, restarted.beginArchivePersistence(themeOwner))
	var published []string
	restarted.emitter = extensionEventFunc(func(event string, data ...any) {
		if event == EventThemesChanged {
			require.Equal(t, []any{themeOwner}, data)
			published = append(published, onlyThemeDocument(t, restarted.ListThemeFamilies()))
		}
	})
	interrupted := errors.New("interrupted replacement")
	err = restarted.rollbackArchive(t.Context(), pending, nil, false, true, true, interrupted)
	require.ErrorIs(t, err, interrupted)
	require.Equal(t, old, onlyThemeDocument(t, restarted.ListThemeFamilies()))
	require.Equal(t, []string{old}, published)
	require.Equal(t, previous.ArchiveProvenance, listedPlugin(t, restarted, themeOwner).ArchiveProvenance)
	states, err := restarted.readPluginStateJSON()
	require.NoError(t, err)
	require.Len(t, states, 1)
	require.Equal(t, previous.ArchiveProvenance, states[0].ArchiveProvenance)
}

func TestThemeArchiveRejectsDataOnlyCapabilitiesThatRequireOtherPayloads(t *testing.T) {
	for _, test := range []struct{ name, extra, message string }{
		{"visuals", "capabilities: [themes, visuals]\n", "visuals capability requires a visuals.packs"},
		{"connections", "capabilities: [themes]\nrequires:\n  connections:\n    - plugin: owner\n      operations: [get]\n      resource_types: [items]\n", "data-only themes cannot declare requires.connections"},
	} {
		t.Run(test.name, func(t *testing.T) {
			pm := newTestManager(t)
			meta := "id: arctic\nversion: 1.0.0\nthemes:\n  families: [" + themePath + "]\n" + test.extra
			archive := writeTestTarball(t, []tarEntry{
				{name: pluginMetaFile, mode: 0644, body: meta},
				{name: themePath, mode: 0644, body: themeFamily("#81A1C1")},
			})
			_, err := pm.InstallPluginFromPath(archive)
			require.ErrorContains(t, err, test.message)
			require.Empty(t, pm.ListThemeFamilies().Owners)
		})
	}
}

func TestThemeArchiveRejectsUndeclaredOrExecutableEntries(t *testing.T) {
	for name, entry := range map[string]tarEntry{
		"binary":            {name: "bin/other", mode: 0644, body: "code"},
		"frontend":          {name: "assets/entry.js", mode: 0644, body: "code"},
		"undeclared family": {name: "themes/other.theme.json", mode: 0644, body: themeFamily("#000000")},
		"duplicate alias":   {name: themePath, mode: 0644, body: themeFamily("#000000")},
		"executable docs":   {name: "LICENSE", mode: 0755, body: "code"},
		"script document":   {name: "LICENSE", mode: 0644, body: "#!example\n"},
		"link":              {name: "LICENSE", mode: 0644, link: "README.md"},
		"oversized docs":    {name: "LICENSE", mode: 0644, body: strings.Repeat("a", (256<<10)+1)},
	} {
		t.Run(name, func(t *testing.T) {
			pm := newTestManager(t)
			_, err := pm.InstallPluginFromPath(themeArchive(t, "1.0.0", themeFamily("#81A1C1"), entry))
			require.ErrorContains(t, err, "Plugin archive preflight rejected")
			require.NoDirExists(t, pm.pluginsRoot.ResolvePath(themeOwner))
		})
	}
}

func TestThemeArchiveMixedPluginKeepsItsDeclaredUI(t *testing.T) {
	pm := newTestManager(t)
	archive := writeTestTarball(t, []tarEntry{
		{name: "plugin.yaml", mode: 0644, body: "id: arctic\nversion: 1.0.0\ncapabilities: [ui, themes]\nthemes:\n  families: [" + themePath + "]\n"},
		{name: themePath, mode: 0644, body: themeFamily("#81A1C1")},
		{name: "assets/entry.js", mode: 0644, body: "export default {}"},
	})
	_, err := pm.InstallPluginFromPath(archive)
	require.NoError(t, err)
	require.Equal(t, themeFamily("#81A1C1"), onlyThemeDocument(t, pm.ListThemeFamilies()))
	require.FileExists(t, pm.pluginsRoot.ResolvePath("arctic/assets/entry.js"))
}

func TestThemeCatalogRetiresFailedMixedBackend(t *testing.T) {
	pm := newTestManager(t)
	const id = "arctic"
	location := pm.pluginsRoot.ResolvePath(id)
	installPluginFixture(t, pm, id, []string{"resource", "themes"}, true)
	writeBundleFile(t, location, pluginMetaFile, "id: arctic\nversion: 1.0.0\ncapabilities: [resource, themes]\nthemes:\n  families: ["+themePath+"]\n")
	writeBundleFile(t, location, themePath, themeFamily("#81A1C1"))
	backend := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{})
	pm.backendFactory = func(config.PluginMeta, string) (plugintypes.PluginBackend, error) { return backend, nil }
	_, err := pm.LoadPlugin(id, nil)
	require.NoError(t, err)
	snapshot := pm.ListThemeFamilies()
	require.Equal(t, themeFamily("#81A1C1"), onlyThemeDocument(t, snapshot))
	other := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{})
	pm.markFatalSourceTransport(id, other, func(commit func()) bool { commit(); return true })
	require.Equal(t, snapshot, pm.ListThemeFamilies(), "stale transport failure must not retire the live family")

	pm.markFatalSourceTransport(id, backend, func(commit func()) bool { commit(); return true })
	require.Empty(t, pm.ListThemeFamilies().Owners)
}
