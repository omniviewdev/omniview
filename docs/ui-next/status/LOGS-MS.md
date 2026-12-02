# LOGS-MS: logs for a set of sources (workload logs)

- **Goal:** logs for a controller-owned set of pods in the new UI (Deployment, StatefulSet, DaemonSet, ReplicaSet, Job), with source and container selection, limits, churn handling, Since, Previous, Wrap and Export, on a plugin-agnostic contract that also fits a later plugin with several source kinds (example: instances of an Auto Scaling group, each with several log files), several unrelated origins in one view, and search across live tails.
- **Worktree:** `~/Repos/omniviewdev/worktrees/logs-multi-source` (host), branch `wip/logs-multi-source`, from `origin/main` c660ab475.
- **State:** design v2, reviewed twice (contract, viewer), owner decisions recorded. No code yet.

## 1. Owner decisions (2026-12-01)

| # | Decision |
|---|---|
| D1 | Fix the SDK log contract now; breaking is the point. |
| D1a | The new contract is proto package `omniview.sdk.logs.v2`. The host serves v1 (old shell, stable Kubernetes plugin, Containers plugin, untouched) and v2 (new UI, plugins on `feature/ui-next`) until the flip. v1 is deleted at the flip. |
| D2 | Over the limit: start at once with the best N sources; show "N of M sources". |
| D3 | Limit 20 streamed sources per session by default; the user can raise it to 100. |
| D4 | Workload default: regular containers. Init and ephemeral containers are in the picker, off. |
| D5 | Selection is rules plus manual pins. New matching sources join while under the limit. A hand-picked selection stays fixed. |
| D5a | Matching sources over the limit are `waiting`: they start by themselves when a slot frees. Text: "320 more match (limit 20)". |
| D6 | Live lines are ordered by timestamp inside a 150 ms hold; late lines append. |
| D6a | First screen: hold up to 3 s ("Loading the latest lines of 12 of 20 sources…"), then show in time order. A source that joins later appends its recent lines as one marked block. |
| D7 | Chips while they fit one row; otherwise one "N of M sources" control that opens a picker (search, facets, virtual rows, pages on scroll, select all matching). Mock erratum. |
| D7a | Picker changes apply on Apply or close. Chips apply at once (300 ms debounce). |
| D8 | Turning a source off stops its stream and hides its lines. On again: resume from where it stopped, at most 1,000 lines, with a marker row. |
| D9 | Colour by the first dimension that varies (pod in a workload, container in a Pod). Error, warning and success hues last. State never by colour alone. |
| D10 | Follow a container across restarts with a marker row (exit code, reason), for workloads and for the single Pod. The single Pod gets a watch on its Pod: one more request at open; K8G-41 in `optimisations.md` is reworded. |
| D11 | Wrap: heights computed from character count for monospace text (measure only rows with wide characters or tabs); a line shows at most 50 visual rows, then "show more". MNR-L1 is reworded. |
| D12 | Also in scope: Since, Previous, Export. |

Decided by the lead, open to correction:

