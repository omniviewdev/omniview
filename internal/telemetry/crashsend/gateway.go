package crashsend

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/internal/telemetry/buildcredential"
)

// DefaultGatewayURL is the ingest gateway's base address. A release build sets it with
// -ldflags "-X github.com/omniviewdev/omniview/internal/telemetry/crashsend.DefaultGatewayURL=https://...". Without it, and
// without OMNIVIEW_INGEST_URL, nothing is ever uploaded and the notice only offers a local report.
var DefaultGatewayURL = "" //nolint:gochecknoglobals // set at link time

// GatewayEnv names the environment variable that replaces the gateway address (local runs and tests).
const GatewayEnv = "OMNIVIEW_INGEST_URL"

const (
	requestTimeout = 20 * time.Second
	maxResponse    = 64 << 10
	// statusClass divides an HTTP status into its class; successClass is 2xx.
	statusClass  = 100
	successClass = 2
)

// errUnauthorized: the gateway did not accept the token.
var errUnauthorized = errors.New("crashsend: gateway refused the token")

// httpStatusError is any other answer that is not 2xx.
type httpStatusError struct {
	status     int
	retryAfter time.Duration
}

func (e *httpStatusError) Error() string {
	return fmt.Sprintf("crashsend: gateway answered %d", e.status)
}

// gateway is the part of the ingest gateway the crash flow uses: POST /v1/register and POST /v1/crash.
type gateway struct {
	base   string
	client *http.Client
}

func newGateway(base string, client *http.Client) *gateway {
	if client == nil {
		client = &http.Client{Timeout: requestTimeout}
	}
	return &gateway{base: strings.TrimRight(base, "/"), client: client}
}

// valid reports whether the base address is an absolute http(s) address.
func (g *gateway) valid() bool {
	u, err := url.Parse(g.base)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}

type registration struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}

// register gets a token for installID.
func (g *gateway) register(ctx context.Context, installID string) (registration, error) {
	body, err := json.Marshal(map[string]string{"install_id": installID})
	if err != nil {
		return registration{}, err
	}
	data, err := g.post(ctx, "/v1/register", "", body)
	if err != nil {
		return registration{}, err
	}
	var reg registration
	if err = json.Unmarshal(data, &reg); err != nil || reg.Token == "" {
		return registration{}, errors.New("crashsend: gateway sent no token")
	}
	return reg, nil
}

// postCrash sends one request body made by [requestBody].
func (g *gateway) postCrash(ctx context.Context, token string, body []byte) error {
	_, err := g.post(ctx, "/v1/crash", token, body)
	return err
}

func (g *gateway) post(ctx context.Context, path, token string, body []byte) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.base+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if token == "" { // a registration
		buildcredential.AddTo(req.Header)
	} else {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, maxResponse))
	switch {
	case resp.StatusCode/statusClass == successClass:
		return data, nil
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, errUnauthorized
	}
	retry, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
	return nil, &httpStatusError{status: resp.StatusCode, retryAfter: time.Duration(retry) * time.Second}
}
