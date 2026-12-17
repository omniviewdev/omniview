# Smart Graph F1 — Shape and membership

Goal: bounded flow drawings with lossless access to the original membership. Migrate the tier contract in Kit and the Helm lab.

Worktree: `~/Repos/omniviewdev/worktrees/smart-graph/f1` · `wip/smart-graph-f1` · based on locally green `3cdc1c8925` ([F0 PR #1317](https://github.com/omniviewdev/omniview/pull/1317)). Helm lab: sibling `helm` at `46f9708` on `wip/smart-graph-helm-lab`.

## Progress

- 2026-12-17 — Rebased the worktree onto reviewed F0 `63bc3c757c`. 334 focused tests passed, including exact list membership, stacked neighbours, explicit closure, self-loop focus and keyboard handoff. Kit types, lint, styles, API check, compiler probe, changed-file diagnostics and Helm production build passed. Node shape + layout + routes p95 (ms, 20 first / 60 warm): 250 nodes right 4.736 / 1.136, down 4.596 / 1.043; 4,096 nodes right 25.488 / 12.593, down 25.789 / 12.566. The latter draws 235 nodes and 881 connections. This is not a browser frame measurement.

- 2026-12-17 — First join: 310 focused tests, typecheck, Kit build and API checks, and the linked Helm lab build passed. Addressing folded membership, frame closure and selection races from independent review before the final bench and visual pass.

- 2026-12-17 — #1279 supplies `CanvasNode` and `CanvasEdge`, #1286 the hub model, #1260 shared helpers. F0 verified locally, CI pending. Started the Kit contract, fixture, shape, integration, text alternative, Helm and acceptance work. Verify focused suites, diagnostics, API reports, all six graphs in the built Kit site, and the Helm lab before publication. Keep F1 isolated until the upstream head is green.
