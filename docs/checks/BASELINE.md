# Checks baseline (phase C0)

This page gives every later checks phase (C1 to C10) one set of facts to start from: what the budgets in the checks plan look like against today's code, every place a plugin computes status, warnings or security checks today, and which action phases have shipped. The decided and proposed answers to the plan's open questions are in [DECISIONS.md](DECISIONS.md).

When these numbers were taken, nothing in `backend/pkg/checks`, `backend/pkg/problems`, `backend/pkg/access`, `backend/pkg/graphquery` or the SDK `pkg/check` existed, so most budget rows had no like-for-like number. C2 then built the engine in `backend/pkg/checks` and measured the rows it can, in "C2 measurements" below; a Status cell says where a row was measured again. Each row says which of three things it is:

- **Measured**: a number from today's code on the nearest thing that exists (named in the row), with what that stand-in leaves out.
- **Confirmed target**: nothing exists to measure; the plan's target stays, with the reason.
- **Waiting on G0**: the row reads the graph through the hub, and `docs/graph/budgets.md` (graph phase G0) does not exist yet. These rows are filled in once it merges.

## How the numbers were taken

| Item | Value |
| --- | --- |
| Label for every number below | local approximation, 2-CPU container on Apple arm64, to be re-recorded on the reference machine class (GitHub-hosted `ubuntu-24.04`, see the last row) |
| Host code | omniview `main` at `cc4ef4617` (pins plugin-sdk `v0.43.0`) |
| Kubernetes plugin (read only) | `feature/ui-next` at `a243160` |
| Host machine | Apple M5 Max, 18 cores, 128 GiB; Docker VM with 18 CPUs and 31.3 GiB |
| Container | `docker run --cpus 2`, `GOMAXPROCS=2`, image `ci2-linux-arm64` (Go 1.27.4 and Node 26.13.0, linux/arm64), module cache mounted read only, `GOWORK=off GOTOOLCHAIN=local GOPROXY=off GOFLAGS=-mod=readonly` |
| Serialisation | every run was wrapped in `flock` on the shared bench lock, one measurement at a time |
| C2 runs | omniview `roadmap/c2-engine` (PR 4, on PR 3b). The test binary of `backend/pkg/checks` was built with `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go test -c` and run in the container above with `-test.count 5 -test.benchmem`, the passes at `-test.benchtime 3x` and the incremental legs at `20000x`; each number is the median of 5. The host was busy with other work (load average 9 to 15 on 18 cores in the final series; an earlier series at 20 to 28 was thrown away because two workers gave no gain over one in it), so two series of the same leg differ by 10% to 25%: one evaluation of the program alone took 651 ns in a quiet run and 745 ns in the final one. The tables below are from the final series. |
| Reference machine | **Decided Dec 14 (Joshua, D-Q26): the GitHub-hosted `ubuntu-24.04` runner** that the nightly benchmark job `action-performance` uses (`.github/workflows/pr.yml`, `runs-on: ubuntu-24.04`; the workflow is named "Nightly validation" and runs at 02:47 UTC by schedule or by dispatch). The repository is public, so this is the standard hosted runner. The checks plan's "recent 8-core laptop" is replaced by it, and the plan text should be read that way. The job does **not** run inside the `ghcr.io/omniviewdev/omniview-ci` container (the Linux build jobs in the same file do; this job has no `container:` key): it installs Go with `actions/setup-go` at `go-version: "1.27.3"` (linux/amd64) and the GTK and WebKit packages with `apt-get`. Job environment: `CGO_ENABLED=1 GOWORK=off GOTOOLCHAIN=local GOFLAGS=-mod=readonly`. The benchmarks run through `scripts/ci/action-benchmarks.sh`, which sets `GOMAXPROCS=2`, `LC_ALL=C` and `GOFLAGS=-mod=readonly`, builds with `-trimpath -buildvcs=false`, and runs `-test.short -test.count=5 -test.benchtime=500ms -test.benchmem -test.cpu=2`. It samples a pinned baseline and the candidate paired on the same runner and compares them, so its verdict is relative; one absolute limit already exists in the script (`query_p95_limit_ns`, 200 ms), so absolute limits have a precedent. The runner's core count and memory are not recorded by the job (its manifest has `uname -srm` and `uptime` only); GitHub's published size for standard public-repository runners is 4 vCPU and 16 GB [INFERENCE: not read from the job]. These numbers were taken in a 2-CPU container with `GOMAXPROCS=2`, which matches the script's two Go procs. What differs from the reference: Apple arm64 instead of linux/amd64, Go 1.27.4 instead of 1.27.3, and a container instead of a shared virtual machine. They are to be re-recorded on the hosted runner once C2's benchmarks exist. |

The stand-ins were throwaway test files in `backend/pkg/plugin/resource/query` and `backend/pkg/plugin/resource/graph`, plus a short Node script over `ui-next/shell/panel/problems/model.ts`. They were deleted after the runs, because C0 changes no code. C2 adds the real benchmarks named in the plan (`BenchmarkCompilePack`, `BenchmarkIncremental`, `BenchmarkRelated`, `BenchmarkFullPass`) in `backend/pkg/checks`, and then these rows are re-measured on them.

The CEL stand-in is `query.CompileFinite` and `FiniteWindow.Add` (the one compiled, schema-typed CEL path that exists today). Its fixture was a `vm` type with `name`, `signed`, `enabled` and `score` fields and 200 distinct predicates in four shapes (comparison, `startsWith`, nullable number with `has()`, modulo with `contains`). Records were prebuilt and held in memory, so admission and I/O are not counted. The window also keeps a top-20 heap, which a check would not.

## Budget rows (checks plan, "Performance budgets")

