# Grouped permission matrix

[Host PR #1063](https://github.com/omniviewdev/omniview/pull/1063) supplies the kit component for [Kubernetes PR #377](https://github.com/omniviewdev/omniview-plugin-kubernetes/pull/377) on `feature/ui-next`.

Expanded mode fills the available width and keeps headers horizontal. Use `columnSizing="content"` to size columns to their headings and marks, leaving unused space after the table. Without this setting, expanded columns stretch. Group and target columns align, with dividers only between groups; access cells retain their dividers. The compact layout used by Pod views is unchanged.

A mark can show its values in a floating panel without moving the row. Hover and focus preview the panel; clicking or tapping pins it. Only an open panel reads the values. `Matrix.notApplicable` renders an inert shaded, hatched cell distinct from an unmarked relation. `cornerControl` puts a scope control in the existing header, including when no targets match.

## Verification

`kit verify`: 6,006 tests passed. Component typecheck, lint, and API report passed. Geometry assertions passed in Chromium and WebKit at 1440×900 and 1280×800. The surrounding fixture reports a missing-plugin-icon 404 unrelated to the matrix. Native WKWebView was not tested.

With content sizing, `get` and `list` measured 32 px and `deletecollection` measured 98 px in both engines. Those widths stayed constant at 330, 918, and 1358 px. Only the narrow pane scrolled; the final label remained visible after scrolling.

Production React static rendering: 32 rows × 8 verbs, 12 warmups, median of 41 runs. Compact: 0.275 ms. Grouped expanded: 0.252 ms. Grouped expanded with one constrained mark referencing 5,000 names per row: 0.255 ms. Closed panels did not serialize the names. Host `uptime` immediately before measurement: `14:37 up 9 days, 21:19, 4 users, load averages: 21.34 10.09 7.85`. These are render timings under load, not browser paint times or a speedup claim.
