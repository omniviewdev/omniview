# AFTER numbers: the table after the column work (visibility, field columns, resize, reorder), against the BEFORE of the baseline

Worktree `/Users/joshuapare/Repos/omniviewdev/worktrees/ui-next-table-columns`, branch `ui-next-table-columns`. Measured 2026-12-13 20:25 to 2026-12-14 00:55 on the tree at `4dabc03e4` (the kit) and `033d61e0e` (the bench configs `sn` and `sl` added to the page); the three open findings were investigated 2026-12-14 00:52 to 02:30 on the same kit with the bench of `70d1f056a` and the commits that follow it (sections 6 to 8). Written to be read beside `BASELINE-columns.md` (the table bench's own numbers, "set 2"), `COLUMNS-CAMPAIGN.md` (campaign 1: the column workloads, `cam1-*`), `NATIVE-WKPERF.md` (the native rig) and `B5-PROFILE.md`.

**The answer.** With the column code in, the table that is given no layout is the table it was: same counts (one `<link>` more in `<head>`), same scroll and live-update cost in both engines (changes of the medians between -14 % and +7 %, none past the 15 % floor), B5 now under its 8 ms where it was over, B1 unchanged. The new features cost what the plan wanted: a column drag commits 0 times and renders 0 rows, writes 5.9 ms of style a drag against the old table's 662 ms, and holds every frame in Chromium at 1x (0.6 to 0.8 % of frames over 20 ms at 4x CPU, the old table 38 to 40 %). Three things did not come out as the commit messages say, and they are in "What did not hold" below; the investigation of 2026-12-14 settled what it could. The release of a drag **is one commit**: the second one was the bench page's own (a trace found it, a reset that drains what it leaves took it out; the kit was right). A column toggle or move costs **a little more layout and style on the kit after the work than on the kit before it, in the same run**: +8 to +33 % layout and +17 to +27 % style (0.1 to 0.3 ms a press), the same with no layout (so not the column features, and not the run), while the script time of a press is a third lower and a press costs the main thread 15 to 25 % less in all; the cause is in the table's core and was not bisected. The native Timeline's **71 % more paint records in a scroll are all empty ones** (under 10 µs each, in bursts with the commits that mount rows; not the handles; paint time, frame times, cadence and CPU did not move); their cause was not found and nothing needs fixing. And the native capture of the new host failed once and two captures were taken under a load of 25 to 33 (section 8).

## 1. Verdict per budget and rule

Numbers are medians (S, the kit's table, real cells, 5,025 Pod rows) unless a range is given; BEFORE is `BASELINE-columns.md` set 2 (15 rounds) and its counts, B5 and B1 repeats; AFTER is section 4 to 6 below.

| Budget or rule | BEFORE | AFTER | Verdict |
|---|---|---|---|
| **B1** bulk re-mount of a 60-row window, p50 <= 16.7 and p95 <= 33.4 ms | Chromium 3.8 / 4.3 and 8.1; WebKit 11.3 / 12.0 and 11.0 / 11.8 | Chromium 4.0 / 8.0 (clean machine) and 4.6 / 5.4 (load 27 to 45); WebKit 10.9 / 11.6 and 10.9 / 12.1 | holds, unchanged |
| **B2a** W0 1x, rAF interval p95 <= 16.7 ms (WebKit: against the control C) | Chromium 16.7, 0 frames over 20 ms; WebKit 18.1 (C 18.2) | Chromium 16.7, 0 frames over 20 ms; WebKit 18.1 (C 18.2) | holds, unchanged; frame work p95 1.10 -> 1.02 ms (Chromium), 2.04 -> 2.00 (WebKit) |
| **B2b** W1 1x, p95 <= 33.4 ms | Chromium 16.7; WebKit 17.5 | Chromium 16.7; WebKit 18.2 (the idle cadence of the page before the scroll went 17.5 -> 18.1 and C moved the same: S/C = 1) | holds |
| **B2c** W1 at 4x CPU (report) | Chromium 16.7, work p95 4.47 ms | Chromium 16.7, 0 frames over 20 ms, work p95 4.52 ms (+1.1 %, p .20) | unchanged |
| **B3** <= 3,000 elements in the document | 573 (514 at 25 rows) | 574 (515): one more `<link>` in `<head>` (the page loads a second stylesheet); the `<body>` has 562 elements both times | holds (+1, not in the table) |
| **B4** <= 40 elements a row | 19 | 19 | holds |
| **B5** cold plan p95 <= 8 ms at 5,025 x 12; the sample against a DOM oracle; no width changes on scroll | p95 6.79 to 9.81 ms Chromium, 7.5 to 8.06 WebKit (real); 8.48 to 8.99 and 10.58 to 11.08 (long-tailed); oracle 0 px (1 px WebKit tail); 0 changes in 201 positions | p95 5.29 to 5.41 Chromium, 4.54 to 4.88 WebKit (real); 5.32 to 5.53 and 4.78 to 5.24 (long-tailed); oracle 0 px (1 px WebKit tail); 0 changes; the first plan of a fresh page 8.1 to 8.2 ms (Chromium, real rows), 5.2 to 7.8 (the rest) | **now holds** (the commit `9ff906632` of B5-PROFILE.md); the first plan in Chromium is 0.1 to 0.2 ms over |
| **B6** hover 0 commits; listeners equal at 1,025 and 5,025 rows | 0 commits (a stray hover commit in 2 of the 4 runs); 309 and 309 | 0 commits in 5 of 5 runs; 309 and 309; with the column features on (config `kc`, 16 columns, handles, draggable headers) 314 and 314 | holds |
| **B7** no write to `<html>` or `<body>` | 0 | 0, also through a drag (G-C7) and with the features on | holds |
| **T-30** (re-expressed): a drag commits 0 times and renders 0 rows | old table: 213 commits a drag, style 662 ms, 0.57 % of frames over 20 ms (Chromium), 24.5 % (WebKit) | shipped kit: **0 commits and 0 rows during the drag, in both engines**; style 5.9 ms a drag; 0 frames over 20 ms at 1x and 0.6 to 0.8 % at 4x (old table 38 to 40 %); WebKit 0 to 2.2 % (load-dependent) | holds; **the release is one commit** (3 of 3 rounds in both engines): the second commit of the first AFTER runs was the bench page's own, not the kit's (section 6, "The second commit after the release of a drag") |
| **MNR-T4** a patch renders 1 row, a parent render 0, hover 0 commits | 1 commit 1 row; 1 commit 0 rows; 0 | identical in both engines, also with the features on | holds |
| **MNR-T5** one delegated handler, listeners equal at 60 and 5,000 rows | 309 / 309 | 309 / 309 (314 / 314 with the features on) | holds |
| **MNR-T7** sort cost of patches near linear | not in a browser bench | not measured here: the kit's own test (G-C4, comparator calls after a toggle or reorder) | not measured |
| **MNR-T10 / T-17** a hidden column never mounts | n/a (the old kit had no hiding) | the `cv` count run: 28 rows and 434 cells a press, which is 28 x 15 cells with the column hidden and 28 x 16 shown, averaged; one commit a press (campaign 1's before kit: the same) | holds |
| **MNR-T15** pinned identity stays pinned while it is resized | n/a | the pinned Name column resized the same as Namespace: 0 frames over 20 ms at 1x, 1.9 / 5.1 ms handled-to-frame p50 / p95, style 6.9 ms | holds |
| **MNR-K3** a drag applies one write a frame | n/a | at most 120 layouts for a 120-move drag (86 median), 0 commits | holds |
| **MNR-T18 to T20** (host: saved choices) | n/a | host store guards are tests, not benches; nothing measured here | not measured |

### What did not hold, or came out differently

1. **The release of a drag is one commit, as G-C8 says: the second commit counted in the first AFTER runs was the bench page's own.** Those runs counted two commits after the release of a drag that ends 150 px wider, in both engines (3 of 3 rounds each), the second of 0 ms and no row, and the cause was not found. A trace of the page (section 6, "The second commit after the release of a drag") found it: the runner's `resetColumns`, called from outside any event after the warm-up, set three of the bench page's states to the values they held; React drops such an update at once but keeps it in the state's queue at the priority it was made at (the default one), and the page's next render at another priority (the release is a discrete event) skips it and renders the page's component once more at the default one, 11 to 13 ms later in Chromium and 3 ms in WebKit: the owner of the table alone, no `DataTable`, no row, 0.00 to 0.01 ms. The candidates the first reading named (`useMeasure`'s observer, the rescue frame, `settle`, the scrolled flag, the live region) were not it: no setter of the kit ran after the release; the only one in the trace is the owner's `setOwned` that the release itself calls. With the reset draining what it leaves (`harness.resetColumns`, kit unchanged), the release is **one commit of 1.25 to 1.7 ms, 0 rows and 0 cells, 3 of 3 rounds in each engine**. No kit change and no new kit test: the kit's count of one in jsdom was right.
2. **Column toggle and move cost more layout and style on the kit after the work than on the kit before it: real, small, and not the column features.** The control that was missing (section 7, "The control that was missing": the kit before the work and the kit after it in the same 8 rounds, the same browser) shows, in six Chromium runs, **+8 to +33 % layout and +17 to +27 % style** in a 20-press run on the kit after (CV: +0.07 ms of layout and +0.22 ms of style a press; CO: +0.17 and +0.05 ms), the same on `sn` (the table given no layout and no handle: not the handles, the reorder or the layout path); the script time of a press is 30 to 37 % lower, so a press costs the main thread 15 to 25 % less in all; presses reach their frame as before (handled-to-frame p50 p .16 to 1.0), no frame is over 20 ms, and the frame work p95 of CO went from 0.9 to 1.2 and 1.4 ms in two of the three runs. WebKit: the frames and the press latency are the same on both kits (it has no layout or style figure). The earlier reading, that the rise was carried by runs of two configs and did not show beside three others, is withdrawn: the kit before costs the same in every run, the after kit shows the rise in two-config and three-config runs and on both the frozen page and the page built now; the first evening's four-config runs (`after2-chromium-cv` and `-co`) are the exception that showed none, and why is not known. Which of the 29 changed files of the table's core costs it was not bisected.
3. **Native, one capture of the new host failed** (`nat-after-all-1`: the Inspector bridge lost its socket, the F1 failure of NATIVE-WKPERF.md in another form: `failed to read frame header: EOF`), and two captures of the default-columns group ran at a 1-minute load of 25 and 33 (another agent's tests); they are listed below and left out of the numbers. Section 8.
4. **A `<link>` in `<head>`** (574 elements against 573). Not the table's.
5. Chromium script time of S is +4.6 % (W1, p .001) and +7.3 % (W1 at 4x, p < .001) while the control C fell 4 to 5 % and 11 % at W0: S/C script ratios rose 10 to 12 % in the three Chromium cells. All S absolute figures are inside the baseline's own range [min-max], and task time moved -7.9 %, -1.9 %, +1.4 %. Below the floor; no attribution made.

6. **Native: the Timeline counts 71 % more paint records in a scroll (1,852 -> 3,170 in the 5 s of vscroll, 3 of 3 captures each side; +12 % in the sweep), and the added ones are all empty: none of them costs.** Split by what a record cost (section 8): the records of 10 µs or more are the same (1,580 [1,563-1,587] before, 1,578 [1,524-1,601] after, the same eleven columns) and the added ones are all under 10 µs (289 -> 1,592); the paint time of the window did not rise (140 -> 133 ms) and the frame times, the composite cadence and the CPU did not move. They come in bursts with the commits that mount rows (one empty paint after about every other real one: up to 21 in a frame with the eleven columns, 29 with the six of the default, 6 before), not once a frame. It is **not the resize handles**: four stylesheets that take away the handle, its `touch-action`, its line or its `z-index` leave 1,559, 1,547, 1,509 and 1,549 of them (1,526 to 1,603 untouched), **nor the seat of the Columns command** (taken out: 1,512), **nor the extra `<link>`** (the native host has one stylesheet in both builds); nor a new sort of layer, animation, sticky or clipped element: the page holds the same number of each in both hosts, but for the 11 handles. The export names no rect and no layer for a paint (a record is its type and its two times; the memory record's `layers` is 0 in every one), so the comparison the assignment asked for could only be made by cost and by time. The cause is not found, and no fix is proposed: there is no cost to take away.

## 2. What was measured, and how

| | |
|---|---|
| Kit AFTER | `packages/kit/dist/index.js` sha-256 `deb2c3c1f609838a83fe5ed000c2fa5c58487cecf01e4193afe4692b54e69c87`, 1,972,175 bytes, rebuilt 20:25 (`pnpm --filter @omniviewdev/kit run build`, 9 s) from `4dabc03e4`, tree clean. BEFORE: `133bda8f...8c92`, 1,908,260 bytes, `9b0c1155b` |
| Pages (frozen) | `bench/table/.cache/dist-after-normal`, `-profiling` (commit `4dabc03e4`, `dirty: false`): every run of sections 4 to 6 and the counts. `dist-after2-normal`, `-profiling` (`033d61e0e`, same kit, adds the configs `sn` and `sl`): section 7. BEFORE: `.cache/dist-base-*` (set 2, counts, B5, B1) and the raw trials `results/cam1-*` (campaign 1; its pages were overwritten by later builds, so campaign 1 is read from its trial files, whose `r` and `pb` configs are unchanged code and ran again as controls) |
| Machine | the baseline's: Apple M5 Max, 18 cores, 128 GiB, Darwin 27.0.0, Node v26.12.0, Playwright 1.64.1, Chromium 156.0.8078.4, WebKit 27.2, headless, software rendering, DPR 1, 1440 x 900; shared with other agents (never quiet; the 1-minute load of every run is below). Same corpus (`.cache/corpus`, untouched since 2026-12-13 14:05) |
| Commands | `bench/table/columns-after.sh` (section 4 to 6), `columns-after2.sh` and `columns-after3.sh` (section 7), `native/after.sh` and `native/compare.mjs` (section 8), tables by `after-report.mjs`; the bisect of section 7 is in `results/bisect*-campaign.log` (`columns-bisect.sh`) |
| Investigation of 2026-12-14 (findings 1, 2 and 6) | on the same kit, `deb2c3c1...`, with the bench of `70d1f056a` (and the native script of the commit that follows it): `columns.mjs --count --trace` and the trace page `.dist-columns-trace` (section 6); `columns-control.sh`, `.cache/dist-ctl-after-normal` (the page of the present kit) and `.cache/dist-ctl-before-normal` (campaign 1's page against the kit before: its directory `.cache/kit-before`, sha-256 `133bda8f...`, a copy of the `dist` of another worktree at the same kit commit) (section 7); `native/paint.sh`, `phases.mjs` with the paint records split by cost, `pods.wkperf.js` with `NTC.css` and `NTC.inspect` (section 8). The load of every run is in the last table of the next list |
| Fixed by this work (bench) | `columns.mjs`: configs `sn` and `sl`, `--css`, the commit log of a count run in the trial file; `KitColumns.tsx`: `?via=layout|none`; `pods.wkperf.js`: a resize phase and a chooser phase, `columns: 'all'`, `requireOverflow`; `native/run.sh`: `NTC_CONFIG` |
| Statistics | one number a trial; median, [min-max] and the change of the medians; `p` is a two-sided Mann-Whitney on the per-trial numbers; pooled percentiles (`handled-to-frame`, frame intervals) are over every action and frame of every round. The noise floor taken as 15 %: it is what the controls move between sessions (`pb` script time 85.8 to 123 ms in the same workload on different evenings) |

### Load during the runs (1-minute load average, 18 cores; the trials record it before and after themselves; `--max-load 30` repeated nothing)

Set 2 and campaign 1 (`columns-after.sh`):

| step | tag | start | load at start (1, 5, 15 min) | trials | load in the trials: min / median / max | trials repeated |
|---|---|---|---|---|---|---|
| 1 | `after-counts-webkit` | 20:39:07 | 5.16 7.22 8.38 |  |  |  |
| 2 | `after-fit-webkit` | 20:39:52 | 5.62 7.04 8.25 |  |  |  |
| 3 | `after-w3-webkit` | 20:40:14 | 5.31 6.87 8.17 |  |  |  |
| 4 | `after-counts-chromium` | 20:40:34 | 5.74 6.87 8.13 |  |  |  |
| 5 | `after-fit-chromium` | 20:41:18 | 5.42 6.62 7.98 |  |  |  |
| 6 | `after-w3-chromium` | 20:41:40 | 20.50 9.88 9.10 |  |  |  |
| 7 | `after15-chromium-w1` | 20:41:58 | 44.85 16.18 11.39 | 30 | 4.67 / 9.33 / 27.3 | 0 |
| 8 | `after15-webkit-w1` | 20:48:30 | 6.27 9.44 9.95 | 30 | 6.27 / 12.65 / 29.83 | 0 |
| 9 | `after15-chromium-w0` | 20:54:26 | 9.16 11.54 11.39 | 30 | 5.3 / 7.56 / 9.16 | 0 |
| 10 | `after15-webkit-w0` | 21:00:08 | 5.88 8.23 9.88 | 30 | 4.58 / 6.57 / 27.98 | 0 |
| 11 | `after15-chromium-w1-4x` | 21:06:01 | 27.48 12.74 10.84 | 30 | 4.97 / 9.76 / 27.48 | 0 |
| 12 | `after2-counts-webkit` | 21:11:47 | 4.97 9.10 9.92 |  |  |  |
| 13 | `after2-fit-webkit` | 21:12:32 | 4.85 8.56 9.68 |  |  |  |
| 14 | `after2-w3-webkit` | 21:12:54 | 5.43 8.41 9.60 |  |  |  |
| 15 | `after3-counts-webkit` | 21:13:14 | 5.95 8.35 9.55 |  |  |  |
| 16 | `after2-counts-chromium` | 21:13:59 | 5.81 8.00 9.36 |  |  |  |
| 17 | `after2-fit-chromium` | 21:14:42 | 5.12 7.50 9.10 |  |  |  |
| 18 | `after2-w3-chromium` | 21:15:04 | 4.96 7.31 8.99 |  |  |  |
| 19 | `after3-counts-chromium` | 21:15:20 | 4.97 7.19 8.92 |  |  |  |
| 20 | `after1-chromium-cr0` | 21:16:03 | 3.70 6.55 8.60 | 30 | 3.56 / 5.2 / 6.92 | 0 |
| 21 | `after1-chromium-cr1` | 21:19:21 | 6.61 6.41 8.10 | 30 | 5.49 / 12.46 / 20.32 | 0 |
| 22 | `after1-chromium-cr0-identity` | 21:22:40 | 14.75 10.34 9.35 | 30 | 5.4 / 9.63 / 15.3 | 0 |
| 23 | `after1-chromium-cr0-net150` | 21:25:58 | 13.49 10.20 9.38 | 20 | 5.52 / 7.73 / 13.49 | 0 |
| 24 | `after1-chromium-cv` | 21:28:08 | 5.52 8.18 8.68 | 20 | 3.35 / 4.8 / 5.61 | 0 |
| 25 | `after1-chromium-co` | 21:33:16 | 4.89 5.95 7.45 | 20 | 3.32 / 4.62 / 5.38 | 0 |
| 26 | `after1-chromium-ch` | 21:38:23 | 3.97 4.80 6.46 | 20 | 3.62 / 4.26 / 5.2 | 0 |
| 27 | `after1-chromium-co-drag` | 21:42:00 | 4.37 4.60 5.99 | 10 | 4.18 / 5.26 / 7.24 | 0 |
| 28 | `after1-chromium-co-drag-drop` | 21:43:06 | 6.98 5.25 6.13 | 10 | 5.85 / 6.43 / 7.81 | 0 |
| 29 | `after1-chromium-cr0-count` | 21:44:12 | 7.67 5.65 6.20 | 9 | 6.9 / 7.82 / 8.62 | 0 |
| 30 | `after1-chromium-cr0-identity-count` | 21:45:11 | 6.91 5.90 6.26 | 9 | 5.85 / 6.3 / 7.23 | 0 |
| 31 | `after1-chromium-cv-count` | 21:46:10 | 6.67 5.97 6.26 | 6 | 5.64 / 6.87 / 7.85 | 0 |
| 32 | `after1-chromium-co-count` | 21:47:43 | 6.87 6.23 6.33 | 6 | 6.14 / 6.87 / 8.37 | 0 |
| 33 | `after1-chromium-co-drag-count` | 21:49:15 | 6.14 6.28 6.34 | 3 | 6.14 / 6.42 / 6.77 | 0 |
| 34 | `after1-chromium-co-drag-count-drop` | 21:49:35 | 6.38 6.34 6.36 | 3 | 6.38 / 7.39 / 9.84 | 0 |
| 35 | `after1-webkit-cr0` | 21:49:55 | 9.29 7.01 6.60 | 30 | 8.64 / 12.73 / 22.19 | 0 |
| 36 | `after1-webkit-cr1` | 21:53:24 | 19.84 12.13 8.81 | 30 | 8.61 / 12.2 / 19.84 | 0 |
| 37 | `after1-webkit-cr0-identity` | 21:56:50 | 11.23 11.56 9.30 | 30 | 9.84 / 11.57 / 16.63 | 0 |
| 38 | `after1-webkit-cr0-net150` | 22:00:17 | 14.49 12.55 10.15 | 20 | 8.74 / 11.06 / 14.6 | 0 |
| 39 | `after1-webkit-cv` | 22:02:34 | 8.74 11.10 9.94 | 20 | 6.39 / 8.13 / 10.16 | 0 |
| 40 | `after1-webkit-co` | 22:07:49 | 8.54 9.42 9.46 | 20 | 5.83 / 7.47 / 22.85 | 0 |
| 41 | `after1-webkit-ch` | 22:13:04 | 18.75 13.87 11.19 | 20 | 7.07 / 8.31 / 18.75 | 0 |
| 42 | `after1-webkit-co-drag` | 22:16:49 | 8.64 10.52 10.31 | 10 | 7.37 / 8.05 / 8.78 | 0 |
| 43 | `after1-webkit-co-drag-drop` | 22:17:59 | 7.37 9.78 10.04 | 10 | 7.02 / 8.12 / 9.18 | 0 |
| 44 | `after1-webkit-cr0-count` | 22:19:09 | 9.18 9.75 10.00 | 9 | 9.18 / 20.9 / 22.81 | 0 |
| 45 | `after1-webkit-cr0-identity-count` | 22:20:12 | 22.81 13.91 11.56 | 9 | 14.29 / 17.69 / 22.81 | 0 |
| 46 | `after1-webkit-cv-count` | 22:21:14 | 14.31 13.18 11.47 | 6 | 12.3 / 14.31 / 17.85 | 0 |
| 47 | `after1-webkit-co-count` | 22:22:49 | 13.54 13.49 11.78 | 6 | 8.68 / 10.08 / 13.54 | 0 |
| 48 | `after1-webkit-co-drag-count` | 22:24:24 | 8.68 11.83 11.31 | 3 | 7.88 / 7.89 / 8.68 | 0 |
| 49 | `after1-webkit-co-drag-count-drop` | 22:24:45 | 7.88 11.44 11.18 | 3 | 7.88 / 7.89 / 8.38 | 0 |
| 50 | `after1-chromium-cr0-4x` | 22:25:06 | 8.38 11.32 11.14 | 30 | 7.29 / 8.44 / 10.42 | 0 |

Investigation (`columns-after2.sh`, `columns-after3.sh`, the bisects):

| step | tag | start | load at start (1, 5, 15 min) | trials | load in the trials: min / median / max | trials repeated |
|---|---|---|---|---|---|---|
| 1 | `after2-chromium-cv` | 22:30:25 | 6.71 9.10 10.19 | 48 | 4.78 / 7.29 / 13.78 | 0 |
| 2 | `after2-chromium-co` | 22:42:42 | 8.37 8.30 8.87 | 48 | 6.43 / 9.93 / 29.6 | 1 |
| 3 | `after2-chromium-ch` | 22:55:25 | 17.62 14.33 11.59 | 20 | 5.16 / 7.67 / 17.63 | 0 |
| 4 | `after2-chromium-cv-count` | 22:59:03 | 5.72 9.72 10.20 | 9 | 5.72 / 6.6 / 7.92 | 0 |
| 5 | `after2-chromium-co-count` | 23:01:21 | 5.89 8.55 9.67 | 9 | 5.89 / 6.51 / 6.74 | 0 |
| 6 | `after2-chromium-cr0-4x` | 23:03:40 | 6.10 7.75 9.18 | 30 | 5.55 / 6.21 / 7.14 | 0 |
| 7 | `after2-webkit-cv` | 23:07:07 | 5.83 6.90 8.52 | 24 | 5.74 / 7.13 / 11.6 | 0 |
| 8 | `after2-webkit-co` | 23:13:23 | 7.31 7.47 8.19 | 24 | 4.04 / 5.23 / 7.91 | 0 |
| 9 | `after2-webkit-cr0` | 23:19:38 | 4.20 5.63 7.09 | 40 | 4.2 / 5.08 / 6.7 | 0 |

| step | tag | start | load at start (1, 5, 15 min) | trials | load in the trials: min / median / max | trials repeated |
|---|---|---|---|---|---|---|
| 1 | `ab-p1-cv-a` | 23:24:53 | 5.34 5.51 6.57 | 10 | 3.96 / 4.77 / 5.37 | 0 |
| 2 | `ab-p2-cv-a` | 23:27:27 | 4.98 5.20 6.26 | 10 | 4.26 / 4.57 / 5.26 | 0 |
| 3 | `ab-p2-cv-b` | 23:30:01 | 4.65 4.94 5.97 | 10 | 3.48 / 3.95 / 4.65 | 0 |
| 4 | `ab-p1-cv-b` | 23:32:35 | 4.56 4.60 5.64 | 10 | 4.52 / 4.84 / 7.1 | 0 |
| 5 | `ab-p1-co-a` | 23:35:09 | 4.84 4.91 5.61 | 10 | 4 / 4.84 / 5.65 | 0 |
| 6 | `ab-p2-co-a` | 23:37:42 | 4.00 4.70 5.41 | 10 | 4 / 4.97 / 5.33 | 0 |
| 7 | `ab-p2-co-b` | 23:40:16 | 5.07 4.90 5.37 | 10 | 3.66 / 4.54 / 5.32 | 0 |
| 8 | `ab-p1-co-b` | 23:42:50 | 3.66 4.46 5.11 | 10 | 3 / 3.29 / 3.67 | 0 |
| 9 | `after3-chromium-cr0-count-net150` | 23:45:24 | 3.16 3.93 4.79 | 6 | 3.12 / 3.35 / 5.38 | 0 |
| 10 | `after3-counts-kc-chromium` | 23:46:03 | 5.38 4.30 4.88 |  |  |  |
| 11 | `after3-webkit-cr0-count-net150` | 23:46:46 | 4.68 4.26 4.83 | 6 | 4.61 / 4.68 / 6.09 | 0 |
| 12 | `after3-counts-kc-webkit` | 23:47:28 | 5.62 4.54 4.91 |  |  |  |

| step | tag | start | load at start (1, 5, 15 min) | trials | load in the trials: min / median / max | trials repeated |
|---|---|---|---|---|---|---|

| step | tag | start | load at start (1, 5, 15 min) | trials | load in the trials: min / median / max | trials repeated |
|---|---|---|---|---|---|---|

The investigation of 2026-12-14 (`columns-control.sh`, the trace runs, the count runs and `native/paint.sh`; the trials record their own load; `columns-control.sh` logs `uptime` before each run, rule 27):

| step | tag | start | load at start (1, 5, 15 min) | trials | load in the trials: min / median / max | trials repeated |
|---|---|---|---|---|---|---|
| 1 | `ctl-chromium-cv` | 01:12:14 | 8.45 6.07 6.09 | 16 | 4.35 / 5.78 / 20.53 | 0 |
| 2 | `ctl-chromium-co` | 01:16:20 | 17.67 9.65 7.38 | 16 | 4.59 / 5.98 / 17.67 | 0 |
| 3 | `ctl-webkit-cv` | 01:20:26 | 5.26 7.06 6.80 | 16 | 3.67 / 4.30 / 5.81 | 0 |
| 4 | `ctl-webkit-co` | 01:24:37 | 5.81 5.75 6.23 | 16 | 4.40 / 5.17 / 6.29 | 0 |
| 5 | `ctl-chromium-cv-3cfg` | 01:28:48 | 4.90 5.35 5.92 | 24 | 3.41 / 5.73 / 11.30 | 0 |
| 6 | `ctl-chromium-co-3cfg` | 01:34:56 | 5.79 6.08 6.04 | 24 | 2.63 / 3.38 / 5.79 | 0 |
| 7 | `ctl-chromium-cv-harness` | 01:42:09 | 4.17 4.14 4.98 | 24 | 3.67 / 4.49 / 5.42 | 0 |
| 8 | `ctl-chromium-co-harness` | 01:48:18 | 5.42 4.48 4.83 | 24 | 3.15 / 3.78 / 5.42 | 0 |
| 9 | `trace-chromium-cr0-net150-fixed`, `trace-webkit-cr0-net150-fixed` (counts) | 01:06 | 4.46 4.59 5.90 | 3 + 3 | 4.38 / 4.67 / 4.95; 4.95 / 5.15 / 5.37 | 0 |
| 10 | `after4-chromium-cr0-count-net150`, `-webkit-` (counts, under another agent's tests: counts do not depend on load) | 02:13 | 32.14 16.52 9.90 | 6 + 6 | 18.17 / 23.83 / 30.12; 9.86 / 12.46 / 15.99 | 0 |
| 11 | `nat-px-handles` | 01:55:29 | 6.33 4.69 4.64 | 1 capture | | |
| 12 | `nat-px-touch`, `-line`, `-z` | 01:56:33 to 01:58:41 | 5.38 4.79 4.69; 5.17 4.96 4.77; 5.11 5.04 4.81 | 3 captures | | |
| 12b | `nat-px-seat` | 02:17:49 | 4.96 10.05 8.68 | 1 capture | | |
| 13 | `nat-px-inspect-before`, `-after` (structure, not timing; the last pair at 40 s of recording, which cut its Timeline short: it holds the marks only) | 02:10:57, 02:12:00; 02:19:05, 02:19:46 | 5.04 6.90 5.92; 6.59 6.81 5.94 (the second ended at a load of 31.7); 6.79 9.55 8.61; 7.32 9.30 8.56 | 4 captures | | |

The first minutes of `after15-chromium-w1` (a start at 44.9, the first trial at 27.3 to 24.3) and the start of `after15-chromium-w1-4x` (27.5) ran under a spike from other work; a trial above 29 in `after15-webkit-w1` and `-w0` likewise. Medians of 15 trials are not moved by them, and the ranges show them.

## 3. Reading the tables

`S` is the kit's `DataTable` given no layout (the page variant `s` of `run.mjs`: the code path of a table that does not use the column features), `C` the control, a windowed scroller of plain divs. Both sides run real cells, 40 rows mounted, wheel at 1,200 px/s for 5 s after 3 s, W1 adds the seeded sparse updates. A change is `after / before - 1` of the medians; `S/C` keeps the control beside, because C does not run the kit.

## 4. The table bench, set 2 (`run.mjs`, 15 rounds, S and C): a table given no layout is unchanged

#### chromium W0 1x: before base15 (15 rounds, load 5-12.3, median 7.5), after after15 (15 rounds, load 5.3-9.2, median 7.6); trials repeated: 0 before, 0 after

| metric | S before | S after | change | p | C before | C after | change | p | S/C before | S/C after |
|---|---|---|---|---|---|---|---|---|---|---|
| rAF p50 | 16.7 [16.7-16.7] | 16.7 [16.7-16.7] | 0% | 1.000 | 16.7 [16.7-16.7] | 16.7 [16.7-16.7] | 0% | 1.000 | 1 | 1 |
| rAF p95 | 16.7 [16.7-16.7] | 16.7 [16.7-16.7] | 0% | 1.000 | 16.7 [16.7-16.7] | 16.7 [16.7-16.7] | 0% | 1.000 | 1 | 1 |
| rAF p99 | 16.7 [16.7-16.7] | 16.7 [16.7-16.7] | 0% | 1.000 | 16.7 [16.7-16.7] | 16.7 [16.7-16.7] | 0% | 1.000 | 1 | 1 |
| idle rAF p95 (before the scroll) | 16.7 [16.7-16.7] | 16.7 [16.7-16.7] | 0% | 1.000 | 16.7 [16.7-16.7] | 16.7 [16.7-16.7] | 0% | 1.000 | 1 | 1 |
| frames >20 ms | 0 [0-0] | 0 [0-0] | 0 | 1.000 | 0 [0-0] | 0 [0-0] | 0 | 1.000 | - | - |
| work p95 | 1.1 [1.01-1.84] | 1.02 [0.98-1.12] | -7.3% | <.001 | 0.39 [0.36-0.59] | 0.36 [0.35-0.41] | -7.7% | <.001 | 2.82 | 2.83 |
| work mean | 0.29 [0.26-0.39] | 0.26 [0.25-0.29] | -11.1% | <.001 | 0.15 [0.13-0.18] | 0.13 [0.13-0.15] | -9.7% | <.001 | 1.96 | 1.93 |
| layout ms | 17.7 [15.6-24.4] | 15.3 [14.7-16.9] | -13.6% | <.001 | 5.8 [5.2-7.4] | 5.3 [5-5.6] | -8.6% | <.001 | 3.05 | 2.89 |
| style ms | 8.7 [8-11.6] | 8 [7.7-8.6] | -8% | <.001 | 2.1 [1.9-2.4] | 2 [1.9-2.2] | -4.8% | .013 | 4.14 | 4 |
| script ms | 70.9 [63.4-92.6] | 70.2 [67.2-76.7] | -1% | .206 | 41.4 [37-49.5] | 36.9 [35.1-42.8] | -10.9% | <.001 | 1.71 | 1.9 |
| task ms | 224.8 [202-294.1] | 207 [198.5-229.9] | -7.9% | <.001 | 127.6 [113.8-154.3] | 112.9 [107.5-131.6] | -11.5% | <.001 | 1.76 | 1.83 |
| load max in a trial | 12.3 | 9.2 | | | 12.3 | 9.1 | | | | |

#### chromium W1 1x: before base15 (15 rounds, load 5.9-11.1, median 8), after after15 (15 rounds, load 4.7-27.3, median 9.3); trials repeated: 0 before, 0 after

| metric | S before | S after | change | p | C before | C after | change | p | S/C before | S/C after |
|---|---|---|---|---|---|---|---|---|---|---|
| rAF p50 | 16.7 [16.7-16.7] | 16.7 [16.7-16.7] | 0% | 1.000 | 16.7 [16.7-16.7] | 16.7 [16.7-16.7] | 0% | 1.000 | 1 | 1 |
| rAF p95 | 16.7 [16.7-16.7] | 16.7 [16.7-16.7] | 0% | 1.000 | 16.7 [16.7-16.7] | 16.7 [16.7-16.7] | 0% | 1.000 | 1 | 1 |
| rAF p99 | 16.7 [16.7-16.7] | 16.7 [16.7-16.7] | 0% | 1.000 | 16.7 [16.7-16.7] | 16.7 [16.7-16.7] | 0% | 1.000 | 1 | 1 |
| idle rAF p95 (before the scroll) | 16.7 [16.7-16.7] | 16.7 [16.7-16.7] | 0% | 1.000 | 16.7 [16.7-16.7] | 16.7 [16.7-16.7] | 0% | 1.000 | 1 | 1 |
| frames >20 ms | 0 [0-0] | 0 [0-0] | 0 | 1.000 | 0 [0-0] | 0 [0-0] | 0 | 1.000 | - | - |
| work p95 | 1.05 [0.95-1.13] | 0.98 [0.93-1.07] | -6.7% | <.001 | 0.37 [0.36-0.39] | 0.37 [0.36-0.39] | 0% | .061 | 2.84 | 2.65 |
| work mean | 0.27 [0.25-0.28] | 0.26 [0.23-0.32] | -4.6% | .013 | 0.14 [0.13-0.15] | 0.13 [0.13-0.14] | -3.9% | .008 | 1.93 | 1.92 |
| layout ms | 15.9 [14.2-17.3] | 14.6 [12.5-15.8] | -8.2% | <.001 | 5.4 [5.2-5.7] | 5.3 [5.2-5.9] | -1.9% | .445 | 2.94 | 2.75 |
| style ms | 8.1 [7.5-8.4] | 7.8 [7.1-22.7] | -3.7% | .107 | 2 [2-2.2] | 2 [2-2.1] | 0% | .355 | 4.05 | 3.9 |
| script ms | 103.8 [100.8-109.8] | 108.6 [101.8-191.1] | +4.6% | .001 | 42 [39.9-44.5] | 39.9 [38.5-43.1] | -5% | .011 | 2.47 | 2.72 |
| task ms | 254 [242.2-269.6] | 249.3 [228.1-351.1] | -1.9% | .213 | 122.7 [117.4-130] | 117.8 [113.7-127.4] | -4% | .012 | 2.07 | 2.12 |
| load max in a trial | 11.1 | 27.3 | | | 11.1 | 24.3 | | | | |

#### chromium W1 4x CPU: before base15 (15 rounds, load 4.8-9.8, median 5.6), after after15 (15 rounds, load 5-27.5, median 9.8); trials repeated: 0 before, 0 after

| metric | S before | S after | change | p | C before | C after | change | p | S/C before | S/C after |
|---|---|---|---|---|---|---|---|---|---|---|
| rAF p50 | 16.7 [16.7-16.7] | 16.7 [16.7-16.7] | 0% | 1.000 | 16.7 [16.7-16.7] | 16.7 [16.7-16.7] | 0% | 1.000 | 1 | 1 |
| rAF p95 | 16.7 [16.7-16.7] | 16.7 [16.7-16.7] | 0% | 1.000 | 16.7 [16.7-16.7] | 16.7 [16.7-16.7] | 0% | 1.000 | 1 | 1 |
| rAF p99 | 16.7 [16.7-16.7] | 16.7 [16.7-16.7] | 0% | 1.000 | 16.7 [16.7-16.7] | 16.7 [16.7-16.7] | 0% | 1.000 | 1 | 1 |
| idle rAF p95 (before the scroll) | 16.7 [16.7-16.7] | 16.7 [16.7-16.7] | 0% | 1.000 | 16.7 [16.7-16.7] | 16.7 [16.7-16.7] | 0% | 1.000 | 1 | 1 |
| frames >20 ms | 0 [0-0] | 0 [0-0] | 0 | 1.000 | 0 [0-0] | 0 [0-0] | 0 | 1.000 | - | - |
| work p95 | 4.47 [4.34-4.92] | 4.52 [4.36-5.17] | +1.1% | .198 | 1.7 [1.63-1.88] | 1.66 [1.49-1.81] | -2.4% | .019 | 2.63 | 2.72 |
| work mean | 1.08 [1.02-1.16] | 1.07 [1.01-1.22] | -0.9% | .384 | 0.55 [0.51-0.61] | 0.52 [0.47-0.6] | -5.4% | .011 | 1.96 | 2.05 |
| layout ms | 65.6 [60.3-75.2] | 65.6 [62-75.6] | 0% | .950 | 20.9 [17.4-26.6] | 22.1 [17.3-26.1] | +5.7% | .494 | 3.14 | 2.97 |
| style ms | 34.6 [28.6-38.4] | 35.4 [29.8-39.1] | +2.3% | 1.000 | 8.4 [5.7-11.4] | 8.4 [5.4-11.4] | 0% | .852 | 4.12 | 4.21 |
| script ms | 408.5 [393.3-449] | 438.3 [420.7-482.4] | +7.3% | <.001 | 142.6 [134.6-157.5] | 136.5 [127.1-146.1] | -4.3% | .068 | 2.86 | 3.21 |
| task ms | 923.8 [909-1015.4] | 937.1 [900.7-1059.8] | +1.4% | .034 | 397.4 [385.4-432] | 386.9 [355.7-428.3] | -2.6% | .007 | 2.32 | 2.42 |
| load max in a trial | 9.2 | 27.5 | | | 9.8 | 23.6 | | | | |

#### webkit W0 1x: before base15 (15 rounds, load 5-8.1, median 5.9), after after15 (15 rounds, load 4.6-28, median 6.6); trials repeated: 0 before, 0 after

| metric | S before | S after | change | p | C before | C after | change | p | S/C before | S/C after |
|---|---|---|---|---|---|---|---|---|---|---|
| rAF p50 | 16.7 [16.7-16.8] | 16.7 [16.5-16.8] | 0% | .101 | 16.7 [16.7-16.8] | 16.7 [16.7-16.8] | 0% | .386 | 1 | 1 |
| rAF p95 | 18.1 [18-18.2] | 18.1 [18-28.2] | 0% | .165 | 18.2 [18-18.4] | 18.2 [18-21.2] | 0% | .602 | 0.99 | 0.99 |
| rAF p99 | 18.5 [18.3-19.1] | 18.5 [18.4-39.8] | 0% | .098 | 18.5 [18.3-19.3] | 18.5 [18.4-26] | 0% | .655 | 1 | 1 |
| idle rAF p95 (before the scroll) | 18.2 [17.9-18.4] | 18.2 [18-20.8] | 0% | .653 | 18.2 [17.9-18.5] | 18.2 [18-18.6] | 0% | .166 | 1 | 1 |
| frames >20 ms | 0 [0-2] | 0 [0-47] | 0 | .228 | 0 [0-1] | 0 [0-24] | 0 | .141 | - | - |
| work p95 | 2.04 [2-2.1] | 2 [1.88-2.46] | -2% | .071 | 1 [0.72-1.1] | 0.74 [0.68-1.04] | -26% | .126 | 2.04 | 2.7 |
| work mean | 0.75 [0.74-0.77] | 0.73 [0.7-0.83] | -2.7% | .010 | 0.37 [0.31-0.4] | 0.31 [0.29-0.36] | -14.3% | .018 | 2.03 | 2.31 |
| load max in a trial | 8.1 | 28 | | | 8 | 28 | | | | |

#### webkit W1 1x: before base15 (15 rounds, load 6.7-13.2, median 8.6), after after15 (15 rounds, load 6.3-29.8, median 12.7); trials repeated: 0 before, 0 after

| metric | S before | S after | change | p | C before | C after | change | p | S/C before | S/C after |
|---|---|---|---|---|---|---|---|---|---|---|
| rAF p50 | 16.7 [16.7-16.8] | 16.7 [16.6-16.8] | 0% | .701 | 16.7 [16.7-16.8] | 16.7 [16.6-16.8] | 0% | .439 | 1 | 1 |
| rAF p95 | 17.5 [17.4-18.4] | 18.2 [17.9-22.8] | +4% | <.001 | 17.5 [17.3-19.3] | 18.2 [18.1-20.7] | +4% | .002 | 1 | 1 |
| rAF p99 | 17.6 [17.5-19.1] | 18.6 [18.3-29.2] | +5.7% | <.001 | 17.7 [17.6-22.7] | 19 [18.4-24.7] | +7.3% | .002 | 0.99 | 0.98 |
| idle rAF p95 (before the scroll) | 17.5 [17.3-18.2] | 18.1 [17.6-20.5] | +3.4% | <.001 | 17.5 [17.3-18.1] | 18.2 [18-19.6] | +4% | <.001 | 1 | 0.99 |
| frames >20 ms | 0 [0-3] | 1 [0-34] | 0 -> 1 | .146 | 0 [0-10] | 1 [0-24] | 0 -> 1 | .121 | - | 1 |
| work p95 | 2.04 [2-2.26] | 2.06 [1.94-2.36] | +1% | .722 | 0.72 [0.7-0.78] | 0.7 [0.66-0.8] | -2.8% | .303 | 2.83 | 2.94 |
| work mean | 0.74 [0.73-0.82] | 0.73 [0.71-0.81] | -1.4% | .407 | 0.31 [0.3-0.33] | 0.3 [0.29-0.34] | -3.1% | .147 | 2.36 | 2.41 |
| load max in a trial | 13.2 | 29.8 | | | 12.8 | 29.8 | | | | |

Reading: frame cadence is identical (Chromium 16.7 ms at every percentile, 0 frames over 20 ms; WebKit's differences are its own idle cadence, which moved with C). Frame work is lower or equal (Chromium W0 -7 % p95 and -11 % mean, W1 -7 % and -5 %, WebKit within 3 %). The CDP durations: layout -14 % and -8 % (W0, W1), style -8 % and -4 %, task -8 %, -2 % and +1 %; script time is the one figure that rose (+4.6 % W1, +7.3 % W1 at 4x, p < .001; W0 -1 %, n.s.). Nothing is past 15 %, and S/C work-mean ratios are 1.96 -> 1.93, 1.93 -> 1.92 and 1.96 -> 2.05 (Chromium), 2.03 -> 2.31 and 2.36 -> 2.41 (WebKit, where C's work fell 14 % and S's 3 % and 1 %).

## 5. Counts, B5 and B1

Counts (`counts.mjs`, profiling build, S): the BEFORE runs are `base-counts` and `base2-counts`, the AFTER `after-counts`, `after2-counts` (and `after3-counts` in WebKit and Chromium). The only difference is one element in the document. Three of the four baseline runs had one stray commit each (Chromium hover, 1 commit, at 25 rows in `base-counts` and at 5,025 in `base2-counts`; WebKit patch out of view, 2 commits, in `base-counts`); none of the five AFTER runs has one.

#### counts, chromium

| quantity | before base-counts | before base2-counts | after after-counts | after after2-counts | after after3-counts |
|---|---|---|---|---|---|
| elements per mounted row, 25 rows | {"19":25} | {"19":25} | {"19":25} | {"19":25} | {"19":25} |
| mounted rows, 25 rows | 25 | 25 | 25 | 25 | 25 |
| elements in the document, 25 rows | 514 | 514 | 515 | 515 | 515 |
| patch to a row in view, 25 rows | 1 commit, 1 row | 1 commit, 1 row | 1 commit, 1 row | 1 commit, 1 row | 1 commit, 1 row |
| patch to a row out of view, 25 rows | - | - | - | - | - |
| render of the parent, 25 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows |
| click on one checkbox, 25 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows |
| hover over rows, 25 rows | 1 commit, 0 rows | 0 commits, 0 rows | 0 commits, 0 rows | 0 commits, 0 rows | 0 commits, 0 rows |
| 10 s of sparse updates, commits and rows an event, 25 rows | 1.04 / 2 | 1.04 / 2 | 1 / 2 | 1 / 2 | 1 / 2 |
| addEventListener calls (after mount, scroll, sort, click), 25 rows | 192 | 192 | 192 | 192 | 192 |
| writes to html and body, 25 rows | 0 | 0 | 0 | 0 | 0 |
| elements per mounted row, 1025 rows | {"19":28} | {"19":28} | {"19":28} | {"19":28} | {"19":28} |
| mounted rows, 1025 rows | 28 | 28 | 28 | 28 | 28 |
| elements in the document, 1025 rows | 573 | 573 | 574 | 574 | 574 |
| patch to a row in view, 1025 rows | 1 commit, 1 row | 1 commit, 1 row | 1 commit, 1 row | 1 commit, 1 row | 1 commit, 1 row |
| patch to a row out of view, 1025 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows |
| render of the parent, 1025 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows |
| click on one checkbox, 1025 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows |
| hover over rows, 1025 rows | 0 commits, 0 rows | 0 commits, 0 rows | 0 commits, 0 rows | 0 commits, 0 rows | 0 commits, 0 rows |
| 10 s of sparse updates, commits and rows an event, 1025 rows | 1.04 / 0.04 | 1.06 / 0.04 | 1 / 0.04 | 1 / 0.04 | 1 / 0.04 |
| addEventListener calls (after mount, scroll, sort, click), 1025 rows | 309 | 309 | 309 | 309 | 309 |
| writes to html and body, 1025 rows | 0 | 0 | 0 | 0 | 0 |
| elements per mounted row, 5025 rows | {"19":28} | {"19":28} | {"19":28} | {"19":28} | {"19":28} |
| mounted rows, 5025 rows | 28 | 28 | 28 | 28 | 28 |
| elements in the document, 5025 rows | 573 | 573 | 574 | 574 | 574 |
| patch to a row in view, 5025 rows | 1 commit, 1 row | 1 commit, 1 row | 1 commit, 1 row | 1 commit, 1 row | 1 commit, 1 row |
| patch to a row out of view, 5025 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows |
| render of the parent, 5025 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows |
| click on one checkbox, 5025 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows |
| hover over rows, 5025 rows | 0 commits, 0 rows | 1 commit, 0 rows | 0 commits, 0 rows | 0 commits, 0 rows | 0 commits, 0 rows |
| 10 s of sparse updates, commits and rows an event, 5025 rows | 1 / 0 | 1.02 / 0 | 1 / 0 | 1 / 0 | 1 / 0 |
| addEventListener calls (after mount, scroll, sort, click), 5025 rows | 309 | 309 | 309 | 309 | 309 |
| writes to html and body, 5025 rows | 0 | 0 | 0 | 0 | 0 |

#### counts, webkit

| quantity | before base-counts | before base2-counts | after after-counts | after after2-counts | after after3-counts |
|---|---|---|---|---|---|
| elements per mounted row, 25 rows | {"19":25} | {"19":25} | {"19":25} | {"19":25} | {"19":25} |
| mounted rows, 25 rows | 25 | 25 | 25 | 25 | 25 |
| elements in the document, 25 rows | 514 | 514 | 515 | 515 | 515 |
| patch to a row in view, 25 rows | 1 commit, 1 row | 1 commit, 1 row | 1 commit, 1 row | 1 commit, 1 row | 1 commit, 1 row |
| patch to a row out of view, 25 rows | - | - | - | - | - |
| render of the parent, 25 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows |
| click on one checkbox, 25 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows |
| hover over rows, 25 rows | 0 commits, 0 rows | 0 commits, 0 rows | 0 commits, 0 rows | 0 commits, 0 rows | 0 commits, 0 rows |
| 10 s of sparse updates, commits and rows an event, 25 rows | 1 / 2 | 1.02 / 2 | 1 / 2 | 1 / 2 | 1 / 2 |
| addEventListener calls (after mount, scroll, sort, click), 25 rows | 192 | 192 | 192 | 192 | 192 |
| writes to html and body, 25 rows | 0 | 0 | 0 | 0 | 0 |
| elements per mounted row, 1025 rows | {"19":28} | {"19":28} | {"19":28} | {"19":28} | {"19":28} |
| mounted rows, 1025 rows | 28 | 28 | 28 | 28 | 28 |
| elements in the document, 1025 rows | 573 | 573 | 574 | 574 | 574 |
| patch to a row in view, 1025 rows | 1 commit, 1 row | 1 commit, 1 row | 1 commit, 1 row | 1 commit, 1 row | 1 commit, 1 row |
| patch to a row out of view, 1025 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows |
| render of the parent, 1025 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows |
| click on one checkbox, 1025 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows |
| hover over rows, 1025 rows | 0 commits, 0 rows | 0 commits, 0 rows | 0 commits, 0 rows | 0 commits, 0 rows | 0 commits, 0 rows |
| 10 s of sparse updates, commits and rows an event, 1025 rows | 1 / 0.04 | 1 / 0.04 | 1 / 0.04 | 1 / 0.04 | 1 / 0.04 |
| addEventListener calls (after mount, scroll, sort, click), 1025 rows | 309 | 309 | 309 | 309 | 309 |
| writes to html and body, 1025 rows | 0 | 0 | 0 | 0 | 0 |
| elements per mounted row, 5025 rows | {"19":28} | {"19":28} | {"19":28} | {"19":28} | {"19":28} |
| mounted rows, 5025 rows | 28 | 28 | 28 | 28 | 28 |
| elements in the document, 5025 rows | 573 | 573 | 574 | 574 | 574 |
| patch to a row in view, 5025 rows | 1 commit, 1 row | 1 commit, 1 row | 1 commit, 1 row | 1 commit, 1 row | 1 commit, 1 row |
| patch to a row out of view, 5025 rows | 2 commits, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows |
| render of the parent, 5025 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows |
| click on one checkbox, 5025 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows | 1 commit, 0 rows |
| hover over rows, 5025 rows | 0 commits, 0 rows | 0 commits, 0 rows | 0 commits, 0 rows | 0 commits, 0 rows | 0 commits, 0 rows |
| 10 s of sparse updates, commits and rows an event, 5025 rows | 1.08 / 0 | 1.04 / 0 | 1 / 0 | 1 / 0 | 1 / 0 |
| addEventListener calls (after mount, scroll, sort, click), 5025 rows | 309 | 309 | 309 | 309 | 309 |
| writes to html and body, 5025 rows | 0 | 0 | 0 | 0 | 0 |

#### B5, chromium: plan time of 5,025 rows by 12 columns, ms (cold: a fresh measurer, 30 reps in one page)

| dataset | before base-fit: cold p50 / p95 (rep 1; steady p50 / p95) | before base2-fit: cold p50 / p95 (rep 1; steady p50 / p95) | after after-fit: cold p50 / p95 (rep 1; steady p50 / p95) | after after2-fit: cold p50 / p95 (rep 1; steady p50 / p95) |
|---|---|---|---|---|
| 5025 | 4.58 / 9.81 | 4.61 / 6.79 | 3.84 / 5.41 (8.1; 3.84 / 4.6) | 3.72 / 5.29 (8.2; 3.72 / 4.6) |
| tail-5025 | 7.41 / 8.99 | 6.76 / 8.48 | 5 / 5.32 (5.8; 5 / 5.26) | 4.86 / 5.53 (5.5; 4.86 / 5.44) |
| 1025 | 1.96 / 2.45 | 1.98 / 2.28 | 1.42 / 1.86 (1.7; 1.42 / 1.86) | 1.32 / 1.71 (1.7; 1.32 / 1.7) |
| 25 | 0.33 / 0.42 | 0.33 / 0.41 | 0.27 / 0.33 (0.4; 0.27 / 0.29) | 0.26 / 0.32 (0.4; 0.26 / 0.29) |

| quantity | before base-fit | before base2-fit | after after-fit | after after2-fit |
|---|---|---|---|---|
| warm plan p50, 5025 | 0.54 | 0.48 | 0.5 | 0.54 |
| data change p50, 5025 | 2.88 | 2.86 | 2.84 | 2.87 |
| sampled text widths against the DOM oracle, worst px, 5025 | 0 | 0 | 0 | 0 |
| plan width against the oracle's, worst px, 5025 | 0 | 0 | 0 | 0 |
| width changes in a scroll sweep of the real table (201 positions), 5025 | 0 | 0 | 0 | 0 |
| width changed by a wheel, 5025 | false | false | false | false |
| warm plan p50, tail-5025 | 1.08 | 1.05 | 1.11 | 1.12 |
| data change p50, tail-5025 | 3.41 | 3.1 | 3.22 | 3.24 |
| sampled text widths against the DOM oracle, worst px, tail-5025 | 0 | 0 | 0 | 0 |
| plan width against the oracle's, worst px, tail-5025 | 0 | 0 | 0 | 0 |
| width changes in a scroll sweep of the real table (201 positions), tail-5025 | 0 | 0 | 0 | 0 |
| width changed by a wheel, tail-5025 | false | false | false | false |

#### B5, webkit: plan time of 5,025 rows by 12 columns, ms (cold: a fresh measurer, 30 reps in one page)

| dataset | before base-fit: cold p50 / p95 (rep 1; steady p50 / p95) | before base2-fit: cold p50 / p95 (rep 1; steady p50 / p95) | after after-fit: cold p50 / p95 (rep 1; steady p50 / p95) | after after2-fit: cold p50 / p95 (rep 1; steady p50 / p95) |
|---|---|---|---|---|
| 5025 | 6.18 / 7.5 | 6.26 / 8.06 | 3.52 / 4.54 (7.2; 3.52 / 4.12) | 3.68 / 4.88 (7.8; 3.68 / 4.14) |
| tail-5025 | 3.2 / 10.58 | 3.18 / 11.08 | 3.02 / 5.24 (5.6; 3.02 / 5.06) | 2.54 / 4.78 (5.2; 2.54 / 4.58) |
| 1025 | 0.82 / 1.5 | 0.86 / 1.54 | 0.78 / 0.94 (1.4; 0.78 / 0.9) | 0.78 / 0.9 (1.3; 0.78 / 0.82) |
| 25 | 0.14 / 0.2 | 0.14 / 0.2 | 0.16 / 0.18 (0.3; 0.16 / 0.16) | 0.14 / 0.18 (0.3; 0.14 / 0.16) |

| quantity | before base-fit | before base2-fit | after after-fit | after after2-fit |
|---|---|---|---|---|
| warm plan p50, 5025 | 0.6 | 0.6 | 0.38 | 0.38 |
| data change p50, 5025 | 2.52 | 2.56 | 2.06 | 1.98 |
| sampled text widths against the DOM oracle, worst px, 5025 | 0 | 0 | 0 | 0 |
| plan width against the oracle's, worst px, 5025 | 0 | 0 | 0 | 0 |
| width changes in a scroll sweep of the real table (201 positions), 5025 | 0 | 0 | 0 | 0 |
| width changed by a wheel, 5025 | false | false | false | false |
| warm plan p50, tail-5025 | 1.74 | 1.84 | 0.84 | 0.82 |
| data change p50, tail-5025 | 3.78 | 3.84 | 2.38 | 2.36 |
| sampled text widths against the DOM oracle, worst px, tail-5025 | 1 | 1 | 1 | 1 |
| plan width against the oracle's, worst px, tail-5025 | 0 | 0 | 0 | 0 |
| width changes in a scroll sweep of the real table (201 positions), tail-5025 | 0 | 0 | 0 | 0 |
| width changed by a wheel, tail-5025 | false | false | false | false |

#### B1: bulk re-mount of a 60-row window, ms (150 runs: 30 jumps by 5 pages; budget p50 at most 16.7, p95 at most 33.4)

| engine | run | p50 | p95 | max | page p50s | load |
|---|---|---|---|---|---|---|
| chromium | before base-w3 | 3.8 | 4.3 | 5.8 | 3.7, 3.8, 3.8, 3.8, 3.8 | 9.8-10 |
| chromium | before base2-w3 | 3.8 | 8.1 | 9.2 | 3.8, 3.9, 3.8, 3.7, 3.7 | 5.3-5.9 |
| chromium | after after-w3 | 4.6 | 5.4 | 11 | 4.3, 4.6, 4.6, 4.6, 4.6 | 26.7-44.9 |
| chromium | after after2-w3 | 4 | 8 | 8.7 | 4.2, 3.9, 3.8, 4, 4.2 | 4.9-5.1 |
| webkit | before base-w3 | 11.3 | 12 | 12.7 | 11.3, 11.4, 11.2, 11.2, 11.4 | 11.9-13.1 |
| webkit | before base2-w3 | 11 | 11.8 | 12.1 | 11, 10.8, 10.9, 11, 11 | 7.3-7.4 |
| webkit | after after-w3 | 10.9 | 11.6 | 12.2 | 10.9, 11.1, 10.9, 10.8, 10.8 | 5.3-5.7 |
| webkit | after after2-w3 | 10.9 | 12.1 | 13.6 | 10.9, 11.4, 11, 10.8, 10.8 | 5.7-6.3 |

The first B1 run in Chromium (`after-w3-chromium`, load 26.7 to 44.9 for the whole run) is the slow one (p50 4.6); the repeat on a clean machine (4.0 / 8.0) is the baseline's repeat (3.8 / 8.1).

## 6. The column workloads (`columns.mjs`, 10 rounds, 3 for counts)

Configs: `s` the shipped kit with its widths in a layout and `onLayoutChange` (handles, draggable headers; visibility and order as the caller's `columns` array), `r` the old table, `pb` the resize prototype of campaign 1 (P-B: planner outside React, `<col>` writes a frame, one commit at the release). `r` and `pb` are unchanged code and ran in both campaigns: where they move between campaigns, that is the session, and the `s` row is read against the controls of its own run. `before s` is campaign 1's kit before the work (`cv`, `co`, `ch` only: it had no handle).

### Resize (CR), live and under updates, in both engines

The shipped kit does what P-B did: it follows the pointer in one frame (handled-to-frame p50 1.8 ms, follow p50 1 ms), commits nothing while the pointer moves, and writes 5.9 ms of style against the old table's 662; it holds every frame at 1x and at 4x CPU in Chromium. In WebKit the old table is 24.5 % to 72 % of frames over 20 ms (it worsens with load), the kit 0 to 2.2 % (the 2.2 % is two trials at load 10 to 21; the same two configs at load 4 to 7, 20 rounds: `s` 0 %, `pb` 0 %, section 7).

#### after1-chromium-cr0 against cam1-chromium-cr0

before: 80 trials (load 4.1-12.2, median 5.4); after: 30 trials (load 3.6-6.9, median 5.2).

| run | config | trials | handled-to-frame p50 | p95 | p99 | max | follow p50 | follow p95 | frames | interval p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | long tasks | heap KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| before | r | 10 | 12.2 | 22.3 | 32.7 | 85.1 | 8.9 | 17.5 | 1237 | 16.7 | 50 | 0.57 | 13.2 | 18.62 | 56.3 | 661.9 | 217.6 | 0 | 199 |
| after | r | 10 | 12 | 22.8 | 27.2 | 35.6 | 8.8 | 18.1 | 1244 | 16.7 | 33.3 | 0.16 | 13.47 | 15.49 | 58.2 | 672.5 | 215.8 | 0 | 193 |
| before | pb | 10 | 1.7 | 2.9 | 4.5 | 5.9 | 0.9 | 1 | 1239 | 16.7 | 16.7 | 0 | 1.86 | 2.66 | 42.8 | 7.6 | 15.1 | 0 | 135 |
| after | pb | 10 | 1.7 | 4 | 5 | 6.7 | 0.9 | 1.1 | 1240 | 16.7 | 16.7 | 0 | 1.79 | 1.92 | 41.2 | 7.5 | 14.7 | 0 | 133 |
| after | s | 10 | 1.8 | 4.9 | 5.2 | 6.4 | 1 | 3.2 | 1238 | 16.7 | 16.7 | 0 | 1.88 | 2.19 | 32.6 | 5.9 | 13.9 | 0 | 23 |

per-trial changes, before -> after (the median of one number a trial; p is Mann-Whitney):

| pair | work p95 | frames >20 ms | script ms | style ms | layout ms |
|---|---|---|---|---|---|
| r -> r | +2.2% (.140) | 0 (.957) | -0.8% (.850) | +1.6% (.623) | +3.4% (.212) |
| pb -> pb | -0.6% (.850) | 0 (1.000) | -2.6% (.149) | -1.3% (.570) | -3.7% (.307) |
| pb -> s | +3.9% (.075) | 0 (1.000) | -7.9% (.044) | -22.4% (.241) | -23.8% (.290) |

#### after1-chromium-cr1 against cam1-chromium-cr1

before: 70 trials (load 4.1-16.6, median 7.1); after: 30 trials (load 5.5-20.3, median 12.5).

| run | config | trials | handled-to-frame p50 | p95 | p99 | max | follow p50 | follow p95 | frames | interval p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | long tasks | heap KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| before | r | 10 | 11.1 | 21.7 | 26 | 34 | 8.7 | 17.2 | 1240 | 16.7 | 33.3 | 0.24 | 12.78 | 14.71 | 56.5 | 653.6 | 248.2 | 0 | 259 |
| after | r | 10 | 11.5 | 22.4 | 29.4 | 36.9 | 8.9 | 17.6 | 1246 | 16.7 | 33.3 | 0.08 | 13.2 | 15.2 | 57.1 | 674.9 | 257.6 | 0 | 281 |
| before | pb | 10 | 1.7 | 5.2 | 5.9 | 8.5 | 0.9 | 1 | 1241 | 16.7 | 16.7 | 0 | 1.78 | 1.93 | 38 | 6.9 | 73.1 | 0 | 4296 |
| after | pb | 10 | 1.8 | 4.9 | 5.9 | 23.2 | 1 | 2 | 1241 | 16.7 | 33.3 | 0.08 | 2.28 | 2.78 | 42.1 | 7.2 | 74.3 | 0 | 4316 |
| after | s | 10 | 1.8 | 3.6 | 4.1 | 7.6 | 1 | 1.2 | 1237 | 16.7 | 16.7 | 0 | 2.24 | 3.16 | 42.9 | 7.5 | 66.3 | 0 | 182 |

per-trial changes, before -> after (the median of one number a trial; p is Mann-Whitney):

| pair | work p95 | frames >20 ms | script ms | style ms | layout ms |
|---|---|---|---|---|---|
| r -> r | +4% (.121) | 0 (.543) | +3.8% (.009) | +3.3% (.026) | +1.1% (.762) |
| pb -> pb | +2.3% (.009) | 0 (.368) | +1.6% (.623) | +4.3% (.790) | +10.8% (.364) |
| pb -> s | +5.6% (<.001) | 0 (1.000) | -9.3% (<.001) | +8.7% (.543) | +12.9% (.186) |

#### after1-chromium-cr0-identity against cam1-chromium-cr0-identity

before: 50 trials (load 3.7-9.4, median 5.6); after: 30 trials (load 5.4-15.3, median 9.6).

| run | config | trials | handled-to-frame p50 | p95 | p99 | max | follow p50 | follow p95 | frames | interval p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | long tasks | heap KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| before | r | 10 | 11.4 | 22.5 | 27.5 | 38.7 | 8.7 | 17.5 | 1239 | 16.7 | 33.3 | 0.24 | 13.63 | 15.82 | 55 | 655.2 | 212.2 | 0 | 196 |
| after | r | 10 | 12 | 24.3 | 31 | 38.5 | 8.9 | 18.1 | 1236 | 16.7 | 33.3 | 0.73 | 14.42 | 16.79 | 58.8 | 673.6 | 220.5 | 0 | 187 |
| before | pb | 10 | 1.8 | 4.9 | 5.6 | 5.9 | 1 | 1.1 | 1238 | 16.7 | 16.7 | 0 | 1.96 | 2.14 | 33.5 | 5.9 | 14.1 | 0 | 136 |
| after | pb | 10 | 1.9 | 5.5 | 5.8 | 20 | 1 | 3.7 | 1240 | 16.7 | 16.7 | 0 | 2.05 | 2.16 | 33.1 | 5.6 | 15 | 0 | 134 |
| after | s | 10 | 1.9 | 5.1 | 5.7 | 5.9 | 1 | 1.3 | 1241 | 16.7 | 16.7 | 0 | 2.13 | 2.34 | 43.8 | 6.9 | 14.5 | 0 | 28 |

per-trial changes, before -> after (the median of one number a trial; p is Mann-Whitney):

| pair | work p95 | frames >20 ms | script ms | style ms | layout ms |
|---|---|---|---|---|---|
| r -> r | +3.5% (.162) | 0 (.278) | +3.9% (.007) | +2.8% (.104) | +6.9% (.038) |
| pb -> pb | +2.6% (.173) | 0 (1.000) | +6.4% (.053) | -5.1% (.879) | -1.2% (.734) |
| pb -> s | +0.5% (.256) | 0 (1.000) | +2.8% (.307) | +16.9% (.820) | +30.7% (.472) |

#### after1-chromium-cr0-net150 against cam1-chromium-cr0-net150

before: 40 trials (load 5.9-13.8, median 7.3); after: 20 trials (load 5.5-13.5, median 7.7).

| run | config | trials | handled-to-frame p50 | p95 | p99 | max | follow p50 | follow p95 | frames | interval p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | long tasks | heap KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| before | pb | 10 | 1.7 | 3.6 | 4 | 5.6 | 0.9 | 1.1 | 1238 | 16.7 | 16.7 | 0 | 1.84 | 1.96 | 41.4 | 9.6 | 14.3 | 0 | 136 |
| after | pb | 10 | 1.7 | 4.3 | 5.7 | 6.7 | 0.9 | 1 | 1241 | 16.7 | 16.7 | 0 | 1.82 | 3.06 | 42.8 | 9.8 | 15.2 | 0 | 132 |
| after | s | 10 | 1.7 | 2.9 | 3.8 | 4.9 | 0.9 | 1.1 | 1240 | 16.7 | 16.7 | 0 | 1.88 | 2.51 | 44 | 9.7 | 16.4 | 0 | 57 |

per-trial changes, before -> after (the median of one number a trial; p is Mann-Whitney):

| pair | work p95 | frames >20 ms | script ms | style ms | layout ms |
|---|---|---|---|---|---|
| pb -> pb | +1.7% (.520) | 0 (1.000) | +6.3% (.401) | +2.1% (.939) | +3.4% (.880) |
| pb -> s | +1.7% (.623) | 0 (1.000) | +14.7% (<.001) | +1% (.909) | +6.3% (.162) |

#### after1-webkit-cr0 against cam1-webkit-cr0

before: 80 trials (load 4-17, median 9.4); after: 30 trials (load 8.6-22.2, median 12.7).

| run | config | trials | handled-to-frame p50 | p95 | p99 | max | follow p50 | follow p95 | frames | interval p99 | max | over 20 ms % | work p95 | p99 |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| before | r | 10 | 52.9 | 58.9 | 60.9 | 64.9 | 16.4 | 17.4 | 1073 | 26 | 39.3 | 24.51 | 41.28 | 42.74 |
| after | r | 10 | 54.8 | 62.6 | 65.3 | 76.3 | 17.1 | 18.3 | 1007 | 37.4 | 55.8 | 50.74 | 44.04 | 46.68 |
| before | pb | 10 | 7.4 | 19.3 | 21 | 23.3 | 4.3 | 14.8 | 1232 | 19.1 | 28.1 | 0.41 | 3.7 | 4.04 |
| after | pb | 10 | 5.3 | 18.3 | 20.8 | 23.1 | 2.3 | 4.1 | 1232 | 18.9 | 21.1 | 0.32 | 3.82 | 4.12 |
| after | s | 10 | 5.5 | 9.2 | 19.5 | 21.1 | 2.9 | 5 | 1232 | 21.7 | 36.8 | 2.19 | 3.84 | 4.76 |

per-trial changes, before -> after (the median of one number a trial; p is Mann-Whitney):

| pair | work p95 | frames >20 ms | script ms | style ms | layout ms |
|---|---|---|---|---|---|
| r -> r | +4.6% (.011) | +246.2% (.034) | - () | - () | - () |
| pb -> pb | +1.1% (.472) | 0 (.925) | - () | - () | - () |
| pb -> s | +2.9% (.520) | 0 -> 1 (.212) | - () | - () | - () |

#### after1-webkit-cr1 against cam1-webkit-cr1

before: 70 trials (load 3.4-7, median 4.4); after: 30 trials (load 8.6-19.8, median 12.2).

| run | config | trials | handled-to-frame p50 | p95 | p99 | max | follow p50 | follow p95 | frames | interval p99 | max | over 20 ms % | work p95 | p99 |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| before | r | 10 | 52.6 | 57.1 | 58.9 | 62.1 | 16.3 | 18.2 | 1081 | 26.4 | 37 | 19.89 | 40.56 | 42.1 |
| after | r | 10 | 55.1 | 59.9 | 63 | 64.7 | 16.8 | 18.5 | 1060 | 26 | 35.8 | 31.42 | 42.3 | 45.18 |
| before | pb | 10 | 6 | 17.8 | 20.1 | 22.8 | 3 | 4.3 | 1231 | 18.2 | 20.4 | 0.08 | 3.58 | 4.06 |
| after | pb | 10 | 5.5 | 18.8 | 20.7 | 21.5 | 2.2 | 4.7 | 1232 | 18.5 | 19.7 | 0 | 3.5 | 3.68 |
| after | s | 10 | 5.3 | 7.3 | 8.4 | 20.8 | 2.3 | 3.8 | 1230 | 18.6 | 21.8 | 0.41 | 3.46 | 3.62 |

per-trial changes, before -> after (the median of one number a trial; p is Mann-Whitney):

| pair | work p95 | frames >20 ms | script ms | style ms | layout ms |
|---|---|---|---|---|---|
| r -> r | +2.5% (<.001) | +18.2% (.057) | - () | - () | - () |
| pb -> pb | -2.3% (.223) | 0 (.368) | - () | - () | - () |
| pb -> s | -3.4% (.075) | 0 (.278) | - () | - () | - () |

#### after1-webkit-cr0-identity against cam1-webkit-cr0-identity

before: 50 trials (load 3.6-5.6, median 4.6); after: 30 trials (load 9.8-16.6, median 11.6).

| run | config | trials | handled-to-frame p50 | p95 | p99 | max | follow p50 | follow p95 | frames | interval p99 | max | over 20 ms % | work p95 | p99 |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| before | r | 10 | 27.8 | 40.2 | 55.3 | 60.3 | 16.9 | 28.8 | 912 | 36.8 | 47.2 | 39.14 | 38.36 | 39.48 |
| after | r | 10 | 24.5 | 38.8 | 41.2 | 47.8 | 19.1 | 29 | 848 | 39.7 | 46.5 | 72.05 | 38.18 | 40.34 |
| before | pb | 10 | 6 | 8.4 | 20.5 | 22.9 | 2 | 4.1 | 1229 | 18.9 | 20.4 | 0.08 | 3.74 | 3.96 |
| after | pb | 10 | 6.2 | 7.7 | 8.3 | 21.1 | 2.9 | 4.1 | 1230 | 18.4 | 20.3 | 0.08 | 4.02 | 4.24 |
| after | s | 10 | 5.4 | 19.8 | 20.9 | 32.9 | 2 | 3.8 | 1232 | 18.5 | 28.3 | 0.24 | 4.06 | 4.18 |

per-trial changes, before -> after (the median of one number a trial; p is Mann-Whitney):

| pair | work p95 | frames >20 ms | script ms | style ms | layout ms |
|---|---|---|---|---|---|
| r -> r | -3.2% (.121) | +62.9% (<.001) | - () | - () | - () |
| pb -> pb | +7.6% (.003) | 0 (1.000) | - () | - () | - () |
| pb -> s | +6% (.007) | 0 (.301) | - () | - () | - () |

#### after1-webkit-cr0-net150 against cam1-webkit-cr0-net150

before: 40 trials (load 4.1-7.4, median 5.4); after: 20 trials (load 8.7-14.6, median 11.1).

| run | config | trials | handled-to-frame p50 | p95 | p99 | max | follow p50 | follow p95 | frames | interval p99 | max | over 20 ms % | work p95 | p99 |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| before | pb | 10 | 5.7 | 17.6 | 20.3 | 24.3 | 2.6 | 4.4 | 1230 | 18.6 | 30.9 | 0.33 | 3.7 | 3.94 |
| after | pb | 10 | 5.1 | 7.4 | 18.5 | 21.2 | 2.5 | 4 | 1232 | 18.1 | 24.2 | 0.24 | 3.52 | 3.68 |
| after | s | 10 | 6.1 | 7.8 | 20.1 | 22.7 | 3.4 | 4 | 1231 | 19.3 | 21.9 | 0.41 | 3.56 | 3.82 |

per-trial changes, before -> after (the median of one number a trial; p is Mann-Whitney):

| pair | work p95 | frames >20 ms | script ms | style ms | layout ms |
|---|---|---|---|---|---|
| pb -> pb | -1.1% (.650) | 0 (.764) | - () | - () | - () |
| pb -> s | -2.3% (1.000) | 0 (.278) | - () | - () | - () |

#### after1-chromium-cr0-4x against cam1-chromium-cr0-4x

before: 42 trials (load 6.3-19.9, median 9.1); after: 30 trials (load 7.3-10.4, median 8.4).

| run | config | trials | handled-to-frame p50 | p95 | p99 | max | follow p50 | follow p95 | frames | interval p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | long tasks | heap KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| before | r | 6 | 75.6 | 249.5 | 426.3 | 475.9 | 40.4 | 79.4 | 470 | 100 | 116.7 | 39.79 | 175.56 | 366.41 | 97.4 | 1046.4 | 397.9 | 7 | 175 |
| after | r | 10 | 67 | 292.2 | 389.1 | 452.3 | 41.9 | 83.2 | 805 | 83.3 | 100 | 37.76 | 231.13 | 315.07 | 98.1 | 1041.1 | 395.7 | 7 | 163 |
| before | pb | 6 | 7.2 | 9.5 | 13.2 | 20.7 | 3.8 | 4.7 | 743 | 16.7 | 33.3 | 0.13 | 8.1 | 8.8 | 148 | 24.6 | 34.9 | 0 | 140 |
| after | pb | 10 | 7.8 | 10.8 | 11.8 | 12.7 | 4 | 4.8 | 1233 | 16.7 | 33.3 | 0.73 | 8.49 | 9.03 | 169.6 | 28.4 | 44.8 | 0 | 135 |
| after | s | 10 | 8.1 | 10.6 | 11.9 | 25.4 | 4.2 | 4.9 | 1233 | 16.7 | 33.3 | 0.81 | 8.76 | 9.21 | 192.9 | 33 | 46.7 | 0 | 21 |

per-trial changes, before -> after (the median of one number a trial; p is Mann-Whitney):

| pair | work p95 | frames >20 ms | script ms | style ms | layout ms |
|---|---|---|---|---|---|
| r -> r | +52.6% (.957) | +3.2% (.869) | -0.6% (.957) | -0.5% (.481) | +0.7% (.704) |
| pb -> pb | +4.3% (.115) | 0 (.811) | +28.4% (.026) | +15.4% (.212) | +14.6% (.175) |
| pb -> s | +10.2% (.026) | 0 (.186) | +33.8% (.074) | +34.1% (.093) | +30.3% (.074) |

#### after1-chromium-cv against cam1-chromium-cv

before: 16 trials (load 5.3-10.7, median 6.1); after: 20 trials (load 3.4-5.6, median 4.8).

| run | config | trials | handled-to-frame p50 | p95 | p99 | max | follow p50 | follow p95 | frames | interval p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | long tasks | heap KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| before | s | 8 | 8 | 16.8 | 20.5 | 21.2 | - | - | 480 | 16.7 | 16.7 | 0 | 0.87 | 1.04 | 11.6 | 22 | 93.7 | 0 | 263 |
| after | s | 10 | 7.8 | 19.7 | 20.9 | 21.4 | - | - | 600 | 16.7 | 16.7 | 0 | 0.99 | 1.56 | 14.6 | 34.1 | 75.1 | 0 | 310 |
| before | pb | 8 | 8.6 | 19.9 | 21.1 | 21.1 | - | - | 480 | 16.7 | 16.7 | 0 | 0.87 | 0.96 | 11.9 | 22.2 | 98.8 | 0 | 492 |
| after | pb | 10 | 14.6 | 18.7 | 19.4 | 21.3 | - | - | 600 | 16.7 | 33.3 | 0.17 | 0.91 | 1.39 | 12.2 | 26.3 | 118.8 | 0 | 503 |

per-trial changes, before -> after (the median of one number a trial; p is Mann-Whitney):

| pair | work p95 | frames >20 ms | script ms | style ms | layout ms |
|---|---|---|---|---|---|
| s -> s | +12.7% (.032) | 0 (1.000) | -19.9% (<.001) | +55% (<.001) | +25.9% (<.001) |
| pb -> pb | +4.6% (.028) | 0 (.434) | +20.2% (.029) | +18.5% (.002) | +2.5% (.074) |

#### after1-chromium-co against cam1-chromium-co

before: 16 trials (load 6.8-16.1, median 10.7); after: 20 trials (load 3.3-5.4, median 4.6).

| run | config | trials | handled-to-frame p50 | p95 | p99 | max | follow p50 | follow p95 | frames | interval p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | long tasks | heap KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| before | s | 8 | 7.1 | 17 | 21.2 | 21.8 | - | - | 480 | 16.7 | 16.7 | 0 | 0.9 | 1 | 15.2 | 5.4 | 91.2 | 0 | 238 |
| after | s | 10 | 7.1 | 20.2 | 20.8 | 21.2 | - | - | 600 | 16.7 | 16.7 | 0 | 1.44 | 1.65 | 23.7 | 8.3 | 78.3 | 0 | 276 |
| before | pb | 8 | 5.8 | 20.5 | 21 | 21.1 | - | - | 480 | 16.7 | 16.7 | 0 | 0.86 | 0.93 | 15 | 5.5 | 94.1 | 0 | 472 |
| after | pb | 10 | 14.8 | 20.1 | 20.7 | 21.2 | - | - | 600 | 16.7 | 16.7 | 0 | 0.88 | 1.44 | 16.7 | 6.3 | 122.7 | 0 | 485 |

per-trial changes, before -> after (the median of one number a trial; p is Mann-Whitney):

| pair | work p95 | frames >20 ms | script ms | style ms | layout ms |
|---|---|---|---|---|---|
| s -> s | +81.8% (.001) | 0 (1.000) | -14.1% (<.001) | +53.7% (<.001) | +55.9% (<.001) |
| pb -> pb | +13.2% (.265) | 0 (1.000) | +30.4% (.002) | +14.5% (.005) | +11.3% (<.001) |

#### after1-chromium-ch against cam1-chromium-ch

before: 16 trials (load 6.1-7.2, median 6.6); after: 20 trials (load 3.6-5.2, median 4.3).

| run | config | trials | handled-to-frame p50 | p95 | p99 | max | follow p50 | follow p95 | frames | interval p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | long tasks | heap KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| before | s | 8 | - | - | - | - | - | - | 2400 | 16.7 | 16.7 | 0 | 0.1 | 0.13 | 0 | 0.4 | 27.7 | 0 | 133 |
| after | s | 10 | - | - | - | - | - | - | 3001 | 16.7 | 16.7 | 0 | 0.15 | 0.25 | 0 | 0.4 | 34.8 | 0 | 146 |
| before | pb | 8 | - | - | - | - | - | - | 2399 | 16.7 | 16.7 | 0 | 0.12 | 0.29 | 0 | 0.4 | 27.7 | 0 | 56 |
| after | pb | 10 | - | - | - | - | - | - | 3002 | 16.7 | 16.7 | 0 | 0.15 | 0.24 | 0 | 0.4 | 33.9 | 0 | 56 |

per-trial changes, before -> after (the median of one number a trial; p is Mann-Whitney):

| pair | work p95 | frames >20 ms | script ms | style ms | layout ms |
|---|---|---|---|---|---|
| s -> s | +50% (<.001) | 0 (1.000) | +25.6% (<.001) | 0% (.058) | 0 (1.000) |
| pb -> pb | +50% (.037) | 0 (1.000) | +22.4% (.001) | 0% (.578) | 0 (1.000) |

#### after1-webkit-cv against cam1-webkit-cv

before: 16 trials (load 3-4.9, median 3.8); after: 20 trials (load 6.4-10.2, median 8.1).

| run | config | trials | handled-to-frame p50 | p95 | p99 | max | follow p50 | follow p95 | frames | interval p99 | max | over 20 ms % | work p95 | p99 |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| before | s | 8 | 14.5 | 16.8 | 17.8 | 17.8 | - | - | 480 | 19.2 | 19.9 | 0 | 3.1 | 3.32 |
| after | s | 10 | 16.4 | 18.3 | 19.7 | 22.7 | - | - | 600 | 18.7 | 20.4 | 0.17 | 3.3 | 3.58 |
| before | pb | 8 | 15.5 | 17.6 | 18.6 | 19.4 | - | - | 480 | 19.3 | 20.1 | 0.21 | 3.1 | 3.24 |
| after | pb | 10 | 14.2 | 16.9 | 17.5 | 18.1 | - | - | 600 | 18.7 | 19.1 | 0 | 3.32 | 3.62 |

per-trial changes, before -> after (the median of one number a trial; p is Mann-Whitney):

| pair | work p95 | frames >20 ms | script ms | style ms | layout ms |
|---|---|---|---|---|---|
| s -> s | +5.3% (.003) | 0 (.434) | - () | - () | - () |
| pb -> pb | +4.5% (.082) | 0 (.314) | - () | - () | - () |

#### after1-webkit-co against cam1-webkit-co

before: 16 trials (load 3-7.2, median 4.8); after: 20 trials (load 5.8-22.9, median 7.5).

| run | config | trials | handled-to-frame p50 | p95 | p99 | max | follow p50 | follow p95 | frames | interval p99 | max | over 20 ms % | work p95 | p99 |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| before | s | 8 | 14 | 16.9 | 18.7 | 19.3 | - | - | 480 | 19 | 19.6 | 0 | 3.32 | 3.98 |
| after | s | 10 | 15.2 | 18.4 | 19.3 | 22.7 | - | - | 600 | 20.5 | 49 | 1.5 | 3.6 | 4.46 |
| before | pb | 8 | 14.1 | 17.5 | 18.9 | 19.3 | - | - | 480 | 19.2 | 20.3 | 0.21 | 3.32 | 3.58 |
| after | pb | 10 | 14.9 | 17.8 | 19.5 | 19.9 | - | - | 600 | 18.7 | 26.2 | 0.33 | 3.64 | 3.86 |

per-trial changes, before -> after (the median of one number a trial; p is Mann-Whitney):

| pair | work p95 | frames >20 ms | script ms | style ms | layout ms |
|---|---|---|---|---|---|
| s -> s | +5.5% (.002) | 0 (.058) | - () | - () | - () |
| pb -> pb | +4.3% (.016) | 0 (.731) | - () | - () | - () |

#### after1-webkit-ch against cam1-webkit-ch

before: 16 trials (load 4.2-6.3, median 4.9); after: 20 trials (load 7.1-18.8, median 8.3).

| run | config | trials | handled-to-frame p50 | p95 | p99 | max | follow p50 | follow p95 | frames | interval p99 | max | over 20 ms % | work p95 | p99 |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| before | s | 8 | - | - | - | - | - | - | 2400 | 18.5 | 30.3 | 0.08 | 0.54 | 0.7 |
| after | s | 10 | - | - | - | - | - | - | 2999 | 18.6 | 30 | 0.17 | 0.38 | 0.44 |
| before | pb | 8 | - | - | - | - | - | - | 2399 | 18.7 | 25.2 | 0.25 | 0.56 | 0.72 |
| after | pb | 10 | - | - | - | - | - | - | 3001 | 18.6 | 24.8 | 0.13 | 0.38 | 0.44 |

per-trial changes, before -> after (the median of one number a trial; p is Mann-Whitney):

| pair | work p95 | frames >20 ms | script ms | style ms | layout ms |
|---|---|---|---|---|---|
| s -> s | -26.9% (<.001) | 0 (.485) | - () | - () | - () |
| pb -> pb | -26.9% (<.001) | 0 (.807) | - () | - () | - () |

#### after1-chromium-cr0-count against cam1-chromium-cr0-count

before: 18 trials (load 9.6-13.9, median 12.4); after: 9 trials (load 6.9-8.6, median 7.8).

| run | config | trials | commits | during the drag | after the release | per press | rows rendered | cell renders |
|---|---|---|---|---|---|---|---|---|
| before | r | 3 | 213 | 211 | 2 | - | 0 | 0 |
| after | r | 3 | 213 | 211 | 2 | - | 0 | 0 |
| before | pb | 3 | 1 | 0 | 1 | - | 0 | 0 |
| after | pb | 3 | 1 | 0 | 1 | - | 0 | 0 |
| before | s | no trial | | | | | | |
| after | s | 3 | 0 | 0 | 0 | - | 0 | 0 |

#### after1-chromium-cr0-identity-count against cam1-chromium-cr0-identity-count

before: 15 trials (load 9.1-10.5, median 9.4); after: 9 trials (load 5.9-7.2, median 6.3).

| run | config | trials | commits | during the drag | after the release | per press | rows rendered | cell renders |
|---|---|---|---|---|---|---|---|---|
| before | r | 3 | 221 | 219 | 2 | - | 0 | 0 |
| after | r | 3 | 207 | 205 | 2 | - | 0 | 0 |
| before | pb | 3 | 1 | 0 | 1 | - | 0 | 0 |
| after | pb | 3 | 1 | 0 | 1 | - | 0 | 0 |
| before | s | no trial | | | | | | |
| after | s | 3 | 0 | 0 | 0 | - | 0 | 0 |

#### after1-chromium-cv-count against cam1-chromium-cv-count

before: 6 trials (load 9.7-23.4, median 20.1); after: 6 trials (load 5.6-7.9, median 6.9).

| run | config | trials | commits | during the drag | after the release | per press | rows rendered | cell renders |
|---|---|---|---|---|---|---|---|---|
| before | r | no trial | | | | | | |
| after | r | no trial | | | | | | |
| before | pb | 3 | 20 | - | - | 1 | 560 | 8680 |
| after | pb | 3 | 20 | - | - | 1 | 560 | 8680 |
| before | s | 3 | 20 | - | - | 1 | 560 | 8680 |
| after | s | 3 | 20 | - | - | 1 | 560 | 8680 |

#### after1-chromium-co-count against cam1-chromium-co-count

before: 6 trials (load 9.8-17.4, median 12.4); after: 6 trials (load 6.1-8.4, median 6.9).

| run | config | trials | commits | during the drag | after the release | per press | rows rendered | cell renders |
|---|---|---|---|---|---|---|---|---|
| before | r | no trial | | | | | | |
| after | r | no trial | | | | | | |
| before | pb | 3 | 20 | - | - | 1 | 560 | 8960 |
| after | pb | 3 | 20 | - | - | 1 | 560 | 8960 |
| before | s | 3 | 20 | - | - | 1 | 560 | 8960 |
| after | s | 3 | 20 | - | - | 1 | 560 | 8960 |

#### after3-chromium-cr0-count-net150 against -

before: 0 trials (); after: 6 trials (load 3.1-5.4, median 3.4).

| run | config | trials | commits | during the drag | after the release | per press | rows rendered | cell renders |
|---|---|---|---|---|---|---|---|---|
| after | s | 3 | 2 | 0 | 2 | - | 0 | 0 |
| after | pb | 3 | 1 | 0 | 1 | - | 0 | 0 |

#### after1-webkit-cr0-count against cam1-webkit-cr0-count

before: 18 trials (load 4.9-7.4, median 5.4); after: 9 trials (load 9.2-22.8, median 20.9).

| run | config | trials | commits | during the drag | after the release | per press | rows rendered | cell renders |
|---|---|---|---|---|---|---|---|---|
| before | r | 3 | 207 | 205 | 2 | - | 0 | 0 |
| after | r | 3 | 189 | 187 | 2 | - | 0 | 0 |
| before | pb | 3 | 1 | 0 | 1 | - | 0 | 0 |
| after | pb | 3 | 1 | 0 | 1 | - | 0 | 0 |
| before | s | no trial | | | | | | |
| after | s | 3 | 0 | 0 | 0 | - | 0 | 0 |

#### after1-webkit-cr0-identity-count against cam1-webkit-cr0-identity-count

before: 15 trials (load 5.1-6.7, median 5.6); after: 9 trials (load 14.3-22.8, median 17.7).

| run | config | trials | commits | during the drag | after the release | per press | rows rendered | cell renders |
|---|---|---|---|---|---|---|---|---|
| before | r | 3 | 173 | 171 | 2 | - | 0 | 0 |
| after | r | 3 | 163 | 161 | 2 | - | 0 | 0 |
| before | pb | 3 | 1 | 0 | 1 | - | 0 | 0 |
| after | pb | 3 | 1 | 0 | 1 | - | 0 | 0 |
| before | s | no trial | | | | | | |
| after | s | 3 | 0 | 0 | 0 | - | 0 | 0 |

#### after1-webkit-cv-count against cam1-webkit-cv-count

before: 6 trials (load 3.8-5.5, median 4.8); after: 6 trials (load 12.3-17.9, median 14.3).

| run | config | trials | commits | during the drag | after the release | per press | rows rendered | cell renders |
|---|---|---|---|---|---|---|---|---|
| before | r | no trial | | | | | | |
| after | r | no trial | | | | | | |
| before | pb | 3 | 20 | - | - | 1 | 560 | 8680 |
| after | pb | 3 | 20 | - | - | 1 | 560 | 8680 |
| before | s | 3 | 20 | - | - | 1 | 560 | 8680 |
| after | s | 3 | 20 | - | - | 1 | 560 | 8680 |

#### after1-webkit-co-count against cam1-webkit-co-count

before: 6 trials (load 3.5-4.3, median 3.7); after: 6 trials (load 8.7-13.5, median 10.1).

| run | config | trials | commits | during the drag | after the release | per press | rows rendered | cell renders |
|---|---|---|---|---|---|---|---|---|
| before | r | no trial | | | | | | |
| after | r | no trial | | | | | | |
| before | pb | 3 | 20 | - | - | 1 | 560 | 8960 |
| after | pb | 3 | 20 | - | - | 1 | 560 | 8960 |
| before | s | 3 | 20 | - | - | 1 | 560 | 8960 |
| after | s | 3 | 20 | - | - | 1 | 560 | 8960 |

#### after3-webkit-cr0-count-net150 against -

before: 0 trials (); after: 6 trials (load 4.6-6.1, median 4.7).

| run | config | trials | commits | during the drag | after the release | per press | rows rendered | cell renders |
|---|---|---|---|---|---|---|---|---|
| after | s | 3 | 2 | 0 | 2 | - | 0 | 0 |
| after | pb | 3 | 1 | 0 | 1 | - | 0 | 0 |

### The second commit after the release of a drag: the bench page's own (found with `--trace`)

The first AFTER runs counted **two** commits after the release of a drag that ends 150 px wider, in both engines (3 of 3 rounds each), the second of 0 ms and no row, and the cause was not found. It is not the kit's. The profiling page was built with a trace (`columns.mjs --count --trace`, `OV_BENCH_TRACE=1`: `page/trace.ts` records, in order and on the page's own clock, every state setter called, store notification, ResizeObserver callback and animation frame, the render of every component that holds state, and, through five calls React's own `react-dom` build is given, every update the root is asked for and the lanes it takes up and finishes). Same kit (`deb2c3c1...`), Chromium, one round of `s`, `--net-px 150` (the same sequence in WebKit):

| time, ms | what |
|---|---|
| 2267.9 | the runner's `resetColumns` after the warm-up, from `page.evaluate` (outside any event, so at React's default priority, lane 32): `setHidden(Set(0))` and `setOrder(Array(16))` of the bench's `useColumnLayout`, and `setOwned({widths})` of `KitColumnsVariant`: **three updates to the value the state already holds**. React drops each at once (nothing is scheduled) but keeps the update, with its lane, in the state's queue |
| 5439.08 | `pointerup` on the handle |
| 5439.29 | the kit tells its owner the width (`onLayoutChange`), once; the owner's `setOwned(next)` is a discrete update (lane 2) |
| 5439.44 to 5441.17 | commit 1, **1.31 ms**: `KitColumnsVariant` renders, takes up the queues of its states, **skips the three old updates (lane 32 is not a lane of this render)** and so keeps lane 32; then `DataTable` renders (no row). `markRootFinished`: finished 2, **remaining 32** |
| 5453.82 to 5453.89 | commit 2, **0.01 ms**: React's scheduler task renders lane 32: `KitColumnsVariant` and `useColumnLayout` only (the five `useState`s of the page's component, which take the three old updates up; the values are the same), no `DataTable` hook runs, nothing is committed to the DOM. `markRootFinished`: remaining 0 |

So the second commit is React's own bookkeeping of the bench's reset (a skipped lower-priority update gets its own render, and a render that finds the state as it was commits nothing), on the owner of the table, 11 to 13 ms later in Chromium and 3 ms in WebKit; the table, its rows and the kit's controller (`settle`, the rescue frame, the scrolled flag, the live region, `useMeasure`) are not in it: none of them called a setter after the release (the trace has no `set` between the owner's and the end of the run). The control is the same page with one change: `resetColumns` ends with a render of the page at the default priority (`harness.rerender`), which takes the old updates up in a render that has their lane. Kit unchanged, `--count --trace --net-px 150 --rounds 3`:

| page | engine | commits after the release (3 rounds) | commit actual ms | lanes left after the first commit |
|---|---|---|---|---|
| frozen page (the reset as it was), `after3-*-cr0-count-net150` | Chromium, WebKit | 2, 2, 2; 2, 2, 2 | 1.27 and 0 | 32 |
| the same page, trace (`trace-*-cr0-net150`) | Chromium, WebKit | 2; 2 | 1.31 and 0.01; 1.18 and 0 | 32 |
| `resetColumns` drains (`trace-*-cr0-net150-fixed`) | Chromium | 1, 1, 1 | 1.70, 1.26, 1.25 | 0 |
| | WebKit | 1, 1, 1 | 1.30, 1.24, 1.24 | 0 |
| the count run on the page built from this tree, `s` and `pb` (`after4-*-cr0-count-net150`, load 10 to 30: counts do not depend on it) | Chromium, WebKit | `s` 1, 1, 1 and `pb` 1, 1, 1; `s` 1, 1, 1 and `pb` 1, 1, 1 | | 0 |

The kit's release is one commit of about 1.3 ms and no row, as G-C8 says and the kit's own test counts. The same stale queue gave the first press of every CV and CO run an extra 0 ms commit; the drain takes it out of those too (a bench fix: the measured numbers of sections 4 to 7 were taken before it and do not contain a commit of any weight that it would change). `pb`, the prototype, never showed it: its owner keeps no state that a reset sets.

### CO-DRAG (new: a drag of a header), both engines

120 pointer moves over 2 s across 5 positions and back; `--drop` ends at the far point. Chromium: 0 frames over 20 ms of 1,240, frame work p95 0.8 ms, handled-to-frame p50 0.6 / p95 1.9 ms, style 5.1 ms a drag, 0 commits during it; the drop is 1 commit with 28 rows and 448 cells (the same as a move from the chooser). WebKit: 0.2 % (no drop) and 0.4 % (drop) of frames over 20 ms at load 7 to 10, handled-to-frame p50 3.3 / p95 5.9 ms. Tables: `after1-<engine>-co-drag*` in section 7's file.

## 7. The investigation of the column toggle and move (Chromium, CV and CO)

What ran, in the order it ran: the campaign (`after1-*`: `s` and `pb`, 10 rounds); the same workloads with the kit in four configs and `pb` in the same rounds, on the second page (`after2-*`); `s` and `pb` alternately on the two pages, twice each (`ab-*`: is it the page?); and a bisect of the run's structure (`bis-cv-*`, 6 rounds, one workload: which configs run together). Per run, the median of the 20 presses' layout ms, style ms and script ms; the full tables (pooled percentiles, per-trial ranges) follow.

| run (configs in it, rounds) | `s` layout / style / script | `sn` | `sl` | `pb` |
|---|---|---|---|---|
| campaign 1 before the work: `s`, `pb` (8) | 11.6 / 22.0 / 93.7 | | | 11.9 / 22.2 / 98.8 |
| `after1-chromium-cv`: `s`, `pb` (10) | 14.6 / 34.1 / 75.1 | | | 12.2 / 26.3 / 118.8 |
| `after2-chromium-cv`: `sn`, `s`, `sl`, `pb` (12) | 12.3 / 21.6 / 58.1 | 12.2 / 20.9 / 58.2 | 12.3 / 22.0 / 59.0 | 12.0 / 21.5 / 85.8 |
| `ab-p1-cv-a`, `ab-p2-cv-a`, `ab-p2-cv-b`, `ab-p1-cv-b`: `s`, `pb` (5 each, the two pages; layout / style, script is in the tables below) | 14.6 / 33.2; 14.8 / 32.5; 14.2 / 31.9; 15.1 / 33.5 | | | 12.0 / 23.1; 12.0 / 25.3; 12.2 / 25.1; 12.1 / 25.2 |
| `bis-cv-1cfg`: `s` alone (6) | 12.1 / 22.0 / 57.8 | | | |
| `bis-cv-2cfg`, `-2cfg-b`: `s`, `pb` (6) | 14.1 / 32.9 / 72.0; 14.6 / 33.9 / 78.1 | | | 12.0 / 23.3 / 99.7; 12.5 / 25.2 / 116.0 |
| `bis-cv-s-sn`: `s`, `sn` (6) | 14.5 / 34.9 / 81.6 | 15.2 / 34.9 / 80.2 | | |
| `bis-cv-4cfg`, `-4cfg-b`: `sn`, `s`, `sl`, `pb` (6) | 14.0 / 26.1 / 64.9; 13.2 / 25.1 / 63.6 | 13.6 / 24.4 / 66.8; 13.0 / 24.6 / 63.5 | 14.0 / 28.2 / 69.1; 12.7 / 22.7 / 59.5 | 12.3 / 25.2 / 105.6; 12.5 / 23.4 / 94.4 |
| `bis-cv-sn-s-pb`; `bis-cv-s-sl-pb`; `bis-cv-sn-pb`; `bis-cv-sl-pb` (6) | 13.7 / 25.5 / 64.3; 13.7 / 28.3 / 68.1; ; | 13.3 / 25.1 / 63.2; ; 12.9 / 25.7 / 65.9; | ; 12.9 / 26.1 / 63.6; ; 13.9 / 29.7 / 68.7 | 14.0 / 24.8 / 93.2; 12.6 / 23.7 / 98.8; 12.5 / 23.1 / 91.2; 12.8 / 24.6 / 111.2 |

What it says. (a) In every run where `s` and `sn` ran in the same rounds they cost the same (the column features, the handles, the draggable header and the layout path add nothing measurable to a toggle: `sn` 12.2 / 20.9 against `s` 12.3 / 21.6 in `after2`; 15.2 / 34.9 against 14.5 / 34.9 in `s,sn`), and `sl` (the chooser's path) the same again. (b) The cost of one page varies by 20 to 55 % with which configs share its run (`s`: 12.1 / 22.0 alone, 12.3 / 21.6 beside three others on the first evening, 14.1 to 15.1 / 31.9 to 34.9 beside `pb` or `sn` only); the controls vary less (`pb` 11.9 to 12.5 ms of layout) but its script time varies 86 to 119 ms. (c) The page build is not the cause (`ab-*`: the two pages agree). (d) The before kit did not show it in its own two-config run (11.6 / 22.0 beside `pb` 11.9 / 22.2). **Settled by the control below:** a run of two configs does nothing to either kit; the kit after the work costs more layout and style than the kit before it in the same rounds (+8 to +33 % and +17 to +27 %), `sn` as much as `s`; the first evening's four-config runs, which showed none, are the exception, and why they did is not known. The per-press cost is 0.1 to 0.6 ms; the frames around a press (handled-to-frame p50 4.6 to 7.8 ms, max 21.4 to 22; 0 frames over 20 ms; work p95 0.9 ms in the multi-config runs, 1.4 beside `pb` only) are the same as before.

### The control that was missing: the kit before the work and the kit after it in the same run

`bench/table/columns-control.sh` (tags `ctl-*`). The kit before the work (campaign 1's page rebuilt: the kit directory is a copy of a built `packages/kit/dist` with sha-256 `133bda8f...`, found in another worktree, `../worktrees/revoke/packages/kit/dist`, that builds the same commit, and the page is `variants/KitColumnsBefore.tsx`, campaign 1's `kc`) and the kit after it run **in the same rounds, in the same browser, one after the other, in an order that rotates** (`columns.mjs --pages before=<page>`, configs `s@before,s`): whatever a run does to a page, it does to both. Both pages are built from this tree (`70d1f056a`), the harness the same. 8 rounds. Medians of the 20 presses, and the change round by round (the median of the per-round ratios, the rounds in which the after kit was dearer, Mann-Whitney p of the per-trial figures):

| run (configs, load median) | before kit layout / style / script ms | after kit `s` | `sn` (no layout, no handle) | `s` against before: layout, style, script |
|---|---|---|---|---|
| CV, Chromium, `s@before,s` (5.6) | 12.0 / 22.7 / 92.2 | 13.3 / 27.2 / 67.9 | | +8.1 % (7 of 8 rounds, p .010), +25.3 % (7 of 8, p .007), -29.9 % |
| CV, `s@before,s,sn` (5.7) | 12.3 / 23.3 / 99.2 | 13.4 / 29.0 / 70.5 | 13.3 / 27.4 / 68.3 | +9.8 % (8 of 8, p .003), +23.8 % (5 of 8, p .066), -36.7 %; `sn`: +9.6 % (8 of 8, p .001), +19.3 % (7 of 8, p .010) |
| CV, `s@before,s@after2,s` (4.5) | 12.6 / 26.1 / 116.9 | 14.2 / 33.9 / 78.0 (`s@after2`, the frozen page of section 7: 15.0 / 36.5 / 80.1) | | +11.1 % (8 of 8, p .001), +26.8 % (8 of 8, p < .001), -36.1 % |
| CO, Chromium, `s@before,s` (6.0) | 14.9 / 5.6 / 92.1 | 18.2 / 6.6 / 64.5 | | +15.9 % (8 of 8, p .003), +17.9 % (7 of 8, p .004), -35.3 % |
| CO, `s@before,s,sn` (3.4) | 15.9 / 6.3 / 121.2 | 21.8 / 8.0 / 79.1 | 23.5 / 8.0 / 78.8 | +33.5 % (8 of 8, p < .001), +20.6 % (8 of 8, p < .001), -36.9 %; `sn`: +42 %, +25 % (8 of 8 both) |
| CO, `s@before,s@after2,s` (3.8) | 16.7 / 6.5 / 123.3 | 21.4 / 7.8 / 81.1 (`s@after2` 21.4 / 7.6 / 77.2) | | +32.9 % (8 of 8, p < .001), +16.9 % (8 of 8, p < .001), -35.4 % |

| run | handled-to-frame p50 (before -> after) | frame work p95, ms | frames over 20 ms |
|---|---|---|---|
| CV, Chromium, 2 configs | 6.3 -> 8.9 (p .156) | 0.86 -> 0.98 (+5.7 %, p .10) | 0.21 % -> 0 |
| CO, Chromium, 2 configs | 5.9 -> 6.4 (p 1.0) | 0.85 -> 0.88 (+4.9 %, p .09) | 0 -> 0 |
| CO, 3 configs and the harness run | 8.7 -> 6.2 (p .27); 8.5 -> 14.7 (p .96) | 0.89 -> 1.23 and 1.38 (`sn`) (+25 %, p .021; +50 %); 0.89 -> 1.42 (+57 %, p < .001) | 0 to 0.21 % -> 0 |
| CV, WebKit, 2 configs | 14.3 -> 15.6 (-0.4 % of the per-round ratios, p .79) | 3.04 -> 3.08 (0 %, p .49) | 0.21 % -> 0 |
| CO, WebKit, 2 configs | 16.1 -> 15.5 (-7.8 %, p .19) | 3.32 -> 3.38 (0 %, p .37) | 0.63 % -> 0 |

What it says.

1. **The rise is real, and it is not the run.** The kit before the work costs what it cost in campaign 1 (11.6 / 22.0 and 15.2 / 5.4 there; 12.0 to 12.6 / 22.7 to 26.1 and 14.9 to 16.7 / 5.6 to 6.5 here) whatever it runs beside, and in every one of the six Chromium runs the kit after it costs more layout and style than it in the same rounds: **layout +8 to +33 % and style +17 to +27 %**. Layout was dearer in 8 of 8 rounds in five runs and 7 of 8 in the sixth; style in 8 of 8 in three, 7 of 8 in two and 5 of 8 in one; p is .01 or less in eleven of the twelve figures (.066 for the other). The reading of section 7's first table, that the cost is carried by runs of two configs, is wrong: the pages built now and the frozen page of the first evening (`s@after2`) cost the same beside the kit before, in runs of two and of three. What is not explained is the first evening's own four-config runs (`after2-chromium-cv` and `-co`: `s` 12.3 / 21.8 and 15.4 / 5.7, equal to the kit before) which showed none, and are the exception: the same frozen page, in the control, 3 hours later, shows it.
2. **It is small.** CV: +0.07 ms of layout and +0.22 ms of style a press; CO: +0.17 ms and +0.05 ms. The script time of a press fell by 30 to 37 % (CV 92 -> 68, CO 92 -> 65 ms in 20 presses: 1.2 to 1.4 ms a press), so a press costs the main thread **15 to 25 % less in all** (CV 126.9 -> 108.4 ms, CO 112.6 -> 89.3 in the first two runs). Presses reach their frame as before (handled-to-frame p50 within the noise: p .16 to 1.0), no frame is over 20 ms; the frame work p95 of the frames around a press is 0.1 ms dearer in CV (+4 to +6 %, p .05 to .17) and, in CO, +5 % in the first run (0.85 -> 0.88 ms) and +25 to +57 % in the other two (0.89 -> 1.2 to 1.4 ms), in a 16.7 ms frame. In WebKit, where there is no layout or style figure, the frames and the press latency are the same on both kits.
3. **It is not the column features.** `sn`, the table given no layout and no `onLayoutChange` (no handle, no draggable header, no controller listening), costs what `s` costs (CV 13.3 / 27.4 against 13.4 / 29.0; CO 23.5 / 8.0 against 21.8 / 8.0), so the handles, the reorder and the layout path add nothing measurable to a press; it is something in the table's core that changed between the kits (29 files: the fit's memory per column and its planner, `useVisibleColumns`, `useRowModel`, the header). I did not find which: the layout and style counts a press are the same (1 and 2), the rise is in the time of each. The bisect over commits that would find it (a kit built at each, measured as above) was not run.
4. **It is not the harness either.** The frozen page of section 7 (`s@after2`, the harness as it was) costs what the page built now costs (`s`): layout -5.3 % and -4.1 %, style -10.6 % and -1.3 % (p .09 to .83), both above the kit before.

### Full tables of section 6's header drag and of section 7

#### after2-chromium-cv

`node bench/table/columns.mjs --engine chromium --workload cv --max-load 30 --no-build --tag after2-chromium-cv --rounds 12 --dist bench/table/.cache/dist-after2-normal --configs sn,s,sl,pb`: 48 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 4.8 to 13.8 (median 7.3); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | layouts | style recalcs | long tasks | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| sn | 12 | 240 | 4.7 | 20.5 | 21.4 | 21.5 | 720 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.9 | 1 | 12.2 (11.8-12.4) | 20.9 (20.8-21.8) | 58.2 (56.9-60.5) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 302 (301-302) |
| s | 12 | 240 | 5 | 19.2 | 21.5 | 21.7 | 720 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.9 | 1.1 | 12.3 (12.1-12.5) | 21.6 (21.3-22) | 58.1 (56.5-59.5) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 312 (312-313) |
| sl | 12 | 240 | 4.6 | 17.3 | 20.6 | 20.7 | 720 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.9 | 1.1 | 12.3 (11.9-12.8) | 22 (21.3-24.1) | 59 (57.9-60) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 324 (323-324) |
| pb | 12 | 240 | 5.9 | 20.7 | 21.1 | 21.5 | 720 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.9 | 1 | 12 (11.7-12.3) | 21.5 (21.1-22.3) | 85.8 (83.6-90.1) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 504 (503-504) |

#### after2-chromium-co

`node bench/table/columns.mjs --engine chromium --workload co --max-load 30 --no-build --tag after2-chromium-co --rounds 12 --dist bench/table/.cache/dist-after2-normal --configs sn,s,sl,pb`: 48 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 6.4 to 29.6 (median 9.9); 1 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | layouts | style recalcs | long tasks | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| sn | 12 | 240 | 4.1 | 19.9 | 20.7 | 21 | 720 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.9 | 1 | 15.4 (14.9-15.9) | 5.4 (5.2-5.7) | 60.1 (59.1-64.6) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 271 (271-272) |
| s | 12 | 240 | 4.6 | 20 | 21.8 | 22 | 720 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.9 | 1.1 | 15.3 (15.1-16.6) | 5.6 (5.5-6) | 59.9 (59.1-63.7) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 278 (278-280) |
| sl | 12 | 240 | 4.3 | 20.8 | 21.8 | 22 | 720 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.9 | 0.9 | 15.4 (15.2-15.7) | 5.6 (5.5-5.7) | 61.6 (59.8-63.5) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 291 (290-291) |
| pb | 12 | 240 | 5.3 | 21 | 21.5 | 22 | 720 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.9 | 1 | 15.3 (15.1-15.5) | 5.5 (5.4-5.6) | 90.9 (87.5-91.4) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 485 (484-485) |

#### after2-chromium-ch

`node bench/table/columns.mjs --engine chromium --workload ch --max-load 30 --no-build --tag after2-chromium-ch --rounds 10 --dist bench/table/.cache/dist-after2-normal --configs sn,s`: 20 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 5.2 to 17.6 (median 7.7); 0 trials repeated.

| config | trials | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | layouts | style recalcs | long tasks | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| sn | 10 | 3003 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.1 | 0.2 | 0 (0-0) | 0.4 (0.4-0.4) | 29.1 (28.8-30.8) | 0 (0-0) | 1 (1-1) | 0 (0-0) | 146 (146-148) |
| s | 10 | 3000 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.1 | 0.2 | 0 (0-0) | 0.4 (0.4-0.4) | 29.9 (29.5-30.7) | 0 (0-0) | 1 (1-1) | 0 (0-0) | 147 (146-148) |

#### after2-chromium-cv-count

`node bench/table/columns.mjs --engine chromium --workload cv --max-load 30 --no-build --tag after2-chromium-cv-count --count --rounds 3 --dist bench/table/.cache/dist-after2-profiling --configs sn,s,sl`: 9 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 5.7 to 7.9 (median 6.6); 0 trials repeated.

| config | trials | commits | during the drag | after the release | per press | rows rendered | cell renders |
|---|---|---|---|---|---|---|---|
| sn | 3 | 20 (20-22) | - | - | 1 (1-1) | 560 (560-560) | 8680 (8680-8680) |
| s | 3 | 21 (20-22) | - | - | 1 (1-1) | 560 (560-560) | 8680 (8680-8680) |
| sl | 3 | 20 (20-22) | - | - | 1 (1-1) | 560 (560-560) | 8680 (8680-8680) |

#### after2-chromium-co-count

`node bench/table/columns.mjs --engine chromium --workload co --max-load 30 --no-build --tag after2-chromium-co-count --count --rounds 3 --dist bench/table/.cache/dist-after2-profiling --configs sn,s,sl`: 9 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 5.9 to 6.7 (median 6.5); 0 trials repeated.

| config | trials | commits | during the drag | after the release | per press | rows rendered | cell renders |
|---|---|---|---|---|---|---|---|
| sn | 3 | 20 (20-21) | - | - | 1 (1-1) | 560 (560-560) | 8960 (8960-8960) |
| s | 3 | 20 (20-20) | - | - | 1 (1-1) | 560 (560-560) | 8960 (8960-8960) |
| sl | 3 | 20 (20-20) | - | - | 1 (1-1) | 560 (560-560) | 8960 (8960-8960) |

#### after2-chromium-cr0-4x

`node bench/table/columns.mjs --engine chromium --workload cr0 --max-load 30 --no-build --tag after2-chromium-cr0-4x --cpu 4 --rounds 15 --dist bench/table/.cache/dist-after2-normal --configs s,pb`: 30 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 5.6 to 7.1 (median 6.2); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | follow p50 (per-trial median) | follow p95 | release max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | layouts | style recalcs | long tasks | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| s | 15 | 1516 | 7.5 | 9.8 | 11.6 | 13.4 | 4 (3.8-4.1) | 4.7 (4.5-6.7) | 8.7 (6.6-9.4) | 1847 | 16.7 | 16.7 | 16.7 | 33.3 | 0.6 | 8.2 | 8.7 | 153.9 (135.1-184.1) | 27.3 (21.6-31.5) | 42.4 (37.7-45.8) | 96 (85-118) | 100 (88-122) | 0 (0-0) | 21 (19-35) |
| pb | 15 | 1714 | 7.4 | 8.7 | 9.4 | 22.6 | 3.9 (3.8-4) | 4.6 (4.5-4.7) | 8.9 (3.9-9.6) | 1850 | 16.7 | 16.7 | 16.7 | 33.3 | 0.5 | 8.3 | 8.9 | 183.2 (173.2-188.2) | 32.2 (29.6-34.6) | 46.4 (43.9-50.7) | 118 (114-120) | 120 (116-122) | 0 (0-0) | 151 (133-158) |

#### after2-webkit-cv

`node bench/table/columns.mjs --engine webkit --workload cv --max-load 30 --no-build --tag after2-webkit-cv --rounds 8 --dist bench/table/.cache/dist-after2-normal --configs sn,s,sl`: 24 trials, {"webkit":"27.2"}, 1-minute load during the trials 5.7 to 11.6 (median 7.1); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| sn | 8 | 160 | 16 | 18.9 | 19.9 | 20 | 480 | 16.8 | 18.2 | 19 | 19.6 | 0 | 3.2 | 3.3 |
| s | 8 | 160 | 15.8 | 18.3 | 19.3 | 19.9 | 480 | 16.7 | 18.2 | 18.6 | 20.1 | 0.2 | 3.2 | 3.4 |
| sl | 8 | 160 | 16 | 18.3 | 19.4 | 20.4 | 480 | 16.7 | 18.2 | 19.1 | 19.9 | 0 | 3.2 | 3.4 |

#### after2-webkit-co

`node bench/table/columns.mjs --engine webkit --workload co --max-load 30 --no-build --tag after2-webkit-co --rounds 8 --dist bench/table/.cache/dist-after2-normal --configs sn,s,sl`: 24 trials, {"webkit":"27.2"}, 1-minute load during the trials 4 to 7.9 (median 5.2); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| sn | 8 | 160 | 14.6 | 18.5 | 20.1 | 21.6 | 480 | 16.7 | 18.1 | 18.5 | 18.7 | 0 | 4.2 | 5.9 |
| s | 8 | 160 | 13.4 | 17 | 17.9 | 18.2 | 480 | 16.7 | 18.2 | 18.5 | 18.7 | 0 | 3.5 | 5.2 |
| sl | 8 | 160 | 14.6 | 18.3 | 20.4 | 20.5 | 480 | 16.7 | 18.1 | 18.5 | 18.7 | 0 | 3.5 | 5.5 |

#### after2-webkit-cr0

`node bench/table/columns.mjs --engine webkit --workload cr0 --max-load 30 --no-build --tag after2-webkit-cr0 --rounds 20 --dist bench/table/.cache/dist-after2-normal --configs s,pb`: 40 trials, {"webkit":"27.2"}, 1-minute load during the trials 4.2 to 6.7 (median 5.1); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | follow p50 (per-trial median) | follow p95 | release max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| s | 20 | 2400 | 4.8 | 17 | 20.6 | 24.7 | 1.9 (1.3-2.9) | 3.9 (3.4-6.3) | 4.6 (3.7-5.2) | 2459 | 16.7 | 18.1 | 18.4 | 20.2 | 0 | 3.5 | 3.7 |
| pb | 20 | 2400 | 4.6 | 8.6 | 20.4 | 24.3 | 1.9 (1.3-2.3) | 3.3 (2.8-4.6) | 4.3 (4-7.2) | 2463 | 16.7 | 18 | 18.4 | 19.7 | 0 | 3.5 | 3.8 |

#### after1-chromium-co-drag

`node bench/table/columns.mjs --engine chromium --workload co-drag --max-load 30 --no-build --tag after1-chromium-co-drag --rounds 10 --dist bench/table/.cache/dist-after-normal --configs s`: 10 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 4.2 to 7.2 (median 5.3); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | layouts | style recalcs | long tasks | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| s | 10 | 1200 | 0.6 | 1.9 | 4.3 | 9.1 | 1240 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.8 | 1 | 0.3 (0.3-0.3) | 5.1 (4.9-5.2) | 16.7 (16-17.5) | 4 (4-4) | 126 (123-126) | 0 (0-0) | 17 (16-20) |

#### after1-chromium-co-drag-drop

`node bench/table/columns.mjs --engine chromium --workload co-drag --max-load 30 --no-build --tag after1-chromium-co-drag-drop --rounds 10 --dist bench/table/.cache/dist-after-normal --drop --configs s`: 10 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 5.9 to 7.8 (median 6.4); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | layouts | style recalcs | long tasks | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| s | 10 | 1200 | 0.5 | 2.4 | 3.2 | 4.7 | 1239 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.8 | 1 | 0.9 (0.8-1.1) | 3.2 (2.8-3.4) | 20.2 (19.1-21) | 3 (3-3) | 68 (68-68) | 0 (0-0) | 147 (146-147) |

#### after1-chromium-co-drag-count

`node bench/table/columns.mjs --engine chromium --workload co-drag --max-load 30 --no-build --tag after1-chromium-co-drag-count --count --rounds 3 --dist bench/table/.cache/dist-after-profiling --configs s`: 3 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 6.1 to 6.8 (median 6.4); 0 trials repeated.

| config | trials | commits | during the drag | after the release | per press | rows rendered | cell renders |
|---|---|---|---|---|---|---|---|
| s | 3 | 0 (0-0) | 0 (0-0) | 0 (0-0) | - | 0 (0-0) | 0 (0-0) |

#### after1-chromium-co-drag-count-drop

`node bench/table/columns.mjs --engine chromium --workload co-drag --max-load 30 --no-build --tag after1-chromium-co-drag-count-drop --count --rounds 3 --dist bench/table/.cache/dist-after-profiling --drop --configs s`: 3 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 6.4 to 9.8 (median 7.4); 0 trials repeated.

| config | trials | commits | during the drag | after the release | per press | rows rendered | cell renders |
|---|---|---|---|---|---|---|---|
| s | 3 | 1 (1-1) | 0 (0-0) | 1 (1-1) | - | 28 (28-28) | 448 (448-448) |

#### after1-webkit-co-drag

`node bench/table/columns.mjs --engine webkit --workload co-drag --max-load 30 --no-build --tag after1-webkit-co-drag --rounds 10 --dist bench/table/.cache/dist-after-normal --configs s`: 10 trials, {"webkit":"27.2"}, 1-minute load during the trials 7.4 to 8.8 (median 8.1); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| s | 10 | 1200 | 3.3 | 5.9 | 17.7 | 20 | 1234 | 16.7 | 18.2 | 18.6 | 23.2 | 0.2 | 1 | 2.1 |

#### after1-webkit-co-drag-drop

`node bench/table/columns.mjs --engine webkit --workload co-drag --max-load 30 --no-build --tag after1-webkit-co-drag-drop --rounds 10 --dist bench/table/.cache/dist-after-normal --drop --configs s`: 10 trials, {"webkit":"27.2"}, 1-minute load during the trials 7 to 9.2 (median 8.1); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| s | 10 | 1200 | 3 | 6.4 | 17.4 | 18.6 | 1231 | 16.7 | 18.2 | 19 | 22.5 | 0.4 | 0.8 | 1 |

#### after1-webkit-co-drag-count

`node bench/table/columns.mjs --engine webkit --workload co-drag --max-load 30 --no-build --tag after1-webkit-co-drag-count --count --rounds 3 --dist bench/table/.cache/dist-after-profiling --configs s`: 3 trials, {"webkit":"27.2"}, 1-minute load during the trials 7.9 to 8.7 (median 7.9); 0 trials repeated.

| config | trials | commits | during the drag | after the release | per press | rows rendered | cell renders |
|---|---|---|---|---|---|---|---|
| s | 3 | 0 (0-0) | 0 (0-0) | 0 (0-0) | - | 0 (0-0) | 0 (0-0) |

#### after1-webkit-co-drag-count-drop

`node bench/table/columns.mjs --engine webkit --workload co-drag --max-load 30 --no-build --tag after1-webkit-co-drag-count-drop --count --rounds 3 --dist bench/table/.cache/dist-after-profiling --drop --configs s`: 3 trials, {"webkit":"27.2"}, 1-minute load during the trials 7.9 to 8.4 (median 7.9); 0 trials repeated.

| config | trials | commits | during the drag | after the release | per press | rows rendered | cell renders |
|---|---|---|---|---|---|---|---|
| s | 3 | 1 (1-1) | 0 (0-0) | 1 (1-1) | - | 28 (28-28) | 448 (448-448) |

#### ab-p1-cv-a

`node bench/table/columns.mjs --engine chromium --workload cv --max-load 30 --no-build --tag ab-p1-cv-a --rounds 5 --dist bench/table/.cache/dist-after-normal --configs s,pb`: 10 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 4 to 5.4 (median 4.8); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | layouts | style recalcs | long tasks | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| s | 5 | 100 | 6.3 | 9.3 | 21 | 21.3 | 300 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.9 | 1.1 | 14.6 (14.2-15.6) | 33.2 (32.6-35.7) | 75 (72.7-78.4) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 310 (310-310) |
| pb | 5 | 100 | 7.7 | 20.1 | 20.9 | 21.5 | 300 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.9 | 1 | 12 (11.9-12) | 23.1 (22.9-23.9) | 110.1 (103.8-111.9) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 504 (504-504) |

#### ab-p2-cv-a

`node bench/table/columns.mjs --engine chromium --workload cv --max-load 30 --no-build --tag ab-p2-cv-a --rounds 5 --dist bench/table/.cache/dist-after2-normal --configs s,pb`: 10 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 4.3 to 5.3 (median 4.6); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | layouts | style recalcs | long tasks | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| s | 5 | 100 | 7.1 | 21.1 | 21.8 | 22 | 300 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 1 | 1.6 | 14.8 (14.5-15.1) | 32.5 (31.9-32.8) | 74.3 (72.2-76.6) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 312 (312-314) |
| pb | 5 | 100 | 13.8 | 17.9 | 20.8 | 21 | 300 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.9 | 1.2 | 12 (11.8-12.3) | 25.3 (24.5-26) | 106.1 (106.1-109.8) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 503 (502-503) |

#### ab-p2-cv-b

`node bench/table/columns.mjs --engine chromium --workload cv --max-load 30 --no-build --tag ab-p2-cv-b --rounds 5 --dist bench/table/.cache/dist-after2-normal --configs s,pb`: 10 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 3.5 to 4.7 (median 4); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | layouts | style recalcs | long tasks | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| s | 5 | 100 | 7.5 | 20.6 | 21.2 | 21.6 | 300 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.9 | 1.5 | 14.2 (13.4-14.4) | 31.9 (31-33.6) | 72.4 (71.1-74.2) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 314 (314-314) |
| pb | 5 | 100 | 15.2 | 20.3 | 21 | 21.7 | 300 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.9 | 1.4 | 12.2 (12.1-12.2) | 25.1 (24.3-25.6) | 113.4 (109.3-113.8) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 504 (503-504) |

#### ab-p1-cv-b

`node bench/table/columns.mjs --engine chromium --workload cv --max-load 30 --no-build --tag ab-p1-cv-b --rounds 5 --dist bench/table/.cache/dist-after-normal --configs s,pb`: 10 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 4.5 to 7.1 (median 4.8); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | layouts | style recalcs | long tasks | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| s | 5 | 100 | 8.2 | 20.6 | 21.3 | 21.4 | 300 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 1.2 | 1.5 | 15.1 (14.4-15.2) | 33.5 (32.5-35.3) | 75.6 (73.2-76.1) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 310 (310-310) |
| pb | 5 | 100 | 9.5 | 20.3 | 20.8 | 21.2 | 300 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.9 | 1 | 12.1 (12.1-12.2) | 25.2 (23.9-25.5) | 116.3 (110-116.8) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 504 (503-505) |

#### ab-p1-co-a

`node bench/table/columns.mjs --engine chromium --workload co --max-load 30 --no-build --tag ab-p1-co-a --rounds 5 --dist bench/table/.cache/dist-after-normal --configs s,pb`: 10 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 4 to 5.7 (median 4.8); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | layouts | style recalcs | long tasks | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| s | 5 | 100 | 7.1 | 20.4 | 21.2 | 21.7 | 300 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 1.4 | 1.6 | 26.3 (23.9-26.5) | 9 (8.7-9.2) | 82.3 (79.8-82.4) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 276 (276-277) |
| pb | 5 | 100 | 12.2 | 18.7 | 21 | 22.2 | 300 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.9 | 1.5 | 16.9 (16.6-17.4) | 6.8 (6.7-7) | 120.5 (119.2-121.1) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 485 (484-485) |

#### ab-p2-co-a

`node bench/table/columns.mjs --engine chromium --workload co --max-load 30 --no-build --tag ab-p2-co-a --rounds 5 --dist bench/table/.cache/dist-after2-normal --configs s,pb`: 10 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 4 to 5.3 (median 5); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | layouts | style recalcs | long tasks | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| s | 5 | 100 | 6.1 | 19.1 | 19.6 | 21.5 | 300 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 1.4 | 1.6 | 21.5 (20.1-24.7) | 7.9 (7.1-8.4) | 77.5 (71.2-79.7) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 279 (278-279) |
| pb | 5 | 100 | 7.4 | 16.8 | 18.7 | 20.4 | 300 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.8 | 1.4 | 17.3 (17-17.8) | 6.9 (6.8-7.1) | 126.2 (122.2-126.7) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 485 (484-486) |

#### ab-p2-co-b

`node bench/table/columns.mjs --engine chromium --workload co --max-load 30 --no-build --tag ab-p2-co-b --rounds 5 --dist bench/table/.cache/dist-after2-normal --configs s,pb`: 10 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 3.7 to 5.3 (median 4.5); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | layouts | style recalcs | long tasks | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| s | 5 | 100 | 12.2 | 18.1 | 19 | 19.2 | 300 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 1.5 | 1.6 | 24.9 (24.7-25.2) | 8.6 (8.5-8.7) | 79.5 (78.9-80.4) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 280 (279-280) |
| pb | 5 | 100 | 13.1 | 17.9 | 18.8 | 19.5 | 300 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.9 | 1.3 | 17.2 (16.8-17.5) | 6.7 (6.5-6.7) | 119.7 (117.1-122.7) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 484 (484-485) |

#### ab-p1-co-b

`node bench/table/columns.mjs --engine chromium --workload co --max-load 30 --no-build --tag ab-p1-co-b --rounds 5 --dist bench/table/.cache/dist-after-normal --configs s,pb`: 10 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 3 to 3.7 (median 3.3); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | layouts | style recalcs | long tasks | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| s | 5 | 100 | 7.2 | 17.5 | 18.8 | 18.8 | 300 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 1.5 | 1.6 | 22 (21.8-22.3) | 8.1 (8-8.2) | 75.9 (73.4-82.7) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 277 (277-277) |
| pb | 5 | 100 | 7.6 | 19.3 | 20.8 | 20.8 | 300 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.8 | 1.3 | 16.7 (16-17.1) | 6.4 (6.3-6.6) | 118.6 (117.8-119.7) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 485 (484-485) |

#### bis-cv-1cfg

`node bench/table/columns.mjs --engine chromium --workload cv --max-load 30 --no-build --dist bench/table/.cache/dist-after2-normal --rounds 6 --tag bis-cv-1cfg --configs s`: 6 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 7.4 to 8.8 (median 8.2); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | layouts | style recalcs | long tasks | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| s | 6 | 120 | 4.6 | 21.1 | 21.3 | 21.4 | 360 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.9 | 1 | 12 (11.9-12.5) | 21.8 (21.5-24.1) | 57.5 (56.9-58.8) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 313 (313-314) |

#### bis-cv-2cfg

`node bench/table/columns.mjs --engine chromium --workload cv --max-load 30 --no-build --dist bench/table/.cache/dist-after2-normal --rounds 6 --tag bis-cv-2cfg --configs s,pb`: 12 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 4.5 to 9 (median 5.2); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | layouts | style recalcs | long tasks | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| s | 6 | 120 | 6.5 | 21 | 22 | 22.5 | 360 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.9 | 1.5 | 13.8 (13.6-15) | 30.5 (26.8-36.2) | 67.4 (66.4-77.7) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 312 (312-313) |
| pb | 6 | 120 | 6.3 | 20.5 | 22 | 22.1 | 360 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.9 | 1.1 | 11.9 (11.8-12.4) | 22.3 (21.9-24.2) | 92.4 (88.3-107) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 503 (503-504) |

#### bis-cv-2cfg-b

`node bench/table/columns.mjs --engine chromium --workload cv --max-load 30 --no-build --dist bench/table/.cache/dist-after2-normal --rounds 6 --tag bis-cv-2cfg-b --configs s,pb`: 12 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 2.6 to 3.4 (median 2.9); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | layouts | style recalcs | long tasks | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| s | 6 | 120 | 15.5 | 18.5 | 19.2 | 19.9 | 360 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 1.4 | 1.6 | 14.5 (14.4-15.2) | 33.8 (33.5-38.5) | 78 (77.9-81.1) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 311 (311-312) |
| pb | 6 | 120 | 14.2 | 20.1 | 21.1 | 21.4 | 360 | 16.7 | 16.7 | 16.7 | 33.3 | 0.3 | 0.9 | 1 | 12.5 (12.4-12.6) | 24.5 (23.6-26.6) | 115.8 (106.3-122.1) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 502 (502-504) |

#### bis-cv-4cfg

`node bench/table/columns.mjs --engine chromium --workload cv --max-load 30 --no-build --dist bench/table/.cache/dist-after2-normal --rounds 6 --tag bis-cv-4cfg --configs sn,s,sl,pb`: 24 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 4.5 to 13.8 (median 8.2); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | layouts | style recalcs | long tasks | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| sn | 6 | 120 | 6.7 | 17.2 | 18.5 | 19.4 | 360 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.9 | 1.4 | 13.2 (12.9-14.5) | 24.2 (24.1-30.3) | 66.1 (63.5-69.5) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 302 (302-302) |
| s | 6 | 120 | 12.5 | 20.9 | 21.3 | 21.5 | 360 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 1 | 1.8 | 13.1 (12.1-14.8) | 25.7 (22-33) | 64.8 (60-73.8) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 312 (312-312) |
| sl | 6 | 120 | 8.2 | 18.3 | 22 | 22.1 | 360 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 1 | 1.5 | 13.6 (13.1-16.5) | 25.7 (23.2-37.3) | 66.4 (62.4-79.3) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 324 (324-325) |
| pb | 6 | 120 | 15.8 | 18.8 | 20.3 | 20.5 | 360 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 1 | 1.6 | 12 (12-12.7) | 23.7 (22.9-27.2) | 102.7 (88.7-110.4) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 504 (503-504) |

#### bis-cv-4cfg-b

`node bench/table/columns.mjs --engine chromium --workload cv --max-load 30 --no-build --dist bench/table/.cache/dist-after2-normal --rounds 6 --tag bis-cv-4cfg-b --configs sn,s,sl,pb`: 24 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 4.5 to 8.5 (median 5.5); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | layouts | style recalcs | long tasks | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| sn | 6 | 120 | 5 | 17 | 18.8 | 19 | 360 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.9 | 1.2 | 12.7 (12.5-13.8) | 24.5 (24.1-25.3) | 62.2 (61.2-65) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 302 (301-302) |
| s | 6 | 120 | 4.8 | 17.1 | 21.2 | 21.3 | 360 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.9 | 1 | 12.9 (12.8-13.5) | 24.8 (24.5-25.9) | 63.1 (61.1-66.6) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 313 (313-314) |
| sl | 6 | 120 | 5 | 20.8 | 21.9 | 22.1 | 360 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.9 | 1 | 12.7 (12.4-12.8) | 22.7 (22.6-24.4) | 59.4 (58.7-63) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 324 (324-325) |
| pb | 6 | 120 | 6.2 | 20.5 | 21.7 | 21.8 | 360 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.9 | 1 | 12.5 (12.4-12.7) | 23.3 (22.5-23.7) | 93.8 (86.8-96.5) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 503 (503-504) |

#### bis-cv-sn-s-pb

`node bench/table/columns.mjs --engine chromium --workload cv --max-load 30 --no-build --dist bench/table/.cache/dist-after2-normal --rounds 6 --tag bis-cv-sn-s-pb --configs sn,s,pb`: 18 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 7.2 to 29.3 (median 16.9); 1 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | layouts | style recalcs | long tasks | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| sn | 6 | 120 | 5.3 | 21.2 | 21.8 | 22.1 | 360 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 1.1 | 1.8 | 12.7 (12.6-15.3) | 23.9 (22.3-27.7) | 61.2 (58.7-68.6) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 302 (301-302) |
| s | 6 | 120 | 7.5 | 16.9 | 20.6 | 21.3 | 360 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 1.1 | 1.6 | 13.4 (13.4-15.1) | 25.2 (24.4-28.5) | 64.3 (62.8-67.4) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 313 (312-314) |
| pb | 6 | 120 | 8.4 | 19.6 | 20.3 | 20.7 | 360 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 1.1 | 1.5 | 13.2 (12.7-15.2) | 24 (22.5-27.7) | 91.1 (88.3-95.8) | 20 (20-22) | 40 (40-40) | 0 (0-0) | 503 (503-504) |

#### bis-cv-s-sl-pb

`node bench/table/columns.mjs --engine chromium --workload cv --max-load 30 --no-build --dist bench/table/.cache/dist-after2-normal --rounds 6 --tag bis-cv-s-sl-pb --configs s,sl,pb`: 18 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 4.5 to 12.4 (median 5.3); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | layouts | style recalcs | long tasks | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| s | 6 | 120 | 8.5 | 21.8 | 22.1 | 22.3 | 360 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 1 | 1.6 | 13.5 (13.1-14.5) | 27 (26.4-30.2) | 65.3 (64.9-72.3) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 311 (311-313) |
| sl | 6 | 120 | 5 | 20.9 | 21.6 | 21.9 | 360 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.9 | 1 | 12.8 (12.6-13) | 25.8 (25-26.6) | 63.1 (63.1-68.6) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 324 (324-325) |
| pb | 6 | 120 | 8.3 | 21.2 | 21.5 | 21.5 | 360 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.9 | 1 | 12.4 (12.3-12.9) | 23.5 (23.4-25.2) | 96 (93.3-102.7) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 504 (503-505) |

#### bis-cv-sn-pb

`node bench/table/columns.mjs --engine chromium --workload cv --max-load 30 --no-build --dist bench/table/.cache/dist-after2-normal --rounds 6 --tag bis-cv-sn-pb --configs sn,pb`: 12 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 3.8 to 6.5 (median 4.5); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | layouts | style recalcs | long tasks | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| sn | 6 | 120 | 5.1 | 20.9 | 21.1 | 21.2 | 360 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.9 | 1 | 12.7 (12.6-13.1) | 25.5 (24-26.7) | 65.7 (62.4-66.9) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 302 (302-303) |
| pb | 6 | 120 | 14.4 | 18.1 | 20.8 | 21.2 | 360 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.9 | 1 | 12.4 (12.3-12.6) | 22.5 (22.5-23.9) | 89.1 (85.3-95.5) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 504 (503-505) |

#### bis-cv-sl-pb

`node bench/table/columns.mjs --engine chromium --workload cv --max-load 30 --no-build --dist bench/table/.cache/dist-after2-normal --rounds 6 --tag bis-cv-sl-pb --configs sl,pb`: 12 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 2.7 to 5.4 (median 4); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | layouts | style recalcs | long tasks | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| sl | 6 | 120 | 6.1 | 16.9 | 19.7 | 21.1 | 360 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.9 | 1.6 | 13.5 (12.5-14.8) | 25.4 (22.6-35.2) | 60.6 (58.4-77.7) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 324 (323-325) |
| pb | 6 | 120 | 9.2 | 20.8 | 21.3 | 21.7 | 360 | 16.7 | 16.7 | 16.7 | 33.3 | 0.6 | 0.9 | 1 | 12.8 (12.7-13) | 24.3 (24-26.9) | 110.4 (94.2-123.3) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 503 (503-504) |

#### bis-cv-s-sn

`node bench/table/columns.mjs --engine chromium --workload cv --max-load 30 --no-build --dist bench/table/.cache/dist-after2-normal --rounds 6 --tag bis-cv-s-sn --configs s,sn`: 12 trials, {"chromium":"156.0.8078.4"}, 1-minute load during the trials 2.6 to 3.6 (median 2.9); 0 trials repeated.

| config | trials | actions | handled-to-frame p50 | p95 | p99 | max | frames | interval p50 | p95 | p99 | max | over 20 ms % | work p95 | p99 | layout ms | style ms | script ms | layouts | style recalcs | long tasks | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| s | 6 | 120 | 8.2 | 17.9 | 18.6 | 18.9 | 360 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 0.9 | 1.4 | 14.3 (14.2-14.7) | 34.8 (30.5-37.8) | 81.5 (79.4-82.5) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 312 (311-313) |
| sn | 6 | 120 | 8.3 | 17.7 | 18.9 | 19.3 | 360 | 16.7 | 16.7 | 16.7 | 16.7 | 0 | 1 | 1.5 | 15 (14.2-15.7) | 34.4 (31.3-36.5) | 79.7 (78-81.3) | 20 (20-20) | 40 (40-40) | 0 (0-0) | 301 (301-302) |

## 8. Native WKWebView (the Pods list of the real app, 535 Pods, `wkperf-wails`)

Same plugin build under both hosts: Kubernetes plugin `160a35f4b` of `k8s-table-columns` (branch `ui-next-table-columns`; its UI imports the kit from the host, so the vendored copy only checks types; Go binary `3ae29063...`, kind cluster `ov-resource-visual-fixture`, 535 Pods). BEFORE host: `9b0c1155b` with the Inspector patch, the binary `d94fa464d85e...` that the first stage built (`bin/Omniview`, sha-256 checked against its provenance; kept as `/tmp/ntc/app-before.app`). The assignment asked for a build in a temporary worktree of `origin/main`; I reused this binary instead because it is that source with the same patch (its tree held only `bench/` and `docs/` changes, none under `packages/`, `ui-next/` or Go) and a rebuild would only have repeated it. AFTER host: `4dabc03e4`, binary `4d6d530c739a...`, built by `stage.sh build` from a clean tree with the same patch. The BEFORE host ignores `defaultHidden` and draws the plugin's eleven columns; the AFTER host hides five of them by default (Node, IP, Containers, Controlled By, QoS): so the scroll phases compare the same eleven columns after the workload shows the five from the Columns chooser (`columns: 'all'`, a person's five presses), and a second group is the table as a person first sees it (`default`: six columns plus the selection cell; at 1,100 px it does not scroll sideways, so no hscroll phase).

Workload (`pods.wkperf.js`): open Pods, vscroll (1,200 px/s, 5 s), hscroll (window 1,100 px, 600 px/s), sweep (53 native window widths), then, AFTER only, **resize** (pointer events dispatched on the Namespace handle: out 400 px and back over 2 s at 60 moves a second, then the release) and **chooser** (the Columns panel open, Node shown and hidden 10 times 500 ms apart). Captures alternate before / after; the page's own frame statistics and the Timeline's numbers per phase window (`compare.mjs`).

Groups (three captures each, medians with [min-max]): `before` = `nat-before-1..3`; `after-all` = `nat-after-all-2, -3, -4` (the same eleven columns as before, shown from the chooser); `after-default` = `nat-after-default-1, -4, -5` (six columns); `after-default-loaded` = `nat-after-default-2, -3`, taken at a 1-minute load of 25 and 33, **not part of any reading**, shown to say what a loaded machine does (vscroll 16 frames over 20 ms, sweep 45). `nat-after-all-1` failed (`recorder exit 1`, no `webkit.json`) and `-4`, `nat-after-default-4` and `-5` were taken afterwards, one at a time, once the load was under 9, with the same `run.sh` call as `after.sh`.

What the captures say (page = the script's own animation-frame loop, ms; Timeline = `wkperf query metrics` of the phase's window):

- **Scroll phases, the same eleven columns: unchanged.** vscroll: p95 19 ms in all captures, frames over 20 ms 0 [0-4] before and 0 [0-0] after, frame work p95 6 and 6 ms, composite cadence p95 21.38 -> 21.78 ms (+1.9 %), main-thread CPU 21.4 -> 22.2 %, style recalculations 83 -> 84 (p95 0.93 -> 0.92 ms). hscroll: identical (p95 19, 0 over 20, work p95 2, composite p95 19.09 both). sweep (53 native widths): page p95 19 and 19, step p95 38 and 39 ms, composite p95 18.75 and 18.74, style recalculation p95 5.35 and 5.31 ms. open: first rows 163 [141-232] and 173 [137-202] ms.
- **One number moved past the floor: paint records, and they are empty ones** (the table below, "The paint records").

- **Default columns** (what a person sees first; six columns, no sideways scroll at 1,100 px): vscroll p95 19, 0 frames over 20 ms, work p95 5; open 172 [119-190] ms to the first rows.
- **Resize, AFTER only** (120 dispatched pointer moves over 2.2 s on the Namespace handle, 124 -> 524 -> 124 px): 131 frames, p95 19 ms, 1 [0-1] frames over 20 ms in `after-all` and 0 in `after-default`, frame work p95 5 ms; the width followed the pointer in p50 7 to 11 ms and p95 10 to 14 ms (from the move to the frame whose ResizeObserver saw the width; 0 to 1 of 120 never drawn); the Timeline has 119 to 120 style recalculations of p95 0.07 to 0.1 ms and a composite p95 of 18.3 to 18.7 ms. The old table has no handle: no BEFORE, and the native sweep stays the closest analogue.
- **Chooser, AFTER only** (10 presses of one box, 500 ms apart): from the click to the macrotask after the next frame p50 16 ms, p95 17 to 18, max 17 to 19: one frame; frames over 20 ms 0 [0-2] in `after-all`.

#### The paint records of the vscroll window: what they cost, and what was taken away

The Timeline counts 1,852 [1,850-1,884] paint records in the 5 s of vscroll before and 3,170 [3,050-3,204] after (+71 %; the default-columns group 3,120), and 5,276 against 5,932 in the sweep (+12 %); in the whole recording 10,095 paint and composite records against 20,465. A record in this export is its event type and its start and end time: there is **no rect and no layer in it** (the memory records' `layers` is 0 in every capture, before and after), so the comparison could only be by cost and by time. `phases.mjs` now splits a window's paint records at 10 µs (`paint.records.tiny` and `.rest`):

| window | records | before (3 captures) | after, eleven columns (3) | after, default columns (3) |
|---|---|---|---|---|
| vscroll | 10 µs or more | 1,580 [1,563-1,587] | 1,578 [1,524-1,601] | 1,010 [985-1,035] |
| vscroll | **under 10 µs** | **289 [270-297]** | **1,592 [1,526-1,603]** | **2,085 [2,084-2,203]** |
| vscroll | paint time of the window, ms | 139.7 [131.4-143.2] | 133.4 [128.6-136.7] | 98.9 (2 captures) |
| sweep | 10 µs or more | 2,430 [2,266-2,673] | 2,403 [2,370-2,404] | 2,839 [2,753-2,884] |
| sweep | under 10 µs | 2,846 [2,603-3,010] | 3,529 [3,528-3,562] | 4,541 [4,496-4,627] |

Read: **every added record is under 10 µs** (1 to 9 µs: a paint that draws nothing); what draws something is the same, and the paint time of the window did not rise (it is a little lower). They are not one a frame: 165 of the 302 frames of an `after-all` capture have none and 45 have one, and the frames that commit rows have, after about every other real paint, an empty one (up to 21 in a frame with the eleven columns, up to 29 with the six of the default; before, up to 6): about as many as the cells of the rows a commit mounts that are in view [INFERENCE: it is the size of the burst, not a measured cause]. The two other things the assignment named: the handles are not it (below), and what a frame holds that a Timeline can tell apart (sticky and fixed elements, scrollers, animations, layers made by `z-index`, `opacity`, `will-change`, `transform`, `contain` or a clip, positioned elements) is the same in both hosts (1,904 and 1,921 elements; `NTC.inspect`, `nat-px-inspect-*`), but for the 11 handle buttons (`position: absolute`, `z-index: 1`, `touch-action: none`) and six more elements, the seat of the Columns command; there is no running animation in either.

One capture of the new host (the table of the eleven columns, as `after-all`) for each stylesheet that `pods.wkperf.js` puts in the page once the columns are shown (`native/paint.sh`, `NTC.css`; the stylesheet took effect: `ntc.css { rules: 1 }` in each):

| stylesheet | paint records under 10 µs in vscroll | 10 µs or more |
|---|---|---|
| none (the three captures of `after-all`) | 1,592 [1,526-1,603] | 1,578 [1,524-1,601] |
| `[data-ov-resize]{display:none}` (no handle) | 1,559 | 1,595 |
| `[data-ov-resize]{touch-action:auto}` | 1,547 | 1,565 |
| `[data-ov-resize]::after{display:none}` (no line) | 1,509 | 1,499 |
| `[data-ov-resize]{z-index:auto}` | 1,549 | 1,529 |
| `[data-ov-part="columns-slot"]{display:none}` (no seat of the Columns command) | 1,512 | 1,538 |

So **the resize handles do not make them** (nor their `touch-action`, line or stacking), and the paint of a handle is not a candidate for a hover-only or `will-change` fix. What the extra paints are, the experiments do not say: an empty paint after about every other real paint of the cells that were just mounted looks like a second invalidation of a layer or a tile (two dirty rects where there was one), but that is [INFERENCE]; the Columns seat is not it either (taken out: 1,512), and the extra `<link>` is the bench page's: the native host's `document.styleSheets` holds the same one sheet and one inline sheet in both builds (`index-*.css`, 231 and 232 rules). There is no cost to take away (paint time, frame times, cadence and CPU did not move), so none of this blocks; a frame-by-frame look in Safari's Layers panel or a bisect of the host's commits is what would name it.

#### open

| number | before (3 of 3 captures) | after-all (3 of 3 captures) | after-default (3 of 3 captures) | after-default-loaded (2 of 2 captures) |
|---|---|---|---|---|
| length of the window, s | 0.16 [0.14-0.23] | 0.17 [0.14-0.2] | 0.17 [0.12-0.19] | 0.24 [0.22-0.26] |
| page: firstRowMs | 163 [141-232] | 173 [137-202] | 172 [119-190] | 242.5 [223-262] |
| page: rows | 256 [256-256] | 256 [256-256] | 256 [256-256] | 256 [256-256] |
| page: mounted | 40 [40-40] | 40 [40-40] | 40 [40-40] | 40 [40-40] |
| Timeline: cadence.composite.count | 7 [5-10] | 6 [5-8] | 7 [4-8] | 11 [10-12] |
| Timeline: cadence.composite.p50_ms | 16.16 [15.97-16.68] | 15.95 [15.21-16.72] | 15.69 [8.16-16.34] | 15.86 [15.4-16.32] |
| Timeline: cadence.composite.p95_ms | 17.81 [17.73-18.05] | 18.02 [18.01-19.07] | 17.58 [16.2-18.19] | 19.93 [19.79-20.07] |
| Timeline: cadence.composite.max_ms | 18.2 [17.94-18.29] | 18.26 [18.15-19.76] | 17.6 [17.36-18.38] | 20.96 [20.21-21.71] |
| Timeline: cadence.composite.missed_vsync_ratio | 0 [0-0] | 0 [0-0] | 0 [0-0] | 0 [0-0] |
| Timeline: breakdown.Script.pct | 47.12 [46.35-58.04] | 51.88 [48.96-51.95] | 52.43 [46.99-55.16] | 45.45 [44.52-46.37] |
| Timeline: breakdown.Style.pct | 6.46 [5.22-7.83] | 5.96 [4.85-7.55] | 5.66 [5.43-8.33] | 4.39 [4.19-4.6] |
| Timeline: breakdown.Layout.pct | 3.86 [3.44-4.83] | 3.83 [3.12-4.28] | 3.63 [3.32-4.18] | 2.9 [2.77-3.03] |
| Timeline: breakdown.Paint.pct | 1.76 [1.69-2.18] | 2.17 [1.66-2.7] | 2.12 [1.79-2.35] | 2.14 [1.99-2.29] |
| Timeline: breakdown.Composite.pct | 3.67 [2.46-6.31] | 1.93 [1.93-2.68] | 2.09 [2.03-2.72] | 5.26 [2.46-8.05] |
| Timeline: breakdown.Idle.pct | 36.99 [24.65-37.13] | 33.7 [32.63-38.2] | 34.07 [27.82-39.89] | 39.86 [36.07-43.66] |
| Timeline: layout.recalculate-styles.count | 10 [9-10] | 11 [9-11] | 10 [8-11] | 13 [11-15] |
| Timeline: layout.recalculate-styles.p95_ms | 6.86 [6.73-7.43] | 5.74 [5.47-6.22] | 5.67 [5.58-6.35] | 5.36 [5.11-5.6] |
| Timeline: layout.paint.count | 98 [96-122] | 144 [72-144] | 120 [72-144] | 169 [144-194] |
| Timeline: layout.paint.p95_ms | 0.21 [0.21-0.21] | 0.2 [0.2-0.21] | 0.22 [0.2-0.26] | 0.24 [0.23-0.24] |
| Timeline: layout.forced-layout.count | 5 [5-5] | 5 [5-5] | 5 [5-5] | 5 [5-5] |
| Timeline: layout.forced-layout.total_ms | 5.13 [4.97-5.87] | 4.38 [4.21-4.56] | 4.19 [4.14-4.5] | 4.48 [4.1-4.87] |
| Timeline: script.animation-frame-fired.count | 17 [15-20] | 16 [15-18] | 17 [6-18] | 21 [20-22] |
| Timeline: script.animation-frame-fired.p95_ms | 5.76 [2.71-9.49] | 7.83 [5.12-8.96] | 6.54 [5.31-21.21] | 1.76 [1.13-2.39] |
| Timeline: cpu.main.mean_pct | 60 [58.5-61.5] | 63.6 [63-64.2] | 65.55 [65.4-65.7] | 57.7 [55-60.4] |

#### vscroll

| number | before (3 of 3 captures) | after-all (3 of 3 captures) | after-default (3 of 3 captures) | after-default-loaded (2 of 2 captures) |
|---|---|---|---|---|
| length of the window, s | 5.02 [5.01-5.02] | 5.02 [5.02-5.02] | 5.02 [5.01-5.02] | 5.02 [5.02-5.02] |
| page: frames | 300 [296-300] | 300 [300-300] | 300 [300-300] | 297.5 [295-300] |
| page: p50 | 17 [17-17] | 17 [17-17] | 17 [17-17] | 17 [17-17] |
| page: p95 | 19 [19-19] | 19 [19-19] | 19 [19-19] | 20.5 [19-22] |
| page: p99 | 20 [19-27] | 20 [19-20] | 19 [19-20] | 28.5 [20-37] |
| page: max | 20 [20-73] | 20 [19-20] | 20 [20-20] | 37.5 [21-54] |
| page: over20 | 0 [0-4] | 0 [0-0] | 0 [0-0] | 16 [1-31] |
| page: workp95 | 6 [6-6] | 6 [6-6] | 5 [5-5] | 5 [5-5] |
| page: px | 5983 [5980-5986] | 5981 [5980-5981] | 5982 [5977-5982] | 5983 [5982-5984] |
| Timeline: cadence.composite.count | 300 [296-300] | 300 [300-300] | 300 [300-300] | 297.5 [295-300] |
| Timeline: cadence.composite.p50_ms | 16.89 [16.89-16.91] | 16.84 [16.81-16.9] | 16.89 [16.83-16.91] | 16.74 [16.59-16.89] |
| Timeline: cadence.composite.p95_ms | 21.38 [20.96-21.63] | 21.78 [21.55-21.93] | 21.48 [21.23-21.49] | 22.77 [21.38-24.15] |
| Timeline: cadence.composite.max_ms | 25.49 [24.36-56.81] | 24.66 [24.43-25.04] | 24.17 [23.94-26.77] | 40.81 [24.32-57.29] |
| Timeline: cadence.composite.missed_vsync_ratio | 0.01 [0-0.01] | 0 [0-0] | 0 [0-0] | 0.02 [0-0.04] |
| Timeline: breakdown.Script.pct | 11.41 [10.95-11.62] | 11.47 [11.32-11.49] | 10.88 [10.87-11.14] | 10.91 [10.8-11.02] |
| Timeline: breakdown.Style.pct | 1 [0.96-1.01] | 0.95 [0.95-0.96] | 0.83 [0.82-0.84] | 0.85 [0.83-0.86] |
| Timeline: breakdown.Layout.pct | 1.41 [1.35-1.44] | 1.39 [1.33-1.4] | 1.21 [1.18-1.22] | 1.21 [1.19-1.22] |
| Timeline: breakdown.Paint.pct | 2.41 [2.25-2.46] | 2.3 [2.21-2.34] | 1.62 [1.58-1.63] | 1.62 [1.58-1.66] |
| Timeline: breakdown.Composite.pct | 5.27 [4.95-6.41] | 5.18 [4.83-5.24] | 5.32 [5.22-5.43] | 9.03 [5.9-12.16] |
| Timeline: breakdown.Idle.pct | 78.26 [77.31-79.55] | 78.95 [78.65-79.02] | 80.13 [79.86-80.23] | 76.4 [73.09-79.7] |
| Timeline: layout.recalculate-styles.count | 83 [83-85] | 84 [80-85] | 83 [82-85] | 82.5 [82-83] |
| Timeline: layout.recalculate-styles.p95_ms | 0.93 [0.91-0.97] | 0.92 [0.9-0.92] | 0.8 [0.79-0.82] | 0.85 [0.8-0.89] |
| Timeline: layout.paint.count | 1852 [1850-1884] | 3170 [3050-3204] | 3120 [3094-3188] | 3092 [3056-3128] |
| Timeline: layout.paint.p95_ms | 0.27 [0.25-0.27] | 0.22 [0.22-0.24] | 0.23 [0.22-0.23] | 0.22 [0.21-0.22] |
| Timeline: layout.forced-layout.count | 83 [83-85] | 84 [80-85] | 83 [82-85] | 82.5 [82-83] |
| Timeline: layout.forced-layout.total_ms | 70.51 [67.68-72.25] | 69.87 [66.85-70.43] | 60.47 [59.36-60.95] | 60.44 [59.91-60.98] |
| Timeline: script.animation-frame-fired.count | 302 [298-302] | 302 [302-302] | 302 [302-302] | 299.5 [297-302] |
| Timeline: script.animation-frame-fired.p95_ms | 2.92 [2.83-3.08] | 2.88 [2.87-2.92] | 2.57 [2.54-2.63] | 2.63 [2.57-2.68] |
| Timeline: cpu.main.mean_pct | 21.37 [21.24-23.08] | 22.16 [21.74-22.34] | 20.27 [20.04-20.36] | 20.38 [20.32-20.43] |

#### hscroll

| number | before (3 of 3 captures) | after-all (3 of 3 captures) | after-default (0 of 3 captures) | after-default-loaded (0 of 2 captures) |
|---|---|---|---|---|
| length of the window, s | 5.02 [5.01-5.02] | 5.01 [5.01-5.02] | - | - |
| page: frames | 300 [300-300] | 300 [300-300] | - | - |
| page: p50 | 17 [17-17] | 17 [16-17] | - | - |
| page: p95 | 19 [19-19] | 19 [19-19] | - | - |
| page: p99 | 20 [20-20] | 19 [19-20] | - | - |
| page: max | 20 [20-20] | 20 [20-20] | - | - |
| page: over20 | 0 [0-0] | 0 [0-0] | - | - |
| page: workp95 | 2 [1-2] | 2 [2-2] | - | - |
| page: px | 2976 [2973-2978] | 2974 [2971-2974] | - | - |
| Timeline: cadence.composite.count | 300 [300-300] | 300 [300-300] | - | - |
| Timeline: cadence.composite.p50_ms | 16.51 [16.45-16.67] | 16.56 [16.42-16.58] | - | - |
| Timeline: cadence.composite.p95_ms | 19.09 [19.06-19.13] | 19.09 [19.05-19.11] | - | - |
| Timeline: cadence.composite.max_ms | 19.46 [19.18-20.12] | 19.35 [19.21-19.91] | - | - |
| Timeline: cadence.composite.missed_vsync_ratio | 0 [0-0] | 0 [0-0] | - | - |
| Timeline: breakdown.Script.pct | 6.32 [6.25-6.65] | 6.32 [6.22-6.37] | - | - |
| Timeline: breakdown.Style.pct | 0.01 [0-0.01] | 0 [0-0.01] | - | - |
| Timeline: breakdown.Layout.pct | 0.02 [0-0.02] | 0 [0-0.02] | - | - |
| Timeline: breakdown.Paint.pct | 0.04 [0.01-0.04] | 0.01 [0.01-0.04] | - | - |
| Timeline: breakdown.Composite.pct | 3.05 [2.6-3.05] | 2.65 [2.63-2.78] | - | - |
| Timeline: breakdown.Idle.pct | 90.63 [90.23-91.07] | 90.97 [90.84-91.15] | - | - |
| Timeline: layout.recalculate-styles.count | 2 [2-2] | 2 | - | - |
| Timeline: layout.recalculate-styles.p95_ms | 0.3 [0.29-0.31] | 0.31 | - | - |
| Timeline: layout.paint.count | 87 [19-87] | 19 [19-87] | - | - |
| Timeline: layout.paint.p95_ms | 0.12 [0.03-0.13] | 0.03 [0.03-0.14] | - | - |
| Timeline: script.animation-frame-fired.count | 302 [302-302] | 302 [302-302] | - | - |
| Timeline: script.animation-frame-fired.p95_ms | 0.8 [0.79-0.87] | 0.78 [0.78-0.8] | - | - |
| Timeline: cpu.main.mean_pct | 9.51 [9.39-9.95] | 9.39 [9.07-9.48] | - | - |

#### sweep

| number | before (3 of 3 captures) | after-all (3 of 3 captures) | after-default (3 of 3 captures) | after-default-loaded (2 of 2 captures) |
|---|---|---|---|---|
| length of the window, s | 4.53 [4.44-4.64] | 4.56 [4.43-4.66] | 4.49 [4.42-4.51] | 5.41 [5.4-5.42] |
| page: frames | 271 [266-278] | 273 [265-279] | 269 [265-270] | 314.5 [313-316] |
| page: p95 | 19 [19-19] | 19 [19-19] | 19 [19-19] | 28.5 [28-29] |
| page: over20 | 0 [0-0] | 0 [0-2] | 0 [0-1] | 45 [44-46] |
| page: steps | 53 [53-53] | 53 [53-53] | 53 [53-53] | 53 [53-53] |
| page: seenP95 | 9 [4-10] | 9 [4-12] | 7 [4-8] | 54 [47-61] |
| page: stepP50 | 22 [22-22] | 22 [22-23] | 22 [22-22] | 37.5 [37-38] |
| page: stepP95 | 38 [25-40] | 39 [23-40] | 37 [23-37] | 83 [76-90] |
| page: stepMax | 40 [38-54] | 41 [30-43] | 39 [24-41] | 97 [97-97] |
| Timeline: cadence.composite.count | 271 [266-278] | 273 [265-279] | 269 [265-270] | 314.5 [313-316] |
| Timeline: cadence.composite.p50_ms | 16.48 [16.48-16.54] | 16.65 [16.58-16.67] | 16.61 [16.55-16.65] | 16.84 [16.79-16.89] |
| Timeline: cadence.composite.p95_ms | 18.75 [18.72-19] | 18.74 [18.73-19.07] | 18.73 [18.71-18.8] | 28.35 [27.64-29.05] |
| Timeline: cadence.composite.max_ms | 21.99 [19.61-28.02] | 21.35 [19.6-21.59] | 20.81 [19.06-23.07] | 57.88 [42.69-73.06] |
| Timeline: cadence.composite.missed_vsync_ratio | 0 [0-0] | 0 [0-0] | 0 [0-0] | 0.08 [0.06-0.1] |
| Timeline: breakdown.Script.pct | 2.76 [2.69-2.93] | 2.7 [2.7-2.74] | 2.86 [2.84-2.92] | 2.59 [2.59-2.59] |
| Timeline: breakdown.Style.pct | 3.2 [3.08-3.44] | 3.25 [3.18-3.26] | 5.73 [5.65-5.85] | 4.93 [4.88-4.98] |
| Timeline: breakdown.Layout.pct | 1.52 [1.46-1.66] | 1.53 [1.5-1.55] | 2.33 [2.31-2.37] | 1.98 [1.96-1.99] |
| Timeline: breakdown.Paint.pct | 2.86 [2.79-3.24] | 2.91 [2.89-2.93] | 2.58 [2.52-2.58] | 2.22 [2.21-2.23] |
| Timeline: breakdown.Composite.pct | 5.39 [5.26-5.82] | 5.3 [5.27-5.47] | 9.32 [8.9-9.34] | 14.14 [13.91-14.36] |
| Timeline: breakdown.Idle.pct | 84.28 [82.91-84.72] | 84.34 [84.09-84.39] | 77.16 [76.97-77.77] | 74.15 [74-74.3] |
| Timeline: cpu.main.mean_pct | 16.86 [15.52-16.91] | 15.24 [14.67-15.29] | 18.75 [17.28-19.78] | 17.19 [16.25-18.12] |
| Timeline: layout.recalculate-styles.count | 175 [175-175] | 176 [176-176] | 208 [208-208] | 208 |
| Timeline: layout.recalculate-styles.p95_ms | 5.35 [5.12-5.58] | 5.31 [5.25-5.38] | 4.14 [4.06-4.18] | 4.29 |
| Timeline: layout.paint.count | 5276 [5276-5276] | 5932 [5932-5932] | 7380 [7380-7380] | 7380 |
| Timeline: layout.paint.p95_ms | 0.19 [0.17-0.2] | 0.12 [0.11-0.12] | 0.1 [0.09-0.1] | 0.1 |
| Timeline: script.animation-frame-fired.count | 378 | 380 [372-386] | 376 [372-377] | 420 |
| Timeline: script.animation-frame-fired.p95_ms | 0.18 | 0.15 [0.15-0.16] | 0.16 [0.15-0.16] | 0.17 |

#### resize

| number | before (0 of 3 captures) | after-all (3 of 3 captures) | after-default (3 of 3 captures) | after-default-loaded (2 of 2 captures) |
|---|---|---|---|---|
| length of the window, s | - | 2.18 [2.18-2.19] | 2.18 [2.17-2.18] | 2.19 [2.19-2.19] |
| page: frames | - | 131 [130-131] | 131 [130-131] | 129.5 [129-130] |
| page: p50 | - | 17 [16-17] | 17 [16-17] | 17 [17-17] |
| page: p95 | - | 19 [18-19] | 18 [18-18] | 19 [19-19] |
| page: max | - | 31 [19-32] | 19 [19-19] | 31 [30-32] |
| page: over20 | - | 1 [0-1] | 0 [0-0] | 5 [4-6] |
| page: workp95 | - | 5 [5-5] | 5 [5-5] | 6 [6-6] |
| page: moves | - | 120 [120-120] | 120 [120-120] | 120 [120-120] |
| page: peak | - | 524 [524-524] | 524 [524-524] | 524 [524-524] |
| Timeline: cadence.composite.count | - | 131 [130-131] | 131 [130-131] | 129.5 [129-130] |
| Timeline: cadence.composite.p50_ms | - | 16.41 [16.4-16.62] | 16.55 [16.48-16.62] | 16.81 [16.75-16.86] |
| Timeline: cadence.composite.p95_ms | - | 18.73 [18.4-18.77] | 18.32 [18.25-18.41] | 20.32 [19.87-20.76] |
| Timeline: cadence.composite.max_ms | - | 31.59 [19.49-31.93] | 19.68 [18.93-20.74] | 31.07 [29.76-32.37] |
| Timeline: cadence.composite.missed_vsync_ratio | - | 0.01 [0-0.01] | 0 [0-0] | 0.02 [0.01-0.02] |
| Timeline: breakdown.Script.pct | - | 4.28 [4.12-4.31] | 3.93 [3.93-3.94] | 4.14 [4.06-4.23] |
| Timeline: breakdown.Style.pct | - | 0.4 [0.39-0.4] | 0.34 [0.34-0.34] | 0.32 [0.3-0.34] |
| Timeline: breakdown.Layout.pct | - | 5.78 [5.73-5.82] | 6.92 [6.86-6.93] | 6.66 [6.19-7.12] |
| Timeline: breakdown.Paint.pct | - | 6.26 [6.16-6.29] | 4.78 [4.75-4.84] | 4.67 [4.37-4.96] |
| Timeline: breakdown.Composite.pct | - | 21.44 [21.37-23.06] | 33.22 [33.09-33.77] | 33.39 [30.54-36.25] |
| Timeline: breakdown.Idle.pct | - | 61.8 [60.29-62.09] | 50.82 [50.16-51.03] | 50.82 [47.1-54.54] |
| Timeline: layout.recalculate-styles.count | - | 119 [119-120] | 120 [120-120] | 109 [101-117] |
| Timeline: layout.recalculate-styles.p95_ms | - | 0.1 [0.09-0.1] | 0.07 [0.07-0.07] | 0.07 [0.07-0.07] |
| Timeline: layout.paint.count | - | 4878 [4878-4905] | 5484 [5484-5484] | 4988 [4621-5355] |
| Timeline: layout.paint.p95_ms | - | 0.22 [0.22-0.22] | 0.07 [0.06-0.07] | 0.08 [0.07-0.08] |
| Timeline: script.animation-frame-fired.count | - | 252 [251-253] | 253 [252-253] | 240.5 [232-249] |
| Timeline: script.animation-frame-fired.p95_ms | - | 0.2 [0.19-0.2] | 0.19 [0.18-0.19] | 0.21 [0.2-0.21] |
| Timeline: cpu.main.mean_pct | - | 26.77 [26.75-28.33] | 27.2 [22.36-27.58] | 25.57 [22.7-28.43] |

#### chooser

| number | before (0 of 3 captures) | after-all (3 of 3 captures) | after-default (3 of 3 captures) | after-default-loaded (2 of 2 captures) |
|---|---|---|---|---|
| length of the window, s | - | 6.22 [6.22-6.22] | 6.22 [6.22-6.22] | 6.22 [6.22-6.22] |
| page: frames | - | 323 [323-323] | 323 [323-323] | 323 [323-323] |
| page: p95 | - | 19 [19-19] | 19 [19-19] | 19 [19-19] |
| page: max | - | 19 [19-23] | 23 [19-23] | 20 [20-20] |
| page: over20 | - | 0 [0-2] | 1 [0-1] | 0 [0-0] |
| page: presses | - | 10 [10-10] | 10 [10-10] | 10 [10-10] |
| page: pressP50 | - | 16 [16-16] | 16 [16-16] | 15.5 [15-16] |
| page: pressP95 | - | 17 [17-17] | 18 [18-19] | 18.5 [18-19] |
| page: pressMax | - | 17 [17-17] | 18 [18-19] | 18.5 [18-19] |
| Timeline: cadence.composite.count | - | 325 [325-325] | 325 [325-325] | 325 [325-325] |
| Timeline: cadence.composite.p50_ms | - | 16.42 [16.39-16.46] | 16.46 [16.37-16.56] | 16.49 [16.45-16.54] |
| Timeline: cadence.composite.p95_ms | - | 18.74 [18.73-18.75] | 18.72 [18.71-18.75] | 18.74 [18.74-18.75] |
| Timeline: cadence.composite.max_ms | - | 19.52 [19.42-23.25] | 22.23 [20.74-24.68] | 25.22 [22.12-28.32] |
| Timeline: cadence.composite.missed_vsync_ratio | - | 0 [0-0] | 0 [0-0] | 0 [0-0] |
| Timeline: breakdown.Script.pct | - | 2.26 [2.16-2.62] | 2.26 [2.1-2.28] | 2.38 [2.37-2.4] |
| Timeline: breakdown.Style.pct | - | 0.11 [0.11-0.11] | 0.16 [0.16-0.17] | 0.18 [0.17-0.18] |
| Timeline: breakdown.Layout.pct | - | 0.31 [0.31-0.32] | 0.28 [0.28-0.29] | 0.29 [0.29-0.29] |
| Timeline: breakdown.Paint.pct | - | 0.33 [0.33-0.33] | 0.26 [0.26-0.27] | 0.28 [0.27-0.28] |
| Timeline: breakdown.Composite.pct | - | 1.76 [1.74-1.79] | 1.78 [1.77-1.87] | 2.15 [2.05-2.25] |
| Timeline: breakdown.Idle.pct | - | 95.23 [94.82-95.34] | 95.25 [95.13-95.43] | 94.73 [94.62-94.84] |
| Timeline: cpu.main.mean_pct | - | 5.53 [5.37-5.62] | 5.17 [4.56-6.07] | 6.17 [5.45-6.88] |

#### other marks (one line a capture)

- before nat-before-1: open.stats {"firstRowMs":141,"mounted":40,"rows":256}; columns {"headers":12,"revealed":-1,"withChooser":0}; prelude.ready {"mounted":40,"openMs":396,"preludeMs":340,"regionH":886,"regionW":1584,"rows":535,"scrollH":15005,"scrollW":1584}; resize.skipped {"present":0}; chooser.skipped {"present":0}; done {"totalMs":26953}
- before nat-before-2: open.stats {"firstRowMs":232,"mounted":40,"rows":256}; columns {"headers":12,"revealed":-1,"withChooser":0}; prelude.ready {"mounted":40,"openMs":552,"preludeMs":340,"regionH":886,"regionW":1584,"rows":535,"scrollH":15005,"scrollW":1584}; resize.skipped {"present":0}; chooser.skipped {"present":0}; done {"totalMs":26978}
- before nat-before-3: open.stats {"firstRowMs":163,"mounted":40,"rows":256}; columns {"headers":12,"revealed":-1,"withChooser":0}; prelude.ready {"mounted":40,"openMs":423,"preludeMs":353,"regionH":886,"regionW":1584,"rows":535,"scrollH":15005,"scrollW":1584}; resize.skipped {"present":0}; chooser.skipped {"present":0}; done {"totalMs":26792}
- after-all nat-after-all-2: open.stats {"firstRowMs":137,"mounted":40,"rows":256}; columns {"headers":12,"revealed":5,"withChooser":1}; prelude.ready {"mounted":40,"openMs":407,"preludeMs":340,"regionH":886,"regionW":1584,"rows":535,"scrollH":15005,"scrollW":1584}; resize.follow {"endW":124,"lagP50":11,"lagP95":14,"missed":0,"peakW":524,"startW":124}; done {"totalMs":37494}
- after-all nat-after-all-3: open.stats {"firstRowMs":202,"mounted":40,"rows":256}; columns {"headers":12,"revealed":5,"withChooser":1}; prelude.ready {"mounted":40,"openMs":459,"preludeMs":300,"regionH":886,"regionW":1584,"rows":535,"scrollH":15005,"scrollW":1584}; resize.follow {"endW":124,"lagP50":7,"lagP95":10,"missed":0,"peakW":524,"startW":124}; done {"totalMs":37605}
- after-all nat-after-all-4: open.stats {"firstRowMs":173,"mounted":40,"rows":256}; columns {"headers":12,"revealed":5,"withChooser":1}; prelude.ready {"mounted":40,"openMs":436,"preludeMs":360,"regionH":886,"regionW":1584,"rows":535,"scrollH":15005,"scrollW":1584}; resize.follow {"endW":124,"lagP50":11,"lagP95":14,"missed":1,"peakW":524,"startW":124}; done {"totalMs":37403}
- after-default nat-after-default-1: open.stats {"firstRowMs":190,"mounted":40,"rows":256}; columns {"headers":7,"revealed":-1,"withChooser":1}; prelude.ready {"mounted":40,"openMs":445,"preludeMs":342,"regionH":886,"regionW":1584,"rows":535,"scrollH":15005,"scrollW":1584}; hscroll.skipped {"present":0}; resize.follow {"endW":124,"lagP50":5,"lagP95":8,"missed":0,"peakW":524,"startW":124}; done {"totalMs":27880}
- after-default nat-after-default-4: open.stats {"firstRowMs":172,"mounted":40,"rows":256}; columns {"headers":7,"revealed":-1,"withChooser":1}; prelude.ready {"mounted":40,"openMs":434,"preludeMs":364,"regionH":886,"regionW":1584,"rows":535,"scrollH":15005,"scrollW":1584}; hscroll.skipped {"present":0}; resize.follow {"endW":124,"lagP50":6,"lagP95":9,"missed":0,"peakW":524,"startW":124}; done {"totalMs":27877}
- after-default nat-after-default-5: open.stats {"firstRowMs":119,"mounted":40,"rows":256}; columns {"headers":7,"revealed":-1,"withChooser":1}; prelude.ready {"mounted":40,"openMs":348,"preludeMs":354,"regionH":886,"regionW":1584,"rows":535,"scrollH":15005,"scrollW":1584}; hscroll.skipped {"present":0}; resize.follow {"endW":124,"lagP50":7,"lagP95":9,"missed":0,"peakW":524,"startW":124}; done {"totalMs":27693}
- after-default-loaded nat-after-default-2: open.stats {"firstRowMs":262,"mounted":40,"rows":256}; columns {"headers":7,"revealed":-1,"withChooser":1}; prelude.ready {"mounted":40,"openMs":772,"preludeMs":339,"regionH":886,"regionW":1584,"rows":535,"scrollH":15005,"scrollW":1584}; hscroll.skipped {"present":0}; resize.follow {"endW":124,"lagP50":5,"lagP95":533,"missed":11,"peakW":524,"startW":124}; done {"totalMs":29163}
- after-default-loaded nat-after-default-3: open.stats {"firstRowMs":223,"mounted":40,"rows":256}; columns {"headers":7,"revealed":-1,"withChooser":1}; prelude.ready {"mounted":40,"openMs":499,"preludeMs":326,"regionH":886,"regionW":1584,"rows":535,"scrollH":15005,"scrollW":1584}; hscroll.skipped {"present":0}; resize.follow {"endW":124,"lagP50":13,"lagP95":16,"missed":1,"peakW":524,"startW":124}; done {"totalMs":28830}

Load before and after each capture (1-minute, as `uptime` read it) and the recorder's exit:

```
nat-after-all-1: 0:33  up 13 days,  7:15, 5 users, load averages: 5.45 4.28 5.26 recorder exit 1; uptime after:  0:34  up 13 days,  7:16, 5 users, load averages: 11.11 6.45 6.02 
nat-after-all-2: 0:35  up 13 days,  7:17, 5 users, load averages: 7.42 6.37 6.03 recorder exit 0; uptime after:  0:36  up 13 days,  7:18, 5 users, load averages: 6.11 6.17 5.98 
nat-after-all-3: 0:37  up 13 days,  7:19, 5 users, load averages: 5.95 6.27 6.04 recorder exit 0; uptime after:  0:38  up 13 days,  7:20, 5 users, load averages: 7.74 6.65 6.19 
nat-after-all-4: 0:43  up 13 days,  7:25, 5 users, load averages: 8.99 14.36 10.46 recorder exit 0; uptime after:  0:44  up 13 days,  7:26, 5 users, load averages: 6.42 12.71 10.11 
nat-after-default-1: 0:38  up 13 days,  7:20, 5 users, load averages: 7.74 6.65 6.19 recorder exit 0; uptime after:  0:39  up 13 days,  7:21, 5 users, load averages: 21.98 10.64 7.69 
nat-after-default-2: 0:39  up 13 days,  7:21, 5 users, load averages: 25.18 11.49 8.01 recorder exit 0; uptime after:  0:40  up 13 days,  7:22, 5 users, load averages: 33.23 16.94 10.33 
nat-after-default-3: 0:40  up 13 days,  7:22, 5 users, load averages: 33.23 16.94 10.33 recorder exit 0; uptime after:  0:41  up 13 days,  7:23, 5 users, load averages: 25.79 17.85 11.12 
nat-after-default-4: 0:44  up 13 days,  7:26, 5 users, load averages: 6.71 12.67 10.11 recorder exit 0; uptime after:  0:45  up 13 days,  7:27, 5 users, load averages: 6.30 11.45 9.83 
nat-after-default-5: 0:45  up 13 days,  7:27, 5 users, load averages: 6.30 11.45 9.83 recorder exit 0; uptime after:  0:46  up 13 days,  7:28, 5 users, load averages: 9.78 11.53 9.98 
nat-before-1: 0:32  up 13 days,  7:14, 5 users, load averages: 4.63 3.78 5.17 recorder exit 0; uptime after:  0:33  up 13 days,  7:15, 5 users, load averages: 5.45 4.28 5.26 
nat-before-2: 0:34  up 13 days,  7:16, 5 users, load averages: 10.70 6.44 6.02 recorder exit 0; uptime after:  0:35  up 13 days,  7:17, 5 users, load averages: 7.42 6.37 6.03 
nat-before-3: 0:36  up 13 days,  7:18, 5 users, load averages: 6.11 6.17 5.98 recorder exit 0; uptime after:  0:37  up 13 days,  7:19, 5 users, load averages: 5.69 6.22 6.02
```

## 9. Not measured

MNR-T7 in a browser (guarded by the kit's G-C4); MNR-T18 to T20 (host store); memory over time (G-T5); a real GPU, touch, a person's mouse; WebKit at 4x (none exists); the native window with a real live-resize loop; the field columns (labels, annotations) beyond the chooser listing them. `sl`'s counts (1 commit, 28 rows and 434 / 448 cells a press, the same as `s` and `sn`) are in `after2-chromium-cv-count` and `-co-count`.

## 10. Reproduce

```sh
pnpm --filter @omniviewdev/kit run build
node --input-type=module -e "const { buildPage } = await import('./bench/table/lib.mjs'); buildPage({ react: 'normal', dist: 'bench/table/.cache/dist-after-normal' }); buildPage({ react: 'profiling', dist: 'bench/table/.cache/dist-after-profiling' });"
sh bench/table/columns-after.sh > bench/table/results/after-campaign.log     # about 1 h 50 min
sh bench/table/columns-after2.sh > bench/table/results/after2-campaign.log   # about 55 min, needs dist-after2-* (the same build from the commit that adds sn and sl)
sh bench/table/columns-after3.sh > bench/table/results/after3-campaign.log   # about 30 min
bench/table/native/after.sh nat                                              # about 12 min; stage first (stage.sh), keep the before app (NATIVE-WKPERF.md, section 8)
node bench/table/after-report.mjs timing base15 after15 --ranges             # also: counts, fit, b1, columns <before-tag|-> <after-tag> b:cfg,a:cfg [cfg=cfg,...]
sh bench/table/columns-bisect.sh > bench/table/results/bisect-campaign.log   # about 40 minutes
node bench/table/native/compare.mjs before=<dir>,... after-all=<dir>,... after-default=<dir>,...

# the investigation of 2026-12-14
node bench/table/columns.mjs --engine chromium --workload cr0 --configs s --count --trace --net-px 150 --rounds 3 --tag trace-chromium-cr0-net150   # who asked for a commit (builds .dist-columns-trace)
mkdir -p bench/table/.cache/kit-before && cp -R <a built kit dist with sha-256 133bda8f...>/. bench/table/.cache/kit-before/
node --input-type=module -e "const { buildPage } = await import('./bench/table/lib.mjs'); buildPage({ react: 'normal', dist: 'bench/table/.cache/dist-ctl-after-normal' }); buildPage({ react: 'normal', dist: 'bench/table/.cache/dist-ctl-before-normal', kit: 'bench/table/.cache/kit-before' });"
sh bench/table/columns-control.sh > bench/table/results/control-campaign.log                   # the kit before and the kit after in the same rounds (kits: about 25 minutes; `harness`: about 12)
node bench/table/after-report.mjs control ctl-chromium-cv s@before s,sn                           # the figures of each config and the change round by round
bench/table/native/paint.sh nat-px 'handles=[data-ov-resize]{display:none}' ...                  # one native capture a stylesheet; about 1 minute each
```

Raw trials: `bench/table/results/after*-*`, `ab-*`, `bis-*`, `nat-*` (gitignored).