| Budget | Plan target | Today | Status | What the number is, and why the target stands |
| --- | --- | --- | --- | --- |
| Pack compile | 1,000 checks under 200 ms | 49.9 to 54.5 ms for 1,000 distinct CEL predicates (6 runs, median 53.4 ms) | Measured (CEL leg only); measured again on the engine in "C2 measurements" | `CompileFinite` for 1,000 predicates on the `vm` schema, specs decoded beforehand. It leaves out pack file parsing, binding validation and fixture loading. The CEL leg uses about a quarter of the budget, so 200 ms stays: the rest is for parse and validate. |
| Incremental evaluation | p95 under 1 ms per changed object (self and facts bindings) | One changed object, fresh window per check: 1 check p95 1.6 to 2.1 µs; 10 checks p95 18.3 to 27.0 µs; 50 checks p95 109 to 143 µs (two runs, 20,000 changed objects each) | Measured (self binding only); measured again on the engine in "C2 measurements" | Predicate cost only. It leaves out the fact lookup, dedup and the findings store write, which C2 and C3 add. Even 50 checks on one object use about 14% of the budget, so the target stays. |
| Related binding | p95 under 5 ms per subject at 3 hops, 250 nodes | Live graph `GetSubgraph(subject, 3, 3)` over 10,000 Pods, 1,000 Deployments, 50 Nodes: a Pod subject (6 nodes on average) p50 7.0 µs, p95 16.1 µs, p99 42.8 µs; a Node subject that hits the 250-node cap (2,000 samples) p50 291 µs, p95 546 µs, p99 748 µs, max 5.5 ms | Measured (live graph only); hub read waiting on G0 | This is the in-memory relationship graph, with no `Reach` filter, no cross-plugin links and no history. The related binding reads through `graphquery`, which does not exist until G1. The graph-hub row is added from `docs/graph/budgets.md` once G0 merges. The target stays: the live graph alone is about 9 times under it at the cap. |
| Full pass | 50,000 objects under 2 s and 100,000 under 5 s, with 200 checks | See "Full pass" below: 200 checks on every object take 10.8 to 11.5 s at 50,000 objects on one worker and 7.3 to 7.4 s on two workers; 20 checks per object take 1.05 s at 50,000 objects and 2.11 s at 100,000 objects on one worker | Measured; met for the per-type reading, not met for the 200-checks-on-every-object reading; met on the engine, see "C2 measurements" | **Decided Dec 14 (Joshua, D-Q23): the targets stay, with the per-type reading**: 200 checks installed, each evaluated only on objects of the type it targets, about 20 checks per object. The 200-on-every-object time is kept as a stress figure with no target. Ideas for getting more out of the engine are under "Ideas for a later optimization pass" at the end of this page. |
| Engine memory | under 64 MiB extra at 100,000 objects and 5,000 open findings | Not measurable at C0: there was no engine and no findings store. C2 measured it on the engine: 14.5 MB of heap with 100,000 subjects and 5,070 open findings, see "C2 measurements" | Confirmed target | `TestMemoryCeiling` needs the engine. The closest number that exists is the window's JS model of 20,000 problem conditions: 9.4 MiB of JS heap after GC (Node 26.13.0). That is a different heap and record, so it is context and not a baseline. |
| CPU while idle | no evaluation and no wakeups when nothing changes | Not measurable at C0: no engine. Baseline is zero passes by construction. C2's `TestIdleQuiet` holds it, see "C2 measurements" | Confirmed target | `TestIdleQuiet` counts passes over 60 s, which is a count and not a timing. It can only be written with the engine (C2). |
| Plugin calls | 0 per evaluation without detectors; 1 per 256 subjects with detectors | 0 plugin health calls today. ui-next never calls `GetHealth` (search of `ui-next/` and `packages/` finds only the runtime client definition at `packages/omniviewdev-runtime/src/resource/v2/client.ts:158`). No detector exists. | Confirmed target | Counted by search, not by benchmark. C2 has no port that reaches a plugin, so the engine makes 0 plugin calls by construction; the count with detectors is C3's. |
| UI events | at most 10 finding batches per second to ui-next | No findings stream exists. The only coalesced host to window stream of derived data flushes every 100 ms (`backend/pkg/derived/service.go:30`, `flushDelay`), which is 10 batches a second at most | Confirmed target | The plan's number matches the existing flush interval, so one coalescing rule serves both. The Problems model today is fed by direct in-window `set` calls with no batching. |
| UI rendering | 0 backend calls per row render; Problems with 10,000 rows at 60 fps | No backend call in the panel's own files today: `ui-next/shell/panel/problems/` imports nothing from the runtime or Wails (the host column-layout store it reads, `ui-next/page/columnLayout`, was not traced). The frame rate at 10,000 rows is not measured here | Confirmed target | The 60 fps row needs a browser (Chromium) and the existing nightly `render-bench.yml` scenarios, which a CPU-limited container run does not replace. C4 adds the row to the existing render-bench scenarios, with no new workflow. The six producers hold tens of rows today, so there is no 10,000-row baseline to take. |
| Preview | p95 under 2 s including the plugin's dry run | Not measurable: action P11 (the Preview lane) has not shipped. The nearest thing, Helm's separate `dry-run-install` and `dry-run-upgrade` actions, needs a cluster and a chart | Confirmed target | The plan measures this on a kind cluster in an integration test run by hand. That needs P11 first. |
| Verification | re-check scheduled within 1 s of the fix run finishing | Not measurable: no fix runs and no engine | Confirmed target | The plan's test is a fake-clock engine test, which needs C2 and C5. |
| Startup | checks add under 150 ms to first window paint; first full pass after the first relist | Checks add 0 ms today by definition. Not measured with a trace: a startup trace needs the native executable and WKWebView (`docs/development-wkperf.md`), which a container cannot run | Confirmed target | C10 takes the startup trace with and without the engine, by hand, with the wkperf recorder. |

### Full pass

