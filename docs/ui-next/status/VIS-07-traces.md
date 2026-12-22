# VIS-07: reduce LineChart trace construction work

`../worktrees/vis-treemap`, `wip/vis-line-traces`. Reduce allocations when replacing series in the existing DetailPage chart. Preserve the path geometry, gap semantics and public API. No inspection or annotation props in this change.

- 2026-12-22: Split from the private linked inspection experiment for independent review. Compare production builds against `7d94ea836b` with two 1,440-sample series.
- 2026-12-22: Reuse each run for the line and optional area. Collect in-window readings and timestamps together. Production Chromium ABBA/BAAB, two plots, one filled, 128 updates per arm and speed; synchronous React update through forced layout, not paint. Native median/p95 2.8/3.8 → 2.3/3.0 ms, 6× CPU throttle 19.3/33.1 → 18.0/24.1 ms. Busy machine; directional, not an SLA.
- 2026-12-22: Kit verify passed (8,625 tests), focused lint and 104 DetailPage tests passed. Chromium and WebKit matched all 480 tip texts and three SVG paths before and after replacement against main. No live plugin, host or native WKWebView exercise. No API change.
