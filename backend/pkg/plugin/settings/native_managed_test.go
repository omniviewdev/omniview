package settings

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	settingsservice "github.com/omniviewdev/omniview/backend/pkg/settings"
	settingsstore "github.com/omniviewdev/omniview/internal/settings/store"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

const (
	pickerKey       = "picker_fixture_key"
	pickerPolicyKey = "picker_fixture_policy"
	pickerDefault   = "private-fixture-default"
	pickerSelected  = "private-fixture-selection"
)

func auditSelectionFixture(scope string) *AuditSelection {
	return &AuditSelection{
		SourceID: "private-fixture-source", ConnectorID: "private-fixture-connector",
		Authority: "private-fixture-authority", ResourceType: "fixtures", Scope: scope,
	}
}

func nativeSettingsPage(t *testing.T, ctrl *controller) (pkgsettings.Provider, *settingsservice.Binding) {
	t.Helper()
	declared := fluxSettings(false)
	declared[pickerKey] = pkgsettings.Setting{
		ID: pickerKey, Label: "private-fixture-label", Default: pickerDefault, Type: pkgsettings.Text,
		ConnectionOverridable: true, NativeManaged: true,
		Validator: func(value any) pkgsettings.ValidationResult {
			return pkgsettings.ValidationResult{Valid: value != "invalid", Message: "private-fixture-feedback"}
		},
	}
	declared[pickerPolicyKey] = pkgsettings.Setting{
		ID: pickerPolicyKey, Type: pkgsettings.Toggle, Default: false, NativeManaged: true,
	}
	provider, client := startFlux(t, declared)
	startPlugin(t, ctrl, "flux", client)
	service, err := settingsservice.Initialize(settingsservice.Options{Store: ctrl.store})
	require.NoError(t, err)
	service.AttachPlugins(ctrl)
	return provider, &settingsservice.Binding{Service: service}
}

func assertNoNativeSettings(t *testing.T, value any) {
	t.Helper()
	encoded, err := json.Marshal(value)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "picker_fixture_")
	assert.NotContains(t, string(encoded), "private-fixture-")
	assert.NotContains(t, string(encoded), `"revision"`)
}

