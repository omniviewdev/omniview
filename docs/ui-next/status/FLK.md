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
