# Smart Graph F2 — Flow layout

Goal: deterministic placement by role, tier and lane. Keep rings on their existing layout.

Worktree: `~/Repos/omniviewdev/worktrees/smart-graph/f2` · `wip/smart-graph-f2` · started from `1d494cb0c4`.

## Progress

- 2026-12-17 — Integrated F1 `fd374eda78`. 384 focused tests passed, covering both axes and 20 permutations per example, along with typecheck, 18 changed-file diagnostics, lint, styles, React Compiler, Kit build and API check. Placement alone: 5,278 bytes gzip; layout, model and shape: 14,134. Cluster 250 raw layout p95 3.589/3.787 ms first and 0.620/0.524 ms warm (right/down). Shape + layout and paths p95 6.026/6.602 ms first and 1.062/1.179 ms warm. For 4,096 inputs the latter costs 28.840/28.163 ms first and 13.160/13.547 ms warm. Cold large input remains above 16 ms.

- 2026-12-17 — Opened the rank, geometry, packing, list and independent invariant work on the verified F1 parent. Measure the built engine and record first and warm runs separately.
