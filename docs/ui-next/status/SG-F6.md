# Smart Graph F6 — Frames, boundaries, lanes

Goal: the structured graph draws its frames with a kind, a count, a worst status and a close control; names the tiers of a flow with lane headers; draws boundaries as outlines with tags and a toolbar list; marks the lines that cross a `network` or `scope` frame; and says frame, lane and boundaries in the list.

Worktree: `~/Repos/omniviewdev/worktrees/smart-graph/join6` · `wip/smart-graph-join6` · on `origin/main` `c21b5430a` (F0 to F5, the severity levels and the cut of the cold cost of large graphs).

## Progress

- 2026-12-20 — The F6 view work (`967e69fa2`, written on the base before F5) is applied by hand onto F5. `boundaryRuns.ts`, `frameCrossings.ts`, `frameLabels.ts`, `frameDecoration.ts`, `FrameLayer`, `BoundaryPicker` and their tests came over; `GraphCanvas.tsx`, `describe.ts`, `rows.ts`, `GraphList.tsx` and `GraphControls.tsx` were merged into main's versions (the drawing hook lives in `drawing.ts` now, focus is part of `display`, and the rows carry `waiting`).
- `fixedCorner.ts` and the F6 changes to `layout.ts`, `flow.ts` and `flowFrames.ts` that served it are **not** taken. F5's steady placer already puts the card of a closed frame at the frame's corner and gives the members their places back on opening (`closing` in `steadySlots.ts`, `folded` in `steady.ts`).
- `696f88d8c` (prune obstacle searches per subdivision) is already on main: `routeIndex.ts` has `onCurve(…, 'any')`, `offChord` and `firstBlockedLeg` in `detours.ts`. Nothing taken.
- Lane headers: `laneBands.ts` (new). The strip is 24 high above columns and 96 wide beside rows, whatever the names are, so naming or renaming a lane never moves a card or a frame and the layout needs no label. The names are read from the `lanes` prop at paint time (the layout keeps lanes by tier, so a rename does not reach it). A flow's bounds include the strip, so the first fit shows the headers.
- `boundaryRuns.ts` tests candidate outlines and tags against the placed footprints directly; main's `RouteIndex` is padded for routing and no longer has a box per node.
- `flowFrames.ts`: a frame is never narrower across the ranks than the card of a closed frame (184 wide flowing down, 64 high flowing right, which any frame already is). Two narrow frames side by side flowing down stood 16 apart, so the card of either one closed into a place that did not exist and waited. The test of a heading cut to five characters stays, for the frames that are still that narrow: a frame as narrow as one short pill flowing right, and a frame that an update made (as wide as its first member, not as the card it closes into), flowing right and down.
- Grouping example (Smart Graph, scenario "Grouping"): the four primitives (frames Shop and Billing, a stack of four order stores, lanes Entry, Services and Stores, five boundaries of which three show), crossing markers on both frame kinds, light and dark.

### Review of the first commit (the fix commit on top)

- `boundaryRuns.ts` asked every card about every member and every tag, so a live update cost the square of the cards (1,000 cards 6.6 to 8.9 ms, 2,000 cards 28 ms in the review; up to 300 ms with three boundaries and 3,000 parts). One grid of the footprints and one of the placed tags are made per call. A join looks only at the four strips its box adds to the outline before it (what the old test left unchecked there was clear by construction), a tag at its own box. The outlines are the old ones and the grid answers as a scan of every card does (checked on five of the example graphs, all but the 4,096 release, 40 random member sets each, both directions, with and without the lane bands and a visible set: identical runs, tags included). Medians of 15 runs after 3 warm-ups, old and new interleaved, load 7 to 20 (milliseconds, `boundaryRuns` alone, copies of the 250-card cluster):

  | flowing right | 500 cards | 1,000 | 2,000 |
  | --- | --- | --- | --- |
  | one boundary of all, before → after | 4.2 → 0.56 | 17.5 → 1.0 | 68.9 → 2.1 |
  | three boundaries, before → after | 14.2 → 1.0 | 62.2 → 2.3 | 249.8 → 4.7 |
  | one boundary of every other card, before → after | 2.3 → 0.28 | 10.1 → 0.62 | 39.3 → 1.25 |

  Flowing down is alike: three boundaries 19.9 → 1.1, 75.4 → 2.4 and 301 → 5.5. The frame labels and the lane bands cost under 0.2 ms at 2,000 cards; the crossings were not timed with network or scope frames. The script is not kept: no timing test in the suite.
