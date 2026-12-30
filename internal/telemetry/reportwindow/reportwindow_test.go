package reportwindow

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// Without the texts the plugins have seen a bundle would leave their names unhidden, so there is no report window at all.
func TestAHostThatCannotSayWhatToHideGetsNoReportWindow(t *testing.T) {
	service, err := New(Host{StateRoot: t.TempDir()})
	require.ErrorContains(t, err, "to hide them")
	require.Nil(t, service)
}

func TestReportUploadPolicy(t *testing.T) {
	const channel, origin = "feature-ui-next", "https://ingest.omniview.dev"
	path := filepath.Join(t.TempDir(), "policy.json")
	require.Empty(t, reportUnavailable(path, channel, origin))
	for _, endpoint := range []string{"", "http://ingest.omniview.dev", origin + ".example.org", origin + "/other"} {
		require.NotEmpty(t, reportUnavailable(path, channel, endpoint))
	}
	require.NotEmpty(t, reportUnavailable(path, "stable", origin))
	for _, data := range []string{`{`, `{"version":1,"allowReportUpload":false}`, `{"version":1,"reportIssueUrl":"https://example.org/issues"}`, `{"version":1,"endpoint":"https://example.org"}`} {
		require.NoError(t, os.WriteFile(path, []byte(data), 0600))
		require.NotEmpty(t, reportUnavailable(path, channel, origin))
	}
	require.NoError(t, os.WriteFile(path, []byte(`{"version":1,"allowReportUpload":true}`), 0600))
	require.Empty(t, reportUnavailable(path, channel, origin))
}
