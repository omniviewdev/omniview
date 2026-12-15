# Graph read budgets

The budgets that the graph queries work holds each read to, with what today's code measures beside each target. A row that today's code cannot measure says so and names the reason; it holds no number that was not measured.

The targets are p95 on graph-store's Large dataset (30 days, about 267,000 live nodes and 10.5 million versions), measured through the hub with a warm live key index. The baselines below are not that: they time the seam's reads against the in-memory reference of `graphhistorytest`, on a dataset of about 10,000 resources, so they show what the seam costs when nothing but the answer is done. A baseline far under its target does not show that the target is met. The store and the hub add to it, and the phases that add them measure that.

## Where the numbers come from

| | |
| --- | --- |
| Status | Local approximation, 2-CPU container on Apple arm64, to be re-recorded on the CI runner class. |
| Reference machine | The GitHub-hosted `ubuntu-24.04` runner of the nightly `action-performance` job in `.github/workflows/pr.yml`, with `GOMAXPROCS=2` and 5 samples (`scripts/ci/action-benchmarks.sh`). The baselines in this file are local approximations from a 2-CPU arm64 container, to be recorded again there. |
| Machine used for the baselines | A Docker container limited to 2 CPUs (`--cpus 2`, `GOMAXPROCS=2`) on an Apple M5 Max host, image `ci2-linux-arm64` (Go 1.27.4, linux/arm64, kernel 7.0.14-linuxkit). The host ran other work while the benchmarks ran: its load average was 6.5 during the run recorded below. |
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

The dataset is built by `newEstate` in `backend/pkg/graphhistory/graphhistorytest/bench_test.go`.

## Budgets and baselines

Baselines are p95 in milliseconds with the mean in brackets, from the `BenchmarkGraphRead` leaf named in the row. A figure from another benchmark says which.

| Read or path | Budget (p95) | Baseline today | Measured by, or why it is not measurable today |
| --- | --- | --- | --- |
| Hub overhead per read (reach, locate, translate) | 2 ms, and under 10% of the read | Not measurable today | There is no hub yet. The code it replaces, `GraphHistoryService`, is timed by the benchmarks in `backend/pkg/plugin/resource/graph_history_read_bench_test.go`, over that package's in-memory fake history. They report means only: a neighbourhood of 10 resources costs the host 0.043 ms, 100 resources 0.38 ms, 250 resources 1.04 ms, and 250 resources over 300 namespaces 1.39 ms. For 100 resources a changes read costs 0.46 ms, a find 0.45 ms, a statement 0.76 ms and a history 0.007 ms. The share of a read needs a store-backed read and is not recorded. |
| Link resolution per read, up to 250 nodes | 15 ms | Not measurable today | The seam carries no keys and no links, and nothing in the host resolves one. |
| History, one page of 50 versions | 10 ms | 0.033 (0.022) | `History/page=50`, a resource of 1,000 versions. |
| History, 1,000 versions with a field projection (check runs) | 50 ms | Not measurable today | The seam has no field projection, and a page holds at most 1,000 versions (it held 500 when this was measured). For scale only, a page of 500 versions takes 0.54 (0.23) in `History/page=500`. It is a page, not the 1,000 versions with a projection. |
| Neighbourhood, depth 2, 250 nodes, now | 50 ms | 3.95 (1.57) | `Neighbourhood/now/depth=2`. Depth 1, 193 nodes, takes 1.76 (0.96) in `Neighbourhood/now/depth=1`. |
| Neighbourhood with links on | 1.3 times the same read without links | Not measurable today | The seam carries no links. The read without links is the row above: 3.95 ms. |
| Neighbourhood at an instant 7 days back | 100 ms | 3.17 (1.38) | `Neighbourhood/at-7d/depth=2`, after the week of churn described above. The reference holds its history in memory, so it does not show the extra pages that a store reads for a churny hub. |
| Neighbourhood across 4 connections | 1.5 times the single-connection number | Not measurable today | A query names one root in one environment, and no read crosses environments. The single-connection number is the neighbourhood row above. |
| Linked, 50 roots, depth 1 (list columns, extension rows) | 100 ms | Not measurable today | No read of linked resources exists. |
| Extension linked read for one subject | 50 ms | Not measurable today | No linked read for extensions exists. |
| Relationships section with links | 100 ms | Not measurable today | The section does not read links yet. |
| Find, live / with removed resources | 20 ms / 50 ms | 0.006 (0.005) / 0.006 (0.006) | `Find/live` and `Find/with-removed`: the first page of 50 of the pods whose name starts with `pod-0`. The reference answers from a sorted index in memory, so this is the floor of a find. |
| Find by exclusive key / shared key, first page | 30 ms / 100 ms | Not measurable today | The seam carries no keys. |
| Palette identifier search | 50 ms | Not measurable today | No identifier search exists. A find matches the name prefix of one type in one environment. |
| Path, up to 6 hops / with links | 50 ms / 75 ms | Not measurable today | The seam has no Path read. |
| Changes, 24 hours, 2 hops, first page / each next page | 200 ms / 50 ms | 13.8 (6.37) / 19.2 (7.40) | `Changes/first-page` and `Changes/next-page`. The next page is the sixth, asked by its cursor. The reference gathers the whole window for each page, so a later page costs about what the first does. |
| Diff, 24 hours | 100 ms | Not measurable today | The seam has no Diff read. |
| Statement, default caller budget | 200 ms, refused before running when the plan's cost is over budget | 18.5 (5.90) and 3.69 (1.56) | `Statement/names`: the names of the pods, cut at the reference's default bound of 1,000 rows. `Statement/relationships`: replica sets with the relationships they hold. A refusal before the run is not measurable today: the seam carries no plan cost. |
| Live fallback, neighbourhood depth 2, a 10,000-resource connection | 100 ms | Not measurable today | No live fallback read exists. |
| Live key index at the Large estate | 48 MiB | Not measurable today | There are no keys and no index. |
| Ingest with keys | under 5% more CPU than without | Not measurable today | Nothing derives keys at ingest, so there is no side with keys to compare with. The side without keys is timed: 2,612 ns for each member of the whole projection (`BenchmarkGraphIngest/project`, 3,200 members of the estate-eks-small shapes), in [`docs/links/BASELINE.md`](../links/BASELINE.md). |
| Watch, commit to delivery | 750 ms | Not measurable today | There is no watch read. |
| Watch, 1,000 idle watches | under 1 ms added per commit, no wakeups between commits | Not measurable today | There are no watches. |
| Agent tool result | 32 KiB by default | Not measurable today | There is no agent tool for the graph and no output budget package. |
| Graph page, applying a delta of 20 changes | 16 ms to re-render, 0 nodes moved | Not measured here | The benchmarks of this change are Go benchmarks. The page's vitest bench joins the existing nightly `render-bench` run when the delta is applied by the page. |