- A tag is a rectangle (`BoundaryRun.tag`, with its padding) and the text is centred in it. A tag never sits on a lane header: the bands' heading rectangles (`LaneBand.heading`, which is also what is drawn) are obstacles of the tag, which takes another corner or shares one with a tag, as it does for a card.
- Names of frames, tags and lane headers are drawn as long as they are; `textLength` is gone from all of them, and from the count. The estimates only place what follows a text. The semibold face has its own width (`BOLD_CHAR_WIDTH` 7): measured in Chromium (Inter 600 at 12 px) it takes 5.0 to 8.1 px a character, 6.3 on lowercase names and 7.4 to 8.1 on capitals and digits, so the estimate is short for a name in capitals (up to 15 %), which then overruns the 8 px gap before its count by about 3 px at ten capitals. The tag text is centred in its rectangle, so that its error spreads over both sides.
- The tints of frames (overview) and boundaries are drawn in `FrameFills`, between the lane bands and the routes; outlines, names, tags and crossing marks stay over the routes.
- A frame's own button is part of the drawing and shrinks with it (12 px at compact, 5 px at overview in the Grouping example): below the full zoom the footer lists the frames of the focus path, as it does for a frame that has no button.
- The list reuses the drawn boundary names only when every shaped node has a card (no fold, no overflow, no dock, nothing waiting); a card that waits for room names its boundaries like any original.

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
| A heading is never longer than its frame's room | `flow.structure.test.ts`: `never draws a frame heading past a budget under six characters, in a frame as narrow as one short pill flowing right`, `never draws the heading of a frame that a live update made past that budget either, flowing %s` |
| A join never covers a card beside a narrower member | `boundaryRuns.test.ts`: `does not join across a card that stands in a corner, flowing %s, %s` (the four corners, both directions) |
| A tag never sits on a lane header | `boundaryRuns.test.ts`: `boundary tags and the lane headers`; `laneBands.test.ts` (the heading rectangle); `GraphCanvas.regions.test.tsx`: `keeps the tag of a boundary on the top row clear of the lane headers` |
| No text is stretched to a measured length | `GraphCanvas.regions.test.tsx`: `stretches no name, tag or lane header to a measured length`; `laneBands.test.ts` (the budget is the bold width) |
| Tints are under the routes, outlines over | `GraphCanvas.regions.test.tsx`: `paints the tint of a frame or a boundary under the lines, and its outline, name and tag over them` |
| A frame can be closed when zoomed out | `GraphCanvas.regions.test.tsx`: `keeps the frame of the focused card among the commands under the drawing while its own button is too small to press` |
| The list names the boundaries of a card that waits | `rows.test.ts`: `names the boundaries of an original that waits for room, though its set has no outline over it` |

## Gates

On the last commit of this branch (load 10 to 30): kit `verify` (331 files, 7,829 tests, build and API report), `eslint packages/kit/src/components/GraphCanvas bench/render` (0 problems), `vitest run ui-next/graph ui-next/plugins/host/relationships` (44 files, 1,184 tests), `pnpm --filter @omniviewdev/kit-docs build` (116 script tests, 238 thumbnails), `node --test scripts/react-compiler.test.mjs` (14 of 14).

## Browser

Chromium, kit-docs dev server, Smart Graph, scenario Grouping, 1280 by 800: light and dark, flowing right and down, Shop closed, the boundary list open, the list view, and zoomed out to the compact and overview levels with a card of Shop selected (the footer offers Collapse Shop; crops at 3 and 4 times the density). Cluster · 60 at its fit and in the overview shows the frame tints under the routes. In every capture no text carries `textLength`, and none runs past the rectangle reserved for it (measured with `getComputedTextLength` against the tag rectangle, the lane heading and the gap before the count). `~/Repos/omniviewdev/worktrees/smart-graph/artifacts/f6-join/`.

## Not done, not verified

- WebKit, the native app and the kit probes (`kit-probe.mjs`) were not run.
- A frame that stays drawn because one of its members is failing or selected keeps its open box, as in F5. The card of what it closed is then placed like an arrival, beside the frame, not inside it as the earlier F6 drawing did.
- A frame of small cards flowing right can be narrower than the card of a closed frame along the ranks. Its card may then find the next rank less than 16 clear of the corner and wait, as any card without room does (Tidy places it). Not measured.
- A tag is kept off the cards and the lane headers, not off a frame's name: above the first card of a frame it can touch the name, as it does in the overview where the name is 18 px.
- Observed on `c21b5430a`, with none of this branch: Cluster · 250 in the kit-docs example fits at about half the size the layout's bounds allow, low in the pane (a 585 by 208 drawing in a 1262 by 669 canvas), and Fit does not change it. Not looked into here.
- Opening a frame gives its members their places back; the frame is drawn from the card's box grown to hold them, so a frame that had spare room when it was closed can open slightly smaller.
- The frame kinds `placement` and `ownership` are drawn (CSS) but only the live and forms examples use them; the Grouping example shows `scope`, `network` and the default.
