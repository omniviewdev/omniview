# Smart Graph F1 — Shape and membership

Goal: bounded flow drawings with lossless access to the original membership. Migrate the tier contract in Kit and the Helm lab.

Worktree: `~/Repos/omniviewdev/worktrees/smart-graph/f1` · `wip/smart-graph-f1` · based on locally green `3cdc1c8925` ([F0 PR #1317](https://github.com/omniviewdev/omniview/pull/1317)). Helm lab: sibling `helm` at `46f9708` on `wip/smart-graph-helm-lab`.

## Progress

- 2026-12-17 — Review pass `dfd64a17e0`: 362 tests passed, including bounded rendering, original keyboard identity, deep frame folding and paginated lists. Kit types, lint, styles, API, compiler probe, changed-file diagnostics, Helm build and 127 gallery routes passed. Baseline at 01:50: load averages 7.26 / 9.36 / 7.72 (`uptime`), Node p95 in ms, 20 first / 60 warm, shape + placement + routes. At 250 nodes: right 4.300 / 0.862, down 4.354 / 0.890. At 4,096 nodes: right 20.632 / 7.811, down 20.616 / 7.908; 235 nodes and 887 connections drawn. This measures the isolated membership checkpoint, not browser frames or the subsequent router.

- 2026-12-17 — First join: 310 focused tests, typecheck, Kit build and API checks, and the linked Helm lab build passed. Addressing folded membership, frame closure and selection races from independent review before the final bench and visual pass.

- 2026-12-17 — #1279 supplies `CanvasNode` and `CanvasEdge`, #1286 the hub model, #1260 shared helpers. F0 verified locally, CI pending. Started the Kit contract, fixture, shape, integration, text alternative, Helm and acceptance work. Verify focused suites, diagnostics, API reports, all six graphs in the built Kit site, and the Helm lab before publication. Keep F1 isolated until the upstream head is green.
