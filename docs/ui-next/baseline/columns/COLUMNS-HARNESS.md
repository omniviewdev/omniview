# Column workloads: the harness and its smoke

Worktree `/Users/joshuapare/Repos/omniviewdev/worktrees/ui-next-table-columns`, branch `ui-next-table-columns`, from `origin/main` 9b0c1155b. The kit under test is `packages/kit/dist` as built then: sha-256 `133bda8fddd15296…` (1,908,260 bytes), the same file the baseline pages of `bench/table/.cache/dist-base-*` import. Nothing under `packages/kit/src` was touched. This file lives in `results/`, which is gitignored: copy it out if it must be kept.

## What was added (all under `bench/table/`)

| Path | What |
|---|---|
| `columns.mjs` | The runner. `--engine chromium\|webkit --workload cr0\|cr1\|cv\|co\|ch --configs <list> --rounds N`; `--smoke`, `--count`, `--column`, `--cols`, `--net-px`, `--report`. Header comment lists every option. |
| `columns-smoke.sh` | Every workload against every config it applies to, one short round, in one engine. |
| `columns-campaign.sh` | The timing campaign of one engine (what Main specified), with `uptime` logged before each workload. |
| `columns-report.mjs` | Markdown tables from the trial files of runs already made: pooled percentiles of actions and frames, per-trial medians and quartiles of the engine's own counters. |
| `lib.mjs` (added) | `calibrateX`, `wheelX` (horizontal wheel, the direction turns at the ends), `dragSchedule` and `driveMoves` (a paced mouse path on the existing 60 Hz sender), `pressSchedule`, `drivePresses`, `heapUsed`. |
| `page/harness.ts` (added) | `ColumnsApi` and `OpRecord` types; the user-action recorder (`armOps`, `takeOps`: capture listeners on the window, each action closed by the macrotask after the first frame that follows it); `box`, `headerWidth`, `headers`, `watchWidth` (a ResizeObserver on one header cell), `scrollLeft`, `resetScrollX`, `resetColumns`; `scrollLefts` and `stamps` in the frame record; `cellRenders`. Opt-in: the other variants do exactly what they did. |
| `page/main.tsx` (added) | Routes `?variant=kc\|rc\|pf`. |
| `page/columnsWide.tsx` | The 16-column set (`?cols=wide`, the default) and the narrow five, built once; the caller-side state of visibility and order (`useColumnLayout`): the memoised `columns` array that is the only way the built kit takes either. |
| `page/BenchControls.tsx`, `page/columnsApi.ts` | The two buttons CV and CO press (real clicks), outside the table; what a column variant tells the harness. |
| `page/variants/KitColumns.tsx` | `kc`, the BEFORE: the built kit's `DataTable`. |
| `page/variants/ReferenceColumns.tsx` | `rc`: the old table (`@omniviewdev/base-ui`) with TanStack's column state, pinning and `columnResizing`. It can resize. |
| `page/variants/KitColumnsProto.tsx`, `page/proto/` | `pf`: the fork of the kit's table the resize strategies are made in (`DataTable`, `Row`, `TableBody`, `TableHeader`, `useRowModel`, `useTableFit`, `planFit`, the CSS), and `resize.ts`, one function per strategy. |

The fork is the kit's code line for line except what a strategy needs (see the header comment of each file): the planner takes the widths a person gave as fixed widths (the mock's solver) and keeps the identity column's kind, so a dragged identity stays pinned; a handle on every header cell; `content-visibility` as a data attribute of the region. What is cut, because the bench uses none of it: `rowMenu`, `pending`, `groupStart`, `onRowActivate`, `onRowFocus`, `rowGlyph`, `maxHeight`. The element-for-element DOM of `p0` (the fork without handles) equals the built kit's (checked: the same count of every tag inside the region), and the page compiles the same way: every component of the fork and of the variants is compiled by the React Compiler as the kit's is (`babel-plugin-react-compiler`, target 19, no bail-out; an `eslint-disable` of a React rule makes the compiler skip a whole component, so the fork carries none).

## Run

```sh
pnpm --filter @omniviewdev/kit run build                                  # the page imports the BUILT kit
node bench/table/columns.mjs --engine chromium --workload cr0 --configs r,pa,pb,pc,pd --rounds 5 --max-load 30 --tag chromium-cr0
node bench/table/columns.mjs --engine webkit --workload cv --configs s,pb --rounds 8 --max-load 30
node bench/table/columns.mjs --engine chromium --workload cr0 --configs r,pa,pb,pc,pd,pe --count --rounds 3   # React commits and renders (profiling build)
node bench/table/columns.mjs --report cam1-chromium-cr0                  # the one-line-a-config summary of a run made before
node bench/table/columns-report.mjs cam1-chromium-cr0,cam1-chromium-cr1 # markdown tables with pooled percentiles
sh bench/table/columns-smoke.sh chromium smoke                           # every workload x config, one short round (about 3 minutes)
sh bench/table/columns-campaign.sh chromium cam1                         # the timing campaign (about 45 minutes)
```

Configs (`--configs`, comma list of `config[+flag]`): `s` the built kit (the BEFORE); `r` the old table with TanStack's own column state and resizing; `p0` the fork without handles (a control for the fork); `pa` P-A React state, one set of widths per animation frame; `pb` P-B the planner runs outside React and writes `<col>` and `<table>` once a frame, one commit at the release; `pc` P-C TanStack v9 `columnSizingFeature` + `columnResizingFeature` (`onChange`), `useTable(options, () => null)`, widths as CSS variables written by a layout effect that subscribes to `table.atoms.columnSizing`; `pd` P-D only a guide line moves, one commit at the release; `pe` P-E the naive caller (every step is a new `columns` array). Flags: `+sync` commits P-A inside each frame (`flushSync`); `+cv` and `+cvc` put `content-visibility: auto` with an intrinsic size on the rows or the cells.

