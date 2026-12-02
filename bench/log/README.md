# Log bench

Measures the kit's `LogView` in WebKit and Chromium against the budgets of `docs/ui-next/status/P1b-2.md` ("Decision rule and budgets", written before any measurement), with a plain-DOM control. The numbers are in `docs/ui-next/baseline/2026-11-19-log.md`. It lives outside `packages/kit` and `ui-next`: the kit knows no source of lines, and the bench feeds it a seeded synthetic one (`packages/kit/src/components/LogView/syntheticFeed.ts`).

| Path | What |
|---|---|
| `page/` | The page a trial loads. `main.tsx` mounts one variant chosen by `?variant=`; `harness.ts` is `window.__bench`: the frame recorder, the source driver, the search driver and the probes; `variants/Kit.tsx` is the kit's `LogView` as `ui-next` mounts it (the built package, its stylesheet, a `ThemeProvider`) and `variants/mountKit.tsx` renders it (the one module of the page that imports React, with the optional Profiler), `variants/Control.ts` a scroller of plain `div` rows over the kit's own window maths (`windowOf`), no React. |
| `page/mixedText.ts` | The text of the wrap cells: lines of 80 to 2,000 characters (the feed's own line, padded with key=value words to a length drawn from its number) and the line of a mebibyte; `lengthenLines` makes a feed's `makeLine` use it. `mixedText.test.mjs` pins it. |
| `vite.config.ts` | Builds the page (the React Compiler as the product's sources get it; `OV_BENCH_REACT=profiling` swaps in `react-dom/profiling` for the commit cross-check; `OV_BENCH_OVERSCAN` patches the one overscan literal into the page's copy of the built kit, so the part measured is still the artefact `ui-next` ships and no knob exists in the product; `OV_BENCH_TAP=1` adds one call at the head of the model's `attach()` in the same way, for the order cells). |
| `patches.ts` | What the build changes in the page's copy of the built kit, each place asserted to exist exactly once (a stale patch is a failed build that names its site): the overscan literal of the list of one row height and of the wrapped list, and the head of `attach()`. `patches.test.mjs` pins it, and checks the built kit when there is one. |
| `lib.mjs` | Build, serve (cross-origin isolated, so both engines give sub-millisecond timestamps), open a fresh page with the commit counter (React's own DevTools hook) installed, paced wheel input (`bench/app/wheel-driver.mjs`), CDP metrics and the heap. |
| `run.mjs` | The timing matrix: interleaved paired trials of the configs of one engine and one workload (`follow`, `scroll`, the order cells `backlog` and `toggle`, and the wrap cells `sweep` and `giant`). |
| `order.mjs` | The figures of the order cells (inversions, late lines, a source's own order, the delay from a line's read to its release), made in Node from what the page recorded; `order.test.mjs` pins them. |
| `wrapFigures.mjs` | The figures of the wrap cells (the sweep's rebuild time, frames over budget, first line kept and end pinned; the bounded text of the line of a mebibyte; the bytes a line of the layout adds), made in Node; `wrapFigures.test.mjs` pins them. |
| `search.mjs` | Time to search 100,000 lines for a literal, a regex, no match and a typed literal, and the frames the search holds. |
| `memory.mjs` | The heap at the cap and after another 1,000,000 lines (Chromium: the only engine that lets a page's heap be read from outside). |
| `counts.mjs` | The exact counts in a real engine: rows mounted, elements a row, listeners, writes at the document root, the hook's commits against a Profiler's. |
| `analyze.mjs` | Applies the budgets to the trials exactly as they were committed (the statistic that judges each is written in its header), prints every figure with its spread, writes the compact summary. |
| `matrix.sh` | The commands of the baseline file. |
| `wrap.sh` | The commands of the wrap cells (LOGS-MS S8), both engines. |

## Run

```sh
pnpm --filter @omniviewdev/kit run build          # the page imports the BUILT kit
sh bench/log/matrix.sh m1                         # both engines, 10 rounds each, about 90 minutes
node bench/log/analyze.mjs m1 --json docs/ui-next/baseline/raw/2026-11-19-log.json
```

One piece at a time: `node bench/log/run.mjs --engine webkit --workload follow --configs kit:10000,control:10000 --rounds 10 --tag x-webkit-follow`, `node bench/log/search.mjs --engine chromium`, `node bench/log/memory.mjs`, `node bench/log/counts.mjs --engine webkit`. Playwright's browsers must be installed (`pnpm exec playwright install webkit chromium`). Do not run anything else on the machine while the matrix runs: the runner reads the 1-minute load average before and after every trial, runs a trial once more when it was above 12 (`--max-load`) at either end, and records how often. `results/` and the `.dist*` builds are git-ignored.

`--sources 2` (L2) makes the seeded source follow two sources and list them, with the names a real stream has (`orders-7d8c6f49b-f8q4m/app` and `/sidecar`: 13 characters or more, which the kit draws in two halves, its dearest name): the kit's view then draws its Source column (a row of 13 elements against 7) and the control a plain 168 px source cell (5 against 4). `node bench/log/run.mjs --engine webkit --workload follow --configs kit:10000,control:10000 --rounds 10 --sources 2 --tag l2-webkit-follow`, then `node bench/log/analyze.mjs l2` (the tag prefix, as `m1` is for the matrix).

`--toolbar` mounts the host's `LogSession` (`ui-next/shell/panel/logs`: the Logs tool's 40 px toolbar, the kit's view and the hidden live region) in the kit variant, in the flex row the tool gives it (`LogsBody.module.css` `.log`, at the stage's full height), instead of the bare `LogView`; the view is then 40 px narrower. The control variant is unchanged, and the probe selectors still find the list, the strip and the find field. Tag such a run apart (`--tag`): the analyzer judges it as any other run.

### The order cells (LOGS-MS S3)

A log of several sources puts what it reads in the order of the lines' clocks inside a hold (`packages/kit/src/log/orderStage.ts`), and the cells below measure that on 20 and 100 sources. They read what the ordering stage holds and releases and when the view rebuilds its index, which the product keeps to itself, so their page is the **tap build**: `OV_BENCH_TAP=1` puts one call, `globalThis.__benchModel?.(this)`, at the head of `attach()` in the page's own copy of the built kit (asserted to exist exactly once, built beside the others as `<dist>-tap`), and `page/harness.ts` wraps the stage's `ingest`, the sink's `line` and the model's `applyFilter` in it. Nothing in the product changes. The wrapped calls and the arrays they write to are part of what the frames of such a run measure, so read the budgets of a run without `--tap`, and what the stage did from the tapped one. A page that does not tell of the model is an error, not a clean run.

```sh
node bench/log/run.mjs --engine chromium --workload follow --configs kit:10000 --sources 20 --disorder jitter,skew --rounds 10 --tag s3-chromium-follow-20     # --sources 100 as well
node bench/log/run.mjs --engine chromium --workload backlog --configs kit --sources 100 --disorder jitter,skew --rounds 10 --tag s3-chromium-backlog
node bench/log/run.mjs --engine chromium --workload toggle --configs kit --sources 100 --rounds 10 --tag s3-chromium-toggle
```

`--disorder jitter,skew` makes the synthetic feed write the way sources do: each line reaches it up to `--jitter-ms` (100) late, a source's own lines in order, and each source's clock is off by up to `--skew-ms` (100); the feed then writes on the real clock, so that 100 ms of jitter is 100 ms of the clock the hold is measured in, and a fill is written to end a second before the stream that follows it. A follow trial with it reports, besides the budgets, in `ordering` of its file: the most lines the stage held (`heldMax`, bounded at 8,000), the delay from the frame that read a line to its release (`releaseMs`, p95), the pairs of lines shown in an order their times do not have in 10,000 lines (`inversionsPer10k`) and the lines shown after a line with a later time (`lateLinesPer10k`), and the lines of one source shown in another order than it wrote them (`sourceOrderViolations`, which must be 0). Jitter alone is absorbed by the hold while it is under 150 ms; skew is not: the view orders by the times it is given and cannot know a source's clock is wrong, so a source whose clock is behind sends lines that are late by it.

`backlog` hides the view (React's `Activity`, as a tab that is not in front: the model lets go of the feed), has the feed hold `--lines` (100,000) lines, shows the view again and records the catch-up: the time and frames from the frame it comes back to the one that has read the lot, the frames' intervals and work, long tasks, and the same `ordering` figures. `toggle` fills the view with `--lines` lines, scrolls it into the middle, and the host hides one source other than the first line's, then every source but that line's, then none, `--toggles` times: each step is timed by the model's own rebuild of its index (`applyFilter`) and is only good if the first line the list shows afterwards is the line the reader had (`firstLineKept`).

### The wrap cells (LOGS-MS S8)

`--wrap` mounts the kit's `LogView` with `wrap` (D11: a line takes the rows its characters make at the columns of the message cell, computed, and at most 50 rows until it is expanded). The feed's lines are a few dozen characters, which one row holds, so the cells that measure wrap take `--text mixed`: the lines are 80 to 2,000 characters (log-uniform, printable ASCII, the feed's own text first, so a search finds what it found). The cells that read the height index (`follow`, `sweep` and `giant` with `--wrap`) use the **tap build**, which tells the harness of the model, and `page/harness.ts` times the calls of the layout's height index (`push`, `shift`, `set`, `offsetOf`, `rowAt`, `rebuild`; the O(1) reads are left out) and each build of the rows in one pass (`layout.rebuild`). Those timers and the call at the head of `attach()` are in the frames they measure, so the control of a wrap cell is the same page with wrap off (`--tap-build`), and the budgets of a plain run are the plain run's.

```sh
node bench/log/run.mjs --engine chromium --workload follow --configs kit:10000 --wrap --text mixed --rounds 10 --tag s8-chromium-follow-wrap-1                    # 1 source; B1 to B3 and the index's time in each frame
node bench/log/run.mjs --engine chromium --workload follow --configs kit:10000 --wrap --text mixed --sources 20 --rounds 10 --tag s8-chromium-follow-wrap-20
node bench/log/run.mjs --engine chromium --workload follow --configs kit:10000 --tap-build --text mixed --rounds 10 --tag s8-chromium-follow-control-1               # the control: the same, wrap off
node bench/log/run.mjs --engine chromium --workload sweep --configs kit --wrap --text mixed --rounds 10 --tag s8-chromium-sweep                                     # 100,000 lines, 10 widths, twice
node bench/log/run.mjs --engine chromium --workload giant --configs kit --wrap --rounds 10 --tag s8-chromium-giant                                                  # one line of 1 MiB among 99,999
node bench/log/search.mjs --engine chromium --wrap --rounds 10 --tag s8-chromium-search-wrap                                                                         # B5 with wrap on (--text mixed for long lines)
node bench/log/memory.mjs --wrap --rounds 10 --tag s8-chromium-memory-wrap                                                                                           # B4 with wrap on, and the bytes of the layout
```

`sh bench/log/wrap.sh s8` runs them all in both engines (memory in Chromium only). One source is the default of `--sources` (0: one, not listed).

`follow` with `--wrap` reports, besides the frames, `index` in its file: the time the height index spent in each frame (p50, p95, max, in ms; measured between the start of a frame and the start of the next, as commits are), its share of the 10 s window and its calls a frame; `layout` is the model's layout after the run (columns, builds, total height, bytes). `sweep` makes the stage 10 widths in turn (`SWEEP_WIDTHS`: 1,200 px down to 420 and back to the 1,390 it starts at; each is another number of columns, or the cell fails) in a log of `--lines` (100,000) lines, first with the reader scrolled into the middle of it (`firstLineKept`: the line first in view after each width is the one the reader had) and then with the list following (`pinnedEnd`: it still says it follows and is at the end). It reports the time the layout spent building its rows again for each width (every build of the step: when the content would be taller than an engine scrolls, a line that is cut shows fewer rows and the rows are built again, so a step may take several builds), p95 and max, and the frames from each change to three frames after it: those over 20 ms and 33 ms, the longest and its work. `giant` puts one line of `--bytes` (1,048,576) characters as the middle line of `--lines` (at most 100,000, so that the buffer loses none), reports the frames of its arrival, the mount of its row when the reader scrolls to it, the characters of text the DOM holds of the row (`boundedText`: at most 50 rows of the columns, and the row's own cells and control; the cell fails if the control does not say "Show more" and `bounded` is the verdict) and the cost of expanding and cutting it, twice: the time from the click until React has rendered and committed it (`renderedMs`; it includes the layout the list's layout effects force), the layout still to make when the page asks for it (`layoutMs`, about 0 for that reason), and the frames after it.

`memory.mjs --wrap` uses the tap build too, because the layout's height index (two `Float64Array`s) and per-line measures (a `Uint8Array` and a `Uint32Array`, one slot of each per slot of the buffer's ring) are typed arrays, whose storage the JS heap that CDP reads does not count: the harness adds their `byteLength`s over the 100,000 lines to B4's bytes a line (`layoutBytesPerLine`). Typed arrays are allocated at their capacity when the view mounts, so they are flat by construction, and "flat after another 1,000,000 lines" is read from the JS heap as before.

## Workloads

| | |
|---|---|
| follow | The 100,000-line buffer is filled (the cap), then the seeded source runs at 1,000, 10,000 or 50,000 lines a second while the list follows the end: 3 s warm-up, 10 s measured. Read: rAF intervals (one `requestAnimationFrame` loop for the whole life of the page, every variant pays for it alike), frame work (the callback to the next message-channel task: callbacks, style, layout and the main-thread part of paint), React commits (a count per frame), rows mounted, the backlog the source holds for the reader, whether the last row is the newest line. |
| scroll | The full buffer, no source, 30 pages down by paced wheel input (60 events a second, 1,200 px/s, sent from Node), then 30 one-page jumps 250 ms apart (the old viewer's own workload, `bench/render/log-viewer.bench.tsx`). `kit/30` is the kit with an overscan of 30 rows (the old viewer's) against 10. |
| backlog | The order cells (above): a hidden view of 100 sources comes back to 100,000 held lines. Read: the catch-up time and frames, rAF intervals and frame work over it, long tasks, the stage's hold and release delay, the order figures. |
| toggle | The order cells (above): hide 1, hide 99, show all in a view of 100,000 lines from 100 sources. Read: the model's rebuild time of each step, the longest frame, whether the first visible line is kept. |
| search | A trial per round: the page's own count of what each query must find (the view's rule, over the same seeded lines), then the time from the input event to the commit that puts that count in the find lane. |
| memory | Heap with nothing held, with 100,000 lines held, and after 1,000,000 more went through at 50,000 lines a second; two forced collections before each reading. |
| sweep | The wrap cells (above): a wrapped list of 100,000 lines of mixed length made 10 widths in turn, scrolled back and following. Read: the layout's build time for each width (p95, max), the frames over 20 and 33 ms, whether the first visible line is kept and the end pinned. |
| giant | The wrap cells (above): one line of 1 MiB among normal lines. Read: the frames of its arrival, the mount of its row, the DOM text of the row against the 50-row cap, the expand and cut cost. |

A frame is a `requestAnimationFrame` callback; intervals are the deltas of its timestamps; percentiles are nearest-rank (a frame that happened, never interpolated). Every trial is a fresh browser context and page.

## What it does not measure

Native WKWebView, Windows and Linux engines, a device pixel ratio other than 1, real fonts (the page uses the theme's), hardware rendering (both engines run headless under software rendering), the DOM-measured path of a wrapped list (a line with a tab or a wide character: the wrap cells' text is printable ASCII, so every row is computed), the panel's host around the view (P1b-3). WebKit's page heap cannot be read from outside, so memory is Chromium's.