Same fixture as above; records and plans prebuilt. `FiniteWindow` refuses a window after 100,000 cumulative CEL cost units or 16,384 rows (`backend/pkg/plugin/resource/query/finite.go:336`, `maxFiniteRows`), so the harness started a fresh window whenever one refused. 200 checks over 50,000 objects needed 900 windows. The engine in C2 cannot use that window as it is: it needs its own per-check cost budget, as the plan says.

| Checks | Objects | Workers | Wall time (runs) |
| --- | --- | --- | --- |
| 200, each on every object | 50,000 | 1 | 11.47 s, 10.78 s |
| 200, each on every object | 100,000 | 1 | 21.32 s |
| 200, each on every object | 50,000 | 2 | 7.34 s, 7.45 s |
| 200, each on every object | 100,000 | 2 | 14.74 s, 15.39 s |
| 20, each on every object | 50,000 | 1 | 1.050 s, 1.050 s |
| 20, each on every object | 100,000 | 1 | 2.112 s, 2.106 s |

One CEL predicate evaluation cost about 1.05 µs here (10.8 s over 10 million evaluations). Two workers gave about 1.5 times the throughput of one, not 2 times. The budget holds when each object meets about 20 checks, which is how a pack works (a check targets one resource type). It does not hold if all 200 checks ran on all 50,000 objects: 7.3 s on two workers against 2 s. The plan left the reading open; Joshua decided on Dec 14 that the per-type reading is the one the target means (D-Q23 in DECISIONS.md). C2's `BenchmarkFullPass` fixture states its mix (200 checks, about 20 per object) so that the number is comparable with this one.

## C2 measurements (the engine, PR 4)

These are the engine's own benchmarks in `backend/pkg/checks`, taken as the "C2 runs" row above says: local approximation, 2-CPU container on Apple arm64, median of 5, to be re-recorded on the hosted runner. The engine is fed by `memports.Inputs`, an in-memory adapter that copies every object it lends, and that copy is in the numbers. A real adapter, the plugin, the consumers of the sink and the UI are not.

The fixture of `BenchmarkFullPass`, `BenchmarkIncremental`, `BenchmarkRelist` and `BenchmarkMemory` is 10 types with 20 checks each in 6 predicate shapes (a check targets one type, so an object meets 20 checks: the per-type reading of D-Q23), keys 300 bytes long, one object in 256 unhealthy, facts built beforehand and a sink that counts.

| Row | Target | Measured on the engine | What the number leaves out |
| --- | --- | --- | --- |
| Pack compile | 1,000 checks under 200 ms | `BenchmarkCompilePack/load`: 76.8 ms to parse, validate, bind and compile 1,000 checks (the raw CEL leg of the same run: 40.8 ms). The engine's `LoadPacks` of the same pack: 86 ms (`BenchmarkCompilePackLoad`; 100 ms in the run of the PR 3a benchmarks) | Reading the pack file from disk |
| Incremental evaluation | p95 under 1 ms per changed object | One changed object among 50,000, through `Upsert` (table, binding, evaluation, store), p50 and p95: 1 check 1.33 and 1.79 µs; 10 checks 8.96 and 14.6 µs; 50 checks 34.8 and 51.5 µs. With the prefilter off: 1.42 and 2.79, 10.5 and 17.2, 48.0 and 68.1 µs | A plugin round trip |
| Full pass | 50,000 objects under 2 s and 100,000 under 5 s | 50,000 objects (1,000,000 evaluations): 388 ms on two workers, 609 ms on one. 100,000 objects: 820 ms on two, 1,253 ms on one. The stress case, 200 checks on every object (10,000,000 evaluations, 50,000 objects, two workers): 6.33 s, which has no target | The facts arriving from plugins (C3) |
| Relist | BASELINE idea 7 | 1% of 50,000 objects changed: 13,800 evaluations of the 1,000,000 of a full pass, 24 ms | |
| Engine memory | under 64 MiB extra at 100,000 objects and 5,000 open findings | 14.5 MB of heap with 100,000 subjects and 5,070 open findings (145 bytes for each subject), 11.4 MB with none (114 bytes): about a fifth of the target | The adapter's own copy of the objects |
| CPU while idle | no evaluation and no wakeups when nothing changes | `TestIdleQuiet`: 60 s of the fake clock with nothing changed: no evaluation and no goroutine started | |
| Plugin calls | 0 per evaluation without detectors | 0: no port of C2 reaches a plugin | Detectors (C3) |

### The cost of one evaluation (idea 1)

| Leg | ns | Allocations | What it is |
| --- | --- | --- | --- |
| `BenchmarkEvaluate/profile-options` | 745 | 9 (344 B) | the compiled program alone over a prebuilt activation, with the CEL options of the profile |
| `BenchmarkEvaluate/profile-options-with-context` | 1,063 | 12 (464 B) | the same, with a context passed to the evaluation |
| `BenchmarkEvaluate/cost-tracking-without-memory-limit` | 379 | 5 (168 B) | cost tracking on, the memory limit off |
| `BenchmarkEvaluate/no-cost-tracking` | 99 | 0 | neither |
| `BenchmarkEvaluateSubject/facts-warm` | 807 | 10 (368 B) | one check on one object, the facts already looked up |
| `BenchmarkEvaluateSubject/reset-first` | 854 | 12 (392 B) | the first check on an object, which resets the binding |
| `BenchmarkEvaluateSubject/fire-with-evidence-and-message` | 1,240 | 24 (904 B) | a check that fires, with evidence and a message |
| `BenchmarkEvaluateSubject/each-8-elements` | 5,501 | 112 (5,179 B) | a check on the 8 parts of a list |
| `BenchmarkEvaluatePack` | 16,618 | 228 (7,432 B) | 20 checks on one object, 831 ns for each |

The C0 stand-in measured 1.05 µs for an evaluation with its window around it. A CEL cost unit costs 103 ns on a light predicate (8 units, 826 ns) and 47.9 ns on a heavy one (99,378 units, 4.76 ms): the fixed cost of an evaluation dominates the light one, so the heavy figure sets `PassBudget` (R-7 in DECISIONS.md): 1,000 units are 48 µs, against the plan's 50 µs for a subject.