Workloads: `cr0` a real-mouse drag of one header edge +400 px then -400 px over 2 s at 60 moves a second, the table at rest (`--column flex` = Namespace, `--column identity` = Name, the pinned column, `--net-px N` ends the drag N px from where it began); `cr1` the same drag during the seeded sparse live updates (W1: 5 events a second, 2 rows each); `cv` one column hidden and shown 20 times, 500 ms apart, by pressing a control; `co` one column moved 5 positions and back, 20 presses, 500 ms apart; `ch` wheel deltaX at 1,200 px/s for 5 s (the direction turns at each end of the 517 px range of the wide set). The rows are the 5,025 real Pods, the cells real (`--cells real`), the wide set 16 columns (`--cols wide`, default) or the narrow five (`--cols narrow`).

A trial is a fresh browser context and page. It waits for a quiet machine (`--max-load`), opens the page, records 1 s of idle frames, warms up (the same workload, shorter; then the columns, rows and scroll as they were, and a second of quiet), then records the run: the frame recorder of the baseline harness, the user-action recorder, the engine's own counters before and after (CDP `Performance.getMetrics`: Chromium only), the JS heap before and after a forced collection (CDP, Chromium only), long tasks (Chromium's observer), and what the page believes is shown beside the text of its header cells.

## What a trial file holds (`results/<tag>/trial-r<round>-<config>.json`)

`frames.active` is the frames of the workload itself (a drag, from its first move to three frames after the last action closed; the frames around each press; the frames in which the scroll moved), with every interval and every frame's work in `intervals` and `work`; `frames.all` is the whole recording. `ops.<type>` summarises the user actions of that type from two clocks: `fromArrival` (the page's capture listener to the macrotask after the first frame that followed) and `latency` (the event's own `timeStamp` to the same point); `opRecords` is every action. `resize` is the dragged header cell as the engine drew it (a ResizeObserver: start, peak, end, and `follow`, the time from each pointer move to the frame in which the cell was as wide as the pointer asked), `scroll`, `columns` (the ids shown and the header texts, before and after), `cdp` (deltas in ms and counts), `heap`, `longTasks`, `counts` (the count runs: React commits split into those of the drag and those after the release or per press, rows rendered = identity cell calls, every cell's render calls), `drive` (how late and how slow the paced input itself was), `load` (the 1-minute load before and after the trial), `facts` (what the variant is; for `+cv`, what the engine skipped).

## Measurement artefacts

- **The input is real but paced from Node.** Playwright sends each move as one browser command, from this process, on an absolute 60 Hz schedule that never waits for an acknowledgement (the sender of `bench/app/wheel-driver.mjs`); a move is sent within 1 ms of its due time (`drive.latenessMs`: p95 0.7 ms in the median trial of the Chromium campaign; the worst of 9,600 sends was 15.9 ms late) and the browser acknowledges it about 6 ms later (p95 8 ms); no send failed and none waited for backpressure. Chromium dispatches pointer moves at the start of a frame (rAF-aligned), WebKit when they arrive.
- **`fromArrival` and `latency`.** An action closes at the macrotask after the first frame that follows its arrival, so a commit that React schedules after that frame (P-A without `+sync`) closes early: `follow` is the end-to-end figure (the frame that drew the width). In Chromium, `latency` from `event.timeStamp` adds the wait for the frame start, whose phase against the input clock is fixed within a page and differs between pages (a p50 of 2 ms in one page and 16 ms in the next for the same code): compare `fromArrival`. In WebKit a move is not aligned to a frame, so `fromArrival` includes the wait for the next frame (0 to 18 ms).
- **Headless WebKit's frame clock is not flat.** A second of idle frames (median of the campaign's trials): p50 16.7 ms, p95 18.0 to 18.2, max 18.4 to 18.6; Chromium: 16.7 ms at every percentile. An interval of 18 ms is a frame on time in WebKit, `over 20 ms` is the right stall count there, and `over 16.7 ms` would count about a tenth of its idle frames.
- **Cold smoke is not a measurement.** `--smoke` skips the warm-up and the idle second and is 0.8 s of drag, 4 presses, 1.5 s of scroll: its first moves pay for the engine's first layout and the JIT (a 30 to 45 ms first move is the norm). The campaign warms up.
- **A drag that ends where it began** (the specified +400 then -400) commits an unchanged width at the release, so the single commit of P-B, P-C and P-D has nothing to lay out. `--net-px 150` ends the drag 150 px wider: the campaign runs it for the four strategies.
- **A handle's drag does not change the pin set.** P-B and P-D apply a new pin set (a pinned group wider than half the table) only at the commit; no drag the bench makes reaches it (the identity is limited to 800 px, the group to 846 of 1,117).
- **TanStack's handler coalesces moves** to one a frame, so at a turn of the drag its peak can be a few px short of the pointer's (P-C: 301 px of 309 px in a 200 px smoke drag; `follow.missed` counts moves the width never matched).
- **`content-visibility: auto` does nothing on a native table**: a row and a cell are internal table boxes, and size containment, which skipping needs, has no effect on them (CSS Containment 2, "Size Containment"). Measured: of the 28 mounted rows (9 of them below the fold) 0 are skipped with the toggle on the rows or on the cells in Chromium (`facts.skippedByContentVisibility`). `+cv` therefore measures P-B with an attribute selector and nothing else.
- **The derived columns** of the wide set (Controller, Created, Selector, QoS class, CPU, Memory, Priority) are computed from the corpus's ten fields, once per row object: real in cost (a cell, a text to measure, a key to sort), invented in content. Node and IP are real but empty for 5,000 of the 5,025 Pods ("—").
- **The old table is not the kit's twin.** It has no planner (fixed sizes), 30 px rows and 40 mounted rows, a second cell wrapper, and its resize and visibility go through the table's context; read it as the old UI's reference, not as a variant of the same table.
- Heap, CDP durations, layout and style counts and long tasks are Chromium's; WebKit has none of them.
- A round runs every config once in a rotating order. With 8 configs and 10 rounds the first two configs lead one more round than the others; the order is in every trial (`order`).

