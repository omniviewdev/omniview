package plugin

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/pluginlog"
)

func TestThemeRefusalsUseCurrentOwnerLogAndBoundUntrustedFields(t *testing.T) {
	pm := newTestManager(t)
	directory := t.TempDir()
	logs, err := pluginlog.NewManager(directory, pluginlog.DefaultRotation())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, logs.Close()) })
	t.Cleanup(pm.Shutdown)
	pm.SetPluginLogManager(logs)
	logFiles := func() []string {
		files, globErr := filepath.Glob(filepath.Join(directory, "plugin.*.log"))
		require.NoError(t, globErr)
		return files
	}
	service := &ThemeService{Mgr: pm}
	_, err = pm.InstallPluginFromPath(themeArchive(t, "1.0.0", themeFamily("#81A1C1")))
	require.NoError(t, err)
	owner := service.ListThemeFamilies(t.Context()).Owners[0]

	payload := "\n[ERROR] forged line Authorization: Bearer never-echo-this\x1b[31m" + strings.Repeat("x", 16<<10)
	invalid := []ThemeVariantRefusal{
		{ID: themeID + payload, Issues: []ThemeVariantIssue{{Code: "contrast_failed"}}},
		{ID: themeID, Issues: []ThemeVariantIssue{{Code: payload, Detail: "fg/bg-island"}}},
	}
	for _, refusal := range invalid {
		service.ReportThemeRefusals(themeOwner, owner.Revision, []ThemeVariantRefusal{refusal})
	}
	require.Empty(t, logFiles(), "unknown variants and codes must not claim a report or write a log")

	issues := []ThemeVariantIssue{
		{Code: "contrast_failed", Detail: "fg/bg-island"},
		{Code: "contrast_failed", Detail: "private-token/bg-window"},
		{Code: "metadata_invalid", Detail: payload},
	}
	for range 1_000 {
		issues = append(issues, ThemeVariantIssue{Code: "color_invalid", Detail: "fg-editor"})
	}
	report := []ThemeVariantRefusal{{ID: themeID, Issues: issues}}
	service.ReportThemeRefusals("another-owner", owner.Revision, report)
	service.ReportThemeRefusals(themeOwner, "retired", report)
	require.Empty(t, logFiles(), "a renderer cannot redirect reports or use a stale revision")

	service.ReportThemeRefusals(themeOwner, owner.Revision, report)
	service.ReportThemeRefusals(themeOwner, owner.Revision, report)
	require.Equal(t, []string{filepath.Join(directory, "plugin."+themeOwner+".log")}, logFiles())
	entries := logs.GetLogs(themeOwner, 0)
	require.Len(t, entries, 1, "a report retried by multiple windows does not flood the log")
	entry := entries[0]
	require.Equal(t, "warn", entry.Level)
	require.Contains(t, entry.Message, themePath)
	require.Contains(t, entry.Message, themeID)
	require.Contains(t, entry.Message, "contrast_failed (fg/bg-island)")
	require.NotContains(t, entry.Message, "private-token")
	require.NotContains(t, entry.Message, "never-echo-this")
	require.NotContains(t, entry.Message, "forged line")
	require.LessOrEqual(t, strings.Count(entry.Message, "color_invalid"), 5)
	require.Less(t, len(entry.Message), 512)

	_, err = pm.InstallPluginFromPath(themeArchive(t, "2.0.0", themeFamily("#375DA1")))
	require.NoError(t, err)
	revision := service.ListThemeFamilies(t.Context()).Owners[0].Revision
	require.NotEqual(t, owner.Revision, revision)
	service.ReportThemeRefusals(themeOwner, owner.Revision, report)
	require.Len(t, logs.GetLogs(themeOwner, 0), 1, "the replaced owner's report stays stale")
	service.ReportThemeRefusals(themeOwner, revision, report)
	require.Len(t, logs.GetLogs(themeOwner, 0), 2, "the new edit can produce a fresh diagnostic")

	_, err = pm.UninstallPlugin(themeOwner)
	require.NoError(t, err)
	service.ReportThemeRefusals(themeOwner, revision, report)
	require.Len(t, logs.GetLogs(themeOwner, 0), 2, "a stopped owner cannot receive diagnostics")
}
