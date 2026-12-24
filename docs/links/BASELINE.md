# Links baseline (phase L0)

The numbers that the links phases hold their budgets to, with what today's code measures beside each, and the fixture, the link cases and the type counts that L3, L5 and graph G5b start from. L0 writes no product code. A row that today's code cannot measure says so and names the bench that its phase adds; it holds no number that was not measured.

Each of the 16 rows of the links plan's budget table is in the table below, in the plan's order, in one of four states:

- **Measured**: a number from today's code or from graph-store's committed results, with the source named in the row or under it.
- **Confirmed target**: nothing exists to measure and the target stands, with the reason.
- **Waiting on a phase**: the code the row times is not written. The row names the bench that the phase adds.
- **See budgets.md**: [`docs/graph/budgets.md`](../graph/budgets.md) already holds the row, so it carries no number here (one fact lives in one place).

## Where the numbers come from

| | |
| --- | --- |
| Status | Local approximation, 2-CPU container on Apple arm64, to be re-recorded on the CI runner class. |
| Reference machine | The GitHub-hosted `ubuntu-24.04` runner of the nightly `action-performance` job in `.github/workflows/pr.yml`, with `GOMAXPROCS=2` and 5 samples (`scripts/ci/action-benchmarks.sh`). |
| Machine used | A Docker container limited to 2 CPUs (`--cpus 2`, `GOMAXPROCS=2`) on an Apple M5 Max host, image `ci2-linux-arm64` (Go 1.27.4, linux/arm64, kernel 7.0.14-linuxkit). The host load average was 3.9 at the start of the ingest run and 3.8 at its end. One measurement ran at a time, under the shared bench lock. |
| Backend | The ingest bench has no backend: it times the projection of the host's ingest. The store rows come from graph-store, as the rows say. |
| Commit | omniview `main` at `4f3aaf529`, with the working tree of the change that adds this file. Re-record after it merges. |
| Date | 2026-12-14 |
| Run | The compiled test binary run with the flags of `scripts/ci/action-benchmarks.sh`: `-test.short -test.run=^$ -test.count=5 -test.benchtime=500ms -test.benchmem -test.cpu=2`. |
| Statistic | The median of the 5 samples, for `ns/op`, `ns/member`, `B/op` and `allocs/op`. These benches report means; they have no p95. |

The figures move with the load of the host. Read them as an order of magnitude. The nightly run compares a candidate with a baseline measured on the same runner in the same run; it does not compare against these.

## The fixture

`estate-eks-small` is one EKS cluster in account `111122223333` and region `eu-west-1`, seen by two plugins. Its data is in `backend/pkg/graphhistory/graphhistorytest/testdata/estate-eks-small/` and `LoadEstate` in `estate.go` reads it.

