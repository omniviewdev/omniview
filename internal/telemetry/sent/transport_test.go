package sent

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

func traceBody(t *testing.T, name string) []byte {
	t.Helper()
	b, err := proto.Marshal(&coltracepb.ExportTraceServiceRequest{ResourceSpans: []*tracepb.ResourceSpans{{
		Resource:   &resourcepb.Resource{Attributes: []*commonpb.KeyValue{{Key: "service.name", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "omniview"}}}}},
		ScopeSpans: []*tracepb.ScopeSpans{{Spans: []*tracepb.Span{{Name: name}}}},
	}}})
	require.NoError(t, err)
	return b
}

func post(t *testing.T, c *http.Client, url, contentType, encoding string, body []byte) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", contentType)
	if encoding != "" {
		req.Header.Set("Content-Encoding", encoding)
	}
	resp, err := c.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

func TestOnlyAcceptedPayloadsAreRecorded(t *testing.T) {
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	var target Target
	var failures []error
	target.Set(New(dir), func(err error) { failures = append(failures, err) })
	client := NewClient(&target, SignalTraces)

	require.Equal(t, 200, post(t, client, srv.URL, "application/x-protobuf", "", traceBody(t, "accepted")))
	status = http.StatusBadRequest
	require.Equal(t, 400, post(t, client, srv.URL, "application/x-protobuf", "", traceBody(t, "refused")))
	status = http.StatusInternalServerError
	require.Equal(t, 500, post(t, client, srv.URL, "application/x-protobuf", "", traceBody(t, "failed")))
	status = http.StatusNoContent
	var zipped bytes.Buffer
	zw := gzip.NewWriter(&zipped)
	_, _ = zw.Write(traceBody(t, "gzipped"))
	require.NoError(t, zw.Close())
	require.Equal(t, 204, post(t, client, srv.URL, "application/x-protobuf", "gzip", zipped.Bytes()))
	require.Empty(t, failures)

	got, err := Read(dir, Query{}, 0)
	require.NoError(t, err)
	require.Len(t, got, 2)
	require.Equal(t, SignalTraces, got[0].Signal)
	require.Contains(t, string(got[0].Body), `"accepted"`)
	require.Contains(t, string(got[0].Body), `"omniview"`)
	require.Contains(t, string(got[1].Body), `"gzipped"`)
	for _, e := range got {
		require.NotContains(t, string(e.Body), "refused")
		require.NotContains(t, string(e.Body), "failed")
	}
}

func TestJSONBodiesAreStoredAsTheyWere(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	var target Target
	var failures int
	target.Set(New(dir), func(error) { failures++ })
	client := NewClient(&target, SignalLogs)
	require.Equal(t, 200, post(t, client, srv.URL, "application/json", "", []byte(`{"streams":[]}`)))
	// A body that is not JSON is not recorded, is reported, and does not fail the upload.
	require.Equal(t, 200, post(t, client, srv.URL, "application/json", "", []byte(`not json`)))
	require.Equal(t, 1, failures)
	got, err := Read(dir, Query{}, 0)
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.JSONEq(t, `{"streams":[]}`, string(got[0].Body))
}

func TestNoLedgerRecordsNothing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(srv.Close)
	var target Target
	client := NewClient(&target, SignalTraces)
	require.Equal(t, 200, post(t, client, srv.URL, "application/x-protobuf", "", traceBody(t, "x")))
}
