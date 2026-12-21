# Smart Graph F13 — Cleanup and docs

Goal: confirm that each "Today" of the plan's cleanup table is gone from every repository, document the structured view, the lenses, steady placement, live status, motion and the plugin hints, give every row of the plan's budget table a number or a dated "not yet measured", and add the plugin author page on graph hints.

Worktree: `~/Repos/omniviewdev/worktrees/smart-graph/join13` · `wip/smart-graph-join13` · on `origin/main` `e7f36e86d` (#1430: F0 to F12, with F11's chips, hover cards and findings). The branch was written on `d4be74019` (#1427); F11 landed while it waited for review and it was rebased onto it, with one conflict, in the imports of `words.ts`.

## Progress

- 2026-12-20 — Walked the cleanup table against the host, the Kubernetes tree (`wip/smart-graph-k8s-ui`, `a7865261`) and the Helm tree (`wip/smart-graph-helm-lab`, `5b7eae0`), read only (the table and its commands are below). One "Today" was left in the host: the host engine of the `theme-live` check (`ui-next/plugins/fixture/theme-proof/graph.mjs`) drew each line from `x1`, `y1`, `x2`, `y2`, `cx` and `cy`, which `GraphSceneEdge` no longer has, so its canvas would have drawn no line. It strokes `graphPathData(edge.path)` now. Two statements were stale and are corrected: "Not the layered layout… made whole each time" in `ui-next/graph/README.md`, and the proposal `docs/ui-next/slices/kit-node-graph.md`, which now says what replaced it. Nothing in either plugin tree changed.
- 2026-12-20 — The F8 gap: the status line of a flow counts the connections that loop back ("1 connection loops back"). `cycleCount` in `GraphCanvas.tsx` counts the lines the ranker turned back (`FlowMetadata.reversed`) as originals, through `ShapedGraph.bundles`, and `Words.cycles` says it. It is a static chip beside the "Graph reductions" group, and the live region of the status line says it after the caller's own sentence and the count of what waits. [Decision](../../graph/DECISIONS.md#the-status-line-counts-the-connections-that-loop-back-f13).
- 2026-12-20 — Docs: `ui-next/graph/README.md` (What Structure draws, Structure stays still, Live status and motion, Plugin hints), the GraphCanvas guidance of the Kit reference (`packages/kit-docs/content/collections.ts`), the plugin author page [`docs/plugins/graph-hints.md`](../../plugins/graph-hints.md), and the F4 and F5 entries of `docs/graph/MIGRATING.md`, which the plan's migration table lists and the file lacked.
- 2026-12-20 — Budgets: every row of the plan's table (lines 702 to 713) has a number or a dated "not yet measured" in [`budgets.md`](../../graph/budgets.md#smart-graph-budgets-row-by-row-f13). Rows 702 to 706 and 708 were measured on `d4be74019` with cards 44 high and again on `e7f36e86d` with F11's cards 64 high, the second time alternating with an F10 tree so that both saw the same host; the loads were 5.8 to 16.5, none under 4. Warm holds and the first call does not for rows 702, 703 and 705; row 704 is within a millisecond of its budget at best and is not shown met; rows 706, 708, 710, 711 and 713 hold; rows 707 and 709 hold as counts, with no native frame time yet; row 712 does not hold (31,709 bytes gzip for `layout`, `model`, `shape` and `route`, against 9,720 for the same entries before F0: 21,989 added, 20,000 allowed). With the taller cards no cell of the two benches moved by more than 3 ms at the lowest of the runs, and the Graph page costs the same in the F10 tree and in this one.
- 2026-12-20 — Review of #1431, six findings: (1) row 704 says it is not shown met; (2) the plugin page says the Kubernetes `graph` section ships with omniview-plugin-kubernetes#448, which is not merged; (3) this file; (4) the loop count stands beside the "Graph reductions" group, not in it, and a graph whose only note is a cycle draws no empty group; (5) the live region says the count, like the waiting count, with tests; (6) the wording of the tests in the decision. A control for each of (4) and (5) fails the test it is named for: the chip back inside the group, the group always drawn, and the count left out of the live region.
- 2026-12-20 — Rebased onto F11 (`e7f36e86d`). The docs now say what F11 changed: cards are 184 by 64 and carry chips, a findings badge and a hover card (README, "What Structure draws"); a flow always asks the host's chip facts, so the Graph page reads it again for each change it is told, at most once in 1.5 s; the host's chip facts and `statusSince` fill the places that are left of the 16 names and take none from a pack, and the host's chips come before a pack's (README, plugin page); `DECISIONS.md` no longer says the rows were not measured again; row 711 is measured by the demand hook's tests (23 in the runtime, the kit's `visibleNodes` tests and the page's `GraphSignalObserver` tests).

## Audit of the cleanup table

Each "Today" of the plan's table, with the search that shows it gone. The ids are the commands in the next section; "hits" is what the command printed on this tree. The counts are the same on `d4be74019` and on `e7f36e86d`.

| # | Today, and what replaces it (phase) | Command | Hits | Result |
| --- | --- | --- | --- | --- |
| 1 | `layers` layout, no caller: deleted, the kinds are `rings` and `flow` (F0) | c01, c01b | 2, 1 | Both hits of c01 are tests that pass `layout="layers"` and expect a `TypeError` (`rows.test.ts`, `GraphCanvas.list.test.tsx`). `GraphLayoutKind` is `'rings'`. Gone. |
| 2 | `CanvasNode.rank`: `tier` (F1) | c02, c02c, c02b | 0, 2, 7 | No `readonly rank` in the type or in the API report; `tier` is on `CanvasNode` and `GraphLane`. The seven hits in the Kubernetes tree are all `ui/src/history/versions.ts`: a local sort key of the version rows of the History tab, not a graph node. Gone. |
| 3 | Health faked with two Pod kinds (Helm): `CanvasNode.status` (F9, F8) | c03, c03b | 0, 2 | `releaseGraph.ts` has one `pod` kind and sets `status: reading` only while live status is on. Gone. |
| 4 | `flow.ts` laid out whole on every change, no long-edge handling: the rebuilt engine and the steady placer (F2, F5) | c04, c04b | 1, 1 | `reserveCorridors` (a corridor for a long line) and `steady.ts` exist. The README line that said a flow is made whole each time is corrected. Gone. |
| 5 | Scene edge as `x1, y1, x2, y2, cx?, cy?`: one `path` (F3) | c05, c05b | 0, 3 | `d4be74019` had three lines in `ui-next/plugins/fixture/theme-proof/graph.mjs` (32 to 34), the host engine of the `theme-live` check. Fixed in this change. Gone. |
| 6 | Parallel-edge quadratic bend: bundles with a count (F3) | c06 | 0 | Gone. |
| 7 | Pan and zoom as a transform on an inner `<g>`: one composited wrapper (F4) | c07 | 0 | Gone; `GraphCanvas.test.tsx` counts the commits of a drag and a wheel burst. |
| 8 | Labels dropped above 150 nodes: detail by zoom, the constant stays for `rings` (F4) | c08 | 6 | Defined in `geometry.ts` and read by rings only: in `GraphCanvas.tsx` behind `stays &&`, and in `layout.ts` after the early return of `layoutFlow`. Gone for `flow`, kept for `rings` as planned. |
| 9 | `step: Math.abs(node.depth)`: signed depth, `rings` still uses the absolute value (F7) | c09, c09b | 0, 1 | `step: lens === undefined ? Math.abs(node.depth) : node.depth`. Gone. |
| 10 | `ReadEdge` without sense, origin, via (F7) | c10 | 3 | `read.ts` declares all three. Gone. |
| 11 | Private `sceneOf`, `sameNeighbourhood`, `settledMillis` in the Kubernetes plugin (F7) | c11 | 3 | The three definitions are the runtime's (`scene.ts`, `refresh.ts`). None in the Kubernetes tree, the Helm tree or `ui-next`; the plugin's tests import them from `@omniviewdev/runtime/ui/v2`. Three test helpers of the kit are also called `sceneOf`: each makes or reads the kit's own drawing scene in a test, and none is a copy of the runtime's function. Gone. |
| 12 | Plugin handle passes five request keys and forces `links: 'off'`: passes `attributes`, `links` is opened by graph G8 (F7) | c12, c12b | 1, 2 | `historyHost.ts` passes `request.attributes` and filters the answer to the names asked for. `links: 'off'` stays by design: the row leaves it to G8. Done as the row says. |
| 13 | Hand-set `rank`, hand-built groups, made-up data (Helm): a lens over release data (F8) | c13, c13b | 0, 6 | The three topology files have no `rank`, no `tier:` and no hand-built `groups`; `releaseGraph.ts` draws through `projectGraph` and `graphLenses`. The data is still the lab's: the plan lets the page run on lab data until the Helm roadmap brings real release data. Gone, with that exception. |
| 14 | Palette reads three status roles: all seven (F9) | c14 | 7 | `palette.ts` reads `healthy`, `running`, `progress`, `attention`, `error`, `stopped` and `info`. The old `success`, `error`, `warning` and their fills are still in the public `GraphPalette` for a host engine and nothing in the repository reads them; removing them breaks the kit's API, so that is for a proposal, not for this change. Gone. |
| 15 | "No geometry transition anywhere": a scoped exception beside the rule, and the reduced-motion check on both gates (F10) | c15, c15b | 2, 2 | The exception is written in `GraphSceneView.module.css` and in `DECISIONS.md`. The only `matchMedia` of the canvas is in `motionGate.ts`, which reads the window's setting and the system's preference. Other parts' comments that say "no geometry transition" are about those parts and are still true. Gone. |
| 16 | "Deliberately absent: a graph view of a result" (README, F13) | c16 | 0 | Gone. The README describes the switch of a result's Graph view ("A Query result has the same switch…"). |
| 17 | Budget row recorded as "Not measured here" (F5) | c17 | 0 | Gone: the row holds a measured number. |

Where a removed name remains by design (c18): `docs/graph/MIGRATING.md` names `CanvasNode.rank` and the `layers` layout in the entries that say what replaced them, and the proposal `docs/ui-next/slices/kit-node-graph.md` names `CanvasNode.rank` in the note that says it was renamed. This file names what c16 and c18 search for, so they leave it out.

## Commands

From the host worktree. `HELM` and `K8S` are read only.

```sh
cd ~/Repos/omniviewdev/worktrees/smart-graph/join13
K8S=~/Repos/omniviewdev/worktrees/smart-graph/kubernetes
HELM=~/Repos/omniviewdev/worktrees/smart-graph/helm
G=(--glob '!node_modules' --glob '!dist')
GC=packages/kit/src/components/GraphCanvas

rg -n "layout=.layers|layout: 'layers'" packages ui-next "${G[@]}"                              # c01   2
rg -n "GraphLayoutKind =" packages/kit/src                                                      # c01b  1
rg -n "readonly rank" $GC/types.ts packages/kit/api/kit.api.md                                  # c02   0
rg -n "\brank\b" $K8S/ui/src/history $HELM/ui/src/Topology.tsx $HELM/ui/src/releaseGraph.ts $HELM/ui/src/upgradeTopology.ts   # c02b  7 (history/versions.ts)
rg -n "readonly tier" $GC/types.ts                                                              # c02c  2
rg -n -i "pod-ready|pod-healthy|pod-failing|podOk|podBad|healthyPod|unhealthyPod" $HELM/ui/src  # c03   0
rg -n "reading\?: Reading|status: reading" $HELM/ui/src/releaseGraph.ts                         # c03b  2
rg -n "export function reserveCorridors" $GC/flow.ts                                            # c04   1
ls $GC/steady.ts                                                                                # c04b  1
rg -n "edge\.(x1|y1|x2|y2|cx|cy)\b|\b(line|e)\.(x1|y1|x2|y2|cx|cy)\b" packages ui-next docs "${G[@]}"   # c05   0
git grep -nE "edge\.(x1|y1|x2|y2|cx|cy)([^0-9A-Za-z_]|$)" d4be74019 -- packages ui-next docs    # c05b  3, all theme-proof/graph.mjs
rg -n -i "bend|quadratic|parallel" $GC/geometry.ts                                              # c06   0
rg -n "<g transform|transform=\{" $GC/GraphSceneView.tsx                                        # c07   0
rg -n "LABELLED_NODE_LIMIT" packages ui-next "${G[@]}"                                          # c08   6
rg -n "step: Math\.abs\(node\.depth\)" packages ui-next "${G[@]}"                               # c09   0
rg -n "step: lens" packages/omniviewdev-runtime/src/graph/scene.ts                              # c09b  1
rg -n "readonly (sense|origin|via)\?" packages/omniviewdev-runtime/src/graph/read.ts            # c10   3
rg -n "(function|const|let)\s+(sceneOf|sameNeighbourhood|settledMillis)\b" $K8S $HELM ui-next packages/omniviewdev-runtime/src "${G[@]}"   # c11   3, all the runtime's
rg -n "request\.attributes" ui-next/plugins/host/historyHost.ts                                 # c12   1
rg -n "links: 'off'" ui-next/plugins/host/historyHost.ts                                        # c12b  2
rg -n "\brank\b|\btier:|groups: \[|groups = \[" $HELM/ui/src/Topology.tsx $HELM/ui/src/releaseGraph.ts $HELM/ui/src/upgradeTopology.ts   # c13   0
rg -n "projectGraph|graphLenses" $HELM/ui/src/releaseGraph.ts                                   # c13b  6
rg -n "statusPaint\('" $GC/palette.ts                                                           # c14   7
rg -n -i "geometry transition" $GC docs/graph                                                   # c15   2
rg -n "matchMedia" $GC --glob '!*.test.*'                                                       # c15b  2, both in motionGate.ts
rg -n -i "graph view of a result" ui-next docs --glob '!docs/ui-next/status/SG-F13.md'          # c16   0
rg -n -i "not measured here" docs/graph                                                         # c17   0
rg -n -c "CanvasNode\.rank|layout=\"layers\"|The .layers. layout was removed" docs "${G[@]}" --glob '!docs/ui-next/status/SG-F13.md'   # c18   MIGRATING.md 2, kit-node-graph.md 1
```

The hit counts above are what each command printed on this tree. The Kubernetes tree is on `wip/smart-graph-k8s-ui` at `a7865261` and the Helm tree on `wip/smart-graph-helm-lab` at `5b7eae0`, so these are searches of those two trees and not of a plugin's released code: omniview-plugin-kubernetes#448, the open pull request of the Kubernetes F8 work, is not merged.

## Acceptance

| Plan, "Done when" | Evidence |
| --- | --- |
| A search for each removed name finds nothing | The table above: c01 to c17 print nothing or only what stays by design (the two refusal tests of the removed layout, the rings use of `LABELLED_NODE_LIMIT`, the runtime's own definitions, the two `links: 'off'` of G8's row, the seven status roles that the palette now reads, the exception that is written beside the rule). |
| The docs build | `pnpm --filter @omniviewdev/kit-docs build`: see Gates. |
| Every budget row is accounted for | The twelve rows of "Smart Graph budgets, row by row (F13)" in `docs/graph/budgets.md`: a number, or a dated "not yet measured" for rows 707 (frame time with cards) and 709 (native dropped frames). Row 711 is measured by tests since #1430 merged. |
| The Kit's GraphCanvas docs and the README describe the structured view, the lenses and the plugin hints | `packages/kit-docs/content/collections.ts` (GraphCanvas guidance), `ui-next/graph/README.md`, and `docs/plugins/graph-hints.md` for plugin authors, whose example parses with the host's own `ParsePack`. |
| The plugin author guide gains a page on graph hints | `docs/plugins/graph-hints.md`, linked from `docs/plugins/MIGRATING.md`, `docs/graph/MIGRATING.md` and the README. |

## Gates

On `67d850232` and these documentation changes, 2026-12-20, one after another on a busy machine (one-minute load 9.7 to 17.5; none of them is a timing):

- `pnpm --filter @omniviewdev/kit run verify`: exit 0; 355 test files and 8,265 tests passed, with the API report, the type check and the dist check.
- `pnpm --filter @omniviewdev/kit-docs build`: exit 0; Storybook built. It was run on a clean `packages/kit`, because the build refuses uncommitted changes there.
- `pnpm exec vitest run ui-next/graph ui-next/plugins`: 256 files, 5,827 tests passed, 3 skipped.
- `pnpm exec vitest run packages/omniviewdev-runtime/src/hooks/metric/useGraphSignalDemand.test.tsx`: 23 passed (row 711), run on the rebased tree before the documentation changes.
- `eslint --report-unused-disable-directives` on `GraphCanvas.tsx`, `words.ts`, the two GraphCanvas tests that cover the loop count and `theme-proof/graph.mjs`: no message.
- `pnpm lint`: **exit 1, and the cause is on `main`, not in this branch.** `lint:native` (oxlint) reports three errors, all `typescript(prefer-nullish-coalescing)` at `ui-next/appearance.tsx:104:99`, `:133` and `:163`, and two warnings, which is the limit of `--max-warnings 2`. That file and `.oxlintrc.json` are identical to `origin/main` (the file was last changed by #1421, `e27d44697`); the lint was not run on a separate checkout of `e7f36e86d`. The chain stops at that step, so the others ran apart and passed: `node scripts/lint-compat.mjs` (0 errors, 6 warnings), `lint:ui-policy` and `lint:css`; `oxlint` on `packages/kit/src/components/GraphCanvas`, `ui-next/graph` and `ui-next/plugins/fixture` finds nothing.

## Not done, not verified

- No bench ran at a one-minute load under 4. The runs with 64-high cards were at 5.8 to 16.5, with 15-minute averages of 24 to 33, and the same first call differed by a quarter to three quarters between runs (250 nodes right: 6.5 and 11.2 ms; 4,096 inputs right: 25.0 and 32.6 ms). A row within a millisecond of its budget (704) is marked, and every first-call figure is a figure at that load. The two heights are compared by the lowest of the runs of each, not by a pair at one instant.
- The Graph page in Structure has never been timed: the page bench drives Rings, and the page draws Rings until a person chooses Structure.
- Native WKWebView: no `wkperf` trace of the flow with cards (frame time of a pan, row 707; dropped frames of a batch, row 709). Motion ships off until one is taken.
- The size of the engine (row 712) is a one-off esbuild bundle, not a gate; the kit has no size report and the plan adds none.
- The `theme-live` check itself (nightly, needs a built host and Playwright) was not run after the fixture engine's change. `graphPathData` writes SVG path data (`M…L…`, `Q…`, `C…`), which `Path2D` takes.
- Not run: the root `pnpm test` as a whole, both `tsc` projects, the kit probes, the seam and the Pods cluster check. The kit's own type check and tests ran in `verify`.
- Side findings, not changed: the `GraphPalette` fields `success`, `error`, `warning` and their fills are read by nothing; `docs/graph/DECISIONS.md` records no answer for open questions 1, 2, 6 and 7 (the build took the suggested answers).

## Dev tools

Not in the repository, kept in `/tmp/f13`: `when_quiet.sh MAX_LOAD MAX_WAIT -- command` waits until the one-minute load average is under `MAX_LOAD` and prints the load before and after (a bench that never saw a quiet machine says so instead of printing a number); `bench64.sh` runs `flow.bench`, `shape.bench` and `steady.bench` twice with the load around each run, and `paired.sh` does the same alternately in this worktree and in the F10 worktree (`wip/smart-graph-join10`, whose `GraphCanvas`, `ui-next/graph` and runtime `graph` folders do not differ from `d4be74019`); `audit2.sh` is the block of commands above with their counts; `size.mjs` bundles `layout`, `model`, `shape` and `route` with esbuild (`bundle`, `minify`, `packages: 'external'`, entries re-exported from `stdin`) and gzips the output at level 9, as F2 and F3 did, for row 712. The browser rows ran as `KUBERNETES_SOURCE=<a Kubernetes checkout> pnpm bench:render bench/render/graph-canvas.bench.tsx` and `…/graph-delta.bench.tsx`, after a build of the kit, which they read from `dist`.
