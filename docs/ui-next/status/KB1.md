# KB1: kit baseline alignment

Goal: words that share a line share a baseline (Dev plugins card title and version, stage and state, Home "Kubernetes" and "Did not start", Plugins page rows and header), fixed in the kit's parts, local patches removed, guarded by a probe.
Worktree: `~/Repos/omniviewdev/worktrees/kit-baseline`, branch `fix/kit-baseline-alignment` (saved as `wip/kit-baseline-alignment`). Baseline of `origin/main` for the probes: `~/Repos/omniviewdev/worktrees/kit-baseline-main`.

## Log

- 2026-12-08: probe `ui-next/shell/probes/baseline-probe.mjs` (fixture `baseline-fixture.*`) measures every word's baseline from Range rects plus the engine's ascent for that type, read off-page. Before (origin/main, 1440x900): Status in a line 1.17 px (WebKit) / 1.45 px (Chromium) below the line's words, Dev plugins stage words 3.28 / 3.0 px apart and the stage lane 19.3 px, the 12 px fragments of the section heading, the Home plugin row, the Plugins row and header 0.36 / 1.0 px high, small chips 0.36 / 1.0 px high in cells, chips and badges 0.8 to 2 px off in a line. Logs: `evidence/kit-baseline/probe-before.log`.
- 2026-12-08: kit fixed. `Status`, `KindLabel`: flex aligned on the word's baseline, glyph centred. `Chip` (static) and `Badge`: stand on the line of the context (a zero-width line of the context's type is the box's first line; words 12 px on its baseline), so a 16 px chip leaves a 16 px line or cell 16 px. `Icon`, `KindTile`: centred on the capitals in a line (`(1cap - size) / 2`). New part `Line` (one line of parts on one baseline, glyphs centred, one line high): SectionCard heading lane, Home plugin row, Plugins row line 2 and header meta, Dev plugins stages. Disclosure trigger is a one-row grid on the title's baseline. Removed: KeyValue's state `top`, DataTable's `.cell svg, code, > span` top (kept a row-height guard for a consumer's `code` and bare glyph), AccessChip, ResourceChip, ChipRow, TabTooltip, FacetLabel `1cap`, Plugins header version `middle`, Row `.second`/`.chip`, Dev plugins `.stage`/`.stageName`. Kept with reason: KeyValue row's 1 px give-back (row height), StatusLane's 24 px lines (they hold a 24 px button). After (1440x900, both engines): every audited row 0.000 px; last run failed only the Chromium table row (glyph guard lost to Icon's specificity; fixed with `svg[data-ov-size]`, not re-run). Logs: `evidence/kit-baseline/probe-after.log`.
- Next: rebuild the kit, re-run the probe at both viewports, run the negative controls (`NEGATIVE_CONTROL=part-baseline|lane-centred|glyph-off|line-grows`, then each with its `ASSERTION_OFF`), add the probe unit to `scripts/ci/probe-units/` and the manifest, `pnpm --filter @omniviewdev/kit run verify` (API report for `Line`: `api:update`), both tsc projects, eslint, `lint:css`, `lint:ui-policy`, `pnpm test ui-next`, and the kit, table, detail, rail and plugins probes with `FONT_DELAY_MS=40` against the origin/main counts below; screenshots; PR.

## Probe counts on origin/main (FONT_DELAY_MS=40, 2026-12-08, load 22)

kit 39 failures (32 MiddleEllipsis copy, 4 page 404s, 3 WebKit pinned column), table 10 (404s), detail 142 of 298 readings (x off by 5 since #1013), rail 0, plugins 0. Logs: `evidence/kit-baseline/main-*.log`.

## Dev tools

- `ui-next/shell/probes/baseline-probe.mjs`: `node ui-next/shell/probes/baseline-probe.mjs` (ENGINES, VIEWPORTS, REPORT, NEGATIVE_CONTROL, ASSERTION_OFF).
