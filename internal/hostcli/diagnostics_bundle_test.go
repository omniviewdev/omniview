package hostcli

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDiagnosticsBundleWritesAZipFromAStateDirectory(t *testing.T) {
	state := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(state, "logs"), 0o700))
	out := filepath.Join(t.TempDir(), "bundle.zip")

	var stdout, stderr bytes.Buffer
	handled, exit := DiagnosticsBundle([]string{"diagnostics", "bundle", "--state-dir", state, "--include", "system,plugins,logs", "--out", out}, &stdout, &stderr)
	require.True(t, handled)
	require.Equal(t, 0, exit, stderr.String())

	zr, err := zip.OpenReader(out)
	require.NoError(t, err)
	defer zr.Close()
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	for _, want := range []string{"manifest.json", "report.json", "system.json", "plugins.json", "README.txt"} {
		require.True(t, names[want], want)
	}
}

func TestDiagnosticsBundleLeavesOtherRunsAlone(t *testing.T) {
	for _, args := range [][]string{nil, {}, {"diagnostics"}, {"diagnostics", "other"}, {"--telemetry-catalog"}, {"x", "diagnostics", "bundle"}} {
		var out, errOut bytes.Buffer
		handled, exit := DiagnosticsBundle(args, &out, &errOut)
		require.False(t, handled, "%q", args)
		require.Equal(t, 0, exit)
		require.Empty(t, out.String())
		require.Empty(t, errOut.String())
	}
}

func TestDiagnosticsBundleReportsUsageErrors(t *testing.T) {
	var out, errOut bytes.Buffer
	handled, exit := DiagnosticsBundle([]string{"diagnostics", "bundle", "--include", "nope", "--state-dir", t.TempDir()}, &out, &errOut)
	require.True(t, handled)
	require.Equal(t, 2, exit)
	require.Contains(t, errOut.String(), "unknown bundle item")
}
