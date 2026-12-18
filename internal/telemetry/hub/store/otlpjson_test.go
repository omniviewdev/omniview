package store

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	collogpb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricpb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// The reference encoder and decoder below are the regexp implementation the store used before
// it scanned for ids by hand. The tests hold the new code to byte-identical output.
var (
	refB64IDField = regexp.MustCompile(`"(traceId|spanId|parentSpanId)":\s*"([A-Za-z0-9+/]*=*)"`)
	refHexIDField = regexp.MustCompile(`"(traceId|spanId|parentSpanId)":\s*"([0-9a-fA-F]*)"`)
)

func refRewriteIDs(raw []byte, re *regexp.Regexp, conv func([]byte) []byte) []byte {
	if !bytes.Contains(raw, []byte(`Id"`)) {
		return raw
	}
	return re.ReplaceAllFunc(raw, func(match []byte) []byte {
		sub := re.FindSubmatchIndex(match)
		value := match[sub[4]:sub[5]]
		repl := conv(value)
		if repl == nil {
			return match
		}
		out := make([]byte, 0, len(match)-len(value)+len(repl))
		out = append(out, match[:sub[4]]...)
		out = append(out, repl...)
		return append(out, match[sub[5]:]...)
	})
}

func refMarshalOTLP(m proto.Message) ([]byte, error) {
	raw, err := protojson.MarshalOptions{UseEnumNumbers: true}.Marshal(m)
	if err != nil {
		return nil, err
	}
	return refRewriteIDs(raw, refB64IDField, func(v []byte) []byte {
		id, decErr := base64.StdEncoding.DecodeString(string(v))
		if decErr != nil {
			return nil
		}
		return []byte(hex.EncodeToString(id))
	}), nil
}

func refUnmarshalOTLP(line []byte, m proto.Message) error {
	line = refRewriteIDs(line, refHexIDField, func(v []byte) []byte {
		if len(v) != 32 && len(v) != 16 {
			return nil
		}
		id, err := hex.DecodeString(string(v))
		if err != nil {
			return nil
		}
		return []byte(base64.StdEncoding.EncodeToString(id))
	})
	return protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(line, m)
}

func strAttr(k, v string) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}}}
}

func idBytes(n int, seed byte) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = seed + byte(i*7)
	}
	return b
}

// trickyStrings holds text that looks like an encoded id field: it must pass through untouched.
func trickyStrings() []string {
	return []string{
		`"traceId":"AAAAAAAAAAAAAAAAAAAAAA=="`,
		`x\"spanId\": \"QUJD\"`,
		`parentSpanId": "QUJD"`,
		"traceId\n\"",
		`Id"`,
	}
}

func tracesMsg(spans int) *coltracepb.ExportTraceServiceRequest {
	var ss []*tracepb.Span
	for i := 0; i < spans; i++ {
		s := &tracepb.Span{
			TraceId: idBytes(16, byte(i)), SpanId: idBytes(8, byte(i+1)), Name: "resource.get",
			Kind: tracepb.Span_SPAN_KIND_SERVER, StartTimeUnixNano: 1700000000000000000, EndTimeUnixNano: 1700000000005000000,
			Attributes: []*commonpb.KeyValue{
				strAttr("omniview.op.domain", "resource"), strAttr("omniview.outcome", "success"),
				strAttr("omniview.resource.kind_class", "core"), strAttr("omniview.count_bucket", "2-10"),
				strAttr("omniview.connection.ref", "9f2c4be01a7d3e55"),
			},
			Status: &tracepb.Status{Code: tracepb.Status_STATUS_CODE_OK},
		}
		if i%2 == 1 {
			s.ParentSpanId = idBytes(8, byte(i+9))
		}
		if i%5 == 0 {
			s.Attributes = append(s.Attributes, strAttr("note", trickyStrings()[i%len(trickyStrings())]))
			s.Status = &tracepb.Status{Code: tracepb.Status_STATUS_CODE_ERROR, Message: trickyStrings()[(i+1)%len(trickyStrings())]}
		}
		ss = append(ss, s)
	}
	return &coltracepb.ExportTraceServiceRequest{ResourceSpans: []*tracepb.ResourceSpans{{
		Resource:   protoResource(),
		ScopeSpans: []*tracepb.ScopeSpans{{Spans: ss}},
	}}}
}

