//go:build unix

package telemetry

import (
	"context"
	"encoding/json"
	"fmt"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// benchEnvelopes builds n envelopes of perBatch spans each (the page flushes at 200 records),
// every span in a trace of its own, shaped like the runtime's resource call spans.
func benchEnvelopes(b *testing.B, n, perBatch int, status string) []string {
	b.Helper()
	out := make([]string, n)
	end := nowMs()
	for i := range n {
		records := make([]map[string]any, perBatch)
		for j := range perBatch {
			records[j] = map[string]any{
				"kind": "span", "name": "frontend.resource.call",
				"traceId": fmt.Sprintf("%016x%016x", i+1, j+1), "spanId": fmt.Sprintf("%016x", j+1),
				"startMs": end - 12.5, "endMs": end, "status": status,
				"attrs": map[string]any{
					"operation": "enumerate", "plugin_id": "kubernetes", "outcome": "success", "error_class": "none",
				},
				"local": map[string]any{"resource_type": "core::v1::Pod"},
			}
		}
		payload, err := json.Marshal(map[string]any{"v": 1, "seq": i + 1, "sentAtMs": end, "dropped": 0, "records": records})
		require.NoError(b, err)
		out[i] = string(payload)
	}
	return out
}

func cpuTime() time.Duration {
	var ru syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &ru)
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}

// BenchmarkIngestFrontend measures host CPU per span for batched ingest (plan 04 E2.1: at most
// 15 µs per span). cpu-µs/span is process CPU (every goroutine: the store writer and the batch
// processors too) divided by the spans ingested, including the flush of the store at the end.
//
//   - ok: spans that end well, at level local: aggregated, then held by the sampler and mostly
//     not stored (the common case);
//   - error: every span failed: each is promoted and written to the store, and at level all
//     also goes through the upload selector and the upload policy (the worst case).
func BenchmarkIngestFrontend(b *testing.B) {
	const perBatch = 200
	for _, c := range []struct {
		name   string
		status string
		cfg    Config
	}{
		{"ok/local", "ok", Config{UserLevel: privacy.LevelLocal}},
		{"error/local", "error", Config{UserLevel: privacy.LevelLocal}},
		{"error/all", "error", uploadingConfig()},
	} {
		b.Run(c.name, func(b *testing.B) {
			svc, _ := startHubService(b, c.cfg)
			binding := NewTelemetryBinding(svc)
			envs := benchEnvelopes(b, 64, perBatch, c.status)
			b.ReportAllocs()
			b.ResetTimer()
			cpu0 := cpuTime()
			for i := range b.N {
				if err := binding.IngestFrontend(envs[i%len(envs)]); err != nil {
					b.Fatal(err)
				}
			}
			if err := svc.Hub().Flush(context.Background()); err != nil {
				b.Fatal(err)
			}
			cpu := cpuTime() - cpu0
			b.StopTimer()
			spans := float64(b.N * perBatch)
			b.ReportMetric(float64(cpu.Microseconds())/spans, "cpu-µs/span")
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/spans/1000, "wall-µs/span")
			if st := svc.Hub().Status(); len(st.Rejected) > 0 {
				b.Fatalf("rejected: %v", st.Rejected)
			}
		})
	}
}