func TestNativeManagedSettingsAreAbsentFromPublicReadsAndMutationResponses(t *testing.T) {
	ctrl, _ := newController(t)
	provider, binding := nativeSettingsPage(t, ctrl)
	view, err := ctrl.ChangeOverrides(t.Context(), "flux", OverrideChange{
		Connection: "a", Patch: map[string]any{pickerKey: pickerSelected}, NativeOnly: true,
		Selection: auditSelectionFixture("private-fixture-active-scope"),
	})
	require.NoError(t, err)
	require.Contains(t, view.Settings, settingsservice.ConnectionSetting{
		ID: pickerKey, Label: "private-fixture-label", Type: pkgsettings.Text, Inherited: pickerDefault, Value: pickerSelected,
	})
	assert.Equal(t, "private-fixture-active-scope", view.Selection.Scope)
	assert.NotEmpty(t, view.Selection.Revision)

	read := binding.GetConnectionSettings("flux", "a")
	require.Empty(t, read.Refusal)
	assertNoNativeSettings(t, read)
	scope := settingsservice.Scope{Kind: "plugin", PluginID: "flux"}
	snapshot, err := binding.GetSnapshot(scope)
	require.NoError(t, err)
	assert.Equal(t, "base", snapshot.Categories["plugin"].Settings["image"].Value)
	assertNoNativeSettings(t, snapshot)

	for _, result := range []settingsservice.ConnectionResult{
		binding.CommitConnectionSettings(t.Context(), "flux", "a", map[string]any{"image": "not-applied", pickerKey: "invalid"}, nil, false),
		binding.CommitConnectionSettings(t.Context(), "flux", "a", map[string]any{pickerKey: nil}, nil, false),
		binding.CommitConnectionSettings(t.Context(), "flux", "a", map[string]any{"image": "not-applied"}, []string{pickerKey}, false),
	} {
		assert.Equal(t, "unsupported", result.Refusal)
		assertNoNativeSettings(t, result)
	}
	assert.Equal(t, tbl{"a": {pickerKey: pickerSelected}}, stored(t, ctrl, "flux"))

	validation, err := binding.Validate(scope, pickerKey, "invalid")
	require.Error(t, err)
	assertNoNativeSettings(t, validation)
	refused, err := binding.Commit(scope, map[string]any{pickerKey: "forged", "image": "not-applied"})
	var commitErr *settingsservice.CommitError
	require.ErrorAs(t, err, &commitErr)
	assert.True(t, commitErr.Validation)
	assertNoNativeSettings(t, refused)
	saved, err := ctrl.store.LoadPluginSettings("flux")
	require.NoError(t, err)
	assert.Equal(t, pickerDefault, saved[pickerKey])
	assert.Equal(t, "base", saved["image"])

	committed, err := binding.Commit(scope, map[string]any{"image": "new-inherited"})
	require.NoError(t, err)
	require.True(t, committed.Applied)
	assert.Equal(t, "new-inherited", committed.Snapshot.Categories["plugin"].Settings["image"].Value)
	assertNoNativeSettings(t, committed)
	written := binding.CommitConnectionSettings(t.Context(), "flux", "a", map[string]any{"image": "new-override"}, nil, false)
	require.Empty(t, written.Refusal)
	assert.Contains(t, written.Settings, settingsservice.ConnectionSetting{
		ID: "image", Label: "Image", Type: pkgsettings.Text, Inherited: "new-inherited", Value: "new-override",
	})
	assertNoNativeSettings(t, written)
	unset := binding.CommitConnectionSettings(t.Context(), "flux", "a", nil, []string{"image"}, false)
	require.Empty(t, unset.Refusal)
	assertNoNativeSettings(t, unset)
	assert.Equal(t, tbl{"a": {pickerKey: pickerSelected}}, stored(t, ctrl, "flux"))
	selected, err := pkgsettings.ForConnection(provider, "a").GetString(pickerKey)
	require.NoError(t, err)
	assert.Equal(t, pickerSelected, selected)
}

func TestNativeManagedBulkClearsPreserveNativeValues(t *testing.T) {
	ctrl, _ := newController(t)
	provider, binding := nativeSettingsPage(t, ctrl)
	for _, conn := range []string{"a", "b"} {
		_, err := ctrl.ChangeOverrides(t.Context(), "flux", OverrideChange{
			Connection: conn, Patch: map[string]any{pickerKey: pickerSelected}, NativeOnly: true,
			Selection: auditSelectionFixture("private-fixture-scope"),
		})
		require.NoError(t, err)
		require.Empty(t, binding.CommitConnectionSettings(t.Context(), "flux", conn, map[string]any{"image": "overridden"}, nil, false).Refusal)
	}

	cleared := binding.CommitConnectionSettings(t.Context(), "flux", "a", map[string]any{pickerKey: "forged"}, []string{pickerKey}, true)
	require.Empty(t, cleared.Refusal)
	assertNoNativeSettings(t, cleared)
	assert.Equal(t, tbl{"a": {pickerKey: pickerSelected}, "b": {pickerKey: pickerSelected, "image": "overridden"}}, stored(t, ctrl, "flux"))
	assert.Contains(t, cleared.Settings, settingsservice.ConnectionSetting{ID: "image", Label: "Image", Type: pkgsettings.Text, Inherited: "base"})

	reset := binding.ResetConnectionSettings(t.Context(), "flux")
	require.Empty(t, reset.Refusal)
	assertNoNativeSettings(t, reset)
	want := tbl{"a": {pickerKey: pickerSelected}, "b": {pickerKey: pickerSelected}}
	assert.Equal(t, want, stored(t, ctrl, "flux"))
	for _, conn := range []string{"a", "b"} {
		selected, err := pkgsettings.ForConnection(provider, conn).GetString(pickerKey)
		require.NoError(t, err)
		assert.Equal(t, pickerSelected, selected)
		image, _ := holds(t, provider, conn)
		assert.Equal(t, "base", image)
		selection, err := ctrl.AuditSelection("flux", conn)
		require.NoError(t, err)
		assert.Equal(t, "private-fixture-scope", selection.Scope)
		assert.NotEmpty(t, selection.Revision)
	}

	require.Empty(t, binding.CommitConnectionSettings(t.Context(), "flux", "a", map[string]any{"image": "overridden"}, nil, false).Refusal)
	require.NoError(t, ctrl.OnPluginStop("flux", config.PluginMeta{ID: "flux"}))
	require.Empty(t, binding.ResetConnectionSettings(t.Context(), "flux").Refusal)
	assert.Equal(t, want, stored(t, ctrl, "flux"))

	cold, _ := recordingController(t, ctrl.store)
	binding.Service.AttachPlugins(cold)
	assert.Equal(t, "notRunning", binding.ResetConnectionSettings(t.Context(), "flux").Refusal)
	assert.Equal(t, want, stored(t, cold, "flux"))
}