func logsMsg(n int) *collogpb.ExportLogsServiceRequest {
	var rs []*logspb.LogRecord
	for i := 0; i < n; i++ {
		r := &logspb.LogRecord{
			TimeUnixNano: 1700000000000000000, SeverityNumber: logspb.SeverityNumber_SEVERITY_NUMBER_ERROR,
			Body:       &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: trickyStrings()[i%len(trickyStrings())]}},
			Attributes: []*commonpb.KeyValue{strAttr("event", "plugin.crash")},
		}
		if i%2 == 0 {
			r.TraceId, r.SpanId = idBytes(16, byte(i)), idBytes(8, byte(i))
		}
		rs = append(rs, r)
	}
	return &collogpb.ExportLogsServiceRequest{ResourceLogs: []*logspb.ResourceLogs{{
		Resource: protoResource(), ScopeLogs: []*logspb.ScopeLogs{{LogRecords: rs}},
	}}}
}

func metricsMsg(n int) *colmetricpb.ExportMetricsServiceRequest {
	var ms []*metricspb.Metric
	for i := 0; i < n; i++ {
		ms = append(ms, &metricspb.Metric{Name: "omniview.rpc.duration", Data: &metricspb.Metric_Sum{Sum: &metricspb.Sum{
			AggregationTemporality: metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA,
			DataPoints: []*metricspb.NumberDataPoint{{
				Attributes: []*commonpb.KeyValue{strAttr("outcome", "success")}, TimeUnixNano: 1700000000000000000,
				Value: &metricspb.NumberDataPoint_AsInt{AsInt: int64(i)},
				Exemplars: []*metricspb.Exemplar{{
					TraceId: idBytes(16, byte(i)), SpanId: idBytes(8, byte(i)), TimeUnixNano: 1700000000000000000,
					Value: &metricspb.Exemplar_AsInt{AsInt: 3},
				}},
			}},
		}}})
	}
	return &colmetricpb.ExportMetricsServiceRequest{ResourceMetrics: []*metricspb.ResourceMetrics{{
		Resource: protoResource(), ScopeMetrics: []*metricspb.ScopeMetrics{{Metrics: ms}},
	}}}
}

func TestMarshalOTLPMatchesReference(t *testing.T) {
	cases := map[string]proto.Message{
		"traces":        tracesMsg(12),
		"traces empty":  &coltracepb.ExportTraceServiceRequest{},
		"traces no ids": &coltracepb.ExportTraceServiceRequest{ResourceSpans: []*tracepb.ResourceSpans{{ScopeSpans: []*tracepb.ScopeSpans{{Spans: []*tracepb.Span{{Name: "x"}}}}}}},
		"logs":          logsMsg(8),
		"metrics":       metricsMsg(6),
	}
	for name, msg := range cases {
		want, err := refMarshalOTLP(msg)
		require.NoError(t, err, name)
		got, err := marshalOTLP(msg)
		require.NoError(t, err, name)
		require.Equal(t, string(want), string(got), name)
		// A second call reuses pooled buffers and must not change the result.
		again, err := marshalOTLP(msg)
		require.NoError(t, err, name)
		require.Equal(t, string(want), string(again), name)
	}
}

func TestMarshalOTLPResultIsIndependentOfPool(t *testing.T) {
	first, err := marshalOTLP(tracesMsg(3))
	require.NoError(t, err)
	keep := string(first)
	for i := 0; i < 8; i++ {
		_, err = marshalOTLP(tracesMsg(20))
		require.NoError(t, err)
	}
	require.Equal(t, keep, string(first))
}

