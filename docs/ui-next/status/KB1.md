# KB1: kit baseline alignment

Goal: words that share a line share a baseline (Dev plugins card title and version, stage and state, Home plugin name and its state word, Plugins page rows and header), fixed in the kit's parts, the local patches removed, guarded by a probe.
Worktree: `~/Repos/omniviewdev/worktrees/kit-baseline`, branch `fix/kit-baseline-alignment`. Baseline of `origin/main` for the probes: `~/Repos/omniviewdev/worktrees/kit-baseline-main`. PR: see the Obsidian note "UI Kit component alignment" (`pr:`).

## Log

- 2026-12-08: probe `ui-next/shell/probes/baseline-probe.mjs` (fixture `baseline-fixture.*`) reads every word's baseline from Range rects plus the engine's ascent for that type, off the page. On `origin/main` it fails 248 times; Status in a line, the Dev plugins stages (3.28 px WebKit, 3.0 px Chromium, lane 19 px), the card and Home and Plugins fragments (0.36 / 1.0 px), chips and badges (up to 2 px) and small chips in cells.
- 2026-12-08: kit fixed. `Status`, `KindLabel`: flex aligned on the word's baseline, glyph centred. `Chip` (static) and `Badge`: stand on the line of the context (a zero-width line of the context's type is the box's first line; the words are 12 px on its baseline), so a 16 px chip leaves a 16 px line or cell 16 px. `Icon`, `KindTile`: centred on the capitals in a line. New part `Line` (one line of parts on one baseline, glyphs centred, one line high, a row as tall as its parts): SectionCard heading lane, Home plugin row, Plugins row line 2 and header meta, Dev plugins stages, and (audit) the two settings lanes named below. Disclosure trigger on the title's baseline.
- 2026-12-08: local patches removed: KeyValue's state `top`, DataTable's `.cell svg, code, > span` top, and in AccessChip, ResourceChip, ChipRow, TabTooltip, FacetLabel, GraphList, the Plugins header `.version`, Row `.second`/`.chip`, Dev plugins `.stage`/`.stageName`. Kept, with the reason in the CSS: KeyValue's 1 px give-back (rows stay 24 px), StatusLane's 24 px lines, DataTable's row-height guard (a `code` run, a span of a consumer's own that sets no line height of its own, a bare glyph).
- 2026-12-08: finished. Probe is local only and not run in CI (owner's order: CI bloat): it is in `BY_HAND` of `scripts/ci/probe-shards.mjs` with the reason, no unit, no manifest entry, no workflow change; `docs/ui-next/AGENTS.md` lists the command marked so. Negative controls made to isolate their assertion (`part-baseline` is a 2 px offset with no box changed, `line-grows` a line two pixels taller with nothing moved): each detected with its assertion on and `NOT DETECTED` with `ASSERTION_OFF` set to it, 4 of 4.

## Measured offsets (baseline probe, 1440 x 900, `FONT_DELAY_MS=40`, load 15 to 35)

Largest distance of a word of the row from the baseline of the row's first word, and the height of the line or the row. `origin/main` against this branch; 0 failures of 248.

| Row | WebKit before | WebKit after | Chromium before | Chromium after |
|---|---|---|---|---|
| Dev plugins: stage word vs its state (6 stages) | -3.28 px, line 19.28 (want 16) | 0.00 px, line 16 | -3.00 px, line 19 (want 16) | 0.00 px, line 16 |
| Dev plugins card heading vs version | -0.36 px | 0.00 px | -1.00 px | 0.00 px |
| Home: plugin name vs state word | -0.36 px | 0.00 px | -1.00 px | 0.00 px |
| Plugins page: row state chip vs sentence | -0.36 px | 0.00 px | -1.00 px | 0.00 px |
| Plugins page: header version vs state chip | -0.41 px | 0.00 px | -1.00 px | 0.00 px |
| Status inline in a line | 1.44 px, line 17.17 (want 16) | 0.02 px | 1.73 px, line 17.45 (want 16) | 0.00 px |
| Chips inline (chip, icon, count, mono, small) | -1.62 px, line 18.63 (want 18) | 0.02 px, line 18 | -2.00 px, line 19 (want 18) | 0.00 px, line 18 |
| Badges inline | 1.08 px, line 17.17 (want 16) | -0.01 px, line 16 | 0.74 px, line 17.45 (want 16) | 0.00 px, line 16 |
| Access and resource chips inline | -0.36 px | 0.00 px | -1.00 px | 0.00 px |
| Table row: name, state, kind, chips, path | -0.36 px, row 24 | 0.02 px, row 24 | -1.00 px, row 24 | 0.00 px, row 24 |
| Key-value rows (patch removed) | 0.00 px, row 24 | 0.00 px, row 24 | 0.00 px, row 24 | 0.00 px, row 24 |
| Dev plugins fact rows | row 26.64 (want 24) | row 24 | row 27 (want 24) | row 24 |

A line of 12 px words with a 13 px state in it is as tall as the larger words make it (17 px in Chromium); the probe holds only the lines whose own words are the larger.

Screenshots before and after, WebKit and Chromium, 3x: `docs/ui-next/status/KB1/` (`before-` and `after-`: `dev-plugins`, `home`, `key-value`, `table`, `plugins-page-rows`, `plugins-page-header`).

## Probes against `origin/main` (`FONT_DELAY_MS=40`, run from a clean environment, 2026-12-08)

| Probe | origin/main | this branch |
|---|---|---|
| kit (`packages/kit/probes/kit-probe.mjs`) | 39 failures (32 MiddleEllipsis copy, 4 page 404s, 3 WebKit pinned column) | same 39, same list |
| table | 10 failures, 944 deviations (576 explained, 368 not) | same 10, same 944, no new difference (the first try of this branch made rows 25 px in Chromium in `cell-identifier` and `cell-text-plain`: a span in the code face in a cell; fixed by the DataTable guard) |
| detail | 142 of 298 readings outside the tolerance (x off by 5 since #1013) | same 142, same lines |
| rail | 0 | 0 |
| plugins (`geometry`, `tokens`, `a11y`, `keyboard`, what the CI unit runs) | 0 | 0; `geometry.header` worst 0.19 px (0.59 px before the Line's row was made as tall as its parts, 0 on main) and `geometry.row` 0.12 px, tolerance 1 px |

`perf.mount` of the Plugins page (section `perf`, unit `plugins-page-perf`) is red on `origin/main` as well (3 commits, mount, nested-update, update, wanted one): not touched here.

## Audit of settings and `ui-next/plugins/host`

No nudge (translate, negative margin, `top`, `vertical-align`, `align-self`) is left in either tree; the only `vertical-align` in `ui-next` is the Ports panel's table (not in scope). Read both trees' CSS and TSX, and read every word pair that stands side by side in the pages the probes' fixtures draw (the settings window's six categories, Home, the host window, the Plugins and Dev plugins pages, 1440 x 900, both engines: a throwaway script, not kept; a pair counts when the boxes of their first characters overlap by half and the lane that holds both is one line high).

- Fixed: Settings, resource history, "Not listed" rows (a mark, a name in 13 px and the plugin's small chip) and the older-details group head (a title and the plugin's small chip) were `align-items: center` lanes of 13 px and 12 px words: now a kit `Line`. The two dialogs' chip lanes (`ClearChoice`, `OlderDetailsChoice`) wrap, so they are `align-items: baseline`. None of the four is drawn by a fixture the probe has (the page reads the host's services): checked by reading and by the tests, not by measurement.
- Not changed, said here: the Plugins page's details card rows (`dt` 12 px, `dd` 13 px, +0.36 px WebKit / 1.0 px Chromium: the grid is the mock's, and aligning them on the baseline grows a row by a pixel in Chromium, which the page's geometry probe holds to the mock; KeyValue's give-back is the way, a follow-up); table columns that mix 12 px and 13 px words in different cells (the Extensions page's muted columns); a form row's label and the slider's value at the other end of the row (1 px in Chromium); the page header's 18 px title and its 13 px buttons (centred controls, by design).
- Home's connection rows: the audit's pairs there are a two-line name block beside a centred state, not a line.

## Not verified

- No run of this branch in the real host or the native window; the fixtures (invented data, real parts and pages) in WebKit and Chromium only. The Ports panel, Credentials page and the AWS-style plugin UIs were not audited.
- The graph-history settings lanes (see above) have no fixture.
- `plugins-page-perf` is red on `origin/main` and was not made green here.

## Dev tools

- `ui-next/shell/probes/baseline-probe.mjs` (+ `baseline-fixture.{html,tsx,module.css}`): `node ui-next/shell/probes/baseline-probe.mjs` (`ENGINES`, `VIEWPORTS`, `REPORT`, `NEGATIVE_CONTROL`, `ASSERTION_OFF`, `CONTROLS=1` lists the controls). Local only, not run in CI.
- Screenshots: a throwaway Playwright script over the same fixtures (not kept): build the two fixtures, open each page at 1440 x 900 and 3x, crop the elements' boxes.
