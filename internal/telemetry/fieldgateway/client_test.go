package fieldgateway

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/omniviewdev/omniview/internal/telemetry/hub/identity"
	"github.com/omniviewdev/omniview/internal/telemetry/sent"
)

func fixture(t *testing.T, handler http.HandlerFunc) (*Client, *identity.Store, string) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	ids, err := identity.Open(t.TempDir(), identity.Options{})
	require.NoError(t, err)
	_, err = ids.InstallID()
	require.NoError(t, err)
	var target sent.Target
	dir := t.TempDir()
	target.Set(sent.New(dir), func(err error) { t.Error(err) })
	return New(srv.URL+"/", ids, &target), ids, dir
}

func issue(t *testing.T, w http.ResponseWriter, r *http.Request, token string) {
	t.Helper()
	assert.Empty(t, r.Header.Get("Authorization"))
	assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
	var req map[string]string
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		t.Error(err)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	assert.Len(t, req, 1)
	assert.NotEmpty(t, req["install_id"])
	if err := json.NewEncoder(w).Encode(map[string]any{
		"install_id": req["install_id"], "token": token,
		"expires_at": time.Now().Add(24 * time.Hour), "refresh_after": time.Now().Add(time.Hour),
	}); err != nil {
		t.Error(err)
	}
}

func payload(t *testing.T, signal, data string) []byte {
	t.Helper()
	msg := requestMessage(signal)
	require.NoError(t, protojson.Unmarshal([]byte(data), msg))
	raw, err := proto.Marshal(msg)
	require.NoError(t, err)
	var b bytes.Buffer
	zw := gzip.NewWriter(&b)
	_, err = zw.Write(raw)
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return b.Bytes()
}

func TestConcurrentRegistrationAndRenewal(t *testing.T) {
	var registered, refused atomic.Int32
	body := payload(t, sent.SignalLogs, `{ "resourceLogs": [{"scopeLogs":[{"logRecords":[{"severityText":"warn"}]}]}] }`)
	c, ids, dir := fixture(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		if r.URL.Path == "/v1/register" {
			issue(t, w, r, "fresh")
			registered.Add(1)
			return
		}
		assert.Equal(t, "/v1/otlp/logs", r.URL.Path)
		assert.Equal(t, "application/x-protobuf", r.Header.Get("Content-Type"))
		assert.Equal(t, "gzip", r.Header.Get("Content-Encoding"))
		got, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		assert.Equal(t, body, got)
		if r.Header.Get("Authorization") == "Bearer shared" {
			refused.Add(1)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		assert.Equal(t, "Bearer fresh", r.Header.Get("Authorization"))
	})
	require.NoError(t, ids.SetToken("shared", time.Now().Add(24*time.Hour)))
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			delay, err := c.Send(t.Context(), sent.SignalLogs, body)
			if err != nil {
				t.Error(err)
			}
			assert.Zero(t, delay)
		})
	}
	wg.Wait()
	assert.EqualValues(t, 1, registered.Load())
	assert.EqualValues(t, 1, refused.Load())
	token, _ := ids.Token()
	assert.Equal(t, "fresh", token)
	entries, err := sent.Read(dir, sent.Query{}, 10)
	require.NoError(t, err)
	require.Len(t, entries, 4)
	for _, entry := range entries {
		assert.Equal(t, sent.SignalLogs, entry.Signal)
		assert.Contains(t, string(entry.Body), "warn")
	}
}

func TestRejections(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		wait   string
		want   time.Duration
	}{
		{"redirect", 307, "", -1}, {"payload", 400, "", -1}, {"rate", 429, "91", 91 * time.Second},
		{"relay", 502, "5", 5 * time.Second}, {"overload", 503, "invalid", 0}, {"internal", 500, "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _, _ := fixture(t, func(w http.ResponseWriter, r *http.Request) {
				if !assert.Equal(t, "/v1/register", r.URL.Path) {
					return
				}
				w.Header().Set("Location", "/other")
				w.Header().Set("Retry-After", tc.wait)
				w.WriteHeader(tc.status)
			})
			delay, err := c.Send(t.Context(), sent.SignalMetrics, nil)
			require.Error(t, err)
			assert.Equal(t, tc.want, delay)
		})
	}
}

