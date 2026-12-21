package fieldgateway

import (
	"bytes"
	"compress/gzip"
	"io"

	logspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	tracespb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/omniviewdev/omniview/internal/telemetry/sent"
)

func requestMessage(signal string) proto.Message {
	switch signal {
	case sent.SignalTraces:
		return new(tracespb.ExportTraceServiceRequest)
	case sent.SignalMetrics:
		return new(metricspb.ExportMetricsServiceRequest)
	default:
		return new(logspb.ExportLogsServiceRequest)
	}
}

// split is the 413 slow path. Cut the first repeated group with at least two entries,
// retaining the entire enclosing resource, scope and metric metadata on both sides.
func split(signal string, body []byte) ([]byte, []byte, bool) {
	const maxDecoded = 16 << 20
	zr, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		return nil, nil, false
	}
	defer zr.Close()
	raw, err := io.ReadAll(io.LimitReader(zr, maxDecoded+1))
	if err != nil || len(raw) > maxDecoded {
		return nil, nil, false
	}
	msg := requestMessage(signal)
	if proto.Unmarshal(raw, msg) != nil {
		return nil, nil, false
	}
	return splitMessage(signal, msg)
}

func splitMessage(signal string, msg proto.Message) ([]byte, []byte, bool) {
	var path []protoreflect.Name
	switch signal {
	case sent.SignalTraces:
		path = []protoreflect.Name{"resource_spans", "scope_spans", "spans"}
	case sent.SignalLogs:
		path = []protoreflect.Name{"resource_logs", "scope_logs", "log_records"}
	case sent.SignalMetrics:
		path = []protoreflect.Name{"resource_metrics", "scope_metrics", "metrics", "data_points"}
	}
	parent := msg.ProtoReflect()
	for _, name := range path {
		if name == "data_points" {
			// A Metric's data oneof selects gauge, sum, histogram, etc.
			data := parent.WhichOneof(parent.Descriptor().Oneofs().ByName("data"))
			if data == nil {
				break
			}
			parent = parent.Get(data).Message()
		}
		field := parent.Descriptor().Fields().ByName(name)
		list := parent.Get(field).List()
		switch list.Len() {
		case 0:
			return nil, nil, false
		case 1:
			parent = list.Get(0).Message()
		default:
			const halves = 2
			mid := list.Len() / halves
			tail := parent.NewField(field).List()
			for i := mid; i < list.Len(); i++ {
				tail.Append(list.Get(i))
			}
			list.Truncate(mid)
			left := compress(msg)
			parent.Set(field, protoreflect.ValueOfList(tail))
			right := compress(msg)
			return left, right, left != nil && right != nil
		}
	}
	return nil, nil, false
}

func compress(msg proto.Message) []byte {
	raw, err := proto.Marshal(msg)
	if err != nil {
		return nil
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err = zw.Write(raw); err != nil || zw.Close() != nil {
		return nil
	}
	return buf.Bytes()
}
