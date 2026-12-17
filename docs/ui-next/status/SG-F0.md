# Smart Graph F0 — GraphCanvas baseline

Goal: measure current flow and candidate renderers, remove the unused layers layout, and establish six shared examples. Keep rings unchanged.

Worktree: `~/Repos/omniviewdev/worktrees/smart-graph/f0` · `wip/smart-graph-f0` · base `edbd582dee2386265660d86aaf156fd103ad73b0` from `origin/main`.

## Progress

- 2026-12-16 — Opened the isolated worktree. Next: fixtures, bench, renderer comparison and layers migration. Reference webview timings are not yet established.
- 2026-12-16 — Removed the centred chain layout, updated the consumer guide and added a scenario selector to GraphCanvas examples. Next: run the shared fixtures and verify the revision-pinned reference. G9 #1296 remains open; F1 stays gated.
- 2026-12-16 — Created native profiling workspace `sg-profile`, SDK v0.47.0. The managed preflight needs protocol evidence; the separate profiling build uses `task build:wkperf UI=next`. Compare synthetic workloads separately from product measurements.

- 2026-12-16 — Benchmarked six graphs both ways (load 6.37 / 8.39 / 7.64). Recorded a native synthetic renderer comparison (load 7.58 / 8.39 / 7.46) and browser screenshot probes. The first recording had partial profiler overlap and was excluded. HTML with SVG lines is provisional; Windows and Linux webviews remain unmeasured.

## Dev tools

The Smart Graph tracker in the Roadmap 2026 vault indexes evidence and recovery steps. Keep raw measurements separate from design references.
`pnpm bench packages/kit/src/components/GraphCanvas/flow.bench.ts --run` measures the existing layout. `task build:wkperf UI=next`, `bench/table/native/stage.sh bundle` and `wkperf-wails record --webkit --presentation --script` ran the temporary synthetic workload with an empty profile. Native Timeline records were grouped by `console.profile` intervals. Playwright WebKit and Chromium compared screenshots at both viewports.
