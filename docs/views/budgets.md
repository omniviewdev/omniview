# Source view budgets

The budgets of the composable views plan (section 12) that the host's source sessions and their delivery to windows are held to (phase V2), with what the host measures beside each. A row that is a count says which test asserts it. A row that is a time or a size says which benchmark leaf measured it. A row that nothing measures says so, and holds no number that was not measured.

## Where the numbers come from

| | |
| --- | --- |
| Status | Local approximation, 2-CPU container on Apple arm64, to be re-recorded on the CI runner class. |
| Machine | A Docker container limited to 2 CPUs (`--cpus 2`; the leaves ran with `GOMAXPROCS` 2), image `ci2-linux-arm64` (Go 1.27.4, linux/arm64, kernel 7.0.14-linuxkit), on an Apple M5 Max host. The host ran other work while the leaves ran: its load average was 13.7 when the run began and 9.1 when it ended. |
| Commit | omniview `roadmap/v2-budgets-refresh` on `406e23397` (the byte budget, `degraded`, the counters and the refresh after a run), with the working tree of the change that adds this file and `source_delivery_bench_test.go`. Re-record after it merges. |
| Date | 2026-12-15 |
| Run | `docker run --rm --cpus 2 -v <worktree>:/src -w /src -v <module cache>:/go/pkg/mod -v <build cache>:/root/.cache/go-build -e GOWORK=off -e GOTOOLCHAIN=local -e GOFLAGS=-buildvcs=false <image> go test -run '^$' -bench SourceViewDelivery -benchmem -count=5 ./backend/pkg/plugin/resource/`, one run at a time under the shared bench lock. The default benchtime (1 s) took about 35,000 deltas in a sample of one window and 15,000 in a sample of four. |
| Statistic | 5 samples. The tables give the median of the 5 and, in brackets, the lowest and the highest. `p95-ns/op` is the 95th percentile of the time of one delta in a sample, from the upstream's frame to the dispatch to the last window that reads it; `ns/op` is the mean round of a sample, which includes handing the answer to the benchmark. |

The figures move with the load of the host: read them as an order of magnitude. The nightly run compares a candidate with a baseline measured on the same runner in the same run, and does not compare against these.

## What the leaves time

`BenchmarkSourceViewDelivery` (`backend/pkg/plugin/resource/source_delivery_bench_test.go`) runs the host's own coordinator, sessions, views and delivery against a provider that is a fixture, with native windows that note when they are told. It times what the host does, not what it waits for: the delivery tells at once (the interval between two batches is 0) and a window's budget is large enough to hold nothing back. A first run left the budget at its real size, 4 MiB in a second and 16 MiB in a burst. The leaves send a change as soon as the last was told, so a sample of 10,000 deltas is more than the burst holds: the mean of a delta was 1.6 ms while its median stayed at 28 µs, and the largest delta waited 252 ms, which is the widened interval of 250 ms. That is the budget working, and `source_budget_test.go` tests it with a clock that a test moves; it is not what these leaves are for.

Each delta is an upsert of one new record of the Pod type. Each upstream's snapshot is empty.

| Leaf | Dataset |
| --- | --- |
| `fanout/windows=1`, `fanout/windows=4` | One list, which is one upstream, read by 1 or 4 windows with one view each. |
| `idle/views=0`, `idle/views=1000` | One window reads a list whose changes are timed. With 1,000 views, 4 other windows of 250 views each (the cap is 256 views in a window) read the list of another connection, which is a second upstream that does not change. The leaf also watches for 300 ms, once the views have their snapshot, for the timers that the delivery and the coordinator set (`idle-timers-armed`) and the timers the delivery holds (`idle-timers-held`). |
| `state/bindings=256` | 256 bindings, each its own upstream (the namespace-scoped list of 4 connections, 64 namespaces each, the most that 4 connections hold under the cap of 64 sessions), read by one window with 256 views, the cap. No binding holds a row. The leaf reports the memory the bindings keep (`retained-B`: the live heap and the stacks of the goroutines that serve them, after a collection, less what the host held before) and times one sampling of the counters of the sessions and the deliveries. |

## Budgets and measurements

