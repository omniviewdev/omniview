# Grouped permission matrix

[Host PR #1063](https://github.com/omniviewdev/omniview/pull/1063) supplies the kit component for [Kubernetes PR #377](https://github.com/omniviewdev/omniview-plugin-kubernetes/pull/377) on `feature/ui-next`.

Worktree: `../worktrees/rbac-matrix-host` (`wip/ui-next-rbac-matrix-kit`).

Expanded mode fills the available width and keeps headers horizontal. With `columnSizing="content"`, a short permission column grows from 40 to 56 px as its pane widens; longer verbs fit without clipping. The API group and resource share the remaining width. Without groups the target receives that space; without content sizing the data columns stretch instead. The compact layout used by Pod views is unchanged.

A mark can show its values without moving its row. Hover or focus previews them; clicking or tapping pins the panel. Only an open panel reads the values. A known-impossible relation is shaded and hatched; an unmarked relation has a dash. The scope control stays in the leading header cell even with no matches.

A large matrix can keep its header in view and mount only the rows near the viewport. Enter or Space on a group name folds or reopens it without resolving hidden cells. A new search or scope can return to the first row without moving keyboard focus off the control. An empty pending view can show quiet placeholder rows while keeping the real headers and controls.

Scrolling through longer names or denser cells does not resize the columns or move the horizontal scroll position. A windowed column can reserve space for a representative group of marks; a wider group without a hint remains locally scrollable. Slow updates and continuations can show a thin status at the header or tail without shifting the matrix or the view below it. A fast continuation does not render an indicator.

A windowed matrix can either stop at a row-count limit or fill the height its pane allocates. In a taller pane more real rows become visible; a short result stays at normal row height. One perimeter surrounds the sticky headings, rows and scrollbars. All four corners use the control radius at rest and with keyboard focus, including in a pane with a toolbar.

## Verification

Earlier scoped Matrix, pending-state and vocabulary checks passed (83 tests), along with component typecheck, ESLint, stylelint, build and API checks. Earlier container geometry checks passed at 1440×900 in Chromium and WebKit; that fixture reported a missing-plugin-icon 404.

The focused matrix probe (`ONLY=matrix`) passed in both engines. Across 330, 918, 1358 and 1918 px panes, short verb tracks measured 40, 46, 56 and 56 px. At 1358 px `deletecollection` took 106 px. As the pane grew from 918 to 1358 px, the group and target grew from 182/130 to 401/287 px; an ungrouped target grew from 312 to 688 px. Only the narrow pane scrolled horizontally, with the last verb still reachable. At the end of a 180-row inventory both engines mounted 20 rows, kept the header visible, and retained focus when folding the last group. Changing scope returned to the first row without moving focus.

At a 420 px viewport, the revised frame preserved a horizontal scroll position of 215 px in WebKit and 212 px in Chromium across short rows, long names with several marks, and the final rows. At 1440 px both engines filled the pane with no horizontal scroll. Header and tail status changes preserved the mounted row positions, total scroll extent, focused element and position of the following table in both sizes and engines.

The current fill-height probe measured 178/438/178 px frames with 16/28/16 of 180 rows mounted. Two results stayed 24 px high without shrinking the frame or creating vertical scroll. The pinned row and column labels aligned through two-axis scroll.

Earlier non-windowed render baseline: production React static rendering, 32 rows × 8 verbs, 12 warmups, median of 41 runs. Compact: 0.275 ms. Grouped expanded: 0.252 ms. Grouped expanded with one constrained mark referencing 5,000 names per row: 0.255 ms. Closed panels did not serialize the names. Host `uptime` immediately before measurement: `14:37 up 9 days, 21:19, 4 users, load averages: 21.34 10.09 7.85`. These are render timings under load, not browser paint times or a speedup claim.

### 2026-12-10 corner and render audit

With `FONT_DELAY_MS=40`, the focused production parts-page probe passed in Chromium and WebKit. Across 16 screenshots at 2×, all 64 corner samples clipped the apex at the 4 px control radius. The neutral stroke appeared 1–2 CSS px along the diagonal and the focused stroke at 1.5–2 px. No straight-edge pixels were missing. The earlier implementation failed all 12 fill-height samples: its top corners measured 0 px at rest and in focus. Sticky headings, keyboard collapse at the tail, focused scope reset, and stable horizontal tracks still passed.

The window step used to resolve all mounted relations again, even for rows that stayed in view. Retained row cells now reuse their contents until the row, columns or resolver changes. The separate group header still follows the visible span, independently of those cells. Group lookup still uses a binary search, and closed mark details do not read the values.

Production React with the compiler: 360 grouped rows × 8 columns, a cap of 8 visible rows, and 28 rows mounted at peak. Measured 13 mounts after four warmups, and 24 synchronous window steps of four rows each after eight warmups. The test fixture mixed icon-only marks, detail marks and unavailable cells.

| Work | Before | After |
| --- | ---: | ---: |
| Relations resolved on mount (20 mounted rows in either build) | 288 | 160 |
| Relations resolved over 24 window steps | 5,376 | 944 |
| Chromium median synchronous mount / window step | 1.5 / 0.7 ms | 1.5 / 0.6 ms |
| WebKit median synchronous mount / window step | 4 / 2 ms | 4 / 2 ms |

Both engines measured the same 82% cut in resolver work during scroll. These are synchronous render and update timings, not frame or paint timings. The load averages were 2.20/2.57/3.32 before and 3.19/2.75/3.27 after. Activity-only changes resolved no cells in either build.

The Matrix unit tests passed (42), along with scoped ESLint, stylelint, the production kit and host builds, and both kit API report checks. This audit did not run a native WKWebView or an installed plugin.

## Dev tools

- Run `ONLY=matrix FONT_DELAY_MS=40 node packages/kit/probes/kit-probe.mjs` with a current kit bundle. Set `REPORT` for the sampled corners and `SHOTS` for the rest and focus screenshots.
- The temporary cost fixture counted calls to a stable relation resolver and timed synchronous mounts and four-row scroll steps in headless Playwright. It did not wait for paint.