One read that the table has no row for is timed as well: a page of 50 action runs of a resource that has 100 takes 0.17 (0.095) ms in `ActionRuns/page=50`.

## Measurements

The reference, from `BenchmarkGraphRead` in `backend/pkg/graphhistory/graphhistorytest/bench_test.go`. The brackets are the lowest and the highest of the 5 samples.

| Leaf | Mean, ms | p95, ms | B/op | allocs/op |
| --- | --- | --- | --- | --- |
| `History/page=50` | 0.022 (0.019 to 0.026) | 0.033 (0.031 to 0.035) | 32,328 | 406 |
| `History/page=500` | 0.230 (0.224 to 0.259) | 0.543 (0.489 to 0.631) | 326,664 | 4,006 |
| `Neighbourhood/now/depth=1` | 0.958 (0.870 to 0.988) | 1.757 (1.692 to 2.300) | 367,632 | 852 |
| `Neighbourhood/now/depth=2` | 1.573 (1.268 to 1.757) | 3.954 (2.469 to 4.225) | 512,928 | 1,029 |
| `Neighbourhood/at-7d/depth=2` | 1.375 (1.130 to 1.723) | 3.173 (1.772 to 3.559) | 515,120 | 1,166 |
| `Find/live` | 0.005 (0.004 to 0.005) | 0.006 (0.005 to 0.006) | 6,304 | 8 |
| `Find/with-removed` | 0.006 (0.005 to 0.007) | 0.006 (0.006 to 0.007) | 6,400 | 14 |
| `Changes/first-page` | 6.374 (5.978 to 7.947) | 13.844 (11.933 to 26.024) | 4,638,664 | 8,289 |
| `Changes/next-page` | 7.401 (6.777 to 10.938) | 19.172 (12.948 to 32.965) | 4,638,729 | 8,290 |
| `Statement/names` | 5.903 (4.498 to 6.249) | 18.457 (12.544 to 20.028) | 6,469,103 | 7,078 |
| `Statement/relationships` | 1.557 (1.151 to 1.922) | 3.691 (1.827 to 5.346) | 1,231,290 | 10,225 |
| `ActionRuns/page=50` | 0.095 (0.077 to 0.099) | 0.172 (0.155 to 0.185) | 21,992 | 68 |

The host service that the hub replaces, from `backend/pkg/plugin/resource/graph_history_read_bench_test.go` (`BenchmarkGraphHistoryNeighbourhood` and `BenchmarkGraphHistoryReads`), on the same machine, the same day and the same flags, while the host load average was 4.6. These report means only.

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

## Run them

```sh
GOWORK=off go test -run '^$' -bench GraphRead -benchmem ./backend/pkg/graphhistory/graphhistorytest/
```

That gives a quick local figure. To record a baseline, build the test binary for the container and run it with the flags above:

```sh
GOWORK=off GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go test -c -o /tmp/graphhistorytest.test ./backend/pkg/graphhistory/graphhistorytest
docker run --rm --cpus 2 -e GOMAXPROCS=2 -v /tmp:/out <go image> /out/graphhistorytest.test \
  -test.short '-test.run=^$' -test.count=5 -test.benchtime=500ms -test.benchmem -test.cpu=2 '-test.bench=^(BenchmarkGraphRead)$'
```

Run one measurement at a time on a machine. When a row of this table becomes measurable, add its leaf to `BenchmarkGraphRead` or to the benchmarks of the hub, and replace "Not measurable today" with the figure and the commit.

## The nightly run

The leaves of `BenchmarkGraphRead` are not yet rows of the nightly `action-performance` run. That run times every listed row at the pinned baseline (`BASELINE_HOST_SHA` in `.github/workflows/pr.yml`) as well as at the candidate, and the pin does not contain these benchmarks, so a row listed before the pin moves would fail the run. The rows join `scripts/ci/action-benchmarks.sh` and `scripts/ci/action-benchmarks.test.mjs` in the change that moves the pin, and from then on `scripts/ci/action-budgets.mjs` fails the run when the median of a row regresses by more than 10%.

## For graph-store

`hostglue/kit_test.go:81` turns every History not-found into nil, so `sentenceReachRoots` will fail there until that wrapper is deleted (not a G3 failure).