| Measure | Budget | Measured | How, and what it leaves out |
| --- | --- | --- | --- |
| Plugin watches for one list open in two windows | exactly 1 | **1** | A count. `TestWindowsOfOneAudienceShareOneUpstreamAndKeepTheirViewsApart`. |
| Upstreams for 20 panels on 8 distinct bindings | exactly 8 | **8** | A count. `TestTwentyPanelsOnEightBindingsOpenEightUpstreams`. |
| Upstreams open 5 s after the linger with no readers | exactly 0 | **0** | A count, on a clock that a test moves. `TestASessionClosesWhenItsLingerIsOverAndHoldsNothingAfterwards` asserts that the stream is closed and no session is left the moment the 30 s are over; the counters read 0 upstreams and 0 lingering ones afterwards (`TestTheCountersSampleTheUpstreamsByAudienceTheirReadersAndTheLingeringOnesAndNameNoCaller`). |
| Owner change to the window's store, p95 | 150 ms (100 ms of batch and the bridge) | **Go part only:** from the upstream's frame to the dispatch to the window, p95 **40.0 µs** (38.4 to 41.2), p50 29.6 µs; with no batch interval. The host tells a window at most once in 100 ms (`sourceBatchInterval`), so a change that follows another by less than that is told when the 100 ms are over | `fanout/windows=1`. The Wails bridge, the runtime's listener and the store commit are not measured. |
| Fan-out of 1,000 deltas to 4 windows, Go, p95 | 1 ms | **98.5 µs** (95.2 to 99.4), p50 67.1 µs, p99 215 µs; 462 allocations and 47,081 B for a delta told to 4 windows (250 and 20,376 B for 1) | `fanout/windows=4`, about 15,000 deltas in each sample. One sample's largest delta took 2.7 to 8.7 ms, so the budget holds for the p95 and the p99 and not for every delta. Before V2, 4 windows were 4 sessions with 4 plugin streams (2 watches for one list in two windows); V0 measured the nearest operation, 4 views of one session in one window, at p95 124 to 131 µs (`docs/ui-next/optimisations.md`, section 17.2). |
| Wakeups with 1,000 idle bindings and no changes | 0 | **0** timers set in 300 ms and **0** held, with 0 views and with 1,000 | `idle/views=1000` and `idle/views=0`. Counts the timers that the delivery and the coordinator set through their own clocks, which is where the host's batch, linger and recovery timers are made. Goroutine wakeups and CPU use are not measured. |
| Cost of 1,000 idle bindings per change elsewhere | under 1 ms | p95 **40.0 µs** (38.4 to 41.3) with 1,000 idle views and 40.1 µs (38.8 to 41.7) with none: the difference is below the noise of the samples | `idle/views=1000` against `idle/views=0`. V0 measured p95 44 to 78 µs with 1,000 idle views on another binding in one window, against 44 to 94 µs with none. The 1,000 views are in 4 windows here. |
| Data plane memory at 256 bindings, excluding the owners' own data | 16 MiB | **8.58 MiB** (8,997,360 B; 8.3 to 8.9 MiB), 35.1 kB for each binding: 4.15 MB of live heap and 4.85 MB of stacks | `state/bindings=256`. The bindings hold no row, which is what "excluding the owners' own data" is read to mean: a binding that holds rows also holds what its rows cost, which `BenchmarkHostSourceSnapshot20KPods` measures for 20,000 Pods. Sampling the counters of all 256 takes 4.8 µs (304 B, 3 allocations). |
| Dropped deliveries | 0, always | **0** | A count that the delivery keeps (`dropped`), read by the counters. A native window is told what it is given, and a window over its budget is told late and in order: the tests of `source_budget_test.go`, `source_budget_view_test.go` and `source_diagnostics_test.go` assert 0. A page of a browser whose socket is lost is the one case that counts a drop: it is built again when it returns. |
| Sustained bytes per window on the bridge | 4 MiB/s, 16 MiB burst | **Held**, not measured on a bridge | The budget is charged at the window's delivery queue with the bytes that the queue already counts. `source_budget_test.go` runs it on a clock that a test moves: a window is told no more than its burst and what the time fills. |
| A snapshot of 5,000 Pods (10.7 MiB) | paced, never `degraded` | Told at once and at the interval: 3 chunks and the end at 0, 100 and 200 ms, with no wait for the budget, and the window is not marked | `TestASnapshotOfFiveThousandPodsFitsTheBurstAndIsToldAtTheInterval`. A snapshot of 20,000 Pods (about 43 MiB) is told in about 7 s, the burst first and the rest at 4 MiB in a second, and is not marked either (`TestASnapshotThatIsLargerThanTheBurstIsPacedAndDoesNotMarkTheWindow`). Both are clock-driven tests, not runs on a clock of the machine's. V0 measured the bytes: 11,219,045 B for 5,000 Pods. |
| Snapshot bytes for a 5-column list of 5,000 Pods against full objects | at most 25% | Not changed here | V3's: it changes the record and its envelope. V0 measured 39.2% with today's envelope. |
| Delay the data plane adds to graph, problems and telemetry, p95 | 20 ms | Not measurable | No data plane exists to add one. |

## Not measured

- The Wails bridge, the runtime's listener and the store commit: the owner-change row is the Go part and the 100 ms interval.
- Wakeups as goroutine wakeups or CPU: only the timers the delivery and the coordinator set are counted.
- The memory of a lingering session beside the runtime's 300 s view linger (V2-4): it needs a session that holds rows and the runtime in a window.
- Bytes and time of a snapshot on a real clock and a real bridge, and the peak rate per second on one.
- The idle rows put the 1,000 views in 4 windows on one other upstream. 1,000 distinct upstreams are not possible under the cap of 64 sessions for a connection.
- A real plugin: the provider is a fixture in the process, so the plugin's transport is not in the numbers.
- The reference machine: these figures are from a container on a laptop that was busy with other work.

## The nightly run

The leaves are not rows of the nightly `action-performance` run, and `scripts/ci/action-benchmarks.sh` is not changed. That run times every listed row at the pinned baseline (`BASELINE_HOST_SHA` in `.github/workflows/pr.yml`) as well as at the candidate, and the pin does not contain these benchmarks, so a row listed before the pin moves would fail the run. The rows join the host's list in `scripts/ci/action-benchmarks.sh` (and `scripts/ci/action-benchmarks.test.mjs`) in the change that moves the pin. They are:

Import path `github.com/omniviewdev/omniview/backend/pkg/plugin/resource`:

```
BenchmarkSourceViewDelivery/fanout/windows=1
BenchmarkSourceViewDelivery/fanout/windows=4
BenchmarkSourceViewDelivery/idle/views=0
BenchmarkSourceViewDelivery/idle/views=1000
BenchmarkSourceViewDelivery/state/bindings=256
```

The nightly run compares `ns/op` (and allocations) between the candidate and the pin; the p95 and the memory of a leaf are read from its output (`p95-ns/op`, `retained-B`) by hand.
