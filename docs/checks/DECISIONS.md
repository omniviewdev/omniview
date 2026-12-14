# Checks decisions (phase C0)

This page records the answers to the open questions of the checks and fixes plan, so every phase C1 to C10 uses the same ones. Every answer carries one of three marks:

- **Decided**: Joshua made the call. Phases follow it and do not reopen it.
- **Proposed**: the plan's own answer. Phases use it until Joshua overrules it, and each pull request that relies on one says so in its description (plan rule 6).
- **Raised by C0**: a question found while writing the baseline. It has a proposed answer and waits for Joshua.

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
| 10 | One severity scale: the signals frame's severity is the one log and event scale, and placements' `Severity` is a drawing type mapped onto it | Applies to findings. See D-Q25 below for the one point this leaves open |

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

The brief names Joshua's Dec 12 "Add all ten" decision for the Problems additions. The text of that message is not in the plan, the cross-plan doc or the briefs, and a search of the local session archive did not find it. The plan's section "The problems system" has exactly ten parts, and I read "all ten" as those ten parts [INFERENCE]:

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

If Joshua meant a different list, only this paragraph and C4's scope change. The numbers inside these parts (2 hours, 60 seconds, 3 in 10 minutes, 30 minutes, 2 hops, 20 changes) are not part of "all ten" and stay proposed below.

### Answered in the plan

| Question | Answer |
| --- | --- |
| 13. Which SDK release carries the action model changes? | The next SDK minor after action P11 lands, with all six changes together, so plugins upgrade once. The plan marks this "Answered" and does not say it is Joshua's call, so it is recorded here as answered and not as decided |

### Decided in the plan's open questions

| Question | Answer | Date |
| --- | --- | --- |
| 21. Decisions D1 and D2 | Yes to both, as written in the table above (rows 1 and 2) | Dec 14, Joshua |
| 22. Which plan adds the graph history record kind for finding and group transitions? | No new record kind. C9 writes them as an `omniview/finding` population in the omniview host environment that graph G5b creates; graph G3 does not change | Dec 14, Joshua |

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
| 9 | Severity scale? | `error`, `warning`, `info`, as in the Problems panel; category and control mappings carry the rest. No numeric scores | C1, C4 | Interacts with decided item 10. See D-Q25 |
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

## Raised by C0 (proposed; waiting for Joshua)

| # | Question | Proposed answer | Why it comes up |
| --- | --- | --- | --- |
| D-Q23 | What exactly does the full-pass budget count? The plan says "50,000 objects under 2 s, 100,000 under 5 s, with 200 checks" | 200 checks installed, each evaluated only on objects of the type it targets, with a reference mix of about 20 checks per object. Under that reading today's CEL path takes 1.05 s at 50,000 and 2.11 s at 100,000 on one worker. Keep the 2 s and 5 s targets | Measured in BASELINE.md: 200 checks on every object take 7.3 s on two workers at 50,000 objects, so the target is not met under that reading. The plan does not say which reading it means |
| D-Q24 | What happens to the Kubernetes UI's state-word tables (`ui/src/kinds/status.ts`, `workload.ts`, the per-kind `row.ts`)? The plan's cleanup table names three copies of health logic, and this is a fourth | They stay as cell presentation of the status facts: a table row still draws its word and role. C6 deletes `assess.ts` (which decides what fails) and moves that decision to the pack; the words and roles are not re-decided in the pack. A pack check reads the status facts (K2), never the UI word | `assess.ts` builds on `byRole` of these tables, so deleting `assess.ts` without a rule here leaves two sources of "what is an error" |
| D-Q25 | Is a finding's stored severity the three-step `error`, `warning`, `info` (question 9) or the signals six-step scale (decided item 10)? | Findings and problems keep three steps. They map onto the one scale as the signals plan writes it: `fatal` and `error` become `error`, `info` stays `info`, and the six-step scale is what logs and events use. Nothing stores a second scale | Decided item 10 says one scale; question 9 was written before it. The signals plan already says "Problems keeps its three" and gives the mapping, so this reads as consistent, but the two answers are not stated together anywhere |
| D-Q26 | Which machine class are the budgets held to? The checks plan says a recent 8-core laptop; the G0 brief says one fixed CI runner class | The CI runner class, as the G0 brief says, once `docs/graph/budgets.md` names it. Until then every number carries the "local approximation, 2-CPU container on Apple arm64" label | The numbers in BASELINE.md cannot be compared to a runner class that is not named in the repository yet |

## Not decided here

- Plugin permission enforcement belongs to the permission plan. These answers add no permission check and no grant prompt.
- Anything that needs graph G0, G1, G2, G3, G5b or G7 to exist first (the hub, `backend/pkg/access`, the `omniview/finding` population) is a dependency, not a decision. BASELINE.md lists the rows that wait on `docs/graph/budgets.md`.
