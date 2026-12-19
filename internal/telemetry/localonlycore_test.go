package telemetry

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	sdklog "go.opentelemetry.io/otel/sdk/log"

	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// Local fields (a raw connection id, an error's text, a crashed plugin's last lines)
// are written to omniview.log but never shipped, even when the ship level is debug.
func TestHostLogPipelineKeepsLocalFieldsOnTheMachine(t *testing.T) {
	logDir := t.TempDir()
	exp := &captureLogExporter{}
	res, rerr := NewResource("test", "abc", "today", false)
	require.NoError(t, rerr)
	provider := sdklog.NewLoggerProvider(
		sdklog.WithResource(res),
		sdklog.WithProcessor(sdklog.NewSimpleProcessor(exp)),
	)
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })

	zl, _, berr := buildZapLogger(false, provider, "debug", logDir, nil)
	require.NoError(t, berr)
	host := logging.New(logging.Config{
		Name:    "omniview",
		Backend: NewZapBackend(zl),
		Level:   logging.NewLevelController(logging.LevelDebug),
	}).With(logging.Any("connectionID", "bound-prod-context"))

	host.Warnw(context.Background(), "stream reset", "pluginID", "kubernetes", telemetryutil.LogKeyConnectionID, "prod-eu-cluster")
	telemetryutil.LogError(context.Background(), host, logging.LevelError, "request failed",
		errors.New("dial tcp prod-api.acme.internal: refused"), "pluginID", "kubernetes")
	host.Debugw(context.Background(), "crash context", telemetryutil.LogKeyCrashContext, []string{"panic in acme-billing"})
	require.NoError(t, host.Sync(context.Background()))

	local := []string{"bound-prod-context", "prod-eu-cluster", "prod-api.acme.internal", "acme-billing"}
	raw, err := os.ReadFile(filepath.Join(logDir, "omniview.log"))
	require.NoError(t, err)
	for _, s := range local[:2] {
		require.Contains(t, string(raw), s, "the local log file keeps local fields")
	}
	// The error text and the crash context are logged at Debug, below the file level.
	for _, s := range local[2:] {
		require.NotContains(t, string(raw), s, "the file level is Info")
	}

	exp.mu.Lock()
	defer exp.mu.Unlock()
	shipped := strings.Join(exp.entries, "\n")
	require.Contains(t, shipped, "pluginID=kubernetes")
	require.Contains(t, shipped, telemetryutil.LogKeyErrorType+"=*errors.errorString")
	for _, s := range local {
		require.NotContains(t, shipped, s, "a local field was shipped")
	}
}
