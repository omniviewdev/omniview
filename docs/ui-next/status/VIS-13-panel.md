# VIS-13 · Compact graph presentation

`~/Repos/omniviewdev/worktrees/vis-01` · `wip/graph-panel` from `4f98518bf`. Private consumer on `wip/vis-13-review`.

- 2026-12-20: Smart Graph owner approved an opt-in kit presentation. Keep the default graph and route engine unchanged. Use existing compact tools, distinguish kind glyphs and move relationship words out of short paths into the dashboard evidence line.
- 2026-12-20: Independent review found insufficient contrast for muted details on 42 of 63 theme/tint pairs. Changed tinted cards to primary ink (minimum 4.815:1). Tested edge selection, hover, list labels and compact controls. The caller supplies the selected relationship outside the graph.
- 2026-12-20: `feat/graph-panel` against `011799383`. Kit verify passed 8,267 tests and API checks. Both UI TypeScript projects passed after rebuilding runtime declarations. Private dashboard and live integration are outside this PR.

- 2026-12-20: [PR #1442](https://github.com/omniviewdev/omniview/pull/1442) rebased onto `011799383`. CodeRabbit identified low contrast for healthy activity glyphs on tinted cards. Restored the neutral backdrop in panels. Kit verify passed again (8,267 tests).

## Dev tools

- Isolated Vite fixture with a healthy worker in a panel and in a normal flow. Playwright compared the glyph and backdrop in all nine themes, Chromium and WebKit. Minimum panel contrast 3.67:1; normal card backdrop remained transparent. Load 4.57/4.29/13.09.

- `FONT_DELAY_MS=40 node packages/kit/probes/theme-gallery-probe.mjs` at load 16.38/31.71/40.32: Chromium and WebKit painted 141 roles and four stories at 1440×900 and 1280×800.
- Private dashboard production fixture on `wip/vis-13-review`: 108 rendered contrast checks in Chromium and WebKit across nine themes. Light and dark camera/selection checks passed. No native host or timing claim.
