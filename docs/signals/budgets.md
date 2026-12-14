# Signals budgets: the baselines S0 records

The performance budgets of the telemetry frame plan ("09 Telemetry frame implementation plan", section "Performance
budgets") are targets for the signals code. This page records what the code does **today**, so that no path gets
slower and so that "at or better than logs v2" has a number to be compared with. It claims no budget is met or missed.

**Every number on this page is a local approximation, 2-CPU container on Apple arm64, to be re-recorded on the CI runner
class.** Where the page cannot give a number it says so and why. Nothing here was guessed.

## How the numbers were taken

| | |
|---|---|
| Machine | Apple arm64 laptop; Docker container `ci2-linux-arm64:latest` (Go 1.27.4 linux/arm64), `--cpus 2 --memory 12g`, `GOMAXPROCS=2`, one measurement at a time under the machine's benchmark lock. |
| Commits | omniview `main` at `cc4ef4617`; plugin-sdk `main` at `220cc97`; each with the S0 benchmark files of branch `roadmap/s0` on top (the benchmarks are the only change to the code measured). |
| Rows that run in the nightly style | `-test.short -test.count=5 -test.benchtime=500ms -test.benchmem -test.cpu=2`. The table gives the **median of five** and the **spread**, (max − min) / median. |
| Scenario and end-to-end rows | `-test.benchtime=1x`: one run of a whole scenario, shown as `n=1`. A single run has no spread; read it as one observation. |
| Backend | In-process fakes for plugins, Kubernetes and Prometheus; the end-to-end rows use the real SDK log manager, a real gRPC connection over a unix socket and the real host controller, with a window that records what the host emitted (no webview). |
| Windows | Wails v3.1.0 cost per window is modelled with `application.CustomEvent.ToJSON()` on the payload, once per open window, plus a copy of the bytes. The webview itself is not in any Go row. |

How noisy the machine was: **74 of the 93 five-sample rows below have a spread over 10%, 52 over 20% and 35 over 30%.**
The benchmark lock serialised the benchmarks, not the other work on the machine, and the spread says it was not quiet
[inference]. Two runs of `BenchmarkThroughput/plain-120B` on the same code gave 529 and 357 ns/line. A comparison
between two numbers on this page that differ by less than the spread of either is not a difference. The numbers that
mean most are the ones that do not depend on timing: bytes, allocations, counts, dropped lines.

## The plan's budgets table, row by row

"Today" is the code S0 measured. The "≤" values in the plan are the signals budgets and are not repeated here.

| Plan row | Baseline today | Where it is measured |
|----------|----------------|----------------------|
| Go frame build and validate, 10,000-point series | **Not measurable**: no frame type exists (S1 builds it). | n/a |
| Proto size, series | Legacy per-point wire size, 10,000 points: **19 B/point** with times on whole seconds and no labels, **24 B/point** with millisecond times, **67 B/point** with millisecond times and two labels on every point. Finite window series: 19 and 24 B/point. | `plugin-sdk` `pkg/v1/metric` `BenchmarkSeriesProto` (table "SDK series proto") |
| promql decode, 10,000 points | Grafana builtin's decoder: median 7.03 ms, 703 ns/point, 54 MB/s, 63,330 allocs (spread 44%). The Kubernetes plugin's own Prometheus decoder (a second one) is in the read-only plugin repository and was not benchmarked. | `internal/builtinplugins/grafana` `BenchmarkPrometheusDecode`, `BenchmarkPrometheusRange` |
| Window JSON, 10,000-point on-grid series | Today's finite window as JSON on a regular grid: **578.6 KiB** (59.25 B/point), encoded in 1.73 ms (spread 64%). The parse into columns is a browser row and was **not measured** (see "Browser rows"). | `backend/pkg/plugin/metric` `BenchmarkFiniteWindowJSON/grid` |
| Window JSON, 10,000-point irregular series | **616.5 KiB** (63.13 B/point), encoded in 2.52 ms (spread 38%). | `BenchmarkFiniteWindowJSON/irregular` |
| Hub query, cache hit | There is no hub. Today's finite coordinator on a cache hit: 191 µs for 1 target (spread 51%), 21.6 ms for 256 targets (spread 78%). The window round trip through the desktop adapter: **not measured** (no adapter exists; the Wails round trip is a browser row). | `BenchmarkFiniteQuery/targets=N/cache-hit` |
| Hub overhead on an uncached query | Coordinator, zero-latency fake provider, request to answer: 51.7 ms for 1 target, 90.3 ms for 256 targets. 25 ms of each is the coordinator's coalescing window, so 26.7 ms and 65.3 ms are above it. The remainder was not split between waits the coordinator chooses and work it does. | `BenchmarkFiniteQuery/targets=N/uncached` (hand-run: it sleeps) |
| Coalescing and provider starts | Constants in `backend/pkg/plugin/metric/finite_coordinator.go`, read from the code and **not measured**: 25 ms coalescing window, 512 interests, 4 jobs, 4 MiB cache, one provider start per 250 ms, 30 s cache lifetime. The ported tests of S3 are the check. | code |
| k8s native metrics | **Not measured**: the Kubernetes plugin is a separate repository (read-only here) and has no benchmark for it. | n/a |
| Logs, every path | The comparison suite below, every row built; logs v2 recorded on each. One line every 500 ms (2 lines/s): p95 **123 ms**, p50 86 ms, p99 191 ms (n=1). | "The logs comparison suite" |
| Window taking in a logs payload | **Not measured**: needs a browser (Playwright trace on a 10,000-line burst). Not run in S0. | Browser rows |
| TimeSeriesChart, 10 series of 1,000 points | **Not measurable**: the kit has no chart. | n/a |
| Table metric cells | **Not re-measured**: MNR-T10, T11 and D10 stand as written in `docs/ui-next/optimisations.md`; the scroll trace needs a browser. | Browser rows |
| Events list | **Not measurable**: no events list exists to mount. | n/a |
| Logs view | **Not re-measured**: MNR-L1 to L6 are the hand-run matrix in `bench/log` (see its README); it takes about 90 minutes and a browser. | Browser rows |
| Window memory | Logs in the window: **not measured** (runtime ingest and `bench/log` B4 need a browser). The host's own table of a session's sources, for scale: 872 B/row at 2,000 rows, 745 B/row at 20,000 rows (n=1). Metrics and events memory: not measurable, the views do not exist. | table "Host scenarios" |
| Check binding read | **Not measurable**: no binding exists. | n/a |
| Agent result | Today's `<plugin>_resource_telemetry` results, as an agent receives them: events 13,191 B at limit 50 and 66.9 kB at limit 256; health 533 B; metrics 78.5 kB for 1,000 points and 782.5 kB for 9,999 points; logs 56.3 kB for 200 lines and 1.40 MB for 5,000 lines. All of these but health and events at limit 50 are over 32 KiB. | `internal/mcprelay` `BenchmarkTelemetryTool` (`result-B`) |

## The nightly run

S0 adds **no row to `scripts/ci/action-benchmarks.sh`**. The nightly paired run samples every listed row at the pinned
baseline too (`BASELINE_HOST_SHA` in `.github/workflows/pr.yml`, a commit that has none of these benchmarks), so a row
listed now would fail the nightly with "got 0 samples" until the pin moves. The plugin-sdk rows cannot be listed at all
until a plugin-sdk release that carries them is the one the host's `go.mod` pins. The rows are ready to paste in
"Rows for the nightly run" below, for one later change that bumps the pin and adds them together.

What S0 did add to the gate is inert until then: `scripts/ci/action-budgets.mjs` holds logs rows (the `logsv2` package,
the plugin-sdk `pkg/v2/logs` package and the telemetry tool's logs operation) to **no regression at all**: a logs row
fails when its candidate median is slower and the five samples are slower than the baseline's at p < 0.05 (exact
two-sided Mann-Whitney test, the test benchstat applies), whatever the size of the change, besides the +10% every row is
held to. Because the five-and-five test gives a false alarm on about one run in forty for each row when the code
under test differs, and about sixty logs rows are listed, expect a spurious failure on most nights in which a logs
package changed. Whether to keep p < 0.05 for every row, to require the failure on two nights, or to take the gate's
rows from the quiet ones, is for Joshua [open question].

Rows the nightly run cannot take, run by hand with `scripts/signals/logs-compare.sh` (see "Hand-run rows").

## The logs comparison suite

Rows are grouped as the plan's "Comparison suite" lists them. "N" is the nightly candidate (listed in "Rows for the
nightly run"); "H" is hand-run. Tables of every measured row follow this one.

| Suite row | Benchmark | Run | Result |
|-----------|-----------|-----|--------|
| SDK follow, 1 / 20 / 100 sources, read of 1 or 100 lines | SDK `BenchmarkFollow` (input built before the timer starts: the old `BenchmarkFollow100Sources` timed it) | N | 0.46 to 7.3 million lines/s; 856 to 2,150 cpu-ns/line with 1-line reads, 244 to 394 with 100-line reads; 272 to 299 B/line; 1.2 allocs/line (100-line reads), 3.2 (1-line reads) |
| Reader pieces: line scan, timestamp split | SDK `BenchmarkScanLines`, `BenchmarkSplitTimestamp` | N | scan 55 to 60 ns/line at 120 to 167 B, 283 ns at 4 KB; split 30 to 38 ns (4 ns with no timestamp), 0 allocs |
| Reader pieces: severity detection | none | n/a | **Not measurable**: `DetectSeverity` does not exist (S2 builds it; question 5 is with Joshua). |
| Wire: convert, marshal, unmarshal, convert back | SDK `BenchmarkWire` | N | 139 B/line on the wire for 120-byte lines, 187 B for 167-byte JSON lines; unmarshal 236 allocs per 100-line batch |
| Host to window: encode, one and three windows | host `BenchmarkHostToWindow`, `BenchmarkWindowAppend`, `BenchmarkThroughput` | N | 100 plain lines: 18.1 kB host JSON, 19.4 kB at the window, so **every 100-line payload is over Wails' 8 KiB inline limit** and travels by the parked-payload fetch; three windows cost 1.8 to 2.2 times one |
| End to end, 1k / 10k / 50k lines/s, 1 and 20 sources | host `BenchmarkEndToEnd` | H | all six cells sustained their rate with no dropped payload, 50k lines/s included (in this container; the Go side only). p95: 79 / 81 ms at 1k, 35 / 19 ms at 10k, 9.2 / 17.7 ms at 50k (1 / 20 sources). CPU 8 to 31% of one core. |
| Low rate | host `BenchmarkLowRate` | H | one line every 500 ms: p50 86 ms, p95 123 ms (n=1) |
| Stalled window | host `BenchmarkStalledWindow` | H | window takes and acknowledges nothing: the host keeps 256 unacknowledged payloads and drops the rest, about 275,100 of 300,000 lines, with 0.39 MiB of heap and the longest send blocked 25 ms |
| Stalled host | SDK `BenchmarkStalledHost` | H | the SDK holds 4.0 MiB of flow budget per session (3.998 at 20 sources, 3.991 at 100) and the reader has read 3.9 / 8.9 MiB from 20 / 100 sources; heap 6.8 / 13.1 MiB |
| Idle cost | SDK `BenchmarkIdle`, host `BenchmarkIdleSessions` | H | SDK, 100 idle sessions: 22 goroutines per session at 20 sources and 102 at 100 (one per source plus two), about 70 KB of heap per source, 0 timers, 0.008 to 0.011% CPU. Host: 1 goroutine and 1.3 KB of heap per session, 0 timers |
| Runtime ingest | none | n/a | **Not built**: the runtime's `openLogSession` ingest needs the browser bench runner, which S0 could not stand up in the container. A bench for it would join `bench/render`. |
| Kit | none | n/a | **Not re-measured**: the kit's rows are the hand-run `bench/log` matrix, recorded in `docs/ui-next/baseline/2026-11-19-log.md` on other hardware. |
| Long lines | the 4 KB and 1 MiB shapes of every row above | N | for example host to window, one window: 4,170 B/line at 4 KB, 1,049,000 B at 1 MiB; 1.46 ms per 1 MiB line |
| Hidden / background window | none | n/a | **Not built**: needs a browser. |

Extras of the plan:

| Extra | Benchmark | Run | Result |
|-------|-----------|-----|--------|
| Many windows | host `BenchmarkHostToWindow/windows=3` | N | see "Host to window" (three windows cost 1.8 to 2.2 times one) |
| Many sessions on one plugin | SDK `BenchmarkSharedOutput` (4 sessions, 5 sources each, one gRPC output) | H | a consumer that takes 200 µs per payload cuts the other sessions from 1.49 million lines/s to 88 thousand, and 2 ms to 25 thousand (n=1): one slow session slows the rest |
| Reconnect and resume | SDK `BenchmarkResume` | H | replay of 100 or 999 lines: 2 stream openings; 3,000 lines: 3 openings (the replay is capped at 1,000 lines); no repeated line; backoff 1,000 ms (n=1) |
| Long follow with pod churn | SDK `BenchmarkChurn` (2,000 restart or replace cycles) | H | restart: 20 catalog sources, 296 KiB of heap, 2,020 table rows; replace: 1,020 catalog sources, 2,056 KiB (n=1) |
| Multi-source ordering | none | n/a | **Not built**: the merge across sources is the window's; ordering is checked with a browser. |
| Catch-up and view changes | none | n/a | **Not built**: they are window and kit behaviours. |

## Measured rows

Medians of five (`n=1` rows are single runs). `spread` is (max − min) / median. Every row also reports B/op and
allocs/op; other metrics are the custom ones each benchmark reports.

### SDK follow

| row | median | spread | B/op | allocs/op | other metrics (median) |
|-----|--------|--------|------|-----------|------------------------|
| Follow/sources=1/read=1-line | 5.522 ms | 21% | 2.785e+06 | 3.15e+04 | 278.5 B/line, 3.15 allocs/line, 855.8 cpu-ns/line, 1.811e+06 lines/s |
| Follow/sources=1/read=100-line | 1.379 ms | 7% | 2.994e+06 | 1.2e+04 | 299.4 B/line, 1.2 allocs/line, 243.6 cpu-ns/line, 7.252e+06 lines/s |
| Follow/sources=20/read=1-line | 11.98 ms | 63% | 2.734e+06 | 3.167e+04 | 273.4 B/line, 3.167 allocs/line, 1216 cpu-ns/line, 8.35e+05 lines/s |
| Follow/sources=20/read=100-line | 3.464 ms | 88% | 2.922e+06 | 1.2e+04 | 292.2 B/line, 1.2 allocs/line, 393.5 cpu-ns/line, 2.887e+06 lines/s |
| Follow/sources=100/read=1-line | 21.68 ms | 52% | 2.717e+06 | 3.155e+04 | 271.7 B/line, 3.155 allocs/line, 2150 cpu-ns/line, 4.612e+05 lines/s |
| Follow/sources=100/read=100-line | 2.544 ms | 160% | 2.922e+06 | 1.2e+04 | 292.2 B/line, 1.2 allocs/line, 315.7 cpu-ns/line, 3.931e+06 lines/s |

### SDK scan lines

| row | median | spread | B/op | allocs/op | other metrics (median) |
|-----|--------|--------|------|-----------|------------------------|
| ScanLines/plain-120B | 380.2 µs | 9% | 6.558e+04 | 4 | 2758 MB/s, 55.1 ns/line |
| ScanLines/json-167B | 314.2 µs | 13% | 6.558e+04 | 4 | 3338 MB/s, 59.62 ns/line |
| ScanLines/escapes-120B | 390.9 µs | 7% | 6.558e+04 | 4 | 2682 MB/s, 56.66 ns/line |
| ScanLines/4KB | 72.21 µs | 24% | 6.558e+04 | 4 | 1.458e+04 MB/s, 283.2 ns/line |
| ScanLines/1MiB | 456.1 µs | 33% | 4.751e+06 | 14 | 2299 MB/s, 4.561e+05 ns/line |

### SDK split timestamp

| row | median | spread | B/op | allocs/op | other metrics (median) |
|-----|--------|--------|------|-----------|------------------------|
| SplitTimestamp/utc | 30.31 ns | 14% | 0 | 0 | 30.31 ns/line |
| SplitTimestamp/micros | 33.15 ns | 28% | 0 | 0 | 33.15 ns/line |
| SplitTimestamp/nanos | 35.11 ns | 27% | 0 | 0 | 35.11 ns/line |
| SplitTimestamp/offset | 38.26 ns | 26% | 0 | 0 | 38.26 ns/line |
| SplitTimestamp/none | 4.089 ns | 30% | 0 | 0 | 4.089 ns/line |

### SDK wire

| row | median | spread | B/op | allocs/op | other metrics (median) |
|-----|--------|--------|------|-----------|------------------------|
| Wire/convert/plain-120B | 2.48 µs | 68% | 1.091e+04 | 7 | 5611 MB/s, 24.8 ns/line, 139.1 wire-B/line |
| Wire/convert/json-167B | 2.789 µs | 38% | 1.091e+04 | 7 | 6711 MB/s, 27.89 ns/line, 187.1 wire-B/line |
| Wire/convert/escapes-120B | 2.276 µs | 39% | 1.091e+04 | 7 | 6114 MB/s, 22.76 ns/line, 139.1 wire-B/line |
| Wire/convert/4KB | 2.265 µs | 50% | 1.091e+04 | 7 | 1.817e+05 MB/s, 22.65 ns/line, 4116 wire-B/line |
| Wire/convert/1MiB | 212.2 ns | 50% | 392 | 7 | 4.942e+06 MB/s, 212.2 ns/line, 1.049e+06 wire-B/line |
| Wire/marshal/plain-120B | 10.94 µs | 33% | 1.453e+04 | 13 | 1272 MB/s, 109.4 ns/line, 139.1 wire-B/line |
| Wire/marshal/json-167B | 11.17 µs | 10% | 1.926e+04 | 13 | 1675 MB/s, 111.7 ns/line, 187.1 wire-B/line |
| Wire/marshal/escapes-120B | 9.451 µs | 6% | 1.453e+04 | 13 | 1472 MB/s, 94.51 ns/line, 139.1 wire-B/line |
| Wire/marshal/4KB | 63.91 µs | 42% | 4.18e+05 | 13 | 6441 MB/s, 639.1 ns/line, 4116 wire-B/line |
| Wire/marshal/1MiB | 153 µs | 28% | 1.057e+06 | 13 | 6852 MB/s, 1.53e+05 ns/line, 1.049e+06 wire-B/line |
| Wire/unmarshal/plain-120B | 22.6 µs | 105% | 2.549e+04 | 236 | 615.5 MB/s, 226 ns/line, 139.1 wire-B/line |
| Wire/unmarshal/json-167B | 22.18 µs | 53% | 3.029e+04 | 236 | 843.9 MB/s, 221.8 ns/line, 187.1 wire-B/line |
| Wire/unmarshal/escapes-120B | 16.21 µs | 22% | 2.549e+04 | 236 | 858.2 MB/s, 162.1 ns/line, 139.1 wire-B/line |
| Wire/unmarshal/4KB | 100.5 µs | 20% | 4.223e+05 | 236 | 4095 MB/s, 1005 ns/line, 4116 wire-B/line |
| Wire/unmarshal/1MiB | 95.22 µs | 35% | 1.05e+06 | 31 | 1.101e+04 MB/s, 9.522e+04 ns/line, 1.049e+06 wire-B/line |
| Wire/convert-back/plain-120B | 1.635 µs | 38% | 6256 | 3 | 8507 MB/s, 16.35 ns/line, 139.1 wire-B/line |
| Wire/convert-back/json-167B | 2.016 µs | 30% | 6256 | 3 | 9282 MB/s, 20.16 ns/line, 187.1 wire-B/line |
| Wire/convert-back/escapes-120B | 1.782 µs | 31% | 6256 | 3 | 7810 MB/s, 17.82 ns/line, 139.1 wire-B/line |
| Wire/convert-back/4KB | 1.846 µs | 29% | 6256 | 3 | 2.23e+05 MB/s, 18.46 ns/line, 4116 wire-B/line |
| Wire/convert-back/1MiB | 145.2 ns | 57% | 176 | 3 | 7.22e+06 MB/s, 145.2 ns/line, 1.049e+06 wire-B/line |

### SDK scenarios

| row | median | spread | B/op | allocs/op | other metrics (median) |
|-----|--------|--------|------|-----------|------------------------|
| Idle/sessions=100/sources=20 | 1.061 s | n=1 | 1.441e+08 | 9.194e+04 | 22 goroutines/session, 1.406e+06 heap-B/session, 7.031e+04 heap-B/source, 0.007597 idle-cpu-%, 4538 stack-B/source, 0 timers |
| Idle/sessions=100/sources=100 | 1.362 s | n=1 | 7.235e+08 | 4.491e+05 | 102 goroutines/session, 6.974e+06 heap-B/session, 6.974e+04 heap-B/source, 0.011 idle-cpu-%, 4044 stack-B/source, 0 timers |
| StalledHost/sources=20 | 268.2 ms | n=1 | 1.374e+07 | 4.224e+04 | 3.998 flow-held-MiB, 22 goroutines, 6.773 heap-MiB, 0 stack-MiB, 3.872 streams-read-MiB |
| StalledHost/sources=100 | 273.4 ms | n=1 | 2.118e+07 | 5.537e+04 | 3.991 flow-held-MiB, 102 goroutines, 13.05 heap-MiB, 0 stack-MiB, 8.935 streams-read-MiB |
| SharedOutput/slow=0s | 1.019 s | n=1 | 2.254e+09 | 7.471e+06 | 1.486e+06 other-session-lines/s, 1.661e+06 slow-session-lines/s |
| SharedOutput/slow=200µs | 1.024 s | n=1 | 1.752e+08 | 5.738e+05 | 8.832e+04 other-session-lines/s, 7.942e+04 slow-session-lines/s |
| SharedOutput/slow=2ms | 1.016 s | n=1 | 8.825e+07 | 2.871e+05 | 2.497e+04 other-session-lines/s, 3.226e+04 slow-session-lines/s |
| Churn/restart | 252.5 ms | n=1 | 1.468e+08 | 1.984e+05 | 20 catalog-sources, 296 heap-KiB, 2020 table-rows |
| Churn/replace | 263.3 ms | n=1 | 1.498e+08 | 2.086e+05 | 1020 catalog-sources, 2056 heap-KiB, 2020 table-rows |
| Resume/replay=100 | 50.25 ms | n=1 | 7.27e+05 | 2598 | 1000 backoff-ms, 2 openings, 0 repeated-lines, 1.08e+04 stream-read-B |
| Resume/replay=999 | 52.17 ms | n=1 | 2.928e+06 | 1.433e+04 | 1000 backoff-ms, 2 openings, 0 repeated-lines, 1.079e+05 stream-read-B |
| Resume/replay=3000 | 82.8 ms | n=1 | 7.774e+06 | 4.07e+04 | 1000 backoff-ms, 3 openings, 0 repeated-lines, 1.081e+05 stream-read-B |

### SDK series proto

| row | median | spread | B/op | allocs/op | other metrics (median) |
|-----|--------|--------|------|-----------|------------------------|
| SeriesProto/marshal/legacy-aligned-labels=0 | 2.364 ms | 25% | 1.559e+06 | 2.001e+04 | 80.39 MB/s, 236.4 ns/point, 19 wire-B/point |
| SeriesProto/unmarshal/legacy-aligned-labels=0 | 2.763 ms | 100% | 1.992e+06 | 2.003e+04 | 68.77 MB/s, 276.3 ns/point, 19 wire-B/point |
| SeriesProto/marshal/legacy-milli-labels=0 | 1.691 ms | 18% | 1.608e+06 | 2.001e+04 | 141.9 MB/s, 169.1 ns/point, 24 wire-B/point |
| SeriesProto/unmarshal/legacy-milli-labels=0 | 2.03 ms | 29% | 1.992e+06 | 2.003e+04 | 118.2 MB/s, 203 ns/point, 24 wire-B/point |
| SeriesProto/marshal/legacy-milli-labels=2 | 6.62 ms | 18% | 3.314e+06 | 1e+05 | 101.2 MB/s, 662 ns/point, 67 wire-B/point |
| SeriesProto/unmarshal/legacy-milli-labels=2 | 8.055 ms | 25% | 6.952e+06 | 1.6e+05 | 83.18 MB/s, 805.5 ns/point, 67 wire-B/point |
| SeriesProto/marshal/finite-aligned | 1.638 ms | 11% | 1.787e+06 | 2.002e+04 | 116.1 MB/s, 163.8 ns/point, 19 wire-B/point |
| SeriesProto/unmarshal/finite-aligned | 3.479 ms | 9% | 3.142e+06 | 3.005e+04 | 54.63 MB/s, 347.9 ns/point, 19 wire-B/point |
| SeriesProto/marshal/finite-milli | 1.566 ms | 19% | 1.837e+06 | 2.002e+04 | 153.3 MB/s, 156.6 ns/point, 24 wire-B/point |
| SeriesProto/unmarshal/finite-milli | 3.793 ms | 56% | 3.142e+06 | 3.005e+04 | 63.28 MB/s, 379.3 ns/point, 24 wire-B/point |

### Host window append

| row | median | spread | B/op | allocs/op | other metrics (median) |
|-----|--------|--------|------|-----------|------------------------|
| WindowAppend/plain-120B | 6.198 µs | 14% | 2.921e+04 | 111 | 61.98 ns/line |
| WindowAppend/json-167B | 7.627 µs | 10% | 3.401e+04 | 111 | 76.27 ns/line |
| WindowAppend/escapes-120B | 6.067 µs | 6% | 2.921e+04 | 111 | 60.67 ns/line |
| WindowAppend/4KB | 64.57 µs | 15% | 4.26e+05 | 111 | 645.7 ns/line |
| WindowAppend/1MiB | 89.2 µs | 34% | 1.049e+06 | 3 | 8.92e+04 ns/line |

### Host to window

| row | median | spread | B/op | allocs/op | other metrics (median) |
|-----|--------|--------|------|-----------|------------------------|
| HostToWindow/windows=1/plain-120B | 56.64 µs | 30% | 1.278e+05 | 121 | 181.3 host-json-B/line, 566.4 ns/line, 193.8 window-json-B/line |
| HostToWindow/windows=1/json-167B | 82.93 µs | 8% | 1.82e+05 | 121 | 244.3 host-json-B/line, 829.3 ns/line, 288.8 window-json-B/line |
| HostToWindow/windows=1/escapes-120B | 117.5 µs | 10% | 2.593e+05 | 121 | 378.3 host-json-B/line, 1175 ns/line, 433.8 window-json-B/line |
| HostToWindow/windows=1/4KB | 646.6 µs | 4% | 2.579e+06 | 121 | 4157 host-json-B/line, 6466 ns/line, 4170 window-json-B/line |
| HostToWindow/windows=1/1MiB | 1.457 ms | 5% | 6.379e+06 | 13 | 1.049e+06 host-json-B/line, 1.457e+06 ns/line, 1.049e+06 window-json-B/line |
| HostToWindow/windows=3/plain-120B | 103.4 µs | 13% | 2.51e+05 | 137 | 181.3 host-json-B/line, 1034 ns/line, 193.8 window-json-B/line |
| HostToWindow/windows=3/json-167B | 186.2 µs | 9% | 3.791e+05 | 137 | 244.3 host-json-B/line, 1862 ns/line, 288.8 window-json-B/line |
| HostToWindow/windows=3/escapes-120B | 239.9 µs | 11% | 5.548e+05 | 137 | 378.3 host-json-B/line, 2399 ns/line, 433.8 window-json-B/line |
| HostToWindow/windows=3/4KB | 1.365 ms | 5% | 5.108e+06 | 138 | 4157 host-json-B/line, 1.365e+04 ns/line, 4170 window-json-B/line |
| HostToWindow/windows=3/1MiB | 3.262 ms | 12% | 1.276e+07 | 30 | 1.049e+06 host-json-B/line, 3.262e+06 ns/line, 1.049e+06 window-json-B/line |

### Host throughput

| row | median | spread | B/op | allocs/op | other metrics (median) |
|-----|--------|--------|------|-----------|------------------------|
| Throughput/plain-120B | 35.73 µs | 44% | 6.688e+04 | 123 | 2.799e+06 lines/s, 357.3 ns/line |
| Throughput/json-167B | 46.09 µs | 17% | 8.405e+04 | 123 | 2.17e+06 lines/s, 460.8 ns/line |
| Throughput/escapes-120B | 56.71 µs | 12% | 1.122e+05 | 123 | 1.763e+06 lines/s, 567.1 ns/line |
| Throughput/4KB | 270.6 µs | 9% | 1.315e+06 | 123 | 3.696e+05 lines/s, 2706 ns/line |
| Throughput/1MiB | 608.3 µs | 18% | 3.184e+06 | 15 | 1644 lines/s, 6.083e+05 ns/line |

### Host headless read

| row | median | spread | B/op | allocs/op | other metrics (median) |
|-----|--------|--------|------|-----------|------------------------|
| HeadlessRead/tail=200 | 4.533 ms | 186% | 1.136e+06 | 8935 | 200 lines-kept, 6.224e+04 result-B |
| HeadlessRead/tail=5000 | 61.46 ms | 18% | 2.175e+07 | 1.744e+05 | 3372 lines-kept, 1.048e+06 result-B |

### Host scenarios

| row | median | spread | B/op | allocs/op | other metrics (median) |
|-----|--------|--------|------|-----------|------------------------|
| StalledWindow | 410.7 ms | n=1 | 9.884e+07 | 3.584e+05 | 2.751e+05 dropped-lines, 0.3906 heap-MiB, 2.538e+04 longest-send-us, 256 unacknowledged-payloads, 2 waiting-payloads |
| IdleSessions | 16.56 ms | n=1 | 4.668e+05 | 5509 | 1 goroutines/session, 1311 heap-B/session, 0 timers |
| WindowTable/rows=2000 | 10.71 ms | n=1 | 2.75e+06 | 1.817e+04 | 872.4 heap-B/row, 2000 table-rows |
| WindowTable/rows=20000 | 77.35 ms | n=1 | 2.629e+07 | 1.837e+05 | 744.7 heap-B/row, 2e+04 table-rows |

### Host end to end

| row | median | spread | B/op | allocs/op | other metrics (median) |
|-----|--------|--------|------|-----------|------------------------|
| EndToEnd/rate=1000/sources=1 | 8.036 s | n=1 | 1.37e+07 | 6.514e+04 | 8.045 cpu-%-of-one-core, 5980 lines-timed, 47.48 p50-ms, 78.91 p95-ms, 90.05 p99-ms, 0 payloads-with-drops, 20.91 reader-lag-max-ms, 996.3 taken-lines/s, 1000 written-lines/s |
| EndToEnd/rate=1000/sources=20 | 8.013 s | n=1 | 1.423e+07 | 6.88e+04 | 8.634 cpu-%-of-one-core, 6033 lines-timed, 53.51 p50-ms, 81.23 p95-ms, 87.01 p99-ms, 0 payloads-with-drops, 32.29 reader-lag-max-ms, 1005 taken-lines/s, 997.5 written-lines/s |
| EndToEnd/rate=10000/sources=1 | 8.012 s | n=1 | 1.244e+08 | 4.173e+05 | 16.31 cpu-%-of-one-core, 6e+04 lines-timed, 12.89 p50-ms, 34.88 p95-ms, 58.42 p99-ms, 0 payloads-with-drops, 30.36 reader-lag-max-ms, 1e+04 taken-lines/s, 1.001e+04 written-lines/s |
| EndToEnd/rate=10000/sources=20 | 8.036 s | n=1 | 1.209e+08 | 5.052e+05 | 14.03 cpu-%-of-one-core, 6e+04 lines-timed, 9.059 p50-ms, 19.46 p95-ms, 60.48 p99-ms, 0 payloads-with-drops, 65.03 reader-lag-max-ms, 1e+04 taken-lines/s, 9999 written-lines/s |
| EndToEnd/rate=50000/sources=1 | 10.05 s | n=1 | 6.218e+08 | 2.027e+06 | 29.1 cpu-%-of-one-core, 2.999e+05 lines-timed, 3.196 p50-ms, 9.209 p95-ms, 17.9 p99-ms, 0 payloads-with-drops, 24.96 reader-lag-max-ms, 4.998e+04 taken-lines/s, 5.001e+04 written-lines/s |
| EndToEnd/rate=50000/sources=20 | 10.14 s | n=1 | 6.05e+08 | 2.139e+06 | 31.14 cpu-%-of-one-core, 2.997e+05 lines-timed, 4.317 p50-ms, 17.66 p95-ms, 30.64 p99-ms, 0 payloads-with-drops, 35.19 reader-lag-max-ms, 4.99e+04 taken-lines/s, 4.995e+04 written-lines/s |
| LowRate | 41.14 s | n=1 | 5.141e+05 | 6800 | 2.727 cpu-%-of-one-core, 80 lines-timed, 85.99 p50-ms, 123 p95-ms, 191.1 p99-ms, 0 payloads-with-drops, 50.02 reader-lag-max-ms, 2 taken-lines/s, 2.025 written-lines/s |

### Metric

| row | median | spread | B/op | allocs/op | other metrics (median) |
|-----|--------|--------|------|-----------|------------------------|
| LegacyQuery/points=1/controller | 1.189 µs | 24% | 904 | 11 |  |
| LegacyQuery/points=1/json | 1.016 µs | 66% | 240 | 3 | 195 json-B/point |
| LegacyQuery/points=100/controller | 1.028 µs | 29% | 904 | 11 |  |
| LegacyQuery/points=100/json | 38.47 µs | 24% | 9504 | 3 | 83.35 json-B/point |
| LegacyQuery/points=10000/controller | 1.281 µs | 50% | 904 | 11 |  |
| LegacyQuery/points=10000/json | 2.77 ms | 45% | 8.442e+05 | 3 | 82.24 json-B/point |
| LegacyStream/points=1 | 2.965 µs | 31% | 1736 | 13 | 272 host-json-B/point, 383 window-json-B/point |
| LegacyStream/points=100 | 56.45 µs | 43% | 3.829e+04 | 13 | 84.12 host-json-B/point, 93.15 window-json-B/point |
| FiniteQuery/targets=1/cache-hit | 191.2 µs | 51% | 4.18e+04 | 623 |  |
| FiniteQuery/targets=1/uncached | 51.68 ms | 2% | 6.334e+04 | 986 | 51.68 latency-ms, 26.68 over-coalesce-ms |
| FiniteQuery/targets=256/cache-hit | 21.63 ms | 78% | 7.809e+06 | 9.597e+04 |  |
| FiniteQuery/targets=256/uncached | 90.28 ms | 23% | 1.162e+07 | 1.62e+05 | 90.28 latency-ms, 65.28 over-coalesce-ms |
| FiniteWindowJSON/grid | 1.733 ms | 64% | 6.067e+05 | 1 | 59.25 json-B/point, 578.6 json-KiB |
| FiniteWindowJSON/irregular | 2.522 ms | 38% | 6.524e+05 | 1 | 63.13 json-B/point, 616.5 json-KiB |

### Grafana

| row | median | spread | B/op | allocs/op | other metrics (median) |
|-----|--------|--------|------|-----------|------------------------|
| PrometheusDecode/points=1000 | 660.7 µs | 15% | 2.033e+05 | 6341 | 58.06 MB/s, 660.7 ns/point |
| PrometheusDecode/points=10000 | 7.026 ms | 44% | 2.413e+06 | 6.333e+04 | 54.43 MB/s, 702.6 ns/point |
| PrometheusRange/points=1000 | 996.5 µs | 23% | 3.87e+05 | 7565 | 996.5 ns/point |
| PrometheusRange/points=10000 | 7.166 ms | 3% | 4.913e+06 | 7.358e+04 | 716.6 ns/point |

### MCP

| row | median | spread | B/op | allocs/op | other metrics (median) |
|-----|--------|--------|------|-----------|------------------------|
| TelemetryTool/events/limit=50 | 26.14 µs | 15% | 2.399e+04 | 182 | 1.319e+04 result-B |
| TelemetryTool/events/limit=256 | 94.27 µs | 3% | 8.452e+04 | 182 | 6.691e+04 result-B |
| TelemetryTool/health | 10.49 µs | 8% | 1.224e+04 | 180 | 533 result-B |
| TelemetryTool/metrics/points=1000 | 165.1 µs | 6% | 9.367e+04 | 204 | 7.85e+04 result-B |
| TelemetryTool/metrics/points=9999 | 1.447 ms | 9% | 8.668e+05 | 205 | 7.825e+05 result-B |
| TelemetryTool/logs/lines=200 | 117.2 µs | 10% | 8.105e+04 | 982 | 5.626e+04 result-B |
| TelemetryTool/logs/lines=5000 | 2.784 ms | 10% | 2.001e+06 | 2.018e+04 | 1.4e+06 result-B |

## What the rows show about logs v2 today

- The Go side carries 50,000 lines/s end to end in a 2-CPU container with no drops, for 1 and for 20 sources
  (host and SDK in one process, 29 to 31% of one core). The plan's worry about 50k lines/s is therefore about the window,
  not the Go pipeline.
- A stalled window costs the host little memory (0.39 MiB) and loses lines by design: after 256 unacknowledged payloads
  the host drops the rest. A stalled host holds the SDK to its 4 MiB flow budget per session.
- One slow consumer on the plugin's shared gRPC output slows every other session of that plugin (rows `SharedOutput`).
- Each source costs the SDK about 70 KB of heap and one goroutine while idle; none of them hold a timer.
- Every 100-line payload is over Wails' 8 KiB inline limit, so each takes the parked-payload fetch, and each extra open
  window repeats the encoding (1.8 to 2.2 times the cost for three windows).
- Reconnects wait out a 1 s backoff, and a replay of more than 1,000 lines takes another stream opening.

## Rows that cannot be measured today

| Plan row or suite row | Why |
|-----------------------|-----|
| Frame build and validate; check binding read; TimeSeriesChart; events list; metrics and events window memory | The code that would be measured (frame, binding, chart, events list, metrics view) does not exist yet. |
| `DetectSeverity` | Does not exist (S2). Question 5 is with Joshua. |
| Hub query rows through the desktop adapter; the hub itself | No hub or adapter exists; the coordinator rows above are today's nearest thing. |
| Runtime ingest, kit, hidden and background windows, window taking, table scroll, logs view, window memory in logs | Need a browser. The container image has no Playwright browsers and S0 did not install them, so none was run. See "Browser rows". |
| Multi-source ordering, catch-up and view changes | Window and kit behaviours; not built. |
| k8s native metrics; the Kubernetes plugin's own Prometheus decoder | Live in the Kubernetes plugin repository, outside this change. |

## Browser rows

These need Chromium or the real Wails window, and **were not run in S0**.

- Render-bench rows (runtime ingest of a logs payload, kit `makeLineEntry` and level detection, the parse of a
  10,000-point window, the finite metric hooks with trends) belong in `bench/render/*.bench.tsx`, which runs in the
  nightly render-bench workflow. None was added: they could not be run here, and a bench that has not run must not
  join a nightly. `bench/render` also records no baseline and has no threshold (its README: numbers are recorded to spot
  large regressions), so a render row cannot fail the nightly today.
- Playwright traces (window taking in a payload, table scroll, hidden window) and the Wails-harness rows are hand-run:
  `scripts/signals/logs-compare.sh browser` runs the render bench; the logs matrix is `bench/log` (see its README).
- The existing record of the kit's logs rows is `docs/ui-next/baseline/2026-11-19-log.md`, measured on other hardware
  and not repeated here.

## Hand-run rows

`scripts/signals/logs-compare.sh go` runs the end-to-end, low-rate, stalled-window, idle and window-table rows of the
host and, with `SDK_ROOT` set to a plugin-sdk checkout, the idle, stalled-host, shared-output, churn and resume rows of
the SDK. Run it inside a container limited with `--cpus 2` and hold the machine's benchmark lock around it. It does
not run in CI.

## Rows for the nightly run

For the later change that bumps `BASELINE_HOST_SHA` (and `BASELINE_SDK_VERSION`) to commits that carry these
benchmarks, and adds the rows to `scripts/ci/action-benchmarks.sh` together with the matching `packages` list of
`scripts/ci/action-benchmarks.test.mjs`. The leaf names are those the benchmarks print.

```bash
# Added to the existing internal/mcprelay list (after BenchmarkActionBaselineGroupedDiscovery/Catalog):
BenchmarkTelemetryTool/events/limit=50
BenchmarkTelemetryTool/events/limit=256
BenchmarkTelemetryTool/health
BenchmarkTelemetryTool/metrics/points=1000
BenchmarkTelemetryTool/metrics/points=9999
BenchmarkTelemetryTool/logs/lines=200
BenchmarkTelemetryTool/logs/lines=5000

bench_package "$host" "$baseline_host" github.com/omniviewdev/omniview backend/pkg/plugin/logsv2 <<'CASES'
BenchmarkWindowAppend/plain-120B
BenchmarkWindowAppend/json-167B
BenchmarkWindowAppend/escapes-120B
BenchmarkWindowAppend/4KB
BenchmarkWindowAppend/1MiB
BenchmarkHostToWindow/windows=1/plain-120B
BenchmarkHostToWindow/windows=1/json-167B
BenchmarkHostToWindow/windows=1/escapes-120B
BenchmarkHostToWindow/windows=1/4KB
BenchmarkHostToWindow/windows=1/1MiB
BenchmarkHostToWindow/windows=3/plain-120B
BenchmarkHostToWindow/windows=3/json-167B
BenchmarkHostToWindow/windows=3/escapes-120B
BenchmarkHostToWindow/windows=3/4KB
BenchmarkHostToWindow/windows=3/1MiB
BenchmarkThroughput/plain-120B
BenchmarkThroughput/json-167B
BenchmarkThroughput/escapes-120B
BenchmarkThroughput/4KB
BenchmarkThroughput/1MiB
BenchmarkHeadlessRead/tail=200
BenchmarkHeadlessRead/tail=5000
CASES

bench_package "$host" "$baseline_host" github.com/omniviewdev/omniview backend/pkg/plugin/metric <<'CASES'
BenchmarkLegacyQuery/points=1/controller
BenchmarkLegacyQuery/points=1/json
BenchmarkLegacyQuery/points=100/controller
BenchmarkLegacyQuery/points=100/json
BenchmarkLegacyQuery/points=10000/controller
BenchmarkLegacyQuery/points=10000/json
BenchmarkLegacyStream/points=1
BenchmarkLegacyStream/points=100
BenchmarkFiniteQuery/targets=1/cache-hit
BenchmarkFiniteQuery/targets=256/cache-hit
BenchmarkFiniteWindowJSON/grid
BenchmarkFiniteWindowJSON/irregular
CASES

bench_package "$host" "$baseline_host" github.com/omniviewdev/omniview internal/builtinplugins/grafana <<'CASES'
BenchmarkPrometheusDecode/points=1000
BenchmarkPrometheusDecode/points=10000
BenchmarkPrometheusRange/points=1000
BenchmarkPrometheusRange/points=10000
CASES
```

After a plugin-sdk release that carries `pkg/v2/logs` and `pkg/v1/metric` benchmarks is the version the host pins:

```bash
bench_package "$sdk" "$baseline_sdk" github.com/omniviewdev/plugin-sdk pkg/v2/logs <<'CASES'
BenchmarkFollow/sources=1/read=1-line
BenchmarkFollow/sources=1/read=100-line
BenchmarkFollow/sources=20/read=1-line
BenchmarkFollow/sources=20/read=100-line
BenchmarkFollow/sources=100/read=1-line
BenchmarkFollow/sources=100/read=100-line
BenchmarkScanLines/plain-120B
BenchmarkScanLines/json-167B
BenchmarkScanLines/escapes-120B
BenchmarkScanLines/4KB
BenchmarkScanLines/1MiB
BenchmarkSplitTimestamp/utc
BenchmarkSplitTimestamp/micros
BenchmarkSplitTimestamp/nanos
BenchmarkSplitTimestamp/offset
BenchmarkSplitTimestamp/none
BenchmarkWire/convert/plain-120B
BenchmarkWire/convert/json-167B
BenchmarkWire/convert/escapes-120B
BenchmarkWire/convert/4KB
BenchmarkWire/convert/1MiB
BenchmarkWire/marshal/plain-120B
BenchmarkWire/marshal/json-167B
BenchmarkWire/marshal/escapes-120B
BenchmarkWire/marshal/4KB
BenchmarkWire/marshal/1MiB
BenchmarkWire/unmarshal/plain-120B
BenchmarkWire/unmarshal/json-167B
BenchmarkWire/unmarshal/escapes-120B
BenchmarkWire/unmarshal/4KB
BenchmarkWire/unmarshal/1MiB
BenchmarkWire/convert-back/plain-120B
BenchmarkWire/convert-back/json-167B
BenchmarkWire/convert-back/escapes-120B
BenchmarkWire/convert-back/4KB
BenchmarkWire/convert-back/1MiB
CASES

bench_package "$sdk" "$baseline_sdk" github.com/omniviewdev/plugin-sdk pkg/v1/metric <<'CASES'
BenchmarkSeriesProto/marshal/legacy-aligned-labels=0
BenchmarkSeriesProto/unmarshal/legacy-aligned-labels=0
BenchmarkSeriesProto/marshal/legacy-milli-labels=0
BenchmarkSeriesProto/unmarshal/legacy-milli-labels=0
BenchmarkSeriesProto/marshal/legacy-milli-labels=2
BenchmarkSeriesProto/unmarshal/legacy-milli-labels=2
BenchmarkSeriesProto/marshal/finite-aligned
BenchmarkSeriesProto/unmarshal/finite-aligned
BenchmarkSeriesProto/marshal/finite-milli
BenchmarkSeriesProto/unmarshal/finite-milli
CASES
```

The `pkg/v1/metric` rows are the plan's proto-size baseline, not logs rows; they are held to +10% only. The logs rows
of the telemetry tool (`BenchmarkTelemetryTool/logs/...`) and the two logs packages are held to no regression.
Rows whose spread above is over 30% on this machine are the first to produce false alarms; `BenchmarkThroughput`,
which depends on goroutine scheduling, is the least stable of the host's logs rows, and is the first to leave the list
if the gate proves too noisy.