## Smoke

Run on 2026-12-13 against the pages built at 14:52 from the tree as it stands (identity: kit dist sha-256 `133bda8f…`, commit 9b0c1155b, `dirty` because the bench is uncommitted), once BaselineBench's timing had ended (an earlier start at 14:38, which overlapped the last 7 minutes of its WebKit w0 run, was stopped after about a minute: its trials may show in BaselineBench's `load` columns for 14:38 to 14:39).

```sh
sh bench/table/columns-smoke.sh chromium smoke > bench/table/results/smoke-chromium.log   # 2 min 48 s, builds both pages first
sh bench/table/columns-smoke.sh webkit smoke > bench/table/results/smoke-webkit.log       # 3 min 6 s
```

`uptime` (1-minute, 5-minute, 15-minute load) before each workload, as the script wrote it; each trial also records the load before and after itself (`load` in its file; the tables below list them):

```
=== 14:49:41 chromium cr0 --configs s,p0,r,pa,pa+sync,pb,pb+cv,pb+cvc,pc,pd,pe | load 10.00 7.08 7.96
=== 14:49:59 chromium cr0 --column identity --net-px 100 --configs r,pa,pb,pc,pd | load 8.50 6.93 7.88
=== 14:50:09 chromium cr1 --configs r,pa,pa+sync,pb,pb+cv,pb+cvc,pc,pd,pe | load 7.66 6.80 7.82
=== 14:50:26 chromium cv --configs s,r,p0,pa,pb,pc,pd,pe | load 7.22 6.75 7.79
=== 14:50:43 chromium co --configs s,r,p0,pa,pb,pc,pd,pe | load 7.28 6.78 7.77
=== 14:50:59 chromium ch --configs s,r,p0,pa,pb,pc,pd,pe | load 7.20 6.79 7.76
=== 14:51:28 chromium cv --cols narrow --configs s,r,p0,pb | load 6.48 6.64 7.67
=== 14:51:36 chromium cr0 --count --configs r,pa,pb,pc,pd,pe | load 6.36 6.61 7.65
=== 14:51:52 chromium cv --count --configs s,r,p0,pb | load 5.54 6.42 7.56
=== 14:52:03 chromium co --count --configs s,r,p0,pb | load 5.93 6.46 7.56
=== 14:52:37 webkit cr0 --configs s,p0,r,pa,pa+sync,pb,pb+cv,pb+cvc,pc,pd,pe | load 6.98 6.61 7.57
=== 14:52:58 webkit cr0 --column identity --net-px 100 --configs r,pa,pb,pc,pd | load 6.98 6.65 7.56
=== 14:53:09 webkit cr1 --configs r,pa,pa+sync,pb,pb+cv,pb+cvc,pc,pd,pe | load 7.47 6.76 7.58
=== 14:53:29 webkit cv --configs s,r,p0,pa,pb,pc,pd,pe | load 6.65 6.62 7.52
=== 14:53:47 webkit co --configs s,r,p0,pa,pb,pc,pd,pe | load 7.74 6.84 7.57
=== 14:54:05 webkit ch --configs s,r,p0,pa,pb,pc,pd,pe | load 6.80 6.68 7.50
=== 14:54:36 webkit cv --cols narrow --configs s,r,p0,pb | load 5.52 6.37 7.36
=== 14:54:46 webkit cr0 --count --configs r,pa,pb,pc,pd,pe | load 9.84 7.24 7.65
=== 14:55:04 webkit cv --count --configs s,r,p0,pb | load 13.71 8.31 8.03
=== 14:55:17 webkit co --count --configs s,r,p0,pb | load 13.38 8.41 8.07
```

What it proved: every workload ran against every config it applies to, in both engines, with no page error, no failed or repeated trial; the kit (`s`) and the fork without handles (`p0`) have no handle and are reported skipped for the resize workloads (`s has no resize handle on namespace`); in CV the visible columns went 16 to 15 to 16 (the headers say the same) and in CO the moved column left index 3 for index 8, in the kit, the old table and the fork alike; in every resize config the dragged header cell went from its start width to start + the drag and back (Namespace 109 to 309 to 109 px for a 200 px smoke drag, 180 to 380 to 180 in the old table; the identity 216 to 416 to 316 with `--net-px 100`); P-D draws no width until the release (`follow: end only`); the count runs gave one commit for P-B, P-C and P-D, one a move for P-A and P-E and the old table, 28 rows a commit for P-E, and one commit and 28 rows for every press of CV and CO.

The numbers below are those of one cold trial of 0.8 s of drag, 4 presses or 1.5 s of scroll: they show that the columns are filled, not what the strategies cost. Columns: `op` is the pointer move (or press), from the page's listener to the end of the first frame after it; `follow` the time until the dragged cell was as wide as the pointer asked; `active` the frames of the workload; times in ms.