### Outcome of the ideas

| Idea | Outcome |
| --- | --- |
| 1. The cost of one evaluation alone | Measured: 745 ns for the program, against the stand-in's 1,050 ns. Cost tracking and the memory limit are 646 ns of it (87%), and about a third of the CPU of a full pass |
| 2. Type index and facts prefilter | Both built. The index makes an object meet the 20 checks of its type, not 200. The prefilter is kept: it decides 373,290 of 1,000,000 evaluations (37%) without CEL, and takes a full pass from 859 to 609 ms on one worker and from 528 to 388 ms on two (29% and 27%), and its allocations from 13.6 to 9.07 million. A test holds that it gives the program's answer (R-13) |
| 3. Share work between checks of one type | (b) is the design: one binding for an object serves every check of its type, and the facts are looked up once (20 checks on one object: 16.6 µs, 228 allocations). (a), common clauses, is not done: it needs the packs of C6 to show how much predicate text repeats |
| 4. Cost tracking off when the cost is bounded | Not adopted (R-14): the targets are met with it on, and a unit has to mean the same for every check for the budget to mean anything |
| 5. What limits worker scaling | Two workers gave 1.57 times one at 50,000 objects (609 to 388 ms) and 1.53 times at 100,000 (1,253 to 820 ms). Not isolated: the pass makes 9.07 million allocations and 303 MB, which the collector shares with the workers (R-15) |
| 6. Turn size | No effect: 411, 388 and 399 ms at 1,024, 4,096 and 16,384 evaluations. 4,096 stays |
| 7. Incremental later passes | Built (R-6): a relist judges what changed and what has an open finding. 24 ms for 13,800 of 1,000,000 evaluations at 1% changed |

### The findings store, as PR 3b left it (measured again in the same series)

| Row | Measured |
| --- | --- |
| `BenchmarkStoreMemory` | 1,127 bytes for a finding at 5,000 findings on 5,000 subjects (1,335 with evidence); 1,111 bytes at 100,000 findings on 100,000 subjects (111 MB); 697 bytes at 100,000 findings on 20,000 subjects |
| `BenchmarkStoreApply/clear-of-a-subject-with-no-finding` | 25.4 ns for a verdict, no allocation |
| `BenchmarkStoreApply/fire-confirms-a-finding` | 203 ns for a verdict |
| `BenchmarkStoreApply/fire-then-clear-of-a-resolved-finding` | 621 ns for a verdict |
| `BenchmarkStoreFindings` | nothing changed: 37.6 µs (2 allocations); after a change: 2.75 ms (7 allocations, 82.6 kB) |
| `BenchmarkStoreQueue` | 5,000 queued events: 28.2 ms, 5.96 MB |

### Nightly rows

They are not added to `scripts/ci/action-benchmarks.sh`. For the import path `github.com/omniviewdev/omniview/backend/pkg/checks` the leaf names are `BenchmarkCompilePack/load`, `BenchmarkEvaluateSubject/facts-warm`, `BenchmarkEvaluatePack`, `BenchmarkIncremental/checks=10`, `BenchmarkIncremental/checks=50`, `BenchmarkFullPass/objects=50000/workers=2`, `BenchmarkFullPass/objects=100000/workers=2`, `BenchmarkRelist`, `BenchmarkMemory/5000-findings`, `BenchmarkStoreApply/clear-of-a-subject-with-no-finding` and `BenchmarkStoreFindings/nothing-changed`.

## Problems registry rows (checks plan, "Budgets and tests" of the problems system)

| Budget | Plan target | Today | Status | Note |
| --- | --- | --- | --- | --- |
| Registry update | p95 under 2 ms to apply one source's change and recompute the links and groups it touches | The window's `createProblems().set`, one condition changed in a producer's list: 1,000 conditions p50 0.80 ms, p95 1.21 ms; 20,000 conditions p50 28.0 ms, p95 45.6 ms. A `set` that repeats the same 20,000 conditions: p50 5.9 ms, p95 9.4 ms (30 runs each, Node 26.13.0) | Measured (TypeScript model; no links or groups) | The cost grows with the size of the list, because each `set` compares and re-sorts the whole list. The six producers hold tens of rows today. The Go registry has to update incrementally to hold 2 ms at 20,000 records, so the target stays. |
| Search | p95 under 50 ms over 20,000 records, facets included | No search exists. Stand-in: one compiled CEL predicate over 20,000 in-memory records in a `FiniteWindow`: p50 22.5 ms, p95 27.7 ms, p99 29.2 ms (100 runs, no facets, no text match) | Measured (scan only) | The scan alone is more than half the budget, so facets and sorting have about 22 ms left. The target stays. It is the tightest row here and C4 should check it first. |
| Group recompute | incremental; a change in a 1,000-member group under 10 ms | Not measurable: no links and no groups exist | Confirmed target | Needs the registry (C4). |
| Changes before start | p95 under 300 ms with graph history, then cached | Waiting on G0 | Waiting on G0 | Reads `graphhistory.Reader.Changes` through the graph hub. The reader exists (`backend/pkg/graphhistory/reader.go`), but the reference store and the baselines are G0's. |
| Stream | at most 10 batches a second to ui-next | See "UI events" above: 100 ms flush in the derived service | Confirmed target | |
| Memory | 20,000 open records under 32 MiB without evidence | The window's JS model of 20,000 conditions: 9.4 MiB JS heap after GC | Confirmed target (Go record not measurable) | The Go record is bigger than a condition (it has links, labels and a group) and the plan caps it at 2 KiB. 20,000 times 2 KiB is 39 MiB, which is above 32 MiB, so most records must stay well under their cap. C4 measures the real record. |