func TestRewriteIDsMatchesReference(t *testing.T) {
	traceHex, spanHex := strings.Repeat("ab", 16), strings.Repeat("0F", 8)
	lines := []string{
		`{"traceId":"` + traceHex + `","spanId":"` + spanHex + `","parentSpanId":""}`,
		`{"traceId": "` + traceHex + `", "spanId":	"` + spanHex + `"}`,
		`{"traceId" : "` + traceHex + `"}`,                        // space before the colon: no match
		`{"traceId":"abc"}`,                                       // wrong length: kept
		`{"traceId":"` + strings.Repeat("zz", 16) + `"}`,          // not hex: kept
		`{"traceId":"` + traceHex + `}`,                           // unterminated
		`{"spanId":"` + spanHex + `","spanId":"` + spanHex + `"}`, // adjacent matches
		`{"body":"\"traceId\":\"` + traceHex + `\""}`,             // escaped quotes: no match
		`{"notTraceId":"` + traceHex + `"}`,                       // longer key: no match
		`{"xparentSpanId":"` + spanHex + `","parentSpanId":"` + spanHex + `"}`,
		`{"traceId":"QUJDREVGR0hJSktMTU5PUA==","spanId":"QUJDREVGR0g="}`, // base64 input
		`{"traceId":"","spanId":""}`,
		`Id"`, `"traceId":`, `"traceId":"`, ``,
	}
	for _, line := range lines {
		wantMsg, gotMsg := &tracepb.Span{}, &tracepb.Span{}
		wantErr := refUnmarshalOTLP([]byte(line), wantMsg)
		gotErr := unmarshalOTLP([]byte(line), gotMsg)
		require.Equal(t, wantErr == nil, gotErr == nil, line)
		if wantErr == nil {
			require.True(t, proto.Equal(wantMsg, gotMsg), line)
		}
		// The rewrite itself, for both directions, on arbitrary text.
		require.Equal(t, string(refRewriteIDs([]byte(line), refHexIDField, hexToB64)), string(rewriteIDs([]byte(line), false)), line)
		require.Equal(t, string(refRewriteIDs([]byte(line), refB64IDField, b64ToHex)), string(rewriteIDs([]byte(line), true)), line)
	}
}

func hexToB64(v []byte) []byte {
	if len(v) != 32 && len(v) != 16 {
		return nil
	}
	id, err := hex.DecodeString(string(v))
	if err != nil {
		return nil
	}
	return []byte(base64.StdEncoding.EncodeToString(id))
}

func b64ToHex(v []byte) []byte {
	id, err := base64.StdEncoding.DecodeString(string(v))
	if err != nil {
		return nil
	}
	return []byte(hex.EncodeToString(id))
}

func TestUnmarshalOTLPRoundTrip(t *testing.T) {
	for _, msg := range []proto.Message{tracesMsg(10), logsMsg(6), metricsMsg(4)} {
		line, err := marshalOTLP(msg)
		require.NoError(t, err)
		back := msg.ProtoReflect().New().Interface()
		require.NoError(t, unmarshalOTLP(line, back))
		require.True(t, proto.Equal(msg, back))
	}
}

func BenchmarkMarshalOTLPTraces(b *testing.B) {
	msg := tracesMsg(32)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := marshalOTLP(msg); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMarshalOTLPTraces1(b *testing.B) {
	msg := tracesMsg(1)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := marshalOTLP(msg); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMarshalOTLPLogs(b *testing.B) {
	msg := logsMsg(32)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := marshalOTLP(msg); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMarshalOTLPMetrics(b *testing.B) {
	msg := metricsMsg(32)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := marshalOTLP(msg); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkUnmarshalOTLPTraces(b *testing.B) {
	line, err := marshalOTLP(tracesMsg(32))
	require.NoError(b, err)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if unmarshalErr := unmarshalOTLP(line, &coltracepb.ExportTraceServiceRequest{}); unmarshalErr != nil {
			b.Fatal(unmarshalErr)
		}
	}
}
