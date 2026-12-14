# Checks baseline (phase C0)

This page gives every later checks phase (C1 to C10) one set of facts to start from: what the budgets in the checks plan look like against today's code, every place a plugin computes status, warnings or security checks today, and which action phases have shipped. The decided and proposed answers to the plan's open questions are in [DECISIONS.md](DECISIONS.md).

Nothing in `backend/pkg/checks`, `backend/pkg/problems`, `backend/pkg/access`, `backend/pkg/graphquery` or the SDK `pkg/check` exists yet. So most budget rows have no like-for-like number today. Each row below says which of three things it is:

- **Measured**: a number from today's code on the nearest thing that exists (named in the row), with what that stand-in leaves out.
- **Confirmed target**: nothing exists to measure; the plan's target stays, with the reason.
- **Waiting on G0**: the row reads the graph through the hub, and `docs/graph/budgets.md` (graph phase G0) does not exist yet. These rows are filled in once it merges.

## How the numbers were taken

| Item | Value |
| --- | --- |
| Label for every number below | local approximation, 2-CPU container on Apple arm64, to be re-recorded on the CI runner class |
| Host code | omniview `main` at `cc4ef4617` (pins plugin-sdk `v0.43.0`) |
| Kubernetes plugin (read only) | `feature/ui-next` at `a243160` |
| Host machine | Apple M5 Max, 18 cores, 128 GiB; Docker VM with 18 CPUs and 31.3 GiB |
| Container | `docker run --cpus 2`, `GOMAXPROCS=2`, image `ci2-linux-arm64` (Go 1.27.4 and Node 26.13.0, linux/arm64), module cache mounted read only, `GOWORK=off GOTOOLCHAIN=local GOPROXY=off GOFLAGS=-mod=readonly` |
| Serialisation | every run was wrapped in `flock` on the shared bench lock, one measurement at a time |
| Reference machine | The checks plan names a recent 8-core laptop. The G0 brief names one fixed CI runner class, but `docs/graph/budgets.md` does not exist yet, so the class has no name in the repository. These numbers are taken in a 2-CPU container, as the step 0 rules prescribe, and are to be re-recorded on the CI runner class (the CI image is `ghcr.io/omniviewdev/omniview-ci`, linux/amd64, Go 1.27.3, so a Go minor and the CPU architecture both differ from this run) |

The stand-ins were throwaway test files in `backend/pkg/plugin/resource/query` and `backend/pkg/plugin/resource/graph`, plus a short Node script over `ui-next/shell/panel/problems/model.ts`. They were deleted after the runs, because C0 changes no code. C2 adds the real benchmarks named in the plan (`BenchmarkCompilePack`, `BenchmarkIncremental`, `BenchmarkRelated`, `BenchmarkFullPass`) in `backend/pkg/checks`, and then these rows are re-measured on them.

The CEL stand-in is `query.CompileFinite` and `FiniteWindow.Add` (the one compiled, schema-typed CEL path that exists today). Its fixture was a `vm` type with `name`, `signed`, `enabled` and `score` fields and 200 distinct predicates in four shapes (comparison, `startsWith`, nullable number with `has()`, modulo with `contains`). Records were prebuilt and held in memory, so admission and I/O are not counted. The window also keeps a top-20 heap, which a check would not.

## Budget rows (checks plan, "Performance budgets")

| Budget | Plan target | Today | Status | What the number is, and why the target stands |
| --- | --- | --- | --- | --- |
| Pack compile | 1,000 checks under 200 ms | 49.9 to 54.5 ms for 1,000 distinct CEL predicates (6 runs, median 53.4 ms) | Measured (CEL leg only) | `CompileFinite` for 1,000 predicates on the `vm` schema, specs decoded beforehand. It leaves out pack file parsing, binding validation and fixture loading. The CEL leg uses about a quarter of the budget, so 200 ms stays: the rest is for parse and validate. |
| Incremental evaluation | p95 under 1 ms per changed object (self and facts bindings) | One changed object, fresh window per check: 1 check p95 1.6 to 2.1 µs; 10 checks p95 18.3 to 27.0 µs; 50 checks p95 109 to 143 µs (two runs, 20,000 changed objects each) | Measured (self binding only) | Predicate cost only. It leaves out the fact lookup, dedup and the findings store write, which C2 and C3 add. Even 50 checks on one object use about 14% of the budget, so the target stays. |
| Related binding | p95 under 5 ms per subject at 3 hops, 250 nodes | Live graph `GetSubgraph(subject, 3, 3)` over 10,000 Pods, 1,000 Deployments, 50 Nodes: a Pod subject (6 nodes on average) p50 7.0 µs, p95 16.1 µs, p99 42.8 µs; a Node subject that hits the 250-node cap (2,000 samples) p50 291 µs, p95 546 µs, p99 748 µs, max 5.5 ms | Measured (live graph only); hub read waiting on G0 | This is the in-memory relationship graph, with no `Reach` filter, no cross-plugin links and no history. The related binding reads through `graphquery`, which does not exist until G1. The graph-hub row is added from `docs/graph/budgets.md` once G0 merges. The target stays: the live graph alone is about 9 times under it at the cap. |
| Full pass | 50,000 objects under 2 s and 100,000 under 5 s, with 200 checks | See "Full pass" below: 200 checks on every object take 10.8 to 11.5 s at 50,000 objects on one worker and 7.3 to 7.4 s on two workers; 20 checks per object take 1.05 s at 50,000 objects and 2.11 s at 100,000 objects on one worker | Measured; the target as written is not met for the 200-checks-on-every-object reading | The target is confirmed only with its wording made exact (decision D-Q23 in DECISIONS.md, proposed). |
| Engine memory | under 64 MiB extra at 100,000 objects and 5,000 open findings | Not measurable: there is no engine and no findings store | Confirmed target | `TestMemoryCeiling` needs the engine. The closest number that exists is the window's JS model of 20,000 problem conditions: 9.4 MiB of JS heap after GC (Node 26.13.0). That is a different heap and record, so it is context and not a baseline. |
| CPU while idle | no evaluation and no wakeups when nothing changes | Not measurable: no engine. Baseline is zero passes by construction | Confirmed target | `TestIdleQuiet` counts passes over 60 s, which is a count and not a timing. It can only be written with the engine (C2). |
| Plugin calls | 0 per evaluation without detectors; 1 per 256 subjects with detectors | 0 plugin health calls today. ui-next never calls `GetHealth` (search of `ui-next/` and `packages/` finds only the runtime client definition at `packages/omniviewdev-runtime/src/resource/v2/client.ts:158`). No detector exists. | Confirmed target | Counted by search, not by benchmark. The RPC counter in the engine test harness (C2) holds the target. |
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

