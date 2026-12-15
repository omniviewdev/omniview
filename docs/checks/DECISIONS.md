# Checks decisions (phase C0)

This page records the answers to the open questions of the checks and fixes plan, so every phase C1 to C10 uses the same ones. Every answer carries one of these marks:

- **Decided**: Joshua made the call. Phases follow it and do not reopen it.
- **Proposed**: the plan's own answer. Phases use it until Joshua overrules it, and each pull request that relies on one says so in its description (plan rule 6).
- **Raised by C0**: a question found while writing the baseline. Joshua has decided three of the four (D-Q23, D-Q25, D-Q26; see "Decided in the plan's open questions"). The fourth, D-Q24, is marked **recommended, awaiting Joshua**: C0 wrote a recommendation with its reasons and work, and Joshua has not answered it.

Facts that back these answers are in [BASELINE.md](BASELINE.md). Source documents: the checks and fixes implementation plan (Dec 12, updated Dec 13), the cross-plan dependencies and build order doc (Dec 14) and the build step 0 kickoff briefs.

## Decided

### Dec 14, cross-plan decisions (Joshua said yes to all ten)

| # | Decision | What it means for checks |
| --- | --- | --- |
| 1 | Host ids: host actions and tools use `omniview/<area>.<verb>.v1`, MCP names `omniview_<area>_<verb>`; the `@host/` prefix is deleted in action P9 | The checks and problems host actions are `omniview/checks.<verb>.v1` and `omniview/problems.<verb>.v1` (C4, C8). This is checks open question 21 (D1) |
| 2 | One caller type: `invocation.Principal` with six kinds, done once in graph G1 | There is no checks caller kind. A run carries the Principal that started it; background evaluation uses the `host` kind (checks open question 21, D2) |
| 3 | One `ov` CLI | `ov plugin pack` writes the computed `uses` facts that packs carry in place of version ranges |
| 4 | `pkg/v1/tools` is deleted, not kept | Nothing in checks builds on it |
| 5 | Delete the stored accent rename | Not checks |
| 6 | History stays the Kubernetes plugin's own tab | Not checks; findings history lives in graph history |
| 7 | Access surface id `host/access@1` | Not checks |
| 8 | Finding and group transitions are recorded as an `omniview/finding` population in graph G5b's host environment | This is checks open question 22. C9 writes the transitions there; graph G3 does not change |
| 9 | Marketplace names become registry names in W2, with no alias | Not checks |
| 10 | One severity scale: the signals frame's severity is the one log and event scale, and placements' `Severity` is a drawing type mapped onto it | Applies to findings: a finding stores a step of this scale directly (D-Q25, decided Dec 14) |

### Dec 14, standing rules

| Rule | Where it bites checks |
| --- | --- |
| No new CI (Joshua: "don't bloat CI with additional checks") | The checks budgets are rows in the existing nightly action-performance run; the render row is in the existing render-bench; the sweep is a Go test in `backend/pkg/checks`; the integration suite and fuzzing are scripts run by hand |
| No permission checks or grant prompts in step 0 | C1 to C10 leave one seam, the hub's policy step; automation grants live in a checks-owned bucket until permissions Z8 |
| No shims, no backwards-compatible code | Every removal updates every caller and adds a line to `docs/checks/MIGRATING.md` (written in C10) |
| Numbers are measured | Every number in the budgets states dataset, hardware and backend, or is marked as a target |
| New UI and new SDK only | Nothing under old `ui/` |
| Remote execution is described in technical terms only | The engine and registry are Go libraries with no Wails import |

### Dec 12, "Add all ten" problems additions

Joshua's Dec 12 "Add all ten" decision adds the ten parts of the plan's section "The problems system", and Joshua confirmed on Dec 14 that this is the list:

1. One registry in the backend (`backend/pkg/problems`, sources publish with the replace rule).
2. The problem record (id, source, subject, severity, category and class, title and message, labels, first seen, last seen, count, state, flags, links, group).
3. Cause, part-of and duplicate links (declared with `explains` and `same_as`; no learned links).
4. Findings as a check input (the `findings` binding, two levels).
5. Problem groups (roots, members, affected objects, closed groups never reopen).
6. What changed before it started (graph `Changes` within 2 hops, 30 minutes before first seen).
7. Search (one filter syntax, parser in Go, facets, deep links).
8. Noise control (cooldown, flapping, duplicates, snooze).
9. The new UI (grouped mode by default, search box, group detail sheet).
10. Tools and agents (`omniview/problems.*`, stable addresses).