- Several origins: the wire carries `origins[]` and every source reference is `{origin, id}`. The v2 manager refuses more than one origin (`INVALID_REQUEST`) until that feature is built. Adding it later needs an SDK update in plugins, no wire change.
- Membership: a pod belongs while its controller owner leads to the workload. Pods that only match the selector (orphans, another controller's pods) are excluded.
- Completed and evicted pods: listed; in the default selection only for a Job.
- "Select all matching" adds a rule to the selection; it does not replace it.
- Hand-picking more sources than the limit: the extra ones wait; the footer says so and offers "Raise limit to N".
- Cap per node or per connection: not now. `waiting` carries a reason so the cap can be added without a wire change.
- Hidden sessions keep streaming, as today (policy stays with P1c, B-31).
- Not in this effort: CronJob, Jump to time, line numbers and display options, per-container menu entries on list rows, filter-lines mode, copy-viewport chords, a cross-plugin combined view, search across tails.
- Small additions that come free with the model: "Show only this source" / "Show all" on a chip or row; retry a failed source; open the source's resource page from its chip.

## 2. Callers

| Caller | Contract | In this effort |
|---|---|---|
| Old `ui/` viewer, runtime `logs.ts` / `hooks/logs`, stable Kubernetes plugin (`main`, SDK v0.16.0), Containers plugin | v1 | untouched |
| MCP relay `internal/mcprelay/resource_tools.go`, headless read | v1 for v1 plugins; v2 path added, output shape unchanged (string source ids) | S2 |
| New UI runtime `logStream.ts`, `logSessionEvents.ts`, kit, `ui-next`, Kubernetes plugin `feature/ui-next` (UI and backend), `scripts/ui-next-pods/logs.mjs`, fixture plugin | v2 | all |

A plugin registers one of the two. The host asks for v2 first; a plugin without it is served through v1 for old-shell callers and reports "logs unsupported" to the new UI. v1 messages are never decoded as v2.

## 3. Contract v2 (plugin-agnostic)

### 3.1 Registration

```go
type PluginOpts struct {
    Resources map[string]LogResource // key: resource kind
    Kinds     map[string]SourceKind  // key: source kind
}
type LogResource struct {
    Resolve      SourceResolver     // list (+ watch) the sources of one origin
    Dimensions   []SourceDimension  // label keys the UI may group and filter by, in order
    LimitCeiling int32              // 0: SDK ceiling (100)
    Options      []LogOption        // which of since, previous, tail the kind supports, with the label the UI shows
}
type SourceKind struct {
    Open        func(ctx, OpenRequest) (io.ReadCloser, error)
    ReplayCount func(ctx, OpenRequest) (int64, error) // optional; ErrReplayUnknown allowed
}
```

`GetSupportedResources` returns every resource kind with its dimensions, ceiling and options. `Handlers`, `SourceBuilder`, `TargetBuilder`, `AnyHandler`, `Target`, `filter_labels`, `enabled_sources`, `IncludeSourceEvents`, the per-line `session_id`, Pause/Resume/`SendCommand` and the accepted-markers param do not exist in v2. A single Pod is a resource whose resolver returns its containers.

### 3.2 Source

```go
type LogSource struct {
    ID       string            // unique inside its origin; opaque
    Kind     string            // selects SourceKind
    Label    string            // full display name (tooltip, copy, export)
    Labels   map[string]string // dimension values
    Rank     []int64           // lexicographic, computed from this source alone; lower streams first
    Default  bool              // false: outside the default rule
    Instance string            // opaque; "" = not openable yet; a new value = a new stream of the same source
}
type SourceEvent struct { Type Added|Updated|Removed; Source LogSource } // Added for a known ID is an update
```

States, owned by the session scheduler: `available` · `waiting` (with reason: `limit`, later others) · `pending` (not openable yet) · `connecting` · `streaming` · `reconnecting` · `ended` · `failed` (code, message) · `removed`.

### 3.3 Session

```go
type CreateSessionOptions struct {
    SessionID string
    Origins   []SourceOrigin   // v2.0 manager: exactly one
    Selection SourceSelection
    Limit     int32            // 0: default; above the ceiling: clamped
    Options   LogSessionOptions // Follow, TailBudget, SinceTime, Previous: fixed for the session
}
type SourceRef struct { Origin uint32; ID string }
type SourceSelection struct { Rules []SourceRule /*OR*/; Include, Exclude []SourceRef }
type SourceRule struct { DefaultsOnly bool; Text string; Where []DimensionFilter }
type DimensionFilter struct { Key string; Values []string; Not bool }
```

- Filters: OR inside a key, AND across keys. A source without the key fails a positive filter and passes a `Not` filter. `Text`: case-insensitive substring over label, id and dimension values; the same matcher as `ListSources`.
- Default selection: `Rules: [{DefaultsOnly: true}]`. A selection with no rule is fixed.
- `TailBudget`: per source `max(50, budget / min(limit, selected))` at its first open. `SinceSeconds` from the UI becomes one absolute `SinceTime` at create.
- Changing Since or Previous: the runtime closes the session and opens a new one with the same origins, selection and limit in the same panel session; the view clears and says so; level filter and hidden sources carry over.

### 3.4 Scheduler (one goroutine per session)

It owns catalog, selection, states, resume points and slots. Resolver events, `UpdateSelection`, reader results and timers are messages to it. It is the only writer of the session's events and line batches. `UpdateSelection(sessionID, selection, limit)` returns the applied revision and never waits on output.

1. A streaming source that stays selected keeps streaming; rank changes never stop a stream.
2. New pins take free slots, then preempt the lowest-ordered unpinned streaming source.
3. Free slots go to waiting sources in order: pin, rank, id.
4. Limit lowered: stop unpinned sources lowest first, then pins, until streaming ≤ limit. They become `waiting` and keep their resume point.
5. A removed waiting source leaves the queue. A slot is free when its reader has returned.
6. `Instance == ""` or `ErrSourceNotReady`: `pending`, no slot. A new `Instance` on an `ended` or `pending` selected source opens it; on a streaming source the current reader finishes first, then the new instance opens from its start, after a system line carrying the plugin's reason text.
7. Failures by class. Permanent (`NOT_FOUND`, `FORBIDDEN`, `PERMISSION_DENIED`, `UNAUTHORIZED`, `INVALID_REQUEST`, `INVALID_INPUT`, `UNSUPPORTED`): `failed` at once, slot released, no retry. Transient (the rest, and transport errors): `reconnecting`, slot kept, backoff 1 s to 30 s with jitter, no attempt cap while selected. Breaker: after 3 permanent failures in a row of one class, or while every open source is reconnecting, no waiting source is promoted; the summary carries the class.
8. Start rate: at most 10 openings per second per session, the first 10 at once.
9. Resume (reconnect, reselect, promotion after a stop): `Resume{After: lastTimestamp, SkipAt: k}`; the manager drops lines before `After` and the first k at `After`; bounded to 1,000 lines / 1 MiB; if the bound cuts it or the source has no timestamps, the source opens with its tail and the viewer gets a gap marker. A resumed opening skips the replay count.
10. `SESSION_READY`: every source given a slot at start has opened, ended, failed or turned `pending`. A failed source never changes the session status. Session end and plugin stop always reach the UI with a cause (closes B-22); `CloseSession` clears the host index even when the plugin errors.
11. Bounds: 1,000 removed entries kept in the catalog (pinned ones always); `Include` + `Exclude` ≤ 5,000.

### 3.5 Catalog calls

```
ListSources(session, {text, where, states}, cursor, limit ≤ 200) -> {sources, next, revision, total?, matching?, facets?: [{key, values ≤ 20, more}]}
ListFacetValues(session, key, text, cursor) -> {values, next}
```

Rows sort by label; keyset cursor on (label, id). Counts are optional (a later provider-paged catalog may not know them). The session snapshot carries the summary `{total, selected, streaming, waiting, pending, failed, failureClass, limit, ceiling, revision}` and, while the catalog holds ≤ 50 sources, the whole list; else only selected sources (limit + 100). Catalog changes reach the UI as one coalesced summary event, at most one per 250 ms. Per-source events only for selected sources.

### 3.6 Wire

- `LogLineBatch`: at most 100 lines, 20 ms or 1 MiB of content; an oversized line travels alone. A line carries `n uint32`: one n per (source, instance), never reused in a session. The batch carries `sources [{n, origin, id, label, labels, replay}]` for each n it uses first. Events carry `SourceRef`. Timestamps numeric (epoch microseconds).
- Host: puts a batch's table ahead of its lines; flushes the session's pending lines before it emits any event of that session (closes P1b1-04); bounds pending frontend batches per session and counts drops.
- Frontend payload `{sources, lines}`; runtime and early capture keep the table outside line eviction.
- Lifecycle markers (joined, resumed, restarted, removed, failed) travel as `origin: 'system'` lines so they sit in order with the lines.

## 4. Frontend

### 4.1 Runtime and contract (all additions optional members)

- Runtime: `openLogStream({origins, selection, limit, tailBudget, since, previous})`; `LogSourceInfo.label`, `.state` with `waiting` and `pending`, `.code`; `snapshot.summary`; `sources: {list, facetValues, select}`; one case per event.
- Kit feed types: `LogFeedSource.state?/message?/labels?/replay?`, `LogFeedLine.replay?/origin?`.
- Contract v1: `LogFeedSnapshotV1.summary?`, `LogFeedV1.sources?`, `LogTargetV1.open(options?: {since?, previous?, selection?, limit?})`.

### 4.2 Ordering stage (kit model, between `read` and `LineBuffer`; active once a second source is known)

- Key: timestamp in ms. A line with no timestamp, or older than the previous key of its source, takes that previous key. A source's own lines are never reordered. Ties: source of the last released line, then `seq`.
- Per-source FIFO; a line is due 150 ms after the frame that read it; each frame a k-way merge releases every held line whose key is at most the largest key among due lines. No key is ever compared with the local clock. A source running more than 150 ms ahead of the session median does not set that largest key.
- Catch-up (feed still holds more): due at once. Cap 8,000 held lines. Merge work counts against `FEED_BUDGET_MS`. One timer when lines are held and no frame is coming.
- Opening (D6a): hold all lines until every source started at open has caught up, ended or failed, or 3 s, cap 10,000 lines; then release in key order. A later source appends its replay as one block after a marker row.
- Pause releases everything first, nothing while paused. Clear discards the stage. End, failure and a batch with drops release everything first. Entries (ordinals) are made at release.

### 4.3 Source filter

`LogView` takes `hiddenSources?` and `onSourcesChange`. Entries carry an interned source index; a change rebuilds the `LineView` index in one pass, once per frame, keeps the first visible line and restarts search. Empty state "No lines from the shown sources" with "Choose sources". Copy, Find, Export and `unseen` use the filtered rows. Per-source counters (retained, evicted, dropped) in an `Int32Array`: used by the picker and the strip, and the hook for a later fairness policy.

### 4.4 Sources control, picker, colour, card

- `LogView` takes a `sources` slot in its filter row: a box `flex: 1 1 0; min-width: 0; overflow: hidden`, one ResizeObserver, chip widths from a cached canvas measure, 24 px hysteresis. Chips are one roving group. Since and Previous sit in the same row.
- Chip and row states: connecting / reconnecting (glyph), waiting (dimmed, "limit 20 reached"), pending, ended, failed (glyph and cause), removed (listed while the view holds its lines).
- Picker (new kit part): search (150 ms debounce, sequence numbers), one facet per dimension with counts, state filter, listbox with `aria-activedescendant`, arithmetic windowing, next page on scroll end, at most 2,000 rows loaded then "refine the search". Footer: "312 selected · 20 stream (limit 20)", "Select all N matching" (disabled while a state filter is set; then "Select the N shown", max 1,000), Clear, limit field (commit on Enter or blur), Apply.
- Label in the column: the values of the dimensions that vary; full `Label` in tooltip, copy, export. Hue: per value of the first varying dimension, least-used hue first, kept for the life of the view.
- With 0 streaming sources the empty text names the cause ("No source is streaming · 20 failed: Forbidden").
- Card: the host appends Sources ("20 of 340 streaming · 2 failed") after the plugin's facts.
- Composition later: a kit combinator `mergeLogFeeds([{key, label, feed}]) → LogFeed` (composite ids, round-robin read); `LogView` and the model keep one feed. Not built now; nothing here blocks it.

### 4.5 Since, Previous, Export, Wrap

- Since and Previous: shown only when the resource declares the option, with the plugin's label. Restart per 3.3. A source with no previous instance is `ended` with "No previous instance", not failed.
- Export: the rows Copy would copy; text and JSON `{time, level, source, label, labels, text}`; hold flushed first; written in chunks through the host save dialog.
- Wrap: D11. Fenwick prefix index over row heights, rebuilt on width change; the ten fixed-height sites in `logViewModel.ts` move to it.

## 5. Kubernetes plugin (`feature/ui-next`)

- Resources: pods, deployments, statefulsets, daemonsets, replicasets, jobs. One source kind `container`. Dimensions pod, container, node. Options since, previous ("Previous container"), tail.
- `ID = <namespace>/<pod>/<container>`; `Instance = containerStatus.containerID`; `Default`: regular containers (Pod resource: all containers, as today).
- `Rank = [phaseClass, -readySince, -maxRestarts, creationTime]`; phaseClass 0 running and ready, 1 running, 2 pending, 3 succeeded, failed or deleting.
- Updated events when node, phase, readiness, restarts or container id change. Restart reason text from `lastState.terminated`.
- Membership checked on every add, modify and re-list by controller owner UID; a Deployment watches its ReplicaSets by selector.
- UI: Logs command enabled on the five workload kinds (ReplicaSet where it has a page; else reported). Pod target moves to the new request shape. Card drops the Container fact.

## 6. Slices

Every slice: failing test first; implemented by a Sonnet agent; reviewed by an Opus agent before the next starts; rule 36 review for S1, S2 and S5-backend. Unit tests use the smallest input that crosses the boundary (limit 2 with 3 sources) and a fake clock; 100 and 300 sources only in benchmarks and nightly probes. Each probe section lands with its unit and manifest entry in the slice that adds the behaviour.

| Slice | Repo | Content | Proof |
|---|---|---|---|
| S1 | plugin-sdk | `logs.v2` proto, types, scheduler, catalog calls, batches; v1 untouched | unit tests per rule in 3.4; follow benchmark at 100 sources |
| S2 | host | v2 controller beside v1, service wrapper, bindings (`task bindings`), event ordering, drop bound, MCP and headless v2 path; runtime `logStream.ts` and `logSessionEvents.ts` on v2 in the same PR | Go tests (with and without `-short`), runtime tests, both tsc projects, lint on changed lines |
| S3 | kit | feed type additions, ordering stage, source filter and counters, hue rule | kit tests, `verify`, bench cells: 20 and 100 sources, jitter and skew, backlog, toggle |
| S4 | kit, ui-next | picker part, sources slot and chips, states, card, contract v1 additions, fixture plugin | tests; picker probe (300, 5,000, 100,000); chips probe; logs-probe sections `ordering`, `sources-filter`, `source-states`, `card` |
| S5 | Kubernetes plugin | backend on SDK v2 (resolvers, rank, instance, membership); UI: Pod target and five workload commands; re-vendored runtime | Go tests incl. rollout, adoption, restart; plugin UI type-check against the built runtime; real cluster: Deployment 30 × 2 containers over the limit, rollout while viewing, RBAC denying `pods/log` |
| S6 | ui-next, plugin UI | Since, Previous | tests, probe section `since-previous`, real surface |
| S7 | ui-next, host | Export | tests, real surface |
| S8 | kit | Wrap | bench B1 to B5 with long lines, resize, 1 MiB line; `optimisations.md` MNR-L1 reworded |

Order: S1 → S2 and S3 in parallel → S4 → S5 → S6 and S7 in parallel → S8. The seam scenario (30 sources, limit 20, 2 fail, 1 removed, raise limit, deselect) lands with S5.

## 7. Risks

1. The Kubernetes plugin's `feature/ui-next` tip is not confirmed against a worktree (`k8s-plugin-ui-next-sel1` is a detached HEAD). Confirm before S5.
2. SDK pinned by pseudo-version from the S1 branch; `GOWORK=off` always (`go.work` points at a stale sibling SDK).
3. Two log controllers in the host until the flip.
4. Wrap changes the fixed-height list every log budget was measured on; it is last so the rest ships without it.
5. One more request at Pod open (D10) changes a must-not-regress item.

## 8. Research and reviews

Reports of 2026-12-01 are in the lead's session artifacts (old IDE inventory, backend map at SDK v0.25.0, new-UI map, patterns in other tools, contract review, viewer review). Numbers used above: kubectl follows 5, stern 50, Freelens 20 pods, ArgoCD 10 pods, CloudWatch 10 groups; API server 100 HTTP/2 streams per connection, log follows exempt from priority and fairness; one inotify instance per followed stream on the kubelet.

## Log

- 2026-12-01: research (4 reports), design v1, two reviews, owner decisions D1 to D12, design v2 written. Next: owner approval of this file, then S1. Blocker: none.
- 2026-12-01: owner approved. S1 (SDK worktree `~/Repos/omniviewdev/worktrees/sdk-logs-v2`, branch `wip/logs-v2`, from plugin-sdk `origin/main` 63e21d8) and S3 (this worktree) started in parallel. Risk 1 closed: Kubernetes plugin `origin/feature/ui-next` is 7691afac, two commits ahead of `k8s-plugin-ui-next-sel1`, pins SDK v0.26.0, and #327 gives ReplicaSet a page. Load at start 6.2. Next: review S1 and S3, then S2.
- 2026-12-01: plugin-sdk released v0.27.0 (d0f014c, #106, resource scope values; no file under logs). S1 is based on 63e21d8, one commit behind; rebase `wip/logs-v2` onto `origin/main` at the S1 join. The logs v2 release is therefore after v0.27.0, and S2 and S5 pin a pseudo-version on top of it.
- 2026-12-01: S3 (kit) built in two agent runs, reviewed (3 must-fix, 5 should-fix; `s3-review-kit` in the lead's artifacts), all fixed; 48 commits on this branch, tip 21e8d38df. Lead ran at the tip (load 8.0): kit `verify` green, both root tsc projects green, `pnpm test ui-next/plugins/contract ui-next/shell/panel/logs` 478 passed, `lint:ui-policy` and `lint:css` clean. Not run: probes, root `pnpm test`, `pnpm lint`, full-length bench. Decisions added: a source ahead by its clock releases its own lines when due; the viewer owns the "joined" marker (the SDK writes resumed, restarted, removed, failed, gap); listed sources in state `available` do not switch on the column or the hold; hold stays 150 ms (0 late lines up to +-50 ms clock skew, 22 in 100 at +-100 ms; 250 ms would give 0). Feed additions beyond 4.1: `LogFeedSnapshot.dimensions?`, `LogFeedBatch.droppedBySource?`, `LogViewControls.sourceCounts`/`subscribeCounts`.
- 2026-12-01: S1 (SDK) built (33 commits), rebased on v0.27.0, reviewed twice (`s1-review-scheduler`: 4 must-fix, 9 should-fix; `s1-review-wire`: 5 must-fix, 5 should-fix). First fix run closed the scheduler findings and F2, F3, F8; second fix run (F1, F4 to F7, F9, F10, catalog-stopped flag, `logtest`, registration test) in progress. Moved to S2: the host tells the UI when a plugin stops (the SDK serve path cannot send it on the stream). Next: lead's final pass on the SDK, then S2.
- 2026-12-01: S1 done. All review findings fixed over three fix runs; `logtest` helper and registration test added; 93 commits on `wip/logs-v2`, tip 1c70adc, pushed to `origin` (no PR). Lead ran at the tip: build, vet, `go test -race` of `pkg/v2/...`, `pkg/types`, `pkg/config`, `pkg/resource/v2/plugin` green; `-count=10` of `pkg/v2/logs` green; v1 untouched. Lead's final pass on `proto/v2/logs/logs.proto`: accepted; one note for later (a line over 1 MiB is split with no continuation flag; additive under the evolution rule). SDK pseudo-version for S2 and S5: `v0.27.1-0.20261201230304-1c70adc3b3fd`; the host builds with it (bump from v0.26.0, uncommitted, S2a commits it). Not run on the SDK: golangci-lint, a real plugin-process round trip, the full-length benchmark.
- 2026-12-01: S2 split. S2a (host Go: v2 controller beside v1, capability, stream to `core/logs2/*` events, drop bound with per-source counts, plugin-stop signal, bindings, MCP and headless through v2) and S4a (kit: paged picker part, source chips part, `LogView` sources slot) started in parallel in this worktree on separate files. Next: S2b (runtime `logStream` on v2) after S2a defines the payload; then S4b (shell wiring).
- 2026-12-02: S2 built. Host Go (`backend/pkg/plugin/logsv2`, capability `log.v2`, bindings, audit policy, headless read and MCP relay through v2) and runtime (`openLogSession` in `packages/omniviewdev-runtime/src/logSession*.ts`, exported from `ui/v1`, bound in `ui-next/plugins/host/extensionRuntime.ts`). Lead ran: host build and vet clean; `go test -race` of `logsv2`, v1 `logs`, `mcprelay`, `auditgate` green. Decision: `openLogSession` is added beside v1 `openLogStream`, which stays until the Kubernetes plugin has moved (S5), so Pod logs on `main` never break between the two merges; then `openLogStream` and what only it uses are deleted. Reviews of both halves running.
- 2026-12-02: S4a built (kit `PagedPicker`, `SourceChips`, `LogView` sources slot), reviewed (1 P1, 16 smaller; `s4a-review-kit`), fixes running. Decisions: Apply, outside press, focus-out and trigger press apply the draft; Escape and Cancel discard; resize and scroll re-place the popup; the strip takes the catalog total and shows chips only when it lists the whole catalog; one source draws no strip; "Show only this" is in the chip's context menu.
- 2026-12-02: S5a started. Kubernetes plugin worktree `~/Repos/omniviewdev/worktrees/k8s-logs-v2`, branch `wip/logs-v2`, from `origin/feature/ui-next` 91d66ffc. Decision: on that branch the plugin registers `log.v2` only (no v1), CronJob resolver removed.
- 2026-12-02: S2 host Go done: review findings fixed (`s2a-review-host`: overtaken create, acknowledgement-based drop bound with `seq` and `AckLines`, sessions owned by their window and closed when it retires, headless read keeps the newest lines, deterministic close, v1 fallback when a v2 start fails, stream reopened with backoff). Lead ran: build, vet, `go test -race` of `logsv2`, v1 `logs`, `mcprelay`, `auditgate` green; v1 package unchanged. Runtime review (`s2b-review-runtime`: 2 must-fix, 5 should-fix) fixes running, together with the revised host contract. Not run: golangci-lint on changed lines, whole-repository Go tests.
- 2026-12-02: S4a done: all 17 findings fixed; lead ran kit `verify` (3,724 tests) and both root tsc projects green.
- 2026-12-02: plugin-sdk released v0.28.0 (settings per connection). `wip/logs-v2` rebased onto it (tip 311cc32, force-pushed, tests green). New pin for host and plugin: `v0.28.1-0.20261202022158-311cc32185c8`. Host go.mod bumped and committed; `task bindings` and the rebase of this branch onto `origin/main` are due before the PR. Plugin branch rebased onto `origin/feature/ui-next` 086c111c and bumped.
- 2026-12-02: S5a built and reviewed (`s5a-review-k8s`: 3 must-fix, 5 should-fix). Decisions: a follow that ends while its container will restart returns a transient error so the source keeps its slot across the restart (plugin side, no SDK change); rank puts the pod that has been ready longest first (kubectl), correcting section 5; ReplicaSets denied by RBAC fall back to the pod-template-hash name; terminating pods of a deleted ReplicaSet stay until they are gone; a single Pod costs a list and a watch at open (K8G-41 rewording covers both). Backend and UI halves of S5 merge as one PR.
- 2026-12-02: S2 runtime done (review findings fixed; `AckLines`, `stalled`, `endMessage`; lead ran runtime log tests 343 passed, contract and binding tests 331 passed, both tsc projects clean). SDK: the resumed line is now written only before a line a resumed opening delivers (tip 516cb41, pushed). Pin for host and plugin: `v0.28.1-0.20261202030837-516cb41d9ba0`, both bumped and committed.
- 2026-12-02: S5a done: plugin backend review findings fixed over two runs (restart keeps its slot at the limit, tombstones for deleted ReplicaSets, quiet watches, least-privilege RBAC with fallbacks, SDK failure sentences, kubectl rank, 400 mapping, recreated workload, `plugin.yaml` declares `log.v2`, `docs/status/LOGS-MS-k8s.md`). Lead ran after the bump: vet clean, `go test -race -count=5 ./pkg/plugin/logs/...` green (one expectation updated for the lazy resumed line).
- 2026-12-02: S4b items 1 to 4 built (contract additions, strip and picker wiring, card, session record); reviewed (`s4b-review-shell`: 2 must-fix, 9 should-fix, 7 surviving mutations); fixes running. Fixture feed (340 sources) and probe sections running in a second agent. Decisions: after the end of a session the strip is a view-only filter; "Show all" adds the default rule and keeps pins; Retry is one unit with rollback; counts are streaming of selected; the host calls `select` once after a reopen with options.
- 2026-12-02: S5b built in the plugin worktree: Pod and five workload kinds open through `openLogSession`; CronJob Logs stays unavailable with a reason; card facts; vendored from host commit 0795bac05 (on no remote: re-vendor from host `main` after the host PR merges). Agent ran in `ui/`: typecheck, lint, 4,576 tests of the changed directories, build green. Not verified: any real host window or cluster. Next: finish S4b, rebase this branch onto `origin/main`, `task bindings`, the full local check set, then the first real run (Deployment over the limit, rollout while viewing, RBAC denying `pods/log`).
- 2026-12-03: S4b done: review findings fixed over two runs (view-only strip after the end, Show all, Retry as one unit and in the picker, coherent local picker, contract documentation, bounded ever-seen set, tests for T1 to T7). Fixture targets (340 and 6 sources) and probe sections `sources-strip`, `sources-picker`, `source-states`, `sources-filter`, `ordering`, `card` with 7 controls, units `logs-sources` and `logs-controls-sources`. The existing `logs` probe unit went red on this branch: one real fault (the strip read layout inside a commit: two layouts in Chromium when the Source column appeared), fixed in the kit; two expectations moved for D9 (hue) and D6 (held line); the kit log probe's count selector skipped the new empty note span. Agent ran, both engines and viewports: units `logs`, `logs-sources`, `logs-controls-feed`, `logs-controls-toolbar`, `logs-controls-sources` (26 controls detected) and the kit log probe with `FONT_DELAY_MS=40`, all exit 0 (load 8 to 21).
- 2026-12-03: merged `origin/main` into this branch (conflicts: go.mod, go.sum, one comment block in `plugins/contract/v1.ts`). `task bindings`: no change. Lead ran at 8e24bf9de (load about 10): `task packages`; both root tsc projects and the kit's; kit `verify` (3,800 tests); root `pnpm test` (563 files, 13,279 passed); `pnpm lint` (no error); `go vet` of plugin, internal and root packages; `go test -short` of `./backend/pkg/plugin/...`, `mcprelay`, `auditgate` and the root package; `probe-shards check`; react-compiler test. Fixed on the way: `credential_store_test.go` (a `NewManager` call main added). Known red, with cause: two devserver tests (`TestPublishedManagedBuildRefusesAnSDKChangedDuringTheBuild`, `TestSyncPluginYamlWritesNoStateIsolationForPublishedIdentity`) fail because go.mod pins an unreleased SDK pseudo-version, and they pass at `origin/main`; they turn green when the SDK is released and pinned by tag. Not mine: runtime `resourceErrorTransport.test.ts` needs `C02_ERROR_CORPUS` when `CI` is set.
- 2026-12-03: merge order fixed by the pins: (1) plugin-sdk PR from `wip/logs-v2`, release; (2) host PR pinning the release; (3) Kubernetes plugin PR on `feature/ui-next`, re-vendored from host `main`; (4) host follow-up deleting v1 `openLogStream` once the plugin pin moves. First real run (kind cluster, server mode, 13 scenarios) started. Remaining slices: S6 Since and Previous, S7 Export, S8 Wrap. Not run yet: seam, the other kit and shell probes, the Pods cluster check, golangci-lint on changed lines, full-length benches, whole-repository Go tests without `-short`.
- 2026-12-03: first real run (browser server mode, kind cluster `ov-logs-ms` created and deleted by the run, isolated HOME; not the native app; not the dev-workspace route). 13 scenarios; evidence under `/tmp/ov-logs-ms-evidence/` (`INDEX.txt`). Passed: Pod logs; Deployment of 30 pods over the limit (first rows at 1.2 s in time order, "20 of 60 sources · 40 more match (limit 20)", API server gauge of log streams 20); picker search, facet, paging, select all matching, limit 40 (gauge 40), hand-picked init container; source off and on (one resumed marker, no duplicates or gaps); two rollouts (gauge 20 at every sample, old pods' last lines read); scale to 3 and back; crash loop followed across 5 restarts; Job; DaemonSet, ReplicaSet, CronJob disabled with its reason; RBAC without `pods/log` (every source "Access to the logs of the source was denied.", nothing hangs); stop then view-only filter; tab close (gauge 0); browser tab closed mid-stream (host closed both sessions, cause `window-retired`, 3.2 s); find, level filter, copy with sources. Faults found and fixed: kubelet "unable to retrieve container logs" shown as lines after a scale-down (plugin: sources of a deleting pod are not opened afresh; a gone log ends the source); Source column cut away the differing part (kit: shared prefix dropped at a separator, at least 4 characters kept); restart marker later than the lines under it and the new run 30 s late (SDK: a new instance cuts the reconnect backoff; restart, resumed and gap rows take the time of the line they precede; a new instance has no resume point until it delivered a line); strip said "(limit 20)" when failures held sources back (shell: "N failed: <sentence> · K held back"); a finished Job read "Following" (kit: "Every source has ended"); picker footer clipped (wraps; "Changes not applied." first). Known and left: at the limit, new pods of a rollout wait until terminating pods are gone (a streaming source is never preempted); sources of terminating pods read `pending` until the pods vanish; the pods-only user cannot reach a Deployment page (the list is denied), so that fallback ran only for the no-logs user.
- 2026-12-03: SDK tip 4b4b7f3 pushed; pin `v0.28.1-0.20261202073831-4b4b7f3df13f` in host (b2061b266) and plugin (c373785e); lead ran SDK `go test -race -count=5 ./pkg/v2/...`, plugin `-count=3 ./pkg/plugin/logs/...`, host `logsv2` and `mcprelay`: green. Agent ran after the host fixes: kit `verify` (3,853 tests), both tsc projects, shell and fixture tests, lint, and probes `logs-probe.mjs` (`PART=tool`), `logs-sources-probe.mjs`, kit `log-probe.mjs` with `FONT_DELAY_MS=40`, all exit 0 in both engines (load 5 to 8).
- 2026-12-03: S6 (Since, Previous: reopen in the same panel session) and S8 (kit wrap with computed heights, decision D11) started in parallel. S7 (Export, and the shell's Wrap tool) follows S6. A second real run follows S6 to S8.
- 2026-12-03: S6 (Since, Previous), S7 (Export, Wrap tool) and S8 (kit wrap, D11) built, each reviewed by Opus (`s8-review-wrap`: 4 must-fix; `s6s7-review-shell`: 3 must-fix) and fixed. Decisions: a reopen holds the old read until the new one has left `starting` (the two backend sessions overlap for that time); Since is recomputed at every reading; the "Read again" note lasts 8 s; "Show more" is reached with Enter on the active line and is not a Tab stop (departure from rule 19, in the README); a frame that mounts measured lines may commit twice (stated exception to B2, beside MNR-L1); content height is bounded at 16,000,000 px and the 50-row cap shrinks past it; Export writes the shown rows of the whole buffer (level filter and hidden sources applied, find and selection not), text or "JSON lines", in chunks of 1,000 rows or 1 M characters; in the native window it uses `SaveFileDialog` and one `WriteFileContent`, refused above 32 Mi characters; kit glyphs `wrap-text` and `download` added. Dev tools: `bench/log/wrap.sh` and flags `--wrap`, `--text mixed`, workloads `sweep`, `giant`.
- 2026-12-03: Backend catalog. BLOCKER (native export above the single-call bound): a streamed file write behind the save dialog (open, append, close). Location `app.go:123-151` (`WriteFileContent` is `os.WriteFile` of one string); Wails v3.1.0 `transport_http.go` refuses a call body over 64 MiB; the macOS web view handles no download. Interim: parts joined, one write, refusal above 32 Mi characters before the dialog.
- 2026-12-03: merged `origin/main` again (one comment conflict in `plugins/contract/v1.ts`); `task bindings`: no change. Lead ran at fdec7468d (load 9 to 31): `task packages`; both root tsc projects; kit `verify` (4,107 tests); root `pnpm test` (573 files, 13,559 passed); runtime package tests (1,365 passed); `pnpm lint` (0 errors, 8 warnings as on main); `go build`, `go vet`, `go test -short` of plugin, `mcprelay`, `auditgate`, root. Lead fixed one vocabulary-guard hit in the probe and reran `since-previous` (no failures). Red, same cause as before (unreleased SDK pin): three `devserver` `sdk_published_*` tests. Agents ran, both engines: `logs-probe.mjs` (`PART=tool`), `logs-sources-probe.mjs`, kit `log-probe.mjs`, and controls `export-origin-lost`, `reopen-loses-filters`, `previous-skipped`, `wrap-ignored` (each detected, and not detected with its assertion off). Next: re-vendor the plugin UI from this tip, second real run (browser server mode and the native app for Export), then the PRs in order SDK, host, plugin.
- 2026-12-03: second real run (kind cluster `ov-logs-ms2`, created and deleted by the run; evidence `/tmp/ov-logs-ms2-evidence/INDEX.txt`). Plugin UI re-vendored from host fdec7468d (plugin `df70cbb8`; in `ui/`: typecheck, lint, 5,518 tests, build green). Browser server mode: the five faults of the first run did not reproduce (no kubelet error rows after a scale-down; Source column shows the differing part; a restarted run's lines arrive 0.04 to 0.95 s after their own time and the marker carries the first line's time; "24 failed: Access to the logs of the source was denied · 36 held back"; "Every source has ended"); Since, Previous, Wrap (2,000-character lines, CJK and tabs equal to `kubectl logs`, a 20,001-character line with Show more by Enter, find inside a wrapped line, follow pinned, resize keeps the first line), Export (file line counts equal the strip's for text and JSON lines, filters applied, second export refused) and keyboard order passed. Native app (isolated HOME and data directory): workload logs stream; the save dialog opens; cancel writes nothing and shows no note; Tab reaches Since and Previous. Not confirmed: a native save to disk (the dialog could not be steered to a temp folder; macOS refused the write to Documents for the ad-hoc-signed build).
- 2026-12-03: owner decisions after the run. D13: with a Since range a reading sends no tail and reads the whole range (the view's buffer is the bound); "Latest lines" keeps the budget of 1,000. D14: "Show more" on a wrapped line is reached with Enter on the active line and is not a Tab stop. D15: pull requests in order SDK, host, plugin; the SDK PR is opened now.
- 2026-12-03: fixed after the run: chip and column text of a source survive a reading and a hidden sibling (kit: a new view remembers the sources the previous one heard of); the plugin logs a read ended by its own cancelled context at debug, outcome `canceled`. Left, outside this effort: the SDK's `pkg/interceptors/logging.go` logs a stream ended by `context canceled` at ERROR.
- 2026-12-03: plugin-sdk PR opened, ready for review: https://github.com/omniviewdev/plugin-sdk/pull/109 (branch `feat/logs-v2`, tip 4b4b7f3, 103 commits). Lead ran at that commit: `go vet ./...` clean, `go test -race ./... -count=1` green (40 packages). Not run: golangci-lint (the repository's config is not accepted by the installed v2 binary). D13 in progress in the runtime and the plugin.
- 2026-12-03: D13 built. Runtime: a request with a Since and no tail budget sends budget 0 (no limit); without a Since the default stays 1,000. Plugin: `openLogs` sends budget 0 with a Since; the replay count is skipped for a since reading with no tail (the range is not read twice), so such a reading has no per-source caught-up marks and the first-screen hold does not apply to it: several sources' ranges arrive as they are read, in blocks, and only lines within the 150 ms hold are put in time order. A resume keeps its own bound (1,000 lines); a source that joins later reads from the session's since time. Lead ran at host 3859e03a0 and plugin d479de18: kit `verify` (4,120 tests), both tsc projects, root `pnpm test` (13,562 passed), runtime tests (1,366 passed), `go test -race` of `logsv2`; plugin `go vet` and `go test -race ./pkg/plugin/logs/...`. Not rerun after D13: probes; the plugin UI is vendored from host fdec7468d (its `openLogs` sends the budget explicitly, so it does not need the runtime change).
- Next: after the SDK PR merges and is released, pin the release in the host (clears the three `devserver` `sdk_published_*` tests), open the host PR; then re-vendor the plugin from host `main` and open the plugin PR on `feature/ui-next`; then the host follow-up that deletes v1 `openLogStream`. Before the host PR: seam, the other kit and shell probes with `FONT_DELAY_MS=40`, the Pods cluster check, golangci-lint on changed Go lines, Go tests without `-short`, full-length log benches on a quiet machine, a native save to disk by hand, CodeRabbit comments on the SDK PR.
- 2026-12-03: owner: no automated review expected on the SDK; admin merge allowed once the lead has reviewed. Lead reviewed plugin-sdk #109 (the ten commits made after the Opus reviews read in full; the wire file re-checked), CI green (SDK suite, race suite, exec contract on three systems), squash-merged as b3c4d00 (tree identical to the branch tip), released v0.29.0: https://github.com/omniviewdev/plugin-sdk/releases/tag/v0.29.0. Host pinned to v0.29.0 with the development-workspace floor and reviewed-release row (as #902 did for v0.28.0); `task bindings`: no change; `internal/devsdk`, `devserver` (all three formerly red tests) and `logsv2` tests green. Plugin pinned to v0.29.0 (33fb0273), logs tests green.
- 2026-12-03: pre-PR checks at 746f2596c, stopped by the owner after 3 h 17 min. Results: Go tests without `-short` green (58 packages, 251 s); bindings check green; CI script tests green; the five Logs probe units green (32 runs, 962 s against 1,010 s in the unit table) and the kit log probe green; Go lint on changed lines RED: 6 issues, all in `backend/pkg/plugin/logsv2/` (`stream.go:136,139` mnd; `end_test.go:189` durationcheck; `ack_test.go:46`, `creation_race_test.go:23` nonamedreturns; `window_test.go:28` context-as-argument). Every other probe unit (121 of 122, `FONT_DELAY_MS=40`, one sequence, 12:57 to 15:44): red units `bc`, `form`, `kit`, `panel`, `problems-operations`, `shell`, `strip`, `table`, `terminal-reattach-g`, `terminal-where`, `terminal-settings`, `terminal-panes`, and control units `terminal-controls-where`, `terminal-controls-panes`; not compared with `origin/main` yet, so their origin is unknown (one is likely this branch's: the kit probe says the new `wrap-text` glyph's ink is off-centre). Log: `/tmp/lms-s6.log`. Not run: `tour`, `tour-controls`, the seam, the Pods cluster check, full-length benches.
- FOLLOW UP (owner, 2026-12-03): find out why the local probe run takes so long; the owner's judgement is that it must not. Facts so far: the unit table (`scripts/ci/probe-units/*.mjs`) sums to 12,891 s (215 min) for 122 units, and the local sequence took 167 min for 121 units at load 4 to 12, so the run was as slow as the table says and not stuck: the cost is in the set itself. To look at: (1) which units dominate (the terminal units and their controls run 105 to 158 s each; `logs` is 420 s); (2) how much of each unit is build time (the runner shares builds per shard under `/tmp/lms-probes/<shard>/probe-builds`, but each negative control starts its own browser and often its own fixture build); (3) negative controls run one process per control (540 controls); (4) both engines at two viewports for every section; (5) whether `task local:probes -- --changed` would have selected a small subset for this branch (it was step 9 and never ran: the lead asked for every unit instead, which was the wrong call for a branch that touches the log view only). This effort added 2 units (255 s) and 25 s to one.
- 2026-12-03: Go lint on changed lines fixed (9d18a8e93: 0 issues). The eight red non-terminal probe units were run once at `origin/main` ca363e706: all eight are red there too with the same assertions (`bc` cursor deviations; `form` one webkit tooltip; `kit` MiddleEllipsis selection copies ""; `panel`, `shell`, `strip` the tab strip 84 px from the mock's place; `problems-operations` overlap at 800x600; `table` header cursor). One assertion was this branch's: the `wrap-text` glyph's ink was 1 px low; fixed test-first (d271968f5). One `shell` load assertion differed once at load 9 and was not rerun. The four red terminal units were not compared. Merged `origin/main` (conflicts: one import line in `PluginHost.tsx`, one comment block in `plugins/contract/v1.ts`); `task bindings`: no change. Lead ran after the merge: `task packages`, both tsc projects, kit `verify` (4,122 tests), root `pnpm test` (13,582 passed), `pnpm lint` (3 curly errors in the new glyph test, fixed; 8 warnings as on main), `go build`, `go vet`, `go test -short` of plugin, `mcprelay`, `auditgate`, `devsdk`, root: green. K8G-41 reworded in `optimisations.md` (D10).
- 2026-12-03: host PR opened, ready for review: https://github.com/omniviewdev/omniview/pull/917 (branch `ui-next/logs-ms`). First CI answer at 31300865b: `PR Checks` all green (Go checks, Go lint, UI build, lint and contracts, UI component tests, C02 corpus, repo guard, changed paths); `Kit documentation preview` red: the docs site's example-source rule refused imports outside an example's own directory in the `PagedPicker` and `SourceChips` examples, and the two parts had no guidance entry. Fixed (62e54bae9, 04ac0c0f9): `pnpm --filter @omniviewdev/kit-docs build` exit 0 locally. The docs site build was not in the lead's local check set: add it for kit changes. CodeRabbit skipped the PR.
- 2026-12-03: host follow-up (branch `ui-next/logs-ms-remove-open-log-stream`, worktree `worktrees/logs-ms-v1-removal`): `openLogStream` and its store `logStream.ts` are removed from `@omniviewdev/runtime/ui/v1` and from the contributor's copy of the entry (`extensionRuntime.ts`), with `LogStream`, `LogStreamRequest`, `LogStreamOptions`, `LogStreamSnapshot`, `LogStreamCause`, `LogStreamMarkers`, `LogSourceInfo`, `LogSourceState`, their tests, `logStream.measure.test.ts` and `scripts/log-stream-browser.mjs`. The shared types (`LogLine`, `LogBatch`, `LogLevel`, `LogLineOrigin`, `LogSourceReplay`, `LogStreamState`, `LogStreamStats`) moved to `logSessionTypes.ts` under their names; the old shell, `logs.ts`, `logSessionEvents.ts` and the v1 hooks are untouched. `ui-next/shell/panel/logs/replayRate.test.tsx` (the strip against the real store) now runs on the real session: the three scenarios whose premise was a marker overtaking the lines before it were rewritten, since the v2 host never lets an event overtake lines (`logsv2/doc.go`) and a flagged line after a marker is a restart's replay.
