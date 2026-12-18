package diagnostics

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/telemetry/sent"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

func TestSentRouteServesTheLedger(t *testing.T) {
	h := &fakeHub{status: testStatus(privacy.LevelOff)}
	e := startTelemetryEndpoint(t, func() TelemetryHub { return h })

	// The ledger is read from disk: it answers at every level, with no hub, and empty before anything was sent.
	empty := e.get(t, "/diagnostics/v1/sent", true)
	require.Equal(t, http.StatusOK, empty.status)
	require.Empty(t, empty.lines())

	now := time.Now()
	l := sent.New(e.server.sentDir)
	require.NoError(t, l.Append(sent.SignalTraces, now.Add(-48*time.Hour), []byte(`{"resourceSpans":[{"n":1}]}`)))
	require.NoError(t, l.Append(sent.SignalLogs, now.Add(-time.Minute), []byte(`{"resourceLogs":[{"n":2}]}`)))
	require.NoError(t, l.Append(sent.SignalMetrics, now, []byte(`{"resourceMetrics":[{"n":3}]}`)))

	all := e.get(t, "/diagnostics/v1/sent", true)
	require.Equal(t, http.StatusOK, all.status)
	require.Equal(t, "application/x-ndjson", all.header.Get("Content-Type"))
	require.Len(t, all.lines(), 3)
	var first sent.Entry
	require.NoError(t, json.Unmarshal(all.lines()[0], &first))
	require.Equal(t, sent.SignalTraces, first.Signal)
	require.JSONEq(t, `{"resourceSpans":[{"n":1}]}`, string(first.Body))

	require.Len(t, e.get(t, "/diagnostics/v1/sent?since=1h", true).lines(), 2)
	require.Len(t, e.get(t, "/diagnostics/v1/sent?signal=logs", true).lines(), 1)
	limited := e.get(t, "/diagnostics/v1/sent?limit=1", true)
	require.Len(t, limited.lines(), 1)
	require.Equal(t, "limit", limited.header.Get("X-Diagnostics-Truncated"))
	require.Contains(t, string(limited.lines()[0]), `"metrics"`, "the newest payload is kept")
}

func TestSentRouteRejectsBadQueriesAndNeedsTheToken(t *testing.T) {
	e := startTelemetryEndpoint(t, nil)
	for _, path := range []string{"/diagnostics/v1/sent?since=yesterday", "/diagnostics/v1/sent?signal=spans", "/diagnostics/v1/sent?limit=10001"} {
		res := e.get(t, path, true)
		require.Equal(t, http.StatusBadRequest, res.status, path)
		require.Equal(t, "invalid_request", res.errorCode(t))
	}
	require.Equal(t, http.StatusUnauthorized, e.get(t, "/diagnostics/v1/sent", false).status)
}
