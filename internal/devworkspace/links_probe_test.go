package devworkspace

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestLinkPinnedProtocolProbe is the barrier-only run of the probe that `workspace up` runs for itself when it has no report: the actual native12 executable in
// registered disposable selected repositories, with evidence emitted only after all gates (ProbeLinkProtocol).
func TestLinkPinnedProtocolProbe(t *testing.T) {
	t.Parallel()
	if os.Getenv("A11_PROTOCOL_PROBE") != "1" {
		t.Skip("barrier-only pinned pnpm protocol probe; set A11_PROTOCOL_PROBE=1")
	}
	evidence, err := ProbeLinkProtocol(context.Background())
	require.NoError(t, err)
	raw, err := json.MarshalIndent(evidence, "", "  ")
	require.NoError(t, err)
	t.Log("A11_PROTOCOL_EVIDENCE=" + string(raw))
	if report := os.Getenv("A11_PROTOCOL_REPORT"); report != "" {
		require.NoError(t, os.WriteFile(report, append(raw, '\n'), 0600))
	}
}
