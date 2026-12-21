package devworkspace

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNativeCanonicalLockDoesNotInstallOrRunScripts(t *testing.T) {
	if os.Getenv("A15_PINNED_PNPM_PROBE") != "1" {
		t.Skip("parent-only real pinned pnpm probe")
	}
	w := graphFixture(t, graphFixtureOptions{Stage: graphFixturePlanned}).workspace
	scratch := t.TempDir()
	stage := filepath.Join(scratch, "stage")
	writeGraphFixture(t, filepath.Join(stage, "package.json"), `{"name":"isolated","private":true,"packageManager":"pnpm@12.14.0","scripts":{"preinstall":"exit 33"}}`)
	writeGraphFixture(t, filepath.Join(stage, "pnpm-workspace.yaml"), "packages: []\n")
	t.Setenv("PNPM_CONFIG_WORKSPACE_DIR", w.Root)
	t.Setenv("npm_config_workspace_dir", w.Root)
	t.Setenv("NODE_OPTIONS", "--invalid-if-inherited")
	require.NoError(t, runLockPNPM(t.Context(), w, scratch, stage))
	require.FileExists(t, filepath.Join(stage, "pnpm-lock.yaml"))
	require.NoDirExists(t, filepath.Join(stage, "node_modules"))
	require.NoFileExists(t, filepath.Join(w.Root, "pnpm-lock.yaml"))
	require.NoDirExists(t, filepath.Join(w.Root, "node_modules"))
}

func TestCanonicalLockApprovalBindsSourcesAndOnlyPublishesLock(t *testing.T) {
	t.Parallel()
	w := graphFixture(t, graphFixtureOptions{Stage: graphFixturePlanned}).workspace
	const original = "lockfileVersion: '9.0'\nimporters:\n  .: {}\npackages: {}\nsnapshots: {}\n"
	const proposed = original + "# resolved\n"
	root := filepath.Join(w.Root, "ui")
	lock := filepath.Join(root, "pnpm-lock.yaml")
	protected := filepath.Join(root, "node_modules", "unchanged")
	writeGraphFixture(t, lock, original)
	writeGraphFixture(t, protected, "owned")
	plan, err := makeLinkPlan(w)
	require.NoError(t, err)
	ctx := context.Background()
	run := func(_ context.Context, _ Workspace, scratch, stage string) error {
		require.False(t, inside(w.Root, scratch))
		require.NoDirExists(t, filepath.Join(stage, "node_modules"))
		require.FileExists(t, filepath.Join(stage, "packages/base-ui/package.json"))
		require.FileExists(t, filepath.Join(stage, "pnpm-workspace.yaml"))
		data, e := os.ReadFile(filepath.Join(stage, "pnpm-lock.yaml"))
		require.NoError(t, e)
		require.Equal(t, original, string(data))
		return os.WriteFile(filepath.Join(stage, "pnpm-lock.yaml"), []byte(proposed), 0600)
	}
	preview, err := canonicalLock(ctx, w, *plan.Composition, "ui", "", run)
	require.NoError(t, err)
	require.NotEmpty(t, preview.Approval)
	read := func(path string) string {
		data, e := os.ReadFile(path)
		require.NoError(t, e)
		return string(data)
	}
	require.Equal(t, original, read(lock))
	manifest := filepath.Join(root, "packages/base-ui/package.json")
	before := read(manifest)
	writeGraphFixture(t, manifest, before+"\n")
	changed, err := makeLinkPlan(w)
	require.NoError(t, err)
	_, err = canonicalLock(ctx, w, *changed.Composition, "ui", preview.Approval, run)
	require.ErrorContains(t, err, "differ from the approval")
	require.Equal(t, original, read(lock))
	writeGraphFixture(t, manifest, before)
	_, err = canonicalLock(ctx, w, *plan.Composition, "ui", preview.Approval, func(_ context.Context, _ Workspace, _, stage string) error {
		return os.WriteFile(filepath.Join(stage, "package.json"), []byte(`{}`), 0600)
	})
	require.ErrorContains(t, err, "staged input")
	_, err = canonicalLock(ctx, w, *plan.Composition, "ui", preview.Approval, func(_ context.Context, _ Workspace, _, stage string) error {
		return os.WriteFile(filepath.Join(stage, "pnpm-lock.yaml"), []byte("lockfileVersion: '9.0'\nimporters: {'../escape': {}}\n"), 0600)
	})
	require.ErrorContains(t, err, "escapes")
	require.Equal(t, original, read(lock))
	applied, err := canonicalLock(ctx, w, *plan.Composition, "ui", preview.Approval, run)
	require.NoError(t, err)
	require.True(t, applied.Applied)
	require.Equal(t, proposed, read(lock))
	require.Equal(t, before, read(manifest))
	require.Equal(t, "owned", read(protected))
}
