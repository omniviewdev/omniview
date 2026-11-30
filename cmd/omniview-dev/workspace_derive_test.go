package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/devworkspace"
)

// A launch that named no report derives one: `up` and `create --start` both run the probe, and what it finds of the registry reaches the person as a sentence with
// the exit of a missing report. The registry is made unreachable at once and offline (a dead proxy), so that no network is used. A launch that did not derive must
// end at once and start no supervisor: `create --start` ends at its preflight (`link_evidence_required`), and `up`, which hands a launch without evidence to a
// supervisor and then waits for it, ends at the validation of its own options, because the archive runtime refuses the default watch.
func TestWorkspaceUpAndCreateStartDeriveTheLinkEvidenceTheyLack(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: dev workspace, real git worktrees")
	}
	f := newCLIEdgeFixture(t)
	unreachableRegistry(t)
	for _, args := range [][]string{
		{"workspace", "up", "feature", "--root", f.root, "--plugin-runtime", "archive", "--json"},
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
