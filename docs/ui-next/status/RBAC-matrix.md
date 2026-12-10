# Expanded matrices with grouped targets and cell details

Host: `~/Repos/omniviewdev/worktrees/rbac-matrix-host`, branch `wip/ui-next-rbac-matrix-kit`. [Host PR #1063](https://github.com/omniviewdev/omniview/pull/1063). Consumer: `~/Repos/omniviewdev/worktrees/rbac-matrix-k8s`, from `origin/feature/ui-next`; [Kubernetes PR #377](https://github.com/omniviewdev/omniview-plugin-kubernetes/pull/377).

- 2026-12-10: The initial compact permission matrix matched live cluster rules, but left most of the page unused. The first expanded layout put names below the row title. The owner rejected that layout because its button and expanding list displaced adjacent rows.
- 2026-12-10: The replacement uses consecutive row groups, a separate aligned target column, and no internal dividers in those two columns. Access cells retain their dividers. Expanded mode fills the available width; its headers tilt 20° from horizontal. The default layout remains content-width.
- 2026-12-10: A constrained cell can supply exact values on its mark. Hover and focus preview them in an anchored panel; touch or click pins the panel. Only an open panel materializes its values. No row disclosure remains. The plugin checks support before rendering a grid with this contract.

## Dev tools and checks

`kit verify`: 6,003 tests passed, including API and vocabulary checks. Scoped ESLint passed. The container probe checks geometry in Chromium and WebKit at 1440×900 and 1280×800. All matrix geometry assertions passed; the probe also reported unrelated fixture asset 404s. No native WKWebView run.

Production React static rendering: 32 rows × 8 verbs, 12 warmups, median of 41 runs. Compact: 0.258 ms. Grouped expanded: 0.247 ms. Grouped expanded with one constrained mark referencing 5,000 names per row: 0.248 ms. Closed panels did not serialize the names. Host `uptime` immediately before measurement: `14:19 up 9 days, 21:01, 4 users, load averages: 16.55 9.17 6.90`. These are render timings under load, not browser paint times or a speedup claim.