### Chromium

#### chromium cr0 (11 trials; load before/after per trial 10/9.68 9.68/9.68 9.68/9.14 9.14/9.14 9.14/9.14 9.14/8.89 8.89/8.89 8.89/8.5 8.5/8.5 9.68/9.68 10/10; started 14:51:36, load 6.36 6.61 7.65)

| config | op p50 | op p95 | op max | follow p50 | follow p95 | active p95 | active max | >20 ms | work p95 | layout ms | style ms | script ms | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| s | s has no resize handle on namespace |||||||||||||
| p0 | p0 has no resize handle on namespace |||||||||||||
| r | 11.3 | 25.2 | 41.8 | 9 | 23 | 16.7 | 33.3 | 2 | 12.39 | 24.1 | 236.5 | 103.9 | 1975 |
| pa | 0.6 | 3.1 | 37.3 | 18.3 | 51.9 | 16.7 | 33.3 | 1 | 2.91 | 11.6 | 35.8 | 13.7 | 458 |
| pa+sync | 3.2 | 6.3 | 27.4 | 2.5 | 5.8 | 16.7 | 16.7 | 0 | 3.25 | 9.4 | 30.3 | 12.4 | 431 |
| pb | 1.8 | 4.5 | 31.1 | 1 | 3.7 | 16.7 | 33.3 | 1 | 1.93 | 17.6 | 3 | 8.8 | 214 |
| pb+cv | 1.7 | 2 | 24.3 | 1 | 1.1 | 16.7 | 16.7 | 0 | 1.83 | 17.9 | 3.1 | 8.1 | 199 |
| pb+cvc | 2 | 3.9 | 35.6 | 1.2 | 2.4 | 16.7 | 33.3 | 1 | 2.29 | 20.6 | 3.2 | 8.7 | 199 |
| pc | 2.8 | 4.5 | 29 | 2 | 3.8 | 16.7 | 16.7 | 0 | 2.87 | 16.4 | 51.9 | 11.8 | 258 |
| pd | 0.4 | 0.5 | 1.6 | - | - | 16.7 | 16.7 | 0 | 0.42 | 0.1 | 1.5 | 6.6 | 178 |
| pe | 1.5 | 14.4 | 31.3 | 15.3 | 47.2 | 16.7 | 33.3 | 1 | 2.84 | 7.9 | 26.7 | 75.7 | 931 |

#### chromium cr0-identity (5 trials; load before/after per trial 8.5/7.98 7.98/7.98 7.98/7.66 7.66/7.66 8.5/8.5; started 14:51:36, load 6.36 6.61 7.65)

| config | op p50 | op p95 | op max | follow p50 | follow p95 | active p95 | active max | >20 ms | work p95 | layout ms | style ms | script ms | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| r | 11.2 | 22.6 | 39.7 | 8.9 | 20.1 | 16.7 | 33.3 | 1 | 11.92 | 23.3 | 232.9 | 99.5 | 1972 |
| pa | 1.4 | 1.6 | 29.9 | 17.2 | 48.2 | 16.7 | 33.3 | 1 | 1.51 | 18.3 | 52.1 | 15.2 | 465 |
| pb | 1.9 | 2.4 | 27.6 | 1.1 | 1.5 | 16.7 | 16.7 | 0 | 2.06 | 21.5 | 4.6 | 8.9 | 220 |
| pc | 3 | 6.1 | 29.5 | 2.2 | 5.2 | 16.7 | 33.3 | 1 | 3.02 | 18.7 | 55.1 | 12.2 | 292 |
| pd | 0.5 | 2.9 | 3.1 | - | - | 16.7 | 16.7 | 0 | 0.41 | 0.5 | 2.1 | 6.8 | 180 |

#### chromium cr1 (9 trials; load before/after per trial 7.66/7.37 7.37/7.37 7.37/7.37 7.37/7.42 7.42/7.42 7.42/7.22 7.22/7.22 7.22/7.22 7.66/7.66; started 14:50:09, load 7.66 6.80 7.82)

| config | op p50 | op p95 | op max | follow p50 | follow p95 | active p95 | active max | >20 ms | work p95 | layout ms | style ms | script ms | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| r | 11.7 | 31.8 | 48 | 9.2 | 29.7 | 16.7 | 33.3 | 1 | 12.81 | 23 | 224.5 | 118 | 11239 |
| pa | 1.3 | 17.3 | 29.1 | 17.4 | 35.5 | 16.7 | 16.7 | 0 | 3.07 | 15.5 | 47.1 | 52.2 | 4707 |
| pa+sync | 3.2 | 4.3 | 9.2 | 2.3 | 3.4 | 16.7 | 16.7 | 0 | 3.18 | 9.6 | 30.5 | 50.4 | 6082 |
| pb | 1.8 | 4.9 | 28.7 | 1 | 4.2 | 16.7 | 16.7 | 0 | 1.89 | 17.7 | 3.1 | 44.8 | 4597 |
| pb+cv | 1.8 | 4.3 | 24.5 | 1 | 3.5 | 16.7 | 16.7 | 0 | 1.89 | 18 | 3.1 | 44.3 | 4604 |
| pb+cvc | 2.1 | 5 | 7.2 | 1.2 | 4.1 | 16.7 | 16.7 | 0 | 2.08 | 11.9 | 2 | 42.6 | 4574 |
| pc | 2.8 | 8.4 | 29.5 | 2 | 7.6 | 16.7 | 33.3 | 1 | 2.9 | 16.5 | 52.4 | 48.7 | 4728 |
| pd | 0.5 | 3.6 | 3.7 | - | - | 16.7 | 16.7 | 0 | 0.38 | 0.1 | 0.9 | 41.6 | 4584 |
| pe | 1.6 | 8.7 | 25 | 15.3 | 20.9 | 16.7 | 16.7 | 0 | 2.94 | 8.8 | 28.4 | 126.9 | 5069 |