func TestPublicResetCannotDiscardUnreadableNativeManagedOverrides(t *testing.T) {
	ctrl, _ := unreadable(t)
	_, binding := nativeSettingsPage(t, ctrl)
	result := binding.ResetConnectionSettings(t.Context(), "flux")
	require.Equal(t, "corrupt", result.Refusal)
	_, err := ctrl.store.LoadOverrides("flux")
	require.ErrorIs(t, err, settingsstore.ErrOverridesCorrupt)
	require.NoError(t, ctrl.ResetOverrides(t.Context(), "flux"))
	require.Empty(t, stored(t, ctrl, "flux"))
}

func TestNativeOnlyOverridesCannotEditOtherSettingsOrClearTheWholeConnection(t *testing.T) {
	ctrl, _ := newController(t)
	nativeSettingsPage(t, ctrl)
	baseline := map[string]any{"image": "ordinary", pickerKey: pickerSelected}
	mustChange(t, ctrl, "flux", "a", baseline)
	for _, change := range []OverrideChange{
		{Patch: map[string]any{"image": "tampered", pickerKey: "replacement"}},
		{Patch: map[string]any{"undeclared": nil}},
		{Patch: map[string]any{pickerPolicyKey: nil}},
		{Clear: true},
	} {
		change.Connection, change.NativeOnly = "a", true
		_, err := ctrl.ChangeOverrides(t.Context(), "flux", change)
		require.ErrorIs(t, err, settingsstore.ErrNotOverridable)
		assert.Equal(t, tbl{"a": baseline}, stored(t, ctrl, "flux"))
	}
	_, err := ctrl.ChangeOverrides(t.Context(), "flux", OverrideChange{
		Connection: "a", Patch: map[string]any{pickerKey: nil}, NativeOnly: true,
	})
	require.NoError(t, err)
	assert.Equal(t, tbl{"a": {"image": "ordinary"}}, stored(t, ctrl, "flux"))
}

