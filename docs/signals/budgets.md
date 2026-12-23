# Signals budgets: the baselines S0 records

The performance budgets of the telemetry frame plan ("09 Telemetry frame implementation plan", section "Performance
budgets") are targets for the signals code. This page records what the code does **today**, so that no path gets
slower and so that "at or better than logs v2" has a number to be compared with. S0 records baselines, not verdicts.
[Hub (S3)](#hub-s3) compares the new reader with its targets beside the metric coordinator's baselines.
[The signals provider and the logs port (S2)](#the-signals-provider-and-the-logs-port-s2) lists the rows of S2; none of
them is recorded yet.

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
| Go frame build and validate, 10,000-point series | S1 builds the frame (plugin-sdk v0.45.0). Builder told its rows, then `Validate`, on S0's dataset: **58.0 µs** on a grid (5.8 ns/point; 87 kB and 59 allocations; spread 1%), **90.1 µs** irregular (9.0 ns/point; 169 kB and 59 allocations; spread 3%). `Validate` alone: 6.2 µs on a grid and 14.0 µs irregular, 22 allocations and 1,048 B whatever the length. The SDK's `AllocsPerRun` tests hold that the allocations do not grow with the rows. | SDK `pkg/signals` `BenchmarkFrameBuildValidate`, `BenchmarkFrameValidate` (table "SDK frame") |
| Proto size, series | Legacy per-point wire size, 10,000 points: **19 B/point** with times on whole seconds and no labels, **24 B/point** with millisecond times, **67 B/point** with millisecond times and two labels on every point. Finite window series: 19 and 24 B/point. **S1's frame, beside it:** **8.04 B/point** on a grid (78.5 KiB for 10,000 points; 8.02 for a 3-decimal dataset) and **12.03 B/point** irregular (117.5 KiB; 12.01 for 3 decimals), the arithmetic of one 8-byte double and a validity bit, and 4-byte microsecond steps off the grid. | `plugin-sdk` `pkg/v1/metric` `BenchmarkSeriesProto` (table "SDK series proto"); `pkg/signals` `BenchmarkFrameProto` (table "SDK frame") |
| promql decode, 10,000 points | Grafana builtin's decoder: median 7.03 ms, 703 ns/point, 54 MB/s, 63,330 allocs (spread 44%). The Kubernetes plugin's own Prometheus decoder (a second one) is in the read-only plugin repository and was not benchmarked. S2's decoder, `pkg/signals/promql`, is [not recorded](#the-signals-provider-and-the-logs-port-s2). | `internal/builtinplugins/grafana` `BenchmarkPrometheusDecode`, `BenchmarkPrometheusRange` |
| Window JSON, 10,000-point on-grid series | Today's finite window as JSON on a regular grid: **578.6 KiB** (59.25 B/point), encoded in 1.73 ms (spread 64%). The parse into columns is a browser row and was **not measured** (see "Browser rows"). **S1's frame, beside it:** **188.5 KiB** (19.30 B/point) for the same dataset, encoded in 384 µs (spread 9%) with no allocation; **58.2 KiB** (5.96 B/point) for a 3-decimal dataset (315 µs). The 17-digit values alone are 19.2 B each as shortest text, so the full-precision size is the values' own. | `backend/pkg/plugin/metric` `BenchmarkFiniteWindowJSON/grid`; SDK `pkg/signals` `BenchmarkFrameWindowJSON` |
| Window JSON, 10,000-point irregular series | **616.5 KiB** (63.13 B/point), encoded in 2.52 ms (spread 38%). **S1's frame, beside it:** **276.3 KiB** (28.29 B/point) for the same dataset, encoded in 525 µs (spread 16%); **146.0 KiB** (14.95 B/point) for a 3-decimal dataset (400 µs). | `BenchmarkFiniteWindowJSON/irregular`; SDK `BenchmarkFrameWindowJSON` |
| Hub query, cache hit | S0's coordinator: 191 µs for 1 target (spread 51%), 21.6 ms for 256 targets (spread 78%). [S3](#hub-s3): 7.56 µs and 341 µs per query; p95 12.33 µs and 571 µs. The window round trip through the desktop adapter is **not measured**. | `BenchmarkFiniteQuery/targets=N/cache-hit`, `BenchmarkHubQuery/subjects=N/cache-hit` |
| Hub overhead on an uncached query | S0's coordinator, zero-latency fake provider, request to answer: 51.7 ms for 1 target, 90.3 ms for 256 targets. Above the 25 ms coalescing window: 26.7 ms and 65.3 ms. [S3](#hub-s3) above the same window: 1.229 ms and 2.799 ms. | `BenchmarkFiniteQuery/targets=N/uncached`, `BenchmarkHubQuery/subjects=N/uncached` |
| Coalescing and provider starts | Both readers: 25 ms coalescing window, 512 interests, 4 jobs, 4 MiB per response, 8 MiB cache, one provider start per 250 ms, 30 s cache lifetime. S0 counted 64 jobs' worth of pairs; S3 counts individual pairs (decision 47). | `backend/pkg/plugin/metric/finite_coordinator.go`, `backend/pkg/signals/limits.go` |
| k8s native metrics | **Not measured**: the Kubernetes plugin is a separate repository (read-only here) and has no benchmark for it. | n/a |
| Logs, every path | The comparison suite below, every row built; logs v2 recorded on each. One line every 500 ms (2 lines/s): p95 **123 ms**, p50 86 ms, p99 191 ms (n=1). | "The logs comparison suite" |
| Window taking in a logs payload | **Not measured**: needs a browser (Playwright trace on a 10,000-line burst). Not run in S0. | Browser rows |
| TimeSeriesChart, 10 series of 1,000 points | **Not measurable**: the kit has no chart. | n/a |
| Table metric cells | **Not re-measured**: MNR-T10, T11 and D10 stand as written in `docs/ui-next/optimisations.md`; the scroll trace needs a browser. | Browser rows |
| Events list | **Not measurable**: no events list exists to mount. | n/a |
| Logs view | **Not re-measured**: MNR-L1 to L6 are the hand-run matrix in `bench/log` (see its README); it takes about 90 minutes and a browser. | Browser rows |
| Window memory | Logs in the window: **not measured** (runtime ingest and `bench/log` B4 need a browser). The host's own table of a session's sources, for scale: 872 B/row at 2,000 rows, 745 B/row at 20,000 rows (n=1). Metrics and events memory: not measurable, the views do not exist. | table "Host scenarios" |
| Check binding read | S0: not measurable, no binding existed. [Check bindings (S9)](#check-bindings-s9) records it now. | `backend/pkg/checks/signalbind` |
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
| Reader pieces: severity detection | SDK `BenchmarkDetect` (`pkg/severity`), `BenchmarkDetectInReader` (`pkg/signals/logs`); logs v2 detects nothing | H | [Not recorded](#the-signals-provider-and-the-logs-port-s2). S2 built `severity.Detect`. |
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

### SDK frame

Plugin-sdk v0.45.0 (the tag that carries `pkg/signals`), exactly as tagged: `git archive v0.45.0`, no benchmark file added. The container is the one of "How the numbers were taken" (`ci2-linux-arm64:latest`, Go 1.27.4 linux/arm64, `--cpus 2 --memory 12g`, `GOMAXPROCS=2`), with the host's module cache mounted read-only and `GOPROXY=off`, one measurement at a time under the machine's benchmark lock, on 2026-12-15, with `-short -count=5 -benchtime=500ms -benchmem -cpu=2`. These are medians of five and a local approximation, 2-CPU container on Apple arm64. **9 of the 38 rows have a spread over 10% and none over 30%**: the machine was quieter than for S0's rows [inference]. A later number that differs from one of these by less than the spread of either is not a difference.

"point" is a row. Series rows are S0's dataset (values `0.25 + i%97/389`, a 15 s step, off the grid a jitter of `(i%7)*137 ms`), and `-3-decimals` rows are the same shape with values of three decimals, the dataset that the window budgets of the plan are stated for. The numeric frame has 256 subjects, so its address keys are computed again by `Validate`. The logs frame has 10,000 lines of 93 bytes over two sources; the events frame has 10,000 events.

| row | median | spread | B/op | allocs/op | other metrics (median) |
|-----|--------|--------|------|-----------|------------------------|
| FrameBuildValidate/series-10000-grid | 58.00 µs | 1% | 8.704e+04 | 59 | 5.8 ns/point |
| FrameBuildValidate/series-10000-irregular | 90.11 µs | 3% | 1.69e+05 | 59 | 9.011 ns/point |
| FrameBuildValidate/numeric-256 | 601.01 µs | 1% | 7.442e+05 | 1.324e+04 | 2348 ns/point |
| FrameBuildValidate/logs-10000 | 273.51 µs | 8% | 1.146e+06 | 68 | 27.35 ns/point |
| FrameBuildValidate/events-10000 | 1.048 ms | 6% | 4.239e+06 | 219 | 104.8 ns/point |
| FrameValidate/series-10000-grid | 6.16 µs | 2% | 1048 | 22 | 0.6163 ns/point |
| FrameValidate/series-10000-irregular | 13.97 µs | 5% | 1048 | 22 | 1.397 ns/point |
| FrameValidate/numeric-256 | 269.26 µs | 7% | 2.622e+05 | 5633 | 1052 ns/point |
| FrameValidate/logs-10000 | 37.47 µs | 5% | 1016 | 22 | 3.747 ns/point |
| FrameValidate/events-10000 | 169.92 µs | 8% | 1.331e+05 | 45 | 16.99 ns/point |
| FrameProto/series-10000-grid/marshal | 9.92 µs | 16% | 8.367e+04 | 18 | 8.037 proto-B/point, 78.49 proto-KiB |
| FrameProto/series-10000-grid/unmarshal | 12.16 µs | 7% | 8.498e+04 | 45 | 8.037 proto-B/point, 78.49 proto-KiB |
| FrameProto/series-10000-irregular/marshal | 53.20 µs | 8% | 2.064e+05 | 17 | 12.03 proto-B/point, 117.5 proto-KiB |
| FrameProto/series-10000-irregular/unmarshal | 54.22 µs | 5% | 2.487e+05 | 44 | 12.03 proto-B/point, 117.5 proto-KiB |
| FrameProto/numeric-256/marshal | 81.14 µs | 1% | 1.934e+05 | 1802 | 216.3 proto-B/point, 54.09 proto-KiB |
| FrameProto/numeric-256/unmarshal | 120.09 µs | 2% | 2.489e+05 | 5152 | 216.3 proto-B/point, 54.09 proto-KiB |
| FrameProto/logs-10000/marshal | 198.62 µs | 3% | 1.183e+06 | 27 | 101.1 proto-B/point, 987.7 proto-KiB |
| FrameProto/logs-10000/unmarshal | 163.92 µs | 6% | 1.31e+06 | 65 | 101.1 proto-B/point, 987.7 proto-KiB |
| FrameProto/events-10000/marshal | 309.66 µs | 5% | 1.192e+06 | 30 | 97.52 proto-B/point, 952.3 proto-KiB |
| FrameProto/events-10000/unmarshal | 271.88 µs | 17% | 1.482e+06 | 87 | 97.52 proto-B/point, 952.3 proto-KiB |
| FrameProto/series-10000-grid-3-decimals/marshal | 8.94 µs | 7% | 8.331e+04 | 13 | 8.015 proto-B/point, 78.27 proto-KiB |
| FrameProto/series-10000-grid-3-decimals/unmarshal | 11.34 µs | 5% | 8.423e+04 | 26 | 8.015 proto-B/point, 78.27 proto-KiB |
| FrameProto/series-10000-irregular-3-decimals/marshal | 53.22 µs | 15% | 2.061e+05 | 12 | 12.01 proto-B/point, 117.3 proto-KiB |
| FrameProto/series-10000-irregular-3-decimals/unmarshal | 68.83 µs | 24% | 2.479e+05 | 25 | 12.01 proto-B/point, 117.3 proto-KiB |
| FrameWindowJSON/series-10000-grid/encode | 384.08 µs | 9% | 0 | 0 | 19.3 json-B/point, 188.5 json-KiB |
| FrameWindowJSON/series-10000-grid/decode | 640.87 µs | 16% | 8.589e+04 | 37 | 19.3 json-B/point, 188.5 json-KiB |
| FrameWindowJSON/series-10000-irregular/encode | 525.21 µs | 16% | 0 | 0 | 28.29 json-B/point, 276.3 json-KiB |
| FrameWindowJSON/series-10000-irregular/decode | 1.054 ms | 16% | 1.678e+05 | 37 | 28.29 json-B/point, 276.3 json-KiB |
| FrameWindowJSON/numeric-256/encode | 94.03 µs | 8% | 0 | 0 | 403.4 json-B/point, 100.8 json-KiB |
| FrameWindowJSON/numeric-256/decode | 276.12 µs | 11% | 1.366e+05 | 3361 | 403.4 json-B/point, 100.8 json-KiB |
| FrameWindowJSON/logs-10000/encode | 1.031 ms | 5% | 0 | 0 | 113.1 json-B/point, 1104 json-KiB |
| FrameWindowJSON/logs-10000/decode | 2.309 ms | 4% | 1.177e+06 | 49 | 113.1 json-B/point, 1104 json-KiB |
| FrameWindowJSON/events-10000/encode | 1.041 ms | 17% | 0 | 0 | 113.3 json-B/point, 1107 json-KiB |
| FrameWindowJSON/events-10000/decode | 2.002 ms | 1% | 1.395e+06 | 70 | 113.3 json-B/point, 1107 json-KiB |
| FrameWindowJSON/series-10000-grid-3-decimals/encode | 315.05 µs | 1% | 0 | 0 | 5.957 json-B/point, 58.17 json-KiB |
| FrameWindowJSON/series-10000-grid-3-decimals/decode | 244.13 µs | 3% | 8.527e+04 | 20 | 5.957 json-B/point, 58.17 json-KiB |
| FrameWindowJSON/series-10000-irregular-3-decimals/encode | 399.55 µs | 3% | 0 | 0 | 14.95 json-B/point, 146 json-KiB |
| FrameWindowJSON/series-10000-irregular-3-decimals/decode | 391.29 µs | 3% | 1.672e+05 | 20 | 14.95 json-B/point, 146 json-KiB |

What the rows show about the frame:

- A 10,000-point series is built and checked in 58 µs on a grid and 90 µs off it, with 59 allocations, and `Validate` is 6 and 14 µs with 22 allocations and 1,048 B whatever the length.
- The proto of a series is 8.04 B/point on a grid and 12.03 B/point off it. Decoding a 10,000-point grid series from proto is 12 µs and 45 allocations; the window JSON of it is decoded in 641 µs and 37 allocations. A logs frame of 10,000 lines decodes from proto in 164 µs with 65 allocations.
- The window JSON of the full-precision dataset is 188.5 KiB on a grid and 276.3 KiB off it, as the arithmetic of 17-digit values says; with three decimals it is 58.2 and 146.0 KiB. The SDK's size tests assert the three-decimal figures (at most 120 and 200 KiB) and the time column of a grid being the same size for 100 and for 10,000 points, and report the full-precision figures.
- The encoder allocates nothing when it is given a buffer of the size of the document: it appends to it.
- Numeric frames are the most expensive per row (2.3 µs a row to build and check, 1.05 µs to check) because each of the 256 subjects computes its address key again.
- Not measured: the parse of the window JSON in TypeScript (a browser row, S6) and the hub rows (S3).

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

### Hub (S3)

Local approximation, 2-CPU container on Apple arm64, 2026-12-15. Host `25ee6e17f` with compact numeric rows
and exact-hit admission reuse, plugin-sdk v0.46.1. Same image, CPU, memory and lock as "How the numbers were taken"
(Go 1.27.4 linux/arm64). Host load averages at the start of the run: 29.53, 18.55, 14.56.
These are medians of five, with spread (max − min) / median. They describe this run, not a CI gate.

`BenchmarkHubQuery` in `github.com/omniviewdev/omniview/backend/pkg/signals` uses
`-short -count=5 -benchtime=500ms -benchmem -cpu=2`. A window asks for CPU and memory on 1 or 256 subjects
with a scope and incarnation, as in S0.
The catalog is warm. A hit reads all 2 or 512 pairs without another provider call. A miss changes the requested
instant. The provider returns two prebuilt numeric frames immediately. Misses are paced outside the timer so the
previous job's 250 ms start interval cannot affect the measurement. The overhead is elapsed time per query less
25 ms, including any timer delay, not CPU time. Each run's p95 is the nearest rank of its individual query times.

| row | time/query (spread) | p95 (spread) | above 25 ms (spread) | B/query | allocs/query |
|-----|---------------------|--------------|----------------------|---------|-------------|
| HubQuery/subjects=1/cache-hit | 7.56 µs (8%) | 12.33 µs (10%) | — | 11,400 | 62 |
| HubQuery/subjects=256/cache-hit | 341 µs (2%) | 571 µs (3%) | — | 319,888 | 336 |
| HubQuery/subjects=1/uncached | 26.229 ms (2%) | 28.760 ms (13%) | 1.229 ms (43%) | 23,801 | 137 |
| HubQuery/subjects=256/uncached | 27.799 ms (2%) | 29.274 ms (8%) | 2.799 ms (25%) | 2,212,004 | 7,580 |

Both hits meet the 1 ms p95 target. One subject meets the 2 ms target above coalescing. At 256 subjects the
uncached overhead **misses by 0.799 ms**. The uncached p95 has only 20 to 22 queries per run. S0 measured
time per query, not a p95, and built the provider's answer during the call.

At 256 subjects the previous container run measured 3.175 ms hit p95 and 3.973 ms uncached overhead. The
same comparison **on the host, not in the container** (Apple M5 Max, `-cpu=2`, five runs) went from 2.080
to 0.935 ms hit p95 and from 4.059 to 2.972 ms uncached overhead. One host CPU profile per path before
the change showed repeated admission of individual hits and grouping and packing numeric rows on the hit
path. On misses, the main hub costs were settling and storing answers, scheduling work, and reading and
splitting the provider's answer. The elapsed overhead also includes timer and scheduling delays. Even the
one-subject run used 1.229 ms of the container budget.

Only an exact numeric hit under the same validated catalog snapshot can reuse admission. The key includes
both routes, source, epoch, subject, signal and window, including the sample age limit. Every provider
answer and every promotion, clip or merge still goes through admission. Each delivery checks permission
once per distinct connection and applies the caller's own response limits.

`BenchmarkHubPollTick` measured **0 timers and 0 added goroutines** before registration in all five runs, meeting
the idle target. It then registered 512 observations: 256 in one window and 256 across 50 agent sessions, asking
for CPU on the same 256 subjects. From the first initial delivery to the last delivery of the next tick, less the
15 s interval, the median was **80.01 ms** (50.20–109.09 ms, 74% spread), including coalescing. This is elapsed
time, not CPU time. The recurring tick allocated 4,285,024 B in 23,675 allocations. The plan sets no latency
target for this tick.

The separate load test fills all 512 interests with 492 one-shot readers and 20 pollers. The tests use a
`testing/synctest` clock, including for the check that `Close` leaves no work or wake-up behind. The poll and
cache benchmarks use real time and `-benchtime=1x` (see [Hand-run rows](#hand-run-rows)).

`BenchmarkHubCacheCapacity` fills the cache with pages of 256 subjects × 8 current signals until the first eviction.
Short IDs are decimal numbers. Wide IDs prefix them with 512 ASCII bytes. The heap column is the decrease in
`HeapAlloc` across `Close`, after a GC on each side, with the hub and provider's call log still reachable. It
includes the one catalog released with the samples.

| row | retained pairs | charged bytes | heap released (spread) |
|-----|----------------|---------------|------------------------|
| HubCacheCapacity/short-id | 2,514 | 8,386,704 | 3,403,408 B (under 0.01%) |
| HubCacheCapacity/wide-id | 1,722 | 8,388,162 | 3,405,952 B (0.54%) |

Charging only `Frame.Size` previously let these workloads hold 47.72 and 24.81 MiB of heap. The cache now
charges key text, frame data and **3 KiB per retained frame**. The first frame covers the pair and its indexes
as well as headers and small columns. The same allowance applies to each additional labelled series. At up
to three heap bytes per variable byte, the worst-case estimate is **3 × 8 MiB = 24 MiB**, not a bound on
allocator or process memory. Compact numeric rows reduced retained heap from 7.31 and 6.01 MiB to **3.25 MiB
in both workloads**. All five runs agreed on counts and charges.

**Bytes bind first**, even before counting the key and frame data: at most 2,730 one-frame pairs fit,
below the 16,384-pair ceiling. Agent sessions, automation grants and the host's background reads together may fill at
most half of both limits (4 MiB, 8,192 pairs; at most 1,365 one-frame pairs). Their inserts can evict only background entries.
A stress test changes the instant of two 8,192-pair agent reads and checks a window's 512 pairs stay warm.
Hits refresh recency, not the 30 s lifetime or the time through which a range can answer.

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

## The signals provider and the logs port (S2)

The code is plugin-sdk v0.60.0, the version `go.mod` pinned then. **Every result is Not recorded.** The machine was
overloaded on 2026-12-22, when these rows were written, and no benchmark of this section was run. A budget is a target
and no test asserts it.

| Row | Benchmark | Budget | Result |
|-----|-----------|--------|--------|
| `severity.Detect`, 150 B line with no level | `pkg/severity` `BenchmarkDetect/150B` (also `150B-json`, `150B-logfmt`, `150B-klog`) | under 100 ns, 0 allocs | Not recorded |
| `severity.Detect`, 4 KB line with no level | `pkg/severity` `BenchmarkDetect/4KB` (also `4KB-json`, `4KB-logfmt`, `4KB-klog`) | none | Not recorded |
| Detection inside the reader | `pkg/signals/logs` `BenchmarkDetectInReader/{shape}/{detect,none}` | none | Not recorded |
| promql decode, 10,000 points | `pkg/signals/promql` `BenchmarkDecode/10000points` (also `10000ownpoints`, `256subjects`) | at most 2 ms (the Grafana builtin's decoder: 7.03 ms) | Not recorded |
| Wire, a current query of 256 subjects and its numeric answer | `pkg/signals` `BenchmarkQueryWire/{request,response}` | none | Not recorded |
| Wire, decode of a 4 MiB response | `pkg/signals` `BenchmarkDecodeResponse4MiB` | none | Not recorded |
| One `Query` of 256 rows, loopback gRPC beside an in-process call | `pkg/signals/plugin` `BenchmarkQueryRoundTrip/{in-process,loopback}` | none | Not recorded |
| signalstest, wall time on the minimal provider | `go test -count=1` of `pkg/signals/signalstest/minimal` | under 10 s | Not recorded |

### Logs v2 and the port, side by side

`{shape}` is `plain-120B`, `json-167B`, `escapes-120B`, `4KB` and `1MiB`. "Compared" says whether the two benchmarks
do the same work, so that `benchstat` may judge one against the other. The S0 numbers of logs v2 above are of another
commit and another run, and are not the left side of these pairs.

| Suite row | Logs v2, `pkg/v2/logs` | Result | Port, `pkg/signals/logs` | Result | Compared |
|-----------|------------------------|--------|--------------------------|--------|----------|
| Line scan | `ScanLines/{shape}` | Not recorded | `ScanLines/{shape}` | Not recorded | yes |
| Timestamp split | `SplitTimestamp/{utc,micros,nanos,offset,none}` | Not recorded | the same names | Not recorded | yes |
| Wire | `Wire/{convert,marshal,unmarshal,convert-back}/{shape}` | Not recorded | the same names | Not recorded | yes |
| Follow | `Follow/sources={1,20,100}/read={1,100}-line` | Not recorded | `Follow/{1,20,100}sources/{1,100}-line` | Not recorded | **no** |
| Idle cost | `Idle/sessions=100/sources={20,100}` | Not recorded | `Idle` | Not recorded | **no** |
| Stalled host | `StalledHost/sources={20,100}` | Not recorded | `StalledHost` | Not recorded | **no** |
| Reconnect and resume | `Resume/replay={100,999,3000}` | Not recorded | `Resume/{1,100}sources` | Not recorded | **no** |
| Long follow with pod churn | `Churn/{restart,replace}` | Not recorded | `Churn` | Not recorded | **no** |
| Many sessions on one plugin | `SharedOutput/slow={0s,200µs,2ms}` | Not recorded | `SharedOutput` | Not recorded | **no** |

In the wire rows a port batch is a frame: `convert` builds the frame and its message, `convert-back` checks and reads
it, and the batch's source entry has two labels where logs v2's has three.

Why the other six are not compared, from the benchmarks at v0.60.0:

- **Follow.** An iteration of logs v2 is 10,000 lines of about 30 bytes, fed to a session of a fixed input. An
  operation of the port is one line of about 80 bytes from a stream that never ends, into a sink that takes everything
  at once. Lines that the port delivers before the timer starts count toward its operations.
- **Idle cost.** Logs v2 holds 100 sessions and reports their goroutines, heap, CPU and timers. The port times one
  scheduler between messages and reports its timers.
- **Stalled host.** Logs v2 reports what is held for a host that takes nothing. The port times the handling of one
  chunk, and empties the output each time.
- **Reconnect and resume.** Logs v2 breaks and replays a stream and reports openings, repeated lines and backoff. The
  port times the engine's scheduling of one break.
- **Churn.** Logs v2 runs 2,000 restarts or replacements and reports the catalog and table sizes. The port times one
  add, selection and removal in the engine.
- **Shared output.** Logs v2 has four sessions and a consumer with a set delay. The port has eight sessions and a
  consumer that never waits.

"At or better than logs v2" can therefore be judged on scan, split and wire only. The other six need port benchmarks of
logs v2's shape in the SDK.

### Recording these rows

In the container of "How the numbers were taken", under the benchmark lock, with the module cache holding the modules
(both commands stay offline) and `benchstat` on `PATH`:

```bash
OUT=/path/to/results scripts/signals/logs-compare.sh sdk-signals
```

It runs both sides of every family at the pinned SDK, five samples each, fails when an expected row is missing, and
writes each side's output and `benchstat.txt` (the compared families only) to a new directory under `OUT`. Keep them
with the commit that records the numbers. `sdk-signals --list` prints the rows and runs no benchmark. The rows of the
first table are run with:

```bash
export GOWORK=off GOTOOLCHAIN=local GOPROXY=off GONOPROXY=none GOSUMDB=off GOFLAGS=-mod=readonly GOMAXPROCS=2
sdk=github.com/omniviewdev/plugin-sdk
for row in severity:Detect signals/promql:Decode signals/logs:DetectInReader signals:QueryWire \
  signals:DecodeResponse4MiB signals/plugin:QueryRoundTrip; do
  go test "$sdk/pkg/${row%:*}" -run '^$' -bench "^Benchmark${row#*:}\$" -benchtime 500ms -count 5 -benchmem -cpu 2
done
go test -count=1 "$sdk/pkg/signals/signalstest/minimal" # five times; the median of the reported times
```

## Host delivery (S4)

The signals path of the host, from the provider's send to the window, beside logs v2. The rows of logs v2 are in
`backend/pkg/plugin/logsv2`, those of signals in `backend/pkg/signals/desktop` under the same names, and
`scripts/signals/logs-compare.sh host-signals` runs both sides in one run, signals with its payloads inline and fetched
(`SIGNALS_TRANSPORT=fetch`).

**No time was recorded.** The machine was under load (load average 80 to 130) when the rows were written. Counts,
bytes and allocations do not depend on it and are below: 2-CPU container `ci2-linux-arm64:latest` on Apple arm64,
`GOMAXPROCS=2`, the code of commit `a585742133` (the fetched `HostToWindow` rows: `920a95498a`), median of five runs of
100 iterations (`-benchtime 100x -count 5`), and of five runs of one scenario for the stalled window and idle rows. They
are a local approximation, to be re-recorded on the CI runner class. No test asserts them.

### Bytes and allocations

A frame is 100 lines, or one line of 1 MiB. "Wire" is the bytes of what a window is given for a line: the event, and for
a fetched payload the payload it reads. Only the window that opened a session has its key and fetches: every other window
is sent the notice alone (under 1 byte per line, 84 bytes for a 1 MiB line). The page's copy of a fetched payload is not
counted in `B/op`, which is the host's.

| Row | logs v2: B/op, allocs/op | signals inline | signals fetch |
|-----|--------------------------|----------------|---------------|
| `WindowAppend/plain-120B` | 28.5 KiB, 111 | 20.5 KiB, 13 | 20.5 KiB, 13 |
| `WindowAppend/json-167B` | 33.2 KiB, 111 | 26.0 KiB, 13 | 25.1 KiB, 13 |
| `WindowAppend/escapes-120B` | 28.5 KiB, 111 | 20.5 KiB, 13 | 19.9 KiB, 13 |
| `WindowAppend/4KB` | 416 KiB, 111 | 433 KiB, 13 | 433 KiB, 13 |
| `WindowAppend/1MiB` | 1.00 MiB, 3 | 1.02 MiB, 13 | 1.02 MiB, 13 |
| `HostToWindow/windows=1/plain-120B` | 125 KiB, 121 | 81.9 KiB, 19 | 49.9 KiB, 22 |
| `HostToWindow/windows=1/json-167B` | 179 KiB, 121 | 119 KiB, 19 | 66.7 KiB, 22 |
| `HostToWindow/windows=1/escapes-120B` | 255 KiB, 121 | 157 KiB, 19 | 49.9 KiB, 22 |
| `HostToWindow/windows=1/4KB` | 2.69 MiB, 125 | 2.62 MiB, 28 | 1.57 MiB, 29 |
| `HostToWindow/windows=1/1MiB` | 6.14 MiB, 15 | 5.46 MiB, 23 | 3.18 MiB, 26 |
| `HostToWindow/windows=3/plain-120B` | 247 KiB, 137 | 180 KiB, 34 | 50.6 KiB, 36 |
| `HostToWindow/windows=3/json-167B` | 373 KiB, 137 | 268 KiB, 35 | 65.8 KiB, 36 |
| `HostToWindow/windows=3/escapes-120B` | 545 KiB, 137 | 404 KiB, 35 | 50.6 KiB, 36 |
| `HostToWindow/windows=3/4KB` | 5.14 MiB, 143 | **5.45 MiB** (+6%), 49 | 1.53 MiB, 42 |
| `HostToWindow/windows=3/1MiB` | 12.3 MiB, 32 | 12.1 MiB, 43 | 3.15 MiB, 39 |

| Wire bytes per line | logs v2 | signals inline | signals fetch |
|---------------------|---------|----------------|---------------|
| plain-120B | 193.8 | 147.1 | 144.6 |
| json-167B | 288.8 | 242.1 | 207.6 |
| escapes-120B | 433.8 | 348.1 | 146.6 |
| 4KB | 4,170 | 4,123 | 4,121 |
| 1MiB | 1,049,000 | 1,049,000 | 1,049,000 |

The two `WindowAppend` rows are not the same work: signals writes the JSON of the lines there, and logs v2 does not.
`B/op` is higher than logs v2's at p < 0.05 for `WindowAppend/4KB` (+4%) and `1MiB` (+2%), and inline
`HostToWindow/windows=3/4KB` (+6%); allocations are higher for the 1 MiB rows (13 to 43 beside 3 to 32 per frame).

### Stalled window and idle

The window takes what it is sent and acknowledges nothing. Lines: 3,000 frames of 100 lines of 120 bytes. Events:
30,000 frames of one new event each. A session of signals is first sent one such frame, which brings its tables, so it is
given 300,100 lines and 30,001 events; logs v2 is given 300,000 lines.

| Row | logs v2 | signals inline | signals fetch |
|-----|---------|----------------|---------------|
| `StalledWindow`: unacknowledged payloads | 256 | 224 | 224 |
| `StalledWindow`: waiting | 2 payloads | 100 rows | 100 rows |
| `StalledWindow`: rows dropped (of 300,000; signals of 300,100) | 278,000 | 277,600 | 277,600 |
| `StalledWindow`: heap | 0.29 MiB | 0.02 MiB | 3.5 MiB (the held payloads) |
| `StalledWindowEvents`: unacknowledged, waiting | none | 224, 2,607 rows | 224, 2,607 rows |
| `StalledWindowEvents`: rows dropped of 30,001 | none | 27,170 | 27,170 |
| `StalledWindowEvents`: heap | none | **10.5 MiB** | **10.4 MiB** |
| `IdleSessions`: goroutines, timers per session | 1, 0 | 0, 0 | 0, 0 |
| `IdleSessions`: heap per session | 1.3 KB | 2.0 KB | 1.8 KB |

**One-event frames cost the most memory of what waits:** about 4 KB of heap for each waiting row, several times what the
row is on the wire. It is bounded (the rows stop at 2,607 here), and it is the case to look at first if a stalled window
is found to cost too much.

### Not recorded

Each row is **Not recorded: the machine was under load.** Run each in the container of "How the numbers were taken", one
at a time, on a quiet machine, with `GOWORK=off GOTOOLCHAIN=local GOMAXPROCS=2` and, for the fetch transport,
`SIGNALS_TRANSPORT=fetch` in the environment. `H` stands for `go test ./backend/pkg/signals/desktop -run '^$' -cpu 2 -benchmem`
and `L` for `go test ./backend/pkg/plugin/logsv2 -run '^$' -cpu 2 -benchmem`; a row that compares runs both.

| Row | Budget | Command |
|-----|--------|---------|
| Hub query, cache hit, window round trip | p95 at most 5 ms | `H -bench '^BenchmarkCachedQuery$' -benchtime 500ms -count 5` |
| Frame to payload, time | no worse than logs v2 | `H -bench '^BenchmarkWindowAppend$' -benchtime 500ms -count 5` (and `L`) |
| Host to window, one and three windows, time | no worse than logs v2 | `H -bench '^BenchmarkHostToWindow$' -benchtime 500ms -count 5` (and `L`) |
| 4 KB and 1 MiB lines, host to window, against logs v2 (about 10% slower at `73b5376bc4`) | no worse than logs v2 | `H -bench '^BenchmarkHostToWindow$/^windows=[13]$/^(4KB\|1MiB)$' -benchtime 500ms -count 5` (and `L`) |
| 4 KB and 1 MiB lines, throughput, against logs v2 | no worse than logs v2 | `H -bench '^BenchmarkThroughput$/^(4KB\|1MiB)$' -benchtime 500ms -count 5` (and `L`) |
| Throughput of one session | no worse than logs v2 | `H -bench '^BenchmarkThroughput$' -benchtime 500ms -count 5` (and `L`) |
| End to end at 1k, 10k, 50k lines/s, 1 and 20 sources | no dropped payload; no worse than logs v2 | `H -bench '^BenchmarkEndToEnd$' -benchtime 1x` (and `L`) |
| One line every 500 ms | p95 at most 100 ms | `H -bench '^BenchmarkLowRate$' -benchtime 1x` (and `L`) |
| Longest wait of the plugin at a stalled window | plugin never blocked | `H -bench '^BenchmarkStalledWindow' -benchtime 1x` (and `L`) |

The whole comparison, with `benchstat` over the frame, window and throughput rows:

```bash
OUT=/path/to/results scripts/signals/logs-compare.sh host-signals
```

The plan's S4 line "throughput meets today's baseline" is **not met**: only a recorded row meets it. A row where signals
is slower at p < 0.05 is to be named when the times are recorded.

### Rows for the nightly run, host delivery

For the same later change as below, after the pin holds these benchmarks. The inline rows only, as the script chooses
the transport by the environment.

```bash
bench_package "$host" "$baseline_host" github.com/omniviewdev/omniview backend/pkg/signals/desktop <<'CASES'
BenchmarkCachedQuery
BenchmarkWindowAppend/plain-120B
BenchmarkWindowAppend/4KB
BenchmarkWindowAppend/1MiB
BenchmarkHostToWindow/windows=1/plain-120B
BenchmarkHostToWindow/windows=1/4KB
BenchmarkHostToWindow/windows=1/1MiB
BenchmarkHostToWindow/windows=3/plain-120B
BenchmarkThroughput/plain-120B
CASES
```

## Providers and recipes (S5)

`BenchmarkHubRecipeQuery` in `backend/pkg/signals` is the hub's uncached current read where the values are a recipe
that another plugin's provider evaluates, for 256 subjects and 2 signals. Its `over-coalesce-ns` is the time above the
25 ms coalescing window, as in [Hub (S3)](#hub-s3).

None of the rows below is recorded. The machine was loaded (load average above 50) and no run was made in the 2-CPU
container of "How the numbers were taken".

| Path | Budget | Now | How to record it |
|------|--------|-----|------------------|
| Hub overhead, uncached read with recipes, 256 subjects | at most 2 ms | Not recorded: loaded machine | `go test ./backend/pkg/signals -run '^$' -bench '^BenchmarkHubRecipeQuery$' -benchtime 500ms -count 5 -cpu 2 -benchmem`; read `over-coalesce-ns` |
| Cache hit, window round trip | p95 at most 5 ms | Not recorded: loaded machine | `go test ./backend/pkg/signals/desktop -run '^$' -bench '^BenchmarkCachedQuery$' -benchtime 500ms -count 5 -cpu 2` |
| `promql` decode, 10,000 points | at most 2 ms | Not recorded: loaded machine | in plugin-sdk at the pinned version, `go test ./pkg/signals/promql -run '^$' -bench '^BenchmarkDecode$' -count 5 -cpu 2` |
| Compile a recipe for 256 subjects | none set | Not recorded: the SDK has no benchmark of it | needs one in plugin-sdk, `pkg/signals/promql/recipe` |
| Kubernetes native current read | the limits of K8G-29, 31 and 33, unchanged | Not recorded: needs a cluster | the Kubernetes plugin's repository |
| Kubernetes logs follow | no worse than logs v2 | Not recorded: needs a cluster | the Kubernetes plugin's repository |

## Check bindings (S9)

`backend/pkg/checks/signalbind`: what the host does to answer the `metric` and `events` bindings of checks. Container of
"How the numbers were taken" (`ci2-linux-arm64:latest`, `--cpus 2 --memory 12g`, `GOMAXPROCS=2`, under the benchmark
lock), the test binary built with Go 1.27.4 for linux/arm64 with `CGO_ENABLED=0 -tags purego`, `-test.short
-test.count=5 -test.benchtime=500ms -test.benchmem -test.cpu=2`, on branch `roadmap/s9-proof`. Local approximation,
2-CPU container on Apple arm64; the host was loaded (load average above 19). Medians of five, `spread` as above. The
hub is a fake, whose own work is not timed.

| Row | Budget | Median | Spread | B/op, allocs/op | Benchmark |
| --- | --- | --- | --- | --- | --- |
| One binding read from memory, metric, 10,000 readings held | at most 1 ms | 80 ns | 4% | 48, 1 | `BenchmarkBindingReadOfAMetric` |
| One binding read from memory, events, 10 of one object among 10,000 stored | at most 1 ms | 1.0 µs | 27% | 1,248, 8 | `BenchmarkBindingReadOfEvents` |
| Plan and store one round of 12,288 subjects, without the judging it asks for | none set | 22 ms | 3% | 25 MB, 87,000 | `BenchmarkRound` |
| Judge 10,000 subjects again after a round | none set | 30 ms | 3% | 35 MB, 300,000 | `BenchmarkRejudgeAfterARound` |
| Memory held for 10,000 readings | none set | 2.23 MB (223 B a reading) | under 1% | n/a | `BenchmarkHeldReadings` |
| Memory held for 10,000 stored events with messages of 100 bytes | none set | 5.00 MB (500 B an event) | 0% | n/a | `BenchmarkStoredEvents` |

| Row | Budget | How it is held |
| --- | --- | --- |
| A check over 1,000 subjects, one metric read | at most 4 provider calls a round | `TestTheSubjectsOfAGroupAreReadInBatchesInKeyOrder`: 4 calls |
| No signal binding running | no goroutine, no timer, no hub call | `TestAnIdleBinderHasNoGoroutine` |
| Hub, cache hit and overhead of an uncached read | S3's rows, unchanged | Not recorded again by S9: [Hub (S3)](#hub-s3) stands |

## Rows that cannot be measured today

| Plan row or suite row | Why |
|-----------------------|-----|
| TimeSeriesChart; events list; metrics and events window memory | The code that would be measured (chart, events list, metrics view) does not exist yet. |
| Hub query through the desktop adapter | `BenchmarkCachedQuery` measures the host's side of it; [Host delivery (S4)](#host-delivery-s4) says why it is not recorded. |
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

`scripts/signals/logs-compare.sh sdk-signals` runs the SDK rows of logs v2 beside the port's (see
[Recording these rows](#recording-these-rows)).

The hub's recurring poll and full-cache rows use `-benchtime=1x -count=5`. Run these separately from the query
rows, under the same lock and CPU limit:

```bash
GOWORK=off GOTOOLCHAIN=local go test ./backend/pkg/signals -run '^$' -bench '^BenchmarkHub(PollTick|CacheCapacity)$' -benchtime=1x -count=5 -benchmem -cpu=2
```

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

bench_package "$host" "$baseline_host" github.com/omniviewdev/omniview backend/pkg/signals <<'CASES'
BenchmarkHubQuery/subjects=1/cache-hit
BenchmarkHubQuery/subjects=1/uncached
BenchmarkHubQuery/subjects=256/cache-hit
BenchmarkHubQuery/subjects=256/uncached
CASES

bench_package "$host" "$baseline_host" github.com/omniviewdev/omniview internal/builtinplugins/grafana <<'CASES'
BenchmarkPrometheusDecode/points=1000
BenchmarkPrometheusDecode/points=10000
BenchmarkPrometheusRange/points=1000
BenchmarkPrometheusRange/points=10000
CASES
```

After a plugin-sdk release that carries `pkg/signals` benchmarks is the version the host pins:

```bash
bench_package "$sdk" "$baseline_sdk" github.com/omniviewdev/plugin-sdk pkg/signals <<'CASES'
BenchmarkFrameBuildValidate/series-10000-grid
BenchmarkFrameBuildValidate/series-10000-irregular
BenchmarkFrameBuildValidate/numeric-256
BenchmarkFrameBuildValidate/logs-10000
BenchmarkFrameBuildValidate/events-10000
BenchmarkFrameValidate/series-10000-grid
BenchmarkFrameValidate/series-10000-irregular
BenchmarkFrameValidate/numeric-256
BenchmarkFrameValidate/logs-10000
BenchmarkFrameValidate/events-10000
BenchmarkFrameProto/series-10000-grid/marshal
BenchmarkFrameProto/series-10000-grid/unmarshal
BenchmarkFrameProto/series-10000-irregular/marshal
BenchmarkFrameProto/series-10000-irregular/unmarshal
BenchmarkFrameProto/numeric-256/marshal
BenchmarkFrameProto/numeric-256/unmarshal
BenchmarkFrameProto/logs-10000/marshal
BenchmarkFrameProto/logs-10000/unmarshal
BenchmarkFrameProto/events-10000/marshal
BenchmarkFrameProto/events-10000/unmarshal
BenchmarkFrameWindowJSON/series-10000-grid/encode
BenchmarkFrameWindowJSON/series-10000-grid/decode
BenchmarkFrameWindowJSON/series-10000-irregular/encode
BenchmarkFrameWindowJSON/series-10000-irregular/decode
BenchmarkFrameWindowJSON/numeric-256/encode
BenchmarkFrameWindowJSON/numeric-256/decode
BenchmarkFrameWindowJSON/logs-10000/encode
BenchmarkFrameWindowJSON/logs-10000/decode
BenchmarkFrameWindowJSON/events-10000/encode
BenchmarkFrameWindowJSON/events-10000/decode
BenchmarkFrameWindowJSON/series-10000-grid-3-decimals/encode
BenchmarkFrameWindowJSON/series-10000-grid-3-decimals/decode
BenchmarkFrameWindowJSON/series-10000-irregular-3-decimals/encode
BenchmarkFrameWindowJSON/series-10000-irregular-3-decimals/decode
CASES
```

The proto rows of the two 3-decimal series are left out: proto stores a number as 8 bytes, so they differ from the full-precision rows in nothing but noise. The rows with a spread over 15% in the run above (`FrameProto/series-10000-grid/marshal`, `FrameProto/events-10000/unmarshal`, `FrameWindowJSON/series-10000-grid/decode`, `FrameWindowJSON/series-10000-irregular/encode`, `FrameWindowJSON/series-10000-irregular/decode`, `FrameWindowJSON/events-10000/encode`) are the first candidates for false alarms.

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

The rows of S2, after the host pins a release that carries them (v0.60.0 does). The port's `BenchmarkFollow` is left
out: lines delivered before its timer starts count toward its operations.

```bash
bench_package "$sdk" "$baseline_sdk" github.com/omniviewdev/plugin-sdk pkg/severity <<'CASES'
BenchmarkDetect/150B
BenchmarkDetect/4KB
CASES

bench_package "$sdk" "$baseline_sdk" github.com/omniviewdev/plugin-sdk pkg/signals/promql <<'CASES'
BenchmarkDecode/10000points
BenchmarkDecode/10000ownpoints
BenchmarkDecode/256subjects
CASES

bench_package "$sdk" "$baseline_sdk" github.com/omniviewdev/plugin-sdk pkg/signals/plugin <<'CASES'
BenchmarkQueryRoundTrip/in-process
BenchmarkQueryRoundTrip/loopback
CASES

bench_package "$sdk" "$baseline_sdk" github.com/omniviewdev/plugin-sdk pkg/signals/logs <<'CASES'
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
```
