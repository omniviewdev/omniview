//go:build !production || ui_next

package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/theme/cli"
)

func TestThemeLintFindsContrastErrorAndAcceptsThemePack(t *testing.T) {
	requireThemeNode(t)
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
	t.Setenv("PATH", t.TempDir())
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

func TestThemeScaffoldPacksIdenticalArchives(t *testing.T) {
	requireThemeNode(t)
	t.Chdir(t.TempDir())
	runAuthorTheme(t, "new", "cove", "--from", "void")
	manifestPath := filepath.Join("cove", "plugin.yaml")
	manifest, err := os.ReadFile(manifestPath)
	require.NoError(t, err)
	manifest = append(manifest, []byte("accent: {colors: {primary: '#3871E1'}}\n")...)
	require.NoError(t, os.WriteFile(manifestPath, manifest, 0o600))
	runAuthorTheme(t, "lint", "cove")
	runAuthorTheme(t, "pack", "cove", "--out", "first.tar.gz")
	runAuthorTheme(t, "pack", "cove", "--out", "second.tar.gz")
	first, err := os.ReadFile("first.tar.gz")
	require.NoError(t, err)
	second, err := os.ReadFile("second.tar.gz")
	require.NoError(t, err)
	require.Equal(t, first, second)

	content, err := gzip.NewReader(bytes.NewReader(first))
	require.NoError(t, err)
	defer content.Close()
	archive := tar.NewReader(content)
	files := make(map[string][]byte)
	for {
		header, nextErr := archive.Next()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		require.NoError(t, nextErr)
		data, readErr := io.ReadAll(archive)
		require.NoError(t, readErr)
		files[header.Name] = data
	}
	require.Equal(t, manifest, files["plugin.yaml"])
	family, err := os.ReadFile(filepath.Join("cove", "themes", "cove.theme.json"))
	require.NoError(t, err)
	require.Equal(t, family, files["themes/cove.theme.json"])
}

func TestThemeDTCGCommandsPreserveColors(t *testing.T) {
	requireThemeNode(t)
	dir := t.TempDir()
	tokens := filepath.Join(dir, "void.tokens.json")
	family := filepath.Join(dir, "void.theme.json")
	want := runAuthorTheme(t, "export", "void")
	require.NoError(t, os.WriteFile(tokens, []byte(want), 0o600))
	t.Run("self-contained import needs no Node", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		runAuthorTheme(t, "import", tokens, "--out", family)
	})
	got := runAuthorTheme(t, "export", family)
	var before, after struct {
		Color json.RawMessage `json:"color"`
	}
	require.NoError(t, json.Unmarshal([]byte(want), &before))
	require.NoError(t, json.Unmarshal([]byte(got), &after))
	require.Contains(t, string(before.Color), `"hover-row"`)
	require.JSONEq(t, string(before.Color), string(after.Color))
}

func runAuthorTheme(t *testing.T, args ...string) string {
	t.Helper()
	var out, diagnostics bytes.Buffer
	require.Zero(t, run(append([]string{"theme"}, args...), &out, &diagnostics), "%s\n%s", out.String(), diagnostics.String())
	return out.String()
}

func requireThemeNode(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("theme compilation requires Node.js")
	}
}