The other two budgets for the problems registry, cooldown and flapping (open question 16), are not performance numbers. They need "a day of real cluster churn" as the plan says. C0 had no cluster to take that from, so the proposed 60 seconds, 3 in 10 minutes and 10 minute ceiling stand as proposed (see DECISIONS.md).

## Graph-backed rows and the G0 dependency

`docs/graph/budgets.md` does not exist in this tree. These rows get their hub-side numbers from it once G0 merges, and C0's page is updated then (or C2 does it, whichever starts first):

- Related binding at 3 hops and 250 nodes through the hub (live graph measured above).
- Changes before start, p95 under 300 ms.
- The `findings` binding and checks that read history (`History`, `Changes`, `Neighbourhood`).
- Anything in C7 that reads links across plugins and connections (needs G3 and G5b as well).

## Inventory: where a plugin computes status, warnings or security checks today

Line counts are from the files at the stated commits. "Fate" is the plan's cleanup table; nothing is deleted in C0 (C6 deletes health code after parity).

### Kubernetes plugin (`feature/ui-next` at `a243160`, paths relative to the plugin)

| # | Path | What it computes | Who reads it | Fate |
| --- | --- | --- | --- | --- |
| K1 | `pkg/plugin/resource/resourcers/health_assessors.go` (252 lines) and `PodResourcer.AssessHealth` at `pkg/plugin/resource/resourcers/pod_resourcer.go:163` | Health for Pod, Node, Deployment, StatefulSet and DaemonSet, decoded from the record body, through `AssessHealth` | `kubernetesProvider.GetHealth` (`pkg/plugin/resource/native_relationships.go:61`), then the host and the agent `health` tool. ui-next never calls it | Deleted in C6 once the k8s pack matches it; `GetHealth` itself goes in C8 |
| K2 | `pkg/plugin/resource/facts/status.go` (199 lines) | Status facts for Pods (`Phase`, `Restarts`), Deployments and StatefulSets and DaemonSets (`DesiredReplicas`, `ReadyReplicas`), Nodes (`Ready`), read from the informer object in place | Derived facts, history (`FactTrack*`), the derived engine's rules. `TestStatusFactsAgreeWithHealth` (`pkg/plugin/resource/resourcers/status_facts_test.go:49`) pins that K1 and K2 agree | Stays as the one Go source of status facts (C6) |
| K3 | `ui/src/overview/assess.ts` (175 lines) | Which Pod, Job, Node, workload, DaemonSet and claim rows fail, and how badly (`podRule`, `jobRule`, `nodeRule`, `workloadRule`, `daemonSetRule`, `claimRule`, `nextStuck`, a 5 minute stuck-claim rule, `STUCK_AFTER_MS`) | `ui/src/overview/useOverviewPage.ts`, `model.ts`, `ui/src/extensions/connection.ts` (`nodeCountOf`) | Deleted in C6 |
| K4 | `ui/src/kinds/status.ts` (55 lines), `ui/src/kinds/workload.ts` (99 lines) and the per-kind `row.ts` files (for example `pods/row.ts` 94, `nodes/row.ts` 103, `jobs/row.ts` 78, `horizontalpodautoscalers/row.ts` 103) | The state word of a row and its role (healthy, running, progress, attention, error, stopped, info); the word table is `WORDS` in `status.ts` | K3 builds on it (`byRole`); the tables draw it | **Not in the plan's cleanup table.** A fourth copy of status logic. The recommended end state (awaiting Joshua) is in DECISIONS.md, D-Q24 |
| K5 | `ui/src/podspec/security.ts` (263 lines) | Pod Security Standards checks: 25 check ids (baseline and restricted levels), per container and per Pod, with the inherited-from-Pod rule | `ui/src/podspec/tab/PodPane.tsx`, `paneModels.ts`, `sections/SecuritySection.tsx`. Pod spec tab only | Replaced by the k8s pack in C6 |
| K6 | `pkg/plugin/helm/release_resourcer.go`: descriptors `dry-run-install` (line 250) and `dry-run-upgrade` (line 263), run paths `executeDryRunInstall` (847) and `executeDryRunUpgrade` (911), dispatch at 382 to 386, fence at 324 | Previews an install or an upgrade without applying it, as two separate read actions | The action catalog and the palette | One install and one upgrade action that declare dry run through Preview (C6, needs action P11) |
| K7 | `pkg/plugin/resource/resourcers/pod_resourcer.go:303` (also `NativeKindEvents`, `health_assessors.go:238`) | Maps Kubernetes event type `Warning` to severity warning, `Normal` to normal | `GetResourceEvents` (`native_relationships.go:76`) | Goes with `GetResourceEvents` in signals S8 |

### Host (omniview `main` at `cc4ef4617`)

| # | Path | What it computes | Fate |
| --- | --- | --- | --- |
| H1 | `ui-next/plugins/host/conditions.ts` (237 lines): `pluginConditions`, `connectionConditions` (severity table `CONNECTION_SEVERITY`), `alertConditions`, `activityConditions`, `extensionConditions`, `devPluginConditions`; wired in `ui-next/plugins/host/panelTools.ts:345-383` (`problems.set(...)`), with fix offers from `panelTools.ts:258` (`fixesOf`) | The six Problems producers | Moved to Go sources in C4; the TypeScript producers and `createProblems().set` are deleted. The model is `ui-next/shell/panel/problems/model.ts` (249 lines) |
| H2 | `backend/pkg/plugin/devserver/problems.go` | Go compiler and Vite output turned into problems (`parseGoProblems`, `viteProblems`) | Publishes to the registry as the devtools source (C4) |
| H3 | `backend/pkg/activity/observations.go:589` and `frontend.go:347` (`UpsertAlert`) | A plugin's activity alert, one host-wide record each | The `alerts` source in C4 |
| H4 | SDK `HealthProvider` (`github.com/omniviewdev/plugin-sdk@v0.43.0/pkg/resource/v2/ancillary.go:117-130`: `GetHealth`, `GetResourceEvents`) | The optional plugin interface for health and events | See the next table |

