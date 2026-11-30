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

func TestProtocolProbeDiagnosticsWithholdsUntrustedMessages(t *testing.T) {
	t.Parallel()
	raw := `{"level":"error","code":"ERR_PNPM_PEER_DEP_ISSUES","err":{"name":"PnpmError","message":"@omniviewdev/base-ui from https://private.example.invalid/package?token=secret-token Authorization: Bearer private-credential"}}`
	require.Equal(t, "@omniviewdev/base-ui, ERR_PNPM_PEER_DEP_ISSUES, PnpmError", protocolProbeDiagnostics(raw))
	require.Equal(t, "none recognized", protocolProbeDiagnostics("https://registry.invalid/?token=secret-token"))
}

func TestProtocolProbeStreamSummaryExposesOnlySafeStructure(t *testing.T) {
	t.Parallel()
	raw := `{"level":"error","err":{"message":"invalid version range workspace:* at https://private.example.invalid?token=secret-token","code":"ERR_PNPM_PEER_DEP_ISSUES"},"Authorization":"private-credential"}`
	summary := protocolProbeStreamSummary(raw)
	require.Contains(t, summary, `"jsonRecords":1`)
	require.Contains(t, summary, `"jsonKeys":["code","err","level","message"]`)
	require.Contains(t, summary, "ERR_PNPM_PEER_DEP_ISSUES")
	require.Contains(t, summary, "mentions-workspace-protocol")
	for _, private := range []string{"Authorization", "private-credential", "private.example.invalid", "secret-token", "https://"} {
		require.NotContains(t, summary, private)
	}
}

func TestProtocolProbePeerDetailsRetainsOnlyControlledRelationships(t *testing.T) {
	t.Parallel()
	message := "@omniviewdev/ai-ui 0.0.1\nunmet peer @omniviewdev/base-ui@workspace:*: found 0.0.1 via link:/private/credential-bearing-path?token=secret-token"
	require.Equal(t, [][]string{
		{"@omniviewdev/ai-ui", "0.0.1"},
		{"unmet peer", "@omniviewdev/base-ui", "workspace:*", "found", "0.0.1", "link:"},
	}, protocolProbePeerDetails(message))
}

func TestProtocolProbePeerDetailsRetainsNativeRendererContinuations(t *testing.T) {
	t.Parallel()
	message := "unmet peer react\n  Installed: link:/private/credential-bearing-path?token=secret-token\n  Wanted:\n    ^19.0.0:\n      @omniviewdev/base-ui@0.0.1"
	require.Equal(t, [][]string{
		{"unmet peer", "react"},
		{"Installed", "link:"},
		{"Wanted"},
		{"^19.0.0"},
		{"@omniviewdev/base-ui", "0.0.1"},
	}, protocolProbePeerDetails(message))
}
