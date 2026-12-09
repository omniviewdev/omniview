# FLK: navigation load flicker in the new UI

Plan: `.flicker-plan.md` in the worktree root. Worktree: `/Users/joshuapare/Repos/omniviewdev/worktrees/nav-load-flicker`, branch `fix/navigation-load-flicker` (base `c86be681e`). Plugin worktree: `/Users/joshuapare/Repos/omniviewdev/worktrees/k8s-nav-load-flicker` (base `b490aa9b`).

## M0: measurement harness and baseline

### Done

- `scripts/ui-next-pods/navigation.recorder.js`: `window.__flk`, the frame recorder (run-length encoded readings of the page: heading, tab slot, rows, skeleton, empty, error, stale, detail, header chip, footer busy status, pending text, every sidebar count, staged layer), the transport spy (Wails calls and events) and `step()` / `endStep()` (time zero is the first press or click, or key, the page gets, taken in the capture phase). With `window.__omniviewWKPerf` it marks `flk.<n>.<label>.click|title|rows|settled` and `flk.<n>.summary`.
- `scripts/ui-next-pods/navigation.mjs`: pure analysis. `timeToTitle`, `timeToRows`, `timeToSettled`, `holdFrames`, `blankFrames`, `skeletonFrames` / `Episodes` / `Flashes`, `countBlinks`, `indicatorFlashes`, `calls`, `events`, plus `emptyFrames` and `errorFrames` (not budgeted: whether they are a fault depends on the cluster). `aggregate`, `table`, `signatures` (the root causes a run shows), `idNames` (generated binding ids to names), `cpuSeconds`.
- `scripts/ui-next-pods/navigation.test.mjs` (`node --test`, 24 tests): each metric has a recording that has the defect and a control without it; the recorder runs on jsdom pages (visible slot, skeleton visible only when drawn, placeholder rows, chip, footer, counts, one step end to end, press before click).
- `scripts/ui-next-pods/navigation.check.mjs`: Playwright (Chromium) driver of S1 to S11 against the real host in server mode, `--out`, `--merge` (analyses several runs again as one baseline), Markdown tables and signatures. Not wired to CI (D8).
- `scripts/ui-next-pods/navigation.wkperf.js`: the recorder (embedded verbatim between markers; the test holds it equal) and scenarios S1, S2, S3, S9, S10 as an async function body for the native profiling build. Pointer scenarios (S6 to S8) are not in it.
- `ui-next/perf/perfMark.ts` (+ test): `perfMark(stage, detail?)` and `ProfiledWindow` (React `Profiler` id `window`, `react.commit {actualMs}`), both nothing outside the profiling build. `ui-next/main.tsx` wraps the window in `ProfiledWindow`.

### Checks run

- `node --test scripts/ui-next-pods/navigation.test.mjs`: 24 of 24.
- `pnpm exec vitest run ui-next/perf/perfMark.test.ts`: 6 of 6; both negative controls (the build guard in `perfMark`, the guard in `ProfiledWindow`) turn a test red.
- `pnpm exec tsc -p tsconfig.app.json --noEmit` and `tsconfig.test.json` (no error in `ui-next/perf`), `pnpm exec eslint ui-next/perf ui-next/main.tsx scripts/ui-next-pods/navigation*`, `node scripts/ci/probe-shards.mjs check`: clean.
- Shipped build has no recorder: `OMNIVIEW_UI=next vite build` holds no `react.commit`, no `__omniviewWKPerf` and no `__flk`; the same build with `OMNIVIEW_WKPERF=1` holds the first two. `scripts/ui-flavour.test.mjs` was NOT run (its first test needs a stable `pnpm build`).

### Baseline run

