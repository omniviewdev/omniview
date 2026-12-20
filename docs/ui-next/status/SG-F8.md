# Smart Graph F8 — Product surfaces

Goal: the Graph explorer, the query result graph and the Relationships section offer the structured view of F5 to F7, and the runtime and Kit parts a plugin's own graph page needs for it are exported and documented.

Worktree: `~/Repos/omniviewdev/worktrees/smart-graph/join8` · `wip/smart-graph-join8` · started from `5be06a089`. Ported from `wip/smart-graph-f8` (`4d06feb79`, an old base: its copies of the F1 to F4 Kit files were left behind).

## Progress

- 2026-12-20 — Explore starts in Rings. **Structure** (`GraphViewToggle` with `structure`) draws the neighbourhood as a flow with a lens picker, group by and the canvas's direction; upstream is before the centre and downstream after it, from the signed depth. Traffic (lanes by tier, `network` frames with crossings, each `selects` source as a boundary) is offered when a `flow` line reaches the centre, Dependencies (down, references in the spine, a cycle placed and routed back) when a `flow` or `reference` line does (`offeredGraphLenses` over `Scene.centreRoles`). A query result has the same switch with no centre (`projectResult`, `projectGraph`) and never reads neighbours; the Relationships section keeps the list and adds a Graph view of one step each way in the Ownership lens, with Open in Graph from the page's history grant. Choices are per tab, in the tab's memory (the lens by id); Explore's and the result's are apart. `DECISIONS.md` records question 3 and proposes the graph panel settings; the README no longer says a result graph is deliberately absent.

- 2026-12-20 — Found with a browser preview (the tests' doubles in the real Page, Chromium, 1280 x 800): choosing Structure adds a row to the host's toolbar, so the canvas was fitted at the old height and cut off. The Kit now fits a flow again when its box changes size while the person has not moved the view (`GraphCanvas.resize.test.tsx`); a moved view is never touched.

- 2026-12-20 — Gates: Kit `verify` steps (generate:check, typecheck, lint:css, api:check; 7,845 of 7,847 tests: `adaptiveSortedRowModel.counts` timed out at 5.3 s under a machine load of 20 and 30, `Markdown` failed in the full run and passes alone); runtime 2,723 tests, typecheck, api:check, `contract:update` (host/ui-runtime@2 revision 3, 29 additions); ui-next graph and plugins 5,691 tests; both `tsc` projects; eslint on the touched files; `lint:ui-policy`.

## Not verified

- The real host (Go, plugins, Wails): the preview ran the page over the tests' doubles. The app suite and the Pods cluster check were not run.
- The Kubernetes history topology and the Helm release page: a separate follow-up. `docs/graph/MIGRATING.md` lists what they need.
- Cycles are placed and their returning line is routed back, but the Dependencies lens does not list them in the status line (the plan's lens table says it does): that needs a Kit count.

## Dev tools

- A throwaway Vite entry over the tests' doubles (`ui-next/graph/testing.ts`, `relationships/testing.ts`) and a Playwright script, not committed. Screenshots: `~/Repos/omniviewdev/worktrees/smart-graph/artifacts/f8-join/`.
