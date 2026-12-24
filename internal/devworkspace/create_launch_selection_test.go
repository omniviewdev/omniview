package devworkspace

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/devsdk"
)

func TestCreateLaunchUsesOnlyAssessedRemoteCommits(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real Git remotes and worktrees")
	}
	t.Setenv("GOENV", "off")
	m, root := fixtureManager(t, "omniview")
	m.options.SDKPolicy = devsdk.ReleasePolicy()
	host := filepath.Join(root, "omniview")
	remote := filepath.Join(t.TempDir(), "upstream")
	fixtureGit(t, root, "clone", host, remote)
	fixtureGit(t, host, "remote", "add", "origin", remote)
	fixtureGit(t, host, "fetch", "origin", "main")
	// The stale tracking ref has no go.mod; the fetched selection passes.
	commitConsumerModule(t, remote, devsdk.FloorVersion, nil)
	admitted := fixtureGit(t, remote, "rev-parse", "HEAD")
	create := CreateOptions{Slug: "assessed", Refs: map[string]string{"omniview": "origin/main"}}
	report, err := m.AssessCreateLaunch(t.Context(), &create, LaunchOptions{Mode: "browser", LinkEvidence: launchEvidence()})
	require.NoError(t, err)
	require.NoError(t, report.Failure())
	// Advance both remote and local tracking ref during proof acquisition.
	// Materializing the new commit would silently bypass SDK admission.
	commitConsumerModule(t, remote, "v0.16.0", nil)
	fixtureGit(t, host, "fetch", "origin", "main")
	w, err := m.Create(t.Context(), create)
	require.NoError(t, err)
	repository := selectedRepository(t, w, "omniview")
	require.Equal(t, "origin/main", repository.BaseRef)
	require.Equal(t, admitted, repository.BaseCommit)
	require.Equal(t, admitted, fixtureGit(t, filepath.Join(w.Root, repository.Directory), "rev-parse", "HEAD"))
}

func TestCreateLaunchReportsIndependentOptionsWhenSourcesBlockSDKInspection(t *testing.T) {
	m, _ := fixtureManager(t, "omniview")
	create := CreateOptions{Slug: "blocked", Repositories: []string{"unknown"}}
	options := LaunchOptions{Mode: "browser", MCP: true, UI: "invalid"}
	report, err := m.AssessCreateLaunch(t.Context(), &create, options)
	require.NoError(t, err)
	require.Equal(t, []string{"missing_repository", "invalid_ui", "invalid_mcp_mode"}, issueCodes(report))
	require.NotEmpty(t, report.BlockedChecks)
	require.Nil(t, report.SDK)
	require.Error(t, report.Failure())
}