- **Kubernetes:** the Ingress and Service set of the Ingress proof (graph G0), three nodes, one volume, one service account, one pod and one `TargetGroupBinding`, under the type ids that the Kubernetes plugin gives a discovered resource (`k8s:/nodes`, `k8s:networking.k8s.io/ingresses`). The plans call them `core::v1::Node` and so on, and the plugin refuses that form. `manifest.json` lists both names. The connection record holds the server and certificate authority of the EKS cluster, and an exec block of `aws eks get-token`.
- **AWS:** twelve types, listed by the real AWS plugin (`pkg/plugin/resource`, commit `83d8e6d`) from 24 recorded exchanges. 22 are what the emulator floci answered, with its values replaced by the fixture's. Two are handwritten and say so in the manifest: the cluster has the authority of the connection (floci answers none), and the web listener lists both of its certificates (AWS lists the default one). `aws/golden` holds what the plugin listed, never a hand-made body.
- **Links:** `links.json` holds 28 expected links with their kinds and plan rows (20 of the Ingress proof, 7 for L3, the connection for L5), 3 references that nothing holds, and 2 links that are undecided and left out. `relationships.json` names the five resources whose Relationships sections L3 asserts, and the two modes of recording.
- **Replay:** `GOWORK=off go run ./scripts/links/estate-eks-small -aws-plugin <AWS checkout> -kubernetes-plugin <Kubernetes checkout> -check` needs no Docker and no AWS credentials, and never writes to a checkout or to the fixture. It first runs the Kubernetes plugin's own test of its declaration golden (a golden that is stale against the plugin's declarations fails the run, and the plugin's module must be downloadable), then compares what the AWS plugin lists and declares, the Kubernetes plugin's declaration golden and the manifest (the commit and SDK of each plugin) with the captures in `backend/pkg/graphquery/testdata/estate-eks-small-links/`; `-update` rewrites them and the commit of each plugin that made them. The captures are the proof of the hub's: the bodies that the AWS plugin lists now (they carry `_Arn` and the other fields it writes for keys), its catalog's key declarations (34 types), and `kubernetes/keys.json`, a copy of the Kubernetes plugin's own golden (`pkg/plugin/resource/resourcers/testdata/keys.golden.json`, kept equal to its key table by that plugin's test). Three files there are written by hand and say so: `aws/exchanges` (two answers to the listener certificates, which the plugin asks for since G5b PR 10, and the cluster's answer with its control plane logging on), `overlay.json` (what the declarations need of the Kubernetes objects) and `links.json`. `rules.json` is what the host derives from both plugins' declarations; the test in `backend/pkg/plugin/resource` keeps it equal, and `RESOURCE_UPDATE_ESTATE_RULES=1` rewrites it. The fixture's own `aws/golden` was listed by the AWS plugin at `83d8e6d` and is kept for the history seam's tests.

## Type counts (links plan, open question 14)

| What | Count |
| --- | --- |
| AWS types in `pkg/plugin/resource/types.go` (plan text says 79) | 109 |
| Recorded by graph G5b (security group, certificate, load balancer, listener) | 4 |
| Types that the plan's L3 text names as key-bearing, with the four above, the IAM role and the target group | 27 |
| Types of one connection that the ingest records (`maxGraphIngestTypes`) | 48 |
| Types that the AWS plugin declares keys on, as L3 left it (read from the plugin's catalog, `aws/catalog.json` of the captures) | 34 |
| Of those, recorded from their lists (`RecordListings`) | 34 |
| Slots of the 48 left after them, with no relationship declared | 14 |
| Slots of the 48 that the estate's Kubernetes connection uses | Not measured here: the captures hold the Kubernetes plugin's key declarations and not its catalog (its types are discovered), so the planner is not run over it. The Kubernetes plugin's change states it. |

48 holds for the 34 that L3 declares, from the plugin's own catalog: `TestEstatePlannerRecordsEveryKeyBearingTypeOfThePluginThatListsItsTypes` plans it, and records all 34 from their lists with none left out. The AWS plugin declares no relationship, so 14 slots are left. It would not hold if every AWS type declared `aws.arn`, which the Key kinds table gives to "every AWS resource": 109 types do not fit in 48. The estate's 12 types are inside the 34. The plan's AWS count was out of date, and its text still says that ECR images have no type: the plugin has `ecr::v1::Image`, and the estate does not list it. No plugin declares a digest (L3-9), so the pod's digest is no reference of the estate.

## Budget rows (links plan, "Performance budgets")

| Budget | Plan target | Today | State | What the number is, or what it waits on |
| --- | --- | --- | --- | --- |
| Key extraction during ingest | At most 5% more ingest CPU than without keys | Ingest without keys: 2,612 ns a member (`project`), under "Ingest CPU without keys" below | See budgets.md | Row "Ingest with keys" of `budgets.md`, which cites the figure here. `BenchmarkIngestWithKeys` (G5b) compares with `BenchmarkGraphIngest/project`: 5% is 2,743 ns a member. |
| Keys per resource | At most 32 declared (the SDK's bounds: 16 fields a type, 32 values a record), typical 2 to 6 | 0.4 to 2.0 a resource over the shapes under "Keys per resource" below, at most 4 | Measured | Counted from the key sets of the benches, under "Keys per resource" below. The most key-heavy resource of the estate, the Ingress `web`, holds 5 keys (2 security groups, 2 certificates, 1 name). `linktest.Validate` and the histogram in diagnostics hold the plugins to the bounds. |
| Key rows in the store | At most 1.5 times today's `node_key` rows at Large (4.5M rows, 479 MiB); no extra rows for `same_resource` | 4,508,464 rows, 1.46 GiB (SQLite) | Measured | Under "Key rows" below. The row count is the plan's. The 479 MiB is not today's size: it is 3 times less. Joshua decides whether to correct the plan text. |
| Find by an exclusive key across environments | graph-store's Q8 target, 30 ms | Store figures under "Store numbers" below | See budgets.md | The read through the seam is the row "Find by exclusive key" of `budgets.md`. |
| Find by a shared key with many holders (`oci.digest`) | p95 at most 100 ms on Postgres for the first page of 50 | Store figures under "Store numbers" below | See budgets.md | The read through the seam is the same row of `budgets.md`. The plan's 29.8 ms is the median of three p95s, not a p50. |
| Link resolution per node in the hub join (16 keys, live index) | p95 at most 2 ms | Not measurable: no hub and no live key index | Waiting on G5b | `BenchmarkLinkResolve` in `backend/pkg/links`, over the live key index. |
| Neighbour with links | At most 1.3 times the same read without links | Not measurable | See budgets.md | Row "Neighbourhood with links on" of `budgets.md`. |
| Traverse | Unchanged from the graph plan's budgets with `Links` off | Depth 3, 2,000 nodes: SQLite 15.9 and 24.1 ms, Postgres 34.8 and 52.6 ms (full, random and hub roots) | Measured | Quoted from graph-store's committed Large results, under "Store numbers" below. Not re-run. |
| Path with links, depth 4 | p95 at most 75 ms | Not measurable | See budgets.md | Row "Path" of `budgets.md`. |
| Changes and Diff with links | At most 1.3 times without | Not measurable: the store has no links | Waiting on G3 PR 2 | Leaves `Changes/links` and `Diff/links` of `BenchmarkGraphRead` over the reference come with G3 PR 1, and the store bench with PR 2. The reads without links are in `budgets.md`. |
| `related` with links in checks | Inside the checks plan's 5 ms per subject at 250 nodes | Not measurable: no links in a read | Waiting on C7 | `BenchmarkRelated` of the checks plan (C2), with links joined once G5b has landed. The read without links is "Related binding" in `docs/checks/BASELINE.md`. |
| Watch delivery of a link change | Commit to delivery 750 ms | Not measurable | See budgets.md | Row "Watch, commit to delivery" of `budgets.md`. |
| Detail page Relationships with links | p95 at most 100 ms after the page's own data | No UI baseline is possible | See budgets.md | Row "Relationships section with links" of `budgets.md`. The page waits for G5b and G9. |
| Palette identifier search | p95 at most 50 ms | Not measurable | See budgets.md | Row "Palette identifier search" of `budgets.md`. |
| Live key index memory | At most 48 MiB at Large | Not measurable: no index | See budgets.md | Row "Live key index at the Large estate" of `budgets.md`. |
| Credential graph recompute after a binding change | At most 200 ms | Not measurable: no credential graph | Waiting on L6 | `BenchmarkCredentialRecompute`, a host bench over the `omniview/credential` writer that L6 builds. |

## Ingest CPU without keys

`BenchmarkGraphIngest` in `backend/pkg/plugin/resource/graph_ingest_bench_test.go` times what the ingest does with each member of a listing: `upsertOf`, the edges that the declarations of the type read from the body (`graphextract.Reader.Read`, called by `attach`), and `digestOf`. It runs 3,200 members in the shapes of the estate: 2,400 pods, 100 nodes, 400 service accounts, 200 Ingresses and 100 Services, with their labels, facts and references. A pod's body is about 2.6 KiB. The decoding of a body and the write to the history are not timed. Each iteration is one pass over all members.

| Leaf | ns/op (one pass) | ns/member | B/op | allocs/op |
| --- | --- | --- | --- | --- |
| `BenchmarkGraphIngest/upsertOf` | 4,117,394 | 1,287 | 2,574,445 | 53,500 |
| `BenchmarkGraphIngest/edges` | 2,642,896 | 825.9 | 1,873,600 | 25,400 |
| `BenchmarkGraphIngest/project` | 8,358,012 | 2,612 | 5,222,481 | 108,800 |

`project` is the whole path of a member (`upsertOf`, `attach` and `digestOf`), and the row that `BenchmarkIngestWithKeys` compares with. Run it with `GOWORK=off go test -run '^$' -bench GraphIngest -benchmem ./backend/pkg/plugin/resource/`, or as the container run described in `docs/graph/budgets.md` ("Run them") with the flags above.

## Keys per resource

Counted from the key sets that the benches give, with the declarations of the Kubernetes plugin as links L3 declares them, conditions included. The first two rows are the listing of `BenchmarkIngestWithKeys` (the 3,200 members of the estate-eks-small shapes) read by the `estate` and the `pods` declarations; the last two are the generators of `BenchmarkLinksIndex` (the Large estate's 266,819 resources). They are counts, not timings, and the same on every run.

| Shape | Resources | With a key | Keys | A resource | A resource with a key | Most |
| --- | --- | --- | --- | --- | --- | --- |
| Ingest listing, `estate` declarations | 3,200 | 700 | 1,300 | 0.41 | 1.86 | 4 |
| Ingest listing, `pods` declarations | 3,200 | 3,100 | 3,700 | 1.16 | 1.19 | 4 |
| Index, `estate`: a quarter of Large | 66,704 | 66,704 | 133,408 | 2.00 | 2.00 | 4 |
| Index, `pods`: all of Large | 266,819 | 266,819 | 266,819 | 1.00 | 1.00 | 1 |

A node, a service account, a Pod (one key for each distinct repository, so two containers of one image make one) and an Ingress hold 1, 1, 1 and 4 keys. The 100 Services of the listing are of type ClusterIP, so each reads its conditions and no key; a Service of type LoadBalancer reads up to three fields, and one of type ExternalName a fourth. The listing has no volume. The most that a type declares is 4 fields, of 16 allowed, and the most that a resource holds is 4 values, of 32. Graph G5b's declarations, which read a node name for each Pod and gave an Ingress a fifth key, counted 2.13 (estate) and 1.75 (pods) at Large.

## Store numbers

Quoted from graph-store's committed Large results, not re-run: `docs/bench/final-large-notes.md` at graph-store commit `03c88cf` (2026-11-30), from the query runs of 2026-11-29 (`query-*-l8-*` and `query-*-l11-*`). Large, 30 days, 266,819 live nodes and 20,894,910 history rows, on an Apple M5 Max shared with other work, not a 2-CPU container. SQLite 3.54.1 (ncruces) at layout 8; Postgres 18.7 in Docker at layout 11. The figure of each cell is the **median over three runs of the p95**, with the lowest and the highest in brackets, in ms.

| Read | SQLite 8, full | Postgres 11, full | SQLite 8, slim | Postgres 11, slim | Target (SQLite / Postgres) |
| --- | --- | --- | --- | --- | --- |
| Find by `provider-id` (F61, S53) | 0.0495 [0.0483 to 0.0792] | 0.777 [0.769 to 28.8] | 0.0450 | 0.902 | 20 / 30 |
| Find by `volume-id` (F64, S56) | 0.0499 [0.0470 to 0.0555] | 1.28 [0.689 to 21.0] | 0.0412 | 0.694 | 20 / 30 |
| Find by `dns-name` (F65, S57) | 0.0441 [0.0417 to 0.0497] | 1.34 [0.931 to 19.4] | 0.0393 | 0.748 | 20 / 30 |
| Find by `image-digest` (F63, S55) | 1.15 [1.10 to 1.35] | 29.8 [19.6 to 90.1] | 1.01 | 13.0 | 20 / 30 |
| Traverse depth 3, 2,000 nodes, random root (F4, S4) | 15.9 [15.6 to 16.2] | 34.8 [34.7 to 36.6] | 16.2 | 29.6 | 30 / 60 |
| Traverse depth 3, 2,000 nodes, hub root (F5, S5) | 24.1 [23.8 to 24.3] | 52.6 [48.3 to 185] | 26.8 | 42.4 | 30 / 60 |

The plan says 29.8 ms is a p50 for `image-digest`. The column of the file is the median p95, so 29.8 ms is a p95, and its three runs ranged from 19.6 to 90.1 ms: the plan's 100 ms budget has little room on Postgres. After G3 PR 2 changes the layout these rows are stale. To refresh them, run graph-store's hand-run store benchmark on a loaded 30-day Large database (the load takes about 3 hours), as the `Command` row of each report says:

```sh
cd graph-store/bench
go run ./cmd/graphbench query -backend sqlite -driver ncruces -profile large -days 30 -projection full -name <name>
go run ./cmd/graphbench query -backend sqlite -driver ncruces -profile large -days 30 -projection slim -only Q1,Q2,Q3,Q4,Q8 -name <name>
```

The Postgres runs add `-backend pg -pg-dsn <dsn>` and the layout's schema.

## Key rows

`graphbench size` over the committed Large 30-day SQLite file (`.test/graphbench/sqlite-ncruces-large-30d.db`, written 2026-12-06), run in a 2-CPU container on 2026-12-14: 7 minutes 4 seconds, exact row counts.

| Backend | Table | Rows | Table bytes | Index bytes | Total |
| --- | --- | --- | --- | --- | --- |
| SQLite, measured here | `node_key` | 4,508,464 | 759.6 MiB | 735.4 MiB | 1.46 GiB |
| Postgres layout 12, quoted | `node_key` | not quoted | not quoted | 1.74 GiB | 2.30 GiB |

The Postgres figure is `docs/HANDOFF.md` line 221 of graph-store at commit `d41581d`. No Postgres Large load exists on this machine, so it was not measured. The row budget is at most 1.5 times the measured rows: 6,762,696. The plan's 479 MiB is the size before the index covered closed intervals (graph-store `docs/design.md` line 164: `node_key_by_node` grew from 73.3 to 735.4 MiB), and the plan's text should say 1.46 GiB. To refresh: `go run ./cmd/graphbench size -backend sqlite -db <file> -work <dir> -profile large -days 30`.

## Linked resources (L8)

No figure of a host is recorded here yet. "Holds by test" is a count or a bound that a test asserts.

| Budget | Target | State | What holds it, or what measures it |
| --- | --- | --- | --- |
| Wait added to a destructive question | None past the 5 s bound of the dependents' count | Holds by test | `TestASlowLinkReadKeepsTheCount` |
| Link read, a target with 100 declared neighbours and 8 links | Recorded | Not recorded | `BenchmarkLinkedResources` (`backend/pkg/plugin/resource`), over the in-memory history: it times the hub and the host, not a provider |
| A batch of 50 targets: how many are checked inside the bound, the rest said not checked | Recorded | Not recorded | No bench |
| Reads before a row's menu opens | 0 | Holds by test | `ui-next/plugins/host/relationships/LinkedActions.test.tsx` |
| Reads when it opens | 1 record, 1 catalog, at most 1 access ask | Holds by test | `ui-next/plugins/host/relationships/LinkedActions.test.tsx` |
| Entry size | At most +1 kB | Not recorded | Not measured |
| AWS calls of a power action | 1 dry run, 1 write | Holds by test | `pkg/plugin/resource/power_actions_test.go` in `omniview-plugin-aws` |

## The nightly run

None of these benches is a row of the nightly `action-performance` run yet. That run times every listed row at the pinned baseline (`BASELINE_HOST_SHA` in `.github/workflows/pr.yml`) as well as at the candidate, and the pin does not contain `BenchmarkGraphIngest`, so a row listed before the pin moves would fail the run. `BenchmarkGraphIngest/upsertOf`, `/edges` and `/project` join `scripts/ci/action-benchmarks.sh` in the change that moves the pin, with the leaves of `BenchmarkGraphRead` that graph G0 and G3 add. One pin move serves all of them (links plan, open question 4).