- Code under test: host `c86be681e` and plugin `b490aa9b` (`origin/feature/ui-next`), taken with `git archive` of each worktree's HEAD into `/tmp/flk/host-base` and `/tmp/flk/k8s-base` (no uncommitted change of any slice in either), packages and host rebuilt there (`PRODUCTION=true pnpm run build`, `go build -tags production,server,ui_next`), the plugin packaged with `hack/package.sh`. The recorder is the only addition, injected by the check. `origin/main` is now `f76df4e3`: the baseline is of the branch's base, which is what M1 compares against.
- Host: `scripts/ui-next-pods/host.sh start` (port 34115) with the plugin; the seam's fixture plugin `fixture-a-ok` (built by `ui-next/plugins/fixture/build.mjs`) copied into the state root for S5 and the host restarted.
- Cluster: local kind `kind-kind`, v1.34.0, 20 Pods, 7 Deployments, 8 ReplicaSets. A second kubeconfig context `flk-second` on the same cluster is S4's second connection. S11's churn is a two-Pod Deployment in a namespace `flk-churn` (created, rollout-restarted every 10 s, deleted).
- Browser: Playwright Chromium, 1440 x 900, response sizes read (spy clone on).
- `uptime` at each invocation (rule 27), a machine shared with other agents, so every timing below is an upper bound and a count of frames is the safer figure:
  - S1, S4 to S10: `21:30 up 8 days, 4:12, load averages: 25.03 34.18 37.06`
  - S2, S3: `21:40 up 8 days, 4:22, load averages: 43.83 36.60 37.07`
  - S11: `21:54 up 8 days, 4:35, load averages: 14.32 25.09 30.98`
- Files: `/tmp/flk/baseline.json` (numbers, per run and aggregated, signatures), `/tmp/flk/baseline.recordings.json` (every recording, 2.9 MB), `/tmp/flk/baseline.md` (the tables). Reproduce: `node scripts/ui-next-pods/navigation.check.mjs --scenarios all --out /tmp/flk/baseline.json` with `OMNIVIEW_CHECK_BASE_URL`, `OMNIVIEW_CHECK_KUBECONFIG`, `OMNIVIEW_CHECK_FIXTURE_RAIL="Seam Fixture"`, `OMNIVIEW_CHECK_PID_FILE`; `--merge a.json,b.json,c.json` joins invocations.
- Runs: 5 each for S1, S4 to S10; 3 for S2 and S3 (120 s idle each); 1 for S11 (300 s). Medians below; times are ms from the click, `blank`, `skeleton` and `hold` are animation frames.

### What the baseline shows

Every root cause the plan names shows. None is downgraded.

| Cause | Signature in the baseline |
|---|---|
| RC1 count blanks on open | S1: the count of the opened kind and of the kind left blanks for 2 to 3 frames in every step, 5 of 5 runs (step 1: Pods; step 2: Pods and Deployments; ...), then returns when the first reply lands |
| RC2 hide / leave blanks counts | S3: 1 to 2 labels blank on every tab reveal; S5: 29 labels blank when the Kubernetes tab is shown again |
| RC3 generation churn | S4 and S5 every return: 1 CheckConnection, 1 Catalog, 29 ResolveTarget, 29 Enumerate, 1 OpenSourceView, about 870 KB in, 29 count blinks, 10 blank frames; 75 calls a switch against the budget of 0 |
| RC4 linger | S2: Pods after 120 s opens a view again (OpenSourceView 1, Enumerate 2, 520 KB); S3: returning to tab A after the Overview (9 views) opens a view again in every cycle |
| RC6 refreshing | S1 steps 4 and 5, S3 reveals: the footer's busy status shows for under 100 ms (1 flash each) |
| RC7 indicators | the footer's "Refreshing…" shows for under 100 ms: S1 10 of 10 warm step runs, S3 9, S9 Back 5. The header chip "Loading" is drawn in S4 (every run) and S9 (the detail step), not as a flash under 100 ms there. A skeleton was seen in 3 runs for a single frame (S4 step 6, S4, S5): the 250 ms hold is crossed only by the slowest loads on this cluster. No pending text was seen |
| RC8 empty body | S1 and S10: 2 to 13 frames after the new heading with no row, skeleton, empty or error state. This is the placeholder table the kit holds hidden for 250 ms |
| RC5 first-commit rows | Partly: warm revisits (S1 steps 4 and 5) draw rows in the frame of the heading (`rows` = `title`, `blank` 0), but their count still blanks (RC1) and the footer refreshes (RC6). Frames of the first load are RC8's |

