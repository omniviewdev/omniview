package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/devcompose"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devworkspace"
)

func TestCreatePreferencesSurviveWithoutAuthorizingLaunch(t *testing.T) {
	t.Setenv("OMNIVIEW_UI", "")
	f := newCLIEdgeFixture(t)
	var w devworkspace.Workspace
	require.NoError(t, json.Unmarshal(f.success("workspace", "create", "chosen", "--root", f.root,
		"--mode=native", "--watch=false", "--live-frontend=false", "--ui=next", "--isolated-plugin-home", "--timeout=2m", "--json"), &w))
	_, err := devworkspace.LoadLaunchOptions(w)
	require.True(t, os.IsNotExist(err), "preferences must not become a launch receipt: %v", err)
	require.NoFileExists(t, devworkspace.LinkProtocolReportPath(f.root))
	cmd, err := parseWorkspaceCommand([]string{"workspace", "up", "chosen", "--root", f.root}, io.Discard)
	require.NoError(t, err)
	options, selection, err := workspaceLaunchPlan(cmd, w)
	require.NoError(t, err)
	require.Equal(t, "native", options.Mode)
	require.False(t, options.Watch)
	require.False(t, options.LiveFrontend)
	require.True(t, options.IsolatedPluginHome)
	require.Equal(t, 2*time.Minute, options.Timeout)
	require.Equal(t, "next", options.UI)
	require.Equal(t, "saved", selection.UISource)
	t.Setenv("OMNIVIEW_UI", "current")
	options, selection, err = workspaceLaunchPlan(cmd, w)
	require.NoError(t, err)
	require.Equal(t, "current", options.UI)
	require.Equal(t, "environment", selection.UISource)
	t.Setenv("OMNIVIEW_UI", "next")
	cmd, err = parseWorkspaceCommand([]string{"workspace", "refresh", "chosen", "--ui=current", "--isolated-plugin-home=false"}, io.Discard)
	require.NoError(t, err)
	refresh, err := workspaceRefreshOptions(cmd, w, io.Discard)
	require.NoError(t, err)
	require.NotNil(t, refresh.Launch)
	require.Equal(t, "current", refresh.Launch.UI)
	require.False(t, refresh.Launch.IsolatedPluginHome)
	require.False(t, refresh.Launch.Watch)
}

func TestOfflineLaunchBlockersPrecedeProbeAndMutation(t *testing.T) {
	t.Setenv("GOENV", "off")
	t.Setenv("OMNIVIEW_UI", "")
	f := newCLIEdgeFixture(t)
	unreachableRegistry(t)
	before := f.manifest()
	for _, args := range [][]string{
		{"workspace", "up", "--workspace", "feature", "--port-policy", "strict"},
		{"workspace", "create", "blocked", "--start"},
	} {
		var out, diagnostics bytes.Buffer
		code := run(append(args, "--root", f.root, "--json", "--mcp", "--plugin-runtime=archive"), &out, &diagnostics)
		require.NotZero(t, code)
		var response struct {
			Error struct {
				Details struct {
					Issues []devcontract.Error `json:"issues"`
				} `json:"details"`
			} `json:"error"`
		}
		require.NoError(t, json.Unmarshal(out.Bytes(), &response), out.String())
		var codes []string
		for _, issue := range response.Error.Details.Issues {
			codes = append(codes, issue.Code)
		}
		require.Equal(t, []string{"sdk_contract_mismatch", "invalid_mcp_mode", "archive_runtime_options"}, codes)
		require.NotContains(t, diagnostics.String(), "running the probe")
	}
	require.Equal(t, before, f.manifest())
	require.NoDirExists(t, filepath.Join(f.root, "workspaces", "blocked"))
}

