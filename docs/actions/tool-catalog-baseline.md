# Tool catalog baseline

The numbers the tool catalog budgets are judged against, the removal gates that keep the old relay surface from coming back, and the judged queries search is held to. The design is the tool catalog and router mode plan; this file is what that plan's first phase (TC0) records before any of it changes.

Every number here is **a local approximation: 2-CPU container on Apple arm64, to be re-recorded on the CI runner class**. A budget that compares timings is judged on the same runner, against numbers recorded there, not against this file.

## How the numbers were taken

| | |
| --- | --- |
| Commit | omniview `main` cc4ef4617 plus the TC0 change itself (the three benchmarks below that it adds; uncommitted when measured) |
| SDK | `plugin-sdk` v0.43.0, as `go.mod` pins it |
| Machine | Apple M5 Max, macOS 27.0.1, 128 GiB |
| Container | Docker Desktop 29.9.2, Linux VM with 18 vCPUs, one container with `--cpus 2`, `linux/arm64`, Go 1.27.4 |
| Build | `CGO_ENABLED=0`, `-tags purego`, `GOMAXPROCS=2`, run from an empty directory with an empty environment (as `scripts/ci/action-benchmarks.sh` does) |
| Samples | `-test.count=5 -test.benchtime=500ms -test.benchmem -test.cpu=2`, the medians below with the minimum and maximum beside them |
| Load | The host was shared with other agents. One-minute load average: 13.9 at the start of the benchmark run and 16.7 at its end; 13.9 and 11.1 around the idle runs. One measurement ran at a time; other work did not stop. The spread shows how much that mattered |
| Backend | A synthetic in-process provider. No plugin process, no gRPC, no network, no MCP transport. The nightly run builds with cgo on an `ubuntu-24.04` runner, so its figures will differ |

Datasets:

- **Grouped discovery and projection**: one plugin (`action-fixture`) with one configured connection, 20 resource types with 25 actions each, 500 actions. `BenchmarkMCPProjection` uses five descriptor shapes (read, write, type-scoped write with a nested object, destructive with confirmation, type-scoped read with an array); the other two use one write shape.
- **Policy update and idle CPU**: 20 plugins with one connection each, four opted-in connection actions per plugin (from TC1; the figures below were recorded with four connection-scoped plugin tools per plugin, and a run on the new dataset is Not recorded), and each plugin's five grouped resource tools and `list_connections`: 200 catalog entries.
- **Listed bytes**: one plugin with one configured connection: its five grouped resource tools and `list_connections`.

## Before numbers

| Measure | Median (min to max of 5) | Benchmark |
| --- | --- | --- |
| `catalog` call, 500 actions | 11.68 ms (10.67 to 12.40) | `BenchmarkActionBaselineGroupedDiscovery/Catalog` |
| Allocated per `catalog` call | 12,340,068 B in 65,808 allocations (12,255,584 to 12,344,538 B) | same |
| Response of one `catalog` call | 890,791 B | same, `response-B/op` |
| Provider reads per `catalog` call | 2 catalog reads, 20 action-list reads | same, `catalog-reads/op`, `action-list-reads/op` |
| Grouped tool list, one plugin | 17.4 µs, 37,064 B in 280 allocations, 6 tools | `BenchmarkActionBaselineGroupedDiscovery/ToolList` |
| Listed tool bytes, five grouped tools of one plugin | 5,937 B | `BenchmarkActionBaselineListedBytes`, `listed-grouped-B/plugin` |
| Listed tool bytes, those and `list_connections` | 6,308 B | same, `listed-B/plugin` |
| Grouped action projection, 500 actions | 2.875 ms (2.791 to 3.057), 3,725,603 B in 27,822 allocations | `BenchmarkMCPProjection` |
| Grouped action projection, one descriptor shape | 2.596 ms (2.461 to 2.859), 3,470,321 B in 25,522 allocations | `BenchmarkActionBaselineMCPProjection` |
| Policy update | p50 37.8 µs (37.0 to 39.4); mean 45.2 µs (43.6 to 49.2); 76,473 B in 324 allocations | `BenchmarkPolicyUpdate` |
| Relay idle CPU, 65 s | 0.0085 s (0.0081, 0.0085, 0.0100: three runs) | `BenchmarkRelayIdleCPU` |