#### chromium cv (8 trials; load before/after per trial 6.96/6.73 6.73/6.73 6.73/6.73 6.73/7.31 7.31/7.31 7.31/7.28 6.96/6.96 7.22/6.96; started 14:51:52, load 5.54 6.42 7.56)

| config | op p50 | op p95 | op max | follow p50 | follow p95 | active p95 | active max | >20 ms | work p95 | layout ms | style ms | script ms | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| s | 20.2 | 43 | 43 | - | - | 33.3 | 33.3 | 1 | 1.12 | 2.9 | 4.6 | 25 | 528 |
| r | 11.9 | 45.2 | 45.2 | - | - | 33.3 | 33.3 | 1 | 2.4 | 1.8 | 21.7 | 21.3 | 1374 |
| p0 | 7.3 | 40 | 40 | - | - | 33.3 | 33.3 | 1 | 1.29 | 3.1 | 4.4 | 25.1 | 559 |
| pa | 8.2 | 36 | 36 | - | - | 33.3 | 33.3 | 1 | 0.9 | 2.8 | 4.5 | 25.1 | 524 |
| pb | 9.5 | 37.3 | 37.3 | - | - | 33.3 | 33.3 | 1 | 0.93 | 2.8 | 4.5 | 24.3 | 524 |
| pc | 7.2 | 36.5 | 36.5 | - | - | 33.3 | 33.3 | 1 | 1.01 | 2.9 | 4.6 | 25.4 | 521 |
| pd | 6.9 | 36 | 36 | - | - | 33.3 | 33.3 | 1 | 0.96 | 2.8 | 4.5 | 24.3 | 524 |
| pe | 6.9 | 37.6 | 37.6 | - | - | 33.3 | 33.3 | 1 | 1 | 2.8 | 4.7 | 24.7 | 524 |

#### chromium co (8 trials; load before/after per trial 7.34/7.34 7.34/7.34 7.34/7.39 7.39/7.39 7.39/7.2 7.2/7.2 7.28/7.34 7.28/7.28; started 14:52:03, load 5.93 6.46 7.56)

| config | op p50 | op p95 | op max | follow p50 | follow p95 | active p95 | active max | >20 ms | work p95 | layout ms | style ms | script ms | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| s | 20.2 | 37.5 | 37.5 | - | - | 33.3 | 33.3 | 1 | 1.04 | 3.3 | 1.2 | 24.9 | 506 |
| r | 7.5 | 34.6 | 34.6 | - | - | 33.3 | 33.3 | 1 | 2 | 2.9 | 2.8 | 20.6 | 1411 |
| p0 | 6.6 | 31.2 | 31.2 | - | - | 16.7 | 16.7 | 0 | 0.88 | 3.1 | 1.1 | 24.2 | 501 |
| pa | 6.9 | 31.1 | 31.1 | - | - | 33.3 | 33.3 | 1 | 0.91 | 3.3 | 1.2 | 24.5 | 535 |
| pb | 7.3 | 35.5 | 35.5 | - | - | 33.3 | 33.3 | 1 | 0.93 | 3.3 | 1.3 | 24.9 | 501 |
| pc | 7.9 | 38.8 | 38.8 | - | - | 33.3 | 33.3 | 1 | 0.85 | 3.5 | 1.2 | 25 | 498 |
| pd | 6.6 | 42.6 | 42.6 | - | - | 33.3 | 33.3 | 1 | 1.06 | 3.4 | 1.2 | 28 | 507 |
| pe | 6.7 | 38.3 | 38.3 | - | - | 33.3 | 33.3 | 1 | 1 | 3.3 | 1.2 | 24.1 | 507 |

#### chromium ch (8 trials; load before/after per trial 6.94/7.03 7.03/6.63 6.63/6.26 6.26/6.26 6.26/5.92 5.92/6.48 6.94/6.94 7.2/6.94; started 14:50:59, load 7.20 6.79 7.76)

| config | op p50 | op p95 | op max | follow p50 | follow p95 | active p95 | active max | >20 ms | work p95 | layout ms | style ms | script ms | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| s | - | - | - | - | - | 16.7 | 16.7 | 0 | 0.17 | 0 | 0.4 | 13.2 | 43 |
| r | - | - | - | - | - | 16.7 | 33.3 | 2 | 0.25 | 0 | 0 | 8.2 | 37 |
| p0 | - | - | - | - | - | 16.7 | 16.7 | 0 | 0.13 | 0 | 0.4 | 10.1 | 43 |
| pa | - | - | - | - | - | 16.7 | 16.7 | 0 | 0.18 | 0.5 | 0.4 | 13.3 | 72 |
| pb | - | - | - | - | - | 16.7 | 16.7 | 0 | 0.15 | 0 | 0.4 | 10.9 | 40 |
| pc | - | - | - | - | - | 16.7 | 16.7 | 0 | 0.16 | 0.5 | 0.4 | 13.7 | -189 |
| pd | - | - | - | - | - | 16.7 | 16.7 | 0 | 0.17 | 0 | 0.4 | 13.1 | 43 |
| pe | - | - | - | - | - | 16.7 | 16.7 | 0 | 0.16 | 0 | 0.4 | 11.1 | 40 |