func TestWorkspaceExplicitPartialProofCannotBorrowSavedFields(t *testing.T) {
	t.Setenv("OMNIVIEW_UI", "")
	path := filepath.Join(t.TempDir(), "partial.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"protocol":"workspace"}`), 0600))
	saved := devworkspace.LaunchOptions{LinkEvidence: devworkspace.LinkProtocolEvidence{
		Protocol: "workspace", Versions: []string{devcompose.Version}, Runtime: true, AtomicDist: true, Peers: true,
	}}
	_, err := workspaceLaunchInputs(workspaceCommand{verb: "up", linkEvidence: path}, saved)
	var issue *devcontract.Error
	require.ErrorAs(t, err, &issue)
	require.Equal(t, "link_protocol_unproved", issue.Code)
}

func TestWorkspaceEditTimeoutAndCreateProofRequireExecution(t *testing.T) {
	for _, args := range [][]string{
		{"workspace", "edit", "feature", "--timeout=10s"},
		{"workspace", "edit", "feature", "--apply", "--timeout=0"},
		{"workspace", "create", "feature", "--link-evidence=report.json"},
	} {
		_, err := parseWorkspaceCommand(args, io.Discard)
		require.Equal(t, 2, devcontract.ExitCode(err))
	}
	cmd, err := parseWorkspaceCommand([]string{"workspace", "edit", "feature", "--apply", "--timeout=10s"}, io.Discard)
	require.NoError(t, err)
	require.Equal(t, 10*time.Second, cmd.launch.Timeout)
}

func TestCreateRejectsInvalidStateBeforeLaunchPlanning(t *testing.T) {
	f := newCLIEdgeFixture(t)
	unreachableRegistry(t)
	container := filepath.Join(t.TempDir(), "dedicated")
	var out, diagnostics bytes.Buffer
	code := run([]string{"workspace", "create", "unclaimed", "--root", f.root, "--state-root", container,
		"--ref", "omniview=missing", "--start", "--json"}, &out, &diagnostics)
	require.Equal(t, 2, code)
	require.Contains(t, out.String(), `"code":"invalid_state_root"`)
	require.NotContains(t, diagnostics.String(), "running the probe")
	require.NoDirExists(t, filepath.Join(f.root, "workspaces", "unclaimed"))
	require.NoDirExists(t, container)
}

func TestWorkspaceSelectorFlagPrefersRootWithoutPathFallback(t *testing.T) {
	f := newCLIEdgeFixture(t)
	t.Chdir(t.TempDir())
	require.NoError(t, os.Mkdir("feature", 0700))
	for _, selector := range []string{"feature", f.workspace.Manifest.WorkspaceID} {
		var paths devworkspace.WorkspacePaths
		require.NoError(t, json.Unmarshal(f.success("workspace", "paths", "--root", f.root, "--workspace", selector, "--json"), &paths))
		require.Equal(t, f.workspace.Manifest.WorkspaceID, paths.WorkspaceID)
	}
	var out, diagnostics bytes.Buffer
	require.NotZero(t, run([]string{"workspace", "paths", "--root", f.root, "--workspace", "./feature", "--json"}, &out, &diagnostics))
}

func TestRecoverWithoutFlagsDoesNotReplaceRetainedUI(t *testing.T) {
	t.Setenv("OMNIVIEW_UI", "current")
	cmd, err := parseWorkspaceCommand([]string{"workspace", "recover", "feature"}, io.Discard)
	require.NoError(t, err)
	w := devworkspace.Workspace{ResolvedWorkspace: devcontract.ResolvedWorkspace{Root: t.TempDir()}}
	options, err := workspaceRefreshOptions(cmd, w, io.Discard)
	require.NoError(t, err)
	require.Nil(t, options.Launch, "a retained refresh may have captured next; plain recovery must not replace that selection")
	cmd, err = parseWorkspaceCommand([]string{"workspace", "recover", "feature", "--ui=next"}, io.Discard)
	require.NoError(t, err)
	options, err = workspaceRefreshOptions(cmd, w, io.Discard)
	require.NoError(t, err)
	require.NotNil(t, options.Launch)
	require.Equal(t, "next", options.Launch.UI)
}

func TestWorkspaceExpiredApplyDeadlineLeavesSelectionAlone(t *testing.T) {
	f := newCLIEdgeFixture(t)
	before := f.manifest()
	var out, diagnostics bytes.Buffer
	code := run([]string{"workspace", "edit", "feature", "--root", f.root, "--name", "Changed",
		"--apply", "--timeout=1ns", "--json"}, &out, &diagnostics)
	require.Equal(t, 7, code, "%s %s", out.String(), diagnostics.String())
	require.Contains(t, out.String(), `"code":"timeout"`)
	require.Equal(t, before, f.manifest())
}
