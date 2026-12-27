# Table bench

Measures the kit's `DataTable` in WebKit and Chromium on the real Pod rows of `corpus/`, against the table the product ships today. It is the harness of row 1a.3b (`docs/ui-next/status/1a.3b.md`); the rule that reads its numbers is written in `docs/ui-next/status/1a.3.md` and the numbers are in `docs/ui-next/baseline/2026-11-16-table.md`. It lives outside `packages/kit` and `ui-next`: the kit does not know what a Pod is, and the bench takes rows through one generic shape.

| Path | What |
|---|---|
| `corpus/` | The real-row code: `podRowsFromList` (a `kubectl get pods -A -o json` list to rows), `updates.mjs` (the seeded sparse live-update workload), `longTail.mjs` (a seeded long-tailed set of the same shape), their tests. `corpus/README.md` explains the three real sizes and what a copy of a real shape is not. |
| `prepare.mjs` | Makes `.cache/corpus/rows-25|1025|5025.json` from the kind corpus (`TABLE_CORPUS_DIR`, else `$TMPDIR/ui1a3-table`, else `/tmp/ui1a3-table`) and `rows-tail-5025.json`; records the sha-256 of every source file in `corpus.json`. |
| `page/` | The page a trial loads. `main.tsx` mounts one variant chosen by `?variant=`; `harness.ts` is `window.__bench`: the frame recorder, the live-update driver and the probes; `variants/` hold S (the kit's `DataTable`), R (the library table of `@omniviewdev/base-ui`) and C (a windowed scroller of plain divs); `columns.tsx` the narrow column set in plain and real cells; `fit.ts` the planner's own bench. |
| `vite.config.ts` | Builds the page (React Compiler as the product's sources get it; `OV_BENCH_REACT=profiling` swaps in `react-dom/profiling` for the count runs). The kit comes from its built `dist`. |
| `lib.mjs` | Build, serve (cross-origin isolated, so both engines give sub-millisecond timestamps), open a fresh page, paced wheel input, CDP metrics. |
| `run.mjs` | The timing matrix: interleaved paired trials of the configs of one engine and workload. |
| `analyze.mjs`, `figures.mjs`, `sweep.mjs`, `report.mjs` | Apply the committed decision rule to the trials and print every figure with its spread; the overscan and step sweep; fill a baseline file's tables from the analysis. |
| `columns.mjs`, `columns-smoke.sh`, `columns-campaign.sh`, `columns-report.mjs` | The COLUMN workloads (CR resize, CV visibility, CO reorder, CH horizontal scroll) on the wide and the narrow column set, for the built kit, the old table and the resize prototypes; the smoke of every workload against every config in one engine; the timing campaign of one engine; markdown tables from the trial files. See "Column workloads" below. |
| `columns-after.sh`, `after-report.mjs`, `native/compare.mjs` | The AFTER of the column work (`docs/ui-next/baseline/columns/AFTER.md`): the campaign that runs the table bench's set 2 and the column workloads of campaign 1 against the page frozen after the work; the tables that set those runs beside their BEFORE (the same figures computed the same way from the trial files, the change of the medians and a Mann-Whitney p); the same for the native captures (`native/`). |
| `page/columnsWide.tsx`, `page/BenchControls.tsx`, `page/columnsApi.ts`, `page/variants/KitColumns.tsx`, `page/variants/ReferenceColumns.tsx`, `page/variants/KitColumnsProto.tsx`, `page/proto/` | The page side of the column workloads: the 16-column set, the two buttons CV and CO press, the variants (`?variant=kc|rc|pf`), and `proto/`, the fork of the kit's table the resize strategies are made in. |
| `nest.mjs`, `nest/` | A `DataTable` of 50,000 rows flat (two builds of the kit) and nested with every row open: scroll frames, rows rendered and commits, a leaf update, opening a row. |
| `a11y.mjs` | The accessibility veto: aria snapshot, the Chromium tree, Tab stops, axe-core (`AXE=<axe.min.js>`). |
| `counts.mjs` | The exact counts in a real engine (elements, listeners, commits, root writes). |
| `w3.mjs` | Mount time, the bulk re-mount of a 60-row window (B1) and the sort. |
| `fit.mjs` | B5: plan time and the sampled widths against a full-DOM oracle. |
| `matrix.sh`, `pack.mjs` | The commands of the timing matrix; pack the results into `docs/ui-next/baseline/raw/1a3b/`. |

## Run

```sh
pnpm --filter @omniviewdev/kit run build        # the page imports the BUILT kit
node bench/table/prepare.mjs                    # rows from the kind corpus (needs /tmp/ui1a3-table or TABLE_CORPUS_DIR)
node bench/table/run.mjs --engine webkit --workload w1 --configs s,r,c --rounds 15 --tag webkit-w1
node bench/table/analyze.mjs <prefix>           # after sh bench/table/matrix.sh <prefix>
```

Playwright's browsers must be installed (`pnpm exec playwright install webkit chromium`). A run takes about 10 minutes per engine, workload and CPU rate (15 rounds of the configs). Do not run anything else on the machine while it does: the runner reads the 1-minute load average before and after every trial, repeats a trial above 12 (`--max-load`) and records how often.

## Variants and workloads

| | |
|---|---|
| S | the kit's `DataTable` |
| A | the layout the old table ships, rebuilt on the same components (absolute rows, flex rows, explicit ARIA roles). It was removed by the cleanup commit after the measurement (the rule deletes the loser); it exists on commit `f4b92809` and the page built there is what `matrix.sh` measured (`1570a872`) |
| R | the old table, mounted as the host mounts it (`ui/components/tables/Resources/ResourceTableContainer.tsx`): fixed 30 px rows, one line, the identity's namespace a column of its own |
| C | the control: the same windowing over plain divs |
| W0 | wheel input at 1,200 px/s, 60 events a second from Node, for 5 s after a 3 s warm-up of the same scroll |
| W1 | W0 with the seeded sparse updates at the row level: 5 events a second, 2 rows each, every tenth touch a delete and recreate |

A frame is a requestAnimationFrame callback; intervals are the deltas of its timestamps; frame work is from the start of the callback to the next message-channel macrotask (callbacks, style, layout and the main-thread part of paint). Percentiles are nearest-rank. The scroll window is the frames between the first and the last frame whose scroll position moved.

## Column workloads

`columns.mjs` measures what a change to the columns costs. It is the harness of the column-features work (visibility, custom field columns, user resize and width, reorder), written before the features so that the same numbers can be taken after. The rows are the 5,025 real Pods with the real cells; a trial is a fresh page, as in `run.mjs`, and a round runs every config once in a rotating order.

```sh
pnpm --filter @omniviewdev/kit run build                       # the page imports the BUILT kit
node bench/table/columns.mjs --engine chromium --workload cr0 --configs r,pa,pb,pc,pd --rounds 5 --max-load 30 --tag chromium-cr0
node bench/table/columns.mjs --engine webkit --workload cv --configs s,p0 --smoke --max-load 30      # smoke: proves the workload runs, measures nothing
node bench/table/columns.mjs --engine chromium --workload cr0 --configs pa,pb,pc,pd --count --rounds 1  # React commits and renders (profiling build)
node bench/table/columns.mjs --report chromium-cr0                                                  # the summary of a run made before
sh bench/table/columns-smoke.sh webkit smoke                                                         # every workload x config, one short round (about 4 minutes)
sh bench/table/columns-campaign.sh chromium cam1                                                    # the timing campaign of one engine (about 45 minutes); NO_BUILD=1 reuses the frozen pages
node bench/table/columns-report.mjs cam1-chromium-cr0,cam1-chromium-cv                              # markdown tables: pooled percentiles, per-trial medians with quartiles
```

| Workload | What it does |
|---|---|
| `cr0` | Live resize: a real-mouse drag (Playwright, 60 moves a second) of one column's header edge +400 px, then -400 px, over 2 s; the table at rest. `--column flex` (Namespace, the default), `--column identity` (Name, the pinned column) or a column id; `--net-px N` ends the drag N px from where it began. |
| `cr1` | The same drag while the seeded sparse live updates of W1 run (5 events a second, 2 rows each). |
| `cv` | Visibility: one column hidden and shown 20 times by pressing a control (a real click), 500 ms apart. |
| `co` | Reorder: one column moved 5 positions along the row and back, 20 presses, 500 ms apart (`--distance`, `--move`). |
| `co-drag` | Header reorder: a real-mouse drag of one column's header (`--move`, Status by default) across 5 positions (`--distance`) along the header row and back to where it was pressed, over 2 s at 60 moves a second; the table at rest. Released there nothing moves, so the run measures the drag alone; `--drop` ends it at the far point, so that the release drops the column and the table commits once. Only `s` has a draggable header; the trial records whether the engine held a lifted header, the marker and the row's sorting mark while the button was down. |
| `ch` | Horizontal scroll of the wide set: wheel deltaX at 1,200 px/s for 5 s; the direction turns at each end of the scroll range (it is a few hundred px, so one direction would end in under a second). |

| Config | What it is |
|---|---|
| `s` | The built kit's `DataTable`: visibility and order are a new memoised `columns` array from the caller (what the BEFORE of CV and CO did). Its layout holds the widths and `onLayoutChange`, so its headers end in resize handles (CR) and can be dragged to another place (CO-DRAG). |
| `sl` | `s` with visibility and order kept in that layout (`hidden`, `order`), as the Columns chooser writes them, and the table handed every column: the path a person's choice takes in the product. |
| `sn` | `s` with no layout and no `onLayoutChange`: no handle and no draggable header, as a caller that uses none of the column features gives the table (the BEFORE's `s`, on the built kit). |
| `r` | The old table (`@omniviewdev/base-ui`), with TanStack's own column state and `columnResizing` (the old-UI reference for resize). |
| `p0` | The fork of the kit's table that the prototypes are made in, with no handle: a control for the fork (read it against `s`). |
| `pa` | P-A: widths are React state of the table, set once per animation frame; the rows memo-bail. `+sync` commits inside the frame (`flushSync`). |
| `pb` | P-B: the planner runs outside React during the drag and its result is written to the `<col>`s and the `<table>` (one write a frame); one React commit at the release. |
| `pc` | P-C: TanStack Table v9 `columnSizingFeature` + `columnResizingFeature` (`onChange`), the table subscribed to no state, widths in CSS variables written by a layout effect (the documented pattern; it uses `setProperty`, which the kit lints against). |
| `pd` | P-D: only a guide line moves during the drag; one commit at the release. |
| `pe` | P-E: the naive caller: each step is a new `columns` array. Not for the identity column. |
| `+cv`, `+cvc` | `content-visibility: auto` with an intrinsic size on the rows, or on the cells (an orthogonal toggle, for `pb`). It does nothing on a native `<table>`: a row and a cell are internal table boxes, size containment (which skipping needs) has no effect on them (CSS Containment 2, "Size Containment"), and `facts.skippedByContentVisibility` is 0. |

Per trial (`results/<tag>/trial-*.json`): the rAF interval percentiles and the frames over 16.7, 20 and 33.4 ms, for the whole recording and for the frames of the workload itself (`frames.active`); the frame work (rAF callback to the next macrotask); for every user action (`ops`: pointer move, press, release, click) the time from the page's capture listener to the end of the first frame after it (`fromArrival`) and from the event's own time (`latency`); for a drag, the width of the dragged header cell as the engine drew it (a ResizeObserver) and how long each move waited to see it (`resize.follow`); Chromium's layout, style and script durations and layout and style counts (CDP); long tasks; the JS heap before and after a collection; the columns the page believes are shown and the text of the header cells. The counts run (`--count`) adds React's commits, the rows rendered (identity cell calls) and every cell's render calls.

Artefacts of the measurement, to read the numbers with:

- Playwright's mouse is real input, but it is sent from Node at an absolute 60 Hz schedule and acknowledged by the browser; Chromium dispatches pointer moves at the start of a frame, so an event is handled up to a frame after its own time (`latency` from the event includes that wait, and its phase against the frame clock is fixed within a page and differs between pages: compare `fromArrival`). WebKit dispatches a move when it arrives, so its `fromArrival` includes the wait for the next frame.
- Headless WebKit draws at about 18 ms a frame (its own floor, as in the baseline), so an interval of 18 ms there is a frame on time.
- The op latency closes at the first frame after the action. A commit React schedules later than that frame (P-A without `+sync`) is shown by `resize.follow`, which closes at the frame that drew the width.
- A drag that ends where it began (the default) commits an unchanged width at the release; `--net-px` gives that commit something to lay out.
- Heap, CDP durations and long tasks are Chromium's; WebKit has none of them.
- The derived columns of the wide set (Controller, Created, Selector, QoS class, CPU, Memory, Priority) are computed from the corpus's ten fields: real in cost, invented in content.

## What it does not measure

Native WKWebView (step 1a.11), Windows and Linux engines, memory (G-T5), the compositor's own cadence (WebKit exposes none; Chromium needs a trace), a device pixel ratio other than 1, real fonts (the page uses the system font), hardware rendering (both engines run headless under software rendering).