#### chromium cv-narrow (4 trials; load before/after per trial 6.48/6.36 6.36/6.36 6.48/6.48 6.48/6.48; started 14:51:52, load 5.54 6.42 7.56)

| config | op p50 | op p95 | op max | follow p50 | follow p95 | active p95 | active max | >20 ms | work p95 | layout ms | style ms | script ms | heap Δ KB |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| s | 6.7 | 39.2 | 39.2 | - | - | 33.3 | 33.3 | 1 | 0.82 | 1.4 | 0.8 | 20.1 | 394 |
| r | 6.9 | 37.3 | 37.3 | - | - | 33.3 | 33.3 | 1 | 1.04 | 2.7 | 9.8 | 19 | 956 |
| p0 | 4.6 | 35.6 | 35.6 | - | - | 33.3 | 33.3 | 1 | 0.69 | 1.4 | 0.7 | 18.3 | 390 |
| pb | 3.6 | 31.4 | 31.4 | - | - | 33.3 | 33.3 | 1 | 0.65 | 1.4 | 0.8 | 18.2 | 390 |

#### chromium cr0-count (6 trials; load before/after per trial 6.09/6.09 6.09/5.77 5.77/5.77 5.77/5.54 5.54/5.54 6.36/6.09; started 14:51:36, load 6.36 6.61 7.65)

| config | commits | during the drag | after the release | rows rendered | cell renders |
|---|---|---|---|---|---|
| r | 81 | 79 | 2 | 0 | 0 |
| pa | 48 | 47 | 1 | 0 | 0 |
| pb | 1 | 0 | 1 | 0 | 0 |
| pc | 1 | 0 | 1 | 0 | 0 |
| pd | 1 | 0 | 1 | 0 | 0 |
| pe | 48 | 47 | 1 | 1344 | 21504 |

#### chromium cv-count (4 trials; load before/after per trial 5.92/5.92 5.92/5.93 5.74/5.92 5.74/5.74; started 14:51:52, load 5.54 6.42 7.56)

| config | commits | during the drag | after the release | rows rendered | cell renders |
|---|---|---|---|---|---|
| s | 4 | - | - | 112 | 1736 |
| r | 8 | - | - | 0 | 0 |
| p0 | 4 | - | - | 112 | 1736 |
| pb | 4 | - | - | 112 | 1736 |

#### chromium co-count (4 trials; load before/after per trial 5.69/5.69 5.69/5.32 5.93/5.69 5.93/5.93; started 14:52:03, load 5.93 6.46 7.56)

| config | commits | during the drag | after the release | rows rendered | cell renders |
|---|---|---|---|---|---|
| s | 6 | - | - | 112 | 1792 |
| r | 8 | - | - | 0 | 0 |
| p0 | 4 | - | - | 112 | 1792 |
| pb | 4 | - | - | 112 | 1792 |

### WebKit

#### webkit cr0 (11 trials; load before/after per trial 6.98/6.98 6.98/7.15 7.15/7.15 7.15/7.61 7.61/7.61 7.61/7.61 7.61/7.32 7.32/7.32 7.32/6.98 6.98/6.98 6.98/6.98; started 14:54:46, load 9.84 7.24 7.65)

| config | op p50 | op p95 | op max | follow p50 | follow p95 | active p95 | active max | >20 ms | work p95 |
|---|---|---|---|---|---|---|---|---|---|
| s | s has no resize handle on namespace |||||||||
| p0 | p0 has no resize handle on namespace |||||||||
| r | 27.2 | 41 | 41.8 | 16.8 | 27 | 29.1 | 40.4 | 15 | 40.82 |
| pa | 3.9 | 19.5 | 20.2 | 17.9 | 34 | 18.5 | 20.5 | 1 | 3 |
| pa+sync | 16.8 | 18.2 | 26.1 | 14.1 | 15.3 | 18.1 | 18.5 | 0 | 6.26 |
| pb | 3.7 | 5.1 | 7.6 | 1 | 2.5 | 18.2 | 18.6 | 0 | 4.5 |
| pb+cv | 16.6 | 20.5 | 21.3 | 14 | 17.7 | 18.3 | 19 | 0 | 3.44 |
| pb+cvc | 16.7 | 21.2 | 22 | 12.8 | 17.5 | 18.3 | 19.4 | 0 | 5.12 |
| pc | 19.7 | 21 | 21.1 | 14 | 15.4 | 17.9 | 18 | 0 | 6.14 |
| pd | 15.2 | 16.8 | 19 | - | - | 18.2 | 18.5 | 0 | 1.44 |
| pe | 3.2 | 4.9 | 8.3 | 17.5 | 19 | 18.3 | 19 | 0 | 3.48 |

#### webkit cr0-identity (5 trials; load before/after per trial 6.98/6.82 6.82/6.82 6.82/6.82 6.82/7.47 6.98/6.98; started 14:54:46, load 9.84 7.24 7.65)

| config | op p50 | op p95 | op max | follow p50 | follow p95 | active p95 | active max | >20 ms | work p95 |
|---|---|---|---|---|---|---|---|---|---|
| r | 28.2 | 37.6 | 46.4 | 24.7 | 34.1 | 37.8 | 48 | 16 | 36.94 |
| pa | 4.2 | 18.1 | 21 | 17.8 | 32.2 | 18.2 | 21 | 1 | 3.52 |
| pb | 16.9 | 19.7 | 19.9 | 13.9 | 16.8 | 18.4 | 19.5 | 0 | 3.96 |
| pc | 19.5 | 22.6 | 23.8 | 13.7 | 19.8 | 17.8 | 18.1 | 0 | 6.38 |
| pd | 16.2 | 17.6 | 20 | - | - | 18.1 | 18.8 | 0 | 1.38 |