### The `HealthProvider` chain, layer by layer

| Layer | Path |
| --- | --- |
| SDK interface | `plugin-sdk/pkg/resource/v2/ancillary.go:117` (`HealthProvider`); client and proto under `pkg/resource/v2/plugin/ancillary_client.go` and `proto/resource/v2/ancillary.proto` |
| Host service | `backend/pkg/plugin/resource/ancillary_service.go:266` (`GetHealth`) and `:321` (events), `service.go:77`, `service_wrapper.go:211` |
| Agent tool | `internal/mcprelay/resource_groups.go:73` (the `health` tool, group `telemetry`), `resource_tools.go:339` and `:950-959`, `authority.go:458` |
| Runtime client | `packages/omniviewdev-runtime/src/resource/v2/client.ts:158` (`GetHealth`), `resource/v2/ancillary.ts:79` (`ResourceHealth`), generated `bindings/.../servicewrapper.ts:92` |
| Kubernetes plugin | `pkg/plugin/resource/native_relationships.go:61` |
| Callers in ui-next | None |

Removal is C8 for `GetHealth` and signals S8 for `GetResourceEvents`; whichever lands second deletes the interface (checks plan, open question 1).

### Other plugin repositories (read for this page only)

Only the Kubernetes plugin implements `HealthProvider`: a search of the checked-out plugin repositories under `~/Repos/omniviewdev` for `HealthProvider` and `GetHealth` found nothing outside the Kubernetes plugin and the SDK. Two further places compute something a check could own. Neither is in the plan's cleanup table and neither is touched:

| Plugin | Path | What it computes |
| --- | --- | --- |
| AWS (`feat/aws-pages` checkout) | `ui/src/resources/status.ts` (138 lines) | A table of AWS state words to the seven display roles, the same shape as K4 |
| Containers (`main`; pins plugin-sdk `v0.2.1`) | `pkg/analyzer/checks/` (12 image checks: `healthcheck.go`, `latest_tag.go`, `root_user.go`, `sensitive_env.go`, `setuid.go` and others) | Image security and efficiency findings. Not on the current SDK or ui-next, so out of scope for the packs in this plan |

## Action phases: what has shipped

Read from `main` at `cc4ef4617`.

| Phase | State | Evidence |
| --- | --- | --- |
| P0 to P7 | Merged | #1077, #1081, #1085, #1087 to #1104 in the history; `backend/pkg/actions` has the registry, broker, consent pipeline and action-runs journal; benchmarks `BenchmarkRegistryLookup`, `BenchmarkCatalogAdmit` (`registry_test.go`), `BenchmarkActivityProgressPersist` (`backend/pkg/activity/action_baseline_test.go`), `BenchmarkMCPProjection` (`internal/mcprelay/action_baseline_test.go`) exist; the graph reader has `ActionRuns` (`backend/pkg/graphhistory/reader.go:74`) |
| P8 | Merged | #1105 (`598c3e391`); `mcpObservedIncarnationSchema` is in `backend/pkg/actions/mcp_schema.go`. Native approval hardening is #1111 (`4cfcaaa7f`) |
| P9, host catalog | **Not shipped** | The old host prefix is still in code: `backend/pkg/actions/delete.go:20-25` (`hostActionPrefix`, `DeleteActionID`, `reservedHostActionID`), `mcp.go:21`, `registry.go:284` and `:820`, `ui-next/plugins/host/actions/types.ts:3`, `project/rowMenu.ts:9`, `project/bulk.ts:20`, and `history.go:133` still hashes the old delete id |
| P10, no-shims clean-up | Not shipped | Not checked in detail; P10 does not gate any checks phase |
| P11, fix runs | **Not shipped** | `backend/pkg/invocation/invocation.go:14-19` has only the `host`, `trusted-ui` and `external-agent` origins; the broker takes `access.Approver` (`backend/pkg/access/approver.go`, P11 PR 1); there is no `RunRequest.Origin`; plugin-sdk `v0.43.0` `pkg/action.Descriptor` has no `Preview` field; the actions package has no Preview lane or pre-image |

### The six checks-driven changes belong to action P11

Checks plan, "Changes this plan needs in the action model", against the action plan's P11 text. All six are named in P11's scope and none is in code:

| Change (checks plan table) | In P11's text | In code today |
| --- | --- | --- |
| Run origin: `RunRequest.Origin{Kind, CheckID, CheckVersion, FindingID, FixID, EvidenceHash}` | "Run origin" | No |
| Automation runs: `invocation.ForAutomation(grant)`, never destructive | "Automation caller" (kind declared in graph G1, constructor in P11) | No |
| Preview: `Descriptor.Preview` and a `Preview` lane returning `action.Preview{Changes, Warnings}` | "Preview (dry run)" | No (not in SDK v0.43.0) |
| Pre-image kept for write and destructive runs with a preview | "Pre-image" | No |
| Approver: `access.Approver`, the broker's one interface | "Approver" | Yes: `backend/pkg/access/approver.go` (P11 PR 1) |
| Confirm context block above the consent window | "Confirm context" | No |

Confirmed: the six changes are P11's scope, and P11 is the only action phase checks C5, C6 (Helm dry run) and C9 wait on. The checks plan's open question 13 (one SDK minor carries all six) is answered in the plan. P9 is a dependency of C4 (host actions and the `omniview/` ids) and is not shipped either, so both P9 and P11 are still ahead of the checks phases that need them. The dependencies of P11 in other plans (graph G1 for the six principal kinds, graph G2 for `backend/pkg/access`) also do not exist yet.

## C3 measurements (checks on every connection)

The figures are taken in the 2-CPU container, and none has been taken yet. They are benchmarks, never unit tests. The nightly run does not list them yet: it measures against a pinned earlier commit, which has none of them. They are added to `scripts/ci/action-benchmarks.sh` when that pin moves past them.