The numbers inside these parts (2 hours, 60 seconds, 3 in 10 minutes, 30 minutes, 2 hops, 20 changes) are not part of "all ten" and stay proposed below.

### Answered in the plan

| Question | Answer |
| --- | --- |
| 13. Which SDK release carries the action model changes? | The next SDK minor after action P11 lands, with all six changes together, so plugins upgrade once. The plan marks this "Answered" and does not say it is Joshua's call, so it is recorded here as answered and not as decided |

### Decided in the plan's open questions

| Question | Answer | Date |
| --- | --- | --- |
| 21. Decisions D1 and D2 | Yes to both, as written in the table above (rows 1 and 2) | Dec 14, Joshua |
| 22. Which plan adds the graph history record kind for finding and group transitions? | No new record kind. C9 writes them as an `omniview/finding` population in the omniview host environment that graph G5b creates; graph G3 does not change | Dec 14, Joshua |
| 9 and D-Q25. Severity scale? | **Findings use the one severity scale the signals plan owns directly** (`09 Telemetry frame implementation plan.md`, "Severity": `trace`, `debug`, `info`, `warning`, `error`, `fatal`, and null for unknown; logs v2's `LogLevel` promoted to the frame). The three steps `error`, `warning`, `info` are not a second stored scale and no mapping table is needed. Details below | Dec 14, Joshua ("the most universal option") |
| D-Q23. What does the full-pass budget count? | **The targets stay, with the per-type reading**: 50,000 objects under 2 s and 100,000 under 5 s, with 200 checks installed, each evaluated only on objects of the type it targets, about 20 checks per object. Today's CEL path takes 1.05 s and 2.11 s on one worker for that reading. The 200-checks-on-every-object time (7.3 s on two workers at 50,000 objects) is a stress figure with no target. C2's `BenchmarkFullPass` fixture states its mix. BASELINE.md has a section of ideas for a later optimization pass; they are ideas only | Dec 14, Joshua |
| D-Q26. Which machine class are the budgets held to? | **The GitHub-hosted `ubuntu-24.04` runner** of the nightly benchmark job `action-performance` (`.github/workflows/pr.yml`). The repository is public, so it is the standard hosted runner. The job does not run inside the `ghcr.io/omniviewdev/omniview-ci` container: it uses `actions/setup-go` with Go 1.27.3 on the runner, and `scripts/ci/action-benchmarks.sh` runs the benchmarks with `GOMAXPROCS=2`, `GOFLAGS=-mod=readonly`, `-test.cpu=2`, 5 samples of 500 ms. The checks plan's "recent 8-core laptop" and the G0 brief's unnamed "CI runner class" both mean this runner. BASELINE.md "How the numbers were taken" has the full job reading. Until the numbers are re-recorded there, each carries the label "local approximation, 2-CPU container on Apple arm64" | Dec 14, Joshua (found by C0 in the workflow) |

#### Severity on findings (D-Q25), in detail

Findings use the scale directly. They do not use a three-step scale with a mapping, for these reasons:

- A mapping loses information the scale already holds: `fatal` and `error` both becoming `error` cannot be reversed. A check that is worse than `error` could not say so, and the panel could not sort it above one that is not.
- Decided item 10 says nothing stores a second scale. A three-step stored severity plus a mapping is a second scale with a conversion in the middle; a direct use has no conversion and nothing that can drift.
- Every reader takes one vocabulary: the Problems panel, the kit's `formatSeverity`, the `checks.worst` fact, tool output, SARIF and JSON lines export. Only the SARIF export converts (`fatal` and `error` to SARIF `error`, `warning` to `warning`, `info` to `note`), in one place, because SARIF has its own levels.

What this means for the phases:

- **C1 (pack format):** a check's `severity` is one of `info`, `warning`, `error`, `fatal`. `check.Validate` refuses `trace` and `debug` on a check, because a finding is not a log line [C0 reading of "directly"; the scale still has all six steps for logs and events]. The same words as before still work, so existing examples need no change except that `fatal` is new.
- **C4 (problem record and panel):** the record stores the scale's step. The Problems panel's own three-level type (`ui-next/shell/panel/problems/types.ts:8`) is replaced by the scale, and the six producers move onto it one to one (`error`, `warning`, `info` keep their names). `fatal` is drawn with the error role and sorts above `error`, as the signals plan draws it. Worst-severity facts (`checks.worst`) order `fatal`, `error`, `warning`, `info`.
- **Signals plan:** its sentence "Problems keeps its three (fatal and error map to error)" is superseded by this decision and should be edited when that plan is next touched; this page does not change that plan.
- **Open question 9 in the plan** is answered by this row, so it leaves the proposed table.

## Proposed (the plan's answer, used until Joshua overrules it)

Numbers 1 to 20 are the plan's open questions. Mark "Proposed" means the plan's answer. The cross-plan doc lists questions 19 and 20 as "smaller calls written into the plans as suggested" (its item 14), which is the same state.

| # | Question | Proposed answer | Phase that relies on it | C0 note |
| --- | --- | --- | --- | --- |
| 1 | Remove `HealthProvider` from the SDK? | Yes, split with signals: C8 removes `GetHealth` in every layer (SDK, proto, host, runtime client, k8s plugin) once the relay health tool is gone; signals S8 removes `GetResourceEvents`; whichever lands second deletes the interface. No shim | C8, S8 | The chain is mapped layer by layer in BASELINE.md. ui-next has no caller, which supports the answer |
| 2 | Is CEL enough, or do checks need a query language? | CEL with engine-computed bindings (related, history, detector). A graph pattern a binding cannot express uses the graph hub's cost-checked `Statement` read as a binding source later. No second query language | C1, C2 | The CEL path exists and is measured in BASELINE.md |
| 3 | Are checks on by default? | Stable checks on, incubating off, sandbox only in developer mode. A pack can mark a noisy stable check off by default | C1, C6 | |
| 4 | Is automation available by default? | No. No grant exists until a person creates one from a finding, and none can cover a destructive action | C9 | |
| 5 | Where are suppressions stored? | The host's settings store per connection, exportable as YAML. Reading them from a repository file is later work | C2, C4 | |
| 6 | How long are resolved findings kept? | The live store keeps open and suppressed findings only. Resolved ones live in graph history as transitions with that store's retention. Without graph history in the build, resolved findings are kept 7 days in memory and the UI says so | C2, C9 | Consistent with Dec 14 decision 8 (where the transitions go) |
| 7 | Should the engine observe every resource type? | No. It subscribes only to types some enabled check targets, through the checks interest kind | C3 | |
| 8 | How are detectors kept safe? | They run inside the plugin process they belong to, read-only, with a batch deadline and cached results, and count toward the pack's budget. No host reads from a detector; if one is ever needed it goes through `access.Reach` as a plugin caller | C1, C2 | |
| 10 | Do findings belong in graph history as records? | Transitions only (opened, cleared, reopened, suppressed, fixed), from C9. Not every evaluation | C9 | Where they are written is decided (question 22) |
| 11 | Can one pack's check reference another plugin's types? | A check's target stays one of the declaring plugin's types. Its `related` bindings may follow links into other plugins' and connections' resources through the graph hub (graph G5b). A check whose subject is a link itself belongs to the links plan (L9) | C7 | Needs G5b |
| 12 | Where do packs come from besides plugins? | Only plugins in this plan. Signed pack distribution is later work | C1 | |
| 14 | Should verification failures roll back automatically? | Never. Rollback is always offered as a new confirmed run, under automation grants as well | C5, C9 | |
| 15 | How long does a problem group keep taking members? | 2 hours from its start; then a new group links as "continues" | C4 | Not measurable in C0 |
| 16 | Cooldown and flapping numbers? | 60 seconds of cooldown; flapping after 3 open and clear cycles in 10 minutes, with the cooldown doubling up to 10 minutes | C4 | The plan says C0 checks these against a day of real cluster churn. C0 had no cluster to take that from and did not; the numbers stand as proposed and C4 checks them on a real connection before they are final |
| 17 | Do Kubernetes Warning events become a problems source? | Not as their own source. Packs read them through the events binding (signals) and raise findings | C6, S8 | |
| 18 | What does snooze cover? | One problem, for the person who snoozed it, until a time or until its evidence changes. Snoozing a group snoozes its current members only | C4 | |
| 19 | Which Principal does background evaluation run under? | The `host` kind, limited by `access.Reach` to the connections that are open. Runs started by a person, an agent or a grant carry that Principal. The graph plan's "under an automation principal" should read "under the Principal that started the run" | C2, C3 | Smaller call 14 in the cross-plan doc, "Suggested: as written" |
| 20 | Where do automation grants live before the permission plan's grant store exists? | `Grant` records of kind `automation` with `Limits` in a checks-owned settings bucket behind one function. Permissions Z3 and Z8 move them and delete the checks copy; people create them again | C9 | Same item 14 |

Other numbers in the plan that are proposals and are used as written: per-check cost budget (50 ms of CPU per 1,000 subjects, quarantine after 3 breaches in 10 minutes), worker pool (half the cores, at most 4), the change window (30 minutes before first seen, 2 hops, 20 changes), and the 7-day in-memory retention in question 6.

## Raised by C0: D-Q24, recommended, awaiting Joshua

D-Q23, D-Q25 and D-Q26 were raised by C0 and decided on Dec 14 (see "Decided in the plan's open questions"). D-Q24 is still open. Nothing below is decided.

**Question.** What happens to the Kubernetes UI's state-word logic (`ui/src/kinds/status.ts`, `workload.ts`, `pods/status.ts` and the per-kind `row.ts`)? The plan's cleanup table names three copies of Kubernetes health logic (`health_assessors.go`, `facts/status.go`, `assess.ts`); this is a fourth that the table does not name. Read in the Kubernetes plugin reference (`feature/ui-next`).

**What the code shows.**

- The plugin's Go status facts (`pkg/plugin/resource/facts/status.go`) cover five kinds and hold inputs, not words: a Pod's `Phase` (`Terminating`, else `status.phase`) and `Restarts`; `DesiredReplicas` and `ReadyReplicas` of Deployments, StatefulSets and DaemonSets; a Node's `Ready` boolean. `health_assessors.go` decides health for the same five kinds from decoded objects.
- The UI decides more, for more kinds. Twelve row models call `statusOf(...)`: Pods, Nodes, Jobs, CronJobs, Deployments, StatefulSets, DaemonSets, ReplicaSets, HorizontalPodAutoscalers, Namespaces, PersistentVolumes and PersistentVolumeClaims. A Pod's word is a port of kubectl's STATUS (`pods/status.ts`, 99 lines: init container progress, waiting and terminated reasons, `SchedulingGated`), which `Phase` cannot give (`CrashLoopBackOff` is not a phase). A workload's word needs the available and updated counts and the paused flag (`workload.ts`), which the facts do not carry. A Node's word adds cordoning. Jobs, CronJobs, HPAs, ReplicaSets, Namespaces and volumes have no Go status fact at all.
- The word-to-role table (`WORDS` in `status.ts`) decides which words are `error` or `attention`; `assess.ts` (`byRole`) turns exactly those two roles into the overview's failing list. So "what is an error" has one table in the UI, and the Go assessor has its own rules for five kinds.
- A table row in the window holds the record body only; facts do not reach the UI today (placements plan, "Fact columns": "Nothing: facts never reach the UI today"). A UI cell cannot read a Go fact until the placements fact-column path (U4) and the views `status` cell (V4) exist.
- The plan's C6 task says "status columns use the badge column". The badge is the `finding` cell (worst open finding), not the state word, so as written it does not cover a Running or CrashLoopBackOff column.

**Recommendation (recommended, awaiting Joshua).** The working position is right about the end state and wrong about what exists. Confirmed: one place computes a resource's status, in the plugin's Go. Corrected in two points:

1. Today's Go facts cannot be that place, because they hold inputs for five kinds and the words need more. C6 grows `facts/status.go` with two facts for each of the twelve kinds: `status` (the word, spelled as the platform spells it) and `statusRole` (one of the kit's seven role names as text: `healthy`, `running`, `progress`, `attention`, `error`, `stopped`, `info`). The Go code is a port of `podStatusWord`, `jobState`, `nodeState`, `autoscalerState`, `workloadState`, `replicaSetState` and the one-line kinds, and the existing TypeScript golden tests (`pods/golden.test.ts`, `status.test.ts`, `workload.test.ts`) become Go table tests, the oracle for the port. The word-to-role table moves to Go with them.
2. The UI then needs no mapping of its own. A cell draws the pair of facts `status` and `statusRole` as a views V4 `status` cell, projected in Go as a fact column (placements U4; that plan already says a status cell carries a kit role, so Go must know the role at projection anyway). Filters, sort and search on the word read the same fact. The alternative in the working position (Go gives the word, the UI keeps one word-to-role table) is smaller and still works, but it leaves two classifications of one word, the pack's and the table's, which can disagree. With the role in Go, the pack's generic health checks read it (`statusRole in ['error', 'attention']`, severity `error` and `warning`), which is what `assess.ts` does today, and there is one table.

