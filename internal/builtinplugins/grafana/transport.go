package grafana

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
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
	errDeadline    = errors.New("grafana: the metrics server did not answer in time")
	errRefused     = errors.New("grafana: the metrics server refused the query")
	errTooLarge    = errors.New("grafana: the answer of the metrics server is larger than a response may be")
	errFailed      = errors.New("grafana: the metrics server did not answer the request")
	errServer      = errors.New("grafana: the metrics server failed")
	errCredential  = errors.New("grafana: the credential of the datasource cannot be read")
	errStopped     = errors.New("grafana: the datasource was changed or the plugin stopped")
	errRedirect    = errors.New("grafana: redirects are not followed")

	// What a test tells apart, each of which a read takes for the kind that it wraps.
	errForbidden = fmt.Errorf("grafana: the metrics server does not allow the read: %w", errDenied)
	errNotAPI    = fmt.Errorf("grafana: what answered is not the metrics API: %w", errFailed)
	errNotFound  = fmt.Errorf("grafana: there is nothing at the address: %w", errNotAPI)

	// A server whose certificate is not trusted answered nothing that is read, as one that was not reached.
	errUntrusted = fmt.Errorf("grafana: the certificate of the metrics server is not trusted: %w", errUnreachable)
	errWrongName = fmt.Errorf("grafana: the certificate of the metrics server is for another name: %w", errUnreachable)
	errExpired   = fmt.Errorf("grafana: the certificate of the metrics server is out of its time: %w", errUnreachable)

	// The name of the address cannot be resolved, and its machine takes no connection.
	errNoName         = fmt.Errorf("grafana: the name of the metrics server is not known: %w", errUnreachable)
	errConnectRefused = fmt.Errorf("grafana: the machine of the metrics server refuses the connection: %w", errUnreachable)
	// A quota or a limit of the rate of requests is reached.
	errLimited = fmt.Errorf("grafana: the metrics server takes no more requests for now: %w", errFailed)
)

// errWSAConnectionRefused is the number of a refused connection on Windows, where syscall.ECONNREFUSED is another.
const errWSAConnectionRefused = syscall.Errno(10061)

// unconnected says why no connection was made, where that is the name or the machine of the address, and nil for an
// error of another kind, as one of a proxy of the environment is.
func unconnected(err error) error {
	var op *net.OpError
	var name *net.DNSError
	switch {
	case errors.As(err, &op) && op.Op == "proxyconnect":
		return nil
	case errors.As(err, &name) && name.IsNotFound:
		return errNoName
	case errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, errWSAConnectionRefused):
		return errConnectRefused
	}
	return nil
}

// untrusted says what is wrong with the certificate that a handshake refused, and nil for an error of another kind.
func untrusted(err error) error {
	var refused *tls.CertificateVerificationError
	var name x509.HostnameError
	var invalid x509.CertificateInvalidError
	switch {
	case !errors.As(err, &refused):
		return nil
	case errors.As(err, &name):
		return errWrongName
	case errors.As(err, &invalid) && invalid.Reason == x509.Expired:
		return errExpired
	}
	return errUntrusted
}

// status is what a frame says of a request that failed. A query that the server refused is one that is wrong, and is not
// said to have failed as a source that answers nothing that can be read is.
func status(err error) signals.Status {
	switch {
	case errors.Is(err, errDenied), errors.Is(err, errCredential):
		return signals.StatusDenied
	case errors.Is(err, errRefused):
		return signals.StatusInvalidContext
	}
	return signals.StatusFailed
}

// unheard says whether a failure of a request is one of a server that did not answer it: it was not reached, was not
// read in time, failed, answered what is no answer of the API, or was not asked for want of the credential. An answer that
// is larger than a response may be is one of them too, so that it is asked for in parts.
func unheard(err error) bool {
	for _, kind := range []error{errDeadline, errUnreachable, errServer, errFailed, errCredential, errTooLarge} {
		if errors.Is(err, kind) {
			return true
		}
	}
	return false
}

// silence is the error of a read of which nothing was answered, of the kind of its first failure. A failure that has no
// kind is the server's or the plugin's, which the SDK says of an error that it does not know.
func silence(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, errDeadline):
		return signals.DeadlineExceeded(err)
	case errors.Is(err, errUnreachable):
		return signals.Unavailable(err)
	case errors.Is(err, errTooLarge):
		return signals.TooLarge(err)
	case errors.Is(err, errCredential):
		markUnreadable(ctx)
	}
	return err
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
		return errRedirect
	}}
	return &generation{client: client, ctx: ctx, retire: func() { cancel(); client.CloseIdleConnections() }}
}

func (g *generation) done() bool { return g.ctx.Err() != nil }

// leaser reads a credential for a request to the URL.
type leaser func(context.Context, *url.URL) (credential.Lease, func(), error)

