# Graph read budgets

The budgets that the graph queries work holds each read to, with what today's code measures beside each target. A row that today's code cannot measure says so and names the reason; it holds no number that was not measured.

The read targets are p95 on graph-store's Large dataset (30 days, about 267,000 live nodes and 10.5 million versions), measured through the hub with a warm live key index. The reference baselines below are not that: they time the seam's reads against the in-memory reference of `graphhistorytest`, on a dataset of about 10,000 resources, so they show what the seam costs when nothing but the answer is done. A baseline far under its target does not show that the target is met. The store and the hub add to it, and the phases that add them measure that. The [page and canvas measurements](#live-changes) time updates after delivery, not reads.

## Where the numbers come from

| | |
| --- | --- |
| Status | Local approximation, 2-CPU container on Apple arm64, to be re-recorded on the CI runner class. |
| Reference machine | The GitHub-hosted `ubuntu-24.04` runner of the nightly `action-performance` job in `.github/workflows/pr.yml`, with `GOMAXPROCS=2` and 5 samples (`scripts/ci/action-benchmarks.sh`). The reference read baselines are local approximations from a 2-CPU arm64 container, to be recorded again there. |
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
- **Action runs.** 2,000 runs of actions, one second apart, linked to 20 nodes (100 each). They precede the week of churn. The leaves of `ChangesWindow` record 200 more (`benchLateRuns`), one second apart and linked to the same nodes, after the day of changes, so that a window of the last day holds runs: the other leaves are read before they exist.

The reads start from `node-00`. A neighbourhood of depth 1 holds 193 nodes. A neighbourhood of depth 2 reaches more than the seam's cap of 250 nodes and is cut at the cap. The instant 7 days back is 7 days before the end of the last day. Changes read the last 24 hours up to 2 steps up from the node, in pages of the default 200.

The dataset is built by `newEstate` in `backend/pkg/graphquery/bench_test.go`.

## Budgets and baselines

Baselines are p95 in milliseconds with the mean in brackets, from the `BenchmarkGraphRead` leaf named in the row. A figure from another benchmark says which.

| Read or path | Budget (p95) | Baseline today | Measured by, or why it is not measurable today |
| --- | --- | --- | --- |
| Hub overhead per read (reach, locate, translate) | 2 ms, and under 10% of the read | 0.003 to 0.33 (p95 0.007 to 0.46) for the history, the neighbourhoods, the action runs and the finds; none to 0.29 (p95 none to 0.17) for the windows of changes. No measurable overhead for `Statement/names`. `Statement/relationships`: 0.916 (p95 1.224); **over the time budget at 1,024 populations**: `Wide/Statement/relationships` 2.594 (p95 3.164). Both relationship reads exceed the share target (47% and 35%). Local approximation, 2-CPU container on Apple arm64, median of 5. | The leaf `hub` minus the leaf `seam` of each read of `BenchmarkGraphRead` (`backend/pkg/graphquery/bench_test.go`), over the same dataset. Both leaves of a statement ask for the plan and the run. The hub checks whole-population grants before asking and names and admits each resource of the answer once. See “Measurements” below for the wide profile. The hub reads through `fixedInfo`: the reference's own `Info` scans the whole dataset and takes 1.00 (p95 1.17) ms (`Info/seam`), the hub asks it once for each read, and a store whose `Info` costs that much adds it to every read. Other wide overheads: 0.39 (p95 0.58) for the neighbourhood and 0.12 (p95 0.16) for the find. Under 10% of the read: windows of changes (none to 5%), `Statement/names` and `Statement/guest` (7%). Other reads over it: history (15% to 20%), neighbourhoods (32% to 33%), finds (96% of a read that takes 0.003 ms) and action runs (35%). Those shares are measured against the reference, not a store. |
| Link resolution per read, up to 250 nodes | 15 ms | The hub's join: 0.10 ms more than the same read without links (0.677 against 0.576 ms, medians of five) for the keys of 150 nodes joined against the live index, the reach of the 64 distinct far ends and the 150 links and 64 nodes it makes (reference history, one key a node). The index's part: 0.040 ms (154 ns for one node) for the keys of 250 nodes of the estate shape and a lookup of each key, no allocation. Local approximation, 2-CPU container on Apple arm64, median of 5, commit 4c0dfa2fd with this change. Not measured: 16 keys a node. | `BenchmarkLinksIndex/read/nodes=250` and `read/node` in `backend/pkg/links/bench_test.go`, over the estate shape of the row below. The join that the hub makes over it is `BenchmarkNeighbourhoodLinks` in `backend/pkg/graphquery/links_bench_test.go` (`with` less `without`). |
| History, one page of 50 versions | 10 ms | 0.020 (0.013) | `History/page=50/seam`, a resource of 1,000 versions. |
| History, 1,000 versions with a field projection (check runs) | 50 ms | 1.02 (0.68) | `HistoryProjection/page=1000/projection/hub`: a page of the 1,000 versions of a config map that holds two facts in each, asked for one of them by name (`attributes`). The same page without `attributes` takes 0.49 (0.27) in `HistoryProjection/page=1000/whole/hub`: the reference decodes the facts of each version to project them (19,055 allocations against 9,053), and the hub adds about 50 allocations and 0.04 ms in both. Host numbers: see "The reads of G4 PR 9" below. |
| Neighbourhood, depth 2, 250 nodes, now | 50 ms | 0.96 (0.69) | `Neighbourhood/now/depth=2/seam`. Depth 1, 193 nodes, takes 0.78 (0.54) in `Neighbourhood/now/depth=1/seam`. |
| Neighbourhood with links on | 1.3 times the same read without links | **Does not hold.** Container: 1.18 times (0.677 against 0.576 ms) at 4c0dfa2fd; 1.65 times (0.809 against 0.491 ms, 2,820 allocations against 1,015) at b0c8e2c5c, with the same allocations at dd9396b13. **Host**, Apple M5 Max, darwin/arm64, `-cpu=1 -benchtime=250ms -count=3`, medians: 1.53 times before (3.236 against 2.116 ms), 1.35 times after (4.062 against 3.016 ms), 1,782 allocations against 1,015 after reusing each end's admission and each group's scratch space within a read. Host load varied: compare ratios and allocations, not absolute times. | `BenchmarkNeighbourhoodLinks/with` against `/without`: a deployment of 150 pods, each referring to one of 64 serials that 64 live-only widgets of another plugin hold. The linked read returns 64 more nodes and 150 more edges. Container numbers are medians of five, 2 CPUs on Apple arm64, reference history. |
| Changes with links on | The row for `Changes` below stands: 200 ms for a first page, 50 ms for each next. The plan names no ratio to the read without links | **Holds.** A window whose links are all to live-only resources: 2.29 (1.46) with links against 1.80 (1.26) without, which is 1.16 times (the five passes read 0.96 to 1.25): the read makes no link and names the type of the widgets in `coverage.left`. A window whose widgets are recorded, which returns the 64 nodes and the 150 links as well (515 entries against 301): 3.15 (2.50) against 1.86 (1.32), 1.9 times the read without links for 1.7 times its entries; 2.81 MB and 7,238 allocations against 1.59 MB and 2,913. Local approximation, 2-CPU container on Apple arm64, median of 5, reference history, commit b0c8e2c5c, which is G5b PR 8, with the working tree that adds the benchmark. Not measured: through the provider's store, which the brief asks for as well. | `BenchmarkChangesLinks/{live,recorded}/{without,with}` in `links_bench_test.go`, over the world of `BenchmarkNeighbourhoodLinks` (a deployment of 150 pods, each referring to one of 64 serials that 64 widgets of another plugin hold, live-only in `live` and recorded in `recorded`): the changes since the start of the history, up 1 and down 2 from the deployment so that the links of its pods are in the window, in the page of 1,000 entries, which is the most a page holds. The reference gathers the window for each page, so a later page costs about this. The live end of a link is left out of a window (`TestChangesThatFollowLinksSayWhichLiveTypesTheyLeftOut`). |
| Neighbourhood at an instant 7 days back | 100 ms | 0.99 (0.69) | `Neighbourhood/at-7d/depth=2/seam`, after the week of churn described above. The reference holds its history in memory, so it does not show the extra pages that a store reads for a churny hub. |
| Neighbourhood across 4 connections | 1.5 times the single-connection number | 1.468 (2.128) for one connection, 1.498 (2.152) for four: 1.02 times (p95 1.01 times) | `Connections/Neighbourhood/now/depth=2/connections=1` and `connections=4`, through the hub only: the busiest node of the dataset, read with its own connection in reach and then with three more, each of another environment of a few resources (`graphquery.WithTargets`). Median of 5 samples in a 2-CPU container on Apple arm64 (a local approximation), while the host ran other work: the seam of the same code read 25% faster in the second binary of the run than in the first, so a figure of one leaf against another binary's is good to about that. The two leaves ran in one binary, one after the other. The find, at the first page of 50: 0.084 (0.130) before the cutover and 0.079 (0.112) after, `Find/live/hub`. |
| Linked, 50 roots, depth 1 (list columns, extension rows) | 100 ms | 1.62 (1.11) for 50 replica sets, 0.24 (0.16) for 50 pods | `Linked/50-replicasets/hub` and `Linked/50-pods/hub`: the first hop of 50 resources of one type in one read of the history, the first 10 of the 49 resources each replica set is linked to listed (500 nodes, 1.8 MB) and the node and the replica set of each pod. The hub adds 0.45 and 0.10 ms to the seam's read of the same roots, which includes the admission of each root before the history is asked and of each resource it lists before the list is cut. Host numbers: see "The reads of G4 PR 9" below. |
| Extension linked read for one subject | 50 ms | Not measurable today | No linked read for extensions exists. |
| Relationships section with links | 100 ms | Not measurable today | The section does not read links yet. |
| Find, live / with removed resources | 20 ms / 50 ms | 0.005 (0.003) / 0.005 (0.003) | `Find/live/seam` and `Find/with-removed/seam`: the first page of 50 of the pods whose name starts with `pod-0`. The reference answers from a sorted index in memory, so this is the floor of a find. |
| Find by exclusive key / shared key, first page | 30 ms / 100 ms | Not measurable today | The seam carries no keys. |
| Find, count of 20 types in one scope / in every scope | 100 ms | 0.05 (0.03) / 0.17 (0.16) | `FindCount/20-types/scope/hub` and `FindCount/20-types/every-scope/hub`: the sidebar's request, 20 types (the 5 of the dataset and 15 more of 20 resources each) in the namespace `ns-00` and in every scope, one row for each type, from one count of the history. The seam counts the same populations in 0.010 (0.008) and 0.041 (0.037) ms. Host numbers: see "The reads of G4 PR 9" below. |
| Neighbourhood with attributes and counts | 1.5 times the same read without them | **Holds.** 1.40 times (0.211 against 0.150 ms, 1,861 allocations against 915) with the facts of its nodes and the counts of its first hop, 1.17 times (0.175 against 0.150 ms) with the facts alone; at p95 1.39 and 1.17 times | `NeighbourhoodFacts/facts-and-counts/hub` and `facts/hub` against `plain/hub`: the neighbourhood of a replica set (its 48 pods and its deployment), its pods holding two facts, the facts of both asked for, the counts by relationship, direction and type of the first hop with a count of the pods by a fact. Host numbers: see "The reads of G4 PR 9" below. |
| Dependents, a node that 192 pods run on / a replica set that owns 48 pods | None in the plan | 0.11 (0.09) / 0.03 (0.02) | `Dependents/node/hub` and `Dependents/replicaset/hub`: a total and a count by type from the two walks of the default table, two counts of the history. The seam's two calls take 0.103 (0.079) and 0.026 (0.019) ms. Host numbers: see "The reads of G4 PR 9" below. |
| Palette identifier search | 50 ms | Not measurable today | No identifier search exists. A find matches the name prefix of one type in one environment. |
| Find by labels / by a name, first page | 20 ms, as a find | Labels: 0.182 (0.133) through the hub, 0.261 (0.210) from the seam. Name: 2.590 (1.552) through the hub, 3.175 (2.006) from the seam. A hub figure under its seam figure is the spread of two leaves of one run, not a gain: the hub adds work to the read it makes. Local approximation, 2-CPU container on Apple arm64, median of 5, reference history, commit 8111d68a9 with this change. | `FindBy/labels` (the first page of 50 of the pods that carry `rev=1`, type named) and `FindBy/name` (the one resource of any type named `pod-00001`, no type named) of `BenchmarkGraphRead`, `seam` and `hub` leaves. |
| Path, up to 6 hops / with links | 50 ms / 75 ms | Without links: 0.117 (0.071) for two relationships through the hub, 0.102 (0.058) from the seam; 1.434 (0.807) through the hub for a search that finds none and examines as many resources as it may, 1.292 (0.769) from the seam. With links: not measurable today, a path follows none yet (G5b). Local approximation, 2-CPU container on Apple arm64, median of 5, reference history, commit 8111d68a9 with this change. | `Path/2-hops` (two pods that run on one node of the dataset) and `Path/6-hops-none` (a pod to the config map `hot`, which holds no relationship, with the hops left at their bound of 6; the search ends at the bound on the resources it examines, and its truncation says `nodes`) of `BenchmarkGraphRead`, `seam` and `hub` leaves. |
| Explain, related / unrelated | 50 ms, as a path | Related, one relationship: 0.008 (0.006) through the hub, 0.003 (0.002) from the seam. Unrelated, one relationship: 0.102 (0.062) through the hub, 0.100 (0.057) from the seam. The hub adds the reach and the translation of one chain, and reads the history once. Local approximation, 2-CPU container on Apple arm64, median of 5, reference history, commit 8111d68a9 with this change. | `Explain/related` (a pod and the node it runs on) and `Explain/unrelated` (a pod and the config map `hot`) of `BenchmarkGraphRead`, `seam` and `hub` leaves; the seam leaf asks `Path` for one relationship in either direction, which is what an explanation asks. |
| Changes, 24 hours, 2 hops, first page / each next page | 200 ms / 50 ms | 8.72 (4.73) / 8.66 (4.65) | `Changes/first-page/seam` and `Changes/next-page/seam`. The next page is the sixth, asked by its cursor. The reference gathers the whole window for each page, so a later page costs about what the first does. |
| Diff, 24 hours | 100 ms | 4.24 (3.04) through the hub, 2.12 (1.48) from the seam; 7 days: 6.55 (4.05) through the hub, 4.26 (2.26) from the seam. Local approximation, 2-CPU container on Apple arm64, median of 5, reference history, commit `b9a8ea453` (the change on main at `cebaad970`) with the working tree of the commit that follows it, host load average 5.5 when the run began and 4.8 when it ended. | `Diff/24h` and `Diff/7d` of `BenchmarkGraphRead`, `seam` and `hub` leaves: the busiest node and the resources up to two relationships above it, between the instant a day or a week before the end of the last day and that end. The reference answers from memory, so this is the floor of a diff. The hub leaf also reads the runs that the diff carries, which the seam leaf does not: the neighbourhoods at the two instants that scope them and one read of the runs, so that it takes about twice the seam. The window holds no run: those of the dataset precede it, so this is the cost of looking and not of what is found. |
| Changes with the runs of the window merged in, 24 hours, 2 hops, around one resource, first page / each next page | 200 ms / 50 ms | 9.92 (6.08) / 9.98 (6.02), against 9.92 (6.12) / 10.10 (6.17) for the reads of the history that the hub makes for the same page. Local approximation, 2-CPU container on Apple arm64, median of 5, reference history, same machine, run and commit as the row above. | `ChangesWindow/around-one-resource/first-page` and `next-page`, leaves `hub` and `seam`. The runs come after every change of the window, which is the worst place for them (`benchLateRuns`): every page reads the neighbourhood of the resource at the end of the window and at its start, which scope the runs, and the runs of the populations they hold, until it reaches them. The seam leaf makes those reads on every page too, with the changes: four reads of the history for a page. The window names its end, and a window that has none fixes it from its first page of changes and asks for nothing more. A window whose runs come before its changes reads them once. |
| Changes with the runs of the window merged in, 24 hours, populations of a connection, first page / each next page | 200 ms / 50 ms | 8.94 (5.38) / 9.26 (5.58), against 9.06 (5.28) / 9.09 (5.29) for the reads of the history that the hub makes for the same page. Same machine, run and commit as the row above. | `ChangesWindow/populations/first-page` and `next-page`, leaves `hub` and `seam`: the changes of every population of the connection and its runs (the late runs too), in pages of the default 200. |
| Action runs of the populations of a connection, a page of 50 | 100 ms | 0.472 (0.325), against 0.400 (0.274) for the seam's read of the same page. Same machine, run and commit as the row above. | `ActionRunsOfPopulations/page=50`, leaves `hub` and `seam`: the 2,000 runs of the dataset that touched the nodes, oldest first, with the nodes each touched. |
| Statement, default caller budget | 200 ms for live-graph plans, refused before running when the plan's cost is over budget | Reference, plan and run together: 7.77 (4.55) for `Statement/names/seam` and 1.58 (1.02) for `Statement/relationships/seam`; through the hub 7.03 (4.12) and 2.80 (1.93). See the version 3 measurements below. The guest and explain figures are from the earlier run at `a139618fc`: a statement that fits the guest budget, through the hub, 0.16 (0.12) in `Statement/guest`; the plan alone, 0.018 (0.012) in `Statement/explain/relationships`. Store, Large profile, 3 simulated days: the slowest measured live-graph plan that fits the guest budget runs in 117.5 ms (p95), see "Statement budget of a guest" below. Local approximation, 2-CPU container on Apple arm64, median of 5. | `Statement/names` (the names of the pods, cut at the reference's default bound of 1,000 rows), `Statement/relationships` (replica sets with the relationships they hold), `Statement/explain/names` and `Statement/explain/relationships` (the plan alone, as a window's Explain asks for it) and `Statement/guest` (a statement of a guest that names its start and asks for the rows of the budget) of `BenchmarkGraphRead`. The `seam` leaf of a statement makes the two reads of the history that the hub makes, so that hub minus seam is what the hub adds. |
| Statement, explain first: what the hub adds, for a statement that fits | under 0.5 ms | 0.008 (p95 0.012): `Statement/guest` hub 0.118 (0.157) against its seam leaf, which makes the plan and the run, 0.110 (0.144); 132 allocations against 86. A request for the plan alone: 0.008 to 0.012 (0.011 to 0.018) through the hub against 0.002 to 0.003 (0.004 to 0.005) from the seam, 75 to 82 allocations, for a plan of one round and for one of two. Store, through the glue: the plan takes 0.04 to 0.14 ms (p95 0.07 to 0.41) for plans of one to four rounds. Local approximation, same run and commit as the row above. | `Statement/guest` and `Statement/explain/*` of `BenchmarkGraphRead`, leaves `hub` and `seam`; the store's figures are the plan columns of the table of "Statement budget of a guest". |
| Live fallback, neighbourhood depth 2, a 10,000-resource connection | 100 ms | 55 (median of three runs of five samples; the 15 samples lie between 46.9 and 73.3) | `TestGraphLiveMeasureNeighbourhoodOfATenThousandResourceConnection` (`GRAPH_LIVE_MEASURE=1`), up 2 and down 2, 201 nodes, over populations that sources already hold: the walk and not the plugin's listing. See "Live fallback (G5)" below. |
| Live key index at the Large estate | 48 MiB | 25.6 MiB (heap 26.8 MB, the index's own account 25.8 MB) for the estate shape, 66,704 key-bearing resources, with the declarations of links L3. Every one of the Large estate's 266,819 resources bearing keys, three quarters of them Pods that hold two each (the repository and the digest of their image), takes 63.3 MiB (heap 66.3 MB, the index's own account 60.1 MB): over the 48 MiB, so the bounds hold 148,747 of them in 32.0 MiB for one connection and count 118,072 as left out. With one repository key for each Pod, built from `main` in the same session, the shape takes 58.8 MiB (162,377 held, 104,442 left out): the digest costs 8.4% of the resources held. Measured 2026-12-26 at a load average of about 140 on the M5 Max; the byte and resource counts were the same in all five rounds. Local approximation, 2-CPU container on Apple arm64, median of 5. | `BenchmarkLinksIndex/build/estate`, `build/pods` and `build/pods-unbounded` in `backend/pkg/links/bench_test.go`, one connection, the heap after a collection less the heap before, beside the index's own account of what it holds (within 4% of it for the estate shape, about 9% apart for the pods shape). The estate shape is the part of the Large estate that declares keys as `BenchmarkIngestWithKeys/estate` does, a quarter of its resources: a node that refers to the instance it runs on, a service account that refers to a role, an Ingress with four keys and a Service of type LoadBalancer with two, which is the most the Services can hold, for a Service of another type holds none; the pods shape gives every pod a reference to the repository and one to the digest of its image. A cold list takes 0.2 s for the first shape and 0.3 to 0.4 s for the others. omniview `main` at `479416466` with the working tree of links L3 PR 2. |
| Ingest with keys | under 5% more CPU than without | Estate shape: 3,116 ns for each member against 2,948 for `project`, 5.7% more (the leaves taken in turn, nine rounds of 2 s, median of each), and 3.9% more in turns inside one process (`BenchmarkIngestWithKeysInTurns`, 200 rounds, median of 10 runs). With the conditions taken off it is 3.8%: they add nothing that the runs can tell. Pods shape, where a Pod states its repository and its digest: 61.8% more than `project` in turns inside one process (median of five runs of 100 rounds, 58.5% to 71.1%), against 36.9% with the declarations this replaced (repository of the containers and the init containers), measured in turns with it on 2026-12-26 at a load average of about 140. Those replaced declarations had a row for the init containers that the plugin never declared: with the plugin's own declarations, a second measurement on 2 CPUs (load average 69 to 110, noisy) put the shape at 31% to 41% over no keys before the digest and 62% to 87% with it, which for a full listing of 10,000 Pods is 26 to 41 ms more than with no keys. The leaves taken apart spread by more than 15% at that load and give no figure. A Pod now reads `status.containerStatuses.#.imageID`, far into its body, and a digest has no in-place read as a repository has: a pass of the pods shape allocates 7.91 MB and 118,803 objects, against 4.69 MB and 102,002 before and 4.39 MB and 98,800 without keys. A pass allocates 1.6% more bytes and 0.7% more objects on the estate shape (77 KB and 800), 80% and 20% on the pods shape. Local approximation, 2-CPU container on Apple arm64; host load average 8 to 25 during the estate runs, about 140 during those of the pods shape. | `BenchmarkIngestWithKeys/estate` and `/pods` against `BenchmarkGraphIngest/project` in `backend/pkg/plugin/resource/graph_ingest_keys_bench_test.go`: the same 3,200 members, the declarations of the Kubernetes plugin as links L3 gives them (the conditions included), read through the Doc that the edges are read through, and checked against the extractor of the SDK before the timer starts. `BenchmarkIngestWithKeysInTurns` takes one pass of each variant in turn, so that the ratio holds on a machine that does other work: run it with `-benchtime=200x`. The side without keys is 2,612 ns for each member in [`docs/links/BASELINE.md`](../links/BASELINE.md), measured on a quieter day; the figures here are against the `project` of the same run. omniview `main` at `479416466` with the working tree of links L3 PR 2. |
| Watch, commit to delivery | 750 ms | 0.0020 to a nudge, 0.030 to the delta that a waiting `Next` returns | `WatchCommitToNudge` and `WatchCommitToNext` in `watch_bench_test.go`, the registry's part only, for the first commit after a quiet interval, which is told at once; a commit inside the 250 ms interval of the last is told when it ends, so a burst costs a watch at most four nudges a second whatever its length. The nudge is told by a goroutine of its owner's, which calls the host's emitter, and the figure counts that call. `WatchCommitToNext` is read from the reference, which answers from the whole of its history, so its rig is built again every 256 commits. The sink's own delay before it reports a commit is not in these figures, and the number over the store is the one of graph-store's script. Median of 5 samples in a 2-CPU container on Apple arm64 (a local approximation). |
| Watch, 1,000 idle watches | under 1 ms added per commit, no wakeups between commits | 0.000015 per commit | `WatchCommitted/idle=1000`: a notice of a commit that none of 1,000 watches follows costs 15 ns and allocates nothing, the same as with one watch; with no watch it is 3 ns (one atomic load). When all 1,000 follow it, `WatchCommitted/matching=1000` costs 0.0005 for each notice after the first of an interval, and `WatchFanout/watches=1000` costs 0.17 from the commit to a nudge of each of them, handed to the goroutine that tells their owner (35 allocations). Nothing runs between commits: the registry has one goroutine, blocked, and one timer, armed only while a watch waits for its interval (`TestWatchNothingRunsForWatchesWhenNothingIsMarked`), and the goroutines and the state stay bounded under load (`TestWatchTheRegistryHoldsOneGoroutineAndBoundedStateUnderLoad`). A watch costs 1,561 B with an entry of its own and 409 B when it shares one (`WatchMemory`, heap held after 1,000 watches). A watch of a neighbourhood that a burst of 30 commits a second does not touch costs 5 reads of one row and no nudge a second, and a watch of the connection 5 nudges and no read (`WatchBurst`). Same machine and flags as above. |
| Watch, a change of the live key index, 1,000 watches that follow links, 10 of them reading the connection | Under 1 ms added per commit (the row above). Link resets have a separate one-second floor per entry. | Before per-owner admission and the one-second floor: 0.029 for the call that marks the ten, 0.023 for a call that finds them marked already, and 0.030 from the call to the nudges of the ten, handed to the goroutine of their owner. The worst case, every one of the 1,000 reading the connection: 0.048, 0.024 and 0.243. Local approximation, 2-CPU container on Apple arm64, median of 5, commit b0c8e2c5c. | `BenchmarkWatchLinksChanged/watches=1000/reading={10,1000}/{first,marked,delivered}` in `watch_bench_test.go`: each watch follows a different neighbourhood, with eight rules in force of which the last joins the kind that changed. `first` marks entries and wakes the pump after a quiet interval; `marked` measures another change while those marks wait; `delivered` includes the pump turn. The first change after a quiet interval is due immediately; further changes coalesce independently of data resets (`TestWatchLinksAgreementAndThrottle`). What a link reset costs a page is under "A connection whose keys keep changing" below. |
| Agent tool result | 32 KiB by default | The largest measured answer was 32,523 bytes (`large/find`). | `BenchmarkGraphTools`, `reply-B` for the tool leaves below. |
| Agent tool overhead | Report the difference from the hub | 0.0068–0.1587 ms added at p95 on the small fixture; 0.5749–7.2413 ms for the three large answers. | `BenchmarkGraphTools`, paired hub and tool reads below. |
| Agent follow, commit to delivery | 750 ms | 0.0238 median and 0.0528 p95, from the history's announcement of a commit to the reply of a follow that was waiting. | `BenchmarkAgentFollow` in `backend/pkg/graphtools/follow_bench_test.go`: a follow that waits for 30 s, a commit that is the first of its interval, the reference history of the tool examples. The hub's clock is stepped, so the figure holds the registry, the read after the wake, the mapping, `Redact`, `Fit`, `Quote` and the encoding, and not the 250 ms interval, the relay's transport or the client. Local approximation, 2-CPU container on Apple arm64, median of 5 runs of 1 s, `main` at `4ef4809a3` with this change. |
| Agent follows, 16 parked | No wakeups between commits | 16.9 KB held by each parked follow (heap and goroutine stack, median of 5). No turn of the registry and no timer but the ends of the waits over 29 s of the hub's clock. | `BenchmarkParkedFollows` (two follows for each of eight sessions) and `TestParkedFollowsRunNothingBetweenCommits`. Same machine, run and commit as the row above. |
| Graph page, applying 20 changes to 250 resources | 16 ms to re-render, 0 nodes moved | Mean 3.0724 ms, p99 4.836 ms, maximum 8.3 ms (489 samples; p95 not reported). No surviving node moved. No extra neighbourhood read. | Styled Graph page in Chromium, Rings, applying a delta through the host binding. `pnpm bench:render bench/render/graph-delta.bench.tsx`, load 13.35. Separate from the [Flow canvas and placement measurements](#live-changes). |
| Graph page, 4,096 input nodes reduced to at most 250 drawn, laid out and routed (Smart Graph F3, plan line 705) | 16 ms, first call and warm | **First call: does not hold.** p95 of 23.4 to 25.3 ms right and 26.6 to 29.8 ms down with the changes below, against 26.1 to 27.0 and 28.8 to 32.5 ms on main without them (three rounds of 20 first calls, the two builds alternating, one-minute load 7.3 to 7.9; before F5, at `ddadd2c3e` and load 2.6 to 4.1: 23.3 and 35.6 ms). **Warm: under it, 6.3 to 6.8 ms right and 8.2 to 9.1 ms down at p95 in the same rounds** (main: 7.9 to 8.5 and 9.5 to 10.3), **but no run at a load under 4 has been made since F5 merged.** | `pnpm bench packages/kit/src/components/GraphCanvas/shape.bench.ts --run` (the shaper, the model and the flow layout with its routes; the first call in a new worker, warm after 20 calls), and the alternating rounds in "Shape, layout and routes of 4,096 inputs (F3)" below. |

One read that the table has no row for is timed as well: a page of 50 action runs of a resource that has 100 takes 0.088 (0.051) ms in `ActionRuns/page=50/seam`.

The leaves `Changes/first-page` and `Changes/next-page` of the rows above now read what a page of changes holds with its runs. Their `seam` leaf reads the changes alone, so the hub leaf is further from it than it was: in the run of the rows of the runs, 6.07 (p95 9.76) ms against 4.52 (p95 8.70) for the first page, and 4.77 (p95 8.90) against 4.53 (p95 8.61) for the next. The difference is the reads of the history that the runs of the window ask for, which the leaves `ChangesWindow/around-one-resource` give to the seam too, and there the hub is within the noise of the run of the seam's reads. `ActionRuns/page=50` was 0.098 (p95 0.161) ms against 0.077 (p95 0.143) when the form of the request was added (commit `8111d68a9`, host load average 18.7), and is not measured again here: its request is the type of the two forms, which adds a check of the form and nothing else.

## Graph canvas

**Card size.** Every flow figure on this page was measured with cards 44 high (stacks and folded groups 64), before F11, except the rows of the table "Smart Graph budgets, row by row (F13)" below: those were measured again with the 64-high cards of F11, and keep the earlier figures beside the new ones (see [Cards 44 high against 64 high](#cards-44-high-against-64-high-f11)). Cards are 64 high since F11. The [decision](DECISIONS.md#chips-findings-hover-cards-and-a-card-of-one-size-f11) has the drawn area of each input at both sizes and a paired scratch timing of the layout. The other tables under this heading keep their dated numbers, taken with 44-high cards.

These are baselines, not passes for the proposed shape, routing or page budgets. Run `pnpm bench packages/kit/src/components/GraphCanvas/flow.bench.ts --run` at the repository root. This times the current `flow` layout on a prepared graph, not data loading, React or painting. The release with 4,096 members is drawn in full here, not folded.

Local desktop, 2026-12-16: Apple M5 Max, macOS 27.0.1, Node 26.12.0, load averages 6.37 / 8.39 / 7.64. Each cell is p95 in ms. First calls use 20 separate cold samples per input and direction; warm calls use 60 samples after warmup. Repeat on an idle reference machine before making a release decision.

| Input | Right first | Right warm | Down first | Down warm |
| --- | ---: | ---: | ---: | ---: |
| Release | 1.673 | 0.149 | 1.615 | 0.121 |
| Cluster, 60 nodes | 2.145 | 0.227 | 2.187 | 0.234 |
| Cluster, 250 nodes and 500 links | 3.382 | 0.992 | 3.465 | 0.892 |
| Release, 4,096 members | 38.111 | 22.601 | 37.956 | 22.533 |
| Dependency cycle | 1.235 | 0.080 | 1.360 | 0.076 |
| Network path | 1.635 | 0.116 | 1.666 | 0.104 |

The [renderer comparison](DECISIONS.md#graph-canvas-renderer-f0) is separate. The 20-change page row measures Rings, not Flow.

### Smart Graph budgets, row by row (F13)

**Rows 702 to 705 are judged with the page's thread slowed 4 times, not on the machine as it is** ([the decision](DECISIONS.md#the-graphs-time-budgets-are-judged-on-a-slowed-page-decided)). The figures below come from an Apple M5 Max, which is far faster than what most people use. Each one that was taken without the slowdown compares one build with another, and a "holds" beside it is not a budget met. The verdicts of these rows are in [the page's thread, slowed](#the-pages-thread-slowed-4-times).

The twelve rows of the performance table of the Smart Graph layout and live status plan (lines 702 to 713), each with a number or a dated "not yet measured". Rows 702 to 706 and 708 were measured twice on 2026-12-20: at `d4be74019` (`main` with F0 to F10 and F12, cards 44 high) and at `e7f36e86d` (`main` with F11, cards 64 high). Both are kept; the second is the figure of the row. The machine is an Apple M5 Max (18 CPUs), macOS 27.0.1 and Node 26.12.0; the browser rows ran in Playwright's Chromium with production React. It ran other work: the one-minute load average is given for each run and **none was under 4** (5.8 to 16.5 for the runs with 64-high cards, with 15-minute averages of 24 to 33), so a row that sits within a millisecond of its budget is marked and is not shown met or missed until a quiet run repeats it. The benches give p95 in ms (the browser bench gives the mean and p99), and the first call and the steady state are apart.

| Plan line | Budget (p95) | Measured, 2026-12-20 | Verdict |
| --- | --- | --- | --- |
| 702: shape, layout and routing of 250 drawn nodes and 500 lines | 8 ms | Cards 64 high, `e7f36e86d`, four runs at one-minute loads of 5.8 to 16.5; the lowest p95 of the four, and the highest in brackets. `flow.bench.ts`, cluster of 250 nodes and 500 lines (layout and routes, no shaping): right first 10.7 (13.3), warm 2.3 (15.6: one stall of the host, the other three 2.3 to 2.6); down first 10.5 (14.8), warm 2.1 (2.3). `shape.bench.ts`, 250 inputs drawn as 225 nodes and 475 lines (shaper, model, layout and routes): right first 12.2 (15.1), warm 2.6 (3.6); down first 11.7 (15.3), warm 2.1 (2.8). Before F11 (cards 44 high, `d4be74019`, load 6.2 to 6.3): `flow.bench` right first 11.4, warm 2.5, down first 16.0, warm 3.4; `shape.bench` right first 12.3, warm 2.5, down first 11.5, warm 2.5. | **Warm holds. First call does not** (10.5 to 12.2 at best against 8), as with 44-high cards. The table of 2026-12-16 above timed the layout before F1 to F3 and is not comparable. |
| 703: a live update of 20 changes on 250 nodes, placement and partial re-route | 4 ms, 0 surviving nodes moved | `steady.bench.ts`, cards 64 high, four runs at loads of 5.8 to 16.5 (lowest, highest in brackets): right first 6.5 (11.2), warm 1.8 (2.5); down first 5.9 (8.7), warm 1.7 (3.0). No survivor moved and none waited in any sequence of any run. Before F11 (44 high, `d4be74019`, load 7.4): right first 5.55, warm 1.78; down first 5.29, warm 1.69. | **Warm holds, zero moved holds. First update does not** (5.9 to 6.5 at best against 4; 5.3 to 5.6 with 44-high cards, as in the earlier runs below: 5.5 and 4.8, and 5.4 to 5.7 around the cold-loop commit). |
| 704: the same update at 1,000 drawn nodes | 12 ms, 0 moved | `steady.bench.ts`, cards 64 high, four runs at loads of 5.8 to 16.5 (lowest, highest in brackets): right first 11.5 (15.6), warm 5.1 (6.6); down first 11.9 (16.9), warm 5.3 (7.4). Zero moved. Before F11 (44 high, `d4be74019`, load 7.4): right first 11.65, warm 5.59; down first 11.49, warm 4.86. | **Within a millisecond of the budget in the best run (11.5 and 11.9 against 12) and over it in the others (11.5 to 16.9): not shown met until a run at a load under 4.** The same at 44 high (11.6 and 11.5 at best). Before the cold-loop commit it was 14.1 and 14.2, and the commit's own runs were never quiet. |
| 705: 4,096 input nodes reduced to at most 250 drawn, laid out and routed | 16 ms | `shape.bench.ts`, 4,096 nodes and 13,884 lines drawn as 235 nodes and 887 lines, cards 64 high, four runs at loads of 5.8 to 16.5 (lowest, highest in brackets): right first 25.0 (32.6), warm 6.9 (9.6); down first 27.4 (65.3, a stall of the host), warm 7.4 (31.6, the same stall). Before F11 (44 high, `d4be74019`, load 6.3): right first 22.2, warm 6.0; down first 26.5, warm 8.1. | **Warm holds. First call does not** (25.0 and 27.4 at best against 16; 22.2 and 26.5 with 44-high cards; 23.4 to 25.3 and 26.6 to 29.8 in the alternating rounds below). |
| 706: the Graph page applying a delta of 20 changes | 16 ms to re-render, 0 nodes moved | The canvas alone, 250 flow cards and 500 links in Chromium (`graph-canvas.bench.tsx`, ten removed and ten added), cards 64 high, two runs at loads of 6.8 and 7.4: mean 3.24 and 3.54, p99 6.5 and 6.3 over 464 and 424 samples (44 high, load 7.2 to 9.0: mean 2.95, p99 4.89 over 508). The page over the host binding in Rings (`graph-delta.bench.tsx`, no survivor moved in any run): mean 3.96 and 4.05, p99 6.5 and 6.9 in two runs alternating with a tree of F10 (cards 44 high; mean 3.84 and 4.13, p99 6.1 and 10.9), at loads of 7.2 to 9.2. Three runs of this tree a few minutes before, when the host was busier (load 7.0 to 7.8, 15-minute average 27 to 28), gave mean 5.9 to 6.4, p99 10.0 to 13.5 and one sample of 19.7. An earlier figure from before F8 to F11, undated: mean 3.07, p99 4.84 ("Budgets and baselines" above, load 13.4). | **Holds** (p99 6.3 to 13.5 against 16), and F11 did not change it: the page costs the same in the F10 tree and in this one at the same time. Not moving is a unit test of the steady placer (row 703). The page row in Structure is not measured: the Graph page draws Rings until a person chooses Structure, and the bench drives Rings. |
| 707: pan or zoom, one frame | 0 React commits, 0 layout calls, one transform write | `GraphCanvas.test.tsx`: "coalesces a drag to one transform per frame without React commits or layouts, then keeps the final hit target" and "coalesces wheel bursts to one transform per frame without committing in a detail band…"; `GraphCanvas.status.test.tsx`: "pans a drawing that carries status without a React commit, a layout or a route". Frame time, native WKWebView with the `wkperf` build on 2026-12-16 (F0, before the cards): 0 active commits in 24 drag steps and 3 times 36 wheel steps, 1 and 3 browser layouts, callback interval p95 18 ms (["Graph camera during input"](DECISIONS.md#graph-camera-during-input)). | **The counts hold** (tested). **Frame time with cards: not yet measured (2026-12-20).** No `wkperf` trace of the flow with cards exists in this repository. |
| 708: a status-only batch on 50 nodes | 0 layout calls, 0 route calls, 8 ms to re-render | `GraphCanvas.status.test.tsx`: "shows 50 status changes on cards and lines with no layout, no route and no reshape, and no box moves" and "updates a status word and edge role without reshaping, laying out or moving focus, camera or route". `graph-canvas.bench.tsx`, cards 64 high, two runs at loads of 6.8 and 7.4: 50 activity changes mean 0.90 and 1.02, p99 1.5 and 2.8 over 1,663 and 1,468 samples; 20 changes mean 0.51 and 0.81, p99 0.90 and 2.5; 50 live status words and roles mean 1.43 and 1.62, p99 2.3 and 3.8 over 1,046 and 924 samples. With 44-high cards (load 7.2 to 9.0): 50 changes mean 0.97, p99 1.56; 20 changes mean 0.52, p99 0.90; 50 live status mean 1.45, p99 2.60. | **Holds** (the zeros tested, p99 3.8 at most against 8). |
| 709: one batch of motion | settled within 600 ms, never more than 60 moving elements | `GraphCanvas.motion.test.tsx`: "settles a batch of 20 changes within 600 ms and moves no more than 60 elements"; `motion.test.ts` (the plan from two scenes: the 600 ms cap, the limits of 60, 150 and 151). Dropped frames for 20 changes at 250 nodes, Playwright, 2026-12-20: Chromium 0 and 0 with motion on and off; WebKit 5 and 10 on, 3 and 4 off ([the decision](DECISIONS.md#graphcanvas-motion-decided-f10)). | **The 600 ms and 60 hold** (tested). **Dropped frames in native WKWebView: not yet measured (2026-12-20).** Motion ships off until a `wkperf` trace is taken. |
| 710: animations at rest | 0, one second after the last change | `GraphCanvas.motion.test.tsx` counts `document.getAnimations()` after every sequence ("plays exit, enter and status in order, with one overlapping pulse and no animations at rest" and the tests of the gates). Chromium and WebKit, 2026-12-20: 0 after 1.5 s in both with motion on and off. | **Holds.** |
| 711: signal demand from the canvas | at most 256 subjects, only the nodes in view, published at most once in 250 ms | Unit tests, all passing on `e7f36e86d`. `useGraphSignalDemand.test.tsx` of the runtime (23 tests): "selects 256 subjects in id order after removing duplicates", "keeps the first 256 distinct subjects in view, not the 256 with the smallest ids", "publishes the latest viewport after 120 ms of quiet", "publishes at 250 ms even when the viewport keeps changing", "keeps at least 250 ms between publications of subject or measure changes", "holds only what the latest call named: a node that left the view is not in the next publication", and the cases of a hidden or disabled page. `visibleNodes.test.tsx` of the kit: the cards in view are the painted rectangles that the viewport crosses, never a stack, a summary, a docked leaf or a card that is not present, none below full detail and none for rings. `GraphSignalObserver.test.tsx` of the page: demand is revoked on hide, empty selection and an inactive tab. | **Holds** (tested). A count and a rate are tests, not times, so the row has no figure to date. |
| 712: engine size in the kit bundle | under 26 kB gzip added (20 kB until 2026-12-20 and 24 kB until 2026-12-22, [raised by the owner](DECISIONS.md#the-engines-size-budget-is-26-kb-decided-f13-follow-up)) | The bundle of `layout`, `model`, `shape` and `route` (esbuild, minified, 21 modules), gzip level 9: **31,709 bytes** at `e7f36e86d` (31,707 at `d4be74019`). The same entries before F0 (`layout`, `model` and `flow`, 4 modules): 9,720. Added: **21,989 bytes**. F3 measured 19,972 for the same four entries. The four entries with the options of "How to repeat a row" and the output split into files, gzipped as one stream: 32,342 bytes on `38355df23` and 32,516 on `wip/smart-graph-perf4` (the packer of rails and the two index walks: +174). That is another way to add the files up than the 31,709 above, so only the difference carries over: about 22.2 kB added. | **Holds under the raised budget** (24 kB, 1.8 kB to spare). It was over the 20 kB budget by 2.0 kB: it grew with the steady placer, Tidy, the delta router and the lane bands after F3. The kit has no size report and none is added. |
| 712 (worker, perf5) | not budgeted: a second file, fetched when the first flow is drawn | `layout.worker-*.js`, the shaper, layout, routes, steady placer and Tidy bundled on their own: 80,201 bytes minified, 29,576 gzip (`gzip -9`), at `ca0934666`. The kit minifies it, because a consumer copies it by URL and never minifies it. The main bundle keeps the same engine for the synchronous path and rings, so the 26 kB row above is unchanged. | Recorded |
| 713: the largest input the canvas lays out | 4,096 nodes and 16,384 lines; above that the list and why | `GraphCanvas.review.test.tsx`: "accepts 4,096 originals and rejects one more before %s layout" (`4,097 resources exceed the drawing limit of 4,096`) and "accepts 16,384 connections and pages a high-degree original above the %s limit" (`16,385 connections exceed the drawing limit of 16,384`), for rings and flow. | **Holds** (tested). |

Rows 702 to 705 were measured again after the cold-start work of `wip/smart-graph-perf4`; the figures are in [First calls after the cold-start work](#first-calls-after-the-cold-start-work-perf4). The table above keeps the figures of 2026-12-20.

**Rows 702 to 705 are budgets of the page's thread from `wip/smart-graph-perf5` on** ([decision](DECISIONS.md#a-flow-is-laid-out-in-a-worker-decided-perf5)): the budget is the longest task on the page's thread while the drawing is made, and the compute time of the layout, which now runs in a worker, is recorded beside it from the same benches as before and is still not to regress. The figures are in [The page's thread with the layout worker](#the-pages-thread-with-the-layout-worker-perf5), and after the cards were mounted in slices in [The page's thread with cards mounted in slices](#the-pages-thread-with-cards-mounted-in-slices-perf6), and after the first mount was split in [The page's thread with the first mount split](#the-pages-thread-with-the-first-mount-split-perf7), which holds the latest.

### The page's thread with the layout worker (perf5)

Measured on 2026-12-20 at the commit that adds the worker, on the M5 Max at one-minute loads of **38 to 70** (another session's work; none of these runs is quiet, so every figure is high by an unknown share). A page built by Vite from the packed kit (`dist/index.js`, which proves a consumer's bundler copies the worker) renders `GraphCanvas` in a 1200 by 800 box with production React. "Before" is the same build with `Worker` removed from the page, which is the synchronous path the canvas had before this change; "after" uses the worker. Each cell is the median of 7 fresh pages and, in brackets, the highest. *Longest task* is the longest gap between consecutive callbacks of a `MessageChannel` loop that runs from the render until two frames after the cards are in the document (Chromium's `longtask` entries agree within 10 ms; WebKit has none). *Drawn* is the time from the render to the cards being in the document. The update is the rollout of `graph-canvas.bench.tsx` (ten instances removed, ten added) on the 250-card cluster.

| Case | Browser | Longest task, before | Longest task, after | Drawn, before | Drawn, after |
| --- | --- | --- | --- | --- | --- |
| 702: first drawing, cluster of 250 cards | Chromium | 86.9 (206.9) | 22.8 (59.8) | 87.4 | 69.9 |
| | WebKit | 179 (211) | 39 (43) | 137 | 77 |
| 703: update of 20 changes on 250 | Chromium | 12.2 (24.6) | 10.1 (30.6) | 11.0 | 30.7 |
| | WebKit | 22 (30) | 10 (18) | 11 | 22 |
| 705: first drawing, 4,096 inputs to 235 drawn | Chromium | 130.2 (182.5) | 54.4 (98.4) | 122.2 | 113.1 |
| | WebKit | 217 (274) | 53 (122) | 171 | 133 |
| 705 with the shaper in the worker too (`ca0934666`, loads 49 to 64 Chromium, 72 to 94 WebKit) | Chromium | 149.1 (167.5) | 30.2 (43.6) | 140.9 | 115.1 |
| | WebKit | 213 (3,222: one stall) | 66 (102) | 171 | 173 |
| 702 in the same run | Chromium | 110.4 (122.5) | 22.8 (28.4) | 101.9 | 78.9 |
| | WebKit | 181 (219) | 44 (109) | 133 | 96 |

- The layout no longer blocks the page: the longest first-drawing task falls by 2.4 to 4.6 times, and the update's by up to half. What is left is the work that stays on the page's thread: React's commit of the cards and lines, the scene, structured clone of the answer, and, until `ca0934666`, at 4,096 inputs the shaper (about half of row 705's first call by the [instruction profile](#where-a-first-call-goes-by-instructions-perf5)). With the shaper in the worker, Chromium's longest 4,096 task falls again, from 54 to 30 ms; what is left there is the structured clone of the 4,096 inputs and 13,884 lines to the worker, the clone of the answer and the commit. WebKit's 66 ms ran at loads of 72 to 94 against 51 to 70 for the 53 ms before it, so the two are not comparable. That split is an inference, not measured in the browser.
- **No row meets its budget of the page's thread at these loads** (22.8 and 39 against 8 for 702, 54 against 16 for 705, 10 against 4 for 703). A run at a load under 4 is still needed, and the commit of 250 cards is now the larger part of the block.
- An update reaches the screen later (11 to 31 ms in Chromium) because its layout is a round trip to the worker, but the page answers input during it. A first drawing reaches the screen sooner in both engines, because the page is not blocked while the worker lays out.
- Row 704 (1,000 drawn) was not measured in a browser.
- **The worker loads in WKWebView.** On 2026-12-21 a native macOS host built from `ca0934666` (`task build:wkperf UI=next`, Wails 3.1.0, macOS 27.0.1, a throwaway `HOME` and channel) mounted a hidden 40-card flow through a temporary probe, since removed. The host's asset server logged `GET /assets/layout.worker-DQfpyXRR-nsbn3jaF.js`, the page received the worker's `shaped` and `done` answers, the 40 cards were drawn, and the fallback did not run. The host window sets no content security policy.

### The page's thread with cards mounted in slices (perf6)

Measured on 2026-12-21 on `wip/smart-graph-perf6` against its base `e565ce0df` (main with the worker), on the M5 Max at one-minute loads of **25 to 35** for the table (23 to 120 during the session; none is quiet, so **no cell is a budget verdict**). The page is the one of perf5 (a Vite build from the kit's `dist`, `GraphCanvas` in a 1200 by 800 box, production React, Playwright's Chromium and WebKit), with two changes: before the graph mounts, the page renders the kit's `ThemeProvider` once, as an app has, because the first style pass of an empty page builds the whole stylesheet (15 ms of a 38-element pass in Chromium); and the window runs until every card is mounted, plus two frames and 50 ms. *Longest task* is the longest gap between `MessageChannel` callbacks over that window, and includes the canvas's own mount; *after the answer* is the longest gap that ends after the worker's first answer reaches the page, which leaves the mount out. Each cell is the median of 7 fresh pages, the two builds alternating, and the highest in brackets; ms.

| Case | Browser | Longest task, base | Longest task, perf6 | After the answer, base | After the answer, perf6 | Last card, base | Last card, perf6 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 702: first drawing, cluster of 250 cards | Chromium | 16.0 (25) | 14.8 (22) | 16.0 (25) | 9.0 (19) | 58 | 128 |
| | WebKit | 38 (52) | 20 (26) | 36 (52) | 14 (16) | 73 | 239 |
| 703: update of 20 changes on 250 | Chromium | 10.1 (19) | 5.8 (7) | 10.1 (19) | 5.8 (7) | 29 | 29 |
| | WebKit | 11 (14) | 10 (12) | 11 (14) | 10 (12) | 26 | 28 |
| 705: first drawing, 4,096 inputs to 235 drawn | Chromium | 23.7 (40) | 21.4 (32) | 23.7 (40) | 13.0 (17) | 93 | 180 |
| | WebKit | 56 (74) | 39 (47) | 56 (74) | 19 (26) | 127 | 398 |

What each change did, each measured alternating with the commit before it (medians of 5, the longest task after the answer, Chromium / WebKit, loads in brackets):

- **Cards in slices** (`mountQueue.ts`). A first drawing mounts at most 32 new cards with its commit, and the selected, focused and hovered card; the rest nearest the middle of the screen first, in slices sized from what the last one cost against 5 ms. 250 cards 20.5 → 18.4 / 57 → 30, 4,096 inputs 30.5 → 25.4 / 86 → 47 (59 to 91).
- **The hit grid when the pointer first asks** (`hit.ts`), not in the render that draws a layout. 250 cards 18.4 → 14.5, 4,096 inputs 25.4 → 21.4, the update 10.8 → 8.2 in Chromium; WebKit within the spread (61 to 91).
- **The scene in the answer's task** (`drawing.ts`). `buildScene` was about 40 % of the render that draws an answer in Chromium. It now runs when the answer arrives, from the drawing function of the render that asked; the render that draws the layout with the same inputs takes it. 250 cards 14.4 → 9.6, 4,096 inputs 22.7 → 18.4, the update 8.2 → 5.6 in Chromium (46 to 73).
- **Slices in tasks, each styled and laid out in its own time.** One slice a frame waited for frames, which a busy page gets few of. A slice has the browser style and lay out what it added before it is timed, so its size counts that work. The last card at 250: 114 → 60 ms in Chromium, 249 → 140 in WebKit, the longest task within the spread (35 to 51).
- **Lines with their cards.** A line to a card not mounted yet waits for it. 4,096 inputs 42 → 25 in WebKit, the rest within the spread (33 to 66).
- **One slice a frame, painted in it.** WebKit paints on the page's thread, so slices between two frames were all painted in the second. A slice now runs in the task after a frame: 250 cards 18 → 12 and 4,096 inputs 23 → 17 in WebKit, Chromium unchanged; the last card comes later (141 → 236 ms in WebKit, 93 → 130 in Chromium) (34 to 55).

Findings:

- **The canvas's own mount is now the longest task in both engines** (Chromium 11 to 15 ms at 250 cards, WebKit 17 to 36, loads 30 to 40). It holds the first render of the canvas and its toolbar, the empty flow it draws while it waits, the measurement of its box, the start of the worker, and at 4,096 inputs the copy of the input to the worker (3.2 ms of structured clone in Chromium). The answer's tasks at 250 cards are 6 to 9 ms in Chromium.
- **The answer's structured clone is not the cost to cut.** Chromium's trace gives 1.7 ms to read the layout answer at 250 cards and 3.0 ms at 4,096 inputs (the shaped graph 0.4 and 0.9). The canvas reads objects, so an answer in typed arrays would need a decode on the page that makes the same objects; it was not done.
- **Every card is mounted later.** The slices trade the time to the last card for the length of the tasks; the first 32 cards and the lines between them are drawn with the answer.
- **Not shown met:** at the loads above, with the mount counted, 702 (8 ms) and 705 (16 ms) are over in both engines. Without it, 702 is near in Chromium (9.0) and over in WebKit (14), and 705 is under in Chromium (13.0) and over in WebKit (19). 703 (8 ms for the page's thread) is under in Chromium (5.8) and over in WebKit (10). A run at a load under 4 is still needed. Row 704 (1,000 drawn) was not measured in a browser.
- The page, the alternating runner and the raw results are kept outside the repository in `~/Repos/omniviewdev/worktrees/smart-graph/artifacts/perf6` (`*.json`, `*.txt`, `*.uptime`, traces and CPU profiles).

### The page's thread with the first mount split (perf7)

Measured on 2026-12-21 on the kit of `3c9dcab43` against `8ab91d334` (main then; the change was rebased onto a later main after the runs, with its canvas unchanged), on the M5 Max at one-minute loads of **11 to 32**. **No run was at a load under 4, so no cell is a budget verdict.** The page and the measure are those of perf6. The two builds took turns, a fresh page each, 9 rounds; a cell is the median and, in brackets, the highest. WebKit's clock reads whole milliseconds. *Before the answer* is the longest task from the render until the worker's first answer: the mount. *1,000* is 1,000 input nodes, which the canvas reduces to 240 cards (it draws at most 250); 1,000 drawn cards is the layout's own bench (row 704) and not something the canvas shows. The update is ten cards out and ten in, with their lines.

| Case (target) | Browser | Longest task, base | Longest task, perf7 | Before the answer, base | Before the answer, perf7 | Last card, base | Last card, perf7 | Load |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 702: first drawing, 250 cards (8 ms) | Chromium | 9.6 (12) | 4.5 (10) | 9.6 (12) | 3.7 (10) | 111 | 111 | 11-30 |
| | WebKit | 15 (17) | 7 (13) | 15 (17) | 6 (13) | 259 | 126 | 25-31 |
| 703: update of 20 changes on 250 (4 ms) | Chromium | 4.1 (6) | 2.6 (8) | | | | | 11-30 |
| | WebKit | 8 (10) | 3 (6) | | | | | 25-31 |
| First drawing, 1,000 inputs (no target) | Chromium | 11.3 (14) | 5.1 (10) | 11.3 (14) | 4.1 (10) | 114 | 114 | 11-31 |
| | WebKit | 17 (22) | 9 (13) | 17 (18) | 6 (7) | 394 | 129 | 25-32 |
| 704: update of 20 changes on 1,000 inputs (12 ms) | Chromium | 5.5 (9) | 2.4 (3) | | | | | 11-31 |
| | WebKit | 13 (19) | 3 (6) | | | | | 25-32 |
| 705: first drawing, 4,096 inputs (16 ms) | Chromium | 15.8 (21) | 6.2 (8) | 15.8 (21) | 5.2 (7) | 144 | 130 | 12-31 |
| | WebKit | 28 (34) | 9 (14) | 28 (34) | 8 (9) | 422 | 145 | 25-31 |

Every median is under its target at these loads; the highest of nine is over it at 702 and 703 in both engines. With the props the Graph page gives (it says it is loading first, then a key, a direction choice, outside views, selectable lines; 5 rounds, loads 31 to 53), the longest task goes from 14.4 to 6.9 ms in Chromium and 14 to 8 in WebKit at 250 cards, 22.0 to 7.6 and 26 to 12 at 4,096 inputs, and the update from 5.0 to 4.1 (**over 4 ms**) and 8 to 3 at 250, 6.7 to 3.2 and 13 to 3 at 1,000 inputs.

**The same page at a quiet load.** Measured on the merged build of #1555, 9 rounds, every sample at a one-minute load under 4 (at most 3.2 for Chromium and 2.6 for WebKit), which was the condition for a verdict then. It is not one now: the machine is too fast ([slowed](#the-pages-thread-slowed-4-times)). **They predate the UX changes of ux-routes and of the lanes beside it.** Longest task on the page's thread, median and highest, ms:

| Case (target) | Chromium | WebKit |
| --- | --- | --- |
| 702: first drawing, 250 cards (8 ms) | 5.4 (7) | 8 (13) |
| 703: update of 20 changes on 250 (4 ms) | 2.4 (3) | 3 (4) |
| 704: update of 20 changes on 1,000 inputs, 240 cards (12 ms) | 2.1 (3) | 2 (4) |
| 705: first drawing, 4,096 inputs (16 ms) | 6.4 (7) | 8 (10) |

Every median is within its target. WebKit's first drawing at 250 cards is at the limit, and its highest is over. The raw results are `quiet-*.json` in the folder named below.

**Where the mount went, before.** Chromium's trace and profile of one mount at 250 cards (11.4 ms): React's renders 7.3 ms, in four passes of the canvas (the first, one to keep the empty drawing, one for the size, one for the request), of which the layout of an empty graph 0.9 and most of the rest the first run of the canvas's own code; commit 3.3 ms with its effects, among them a forced style and layout of 0.8. Starting the worker is 0.1 ms in Chromium and at most 1 in WebKit: it was not the cost. At 4,096 inputs (17.9 ms) the copy of the input adds 3.2 ms (9 to 10 in WebKit) and a sort of all 4,096 nodes for the frames of the empty drawing 1.9. The tools are about 3 ms of WebKit's mount.

What each change did ([decision](DECISIONS.md#the-first-mount-in-short-tasks-and-a-flow-that-paints-with-the-page-proposed-perf7)), each measured alternating with a build without it:

- **The mount in tasks**, the empty flow as a constant and the input as JSON (5 rounds, loads 8 to 15): before the answer 9.5 → 6.5 ms in Chromium and 15 → 9 in WebKit at 250 cards, 15.3 → 6.3 and 25 → 9 at 4,096 inputs.
- **The input as one JSON string.** Sending 4,096 nodes and 13,884 lines takes WebKit 1 ms, against 11 to clone the objects; Chromium 2.9 against 3.3. The worker parses it.
- **One scene for a drawing with docked cards.** Its icons were made anew in each render, so the scene that the answer's task had made was made again by the render that drew it (10.4 → 7.7 ms for that render at 4,096 inputs in Chromium's trace).
- **Only what changed**: kept objects in the answer and in the scene, a grid for the words of the lines, and the router's state left in the worker. With the two changes above, the update goes from 3.7 to 1.9 ms at 250 and 5.3 to 2.1 at 1,000 inputs in Chromium (loads 17 to 24). **WebKit did not move** (7 and 12 → 11): there the time was paint.
- **No layer at rest**: WebKit's update 7 → 3 ms at 250 and 12 → 3 at 1,000 inputs, the last card 192 → 118 ms at 250 (loads 16 to 18).
- **The tools with the size and 16 cards first, not 32**: WebKit at 250 cards, before the answer 8 → 6 ms and the longest task 9 → 8 (loads 26 to 34).

**What it costs.** WebKit makes the camera's layer in the first frame of a gesture. The longest task of that frame, medians of 3 at loads of 34 to 37: a drag at 250 cards 4 → 9 ms and at 1,000 inputs 4 → 16, a wheel turn 1 → 7 and 1 → 10. The later frames stay at 1 ms in WebKit and under 1 in Chromium, whose first frame moves by less than 1 ms. The first drag frame at 1,000 inputs in WebKit is a whole frame's time and is the figure to watch.

**What did not help.** Starting the worker earlier (it costs the mount 0.1 to 1 ms). In WebKit's repaint: no icons, no text, no borders, no rounded corners, no clips or no dashes in the cards and lines (each within a millisecond of 8.9), and taking the pointer from the cards. Leaving the empty scene out alone saved 1 ms of WebKit's mount; it is kept for that and because an animated first drawing is then sliced.

**Checked in both engines:** the graph's box and the tools' box in every frame of a first drawing at 1200, 520 and 380 px (the graph's place and width never change; its height changes only as the footer arrives, as before), the settled picture (the same bytes in WebKit; within 9 of 255 for each channel in Chromium), arrows, focus, Tidy and an update that moves no card, with the worker and with the worker's file refused.

**Not measured:** the native WKWebView, WebKitGTK and WebView2, and a screen of 2 pixels to the point. The worker's file is 80,681 bytes, 29,758 gzip (row 712: 80,201 and 29,576).

The page, the scripts and the raw results of the alternating runs (`final`, `final-host`, `a1` to `a4`, `v`) are outside the repository in `~/Repos/omniviewdev/worktrees/smart-graph/artifacts/perf7`, with the settled pictures of both builds (`pictures`). Of the gestures, the repaint by part, the wire forms and the boxes in every frame only the scripts were kept (`gesture.mjs`, `paint.mjs`, `clone.mjs`, `shift.mjs`): run them again to see their output.

### The page's thread, slowed 4 times

The verdicts of rows 702 to 705. Measured on 2026-12-22 on `main` at `8ce7882be`, with the UX changes in, in Playwright's Chromium: a Vite build over the kit's `dist`, `GraphCanvas` alone at 1280 by 900. `Emulation.setCPUThrottlingRate` slows the page's thread; 21 rounds, a fresh page for each case, the rates taking turns. Each cell is the longest task on the page's thread, **median / p95**, ms.

| Case | Budget (p95) | As it is | Slowed 2 times | Slowed 4 times | Verdict at 4 times |
| --- | --- | --- | --- | --- | --- |
| 702: first drawing, 250 cards | 8 | 8.2 / 10.2 | 16.6 / 20.6 | 37.3 / 46.4 | **Does not hold** |
| 703: update of 20 changes on 250 | 4 | 3.0 / 9.2 | 5.4 / 8.3 | 9.1 / 12.7 | **Does not hold** |
| 704: update of 20 changes on 1,000 inputs, 240 cards | 12 | 3.3 / 7.4 | 5.4 / 7.5 | 10.2 / 14.0 | **Does not hold**; the median does |
| 705: first drawing, 4,096 inputs, 235 cards | 16 | 9.3 / 11.7 | 20.7 / 31.5 | 45.0 / 67.0 | **Does not hold** |

- **Where the time is.** In every case the longest task comes after the worker's answer, when the cards and lines are put on the page. Before it, the longest at 4 times is 17.5 ms at 702 and 23.1 at 705 (medians), so a first drawing has two parts to cut and not one. In the middle sample of 702 the longest is one task of 37 ms, the first after the answer; the batches of cards after it take 8 to 9 ms each.
- **How slow it was.** A fixed loop, timed on the page and in a worker of the same page, took 88.8 ms as it is, 184 slowed 2 times and 376 slowed 4 times. **The worker is not slowed**: its loop took 88 to 89 ms at every rate. So these figures say how long the page is held, and not how long a person on a slow machine waits for the picture.
- **The load of the machine** was 16 to 46. A longer loop shows a disturbed sample, and the medians of the loop stayed within 7% of a trial at a load of 19 to 27. The p95s hold some of that noise and the medians little.
- **1,000 drawn nodes** (the plan's words for row 704) cannot be measured on the canvas, which draws at most 250.
- **Not covered:** WebKit, which has no such slowdown, and the native app.

The script is `slow.mjs` and the raw results are `slow-main-8ce7882.json`, in the perf7 folder named above.

#### Cards 44 high against 64 high (F11)

F11 (#1430, `e7f36e86d`) makes every card 184 by 64; a plain card was 184 by 44 (stacks and folded groups 64). Its [decision](DECISIONS.md#chips-findings-hover-cards-and-a-card-of-one-size-f11) has the drawn area of each input at both heights and a paired timing of the layout. The benches of rows 702 to 705 were run again on 2026-12-20, alternating with a tree of F10 (`wip/smart-graph-join10`) whose `GraphCanvas`, `ui-next/graph` and runtime `graph` folders do not differ from `d4be74019`, so that both saw the same host. Each cell is the **lowest** p95 of the runs of that code, first call / warm, because contention only adds time: three runs of the 44-high code (the run of the rows above and two alternating rounds) and four of the 64-high code (two alternating rounds and two single runs). The one-minute loads at the start of the runs were 6.2 to 7.4, 5.9 and 13.7 for the 44-high code, and 5.8 to 6.8, 12.8 and 16.5 for the 64-high code. The first round of the F10 tree met a burst of other work (a load of 15 by its end: first updates of 14 to 48 ms) and one run of the 64-high code stalled on the 4,096-member release flowing down (65.3 first, 31.6 warm); the highest p95 of the 64-high runs is in the rows above.

| Bench, case | 44 high | 64 high |
| --- | --- | --- |
| `flow.bench`, cluster of 250 nodes, right | 11.0 / 2.5 | 10.7 / 2.3 |
| `flow.bench`, cluster of 250 nodes, down | 16.0 / 3.4 | 10.5 / 2.1 |
| `shape.bench`, 250 inputs, 225 drawn, right | 12.3 / 2.5 | 12.2 / 2.6 |
| `shape.bench`, 250 inputs, 225 drawn, down | 11.5 / 2.3 | 11.7 / 2.1 |
| `shape.bench`, 4,096 inputs, 235 drawn, right | 22.2 / 5.7 | 25.0 / 6.9 |
| `shape.bench`, 4,096 inputs, 235 drawn, down | 26.5 / 7.9 | 27.4 / 7.4 |
| `steady.bench`, 250 drawn, right | 5.5 / 1.7 | 6.5 / 1.8 |
| `steady.bench`, 250 drawn, down | 5.3 / 1.7 | 5.9 / 1.7 |
| `steady.bench`, 1,000 drawn, right | 11.6 / 5.6 | 11.5 / 5.1 |
| `steady.bench`, 1,000 drawn, down | 11.5 / 4.9 | 11.9 / 5.3 |

No cell moved by more than 3 ms. The largest steps are the first call of the 4,096-member release flowing right (22.2 to 25.0 ms, warm 5.7 to 6.9) and the first update at 250 nodes flowing right (5.5 to 6.5 ms). A first call or first update that was over its budget at 44 high is over it at 64 high (rows 702, 703 and 705), a warm figure that was under its budget is under it, and the first update of row 704 is within a millisecond of its budget at both heights. The 250-node cluster flowing down is faster at 64 high, where a taller card changes how its runs wrap, so the cost is not a smooth function of the height. (Its bounds shrank by 56% because of one curve far outside the frames, not because of the wrapping: [corrected](DECISIONS.md#chips-findings-hover-cards-and-a-card-of-one-size-f11).)

**How to repeat a row.** `pnpm bench packages/kit/src/components/GraphCanvas/flow.bench.ts --run -t cluster250`, `shape.bench.ts --run` and `steady.bench.ts --run` at the repository root; `pnpm bench:render bench/render/graph-canvas.bench.tsx` for the browser rows (`KUBERNETES_SOURCE` names a Kubernetes plugin checkout when `../omniview-plugin-kubernetes` is not beside the worktree; see `bench/render/README.md`). The size of row 712: bundle the entry points with esbuild (`bundle`, `minify`, `packages: 'external'`) and gzip the output.

#### Lines on tracks of their own (ux-routes)

The pass that sets unrelated lines apart, and the limit on detours ([the decision](DECISIONS.md#each-line-has-a-track-of-its-own-and-a-detour-stays-near-the-frames-decided-ux-routes)). Measured on 2026-12-21 against `93b5a3a96` (main), four alternating rounds of each bench (`FLOW_SAMPLES=10`, `SHAPE_SAMPLES=20`, `STEADY_SAMPLES=20`) at one-minute loads of 5 to 20. **No run was at a load under 4, so no budget is shown met.** Each cell is the lowest p95 of the four, first call / warm, ms.

| Bench, case | Before | After |
| --- | --- | --- |
| `flow.bench`, cluster of 60 nodes, right | 6.1 / 1.0 | 8.5 / 1.4 |
| `flow.bench`, cluster of 60 nodes, down | 5.5 / 0.8 | 7.4 / 1.0 |
| `flow.bench`, cluster of 250 nodes, right | 11.6 / 2.6 | 15.3 / 4.1 |
| `flow.bench`, cluster of 250 nodes, down | 12.0 / 2.4 | 21.7 / 5.4 |
| `shape.bench`, 250 inputs, 225 drawn, right | 12.5 / 2.7 | 16.0 / 3.8 |
| `shape.bench`, 250 inputs, 225 drawn, down | 11.1 / 2.1 | 15.9 / 3.5 |
| `shape.bench`, 4,096 inputs, 235 drawn, right | 26.2 / 7.4 | 31.6 / 8.5 |
| `shape.bench`, 4,096 inputs, 235 drawn, down | 24.7 / 7.7 | 31.8 / 8.5 |
| `steady.bench`, 250 drawn, right | 5.7 / 1.8 | 8.3 / 3.6 |
| `steady.bench`, 250 drawn, down | 5.1 / 2.0 | 6.0 / 3.0 |
| `steady.bench`, 1,000 drawn, right | 10.7 / 4.9 | 17.5 / 11.1 |
| `steady.bench`, 1,000 drawn, down | 11.4 / 5.4 | 18.0 / 11.9 |

- **This is compute time, not time on the page's thread.** Since perf5 a flow is laid out in a worker, and the limits of rows 702 to 705 are held to what is left on the page. There an answer arrives later by the difference between the columns.
- **Without a worker the page pays all of it.** Where a worker cannot start, or has stopped, the page's thread is busy for the "after" column: at 250 drawn nodes 16 ms for a first drawing where row 702 allows 8, and 6 to 8 ms for a first update where row 703 allows 4; at 1,000 nodes 18 ms for a first update where row 704 allows 12. The first calls of 702, 703 and 705 were over before this change too. The first update of 704 was under, and is not now.
- **After a worker is lost**, the first update that the page makes itself at 1,000 drawn nodes takes about 29 ms to the right and 25 down, where main took about 20. It happens once for each worker that is lost. On this rare path it is over the 12 ms that row 704 allows the page's thread, as it was before.
- No survivor moved and none waited in any run.
- The 250-node cluster down, unfolded, has one aisle that is too full, so a new drawing of it is widened, routed and drawn a second time. The folded cluster, which is what the canvas draws, has none.
- About half of an update of 1,000 nodes is this pass. It looks at every line each time, also at those that did not change; keeping groups of them was measured and rejected (the decision).
- Row 712: 35,465 bytes for the four entries against 32,518 at `535b0100a` (main) by the same command, so **25,745 added, under the 26 kB** that the owner set on 2026-12-22.

#### The page's thread slowed, short tasks (perf8)

Measured on 2026-12-22 on `wip/smart-graph-perf8` against `8ce7882be` (main; its canvas is the one of the later base `372805ab6`), in Playwright's Chromium with the page's thread slowed (`Emulation.setCPUThrottlingRate`) on the M5 Max. **The figure at 4 times is the verdict**; the others only compare builds. The page and the measure are those of perf7. The builds took turns sample by sample, a fresh page each, 21 rounds. The fixed loop took 367 and 366 ms on the two builds at 4x and 87 at 1x, so both were slowed alike. **The host was busy with other work**, so each run has its loads. Longest task on the page's thread at 4x, median / p95, ms:

| Row (limit) | Main | perf8, loads 10 to 57 | Verdict at loads of 10 to 57 |
| --- | --- | --- | --- |
| 702: first drawing, 250 cards (8 ms) | 34.0 / 49.0 | 11.3 / 16.5 | **Misses** |
| 703: update of 20 changes on 250 (4 ms) | 8.6 / 15.7 | 7.7 / 13.3 | **Misses** |
| 704: update of 20 changes on 1,000 inputs (12 ms) | 9.9 / 18.6 | 8.3 / 13.0 | **Misses by p95**, median under |
| 705: first drawing, 4,096 inputs (16 ms) | 40.8 / 69.3 | 12.7 / 20.6 | **Misses by p95**, median under |

The p95 of 704 and 705 follows the load of the host. The other runs, main → perf8:

| Run | 702 | 703 | 704 | 705 |
| --- | --- | --- | --- | --- |
| Before the review's fixes, loads 4 to 44 | 32.3 / 44.7 → 9.1 / 13.0 | 7.6 / 10.7 → 6.5 / 8.7 | 8.8 / 11.6 → 7.0 / 9.6, holds at loads of 4 to 44 | 37.3 / 49.5 → 11.1 / 15.4, holds at loads of 4 to 44 |
| With them, loads 18 to 91 | 34.9 / 42.7 → 11.6 / 16.6 | 8.5 / 14.1 → 7.6 / 9.2 | 9.8 / 12.3 → 8.3 / 15.2 | 43.3 / 62.0 → 13.8 / 22.8 |

In a run of three builds at loads of 42 to 99, the builds before and after the review's fixes were alike: medians 18.7 and 20.5, 11.0 and 10.9, 13.2 and 13.2, 20.9 and 21.9, where main had 62.7, 16.5, 17.9 and 68.8. The table's build differs from the final one in what a request holds (below); 5 rounds of both in turns at loads of 19 to 32 gave medians within 1 ms of each other. At 1x, loads 18 to 91, main → perf8: 8.1 / 10.3 → 4.6 / 5.5, 3.0 / 6.6 → 2.9 / 9.2, 4.1 / 7.2 → 2.9 / 7.9 and 9.4 / 12.0 → 5.0 / 9.4.

Time to the first card and to the last, medians, ms, main → perf8:

| First drawing | First card, 4x | Last card, 4x | First card, 1x | Last card, 1x |
| --- | --- | --- | --- | --- |
| 250 cards | 118 → 107 | 367 → 294 | 48 → 47 | 118 → 130 |
| 4,096 inputs | 171 → 146 | 377 → 359 | 68 → 65 | 132 → 157 |

**On a very busy host the last card comes later**, because the slices shrink with the time they get: at 4x and loads of 42 to 99, 447 → 673 ms at 250 cards and 521 → 794 at 4,096 inputs, for tasks a third as long.

WebKit, not slowed (it has no such setting), in turns at loads of 40 to 52, longest task, median (highest), main → perf8: 250 cards 10 (15) → 5 (7), its update 3 (4) → 3 (5), the update on 1,000 inputs 3 (4) → 3 (5), 15 rounds; 4,096 inputs 16 (19) → 6 (13), 30 rounds. An earlier run at loads of 87 to 106 has one sample of 892 ms at 4,096 inputs; 51 later samples of this case, 21 of them at loads of 78 to 94, have none over 24.

**A live feed on a very slow page.** 250 cards, the host changes a node every 50 or 250 ms, with and without statuses, for 4 s; 7 rounds in turns. The first card comes as on main at 12x and 20x (medians 316 to 948 ms against 369 to 855). Before the bound of the transitions a drawing could wait 4 to 6 s. **The longest time between two drawings is still up to about 0.2 s longer than main's** (medians at 50 ms: 12x 762 against 636 with statuses and 665 against 473 without, 20x 1,181 against 1,042 and 1,029 against 865): that is the 250 ms the first late answer waits. In that time the page takes 1.5 to 2 times as many updates from the host and draws as many answers as main or more.

**Memory along a live feed.** 300 structure changes on 250 cards in Chromium, heap after a forced collection and layouts the worker holds, after 50 and after 300: main 14.8 and 55.4 MB, 50 and 300 layouts; perf8 7.6 and 8.4 MB, 4 and 4. Main has kept every layout since perf5. Either of the two chains alone (a function in the request, or the request beside the places of the words, which perf8 first had) keeps them all.

**Where the time went, before** (one trace with a CPU profile at 4x, which itself adds about half to each task). At 250 cards: the mount 29 ms, of which 13 the first run of `ReadyBody`; the tools 20; reading the answer and making its scene 37 (the copy 8, the scene 22, and of that 14 for the places of the words); the render that draws it 57, of which 18 a style and layout that the fit forced in the commit; each later slice 7 to 18 for 16 cards, because every slice rendered and compared every card and line again. At 4,096 inputs also 23 to write the originals as one string, and 7 for the names of the frames.

**What each step gave** (medians of 5 rounds at 4x, 250 cards / 4,096 inputs; the runs are not paired, so read them as sizes; [what changed](DECISIONS.md#a-flow-keeps-its-tasks-short-on-a-slow-page-proposed-perf8)): transitions, the answer in more tasks, no forced layout and the same elements between slices, 35.6 → 16.3 / 41.1 → 27.7; the words in the worker, the scene from the one before and the originals in parts, 16.9 / 20.6, and the update 10.3 → 7.5; the canvas's code after the mount and the frames after the first cards, 12.4 / 13.4; the frames in slices, 10.9 / 13.9; the commit and the layout of a slice in two tasks, 9.6 / 11.5.

**What is left, and why it is the floor of this design:**

- *702.* The first run of `ReadyBody`, 9 ms at 4x: one function, about half of it the engine parsing and compiling it, which React cannot divide. It is paid once for each page load. Behind it the first SVG text of the page, 6 to 8 ms of layout whether one frame is drawn or six. A minified page did not measure faster (9.3 against 9.1 in the run at loads of 4 to 44). Only a smaller `ReadyBody` would lower it.
- *703.* React's scheduler works for 5 ms before it yields, and the browser's own frame for the 20 changes (style, layout, paint) is 6 to 7 ms at 4x. Each is over 4 ms by itself.

**What did not help.** The box of a card in properties that do not inherit: style and layout of 64 cards 1.9 ms against 1.8. One frame in the first slice of frames instead of two: the first text costs the same. Slices limited by time alone: WebKit lays out 200 cards within the time and then paints them in one task (10 → 13 ms at 250 cards), hence at most 64 cards a frame.

**Checked in both engines** against main, light and dark, at 250 cards and 4,096 inputs, at the first fit and zoomed in, plain and with the props of the Graph page: the same DOM in all 32 pictures, the same pixels in WebKit, within 5 of 255 for each channel in Chromium. Arrows, the ring through an update, Tidy, an update that moves no card, with the worker and with its file refused.

**Not measured:** the native WKWebView, WebKitGTK and WebView2. Row 712 is 35,455 bytes for the four entries, 25,735 added, under the 26 kB: no module of the engine changed. The worker's file is 91,376 bytes, 33,924 gzip (32,956 before): the words' places.

The scripts and raw results are outside the repository in `~/Repos/omniviewdev/worktrees/smart-graph/artifacts/perf8` (`pair.mjs`, `pairfin2.json` for the first table, `pair.json`, `pairfin.json`, `pairc.json`, `starvefin.txt`, `leak.txt`, `rev/leak.mjs`, `tasks.mjs`, `pictures.mjs`).

#### First calls after the cold-start work (perf4)

`wip/smart-graph-perf4` (PR #1444), 2026-12-20. Cards are 64 high. The first calls of rows 702 to 705 are over their budgets in a new Worker, and the warm ones are not, so the work cuts what the first call runs for the first time and what a live update redraws. Three changes, and one that was tried and not kept:

- Arrays read by index: the engine reads its arrays by index (`x[i]`) and not with `at(i)`, 143 lines (158 calls) in 21 files. A call of a builtin costs more than an index in code that has not been optimised yet. Paired first calls, 30 pairs, thread CPU, load 47 to 59: 702 right −0.58 ms, 702 down −0.98, 705 right −0.99, 705 down −0.85, 703 right −0.51, 703 down −0.08, 704 right −1.15, 704 down −1.38. At load about 10, 40 pairs, wall medians: 702 right 13.0 to 12.4, 705 right 24.0 to 23.0, 703 right 5.35 to 5.01, 704 right 11.3 to 10.1.
- Loops that only read the element: with `[i]` in place of `at(i)`, oxlint's `typescript/prefer-for-of` (an error in `.oxlintrc.json`) flagged 22 loops, and `pnpm lint` failed. Twelve are `for...of` now: one each in `boundaryRuns.ts` and `route.ts`, two in `steady.ts`, three in `rails.ts` and five in `layout.ts` (three in `flowBounds`, two in `layoutFlow`). Ten stay indexed, each with an `oxlint-disable-next-line` that says why: nine in `ports.ts` and the `points` helper of `flowBounds` in `layout.ts`. A `for...of` step takes an iterator and a result object, and a first call runs this code before V8 has compiled it. All 22 as `for...of`, against the tip with them indexed, paired Workers, thread CPU, 100 pairs: the first update at 1,000 nodes is 0.61 ms (right) and 0.84 ms (down) slower at load 25 to 29, and 1.07 and 0.98 ms slower in a second run at load 23 to 28 (60 pairs at load 30 to 38: 1.55 and 1.40; 60 pairs at load 50 to 66: 1.27 and 1.05); the sampled allocation of that update goes from 11.4 to 14.1 MB, of which iterator results from 1.1 to 2.8 MB. The other six cells moved by −0.43 to +0.46 ms in two runs of 60 pairs (load 12 to 38, and 50 to 87), which the spread of those runs does not tell from zero. The steps of the 22 loops in one first call, right: 10,446 (702), 11,407 (703), 46,164 (704) and 17,535 (705); `ports.ts` has 4,025, 4,173, 16,698 and 6,717 of them, and `points` 3,915, 4,132, 17,046 (in 4,000 calls) and 6,733. The nine loops of `ports.ts` as `for...of` and nothing else: 704 right and down +0.47 and +0.51 ms, +0.39 and +0.42 in a second run, and +0.43 and +0.48 on the final state. `points` as `for...of` on the final state: 704 right +0.09 and down +0.31, 703 right +0.13. The final state against the tip, with the 12 converted and the 10 indexed (100 pairs at load 24 to 28 for the update rows, 80 pairs at load 20 to 22 for the shape rows): 704 right −0.01, 704 down −0.04, 703 right +0.05, 703 down −0.01, 702 right +0.06, 702 down +0.01, 705 right −0.09, 705 down +0.08 ms, with the golden hashes of 147 layouts and the 582 digest lines the same.
- Two walks of the route index: the index is walked by one function for rails and another for curves (`narrowRails`, `searchRails`, `narrowCurve`, `searchCurve`), where one function took both and kept falling back to the interpreter ("insufficient type feedback" deoptimisations) because it saw two kinds of caller. Load 8, 40 pairs: 702 right −0.57, 702 down −0.32, 705 right −0.73, 705 down −0.60, 703 right −0.20, 704 right −0.17.
- Tried and not kept: finding the middle of a line, where its word goes, when the line is read and not when it is routed. It was faster in rows 702, 703 and 705, and slower in the first update at 1,000 nodes (row 704: 10.69 ms before, 12.55 with it alone, 12.29 with the rails below, 50 pairs, load 19 to 20; the same with a form that gives every route one shape). The cause was not found, so the branch does not have it.
- Rails keep their tracks (`packRails` in `rails.ts`). The packer of spans gave a rail the track that was freed last, so a change in one place of a gap moved the tracks of rails in another place, and the router drew them again. `packRails` gives each rail the lowest track that no rail it overlaps holds, with the same number of tracks, so no gap changes its width and no card moves. Load 19 to 20, 50 pairs, first update, thread CPU: 704 right 10.69 to 10.01 ms (faster in 44 pairs of 50), 703 right 5.34 to 4.96 (38 of 50). Old connections drawn again in the first three updates of the benchmark, 250 nodes: 159, 147 and 215 to 74, 66 and 95; at 1,000 nodes, first two updates: 343 and 351 to 74 and 66. The layouts differ from main's on purpose; over 1,128 layouts (the examples, the 10-step watches and 60 fuzzed sequences of deltas, both directions) nodes, frames, bands, corridors and gap widths hash the same as on main, and the counts of rails that share a track, of routes of a partial pass that differ from a full route, and of spine lines that cut a card are the same (33, 2 and 288).

Paired first calls of main and of the branch without the experiment above, 30 pairs, thread CPU median in ms, one-minute load 4.3 to 5.1:

| Cell | Main | perf4 | Difference | Faster in |
| --- | --- | --- | --- | --- |
| 702 right, 250 inputs drawn | 11.71 | 10.94 | −0.80 | 26 of 30 |
| 702 down | 11.18 | 10.25 | −0.89 | 29 of 30 |
| 703 right, update of 20 at 250 | 5.63 | 4.82 | −0.80 | 29 of 30 |
| 703 down | 5.58 | 4.91 | −0.67 | 28 of 30 |
| 704 right, the same at 1,000 | 11.60 | 9.69 | −2.02 | 30 of 30 |
| 704 down | 12.02 | 10.12 | −1.87 | 30 of 30 |
| 705 right, 4,096 inputs | 23.47 | 22.14 | −1.33 | 28 of 30 |
| 705 down | 23.31 | 22.15 | −1.20 | 27 of 30 |

The benches at the tip, p95 of 20 first calls and warm calls, right / down, one-minute load 8.7 at the start and 6.3 at the end (15-minute load 36):

| Row | Bench, case | First | Warm |
| --- | --- | --- | --- |
| 702 | `shape.bench`, cluster of 250 | 11.96 / 10.77 | 2.57 / 1.98 |
| 702 | `flow.bench`, cluster of 250 | 10.07 / 9.89 | 2.18 / 1.95 |
| 703 | `steady.bench`, 250 drawn, 20 changes | 5.61 / 5.25 | 1.70 / 1.65 |
| 704 | `steady.bench`, 1,000 drawn, 20 changes | 10.30 / 9.76 | 4.24 / 4.81 |
| 705 | `shape.bench`, release of 4,096 | 22.74 / 25.98 | 7.75 / 6.86 |

No survivor moved and none waited in any sequence of 703 and 704. **No run kept a one-minute load under 4**: the paired run started at 4.3 and the last bench run started at 3.6 and ended at 7.4 (its own processes and other work), so no row is marked met. That last run gave, right / down, first calls: 702 `shape.bench` 12.56 / 10.93 and `flow.bench` 11.37 / 12.20, 703 5.19 / 5.17, 704 9.85 / 22.43 (one slow sequence of the 20 in that run; no other run of this branch is over 11.6), 705 24.92 / 27.98. Row 704 is inside its budget in every other run of this branch (p95 10.3 and 9.8 in the bench, 10.2 and 11.6 in the paired run) and needs a quiet run to be shown. Rows 702, 703 and 705 stay over in every run: by 1.9 to 4.6 ms, 1.2 to 1.6 ms and 6.7 to 12.0 ms. Their warm figures were under their budgets before and are now.

What the first call still pays. On the main thread, flags, the 250-node cluster flowing right: 14.6 ms by default, 10.9 ms with `--no-lazy` (V8 compiles every function when the file loads) and 17.5 ms with `--jitless`; parsing and compiling the code that runs once takes about a quarter of the call (3.7 of 14.6 ms). In the first update at 250 nodes, 34 kB of source in 41 functions (`steadyFlow`, `steadySlots` and `place2` the largest) is compiled for the first time, and parsing it and making its bytecode takes about 1.1 ms. In the first update, ports are computed for every connection each time (0.6 to 1.5 ms at 250 nodes, 2.5 to 3.4 ms at 1,000, instrumented), and 36 to 39 curves whose port moved and 8 to 18 curves that a changed card obstructs are drawn again. Left undone: ports that keep their places across an update (the trunk assignment of `joinFans` is global, and the even spread of pins on a face depends on how many there are), and any code that runs the engine once when the module loads, which would time the benchmark and not a person's first graph.

#### Where a first call goes, by instructions (perf5)

`wip/smart-graph-perf5` at `9ceb34b4d`, 2026-12-20. **No source file changed and no row was re-measured against its budget**: the one-minute load of the machine was 64 to 119 for the whole session (other agents' `golangci-lint`, `gopls` and builds), so timings were 1.7 times the quiet ones and no verdict was possible. What this section records is what a first call spends, counted in instructions retired (`/usr/bin/time -l`, `node --single-threaded`, one process with the call minus one without it, medians of 3 to 8), which does not move with the load: two builds of the same code differ by 5 to 15 M instructions between runs, about 0.2 to 0.4 ms.

| Cell | Fixture | Shape | Model | Layout, routes |
| --- | --- | --- | --- | --- |
| 702 right, cluster of 250 | 1,405 M | 30 M | −8 M (noise) | 232 M |
| 705 right, release of 4,096 | 1,455 M | 260 M | 13 M | 284 M |

- A second call in the same process retires as many instructions as the first (254 M then 251 M at 250 nodes, a third 163 M), so a first call is not instruction-bound by compiling: the code is slow because it runs in the interpreter and baseline tiers, where every arithmetic result is a heap number and every `for...of` step an iterator result. Scavenges: 7 in a first call at 250 nodes (about 10.5 MB allocated, sampling heap profile) but 3 % of the instructions; `--min-semi-space-size=64` removes them and saves about 10 M instructions.
- Samples by function (50 to 100 µs, `--single-threaded`, 20 to 30 fresh processes, counts and not elapsed times, which a loaded machine smears): at 250 nodes `routeFlow` is 54 % of the call, `onCurve` 27 % (`visit` 15 % by itself, `searchCurve` 6 %, 7,765 visits in 1,038 walks, 813 of them the trials of detours), `measure` and `trace` 6.5 % (274 measured paths, 6,762 samples, 2.5 MB), `arrangeFlow` 12 %. At 4,096 inputs `indexEdges` is 14 % (`seen.add(edge.id)` on 16,400 fresh ids alone is 32 M instructions, 5 % of the call: a `Set` of ids costs the same as a `Map`, a bulk `new Set(ids)` or a native sort of the ids in a 16,400-string test), `shapeGraph` 34 % and `routeFlow` 36 %.
- Upper bounds that were measured and are not worth a change: not measuring the label of a line at all (all 274 paths) saves 20 M instructions at 250 nodes (6.5 %, 0.6 ms), and the label is needed for the output; dropping the id `Set` of the shaper saves 32 M at 4,096 and is needed for duplicate ids.
- Tried, same layouts (golden 147 cases and digest 582 lines identical), and not kept because the difference was inside the run-to-run spread of the count: sorting node ids natively and removing duplicates through a `Map` in `ordered` of `shape.ts` (+7 M at 4,096); testing the first character of an id before the three `startsWith` of `reserve` (−3.5 M); the weights of x and y shared in `flatten` of `path.ts` (+9 M at 250); pruning a fork of the route index with `offChord` (7,761 visits against 7,765).
- Second pass (`RouterWork`, 2026-12-20, load 50 to 90; counts of the minimum of 9 processes, spread about 4 M or 1.5 %; the median of 5 spread 20 M under that load). A walk of `onCurve` costs about 3.5 k instructions per visit (20 extra walks of the 2,009 visits of the first obstacle search: +140 M), so all 7,765 visits are about 27 M, 10 % of a first call at 250 nodes, and the trials of detours (5,756 visits) 7 %. The 204 detours of the 250-node cluster (205 down) end like this: 18 find a clear track, **186 end stuck** (a full round of trials is blocked by cards already in the span, and the route is the original curve); at 4,096 inputs 303 of 431 detours are stuck. By outcome the trial visits are 2,705 in 332 trials that find a new card, 2,747 in 463 trials blocked by a card the span holds already, and 304 in 18 clear trials. Pruning cannot take more than the 7 % it spends, and none of the ways to prune keeps the result: testing the cards a detour already knows before a walk can end the loop before a new card widens the span (`grown` stops growing, and the original curve is returned through a card); collecting every crossing card of a trial instead of the first makes 148,482 visits instead of 7,765 (456 M instructions against 274 M at 250 nodes), because the first-hit walk stops at the first crossing and the full walk cannot. No pruning was kept.
- Ports of a live update (703, 704): in the first update of the 250-node cluster no card moves, 36 ports move on 32 faces (right and down), and **every one of them is on a face (card side) that gained or lost a connection**: ports are already assigned face by face from that face's own pins, ordered by the cross position of the other card, and a pin added to a face re-spaces that face by its count, which no stable scheme can avoid while the full route and a partial route must agree. `ports.test.ts` pins this. The other redrawn curves of the update (74 right, 117 down) are redrawn for obstruction and rail changes, not for ports.
- Not done: label sampling at a coarser tolerance (a quarter of a unit now; picking and the label share the samples, and 1 unit would save about 3 % of a first call at the price of a line that is up to a unit off its pick), and an integer key for the id `Set` at 4,096 (a `Map` of ids to integers costs as much as the `Set`). The rows still need 25 to 40 % off a first call and nothing measured gives more than 6 %; a first call that does not parse and compile the 107 kB of 161 functions it runs once is for the host (V8 flags and code caches), not for this code.

### Flow and camera follow-up

On the same Mac, `af12eb6720` compared with `508c19aaf5` on 2026-12-16. The paired columns alternate implementations against the same model in one Node process (12 warm-ups and 40 timed calls per version, load 5.59 to 5.46). The isolated columns use the first/warm protocol above in a separate `flow.bench.ts` run (load 6.18). All entries are p95 milliseconds. Compare paired to paired only.

| Input | Direction | Paired before | Paired after | Isolated first | Isolated warm |
| --- | --- | ---: | ---: | ---: | ---: |
| Cluster, 250 nodes and 500 links | Right | 1.091 | 0.442 | 2.649 | 0.388 |
| Cluster, 250 nodes and 500 links | Down | 1.037 | 0.380 | 2.545 | 0.388 |
| Release, 4,096 members | Right | 20.008 | 8.104 | 23.389 | 9.825 |
| Release, 4,096 members | Down | 19.016 | 6.945 | 22.493 | 9.565 |

All six graphs in both directions matched the previous layout. The large release still lays out all members. These numbers do not measure a folded scene or certify the page budget.

The [camera comparison](DECISIONS.md#graph-camera-during-input) uses the built Kit with the React profiling runtime in native WKWebView. Active movements and settlement are separate. `GraphCanvas.test.tsx` counts React commits, graph layout calls and transform writes, and checks the final hit target.

### Shape, layout and routes of 4,096 inputs (F3)

The plan's budget (Smart Graph layout and live status plan, line 705) is 4,096 input nodes reduced to at most 250 drawn, then laid out and routed, within 16 ms. `shape.bench.ts` times `shapeGraph`, `buildModel` and the flow `layoutGraph` with the merged connections: the first call in a new worker (20 workers) and 60 warm calls after 20 more. The release input has 4,096 nodes and 13,884 connections and draws 235 nodes and 887 lines. Cells are p95 in ms, right / down. Load is the 1, 5 and 15 minute averages that `uptime` printed before and after the run.

| Run, 2026-12-20, Apple M5 Max, Node 26.12.0 | Load | First call | Warm |
| --- | --- | ---: | ---: |
| `ddadd2c3e`, before F5 and these changes (`shape.bench.ts`) | 2.59 / 2.63 / 2.87 to 4.07 / 2.98 / 2.98 | 23.280 / 35.581 | 7.580 / 11.379 |
| Main with F5 (`fbeed1376`), round 1 of 3 | 7.94 / 8.36 / 11.10 to 7.71 / 8.30 / 11.06 | 26.06 / 28.80 | 7.94 / 9.53 |
| These changes, round 1 | the same | 23.37 / 26.64 | 6.58 / 8.24 |
| Main, round 2 | 7.71 / 8.30 / 11.06 to 7.41 / 8.23 / 11.02 | 27.03 / 31.78 | 8.48 / 9.49 |
| These changes, round 2 | the same | 25.28 / 29.83 | 6.84 / 8.50 |
| Main, round 3 | 7.41 / 8.23 / 11.02 to 7.30 / 8.20 / 10.99 | 26.59 / 32.52 | 8.29 / 10.30 |
| These changes, round 3 | the same | 23.55 / 28.43 | 6.34 / 9.10 |
| These changes (`shape.bench.ts` itself, one run) | 6.64 / 8.02 / 10.90 to 6.67 / 8.01 / 10.87 | 26.106 / 29.575 | 6.110 / 9.439 |

A round runs 20 first calls and 60 warm calls of each build in workers with the body of `shape.bench.ts`, the two builds taking turns so that a slow stretch of the host lands on both. F5 changed the layout of the release (a spare place after each leaf family: +4.11% and +5.06% of the drawn area), so the first row is not comparable with the others. The one-minute load was 4 to 8 while these were measured, and 8 to 11 over five and fifteen minutes: **there is no run of these changes at a load under 4**, the rounds show only the difference between the builds, and the first call is over 16 ms in all of them.

What each change did to the first call, in fresh processes (one first call in each, the builds alternating, medians), on main with F5:

| Change | Right | Down | Pairs, load |
| --- | ---: | ---: | --- |
| Read the shaper's indexed elements by key, not by `at()` (169,000 of the 214,000 `at()` calls of a first call; each costs about twice a keyed load before the code is optimised) | 3.2 ms less (26.4 to 23.4; the shaper 2.9) | 2.8 ms less (29.7 to 27.1; the shaper 2.7) | 40, load 5 to 6 |
| Compare bounds in the obstacle search, the rectangle union and the shaper's folds instead of calling `Math.min` and `Math.max` (88,000 calls to 12,000 right, 152,000 to 18,000 down) | 0.1 ms, within noise | 0.6 ms less (the layout 0.7) | 60, load 4 to 5 |

Both leave every layout as it was: 1,064 cases hash the same as on main (the examples and their shaping variants, 36 congested-gap graphs, and 160 random graphs drawn 800 ways, 160 of those followed by five live updates and two Tidy; 886 new drawings, 322 of them widening a gap), and so do the 582 layouts of F5's own digest.

A change that is not on the branch. Before F5, a new flow drawn down routed all 887 lines, widened a gap that the rails found too narrow, and routed 857 lines again. Drawing each line once took 5.7 ms off that first call (34.6 to 28.9) and 4.6 ms off the warm layout (9.3 to 4.7), paired at load about 5. F5 keeps the route of a line in a gap whose tracks come out the same, and neither the release nor the 250-node cluster widens a gap on main any more, in either direction. The same change then gained nothing: the layout of the release takes 14.34 ms down without it, 14.35 ms with a version that draws exactly what main draws and 14.31 ms with a fresh route of the final places (60 triples, load 5 to 6); it was no faster on the 250-node cluster, the 60-node cluster or the release example, or warm. A fresh route of the final places also differs from main's two passes in 3 of 886 random drawings (one curve takes another detour, two keep other probes): a curve that more than one card blocks takes the blocker that the route index finds first, and the shape of the index depends on where all the cards are, so a partial pass and a full one are not always the same.

Where a first call goes now (right, ms, median of 15 fresh processes, load 7): the shaper 12.1 (connections linked 4.4, projection 2.6, budget 1.3, one record for each node 1.1, ordering the nodes 1.0, sibling stacks 1.0), the model 0.4, the layout 11.8 (ranks and frames 3.2, 887 lines 5.7, ports 1.1, rails 0.7). Down the layout is 15.7 (lines 9.2). A graph of 250 nodes takes 14.3 and 14.5 ms (p95, the same bench run), so about half of the first call is the first use of the code that lays out and routes a graph, whatever its input; warm, the whole call is 6 to 9 ms. Reaching 16 ms for the first call needs less code run on it or a warm engine, not faster loops.

Tried without effect, before F5: inlining the obstacle tests, one hidden class for all the shaper's records, a split of its edge loops, and the path samples as plain number lists each moved the first call by less than the noise (0.5 ms).

### Live changes

The Graph page row above includes the host page around the graph. The two Flow measurements below (`17fdbe5919`) do not. The one-minute load at the start of the Flow run was 7.26. Neither browser benchmark measures native WKWebView or cold application startup.

**Flow canvas in Chromium.** `pnpm bench:render bench/render/graph-canvas.bench.tsx` draws 250 cards and 500 links. Updates include the React commit and browser layout, not a wait for paint. The browser report gives p99, not p95.

| Work | Mean ms | p99 ms | Samples |
| --- | ---: | ---: | ---: |
| Fresh mount through first paint and teardown | 46.9 | 54.7 | 32 |
| 10 removed, 10 added | 3.5 | 5.7 | 424 |
| 20 activity changes only | 0.4 | 0.7 | 3,491 |
| 50 activity changes only | 0.8 | 1.2 | 1,936 |

**Placement and partial routing only.** `pnpm bench packages/kit/src/components/GraphCanvas/steady.bench.ts --run` times a 20-change batch on an already drawn graph. Each direction has 20 first updates in separate Node workers and 200 warm updates (20 sequences of ten batches). No survivor moved and no node waited in these sequences. Both sizes were under their proposed p95 budgets when warm and **over on the first update** in both directions.

| Nodes drawn at start | Budget ms | Right first p95 ms | Right warm p95 ms | Down first p95 ms | Down warm p95 ms |
| --- | ---: | ---: | ---: | ---: | ---: |
| 250 | 4 | 5.502 | 1.898 | 4.787 | 1.881 |
| 1,000 | 12 | 14.147 | 7.495 | 14.201 | 7.352 |

**First update, before and after the cold-loop commit.** The 20-change batch is the one above; each cell is the first update in a fresh Worker (the bench's own protocol: 60 workers a cell in a focused script that loads its module from a `data:` URL as the bench does, a `file:` URL made the same code about 25% slower). The base is the F5 work merged onto `main` (`88d7fb3be`). p95 / mean in ms.

| Nodes drawn | Budget | Base (load 1.8 to 2.1, two runs) | Loops only (load 2.5 to 2.8) | Loops and rail refinement (load 15 to 22, interleaved with the base) | Final (`b09391317`) |
| --- | ---: | --- | --- | --- | --- |
| 250 right | 4 | 5.39 / 5.22, 5.61 / 5.28 | 5.66 / 5.25 | base 5.29, 5.46, 5.37 mean against 5.06, 5.10, 4.96 | not measured quiet |
| 250 down | 4 | 5.05 / 4.75, 5.29 / 4.90 | 5.10 / 4.83 | | not measured quiet |
| 1,000 right | 12 | 14.10 / 13.48, 14.57 / 13.80 | 13.70 / 12.42 | base 13.85, 13.70, 14.32 mean against 11.38, 11.02, 12.31 (p95 15.07, 15.03, 15.79 against 12.18, 11.49, 14.42) | not measured quiet |
| 1,000 down | 12 | 14.99 / 13.71, 14.85 / 13.82 | 14.02 / 12.61 | | not measured quiet |

The final commit adds the layout, placer and fan loops to the loops measured in the two columns before it. The load average stayed between 35 and 60 from 10:01 on, while other agents ran their suites, so it has no quiet figure and **neither budget is shown met at the first update**. Interleaved with the base at load 37 to 51 it was faster in 16 of 20 pairs; those absolute times are 2 to 5 times the quiet ones and prove nothing against a budget. `steady.bench.ts` itself ran once on the final commit at load 41 to 51 and printed first p95 15.4 and 9.4 ms at 250 nodes, 26.1 and 34.5 at 1,000, warm 10.5, 8.3, 38.1 and 16.4: it is not usable either. The warm figures above were not measured again. Zero survivors moved in every sequence, and 582 layouts of the benchmark and of fuzzed delta sequences (every example graph, both directions, Tidy included) hash the same before and after.

Where a first update at 250 nodes goes (ms, quiet load): 5.0 in all. A 60-node graph with the same 40 changed connections takes 2.5, which is the cold cost of the code itself, so the share that grows with the graph is about 2.5 at 250 nodes and 12 at 1,000 (12 µs for each card and its two connections). At 250 nodes: placement 1.4, ports 0.6, rails 0.3, the routing loop 2.3 (200 routes made again: 20 new curves, 11 obstructed, 35 with a moved port, 134 elbows of which 20 are new), bounds 0.2. At 1,000 nodes 429 elbows are made again for the same 20 new connections: a card's ports are spread evenly on its face, so one connection added to a hub moves all of them, and the rails of a gap are coloured again when any joins it. Letting every unchanged rail keep its track would have given 4.6 and 10.3 (an experiment, not shipped). Pinning those tracks for real was written and dropped: it makes a partial route differ from a full one, which `route.partial.test.ts` (`expectMatchesFull`) holds to be equal. The first update at 250 nodes needs ports and rails that keep their place between updates, which is a change of the router and not of its loops.

**Space for new siblings.** The same command compares each example after folding, with one spare place per eligible leaf family against none. The cost is the increase in drawing area (width × height, including frames and routes), not a change in node count.

| Example | Drawn | Right | Down |
| --- | ---: | ---: | ---: |
| Release | 17 | +43.24% | +85.71% |
| Cluster, 60 nodes | 54 | +43.90% | +32.00% |
| Cluster, 250 nodes | 225 | +14.50% | +37.15% |
| Release, 4,096 members | 235 | +4.11% | +5.06% |
| Dependency cycle | 14 | +39.02% | +2.59% |
| Network path | 12 | +27.04% | +38.64% |

## Agent graph tool overhead

`BenchmarkGraphTools` in `backend/pkg/graphtools/family_test.go` compares the same read through the hub with an admitted agent and through the native tool handler with JSON arguments. The tool times include decoding, admission, the read, shaping and redacting the answer, fitting it to the byte budget and encoding it. They exclude the relay transport and a real provider. Reply bytes measure the text returned by the tool, not the entire MCP exchange.

The `changes` row is a window around one pod, with the runs of the pod and the nodes it holds, on the same fixture. It was measured in its own session with the same flags (median of 5 runs of 300 ms) on `main` at `4ef4809a3` with this change. Its tool overhead is 0.0362 ms, which is more than the hub's own read on this small fixture, as it is for the other small leaves.

The `statement` leaf was added to `BenchmarkGraphTools` with the statement tool (G7 PR 8) and is not in the table below: it has not been measured yet.

These are local measurements of the graph family on the in-memory reference, not graph-store on the Large dataset. The first ten rows use the small graph of the tool examples, including a pod whose name is withheld. The `large/` rows add 250 pods and 1,005 versions to exercise fitting at the page limits. History was the most expensive answer to fit: the handler allocated 10.8 MB per read for a 31,994-byte reply.

Median of five runs per leaf in `ci2-linux-arm64:latest` with `--cpus 2` and `GOMAXPROCS=2`, using `go test -run '^$' -bench '^BenchmarkGraphTools$' -benchmem -count=5 ./backend/pkg/graphtools/...`. Times are milliseconds. Overhead is the tool median minus the corresponding hub median before rounding, not a percentile of paired differences.

| Leaf | Hub mean | Hub p95 | Tool mean | Tool p95 | Overhead mean | Overhead p95 | Tool B/op | Tool allocs/op | Reply bytes |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| `neighbourhood` | 0.0134 | 0.0222 | 0.0359 | 0.0819 | 0.0226 | 0.0597 | 38011 | 388 | 1647 |
| `path` | 0.0114 | 0.0177 | 0.0706 | 0.1765 | 0.0592 | 0.1587 | 36801 | 468 | 1205 |
| `explain` | 0.0143 | 0.0218 | 0.0352 | 0.0778 | 0.0209 | 0.0560 | 36779 | 467 | 1210 |
| `diff` | 0.0126 | 0.0219 | 0.0289 | 0.0639 | 0.0163 | 0.0420 | 30088 | 361 | 585 |
| `changes` | 0.0321 | 0.0826 | 0.0683 | 0.1550 | 0.0362 | 0.0724 | 75398 | 637 | 3978 |
| `history` | 0.0047 | 0.0092 | 0.0211 | 0.0393 | 0.0164 | 0.0301 | 23409 | 324 | 828 |
| `find` | 0.0059 | 0.0105 | 0.0170 | 0.0270 | 0.0111 | 0.0164 | 15992 | 187 | 1019 |
| `catalog` | 0.0052 | 0.0095 | 0.0091 | 0.0163 | 0.0039 | 0.0068 | 9984 | 126 | 525 |
| `coverage` | 0.0029 | 0.0035 | 0.0065 | 0.0114 | 0.0036 | 0.0079 | 7581 | 100 | 391 |
| `action_runs` | 0.0052 | 0.0092 | 0.0174 | 0.0285 | 0.0122 | 0.0194 | 18728 | 298 | 292 |
| `large/neighbourhood` | 0.9225 | 1.2904 | 1.5951 | 1.8653 | 0.6725 | 0.5749 | 1718072 | 5903 | 32407 |
| `large/history` | 0.5438 | 1.0181 | 7.4837 | 8.2594 | 6.9399 | 7.2413 | 10763424 | 44383 | 31994 |
| `large/find` | 0.2562 | 0.4506 | 0.7451 | 1.1070 | 0.4890 | 0.6564 | 891866 | 3965 | 32523 |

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
| `Changes/first-page` | 4.522 | 8.697 | 6.065 | 9.757 | 1.543 | 1.060 | 25% | 7,770,872 | 13,665 |
| `Changes/next-page` | 4.530 | 8.611 | 4.774 | 8.899 | 0.244 | 0.288 | 5% | 6,480,008 | 10,430 |
| `Diff/24h` | 1.483 | 2.115 | 3.041 | 4.241 | 1.559 | 2.126 | 51% | 2,715,472 | 7,360 |
| `Diff/7d` | 2.260 | 4.257 | 4.046 | 6.552 | 1.786 | 2.295 | 44% | 4,557,384 | 12,418 |
| `ChangesWindow/around-one-resource/first-page` | 6.121 | 9.921 | 6.082 | 9.922 | none | 0.001 | none | 8,052,232 | 14,294 |
| `ChangesWindow/around-one-resource/next-page` | 6.166 | 10.102 | 6.024 | 9.980 | none | none | none | 8,052,576 | 14,298 |
| `ChangesWindow/populations/first-page` | 5.281 | 9.064 | 5.379 | 8.937 | 0.098 | none | 2% | 5,631,505 | 8,646 |
| `ChangesWindow/populations/next-page` | 5.292 | 9.088 | 5.581 | 9.255 | 0.289 | 0.167 | 5% | 5,631,849 | 8,650 |
| `ActionRunsOfPopulations/page=50` | 0.274 | 0.400 | 0.325 | 0.472 | 0.051 | 0.072 | 16% | 143,532 | 606 |
| `Statement/names` | 4.549 | 7.772 | 4.117 | 7.027 | none | none | none | 9,250,206 | 26,383 |
| `Statement/relationships` | 1.016 | 1.575 | 1.932 | 2.799 | 0.916 | 1.224 | 47% | 2,575,293 | 16,376 |
| `Statement/explain/names` | 0.002 | 0.004 | 0.008 | 0.011 | 0.006 | 0.008 | 72% | 7,816 | 75 |
| `Statement/explain/relationships` | 0.003 | 0.005 | 0.012 | 0.018 | 0.009 | 0.013 | 73% | 9,696 | 82 |
| `Statement/guest` | 0.110 | 0.144 | 0.118 | 0.157 | 0.008 | 0.012 | 7% | 16,137 | 132 |
| `ActionRuns/page=50` | 0.051 | 0.088 | 0.079 | 0.121 | 0.028 | 0.032 | 35% | 41,313 | 318 |
| `Wide/Neighbourhood/now/depth=2` | 2.429 | 2.686 | 2.821 | 3.267 | 0.392 | 0.581 | 14% | 1,027,223 | 7,540 |
| `Wide/Find/live` | 0.172 | 0.181 | 0.289 | 0.336 | 0.117 | 0.155 | 41% | 202,060 | 1,394 |
| `Wide/Statement/relationships` | 4.916 | 5.632 | 7.510 | 8.795 | 2.594 | 3.164 | 35% | 2,956,435 | 17,406 |

The `Wide` leaves read the same dataset as a caller whose reach holds 1,024 populations, the most the plan allows: the five types of the dataset behind 1,019 types that hold nothing (`widened` in `bench_test.go`). The seam reads the same resources for it, which is why its own time is higher for the statement and the neighbourhood: the reference searches the list for each resource it reads.

**Version 3 statement measurements.** `Statement/names` and both `Statement/relationships` rows are from `116888352` with the versioned-node, handle and numeric-fact changes, before the separate observed-type index. In-memory reference history, the `BenchmarkGraphRead` estate above, local approximation, 2-CPU container on Apple arm64, median of 5 at 500 ms per sample. Host load average fell from 14.08 to 10.28. Overheads subtract the two medians before rounding; the hub below the seam on names is run-to-run spread, not a speedup.

The hub's relationship read now uses 16,376 allocations instead of 19,219 at ordinary reach, and 17,406 instead of 20,249 at wide reach. The comparison used the same whole-population admission check and fixture before the writer changes. The writer sizes its output lists from bounded position hints, checks an ordinary edge's member names without building a map and admits a resource only once across its versions.

**The wide time target still does not hold without the index.** A separate CPU profile of `Wide/Statement/relationships/hub` at `116888352` (five 300 ms samples) attributed 1.85 s to `Hub.Statement`: 1.16 s to the history calls, 0.44 s to opening the statement and 0.25 s to translating the answer. Opening includes 0.22 s in the benchmark's observation fixture grouping populations by type and 0.21 s checking whole-population grants. `Reach.Locate` searches observed types linearly, once per population for that check, and again to name resources in the answer. These are cumulative CPU samples, not per-read timings.

**Window entry, version 3 reader alone.** In five runs of `scripts/ui-next-bundle.mjs` per revision (Linux arm64, 2 CPUs), `c34b834eb` was 3,528,793 bytes raw and 1,180,387 gzip. With the shared reader at `116888352` it was 3,529,709 raw and 1,180,734 gzip every time: **+916 raw, +347 gzip**, above a no-growth target. Both entries had 903 modules. The runtime's `statement-envelope.ts` replaced the Graph page's `envelope.ts`; this comparison excludes changes to when the Graph page loads.

### Same-read statement overhead

`BenchmarkWideStatementOverhead` times the plan and execution **inside each Hub call**. The p95 is of the individual differences, not the difference between independent p95s. The share is total time outside the two history calls divided by total read time. It includes the source fixture, authorization and translation. The fixture now groups by type with an index instead of scanning all preceding types on every population. Both sides below use that same fixture and the same 1,024 populations; do not attribute the fixture change to production.

Local approximation, Linux arm64, Go 1.27.4, two CPUs, in-memory Reference, median of five 60-read samples per shape. `fd891f437` with only the new benchmark and fixture overlaid versus `5297cb92e`. Both return the same relationships. The types case puts the five populated types after 1,019 empty ones. The scopes case groups those empty populations across 16 types, at most 64 scopes each.

| Width | p95 overhead (ms) | Share of read | Bytes/read | Allocations/read |
| --- | ---: | ---: | ---: | ---: |
| Types | 1.647 → 1.354 | 18.45% → 14.19% | 3,172,124 → 2,293,096 | 17,433 → 13,502 |
| Scopes | 1.793 → 1.505 | 20.69% → 13.40% | 2,973,389 → 2,021,307 | 21,595 → 12,871 |

Both medians meet 2 ms, neither meets 10%. The slowest scoped sample reached 2.010 ms. Fixture grouping alone averaged 0.119 ms for types and 0.034 ms for scopes at the median. History, grants and output validation remain on the read path. These are not end-to-end window times. Separately, finding the unobserved types in a fully observed 48-type host plan fell from 2.706 to 0.280 µs with zero allocations (five 100 ms samples).

### Follow-up: statement, key and concurrent sidebar costs

Local approximation against `9d87f38af`, candidate `17c858c51`, Linux arm64, two CPUs, Go 1.27.4. Each number is a median of five samples under the same lock. For statements and paired ingestion the two builds alternated order between samples. The earlier measurements above used different batches.

| Same-read overhead, 80 reads/sample | p95 (ms), before → after | Share, before → after | Allocations/read, before → after |
| --- | ---: | ---: | ---: |
| Wide types | 0.927 → 0.917 | 13.38% → 12.56% | 13,502 → 13,092 |
| Wide scopes | 0.966 → 0.815 | 12.76% → 11.07% | 12,870 → 12,461 |

Both p95s are below 2 ms, but **the in-memory Reference still exceeds 10%**. The same source fixture as before remains included (0.093 and 0.021 ms/read after). These complete, ordered answers are not comparable to a truncated page or a store-backed read.

The paired `BenchmarkIngestWithKeysInTurns` and `BenchmarkIngestWithLinkFactsInTurns` (20 rounds per sample) measured **+3.1% → +0.8%** and **+5.5% → +4.9%** for the 3,200-member estate. These are elapsed-time estimates of incremental CPU, not a guarantee per pass. In a separate comparison with the independent leaves taken in alternating order (23 passes per sample), the medians of the five paired premiums were +4.55% and +4.22%. Some samples exceeded 5%. The larger workload that also declares keys on pods is not the estate and remains more expensive.

`BenchmarkGraphLiveSidebarWindows10k` runs three window callers on the same host, one with open sources and two without. Each alternates the full sidebar with a single scope. The benchmark checks each answer and each window's metadata calls. Same benchmark overlaid on the baseline, 140 rounds per sample:

| Three concurrent callers | Before | After |
| --- | ---: | ---: |
| Time per three reads (ms) | 4.655 | 2.808 |
| Individual read p95 (ms) | 14.849 | 8.165 |
| Individual read p99 (ms) | 27.632 | 18.784 |
| Bytes per three reads | 6,935,368 | 4,441,910 |
| Allocations per three reads | 109,289 | 73,368 |
| Metadata calls by window | 0 / 20 / 20 | 0 / 20 / 20 |

The savings come from the metadata path. With the existing single-window benchmark (50 reads/sample), metadata reads went from 2.779 to 1.349 ms for all scopes and 2.813 to 1.432 ms for one scope. Open-source reads took 1.227 → 1.397 ms and 1.713 → 2.221 ms with unchanged allocation counts. The latter make no enumeration calls and do not use the optimized metadata admission. The workload measures host calls with a scripted provider, not desktop rendering, sustained memory use, network delay or the Large estate.

### Complete wide reads after projection and reach changes

`BenchmarkWideStatementOverhead`, unchanged ordered relationship query, full 200-row Reference answer. The timed region still includes fixture observation and the host checks every population and returned resource. The reader reuses lookup work in observation order. The writer reuses validated address prefixes within one translation, not admission decisions between reads.

Linux arm64 with two CPUs, Go 1.27.4, server tags, alternating build order across five samples of 90 reads. Medians from `3e3681d86` and `46cef666f`:

| Width | Share before → after | p95 overhead (ms) before → after | Bytes/read before → after | Allocations/read before → after |
| --- | ---: | ---: | ---: | ---: |
| Types | 12.54% → 8.84% | 0.932 → 0.766 | 2,212,761 → 2,116,850 | 13,092 → 13,026 |
| Scopes | 11.24% → 8.23% | 0.975 → 0.656 | 1,929,522 → 1,879,944 | 12,461 → 12,202 |

All ten candidate samples met both thresholds. The highest share was 8.992% and the slowest sample p95 was 0.929 ms. Fixture grouping still accounted for 0.101 and 0.023 ms per read at the median. This local approximation measures the host, not a production estate or a rendered window.

### The reads of G4 PR 9

The leaves `Linked`, `Dependents`, `NeighbourhoodFacts`, `HistoryProjection` and `FindCount` of `BenchmarkGraphRead` (`bench_counts_test.go`) read the same dataset, with facts recorded for some of its pods and for one more config map, and, for `FindCount`, 15 more types of 20 resources each in `ns-00`. **These are host numbers, not a container's:** the lock of the 2-CPU container run (`.rm-bench.lock`) was held by another measurement for the 20 minutes this one waited. Apple M5 Max, darwin/arm64, the in-memory reference history, the binary of this change after its review, in five passes of `-test.short -test.run=^$ -test.count=1 -test.benchtime=500ms -test.benchmem -test.cpu=2`, the median of the five passes, alternating with the binary of the change before its review (which admits what it lists before it counts, and answers `notCounted` for a population it cannot certify). No leaf of the table moved by more than 4% between the two but `FindCount/20-types/scope`, which takes 8% to 10% more (0.035 against 0.032 ms), because a row of a count is made from the first owner of each scope. The host load average was 14.6 at the start of the run and 5.7 at its end, so compare ratios and allocations, not absolute times. Re-record them in the container on the runner class when the lock is free.

| Leaf | Seam mean | Seam p95 | Hub mean | Hub p95 | Overhead mean | Overhead p95 | Share of the hub's read | Hub B/op | Hub allocs/op |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| `Linked/50-replicasets` | 0.664 | 0.949 | 1.114 | 1.616 | 0.450 | 0.667 | 40% | 1,844,568 | 6,913 |
| `Linked/50-pods` | 0.057 | 0.085 | 0.157 | 0.238 | 0.100 | 0.153 | 64% | 244,360 | 2,066 |
| `Dependents/node` | 0.079 | 0.103 | 0.085 | 0.112 | 0.006 | 0.008 | 7% | 85,416 | 85 |
| `Dependents/replicaset` | 0.019 | 0.026 | 0.023 | 0.031 | 0.004 | 0.005 | 17% | 26,888 | 91 |
| `NeighbourhoodFacts/plain` | 0.117 | 0.162 | 0.150 | 0.211 | 0.033 | 0.049 | 22% | 165,736 | 915 |
| `NeighbourhoodFacts/facts` | 0.140 | 0.195 | 0.175 | 0.246 | 0.035 | 0.051 | 20% | 193,959 | 1,487 |
| `NeighbourhoodFacts/facts-and-counts` | 0.171 | 0.237 | 0.211 | 0.294 | 0.039 | 0.056 | 19% | 229,522 | 1,861 |
| `HistoryProjection/page=1000/whole` | 0.234 | 0.399 | 0.267 | 0.493 | 0.032 | 0.094 | 12% | 893,024 | 9,053 |
| `HistoryProjection/page=1000/projection` | 0.643 | 0.928 | 0.681 | 1.017 | 0.039 | 0.089 | 6% | 1,381,276 | 19,055 |
| `FindCount/20-types/scope` | 0.008 | 0.010 | 0.035 | 0.045 | 0.027 | 0.035 | 76% | 34,416 | 238 |
| `FindCount/20-types/every-scope` | 0.037 | 0.041 | 0.156 | 0.173 | 0.119 | 0.132 | 75% | 27,912 | 125 |

The allocations of the two `Linked` leaves rose from 6,562 and 1,713 to 6,913 and 2,066 when the hub began to admit each root before it asked the history: the hub holds a root to the same admission as the service does.

The leaves of the other reads did not regress. Against the binary of `7b48a18d8`, in five passes at a host load average of 15.4 at the start and 12.4 at its end, the hub's mean for each of `History`, `Neighbourhood`, `Find`, `FindBy`, `Path` and `Connections/Neighbourhood` was between 0.84 and 1.04 times the mean of `7b48a18d8`'s (the largest rise is `FindBy/labels/hub`, 1.04 times, with its seam, which this change does not touch, at 1.02 times). Against the binary of the change before its review, in five passes at a host load average of 4.6 at the start and 8.0 at its end, each of them, and the leaves of `Statement`, `ActionRuns` and `ActionRunsOfPopulations`, was between 0.93 and 1.04 times its mean. The hub allocates a little more for the reads that return nodes and matches, because a node and a match each have a member more: `Find/live/hub` 37,488 B against 35,416 (and one allocation), `Neighbourhood/now/depth=1/hub` 638,104 B against 631,176.

The 20 types of a sidebar count in 0.05 ms (p95) in a scope and 0.17 ms in every scope, with 238 and 125 allocations. The store-backed numbers of these reads are added by the history provider's PR 6 script, not by this file.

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

### Current reads of an unrecorded connection (G4 PR 14)

**Local approximation, 2-CPU container on Apple arm64**, `bba895d0944b4d94a7dc040c8227741946cd62bd`.
These are medians of five runs, five reads per run, on `ci2-linux-arm64:latest`, Linux arm64, `GOMAXPROCS=2`.
The backend is the hub's live port over the host source coordinator. Recording is off. The reads include
the host's reference admission, route validation and invocation boundary. The scripted plugin runs locally;
there is no remote service latency. Listing the fixture into the open views is outside the timed reads.

`BenchmarkGraphLiveReads10k` uses 100 owners and 9,900 children. Each child declares two relationships.
The depth-two walk returns 201 nodes. The second read asks also for the projected phase and counts,
including a tally of 198 first neighbours. Both medians fit the 100 ms row; the projected read was 0.93
times the plain read on this fixture. This comparison is not a claim that adding projections is faster.

| Read | ms/read | B/read | allocations/read |
| --- | ---: | ---: | ---: |
| Neighbourhood | 90.590 | 90,980,588 | 831,798 |
| AttributesCounts | 83.823 | 69,102,614 | 542,685 |
| Find | 3.491 | 958,688 | 9,673 |
| Linked50 | 70.535 | 76,728,934 | 618,350 |
| Path | 60.644 | 61,610,840 | 503,944 |
| Dependents | 54.418 | 57,752,860 | 505,100 |

`BenchmarkGraphLiveSidebar10k` asks for 20 type counts in one call. Each type has 500 members, 250 in
each of two scopes. The owning window counts complete point-in-time listings with gap-free updates.
The scoped read checks all 10,000 addresses against a shared 100,000-row limit; the all-scopes read
uses each listing's length. Both recheck the listings before delivery. A different window has none
of those listings and makes one metadata request per type, without following a continuation.

| Read | ms/read | metadata lists/read | B/read | allocations/read |
| --- | ---: | ---: | ---: | ---: |
| Open/Scope | 1.900 | 0 | 1,406,558 | 23,764 |
| Open/All | 1.260 | 0 | 1,388,801 | 23,073 |
| Metadata/Scope | 3.042 | 20 | 2,779,534 | 43,284 |
| Metadata/All | 2.732 | 20 | 2,762,843 | 42,596 |

To repeat, use the `backend/pkg/plugin/resource` test binary with
`-test.run='^$' -test.bench='^BenchmarkGraphLive(Sidebar|Reads)10k$' -test.benchtime=5x -test.count=5 -test.benchmem`.

## A connection whose keys keep changing (G5b PR 8)

A watch that names a connection is told of a change of its live keys as a reset with the cause `links`, which the follower tells a page as a change of its data. The registry coalesces these over a floor of one second for each watch entry, whatever the rate of the changes
(`TestWatchLinksAgreementAndThrottle`), so a watch is told of them at most once a second, and a page reads again at most once a second for them. The commits of the connections a watch names, which a page that names a far connection is told of as it is of its own, share the watch's 250 ms
interval: a watch is nudged at most four times a second for all its causes together, however many connections it names.

These re-read costs are for signals that invalidate a read, not for applying a delivered delta on the Graph page. What reads again is what the page keeps current, not only its links: each part of the page reads once a signal has come since its last read began (`startable` in `ui-next/graph/core/model.ts`). On the Graph page that is the neighbourhood, and while they are shown the changes and the coverage of the
axis, the versions and the details of the selected resource, and the finder's list. The neighbourhood is the hub's join of the links over the history, and where the connection records nothing it is the walk of the connection as it is now (the row "Live fallback" above: 55 ms for 10,000 resources).
A page names its own connection and the connections that the links of its graph reach (32 together at most, `GRAPH_WATCH_MAX_TARGETS`), so **a connection whose keys keep changing costs every visible page whose graph reaches it about one such re-read a second, for as long as it changes**
(and up to four a second when the connection's own commits invalidate the read that often). The Relationships section of a detail page reads the neighbourhood and nothing else, at the same rates.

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

## Statement budget of a guest (G4 PR 10)

An agent and every window that is not the person's own run the statements whose plan fits `{rounds 2, operations 6, anchors 50, rows 500}` (`GuestStatementBudget`); the person's own window and the host have no budget of the hub's. The calibration ran on **3 simulated days**. The slowest measured live-graph plan that fits ran in 117.5 ms at p95, below the 200 ms target. A traverse and a reach each cost one round, one operation and one anchor whatever they read, so the row limit stays at 500.

**The 200 ms result applies only to live-graph plans.** Treat the time-window and `AS OF` families as understated until a 30-day run exists. The seven-day changes query could read only three days of changes.

| | |
| --- | --- |
| Status | Local approximation, 2-CPU container on Apple arm64, not the CI runner class. |
| Backend | The history provider through its glue (`hostglue`), SQLite at layout 12, at the commit `d6553f2` of its repository (its working tree copied, with one file added that times the families below), run in `docker run --cpus 2` on image `ci2-linux-arm64` (Go 1.27.4, linux/arm64), alone under the shared bench lock. The host's load average was 16 to 19 at the end of the run. |
| Dataset | The Large profile of the generator, seed 1, **3 simulated days** (a 3.57 GB file, about 4.59 million events loaded). It is **not** the 30-day Large file: that file is at layout 10 and the provider at layout 12 sets it aside, and the 3-day load alone took 31 minutes, so a 30-day load was not attempted. The live graph is the Large profile's; the history that a window of changes reads is the 3 days'. |
| Statistic | Each family is run for 32 roots of the dataset, 5 times each, up to 160 reads, each the plan (`Explain`) and then the run, as the hub asks them. The table gives the median and the p95 of each, timed apart, and the slowest run. |
| Not measured | The history of one resource: no resource of the 3 days holds the 50 versions that the harness asks for, so the family has no root. A reach from many anchors. The 30-day file. |

| Family | Plan: rounds / operations / anchors / rows | Fits the guest budget | Plan, p95, ms | Run, p50, ms | Run, p95, ms | Run, max, ms |
| --- | --- | --- | --- | --- | --- | --- |
| named hub, one relationship in, names | 1 / 1 / 1 / 500 | yes | 0.41 | 18.71 | 45.53 | 80.78 |
| named hub, one relationship in, whole nodes and edges | 1 / 1 / 1 / 500 | yes | 0.28 | 21.12 | 35.87 | 52.80 |
| named hub, one relationship in, names, 100 rows | 1 / 1 / 1 / 100 | yes | 0.27 | 4.38 | 5.66 | 17.54 |
| named pod, one relationship out, whole | 1 / 1 / 1 / 500 | yes | 0.16 | 0.54 | 1.21 | 1.95 |
| replica sets of a scope, one relationship, 50 rows | 2 / 2 / 50 / 50 | yes | 0.20 | 1.70 | 3.71 | 4.46 |
| replica sets of a scope, one relationship, 500 rows | 2 / 2 / 100 / 500 | no: anchors | 0.25 | 2.88 | 8.03 | 23.05 |
| pods of a scope, names ordered, 50 rows | 1 / 1 / 50 / 50 | yes | 0.17 | 1.23 | 7.05 | 29.33 |
| pods of a scope, names ordered, 500 rows | 1 / 1 / 100 / 500 | no: anchors | 0.24 | 2.61 | 13.47 | 27.34 |
| pods of a scope, filter on a fact, 50 rows | 1 / 1 / 50 / 50 | yes | 0.21 | 2.26 | 6.08 | 18.19 |
| pods of a scope, whole nodes, 50 rows | 1 / 1 / 50 / 50 | yes | 0.18 | 1.72 | 4.40 | 9.97 |
| named pod, two relationships in a chain | 2 / 2 / 1 / 500 | yes | 0.27 | 0.69 | 2.91 | 11.67 |
| named pod, four relationships in a chain | 4 / 4 / 1 / 500 | no: rounds | 0.34 | 0.71 | 2.47 | 6.32 |
| named pod, a star of three relationships | 1 / 3 / 1 / 500 | yes | 0.28 | 1.25 | 2.59 | 4.11 |
| named hub, reach of 1 to 3 relationships | 1 / 1 / 1 / 500 | yes | 0.39 | 25.12 | 53.67 | 76.09 |
| named hub, reach of 1 to 6 relationships | 1 / 1 / 1 / 500 | yes | 0.27 | 78.56 | 111.45 | 149.57 |
| named pod, reach of 1 to 3 relationships, both ways | 1 / 1 / 1 / 500 | yes | 0.25 | 44.11 | 98.95 | 198.52 |
| changes of a hub, 24 hours, depth 2 | 1 / 1 / 1 / 500 | yes | 0.21 | 68.22 | 85.05 | 131.15 |
| changes of a hub, 7 days, depth 2 | 1 / 1 / 1 / 500 | yes | 0.15 | 46.27 | 58.48 | 65.35 |
| diff of a hub, 24 hours, depth 2 | 1 / 1 / 1 / 500 | yes | 0.15 | 57.49 | 68.69 | 94.62 |
| neighbours of a hub (procedure) | 1 / 1 / 1 / 500 | yes | 0.16 | 14.50 | 21.07 | 23.38 |
| traverse of a hub, depth 3 (procedure) | 1 / 1 / 1 / 500 | yes | 0.20 | 93.25 | **117.52** | 148.91 |
| catalog of the populations (procedure) | 1 / 1 / 0 / 500 | yes | 0.11 | 5.66 | 7.38 | 14.62 |
| coverage of a scope (procedure) | 1 / 1 / 0 / 500 | yes | 0.07 | 0.07 | 0.20 | 0.36 |
| shortest path from a pod to a node (the pairs sampled had no chain) | 1 / 1 / 2 / 500 | yes | 0.10 | 0.06 | 0.17 | 0.30 |
| count of the pods of a scope | 8 / 8 / 100 / 1 | no: rounds, operations, anchors | 0.06 | 0.08 | 0.26 | 0.41 |
| count of the relationships of a hub by type | 1 / 1 / 1 / 500 | yes | 0.14 | 1.18 | 1.83 | 4.04 |

The store refused some reads of the two families of replica sets as an invalid request (a scope with more resources than one statement may read), and those refusals are not times: 105 and 135 of the 160 reads were timed. What the table says of the budget:

- **Rows hold the time.** The slowest measured plans that fit read much and answer 500 rows: a traverse, a reach and the changes or the diff of a window, at 54 to 118 ms (p95); one read of the reach of a pod, both ways, took 199 ms. Their plans cost one round, one operation and one anchor, so that only the rows of the answer can hold them. The same one-relationship plan asked for 100 rows and not 500 runs in 5.7 ms instead of 45.5 ms.
- **Anchors and rounds were not what cost.** A plan that searches for its start with 100 anchors and 500 rows runs in 8 to 13 ms (p95), and one with four rounds in 2.5 ms. They stay outside the guest budget on its numbers (a guest names its start or asks for 50 rows; a chain of four relationships is the person's), not for a time that was measured.
- **The plan is cheap.** It takes 0.04 to 0.14 ms (p50) and at most 0.41 ms (p95) on the store for plans of one to four rounds, so that asking for it before every run adds that to each statement. A request that names no rows asks for the 1,000 of the default, which is over the 500 of the budget: a guest names the rows it wants.

## Edge attributes (G4 PRs 12 and 13)

Local approximation, 2-CPU container on Apple arm64 (`ci2-linux-arm64`, `GOMAXPROCS=2`), one measurement at a time under the shared bench lock. The host is the PR 12 working tree at `97135b0f9` with review changes. The ingest timings below are medians of five samples on the same 3,200-member estate as [the links baseline](../links/BASELINE.md#ingest-cpu-without-keys), with no storage calls.

| `BenchmarkGraphIngest` in `backend/pkg/plugin/resource` | Base `a84515a5a` (ns/member) | With edge attributes (ns/member) | Change |
| --- | ---: | ---: | ---: |
| `upsertOf` | 984.5 | 993.5 | +0.9% |
| `edges` | 1,992 | 1,996 | +0.2% |
| `project` | 2,306 | 2,318 | +0.5% |

The base and candidate alternated over five pairs of 50 passes. The isolated `edges` leaf includes validation of the incoming JSON and UTF-8 (`Scan`). The projection uses `ScanValid` on JSON already encoded by the host. The standalone edge time exceeds the historical 825.9 ns on **both** revisions; the paired comparison isolates this change. Allocations per pass did not change (53,500 / 25,400 / 108,800 respectively). The larger edge records add about 237 KB per pass to `edges` and `project`.

The ingest-with-keys target is less than 5% extra time. The extra fixture gives 100 members one derived link apiece with two tracked facts. Both sides of each comparison project the same links. The separate leaves used 50 passes per sample. The in-process comparison alternated passes in the same process for 200 rounds per sample, so its ratio is less sensitive to changes in machine load.

| Projection and keys leaves | Separate leaves (ns/member) | Extra time | Paired `estate/project` | Paired target |
| --- | ---: | ---: | ---: | --- |
| `BenchmarkGraphIngest/project` and `BenchmarkIngestWithKeys/estate` | 2,216 / 2,374 | +7.1% | 1.030 (`BenchmarkIngestWithKeysInTurns`) | Met |
| `BenchmarkGraphIngest/projectLinkFacts` and `BenchmarkIngestWithKeys/estateLinkFacts` | 2,381 / 2,409 | +1.2% | 1.027 (`BenchmarkIngestWithLinkFactsInTurns`) | Met |

The separate leaves without link facts exceed 5%; neither paired measurement does. The new fixture meets the target in both comparisons.

**G4 follow-up: projection and keys.** Local approximation, Linux arm64, two CPUs, Go 1.27.4, server tags, same estate and shared lock. These short comparisons against `fd891f437` measure the production extractor at `2ab504380` with unchanged workloads. Medians of five; bytes and allocations cover one 3,200-member pass (12 passes per sample).

| Leaf | Bytes before → after | Allocations before → after | ns/member before → after |
| --- | ---: | ---: | ---: |
| project | 4,937,800 → 4,390,578 | 108,801 → 98,800 | 2,462 → 2,390 |
| estate | 5,014,707 → 4,457,900 | 109,602 → 99,601 | 2,611 → 2,639 |
| projectLinkFacts | 5,061,064 → 4,513,825 | 111,301 → 101,301 | 2,578 → 2,412 |
| estateLinkFacts | 5,137,954 → 4,581,134 | 112,102 → 102,102 | 2,663 → 2,662 |

The extractor saves over 547 KB per pass, more than the additional edge storage above. It does not reliably improve CPU time with keys. `BenchmarkIngestWithKeysInTurns` and `BenchmarkIngestWithLinkFactsInTurns` (20 rounds per sample) measured +3.0% → +2.8% and +4.0% → +4.6%. Shorter paired samples (12 rounds) gave +4.7% and +5.9% after the change. The separate leaves were +10.4% and +10.4%. The 5% target is not consistent. The key results still own their backing storage; keys from one member must not be overwritten when processing the next.

**Sidebar counts.** Local approximation, 2-CPU container on Apple arm64, SQLite layout 13 through the history provider, host `a38b50122`. `BenchmarkCountedReads` records 20 types of 2,000 resources each in a single namespace. Each number is the median of five sample p95s, five reads per sample. This compares selectors on the same synthetic data, not the Large dataset or a cluster under churn.

| Selector | Before (`e51646e0`) | After (`3c662165`) | Budget |
| --- | ---: | ---: | ---: |
| One scope | 10.47 ms | 16.47 ms | 100 ms |
| Every scope | 211.69 ms | 16.55 ms | 100 ms |

The all-scope read counts live rows directly only when the caller can read the whole kind, all identities fit the scan bound and all were already live at the requested instant. It still reads the scopes for coverage. Otherwise it uses the ordinary walk. The one-scope path did not change; its spread between runs illustrates the noise of this local comparison.

On `e51646e0` the same fixture measured 19.38 ms for 50 linked roots, 1.47 ms for a projection of 1,000 versions, 0.25/2.69 ms for tally at depth 1/3 and 0.54/0.52 ms for a neighbourhood without/with facts.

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

Run one measurement at a time on a machine. When a row of this table becomes measurable, add its leaf to `BenchmarkGraphRead` or to the benchmarks of the hub, and replace "Not measurable today" with the figure and the commit. The rows of G4 PR 9 were measured on the host, at `7b48a18d8` with this change, because the lock of the container run (`/Users/joshuapare/Repos/omniviewdev/worktrees/.rm-bench.lock`, taken with `flock -w 1200`) stayed held for 20 minutes.

## The nightly run

The leaves of `BenchmarkGraphRead` (in `backend/pkg/graphquery`, each with the leaves `seam` and `hub`) are not yet rows of the nightly `action-performance` run. Nothing holds them back: the run compares the candidate with `main` as it was a day before, and `main` has these benchmarks, so a row is compared from its first nightly run. To add them, list them in `scripts/ci/action-benchmarks.sh` and `scripts/ci/action-benchmarks.test.mjs`. `scripts/ci/action-budgets.mjs` then fails the run when the median of a row regresses by more than 10% and all five samples are slower than the baseline's.

## For graph-store

`hostglue/kit_test.go:81` turns every History not-found into nil, so `sentenceReachRoots` will fail there until that wrapper is deleted (not a G3 failure).
