# Smart Graph F2 — Flow layout

Goal: deterministic placement by role, tier and lane. Keep rings on their existing layout.

Worktree: `~/Repos/omniviewdev/worktrees/smart-graph/f2` · `wip/smart-graph-f2` · started from `1d494cb0c4`.

## Progress

- 2026-12-17 — Integrated F1 `fd374eda78`. 384 focused tests passed, covering both axes and 20 permutations per example, along with typecheck, 18 changed-file diagnostics, lint, styles, React Compiler, Kit build and API check. Placement alone: 5,278 bytes gzip; layout, model and shape: 14,134. Each run lists its pre-benchmark `uptime` load averages (1, 5, 15 minutes) and p95 times (right/down).
  - Raw layout (`place3-flow.log`, 01:00, load `8.74 5.94 5.48`): cluster 250 took 3.589/3.787 ms first and 0.620/0.524 ms warm.
  - Shape, layout and paths (`place3-shape.log`, 01:00, load `9.33 6.00 5.50`): cluster 250 took 6.026/6.602 ms first and 1.062/1.179 ms warm. For 4,096 inputs, the run took 28.840/28.163 ms first and 13.160/13.547 ms warm. Cold times exceeded 16 ms on this run.

- 2026-12-17 — Opened the rank, geometry, packing, list and independent invariant work on the verified F1 parent. Measure the built engine and record first and warm runs separately.
