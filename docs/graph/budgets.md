# Graph read budgets

The budgets that the graph queries work holds each read to, with what today's code measures beside each target. A row that today's code cannot measure says so and names the reason; it holds no number that was not measured.

The targets are p95 on graph-store's Large dataset (30 days, about 267,000 live nodes and 10.5 million versions), measured through the hub with a warm live key index. The baselines below are not that: they time the seam's reads against the in-memory reference of `graphhistorytest`, on a dataset of about 10,000 resources, so they show what the seam costs when nothing but the answer is done. A baseline far under its target does not show that the target is met. The store and the hub add to it, and the phases that add them measure that.

## Where the numbers come from

| | |
| --- | --- |
| Status | Local approximation, 2-CPU container on Apple arm64, to be re-recorded on the CI runner class. |
| Reference machine | The GitHub-hosted `ubuntu-24.04` runner of the nightly `action-performance` job in `.github/workflows/pr.yml`, with `GOMAXPROCS=2` and 5 samples (`scripts/ci/action-benchmarks.sh`). The baselines in this file are local approximations from a 2-CPU arm64 container, to be recorded again there. |
| Machine used for the baselines | A Docker container limited to 2 CPUs (`--cpus 2`, `GOMAXPROCS=2`) on an Apple M5 Max host, image `ci2-linux-arm64` (Go 1.27.4, linux/arm64, kernel 7.0.14-linuxkit). The host ran other work while the benchmarks ran: its load average was 19.0 when the first of the four runs that were compared began, and 4.0 when the last, which the tables below record, ended. |
| Backend | The in-memory reference of `backend/pkg/graphhistory/graphhistorytest` (`NewReference`). Not graph-store. Store-backed baselines on the Large fixture come from graph-store's hand-run script and are not in this table. |
| Commit | omniview `main` at `cc4ef4617`, with the working tree of the change that adds this file. Re-record after it merges. |
| Date | 2026-12-14 |
| Run | The compiled benchmark binary run with the flags of `scripts/ci/action-benchmarks.sh`: `-test.short -test.run=^$ -test.count=5 -test.benchtime=500ms -test.benchmem -test.cpu=2`. |
| Statistic | Each benchmark runs 5 samples. The table gives the median of the 5 means (`ns/op`) and the median of the 5 p95s (`p95-ns/op`: the 95th percentile of the time of one read in that sample). |

The figures move with the load of the host. Read them as an order of magnitude. The nightly run compares a candidate with a baseline measured on the same runner in the same run; it does not compare against these.

## The dataset

One environment, `estate`, in a reference that keeps its own logical clock.

- **Resources.** 50 nodes, 200 deployments in 20 namespaces, 200 replica sets (one for each deployment), 9,600 live pods (48 for each replica set) and one config map named `hot`. That is 10,051 live resources.
- **Relationships.** Each replica set is owned by its deployment, and each pod is owned by its replica set and runs on one node, with the pods spread over the 50 nodes (192 pods each).
- **History of one resource.** `hot` has 1,000 versions, one second apart.
- **A week of churn.** Over 8 days, each day replaces 20 of the pods that run on `node-00`, the busiest node: 160 pods end and 160 new ones begin, owned by the same replica sets.
- **A day of changes.** In each of the last 24 hours, 100 of the 192 pods of `node-00` change (2,400 versions).
- **Action runs.** 2,000 runs of actions, one second apart, linked to 20 nodes (100 each).

The reads start from `node-00`. A neighbourhood of depth 1 holds 193 nodes. A neighbourhood of depth 2 reaches more than the seam's cap of 250 nodes and is cut at the cap. The instant 7 days back is 7 days before the end of the last day. Changes read the last 24 hours up to 2 steps up from the node, in pages of the default 200.

The dataset is built by `newEstate` in `backend/pkg/graphquery/bench_test.go`.

## Budgets and baselines

Baselines are p95 in milliseconds with the mean in brackets, from the `BenchmarkGraphRead` leaf named in the row. A figure from another benchmark says which.

