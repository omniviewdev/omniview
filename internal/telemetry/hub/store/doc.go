// Package store is the hub's local telemetry store: a bounded, queryable
// record of the traces, metrics and logs the app produced, kept on the user's
// machine and never uploaded (collection architecture §2.7, contract §8).
//
// Layout under the store directory (normally <state>/telemetry/store):
//
//	traces/YYYY-MM-DD.NNN.jsonl[.gz]   one OTLP/JSON ExportTraceServiceRequest per line
//	metrics/YYYY-MM-DD.NNN.jsonl[.gz]  one OTLP/JSON ExportMetricsServiceRequest per line
//	logs/YYYY-MM-DD.NNN.jsonl[.gz]     one OTLP/JSON ExportLogsServiceRequest per line
//
// Days are UTC. NNN numbers the segments of one day. A ".jsonl" file is the
// open segment (or one left open by a crash); a ".jsonl.gz" file is closed.
// Lines follow the OTLP/JSON encoding (hex trace and span ids, enums as
// numbers), so the OpenTelemetry Collector, `zcat | jq` and ovperf's local
// store reader can read them. A reader skips a torn last line.
//
// One writer goroutine drains a bounded queue (4096 records, drop-oldest,
// counted in [Stats]). A segment closes at 4 MiB raw, after 15 minutes, at a
// day change and at [Store.Close], and is gzip'd in the background. Close
// leaves its last segments uncompressed to stay within its deadline; those, and
// any segment left open by a crash, are gzip'd at the next [Open].
//
// Retention: traces and logs 14 days, metrics 30 days, and 200 MiB for the
// whole store, evicting the oldest trace and log segments first, then metrics.
// [Options] holds these defaults. An in-memory index of the last 15 minutes of
// span summaries answers recent span queries without reading files.
package store
