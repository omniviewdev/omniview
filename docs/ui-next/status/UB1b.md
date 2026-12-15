# Status: UB1b (the Overviews of PersistentVolume, StorageClass, Namespace, PriorityClass and RuntimeClass: live data from the backend and the host's history)

- Agent: StorageNamespaceOverview
- Goal: fill these detail Overviews with useful LIVE data under the rules of UB1: no derivation in the UI over lists of other objects; a fact about other objects is the plugin's Go side or the host history's to state; the gaps are recorded below.
- Worktrees: host (this file) `~/Repos/omniviewdev/worktrees/host-storage-ns` (docs only); plugin `~/Repos/omniviewdev/worktrees/k8s-storage-ns` (branch `ui-next/storage-ns-overview`, base `origin/feature/ui-next`, rebased over NO1 (#404) and RBAC1 (#405)).
- Plugin PR: https://github.com/omniviewdev/omniview-plugin-kubernetes/pull/406, merged as `1e4ef8491fc9a4f6f379e93b80e34de23c5cd609` (no host code changed, so no re-vendor; the pin bump is the lead's). No SDK or runtime change.

## What was built

| Kind | What the Overview says | Where it comes from | How it updates |
|---|---|---|---|
| PersistentVolume | Used by: the Pods and workloads that mount the claim the volume is bound to (grouped under what makes them); Reason and Message of a Failed or Released volume. Capacity, access modes, reclaim policy, claim, class were already rows | the history's reverse neighbourhood of the CLAIM named by `spec.claimRef` (a volume that is not Bound has no claim to read: no card) | the host tells the page the history changed; one read in flight and one owed (`follow`); measured below |
| StorageClass | Used by: the claims and volumes that use it, one step up, named with their namespace; Default class Yes or No; Parameters card, mount options | history, `up: 1`; the page's own fields | as above |
| Namespace | Contents (counts by kind, 3 columns), Needs attention (failing and degraded workloads, linked), one table per ResourceQuota (a meter of used over allowed with the figures in words), Limit ranges table | Go action `kubernetes.namespace-summary.v1` (`pkg/plugin/resource/editor_namespace_summary.go`): metadata-only counts, workload verdicts, quotas, limit ranges, each part read as the user | on the page's open; on the Namespace record's `sourceRevision`; on every history change, with at most one read per 2 s gap (`SUMMARY_GAP_MS`); never a timer. A window with no history re-reads on the record's change or Retry |
| PriorityClass, RuntimeClass | New list and detail pages (the mock's printers, kubectl-captured goldens, short name `pc`); Used by: the Pods and workloads that name the class, in every namespace | Go: Pod specs of Pods, Deployments, StatefulSets, DaemonSets, Jobs and CronJobs declare `uses` edges to the classes (`takes its priority from`, `runs with`); the host records the target types because a recorded relationship points at them | history, three steps up |

Shared pieces (kept small): `KindDetail.usedBy` may be `{ up, follows, users, of }` (`related/plan.ts`); a depth-only truncation is not a cut; typed Overview sections gain `OverviewTable`, list `count`/`action`, card `labelWidth`/3 columns, and the `status` value (`kinds/detail/overview.ts`, `view.tsx`, `cells.tsx`).

Measured on the real host (browser server mode, kind v1.34, history provider linked, namespace `sn-demo`; `/tmp/storage-ns-run/live*.mjs`, not committed): scaling `deploy/api` to 4 showed `Pods 7` after 1,973 ms; fixing the broken Deployment removed it from Needs attention after 1,980 ms; scaling to 0 showed `pods 2 of 12` in the quota after 1,964 ms (the 2 s gap is the floor of the Namespace read). Used by: deleting the Pod that mounts the claim of a volume showed `Not used by any Pod in sn-demo` after 105 ms, creating it again 205 ms; a claim created and deleted in a class changed the count 3, 4, 3 after 106 ms and 207 ms; a bare Pod naming a PriorityClass appeared after 103 ms and went after 204 ms.

Screenshots (1440x900, Chromium, real host): `UB1b-assets/before/` (`ns`, `pv`, `sc`, and `sidebar-before.png`: Config without PriorityClasses and RuntimeClasses) and `after/` (`ns`, `pv`, `sc`, `pc`, `rc`).

## Backend catalog

| ID | Class | Where | What, with the evidence | Interim |
|---|---|---|---|---|
| UB1b-1 | SDK gap (repeats UB1-8) | plugin SDK | A Namespace's summary is a model of many other objects that changes when they do; the SDK has the unary action only (`pkg/plugin/resource/native_provider.go` Action path), so the page re-asks `kubernetes.namespace-summary.v1` on every connection-wide history change (`HistoryChangeV1` carries no type or namespace) with a 2 s gap | action re-asked through `follow`; proposed: a subscribable action whose stream is the summary and whose invalidations are scoped to the namespace and kinds it read |
| UB1b-2 | TANGENTIAL / WIRE | host history | no read counts objects by type in a scope, nor carries a workload's status (UB1-3), so counts and failing workloads cannot come from the history | the Go action reads metadata for counts and full objects (one page of 500) for workloads; bounded and honest about `atLeast`, `truncated`, `forbidden` |
| UB1b-3 | TANGENTIAL | plugin Go + history | a volume is used through its claim: the graph holds Pod to claim and claim to volume as separate edges, so the volume's card reads the claim's neighbourhood (named by `spec.claimRef`, which the page reads from its own record). A Released volume's claim is gone and has no card | claim-rooted read; a single `references` read with a `via` hop would remove the page's knowledge of the claim |
| UB1b-4 | TANGENTIAL | host history | `truncation.causes` includes `depth` when the read stops at the depth it was asked for; the card treated any truncation as "More use this" | a read cut only by `depth` is not a cut (`related/usedBy.ts`) |
| UB1b-5 | TANGENTIAL | plugin Go | the failing rule is the page's own and simple: a Deployment is failing when Progressing is False, ReplicaFailure is True or none is available, degraded when fewer than desired are; a rollout stuck behind available old Pods is not flagged until its deadline; a Pod owned by a CRD controller is judged as a standalone Pod; Jobs flag only `Failed` | stated in the action's header comment |
| UB1b-6 | PLUGIN UI (resolved here) | plugin UI | PriorityClass and RuntimeClass had no list or page in the new UI, so no card could be drawn although the history can answer once the Pod edges exist | built, with captures `hack/kinds-capture/class-kinds.yaml` |

## Checks run

Plugin: `go test -short ./pkg/plugin/resource/...` green (new: `editor_namespace_summary_test.go`: counts, pagination, not-served, forbidden/unavailable parts, workload verdicts, quota ratios, limit ranges, incarnation, cancel; updated relationship counts); `go vet` and `gofmt` clean on the files. UI: `tsc --noEmit`, `eslint src` 0 errors (19 warnings as before), `vitest run` 284 files, 8,156 tests green (new: plan, section words, hook for a claim and for storage, decode of the answer, sections, the hook's read/re-read/gap/failure/cancel, the generic view's new sections, the two kinds' goldens and details, the shared registry and sidebar counts).

## Not verified

The native window; Windows and Linux; a host built without the history provider; a real RBAC denial (the `forbidden` parts are unit tested only); a namespace with more than 500 objects of a kind or 250 users; golangci-lint (the local binary rejects the repo config; CI runs it); the host's cluster check against this plugin (the pin is the lead's).

## Cluster

Seeded in the kind cluster `kind-kind`: namespace `sn-demo`, StorageClasses `sn-demo-fast` and `sn-demo-manual`, PersistentVolume `sn-demo-static`, PriorityClass `sn-demo-high`, RuntimeClass `sn-demo-runc`, and for the fixtures `class-kinds.yaml`; all deleted at the end. Throwaway hosts stopped by their recorded pids.