| Read or path | Budget (p95) | Baseline today | Measured by, or why it is not measurable today |
| --- | --- | --- | --- |
| Hub overhead per read (reach, locate, translate) | 2 ms, and under 10% of the read | 0.003 to 0.33 (p95 0.007 to 0.46) for the history, the neighbourhoods, the action runs and the finds; none to 0.05 (p95 0.11 to 0.13) for the changes; 0.26 (p95 0.16) for `Statement/names`; 1.16 (p95 1.70) for `Statement/relationships`. Local approximation, 2-CPU container on Apple arm64, median of 5. | The leaf `hub` minus the leaf `seam` of each read of `BenchmarkGraphRead` (`backend/pkg/graphquery/bench_test.go`), over the same dataset. The hub reads through `fixedInfo`: the reference's own `Info` scans the whole dataset and takes 1.00 (p95 1.17) ms (`Info/seam`), the hub asks it once for each read, and a store whose `Info` costs that much adds it to every read. Nothing is over the 2 ms at the reach of these leaves. The largest is `Statement/relationships`: the hub holds the answer to the rules of the seam (`StatementResult.ValidateWithin`), then translates the envelope in one pass over its bytes, asking the reach once for each type of each environment of the answer and not for each reference, and makes 16,584 allocations against 11,447 for the read. At the widest reach the plan allows, 1,024 populations (the `Wide` leaves), the overhead is 1.24 (p95 1.83) for `Statement/relationships`, 0.39 (p95 0.58) for the neighbourhood and 0.12 (p95 0.16) for the find: the allow list is laid out once for a read (`graphhistory.AllowSet`), so that a resource of an answer is one lookup and not a search of the list. Under 10% of the read: the changes (none and 1%) and `Statement/names` (7%). Over it: the history (15% to 20%), the neighbourhoods (32% to 33%), the finds (96% of a read that takes 0.003 ms), `Statement/relationships` (56%) and the action runs (35%). Those shares are of a reference that answers in microseconds, and are not measured against a store. Most of what the hub adds to a neighbourhood and a find is the naming of each resource, and most of that is `resourcev2.AddressKey` of the plugin SDK, which encodes the key with `encoding/json` and allocates 21 times for each resource. |
| Link resolution per read, up to 250 nodes | 15 ms | The hub's join: 0.10 ms more than the same read without links (0.677 against 0.576 ms, medians of five) for the keys of 150 nodes joined against the live index, the reach of the 64 distinct far ends and the 150 links and 64 nodes it makes (reference history, one key a node). The index's part: 0.040 ms (154 ns for one node) for the keys of 250 nodes of the estate shape and a lookup of each key, no allocation. Local approximation, 2-CPU container on Apple arm64, median of 5, commit 4c0dfa2fd with this change. Not measured: 16 keys a node. | `BenchmarkLinksIndex/read/nodes=250` and `read/node` in `backend/pkg/links/bench_test.go`, over the estate shape of the row below. The join that the hub makes over it is `BenchmarkNeighbourhoodLinks` in `backend/pkg/graphquery/links_bench_test.go` (`with` less `without`). |
| History, one page of 50 versions | 10 ms | 0.020 (0.013) | `History/page=50/seam`, a resource of 1,000 versions. |
| History, 1,000 versions with a field projection (check runs) | 50 ms | Not measurable today | The seam has no field projection, and a page holds at most 1,000 versions. A page of 1,000 versions without a projection takes 0.44 (0.25) in `History/page=1000/seam`. |
| Neighbourhood, depth 2, 250 nodes, now | 50 ms | 0.96 (0.69) | `Neighbourhood/now/depth=2/seam`. Depth 1, 193 nodes, takes 0.78 (0.54) in `Neighbourhood/now/depth=1/seam`. |
| Neighbourhood with links on | 1.3 times the same read without links | **Does not hold.** Container: 1.18 times (0.677 against 0.576 ms) at 4c0dfa2fd; 1.65 times (0.809 against 0.491 ms, 2,820 allocations against 1,015) at b0c8e2c5c, with the same allocations at dd9396b13. **Host**, Apple M5 Max, darwin/arm64, `-cpu=1 -benchtime=250ms -count=3`, medians: 1.53 times before (3.236 against 2.116 ms), 1.35 times after (4.062 against 3.016 ms), 1,782 allocations against 1,015 after reusing each end's admission and each group's scratch space within a read. Host load varied: compare ratios and allocations, not absolute times. | `BenchmarkNeighbourhoodLinks/with` against `/without`: a deployment of 150 pods, each referring to one of 64 serials that 64 live-only widgets of another plugin hold. The linked read returns 64 more nodes and 150 more edges. Container numbers are medians of five, 2 CPUs on Apple arm64, reference history. |
| Changes with links on | The row for `Changes` below stands: 200 ms for a first page, 50 ms for each next. The plan names no ratio to the read without links | **Holds.** A window whose links are all to live-only resources: 2.29 (1.46) with links against 1.80 (1.26) without, which is 1.16 times (the five passes read 0.96 to 1.25): the read makes no link and names the type of the widgets in `coverage.left`. A window whose widgets are recorded, which returns the 64 nodes and the 150 links as well (515 entries against 301): 3.15 (2.50) against 1.86 (1.32), 1.9 times the read without links for 1.7 times its entries; 2.81 MB and 7,238 allocations against 1.59 MB and 2,913. Local approximation, 2-CPU container on Apple arm64, median of 5, reference history, commit b0c8e2c5c, which is G5b PR 8, with the working tree that adds the benchmark. Not measured: through the provider's store, which the brief asks for as well. | `BenchmarkChangesLinks/{live,recorded}/{without,with}` in `links_bench_test.go`, over the world of `BenchmarkNeighbourhoodLinks` (a deployment of 150 pods, each referring to one of 64 serials that 64 widgets of another plugin hold, live-only in `live` and recorded in `recorded`): the changes since the start of the history, up 1 and down 2 from the deployment so that the links of its pods are in the window, in the page of 1,000 entries, which is the most a page holds. The reference gathers the window for each page, so a later page costs about this. The live end of a link is left out of a window (`TestChangesThatFollowLinksSayWhichLiveTypesTheyLeftOut`). |
| Neighbourhood at an instant 7 days back | 100 ms | 0.99 (0.69) | `Neighbourhood/at-7d/depth=2/seam`, after the week of churn described above. The reference holds its history in memory, so it does not show the extra pages that a store reads for a churny hub. |
| Neighbourhood across 4 connections | 1.5 times the single-connection number | 1.468 (2.128) for one connection, 1.498 (2.152) for four: 1.02 times (p95 1.01 times) | `Connections/Neighbourhood/now/depth=2/connections=1` and `connections=4`, through the hub only: the busiest node of the dataset, read with its own connection in reach and then with three more, each of another environment of a few resources (`graphquery.WithTargets`). Median of 5 samples in a 2-CPU container on Apple arm64 (a local approximation), while the host ran other work: the seam of the same code read 25% faster in the second binary of the run than in the first, so a figure of one leaf against another binary's is good to about that. The two leaves ran in one binary, one after the other. The find, at the first page of 50: 0.084 (0.130) before the cutover and 0.079 (0.112) after, `Find/live/hub`. |
| Linked, 50 roots, depth 1 (list columns, extension rows) | 100 ms | Not measurable today | No read of linked resources exists. |
| Extension linked read for one subject | 50 ms | Not measurable today | No linked read for extensions exists. |
| Relationships section with links | 100 ms | Not measurable today | The section does not read links yet. |
| Find, live / with removed resources | 20 ms / 50 ms | 0.005 (0.003) / 0.005 (0.003) | `Find/live/seam` and `Find/with-removed/seam`: the first page of 50 of the pods whose name starts with `pod-0`. The reference answers from a sorted index in memory, so this is the floor of a find. |
| Find by exclusive key / shared key, first page | 30 ms / 100 ms | Not measurable today | The seam carries no keys. |
| Palette identifier search | 50 ms | Not measurable today | No identifier search exists. A find matches the name prefix of one type in one environment. |
| Find by labels / by a name, first page | 20 ms, as a find | Labels: 0.182 (0.133) through the hub, 0.261 (0.210) from the seam. Name: 2.590 (1.552) through the hub, 3.175 (2.006) from the seam. A hub figure under its seam figure is the spread of two leaves of one run, not a gain: the hub adds work to the read it makes. Local approximation, 2-CPU container on Apple arm64, median of 5, reference history, commit 8111d68a9 with this change. | `FindBy/labels` (the first page of 50 of the pods that carry `rev=1`, type named) and `FindBy/name` (the one resource of any type named `pod-00001`, no type named) of `BenchmarkGraphRead`, `seam` and `hub` leaves. |
| Path, up to 6 hops / with links | 50 ms / 75 ms | Without links: 0.117 (0.071) for two relationships through the hub, 0.102 (0.058) from the seam; 1.434 (0.807) through the hub for a search that finds none and examines as many resources as it may, 1.292 (0.769) from the seam. With links: not measurable today, a path follows none yet (G5b). Local approximation, 2-CPU container on Apple arm64, median of 5, reference history, commit 8111d68a9 with this change. | `Path/2-hops` (two pods that run on one node of the dataset) and `Path/6-hops-none` (a pod to the config map `hot`, which holds no relationship, with the hops left at their bound of 6; the search ends at the bound on the resources it examines, and its truncation says `nodes`) of `BenchmarkGraphRead`, `seam` and `hub` leaves. |
| Explain, related / unrelated | 50 ms, as a path | Related, one relationship: 0.008 (0.006) through the hub, 0.003 (0.002) from the seam. Unrelated, one relationship: 0.102 (0.062) through the hub, 0.100 (0.057) from the seam. The hub adds the reach and the translation of one chain, and reads the history once. Local approximation, 2-CPU container on Apple arm64, median of 5, reference history, commit 8111d68a9 with this change. | `Explain/related` (a pod and the node it runs on) and `Explain/unrelated` (a pod and the config map `hot`) of `BenchmarkGraphRead`, `seam` and `hub` leaves; the seam leaf asks `Path` for one relationship in either direction, which is what an explanation asks. |
| Changes, 24 hours, 2 hops, first page / each next page | 200 ms / 50 ms | 8.72 (4.73) / 8.66 (4.65) | `Changes/first-page/seam` and `Changes/next-page/seam`. The next page is the sixth, asked by its cursor. The reference gathers the whole window for each page, so a later page costs about what the first does. |
| Diff, 24 hours | 100 ms | 2.389 (1.726) through the hub, 2.257 (1.639) from the seam; 7 days: 5.266 (3.059) through the hub, 4.479 (2.487) from the seam. Local approximation, 2-CPU container on Apple arm64, median of 5, reference history, commit 8111d68a9 with this change. | `Diff/24h` and `Diff/7d` of `BenchmarkGraphRead`, `seam` and `hub` leaves: the busiest node and the resources up to two relationships above it, between the instant a day or a week before the end of the last day and that end. The reference answers from memory, so this is the floor of a diff. |
| Statement, default caller budget | 200 ms, refused before running when the plan's cost is over budget | 6.09 (3.57) and 1.41 (0.90) | `Statement/names/seam`: the names of the pods, cut at the reference's default bound of 1,000 rows. `Statement/relationships`: replica sets with the relationships they hold. A refusal before the run is not measurable today: the seam carries no plan cost. |
| Live fallback, neighbourhood depth 2, a 10,000-resource connection | 100 ms | 55 (median of three runs of five samples; the 15 samples lie between 46.9 and 73.3) | `TestGraphLiveMeasureNeighbourhoodOfATenThousandResourceConnection` (`GRAPH_LIVE_MEASURE=1`), up 2 and down 2, 201 nodes, over populations that sources already hold: the walk and not the plugin's listing. See "Live fallback (G5)" below. |
| Live key index at the Large estate | 48 MiB | 25.6 MiB (heap 26.8 MB, the index's own account 25.8 MB) for the estate shape, 66,704 key-bearing resources, with the declarations of links L3. Every one of the Large estate's 266,819 resources bearing keys, one each (a Pod refers to the repository of its images), takes 54.6 MiB (heap 57.3 MB): over the 48 MiB, so the bounds hold 162,377 of them in 32.0 MiB for one connection and count 104,442 as left out. Graph G5b's shapes, built again in the same session, take 25.8 MiB and 60.1 MiB (129,635 held, 137,184 left out): one key for a Pod in place of two takes 9% less, because the keys are a small part of what the index holds of a resource. Local approximation, 2-CPU container on Apple arm64, median of 5. | `BenchmarkLinksIndex/build/estate`, `build/pods` and `build/pods-unbounded` in `backend/pkg/links/bench_test.go`, one connection, the heap after a collection less the heap before, beside the index's own account of what it holds (within 4% of it). The estate shape is the part of the Large estate that declares keys as `BenchmarkIngestWithKeys/estate` does, a quarter of its resources: a node that refers to the instance it runs on, a service account that refers to a role, an Ingress with four keys and a Service of type LoadBalancer with two, which is the most the Services can hold, for a Service of another type holds none; the pods shape gives every pod a reference to the repository of its images. A cold list takes 0.2 s for the first shape and 0.3 to 0.4 s for the others. omniview `main` at `479416466` with the working tree of links L3 PR 2. |
| Ingest with keys | under 5% more CPU than without | Estate shape: 3,116 ns for each member against 2,948 for `project`, 5.7% more (the leaves taken in turn, nine rounds of 2 s, median of each), and 3.9% more in turns inside one process (`BenchmarkIngestWithKeysInTurns`, 200 rounds, median of 10 runs). With the conditions taken off it is 3.8%: they add nothing that the runs can tell. Pods shape: 4,564 ns, 54.8% and 49.8% more. Graph G5b's declarations gave about 39% there (two one-off runs in turns, 38% and 40%); a Pod now reads a second path, `spec.initContainers.#.image`, which almost no Pod has, and a path that is absent keeps the scan going to the end of the body: without it the shape is 35% (one run). A pass allocates 1.6% more bytes and 0.7% more objects on the estate shape (77 KB and 800), 6.5% and 2.9% on the pods shape. Local approximation, 2-CPU container on Apple arm64, host load average 8 to 25 during the runs. | `BenchmarkIngestWithKeys/estate` and `/pods` against `BenchmarkGraphIngest/project` in `backend/pkg/plugin/resource/graph_ingest_keys_bench_test.go`: the same 3,200 members, the declarations of the Kubernetes plugin as links L3 gives them (the conditions included), read through the Doc that the edges are read through, and checked against the extractor of the SDK before the timer starts. `BenchmarkIngestWithKeysInTurns` takes one pass of each variant in turn, so that the ratio holds on a machine that does other work: run it with `-benchtime=200x`. The side without keys is 2,612 ns for each member in [`docs/links/BASELINE.md`](../links/BASELINE.md), measured on a quieter day; the figures here are against the `project` of the same run. omniview `main` at `479416466` with the working tree of links L3 PR 2. |
| Watch, commit to delivery | 750 ms | 0.0020 to a nudge, 0.030 to the delta that a waiting `Next` returns | `WatchCommitToNudge` and `WatchCommitToNext` in `watch_bench_test.go`, the registry's part only, for the first commit after a quiet interval, which is told at once; a commit inside the 250 ms interval of the last is told when it ends, so a burst costs a watch at most four nudges a second whatever its length. The nudge is told by a goroutine of its owner's, which calls the host's emitter, and the figure counts that call. `WatchCommitToNext` is read from the reference, which answers from the whole of its history, so its rig is built again every 256 commits. The sink's own delay before it reports a commit is not in these figures, and the number over the store is the one of graph-store's script. Median of 5 samples in a 2-CPU container on Apple arm64 (a local approximation). |
| Watch, 1,000 idle watches | under 1 ms added per commit, no wakeups between commits | 0.000015 per commit | `WatchCommitted/idle=1000`: a notice of a commit that none of 1,000 watches follows costs 15 ns and allocates nothing, the same as with one watch; with no watch it is 3 ns (one atomic load). When all 1,000 follow it, `WatchCommitted/matching=1000` costs 0.0005 for each notice after the first of an interval, and `WatchFanout/watches=1000` costs 0.17 from the commit to a nudge of each of them, handed to the goroutine that tells their owner (35 allocations). Nothing runs between commits: the registry has one goroutine, blocked, and one timer, armed only while a watch waits for its interval (`TestWatchNothingRunsForWatchesWhenNothingIsMarked`), and the goroutines and the state stay bounded under load (`TestWatchTheRegistryHoldsOneGoroutineAndBoundedStateUnderLoad`). A watch costs 1,561 B with an entry of its own and 409 B when it shares one (`WatchMemory`, heap held after 1,000 watches). A watch of a neighbourhood that a burst of 30 commits a second does not touch costs 5 reads of one row and no nudge a second, and a watch of the connection 5 nudges and no read (`WatchBurst`). Same machine and flags as above. |
| Watch, a change of the live key index, 1,000 watches that follow links, 10 of them reading the connection | Under 1 ms added per commit (the row above). Link resets have a separate one-second floor per entry. | Before per-owner admission and the one-second floor: 0.029 for the call that marks the ten, 0.023 for a call that finds them marked already, and 0.030 from the call to the nudges of the ten, handed to the goroutine of their owner. The worst case, every one of the 1,000 reading the connection: 0.048, 0.024 and 0.243. Local approximation, 2-CPU container on Apple arm64, median of 5, commit b0c8e2c5c. | `BenchmarkWatchLinksChanged/watches=1000/reading={10,1000}/{first,marked,delivered}` in `watch_bench_test.go`: each watch follows a different neighbourhood, with eight rules in force of which the last joins the kind that changed. `first` marks entries and wakes the pump after a quiet interval; `marked` measures another change while those marks wait; `delivered` includes the pump turn. The first change after a quiet interval is due immediately; further changes coalesce independently of data resets (`TestWatchLinksAgreementAndThrottle`). What a link reset costs a page is under "A connection whose keys keep changing" below. |
| Agent tool result | 32 KiB by default | Not measurable today | There is no agent tool for the graph and no output budget package. |
| Graph page, applying a delta of 20 changes | 16 ms to re-render, 0 nodes moved | Not measured here | The benchmarks of this change are Go benchmarks. The page's vitest bench joins the existing nightly `render-bench` run when the delta is applied by the page. |

One read that the table has no row for is timed as well: a page of 50 action runs of a resource that has 100 takes 0.088 (0.051) ms in `ActionRuns/page=50/seam`.

## Measurements

The reference and the hub over it, from `BenchmarkGraphRead` in `backend/pkg/graphquery/bench_test.go`: the median of 5 samples, in a 2-CPU container on Apple arm64 (a local approximation), in milliseconds. The overhead is the hub minus the seam.

| Leaf | Seam mean | Seam p95 | Hub mean | Hub p95 | Overhead mean | Overhead p95 | Share of the hub's read | Hub B/op | Hub allocs/op |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| `History/page=50` | 0.013 | 0.020 | 0.016 | 0.027 | 0.003 | 0.007 | 20% | 43,880 | 441 |
| `History/page=1000` | 0.251 | 0.438 | 0.294 | 0.557 | 0.043 | 0.119 | 15% | 850,928 | 8,034 |
| `Neighbourhood/now/depth=1` | 0.540 | 0.783 | 0.806 | 1.157 | 0.266 | 0.374 | 33% | 674,093 | 5,878 |
| `Neighbourhood/now/depth=2` | 0.686 | 0.960 | 1.020 | 1.422 | 0.334 | 0.462 | 33% | 896,552 | 7,536 |
| `Neighbourhood/at-7d/depth=2` | 0.694 | 0.990 | 1.027 | 1.429 | 0.333 | 0.439 | 32% | 898,744 | 7,673 |
| `Find/live` | 0.003 | 0.005 | 0.067 | 0.094 | 0.064 | 0.090 | 96% | 71,385 | 1,390 |
| `Find/with-removed` | 0.003 | 0.005 | 0.066 | 0.094 | 0.063 | 0.089 | 96% | 71,481 | 1,396 |
| `Changes/first-page` | 4.726 | 8.721 | 4.699 | 8.847 | none | 0.125 | none | 6,415,312 | 11,246 |
| `Changes/next-page` | 4.651 | 8.660 | 4.703 | 8.769 | 0.052 | 0.108 | 1% | 6,415,544 | 11,249 |
| `Statement/names` | 3.568 | 6.094 | 3.832 | 6.255 | 0.264 | 0.162 | 7% | 9,273,294 | 28,326 |
| `Statement/relationships` | 0.899 | 1.413 | 2.062 | 3.113 | 1.164 | 1.699 | 56% | 2,257,817 | 16,584 |
| `ActionRuns/page=50` | 0.051 | 0.088 | 0.079 | 0.121 | 0.028 | 0.032 | 35% | 41,313 | 318 |
| `Wide/Neighbourhood/now/depth=2` | 2.429 | 2.686 | 2.821 | 3.267 | 0.392 | 0.581 | 14% | 1,027,223 | 7,540 |
| `Wide/Find/live` | 0.172 | 0.181 | 0.289 | 0.336 | 0.117 | 0.155 | 41% | 202,060 | 1,394 |
| `Wide/Statement/relationships` | 4.451 | 4.957 | 5.688 | 6.787 | 1.237 | 1.830 | 22% | 2,396,935 | 16,589 |

The `Wide` leaves read the same dataset as a caller whose reach holds 1,024 populations, the most the plan allows: the five types of the dataset behind 1,019 types that hold nothing (`widened` in `bench_test.go`). The seam reads the same resources for it, which is why its own time is higher for the statement and the neighbourhood: the reference searches the list for each resource it reads.

The reference's own `Info` (`Info/seam`) takes 0.999 ms (p95 1.167) because it scans the dataset to say how large it is. The hub asks `Info` once for each read, and in these leaves it reads through `fixedInfo`, which answers from what `Info` said once.

The host service that the hub replaced, as it was measured before, from `backend/pkg/plugin/resource/graph_history_read_bench_test.go` (now `graph_query_read_bench_test.go`: `BenchmarkGraphQueryNeighbourhood` and `BenchmarkGraphQueryReads`), on the same machine, the same day and the same flags, while the host load average was 4.6. These report means only.

| Benchmark | Mean, ms | B/op | allocs/op |
| --- | --- | --- | --- |
| `Neighbourhood/nodes=10/types=18/namespaces=10` | 0.043 (0.040 to 0.051) | 60,921 | 559 |
| `Neighbourhood/nodes=100/types=18/namespaces=10` | 0.378 (0.348 to 0.391) | 526,347 | 4,894 |
| `Neighbourhood/nodes=250/types=18/namespaces=10` | 1.039 (0.977 to 1.131) | 1,293,419 | 12,101 |
| `Neighbourhood/nodes=100/types=152/namespaces=10` | 0.378 (0.361 to 0.419) | 526,349 | 4,894 |
| `Neighbourhood/nodes=250/types=18/namespaces=300` | 1.386 (1.275 to 1.414) | 1,337,041 | 12,105 |
| `Reads/changes` | 0.457 (0.406 to 0.484) | 567,151 | 4,891 |
| `Reads/find` | 0.452 (0.428 to 0.521) | 462,938 | 6,167 |
| `Reads/history` | 0.007 (0.005 to 0.007) | 7,279 | 70 |
| `Reads/coverage` | 0.101 (0.095 to 0.104) | 49,156 | 688 |
| `Reads/statement` | 0.764 (0.748 to 0.984) | 615,499 | 8,777 |
| `Reads/catalog` | 0.096 (0.086 to 0.118) | 67,259 | 1,406 |
| `Reads/info` | 0.004 (0.004 to 0.006) | 5,072 | 52 |

## Live fallback (G5)

A connection that the history holds nothing of is answered by a walk of the connection as it is now (`resource.GraphLive`), over the same extractor the history is recorded with. The walk reads the populations that its frontier needs from the sources of the connection, and keeps every limit the live graph had: at most 64 populations, 128 MiB of metadata and of retained members for one walk, 256 MiB of retained members, 128 MiB of scratch and 32 MiB of results for all walks together, at most 10,000 resources reached, a neighbourhood of at most 250 nodes and depth at most 5.

| What | Measured |
| --- | --- |
| Dataset | One connection of two types: 100 owners and 9,900 members, 10,000 resources. A member names its owner (an incoming `owns` declaration) and uses one other owner. Each type is held by a source that has listed it. The walk starts from one owner, up 2 and down 2: 201 nodes, 396 edges. |
| Time of one walk | Median 55 ms. Each run takes five samples, each the median of 20 walks, and a run's median of the five was 55.0, 52.3 and 59.1 ms (the samples were 52.6 to 55.8, 49.7 to 53.1 and 46.9 to 73.3 ms). The budget is 100 ms. |
| Allocated by one walk | 45.5 MiB (median of the samples, the same in the three runs). |
| Retained by one walk | At most 14.8 MiB of the 256 MiB aggregate retention ledger, sampled while the walks ran. |
| Machine | A local approximation, 2-CPU container on Apple arm64: `docker run --cpus 2`, `GOMAXPROCS=2`, image `ci2-linux-arm64` (Go 1.27.4, linux/arm64). The test binary was built with `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go test -tags purego -c` and run in the container, one run at a time under the shared bench lock. The host was busy with other work: its load average was 28 when the first run began and 24 when the third ended. To be re-recorded on the reference machine class. |
| Commit | omniview `main` at `45052e2ad` with the working tree of G5 PR 3a. |

The time is the walk over sources that already hold their populations. The first walk of a connection whose populations no source holds also pays the plugin's listing of them, which no number here includes.

## A connection whose keys keep changing (G5b PR 8)

A watch that names a connection is told of a change of its live keys as a reset with the cause `links`, which the follower tells a page as a change of its data. The registry coalesces these over a floor of one second for each watch entry, whatever the rate of the changes
(`TestWatchLinksAgreementAndThrottle`), so a watch is told of them at most once a second, and a page reads again at most once a second for them. The commits of the connections a watch names, which a page that names a far connection is told of as it is of its own, share the watch's 250 ms
interval: a watch is nudged at most four times a second for all its causes together, however many connections it names.

What reads again is what the page keeps current, not only its links: each part of the page reads once a signal has come since its last read began (`startable` in `ui-next/graph/core/model.ts`). On the Graph page that is the neighbourhood, and while they are shown the changes and the coverage of the
axis, the versions and the details of the selected resource, and the finder's list. The neighbourhood is the hub's join of the links over the history, and where the connection records nothing it is the walk of the connection as it is now (the row "Live fallback" above: 55 ms for 10,000 resources).
A page names its own connection and the connections that the links of its graph reach (32 together at most, `GRAPH_WATCH_MAX_TARGETS`), so **a connection whose keys keep changing costs every visible page whose graph reaches it about one such re-read a second, for as long as it changes**
(and up to four a second when the connection records and commits that often, as its own commits always cost). The Relationships section of a detail page reads the neighbourhood and nothing else, at the same rates.

What bounds it: a lane has one read in flight, and signals that come while it runs are one more read after it, never a pile; a page that is hidden reads nothing and reads once when it is shown; and the reads are calls of the person's window, which holds at most 8 of the 16 shared
slots at once (`access.CallLimit`). Not measured as a whole: no benchmark drives a page against a churning index. What one re-read costs is the rows above, and the rate is the floor's.

## Selector edges (G5)

The ingest records the edges of a selector (a service's `spec.selector`) and records the selecting resource again when the labels of a candidate change. These are what that costs, measured in the same container and with the same flags as the baselines above (a local approximation, 2-CPU container on Apple arm64, median of 5 samples; commit omniview `main` at `6a6b903ba` with the working tree of G5 PR 2). The dataset is one namespace of 500 services and 5,000 pods. In "distinct" each service selects by its own value of `app` and so selects 10 pods, and a relabelled pod moves between two services. In "shared" every service selects by one value of `tier`, which 10 pods carry, and the relabelled pod is one of them, so the change alters all 500 selections. A budget is not set: no read waits for this work, which runs in the source of the selecting type, after the pass that found the change.

| Leaf | ns/op | B/op | allocs/op | What it times |
| --- | --- | --- | --- | --- |
| `graphextract` `BenchmarkSelectorChange/indexed/distinct` | 490 | 171 | 4 | `Index.Put` of the relabelled pod and `Index.Drain`: the 2 holders to record again are found |
| `graphextract` `BenchmarkSelectorChange/scan/distinct` | 26,150 | 7 | 0 | The same answer from a walk over all 500 selectors, which is what a change costs without an index (what the cache of the old live graph did, until the index replaced it and G5 PR 3b deleted it; the live fallback uses the index) |
| `graphextract` `BenchmarkSelectorChange/indexed/shared` | 81,316 | 17,120 | 12 | The worst case: 500 holders marked, sorted and drained |
| `graphextract` `BenchmarkSelectorChange/scan/shared` | 27,754 | 16 | 0 | The walk over 500 selectors, for the same worst case |
| `graphextract` `BenchmarkSelectorSelect` | 618 | 500 | 5 | One selection that selects 10 of 5,000 pods: the shortest posting of its pair, and the pods in it |
| `graphextract` `BenchmarkSelectorRelease/remove=500/of=5000` | 65,801 (131.6 per holder) | 0 | 0 | The removal of 500 holders while the index holds 5,000 selections, as a namespace that is deleted does, under the lock every source of the connection shares. A removal reads the selections of its holder and no other. It took 16,792,385 (33,585 per holder) when the index found them by reading all the selections it held |
| `graphextract` `BenchmarkSelectorRelease/remove=500/of=500` | 63,463 (126.9 per holder) | 0 | 0 | The same 500 holders removed while 500 are held: 1,373,596 before. The cost of a holder is the same at either size, which it was not before (2,747 and 33,585) |
| `resource` `BenchmarkGraphIngestSelectors/service/distinct` | 3,759 per service | 7,760 per service | 29.5 per service | The edges of one service: the body read, the selection answered by the index, the 10 edges made, the digest |
| `resource` `BenchmarkGraphIngestSelectors/relabel/distinct` | 7,730 | 15,672 | 62 | One pod relabelled: the holders found and the 2 services recorded again |
| `resource` `BenchmarkGraphIngestSelectors/relabel/shared` | 1,839,662 | 3,892,459 | 14,748 | The worst case: the 500 services recorded again, which is 500 times what one service costs |

The two `Release` rows were measured before and after the index kept its selections by holder, in one container session with the two builds taking turns (3 rounds of 3 samples, median of 9), with the same flags. The other `graphextract` rows were measured that way too, and none moved by more than 6% (the walks, which do not use the index, moved by up to 3%); the `resource` rows were measured on the build before it, and rest on those.

The index holds, for each candidate, its name and one pointer for each label, and a pair of label key and value once however many candidates carry it. A selector that names no pair (an empty selector, or expressions alone) is tested for every change of its scope, and so is as costly as the walk.

## Run them

```sh
GOWORK=off go test -run '^$' -bench GraphRead -benchmem ./backend/pkg/graphquery/
```

That gives a quick local figure. To record a baseline, build the test binary for the container and run it with the flags above:

```sh
GOWORK=off GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go test -tags server -c -o /tmp/graphquery.test ./backend/pkg/graphquery
docker run --rm --cpus 2 -e GOMAXPROCS=2 -v /tmp:/out <a linux/arm64 image> /out/graphquery.test \
  -test.short '-test.run=^$' -test.count=5 -test.benchtime=300ms -test.benchmem -test.cpu=2 '-test.bench=^(BenchmarkGraphRead)$'
```

The benchmarks of the links (`BenchmarkNeighbourhoodLinks`, `BenchmarkChangesLinks` and `BenchmarkWatchLinksChanged`, which the rows "Neighbourhood with links on", "Changes with links on" and "Watch, a change of the live key index" read) run in the same container with `'-test.bench=^(BenchmarkNeighbourhoodLinks|BenchmarkChangesLinks|BenchmarkWatchLinksChanged)$'`, built for the container itself and not cross-compiled. Their rows took five passes of one binary, `-test.count=1` and `-test.benchtime=500ms` each, so that a leaf and the one it is compared with ran side by side in every pass.

Run one measurement at a time on a machine. When a row of this table becomes measurable, add its leaf to `BenchmarkGraphRead` or to the benchmarks of the hub, and replace "Not measurable today" with the figure and the commit.

## The nightly run

The leaves of `BenchmarkGraphRead` (in `backend/pkg/graphquery`, each with the leaves `seam` and `hub`) are not yet rows of the nightly `action-performance` run. That run times every listed row at the pinned baseline (`BASELINE_HOST_SHA` in `.github/workflows/pr.yml`) as well as at the candidate, and the pin does not contain these benchmarks, so a row listed before the pin moves would fail the run. The rows join `scripts/ci/action-benchmarks.sh` and `scripts/ci/action-benchmarks.test.mjs` in the change that moves the pin, and from then on `scripts/ci/action-budgets.mjs` fails the run when the median of a row regresses by more than 10%.

## For graph-store

`hostglue/kit_test.go:81` turns every History not-found into nil, so `sentenceReachRoots` will fail there until that wrapper is deleted (not a G3 failure).
