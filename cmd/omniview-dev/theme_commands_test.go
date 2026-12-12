//go:build !production || ui_next

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/themeauthor/cli"
)

func TestThemeLintFindsContrastErrorAndAcceptsThemePack(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("theme lint requires Node.js")
	}
	bad := filepath.Join(t.TempDir(), "bad.theme.json")
	require.NoError(t, os.WriteFile(bad, []byte(`{
		"schema":"omniview.theme/v1","contract":3,"id":"bad","name":"Bad",
		"variants":[{"id":"night","name":"Night","scheme":"dark","extends":"builtin:void","colors":{"fg":"#202020","bg-island":"#202020"}}]
	}`), 0o600))
	var out, diagnostics bytes.Buffer
	require.Equal(t, 1, run([]string{"theme", "lint", bad, "--json"}, &out, &diagnostics), "%s", diagnostics.String())
	var report cli.LintReport
	require.NoError(t, json.Unmarshal(out.Bytes(), &report))
	require.True(t, slices.ContainsFunc(report.Findings, func(finding cli.LintFinding) bool {
		return finding.File == bad && finding.Variant == "night" && finding.Role == "fg" &&
			finding.Severity == "error" && finding.Rule == "body-text:fg/bg-island@bg-window"
	}), "%+v", report.Findings)
	out.Reset()
	diagnostics.Reset()
	valid := filepath.Join("..", "..", "ui-next", "plugins", "fixture", "status-pack")
	require.Zero(t, run([]string{"theme", "lint", valid}, &out, &diagnostics), "%s\n%s", out.String(), diagnostics.String())
	require.Contains(t, out.String(), "Theme lint passed.")
}

func TestThemeLintRejectsUnknownThemeMemberBeforeCompilation(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "bad.theme.json")
	require.NoError(t, os.WriteFile(bad, []byte(`{
		"schema":"omniview.theme/v1","contract":3,"id":"bad","name":"Bad",
		"variants":[{"id":"night","name":"Night","scheme":"dark","extends":"builtin:void","css":"not a token"}]
	}`), 0o600))
	var out, diagnostics bytes.Buffer
	require.Equal(t, 1, run([]string{"theme", "lint", bad}, &out, &diagnostics), "%s", diagnostics.String())
	require.Contains(t, out.String(), "css")
	require.Contains(t, out.String(), "error [schema]")
}
