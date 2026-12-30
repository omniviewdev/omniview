package fieldgateway

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func profileReq(ctx context.Context, t *testing.T) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://other.example/ingest?name=app&from=1", bytes.NewReader([]byte("--b\r\nraw\r\n--b--")))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "multipart/form-data; boundary=b")
	req.Header.Set("X-Secret", "no")
	req.Host = "other.example"
	return req
}

func TestProfileWireAndRenewal(t *testing.T) {
	var uploads atomic.Int32
	c, _, dir := fixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/register" {
			issue(t, w, r, "fresh")
			return
		}
		attempt := uploads.Add(1)
		assert.Equal(t, "/v1/profiles/ingest", r.URL.Path)
		assert.Equal(t, "name=app&from=1", r.URL.RawQuery)
		assert.Equal(t, "multipart/form-data; boundary=b", r.Header.Get("Content-Type"))
		assert.Empty(t, r.Header.Get("X-Secret"))
		got, _ := io.ReadAll(r.Body)
		assert.Equal(t, "--b\r\nraw\r\n--b--", string(got))
		assert.Equal(t, "Bearer fresh", r.Header.Get("Authorization"))
		if attempt == 1 {
			w.WriteHeader(http.StatusUnauthorized)
		}
	})
	resp, err := c.ProfileClient(context.Background()).Do(profileReq(context.Background(), t))
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, int32(2), uploads.Load())
	entries, err := readDirNames(dir)
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestProfileErrorsAndCancel(t *testing.T) {
	c, _, _ := fixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/register" {
			issue(t, w, r, "fresh")
			return
		}
		w.WriteHeader(http.StatusForbidden)
	})
	_, err := c.ProfileClient(context.Background()).Do(profileReq(context.Background(), t))
	require.Error(t, err)
	_, err = c.ProfileClient(context.Background()).Do(profileReq(context.Background(), t))
	require.ErrorContains(t, err, "revoked")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = c.ProfileClient(ctx).Do(profileReq(ctx, t))
	require.Error(t, err)
}

func readDirNames(dir string) ([]string, error) {
	es, err := os.ReadDir(dir)
	var n []string
	for _, e := range es {
		n = append(n, e.Name())
	}
	return n, err
}

func TestProfileRejectsUnlistedQuery(t *testing.T) {
	c, _, _ := fixture(t, func(http.ResponseWriter, *http.Request) { t.Error("must not call gateway") })
	req := profileReq(context.Background(), t)
	req.URL.RawQuery = "name=app&scopeOrgId=x"
	_, err := c.ProfileClient(context.Background()).Do(req)
	require.ErrorContains(t, err, "unsupported profile query")
}

func TestProfileLifetimeCancelsInFlight(t *testing.T) {
	started := make(chan struct{})
	c, _, _ := fixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/register" {
			issue(t, w, r, "fresh")
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		close(started)
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
			t.Error("upload not cancelled at server")
		}
	})
	life, stop := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	req := profileReq(context.Background(), t)
	go func() {
		_, err := c.ProfileClient(life).Do(req)
		errc <- err
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		stop()
		t.Fatal("upload did not start")
	}
	stop()
	select {
	case err := <-errc:
		require.Error(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("in-flight upload not cancelled")
	}
}

func TestProfileLifetimeCancelsGateWait(t *testing.T) {
	c, _, _ := fixture(t, func(http.ResponseWriter, *http.Request) {})
	c.gate <- struct{}{}
	life, stop := context.WithCancel(context.Background())
	stop()
	_, err := c.ProfileClient(life).Do(profileReq(context.Background(), t))
	require.ErrorIs(t, err, context.Canceled)
}
