# Log bench

Measures the kit's `LogView` in WebKit and Chromium against the budgets of `docs/ui-next/status/P1b-2.md` ("Decision rule and budgets", written before any measurement), with a plain-DOM control. The numbers are in `docs/ui-next/baseline/2026-11-19-log.md`. It lives outside `packages/kit` and `ui-next`: the kit knows no source of lines, and the bench feeds it a seeded synthetic one (`packages/kit/src/components/LogView/syntheticFeed.ts`).

| Path | What |
|---|---|
| `page/` | The page a trial loads. `main.tsx` mounts one variant chosen by `?variant=`; `harness.ts` is `window.__bench`: the frame recorder, the source driver, the search driver and the probes; `variants/Kit.tsx` is the kit's `LogView` as `ui-next` mounts it (the built package, its stylesheet, a `ThemeProvider`) and `variants/mountKit.tsx` renders it (the one module of the page that imports React, with the optional Profiler), `variants/Control.ts` a scroller of plain `div` rows over the kit's own window maths (`windowOf`), no React. |
| `vite.config.ts` | Builds the page (the React Compiler as the product's sources get it; `OV_BENCH_REACT=profiling` swaps in `react-dom/profiling` for the commit cross-check; `OV_BENCH_OVERSCAN` patches the one overscan literal into the page's copy of the built kit, so the part measured is still the artefact `ui-next` ships and no knob exists in the product; `OV_BENCH_TAP=1` adds one call at the head of the model's `attach()` in the same way, for the order cells). |
| `lib.mjs` | Build, serve (cross-origin isolated, so both engines give sub-millisecond timestamps), open a fresh page with the commit counter (React's own DevTools hook) installed, paced wheel input (`bench/app/wheel-driver.mjs`), CDP metrics and the heap. |
| `run.mjs` | The timing matrix: interleaved paired trials of the configs of one engine and one workload (`follow`, `scroll`, and the order cells `backlog` and `toggle`). |
| `order.mjs` | The figures of the order cells (inversions, late lines, a source's own order, the delay from a line's read to its release), made in Node from what the page recorded; `order.test.mjs` pins them. |
| `search.mjs` | Time to search 100,000 lines for a literal, a regex, no match and a typed literal, and the frames the search holds. |
| `memory.mjs` | The heap at the cap and after another 1,000,000 lines (Chromium: the only engine that lets a page's heap be read from outside). |
| `counts.mjs` | The exact counts in a real engine: rows mounted, elements a row, listeners, writes at the document root, the hook's commits against a Profiler's. |
| `analyze.mjs` | Applies the budgets to the trials exactly as they were committed (the statistic that judges each is written in its header), prints every figure with its spread, writes the compact summary. |
| `matrix.sh` | The commands of the baseline file. |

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

## Workloads

| | |
|---|---|
| follow | The 100,000-line buffer is filled (the cap), then the seeded source runs at 1,000, 10,000 or 50,000 lines a second while the list follows the end: 3 s warm-up, 10 s measured. Read: rAF intervals (one `requestAnimationFrame` loop for the whole life of the page, every variant pays for it alike), frame work (the callback to the next message-channel task: callbacks, style, layout and the main-thread part of paint), React commits (a count per frame), rows mounted, the backlog the source holds for the reader, whether the last row is the newest line. |
| scroll | The full buffer, no source, 30 pages down by paced wheel input (60 events a second, 1,200 px/s, sent from Node), then 30 one-page jumps 250 ms apart (the old viewer's own workload, `bench/render/log-viewer.bench.tsx`). `kit/30` is the kit with an overscan of 30 rows (the old viewer's) against 10. |
| backlog | The order cells (above): a hidden view of 100 sources comes back to 100,000 held lines. Read: the catch-up time and frames, rAF intervals and frame work over it, long tasks, the stage's hold and release delay, the order figures. |
| toggle | The order cells (above): hide 1, hide 99, show all in a view of 100,000 lines from 100 sources. Read: the model's rebuild time of each step, the longest frame, whether the first visible line is kept. |
| search | A trial per round: the page's own count of what each query must find (the view's rule, over the same seeded lines), then the time from the input event to the commit that puts that count in the find lane. |
| memory | Heap with nothing held, with 100,000 lines held, and after 1,000,000 more went through at 50,000 lines a second; two forced collections before each reading. |

A frame is a `requestAnimationFrame` callback; intervals are the deltas of its timestamps; percentiles are nearest-rank (a frame that happened, never interpolated). Every trial is a fresh browser context and page.

## What it does not measure

Native WKWebView, Windows and Linux engines, a device pixel ratio other than 1, real fonts (the page uses the theme's), hardware rendering (both engines run headless under software rendering), a wrapped list (not built), the panel's host around the view (P1b-3). WebKit's page heap cannot be read from outside, so memory is Chromium's.