What each one covers:

- `catalog` call: the `resource_discover` tool's `catalog` operation on a warm controller. It rebuilds the whole live catalog, with every input schema, and encodes it. The policy, the MCP transport and the connection lifecycle are not in it.
- Listed tool bytes: each tool as `tools/list` sends it (the JSON of the MCP tool, with its input schema and annotations).
- Projection: `BuildResourceCatalog` over metadata that is already held. Discovery, policy, JSON encoding and transport are separate. The absolute budget `scripts/ci/action-budgets.mjs` enforces for `BenchmarkMCPProjection` is 5 ms.
- Policy update: one `ServiceWrapper.SetToolOverride` call: validate, ask for approval when access widens (the fixture's presenter approves at once), save, retire the old policy, project the new one over the cached catalog. Each iteration flips one tool between enabled and disabled, so every iteration changes what is published. The Wails runtime call, JSON of the request and the real approval window are not in it.
- Relay idle CPU: user plus system CPU of the test process over 65 s with nothing changing, with the 30 s rediscovery tick of `Relay.ServiceStartup` repeated by the benchmark (two ticks fall in the window). It includes the test process's own housekeeping. The relay has had no such tick since G7 PR 9 (`docs/graph/MIGRATING.md`), and the benchmark repeats none: later runs are not comparable with these figures except for the part of the cost that is not the tick.

### Not re-measured

- **Whole-host idle CPU.** The record is 0.49 s of CPU per 65 s idle after the discovery change; it was 3.89 s before it (`docs/performance-profiling-2026-11-02.md`, `docs/ui-next/optimisations.md` HGO-45). 0.49 s is the baseline a later phase compares with. It needs the running desktop app with plugins and a cluster, and the container has no GTK, so this phase quotes it and does not claim a new figure. `BenchmarkRelayIdleCPU` is the relay's share of it and is what a later phase can repeat.
- **Policy update through the real RPC.** The HGO-45 record has p50 9.11 ms through the Wails runtime endpoint with a real approval; the section 10 budget (p50 at most 10 ms) is stated against that. `BenchmarkPolicyUpdate` times the service method only, so its 37.8 µs is not comparable with 9.11 ms. It is the figure a change in the projection or the document shows up in.

### Against the plan's earlier figures

The plan quotes a run on main 4be8dfd on a 4-core Xeon. Same fixtures, different code and machine:

| Measure | Plan | This record |
| --- | --- | --- |
| `catalog` call time | 16.6 ms | 11.68 ms |
| Allocated per `catalog` call | 13.6 MB | 12.3 MB |
| Response of one `catalog` call | 806,791 B | 890,791 B |
| Provider reads per `catalog` call | 2 and 20 | 2 and 20 |
| Projection, 500 actions | 5.48 ms (1.79 to 2.09 ms in earlier records) | 2.875 ms |
| Listed bytes, five grouped tools | 5,340 B | 5,937 B |

The response and the listed bytes are larger than in the plan's run; this phase did not look into why.

## Which budgets these judge

| Section 10 budget | Reference here |
| --- | --- |
| Full build, 500 actions: no slower than `BenchmarkMCPProjection` on the same runner | 2.875 ms |
| Memory: 13.6 MB allocated per catalog call before | 12.3 MB |
| Search page and `catalog` response: 806,791 B before | 890,791 B |
| Router profile tool list: 5,340 B per plugin for grouped tools alone | 5,937 B per plugin |
| Provider reads per search: 2 catalog and 20 action-list reads before | 2 and 20 |
| Idle host: no regression on 0.49 s per 65 s | 0.49 s (record); relay alone 0.0085 s |
| Policy update p50 at most 10 ms | 9.11 ms (record, real RPC); 37.8 µs (service method) |

## Where the benchmarks run

`BenchmarkActionBaselineGroupedDiscovery`, `BenchmarkMCPProjection` and `BenchmarkActionBaselineMCPProjection` are rows of the nightly action-performance run already (`scripts/ci/action-benchmarks.sh`, `scripts/ci/action-budgets.mjs`). `BenchmarkActionBaselineListedBytes`, `BenchmarkPolicyUpdate` and `BenchmarkRelayIdleCPU` are not. That run compares each sample against a baseline snapshot built from the commit pinned in `pr.yml` (`BASELINE_HOST_SHA`, "refresh these pins together"); a benchmark the pinned commit lacks has no baseline samples and fails the paired run. They join the list when that pin moves to a commit that has them. `BenchmarkRelayIdleCPU` sleeps 65 s per run and stays a by-hand probe.

To repeat the run, in a container with `--cpus 2` (the relay package builds without cgo with the `purego` tag):

```sh
GOWORK=off GOTOOLCHAIN=local CGO_ENABLED=0 go test -c -tags purego -trimpath -o mcprelay.test ./internal/mcprelay
GOMAXPROCS=2 ./mcprelay.test -test.short -test.run='^$' -test.count=5 -test.benchtime=500ms -test.benchmem -test.cpu=2 \
  -test.bench='^(BenchmarkActionBaselineGroupedDiscovery|BenchmarkMCPProjection|BenchmarkActionBaselineMCPProjection|BenchmarkActionBaselineListedBytes|BenchmarkPolicyUpdate)$'
GOMAXPROCS=2 ./mcprelay.test -test.short -test.run='^$' -test.benchtime=1x -test.cpu=2 -test.bench='^BenchmarkRelayIdleCPU$'
```

## Removal gates

`backend/pkg/toolcatalog/removal_test.go` holds one gate for each thing the tool catalog replaces. A gate scans the Go files of the host tree (or the directories it names) and fails the test when its pattern is found. Every gate is off in TC0: the phase that deletes the thing turns its gate on in the same change. The test runs in the existing `go test ./...` of `task check:go-test`. While every gate is off it reads no files.

| Gate | Scope | Turned on by |
| --- | --- | --- |
| an import of `pkg/v1/tools` or of the host's tools controller, `CapabilityTools`, or `capability.Tools` | host tree | TC1 |
| `BuildCatalog` | host tree | TC1 |
| a `HostFamily` interface | `backend/pkg/actions` | TC2 |
| `_resource_discover` or `_list_connections` | `internal/mcprelay` | TC5 |
| `resourceToolName` | host tree | TC5 |
| the instructions text that sends agents to the `catalog` operation | host tree | TC5 |
| `ToolView`, or `ListTools` on the relay service | `internal/mcprelay` | TC6 |
| the `mcp/tools_changed` event name | host tree | TC6 |

Each gate has a sample line it must match and a clean line it must not, checked while the gate is off, so a gate cannot rot unseen. Run against today's tree with every gate on, each finds code (1 to 27 matches), so each one fails until its phase deletes it. The plugin SDK has the same test for `pkg/v1/tools` and `CapabilityTools` in `internal/removalgate`, run by its `go test ./...`.

`internal/auditgate/events_test.go` lists the `mcp/tools_changed` event name, so TC6 changes it with the event.

## Search relevance corpus

`backend/pkg/toolcatalog/testdata/relevance.json` holds a fixture catalog and 62 judged queries. TC3's scorer is held to it: every query's first row, and at least 95% of the entries each query expects in the first three rows.

- The 163 catalog entries come from the Kubernetes plugin's static descriptors (`feature/ui-next` a243160): 15 resource types with their kubectl short names and categories, the generic resource operations, and the actions an agent can reach. Streaming actions (`restart` on Deployment, StatefulSet and DaemonSet; `drain`) are not on the agent lane and have no entry, so the restart queries expect `rollout-restart`. The 23 host entries use the ids and wording the plans give for the graph, context and skills, signals, problems, checks, resource, views and development families.
- The queries cover plain words, short names, sentences with stop words, one-edit typos, host tools, a context hint (it lifts an entry and drops none), filters (`effect`, `lane`, `category`, `kind`, `conn`, negation) and queries that must return nothing. `kitAgrees` marks the queries the kit's `scoreTextMatch` must rank the same way (every word matches, none misspelled, no stop word).
- Op titles and summaries are placeholders for what the builder fills in TC2, and keywords are empty until `Descriptor.Keywords` exists (TC1); queries that depend on keywords join then.
- `plural` is read as an alias of the kind (plan section 6 lists it), although the plan's `ResourceFacet` does not carry one.

`relevance_test.go` checks that the file parses strictly, that every id a query names exists in the catalog, that each query states its expected result, and that there are at least 40.