One CEL predicate evaluation cost about 1.05 µs here (10.8 s over 10 million evaluations). Two workers gave about 1.5 times the throughput of one, not 2 times. The budget holds when each object meets about 20 checks, which is how a pack works (a check targets one resource type). It does not hold if all 200 checks ran on all 50,000 objects: 7.3 s on two workers against 2 s. This is the reading the plan leaves open, so it is raised as D-Q23.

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
| K4 | `ui/src/kinds/status.ts` (55 lines), `ui/src/kinds/workload.ts` (99 lines) and the per-kind `row.ts` files (for example `pods/row.ts` 94, `nodes/row.ts` 103, `jobs/row.ts` 78, `horizontalpodautoscalers/row.ts` 103) | The state word of a row and its role (healthy, running, progress, attention, error, stopped, info); the word table is `WORDS` in `status.ts` | K3 builds on it (`byRole`); the tables draw it | **Not in the plan's cleanup table.** A fourth copy of status logic, kept as cell presentation. See the open question in DECISIONS.md (D-Q24) |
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
| P9, host catalog | **Not shipped** | `@host/` ids are still in code: `backend/pkg/actions/delete.go:20-25` (`hostActionPrefix`, `DeleteActionID`, `reservedHostActionID`), `mcp.go:21`, `registry.go:284` and `:820`, `ui-next/plugins/host/actions/types.ts:3`, `project/rowMenu.ts:9`, `project/bulk.ts:20`, and `history.go:133` still hashes `@host/delete` |
| P10, no-shims clean-up | Not shipped | Not checked in detail; P10 does not gate any checks phase |
| P11, fix runs | **Not shipped** | `backend/pkg/invocation/invocation.go:14-19` has only the `host`, `trusted-ui` and `external-agent` origins; the broker still takes `Presenter` (`backend/pkg/actions/confirm.go:57`); there is no `RunRequest.Origin`, no `access.Approver` and no `backend/pkg/access`; plugin-sdk `v0.43.0` `pkg/action.Descriptor` has no `Preview` field; the actions package has no Preview lane or pre-image |

### The six checks-driven changes belong to action P11

Checks plan, "Changes this plan needs in the action model", against the action plan's P11 text. All six are named in P11's scope and none is in code:

| Change (checks plan table) | In P11's text | In code today |
| --- | --- | --- |
| Run origin: `RunRequest.Origin{Kind, CheckID, CheckVersion, FindingID, FixID, EvidenceHash}` | "Run origin" | No |
| Automation runs: `invocation.ForAutomation(grant)`, never destructive | "Automation caller" (kind declared in graph G1, constructor in P11) | No |
| Preview: `Descriptor.Preview` and a `Preview` lane returning `action.Preview{Changes, Warnings}` | "Preview (dry run)" | No (not in SDK v0.43.0) |
| Pre-image kept for write and destructive runs with a preview | "Pre-image" | No |
| Approver: `access.Approver`, from the merged `Presenter` | "Approver" | No |
| Confirm context block above the consent window | "Confirm context" | No |

Confirmed: the six changes are P11's scope, and P11 is the only action phase checks C5, C6 (Helm dry run) and C9 wait on. The checks plan's open question 13 (one SDK minor carries all six) is answered in the plan. P9 is a dependency of C4 (host actions and the `omniview/` ids) and is not shipped either, so both P9 and P11 are still ahead of the checks phases that need them. The dependencies of P11 in other plans (graph G1 for the six principal kinds, graph G2 for `backend/pkg/access`) also do not exist yet.

## Notes found while measuring (not changed)

- The existing CEL window stops a scan at 16,384 rows and at 100,000 cumulative cost units, so the checks engine needs its own per-pass accounting rather than reusing `FiniteWindow`.
- Two workers gave 1.5 times the throughput of one, not 2 times. Allocation in the CEL path is the likely limit [INFERENCE]; C2's benchmark should report allocations per evaluation.
