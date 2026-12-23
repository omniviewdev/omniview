# Decisions of the graph history seam

Each entry says what the seam does, why, and where it is tested. An entry marked **proposed** was chosen by the author of the change and waits for
its owner to accept it.

## GraphCanvas motion: decided (F10)

**Open question 5: the suggested answer is taken.** Design 04, section 9.4 still forbids a geometry transition anywhere. `GraphCanvas` gets one written exception, limited to the motion table below: a live flow shows what changed between two of its drawings so that a person need not find the same card again. It reaches no other part, no ring, no past time and no host engine. Only `transform` and `opacity` animate, and a new line reveals itself with its dash offset; no layout property, no path geometry and no colour animates (the old and the new ink cross-fade instead). It ships off: `animate` defaults to false, and the Graph page passes it from `graph.liveStatus` (`GraphSnapshot.animate`: the setting is on and the page draws a flow of now), so the setting that turns live status on is the one that turns motion on.

| Step | What moves | Time |
| --- | --- | --- |
| 1. Exit | a removed card or line fades and shrinks to 96% | 120 ms (`--ov-duration-exit`) |
| 2. Move | the cards that stay, only on Tidy, Re-arrange and the closing or opening of a frame or a stack; never on a watch update. A card that moves between two placement frames leaves a travelling copy | 200 to 300 ms by distance (`--ov-duration-move` is the reference, 240 ms); the copy 300 ms |
| 3. Enter | a new card fades in from 96% and its line draws in | 150 ms (`--ov-duration-short`) |
| 4. Status | the old and the new ink and glyph cross-fade; a card that turns to `error` or `attention` pulses its border once | 150 ms; the pulse 600 ms (`--ov-duration-pulse`), overlapping the sequence and never after it |

- **One sequence for a batch, at most 600 ms, at most 60 moving elements.** The plan is a pure function of the two scenes and the intent (`planMotion`, `motion.ts`). A batch that arrives while a sequence plays is merged with the one queued behind it and planned from the scene that is playing to its final scene, so a card that enters and leaves inside the batch is never drawn. The stages share their boundaries: when the four steps would take more than the time that is left, every boundary is compressed together. A batch of 61 to 150 changes cross-fades only; above 150 it is drawn at once.
- **A placement ghost needs a known transfer.** The copy travels only for the same original id found in two different `placement` frames (`placementFrames`). A card with a new name on another host is an exit and an enter: identity is never read from a name or a label.
- **The only animation that repeats is a progress glyph, and a flow's glyph no longer turns by itself.** It turns while its card is in view, for 30 seconds after the last change of what it says (hiding the card or the page and showing it again does not restart that clock), at most 60 at a time, and not during a sequence; then it rests as the still glyph. The compositor ends it by its finite iteration count even if the page is busy. At rest the page has no running animation (MNR-T14). A flow that is not asked to animate draws its progress glyphs still; rings keep the arcs they had.
- **The two gates, with one truth table.** The window's setting (`data-ov-motion` on the root) stops motion when it says `reduced` and lets it play when it says `normal`; without either, the system's `prefers-reduced-motion` decides. This is what every part's own CSS already did, and what the canvas's camera glide read since #1310 (the plan's "the OS only" was already out of date); `motionGate.ts` holds it once for the glide, the sequence and the glyph, and the duration tokens follow it (they were zeroed by the system's preference alone). Under either gate every step is instant, one in flight is cancelled, and the glyph is still. A hidden page plays nothing and a page that goes away cancels what is queued.
- **Constants.** `--ov-duration-exit`, `--ov-duration-move` and `--ov-duration-pulse` beside `--ov-duration-short` in `tokens/manifest.ts`; the scripted sequence reads the same numbers (`DURATIONS`), and `tokens/render.test.ts` holds the two to each other and to both gates. They are not theme roles.

- **A queued batch is made at once and held, never replayed.** React has already put the batch in the tree, so its animations are made when it arrives, each delayed by the time that the sequence in front of it has left. What leaves stays drawn as a copy, what changes keeps its old ink under a new word that waits unseen, what moves waits at its old place (an animation fills backwards) and what arrives waits at its first keyframe. A later batch replaces the queued one and is planned again from the scene that is playing, with the first picture of each change kept. The first version replayed the batch when the sequence ended, which drew the final state, took it back to the old picture and played it forward (a review found new, old, new). The queued batch has what is left of its own 600 ms after the sequence in front of it.
- **The pills beside a card go with it.** The `+N` connections and the `+M` more docked have no id of their own: they fade in with their card, slide with it on a move (without its change of size) and leave as copies of themselves with it.
- **An engine need not add to an attribute.** The translate that places a dot is an attribute, and an animation of `transform` replaces it. `composite: 'add'` over it is not honoured by WebKit, so the dots flew to the corner of the scene. The keyframes of a dot now carry its translate, and the glyph of a dot in progress turns in a group inside the badge that places it. The old picture of a card keeps the `data-ov-size`, `data-ov-glyph` and `data-ov-status-glyph` of its glyphs, which their stylesheets size and ink them by.

**Engine check (Playwright WebKit 27.2 and Chromium 156).** A canvas of six dots in progress, one replaced, each animation held at its middle, and the distance of the copy that leaves, the dot that arrives and the turning badge from where each rests. Before the fix WebKit measured 390.9, 362.7 and 18 px and the keyframes held `add`; after it every one is 0 px in both engines and only `replace` is used. (The red run of Chromium measured the whole group of the copy, which has the label that the copy lacks, and said 26.5 px for it; the probe was changed to the body of the dot, and the green runs measure that.) The script, the page and both results are in the artifacts of this phase.

Tested by `motion.test.ts` (the plan, from two scenes), `GraphCanvas.motion.test.tsx` (the sequence in the canvas, each gate from the start and during playback, coalescing, the limits, the ghost, Tidy, Re-arrange, closing and opening a frame, dots, and the Live changes example playing each event of the table), `progressMotion.test.tsx` (the glyph) and `tokens/render.test.ts`.

**Dropped frames, 20 changes at 250 nodes (2026-12-20).** The rollout of `bench/render/graph-canvas.bench.tsx` (ten of the 250 cards leave and ten arrive with their links and a status in progress; whether the plan played it as a full sequence or, above 60 changes, as cross-fades was not recorded) was applied to a canvas that is asked to animate, with the frame intervals of `requestAnimationFrame` read for 1.5 s from the update. The page was the docs dev server with the development build of React, 1280 by 800, on a shared arm64 Mac (the one-minute load average was 2.5 to 18.5 while it ran). Dropped frames are the sum of `round(interval / idle median) - 1`.

| Engine | Motion | Frames | p95 | Longest | Dropped, two runs | Animations after 1.5 s |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| Playwright Chromium | on | 91 | 16.7 ms | 16.8 ms | 0 and 0 | 0 |
| Playwright Chromium | off | 91 | 16.7 ms | 16.8 ms | 0 and 0 | 0 |
| Playwright WebKit | on | 82 to 86 | 24 and 31 ms | 46 and 84 ms | 5 and 10 | 0 |
| Playwright WebKit | off | 86 to 88 | 23 and 18 ms | 65 and 90 ms | 3 and 4 | 0 |

No long task was reported in either engine, and a Chromium trace of the motion-on run is in the artifacts of this phase. The one long frame in WebKit is the update itself (the commit and layout of the changed cards), which is as long with motion off; the sequence adds at most a few late frames on a loaded machine (10 against 4 in the worst pair), and none in Chromium. A `wkperf` trace in the native WKWebView on the reference desktop was **not** run (it needs the profiling build of the app, and the machine was busy), so the budget row "One batch of motion" stays open as the plan states it: the unit tests hold 600 ms, 60 elements and zero animations at rest, and the number of dropped frames in the native webview is unmeasured. **Decision taken:** motion stays off by default behind `graph.liveStatus`, and a trace on the reference desktop is the gate before that setting is turned on by default.

## Graph camera during input