Other numbers:

- S1 warm steps (4 and 5): 5 and 3 calls (Enumerate, CloseSourceView, SaveState, Heartbeat) against a budget of 0; rows in the first frame after the heading.
- Titles are drawn 14 to 19 ms after the click in every scenario (one frame): `holdFrames` is 0 everywhere, as the plan says (no hold exists).
- S6 and S6' (a rest of 200 ms before the click, no prefetch yet): `timeToRows` 115 against 99 ms, no difference outside the load of the machine.
- S7: 0 calls in both sweeps (40 and 120 ms a row), as there is no prefetch.
- S8 (palette, Enter): 192 ms to rows, 11 blank frames; S9 (Pod detail 182 ms, 10 blank frames; Back 15 ms, 31 ms settled, 6 calls, 1 footer flash).
- S10: IngressClasses (no object, empty state) 2 blank frames, Pods 7, ConfigMaps 4; Pods rows at 135 ms.
- S11 (8 kinds opened, Home, 300 s under rollout churn): WebContent 2.35 % CPU, JS heap max 32 MB (end 21 MB), host 0.26 % CPU and 214 MB RSS, plugin 0.04 % and 158 MB, 0 Wails events a second reached the page (hidden pages hold no subscription), which is R-b's reference point.

### What was not measured, and why

- The kind load lab (about 1k Pods; the 5k profile): its containers are stopped here, so S10's large case is Pods at 20 objects. Skeleton frames are 0 everywhere because no load reached 250 ms; the skeleton fade, `skeletonFlashes` and the large-cold budget need a bigger cluster.
- S5's second plugin is the seam fixture (a page with a sidebar), not a plugin with a cluster of its own.
- The native app (WKWebView): no profiling build was made, so `navigation.wkperf.js` was checked for syntax and for the embedded recorder only, and `perfMark` marks were not seen on a timeline. React fires `Profiler` only in a development or profiling React build, so the profiling build must not be a production React build for `react.commit` to appear.
- S11 R-b on/off: the baseline has one configuration.

### Deviations from the plan

- Skeleton detection also reads `table[data-ov-loading] > tbody` (the placeholder rows): the table's own busy status is visually hidden, so the plan's `[role=status][aria-busy=true]` alone never sees the table's skeleton. Placeholder rows are not data rows.
- Time zero is the first `pointerdown` or `click` (a tab selects on the press).
- Pages of one heading in two tabs (S4) are told apart by the tab slot (`data-tab-id`).
- `countBlinks` remembers what each label last said before the click across a sidebar that is not on screen (S5).
- Added `emptyFrames`, `errorFrames`, `--merge`.
- `perfMark.ts` exports `ProfiledWindow` as well, so that `main.tsx` holds no build constant of its own.

### Dev tools

`scripts/ui-next-pods/navigation.*` (above); `/tmp/flk/run-baseline.sh` (the three invocations of this run; not in the repository).

### Backend catalog

- TANGENTIAL (plugin, `ResolveTarget` and `Enumerate`): a return across connections reads every sidebar count again, 29 ResolveTarget and 29 Enumerate in one burst (S4, S5), about 870 KB. Interim: the plan's R and K1 slices.

## M1: re-measure, tune, document

### How it was measured

