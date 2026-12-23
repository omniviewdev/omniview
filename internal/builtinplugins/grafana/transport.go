package grafana

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// requestTimeout is the most that one request to a metrics server takes, whatever its caller allows.
const requestTimeout = 30 * time.Second

// What became of a request, in words that hold neither an address nor anything that a server answered.
var (
	errDenied      = errors.New("grafana: the metrics server refused the credential")
	errUnreachable = errors.New("grafana: the metrics server was not reached")
	errFailed      = errors.New("grafana: the metrics server did not answer the request")
	errCredential  = errors.New("grafana: the credential of the datasource cannot be read")
	errStopped     = errors.New("grafana: the datasource was changed or the plugin stopped")
)

// status is what a frame says of a request that failed.
func status(err error) signals.Status {
	if errors.Is(err, errDenied) || errors.Is(err, errCredential) {
		return signals.StatusDenied
	}
	return signals.StatusFailed
}

// generation is the HTTP client of one saved state of a datasource. A save or a delete retires it, which cancels what
// it has in flight.
type generation struct {
	client *http.Client
	ctx    context.Context //nolint:containedctx // The life of one saved state of a datasource.
	retire context.CancelFunc
}

func newGeneration(lifetime context.Context, roundTripper http.RoundTripper) *generation {
	ctx, cancel := context.WithCancel(lifetime)
	// A redirect would take the credential to another place than the one that the person saved.
	client := &http.Client{Transport: roundTripper, Timeout: requestTimeout, CheckRedirect: func(*http.Request, []*http.Request) error {
		return errors.New("grafana: redirects are not followed")
	}}
	return &generation{client: client, ctx: ctx, retire: func() { cancel(); client.CloseIdleConnections() }}
}

func (g *generation) done() bool { return g.ctx.Err() != nil }

// call is one request to the server of a datasource.
type call struct {
	generation *generation
	target     datasource
	// lease reads the credential of the datasource for this request, and is nil for a request that sends none.
	lease func(context.Context) (credential.Lease, func(), error)
}

// api is the address of a path of the Prometheus HTTP API of the datasource.
func (c call) api(path string) (*url.URL, error) {
	if c.target.kind() == kindGrafana {
		path = "/api/datasources/proxy/uid/" + c.target.value(settingUID) + path
	}
	return c.address(path)
}

func (c call) address(path string) (*url.URL, error) {
	u, err := url.Parse(c.target.value(settingURL))
	if err != nil {
		return nil, errFailed
	}
	u.Path, u.RawPath = strings.TrimRight(u.Path, "/")+path, ""
	return u, nil
}

// send makes one request, with the credential of the datasource read for it, and returns the body of a successful
// answer. A form is sent in the body of a POST. No error holds the address, the body or the credential.
func (c call) send(ctx context.Context, u *url.URL, form url.Values) ([]byte, string, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(c.generation.ctx, cancel)()
	if c.generation.done() {
		return nil, "", errStopped
	}
	method, body := http.MethodGet, io.Reader(nil)
	if form != nil {
		method, body = http.MethodPost, strings.NewReader(form.Encode())
	}
	request, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, "", errFailed
	}
	request.Header.Set("Accept", "application/json")
	if form != nil {
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	token := ""
	if c.lease != nil {
		lease, release, leaseErr := c.lease(ctx)
		if leaseErr != nil {
			return nil, "", errCredential
		}
		defer release()
		secret, readErr := credential.ReadBearer(lease.Material)
		if readErr != nil {
			return nil, "", errCredential
		}
		token = string(secret)
		if username := c.target.value(settingUsername); username != "" {
			request.SetBasicAuth(username, token)
		} else {
			request.Header.Set("Authorization", "Bearer "+token)
		}
	}
	response, err := c.generation.client.Do(request)
	if err != nil {
		return nil, "", errUnreachable
	}
	defer response.Body.Close()
	switch {
	case response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden:
		return nil, "", errDenied
	case response.StatusCode < 200 || response.StatusCode >= 300:
		return nil, "", errFailed
	}
	// One byte more than a response may be, so that a longer one is refused by what reads it.
	data, err := io.ReadAll(io.LimitReader(response.Body, signals.MaxResponseBytes+1))
	if err != nil || len(data) > signals.MaxResponseBytes {
		return nil, "", errFailed
	}
	if c.generation.done() {
		return nil, "", errStopped
	}
	return data, token, nil
}
