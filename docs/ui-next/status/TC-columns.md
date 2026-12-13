# TC: table columns (visibility, field columns, resize, reorder)

Goal: column visibility, custom data-field columns, user resize and width, and reorder for the kit `DataTable` and every list that uses it, with rendering performance held or improved and proven before/after.
Worktree: `/Users/joshuapare/Repos/omniviewdev/worktrees/ui-next-table-columns`. Branch: `ui-next-table-columns` (from origin/main 9b0c1155b).

Owner decisions (2026-12-13): one `layout`/`onLayoutChange` interface; interim store on runtime `pluginData` per type until the composable-views view document (`omniview.view/v1`, kind `list`) exists, which is where column choices are saved. Host and Kubernetes plugin `feature/ui-next` in scope. Reorder through the chooser and header drag (header drag only if it measures clean).

## Log
- 2026-12-13: investigation done (plans digest, kit table map, perf tooling). Baseline bench, column bench harness and native wkperf recipe started. Load average 11-15.

## Dev tools
- `bench/table/columns.mjs` (in progress): column workloads CR0/CR1/CV/CO/CH.
- `bench/table/native/` (in progress): native wkperf workload.
- 2026-12-13: native wkperf recipe works (`bench/table/native/`). Found that the Inspector frontend's Screenshots instrument loaded WebContent to 72-90% CPU and dropped the socket at about 25 s; patch `inspector-no-screenshots.patch` applied at build only. Earlier native wkperf numbers (FLK, PERF-list) were taken under that load. Smoke capture on 535 Pods: vscroll/hscroll p95 19 ms, 0 frames over 20 ms.
- 2026-12-13: baseline done (`bench/table/results/BASELINE-columns.md`, frozen dists `bench/table/.cache/dist-base-*`). Counts match 2026-11-16: 19 elements per row, 0 row renders per update. Kit frame work is 2-3x the plain-div control. Finding: B5 fit plan p95 now 6.8-9.8 ms (Chromium) and 7.5-8.1 ms (WebKit) at 5,025 real rows, over the 8 ms budget in some cells; more flex columns make it worse, so caching per row object goes in the plan.
- 2026-12-13: permanent Screenshots fix pushed as PR #1112 (worktree ../worktrees/fix-wkperf-inspector-screenshots). Once it merges, stage.sh drops its build-time patch.
- 2026-12-13: column campaign done (`docs/ui-next/baseline/columns/COLUMNS-CAMPAIGN.md`). Resize decision: P-B. A drag writes `<col>.style.width` and the table width directly, one write per frame, and the release makes one commit. Measured: 1 commit, 0 rows rendered, style 7.6 ms (old table 662 ms, P-A 106, P-C 136). Follow latency 0.9 ms. 0.1 % of frames over 20 ms at 4x CPU (old table 39.8 %). `content-visibility` has no effect on native table rows, so it is dropped. Visibility and reorder cost 1 commit and 28 rows per press.
- 2026-12-13: B5 cause found: dee6faa82 (#523) added longestIndexes to every cold plan, 2.53 ms of the 2.64 ms rise (`B5-PROFILE.md`). Prototype of fixes 1-3 measured cold p50 1.5-1.9 ms in Chromium; the first call per page fell from 14-19 ms to 5-7 ms. Queued as its own row after TC1 (TableFit owner). Plan v2 recorded; TC1 (kit) and TC5 (host store) in progress.