**Files that go or shrink, and when.**

| File (Kubernetes plugin) | Result | Phase |
| --- | --- | --- |
| `ui/src/overview/assess.ts` (175 lines) and its test | Deleted; its rules become pack checks. The overview's "Running, containers not ready" rule needs a ready-container count fact, added with the facts | C6 (already in the plan's table) |
| `pkg/plugin/resource/resourcers/health_assessors.go` (252) `AssessHealth` code, and `TestStatusFactsAgreeWithHealth` | Deleted; `GetEvents` parts stay until signals S8 | C6, as the plan says; `GetHealth` itself goes in C8 |
| `pkg/plugin/resource/facts/status.go` (199) | Grows: `status`, `statusRole` and the extra inputs for twelve kinds | C6 |
| `ui/src/kinds/status.ts` (55) | Deleted (`WORDS`, `stateRole`, `statusOf`, `KindStatus`); `StateRole` already goes in placements U0 | New cleanup row (below) |
| `ui/src/kinds/pods/status.ts` (99), `ui/src/kinds/status.test.ts` (78), `pods/golden.test.ts` (82) | Deleted after the Go port holds the same goldens | New cleanup row |
| `ui/src/kinds/workload.ts` (99) | `workloadState`, `replicaSetState`, the word lists and their types go (about 50 lines); the filter options and legacy map (about 45 lines) stay. The role chip on a filter option needs another source or is dropped | New cleanup row |
| per-kind `row.ts` in the twelve kinds | State functions removed (`nodeState` and `nodeIsReady` in `nodes/row.ts`, `jobState` in `jobs/row.ts`, `autoscalerState` in `horizontalpodautoscalers/row.ts`) and the `status` field and `statusOf` call dropped from each row type | New cleanup row |
| `ui/src/overview/model.ts`, `ui/src/extensions/connection.ts` (`nodeCountOf`) | Read findings or facts instead of row words | New cleanup row |

