package devworkspace

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devsdk"
)

// Launch status reports the SDK mode from the manifest and each published
// consumer's declared requirement as unresolved until a launch verifies it;
// a verified observation fills in the resolved version, and a later status of an
// exited launch relabels it as historical evidence, never as a fresh observation.
func TestSDKStatusReportsDeclaredThenVerifiedThenHistoricalEvidence(t *testing.T) {
	w := publishedWorkspace(t)
	declared := workspaceSDKStatus(context.Background(), w)
	require.Equal(t, devsdk.ModePublished, declared.Mode)
	require.Equal(t, []SDKConsumer{
		{RepositoryID: "omniview", RequiredVersion: devsdk.FloorVersion, Verification: SDKUnresolved},
		{RepositoryID: "kubernetes", RequiredVersion: devsdk.FloorVersion, Verification: SDKUnresolved},
	}, declared.Consumers)

	supervisor := &workspaceSupervisor{workspace: w, status: Status{Workspace: w, SDK: declared}}
	resolved := publishedTuple(t, "v0.98.0")
	supervisor.observeSDK("omniview", resolved)
	source, err := fakeSDKIdentity(t.TempDir(), strings.Repeat("a", 40), strings.Repeat("c", 64))
	require.NoError(t, err)
	supervisor.observeSDK("kubernetes", source) // a source identity is not a published observation

	live := supervisor.snapshot().SDK
	require.NotNil(t, live)
	require.Equal(t, SDKConsumer{
		RepositoryID: "omniview", RequiredVersion: devsdk.FloorVersion, ResolvedVersion: "v0.98.0",
		ModuleSum: fixtureModuleSum, GoModSum: fixtureGoModSum, Verification: SDKVerified,
	}, live.Consumers[0], "the declared requirement and the verified effective version are distinct facts")
	require.Equal(t, SDKUnresolved, live.Consumers[1].Verification)
	require.Empty(t, live.Consumers[1].ResolvedVersion)

	history := historicalSDKStatus(live)
	require.Equal(t, SDKHistorical, history.Consumers[0].Verification)
	require.Equal(t, SDKUnresolved, history.Consumers[1].Verification)
	require.Equal(t, SDKVerified, live.Consumers[0].Verification, "relabeling must not rewrite the live status")
	require.Nil(t, historicalSDKStatus(nil))

	raw, err := json.Marshal(Status{SDK: history})
	require.NoError(t, err)
	require.Contains(t, string(raw), `"sdk":{"mode":"published"`)
	require.Contains(t, string(raw), `"resolvedVersion":"v0.98.0"`)
}

func TestDevSDKManifestConsumersAgreeAtCreationAndLaunch(t *testing.T) {
	const checks = "checks: {packs: [checks/rules.yaml]}\n"
	root := t.TempDir()
	dir := fixtureRepo(t, root, "example", "example")
	upstreamCommit(t, dir, "go.mod", "module example\n")
	sources := map[string]Source{"example": {CommonDir: filepath.Join(dir, ".git")}}
	for _, tc := range []struct {
		name, declaration string
		consumer          bool
	}{
		{"C", "capabilities: [checks]\n" + checks, false},
		{"TC", "capabilities: [themes, checks]\nthemes: {families: [themes/night.theme.json]}\n" + checks, false},
		{"V", "capabilities: [visuals]\nvisuals: {packs: [visuals/brand.json]}\n", false},
		{"B", "capabilities: [resource]\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			commit := upstreamCommit(t, dir, "plugin.yaml", "id: example\n"+tc.declaration)
			var w Workspace
			w.Root = root
			w.Manifest.Repositories = []devcontract.Repository{{ID: "example", Directory: "example", BaseCommit: commit}}
			for _, read := range []moduleFileSource{committedModuleFiles(w.Manifest, sources), worktreeModuleFiles(w)} {
				_, found, err := read(t.Context(), "example")
				require.NoError(t, err)
				require.Equal(t, tc.consumer, found)
			}
		})
	}
}

func TestSDKStatusOfASourceWorkspaceNamesTheSelectedRepositoryOnly(t *testing.T) {
	w := publishedWorkspace(t)
	sdk := "plugin-sdk"
	w.Manifest.Links.SDKRepositoryID = &sdk
	status := workspaceSDKStatus(context.Background(), w)
	require.Equal(t, &SDKStatus{Mode: devsdk.ModeSource, RepositoryID: sdk}, status)
}
