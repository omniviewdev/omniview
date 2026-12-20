# Smart Graph F6 — Frames, boundaries, lanes

Goal: the structured graph draws its frames with a kind, a count, a worst status and a close control; names the tiers of a flow with lane headers; draws boundaries as outlines with tags and a toolbar list; marks the lines that cross a `network` or `scope` frame; and says frame, lane and boundaries in the list.

Worktree: `~/Repos/omniviewdev/worktrees/smart-graph/join6` · `wip/smart-graph-join6` · on `origin/main` `fbeed1376` (F0 to F5 and the severity levels).

## Progress

- 2026-12-20 — The F6 view work (`967e69fa2`, written on the base before F5) is applied by hand onto F5. `boundaryRuns.ts`, `frameCrossings.ts`, `frameLabels.ts`, `frameDecoration.ts`, `FrameLayer`, `BoundaryPicker` and their tests came over; `GraphCanvas.tsx`, `describe.ts`, `rows.ts`, `GraphList.tsx` and `GraphControls.tsx` were merged into main's versions (the drawing hook lives in `drawing.ts` now, focus is part of `display`, and the rows carry `waiting`).
- `fixedCorner.ts` and the F6 changes to `layout.ts`, `flow.ts` and `flowFrames.ts` that served it are **not** taken. F5's steady placer already puts the card of a closed frame at the frame's corner and gives the members their places back on opening (`closing` in `steadySlots.ts`, `folded` in `steady.ts`).
- `696f88d8c` (prune obstacle searches per subdivision) is already on main: `routeIndex.ts` has `onCurve(…, 'any')`, `offChord` and `firstBlockedLeg` in `detours.ts`. Nothing taken.
- Lane headers: `laneBands.ts` (new). The strip is 24 high above columns and 96 wide beside rows, whatever the names are, so naming or renaming a lane never moves a card or a frame and the layout needs no label. The names are read from the `lanes` prop at paint time (the layout keeps lanes by tier, so a rename does not reach it). A flow's bounds include the strip, so the first fit shows the headers.
- `boundaryRuns.ts` tests candidate outlines and tags against the placed footprints directly; main's `RouteIndex` is padded for routing and no longer has a box per node.
- `flowFrames.ts`: a frame is never narrower across the ranks than the card of a closed frame (184 wide flowing down, 64 high flowing right, which any frame already is). Two narrow frames side by side flowing down stood 16 apart, so the card of either one closed into a place that did not exist and waited. The old test of a heading cut to five characters in such a frame is replaced by one for the new width.
- Grouping example (Smart Graph, scenario "Grouping"): the four primitives (frames Shop and Billing, a stack of four order stores, lanes Entry, Services and Stores, five boundaries of which three show), crossing markers on both frame kinds, light and dark.

## Acceptance

| Plan | Test |
| --- | --- |
| Structure rows for frames | `rows.test.ts`: `keeps a docked original’s own boundary and infers its lane through the final card, closed: %s`, `never recovers private frame paths or memberships from placement for a %s end`, `keeps membership for originals beyond the drawing limit, protected: %s`; `frameLabels.test.ts`: `charges each original once through a stack, a dock, a controlled close and a protected member`, `keeps original breadcrumbs behind two drawn levels…`; `GraphCanvas.regions.test.tsx`: `lists every original node and both ends of merged links with frame, lane and boundary membership` |
| Boundary runs on a split set | `boundaryRuns.test.ts`: `uses neighbouring footprints, not member order, without changing the layout` (three parts), `splits an otherwise adjacent pair around a box…`, `breaks a wrapped rank at physical row boundaries`; `GraphCanvas.regions.test.tsx`: `turns lane headers with the flow and reflects renamed lanes, frames and split boundaries` |
| A stub never shows a name in a tag | `boundaryRuns.test.ts`: `excludes %s members and never exposes a mixed name on a tag, choice or list row`, `keeps safe original list membership but never draws hidden members or exposes a folded stub`; `frameLabels.test.ts`: `redacts %s members throughout the ancestry without dropping public verdicts`; `GraphCanvas.regions.test.tsx`: `redacts frame and boundary labels for a %s end without losing safe counts` |
| A boundary never changes a position | `GraphCanvas.examples.test.tsx`: `draws the grouping example with and without its boundaries on the same places, flowing %s` (every card, frame and lane rectangle, with the three boundaries and with none); `GraphCanvas.regions.test.tsx`: `shows at most three boundaries and swaps outlines through the menu without moving nodes`; `laneBands.test.ts`: `never moves a card, a frame or the bounds when a lane is renamed, flowing %s` |
| Closing a frame moves only its members, also under steady updates | `frames.steady.test.ts`: `moves only its members: the card takes the corner of the frame and everything else stays` and `keeps the corner and the survivors through live updates between the changes`, each flowing right and down (close one frame, close a second beside it, add a card, remove a card, open them: survivors keep their boxes, the card takes the corner, the members return to their places, nothing waits); `GraphCanvas.regions.test.tsx`: `closes and opens a controlled frame without moving its corner, unrelated nodes or the camera` |
| At most two drawn levels | `frames.steady.test.ts`: `draws two levels of frame however deep the groups nest, and names the rest in the label`; `frameDepth.test.ts` |
| Lane bands and headers | `laneBands.test.ts`; `GraphCanvas.examples.test.tsx`: `keeps both halves of Team Checkout and every closed Shop member reachable at %i px` |
| Crossing markers on `network` and `scope` frames | `frameCrossings.test.ts` |
| A frame can close in place | `flow.structure.test.ts`: `never draws a frame narrower than the card it closes into…` |

## Gates

On the commit of this branch (load 6 to 18): kit `verify` (331 files, 7,807 tests, build and API report), `eslint packages/kit/src/components/GraphCanvas bench/render` (0 problems), `vitest run ui-next/graph ui-next/plugins/host/relationships` (44 files, 1,184 tests).

## Browser

Chromium, kit-docs dev server, Smart Graph, scenario Grouping, 1280 by 800: light and dark, flowing right and down, Shop closed, the boundary list open, the list view. `~/Repos/omniviewdev/worktrees/smart-graph/artifacts/f6-join/`.

## Not done, not verified

- WebKit, the native app and the kit probes (`kit-probe.mjs`) were not run.
- A frame that stays drawn because one of its members is failing or selected keeps its open box, as in F5. The card of what it closed is then placed like an arrival, beside the frame, not inside it as the earlier F6 drawing did.
- A frame of small cards flowing right can be narrower than the card of a closed frame along the ranks. Its card may then find the next rank less than 16 clear of the corner and wait, as any card without room does (Tidy places it). Not measured.
- Opening a frame gives its members their places back; the frame is drawn from the card's box grown to hold them, so a frame that had spare room when it was closed can open slightly smaller.
- The frame kinds `placement` and `ownership` are drawn (CSS) but only the live and forms examples use them; the Grouping example shows `scope`, `network` and the default.
