package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/devsdk"
	"github.com/omniviewdev/omniview/internal/devworkspace"
)

// A launch that named no report derives one: `up` and `create --start` both run the probe, and what it finds of the registry reaches the person as a sentence with
// the exit of a missing report. Use a reviewed SDK and a dead proxy: local
// checks must pass, and the probe must fail before any install or supervisor.
func TestWorkspaceUpAndCreateStartDeriveTheLinkEvidenceTheyLack(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: dev workspace, real git worktrees")
	}
	f := newCLIEdgeFixture(t)
	unreachableRegistry(t)
	t.Setenv("GOENV", "off")
	t.Setenv("GOFLAGS", "")
	reg, err := devworkspace.LoadRegistry(t.Context(), f.root)
	require.NoError(t, err)
	host, err := f.workspace.RepositoryPath("omniview")
	require.NoError(t, err)
	for _, source := range reg.Repositories {
		if source.ID != "omniview" {
			continue
		}
		require.True(t, filepath.IsAbs(source.Worktree))
		for _, release := range devsdk.ReviewedReleases() {
			if release.Version != devsdk.FloorVersion {
				continue
			}
			for _, directory := range []string{source.Worktree, host} {
				module := "module example.org/host\n\ngo 1.27.0\n\nrequire " + devsdk.Module + " " + release.Version + "\n"
				prefix := devsdk.Module + " " + release.Version
				sums := prefix + " " + release.ModuleSum + "\n" + prefix + "/go.mod " + release.GoModSum + "\n"
				require.NoError(t, os.WriteFile(filepath.Join(directory, "go.mod"), []byte(module), 0600))
				require.NoError(t, os.WriteFile(filepath.Join(directory, "go.sum"), []byte(sums), 0600))
			}
			cliEdgeGit(t, source.Worktree, "add", "go.mod", "go.sum")
			cliEdgeGit(t, source.Worktree, "commit", "-m", "reviewed SDK")
		}
	}
	for _, args := range [][]string{
		{"workspace", "up", "feature", "--root", f.root, "--json"},
		{"workspace", "create", "second", "--root", f.root, "--start", "--json"},
	} {
		var out, diagnostics bytes.Buffer

		code := run(args, &out, &diagnostics)

		require.Equal(t, 3, code, "%v: stdout=%s stderr=%s", args, &out, &diagnostics)
		var response struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		require.NoError(t, json.Unmarshal(out.Bytes(), &response), "%v: %s", args, &out)
		require.Equal(t, "link_protocol_probe_failed", response.Error.Code, "%v", args)
		require.Contains(t, response.Error.Message, "the npm registry (registry.npmjs.org) could not be reached", "%v", args)
		require.Contains(t, response.Error.Message, "--link-evidence", "the way on is named: %v", args)
		require.Contains(t, diagnostics.String()+out.String(), "running the probe once", "up says what it is doing: %v", args)
	}
}

// The probe ends at the command's --timeout: with no time left it is interrupted before it asks the registry anything, and the person hears so in the sentence that
// carries the exit of a missing report. The registry is made unreachable as above, so that a timeout that was ignored would say that instead.
func TestDeriveLinkEvidenceEndsAtTheCommandsTimeout(t *testing.T) {
	unreachableRegistry(t)
	options := devworkspace.LaunchOptions{Timeout: time.Nanosecond}

	_, err := deriveLinkEvidence(context.Background(), t.TempDir(), options, io.Discard)

	require.ErrorContains(t, err, "it was interrupted")
	require.ErrorContains(t, err, "--link-evidence")
}

// unreachableRegistry makes the npm registry unreachable at once and offline: the proxy that the probe's registry check reads from the environment refuses the
// connection. A test of a launch that derives its evidence needs it, or the probe would run for real, with the network.
func unreachableRegistry(t *testing.T) {
	t.Helper()
	for _, name := range []string{"HTTPS_PROXY", "https_proxy"} {
		t.Setenv(name, "http://127.0.0.1:1")
	}
	for _, name := range []string{"HTTP_PROXY", "http_proxy", "NO_PROXY", "no_proxy"} {
		t.Setenv(name, "")
	}
}