func TestNativeAuditSelectionRejectsStaleConnectAndDisconnect(t *testing.T) {
	ctrl, _ := newController(t)
	provider, _ := nativeSettingsPage(t, ctrl)
	mustChange(t, ctrl, "flux", "a", map[string]any{pickerKey: "private-fixture-legacy"})
	selected, err := ctrl.AuditSelection("flux", "a")
	require.NoError(t, err)
	require.Empty(t, selected.SourceID, "a legacy override is not a native approval")

	change := OverrideChange{
		Connection: "a", Patch: map[string]any{pickerKey: pickerSelected}, NativeOnly: true,
		Selection: auditSelectionFixture("preview-one"), ExpectedSelectionRevision: selected.Revision,
	}
	_, err = ctrl.ChangeOverrides(t.Context(), "flux", change)
	require.NoError(t, err)
	first, err := ctrl.AuditSelection("flux", "a")
	require.NoError(t, err)
	require.NotEmpty(t, first.Revision)
	assert.Equal(t, "preview-one", first.Scope)

	next := change
	next.ExpectedSelectionRevision = first.Revision
	next.Selection = auditSelectionFixture("preview-two")
	next.Patch = map[string]any{pickerKey: "private-fixture-replacement"}
	_, err = ctrl.ChangeOverrides(t.Context(), "flux", next)
	require.NoError(t, err)
	second, err := ctrl.AuditSelection("flux", "a")
	require.NoError(t, err)
	assert.NotEqual(t, first.Revision, second.Revision)
	assert.Equal(t, "preview-two", second.Scope)

	disconnect := next
	disconnect.Selection = nil
	disconnect.Patch = map[string]any{pickerKey: nil}
	_, err = ctrl.ChangeOverrides(t.Context(), "flux", disconnect)
	require.ErrorIs(t, err, ErrAuditSelectionChanged, "same source does not make a stale disconnect current")
	got, err := pkgsettings.ForConnection(provider, "a").GetString(pickerKey)
	require.NoError(t, err)
	assert.Equal(t, "private-fixture-replacement", got)

	disconnect.ExpectedSelectionRevision = second.Revision
	_, err = ctrl.ChangeOverrides(t.Context(), "flux", disconnect)
	require.NoError(t, err)
	off, err := ctrl.AuditSelection("flux", "a")
	require.NoError(t, err)
	assert.Empty(t, off.SourceID)
	assert.NotEmpty(t, off.Revision)
	_, err = ctrl.ChangeOverrides(t.Context(), "flux", change)
	require.ErrorIs(t, err, ErrAuditSelectionChanged, "a disconnect cannot revive a stale first approval")
	assert.Empty(t, stored(t, ctrl, "flux"))
}

func TestNativeAuditSelectionCASProtectsAgainstInterleavedPersistence(t *testing.T) {
	ctrl, _ := newController(t)
	const pluginID, connection = "fixture", "a"
	var competingSelection func()
	plugin := newTablePlugin(func(ctx context.Context, sent tbl, persist pkgsettings.OverridesPersistFunc) (pkgsettings.CommitResult, error) {
		if competingSelection != nil {
			competingSelection()
		}
		return accepts(ctx, sent, persist)
	})
	plugin.settings[pickerKey] = pkgsettings.Setting{ID: pickerKey, ConnectionOverridable: true, NativeManaged: true}
	install(ctrl, pluginID, plugin)

	change := OverrideChange{Connection: connection, NativeOnly: true, Patch: map[string]any{pickerKey: "first"}, Selection: auditSelectionFixture("first")}
	_, err := ctrl.ChangeOverrides(t.Context(), pluginID, change)
	require.NoError(t, err)
	selected, err := ctrl.AuditSelection(pluginID, connection)
	require.NoError(t, err)
	peer := tbl{connection: {pickerKey: "peer"}}
	competingSelection = func() {
		_, persistErr := ctrl.store.ReplaceOverridesWithAuditSelection(pluginID, peer, connection, selected.Revision, auditSelectionFixture("peer"))
		require.NoError(t, persistErr)
	}

	change.ExpectedSelectionRevision = selected.Revision
	change.Patch = map[string]any{pickerKey: "stale"}
	_, err = ctrl.ChangeOverrides(t.Context(), pluginID, change)
	require.ErrorIs(t, err, ErrAuditSelectionChanged)
	assert.Equal(t, peer, stored(t, ctrl, pluginID))
	selected, err = ctrl.AuditSelection(pluginID, connection)
	require.NoError(t, err)
	assert.Equal(t, "peer", selected.Scope)
}