func TestUploadFailuresAreBoundedAndNeverRecorded(t *testing.T) {
	body := payload(t, sent.SignalTraces, `{"resourceSpans":[{"scopeSpans":[{"spans":[{},{},{},{}]}]}]}`)
	for _, tc := range []struct {
		name   string
		status int
		calls  int32
		delay  time.Duration
	}{
		{"redirect", http.StatusTemporaryRedirect, 1, -1},
		{"unauthorized", http.StatusUnauthorized, 2, -1},
		{"still too large", http.StatusRequestEntityTooLarge, 3, -1},
		{"rate limited", http.StatusTooManyRequests, 1, 5 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var uploads atomic.Int32
			c, _, dir := fixture(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/register" {
					issue(t, w, r, "fresh")
					return
				}
				if !assert.Equal(t, "/v1/otlp/traces", r.URL.Path) {
					return
				}
				uploads.Add(1)
				w.Header().Set("Location", "/other")
				w.Header().Set("Retry-After", "5")
				w.WriteHeader(tc.status)
			})
			delay, err := c.Send(t.Context(), sent.SignalTraces, body)
			require.Error(t, err)
			assert.Equal(t, tc.delay, delay)
			assert.Equal(t, tc.calls, uploads.Load())
			entries, err := sent.Read(dir, sent.Query{}, 10)
			require.NoError(t, err)
			assert.Empty(t, entries)
		})
	}
}

func TestRevocationStopsAllSignals(t *testing.T) {
	var calls atomic.Int32
	c, ids, _ := fixture(t, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusForbidden)
	})
	require.NoError(t, ids.SetToken("shared", time.Now().Add(24*time.Hour)))
	for _, signal := range []string{sent.SignalLogs, sent.SignalMetrics} {
		delay, err := c.Send(t.Context(), signal, nil)
		require.Error(t, err)
		assert.Negative(t, delay)
	}
	assert.EqualValues(t, 1, calls.Load())
	token, _ := ids.Token()
	assert.Empty(t, token)
}

func TestSplitOnlyAcceptedBodiesReachLedger(t *testing.T) {
	for signal, data := range map[string]string{
		sent.SignalTraces:  `{"resourceSpans":[{"scopeSpans":[{"spans":[{"name":"first"},{"name":"second"}]}]}]}`,
		sent.SignalLogs:    `{"resourceLogs":[{"scopeLogs":[{"logRecords":[{"severityText":"first"},{"severityText":"second"}]}]}]}`,
		sent.SignalMetrics: `{"resourceMetrics":[{"scopeMetrics":[{"metrics":[{"name":"m","gauge":{"dataPoints":[{"asInt":"1"},{"asInt":"2"}]}}]}]}]}`,
	} {
		t.Run(signal, func(t *testing.T) {
			var calls atomic.Int32
			c, _, dir := fixture(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/register" {
					issue(t, w, r, "new")
					return
				}
				assert.Equal(t, "/v1/otlp/"+signal, r.URL.Path)
				if calls.Add(1) == 1 {
					w.WriteHeader(http.StatusRequestEntityTooLarge)
				}
			})
			_, err := c.Send(t.Context(), signal, payload(t, signal, data))
			require.NoError(t, err)
			assert.EqualValues(t, 3, calls.Load())
			entries, err := sent.Read(dir, sent.Query{}, 10)
			require.NoError(t, err)
			require.Len(t, entries, 2)
			assert.NotEqual(t, entries[0].Body, entries[1].Body)
			for _, entry := range entries {
				assert.Equal(t, signal, entry.Signal)
				assert.NotContains(t, string(entry.Body), "},{")
			}
		})
	}
}
