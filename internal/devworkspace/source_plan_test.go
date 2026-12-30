package devworkspace

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

func TestSourcePlanUsesLinkedHEADAndBindsAssessedCommit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	main := fixtureRepo(t, root, "main", "")
	linked := filepath.Join(root, "other")
	base := fixtureGit(t, main, "rev-parse", "HEAD")
	fixtureGit(t, main, "worktree", "add", "-b", "other", linked, "main")
	tip := upstreamCommit(t, linked, "next", "new")
	reg, err := Init(ctx, InitOptions{Root: root, Sources: []SourceSpec{{ID: "omniview", Path: linked}}})
	require.NoError(t, err)
	require.Equal(t, "other", reg.Repositories[0].DefaultRef)
	fixtureGit(t, linked, "checkout", "--detach")
	m, err := Open(root, Options{Home: t.TempDir()})
	require.NoError(t, err)
	opts := CreateOptions{Slug: "linked", Refs: map[string]string{"omniview": "HEAD~1"}}
	plan, err := m.plan(ctx, reg, opts)
	require.NoError(t, err)
	require.Equal(t, base, plan.Repositories[0].BaseCommit)
	opts.Refs["omniview"] = "HEAD"
	plan, err = m.plan(ctx, reg, opts)
	require.NoError(t, err)
	require.Equal(t, tip, plan.Repositories[0].BaseCommit)
	fixtureGit(t, linked, "checkout", "--detach", base)
	opts.assessed, opts.workspaceID = &plan, plan.WorkspaceID
	opts.assessedSources = map[string]Source{"omniview": reg.Repositories[0]}
	bound, err := m.plan(ctx, reg, opts)
	require.NoError(t, err)
	require.Equal(t, tip, bound.Repositories[0].BaseCommit)
	fixtureGit(t, main, "worktree", "remove", linked)
	_, err = m.plan(ctx, reg, opts)
	require.ErrorContains(t, err, "source identity")
}

func TestSourcePlanBareAndMissingTagDiagnostics(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	main := fixtureRepo(t, root, "main", "")
	bare := filepath.Join(root, "bare.git")
	fixtureGit(t, root, "clone", "--bare", main, bare)
	reg, err := Init(ctx, InitOptions{Root: root, Sources: []SourceSpec{{ID: "omniview", Path: bare, DefaultRef: "HEAD"}}})
	require.NoError(t, err)
	m := &Manager{}
	manifest, err := m.plan(ctx, reg, CreateOptions{Slug: "bare"})
	require.NoError(t, err)
	require.Equal(t, fixtureGit(t, main, "rev-parse", "HEAD"), manifest.Repositories[0].BaseCommit)
	_, err = m.plan(ctx, reg, CreateOptions{Slug: "tag", Refs: map[string]string{"omniview": "refs/tags/absent"}})
	var failure *devcontract.Error
	require.ErrorAs(t, err, &failure)
	require.Equal(t, "refs/tags/absent", failure.Details["ref"])
	require.Equal(t, reg.Repositories[0].CommonDir, failure.Details["source"])
	require.ErrorContains(t, err, "verified remote")
}

func TestSourcePlanDeniedSiblingDoesNotBlockPathsOrHostCreate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, root := fixtureManager(t, "plugin-sdk")
	source := filepath.Join(root, "plugin-sdk")
	require.NoError(t, os.Chmod(source, 0))
	t.Cleanup(func() { require.NoError(t, os.Chmod(source, 0700)) })
	if _, err := os.Stat(filepath.Join(source, ".git")); !os.IsPermission(err) {
		t.Skip("filesystem permits traversal despite mode 000")
	}
	opened, err := Open(root, m.options)
	require.NoError(t, err)
	w, err := opened.Create(ctx, CreateOptions{Slug: "host-only"})
	require.NoError(t, err)
	paths, err := opened.Paths(ctx, w.Manifest.WorkspaceID)
	require.NoError(t, err)
	require.DirExists(t, paths.Repositories["omniview"])
	_, err = opened.Create(ctx, CreateOptions{Slug: "selected", Repositories: []string{"plugin-sdk"}})
	require.ErrorContains(t, err, "source identity")
	require.NoDirExists(t, filepath.Join(root, "workspaces", "selected"))
	_, err = LoadRegistry(ctx, root)
	require.ErrorContains(t, err, "source identity")
}

func TestSourcePlanScopesProvidersAndUnavailableSiblings(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, root := fixtureManager(t, "kubernetes", "plugin-sdk")
	duplicate := fixtureRepo(t, root, "second", "kubernetes")
	reg, err := AddRepository(ctx, root, SourceSpec{ID: "alternate", Path: duplicate})
	require.NoError(t, err)
	opts := CreateOptions{Slug: "scoped", Plugins: []string{"kubernetes"}}
	_, err = m.plan(ctx, reg, opts)
	require.ErrorContains(t, err, "explicitly select one provider")
	upstreamCommit(t, duplicate, "plugin.yaml", "id: unrelated\ntheme: private-value\n")
	manifest, err := m.plan(ctx, reg, opts)
	require.NoError(t, err)
	require.Equal(t, "kubernetes", manifest.Plugins[0].RepositoryID)
	require.NoError(t, os.Rename(filepath.Join(root, "plugin-sdk"), filepath.Join(root, "missing-sdk")))
	_, err = LoadRegistry(ctx, root)
	require.Error(t, err)
	opened, err := Open(root, m.options)
	require.NoError(t, err)
	_, err = opened.Create(ctx, opts)
	require.ErrorContains(t, err, "discovery is incomplete")
	opts.Repositories = []string{"kubernetes"}
	w, err := opened.Create(ctx, opts)
	require.NoError(t, err)
	paths, err := opened.Paths(ctx, w.Manifest.Slug)
	require.NoError(t, err)
	require.NotContains(t, paths.Repositories, "plugin-sdk")
}

func TestSourcePlanReportsEachInvalidPinWithoutManifestValues(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, root := fixtureManager(t, "kubernetes", "plugin-sdk")
	first := upstreamCommit(t, filepath.Join(root, "omniview-plugin-kubernetes"), "plugin.yaml", "id: kubernetes\ntheme: private-value\n")
	second := upstreamCommit(t, filepath.Join(root, "plugin-sdk"), "plugin.yaml", "id: second\ntheme: private-value\n")
	reg, err := readRegistry(ctx, root)
	require.NoError(t, err)
	_, err = m.plan(ctx, reg, CreateOptions{Slug: "invalid", Plugins: []string{"kubernetes", "second"}, Repositories: []string{"kubernetes", "plugin-sdk"}})
	var failure *devcontract.Error
	require.ErrorAs(t, err, &failure)
	require.Equal(t, "invalid_plugin_metadata", failure.Code)
	for _, text := range []string{first, second, "plugin-sdk", "kubernetes", "theme", "accent", "plugin.yaml"} {
		require.ErrorContains(t, err, text)
	}
	require.NotContains(t, err.Error(), "private-value")
}

func TestSourcePlanFirstHostRegistrationGuidance(t *testing.T) {
	t.Parallel()
	root := linkFixtureRoot(t)
	spec := SourceSpec{ID: "omniview", Path: "a host's path", DefaultRef: "other", Directory: "host"}
	_, err := AddRepository(context.Background(), root, spec)
	require.ErrorContains(t, err, shellCommand([]string{"omniview-dev", "workspace", "init", "--root", root, "--source", "omniview=" + spec.Path, "--source-ref", "omniview=other", "--source-directory", "omniview=host"}))
	require.NoFileExists(t, filepath.Join(root, ".omniview-dev", "repositories.json"))
}
