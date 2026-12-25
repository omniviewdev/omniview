package grafana

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// asking is a port that records the URL that each lease is read for.
type asking struct {
	keys
	mu sync.Mutex
	to []string
}

func (a *asking) Lease(ctx context.Context, datasource, slot string, to *url.URL) (credential.Lease, func(), error) {
	a.mu.Lock()
	a.to = append(a.to, to.String())
	a.mu.Unlock()
	return a.keys.Lease(ctx, datasource, slot, to)
}

// A test with a sign-in of values that are not saved reads the lease of the id that the host made, for the address that it sends to, and asks the
// datasource for a value: a Grafana's health needs no sign-in and would test none.
func TestATestWithASignInSendsItToTheAddressOfItsValuesAndFollowsNoRedirect(t *testing.T) {
	var elsewhere []string
	away := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		elsewhere = append(elsewhere, r.Header.Get("Authorization"))
	}))
	t.Cleanup(away.Close)
	var asked, tokens []string
	redirects := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked, tokens = append(asked, r.URL.Path), append(tokens, r.Header.Get("Authorization"))
		if redirects {
			http.Redirect(w, r, away.URL+r.URL.Path, http.StatusTemporaryRedirect)
			return
		}
		switch {
		case r.URL.Path == "/api/datasources":
			_, _ = w.Write([]byte(`[{"uid":"abc","name":"main","type":"prometheus"}]`))
		case strings.HasSuffix(r.URL.Path, "/labels"):
			_, _ = w.Write([]byte(`{"status":"success","data":["job"]}`))
		case strings.HasSuffix(r.URL.Path, "/query_range"):
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[]}}`))
		default:
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"scalar","result":[1,"1"]}}`))
		}
	}))
	t.Cleanup(server.Close)
	port := &asking{}
	provider := NewProvider(nil, port)
	t.Cleanup(func() { require.NoError(t, provider.Close()) })
	draft := signals.Datasource{ID: "a-fresh-id", Name: "main", CredentialSlot: Slot, Type: "grafana", Values: []signals.SettingValue{
		{Name: settingURL, Value: server.URL}, {Name: settingUID, Value: "abc"},
		{Name: settingInsecure, Value: "true"},
	}}
	test := func() *signals.TestResult {
		response, err := provider.Configure(t.Context(), signals.ConfigureRequest{Connection: ConnectionID, Test: &draft})
		require.NoError(t, err)
		return response.Test
	}

	require.True(t, test().OK)
	// The query, the two reads of a sample, the labels of a source that has neither, and the list of what the Grafana has:
	// each with a lease of its own.
	want := []string{
		"/api/datasources/proxy/uid/abc/api/v1/query",
		"/api/datasources/proxy/uid/abc/api/v1/query_range", "/api/datasources/proxy/uid/abc/api/v1/query_range",
		"/api/datasources/proxy/uid/abc/api/v1/labels", "/api/datasources",
	}
	require.Equal(t, want, asked)
	require.Equal(t, slices.Repeat([]string{"Bearer " + secret}, len(want)), tokens)
	require.Equal(t, slices.Repeat([]string{"a-fresh-id/" + Slot}, len(want)), port.leases)
	for i, path := range want {
		to, _, _ := strings.Cut(port.to[i], "?")
		require.Equal(t, server.URL+path, to)
	}
	require.Zero(t, port.held, "given back")

	redirects = true
	require.False(t, test().OK)
	require.Empty(t, elsewhere, "a redirect gets no request, and so no sign-in")
}
