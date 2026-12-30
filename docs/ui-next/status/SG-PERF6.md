# Smart Graph perf6 — The page's thread while a flow is drawn

Goal: the longest task on the page's thread while a Smart Graph flow is drawn within 8 ms at 250 drawn (rows 702 and 703), 12 ms for the update at 1,000 (704) and 16 ms at 4,096 inputs (705), by committing the cards across frames ([decision](../../graph/DECISIONS.md#a-large-flow-mounts-its-cards-over-several-frames-decided-perf6)). Worktree `~/Repos/omniviewdev/worktrees/smart-graph/perf6`, `wip/smart-graph-perf6` from `e565ce0df`.

## Progress

- 2026-12-21 — Where the time went (Chromium traces and CPU profiles of a Vite page built from the kit's `dist`): the canvas's own mount (first render, the empty flow, the measurement of its box, the worker's start, the copy of the input), then the render that draws the answer: `buildScene` about 40 % of it, the hit grid 2 to 6 ms, then React's commit of 250 cards and 500 lines. Reading the layout answer is 1.7 ms at 250 cards and 3.0 ms at 4,096 inputs. On an empty page the first style pass builds the whole stylesheet (15 ms for 38 elements); the page now renders the theme once before the graph, as an app has.
- 2026-12-21 — Six commits, each measured alternating with the one before ([budgets](../../graph/budgets.md#the-pages-thread-with-cards-mounted-in-slices-perf6)): cards in slices nearest the middle first; the hit grid when the pointer first asks; the scene in the answer's task; slices sized with their style and layout; lines with their cards; one slice a frame. Medians of 7 against the base at loads 25 to 35: the longest task after the answer at 250 cards 16.0 → 9.0 ms in Chromium and 36 → 14 in WebKit, at 4,096 inputs 23.7 → 13.0 and 56 → 19; the update of 20 at 250, 10.1 → 5.8 and 11 → 10. With the mount counted: 16.0 → 14.8 and 38 → 20 at 250, 23.7 → 21.4 and 56 → 39 at 4,096. The last card comes later (58 → 128 ms in Chromium, 73 → 239 in WebKit at 250).
- 2026-12-21 — Not done: an answer in typed arrays (the canvas reads objects, so it would need a decode that makes the same objects; the clone is 1.7 to 3.0 ms).
- 2026-12-21 — Gates: Kit `verify`, oxlint and ESLint on the touched files, the host's graph tests (`ui-next/graph`), the kit-docs build and the host UI build.

## What would close the rows

- A run at a one-minute load under 4: the loads of this session were 23 to 120, so no row is shown met. At loads 25 to 35, without the mount, 702 is 9.0 ms in Chromium and 14 in WebKit, 703 is 5.8 and 10, and 705 is 13.0 and 19.
- The canvas's own mount, now the longest task in both engines (Chromium 11 to 15 ms at 250 cards, WebKit 17 to 36, loads 30 to 40): its first render, the empty flow it draws while it waits, the worker's start and, at 4,096 inputs, the 3.2 ms copy of the input to the worker.
- WebKit, about twice Chromium on every task here.
- Row 704 in a browser: not measured.