**Phase.** The Go facts, the pack checks and the deletion of `assess.ts` and the Go assessor are C6, as the plan has them. The UI cutover is a new row in the plan's cleanup table, "Kubernetes state words in the UI (`kinds/status.ts`, `workload.ts`, `pods/status.ts`, per-kind `row.ts`) become the `status` and `statusRole` facts, drawn as status cells". It runs in the first Kubernetes plugin change after placements U4 and views V4 have shipped, not inside C6, because C6 depends on neither of them (cross-plan table). Until that change the rows keep their TypeScript words. That is two computations for a while, so the Go port ships with a parity test that runs both on the shared fixtures, and the same change that moves a cell deletes the TypeScript. Under the no-shims rule this gap is the one thing Joshua should accept or reject.

**Work and risk.**

- The port is mechanical for twelve kinds, with existing goldens as the oracle. Pods are the largest part.
- Each fact is one short string per object on the informer path. Strings come from a shared set as `phaseFacts` already does, so the extra work per update is small, but it is not measured; C6 measures it with the existing facts benchmark. A word that changes on every Pod transition would add history rows if tracked for changes, so `statusRole` and `status` should be `FactTrackLatest` unless history of the word is wanted [C6 choice].
- The UI cutover waits on U4 and V4. Word filters, sort and search on facts depend on the views plan accepting facts as filter input [INFERENCE: not checked in the views plan].
- The same shape exists in the AWS plugin (`ui/src/resources/status.ts`, 138 lines). It would follow the same pattern but is outside this plan.

