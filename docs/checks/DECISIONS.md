# Checks decisions (phase C0)

This page records the answers to the open questions of the checks and fixes plan, so every phase C1 to C10 uses the same ones. Every answer carries one of these marks:

- **Decided**: Joshua made the call. Phases follow it and do not reopen it.
- **Proposed**: the plan's own answer. Phases use it until Joshua overrules it, and each pull request that relies on one says so in its description (plan rule 6).
- **Raised by C0**: a question found while writing the baseline. Joshua has decided all four (D-Q23, D-Q24, D-Q25, D-Q26; see "Decided in the plan's open questions").

Facts that back these answers are in [BASELINE.md](BASELINE.md). Source documents: the checks and fixes implementation plan (Dec 12, updated Dec 13), the cross-plan dependencies and build order doc (Dec 14) and the build step 0 kickoff briefs.

## Decided

### Dec 14, cross-plan decisions (Joshua said yes to all ten)

| # | Decision | What it means for checks |
| --- | --- | --- |
| 1 | Host ids: host actions and tools use `omniview/<area>.<verb>.v1`, MCP names `omniview_<area>_<verb>`; the old host prefix is deleted in action P9 (done in P9 PR 4: the delete is `omniview/resource.delete.v1`) | The checks and problems host actions are `omniview/checks.<verb>.v1` and `omniview/problems.<verb>.v1` (C4, C8). This is checks open question 21 (D1) |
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
| D-Q24. What happens to the Kubernetes UI's state-word logic? | **The recommendation of C0 is adopted** (the Tracker's "Decided by me", C0 Q12: "the recommended status logic in #1143 is adopted"): one place computes a resource's status, in the plugin's Go, as two facts for each of twelve kinds, `status` (the word) and `statusRole` (one of the kit's seven role names), and the UI draws the pair with no table of its own. The section "D-Q24, decided" below has the reasons and the files that go. C2 flipped the mark: it builds nothing for it (C2-15), except that its fixtures and its full-pass mix use the pair `status` and `statusRole`, and its prefilter makes `statusRole in ['error', 'attention']` fast | Dec 14, Joshua (Tracker); mark flipped by C2 |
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

## D-Q24, decided: the status logic of #1143

D-Q23 to D-Q26 were raised by C0 and decided on Dec 14 (see "Decided in the plan's open questions"). For D-Q24 the Tracker's "Decided by me" says "C0 Q12: the recommended status logic in #1143 is adopted", so what follows is the adopted position, written by C0 as a recommendation with its reasons and work. The phases that carry it out are named in it.

**Question.** What happens to the Kubernetes UI's state-word logic (`ui/src/kinds/status.ts`, `workload.ts`, `pods/status.ts` and the per-kind `row.ts`)? The plan's cleanup table names three copies of Kubernetes health logic (`health_assessors.go`, `facts/status.go`, `assess.ts`); this is a fourth that the table does not name. Read in the Kubernetes plugin reference (`feature/ui-next`).

**What the code shows.**

- The plugin's Go status facts (`pkg/plugin/resource/facts/status.go`) cover five kinds and hold inputs, not words: a Pod's `Phase` (`Terminating`, else `status.phase`) and `Restarts`; `DesiredReplicas` and `ReadyReplicas` of Deployments, StatefulSets and DaemonSets; a Node's `Ready` boolean. `health_assessors.go` decides health for the same five kinds from decoded objects.
- The UI decides more, for more kinds. Twelve row models call `statusOf(...)`: Pods, Nodes, Jobs, CronJobs, Deployments, StatefulSets, DaemonSets, ReplicaSets, HorizontalPodAutoscalers, Namespaces, PersistentVolumes and PersistentVolumeClaims. A Pod's word is a port of kubectl's STATUS (`pods/status.ts`, 99 lines: init container progress, waiting and terminated reasons, `SchedulingGated`), which `Phase` cannot give (`CrashLoopBackOff` is not a phase). A workload's word needs the available and updated counts and the paused flag (`workload.ts`), which the facts do not carry. A Node's word adds cordoning. Jobs, CronJobs, HPAs, ReplicaSets, Namespaces and volumes have no Go status fact at all.
- The word-to-role table (`WORDS` in `status.ts`) decides which words are `error` or `attention`; `assess.ts` (`byRole`) turns exactly those two roles into the overview's failing list. So "what is an error" has one table in the UI, and the Go assessor has its own rules for five kinds.
- A table row in the window holds the record body only; facts do not reach the UI today (placements plan, "Fact columns": "Nothing: facts never reach the UI today"). A UI cell cannot read a Go fact until the placements fact-column path (U4) and the views `status` cell (V4) exist.
- The plan's C6 task says "status columns use the badge column". The badge is the `finding` cell (worst open finding), not the state word, so as written it does not cover a Running or CrashLoopBackOff column.

**Decision (C0's recommendation, adopted).** The working position is right about the end state and wrong about what exists. Confirmed: one place computes a resource's status, in the plugin's Go. Corrected in two points:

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

Joshua adopted the recommendation and not the smaller alternative (Go word, one UI role table), under which `status.ts` would have stayed at 55 lines as the only table and the pack would have read words, not roles.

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

## C2, the engine (PR 4)

What the engine of `backend/pkg/checks` (`engine.go`, `pass.go`, `scheduler.go`, `index.go`, `quarantine.go` and the in-memory ports of `memports`) does where the checks plan and the C2 brief leave it open. Each row says what the engine does and why. The rows are numbered R-1 to R-18 so that they do not collide with the brief's C2-1 to C2-16, with E1 to E14 or with S-1 to S-11. The numbers are measured as BASELINE.md says ("C2 measurements"): local approximation, 2-CPU container on Apple arm64, median of 5.

| # | Question | Decision, with the reason |
| --- | --- | --- |
| R-1 | Who judges an object that the adapter feeds, and what does the adapter's call do? | The goroutine that made the call judges it, and the call returns when the engine has recorded what it found. The adapter lends the objects for the call (PR 3a: the engine keeps no fact and no body after the call returns), so a queue of objects would keep them, and a queue of copies would hold what the 64 MiB row does not have room for. Blocking gives three things for nothing: events of one type apply in the order they were delivered, because the adapter cannot deliver the next before the last returns; a slow engine slows its source and not its memory; and the engine starts no goroutine for an event, so none is left at rest and the incremental path has no handoff (one changed object, one check: p95 1.8 µs). What the adapter must not do is hold a lock that reading an object takes while it calls the engine: `InputSink` says so |
| R-2 | What is a worker, and what is a turn? | A permit, not a goroutine. The engine holds `Options.Workers` permits (half the cores, at least 1 and at most 4), each with the buffers of one evaluation and one binding. A turn is one holding of a permit for at most 4,096 evaluations, each part of a check with `each` counting as one (a subject with a list of 256 parts is 256, so that what a turn holds, and what the store takes in one hold of its lock, does not depend on the lists of the subjects), and 4,096 subjects, so that a list of subjects nothing asks to judge does not hold one for long, then the permit goes to whoever waits: the waiters of events before the waiters of background work, and within a class round robin across connections, the waiters of one connection in the order they came. A connection with 20 objects to judge waits at most one turn of another's list: a test holds the worker through the first turn of a list of 20 and shows a list of 4 on another connection done by the 8th evaluation of 24. 4,096 stays: 411, 388 and 399 ms for the full pass at turns of 1,024, 4,096 and 16,384 (BASELINE idea 6) |
| R-3 | What does the engine ask of the adapter beyond watching? | `Subjects` (the objects of a type as they are now, in batches that the adapter picks, lent for the visit) and `Schema` (the CEL declarations of the bodies of a type: nil for none, an error for not available). A check that turned on, a parameter that changed, a step of a clock and a new revision of a schema judge the objects again for a reason that is not their change, and the engine holds no object to judge: it asks. The alternative, asking the adapter to send the list again, would need the engine to judge an object that did not change, which the table says to skip |
| R-4 | What does the engine keep of an object, and how does a scan avoid undoing a change? | The digest of its key (128 bits from two hashes with seeds of their own), the version of its facts, the digest of its body revision, the number of the list that last named it and the epoch of its last judged change: 40 bytes in a map, and no key, fact or body. 100,000 subjects and the 200 compiled checks of the benchmark hold 10.9 MiB with no finding and 13.8 MiB with 5,070 (114 and 145 bytes for each subject), about a fifth of the 64 MiB row. A scan, which reads the adapter and not an event, judges an object only if the table holds the same version and body revision: an object that changed after the scan listed it is left to the change. An event judges the checks that exist when it takes the lock of the type, so that a result worked out from an older state of an object is never recorded after a newer one. A check that is turned off, replaced or quarantined waits for the turns that are recording what they found, so that none of them records a result of it after its findings were withdrawn or marked |
| R-5 | Which checks judge an object again? | The ones that read what changed. A new version of the facts: the checks that read a fact. A new body revision: the checks that need the body. A check that reads neither is judged when the object is new and when it is scanned, because nothing about the object can change what it says. A new object: every check. A check that is newer than the last change of the object that was judged (the connection counts an epoch each time a check is made, or is asked to judge every object again) also judges the object at its next change, whatever the change is: the scan that lists the objects for a new check skips an object that changed after the listing, so without this the check would never judge it. The fuzz test found this one, with a new severity that a body check never applied to an object whose facts changed. The checks of a type are the ones whose target covers it, and a type with no check that is on is not observed |
| R-6 | What does a relist do? (BASELINE idea 7) | `Reset` marks the findings of the type stale (cause `relist`) and the next `Snapshot` is the pass that settles them. It judges the objects that are new or changed, and the unchanged ones that have a finding with the relist mark, which is the only way to confirm a finding: an evaluation. Every other object is left as it is. What the list does not name is gone, after the whole list was judged, and a part of a list resolves nothing. 1% of 50,000 objects changed makes 13,800 evaluations of the 1,000,000 of a full pass (24 ms), because the work is the changes and the open findings, not the population. A `Snapshot` with no `Reset` before it is the same diff with no stale marks, and a type that is listed for the first time starts its coverage over |
| R-7 | How is a pass budgeted? | In CEL cost units, never in time: a check may spend `PassBudget` = 1,000 units for each subject a pass covers on average, so one heavy subject among light ones does not stop it, and a check that spends the whole budget skips the rest of the pass, which coverage counts. A pass is a list or a scan; a batch of events is held to the limit of one evaluation only, as the brief says. **Calibration.** A unit costs 103 ns on a light predicate (8 units, 826 ns) and 47.9 ns on a heavy one (99,378 units, 4.76 ms), in the 2-CPU container (a quieter run measured 78.6 and 42.1 ns). The plan's 50 ms for each 1,000 subjects is 50 µs for a subject, which is 484 to 1,187 units across those figures: 1,000 is the round number inside. The cost of a light predicate is mostly the fixed cost of an evaluation, so the heavy figure is the one the budget is about, and 1,000 units are 42 to 48 µs there |
| R-8 | What is a breach, and when does a check stop? | An evaluation that a limit stopped (the cost limit, the memory limit, an `each` list longer than 256) is one breach, and so is a pass that ended over its budget with no such stop: a stop that took the budget with it is one breach and not two. Three in 10 minutes of the injected clock quarantine the check on that connection. The breaches of a pass are counted when the pass ends, and those of a batch of events when it ends, so every object of a pass is judged by the check before it stops, and the findings do not depend on the order. A check that holds more than 5,000 findings on a connection is stopped at the end of the turn that passed it: a check can pass the cap by the findings of one turn (5,120 with turns of 1,024, and the same for a check with parts, which count in the turn: R-2). The findings of the checks of one plugin together are bounded as well: R-18. A quarantined check keeps its findings, stale (`over-budget`), and `Reenable` judges its objects again; a check that is still over the cap or the budget is stopped again |
| R-9 | What does loading a pack again do to what runs? | A check that is the same as the one the plugin had is that one, with its compiled programs, so a plugin that loads its pack again changes nothing: no evaluation. A check that changed is a new run: it is judged again on the objects the engine knows, its breaches are forgotten and its quarantine ends. A new major version withdraws the findings of the old one (other fingerprints), and a check that is gone, or that is turned off, withdraws its findings. A run that is replaced or turned off stops first and the engine then waits for the turns that are under way, which judge no further object with it: turning a plugin off waits for the evaluation a turn is in, with the locks of the plugin manager held, and not for the rest of the turn |
| R-10 | What wakes the engine? | One timer at a time, on the injected clock, for the earliest of the end of the next suppression and the next step of any check that reads the clock. A timer that fires does what is due, and arms the next; nothing is armed when nothing is due, and no goroutine runs at rest (the test counts goroutines before and after 60 seconds). A step that the engine slept through is one tick, judged at the time it wakes: `now` is the clock rounded down, so the judgments of every missed step are the one that a fresh engine would make. A tick judges the clock checks of that step on the objects the engine knows, as a pass over each type |
| R-11 | How are the settings read? | `Check(connection, info)` for each check of the connection's provider, `Suppressions(connection)` and `Watch`. A change is told by a call that returns at once, and a goroutine reads the settings, one connection at a time, so a settings store that calls from under its lock is safe and a burst of changes is one read. An error leaves the run a check had, and a check that never had one is not run; a parameter value that does not bind does the same. A severity that `check.ValidSeverity` refuses is not applied. The defaults of the host (stable on, incubating off, sandbox in developer mode) are the answer of the port, which `memports.Settings` follows |
| R-12 | What does `Evaluate` do? | It judges one subject now with every check that runs on its connection and targets its type, records it like any evaluation, and returns the evaluations. It does not touch the table: the adapter's next event for the object judges it as any other. The connection must be observed |
| R-13 | The facts prefilter (BASELINE idea 2): kept? | Kept. A check whose predicate has at its top level, joined by `&&`, an equality of one fact with a text, a membership of one fact in a list of texts, or the presence of a fact, is decided without CEL for a subject whose fact is a text that fails the test, or whose fact is absent for a presence test: the result is clear, which CEL gives for a conjunction with a false conjunct, errors in the others included. It runs after the check for required facts, so an absent required fact is still unknown, and it leaves every other case to CEL. 373,290 of the 1,000,000 evaluations of the full pass are decided this way; 609 ms against 859 ms (one worker) and 388 against 528 ms (two) with it off, which is written as `(predicate) == true`, a predicate that says the same and has no anchor, so "off" carries one comparison more than "on" (about 4%); one changed object with 10 checks, p95 14.6 against 17.2 µs. A test compares the prefilter with the program for 11 predicates and every combination of a text, another text, a number and an absent fact. A prefiltered evaluation spends no cost units |
| R-14 | Cost tracking off for checks that are statically bounded (BASELINE idea 4): adopted? | No. The program with the options of the profile costs 745 ns and 9 allocations, with tracking and no memory limit 379 ns, with none 99 ns and none (`BenchmarkEvaluate`), and a profile of the full pass puts about a third of its CPU in the tracker and the memory limit. The pass takes 388 ms for 50,000 objects (target 2 s) and 820 ms for 100,000 on two workers (target 5 s) with them, so the full pass does not need it. A unit has to mean the same for every check for the 1,000 of R-7 to mean anything, and the checks that would be bounded are not known until C6 writes the packs: the static estimate of `self.facts` reads needs size hints for facts that the engine would have to supply. Revisit if the packs of C6 miss a row |
| R-15 | Why did two workers give 1.57 times one? (BASELINE idea 5) | Measured at one and two workers only, the container has two CPUs: 609 and 388 ms for 50,000 objects, 1,253 and 820 ms for 100,000, 859 and 528 ms with the prefilter off. The C0 stand-in gave 1.5 times. The engine makes 9.07 allocations and 303 bytes for each evaluation with the prefilter and 13.6 and 441 without, and the collector shares the two CPUs with the workers: allocation is still the likely limit [INFERENCE: no `GOGC=off` run was made]. The passes of different types run on different workers; the passes over one type are sequential, so that a budget that stops a check does so at the same object for any number of workers |
| R-16 | What does the engine tell about itself? | `Evaluations` (judgments made, whether or not CEL ran), `Prefiltered` (of those, decided by an anchor) and `Stats` (the store's counts and the depth of the queue in front of the sink, which is 0 once the sink has been told: BenchmarkMemory reports it). They are what the idle test and the benchmarks read; nothing polls them. `Flush` waits for the scans and settings reads that are running and for the sink |
| R-17 | In what order does `Close` stop? | It marks the engine closed, which ends every wait for a worker and every timer; stops the settings watch and the adapters; waits for the calls and scans that are inside; and then closes the store, so the sink hears everything that was recorded. Nothing runs afterwards, which the tests check by running the engine in a bubble of `testing/synctest`, where a goroutine left behind fails the test |
| R-18 | What may one plugin make the store hold? | At most `MaxPluginFindings` (20,000: the cap of four checks) live findings on one connection, for the checks of one owner, a plugin or `user`. A plugin names as many objects as it likes, every check it ships can fire on each of them, and a check with `each` on each of 256 parts of each. Resolved findings take none of this room (changed in C3: with it, a source that makes and deletes objects stopped honest checks). They have their own bound: at most `MaxResolved` (2,000) of a connection, the one resolved longest ago dropped first, never longer than `Retention`, and without their evidence. The store refuses the finding that would become live past the bound, a new one or a resolved one that fires again (it confirms what is live, which takes no room) and notes the plugin; the engine takes the note after the turn (`Store.Refused`) and quarantines every check of the plugin on the connection, with the cause `budget`: which of them to stop would be arbitrary, and a half of their findings would say nothing true. Their findings stay, stale (`over-budget`), until `Reenable` or until the connection goes; a check that is turned back on while the store is still full is stopped again at its next turn that fires. `Options.PluginFindings` sets another bound, as `Options.Turn` does another turn, for tests. The plugin manager admits at most 256 checks of a plugin across its packs (a pack that would pass it is refused whole, as one that does not parse is), so that the checks that judge one subject are bounded too |

## S9: the binding port

| # | Question | Decision, with the reason |
| --- | --- | --- |
| S9-1 | Who adds the port that answers bindings? | S9 adds `checks.Bindings` and C7 adds its four kinds behind the same one: one port. `Kinds()` decides what loads. With no port, or a kind it does not name, the check is refused as before. The host passes one that answers `metric` and `events` |
| - | When is a binding read? | The engine holds its turn lock and its type lock while it evaluates, so the port answers from memory and calls nothing. It never asks on its own: `Reads` says what the running checks ask for, the adapter fetches it, and `Rejudge` judges the named checks again as background work |
| - | How does the adapter hear that `Reads` changed? | `Changed(connection)`: the runs of the connection changed, one was quarantined or let go, a type was first seen or withdrawn, its facts changed or its objects turned out to be sensitive, or the connection was forgotten. Without the first sight of a type an adapter that started before the objects arrived would read nothing until its next round. A change of a plugin's credential bindings is not one of them: the signals hub hears of that |
| - | What does `Reads` leave out? | What no evaluation would ask: a quarantined check, a type whose facts refuse the check, a type with sensitive objects for a check whose target is a pattern, and a binding that cannot be read whatever the subject is. An adapter's budget is not spent on them |
| - | What judges an object with a binding again? | A new version of it, as for a check that reads a fact: another object under the same key may have another answer |
| - | What if a person's window is over the most a binding may look back? | It is refused when it is saved: who saves params asks `Engine.ValidateParams` first, which holds them to the loaded declaration and says why in words. Nothing saves params yet; C4's settings screen is the first. The engine still does not take a stored window that is too long, as for a value that does not bind (R-11): every evaluation would be over budget and three would quarantine the check |
| - | What is a binding that cannot be answered? | An unknown with its reason: a live finding goes stale and is never resolved. `over-budget` counts as a breach of the check, so an adapter uses it only for a limit the check itself passed |
| S9-2 | As whom are background reads made? | As the host (checks question 19) |
| S9-3 | Which connections does the host read? | Only connected ones, through one wrapper on the hub's policy, which the hub asks on every path: a second rule in the check code would miss extra sources. The host's own connection of a built-in source counts while its plugin serves signals |
| S9-4 | How are values read? **(overrule)** | In rounds of plain reads, not as interests of the poller: every round is computed from scratch, and no standing share of its interests is held |
| S9-5 | How often? | A round every 60 s. A check has no cadence of its own. A signal whose `MinInterval` is longer is read that seldom |
| S9-6 | How old may a value be? **(overrule)** | A read, and the last sample of a window, two cadences; the sample of a current value three, as a source may date it at the start of its period. One missed round must not flap |
| S9-7 | What may checks take of the hub? **(overrule)** | At most 48 reads of values a round (12,288 subjects), 2 calls in flight and 1 read start a second. The hub starts at most 4 calls a second for everyone |
| S9-8 | What happens past the budget? | The first subjects by key are read and the rest are named `over-limit`. A large cluster is checked in part, not refused |
| S9-9 | May a signal read answer `over-budget`? | No. The engine counts it as a breach, and one noisy object would quarantine the check |
| S9-10 | Where do events come from? | One live session for each events signal of a connection: a rows read is of one subject |
| S9-11 | What is a list of events that may have gaps? | Unknown. A clear from a partial list is not proven |
| S9-12 | What does a check read of an event's text? | The message and the reason redacted, then cut to 4 KiB. A finding keeps and shows them |
| S9-13 | Is a saved extra source used by checks? **(overrule)** | When it is connected. A person said that reads of this connection may also be answered by that provider |
| S9-14 | Is there a new setting? **(overrule)** | No. "Run checks in the background", off for a connection and off for a check cover signal reads |
| S9-15 | What is kept on disk? | Nothing: readings and events are read again after a restart |
| - | When is a list of events dated? | A judgement of a check of events alone rests on the last round that found its list whole, and is unproven before one. A list that a session's report makes whole brings the next round forward, to no sooner than 10 s after the last, and so does a retirement that names a saved source that was away |
| - | When may a saved source be left out of a list? | While it is connected, one whose plugin serves no signals: it has none to report. While it is away, only one whose catalog was seen in this run, while it was connected both when the round was planned and when it answered, described whole, with no live events signal, selected or alternative. Any other source that is away is waited for, whether it was never seen, its description failed or its plugin served no signals: its silence clears nothing |

### Limits

- A round reads values of 12,288 subjects, over every connection.
- At most 32 sessions of events at once, and 4 events signals for a connection.
- A connection keeps 10,000 events or 16 MiB of them, for an hour. A list whose window reaches a dropped event is unknown.
- A list of more than 256 events for one object is unknown.
- The count of an event is the source's own total.
- `rate` is the slope between the first and the last point of the window. It does not correct for a counter that started again, and says nothing where the last point is under the first.
- `min`, `max` and `avg` see a grid of at most 32 points.
- An extra source reaches a check only where a person saved it for the connection and it is connected.

## C3: checks on every connection

The rows C3-1 to C3-16 are the phase's decisions. The ones after them were decided while it was built. Those marked **(overrule)** are the ones a person may want to change.

| # | Decision | Reason |
| --- | --- | --- |
| C3-1 | The engine has its own followers. The input the graph history lent it is gone **(overrule)** | Checks must run without history, on types with no relationship. Two inputs would be two sets of findings |
| C3-2 | Background checks run as the host on connected connections | Plan question 19 |
| C3-3 | Checking is on by default for every connected connection; one core setting turns it off **(overrule)** | Plan question 3. One switch must exist before the per-connection switches of C4 |
| C3-4 | A check runs on its own plugin's connections, and on another plugin's only for the types that plugin lends to it, and only over what that plugin's and the person's checks already read: it opens no source of its own (XT5) | Plugins may share a provider name, so a name alone reads nothing |
| C3-5 | A type with no source of updates is not checked | A one-time list cannot be confirmed or resolved later |
| C3-6 | A wildcard never reads a sensitive type **(overrule)** | A background read of secrets should be asked for by name |
| C3-7 | Checks have no session limit of their own: a `*` check opens one session for each type it matches **(overrule)** | Background reads have an allowance of their own, so they take nothing from windows. PR 4 dropped the limit of 32 and the order of types |
| C3-8 | A partial listing is judged for what it names, and nothing resolves because it is not named: such a finding is stale until a whole list. A member that the source says was removed resolves as ever **(overrule)** | A credential that lists part of a type proves what it lists and nothing of the rest |
| C3-9 | Sensitive values are replaced before evaluation, not filtered after | Evidence cannot be traced to the field it came from |
| C3-10 | No full schema, no body | Without it the host cannot know what is sensitive |
| C3-11 | A clock steps at most once a minute **(overrule)** | A 1 s clock on 50,000 objects never rests. A floor slows a check and refuses nothing |
| C3-12 | Resolved findings have their own cap of 2,000, no evidence, and are outside the plugin budget | Counted there, churn stopped honest checks |
| C3-13 | A stopped connection keeps nothing | It holds no subject to confirm. C9 records history |
| C3-14 | Settings that cannot be read mean off | Narrow is the safe side for a background read |
| C3-15 | The event carries a revision only | No ordering bookkeeping, no values on the event bus |
| C3-16 | No window write method and no export | Writes are confirmed host actions (C4). Export belongs to C9 |
| C3-17 | A body is read when every constraint the schema leaves unenforced can only narrow its values: `x-kubernetes-list-type`, `x-kubernetes-unions`, `x-kubernetes-validations` | The Pod schema a cluster serves is validated in part, so C3-10 as written read no Pod. These name, type and place nothing |
| C3-18 | A null member that the schema refuses is read as absent; a required one stays a refusal | Servers write one for a member that is not set |
| C3-19 | A type that withholds label values has no body (`withheld-labels`) | The label can be read in the body, and no host knows where |
| C3-20 | A schema is kept only once what it hides is withdrawn. Only a permanent refusal (`resourcecatalog.Permanent`) stops it being asked for, and withdraws | A withdrawal that was skipped is made by whoever takes the schema next |
| C3-21 | Under a floor, a clock that would step less than a floor after it starts waits for the boundary after. A changed object is judged at once | What starts a clock has just judged |
| C3-22 | A page of a browser is told no parameter values and no counts of evaluations or firings | The audit gateway serves a page of a browser, and the host cannot tell it from another |
| C3-23 | A cursor holds a long subject key as its hash and its start; a page also ends at 1 MiB | A key has no useful bound, and a cursor the service refuses hides every later finding |

### Limits

- A type that is polled is not checked.
- A listing that is not whole is not checked.
- The checks follow at most 48 types of a connection, as the history does: those that a check names first, then those that a pattern selects, by name. The others say `over-limit`.
- A type over a host limit (`over-limit`) is read again at the next reconnect, catalog revision, pack change or settings change.
- Resolved history ends with the connection.
- A pack with more than 256 checks for a plugin is refused whole.
- A body field that a check misspells is not found when the pack loads, where the type has no schema or an open one, which every Kubernetes type has.
- A null member declared only inside `anyOf` or `oneOf` keeps its null, so that body is refused.

## C1: the check SDK

C1 moved the pack format, the validator, the CEL profile and the evaluator into `plugin-sdk`, and added `checktest` and the sample pack. The C1 brief numbered its decisions C1-1 to C1-14. Joshua answered its six open questions on Dec 22; those rows are **Decided**. The others are **Proposed**.

| # | Question | Answer | Mark |
| --- | --- | --- | --- |
| C1-1 | Where does the evaluator live? | In the SDK: `pkg/celprofile` and `pkg/check/eval`. The host engine keeps the index, passes, scheduler, findings, coverage, quarantine, sink and ports. `pkg/check` holds no CEL | Decided (question 1) |
| C1-2 | How are the rules split? | `check.Validate` holds every rule that needs no CEL; `eval.Compile` runs it first and adds the CEL rules. `check.Issue` replaces the host's `LoadError`. Every issue is returned, in pack, check and field order, capped at 64 and a count of the rest | Proposed |
| C1-3 | The cel-go fork for plugin authors | `checktest.Run` refuses to run without the fork and prints the `replace` line. Go does not inherit a dependency's `replace`, so a plugin adds it to its own `go.mod` | Decided (question 2) |
| C1-4 | How does `checktest` type `self.body`? | As `dyn`. A host finds a misspelt body field only where it compiles with the schema of the body; for a type without one, and in the graph today, it is not found at load | Decided (question 3) |
| C1-5 | Binding declarations and value shapes | `related` (at most 3 hops, 250 nodes), `history` (at most 1,000 versions), `metric` (window at most 1 h), `events` (at most 1 h and 256 events), `findings`, `detector`, with the values of `eval.BindingValue`. S9 and C7 produce them | Proposed |
| C1-6 | Detectors | All of it moves to C7. C1 defines the `detector` binding and lets `checktest` give fixture values | Decided (question 4) |
| C1-7 | Typed facts (`host/check-facts@1`) | `self.facts` is typed by the resource type: the host facts and `ResourceType.Facts`. A fact the type does not declare is a compile issue for that type: the check is skipped there and coverage names the fact once. A declared fact that a subject lacks stays `missing` | Decided (question 6) |
| C1-8 | `uses` vocabulary | `host/check-pack@1`, `host/check-facts@1` and `host/action@1`, computed by `eval.Uses`, never stored in a pack | Proposed |
| C1-9 | What may a fix call? | A plugin action, or a host action `omniview/<area>.<verb>.v<major>` | Decided (question 5) |
| C1-10 | Bounds `Validate` adds | The check id is `<owner>/<name>` of at most 128 bytes, the name `^[a-z0-9][a-z0-9.-]*$`; the version at most 32 bytes; a fix id a plain name of at most 128 bytes. These are the bounds of the action journal (`graphhistory.ActionOrigin`), so a valid pack makes no origin it refuses. Title 1 to 128 bytes, description at most 2,048, message at most 512, class at most 128 | Proposed |
| C1-11 | `explains`, `same_as`, levels | An `explains` class matches a check of the set; `same_as` may name any well-formed class. No cause cycle, and no check reads the findings of a check that reads findings | Proposed |
| C1-12 | Fixture format | One YAML document a fixture: types, `now`, params, subjects, expectations. The subject key is `check.DurableSubjectKey`, so fingerprints are stable | Proposed |
| C1-13 | Where do pack limits live? | `check.MaxPackBytes`, `MaxChecksPerPack`, `MaxPackDepth`, `MaxPackChildren` | Proposed |
| C1-14 | Where do the sample pack's checks point? | At the neutral provider `example`, with the types declared in the fixtures | Proposed |

### Where the SDK differs from the host engine of C2

| Rule | What it is now |
| --- | --- |
| A check with `bind` | Refused by the host at load, `unsupported binding kind <kind>`, for each kind that the engine's port does not answer (S9, the binding port). It holds no id. The SDK compiles it |
| Checks owned by `user` in a plugin's packs | The host's rule is kept: it compiles them with owner `user`. The SDK's rule is that the owner of an id is the caller's owner. The plugin reader refuses them |
| Format rules (C1-9 to C1-11) and pack bounds | Refuse at load. A rule that is newer than the member it holds is advice (`AuthorOnly`): the check of an installed plugin loads |
| Pack decode | A null param, a binding of no one kind, an integer written with a fraction and `rollback.none` written as `yes`, `on`, `off` or `n` are refused |
| CEL library | The profile and `ToCEL` refuse to run without the cel-go fork. `celprofile.ProgramOptions` returns an error |
| Issue text | No free text of the pack. A fact name that fits the grammar of a name may be quoted; a name of a map the pack chose is `*`, a check with an ill-formed id is its position, and a CEL problem is a fixed sentence with its position |
| `self` | Read only as `self.facts` or `self.body` |
| Params | Integers are exact when an int64 holds them; other numbers are read as before. Override errors hold no text. `Params` belong to the check that bound them. More overrides than params, or one over 1 MiB, is refused unread |
| Undeclared fact | Refuses the check for the type, including `has(self.facts.x) ? self.facts.x : true`, which fired before. A fix that reads one is disabled. A declared fact used as another kind is advice only |
| Fix and rollback params | Compiled. A broken one disables its fix and is advice |
| What a fix may read | The host offers a fix only when what its params read is told and none of it may be a secret. **A param that reads a binding other than a metric is never offered**: related objects, history, events and findings are text of their own that the host does not look through. Also withheld: a name the walk cannot follow; a secret name in a path or a fact name; a member name that stands for `*`; a member whose name ends in `name`, `key` or `type` (in any case) and holds a secret name, on an object of 3 members or fewer, or one of which a member ending in `value`, `values`, `valueFrom`, `val`, `data`, `content`, `contents`, `default`, `current`, `text`, `string`, `literal`, `secret`, `payload` or `body` (as a word of its own: `stringData`, not `metadata`) is read (read whole, or under a key the walk cannot name: has one); where such a value is read, any one-word text beside it that is a secret name, whatever its member is called; a list that holds a one-word secret name (a path, and a flag with `=`, do not count); anything read (a fact too) that holds a secret name, or that redaction would change, also inside a JSON document or base64 in a string (two deep at most; a document that cannot be decoded is withheld); and a walk over 10,000 values or 1 MiB of strings. A fact that the object does not have reads as nothing. The one exception: `metadata.name` of the object itself does not guard the other members of `metadata`, when a path goes through it and it has no `value`. Read a narrow field rather than a whole `spec` |
| What a fix may read: the accepted limits | A value whose name stands somewhere else, in a neighbouring object or in a parallel list (`names[i]` beside `values[i]`), is not recognised as a secret by its name. Nor is one in an object of 4 or more members that sits under a member of another name, in a command text with spaces, in a pair inside YAML text, or a bare secret under an ordinary name. Only its shape can withhold it |
| What a fix may read: for authors | `list.filter(...)[0]` and the last index of a list read the whole list, so one secret anywhere in it withholds the fix. Use `each`, which reads the one element. A binding other than a metric withholds: both `restore-limit` fixes of the SDK packs read a `history` binding and are never offered, which is to be decided before C7 |
| A binding named as a CEL type | Not declared, so the name keeps its meaning; advice |
| Bindings without a reader | Bindings are read only where the verdict needs them (SDK v0.81.1): a predicate that is false whatever they hold is clear, one the anchor prefilter decides included. Where they are read, one that no expression of the verdict names is skipped and one that is named is `unavailable` |
| Sensitive subject | An `each` key read from the subject is `forbidden`, and no part is emitted |
| Escaping | Literal message text, values a message quotes and fact names in details have control, format and line separator characters written as `\uXXXX`, joiners of emoji and Persian text included. Evidence keeps the value |
| Body | One over the protocol's value limits is `over-budget`; a malformed one is `invalid` |
| Last `each` element over the cost limit | The whole list is unknown; it fired before |
| Context that ended | An error and no result |
| `bytes` evidence over the cap | Refused by its length, before the text is built |
| `Redactor` | A nil one withholds everything. The host's `ErrWithheld` is handed to the evaluator as `eval.ErrWithheld` |
| Cross-plugin ids, reuse on reload | The engine's own, not the SDK's: a taken id is refused, and an unchanged check keeps its programs |

### Rules for a host of the evaluator

- Bind `Params` and compile `Program` from the same `*eval.Check`, and bind again on reload.
- One `Evaluator` for each worker. A `Redactor` that they share is safe for concurrent use. Programs are shared.
- Evidence and `Part.Name` are raw data of the subject. Storage does not escape them; whoever draws them does.
- Offer no fix that `Program.DisabledFixes` names.
- Skip a check for a type whose facts refuse it, say so once, and leave the check and the plugin's other checks alone. Its findings on the type are stale, not resolved.
- A new limit never makes a host refuse an installed plugin.

### What C1 leaves

| Follow-up | Where |
| --- | --- |
| Programs multiply by distinct fact declarations (8.5 KB each, about 100 MB at the limits): share the program and cache only the refusal and advice for each facts key | SDK |
| A finding keeps the reasons of its `explains` filled, as its last firing gave them; the linker fills a link from them | C7 |
| The pack decoder rounds `9007199254740993.0` | SDK |
| `eval.Request.Fired` has no cap | SDK |
| `FactReader` cannot say that an input is withheld | SDK |
| The port answers no `related`, `history`, `findings` or `detector` binding. A `related` binding that only `explains` names loads all the same: no evaluation reads it, `checks/causes` does, to link findings; `sdk_parity_test.go` lists the fixtures that wait for one | C7 |
| `CoverageRow.Refused` has no surface yet | C4 |
| Cross-check links (`eval.DeclaredLinks`) are not called by the host | C7 |

## C4: problems

The rows C4-1 to C4-10 are the phase's decisions. Those marked **(overrule)** are the ones a person may want to change. Each is **Proposed** until Joshua overrules it.

| # | Decision | Reason |
| --- | --- | --- |
| C4-1 | One host action lane, used by C4, C5 and C8 | A lane per action repeats admission, question and record |
| C4-2 | Every change of check state asks in the consent window **(overrule)** | A plugin page could otherwise hide a security finding |
| C4-3 | The list of problems holds no evidence; the sheet asks `checks.Service` | One copy, one redaction rule |
| C4-4 | Events carry a revision only | As C3-15 |
| C4-5 | Three producers stay in the window | Their facts exist only there |
| C4-6 | Search compiles to Go, with no CEL profile for problem filters **(overrule)** | The keys are closed. A CEL program over 20,000 rows buys nothing |
| C4-7 | Two connections, two rows | A finding is what one connection could confirm |
| C4-8 | Facts are for visual rules and U4 only | A rule reads the worst finding of an object and how many it has |
| C4-9 | A cooldown of 60 s; flapping after 3 open and clear cycles in 10 minutes, the cooldown doubling up to 10 minutes | Decision 16. The hand run on a real cluster confirms them or changes them |
| C4-10 | A snooze is one record for one person | Decision 18 |

Residual risks. A plugin page can raise a consent question and never answer it. It can publish a `window:*` row that names another plugin, as it can already draw what it likes. It can read findings and evidence through the bound methods until there are permissions.

## C5: fixes

The rows C5-1 to C5-12 are the phase's decisions, **Proposed** in the same sense.

| # | Decision | Reason |
| --- | --- | --- |
| C5-1 | A fix needs a dry run and a revision that the plugin enforces **(overrule)** | "A fix acts on what was previewed" cannot be true without both |
| C5-2 | The revision is opaque and the plugin's | Only the plugin can check it atomically with the write |
| C5-3 | The pin is that of the preview the consent window shows, not of the sheet's | That is the preview a person approves. No preview is held |
| C5-4 | A fix calls only an action on one object, on `self`, of the check's own plugin, or of the connection's plugin where the check's type is lent for update and the action is named (XT5, below) | No binding reaches another object before C7 |
| C5-5 | Offers are computed when asked | Nothing to invalidate |
| C5-6 | A verification needs a positive proof that the type is read | No entry of coverage is no proof |
| C5-7 | `gone` is an outcome of its own **(overrule)** | A deleted object did not pass a check |
| C5-8 | An unknown outcome is verified | The write may have happened |
| C5-9 | The ledger of runs is in memory: a restart loses the history of fixes and the offers to roll back **(overrule)** | Findings are in memory too. C9 records history |
| C5-10 | A rollback is what the pack declares, and nothing else | The values before are not an action's params |
| C5-11 | A retry of a fix or rollback run is refused | It has no fence. Run it again from the finding |
| C5-12 | Verification waits 5 minutes unless the fix says otherwise, at most 1 hour | An entry of the ledger must end |
| C5-13 | One question fixes at most 64 findings of one check on one connection, where the action says `bulk` and does not destroy | It is the road of an action on chosen objects; what destroys is asked with what depends on its object, one at a time |
| C5-14 | After the yes each fix is made and previewed again: where anything differs the person is asked again, at most 3 times. Each write is its own run, verified and rolled back alone | The yes is to what was listed |
| C5-15 | A finding that another person cleared, or whose object went, before its write is "already done" or "gone": nothing is written for it and the run does not fail for it | Nothing is left to fix |

Bounds: 256 runs remembered and 32 under way for a connection, each under 64 KiB; one timer; a revision of at most 256 bytes; a value of a param at most 4 KiB and the params of a call 16 KiB. A preview is one dry run; an approved apply is two dry runs and one write; offers ask for no dry run; an apply that is refused before the question writes nothing (`plugin/resource/check_journey_test.go`).

Limits.

- A restart loses the history of fixes and the offers to roll back.
- Evidence that changes at every evaluation is not part of an offer's identity, but a param made of it is: keep the values a fix is made of stable.
- A param derived from a withheld place, but without the mark of a withheld value in it, is not detected.
- The object the host judged can be older than the one the plugin previews. The question shows the plugin's preview.
- A rollback is not verified: the check may fire again after it.

### Failed and stuck runs in Problems

- A run that failed, whose outcome is unknown or that the producer says is stalled is a row of source `actions`. The host keeps no clock of its own for "stuck".
- An outcome that is not known is said as such, never as a failure.
- The run of a fix or a rollback is linked under its finding, so that the two count once; it is a row of its own while the finding is snoozed or gone.
- Runs that ended before the first listing of a start are history and no problem.

### The projected re-check

The preview of a fix says what the checks would say after it: the host applies the changes of the dry run to a copy of the body it holds, judges that, and records nothing. It says that the finding would clear or still fire, and names the checks of the type that would come to fire. It never holds back or lets through a run.

Nothing is said where the check reads a fact, a clock or a binding, or not the body; the type is sensitive; the check is one of a plugin the type is lent to; the dry run has a warning, a blocker or a redacted value; a change does not fit the body the host holds, holds a null, or would make a list longer or shorter. A check whose predicate reads the status of the object is not named as one that would open: a controller writes it after the change, which no dry run shows. The finding's own check, if it reads the status, is judged on the status as it is.

The list's bound of 32 MiB for 20,000 open records holds for records that hold little more than their names (27.5 MiB). Records like a check's finding take 45.3 MiB; holding them within it needs another shape of the record, which is not built (BASELINE.md, "C4 and C5 measurements").

## XT5: a fix of another plugin's check

A check that runs on a type lent to its plugin may offer a fix that runs an action of the connection's plugin on the object. The plugin of the check suggests; the connection's plugin runs its own action, with its dry run, its revision and the person's yes.

- It is offered only where the loan holds the read and `update` of the type **and** the connection's plugin names the action in `exports.connections.actions`, as the manifests are now. A loan to read leads to no write. An action can do more than change the one object, so the loan alone is not enough. The fence of an apply and a rollback ask again, and an apply asks once more after the last dry run.
- Not an action that is destructive, is planned over chosen objects, runs on a borrowed connection, or has no dry run or revision.
- The question names the plugin that suggests the run, and shows whole every value it runs with.
- The connection's plugin sees a dry run and a write of its own action. It is not told of the check or the finding, and the other plugin is told nothing.
