package sent

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	collogpb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricpb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// Target is the ledger the upload transports write, set once the host has its state directory. Until then nothing is recorded.
type Target struct {
	p       atomic.Pointer[Ledger]
	onError atomic.Pointer[func(error)]
}

// Set makes l the ledger the transports write, and onError the receiver of the errors the ledger cannot write through. Nil l stops
// the recording; nil onError drops the errors.
func (t *Target) Set(l *Ledger, onError func(error)) {
	t.p.Store(l)
	if onError == nil {
		t.onError.Store(nil)
		return
	}
	t.onError.Store(&onError)
}

// Ledger returns the current ledger, or nil.
func (t *Target) Ledger() *Ledger { return t.p.Load() }

func (t *Target) report(err error) {
	if f := t.onError.Load(); f != nil {
		(*f)(err)
	}
}

// exportTimeout is the exporters' own default; a client given to an OTLP exporter replaces the one it would build.
const exportTimeout = 10 * time.Second

// NewClient returns the HTTP client an upload exporter of one signal sends with. It behaves as the exporter's own client does, and
// adds one thing: a POST the endpoint answers with 2xx is written to the ledger, from the bytes the request carried. A refused or
// failed request writes nothing. A ledger that cannot write never fails the upload.
//
// The body is OTLP/protobuf (the OTLP exporters) or JSON (the Loki log exporter); either is stored as JSON.
func NewClient(target *Target, signal string) *http.Client {
	base, _ := http.DefaultTransport.(*http.Transport)
	return &http.Client{
		Transport: &transport{base: base.Clone(), target: target, signal: signal},
		Timeout:   exportTimeout,
	}
}

type transport struct {
	base   http.RoundTripper
	target *Target
	signal string
}

func (t *transport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 || req.Method != http.MethodPost || req.GetBody == nil {
		return resp, err
	}
	l := t.target.Ledger()
	if l == nil {
		return resp, nil
	}
	if werr := t.record(l, req); werr != nil {
		t.target.report(werr)
	}
	return resp, nil
}

func (t *transport) record(l *Ledger, req *http.Request) error {
	rc, err := req.GetBody()
	if err != nil {
		return err
	}
	defer rc.Close()
	var r io.Reader = rc
	if req.Header.Get("Content-Encoding") == "gzip" {
		zr, zerr := gzip.NewReader(rc)
		if zerr != nil {
			return zerr
		}
		defer zr.Close()
		r = zr
	}
	raw, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	body, err := toJSON(t.signal, req.Header.Get("Content-Type"), raw)
	if err != nil {
		return err
	}
	return l.Append(t.signal, l.now(), body)
}

// toJSON turns a request body into the JSON the ledger stores: OTLP/protobuf as OTLP/JSON, JSON as it is.
func toJSON(signal, contentType string, raw []byte) ([]byte, error) {
	if strings.HasPrefix(contentType, "application/json") {
		if !json.Valid(raw) {
			return nil, fmt.Errorf("sent ledger: %s payload is not JSON", signal)
		}
		return bytes.TrimSpace(raw), nil
	}
	var msg proto.Message
	switch signal {
	case SignalTraces:
		msg = &coltracepb.ExportTraceServiceRequest{} //nolint:exhaustruct // decoded into
	case SignalMetrics:
		msg = &colmetricpb.ExportMetricsServiceRequest{} //nolint:exhaustruct // decoded into
	case SignalLogs:
		msg = &collogpb.ExportLogsServiceRequest{} //nolint:exhaustruct // decoded into
	default:
		return nil, fmt.Errorf("sent ledger: unknown signal %q", signal)
	}
	if err := proto.Unmarshal(raw, msg); err != nil {
		return nil, fmt.Errorf("sent ledger: %w", err)
	}
	return protojson.Marshal(msg)
}
