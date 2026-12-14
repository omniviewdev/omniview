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
- 2026-12-13: built and committed on this branch: TC1 layout/visibility/order (b779f7e52), TC5 host store (909811b05), B5 fix (9ff906632), TC2 resize (ad912b889), RovingGroup reorder fix, Sortable ignore and keys, ColumnChooser (40fa802a1), TC4 field columns (5ebdd333c), chooser on list pages (5937ae41f), header drag reorder. Red test committed before each fix.
- 2026-12-13: Opus diff review found 1 P1, 2 P2 and 3 P3. All fixed red-first: c9c311946..4dabc03e4.
- 2026-12-13: CI-equivalent sweep. Branch-caused failures fixed: dea6a33b9 (Pods check sort button name), c1f6be9c2 (seam healthy sort button). Probe text 0a6d2879e; register rows MNR-T18..T20 and guards G-C1..G-C19 in d4c3c3db1. Probes detail, fonts, kit, shell, strip and table, and some seam phases, fail identically at the merge base 9b0c1155b.
- 2026-12-13: Kubernetes plugin: worktree ~/Repos/omniviewdev/worktrees/k8s-table-columns, branch ui-next-table-columns, commits 85250717 (red) and 160a35f4. The plugin's vendored kit needs a re-vendor after the host merges.
- 2026-12-13: after-numbers campaign in progress (`docs/ui-next/baseline/columns/AFTER.md`).
- 2026-12-14: the three open findings of AFTER.md investigated (sections 6 to 8). The second commit after a drag's release was the bench's own reset (fixed in `harness.resetColumns`; the kit was right and has no change). The column toggle and move cost is real and small against the kit before, in the same run (+8 to +33 % layout, +17 to +27 % style, `sn` too; script time -30 to -37 %), not bisected. The native paint records are empty ones (under 10 µs), not the handles; cause not found, no cost. Dev tools: `bench/table/page/trace.ts` with `columns.mjs --trace` (who asked for a commit: a React-internals trace of setters, lanes and commits), `columns.mjs --pages name=dist` with `config@name` and `OV_BENCH_KIT_DIR` (a page built against an earlier kit, measured in the same rounds) and `columns-control.sh`, `after-report.mjs control`, `native/paint.sh` with `NTC.css` and `NTC.inspect` of `pods.wkperf.js`, and the paint split of `native/phases.mjs`. Load of every run: AFTER.md section 2.

## Mock deviations
- A column the person has not seen joins after its previous declared column (neighbour-join). The mock appends it at the end.
- Pods keeps Namespace shown: this plugin's rows are one line, and Namespace is a column of its own.

## Mapping to the later plans
- Scope = the list's `resourceType` VisualKey (placements spells it `kubernetes/k8s:/pods`, composable views `k8s:core/pods`), else `page:<pageId>`.
- Stored shape `{version:1, lists:{[scope]:{columns:[{id,hidden?,width?}]}}}` = placements' `lists` plus `width`, in px including padding. It moves into the composable views `omniview.view/v1` `list` document as a storage swap.
- Field column ids are `<fieldId>:<key>`.

## Backend catalog
- TANGENTIAL, `wkperf_inspector_frontend.js`: the Screenshots instrument overloads native recordings. Fixed in PR #1112.
- TANGENTIAL, eslint ignores: gitignored bench output (`bench/**/.dist*`, `bench/**/.cache`) gives about 376 false lint errors in a working tree. CI is unaffected.
