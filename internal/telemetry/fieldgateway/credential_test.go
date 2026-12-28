package fieldgateway

import (
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/telemetry/buildcredential"
	"github.com/omniviewdev/omniview/internal/telemetry/sent"
)

func withCredential(t *testing.T, value string) {
	t.Helper()
	before := buildcredential.Value
	buildcredential.Value = value
	t.Cleanup(func() { buildcredential.Value = before })
}

// A gateway from before the credential refuses a body with an unknown field, so the credential is a header, and only of the
// registration.
func TestCredentialIsAHeaderOfTheRegistration(t *testing.T) {
	for _, value := range []string{"v1.payload.signature", ""} {
		withCredential(t, value)
		c, _, _ := fixture(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/register" {
				assert.Equal(t, value, r.Header.Get(buildcredential.Header))
				_, there := r.Header[http.CanonicalHeaderKey(buildcredential.Header)]
				assert.Equal(t, value != "", there)
				issue(t, w, r, "token") // the body is install_id and nothing else
				return
			}
			assert.Empty(t, r.Header.Get(buildcredential.Header))
			_, _ = io.Copy(io.Discard, r.Body)
		})
		_, err := c.Send(t.Context(), sent.SignalLogs, payload(t, sent.SignalLogs, `{}`))
		require.NoError(t, err)
	}
}

// The gateway answers 429 when it requires a credential that this build does not have. The spool must keep the batch, and
// the install must not count as revoked.
func TestRequiredCredentialKeepsTheData(t *testing.T) {
	refuse := true
	c, _, _ := fixture(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/register" && refuse:
			w.Header().Set("Retry-After", "3600")
			w.WriteHeader(http.StatusTooManyRequests)
		case r.URL.Path == "/v1/register":
			issue(t, w, r, "token")
		}
	})
	body := payload(t, sent.SignalLogs, `{}`)
	delay, err := c.Send(t.Context(), sent.SignalLogs, body)
	require.Error(t, err)
	assert.Equal(t, time.Hour, delay)
	refuse = false
	_, err = c.Send(t.Context(), sent.SignalLogs, body)
	require.NoError(t, err)
}