| Row | Target | Benchmark or test | Measured |
| --- | --- | --- | --- |
| First findings after connect, 10,000 objects (5,000 findings, the most one check holds) | none | `BenchmarkFirstFindings` (`plugin/resource`) | Not recorded |
| Follower memory per 10,000 objects, facts only and with 1 KiB bodies | none | `BenchmarkFollowerMemory` (`plugin/resource`) | Not recorded |
| One body evaluation on a 20 KiB object, decode and withholding included | none | `BenchmarkBodyEvaluation` (`plugin/resource`) | Not recorded |
| `List`, one page of 500 over 10,000 findings | none | `BenchmarkListOnePage` (`checks/desktop`) | Not recorded |
| Events | at most 10 a second | `TestChangesAreToldAtMostOnceInAHundredMillisecondsAndTheLastAlways` (`checks/desktop`) | holds |
| Idle | no change and no clock check: no evaluation and no timer | `TestIdleQuiet` (`checks`) | holds |

## Notes found while measuring (not changed)

- The existing CEL window stops a scan at 16,384 rows and at 100,000 cumulative cost units, so the checks engine needs its own per-pass accounting rather than reusing `FiniteWindow`.
- Two workers gave 1.5 times the throughput of one, not 2 times. Allocation in the CEL path is the likely limit [INFERENCE]; C2's benchmark should report allocations per evaluation.

## C1 measurements (the evaluator in the SDK)

The C2 rows above were measured on the host's own evaluator. The evaluator is `plugin-sdk/pkg/check/eval` now. No benchmark has been run again in the container, so no row has a figure.

| Row | Benchmark | Where | Measured |
| --- | --- | --- | --- |
| Pack compile, 1,000 checks under 200 ms | `BenchmarkCompilePack` | SDK `pkg/check/eval` | Not recorded |
| The engine's load of 1,000 checks | `BenchmarkCompilePackLoad` | `backend/pkg/checks` | Not recorded |
| One evaluation | `BenchmarkEvaluate`, `BenchmarkEvaluateSubject`, `BenchmarkEvaluatePack` | SDK `pkg/check/eval` | Not recorded |
| Cost unit | `BenchmarkCostUnit` | SDK `pkg/check/eval` | Not recorded |
| Full pass, incremental, memory | `BenchmarkFullPass`, `BenchmarkIncremental`, `BenchmarkMemory` | `backend/pkg/checks` | Not recorded |
| Typed facts: compile time for a type with 10 facts, cache hit rate over a full pass | none yet | | Not recorded |

The review of the cutover counted 9.07 allocations for an evaluation of the full pass before it and 9.09 after.

## Ideas for a later optimization pass

These are ideas, not commitments. No phase owns them, none is scheduled, and none changes a target. They start from what this page measured and from the engine as the plan describes it (`index.go`, `eval.go`, `scheduler.go`, `budget.go`; a pool of workers with 4,096 evaluations per lock turn; one CEL program per check). Each says what, why a named measurement suggests it could help, and how to find out whether it does. An idea whose measurement does not show the effect is dropped. A full pass of the per-type reading already meets its targets on the stand-in, so this pass matters only if C2's `BenchmarkFullPass` on the real packs misses them, or if a stress case (all checks on all objects) becomes a real use.

What the numbers say, in one place: wall time is evaluations times a roughly constant cost per evaluation. 20 checks on 50,000 objects (1,000,000 evaluations) took 1.05 s; 200 checks on 50,000 objects (10,000,000) took 10.8 to 11.5 s on one worker; 100,000 objects took twice as long as 50,000 in every row. So the first lever is how many evaluations a pass does, and the second is the cost of one. Two workers gave 1.5 times, which is a separate question. The stand-in's cost per evaluation (about 1.05 µs) includes `FiniteWindow` work a check would not do (a top-20 heap, and a fresh window every time the window refused: 900 windows for the 200-by-50,000 run).

1. **Measure the cost of one evaluation without the stand-in around it.**
   - What: a benchmark of the compiled `cel.Program` alone over prebuilt activations, next to the `FiniteWindow` number.
   - Why: the 1.05 µs figure mixes predicate cost with window admission, heap and window restarts. Every other idea below needs the true split.
   - Measure: `-benchmem` and a CPU profile of the program-only benchmark; the idea is confirmed useful if the program alone is clearly cheaper than 1.05 µs, and the engine's number is then the target to hold. If both are equal, the window was not the cost and the rest of the list gets more weight.

2. **Index checks by resource type, and add the facts prefilter, so a pass evaluates only applicable checks.**
   - What: `index.go` as the plan describes it: checks by target type, and for checks whose predicate starts with an equality, `in` or presence test on a fact, a lookup that skips CEL for subjects that cannot match. The type index is what makes the per-type reading true. The prefilter is the further step.
   - Why: time scales with the number of evaluations (1,000,000 gave 1.05 s, 10,000,000 gave 10.8 s). Fewer evaluations is the only change that moves the number in proportion.
   - Measure: the engine reports evaluations done and evaluations skipped by the index and the prefilter, per pass. Run `BenchmarkFullPass` with the prefilter off and on over the k8s pack. If wall time falls by less than the fraction of evaluations skipped, the prefilter's own cost is the limit.

3. **Share work between checks of one type: common clauses and one activation per object.**
   - What: (a) evaluate a clause that several checks of a type repeat once per object and give the result to each check as a binding; (b) build one activation (the fact lookups) per object and run every check of that type on it, instead of building one per check and object.
   - Why: if the real packs repeat clauses (for example the same phase test), the stand-in's 200 distinct predicates understate the saving, and allocating an activation per pair would be one source of the allocation suspected at the end of the notes above.
   - Measure: first count, on the k8s pack from C6, how much predicate text is repeated across checks of one type; if little is, drop (a). For (b), compare allocations per evaluation (`-benchmem`) with an activation per pair and with one per object. Both are only worth doing if allocations per evaluation are not already near zero.