If Joshua chooses the smaller alternative (Go word, one UI role table), the table above changes in one place: `status.ts` stays at 55 lines as the only table and the pack reads words, not roles.

## Not decided here

- Plugin permission enforcement belongs to the permission plan. These answers add no permission check and no grant prompt.
- Anything that needs graph G0, G1, G2, G3, G5b or G7 to exist first (the hub, `backend/pkg/access`, the `omniview/finding` population) is a dependency, not a decision. BASELINE.md lists the rows that wait on `docs/graph/budgets.md`.

## C2, evaluating one subject (PR 3a)

What the engine's evaluation does where the checks plan and the C2 brief leave it open. Each row says what `backend/pkg/checks` does and why. The rows are numbered E1 to E14 so that they do not collide with the brief's C2-1 to C2-16.

| # | Question | Decision, with the reason |
| --- | --- | --- |
| E1 | What is `self`? | An object with two members: `facts` and, for a check that lists `body` in `needs`, `body`, typed from the schema of the subject's type. The host facts (name, type, labels, scope dimensions) are facts, so `self.name` and `self.labels` are not offered: one way to read each thing. C2-7's wrapper over the `celtypes` provider could be built, so the typed root is `self.body` and no `body` variable is needed |
| E2 | What are `self`, `params` and the variable of `each` when the program runs? | Object types that only the checker knows, and plain maps at run time, as the values of a schema are. A subject's facts are converted to CEL values once for all the checks evaluated on it, and its body once, and only if a check needs it. An evaluation allocates no activation of its own |
| E3 | When is a fact required? | A fact that the list of `each`, the key or the predicate reads, and does not test with `has()` or with the `in` operator against a literal name, is required: a subject that lacks it gives unknown (`missing`, naming the fact) and CEL does not run. A fact that only the evidence or the message reads is never required. A computed name, and any use of `self.facts` as a whole (`size(self.facts)`, a comprehension over it), are refused when the check loads, so that the set of facts a check reads is known before it runs |
| E4 | Which reason for which failure? | An absent fact, a key or field the expression reached for that is not there (`no such key`) and a subject without a body: `missing`. A subject marked sensitive that a check wants the body of: `forbidden`. A body port that fails: `unavailable`. The cost or memory limit, a list of `each` longer than 256, and the runs of one evaluation together passing the cost limit: `over-budget`. A result that is not Boolean, any other failure on the data, a key that is not usable text, two elements with one key, and a body CEL cannot read: `invalid`. The `Detail` is a fixed phrase and never carries text of the subject (a detail ends up in coverage and in logs, and the data may be sensitive); only the name of a fact, which is the check's own text, appears in it |
| E5 | How does the engine know a type is sensitive? | `Subject.Sensitive`, set by the adapter from the plugin's history policy, so that no port is called on the hot path. The `Redactor` port answers for what evidence and the message may keep |
| E6 | What bounds evidence and the message? | At most 8 evidence values (a check that names more is refused when it loads), each at most 4 KiB of canonical JSON, ordered by name. A value that does not fit, or that the redactor refuses (`forbidden`) or cannot answer for (`unavailable`), is an item with a reason and no value, and the outcome does not change. The message is at most 512 bytes, cut on a character boundary and ending in an ellipsis; a value that is not available is `?`, so that a finding is not held back by the evidence that explains it. A placeholder that quotes the subject or the element of `each` passes through the redactor too. 8 items of 4 KiB are 32 KiB for one finding at the worst: the 5,000-findings quarantine of C2-16 bounds how many a check can hold |
| E7 | How is a list of `each` judged? | Whole or not at all. When the list cannot be evaluated, has more than 256 elements, has an element with no usable key or two elements with one key, or when the work passes the cost limit, the result is one unknown with no part, and no element is judged: the elements not reached would be taken for gone, and which ones were reached would depend on the order of evaluation. Otherwise every element gives a result, and every part that fired before and that the list no longer has (of any kind) gives a clear, in the order of kind and name. The cost limit holds for the runs of one evaluation together (the list, the keys, the predicates and the evidence), since one subject with 256 elements must not spend 256 limits |
| E8 | How are `params` typed and bound? | From the schema of each parameter: string, integer (`int`), number (`double`), boolean, list and object. Each parameter is compiled with `action.CompileSchema` on its own, so a refusal names the parameter. A default is checked at load and an override when it is bound; an override of a parameter the check does not have is refused. A parameter with neither a default nor an override has no value, and a check that reads it is unknown (`missing`) |
| E9 | What is `clock` rounded to? | The reading of the clock, in UTC, truncated to the step of the check. The step is at least one second (`MinClockStep`): a check is judged again at its cadence, so a shorter step would keep the engine busy for the sake of one check |
| E10 | Who may own a check id? | The plugin that ships the pack, or `user`, as the brief says, and an id is unique across plugins: a second plugin that ships `user/x` while another holds it is refused for that check, because two checks with one id would give findings that share a fingerprint |
| E11 | How are programs cached? | One set of programs for each check and content key of the schema environment. A check that does not read the body has one for every environment, and a check that reads the body compiles once for each schema revision. A check that does not compile for a revision keeps its errors, so it is not compiled again for every subject, and `release` forgets a revision that the catalog has retired |
| E12 | Who counts the cost of a check? | `evaluate` returns the CEL cost units it spent, and each result carries its own. A check holds no shared counters: several workers adding to one atomic for every evaluation would contend on it, and the pass that the units belong to is the engine's to sum |
| E13 | Cost tracking on or off, and a context or none (BASELINE ideas 1 and 4)? | Measured, local approximation, 2-CPU container on Apple arm64, one predicate (`self.facts.score > 40 && self.facts.name.startsWith("widget-")`), median of 5: the program alone with the profile's options 626 ns and 9 allocations (344 B); with `ContextEval` 708 ns and 12 (464 B); with the cost tracker and the cost limit but no memory limit 226 ns and 5 (168 B); with no tracking at all 86 ns and none. `Eval` is used, and the context is checked between the runs of one evaluation: a run is bounded by the cost limit, so a cancellation is missed by at most one run, and `ContextEval` adds 13% and three allocations to every evaluation. Tracking stays on in this part, because a unit has to mean the same for every check for the quarantine constant of C2-5 to mean anything. Tracking and the memory limit are the largest part of one evaluation (about 540 ns of 626, and all of its allocation), so PR 4 can adopt programs without them for checks whose static cost estimate is under the limit if the full pass asks for it, and calibrate the constant with the mix |
| E14 | What does `self.body` read as for a type that has no schema? | `dyn`: a path compiles whatever it names, and a field the object does not have is `missing` when the check runs. The brief's condition, "only if the check names no schema-typed field", has nothing to test in a check, since a check does not annotate the fields it reads with a schema type, so the rule is that the type has no schema. A type whose schema is unavailable, and not absent, is a different case: the adapter gives no environment for it, and what its subjects are then (`unavailable`) is for the engine's `Inputs` port |