#### webkit cr1 (9 trials; load before/after per trial 7.47/7.6 7.6/7.6 7.6/7.31 7.31/7.31 7.31/6.88 6.88/6.88 6.88/6.88 6.88/6.65 7.47/7.47; started 14:53:09, load 7.47 6.76 7.58)

| config | op p50 | op p95 | op max | follow p50 | follow p95 | active p95 | active max | >20 ms | work p95 |
|---|---|---|---|---|---|---|---|---|---|
| r | 24.9 | 39.5 | 40.5 | 16.6 | 24.9 | 27.5 | 39 | 14 | 39.3 |
| pa | 16.1 | 18.2 | 19.1 | 30.6 | 32.5 | 18.1 | 19.3 | 0 | 3.2 |
| pa+sync | 6.6 | 8.4 | 22.2 | 3.9 | 5.5 | 18.3 | 18.5 | 0 | 7.22 |
| pb | 3.7 | 5.3 | 6.1 | 1.2 | 2.6 | 18.3 | 19.5 | 0 | 3.36 |
| pb+cv | 16.9 | 20.5 | 21.9 | 14.3 | 17.5 | 18.1 | 18.5 | 0 | 4.1 |
| pb+cvc | 16.8 | 18.2 | 22 | 12.8 | 14.3 | 18 | 18.1 | 0 | 5.64 |
| pc | 5.9 | 7 | 8 | 3.3 | 3.7 | 20 | 20.4 | 2 | 3.76 |
| pd | 2.6 | 5.8 | 5.9 | - | - | 18.2 | 18.5 | 0 | 1.32 |
| pe | 13.4 | 17.2 | 18.3 | 28.2 | 33.2 | 18.5 | 23.2 | 1 | 3.2 |

#### webkit cv (8 trials; load before/after per trial 6.36/6.36 6.36/6.33 6.33/6.33 6.33/6.06 6.06/6.06 6.06/6.06 6.65/6.36 6.65/6.65; started 14:55:04, load 13.71 8.31 8.03)

| config | op p50 | op p95 | op max | follow p50 | follow p95 | active p95 | active max | >20 ms | work p95 |
|---|---|---|---|---|---|---|---|---|---|
| s | 13.8 | 16.4 | 16.4 | - | - | 18.2 | 18.2 | 0 | 3.52 |
| r | 17.1 | 19.1 | 19.1 | - | - | 27.1 | 27.1 | 4 | 2.34 |
| p0 | 11.5 | 18.6 | 18.6 | - | - | 25.6 | 25.6 | 2 | 3.12 |
| pa | 15.3 | 17.2 | 17.2 | - | - | 18.9 | 18.9 | 0 | 3.06 |
| pb | 15.8 | 15.9 | 15.9 | - | - | 18.6 | 18.6 | 0 | 3.32 |
| pc | 15.8 | 17.4 | 17.4 | - | - | 18.6 | 18.6 | 0 | 3.54 |
| pd | 11.6 | 15.5 | 15.5 | - | - | 18.5 | 18.5 | 0 | 3 |
| pe | 13.3 | 16.1 | 16.1 | - | - | 19.5 | 19.5 | 0 | 3.36 |

#### webkit co (8 trials; load before/after per trial 7.68/7.68 7.68/7.68 7.68/7.3 7.3/7.3 7.3/6.8 6.8/6.8 7.74/7.68 7.74/7.74; started 14:55:17, load 13.38 8.41 8.07)

| config | op p50 | op p95 | op max | follow p50 | follow p95 | active p95 | active max | >20 ms | work p95 |
|---|---|---|---|---|---|---|---|---|---|
| s | 12.4 | 13 | 13 | - | - | 18 | 18 | 0 | 3.1 |
| r | 11 | 14.4 | 14.4 | - | - | 25.5 | 25.5 | 1 | 2.7 |
| p0 | 10.1 | 10.8 | 10.8 | - | - | 20.1 | 20.1 | 1 | 3.4 |
| pa | 16.2 | 16.3 | 16.3 | - | - | 18.5 | 18.5 | 0 | 3.4 |
| pb | 11.7 | 14.9 | 14.9 | - | - | 18.2 | 18.2 | 0 | 3.4 |
| pc | 16.3 | 17.2 | 17.2 | - | - | 18.5 | 18.5 | 0 | 3.36 |
| pd | 12.7 | 12.8 | 12.8 | - | - | 20.1 | 20.1 | 1 | 3.44 |
| pe | 12 | 16.3 | 16.3 | - | - | 18.4 | 18.4 | 0 | 3.24 |

#### webkit ch (8 trials; load before/after per trial 6.21/5.96 5.96/5.96 5.96/5.8 5.8/5.74 5.74/5.52 5.52/5.52 6.5/6.21 6.8/6.5; started 14:54:05, load 6.80 6.68 7.50)

| config | op p50 | op p95 | op max | follow p50 | follow p95 | active p95 | active max | >20 ms | work p95 |
|---|---|---|---|---|---|---|---|---|---|
| s | - | - | - | - | - | 18.2 | 18.6 | 0 | 0.44 |
| r | - | - | - | - | - | 18 | 18.4 | 0 | 0.48 |
| p0 | - | - | - | - | - | 18.2 | 18.4 | 0 | 0.48 |
| pa | - | - | - | - | - | 18.1 | 18.4 | 0 | 0.52 |
| pb | - | - | - | - | - | 18.3 | 18.6 | 0 | 0.68 |
| pc | - | - | - | - | - | 18.3 | 25.9 | 2 | 0.54 |
| pd | - | - | - | - | - | 18.2 | 18.6 | 0 | 0.64 |
| pe | - | - | - | - | - | 18.2 | 18.6 | 0 | 0.64 |

