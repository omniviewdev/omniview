# Smart Graph F5 — Steady placement, Tidy and Re-arrange

Goal: a live Flow keeps surviving nodes and the camera where they are; a node without room waits and is counted; Tidy and Re-arrange are the deliberate ways to make room.

Worktree: `~/Repos/omniviewdev/worktrees/smart-graph/join5` · `wip/smart-graph-join5` · on `origin/main` `ddadd2c3e` (#1318: F0 to F4 and their review fixes).

## Progress

- 2026-12-20 — The F5 work (`7887eed9c`, on the base before the review fixes) is rebased onto `ddadd2c3e` as one commit, `feat(kit): steady placement, Tidy and Re-arrange (F5)`. Three files conflicted. `GraphCanvas.tsx`: `useDrawing` moved to `drawing.ts`, so the `docked` option the review fix added to the flow options went there; the list reveal (`asked`, `revealed`, chooser paging, the focus guard for a host that answers late) and the waiting request now share one request, `keyof GraphReductions | { waiting }`; the glide keeps `arrived` and `flushSync` and queues its pose for the camera preview. `flowFrames.ts`: the dock padding of a member and the spare place after a leaf family both stand, and the heading budget under six characters is kept. `layout.ts`: ring bends and Tidy are both exported. The two review tests that pressed `Fit and tidy` on a flow press `Fit` now.
- 2026-12-20 — `perf(kit): cut the cold cost of a live flow update` (`b09391317`) and `test(kit): live announcements, focus and the waiting count (F5)` (`6cebc6036`) on top, after a rebase onto `11c1d39d9`.
- 2026-12-20 — Review of #1396, three P3s, red tests first (`6b40ddaa3`), then `73859e79d`. Live placement and Tidy reserve a docked card as a full layout does (`dockPad`, `padded` and `reservedBox` in `flowFrames.ts`): a card placed after a docked neighbour stood 2 units too close, a frame grew to end on the dock row, and the first update in a flow down took bands 4 units short on each side and moved the rails. Tidy carries `folded`, so a frame opened after it gets its members' places back. Re-arrange packs for the pane as it is now, and the drawing keeps that aspect for the updates after it. Where nothing is docked nothing moves: 582 layouts of the benchmark and of fuzzed delta sequences, Tidy included, hash the same before and after.
- Gates on `6cebc6036`: kit `verify` (321 files, 7,683 tests, build and API report), `eslint packages/kit/src/components/GraphCanvas bench/render` (0 problems), `vitest run ui-next/graph ui-next/plugins/host/relationships` (44 files, 1,184 tests), `@omniviewdev/kit-docs build` (116 script tests, 238 thumbnails, Storybook).
- Gates after the review fixes, on `73859e79d` (load 7 to 25): kit `verify` (325 files, 7,735 tests, build and API report), the same eslint run (0 problems), the same host graph run (44 files, 1,184 tests). The kit-docs build was not run again: no docs content changed.

## Acceptance

| Plan | Test |
| --- | --- |
| L738 one live-region announcement per batch | `GraphCanvas.live.test.tsx`: `GraphCanvas: live announcements` — one line for a batch that changes, adds, removes and leaves one waiting; nothing for a batch of card changes; one more when the waiting arrival is placed. A mutation that splits the line into two text nodes fails the first. |
| F4 L737 focus survives a live update, a fold, Tidy and removal of the focused node | `GraphCanvas.live.test.tsx`: `GraphCanvas: live focus` (all four in one sequence, ring and `document.activeElement` after each), with the earlier `keeps the camera, surviving boxes and keyboard focus through a delta…`, `follows a focused member into its folded frame…` and `offers Tidy above the score threshold…`. |
| F4 L713 above 4,096 nodes or 16,384 lines the canvas shows the list and says why | Already there, in both layouts: `GraphCanvas.review.test.tsx`: `accepts 4,096 originals and rejects one more before %s layout` (`4,097 resources exceed the drawing limit of 4,096`) and `accepts 16,384 connections and pages a high-degree original above the %s limit` (`16,385 connections exceed the drawing limit of 16,384`). |
| The merge of F5 with the list reveal | `GraphCanvas.live.test.tsx`: `GraphCanvas: waiting count` — the count opens the list on the original it counted, on its page when the list is long, and keeps it when the host answers after another has started to wait. |
| Rails of a gap that did not move | `route.partial.test.ts`: `keeps the routes of a gap whose rails stay where they were when another connection joins it`. |
| Dock room in live placement and Tidy (review of #1396) | `steady.test.ts`, `docked cards in a live flow`: a new docked card beside a docked one, the frame that grows for it, the bands of a flow down, and the cards Tidy admits. |
| Tidy keeps what a closed frame folded | `steady.test.ts`: `keeps the places of a closed frame’s members through Tidy, so that opening it puts them back, flowing right` and `…down`. |
| Re-arrange packs for the pane as it is now | `drawing.test.tsx`: `packs for the pane as it is now, as a new drawing would, and keeps that aspect for the updates after it`. |

## Performance (L703, L704)

The 20-change update at 250 and 1,000 drawn nodes (`steady.bench.ts`). Warm p95 was under budget at F5 (1.9 and 7.5 ms); the first update was not (5.5 and 14.1 ms). The method, every figure with its load average, and what is left are in `docs/graph/budgets.md`, "First update, before and after the cold-loop commit". In short:

- A profile of the first update (a script that starts a fresh Worker for each sample and profiles only that call, and timers on each phase) put the time in `flowBounds`, the route index build, `ports`, `rails`, the routing edge loop and the placer's survivor loops. The first update runs cold, so each `for…of`, `Math.min` and `Math.max` in those loops is paid in the interpreter. `flowBounds` went from 1.27 to 0.33 ms at 1,000 nodes with no other change.
- `b09391317` changes those loops, groups fans by card, and keeps the drawn route of a connection in a recoloured gap when its tracks come out the same. In a quiet window the loops alone took 1,000 nodes from 13.5 to 12.4 ms (mean) and left 250 nodes at 5.2; with the rail refinement, interleaved with the base, 1,000 nodes ran 13.9 to 11.6 and 250 nodes 5.4 to 5.0.
- **Neither budget is shown met.** The load average stayed above 35 from 10:01 and there is no quiet figure for the final commit. 250 nodes is not reachable by loops: a 60-node graph with the same changes takes 2.5 ms.

## Not done, not verified

- Re-run `pnpm bench packages/kit/src/components/GraphCanvas/steady.bench.ts --run` on a quiet machine and write its p95 over the table in `budgets.md`.
- The browser benchmark (`pnpm bench:render bench/render/graph-canvas.bench.tsx`), the kit probes and native WKWebView were not run.
- Ports that keep their place and rails that keep their track between updates (the router change the 250-node budget needs). The cheap form, pinning rails, differs from a full route and was dropped (`budgets.md`).
- A hole that a departed docked card leaves keeps the size of its body: the update cannot tell that the card docked leaves, because they went with it. Tidy closes that hole 8 units short of what it held, so the cards after it end up that much farther along than in a full layout, never closer.
- Side findings, not changed: `pnpm --filter @omniviewdev/kit-docs build` fails while the kit has uncommitted changes (its source links pin the last commit that changed the kit), so commit first.

## Dev tools

`/tmp/steady-prof` (not in the repository): a harness that runs the benchmark's first update in fresh Workers with and without the inspector profiler and with phase timers, and a digest script that hashes 582 layouts of the benchmark and of fuzzed delta sequences, to show that a loop change draws the same.
