package fieldgateway

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/telemetry/hub/report"
)

func TestBundleRegistrationRefreshAndReviewedBytes(t *testing.T) {
	const receipt = "ovr_0123456789abcdef"
	var registered, sent atomic.Int32
	upload := report.Upload{Data: bytes.Repeat([]byte("reviewed narrative"), 1024), SubmissionID: "4680aa75-f55f-4ad0-81fd-b1e616ae964e", DeletionSHA256: strings.Repeat("a", 64), Kind: "slowness"}
	client, _, _ := fixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/register" {
			token := "first"
			if registered.Add(1) > 1 {
				token = "second"
			}
			issue(t, w, r, token)
			return
		}
		assert.Equal(t, "/v1/bundle", r.URL.RequestURI())
		if sent.Add(1) == 1 {
			assert.Equal(t, "Bearer first", r.Header.Get("Authorization"))
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		assert.Equal(t, "Bearer second", r.Header.Get("Authorization"))
		assert.Positive(t, r.ContentLength)
		assert.Empty(t, r.Header.Get("Content-Encoding"))
		reader, err := r.MultipartReader()
		if !assert.NoError(t, err) {
			return
		}
		part, err := reader.NextPart()
		if !assert.NoError(t, err) {
			return
		}
		assert.Equal(t, "meta", part.FormName())
		var meta map[string]string
		assert.NoError(t, json.NewDecoder(part).Decode(&meta))
		digest := sha256.Sum256(upload.Data)
		assert.Equal(t, hex.EncodeToString(digest[:]), meta["payload_sha256"])
		assert.Equal(t, upload.DeletionSHA256, meta["deletion_sha256"])
		assert.Equal(t, upload.SubmissionID, meta["submission_id"])
		assert.Equal(t, "feature-ui-next", meta["channel"])
		assert.NotContains(t, meta, "install_id")
		assert.NotContains(t, meta, "session_id")
		part, err = reader.NextPart()
		if !assert.NoError(t, err) {
			return
		}
		assert.Equal(t, "file", part.FormName())
		assert.Equal(t, "application/zip", part.Header.Get("Content-Type"))
		data, err := io.ReadAll(part)
		assert.NoError(t, err)
		assert.Equal(t, upload.Data, data)
		_, err = reader.NextPart()
		assert.ErrorIs(t, err, io.EOF)
		_ = json.NewEncoder(w).Encode(map[string]string{"report_id": receipt})
	})
	id, err := client.SendBundle(t.Context(), upload, "1.2.3", "feature-ui-next")
	require.NoError(t, err)
	assert.Equal(t, receipt, id)
	assert.EqualValues(t, 2, registered.Load())
	assert.EqualValues(t, 2, sent.Load())
}

func TestBundleRejectsUnsafeResponses(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   int
		body     string
		attempts int32
	}{
		{"redirect", 307, "", 1}, {"invalid receipt", 200, `{"report_id":"anything"}`, 1}, {"bounded reply", 200, `{"report_id":"ovr_0123456789abcdef"}` + strings.Repeat(" ", maxResponse), 1},
		{"retry once", 401, "", 2}, {"forbidden", 403, "", 1}, {"oversize", 413, "", 1}, {"rate limited", 429, "", 1}, {"lost receipt", 503, "", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var attempts atomic.Int32
			client, _, _ := fixture(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/register" {
					issue(t, w, r, "secret-token")
					return
				}
				attempts.Add(1)
				assert.Equal(t, "/v1/bundle", r.URL.Path)
				w.Header().Set("Location", "/untrusted")
				w.Header().Set("Retry-After", "60")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body+" ")
			})
			send := func() {
				id, err := client.SendBundle(t.Context(), report.Upload{Data: []byte("secret evidence")}, "1", "feature-ui-next")
				require.Error(t, err)
				assert.Empty(t, id)
				assert.NotContains(t, err.Error(), "secret")
				assert.NotContains(t, err.Error(), "untrusted")
			}
			send()
			if tc.status == 429 {
				send()
			}
			assert.Equal(t, tc.attempts, attempts.Load())
		})
	}
}

func TestBundleLimitAndCancelBeforeRegistration(t *testing.T) {
	client, _, _ := fixture(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected request") })
	_, err := client.SendBundle(t.Context(), report.Upload{Data: make([]byte, report.MaxArchive+1)}, "1", "feature-ui-next")
	require.ErrorIs(t, err, errOversize)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = client.SendBundle(ctx, report.Upload{}, "1", "feature-ui-next")
	require.Error(t, err)
}
