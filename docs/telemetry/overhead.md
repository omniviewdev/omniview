# Telemetry hub overhead

How much CPU and memory the host's telemetry hub costs at each consent level. This is the proof
for plan 02 §2.8 and experiment E10. Budget: at `local`, at most 0.5 percentage points of CPU and
15 MiB of RSS over `off`.

## How to run it

```
scripts/perf/telemetry-overhead.sh          # full sweep, about 50 minutes
REPS=1 DUR=10s scripts/perf/telemetry-overhead.sh   # quick check
```

The script builds `cmd/telemetry-overhead` and runs its `sweep` mode with `GOMAXPROCS=2`, pinned
to two CPUs with `taskset -c 0,1` (`CPUS=` changes the CPUs). The tool is a command, not a test,
so `go test ./...` never runs it. It has no CI job.

What the tool does:

- It starts the real hub (`internal/telemetry/hub`) with its store, sampling processors and
  upload policy, in a fresh child process for each run. Upload goes to an OTLP/HTTP server on
  127.0.0.1 in the sweep process. Nothing leaves the machine.
- It emits a fixed span mix at a fixed rate: root operations with 0 to 3 children, 5 attributes
  per span, about 2% error spans and about 1% slow spans (over 250 ms), as in prototype
  experiment X2. Timestamps are synthetic. The generator, its random numbers and the span
  attributes run at every level, `off` included, so the delta is the cost of the hub.
- Each run has a 5 s warm-up and 65 s of measured time, so the hub's one-minute loop (aggregate
  write and janitor sweep) runs once. CPU is process user+system time from `getrusage`; RSS is
  `VmRSS` at the end and `VmHWM` (peak) from `/proc/self/status`.
- 5 repetitions. The levels are shuffled inside each repetition. Each delta is paired: the
  level's value minus the `off` value from the same repetition and rate. Cells show the
  median and `[min..max]`.
- Run `telemetry-overhead run -level local -rate 200 -cpuprofile file` for a single run with a
  CPU profile.

## Results

Machine: Intel Xeon E5-2695 v3, 16 vCPU VM, Linux, Go 1.27. **The machine was shared and busy:**
the load average was 17 to 22 during the run (other builds and tests). Pinning to two CPUs does
not stop other processes from running on them, so read the numbers with a noise floor of about
±0.3 points of CPU in mind. RSS is much steadier than CPU.

| rate (spans/s) | level | CPU % of one core | Δ CPU, points | RSS end MiB | Δ RSS end MiB | Δ peak RSS MiB | upload req | upload KiB | n |
|---|---|---|---|---|---|---|---|---|---|
| 50 | off | 1.87 | – | 20.8 | – | – | 0 | 0 | 5 |
| 50 | local | 2.14 | +0.10 [-0.09..+0.64] | 24.2 | +3.4 [+2.9..+4.4] | +3.4 [+2.9..+4.4] | 0 | 0 | 5 |
| 50 | error | 2.40 | +0.49 [+0.17..+0.82] | 24.8 | +3.9 [+3.5..+5.4] | +3.9 [+3.5..+5.7] | 3 | 24 [22..27] | 5 |
| 50 | all | 2.26 | +0.49 [-0.35..+0.54] | 24.7 | +3.9 [+1.8..+4.9] | +3.9 [+1.8..+5.0] | 3 | 32 [30..35] | 5 |
| 200 | off | 1.96 | – | 21.4 | – | – | 0 | 0 | 5 |
| 200 | local | 2.86 | **+0.90** [+0.50..+0.97] | 28.6 | +7.1 [+5.0..+9.4] | +7.1 [+5.0..+9.4] | 0 | 0 | 5 |
| 200 | error | 2.96 | +1.06 [+0.43..+1.44] | 30.8 | +8.3 [+7.1..+11.8] | +8.3 [+7.5..+11.8] | 3 | 60 [56..62] | 5 |
| 200 | all | 2.90 | +0.89 [+0.51..+1.18] | 30.7 | +7.6 [+7.1..+9.3] | +7.7 [+7.1..+9.8] | 3 | 68 [65..70] | 5 |

(Upload requests are the 30 s batch flushes. The selector's per-minute budgets cap what it
picks, so upload bytes stay small at both rates.)

### Against the budget

- **RSS: within budget.** `local` is +3.4 MiB at 50 spans/s and +7.1 MiB at 200 spans/s (worst
  repetition +9.4 MiB), under 15 MiB.
- **CPU at 50 spans/s: within budget.** `local` is +0.10 points (worst repetition +0.64).
- **CPU at 200 spans/s: over budget.** `local` is +0.90 points (minimum +0.50, so even the best
  repetition only reaches the limit). 200 spans/s is a busy host, well above a typical desktop
  session, but the budget is not met at that rate.
- `error` and `all` add 0 to 0.2 points and about 1 MiB over `local`; the upload path is not
  the main cost.

### Top cost at `local`, 200 spans/s (pprof)

A 65 s CPU profile of `local` has 1.44 s of samples; the `off` profile has 0.87 s. The extra
0.57 s (0.9 points over 65 s) is mostly:

| Cost | CPU in profile | Points |
|---|---|---|
| OpenTelemetry SDK span create and end (`sdk/trace.(*tracer).Start`, `(*recordingSpan).End`) | 0.29 s | about 0.45 |
| Store write (`store.marshalOTLP`), of which `store.rewriteIDs` regexp is 0.08 s | 0.12 s | about 0.18 |
| Aggregator `OnEnd` | 0.07 s | about 0.11 |
| Keep `OnEnd` | 0.04 s | about 0.06 |

The top cost is the OpenTelemetry SDK's span recording itself: every ended span is recorded
once the level is above `off`. The largest part the hub owns is the store's JSON encoding.
`rewriteIDs` rewrites trace and span ids with a regular expression per record; it is 5.6% of
all samples at this rate and is the first thing to change if the budget at 200 spans/s must be
met. This PR only measures; it changes no hub code.

## Cost of a span at `off`

`BenchmarkSpanOff` in `internal/telemetry/hub/tracer_bench_test.go` (`go test -bench SpanOff
-benchmem ./internal/telemetry/hub`) times one span with 3 attributes through the hub's tracer at
level `off`. `BenchmarkSpanNoopBare` is the same span on the OpenTelemetry noop tracer without
the hub.

| Benchmark | ns/op (6 runs) | B/op | allocs/op |
|---|---|---|---|
| `SpanOff` (hub tracer, level off) | 855 to 1030 | 280 | 4 |
| `SpanNoopBare` (OpenTelemetry noop) | 237 to 304 | 48 | 1 |

At `off` the hub's own gate is one atomic load. The extra 3 allocations (232 B) come from the
caller: the hub tracer forwards the span options to the SDK tracer through an interface, so
the attribute slice and option escape to the heap even when the call takes the noop branch. At
200 spans/s this is about 0.2 ms of CPU per second, which is below the noise floor of the sweep.
These numbers come from the same busy machine, so the ns/op values vary by about ±15%.