- Paired runs, one host beside the other on the same kind cluster (`kind-kind`, 20 Pods, contexts `kind-kind` and `flk-second`, the seam's `fixture-a-ok` installed for S5), each scenario one run at a time, alternating which host goes first:
  - before: host `origin/main` 9e253fc44 (the branch's base after the rebase) with plugin b490aa9b, port 34115;
  - after: host e497418b2 (the branch with every slice) with plugin 7d51631d on vendor ebb2ca63 (re-vendored from e497418b2), port 34116.
- Runs: 5 of S1 and S4 to S10, 3 of S2 and S3, 2 of S11. Medians; times in ms from the click, `blank` and `hold` in animation frames. Load averages 13 to 39 over the runs (each file's `uptime`).
- The M1 fixes below landed after these runs (the D9 target, the eviction order, the hold marks): none of them changes what S1 to S11 do inside their windows; S7's eviction is measured apart.
- Files: `/tmp/flk/m1/{main,new}-all.{json,md}` (merged, analysed with the analysis as it is now), `/tmp/flk/run-m1.sh`, `/tmp/flk/pair.sh` (not in the repository).

### Before and after

| Case | Before | After | Budget (plan 4.3) |
|---|---|---|---|
| S1 first visits: Pods, Deployments, ReplicaSets | rows 215 / 50 / 48; blank 12 / 2 / 2; count blinks 1 / 2 / 2; calls 9 / 8 / 8 | rows 21 / 15 / 49; blank 0; blinks 0; hold 0 / 0 / 2; calls 1 / 1 / 5 (the first two are the Overview's lingering views) | cold: blinks 0, blank 0, no Catalog or CheckConnection: met |
| S1 warm revisits (steps 4, 5) | rows 15; blinks 1; footer "Refreshing…" flash 1; calls 5 / 3 | rows 15; blinks 0; flashes 0; calls 2 / 1 (`SaveState`, `Heartbeat`) | 0 data calls: met. `calls.total` 0: not met, the session save of every navigation |
| S2 Pods after 120 s idle | rows 115; blank 6; 7 calls (the view opened again), 45 events | rows 14; blank 0; 2 calls (`ListConnections` past its 30 s, `SaveState`), 0 events | met for data calls |
| S3 eight tab reveals | blinks 1 to 2; blank up to 1; footer flash on each tab A reveal, which opens its view again (9 calls, 58 events) | blinks 0; blank 0; flashes 0; 2 calls each (`binding.GetSnapshot`, `SaveState`); tab A after 120 s idle 3 | met for data calls |
| S4 six switches across connections | rows 166; blank 9; 29 blinks; 75 calls (CheckConnection, Catalog, 29 ResolveTarget, 29 Enumerate, OpenSourceView) | rows 13 to 15; blank 0; 0 blinks; 9 calls (scope values watch, connection metadata, session), no CheckConnection, Catalog, ResolveTarget or view | met |
| S5 back to the Kubernetes tab (3 times) | rows 167; blank 9; 29 blinks; 71 calls | rows 13 to 14; blank 0; 0 blinks; 6 calls | met. The fixture plugin's own count blinks once on its tab in both builds (its sidebar keeps no answers) |
| S6 rest 200 ms / S6' no rest | rows 49 / 48 | rows 18 / 48 | 100 ms gain: not measurable here, a cold load of a 20-object kind takes 48 ms |
| S7 sweep 40 / 120 ms a row | 0 / 0 calls | 0 / 4 OpenSourceView (median); a sweep of 20 cold rows (`/tmp/flk/s7-linger.mjs`) opened 19 views, the last closed 32 s after the sweep (2 s release, 30 s linger) | met (at most 2 slots, each view closed within its 30 s) |
| S8 palette Enter on Deployments | rows 187; blank 11; 9 calls | rows 20; blank 0; 1 call | met |
| S9 Pod detail after a 200 ms rest, then Back | detail rows 180, blank 10; Back rows 17, 6 calls, 1 flash | detail rows 19, blank 0; Back rows 15, 4 calls (scope values watch, visuals, session), 0 flashes | Back: 0 data calls, met |
| S10 cold IngressClasses / Pods / ConfigMaps | blank 2 / 5 / 4; rows - / 104 / 81 | blank 0; hold 2 / 0 / 4; rows - / 16 / 83 | cold fast: skeleton 0, old page to content: met |
| S11 R-b on vs off: 8 kinds, Home, 300 s under churn | WebContent CPU 2.52 / 2.39 %; JS heap max 32.6 / 33.3 MB; host 0.28 / 0.27 %; plugin 0.04 %; 0 events/s | 2.38 / 2.54 %; 29.1 / 29.1 MB; host 1.46 / 1.51 %; plugin 0.98 / 1.03 %; 5.5 events/s | heap +150 MB, WebContent +3, host +2 points: met (host +1.2) |

Root causes the after runs show: none of RC1, RC3, RC4, RC6, RC7, RC8. RC2's one remaining signature is the fixture plugin's count above. Skeleton frames are 0 in both builds: no load reached 250 ms on this cluster.

### Re-run at HEAD: S1, S4, S7

The after-numbers above predate the D9 target and the eviction order. S1, S4 and S7 were run again with the branch at 0d6a0fc8c (server build of 23:37, all of its source) and plugin K 1fb9ffcb, beside a fresh server build of `origin/main`'s base 9e253fc44 with plugin b490aa9b: 5 runs of S1, S4 and S7 together a build, alternating which goes first, 1-minute load 12.7 to 23.9 (`uptime` in each file). Files: `/tmp/flk/n2/srv/{main,new}-all.{json,md}`.

| Case | Before | After (HEAD) |
|---|---|---|
| S1 first visits: Pods, Deployments, ReplicaSets | rows 217 / 47 / 48 ms; blank 12 / 2 / 2; blinks 1 / 2 / 2; calls 9 / 8 / 8 | rows 20 / 14 / 49 ms; blank 0; blinks 0; hold 0 / 0 / 2; calls 1 / 1 / 5 |
| S1 warm revisits (steps 4, 5) | rows 15 / 15 ms; blinks 1 / 1; footer flash 1 / 1; calls 5 / 3 | rows 15 / 14 ms; blinks 0; flashes 0; calls 2 / 1 (`SaveState`, `Heartbeat`) |
| S4 six switches across connections | rows 166 to 168 ms; blank 9; 29 blinks; 75 calls (78 the first): `CheckConnection`, `Catalog`, 29 `ResolveTarget`, 29 `Enumerate`, `OpenSourceView` | rows 13 to 17 ms; blank 0; 0 blinks; 9 calls (scope values watch, connection metadata, session), no `CheckConnection`, `Catalog`, `ResolveTarget` or view |
| S7 sweep 40 / 120 ms a row | 0 / 0 calls | 0 / 11 calls (median: 4 `OpenSourceView`, 4 `Enumerate`, 3 `SyncSourceView`) |
| S7 sweep of 20 cold rows (`/tmp/flk/s7-linger.mjs`, one run) | 0 views opened | 19 opened (2.7 s of sweep), the last closed 32.0 s after the sweep (2 s release, 30 s linger): every view closed within its 30 s |

Same as the M1 table in every figure that matters: the D9 target (`staleTime: Infinity`) and the eviction order change nothing inside these windows, and none of RC1 to RC8 shows in the branch's runs. No scenario here reaches a case where either fix acts: a page on screen over 5 minutes (S2 and S3 idle 120 s; S11 holds 300 s but was not repeated) or a sweep past the cap with a list the person left (only the 20-row sweep's own views are open).

### Tuning (D1, D4)

- R-b stays at `VIEW_LINGER_MS` 300 000, `MAX_LINGERING_VIEWS` 16, `MAX_LINGERING_RECORDS` 10 000, `PREFETCH_VIEW_LINGER_MS` 30 000: S11 holds every budget. The cost is the lingering views' updates: host +1.2 and plugin +1.0 CPU points at 5.5 events a second (a two-Pod Deployment restarted every 10 s); it grows with the churn of the kinds left, not with their size.
- Heap per lingering record (`/tmp/flk/mem-probe.mjs`: 1,048 ConfigMaps of about 5.2 KB, the median Pod here is 5.3 KB): 7.5 MB (before) and 8.2 MB (after) for the view, about 7.5 KB a record, so `MAX_LINGERING_RECORDS` bounds the pool near 80 MB of objects of that size, under the 150 MB budget.
- Eviction order (new, from S7): a sweep released a speculative view per row, and past the cap the view released longest ago closed, which was a list the person had left. Speculative views now close first.
- `PAGE_HOLD_MS` stays 250 (D4): every hold in the after runs ended on its page's settle after 2 to 4 frames, none at the deadline.

### D9: the target after 5 minutes

A resolved target went stale 5 minutes after its resolution, so a page on screen longer than that resolved it again when it came back or its tab was revealed: no data while it resolved, a new target ID, so a new view and the whole snapshot. The host checks every read of a target against the route's current catalog and authority (`OpenSourceView` and `Enumerate` answer RESET_REQUIRED when it is not current; the target ID is a membership label it does not admit), and the key carries the connection generation. The time-based re-resolution therefore guarded nothing (rule 9): a target is now kept for its generation (`staleTime: Infinity`, `gcTime: VIEW_LINGER_MS`); explicit refetch (a page's Retry) and invalidation are unchanged.

### Seam (`ui-next/plugins/e2e`), Chromium, each phase alone

- On `origin/main` 9e253fc44 (`/tmp/flk-main`): `healthy` (`seam.check.mjs:1272` reads a global `System.get` that the per-load registry of a16ea0c85 removed), `rail` (the two plugins that did not load are listed in the other order), `palette` (five more host commands than the list: Open Accessible Scrollback, Show extension slots, Extensions, Credentials, Dev plugins) and `connection` (the strict locator finds the tab strip's tab and the bottom panel's Terminal tool tab, not a staged page) fail. They fail the same on the branch: pre-existing, not ours, not fixed.
- On the branch, every phase from `healthy` to `session` was run (`/tmp/flk/seam/h-chromium/summary.txt`): the same four fail, and so does `settings`, which fails the same on `origin/main` (the check's list of the sheet's rows has no `Tab labels`, which #1008 added): pre-existing too. `terminal-find` (the reveal call's path) and `terminal-where` and `terminal-integration` (two `zsh` entries in the shell menu: this machine has `/bin/zsh` and `/opt/homebrew/bin/zsh`) fail too. Run alone on a clean detached worktree of `origin/main` 9e253fc44 with a server build (`/tmp/flk/seam/main-n2/`), all three fail the same way: `terminal-find` on `the reveal call carries the real path and, apart, the directory of the row` (61 s), `terminal-where` and `terminal-integration` on the strict `getByRole('menuitem', { name: /^zsh\b/ })` locator that resolves to 2 elements: pre-existing, not ours, not fixed. (The worktree is removed; the run was not repeated on the tip of `origin/main`, 5b120ea9c, which has moved since.) Every other phase passed. The phases after `session` and WebKit were not run.

### D8

Not wired. One run of the whole check takes about 12 minutes (S1 and S4 to S10 about 120 s together, S2 131 s, S3 142 s, S11 319 s). A budgeted subset (S1, S4, S9, S10: about 60 s) would fit, but the check reports numbers and fails on none, the nightly cluster job has one kubeconfig context, and its plugin pin (8a92d07b) has none of K1 to K4, so the budgets would fail there until the plugin pull request merges and the pin moves.

### Native wkperf

S1, S3 and S10 on the real WKWebView, the branch beside `origin/main`'s base.

- Builds: `task build:wkperf` in the host worktree (0d6a0fc8c, 1 min 18 s) and in a detached worktree of 9e253fc44 (1 min 1 s; removed afterwards), each with its `.app` bundle of the development workspace `perf-load-lab`. Plugins: K at 1fb9ffcb (vendor of 9458c8f3c, `go build ./pkg`, `plugin-sdk` v0.34.0 in its `go.mod`, the floor of both trees) beside b490aa9b (v0.34.0 too). Each binary got the schema 4 published-SDK artifact evidence (v0.34.0, `runtime/artifacts/kubernetes.json`) that the workspace supervisor records after a verified build, written by a scratch tool built in each tree (`/tmp/flk/n2/flk-artifact`).
- Recorder: `wkperf-wails record --webkit --script`, the script being `navigation.wkperf.js` after a prelude that opens the plugin and its `kind-kind` connection; a fresh copy of the profile's home for every run. 3 runs of S1 and S10 and 2 of S3 per build, alternating which goes first. `uptime` is in each run's `caps/<build>-<scenario>-<run>.env.txt`: 1-minute load 12 to 31 at the start of a run.
- Marks: `page.hold.start` and `page.hold.end` (with `ms` and `deadline`) and the script's `flk.<n>.<label>.click|title|rows|settled|summary` reach the NDJSON; the frames and bridge calls are the page recorder's (`navigation.mjs` analyses them), the same as in server mode. Calls below leave out the probe's own `wkperf.Service.Record` calls. The sized bridge control (`runBridge`) was not run.

| Case | `origin/main` base (before) | Branch (after) |
|---|---|---|
| S1 first visits: Pods, Deployments, ReplicaSets | rows 308 / 115 / 113 ms; blank 12 / 3 / 3 frames (at most 14 / 4 / 3); count blinks 1 / 2 / 2; calls 9 / 7 / 7 | rows 100 / 79 / 115 ms (the title comes with the rows); blank 0; blinks 0; hold 1 / 1 / 3 frames; calls 1 / 1 / 4 (`SaveState`; the third opens its view) |
| S1 warm revisits (steps 4, 5) | rows 78 / 47 ms; blank 1 / 1; blinks 2 / 2; footer flash 0 / 1; calls 5 / 3 | rows 53 / 41 ms; blank 0; blinks 0; flashes 0; calls 2 / 1 (`SaveState`, `Heartbeat`) |
| S1 `page.hold` marks | none | 15 holds (3 runs of 5), 9 to 105 ms, median 45; every one ended on its page's settle, none at the 250 ms deadline |
| S10 cold IngressClasses / Pods / ConfigMaps | blank 3 / 6 / 4; rows - / 174 / 161 ms; calls 10 / 7 / 7 | blank 1 / 0 / 0; hold 2 / 1 / 3 frames; rows - / 82 / 148 ms; calls 4 / 1 / 4; 9 holds, 39 to 136 ms, none at the deadline |
| S3 eight tab reveals | blank up to 1 (tab B); blinks 1 to 2; footer flash on each tab A reveal; calls 9 (A), 8 (B), 20 (C) | blank 0; blinks 0; flashes 0; calls 2 each (`GetSnapshot`, `SaveState`); 2 holds of 49 ms |
| S3 tab A after 120 s idle | rows 50 ms; blank 1; blinks 3; 8 calls (`ListConnections`, `OpenSourceView`, 2 `Enumerate`, `SyncSourceView`, ...) | rows 28 ms; blank 0; blinks 0; 3 calls (`GetSnapshot`, `ListConnections`, `SaveState`) |
| WebContent CPU | S1 / S10 step windows (6 to 8 s): 89.7 to 91.1 %; S3 idle, last 60 s: 3.7 / 3.8 % (median of the 1 s samples) | step windows 89.4 to 90.3 %; S3 idle, last 60 s: 3.5 / 3.5 % |

What it shows: the native runs reproduce the server-mode numbers (no blank frame, no count blink, no indicator flash, no data call on a warm revisit or a tab reveal, no read after the idle) in the WKWebView, and the page hold ends on its page's settle every time.

- Not met in WebKit: S10's first step (IngressClasses, an empty kind) draws 1 blank frame (about 17 ms) in all 3 runs between the end of the hold and the empty state (3 on `origin/main`'s base); in Chromium it was 0. The budget for a cold fast load is 0, so the empty state is the one place the hold does not yet cover in WebKit.
- WebContent CPU in the step windows is the recorder's own cost [INFERENCE]: 89 to 91 % in both builds, and the GPU process 25 %. In the S3 runs the same level (83 to 106 % a second) held for the first 30 to 60 s after the page loaded and then fell to 3 to 5 % in both builds, which fits the WebKit Timeline instrument, whose export is the one that fails to stop (above). The two builds do not differ in it, and it is not comparable with S11's 2.4 %. With the level down (S3, the last 60 s of the idle) WebContent is 3.5 % on the branch and 3.7 to 3.8 % on the base. The S3 runs' `processes.json` whole-run means (175 s, startup included) are host 2.8 / 3.1 against 3.8 / 3.8 %, plugin 0.8 / 0.8 against 1.2 / 1.1 %, WebContent 1.6 / 1.8 against 2.3 / 2.5 % (two runs a build; small and not a controlled measure).

Problems in the tooling the runs met (none changes a number above; the repository is not changed):

- `navigation.wkperf.js` names its marks after the step's label (`flk.1.1: Pods.click`); the recorder's label rule (`[a-zA-Z0-9._-]{1,80}`, `internal/wkperf/recorder.go`) refuses it, rejects the whole batch (`invalid wkperf event`) and the first flush of the script throws. The runs replaced the non-alphanumerics of the label by `_` in a copy of the script. The script needs that change before it is used again.
- A mark's detail takes numbers only (at most 8), and `wkperf-wails record --script` does not keep the script's return value, so the recording (about 18 KB JSON, 1.7 KB gzipped) was sent out as numeric `flk.dump.recording` marks, six bytes to a number, and decoded by `analyze-native.mjs`.
- The prelude of the earlier staging matched the connection by the exact name `kind-kind`; the row's accessible name is `kind-kind Disconnected`. The sidebar's `Custom resources` group appears seconds after the others, and the scenario script stops on a missing group.
- The profile's home must be short: the plugin's socket (`<home>/.omniview-dev/profiles/<uuid>/runtime/tmp/plugin<n>`) exceeds the 104 bytes of a unix socket path with the staging's `/tmp/flk/n2/run/home-...` (`bind: invalid argument`, the plugin fails to start); the runs use `HOME=/tmp/n`.
- Every run's recorder exits 1 with `stop WebKit Timeline: ... unexpected EOF` (S3: `workload script Runtime.awaitPromise` EOF or deadline) although the recording's last mark (`flk.dump.recording.end`) is in the file: the Timeline export (`webkit.json`) is missing from the captures, while the marks, the process samples and the CPU profile are written. Not investigated.

### Not verified

- The kind load lab (1k and 5k Pods): its containers are stopped. Skeleton fade, `skeletonFlashes` and the S6 gain need loads over 250 ms.
- WebKit through Playwright (the seam's `ENGINES=webkit`), the strip, shell, rail and detail probes, and the Pods cluster check.
- Native: S2, S9 and S11 (S4 to S8 need a pointer or a second connection the script does not drive), the sized bridge control (`runBridge`), the presentation callbacks and the Timeline export (see Native wkperf), and the three terminal seam phases on the current tip of `origin/main`.

### Dev tools

`/tmp/flk/pair.sh`, `/tmp/flk/run-m1.sh`, `/tmp/flk/s7-linger.mjs`, `/tmp/flk/mem-probe.mjs`, `/tmp/flk/seam-loop.sh`, `/tmp/flk/native/` and, for the re-run at HEAD and the native runs, `/tmp/flk/n2/` (`pair2.sh`, `run-srv.sh`, `run.sh`, `loop.sh`, `analyze-native.mjs`, `idle.py`, the captures in `caps/`, the server runs in `srv/`) (not in the repository).