// call is one request to the server of a datasource.
type call struct {
	generation *generation
	target     datasource
	// lease reads the credential of the datasource for this request, and is nil for a request that sends none.
	lease leaser
	// verbatim is true where the answer is shown as it is, which may then hold no credential of any kind.
	verbatim bool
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

// isError says whether a body is an error answer of the Prometheus HTTP API.
func isError(body io.Reader) bool {
	var answer struct {
		Status string `json:"status"`
	}
	return json.NewDecoder(io.LimitReader(body, signals.MaxResponseBytes)).Decode(&answer) == nil && answer.Status == "error"
}

// maxRefusalBytes is the most of a refusal that is read to tell whose it is.
const maxRefusalBytes = 64 << 10

// refusedByAPI says whether a body is a refusal as the API writes one: a JSON object whose status is that of an error,
// or, of a Grafana, one with a message. A gateway in front of another server writes a message too.
func refusedByAPI(body io.Reader, grafana bool) bool {
	var answer struct {
		Status  any    `json:"status"`
		Message string `json:"message"`
	}
	return json.NewDecoder(io.LimitReader(body, maxRefusalBytes)).Decode(&answer) == nil &&
		(answer.Status == "error" || grafana && answer.Message != "")
}

// authorize puts the credential of the datasource on the request, read for it, and returns the token and what gives the
// lease back. A request of a datasource with no slot carries none.
func (c call) authorize(ctx context.Context, request *http.Request) (string, func(), error) {
	if c.lease == nil {
		return "", func() {}, nil
	}
	lease, release, err := c.lease(ctx, request.URL)
	if err != nil {
		return "", nil, errCredential
	}
	secret, err := credential.ReadBearer(lease.Material)
	if err != nil {
		release()
		return "", nil, errCredential
	}
	token := string(secret)
	if username := c.target.value(settingUsername); username != "" {
		request.SetBasicAuth(username, token)
	} else {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	return token, release, nil
}

// send makes one request, with the credential of the datasource read for it, and returns the body of a successful
// answer. A form is sent in the body of a POST. An answer that writes the token back is refused. No error holds the
// address, the body or the credential. errUnreachable is one of a server that gave no answer while the caller still
// waited, and errDeadline one that had not answered when the caller's time was up.
func (c call) send(ctx context.Context, u *url.URL, form url.Values) ([]byte, error) {
	caller := ctx
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(c.generation.ctx, cancel)()
	if c.generation.done() {
		return nil, errStopped
	}
	method, body := http.MethodGet, io.Reader(nil)
	if form != nil {
		method, body = http.MethodPost, strings.NewReader(form.Encode())
	}
	request, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, errFailed
	}
	request.Header.Set("Accept", "application/json")
	if form != nil {
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	late := func() bool { return errors.Is(caller.Err(), context.DeadlineExceeded) }
	token, release, err := c.authorize(ctx, request)
	if err != nil {
		if late() {
			return nil, errDeadline
		}
		return nil, err
	}
	defer release()
	response, err := c.generation.client.Do(request)
	switch {
	case err != nil && late():
		return nil, errDeadline
	case err != nil && c.generation.done():
		return nil, errStopped
	// A redirect is an answer of a server that was reached.
	case errors.Is(err, errRedirect):
		return nil, errNotAPI
	case err != nil && caller.Err() == nil:
		if refused := untrusted(err); refused != nil {
			return nil, refused
		}
		// A server that speaks plain HTTP at an https address did answer, and not as the address says.
		if errors.Is(err, http.ErrSchemeMismatch) {
			return nil, errNotAPI
		}
		if refused := unconnected(err); refused != nil {
			return nil, refused
		}
		return nil, errUnreachable
	case err != nil:
		return nil, errFailed
	}
	defer response.Body.Close()
	switch {
	case response.StatusCode == http.StatusUnauthorized:
		return nil, errDenied
	// A proxy that blocks, or that serves its sign-in page, answers 403 too: only the API's own answer says that the
	// server knows who asks and does not let them read.
	case response.StatusCode == http.StatusForbidden && refusedByAPI(response.Body, c.target.kind() == kindGrafana):
		return nil, errForbidden
	case response.StatusCode == http.StatusForbidden:
		return nil, errNotAPI
	case response.StatusCode == http.StatusNotFound:
		return nil, errNotFound
	case response.StatusCode == http.StatusProxyAuthRequired:
		return nil, errNotAPI
	case response.StatusCode >= http.StatusInternalServerError:
		return nil, errServer
	// What the Prometheus API answers a query that is wrong with, in an error of its own: anything else that answers so, as
	// a server of HTTPS asked in plain HTTP does, is no refusal of a query.
	case (response.StatusCode == http.StatusBadRequest || response.StatusCode == http.StatusUnprocessableEntity) && isError(response.Body):
		return nil, errRefused
	// A Grafana before 9 answers the path of a data source by its UID with a 400 of its own.
	case response.StatusCode == http.StatusBadRequest && c.target.kind() == kindGrafana:
		return nil, errNotFound
	case response.StatusCode == http.StatusTooManyRequests:
		return nil, errLimited
	case response.StatusCode < 200 || response.StatusCode >= 300:
		return nil, errFailed
	}
	// One byte more than a response may be, so that a longer one is refused by what reads it.
	data, err := io.ReadAll(io.LimitReader(response.Body, signals.MaxResponseBytes+1))
	// A password may be a word that a series holds, so only the echo of a bearer token fails a read; what is shown as it
	// is refuses both.
	secret := token != "" && (c.verbatim || c.target.value(settingUsername) == "")
	switch {
	case err != nil && late():
		return nil, errDeadline
	case err != nil:
		return nil, errFailed
	case len(data) > signals.MaxResponseBytes:
		return nil, errTooLarge
	case secret && bytes.Contains(data, []byte(token)):
		return nil, errFailed
	}
	if c.generation.done() {
		return nil, errStopped
	}
	return data, nil
}
