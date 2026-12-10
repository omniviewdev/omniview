# Grouped permission matrix

[Host PR #1063](https://github.com/omniviewdev/omniview/pull/1063) supplies the kit component for [Kubernetes PR #377](https://github.com/omniviewdev/omniview-plugin-kubernetes/pull/377) on `feature/ui-next`.

Expanded mode fills the available width and keeps headers horizontal. With `columnSizing="content"`, each permission column fits its verb and marks. Spare width goes to the API group and resource names, or to the target name alone in an ungrouped table. Without this setting the data columns stretch instead. Group and target columns align, with dividers only between groups; access cells retain their dividers. The compact layout used by Pod views is unchanged.

A mark can show its values in a floating panel without moving the row. Hover and focus preview the panel; clicking or tapping pins it. Only an open panel reads the values. `Matrix.notApplicable` renders an inert shaded, hatched cell distinct from an unmarked relation. `cornerControl` puts a scope control in the existing header, including when no targets match.

## Verification

`kit verify`: 6,006 tests passed. Component typecheck, lint, and API report passed. Geometry assertions passed in Chromium and WebKit at 1440×900 and 1280×800. The surrounding fixture reports a missing-plugin-icon 404 unrelated to the matrix. Native WKWebView was not tested.

The focused matrix probe (`ONLY=matrix`) passed in Chromium and WebKit. In both engines, `get`, `list`, and `deletecollection` stayed at 32, 32, and 98 px across 330, 918, and 1358 px panes. The table filled both wider panes: as the pane grew from 918 to 1358 px, the group column grew from 122 to 250 px and the target from 299 to 611 px. Without groups, the target grew from 422 to 862 px. Only the narrow pane scrolled; the final heading and its marks remained visible at the end.

Production React static rendering: 32 rows × 8 verbs, 12 warmups, median of 41 runs. Compact: 0.275 ms. Grouped expanded: 0.252 ms. Grouped expanded with one constrained mark referencing 5,000 names per row: 0.255 ms. Closed panels did not serialize the names. Host `uptime` immediately before measurement: `14:37 up 9 days, 21:19, 4 users, load averages: 21.34 10.09 7.85`. These are render timings under load, not browser paint times or a speedup claim.
