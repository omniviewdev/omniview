# Log engine budgets

What a log costs on its way to a window or an agent, so that no later phase makes a path slower unseen.

## Before the old contracts go (Y0)

Logs v2 beside signals, taken before logs v2 was deleted: the last time both could be measured in one run.

| | |
|---|---|
| Machine | 4-CPU Intel Xeon at 2.30 GHz (cloud machine), linux/amd64, Go 1.27.5. The process is held to 2 CPUs with `GOMAXPROCS=2`, not in a container. Nothing else ran: load average 0.1 before, 0.6 at most during the run. |
| Commit | `3e476b6d3`, with the plugin SDK's faster long lines ([plugin-sdk #392](https://github.com/omniviewdev/plugin-sdk/pull/392)) |
| Rows | `BenchmarkThroughput` and `BenchmarkHostToWindow` of `backend/pkg/plugin/logsv2` and of `backend/pkg/signals/desktop`, at that commit (the first is gone since), ten samples of each at `-benchtime 300ms`, the two sides in turn: the median. The scenarios under "End to end" ran once, without that change of the SDK. `p` is the two-sided Mann-Whitney test. |

These numbers are of this machine and are compared with no other. The rows are 100 lines, or one of 1 MiB. Times are per row.

### Host to window

| Row | logs v2 | signals | p |
|-----|---------|---------|---|
| `Throughput/plain-120B` | 53.9 µs | 31.7 µs (-41%) | <0.001 |
| `Throughput/json-167B` | 73.2 µs | 49.5 µs (-32%) | <0.001 |
| `Throughput/escapes-120B` | 85.6 µs | 35.8 µs (-58%) | <0.001 |
| `Throughput/4KB` | 524 µs | 454 µs (-13%) | 0.002 |
| `Throughput/1MiB` | 1.27 ms | 1.17 ms (-8%) | 0.011 |
| `HostToWindow/windows=1/plain-120B` | 83.6 µs | 69.7 µs (-17%) | <0.001 |
| `HostToWindow/windows=1/json-167B` | 129 µs | 114 µs (-12%) | 0.001 |
| `HostToWindow/windows=1/escapes-120B` | 165 µs | 114 µs (-31%) | <0.001 |
| `HostToWindow/windows=1/4KB` | 1.05 ms | **1.09 ms** (+4%) | 0.026 |
| `HostToWindow/windows=1/1MiB` | 2.60 ms | 2.61 ms | 0.85 |
| `HostToWindow/windows=3/plain-120B` | 150 µs | 122 µs (-18%) | 0.002 |
| `HostToWindow/windows=3/json-167B` | 253 µs | 225 µs (-11%) | 0.009 |
| `HostToWindow/windows=3/escapes-120B` | 340 µs | 249 µs (-27%) | <0.001 |
| `HostToWindow/windows=3/4KB` | 2.22 ms | 2.29 ms | 0.62 |
| `HostToWindow/windows=3/1MiB` | 5.29 ms | **5.70 ms** (+8%) | 0.003 |

**Two rows are slower,** both of long lines, and by less than the 10% at which the nightly gate fails a row. What is left there is
the copy of the text and the garbage collector. `WindowAppend` is slower in every shape (2.7 to 6.7 times, before the change of
the SDK), and is not the same work: signals writes the JSON of the lines there, and logs v2 does not.

`HostToWindow` allocates 64% to 83% less often on lines up to 4 KB, and 26% to 39% fewer bytes on short ones.

### End to end

Writer to window, p95 in ms and CPU in % of one core. One run each.

| Lines/s, sources | logs v2 | signals |
|------------------|---------|---------|
| 2, 1 (`LowRate`) | 73.2, 1.5% | 73.2, 1.1% |
| 1,000, 1 | 69.3, 6.0% | 69.2, 5.9% |
| 1,000, 20 | 72.1, 5.3% | 72.3, 4.9% |
| 10,000, 1 | 10.3, 10.7% | 10.3, 10.1% |
| 10,000, 20 | 10.3, 14.8% | 9.8, 14.1% |
| 50,000, 1 | 2.9, 30.4% | 2.9, 31.2% |
| 50,000, 20 | 3.1, 37.9% | 3.1, 36.5% |

No payload dropped a line. A window that acknowledges nothing leaves 256 payloads unacknowledged with logs v2 and 224 with
signals, and drops 279,400 of 300,000 lines and 277,600 of 300,100. An idle session holds 1.7 KB and one goroutine with logs
v2, 2.3 KB and none with signals.

### The read of an agent

`HeadlessRead` of logs v2: 1.78 ms for 200 lines, 34.1 ms for 5,000. Signals has no such row. Its hub waits 25 ms for reads to
join and starts one provider call in 250 ms, so an agent's read is slower by that much at the least, and the limits of the hub
hold it ([limits.go](../../backend/pkg/signals/limits.go)).

## The store of the host (Y2)

What it costs to hold the lines of a log in the host and to read them there, before anything uses it.

| | |
|---|---|
| Machine | As above, with Go 1.27.5 and `GOMAXPROCS=2`. Load average 0.8 before and 1.0 at most during the run. |
| Commit | `192455413`, with the plugin SDK of `69b163a`, whose `pkg/text/scan` is not released |
| Rows | The benchmarks of `backend/pkg/logengine`, ten samples of each at `-benchtime 300ms`: the median. The lines are of 120 to 250 bytes, 155 on average, in turn JSON, logfmt, klog and free text. |

| Row | Measured | Budget |
|-----|----------|--------|
| `Ingest/sources=1`, a line, its reading included | 1.00 µs | 1.5 µs |
| `Ingest/sources=20` | 1.10 µs | |
| `Ingest/sources=200` | 1.45 µs | |
| `Read/forward`, a page of 500 lines | 23 µs | 100 µs |
| `Read/back` | 35 µs | 100 µs |
| `Read/with_spans`, the same page with the places to color | 478 µs | |
| `Histogram`, 1,000,000 lines | 2.8 ms | 20 ms |
| `Held`, a line beyond its text, as the heap has it | 20.1 B | 100 B (target 24 B) |

Most of an ingest is the reading of the line. The engine counts 20.1 B for `Held` as well. A frame of 100 lines makes 3 allocations of 109 KB in all, most of it the
text that a block copies as it grows and when it is sealed.