4. **Skip runtime cost tracking for checks whose static cost is provably under the limit.**
   - What: `finite.go:161` compiles with `cel.OptOptimize` and `cel.OptTrackCost`, and the engine must enforce the 100,000 cost limit per evaluation. A check whose estimated upper bound (from the type-checked expression; the cel-go estimator API is [INFERENCE: not read in this task]) is already under the limit could run without tracking.
   - Why: tracking adds work to every evaluation, and the whole stand-in measurement ran with it on.
   - Measure: the same program-only benchmark from idea 1, with tracking on and off. Dropped if the difference is within noise, or if the estimate cannot bound the checks in the real packs.

5. **Find what limits worker scaling before changing anything.**
   - What: an investigation, not a change. Two workers gave 1.5 times one in the 2-CPU container.
   - Why: candidate causes, none shown yet: allocation and garbage collection (the collector shares the two procs with the workers), a lock or shared structure in the stand-in's window and heap, memory traffic over 50,000 prebuilt records, and how the stand-in split the work (not recorded on this page, so record it first).
   - Measure, in order: run with `GOMAXPROCS` of 1, 2, 4 and 8 on a machine with that many CPUs (the 2-CPU limit hides the shape of the curve); run once with `GOGC=off` (if two workers then give close to 2 times, garbage collection is the limit); take CPU, mutex and block profiles of the two-worker run. Each cause predicts a different result, so the set separates them. Compare with `GODEBUG=gctrace=1` for the share of time in collection.

6. **Make the turn size a measured choice.**
   - What: the plan has 4,096 evaluations per worker turn, then the lock is released. The 200-by-50,000 case is 10,000,000 evaluations, which is 2,441 turns.
   - Why: at about 1.05 µs an evaluation a turn lasts about 4.3 ms, so handoff cost per turn is small if the lock is cheap, and a worry if not. This has not been measured.
   - Measure: `BenchmarkFullPass` with turn sizes of 1,024, 4,096 and 16,384 at one and two workers; keep 4,096 if there is no difference.

7. **Make the passes that follow the first one incremental, and the first one orderly.**
   - What: after a relist, re-evaluate only subjects whose read facts differ from the last evaluation's record (the plan's `usedChanged` idea), and let a full pass run in the order of what the person has open (visible types and connections first), in resumable chunks.
   - Why: the full pass is a start-up and relist cost; steady state is the incremental path, which the baseline measured at p95 109 to 143 µs for 50 checks on one changed object. A relist where 1 in 100 objects changed should cost about the changed objects, not all of them.
   - Measure: a relist fixture with a known share of changed objects; count evaluations done against subjects times applicable checks. Falsified if evaluations done exceed changed subjects times applicable checks by more than the dependents the plan requeues (the 1,024 dependents rule).

## C4 and C5 measurements

Local approximation on Apple arm64 (macOS, 18 cores, a loaded machine), 20 iterations each: allocations and bytes only. No time has been measured in the 2-CPU container, so no time is recorded.

| Path | Bound | Benchmark or test | Measured |
| --- | --- | --- | --- |
| Registry: apply one source's change, 20,000 records | allocates for changed records only | `BenchmarkPublishOneChange` (`backend/pkg/problems`) | 14 allocations, 1,192 B |
| Registry memory, 20,000 open records | under 32 MiB, no evidence | `BenchmarkRegistryMemory` and `TestTwentyThousandOpenRecordsAreHeldWithinTheBound` (`backend/pkg/problems`) | Records that hold little more than their names: 27.5 MiB, 1,441 B a record (39.1 MiB, 2,049 B while a shown record was held twice). **Records like a check's finding, with labels and a reference: 45.3 MiB, 2,377 B a record (56.9 MiB before): over the bound. The bound holds for the bare records only** |
| Search, 20,000 records, none matching, with facets | one pass; no allocation for a record that does not match | `BenchmarkSearchNoMatch` (`backend/pkg/problems/query`) | 5 allocations, 2,096 B |
| Rebuild of one connection, 20,000 findings, one change | reuses the records that did not change | `BenchmarkRebuildOneChange` (`backend/pkg/checks/problemsource`); the reuse is held by `TestAFindingIsARecordThatStaysWhileItSaysTheSame` | One object changes, on which four checks fire, so four findings change. 40,227 allocations and 29.4 MB a rebuild, about 1.5 KB a row: an unchanged record is kept, and each row is still listed, sorted and compared |
| `problems:changes` | at most 10 a second | `TestManyChangesAreAtMostTenEventsASecondAndCarryNoRow` (`backend/pkg/problems/desktop`) | held by test |
| Panel, 10,000 rows | no backend call while a row renders | `ProblemsBody.test.tsx` holds which rows render | frame rate not recorded |
| Idle | no publish, no event, no timer | `TestManyChangesAreOneRebuildInAWhileAndAnIdleSourceDoesNothing` (`backend/pkg/checks/problemsource`) | held by test for the source of checks |
| Time from the end of a fix run to the first re-check | no wait | `backend/pkg/checks/fix` tests with a clock of the test | held by test |
| The section of an object's findings | one `ForSubject` per subject | `FindingsSection.test.tsx` holds what is asked, not how often | Not recorded |
| The list of a window | one read in flight | `has one read out however often the host says it changed` (`ui-next/plugins/host/problems/store.test.ts`) | held by test |
| Ledger of fix runs | 256 entries, 32 under way for a connection | `TestThirtyTwoRunsOfAConnectionAtOnceAndNoMore` (`backend/pkg/checks/fix`) | held by test |
| Memory of a ledger entry | at most 64 KiB | none | **Not enforced, and it can be passed**: an entry keeps the values of the check's params, which the settings allow up to 64 of 4 KiB each (256 KiB), and the params and paths of its undo on top |
| Preview latency | | | Not recorded |