## C2, the findings store (PR 3b)

What the findings store of `backend/pkg/checks` does (`findings.go`, `coverage.go`, `sink.go` and `clock.go`) where the checks plan and the C2 brief leave it open. Each row says what the store does and why. The rows are numbered S-1 to S-11 so that they do not collide with the brief's C2-1 to C2-16 or with E1 to E14 above. Each holds until the phase that reads it says otherwise.

| # | Question | Decision, with the reason |
| --- | --- | --- |
| S-1 | What is a finding's key in the store? | The connection and the fingerprint. Two connections to one environment have findings with equal ids, one in each connection's partition, because a finding also records what one connection could and could not confirm: its coverage, its stale marks, its quarantines. How the problems registry shows two of them is C4's |
| S-2 | Who may hold a finding? | Anyone, from any goroutine: a `*Finding` is never changed once the store hands it out, and a change makes a new value. A snapshot and a transition then hold findings without copying or locking, and a transition's payload is the finding as it was after the step. The price is one allocation for each firing, because the last time it was seen moves. A subject's key and reference are held once for all its findings; the store has no entry for a subject with no finding |
| S-3 | What does `Count` count? | How many times the finding opened: one for the first, one more for each reopening. A firing that confirms a finding that is open does not count, so the number does not follow how often an object changes |
| S-4 | Which transitions does the sink hear? | The eight of the brief, and two more. `Updated`: a live finding fired again with another sentence or severity, so a list that shows either can follow it (a change of evidence alone is not told: evidence is read when it is wanted). `Withdrawn`: the engine stopped running the check on the connection, because it was turned off, removed or replaced by a new major version, or the connection was forgotten. It is not a `Cleared`, because nothing was found to be well, and a history must not read it as one. `Withdrawn` resolves the finding. `Updated` leaves it where it is |
| S-5 | What bounds a record? | Under 2 KiB without evidence, with every text at its bound: the sentence at `MaxMessageBytes` (512) and the detail of a stale mark at `MaxDetailBytes` (128), a part at the SDK's 256 bytes for kind and for name, and the latest 7 transitions. 7 is the most that keeps a record under 2 KiB beside a part of the longest allowed text: that record measures 2,024 bytes. The store does not clip: the evaluator holds the sentence and the detail to those bounds (E4, E6), so a second clip in the store would be a second definition of the same numbers. A test feeds the store the longest of each and asserts the bound |
| S-6 | How does time act on the store? | The store reads the injected clock and arms nothing. `Expire` lifts the suppressions that ended and returns when the next one ends: the engine arms one timer for that time, so nothing runs while no suppression is about to end. A resolved finding is dropped after 7 days by the next change or read of its connection: a timer for each would wake the process for nothing anyone sees |
| S-7 | What does an evaluation with no part say? | An unknown with no part concerns every part the check has a finding on for the subject, so a list that was too long marks all of its parts stale and resolves none (E7 gives it as one unknown with no part). A clear concerns only the part it names, so a check with `each` must clear the parts that are gone, which `evaluate` does for the parts it is given as `fired`: `Store.Parts` returns exactly those, as `[]resourcev2.Part` |
| S-8 | What does coverage count? | The evaluations since the latest pass of a type and a check began, counted by `Apply` from the evaluations it takes, so there is one count and nothing to keep in step: how many fired, cleared and were unknown for each reason, how many evidence expressions failed, and the subjects the pass skipped. A change after the pass adds to the same row until the next pass starts it again, so a row says what was done and how it ended, not how many subjects are in each state now: that would need a record for each subject and check, which the engine does not keep (C2-9). A connection is stale from a relist of a type until its next full pass is settled |
| S-9 | How is the sink told? | From one goroutine for each connection that has something to tell, while its queue is not empty, in the order things happened on that connection. The queue is not bounded. A sink may call the store. When the context ends what is queued is dropped. Nothing is told after `Close`. A store with no sink builds no event |
| S-10 | What does an unknown with no valid reason become? | `invalid`, in the stale mark and in the count. An unknown that is not counted would read as less than it was |
| S-11 | What does `Apply` take, and does anything convert it? | A `Verdict`: a `*Subject` (the subject of PR 3a, so the store has no type of its own for one: it keeps copies of the key, the type and the reference, and nothing else of it), a `FindingCheck` (what a finding records of the check: owner, id, version, major, and the severity on this connection, with the declared one when a person changed it) and the `[]Evaluation` that one call of `evaluate` gave for that check on that subject, as it came. The engine converts nothing: it passes what it has. A verdict is one for each check and subject and not one for each evaluation, so no evaluation is copied (120 bytes each) and the coverage row is found once for all the parts of an `each` check. `FindingCheck` carries the id, so the store reads the id from it and not from `Evaluation.Check`; the engine can build it once for each check and connection when the settings change, and not once for each evaluation. The evidence of an evaluation that fires is kept as it was given, with no copy: `Evaluation` says it belongs to the receiver, since `evaluate` allocates it for that result alone. A part is copied, because it points into the storage of the whole list |