An uncontrolled canvas moves one HTML wrapper during a drag or a same-detail zoom. (Since perf7 a flow's wrapper has a layer of its own only during the gesture: [decision](#the-first-mount-in-short-tasks-and-a-flow-that-paints-with-the-page-proposed-perf7).) The viewport clips it. SVG draws at the final resolution on settlement. A detail change goes through React, as do frames owned by a controlled viewport or a host engine.

A `wkperf` profiling build on macOS 27.0.1, M5 Max, 1920 × 1080 at DPR 1, ran the built Kit and the React profiling runtime in an isolated frame with the 250-node cluster. Each recording covered 24 drag steps (96 × 48 px in total) and three 36-step wheel windows. Presentation callbacks were observed. One recording per version on a shared desktop; one-minute loads 5.47, 6.31 and 5.40 respectively.

| Kit | Active drag commits | WebKit drag layouts | Drag paint total | Drag composite total | Active wheel commits | WebKit wheel layouts |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Original `508c19aaf5` | 24 | 24 | 23.338 ms | 31.436 ms | 108 | 108 |
| Direct SVG `f83dec44b6` | 0 | 24 | 22.109 ms | 34.349 ms | 0 | 108 |
| HTML wrapper `af12eb6720` | 0 | 1 | 0.400 ms | 4.985 ms | 0 | 3 |

Removing React work alone left WebKit laying out the SVG on every step. With the wrapper, one React commit persisted the drag after release. The callback interval p95 was 19, 18 and 18 ms respectively. Timeline totals are sums of records in the input windows, not GPU time or dropped-frame counts. These are synthetic Kit inputs, not a connected Graph page. Check other webviews independently.

## Graph canvas renderer (F0)

**Choice for structured graphs:** HTML cards and SVG lines inside one transformed wrapper. This keeps native text and hit targets, with vector lines at overview scale. The existing SVG drawing uses the wrapper during gestures. The trial added no WebGL dependency.

**What was measured.** On 2026-12-16 a `task build:wkperf UI=next` development build at `edbd582de` hosted a synthetic Kit-styled comparison in an isolated frame. macOS 27.0.1, Apple M5 Max, 1920 × 1080, DPR 1, load 7.58 / 8.39 / 7.46. Each scene mounted all 184 × 44 cards and two three-segment links per card. One native WebKit recording covered the workload. The first mount is a single interval, not a percentile. The other columns are p95 callback intervals in ms: 21 pan, 21 zoom and 11 updates, each update changing ten card labels and status marks plus ten incident lines. The 8-frame idle p95 was 17–18 ms.

| Cards | Rendering | First mount | Pan | Zoom | Update |
| ---: | --- | ---: | ---: | ---: | ---: |
| 250 | SVG | 35 | 18 | 18 | 18 |
| 250 | HTML + SVG | 27 | 18 | 18 | 18 |
| 250 | HTML + Canvas 2D | 19 | 19 | 18 | 18 |
| 250 | HTML + WebGL2 | 76 | 18 | 18 | 18 |
| 1,000 | SVG | 49 | 18 | 19 | 18 |
| 1,000 | HTML + SVG | 68 | 18 | 19 | 18 |
| 1,000 | HTML + Canvas 2D | 64 | 18 | 18 | 18 |
| 1,000 | HTML + WebGL2 | 223 | 18 | 19 | 18 |

No WebKit layout or forced-layout record began inside any pan or zoom interval. These intervals are not GPU execution times, dropped-frame counts or React commit counts. Neither a layout engine nor React ran in the synthetic update. The [page budget](budgets.md#graph-canvas) remains open.

**Why not raster lines?** At 1:1 the browser samples matched. At 1,000 cards fit to 1440 × 900, Playwright WebKit 27.2 detected ink at 6,000 of 6,000 segment midpoints in both SVG variants, but only 2,967 in each raster variant. At 1280 × 800 the raster count was 2,531. This is a screenshot probe, not a claim that a whole line disappeared. Chromium used software WebGL (SwiftShader); it is not evidence of hardware speed. WebGL2 did not improve steady cadence in the native sample.

**Repeat, December 16.** Same script and sample sizes. The Mac repeat used the same WKWebView and viewport (load 7.27 / 8.62 / 7.40 on 18 CPUs). Ubuntu 24.04.5 arm64 used native WebKitGTK 2.52.6 in a four-core Apple Hypervisor guest with Xvfb at 1600 × 1100, DPR 1. Mesa llvmpipe rendered in software. This tests a Linux fallback, not Linux hardware acceleration. Numbers are **mount / pan / zoom / update** in ms, with mount a single observation and the rest p95. Idle intervals were 17–19 ms on Mac and 21–23 ms on Linux.

| Cards | Rendering | Mac repeat | Linux guest |
| ---: | --- | --- | --- |
| 250 | SVG | 37 / 18 / 18 / 19 | 49 / 20 / 17 / 21 |
| 250 | HTML + SVG | 27 / 19 / 18 / 19 | 24 / 18 / 17 / 20 |
| 250 | HTML + Canvas 2D | 19 / 18 / 18 / 18 | 23 / 17 / 17 / 19 |
| 250 | HTML + WebGL2 | 82 / 19 / 18 / 18 | 80 / 17 / 19 / 27 |
| 1,000 | SVG | 52 / 18 / 18 / 18 | 78 / 18 / 18 / 20 |
| 1,000 | HTML + SVG | 66 / 18 / 18 / 18 | 61 / 30 / 27 / 20 |
| 1,000 | HTML + Canvas 2D | 63 / 19 / 19 / 18 | 64 / 31 / 29 / 22 |
| 1,000 | HTML + WebGL2 | 238 / 18 / 19 / 19 | 154 / 32 / 32 / 70 |

The extra WebGL2 trial failed fidelity in the guest. Both the X11 framebuffer and WebKit snapshots showed all ten updated card markers but none of the ten expected changed segments at either size. All three required renderers passed both pixel checks at both sizes. Do not compare WebGL2 speed as equivalent work. HTML with SVG preserves the overview ink, avoids a separate hit surface and mounts in about half the time of pure SVG at the 250-card cap in this guest. At 1,000 cards pure SVG panned faster there. That case is stress evidence, not a higher cap. WebView2 is unmeasured. Verify real cards, focus, theme changes and the live page separately.

## Live status: recorded words and failure paths (F9)

**A change of `status` alone does not produce `modified` while the same source keeps recording.** A fresh read of the recorded neighbourhood still returns the previous word. A live walk of the source can already see the new one. The distinction matters even when the read asks for "now".

- **Observation.** In the Kubernetes plugin, `pkg/plugin/resource/facts/native.go` (`Fields`, `NewNative`, `Extractor.Extract`) uses the kind's status declaration and extractor. `wordFields` in `facts/status.go` declares `status` as `FactTrackLatest` and `statusRole` as `FactTrackChanges`. The host follows the declaration, not the spelling of a word. `sourceSession.applyLocked` replaces the member with the new facts and notifies readers (`source_session.go`, `visual_hook.go`, `source_read_publish.go` in `backend/pkg/plugin/resource`).
- **Recording.** `ingestFactsOf` reads the tracking policy. `digestOf` includes the change-tracked set, not the latest-only set or the source revision (`graph_ingest_plan.go`, `graph_ingest_project.go`). On an equal digest, `ingestSource.project` reuses the previously sent latest values even on a relist, and `collectUpserts` skips the repeat (`graph_ingest_source.go`). Another change that sends this member, or a fresh source's first listing, samples the word again. A read alone does not.
- **Watch.** A changed recorded role on the same incarnation sends both facts as observed then. The changed attributes open a version (`graphhistory.Upsert`); the reference history's `graph.upsert` and `nodeChangesLocked` turn that replacement into `modified`. `GraphIngest.onSinkEvent` forwards `EventCommitted` through `watchCommitted` to `Upkeep.Committed`. The registry checks a watched neighbourhood and coalesces nudges (`graphquery/watch_pump.go`). `WatchNext` reads the change via `Hub.Next`; `nodeChangesOf` carries identity and change metadata, not facts. Read the neighbourhood for the new pair.
- **Which read.** `Hub.Neighbourhood` reads the recorded projection when available. Its live fallback for a connection with no recording reads current members through `liveWalk.list` and `projectFacts` (`graph_live.go`, `graph_live_linked.go`); it does not update history or supply facts for a past instant.
- **What the page does.** A graph that asks for status carries facts, so the page reads it again for each change the host tells, at most once in `FACTS_GAP_MS`, and never applies a change to it (`ui-next/graph/core/model.ts`). A word that changes alone tells the page nothing, and a read of the recorded neighbourhood still returns the old word: the page sees the new one only when another change records the member (a connection that records no history is read by a live walk, which shows it at the next read). The page draws only what the last read said, with the preference on, for a time of now, and only in a flow: rings draw no status, so they ask for none, whatever the setting says.

[The status watch regression](../../backend/pkg/plugin/resource/graph_live_reads_test.go) (`TestGraphLiveStatusWordAndRoleThroughWatch`) separates two observations: first only the word changes, then only the role. It compares the live and recorded reads, the window's nudges and the watch deltas.

**Line colour (open question 4): the suggested answer is taken.** Colour spreads only along the failure path: from an `error` or `attention` node up its spine to the nearest root, along strong links only. Never weak links, side branches or the rest of the graph. `graphStatus` builds it when it is asked to ink (`inkPaths` in `packages/kit/src/components/GraphCanvas/status.ts`) and `status.test.ts` proves it; the canvas never asks, and no switch in the UI turns it on. `graph.liveStatus` defaults off and does not switch on line colour. The links plan's L7 owns that switch; F9 adds none. A line carries a status of its own only when the caller gives one (`CanvasEdge.status`), and an `error` or `attention` role then draws a glyph on the line as well as its ink.

**Status is words and glyphs, never colour alone.** A card says the caller's word, and its role adds the glyph and the plain role word (`Failed to start (Error)`) to the accessible name; a stack or a folded group says the worst role among its members and how many of them have a problem, which are those in `attention` or `error` ("1 of 4 not healthy"; a member that runs, waits, is stopped or only informs is not counted); a fact with no role is drawn as the plain word; a fact that was not read, is stale (`last-seen`), removed, unavailable or only referred to is drawn with no mark and no word, never as healthy or stopped.

## Structure is the default on the Graph page: decided (replaces F8, Q3)

**Decided by the owner.** Graph Explore and Query result graphs start in Structure (`flow`) at every size; Rings is one click away, and a choice made in a tab is kept by the tab. The first-open schema map keeps its Rings drawing and reads; it does not offer Structure. Remembering the last choice across sessions still belongs to the placements layout store.

**Why.** At the 250-resource cap Rings draws dots with no names, and it draws no status; Structure shows the same read as a few cards and stacks with counts (UX audit, findings 4 and 10).

**What it costs.** Structure asks the host for recorded facts that Rings do not. Rings and Structure both read the graph again for changes. A graph that carries facts, as Structure's does, is read again for every change the host reports, with at least `FACTS_GAP_MS` between reads. For a window that does not hold the whole reach, the host admits every member of a walk that asks for facts before it applies the node budget, and the answer has no settled instant. A source that answers no facts gives cards without chips.

## The status line counts the connections that loop back (F13)

F8 placed a cycle and routed the connection that closes it back in its own direction, and left the count for the Kit. The status line of a flow now says it: "1 connection loops back", "3 connections loop back" (`Words.cycles`, in the caller's noun for a connection).

- **What it counts.** The drawn lines that the ranker turned back to break a cycle (`FlowMetadata.reversed`: the back edges of a depth-first walk in id order, and a line from a resource to itself), counted as originals: a line that bundles several connections counts each (`ShapedGraph.bundles`). Only lines of the lens's spine are ever turned back, so the count follows the lens. Dependencies counts `flow` and `reference` lines, Traffic `flow` lines and Ownership `hierarchy` lines.
- **Every lens that has a cycle, not only Dependencies.** The layout draws the line back in each of them, and the person is told wherever it does.
- **A note, not a control.** The other counts open the list on what they hid. A cycle hides nothing, and the list has no mark for a returning line to open on, so the count is a static chip: not a button, no tip. It is not one of the reductions (`GraphReductions` is unchanged), so it stands beside the "Graph reductions" group and not in it, and alone where that group has nothing to hold. A screen reader hears it in the live region of the status line, after the caller's own sentence and the count of what waits: "Read at 12:01 · 1 waiting · 1 connection loops back".
- **Tested by** `GraphCanvas.shape.test.tsx`, "GraphCanvas flow cycles": a chain says nothing; a cycle of three says "1 connection loops back"; two parallel connections that close a cycle are one drawn line and say "2 connections loop back" beside "1 connection merged"; a connection from a resource to itself says "1 connection loops back"; the chip is outside the "Graph reductions" group, and a graph whose only note is a cycle draws no empty group. `GraphCanvas.live.test.tsx`, "GraphCanvas: live announcements": the live region says the count after the caller's words and the count of what waits. Counting one for each drawn line, which ignores `ShapedGraph.bundles`, fails the test of two parallel connections.

## Graph panel settings (F8): proposed

For the composable views owner, the Smart Graph plan's `graph` panel settings proposal is the closed JSON shape below. It is not a panel API or a storage change in F8. Settings may be omitted.

```ts
type GraphPanelSettings = {
  readonly layout?: 'rings' | 'flow';
  readonly lens?:
    | { readonly id: string; readonly inline?: never }
    | { readonly id?: never; readonly inline: GraphLens };
  readonly direction?: 'right' | 'down';
  readonly groupBy?: readonly GraphGroupBy[];
  readonly boundaries?: readonly GraphGroupBy[];
  readonly liveStatus?: boolean;
};
```

`GraphLens` and `GraphGroupBy` are the runtime's [plain-data descriptors](../../packages/omniviewdev-runtime/src/graph/lenses.ts). No extra members or `null` values are allowed.

- `layout` defaults to `rings`. Structure settings affect only `flow`. If `lens` is present, give exactly one preset `id` or one `inline` lens. A preset ID must be one offered for the panel: `ownership`, `traffic`, `placement`, `dependencies`, or a validated preset offered for its centre. Without a lens choice, use the surface's default.
- `direction`, `groupBy` and `boundaries` override the lens when supplied. An empty array turns off that grouping or overlay. `groupBy` takes up to two descriptors, outermost first. `boundaries` takes up to three descriptors for overlapping sets. Both limits apply inside an inline lens too. The Graph page offers the layout, the lens, `groupBy` and the direction today: its `groupBy` replaces the frames of the lens and never its `boundaries`, which only a panel setting would replace. The allowed descriptors are `{ by: 'scope', dimension }` (a known dimension, or `''` for the whole scope), `{ by: 'fact', name }` (an available recorded fact or label key), `{ by: 'relation', type }` (an available relationship type), `{ by: 'connection' }`, `{ by: 'plugin' }`, and `{ by: 'kind' }`. A `scope` or `relation` descriptor may add `kind`, one of `scope`, `placement`, `network`, `ownership` or `custom`, which picks the border style and the crossing rule of what it makes; a `relation` descriptor may add `group: 'source' | 'target'` (`target` by default: the sources of a relationship stand under their target; `source` makes a set of each source out of what it reaches, as a network policy selects the Pods it applies to). They do not name individual resources or infer membership from resource names.
- For an inline lens, `id` is 1–128 ASCII letters, digits, or `. _ : / -`, and `label` is non-blank text of at most 128 Unicode code points without controls. `spine` holds up to four distinct roles from `hierarchy`, `flow`, `reference`, and `placement`; `[]` packs without ranking by edges. `direction` is `right` or `down`. `lanes`, `fold.dock` and optional `keepTogether` are booleans. `fold.stackAt` is an integer from 2 to 50. `relations` is `all`, `spine` (only the relationships whose role ranks the drawing, including roles a visual pack declares) or up to 256 distinct available relationship types.
- `liveStatus` defaults to `false`. F8 does not enable it. A panel request cannot override the host's `graph.liveStatus` setting (off by default) or make a static answer live. On an eligible live surface, `status` and `statusRole` share the existing 16-name fact projection budget. With the host gate off, the live-status path requests neither fact, draws no live status marks and plays no live feedback motion. The separate status-along-links switch is not a panel setting. If enabled, only strong spine links on the failure path to the nearest root get status ink.

Until the views catalog arrives, the choices a surface offers are in-memory per tab. There are no new route fields or stores. If the views owner accepts the proposal, a saved graph view would store these settings and the centre (V6/V9), never node positions.

## The engine's size budget is 26 kB: decided (F13 follow-up)

Row 712 of the plan's performance table allowed the engine under 20 kB of gzip added to the kit's bundle. F3 measured 19,972 bytes for `layout`, `model`, `shape` and `route`. The same four entries at `e7f36e86d` measure 31,709 bytes against 9,720 before F0, so 21,989 added and 2.0 kB over. The growth is the steady placer, Tidy, the delta router and the lane bands, which came after F3.

**Decided by the owner on 2026-12-22: the budget is 26 kB.** It was 24 kB from 2026-12-20. [Tracks for the lines](#each-line-has-a-track-of-its-own-and-a-detour-stays-near-the-frames-decided-ux-routes) took the engine to 25.7 kB added, and the owner accepted that for a picture that states no false connection; 0.3 kB is left. The reasons for 24 kB were these. The 20 kB was the figure when F3 measured 19,972; the parts named above came after it, and a limit that the engine has already passed says nothing about the next change. 24 kB held what the engine was then with 1.8 kB to spare (about 22.2 kB added on `wip/smart-graph-perf4`). The limit stays because size is not free in this engine: the first call of a layout parses and compiles the code it runs for the first time, about a quarter of the 250-node first call ([budgets](budgets.md#first-calls-after-the-cold-start-work-perf4)), so code added to the engine is paid for in rows 702, 703 and 705, not only in the download.

The kit has no size report and none is added. [budgets](budgets.md#smart-graph-budgets-row-by-row-f13) says how the size is measured. A change that takes the engine over 26 kB needs a decision of its own.

## The graph's time budgets are judged on a slowed page: decided

The plan asked for its time budgets to be measured on a "reference desktop" and never named one. They were measured on the machine the work was done on, an Apple M5 Max, where a pass says little about the machines people use.

**Decided by the owner on 2026-12-22.**

- **The limits stay.** 4, 8, 12 and 16 ms come from the time a screen gives a frame: 16.7 ms at 60 Hz and 8.3 at 120. That does not depend on the machine.
- **Rows 702 to 705 are judged in Chromium with the page's thread slowed 4 times**, the rate the table and app benchmarks already use. Runs without the slowdown compare builds only.
- **One run on a real Apple M1 Pro** closes the work, with the native app. It is done once and is not a regular check. Until then the rows have no verdict on real hardware.
- **Not a virtual machine.** It limits how many cores there are and not how fast each is, and this work is mostly one thread. A quota of processor time runs at full speed and then stops, which adds stalls that no real machine has.

At the first measurement none of the four rows holds at p95 ([budgets](budgets.md#the-pages-thread-slowed-4-times)).

## A flow is laid out in a worker: decided (perf5)

**Decided by the owner: a first layout must never block the page.** Rows 702 to 705 stop being budgets of compute time and become budgets of the longest task on the page's thread while the drawing is made. The compute time of the layout is still measured and recorded beside them (`flow.bench.ts`, `shape.bench.ts`, `steady.bench.ts`), and a regression of it is still a regression; it is not what the person waits on with the page frozen.

- **What runs in the worker.** A flow's `shapeGraph`, `layoutGraph` (rank, place, route, the steady placer and the delta router) and `tidyGraph`, which are pure functions of plain data: maps, sets, arrays and objects of numbers and strings, no DOM, no closures, no module state except the memo of path measurements. Rings stay on the page's thread (cheap, and the ring Fit needs its bounds at once). A repaint of the folds a drawing already has (`repaintProjection`) stays on the page: it is a pass over the drawing, not a shaping.
- **Identity after an answer.** The page tells what changed by the identity of its objects, which a copy through the worker is not. For each node, line and frame of a shaped graph, and each card and line of a layout, the answer says which object of its input or of its seed it is by index (an `Int32Array`, transferred), or -1 for one that was made; only the made ones cross. The page puts its own objects back in one pass (`restoreShaped`, `restoreLayout`), so a card that kept its place is the same object as before. A shaping and its layout are two requests in turn.
- **Protocol** (`layoutClient.ts`, `layout.worker.ts`). The page sends `{type: 'run', id, job}` and `{type: 'drop', tokens}`. A job is `{op: 'shape', originals, choices}`, `{op: 'layout', model, steps, flow, seed}` or `{op: 'tidy', model, previous, flow}`. The worker answers `{type: 'shaped', id, shaped}`, `{type: 'done', id, layout}` or `{type: 'failed', id, name, message, stack}`. `originals` is one JSON string of the nodes, lines and frames (perf7: WebKit writes it in 1 ms and clones the same 4,096 nodes and 13,884 lines in 11); JSON has no Infinity, NaN or -0, so a node that holds one crosses in `exact` as well, cloned whole. The choices beside it hold sets and are cloned, as the model and the options of a layout are.
- **What stays in the worker** (perf7). The router's state (`GraphLayout.routing`) is read only by the next layout, so an answer leaves it out. If the worker fails later, the page places the next layout from the seed it has, so no card moves, but routes every line afresh once.
- **Who holds the seed.** The steady placer needs the previous layout. The worker keeps every layout it made, and every seed it was sent, under a token. The page maps each such layout object to its token in a `WeakMap`, and a `FinalizationRegistry` sends `drop` when the page lets the layout go, so the worker holds exactly what the page can still seed from. A layout that the page only relabelled keeps the ranks object (`flow`) of the one it was made from: it crosses as the token of that one with its nodes and frames, and the token lives for as long as any layout with those ranks. A seed made by the fallback is sent whole once.
- **Coalescing and cancellation.** Each canvas has a channel with at most one job in the worker and one waiting. A new request replaces the waiting one, which is never sent, but never cancels the one in the worker: under a feed that changes faster than a round trip every answer would be for inputs the canvas no longer has, and the canvas would never draw. Answers are matched by the identity of their inputs (model, options, steps, seed). The newest unmatched answer is drawn in the meantime as the render that asked for it would have drawn it (a shaped graph with the input it was made from, a layout with the drawing of its render), and becomes the seed of the request for the current inputs. A request is cancelled only when the canvas needs none (a change to rings, an unmeasured box) and on unmount; its answer is then dropped and its layout released.
- **Fallback.** Where there is no `Worker` (jsdom, a server render) the canvas lays out during render exactly as before, synchronously: this is the path every component test runs. If the worker cannot start or fails to load (a content security policy without `worker-src 'self'`, a failed fetch), the channel runs the same function on the page's thread for that request and every later one, from the objects it still holds, so a refused worker costs the old block and nothing else. An exception thrown by the engine is rethrown during render, as it was; from the worker it keeps its name, message and stack.
- **React.** While a layout is on its way the canvas keeps the drawing it has, with the model, reduction and fit key of that drawing, so the scene, focus, announcements, motion and camera all describe one picture; the next drawing replaces it in one commit. Before the first answer a flow draws nothing (the empty surface it draws for a moment before its size is measured). A change that needs no new layout (status, words, a frame title, the hidden count) is drawn on the page's thread in the same render, as before. A flow whose size is not yet measured requests nothing. Tidy and Re-arrange are requests too: the command waits in state, is computed from the current drawing when it is sent, and is drawn when its answer arrives. One pressed while a drawing is on its way waits for that drawing and is computed from it.
- **Bundling.** The worker is created with `new Worker(new URL('./layout.worker.ts', import.meta.url), {type: 'module'})`. The kit's Vite library build emits it, minified, as its own file in `assets/` (relative `base`), and a consumer's bundler (the host's Vite, kit-docs) copies it as an asset. Plugins share the host's kit, so they use the host's worker. The host window has no content security policy today, and a native macOS build loads the worker in WKWebView ([budgets](budgets.md#the-pages-thread-with-the-layout-worker-perf5)); a policy added later must allow `worker-src 'self'`, or the fallback runs. WebKitGTK and WebView2 are not yet checked.
- **Tests.** The channel is tested with a fake worker (ordering, coalescing, cancellation, stale answers, seed tokens and drops, a failing worker falling back). The hook's asynchronous path is tested with an engine that answers when the test says. The component suites run the synchronous fallback unchanged. No test reads the clock.

## A large flow mounts its cards over several frames: decided (perf6)

**Partly superseded by [perf8](#a-flow-keeps-its-tasks-short-on-a-slow-page-proposed-perf8):** the hook is now `useMounted`, a first drawing mounts 16 cards with its commit, its frames wait too, and a slice aims at 6 ms with 4 to 64 cards, not 5 ms with 16 to 512. The rest of this section holds.

**Decided by the owner: a flow's cards may be committed across frames,** so that the longest task on the page's thread while a flow is drawn stays within rows 702 to 705 (8 ms at 250 drawn, 12 ms for an update at 1,000, 16 ms at 4,096 inputs). After the worker of perf5, what was left on the page's thread was React's commit of the cards and lines, the scene, and the copy of the answer.

- **What waits.** Only cards (`mountQueue.ts`, `useMountedCards`) and the lines to them. A first drawing mounts at most 32 new cards with its commit, and always the selected card, the card under the keyboard's ring and the card under the pointer. The rest mount in later slices, nearest the middle of the screen first. A line waits until both of its cards are mounted. Dots, frames, the list, the announcements, keyboard navigation, hit testing, hover cards and Fit read the scene, never the mounted cards, so none of them waits: an arrow can land on a card that is not mounted yet, and that card mounts in the same commit.
- **Updates.** An update keeps every mounted card. Up to 32 new cards mount with it; more start a new first slice. A change that animates (motion on, a drawing before it) mounts whole, so a sequence plays from and to cards that are drawn; a first drawing has nothing to animate from and is sliced.
- **When and how much.** A slice runs in the task after a frame, so each is painted in a frame of its own (WebKit paints on the page's thread) and has the next frame's time. It has the browser style and lay out what it added, then sizes the next slice from what it cost against 5 ms (16 to 512 cards). The time to the last card grows (at 250 cards in a busy WebKit, 73 to 239 ms); the length of the longest task falls.
- **Tests.** The scheduler (`task`, `now`, `settle`) comes from a context; a test passes one that runs slices when it says and a clock that moves a fixed step per reading. No test reads the wall clock. Component tests that need every card run the slices with fake timers.
- **With it.** The grid the pointer is tested against is built when the pointer first asks, not in the render that draws a layout. The scene of a layout answer is made in the task the answer arrives in, by the drawing function of the render that asked, and the render that draws the layout with the same inputs takes it (`madeScenes`).
- **Not done.** An answer in typed arrays: the canvas reads objects, so a typed encoding needs a decode on the page that makes the same objects. Figures in [budgets](budgets.md#the-pages-thread-with-cards-mounted-in-slices-perf6). The canvas's own mount, the longest task after this change, is the subject of the next decision.

## The first mount in short tasks, and a flow that paints with the page: proposed (perf7)

- **The mount does one thing.** A flow that waits for its worker mounts its empty surface and reads no size. The shape is asked for in the task after it. The first report of the `ResizeObserver`, which the browser makes after its own layout, measures the canvas; the layout is asked for once both are there. Where there is no `ResizeObserver` the canvas is measured in the mount, as rings and the synchronous path are. A page that is hidden gets no report, so a flow mounted there is laid out when it is shown.
- **The empty flow is a constant** (`BLANK`, `drawing.ts`), not a layout of no nodes, and is never kept as the drawing on screen. A first answer is therefore a first drawing also for the mount queue: with `animate` on, it used to count as a change of an empty drawing and mounted every card at once.
- **The tools mount with the size**, once and in the form that fits the width. Their row is kept at the height of one row of controls until then, so the graph under them does not move. A list has no size to wait for and shows its tools at once.
- **A first drawing mounts 16 cards with its commit** (it was 32). An update still mounts up to 32 new cards at once.
- **An update draws what changed.** The next scene keeps the cards and lines of the one before it wherever they are equal (`keepDrawn`), so React skips them.
- **No layer at rest.** The camera had `will-change: transform` always. That makes a layer as large as the drawing, which WebKit paints a tile at a time, asking every card for each tile: a repaint of 250 cards took 8 to 9 ms there and 1 ms in the page's own layer, whatever the cards held. A flow now takes the layer when a gesture or a glide starts (`data-ov-preview`) and gives it back when it settles. **The price:** the first frame of a gesture in WebKit makes the layer (9 ms at 250 cards against 4, up to 16 at 1,000 inputs on a busy host; a wheel turn 7 to 10 ms against 1). The frames after it cost what they did. A live canvas repaints several times a second and a gesture starts once, so the trade was taken. Rings keep their layer.
- **What is read beside a drawing is what it was made from** (`input` of `useDrawing`): the names of its frames, the rows of the list and the choices of a merged line, not the caller's newest nodes, lines and frames. The two differ while an answer is on its way, and a node that had left threw in each of them. The list therefore shows the graph of the drawing until the next one arrives.
- **Tests.** The mount, the tools, the slices of an animated first drawing, one scene for a drawing with docked cards, kept identity through an update and through a relabelled seed, and the closed frame (`GraphCanvas.worker.test.tsx`, `layoutClient.test.ts`, `mountQueue.test.tsx`). No test reads the clock. The layer is a style, which jsdom does not paint; it was checked with the browser runs in [budgets](budgets.md#the-pages-thread-with-the-first-mount-split-perf7).

## A flow keeps its tasks short on a slow page: proposed (perf8)

The rows 702 to 705 are held to Chromium with the page's thread slowed 4 times. There a slice that was sized by a number of cards, and a render that could not stop, took 9 to 67 ms. What changed ([figures](budgets.md#the-pages-thread-slowed-short-tasks-perf8)):

- **The answer of the worker takes three tasks, not two.** One reads the message (the browser copies it out there), the next makes the scene, and the render that draws it follows. An answer that has been read is given even when the worker fails before the next task, and a request that is cancelled in between is dropped as before.
- **An answer, the first size and the first run of the canvas are React transitions, for a bounded time** (`patientSetter.ts`). React stops for input and paint about every 5 ms between two components, and still commits the whole drawing at once, so one commit describes one picture as before. An update from the host or the person, and each slice of cards, makes React start that render again. Without a bound a page slowed 20 times showed an answer after 4 to 6 s, when React gives up on the transition. **The bound:** a value that is not committed within 250 ms is set outside a transition, the newest one there is, and the canvas then uses no transitions for 5 s, because a drawing needs several in turn. The 250 ms run from the first value that waits. Only a commit starts them again: a page that gets through its values is not late, however fast they come. A failure replaces a value that waits and is never replaced by it.
- **A request holds data, never a function of its render, and what is kept for a layout never reaches the layout before.** Since perf5 a request held a function that drew its answer. That function kept what its render read, the answer before it too, so every layout of a live feed stayed alive on the page and, by its token, in the worker. The request now holds the values (`inputs`), and `drawLayout` takes them.
- **A command answered for an older graph is not drawn.** Its answer and the layout of a newer graph can come in one render. The newer graph is drawn, and the command is made again from it. Before, the old layout was drawn with the new graph and the next relabelling threw.
- **The canvas's own code first runs in the task after its mount** (`ReadyGate`). Until then a flow that waits for its worker is its ground and the row kept for its tools. A canvas with a banner of the host does not wait: the banner is something to show, and has one place in the tree, so it mounts once. An update from the host before that first run ends the wait too. The synchronous path, rings and a list mount as they did.
- **The words of the lines are placed in the worker**, with the layout, by the function the page uses (`flowWordPlaces`), and cross as two numbers for each line. In a profile they were 14 of the 22 ms of making the scene at 250 cards. The page takes them only for the same model, docked cards and slots; anything else places them on the page. The slots cross for this alone, and a change of them asks for no layout.
- **A scene is made from the one before it.** A card or line whose placed box or route, original, status, scope and icon are the same objects or values is taken as it is. `keepDrawn` still compares the rest.
- **The originals of a shaping are written in parts**, 256 nodes or lines each, for 4 ms in each task. The worker joins them. A cancelled request stops between two tasks and the worker forgets its parts.
- **No layout in the commit.** A drawing from the worker is fitted to the box its footer leaves in the first frame that shows it, where the browser lays the page out anyway: the camera has the pose before that frame is painted, and the state follows. A pose that crosses to another level of detail takes the state with it, in that frame. The synchronous path measures in the commit, as before.
- **A slice is what it cost** (`useMounted`). Its commit and the browser's style and layout of it are two tasks, which together aim at 6 ms, from 4 cards up. Slices follow each other before a frame while they have used less than its 12 ms and mounted no more than 64 cards; WebKit paints those in one task. An element of a card or line that is already mounted is the same element in the next slice, so React passes it over.
- **The frames of a first drawing are slices too**, after its first cards and before the others, because the browser takes longer to lay out a frame's name than a card. The boundaries, the crossing marks and the frames' commands come with the last frame. An update never takes a frame back.
- **Tests.** Slice sizes on a slow clock, the time and the cards of a frame, frames between the first cards and the others, a commit and an animated change between the two tasks of a slice, no line without both of its cards and the keyboard's ring in every step (`mountQueue.test.tsx`); the parts, a cancel and a failed worker between them, and the words of the worker against the page's (`layoutClient.test.ts`); a scene with and without the one before it (`sceneReuse.test.ts`); a page that finishes no transition, on a clock the test steps (`GraphCanvas.busy.test.tsx`); what a request can reach (`GraphCanvas.worker.test.tsx`). No test reads the wall clock.

## Chips, findings, hover cards and a card of one size (F11)

**A card is 184 by 64 in every form of a card, at every zoom, with or without facts.** A plain card was 184 by 44 and a stack or a folded group 184 by 64. A card now holds the third line that its chips take (those it has room for, at most three, and "+N" for the rest), so a fact that arrives, a reading that changes or a finding that opens never resizes a card or moves a rank. A chip repaints in place, a card at most once a frame and four times a second, and only in a live flow (`useChipCadence`). A stack and a summary are the same box as a card, so a family that folds or opens keeps its places. A pill is still 22 high and a dot has no box.

**What it moved.** The drawn area of the Kit's sample graphs at both heights: the bounds of the flow layout, width × height in units, with the 17, 54, 225, 235, 14 and 12 cards that both drew (`shapeGraph` then `layoutGraph`, the same call as `shape.bench.ts`, aspect 1.6). Measured again on 2026-12-21, with the router of [the next decision](#each-line-has-a-track-of-its-own-and-a-detour-stays-near-the-frames-decided-ux-routes) at both heights.

| Input | Right, 44 high | Right, 64 high | Down, 44 high | Down, 64 high |
| --- | --- | --- | --- | --- |
| Release | 780 × 1,210 | 1,596 × 794 (+34%) | 1,484 × 810 | 1,484 × 990 (+22%) |
| Cluster, 60 nodes | 2,792 × 1,164 | 2,792 × 1,222 (+5%) | 2,532 × 1,144 | 2,532 × 1,444 (+26%) |
| Cluster, 250 nodes | 6,464 × 2,504 | 6,668 × 3,062 (+26%) | 4,722 × 2,936 | 4,936 × 2,956 (+5%) |
| Release, 4,096 members | 6,654 × 11,324 | 7,674 × 8,325 (−15%) | 15,664 × 3,962 | 15,664 × 3,998 (+1%) |
| Dependency cycle | 952 × 684 | 952 × 904 (+32%) | 1,110 × 584 | 1,110 × 724 (+24%) |
| Network path | 1,576 × 866 | 1,576 × 1,086 (+25%) | 2,344 × 774 | 2,344 × 894 (+16%) |

**Corrected on 2026-12-21.** This section said that the taller card made the 250-node cluster 170% larger to the right and 56% smaller down, and gave the wrapping of runs as the reason. Those bounds held the control points of a few curves far outside the frames (6,668 × 6,544 right at 64 high, 11,393 × 2,936 down at 44 high). The cards and frames alone were 6,464 × 2,504 and 6,668 × 3,036 to the right (+25%), and 4,722 × 2,936 and 4,926 × 2,956 down (+5%); with the docked cards that the canvas also lays out, the taller card adds 34% to the right. The rest was the curves.

The area is still not a smooth function of the height: a flow wraps a long run in whole rows, so the 4,096-member release to the right is smaller with taller cards. What the person sees is a smaller fit zoom where the area grew, and the names and chips at full detail only from a larger zoom.

The time of a layout did not move beyond a millisecond. Median of three alternating rounds, each 40 warm calls after 10 warm-up calls in one worker (a scratch test on the two geometries, not `shape.bench.ts`: no first call, one-minute load 11 at the start), shaping and laying out, ms, 44 high against 64 high: the 250-node cluster 2.66 / 2.70 right and 2.11 / 2.09 down; the 4,096-member release 5.78 / 6.71 right and 6.86 / 6.14 down. F13 ran the benches again with 64-high cards, alternating with a tree of F10 (rows 702 to 706 and 708 of [`budgets.md`](budgets.md#smart-graph-budgets-row-by-row-f13), and [the two heights side by side](budgets.md#cards-44-high-against-64-high-f11)): at the lowest of the runs no cell moved by more than 3 ms, the largest steps being the first call of the 4,096-member release flowing right (22.2 to 25.0 ms) and the first update at 250 nodes flowing right (5.5 to 6.5 ms), and the Graph page costs the same in both trees. No run was at a one-minute load under 4. The older tables of [`budgets.md`](budgets.md#graph-canvas) were measured with 44-high cards and stay at their dates.

**What a card says, and where.**

- **Chips.** `CanvasNode.chips` is drawn for a present original only, never for a stack, a summary, a last-seen or unavailable node or a removal ghost. As many of the first three, in priority order, as the line of the card has room for, each whole (cut at fourteen characters, with its whole text in its tip), and "+N" counts the rest. A chip is never skipped for a later, shorter one, and the first is always drawn. The room is worked out from the characters and not measured, as the layout of the drawing is (`GraphChips.tsx`: the face's widths, measured once in Chromium and WebKit and rounded up by class), so that the same chips are drawn in every browser; none shares the room with another, and a chip that is still a little too wide gives way at its end, the last one only, with the count always in place. The line of a 184-unit card is 166 units, which holds two chips of ordinary words (`3 restarts`, `1/3 ready`) and the count, or three of a few characters: before this the layout cut every chip to the room it had left (`3 re…`, `2/3 re…`), which the fourteen-character rule did not prevent. Every chip stays whole in the card's name, the list row and the hover card, and the count's tip says how many were left out.
- **Findings.** `CanvasNode.findings` is the count of all open findings and the highest step of the severity scale. The card draws one Kit `Badge` with that step on its top right corner, as F9's pip of the failures below is on the top left, and says "N findings (highest severity: …)" in its name and in the list. All six steps are drawn; no step is a status, and the status of the card is untouched.
- **The corners.** The failures pip counts to 99 and says "99+" beyond it (the tip says the whole number), so that its width has a bound: 46 units, 24 of them inside the card. The count of the hidden connections of a card with leaves stands 26 units in from the left edge, inside the card above its glyph, which clears the widest pip, and the artwork gives the name the room it needs; the count of a card without leaves is across its lower right corner, where it was.
- **The equivalent double line.** An equivalent pair is one thing seen from two places, so its line is drawn double: the line is drawn wide in its own ink and dashes, and a core in the colour of the canvas is drawn down its middle (`GraphSceneEdge.equivalent`, `data-ov-equivalent`). It has no route of its own, so it never leaves the line it doubles. Over a tinted frame the core shows the canvas colour, as the halo of a word does. A line that is selected, hovered or picked has thicker rails.
- **Hover cards.** `renderNodeHover` and `renderEdgeHover` give the content of the window's one hover card for a present original and for a connection of its own; nothing is asked before a rest of half a second, or the keyboard's ring staying on the item. A rest on a part that has a tip of its own (a chip, a cut name, the status word) is the tooltip's. A click on a control of the card closes it once the click has been handled, except a control that only unfolds part of the card (`aria-expanded`, such as **Why linked**), which leaves the card open with the focus where the click put it. Under motion (F10) a line that can have a hover card is still revealed along its route and still leaves as a drawn copy: the line is a `use` of the route the pointer hits (`GraphEdgeShape`), so the reveal measures the route and the copy of a leaving line is a path of its own with the line's ink (`graphAnimations.ts`). A card that the ring opened is said once, by its name, through the window's live region (what it holds is never announced as it changes), stays when a click takes the focus from the canvas into it, and, when Escape or an action closes it with the focus inside, gives the focus back to the canvas; the ring that comes back with it does not ask for the card again until the item is left or another is rested on. The host makes the facts of a card and of the inspector once (`core/disclosure.ts`, drawn by `view/Facts.tsx`), so the card says nothing the inspector does not.
- **Findings and signal alerts follow the live status switch.** `graph.liveStatus` is off by default (F9) and gates what is read from the running system: the findings badge, the instant a status began, and the alerts that a pack's `attentionAbove` sets on a signal chip. The host's own chips (restarts, ready, age) and the chips of a pack from recorded facts are drawn with it off. A removal ghost keeps no chip, badge or alert; the inspector keeps its recorded facts.
- **Cards in view.** `onVisibleNodes` names the present originals whose cards are on screen in a live flow at full detail, where a card draws its chips, from the boxes drawn and the pose painted; below full detail it names none, so no signal is asked for a chip that cannot be seen. The runtime's `useGraphSignalDemand` turns them into demand for signals: 256 subjects at most, published 120 ms after the view goes quiet and no later than 250 ms after its first change, no more than once per 250 ms, and nothing while the tab is hidden or the switch is off.
- **A flow always asks the host's chip facts, so it reads again for changes instead of applying them.** `restarts`, `readyReplicas`, `desiredReplicas` and `createdAt` (and `statusSince` with the status) are facts, and a change that the host tells carries identity and change metadata and no fact (`nodeChangesOf`), so a graph that asks for them has no delta to apply. `core/model.ts` reads it again for each change, at most once in `FACTS_GAP_MS` (1.5 s), as it reads a graph that asks for status since F9: the read that answered holds the next, and what came meanwhile is one read when the gap ends. Rejected: a switch for the chips, which would draw the same card differently by a setting for facts that are recorded and cost nothing to hold; and a delta applied with a second read for the facts of the nodes it changed, which is a second path that must agree with the first. **Cost:** one read of the neighbourhood around the centre (at most 250 resources, with the facts) for each 1.5 s in which something near it changed, where a delta cost no read. One such read is in flight at most and a newer ends an older; a quiet graph and a picture of the past are read no more often than before, and rings add none of these facts to what they ask. Not measured on a busy connection: the gap is the bound. The facts follow the pack's own in the 16 names a read may carry, so a read full of a pack's facts leaves them no room.
- **An age is as of the picture, and the status switch gates only what is live.** The age (`createdAt`) is measured from the instant the host certified the read complete up to (`settled`), or the time the person chose, never from the clock: a quiet graph is not older, and a past picture says the age it had. When the host certified no instant and the person chose none, no age is drawn. The instant moves with every read, and the scene of a read that says what the last said is made again for it only while a resource is young enough to say an age, or was made after it and will say one at a later instant (`graphAgesMatter`): a flow whose resources are all over an hour old is not rebuilt, shaped and repainted for an instant that changes nothing it draws. Restarts, ready and age are recorded facts and are drawn with `graph.liveStatus` off; the findings, the instant a status began and a pack's alerts on a signal are of the running system and need it on. A severity text that is not one of the six is dropped and never drawn as another step.
- **A card and the inspector are made once.** `inspectNode` and `inspectEdge` (`core/inspector.ts`, the facts of `core/disclosure.ts`) give both their facts and `view/Facts.tsx` draws both, so a card has no row that the inspector lacks; a test compares the text of the two. The hover functions are one for each model and zone, never for each picture: a new function closes the card that is open, and the window's hover host is drawn outside the page's providers, so the card follows the model itself and says the new picture while it is open. No card is given while two times are compared, since an explanation is of one picture.
- **Why linked is read when it is opened, and answers only for the line itself.** `Explain` chooses a shortest path, not a relationship, so the hop that it answers is taken only when it is the very declaration of the line (type, source, sense, label, start, end and attributes) between the same two resources, for a recorded line that nothing was merged into whose ends are live now (or observed at the instant of a past picture). Anything else says "Explanation unavailable", and the read is never made for a card that stays closed. The last 64 answers of a picture are kept and what is asked is ended with the picture and with the page. A refusal asks what the page may read of the connection again, as any read does, and answers no more for that picture.
- **Live values are asked for by a choice, and the model draws them.** The measure of the toolbar is Off at every start, in no route and in no saved tab, so nothing is asked of a signal until the person chooses; the demand is the live, observed resources of the cards in view, and none when the choice is Off, the page is hidden, or the picture is not a flow of live status. The values come back to the model (`hearValues`), which adds them after a card's own chips in the card, the list, the inspector and the hover card alike, not in a comparison and not on a resource that is not present.

Tested by `GraphCanvas.details.test.tsx` (chips and their words, the six steps, the previews by pointer and keyboard, and the example whose card says what its inspector says), `chipCadence.test.tsx`, `visibleNodes.test.tsx`, `GraphHover.test.tsx`, `FlowCard.test.tsx` (the pip's bound), `geometry.pill.test.ts`, `GraphCanvas.edges.test.tsx` (the double line), the runtime's `chips.test.ts`, `status.test.ts` and `useGraphSignalDemand.test.tsx`, and the host's `inspector.test.ts`, `model.detail.test.ts` (the chips of a flow with their ages, the findings and the gate of the setting, the values, and the lifecycle of the explanations), `explainEdge.test.ts`, `Facts.test.tsx` (Why linked), `GraphDetailLayer.test.tsx` (the card says what the inspector says; the demand is only for cards in view) and `GraphDetailLayer.canvas.test.tsx` (a rest of the pointer on the kit's canvas), `GraphMeasureChoice.test.tsx`, `GraphSignalObserver.test.tsx` and `graphSignalValues.test.ts`.

## Each line has a track of its own, and a detour stays near the frames: decided (ux-routes)

**Two rank lines share a track only if they leave the same resource or reach the same one.** The router took each line round the cards by itself, at one fixed distance, so lines of unrelated resources lay on each other in the aisles between wrapped rows and where one line left a card on the row where another arrived. The picture then stated a connection that does not exist. A pass after the router (`tracks.ts`) sets them apart.

- **The rule has one gap.** In a new drawing no two unrelated lines were found on one track: the sample graphs, and 3,682 random ones. A live update moves no card, so an aisle and those around it can be full. Then two lines stay together until Tidy or a new drawing: 8 of 11,046 updates of the random graphs, none of them in a sample graph.
- **How.** The legs at a card choose first, on its face, then the trunks with the most branches, then edge order. The first keeps its place. The next takes the nearest free one on either side, or on the other side of the card it walks round, where fewer lines cross. A line that ends within 8 units of where another starts on the same track counts as sharing it, since the two read as one. Branches first gave fewer crossings than edge order in most sample drawings and more in none; shortest first and longest first each made one worse.
- **Frames.** A line that gives way keeps 4 units from the border of a frame, and out of its name, with the second line, the count and the status beside it. The leg before or after it, which gets longer, is not held out of a name: 59 lines in 14,728 random drawings reach into one that way. Holding it back was cheap (24 bytes) but left lines with no place, so that one new drawing had two lines on one track again. A step of 6 from a line 8 off a card had put it exactly on the border, which is 14 off the card.
- **Room: 6 units, then 4, then a wider aisle.** An aisle of 20 holds three or four lines. Lines closer than 4 are one band below a zoom of 0.6, and the double line of an equivalent pair is 4 wide by itself. So an aisle that needs less is full: a new drawing and Tidy move what lies beyond it further out, as they do for the rails of a gap, up to twice. A line first looks up to 240 away for a place with 4 units on each side, and only where there is none is the aisle widened. No sample graph needs it. A live update draws the lines 2 to 4 apart instead. **Lines to a pill are the exception, also after Tidy**: its face is 22 high and has room for two lines at most, so lines to pills can stand closer than 4 in any drawing.
- **Tidy again.** The first press settles every sample graph, and a second moves nothing. Of 1,688 drawings (the samples and 400 random graphs, new and after an update, each with ten presses) ten moved again: seven settle at the second press, one at the third, one at the ninth, and one had not after sixty, each press making it 12 units wider. A press widens an aisle at most twice, so one that needs more takes another press. In the last one a line runs past the corner of the card that it leaves and cannot move to either side, so the room that each press opens beyond it is of no use to it.
- **Full and partial routes agree.** The pass reads only the routed lines, the cards and the frames, never the drawing before it. A detour also asked for any card in its way and took the one its index met first, which depended on cards elsewhere; it takes the first along the line now. Six of 1,640 random drawings differed between a partial and a full route before this change, and none does after it.
- **The pointer.** The stroke that a line gives the pointer is 6 px to each side, so those of lines 4 apart overlap and the top one took the pointer. The hover, the hover card and a press take the nearest line now.
- **The price: crossings that were hidden.** A line that lay on another did not cross it. In the 60-node cluster the crossings of all lines go from 943 to 1,015 to the right and from 1,021 to 1,079 down; fourteen pairs that wrap into rows show 7 crossings where they showed none. A crossing at a right angle can be followed, and a shared track cannot. The trust map goes from 9 to 6 to the right.

**A detour passes what it goes round by at most 120 units, about two rows of cards.** A card near one end of a long curve put the curve's controls thousands of units away. Such a line now leaves both ends more steeply, which goes round the same card from nearer, and passes behind a card if that does not reach either. **A few reference lines that went far round now pass behind a card**: 1 of 114 in the 60-node cluster down, 2 and 1 of 475 in the 250-node cluster (right, down), 4 and 2 of 887 in the 4,096-member release. More came out from behind one, so fewer or as many lines are behind a card in each of these drawings. **Fit holds the painted curve, not its controls.** The 250-node cluster to the right opens at a zoom of 0.187 instead of 0.091, the zoom its frames alone would give.

**Not covered.** Curves (references and placement) may still run beside each other for a way. They have no tracks, and at 250 nodes there are more of them than places on the faces they share.

**Rejected: widening an aisle only if fewer lines are short of room then.** Every one of the 1,688 drawings settled at the first press of Tidy. But a crowded new drawing kept two lines closer than 4 that a second widening sets apart.

**Rejected: keeping groups of lines between updates.** Lines whose tracks never look at each other can be kept until one of them changes. It was built and gave the same drawings, and was taken out: at 1,000 nodes the update cost 5% less to the right and 28% less down, at 250 nodes nothing, for 0.9 kB. The lines of one cluster are nearly all one group. **Also rejected: aisles in the packer of the rails** (`rails.ts`). It runs before any line has gone round a card, because its answer decides where the gaps are, so it does not know the aisles.

**Decided by the owner on 2026-12-22**, with the size: 25.7 kB added, 22.8 before it, in a budget raised to [26 kB](#the-engines-size-budget-is-26-kb-decided-f13-follow-up). The layout also takes longer, in the worker when there is one and on the page's thread when there is not ([budgets](budgets.md#lines-on-tracks-of-their-own-ux-routes)).

## Size cap of an environment: proposed

**Rule.** An environment may have a cap in bytes (`Maintenance.SetCap`). When a commit leaves the environment holding more than its cap, the oldest
history of that environment expires first, in bounded steps, and stops at the first step that fits. A write is never refused, held back or dropped
for the cap.

- **What counts.** The recorded graph of the environment: versions and their details, relationships, keys and the identities of resources, by the
  implementation's own measure (`EnvironmentUsage.UsedBytes`). Action runs have a journal and an age of their own, and the coverage of populations is
  kept by expiry, so neither counts.
- **What never goes.** Live state: current versions, current relationships and keys, and coverage. An environment whose live state alone is over its cap
  stays over it and says so (`EnvironmentUsage.OverCap`).
- **Other environments** are never touched by a cap, and by nothing for size: the host's own trim of the whole store, which read `Usage` and asked `Expire` for one horizon
  that reached every environment, is retired (PR 3 of the phase), and the host asks `Expire` for the horizon of the retention alone, which is by age.
- **What the host does.** It passes the person's size limit on as the cap of each environment it names to the history, when it first names it and when the limit changes
  (`GraphIngest.capEnvironment`), and measures and expires nothing for size. The limit is therefore per environment, and the window is told what an environment holds against
  it (`graphquery.Info.Size`), to the person's own window alone: the size of an environment counts what is recorded of populations that a caller's reach may leave out.
- **What readers see.** The history start of the environment moves to the horizon of the expiry before anything is deleted, so a read never sees a
  half-expired past, and a read that reaches before it says so (`Coverage.BeforeHistoryStart`).
- **Telling.** An expiry that a cap made is an `EventCommitted` whose `Overflow` names the environment, with the instant it took effect in `At`.
- **Where it lives.** The cap is kept with the history, as the horizon is, and survives `Close` and the opening of the history again. Usage against the cap
  is in `Info.Environments`, and not in the bound `Usage`, so the Wails bindings do not change. `Info.Environments` has the reach rule that
  `Info.Horizons` has: an environment under a clear is in neither, and the host tells a connection the entry of an environment only while the connection reaches
  a population of it.

Why this rule: refusing writes would make a history that stops recording when it is most used, and deleting live state would make a read lie. Oldest
first matches how the person reads history, and it is what a retention setting already does by age.

Tested by the sentences that begin `cap:` (`graphhistorytest/kit_cap.go`, and `kit_reopen.go` for the cap across a reopen), by `maintenance: a clear hides` for
`Info.Environments`, and by the mutations `mutCap*` and `mutClearListsUsage`. The host's side is tested by `TestTheCapPathOverTheReferenceHistory`
(`backend/pkg/plugin/resource/graph_history_cap_proof_test.go`), which drives the host's ingest and hub over a history through `proveTheCapPath`, so that a provider that a build links
runs the same proof from a test file of its own in the package `resource`.

## `LinkVia` names one key, and the second key of a pair: decided (G5b)

**Rule.** `Link.Via` is `LinkVia{Kind, Value, Rule, Strength, With}`: the key kind and value that joined the two ends of a link that a rule of keys made, the rule that
made it and its strength, and, for a link that a rule of a pair made, the second key as `With *LinkKey{Kind, Value}`. `With` is nil on every link that one key made and on an edge
that a resource declared. The envelope of a statement says the same optional member, `via.with`, and the host reads its two members by their names as it reads every other
(`graphhistory.EnvelopeKey`, `statementKey`).

**Why.** A rule that joins a reference to a holder rests on one value that both ends carry, so the evidence of such a link is that value and the rule. A rule of a pair rests on
two keys, and a link that names only one of them would tell a person less than the history knew. `With` is an optional second member, so that a caller that reads `Kind` and `Value`
goes on reading the first key and ignores the field, and a Wails binding gains an optional member and nothing else changes.

Tested by `rules: a pair of kinds links two resources only where both kinds match, and says the second key`, with `mutPairNoSecondKey` and, for the envelope, `mutStatementLinkNoVia`; the
exact names of the envelope by `TestEveryMemberTheHostReadsIsHeldToItsSpellingWhereverItStands`.

## Rules that join holders and pairs, and what marks and bounds their links: decided (G5b)

**Rule.** `KeyLinkRule.Join` is required and is one of three. `reference` is the join that the seam had: a reference to the holders of its value. `holders` says that two resources that
hold one value of an exclusive kind are one thing seen from two places: the link is of the relationship the rule names (`same_resource` is the vocabulary's word), reads both ways,
is held by the resource whose reference sorts first and is returned once. `pair` says that two resources that hold the same value of each of two kinds, `Kind` and `With`, are one
thing: the link exists only where both match, lasts while the four keys are held together and says the second key in `LinkVia.With`. A rule of holders or of a pair reads both ways
(`SenseSymmetric` is required). No link is ever made between a resource and itself, and no link is ever written.

**Which kinds are exclusive.** The history knows a kind as text, and a kind is exclusive or shared by the host's table. A rule of holders names the other exclusive kinds, `Agree`, that
two holders of a value are compared on, so that the history needs no table. A set of rules is refused when it makes a kind both exclusive (the kind of a rule of holders, or a kind it
compares on) and shared (a kind of a pair, which many resources hold a value of): that is how a rule of holders on a shared kind is refused by what the seam knows.

**Conflict.** When two holders of one value disagree on another exclusive kind of `Agree` (each holds a value of it and they share none), the link of the pair says `Conflict`, and
neither resource is hidden. It is judged with the keys that the two held when the link began, so that it is a property of the link and not of the read: it is the same in a
neighbourhood, a path, the changes and the diff that tell the link, and a key that begins later marks no link that was made before it. Only a rule of holders marks a conflict.

**The cap.** A reference joins at most `MaxLinksPerReference` (8) holders. The holders it joins are the first in the order of their references, among those that the read may see and that held the
value at the instant of the read, so that the same read returns the same holders and what lies outside the allow list never changes the cut. The read says how many it left out (`LinkCut{Rule,
Count}`, summed by rule over the references that it followed) and names `CauseFanOut`. The reverse side is not capped: a resource that holds a value is linked to every resource that refers to it,
as far as the bounds of the read allow, which is how the holder that the cap leaves out of one resource is still reached from itself, and a page of the changes around it holds all of them once, in an order
that does not move. A reference is counted only when the read follows it: a resource at the last level of a walk, which a walk looks at to see whether the depth cut it, tells no cut. A path, the neighbourhoods
that scope a window and a statement follow the cap as a neighbourhood does, and say it (`LinkCuts` of each result, and `fanOut` in the meta of a statement: it was `fan_out` before envelope version 3). The links between two resources that a window already holds are
not cut: the cap bounds what a walk reaches, and a window reads what happened between the resources that the walks reached.

**What lies beyond the allow list.** `NeighbourhoodQuery.Beyond`, with `Links`, asks for the links that keys made between a resource of the walk and one that the list leaves out. Each is a
`BeyondLink`: the resource of the walk, the relationship, the sense, whether the resource of the walk holds the link, the kind of the key and the rule that joined the two, the strength, and the
environment and the type of the far end, and nothing else: no name, no value, no second key. The far end is not a node and no link of the answer names it. A relationship that a resource declared to such a resource is never one, and a read that does not ask never meets
it: its answer is the same whether the resource exists or not. The hub turns each into a stub, and names the plugin from the environment (G5b-8). Only a neighbourhood has it: a path cannot end at, or cross, a
resource that the caller may not read; and a window or a diff that told when a link to such a resource opened would tell when it changed, which the caller may not know. A stub is a state, and the Relationships section reads the state.

**Dangling.** `Coverage.Dangling` counts, by kind, the references of the resources of a neighbourhood that crosses links that a rule joins and that no resource the read may see holds the value of at
the instant. It names no value and no resource. A holder that lies outside the list counts as none, unless the read asked to be told of what lies beyond it, as a resource that does not exist does not. A reference of a
kind that no rule joins is not counted: it is a reference that no rule can match, which is a different fault.

**Values are compared byte for byte.** A value that the host sends as a keyed hash of a sensitive value joins as any other, and two values that differ in case or in a space are two values.

Tested by the sentences `rules: two resources that hold one value of an exclusive kind are one thing ...`, `rules: a pair of kinds links two resources only where both kinds match ...`, `rules: two holders of one
value that disagree on another exclusive key are marked ...`, `rules: a reference joins at most eight holders ...`, `reach: a link to what lies outside the list is told only when asked ...`, `coverage: a reference to a value that
nothing holds is counted by kind ...`, `keys: a resource carries at most the bound ...`, `keys: a link writes no key ...` and `keys: a value is compared byte for byte ...`, each with the mutations of the table of the kit that break it
(`mutHolders...`, `mutPair...`, `mutConflict...`, `mutFanOut...`, `mutBeyond...`, `mutDangling...`, `mutKeysUnbounded`, `mutKeysFoldValues`); the validation of the rules by `TestARuleJoinsReferencesHoldersOrAPairAndSaysWhatItNeedsOfEach`.

## `Harness.Reopen` is optional: proposed

**Rule.** `graphhistorytest.Harness.Reopen` closes the history it is given and opens the same one again. Only the two sentences that ask whether the rules that join keys
and the caps of environments are kept with the history across `Close` call it (`rules: the rules that join keys are kept ...`, `cap: the cap of an environment is kept ...`). A harness
may leave it nil: every other sentence runs, and the two that need it fail with a message that names it, as the sentence that needs `Harness.Hold` does.

**Why optional.** A history whose files cannot be opened again from a test, or one that is a double of a store that is not on disk, can still run every other sentence, so
the hook is no cost to the host's test doubles, which embed a `Backend` and never ask whether it keeps what it was given. It is not skipped when it is absent: a sentence
that was not run has not passed, so a history that cannot be reopened has not shown that it keeps its rules and its caps.

Tested by `TestAHistoryThatCannotBeOpenedAgainFailsTheSentencesThatNeedToOpenIt` and by the mutations `mutRulesForgottenOnReopen` and `mutCapForgottenOnReopen`.

## `Harness.Drain` is optional: proposed

**Rule.** `graphhistorytest.Harness.Drain` blocks until the sink has told the handler of every commit that it has made. The kit flushes the sink and calls it wherever a sentence must
know that the events of what it did before have come, or that one has not: no outcome of a sentence depends on how long a sink takes. A harness may leave it nil, and the kit then waits
for silence instead, until no event has come for `Quiet`, measured from the last event that came, which must be longer than the longest that the sink delays an event by.

**Why.** A fixed wait for the absence of an event is a clock deciding a test. A sink that throttles its notices fails a wait that is shorter than the throttle, because the events of what was
done before come after the mark that the sentence took, and a sink that tells an event that it must not tell passes one, because the event comes after the wait. The reference implements
`Drain` exactly, by counting what it owes its handler, so that its own tests wait for nothing. It stays optional because a sink that cannot say that it is drained can still run every sentence,
at the cost of a time that it must set.

Tested by `TestDrainWaitsForWhatIsOwedAndNoLonger` and `TestSilenceIsMeasuredFromTheLastEvent`, and by every sentence that waits for an event not to come.

## The statement language names no environment

**Rule.** No word of the statement language is the handle of an environment, and a statement does not select one. The allow list of a call is the one thing that selects an environment: the host narrows it to the
connection that the call names, so a window selects an environment by the connection of its request and by nothing the person writes. Owned by G4, which writes the language.

- **No `env` anywhere.** A statement that writes `env` as a property of a node (in a pattern, a condition, a projection or an ordering), as a key of a pattern or of a map it passes, as an option or an argument of a
  procedure, or as a column that a procedure yields, is `ErrInvalid` with a diagnostic whose place is that word and no more. A parameter named `env`, and the text `'env'`, are names and texts like any other.
- **No handle in an answer.** No column, cell, line of a plan or notice of an answer holds the handle of an environment. The references of the graph and the populations that were not observed name theirs in `env`, as the
  envelope says, and the hub writes the connection in its place (envelope version 3 drops them from the window's form). `meta.notices` is always empty: `StatementResult.Validate` refuses an answer that holds one.
- **A node that a pattern names is one resource.** A node that gives its type, its scope and its name names one resource. When the allow list holds that resource in more than one environment the statement is refused
  (the implementation's own code, `AMBIGUOUS_ENDPOINT` in the reference), with a diagnostic whose place is the node, because it does not say which one it means. A call names one by narrowing its allow list to one connection.
  A node that is named in part names no resource and reads every one of the list that it matches. A plan reads nothing of the history, and so is never refused for this. It keeps the bounds of the plan true: a named
  start is one anchor.
- **A refusal says where.** `Diagnostic` carries `Code` (at most 32 characters, `A` to `Z` and `_`, opaque to the host), the place of the fault from its beginning (`Line`, `Column`) to just past its end (`EndLine`,
  `EndColumn`), counted in code points from one, and a message. The hub keeps a diagnostic only when its message is text for a person, its code is a token and its place lies in the statement that was sent, with the end
  not before the beginning (`Diagnostic.PlaceIn`).
- **Whole populations.** A statement may project a resource as a scalar or count it without naming it in the result. The hub refuses to plan or run a statement if the grant reads
  only some members of any population in its reach. This decision depends on the grant, not on which members exist.
- **The guard.** The hub rejects a whole text in a reserved environment handle form (`INTERNAL`), including aliases, cells, labels, attributes and relationship text.
  The reference reserves `env-ref-` followed by decimal digits. The history provider uses lowercase UUID-shaped handles with `f` in the version position and `8`, `9`, `a` or `b` in the variant position.
  These forms are rejected whether or not they were issued. Checking issued reference handles would let a caller detect a hidden environment that changed the numbering.
  A resource ID or `elementId` can be a UUIDv7. Only a legacy provider still using UUIDv7 for environments reserves that entire older namespace for the call.
  For other opaque issuers, the hub also checks exact matches to handles in the call's own reach, never the inventory of hidden environments.

**Why.** The rule that stood here let a statement read `env` as an opaque value, and held the cells of a row to that by masking: the handle of the reach became the connection, every other became the empty text. A string
that an expression builds from a handle, joined to another text or cut, is none the hub can know, so the masking could not be complete, and a window that wrote a handle into its statement as a literal could tell the empty
text from the literal. With no word of the language that gives a handle out, no row of a history that keeps to the seam holds one: handles are random, no expression builds one, and the guard protects against the fault of
a history alone. The place of every refusal, the code and the end, is what an editor needs to underline the fault and offer a fix, and asks the implementation for what it knows already.

Tested by the sentences `statement: the language names no environment`, `statement: no column, cell, line of a plan or notice`, `statement: a node that a pattern names is one resource` and `statement: a refusal says
what is wrong and where`, each with the mutations that break it (`mutStatementReadsEnvironment`, `mutStatementRowNamesEnvironment`, `mutStatementAmbiguityIgnored`, `mutRefusalNoPlace` and the others of the table of the
kit); in the hub by `TestStatementCellsRejectReservedHandles`, `TestStatementReservedTextIsIndependentOfEnvironmentNumbering`, `TestStatementRequiresWholePopulationsBeforePlanning` and `TestARefusalIsAnsweredWithItsCodeAndItsPlaceWhenTheyAreWhatTheSeamSays`.

## The host environment and its writers

The host records what it knows of itself in one environment of its own, `omniview`, through one writer for each type (`backend/pkg/hostgraph`). The first writer records
the connections. Decided here, in the order a reader meets them:

- **Identity.** One strong, exclusive fingerprint, `{omniview, host}`: the history names the environment once and recognises it in every run. It is given the size cap of
  every environment before anything is written into it, and it follows the history switch, the clearing of a history and the requests of the history to list again as
  every other environment does. A history that does not hold the environment when its cap is given (it is being cleared) is written nothing: the pass ends, the handle is
  forgotten and the environment is named again after a wait or at the next wake, so that no frame goes into an environment that has no cap.
- **One pattern for every writer.** A writer is a name (the type of its populations, under `omniview/`), a sensitivity and a source that lists its members, one listing for
  each scope it has something to say of, each with a fate: *listed* (the members are all there is: a complete snapshot), *ended* (the scope is over: a complete listing of
  nothing, then the observation stops) or *unvouched* (the writer cannot say: nothing is written, the observation stops, the members stay as last seen). The host resets what
  it wrote when it stops and holds a sensitive writer to identity, keys and relationships (no label, no attribute). A wake names a topic in the writer's words, so that a
  change of one plugin's connections lists that plugin's scopes and no other. What ends is withdrawn before what replaces it is published, whatever order a writer names the
  scopes in, so that a scope is never observed together with the one that displaces it and no bound is exceeded for a moment. A writer forgets a scope when it ends it, so the host
  owes the history the closing of each scope a writer ended until the history has taken it: a refused listing, a reset or a forgotten environment does not lose it.
  `omniview/credential`, `omniview/issuer` and `omniview/finding` copy it; the package doc says how.
- **A population for each connection.** A connection is named `<plugin>/<connection id>` in the scope `connection=<id>&plugin=<plugin>`, with the plugin and the name a person
  sees as labels. What a caller may read of the host is decided by the reach, and the reach is decided for populations, so a population for each plugin could not stop the
  reading of one connection's node: each connection is a population of its own, and the host says at every call which of them are readable now.
- **The rule of the history of a connection, and the host's node of it.** A connection whose recording the person turns off keeps what the history recorded of it until the
  person clears it, and nobody reads it meanwhile (`access.WithRecording`; the clear list keeps the connection). The node of a connection in the host environment follows the
  same rule, and the fix for the reading is the same, on the read side: `ObserveHost` asks the person's switch at each call and leaves the connection's population out of the
  reach at once, before any writer lists again, so that the node, its keys, its closed state and its history (`IncludeRemoved`, `At`, `History`) are read by no call. The node
  is also closed at the next listing, so that retention ages it out, because no person-facing choice clears the host environment yet; the history keeps what it recorded
  until then. It is recorded again, as a node of a new listing, when the switch is turned on again. A read is as old as its reach, for a connection's own history and for the
  host's node alike: the reach of a call is computed once, when the call begins, and the hub asks the person's switch again at the start of the next call and not before it
  delivers; a switch turned off while a call is in flight does not recall what that call was already allowed to read. No re-check was built at delivery for the host alone, and
  the hub has none for a connection.
- **A plugin that stops, and one that is uninstalled.** A plugin that stops or restarts is not vouched for: its connections' populations are reset as stopped, no node is
  closed and nobody reads them until the plugin lists again. A plugin that is uninstalled or renamed (`OnPluginUninstalled`) has no connections: the host records a complete
  listing of nothing for each of its connections' populations, so that no node of it stays live. That removal is held until the writer takes it: a plugin that comes back and lists
  before then cancels nothing, and what it held is closed and what it lists now is new.
- **A run after a run.** The history keeps live state for good, expiry never deletes it, and a run of the host forgets what it listed: a node that an earlier run recorded and no run
  lists any more would stay live for ever, and the person cannot clear `omniview`. The host therefore reads back, once in each run and before it lists anything, the live scopes of
  each type from the history, through the seam's own read (`Gate.Live`, `Writer.Remembers`), and the connection writer ends a remembered scope whose plugin runs and no longer lists
  it (a connection that was deleted, or that the person no longer records) and one whose plugin is not installed (uninstalled or renamed while the host was not running). A plugin
  that does not run is closed only once the plugin system has said which plugins are installed (`GraphIngest.PluginsInstalled`, told by the bootstrap when they have initialized):
  a plugin that has not started is not a plugin that is gone.
- **What is written, and how often.** A listing that holds what the history was last given is no write and no version: the host keeps a digest of what each scope was last given,
  dropped with the state at a reset, a forgotten environment and a request of the history to list again. An owner, which is a plugin for its connections, writes at most
  `ChangesPerInterval` (128) updates of scopes that exist in each `ChangeInterval` (ten minutes) on the ingest's clock, so that the churn of one plugin cannot age out the history of
  the others in the cap they share; the latest listing of the rest is written when the interval ends, through one wait that exists only while something waits. A scope that is new, and
  one that ends, are never held back: they are what is read.
- **What the registry hears.** The registry of watches wakes a watch only for populations it indexed, so a watch of the host environment would never hear of a connection recorded
  for the first time. The host tells the gate once for what a pass or a reset changed in what it observes (`Gate.Observing`), and the ingest tells the registry that the reach of
  the host key changed (`ReachChanged`), as it does when the switches or a clearing change.
- **Bounds.** At most 128 connections of one plugin and 256 in all (`MaxPerPlugin`, `MaxRecorded`). Who is inside is decided from every plugin that runs, in the order of the
  plugin and then of the connection, and never by who listed first: a plugin that lists later takes the places of the plugins after it, and a plugin that lists fewer gives
  its places to the connections that were cut, whatever the topic of the call. A connection beyond a bound has no node and no population, so no listing is ever cut and
  recorded as complete; the writer counts what it leaves out as it stands (`Marks.OverCap`) and the host adds the members the history could not hold (`Marks.Invalid`), for
  the status to show (`GraphIngest.HostMarks`). Only the plugin whose list changed is rebuilt (the others only for what the bounds move), and no more of a plugin's list than the
  bound is built: the first by identifier.
- **Keys from the catalog; a sensitive kind as a keyed hash.** The keys that identify what a connection reaches are the `ConnectionKeys` of the catalog its plugin sends, written as
  their kinds write them (SDK v0.46.0, `link.Validate`), and held by the connection as identity keys. A key of a sensitive kind is stored as the keyed hash that the installation's
  hasher makes of the written value (`internal/keyhash`, over the key custody), the one the keys of the connection's resources are stored with, so the two compare. Which kinds are sensitive is not
  decided here: the one policy (`GraphKeyPolicy`) that the ingest and the live walk take says it for the keys of a connection too, so that the node of a connection and the resources that hold
  the same value hold the same hash. A key the host cannot hash (no hasher, or the custody has no key now, or it did not answer within the bound) is left out, never sent plain, and counted
  (`Marks.Withheld`). They come from the plan the connection was last decided from, so they exist while it is connected, and a plan made while the custody had no key keeps its count until the
  connection plans again. A declaration the SDK refuses names no key and is logged by class; the connection is recorded all the same.
- **The reach.** The host's own source is named `omniview` and `host` and read by the host's own loops and by the windows the host created itself (`access.WithHostWindows`, the
  realm's `HostWindow`): the rule row is `readsHost` in `backend/pkg/access/rules.go`, narrowed to those windows in `Reach`. A plugin, an agent, an automation, a page of a browser
  and a session of the audit gateway never read it, and a target that names it is `NotPermitted` for them, with a reach identical to one without it. The person's switch of a
  connection does not apply to the source as a whole and the bound on connections does not count it. A call that names no target reads it last, and is told of it only when it
  reads something. It goes through the walk a connection goes through (the union and its bound, the order), with three differences that follow from its being no plugin: it has no
  per-connection deadline and no backoff, because it waits on nothing a plugin does, and it is asked with the context of the call whole; it is not counted in the share of the
  deadline that each connection's catalog is given; and an admitted watch of every connection reads it by the rule of the caller's kind, because the boundary admits connections of
  plugins and the host's own source is none. `Permits`, `Reach` and `ExpandedWatch` take their rule from one narrowing, so that they agree. Its types carry the authority `host`, which
  an address needs and no connection assigns. The switches of the person are read once for a reach and answer for
  every connection of it from that one reading (`GraphHistorySwitches`), and once for each call of the writers' source: no cache outlives the call.
- **Known gap.** Until plugin UI calls are tagged (permissions phase), plugin UI in the main window can read the host environment as the window can: its calls arrive as the
  window it runs in, so it can enumerate the recorded connections of every plugin (their identifiers, display names and keys) as the window can.
- **Not done here.** No person-facing choice clears this environment yet: the list of histories a person clears is by connection, and the writers stop and record again when
  an environment is cleared (`stopRecordingIn`, `Gate.Clearing`). Clearing a connection's history does not clear its node in the host environment: the seam clears an environment
  (`Maintenance.Clear`) and no population, so the closed node of a connection ages out with retention, and a population-level clear in the seam is what clearing one would take.
  No stub is made for a caller that may not read a connection node: the join is the hub's, in PR 7. No edge is written between host nodes: credentials and issuers are the links
  plan's L6.

## Recorded facts and counts: decided (G4)

**Projection.** A name selects a top-level fact of the state returned, not a path and not its latest live value.
`Neighbourhood`, `Find` and `Linked` return no facts by default. `History` already returns the recorded projection:
naming facts narrows each version independently. A request names at most 16 facts. A fact not held has no member,
not a null. The host sends no facts for a sensitive type. The history needs neither a type catalog nor a sensitivity rule.

**Count before listing.** A neighbourhood stops at 250 nodes and cannot answer how many matches there are.
`Count` reads each distinct requested population at a single instant in request order. Omit exact zeros but
report unobserved populations even with no row. The empty scope covers every scope of that environment and type.
No population outside `Allow` contributes a resource or a name. Only
the host knows why a type could not be listed. `History` in count mode counts versions overlapping its window,
including one that began earlier and was still current. Neither a page size nor a projection narrows that count.

**Walks.** `Tally` counts a reached resource once, not once per path. The shortest approach determines its group;
down wins a tie, as in a neighbourhood. Compare a fact's recorded JSON bytes, so `1` and `1.0` differ, and
`null` differs from a missing fact. Both walks count unresolved neighbours, which have no facts. Only found
roots and counted neighbours contribute to coverage. A tally without a root state at the instant is not found.
`Linked` takes one snapshot for up to 50 roots. Each root has an independent list (10 by default, at most 100)
with one stored edge per neighbour, and a count before the list limit. Answer in input order without echoing
the roots: a root outside reach and a missing root have the same empty answer, never a batch error.

**Bounds.** Apply reach before any filter can consume a place or contribute to a count. Population, version and
plain first-hop counts have a result bound of 50,000. A deeper walk or grouping by fact needs node reads, so
its bound is 1,000. `Count`, `Tally` and `Linked` each examine at most 100,000 steps across the read, including
candidates rejected by filters. A further match or unfinished work sets `AtLeast` and the scan cut, even for
a lower bound of zero. Groups of a cut tally are lower bounds over the same counted prefix. No new read joins
keys or asks about resources outside reach.

Tested by `graphhistorytest`'s `attributes:`, `history: a count`, `count:`, `tally:`, `linked:`, `reach: a count`
and `bounds: counts` sentences and the mutations for each. The batch sentence also checks the reference's read counter.

## Paths, explanations, diffs and finds by filter in the hub: decided (G4)

**Paths.** `Hub.Path` and `Hub.Explain` read two resources of one connection: both targets name the same plugin and the same connection, and a request that names two connections is refused before the host is asked
anything. A second connection would be one that the service has not admitted as a direct read and the reach has not probed within a deadline of its own, and what joins resources of two plugins is a link, which is G5b's. The call is
opened for the connection alone, so what the caller may read of it is computed, and the connection admitted, before either resource is looked at; each resource is then named in the history's
terms through the reach. `Path` answers a resource that the reach cannot name as every read answers the root of a type or a scope that the connection does not read. The seam is asked with `Links: false`, and its answer
is held to the request: the chain begins at the first resource and ends at the second, crosses at most the hops asked, crosses each relationship in the direction asked and only the relationships named, visits no
resource twice and holds no link that keys made. The truncation is the seam's: a chain that is not found is not shown not to exist unless the truncation is empty.

**Explanations.** `Explain` is a path of at most `hops` (one when none is named) with the direction `any`, and gives a reason when the two are not related. `outOfReach`: a resource that the caller may not read, one of a type or
a scope that the connection does not read, and one that was never recorded are one answer. Its page is made from the reach alone and never from what the history said, so the two are the same bytes and an explanation is no
way to learn what exists. `notRecorded`: the connection is not reading the type of one of them just now, or the coverage of the search says that a population it rests on was not observed at the instant or that the instant
lies before the history starts. `unrelated`: both were observed and the search found no chain; its truncation says when a longer chain may exist. A connection that the caller may not read, or that is not open, is refused as for
every read. The reasons for keys, and a chain that crosses links, are G5b's.

**Diffs.** `Hub.Diff` answers with the type of `Changes` and no cursor: its entries are the seam's net difference, at most `MaxChangeEntries`, and the truncation says when more were left out. The answer is held to the
request: every entry lies after `From` and, when `To` is named, no later than it; the depth of every entry is within the walk (no further up than `Up`, no further down than `Down`); a resource is added, removed or
modified and a relationship is added or removed; no entry is a link that keys made; and the history counts none of them. The answer carries the runs of the actions recorded between the two instants (see "Changes carry the runs
of actions" below).

**Depth.** Every entry of changes, of a diff and of a watch's delta carries `depth`: how far its resource (the nearer end of an edge) is from the resource of the read, as `Node.depth` says it of a node. It is zero in a feed.

**Find by filter.** A find that names labels, a key or a name needs no type. The history reads every environment that the reach holds in one read, in order of environment, type, scope and name, so the cursor of a page is the
history's own, sealed for the caller and bound to the whole request (the labels in the order of their keys), and is never the cursor of a find of a type alone. A type that the caller may read none of is not found, before the
history is asked. A key is checked for its form and no kind is looked up: the catalog of kinds is G5b's. The answer is held to the request: a resource of another type or scope, with another name, or whose name does not
begin with the prefix, a page of more than its limit and the cursor it was asked from each fail the call.

## Changes carry the runs of actions, in one order: decided (G4)

**One order.** A read of changes returns the changes of resources and the runs of the actions that touched them as lists of one page, and
a page is a stretch of one order: the instant of each entry, with the instant a run was recorded at (`ActionRun.Recorded`) and not the host's time
of finishing, so that the feeds are in one clock. At one instant the history's cursor order determines the page of resource and relationship changes;
runs follow them in identifier order. The changes of relationships are those that resources declare and, for a window that follows links, those that keys make (the changes of the
keys themselves are never told). Every entry of a page comes before every entry of the page after it, so a window read to its last page holds each entry once.

**Main's page, and the runs beside it.** The changes around a resource are read through the page that every read of changes is made through (`call.changePage`), unchanged: admission before any
cap, count or page (the walk of `changeScope`, in which a refused resource is never a bridge), the links that keys make for a window or the host, the check of the depth of every entry against the walk, and a page filled to its limit
with a look ahead for a visible successor. The window adds the runs to that page and changes nothing of how it is made. A read of populations reads the feed of the history and checks it, and follows no links: a request that names
`links`, a resource, a depth or a relationship with its connections is refused. A window of the host that names no connection reads the connections its own window may read, as a watch does.

**How a page is cut.** The hub reads a page of each feed and keeps of them what both are complete for, counting the entries the caller is told of and no others. A change at the instant of the last change
of its page may be followed by others at that instant, which come before every run of it, so the runs of a page are those before that instant;
when the feed of runs has more than its page, the changes are those up to the instant of its last run. What is not kept is read again by the
page that follows, from the cursor the feed was read from, with a limit of just what was kept, so that the history's own cursor is the one that goes on: the hub makes
none of its own and never asks a feed for a place in the middle of its page. A page holds at most `Limit` changes and at most `min(Limit, MaxActionRuns)` runs. A page of runs alone has no changes
to say what they cover: its coverage is that of no changes, and a window that follows links says what it left out only on the pages that read changes.

**One end.** A window with no end of its own is fixed by its first page at the instant the history says its changes for what the caller may read are
complete up to, and the cursor carries it, so that both feeds read the same window and what is recorded while the pages are read
is in the window that follows. Every page says that end as its `settled`, or an earlier instant if a feed that it read says one: the window that follows begins at it, whichever page it is told by. A window with an end of
its own says what its feeds say.

**One cursor.** The cursor holds the position of both feeds and the end, sealed for the caller and the request (its form, what it is of, the links it follows and its window, and not the size of a page), and the signature of the reach the window
began under, widened as the read is to the connections that bear keys: a window that goes on under another reach is told that the connection changed (`RESET_REQUIRED`). The two cursors of the history are one for the caller; the
end that a window of links used to carry in front of the history's cursor is in the position.

**What the runs are of.** A run of a read around a resource is one that touched a resource of its neighbourhood that the caller is told of, as the history reads the neighbourhood for the changes (as it was at the
start of the window and at its end); it is told with its links to those resources alone, and a run left with none is not told. The members of a window that follows links are those that the walk of its changes admits, so that a refused resource is no member and
no bridge, and what lies behind it is not reached; the history is asked for the runs of the populations of the members alone, so that its cursor is the same with and without a resource that the caller may not read. The page of runs is
filled as the page of changes is: each refill asks for at most the room that is left, and a cursor is promised only when a visible run follows. The reach decides before any of it: the history is never asked for a population the caller may
not read. Only a person at a window of the host is told the whole of a run.

**Diff.** A diff carries the first `MaxActionRuns` of the runs recorded after its earlier instant and up to its later (an open end is the instant its answer is complete up to) that touched the resource or a neighbour it has at
either instant, over the edges that resources declare, oldest first; the truncation says `rows` when more were left out. It has no cursor.

Tested by `TestAWindowOfChangesAndRunsPagesEachOnceAndInOrderWhateverThePageSize`, `TestChangesComeBeforeRunsAtOneInstantWhateverThePageSize` (runs and changes at one
instant, with a page that ends among the changes), `TestAtOneInstantTheChangesOfResourcesComeBeforeTheLinksThatKeysMakeAndTheRunsComeLast`, `TestTheEndOfAWindowIsFixedByItsFirstPage`,
`TestTheRunsOfAWindowThatFollowsLinksAreThoseOfTheResourcesItTellsOf`, `TestAHiddenResourceAndTheRunsThatTouchItChangeNothingOfAWindowThatFollowsLinks` (the same answer with and without a refused bridge and the runs that touch
what is behind it), `TestACursorOfAWindowThatFollowsLinksGoesNowhereElse`, `TestADiffCarriesTheRunsOfItsWindowThatTouchedItsNeighbourhood`, `TestAWindowOfPopulationsThatNamesNoConnectionIsHeldToWhatItsWindowMayRead` and the lies of `windowLies`.

## A statement is explained first and run within the budget of its caller: decided (G4)

**One path.** Every statement a window, the host or an agent sends is explained before it is run: the hub asks the history for the plan of the text (`StatementQuery.Explain`), which reads nothing of the history and says what the
plan may cost, and only a plan that fits the budget of the caller is run. A request that asks to explain is answered with that plan, whatever it costs, and makes no second call. The history's plan cache makes the compilation of the run a hit, and a person's window pays
the same two calls as a guest does: there is no second path to keep right. The cost is the history's, from the text and the bounds of the request (`StatementCost`: rounds, operations, anchors, rows), the same for the plan and the run, never of the data. It says nothing of
time: the numbers of a budget are set by measuring how long the most expensive plan that fits runs (`docs/graph/budgets.md`).

**Budgets, by kind** (`limits.go`, `statement_budget.go`). The host and the person's own window (a window of the host that the transport authenticated for the call) have `unbounded: true`: only the history's own ceilings apply.
Otherwise each number is a limit, including zero. An agent and every window that is not the person's own (a remote audit session, the page of a browser) have the
guest budget, `GuestStatementBudget`. A plugin, the UI of a plugin and an automation run no statement: they are refused `FORBIDDEN` before the reach is computed and before the history is asked anything, in the same words whatever they name. The hub decides all of it from the principal and
the call. The service passes nothing, and no option widens it: a caller cannot ask for a larger budget.

**What is said.** A run over the budget in any one of the four numbers is `RESOURCE_LIMIT` in the hub's fixed words, which carry no number; the caller asks for the plan to see each number against its limit. `StatementResult` carries `cost` and `budget` on every answer, a refusal with a
diagnostic included (cost zero: it has no plan), so that a window draws each dimension against its limit from an explain, and an agent compares the two before it runs. A request that names no rows asks for the default of a request, 1,000, which is more rows than the guest budget runs: a guest names the rows it wants,
so that the cost of a request is a function of its text and its bounds, and never of who asks.

**The history is not trusted to cost.** A plan may cost nothing, but a negative cost is the history's fault (`INTERNAL`). A run that exceeds the admitted plan in any number, including the actual rows returned, is the history's fault too.
A cheaper run still reports the admitted cost. A plan over budget is not run: the history is asked for the plan and for nothing else (`TestAStatementOverTheBudgetOfItsCallerIsRefusedBeforeItRuns`).

Tested by `TestAStatementIsExplainedFirstAndRunsOnlyWhatItsPlanSaid`, `TestAStatementIsHeldToEachNumberOfTheBudgetOfItsCaller`, `TestAStatementRunsUnderTheGuestBudgetForACallerThatIsNotThePersonsOwnWindow`, `TestAStatementOfAKindOfCallerThatRunsNoneIsRefusedBeforeTheReachIsComputed`,
`TestAStatementThatRunsForMoreThanItsPlanSaidIsTheFaultOfTheHistory`, `TestAStatementAnswerWhoseCostNoPlanHasIsTheFaultOfTheHistory`, the lies of `statementLies`, the agent in `TestAgentRevocationFencesPathsExplanationsDiffsAndFilteredFinds`, and the root's `TestTheGraphReadsKeepTheirDecisionsForARemoteWindow`.

## The envelope of a statement is typed, and is version 3: decided (G4)

**Rule.** The hub reads the envelope of the history (version 1) into the typed model and writes its own, version 3 (`graphquery.StatementEnvelopeVersion`): each node is a resource that the host names and admits once (`resourceOf`: located, admitted, `AddressKey`), a relationship reads from its `source` to its `target` with the `sense` it was stored in, an instant is the hub's, and a population names its connection. The notices, the words of a cut, `ops`, `keys` and every member the hub does not read are not passed on. A relationship that says what joined its ends (`via`) is refused (`INTERNAL`), as statements ask for no links (`Links: false`): they stay off until `via` is typed in the runtime's reader (`statement-envelope.ts`) and the joiner's rule for sensitive kinds (`viaOf` in `links_join.go`) is applied to what a statement tells.

**Identity and time.** A graph position names a state, identified by its resource and `valid_from`. The hub admits the resource once, but keeps each state at its original position. A path identifies the exact states at the ends of an edge. A standalone change names only the resources. When several states are listed, the hub uses the one at the start of the relationship or the next one during it. If no interval identifies a state, the first listed position names the resource.

**Hub overhead.** The original typed envelope needed an exception for `Statement/relationships` (2.59 ms overhead at p95 against a 2 ms target). With the whole-population check and the revised writer, before indexing observed types, that leaf meets the time target at ordinary reach (1.224 ms), but `Wide/Statement/relationships` does not (3.164 ms). Neither relationship leaf meets the 10% share target. See `docs/graph/budgets.md` for the measurements and the separate costs of discovery, permission checks and translation.

Tested by `TestTheStatementEnvelopeIsVersionThreeAndNamesEveryNodeAsAResource`, `TestTheEnvelopeOfAnAnswerNamesTheConnectionOfEveryResourceOfIt`, `FuzzTheReaderOfAnEnvelope` and `FuzzTheEnvelopeIsWrittenAsTheOracleReadsIt`.

## Facts, counts, links of many resources and dependents in the hub: decided (G4)

Decided in the brief of G4 (G4-1, G4-3, G4-4, G4-6, G4-7, G4-8) and used as written:

- A count cannot come from an answer, which stops at 250 nodes, so the hub counts with the seam's `Count` and `Tally`. The bound is 50,000 for a count that reads no node and 1,000 for one that does; past it a count is `{n, atLeast}` and the answer's truncation says `scan`.
- Two connections to one environment are one count: the first connection in the order of the targets owns the populations they share.
- A fact is as current as its tracking: the hub returns what was recorded in the state read.
- `Linked` shares one scan across up to 50 roots, each bounded to 100 listed. A refused root is answered as one never recorded.
- A dependent is what reads to the target through `uses`, `runs_on`, `backed_by`, `authenticates_with` or `manages`, and what the target owns, in one table.

Chosen here, where the brief leaves the shape open:

- **A count is checked, not trusted.** A total or a group over its bound, a group of a type no population of the reach holds, a relationship or far type that was not asked for, a direction the walk did not take, a breakdown by a fact that was not asked for, and a count that was stopped without a word of the bound (`scan`) fail the read as the history's fault. The same holds for the counts of populations of a find and of the versions of a history.
- **Named roots are objects, not just addresses.** `Linked` checks a named incarnation against the newest version at the requested instant before the shared scan. This costs up to one history probe per named root. A replacement cannot take the old object's slot or spend its scan budget. An address without an incarnation needs no probe. The single-resource form fails for a stale object; a batch keeps an absent slot. When every root is absent the page carries no history watermark or scan marks.
- **An unobserved root is not an exact zero.** A planned type not being observed or a population past the reach cap makes coverage partial. The root has no list and `atLeast` is true. A refusal, an unlisted scope or a type never recorded does not give this signal.
- **A root the reach cannot name is never sent to the history.** Which of the roots are in the list the history is asked about is the reach's, so the history cannot be an oracle for what exists outside it. A call whose roots are all of that kind reads nothing, and says what an empty `Linked` says.
- **Edges of `Linked` are positions after the root.** 0 is the root and i+1 is `nodes[i]`, so the root needs no state of its own (the history says none: it answers found or not) and the edge keeps the members that the links that keys make and the attributes of an edge will fill.
- **A find that counts answers rows from the reach.** One row for each connection of the call that reads, and each type asked for: a count when the connection reads the type, `pending` or `refused` when its plan holds the type and it does not observe it, `neverRecorded` for a type it never recorded or a scope it did not list, and none when the connection shares every population with an earlier one. The rows name the plugin as well as the connection, which are only unique together. The history answers no reason and none is taken from it.
- **Counts of a neighbourhood are the first hop of declared relationships.** Pin the count to the walk's snapshot or recheck the root incarnation at the count's snapshot. An absent or replaced root has no count. Coverage includes the counted populations even when the walk omits them, and settlement is the earlier of the two reads.
- **A resource that depends on the target in both ways of the table is counted once for each.** The two walks are two counts of the history, and the history has no way to take the union of two counts without listing them.
- **Current reads can use an unrecorded connection (G4 PR 14).** Only a connection the caller may read and the history holds nothing of is read live. `Find` by prefix, exact name or labels, `Linked`, `Path`, a current `Explain`, `Dependents` and `Neighbourhood` use that connection's sources. A request for an instant, removed resources or a recorded key cannot use this route. An outage, a stalled observation or a refused connection is not permission to try another source. A continuation is bound to its arm as well as to the caller and the request.
- **The live projection uses the recording rules.** Names select only the declared node facts the history could keep. A `latest` fact is current on this arm. Only `changes` facts can qualify a declared link. First-hop groups and counts use the visible resources of a walk, not the shortened list it displays. A batch of linked roots shares one demand, keeps a slot for a missing or refused root, and admits each member before counting it. The hub supplies the same two lists of relationships for dependents on either arm.
- **A live population count needs a grant for the whole population.** A complete session the requesting window holds can count its members, narrowing a wider scope by address. Otherwise the host asks for one page of size one per type and takes the exact count from its metadata. It never follows a continuation, treats an estimate as exact or starts another subscription. A refused or pending type has a reason, not a zero. An exact count past the bound is a lower bound with `scan` in the truncation.
- **A call about one resource is a form of `Linked`.** The target of a request names a connection and the roots are in `roots`, or it names one resource and has no roots, as the changes and the action runs have a form about a resource and one about populations. The one root is the target, so the reach, the host and the incarnation of its reference refuse it as they refuse every read about one resource (`NOT_FOUND` for one that was never recorded, as a history of it would answer), where a root of the other form that is not found is an entry with `found` false. The two forms are not two ways of one thing: a list of fifty roots has no entry to fail, and a page about one resource has no list.
- **`Linked` takes a page anchor only as a single target.** The history needs the anchor's population to find the root, but it must not list other members. Ask only for types the caller's own populations hold. If none remain, check only the anchor. If the requested anchor type is held on both sides, refuse with the fixed `RESOURCE_LIMIT` before the scan, even for an empty population. The history cannot separate that type by owner before its list limit. Never expose the foreign population's watermark.
- **`Dependents` takes no anchor.** The plan lets the anchor be the root of a neighbourhood, a linked read and an explanation, and no other read. What depends on a resource of another plugin is not what a page of its own plugin is shown.
- **An anchored neighbourhood holds no counts.** The history counts the first hop of the root among the populations it is asked about, and the anchor's population is among them; its resources are not the caller's, so what they add to a count would tell the caller that they are there. The request that asks for counts of an anchored read is refused whatever the population holds. Facts are not refused: they are on the nodes the read already names.
- **The hub admits a root as well as the service.** A root is not a member of the answer, but it decides what the answer says (`found`, and a list that tells of it), so it is admitted before the history is asked, as an end of a path or a node of a neighbourhood is. A root that the host refuses is not sent to the history, and is answered as one that was never recorded. The service admits each root at its door too, as the target of a call is, before a slot is taken.
- **Gate these reads before reach.** The host and windows can read `Linked` and `Dependents`. The plugin UI can read only `Linked` for a page anchor. Plugins and automations have neither read, even if admitted for that operation. An agent reads `Linked` only: its tool declares the operation, the hub holds an agent's call to the operation it was admitted for, and nothing counts the dependents of a resource for an agent.
- **Whether a caller reads every member of a population is the boundary's proof, and the hub keeps none of its own.** `Config.WholePopulation` asks the host's one boundary, with the call's own context and operation, whether its authority covers every resource of a type and scope (`invocation.Boundary.CoversGraphPopulation`). An authority that decides by resource says nothing of a population and certifies nothing, and a hub built without the question never counts. The relay's authority certifies the unconditional local branch, the host and its windows, and an agent only through the native tool of the operation under its live grant. The hub's tests give it a stand-in for the question, and `TestAWindowIsToldTheCountsOfItsClusterThroughTheServiceUnderTheRealAuthority` (`internal/mcprelay`) reads every count through the service, under the realm that created the window and the relay's authority, and is told them: the same window under an authority that says nothing of a population is told `notCounted`.

## Edge attributes: decided (G4)

A recorded relationship can carry facts of the derived link it came from, such as where a resource is mounted. The provider opts in with `Info.EdgeAttributes`. Without that capability the host neither writes nor shows edge facts. Layout 13 sets aside **both recorded history and the action-run journal** once. A new graph assigns new environment handles, so the old journal cannot safely identify resources in it.

**Shape.** `Edge.Attributes` is absent or one JSON object of 1–8 distinct fact names (`[a-z][a-zA-Z0-9.]{0,63}`) in at most 512 bytes. Each value is a string, number, boolean, list of strings or map of strings to strings. Lists and maps hold at most 16 entries; map keys are unique. Each string, including a map key, is at most 256 UTF-8 bytes without controls or bidirectional control characters. A malformed frame records nothing (`ErrInvalid`). `null` and `{}` never stand for absent attributes.

**Writing.** Only facts declared by the holder and tracked as `changes` are eligible. Plugins should declare stable link facts: **each change ends an interval and opens another**, so a frequently changing value causes history churn. No facts are recorded for a sensitive holder or target. The ingest omits a whole fact if its name or a nested key names a credential, or any text, including a list item, map key or map value, fails the host's plain-text or credential policy. It keeps facts by name that fit, allowing a later smaller fact to fit, and logs a count of omissions once per pass, never the values. A bad projection leaves the relationship bare rather than losing the listing.

**Identity.** Relationship, label, target, sense and the exact attribute bytes identify a held edge; origin does not. The host writes compact JSON in name order and includes it in the member digest. A link with no facts folds into a matching declaration; the first distinct nonempty attributes in byte order go on that declaration, independent of input order. A repeat keeps the interval. Two edges differing only in attributes are two relationships. The catalog counts both; a tally of resources counts the neighbour once.

**Reads.** `Neighbourhood` lists parallel edges by start, attribute bytes, then end (open first). `Path` and `Linked` choose the first under that order. All three return the recorded bytes in `Link.Attributes`. Links made from keys and live walks carry none. Changes, diffs, population feeds and statement graphs omit edge facts. Changes and feeds keep a private tie to page through simultaneous starts and ends even after details have been removed. A change of facts appears as an end and a start, not a changed resource.

**Visibility.** The hub rejects malformed facts or facts on a key link (`INTERNAL`) only after excluding details the caller cannot see. In a plugin's anchored walk, the stored holder owns the facts, even for an inverse edge. The foreign anchor contributes none, including on self-links. The plugin's connection history handle follows no key links and passes no edge facts. Agent tools never include them.

**Removing details.** `Maintenance.Redact` clears facts of every edge held by the population whose interval began before the cutoff, including closed and still-live edges. Each cleared edge consumes one unit of the step's limit. `Edges` counts those intervals separately from `Removed`, the version count. Either refreshes observers. No interval is moved, deleted or merged. A repeated bare declaration keeps all matching live intervals; withdrawing it ends them all. Diffs retain changes in multiplicity. Stored attribute bytes count against the environment cap until removed.

`graphhistorytest` checks these provider obligations in its `edge attributes:` sentences. The ingest tests read projected edges back from the reference; the hub tests check malformed answers and the runtime reads the neighbourhood and path fixtures.

## The statement tool: decided (G7 PR 8)

**Rule.** An agent runs one read-only statement without procedures through `omniview_graph_statement`, the only tool whose `NativeOperations` include `graphquery.Statement`. The hub applies the guest budget. The tool applies additional restrictions that do not affect the Graph page.

- **Admission and cost.** The relay admits an operation only to a dispatched tool that declares it. The hub requires whole-population access even for scalar answers. It checks the plan against the budget before running it, then checks the reported ceilings and actual row count against that plan. The provider must bound the work as it runs: the cost is not a measurement of work done. `graphquery.OverBudget` distinguishes the pre-run refusal from other limits.
- **No links.** The request names the link mode `off`, and the hub's own rule keeps it so: `eligibleRules` gives the rules to the host and the person's own window alone, so an agent's statement is planned and run with none, the history is asked for none, and an agent that named another mode would be answered as with `off`. The gate comes before the link rules in `openStatement`, so a kind that does not run a statement is refused first.
- **Rows are named by the tool.** The hub's default of 1,000 rows is over the guest budget, so the tool asks for the rows of the budget (500). It has no `max_rows`: `LIMIT` lowers the plan's rows, and the reply is cut to 32 KiB by whole rows.
- **Nodes and edges are numbered by first use.** The first row that names a resource gives it the next position. A cut that keeps the first rows therefore keeps the first nodes and edges, and no cell has to be rewritten. A node or an edge that is not shown (its name is a credential, or its end is not shown) is `{"withheld": true}` in the cell that names it, and a path that crosses one is withheld whole.
- **Only what the rows name, and no fact of an edge.** The brief gives a node `{plugin, connection_id, type, name, reference}` and an edge `{from, to, relationship, sense, origin}`, and is silent on facts of an edge: they are not told to an agent, here or in any tool of the family. The labels and the recorded facts of a node are not told either: an agent names the values it wants in the statement, and they are cells.
- **A column is a key.** Column names and aliases use the same check as map keys, including invisible characters and bounded percent decoding. An unsafe name withholds every cell of that column. This protection is best-effort: `RETURN n.attrs.tokenExpiry AS x` replaces the sensitive name with `x`. The tool still checks the value itself for credentials.
- **Provider diagnostics are data.** A refusal from the language can return a diagnostic in a normal answer. Both the relay audit and the span mark the operation failed without recording the diagnostic.
- **Completeness.** A reply cut or anything withheld, including a cell already withheld by the provider or a name in coverage, makes `complete` false. `omitted` counts only rows, nodes and edges lost to the reply size. Mapping and sizing share the read deadline. A cell with more than `graphquery.MaxAttributesDepth` (64) nested lists, maps or JSON containers is withheld whole. Integer tokens outside the safe range travel as decimal strings, including in nested JSON.
- **No audit of the statement.** The hub and the audit gate record no text, hash or length of a window's statement (the gate's verdicts are machine codes), and the relay's audit has no member for one: a row is the session, the tool, the operation, the connections admitted and the outcome. The tool adds none.
- **Procedures and writes.** The provider runs `CALL graph.*` procedures, including `CALL graph.catalog` for Graph windows. The hub tells the history to run none for a caller that is not the host or a window (`StatementQuery.NoProcedures`, below), and the agent tool's lexer forbids them before any read. **The lexer stays, at least as strict as every provider's:** a history built before the flag ignores it, with no error. The provider remains responsible for read-only execution, and the kit holds it to the refusal of every word that writes.
- **Agent statement text.** Before any hub read the host refuses the bare words `CALL`, `CREATE`, `MERGE`, `DELETE`, `DETACH`, `SET`, `REMOVE`, `DROP`, `LOAD` and `FOREACH`, case-insensitively. It refuses `PROFILE` and `EXPLAIN` prefixes (use the `explain` argument), multiple statements and unterminated quotes. One trailing semicolon is allowed. Put property and variable names that match refused words in backticks. Rename a matching parameter: parameter names cannot be backticked.
- **No comments.** The host refuses `//` and `/*` outside strings and backtick-quoted names. Providers can disagree on where a line comment ends. Anywhere in the statement, even in quotes, the host refuses U+0085, U+2028, U+2029 and all C0 controls, including NUL, except for tab, LF and paired CRLF.

Tested by `TestRelayGraphStatementAdmitsOnlyReadableConnectionsBeforeInfo`, `TestStatementRefusesProceduresWritesAndMultipleStatementsBeforeAdmission`, `TestAnAgentsStatementFollowsNoLinkWhateverItsRequestSays`, `TestStatementOverBudgetIsRefusedBeforeItRuns`, `TestStatementIsHeldToEachNumberOfItsBudget`, `TestStatementCellsAreMadeSafe`, `TestStatementColumnNamedLikeACredentialIsWithheld`, `TestStatementHandleShapedAliasOrCellFailsTheCallWhetherOrNotTheHandleExists`, `TestStatementRequiresWholePopulationsBeforeAnythingIsRead`, `TestStatementAnswersWithAndWithoutWhatTheSessionMayNotReadAreTheSame`, `TestStatementLanguageRefusalAnswersWithItsPlaceAndWritesNothing`, `TestStatementRefusesEveryArgumentItDoesNotName` and `TestStatementSpanTellsNothingOfTheStatementItsParametersOrItsAnswer`.

## The history joins the first hop, refuses procedures and names the object of a match: decided (seam)

Three seam members: `LinkedQuery.Links` and `.Weak`, `StatementQuery.NoProcedures`, `Match.Incarnation`. A history built before them ignores the first two and leaves the third empty, with no error, so nothing a caller is refused may rest on the history alone.

- **A linked read that crosses links** follows them as a neighbourhood does: sense of the rule, `Relationships`, reach before the cap. A link is one more step of the walk (far resource, relationship, label, start, sense, holder). A declared edge comes before a link that ties with it. Two links that tie are told by the lesser rule name, then the lesser value, so that two histories answer one `Via`. A link that holds costs one step in each direction it reads in, charged before its relationship and far type as a declared edge is; the history keeps no closed intervals of links, so one that does not hold costs none. The cap on a reference is applied before `Kinds`, which is what a neighbour read of a history gives: holders of a type that was not asked for can take every place. `fanOut` names a capped reference and sets no `atLeast`. The read depends on the start of the history of every environment of the reach. No caller sets `Links` yet.
- **No `Beyond`, `LinkCuts` or dangling counts on a linked read.** Nothing reads them: `LinkedRoot` draws no stub, and the hub withholds key fan-out and dangling totals.
- **The hub sets `NoProcedures` from the principal of each call.** It is no member of a request. A refusal has the code `UNSUPPORTED_CLAUSE` at the word `CALL`, for a statement that is to run or to be explained, before the history looks for what the reach names, and from no plan made for a window.
- **A word that writes is a write wherever it stands.** The kit checks `MERGE`, `REMOVE`, `DROP`, `LOAD`, `FOREACH` and `DETACH` too, after comments, after `PROFILE` and in a second statement, at the word and with `WRITE_CLAUSE` (a second statement is refused at its first word). One trailing semicolon is allowed.
- **A find match names the object the history found**, the last one of a removed match. A read that holds a reference to it is held to that object, so a reference from a find no longer names whatever has the name now. A view-data binding of a read that the hub does not hold to an object (`path`, `explain`, `diff`) refuses it, as it refuses a reference from a neighbourhood. A match from the live index alone names none, as before. An incarnation that is not valid text of the seam fails the call. One that holds a control, format or line separator character is left out of the reference: the ingest records such text, and failing the call would let one object break every find that holds it.
- **A find reference or handle is bound to no clearing of the history.** It names an address and the object the plugin said held it, as every reference of a read does. After an environment is cleared and recorded again it reads the address while the same object, or one that names none, holds it, and not once another does (`TestAHandleOfAMatchReadsTheAddressAfterAClearOnlyWhileNoOtherObjectHoldsIt`). A handle grants nothing: the read is held to the reach of its moment.

Tested by the `linked:`, `statement:` and `find:` sentences of `graphhistorytest`, `TestOnlyAStatementOfTheHostOrAWindowMayCallAProcedure`, `TestAMatchOfAFindNamesTheObjectTheHistoryFound`, `TestAMatchNeverNamesAnObjectByTextThatIsNotDrawn` and `TestAMatchThatNamesAnObjectByMoreThanTheSeamHoldsFailsTheCall`.

## Shapes chosen where the plan names only the concept

| Concept                    | Shape                                                                                                                                                  |
| -------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Key                        | `Key{Kind, Value, Relationship}`: an empty relationship holds the value, a name refers to it                                                            |
| Key link rule              | `KeyLinkRule{Name, Join, Kind, With, Agree, Relationship, Sense, Strength}`: `reference`, `holders` or `pair`; the set replaces the whole set; each join has one rule for what it joins |
| Link provenance            | `Link.Via{Kind, Value, Rule, Strength, With}`, nil for a relationship a provider declared; `Link.Conflict` on a link of two holders that disagree                      |
| Links in reads             | a `Links` option on neighbourhood, changes, path and diff; the feed of a population never holds a link that keys made; `Beyond` and `Coverage.Dangling` on a neighbourhood; `LinkCuts` on the walks |
| Path                       | `PathQuery{From, To, Direction down\|any, At, MaxHops ≤ 6, Relationships, Links}`; shortest chain; not found says whether a bound cut the search          |
| Diff                       | `DiffQuery{Root, Up, Down, Relationships, Links, From (required), To}`; the net of the changes between two instants; entries are those of changes      |
| Population feed            | `PopulationChangesQuery{Populations, From, To, Limit, Cursor}`; the result is a `ChangesResult`; window `(From, To]`                                    |
| Key feed                   | `KeyChangesQuery{Kinds, From, To, Limit, Cursor}` over everything the allow list holds                                                                 |
| Runs by population         | `PopulationActionRunsQuery`; window `(From, To]` over `ActionRun.Recorded`, the sink's stamp, oldest first; an empty `To` is fixed by the first page; links projected to the populations named |
| Find by identifier         | the exact `Name`, besides `Key` and `Labels`; parsing an identifier into a key stays above the seam                                                    |
| Statement cost             | `StatementResult.Cost{Rounds, Operations, Anchors, Rows}`, the same for explain and run, never data-dependent; the hub refuses what is too dear       |
| Statement refusal          | `Diagnostic{Message, Code, Line, Column, EndLine, EndColumn}`; the code is a token of at most 32 characters of `A` to `Z` and `_`, opaque to the host     |
| Instant of a commit        | `Event.At`; not a commit of frames (rules, cap expiry) says Overflow and `At`                                                                          |
| Size cap                   | `CapRequest{Environment, Bytes}` and `EnvironmentUsage{Environment, UsedBytes, CapBytes, OverCap}` in `Info.Environments`                              |

## Keys are read by the host, hashed by kind, and joined by rules the host derives: decided (G5b)

The host reads the keys a plugin declares (`ResourceType.Keys`, `Catalog.KeyKinds`, `Catalog.ConnectionKeys`) with the SDK's extractor, from the same decoded body that the edge rules read, and
gives the history the complete set of keys of each member with the member. A value that is no key is not sent; it is counted by kind and reason (`unresolved`, `notText`, `tooLong`, `overCap`,
`withheld`, `unread`) and the count is all that is logged or reported (`GraphIngest.KeyCoverage`). No value is ever logged, returned in an error or used in a name.

- **Sensitive kinds are stored as a keyed hash.** A kind that the SDK's table marks sensitive, or that the host's own list names, and no other, is stored as `h1:` plus the hex of HMAC-SHA-256 over the kind and
  the value, under a key that belongs to the installation, is kept by the credential custody and never leaves the host. A hash is compared only within one kind. While the custody has no key (it is locked,
  unavailable, damaged, or does not answer in time) the host never prompts for it and never sends the plain value: the keys of the kind are withheld and the coverage says so. The key's keychain item is labelled as
  the custody labels every item (`Omniview credential key`, with the channel): the custody has one label for all its items, and a name per purpose would be a change to it. A plugin cannot make a kind sensitive
  or not sensitive against the host's table, and a type whose history policy is sensitive still records its keys, because the hash is by kind and not by type.
- **One policy says what is sensitive; the custody is asked only for a sensitive kind, and only for so long.** `GraphKeyPolicy` is the one test (the SDK's table marks the kind, or the host's list names it) and
  the one hasher, made once in `main.go` and given to the ingest and to the live walk; the keys of the resources of a connection, the keys of its members that a walk reads and the keys of the connection
  itself all take it from there, so that a kind is sensitive for all of them or for none. The custody is asked for its key, and the record of its scope is written to the state root, by the first plan, walk or
  pass that holds a sensitive kind: while none does, nothing touches the custody. A wait for it ends after `graphKeyPrepareBound` (one second, on the clock the ingest or the walk has) and a call that waited behind
  another for its turn ends with its context: a keychain that a dialog holds delays a plan, a walk or a pass by the bound and no more, the values of sensitive kinds are withheld and counted, and the next plan,
  walk or pass asks again. Nothing is retried on a timer.
- **The record of the scope is never made over a record.** The id of the key's scope is kept in the file `graph-key-scope` of the state root, written whole to a file of its own, flushed and renamed into place.
  A scope is made only when that file is not there. A file that cannot be read now (out of descriptors, the disk fails) leaves the hasher unavailable until a later call reads it; a file that is not exactly an
  id (a torn write, an edit) is never replaced, because every hash of the history was made under the key it named: the hasher stays unavailable and the keys of sensitive kinds withheld until the person
  restores the file from a copy, which gives the scope back, or deletes it, which gives those hashes up (the host then makes a new scope, and the history of the keys is cleared and the types are listed again).
- **One scan of a body serves the edges and the keys.** The declarations of a type and its keys look up their paths in one `graphextract.Doc` of the member's body, so a path that both ask (or that two
  declarations ask) is scanned for once and its result copied once. The body is scanned as JSON that is known to be valid (`Reader.ScanValid`) because both the ingest and the live walk hand it what the host
  encoded itself from the checked value of the member (`ingestBody`), never the bytes of a plugin; a test holds `ingestBody` to that. The host reads keys itself, as the SDK's extractor does (`link.Extractor`, which still validates the fields), and a test holds the
  two together over bodies of every shape the SDK bounds. The key reader allocates one slice for the keys of a member and no closure; the digest of a member includes its keys, so that a change of keys
  alone is sent.
- **The live walk reads keys from the same body.** A live walk reads the keys of the members it already reads for their edges, with the reader the ingest uses (`ingestKeysOf` and `ingestKeys.reader`,
  through the same `Doc`), hashes sensitive kinds with the same hasher, and holds them charged to its metadata like edges; a test holds the walk and the ingest to the same keys for one member. It
  reads no member for its keys alone: the join of live ends with the history is a later change.
- **A plugin declares kinds only in its own namespace, and core kinds.** The host refuses a catalog whose kinds are not named under the id the host registered the plugin by (the catalog's own
  `Provider` is the plugin's word and is not trusted for it), or whose reference names a relationship that is neither a core one nor the plugin's own.
- **The rules are derived, never declared.** The host derives the rules that join keys from the admitted catalogs and sends the history the set only when it is not the one in force; a connection that
  plans again with the same catalog tells no one. A reference rule exists for each kind and relationship that some type of a plugin refers to (at most 32 for one plugin); a rule of holders for each exclusive
  kind that more than one type holds, or that a connection holds, because two connections may reach one thing; a pair rule from the SDK's table only when one holder (a type or a connection) holds both
  kinds. "Admission refuses a rule that would join through a kind the plugin does not hold" is read as: no rule is derived from anything but the validated declarations, a kind that a plugin adds is its
  own and joins its own resources only, a pair needs one holder of both kinds, and a kind that two catalogs declare with another cardinality is used by no rule.
- **Nothing warms on a timer, and weak links are off.** Weak links are followed only when a reader asks for them.
- **Types that bear keys are followed for them even while recording is off**, when something listens (`GraphIngest.SetKeyFeed`): such a type is a source that tells the feed and writes nothing to
  the history, and is no history for a connection to read. The feed (`graphextract.KeyFeed`) has no implementation yet; the live index is its first.

## A type with no source of updates is polled: decided (G5b)

A type that advertises no update source, lists once and opts in with `HistoryPolicy.RecordListings` (or declares keys), is listed when its connection connects, and again only when something asks
(`ingestSource.listAgain`). The host never lists it on a timer and never again on its own after a failure. Each list is a snapshot session that is let go when it is read: it is written as a snapshot
(complete only when the plugin said its enumeration was exhaustive) and ends with the units reset as stopped, so that the time until the next list is a gap in which the history claims nothing and a
change that the next list first sees is dated to the gap. A list that fails or is cut closes nothing: no resource is recorded as deleted because it is missing from a list that did not finish, and what the
history holds stays as the last whole list saw it. A polled type is never a holder of the selector or an action source.

## The live key index holds digests, is fed by the ingest and is asked for again by a person only: decided (G5b)

The host keeps one index in memory of the keys that the open connections say now (`backend/pkg/links`), so that a resource that is not recorded can be joined to one that is (G5b-2). It is the `graphextract.KeyFeed` of
the ingest: the same frames, in the same session, as the history sink gets them, and for a type that bears keys whether or not it is recorded (G5b-3). It is not the estate inventory (G5b-13): that one refreshes on a timer
and holds names for the palette, and no key.

- **A digest and never a value.** A key is held as the first 16 bytes of the SHA-256 of its kind, a zero byte and its value, with its kind and, for a reference, its relationship. No value of any kind is held, so a value of a
  sensitive kind (which arrives as the keyed hash the host stores) is held as the digest of that hash and no plain value is ever in it; a test searches the memory of the index through reflection for the plain value and for the hash.
  A join that the hub makes has a live end (it joins no pair that the history holds at both ends), and the live walk holds the keys of its members with their values, so "Why linked" takes its value from there.
- **One leaf lock for each connection, and no goroutine and no timer.** The registry of connections has a lock for the map alone; no goroutine holds two locks; no lock is held across a call out, and the handler of changes
  (`OnChange`) is called after the locks are let go. An answer is copied out. `Close` lets go of everything, and a closed index ignores every frame.
- **A cold index says "not yet known".** A source says it follows a type (`Follow`) before it lists it, so each type of each connection that bears keys has a state: cold, listing, indexed (with when it was listed, by the clock of
  the host, and whether the list was exhaustive), or failed (a list failed, or a source lost its place: what is held is the last seen, and nothing was closed for it). A list that ends in a reset failed; the reset that ends every list of
  a polled source (`stopped`) is the gap between two lists. A complete list closes what it did not name, in its unit, and a list that the plugin cut closes nothing.
- **A source is told from the one it replaced.** `KeySource` carries a `Session`, numbered as sources begin: a source that replaces another of the same type of the same connection takes the type over, what the older one fed is let go,
  and the end of the older one, which comes late when a connection is stopped and connected again at once, forgets nothing of the newer.
- **Bounded, and what is left out is counted.** At most 250,000 resources and 32 MiB for a connection, and 300,000 and 48 MiB in all (the budget at the Large estate). The bound is read before a resource is added, so connections that are
  fed at once may pass the total by one resource each. What does not fit is left out and counted in the state of its type (`Dropped`) until the type is listed again.
- **Three ways to fill it, and one function.** A polled source lists its type when its connection connects. A person's refresh (`GraphQueryService.RefreshLinks`, a window only, audited as an allowed call) and a person's read that finds a
  polled type older than five minutes (`GraphIngest.LinkIndexing`) ask for another through `relistKeys`: a connection is asked at most once in 30 seconds whoever asks, and a request that comes while a list of the type is under way or
  asked for joins it. A list that failed is not tried again by the host. The host knows no region: a connection is the unit of the interval, and the types of one connection are asked together.
- **Recording turned off, a cleared history, a stopped connection.** The keys leave the index when the source that fed them ends. A connection that stops, or is removed, ends every source. A history that is cleared ends the sources that
  record into it. Recording turned off ends the recorded sources and starts, for the types that bear keys, the sources that follow them for their keys alone: the connection stays indexed (an unrecorded connection links), and the type
  is cold until its first list.
- **Reach is the hub's.** The index answers a lookup with the resources of every connection that is open. It is read through `links.Reader` by the hub, which applies the reach of the call (PR 7); no service that a window calls holds it,
  and a test names the files that may import it. `RefreshLinks` answers whether it asked, joined, was refused (with when it may come again) or had nothing to ask, and nothing of what the index holds.

## The hub joins the live ends of keys and tells what lies beyond the reach by a stub: decided (G5b)

The history joins the keys of what it records. A resource that is live only (recording is off for its connection, or its type is not recorded) has its keys in the host's live key index, which holds digests and no
value. The hub (`backend/pkg/graphquery/links*.go`) makes the links of a pair that has such an end, and nothing else; these are its rules, each of which was a review finding in this phase.

- **Where a pair is joined (G5b-1).** A pair of two recorded resources is the history's: the hub asks for it (`Links: true`) and makes none. A pair with an end that is live only is the hub's, from the index. A far end is
  recorded when the caller's reach reads its connection, type and scope now, and a near node is recorded when the history returned it; a type that begins to be recorded moves its pairs to the history, and a read
  holds the pair once. A read of another instant has no live end (the index holds what is now): its coverage lists the types it left out (`Coverage.Left`), by connection and type, for the connections the caller may read.
- **Reach before everything.** What the caller may not read is not a link, a count, a cut, a mark that more exist, a place in an order or a slot of a cap: the hub sets it aside (the rules of the caller's kind must permit the
  connection, and the host's admission of the resource must) before it orders, caps or counts. A hidden holder changes no answer of a caller that is told nothing of it; `TestAnAnswerIsTheSameWhetherOrNotAResourceItMayNotReadExists`
  compares the answers byte for byte, for every kind of caller. The call's reach is widened to the connections that the caller may read that bear keys, and to the host's own source when the caller reads it, so
  that the far end of a link of another plugin is a node when the caller may read it; only stalled added connections appear in `Skipped`, as not observed.
- **Who follows links.** Only a window or the host follows links. An agent, automation or plugin gets its ordinary neighbourhood, without wider reach, stubs or link coverage.
- **For the permissions phase: the window realm.** Plugin UI mounted in a host window arrives as that window; this PR's stubs and person-triggered relists are within that gap.
- **Stubs (G5b-8).** The host or window can ask for `Stub{plugin, type}` with `WithStubs`: no name, address, value or count. `access.LinkWalk.ServedBy` names the plugin on a bounded walk; a stalled connection is skipped.
  The host's own environment is no plugin's, so no stub of it is made. A stub is a leaf one step from its near node within the walk's depth, reads both ways, and counts against both `MaxBeyondLinks` and the node budget.
- **Order and the cap.** Recorded holders come first. Live holders are ordered by connection, type, scope and name, byte for byte. Together they use one `MaxLinksPerReference` (8) per reference, shared value or pair rule;
  matches for all primary values of a pair are united before the cap. The side of a reference that holds the value is not capped; the room of the answer bounds it. A live-only far end ends the walk.
- **For the permissions phase: resource-level admission needs a seam member.** The host silently drops refused recorded holders; the history has already capped them, so fewer than eight may show despite more readable holders.
  Window and host access is by population today. `Changes` refills pages after dropping refused holders and paths through them, but cannot recover readable holders beyond a history-internal traversal cap.
  An anchored neighbourhood or explanation cannot recover visible resources displaced by hidden neighbours at a history cap. Until the history can admit individual resources before walking,
  refuse the whole read with “The neighbourhood is too large to read from here.” Never return a partial answer or name the cap. The requested depth is not a cap; apply the caller's node limit only after walking visible links.
- **For the permissions phase: whole-population counts need member admission at the seam.** Without proof that the caller can read every member, return `notCounted` instead of the number or groups for the affected find row, neighbourhood count or `Dependents`. Never walk members to guess the total. Partition shared scopes by first owner before adding counts; a later wildcard owns only the remainder. A stopped dependent sweep makes every combined type a lower bound.
- **For the permissions phase: `Linked` needs a per-member allow list at the seam.** When member admission narrows any population in the scan, admit what fits in the first 100, count those visible as a lower bound for every found root, then apply `perRoot`. Never refuse on the list cap or relay its marks or watermark. A visible neighbour displaced beyond 100 cannot be recovered. A caller with whole-population admission keeps the history's count and real cut.
- **For the permissions phase: recorded neighbourhoods need admission before traversal caps.** A refused member can displace a visible neighbour before the host applies `maxNodes` to the admitted walk. The relay grants whole populations per readable connection today.
- **For the permissions phase: per-reference resolution needs a seam member.** The host withholds recorded dangling and key fan-out totals for everyone: changing their presence on refusal would reveal it.
- **For the permissions phase: action targets need a seam member.** The host records one intended resource per attempt. Agents see only runs with a target link to the queried incarnation; showing affected-only receipts or supporting multiple targets requires proof of all original targets before paging.
- **For the permissions phase: filter action targets before paging.** Runs withheld from a diff still spend its eight-page scan budget and can cause the `scan` mark even when no runs are shown.
- **One link for a pair of resources**, of the least kind, then the least second kind, then the least rule, across what the history and the hub made. An edge that a resource declared is not one of them.
- **What is told of the value.** `Via.Value` is empty for a kind that the host stores as a hash, and for a link the hub made from the index, which holds a digest of a value. It is told when the near end is a node of a live walk,
  which holds the keys it read. The value of a link that joins a recorded end to a live end is for a read that goes to the live end for it: `Explain`, which G4 builds (it is not on main yet).
- **Dangling.** Only a live walk reports unresolved references. A holder the caller may not read resolves one only when stubs are told. Only the live join reports cuts, after admission.
- **Coverage tells what was not read, for the caller's reach alone.** `Indexing` lists readable types that are cold, being listed, failed, or polled (with `listedAt` and `stale`); `Left` says what a read of another instant left out.
  Plugin and connection together identify a source. Connection-wide `KeysLeft` and dropped counts are withheld because the index cannot attribute them to readable resources. A person's read at now requests stale lists
  only for connections whose keys it used. Failed lists back off exponentially, up to five minutes.
- **The watch registry's fifth input (G5b PR 8).** `Upkeep.LinksChanged(plugin, connection, kinds, state)` reports key kinds added or lost, or a list that finished or failed. It carries no value, digest, resource or type.
  For windows and the host, a connection watch follows the links of the connections it names, and no others: a watch is marked only if its own reach reads the connection whose keys changed. A neighbourhood watch follows links only with `Root.Links`, and only for the relationships it names.
  A change to a strong rule's primary, pair or agreement kind qualifies, as does a list change for any such rule. Guests never join keys or receive link resets.
  Each window keeps its own admission. Marks retain the connection through refresh, delivery and the next read, even for live-only connections without a recorded population.
  During a refresh, pending changes for named targets can include newly gained connections. Only marks still in reach and permitted by the boundary can be told.
  The pump coalesces link resets per entry over a **one-second floor**, even if a caller polls `Next` between turns. Data resets do not wait for that floor. Nudges still share the watch's 250 ms interval.
  `ResetLinks` carries no changes: the watcher reads again because the history cannot describe a live-index change. Recovery, expiry and other history resets take precedence.
  **`Coverage.linksUnwatched` is removed:** watch the connections whose links the page follows. Changes outside the watch's reach, including changes behind stubs, never nudge it.
  **The graph arm names the connections a page's links reach.** A link opens or closes when keys change at either end of it, so a watch that names only the connection a page follows is not marked by a change on the far one. The graph arm therefore also names them, for the Graph page
  and for the Relationships section, which bind it (`useGraphBinding`) and name none: the plugin and connection of the far ends of the link edges (`origin: keys`) of the answer the binding last read (`linkedConnections`, `backend/pkg/plugin/resource/view_graph_verbs.go`), each once, the nearest first, the binding's own connection first of all, and at most `MaxWatchTargets` (32) in all.
  The watch is taken again when that set changes (`GraphHistoryFollowing.links`), and once: an answer that reaches the same connections asks the host for nothing, and a connection the answer gained is read again when the host grants the watch, because what changed in it since the
  read is not known. Naming a far connection whole also tells the page of its commits, as for its own. **A link that opens to a connection that no link of the current answer reaches is not heard**: the next read finds it, whatever caused it. A page that shows a time in the past, or
  a view that reads no graph, names none.
  **Past the bound, or refused.** The connections past the 32nd are not followed. The host refuses a whole watch with `FORBIDDEN` when the window may not read a connection it names, and does not say which: the follower follows the connection alone, and tries the set again only when the page says
  another one or is shown again. In both cases the page is told of the rest, reads for it as before, and says that it is not live (`onLive` tells `complete: false`): what it shows through the connections that are left out may be out of date. What a churning connection costs a page is in
  `budgets.md` ("A connection whose keys keep changing").
- **Changes with links (PR 8).** `ChangesRequest.Links` (`LinkMode`): a link opens and closes in the window as an edge does (`origin: keys`, `via` with the kind, rule, strength and the kind of the second key, never a value). The reach is widened as a
  neighbourhood's is, each end of a link and each node of an added connection is admitted for the caller again (a refused change is left out), a rule not in force is the history's fault, and what the history counts of the holders it cut is withheld. A
  live-only resource has no history, so a window leaves it out and `Coverage.Left` names the types. A stub is no part of the changes. The runs of such a window are those that touched the resources it tells of, the far end of a link among them.
- **Catalog key kinds (PR 8).** `CatalogResult.KeyKinds` tells a window or the host the name, cardinality, strength and sensitivity of each kind declared in its reach. No count.
  The window boundary applies before expansion. Merge only the admitted declarations for this answer; a hidden declaration cannot weaken or suppress a visible kind.
  The rules in force for joining remain global so that the history and the live index agree on which links exist.
- **The evidence of a pair (PR 8).** The least shared value of each kind of a pair rule is told by the hub when the near node of the link is a node of a live walk, whose keys the walk read with their values; the far end's digests say which are shared. A link
  from a recorded near end to a live end says the kinds and the rule and no value, as every link the index makes: the values are the live end's, and a neighbourhood does not call its plugin for them. The three pair cases of the SDK run through the hub,
  and are held to the values by reading the same pair from its live end in a world where every resource is live.
- **The lying history.** A link by a rule that is not in force, of a kind the rule does not join, stronger than its rule, reading another way, with a conflict where no holders are joined, with a second key where the rule has one, a
  link when none was asked for, a far end outside the list, cuts and dangling counts of a rule that is not in force, and links beyond the reach that were not asked for or that no rule makes are the history's fault: the call fails with `INTERNAL` and
  shows nothing of the answer.

## The other reads follow links, and a find reads an identifier: decided (G5b, PRs 7 and 8)

`Path`, `Diff` and `Explain` take the link mode of `Neighbourhood` and `Changes`: `strong` when left out, `off`, or `all` to include weak links. `Statement` takes the same modes but defaults to `off`. Any other mode is `INVALID_REQUEST`.
Only the host and a window it created **and authenticated on this call** follow links. `Hub.FollowsLinks` and execution apply the same rule. Browser pages and audit sessions can have `KindWindow` but get the plain answer, as do plugins, their pages, agents and automations.
A hub with no matching rule follows none. The view arm also forces path, explain, diff and identifier find off until it can readmit the far resources and coverage and watch the far connections.

- **One conversion of a link.** A link that the history made is held to the rules the read follows and read in the sense of its rule by one function (`call.keyedEdge`), which the neighbourhood's joiner uses too; `Via.Value` is empty for a kind that the host stores as a hash
  (`linkCall.viaOf`), whichever read tells it. A link of a rule that is not in force, of a kind its rule does not join, with a second key where the rule has none, or when none was asked for is the history's fault: `INTERNAL`, nothing of the answer shown.
- **Path and Explain.** Two connections are invalid unless this call can follow links. Check both ends against the caller's reach before either catalog lookup; a hidden destination is indistinguishable from a missing one.
  Every added reader needs a whole-population grant before it consumes a connection or population slot. With member restrictions locally, search one hop at a time, admitting each member before it can provide a shortcut.
  The chain crosses only recorded resources. `coverage.left` names live-only types. Withhold unverified holder counts and cuts, not independent declared-edge limits. Incomplete or prehistory coverage on the translated path means `notRecorded`, not `unrelated`.
- **Diff.** Use the two admitted neighbourhoods independently, as for changes. Restrict the history to populations with an admitted member before it limits the differences. Use visible distances and never a denied bridge.
  For a partial grant the answer is partial, without a completeness watermark or a count of unseen cuts (see the carried items below).
- **Statement.** Key links are opt-in. A named connection selects its own environments for the whole statement, even with links on. For example, omit the target and set `links: "strong"` to run
  `MATCH (g:gadgets)-[x:uses]->(w:widgets) RETURN g.name, x, w.name` across connections. A targetless linked statement checks each reader of each population before union, bounds and planning, even when two readers share an environment.
  An unlocatable or refused population contributes nothing. A stalled connection appears in `skipped`. The run and plan use the same reach and mode. `via` key values take the key limit (2048 bytes), not the 512-byte text limit.
- **Explain says what the keys say.** `Explanation.keys` is told only to a call that follows links: `matched` (the kind, the rule, its strength, and the value when the host may tell it) for each link of the chain, and, for two resources that are not related and a read of now, why:
  `noKey` (the resource at `end` holds no key a rule joins, or its type bears none), `noMatch` (no reference of one holds a value that the other holds, with the kind of the reference), `noRule` (both hold a value of a kind that no rule the read follows joins) and `cold` (the index has not
  listed the type of `end`: its links are not known, which is not that it has none). They come from the live key index, which holds what is now, and from the two resources alone, which the caller may read both: a resource out of reach is `outOfReach`, as before, and an answer about it holds no key reason.
  A read of another instant tells the chain's `matched` and no more. A resource that is live only is out of reach to the history, so an explanation of one says `outOfReach` as it did.
- **Find by identifier.** Parse against the core and readable catalogs. Never look up a sensitive candidate, even for the host: a guess must not reveal a match, cut or metadata. A text no kind recognizes finds nothing.
  `identifier` takes a type, scope or prefix, not a name, labels, key, count or cursor. Admit members before selecting rows. Merge distinct recorded holders in history order, then live holders at now, including typed live-only populations and current holders with `includeRemoved`.
  Bound and cancel the work, visiting only admitted live connections. Return at most `limit` results, `rows` only for a visible successor, and `scan` when the history scan bound stops the search.

**`Linked` follows links.** `LinkedRequest.Links` is a mode like that of `Neighbourhood` (`strong` when left out, `off`, `all`), decided per call from the real principal: only the host and an authenticated window it created follow links, whatever the request names, and the agent's tool names `off`. The history joins the pairs that both ends of are recorded (`LinkedQuery.Links`, `.Weak`, below), and the hub joins the live ends, one root at a time with the neighbourhood's joiner, after what the history listed, in order of plugin, type, scope and name.

- **Only a caller that reads its whole reach follows links over recorded roots.** The history caps the holders of a reference before the host admits any of them, so that a refused one would take the place of one the caller reads. A caller with a member-level grant gets the answer of `off`. A live read has no history to cap, and the joiner admits each holder before it counts it.
- **The history's links are not trusted.** Every pair it returns is checked, past what the list keeps: it must join the root and the resource listed with it, at a depth of one on the side the link reads to, in a known state, with no resource listed twice. A link with a `Via` in a read that asked for none, or to a name that is unrecorded, by a rule that is not in force, weak in a strong read, stronger than its rule, or with a label or facts of its own, fails the call with `INTERNAL`. A link with a `Via` is converted by `call.keyedEdge`, so that `Via.Value` is empty for a sensitive kind.
- **Rows of a recorded root.** The recorded rows that the caller may see and the live ends that it may see, each once; `perRoot` cuts the list of declared, recorded and live ends together. The history caps the recorded holders of a value, and the hub caps the live ones of a value (`MaxLinksPerReference`) apart from them: the history does not say how full its cap is, and the hub does not work it out.
- **A count is a lower bound unless one function proves it exact** (`joiner.countIsExact`), per root. The number is that of the rows known: a resource that holds the value is related, so the bound is true even where a neighbourhood draws a mark in its place. All of these are required:
  1. The root's keys are fully known: the index lists its type whole, or the host says that the type declares no key (`LinkSource.Bearing`, from the plan of the connection); the host does not record the root of itself (`access.HostKey()`, which no index holds); and the root did not change, and was not replaced or removed, while it was read. A root that no rule of the read takes anywhere needs nothing further.
  2. On every open connection the caller may read, the host has made the plan of what it follows, and every asked type of it that declares keys is either recorded, in the read's allow list and observed in every scope, or lives only in the index and is listed whole there.
  3. Of a recorded root, the hub added no live end and cut none, of any type.
  4. Of a live root, the hub cut nothing, the walk read every type it was to read, and every type that declares keys is listed whole, asked or not, the recorded ones included, since the hub reads those from the index.
  5. No value the root joins on the capped side has as many recorded holders that the caller reads as the cap (`MaxLinksPerReference`): the history lists no more and does not say what it left out. The holders are those the history listed the root with and those the index names, of every type, so for such a root every recorded type that declares keys must be listed whole in the index too.

  A read of another instant proves nothing exact. A type asked for that a connection does not observe and does not follow (pending at start-up, refused) is named in `coverage.unobserved`, and a connection with no plan yet in `coverage.skipped` as `not_observed`.
- **`links.fanOut`.** The hub says it when it cut admitted live ends of one value at the cap. The history's own mark stays withheld, as of a neighbourhood: it counts holders that the caller may not read.
- **The lookup.** The roots of one read look each value up once, and keep the live ends of the role that the caller may read, at most the cap and two more (one says that the cap cut them, one may be the root itself); the side of a reference that is not capped keeps as many as a count holds. No further bound over the call is needed: a read names at most 50 roots of at most `MaxKeys` keys each, so it looks up no more values than that, keeps of each no more than the cap, and counts no resource that the caller cannot see.
- **The snapshot.** The index holds the keys of now, and the history's list is of an earlier instant: the one the request was checked at, or the one the list is settled at. The keys of the roots are read first, and then one read of the changes of their populations since the earlier of those instants says which roots were removed, added again or given another incarnation, which are joined by none, and which changed, whose count is a lower bound. A history that gives no instant to read from leaves every count a lower bound. The coverage says of each type what the index knew when the read began its join.
- **A live read** walks the roots' declared edges as before, names the neighbours it counted past the list, and reads the roots' keys for the join; keys that are none are joined by none. A walk that follows no link reads no key. When the walk did not name all it counted, whether a live end is among the others is unknown, and the count is a lower bound.
- **How this differs from `Neighbourhood`** (`TestALinkedReadShowsOfEachRootWhatANeighbourhoodShowsOfIt`). Of a recorded root, it lists every row a neighbourhood of one hop shows, of the types asked, and may list more live ends: a neighbourhood gives the recorded holders the first places of one cap for both. It counts a lower bound where a neighbourhood may draw an answer it calls whole. It tells no stub, no dangling count and no link cuts; a refused resource that a declared relationship listed makes the count a lower bound, as in a read with `off`; and a caller that does not read its whole reach gets the answer of `off` over recorded roots, where a neighbourhood follows links.
- **Known limits.** A recorded holder that admission refuses may still take a place inside the history's own cap, which the seam does not say, so that it can then change what of the recorded holders is listed. One count then stays wrong: with a refused holder at the cap, a root whose other holders are one under it is counted `{7, exact}`; marking it would tell of the refusal. Holders that the host records of itself are in no index either: those of a type that was not asked for can fill the history's cap without the hub seeing it. A key that changes inside one incarnation is in the index before the history has committed it, where the two can differ until the commit, as in a neighbourhood.

What is left out, and why. A stub is told
by a neighbourhood alone: the seam's `Beyond` is on `NeighbourhoodQuery`, so a path, an explanation, a diff and a statement name no resource beyond the reach and no stub.

## A watch follows the source of a population the history does not record: decided (G6 PR 4)

The registry of watches wakes a watch from the history's commits, so that a population the history does not record (a connection the person does not record, a type of a recorded connection that takes part in no recorded relationship, such as
the types of access rules, a scope that was never listed) never woke one. A watch that names such a population is woken from the source that the host keeps open for it.

- **Which callers.** Only the host and a person's own authenticated native window may follow a live source. A browser page, an audit-gateway session, a plugin, an agent or an automation cannot. A plugin-ui principal cannot watch the graph, and none is issued until the permissions phase: the code of a plugin's page reaches the hub as the window that shows it (G8 PR 5a), and its graph bindings are snapshots that hold no watch at all.
- **What a watch follows.** Check each named type and scope separately, including the type and address scope of a neighbourhood's root. A listing of one namespace does not cover another. Naming a connection without a type follows only its history.
  The host opens nothing for an unnamed type crossed by a neighbourhood.
- **What authorizes a tick.** Even a bare nudge can reveal a change to a hidden object. Before following a population outside history, the hub requires a whole-population proof (`Config.WholePopulation`) under the watch caller's admission.
  Each read checks the proof with its own admitted operation, not the session principal's. A reach refresh keeps active and opening interests that remain readable and unrecorded in their own scope.
  A reach worker cannot prove a population. When a lost population becomes eligible again, a `live` reset prompts an admitted read to prove it and take the interest again. This prompt survives changes to other populations. A failed proof leaves the population unfollowed, and an older read cannot override a newer applied denial.
- **What the host opens.** The tick reader joins the resolved collection binding of an identical list. Both share one stream. The reader uses one identity for the person's audience, takes no window view place, creates no visual demand and never polls.
  Only a synchronized stream of updates qualifies. Populations open independently within the interest limits. Follows share each opening and wait only for the populations they need. A listing still unfinished when a caller's wait ends means `ErrFollowNotCovered`.
  The first listing is not a five-second pump read: it can run until the demand ends or the hub closes. A snapshot-only source is not followed.
- **Limits.** Reserve a place before asking the host: at most 64 interests per window owner and 256 per hub, including opens and releases in progress. Each unrecorded type costs one interest, even when it joins a list session. A summary following 16 types leaves room for graph watches in the same window.
  A returned hub or window place lets a waiting watch try again; a successful retry marks a `live` reset. A `read` binding that ran without a watch waits for room for the whole follow, then checks the target and runs again under the new watch.
  **Carried P3:** the host's separate connection session limit has no availability notification. A refusal there waits for another admitted request or a change in the population's reach, not an automatic retry when a list closes.
- **Delivery.** A tick identifies its entry and population. The watch merges nudges over its 250 ms interval. Its `live` reset contains the connections to read again, not the change. During a reach change the hub holds ticks and replays only those still admitted.
  A fresh read drops marks for lost populations. Superseded opens are cancelled, and shutdown joins outstanding work.
- **Coverage and loss.** An ordinary watch can remain open without a live source. `WatchFollow` requires available history and every selection covered by recording or an active interest before it answers. A window or hub interest limit returns `FollowCapacityError`; lack of coverage returns `ErrFollowNotCovered`.
  A terminal failure, denial, invalidation, connection stop or plugin restart ends the interest and wakes a parked `NextFollow` to report lost coverage. Except for capacity limits, refused or ended interests are not retried under the same population decision, including partial-reach timer retries.

## A read binding follows a type as the window that opened it: decided (G6 follow-up)

The read arm took its watch of the hub as the principal of its audience, which has no window, so the hub never found a person's own native window in it: a type that the history does not record was refused with `ErrFollowNotCovered` for every reader, and a binding that followed one stayed `stale` until a refresh. The watch of a followed type is now made as the window that opened the upstream, with the principal and the transport's stamp of the call that opened it, kept past that call as the graph arm keeps them (its values, none of its cancellation; the watch ends with the upstream), so that `ownWindow` is asked of the window that follows and of nobody else. A native window of the host follows; the page of a browser and a session of the audit gateway are told, as before, that the type is not followed. Since the hub's answer is about one window, an upstream that follows types is one window's: its views share it, and two windows that open one binding each have an upstream and each run the action. An upstream that follows nothing, or only the record of its own target, is shared by the audience as before. When an action starts or stops following types, each view closes and reopens under the new sharing rule at the next refresh, reconnect or when shown again. A window that closes lets go of its watch and, through the hub, of its interest in the source, and what it holds counts against its own limits (64 watches and 64 live interests).

## A plugin's backend reads the graph through `hostgraph`: decided (G8 PR 4)

The host serves the SDK's `hostgraph` service (`sdk/graph-queries@1`, plugin-sdk v0.55.1, `pkg/v1/hostgraph`) to every plugin process that takes the binding, as it serves the activity reporter: one bind for each process generation, retired when the process ends for any reason (stop, disable, crash, restart), before its callback server stops. A native backend declines the binding (`NativeLifecycle.ServeHostGraph`) and a plugin built on an older SDK answers `Unimplemented`: neither reads a graph. The code is `resource.HostGraphServer` and `resource.HostGraphProcess` (`backend/pkg/plugin/resource/host_graph*.go`) and `plugin.ConfigureHostGraph` (`backend/pkg/plugin/hostgraph.go`).

- **Who the plugin is.** One `invocation.ForPlugin(meta.ID)` principal for each process generation. Its holder is the principal's owner, so the cursors, the handles and the watches that it is given belong to this generation. A handle opens for it and for no one else: not for another plugin, not for the next generation of the same plugin, and not after its own generation is retired. The plugin names no principal. An empty `PluginID` is its own plugin, and any other is `FORBIDDEN` before the host is asked anything, in the same words whether that plugin exists or not.
- **Where it is admitted.** `Authority.Authorize` (`internal/mcprelay/authority.go`) hands every `KindPlugin` call to `access.AuthorizePlugin` (`backend/pkg/access/plugin.go`): one of `access.PluginOperations()`, and a target that is a connection of the plugin's own plugin or names none (which the reach then expands through that plugin's connections). Nothing else is admitted. A test of the hub holds the list to the hub's own `admitsOperation`, so that the two tables say one thing and the linked read, the count of dependents and the statement are refused twice.
- **The plugin row.** What each operation is for a plugin's backend, as built:

  | Operation | SDK method | What the plugin is told |
  | --- | --- | --- |
  | `graphquery.Info` | `Info` | Whether the history can be read, and for a connection of its own whether recording is on and since when. No usage, size or settings of the history. |
  | `graphquery.Neighbourhood` | `Neighbourhood` | Its own resources and the edges that its own resources declare, without the facts of an edge. No link that keys make (`links` is off), no stub, no anchor. First-hop counts are `notCounted`: a plugin holds no proof of a whole population. Every resource has a handle and its reference. |
  | `graphquery.History` | `History` | The versions of one of its resources, or how many there are. |
  | `graphquery.Changes` | `Changes` | What changed around one resource or in the selected types and scopes of its connections. Runs are trimmed. |
  | `graphquery.Find` | `Find` | Resources by prefix, name, labels or key in its own connections, or counts of types (`notCounted`). |
  | `graphquery.Path`, `graphquery.Explain` | `Path`, `Explain` | A chain between two resources of one connection of its own, over declared relationships only. |
  | `graphquery.Diff` | `Diff` | The net difference around a resource between two instants. Runs are trimmed. |
  | `graphquery.Coverage` | `Coverage` | Since when, and when not, its own populations were observed. |
  | `graphquery.Catalog` | `Catalog` | The types, relationships and label keys of its own connections. No key kinds. |
  | `graphquery.ActionRuns` | `ActionRuns` | The completed attempts that touched its resources: the action, its outcome and what it touched. Run names are the hub's keyed names. Never who made a run or with which parameters. |
  | `graphquery.Watch` | `Watch` | Changes and trimmed runs in the selected recorded populations or root neighbourhood. Only links to selected resources are shown. At most 16 watches per generation (`MaxWatchesGuest`, the SDK's `MaxWatches`). A reader that falls behind gets a reset. |
  | `graphquery.Linked`, `graphquery.Dependents`, `graphquery.Statement` | none | Refused at the boundary and by the hub, whatever the plugin names. |

- **Recorded reads only.** A plugin cannot turn a missing recording into a live read of its own backend. A connection with no recording returns `UNAVAILABLE`; on a recorded connection `Explain` reports `notRecorded` when an end's type is not observed. A watch can wait quietly for recording. Changes and watches bind the selection, including scope, into their cursors and recheck reach and route ownership before delivery. An expiry outside the watch's reach does not reset it. Each holder has its own handle key and issuance limit. Retirement drops the key. Handles use fresh random nonces, not a visible count of other callers' reads.
- **Limits.** Each RPC takes a place of the generation and a slot of the shared pool when its request arrives, in a gRPC interceptor that runs before the SDK decodes it, so a request the SDK would refuse is charged too, once. The service itself charges nothing. `access.CallLimit(KindPlugin)` bounds one generation, `access.GuestPool` all guests together. A call that finds none waits at most a quarter of a second and is `RESOURCE_LIMIT`. The read deadline covers catalog work. Retirement cancels reads and discards pending answers. A watch holds no place while waiting for a change. Replies have a 512 KiB budget. History returns whole versions, newest first, with a `rows` truncation and no cursor that would skip an omitted tail. Watches page changes and runs, mark a cut to a run's links with `rows`, and send an `overflow` reset with the next cursor if even a short page cannot fit. Other answers that cannot be cut safely return `RESOURCE_LIMIT`.
- **Words.** A refusal of the hub reaches the plugin as the SDK's class of it with the host's sentence of that class, as a window is told it; a class the SDK has no word for is `INTERNAL` (a failed connection is `UNAVAILABLE`), and the text of an error that was not classified never reaches the plugin. A refusal of a watch is the error of `Watch` itself, before its header. Every instant is converted at the microsecond.
- **Audit.** Each RPC of the generation has one outcome, written by the same interceptor with the status the plugin was told, whoever refused it (the SDK, the host or gRPC: a request over the receive bound or one that does not decode is audited by a stats handler), including a watch at registration. Rows name the plugin, process generation, operation and its sanitized connections (a watch's root connection or the named populations' connections), never resource names, parameters or answers. Each generation emits up to 16 rows per second. The next admitted row or retirement reports how many were suppressed.
- **Transport (SDK v0.55.1).** `HostGraphProcess.ServerOptions()` goes to `ServeHostGraph`: a receive bound of `hostgraph.MaxRequestBytes`, a unary and a stream interceptor that charge and audit before the SDK decodes, and a stats handler for the requests gRPC refuses first. A watch holds its place until the host holds the watch. Mixed implicit and explicit own plugin IDs on `Path` and `Explain` are one plugin; another plugin is `FORBIDDEN`. The host passes the SDK's conformance suite with no exception.

## A plugin's page reads the graph through `useBinding`: decided (G8 PR 5a)

A plugin's page may bind `{source:'graph'}` for four reads: `neighbourhood`, `find` (count mode included), `coverage` and `info` (`PluginGraphBinding`). The plugin is bound by the loader when the bundle loads (`ownerRuntime`; production and development bundles both load through the bundle's SystemJS registry), and the runtime writes the plugin into the binding from that binding. The binding carries it by name (`viewdata.GraphBinding.Plugin`, wire member `plugin`). The window's own sections leave it empty.

- **The plugin name is an attribution, not a proof.** A page shares the JS realm of its window and the transport authenticates the window only, so any plugin's code can call the window's bound service with any plugin name. Until the permissions phase gives a page an identity the host can prove, a page has the window's reach. The narrowing below is hygiene and a stable contract. It becomes enforcement when pages get an identity: then the read moves to the plugin-ui principal (`access.AuthorizePluginUI`, `invocation.ForPluginUI`), and the binding's plugin is checked against that identity.
- **What the arm does with a page-shaped binding** (`view_graph_page.go`), before the boundary, the hub or a watch is asked: any verb but the four is `UNSUPPORTED`; every target must belong to the named plugin, else `INVALID_REQUEST` in the same words whether the other plugin exists or not, and an `info` must name a connection; links are forced off; the detail is always trimmed, even for the person's own window, so no stubs, no person links and no runs. There are no anchors, no `Linked`, no statements and no runs.
- **Its own upstream.** The plugin is part of the binding key, so a page's binding never shares an upstream with the window's own identical binding, with another plugin's page, or with another window's.
- **A page's graph binding is a snapshot; it is never followed.** It is read as the window that opened the view, once, and again only when a reader asks (`refresh`). It holds no watch of any kind: no changes watch, no state watch, no live interest, no tick entry, so nothing is charged to the window's 64 or the hub's 256 and no change wakes it. Its state says it is not followed (`stale`). A page typically refreshes on its own Refresh action or when a list it already follows changes. Window bindings, agents and plugin backends are unchanged (the earlier sentences of this row that promised live following of a page in a native window are withdrawn).
- **Correction (G8 PR 5a follow-up).** The first version read the plugin from a React `PluginContext`, which the ui-next shell never provides, so every graph binding from real plugin code was refused. The plugin is now bound when the bundle loads (`ownerRuntime`, beside `callAction` and `telemetry`), so it holds wherever the code runs and nothing in the React tree or the binding can change it. A contributor's view throws on any graph read (`extensionRuntime.ts`). Nothing here is isolation: code in the window's realm can call the service directly, name any plugin, or omit it.
- **Not changed.** The hub's `Watch` is still refused to plugin-ui principals. `ctx.history` is not removed.
- **Carried to the permissions phase.** Pages need a provable identity; then read them as `ForPluginUI` with `AuthorizePluginUI` (neighbourhood, find, coverage and info; a connection of its own plugin or none), key by holder, make the verbs a per-principal table, and decide the count proof for a page.
- **Carried.** Followed page bindings need a designed page share of the live interests and a hub-proved coverage rule: not built.

## The Graph page asks for the links a person chooses, and a stub is a node of its own: decided (G9 PR 7)

**The toggle has three states, and the default names none.** `off`, `strong` and `all` are the hub's own modes (`LinkMode`). The page sends `links` only for `off` and `all`: `strong` is what the hub does for a request that names no mode (`normalizeRequest` turns an explicit `strong` into the same key), so an untouched page asks exactly what it did before, and a page that was put back to `strong` asks the same. The choice is in the tab's memory (`UiState.links`), not in the route: it is a way of looking, and a saved link or a shared route would otherwise carry a permission-shaped parameter that the hub does not read from a route. Every read of the neighbourhood the page draws carries it (the graph, the two ends of a comparison, the changes of the axis and of the comparison, the feed that follows the graph), and a different choice is a read again of each, once.

**`all` is a read again, not a delta, and the answer is a replacement.** The hub tells the changes of a request that follows weak links as an answer to read again (`followsWeakLinks`): the connections that make weak links are watched whole, so no delta says which link opened, and every answer of the binding is a whole first page with no delta. The page has nothing to special-case for that: it applies no change in place (`readsAgain`) and reads the graph again for every change the feed delivers, in every mode. One rule had to change: the feed was bound again from the instant of the read that answered only when the host's list of deltas shrank, which a replacement never does, so a first page of changes that was cut stayed as it was and the page stopped seeing what came after it. A first page that is cut (`truncation` or a cursor) now says the same: the feed is bound again from the instant of the read that answers it. A test answers as the hub does.

**What the page follows is what it read.** A comparison that ends now follows the changes around its resource (`up`, `down`, `links` and the instant its later read is complete up to), as the graph that shows now does, so a change that only a linked connection makes reads both times again. Before, it followed the page's connection alone, in no mode.

**A stub is a node of its own and never a resource.** The scene keeps it in `Scene.stubs`, apart from `Scene.byId`, so that nothing that asks of a resource (its versions, its facts, its status, its signals, its page, a coverage unit, a version of the History view) can be given one. It is drawn as the kind in the person's words, the mark of its plugin's kind (`type:<plugin>/<type>`, the address's provider being the plugin's id), the state "unknown" and the words "Not readable", with no name, place, chip, status, activity or action, and in no frame, lane or tier. A relationship that reaches only a stub is drawn, and a lens offers no choice for it. It is not counted among the resources of the status line or of the canvas's name; a kind filter or a relationship filter hides it as it hides a resource. A rest of the pointer on it opens a card of the kind and "Not readable" and nothing else: the kit's preview admits a node drawn as `unknown` (a stub, or a resource that is only referred to), which opens nothing (`live` says whether a node opens).

**A stub is named by what can be seen of it, never by its place in the read.** Its id is made of the resource the link reaches it from (a resource the caller may read, by its address key), its plugin and type, and the kind, rule and strength of the link (`stubNamesOf`). The hub makes one stub for each such link, so no two share a name (an answer that held two would number the later). A resource that comes before it in the next read moves neither its id nor the selection, a stub that is at both times of a comparison is one node, and a link to a stub that was added or removed is marked as any relationship is; the stub itself is neither counted nor marked, since it is no resource and nothing says what it is.

**A plugin's page gets no stub unless it asks for one.** `sceneOf` draws stubs only when the words give `SceneWords.stub`. A page that gives none gets the scene it always had: no stub node, no relationship that reaches one, an empty `Scene.stubs`. The hub turns every node of another plugin into a stub for a plugin page, so a page whose words do not say what a stub is would otherwise draw nodes labelled with another plugin's type token. The host's Graph page gives the words. The strength of a link is given for every line a key made, with or without a lens (`@omniviewdev/runtime` changeset).

**A resource of another connection is let go of when its access goes.** The Graph page reads nothing about a connection but through the window's own reads. A selected resource that a link brought from another plugin or connection is kept as a removed ghost only when it is of the page's own connection; when the next read holds only a stub of it, or the read of its versions is refused or not found, the selection, what was said of it and the ghost are let go of, and nothing is asked about its old reference. A refusal is let go of as the denial of the graph is: what is drawn of the graph goes with it (the resource, its links and what opens it) and the graph is read again before the resource is exposed again. A refusal of the versions of another connection's resource is told as it comes: it is not asked again through what the page's own connection records (`doubted`), and its kind is not looked up among the page's own kinds. What the host keeps of its details (`Info`) is read for the page's own connection alone, so the details and the comparison of the versions of another connection's resource are withheld ("Details not shown", the page's own choice and not a refusal of the hub) rather than shown under the page's own policy.

**The comparison says that its links are incomplete.** `Coverage.Indexing` at either time, and `Coverage.Left` (a read of another instant than now leaves out what only the live index knows), are one mark of the comparison and of the status line, and a comparison with either never says that nothing changed: a link that is missing may only be unknown. A link to a stub that was added or removed has a mark and no row of the changes, so a comparison whose only difference is such a link says "Only links changed". A comparison that ends now reads its axis again for what is told, as the graph that shows now does.

**A probable link that only the live index makes is told (H3).** The watch of a read with `all` follows whole connections, and says which mode it serves: `WatchChanges.Links` (`json:"-"`, set by the view-data arm and by no caller). The registry matches a change of the live index against the weak rules as well for such a watch, and against the strong rules alone for every other; two watches that differ in it share no entry. The nudge and the `ResetLinks` reset are the ones a sure link already had, held to the same check: the watch is told only of a connection its reach reads, so a change in another marks nothing and moves no time. No seam member is added: the index is the host's.

The neighbourhood binding is read again and delivered because the answer differs. The changes binding with `all` is an answer that is read again, not a feed: it holds no link of the index and no delta that could say reset. Beside its answer the arm therefore compares a signal of the walk around its resource (`walkSignal`): the links that keys make between resources the reader may read, and how far the index knows their types. The walk is the one the arm already made after each such answer, to name the far connections in the watch; it is now made before the answer is compared. It is no read a person makes, so it asks for no polled type to be listed again. No instant of it is compared, and each resource is encoded once, inside the read slot and its deadline.

When the signal moves and the answer does not, the view is built again as a new generation: an equal answer in the same generation is the object the page already holds, and the page would hear nothing. The reset that says so carries the state, so it is held to the delivery's admission as the answer is, and it is of one delivery revision with the answer of the generation it announces, so that a window that waits for its budget, or has not pulled yet, is told both. Every other reset is bare, as before. The admission holds the connections the signal was read from, those of this walk and those of the last one the reader was told that it could still read when this walk began: a reader that loses one from then on, before it is handed the event, is told nothing. A walk that fails or is not made leaves the last signal as it was.

Links that end in a stub are kept apart. A change of one is no signal: the resource behind it may be one the reader is not to hear of, and a nudge for something else would tell it. A read the reader asks for itself (Refresh) compares them too, for the host's own window, which is the one that is drawn stubs.

Two limits. The watch names the connections of the root and those the current answer links to: a first probable link into a connection that no watch names is told at the next read. The sure links have the same limit, and the watch is not widened for either. A type with no source of updates is current only as of its last list, and Refresh asks for another. With both pages told, neither says "Probable as read".

**A line of a link is dashed whatever the drawing.** The scene gave `strength` only when a lens was chosen; it gives it for every line a key made, so the rings draw a probable link as the flow does.

**Not done.** No refresh button and no weak setting here (G5b PR 11). No connection picker: the request has no connection list, and the hub joins keys across every connection the caller may read.

## Not done in this change

- A **named statement** cannot keep named nodes local while letting other nodes cross connections. That needs a named-node environment selector on `StatementQuery`, separate from `Allow`.
- `DiffQuery.Allow` restricts populations, not members. `DiffQuery` has neither a member predicate before fan-out and row caps nor a continuation cursor. A denied member of a partly admitted population can therefore displace a visible difference; such a result is not exact.
- **P3: cross-connection Path and Explain check reach twice.** The window service checks both ends before looking up either catalog, then the hub builds the linked reach again for the read. Sharing that work would require binding the first check to the same invocation and keeping the execution-time eligibility check.

The seam carries no field for the direction of a catalog entry: the `inverse` column of the
statement catalog facet is the provider's, and the store that replaces the file changes its source.

Keys v3 (G5b) leaves three things to the phases that have their first use. `Beyond` is on a neighbourhood alone, and `Coverage.Dangling` is told by a neighbourhood that crosses links alone: the hub builds the
stub and the dangling count of a neighbourhood (decided above), and tells none for a path, an explanation, the changes, a diff or a statement (decided above); a linked read follows links (see above) and tells no stub and no dangling count. The table of kinds, and so the kinds that a rule of holders
compares on, is the host's: the history is told them in `Agree`, and the host derives them from the SDK's table when it admits a catalog. The live ends, which no history holds, are joined by the hub from the live key
index, never by the seam.
