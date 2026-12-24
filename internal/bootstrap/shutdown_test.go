package bootstrap

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"

	"github.com/omniviewdev/omniview/internal/telemetry"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/log/logtest"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

func TestQuitDoesNotWaitForACollectorThatNeverAnswers(t *testing.T) {
	release := make(chan struct{})
	collector := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer collector.Close()

	cfg := telemetry.DefaultConfig(true)
	cfg.UserLevel = privacy.LevelAll
	cfg.OTLPEndpoint, cfg.OTLPLogEndpoint, cfg.PyroscopeEndpoint, cfg.LokiEndpoint = collector.URL, collector.URL, collector.URL, ""
	cfg.Profiling = true
	svc := telemetry.New(cfg, "1.0.0", "commit", "date", true, t.TempDir())
	require.NoError(t, svc.Init(t.Context()))
	_, span := otel.Tracer("quit").Start(t.Context(), "wails.LoadPlugin")
	span.End()

	b := new(Service)
	b.Log = logging.New(logging.Config{Name: "test", Backend: logging.NewSinkBackend(&logtest.RecordingSink{}), Level: logging.NewLevelController(logging.LevelDebug)})
	b.TelemetrySvc = svc
	b.cancelPlugins, b.stopPlugins = func() {}, func() {}
	stopped := make(chan error, 1)
	go func() { stopped <- b.ServiceShutdown() }()
	select {
	case err := <-stopped:
		require.NoError(t, err)
	case <-time.After(10 * time.Second):
		t.Error("the quit waits for the collector")
	}
	close(release)
	// The abandoned stop ends once the collector answers. It holds the service's lock until then, so this read waits for it.
	_ = svc.ClientID()
}