#### webkit cv-narrow (4 trials; load before/after per trial 5.48/9.84 9.84/9.84 5.48/5.48 5.52/5.48; started 14:55:04, load 13.71 8.31 8.03)

| config | op p50 | op p95 | op max | follow p50 | follow p95 | active p95 | active max | >20 ms | work p95 |
|---|---|---|---|---|---|---|---|---|---|
| s | 16.7 | 18.2 | 18.2 | - | - | 18.6 | 18.6 | 0 | 1.32 |
| r | 12.1 | 13.8 | 13.8 | - | - | 24.2 | 24.2 | 2 | 2.32 |
| p0 | 10.1 | 12.5 | 12.5 | - | - | 24 | 24 | 1 | 1.6 |
| pb | 7 | 10.2 | 10.2 | - | - | 22 | 22 | 2 | 1.52 |

#### webkit cr0-count (6 trials; load before/after per trial 11.22/11.6 11.6/11.6 11.6/14.03 14.03/14.03 14.03/13.71 9.84/11.22; started 14:54:46, load 9.84 7.24 7.65)

| config | commits | during the drag | after the release | rows rendered | cell renders |
|---|---|---|---|---|---|
| r | 77 | 75 | 2 | 0 | 0 |
| pa | 42 | 41 | 1 | 0 | 0 |
| pb | 1 | 0 | 1 | 0 | 0 |
| pc | 1 | 0 | 1 | 0 | 0 |
| pd | 1 | 0 | 1 | 0 | 0 |
| pe | 48 | 47 | 1 | 1344 | 21504 |

#### webkit cv-count (4 trials; load before/after per trial 13.33/13.38 13.38/13.38 13.33/13.33 13.71/13.33; started 14:55:04, load 13.71 8.31 8.03)

| config | commits | during the drag | after the release | rows rendered | cell renders |
|---|---|---|---|---|---|
| s | 4 | - | - | 112 | 1736 |
| r | 8 | - | - | 0 | 0 |
| p0 | 5 | - | - | 112 | 1736 |
| pb | 4 | - | - | 112 | 1736 |

#### webkit co-count (4 trials; load before/after per trial 12.26/12.26 12.26/11.43 12.71/12.26 12.71/12.71; started 14:55:17, load 13.38 8.41 8.07)

| config | commits | during the drag | after the release | rows rendered | cell renders |
|---|---|---|---|---|---|
| s | 4 | - | - | 112 | 1792 |
| r | 8 | - | - | 0 | 0 |
| p0 | 4 | - | - | 112 | 1792 |
| pb | 4 | - | - | 112 | 1792 |

## Gotchas found while building it

- **(Repository lint is Oxlint now, whose comments the compiler does not read.) An `eslint-disable` of a React rule makes the React Compiler skip the whole component** ("React Compiler has skipped optimizing this component because one or more React ESLint rules were disabled"). The kit is compiled, so a `// eslint-disable-next-line react-hooks/exhaustive-deps` anywhere in a component of the kit drops that component's memoisation without a warning. The fork's first version had one; it was rewritten (a ref read inside the effect) and every component of the fork and of the variants was then checked to compile: `node` + `babel-plugin-react-compiler` with a `logger`, target 19, as the bench's Vite config sets it.
- **TanStack Table v9's resize handler starts from `columnSizing[id] ?? columnDef.size` (150), not from the width the cell has.** A table whose widths come from a planner must put the planned width into the sizing state at pointer-down (P-C does), or the first move jumps to the default size plus the drag. `useTable` returns a new object every render (a `useMemo` over the options): subscribe to `table.atoms.*`, which are stable, not to the object.
- **A custom property written on the `<table>` re-styles its whole subtree; a plain property on a `<col>` or on the `<table>` does not.** That is the difference between P-B (`style.width`) and P-A, P-C, P-E (`--_width`, `--_table-width`, `--col-*-size`): see the campaign. The kit's lint bans `setProperty` and allows inline `--_*` custom properties only; a direct `el.style.width = …` is not matched by either rule (it has precedent in `Sortable`).
- **`content-visibility: auto` is a no-op on `<tr>` and `<td>`** (see the artefacts above). TanStack's example uses it on `div` rows with `display: flex`.
- **The frame work of the recorder does not see React's own task.** It runs from the start of a rAF callback to the next macrotask, and React renders an update that arrives from a rAF callback or an event in a scheduler task after that: a strategy that commits per step (P-A without `+sync`, P-E) shows a small `work` and a large `script`; read `script ms`, `follow` and the counts with it.
- **Do not edit `columns.mjs` or `lib.mjs`, or rebuild `.dist-columns-*`, while a campaign runs**: every workload of the campaign is a new `node` process that reads them again.
- Cancelling a `nohup sh script &` job with `proc://<id>/kill` stops the shell and leaves its `node` child (and the browser) running; Playwright's SIGTERM handler does not exit. Stop it with `kill -9` of the recorded pid.

## Not covered

Native WKWebView, a real GPU, touch resize, the keyboard resize and fit-on-double-click of the mock, a drag started while the table is scrolled sideways, a pinned group wider than half the table (P-B and P-D apply a new pin set at the commit), the selection column as a drag target. A P-C variant that keeps TanStack's gesture and state but writes `style.width` as P-B does (to separate TanStack's machinery from the cost of the CSS variables) was not built.
