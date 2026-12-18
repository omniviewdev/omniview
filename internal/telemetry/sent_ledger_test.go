package telemetry

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/telemetry/sent"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// The ledger holds the bytes the endpoint received, not the spans the code handed the upload policy: an attribute the policy
// removed is in neither.
func TestSentLedgerMirrorsTheUploadedBytes(t *testing.T) {
	var (
		mu       sync.Mutex
		received [][]byte
		status   atomic.Int32
	)
	status.Store(http.StatusOK)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if status.Load() < 300 {
			mu.Lock()
			received = append(received, body)
			mu.Unlock()
		}
		w.WriteHeader(int(status.Load()))
	}))
	t.Cleanup(srv.Close)

	hubDir := t.TempDir()
	t.Cleanup(resetGlobalOTel)
	svc := New(Config{UserLevel: privacy.LevelAll, Traces: true, OTLPEndpoint: srv.URL}, "test", "abc", "2026-01-01", true, t.TempDir())
	svc.SetHubDir(hubDir)
	require.NoError(t, svc.Init(context.Background()))
	t.Cleanup(func() { _ = svc.Shutdown(context.Background()) })

	failSpan(t) // plugin_id is declared; undeclared.key is not, so the policy removes it before upload
	require.NoError(t, svc.Hub().Flush(context.Background()))
	require.NoError(t, svc.tracerProvider.ForceFlush(context.Background()))
	mu.Lock()
	require.Len(t, received, 1)
	wire := string(received[0])
	mu.Unlock()
	require.NotContains(t, wire, "undeclared.key")

	ledger := filepath.Join(hubDir, SentDirName)
	got, err := sent.Read(ledger, sent.Query{}, 0)
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, sent.SignalTraces, got[0].Signal)
	body := string(got[0].Body)
	require.Contains(t, body, "plugin.load")
	require.Contains(t, body, "plugin_id")
	require.NotContains(t, body, "undeclared.key")
	require.NotContains(t, body, "secret")

	// A payload the endpoint refuses is not recorded.
	status.Store(http.StatusBadRequest)
	failSpan(t)
	// Flushing reports the refusal, which is the point of this step.
	require.Error(t, svc.Hub().Flush(context.Background()), "the endpoint refused the payload")
	_ = svc.tracerProvider.ForceFlush(context.Background())
	got, err = sent.Read(ledger, sent.Query{}, 0)
	require.NoError(t, err)
	require.Len(t, got, 1)
}
