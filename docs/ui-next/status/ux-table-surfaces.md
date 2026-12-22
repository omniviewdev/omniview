# ux-table-surfaces (UX findings 2026-12): sticky surfaces that match the surface they sit on

Worktree: the host checkout and the Kubernetes plugin checkout (`ui/`) of this task's workspace. Edit only; the orchestrator runs every gate.

## Goal

When Settings > Appearance lowers the chrome, content, menu or sheet opacity on a translucent material, a DataTable's header row and pinned column stayed solid while every other cell faded. Make the header, the pins and the ordinary cells read as one surface at any opacity, with no content showing through under a sticky cell while it scrolls.

## Root cause

- `packages/kit/src/components/DataTable/DataTable.module.css:110` (`.head`) and `:450` (`.head[data-ov-pin], .cell[data-ov-pin]`) painted `var(--ov-bg-island)`: a plain hex in every theme (`tokens/themes.ts`, e.g. Void `#191A1C`).
- Ordinary cells are `transparent` (`DataTable.module.css:228`) over the island, which paints `--ov-surface-content` = `rgb(<bg-island> / max(var(--_material-floor, 100%), var(--_content-opacity, 100%)))` (`src/theme/renderThemeRule.ts:87`). On glass, translucent or in-page material the floor is 0% (`tokens/render.ts:117-124`), so the island is translucent while the sticky cells stay opaque.
- They were opaque because a sticky cell has to hide what scrolls under it. No token said "the colour this surface composites to", so the only opaque choice was the raw plane colour.

## The impossibility, for the owner

A sticky cell over the island over chrome over the desktop renders `x·X + (1−x)·R`, where `R = a·I + (1−a)·(b·W + (1−b)·D)`. Here `I` is the island colour and `a` the content opacity; `W` is the window colour and `b` the chrome opacity; `D` is the desktop and `x` the cell's alpha.
- The result equals `R` only when `x = 0`, and then the content passing under the cell shows through, or when `X = R` with `x = 1`.
- `X = R` needs `D`. On glass and translucent, `D` is whatever the desktop shows. A web page cannot read it.
- So no paint makes a sticky cell over moving content match the surface under glass while chrome opacity is below 100%. The only alternative is to clip the moving content (rejected below).

## Design chosen: a cover per surface, painted by every sticky part

1. **Token `--ov-surface-<role>-cover`** for every `SURFACE_FILLS` role (chrome, content, menu, sheet, sheet-raised), generated beside `--ov-surface-<role>`. A cover is the opaque colour its surface composites to:
   - chrome: `color-mix(in srgb, rgb(<bg-window>) <share>, var(--_cover-backdrop, var(--_opaque-window)))`;
   - every other role: `color-mix(in srgb, rgb(<colour>) <share>, var(--ov-surface-chrome-cover))`;
   - `<share>` is the surface's own `max(var(--_material-floor, 100%), <opacity>)`, so the share is the same as the surface fill's.
   - In-page sets `--_cover-backdrop: var(--ov-bg-feedback)`, the backdrop in-page actually paints (`tokens/render.ts` `materialRules`).
   - Without `color-mix()` (Safari below 16.2; the app allows macOS 13.0) each cover is the solid plane `rgb()`; the mix sits in `@supports (color: color-mix(in srgb, red, blue))`.
   - Forced-opaque and runtime-opaque themes write the cover as the same `rgb(<solid>)` as the surface (`renderThemeRule.ts`).
   - **Exact** on the opaque material, on in-page, under high contrast and reduced transparency, and on glass or translucent while chrome opacity is 100%.
   - **Approximate** on glass or translucent with chrome opacity below 100%: the opaque window colour stands in for the desktop.
2. **Sticky cells always paint the cover** (`DataTable.module.css`). WKWebView scrolls off the main thread, so a cover that waits for the scroll event and a React commit lets rows show through in the first frames.
   - Only glass and translucent clear it at rest, because no cover there is exact: the token sheet sets `--_cover-at-rest: transparent` (`tokens/render.ts` `materialRules`). High contrast, reduced transparency, more contrast, forced colours and forced-opaque themes set it back to `initial`. No JS.
   - On glass the cover returns for the header once the region has scrolled down, a start pin once it has scrolled sideways, and always for an end pin. The first frames there can still show rows.
   - Matrix, LogView, TimelineList, Ports and the Kubernetes sticky parts always paint their cover, on every material.
3. **`data-ov-scrolled`** (`DataTable.tsx`) is now a word list (`inline`, `block`, `inline block`) from a bit mask in the existing threshold state. React renders only when an axis crosses 0, never per scroll frame. No layout read was added: `scrollTop` is read beside the existing `scrollLeft` in the same handler.
4. Selection (opaque `selection-*` roles, `(0,3,0)` rules), hover (`background-image`), the group line and the edge shadow (`box-shadow`) keep working. The cover rules use `:where()` for the region, so selection and the dragged header (`--ov-surface-sheet-raised`, declared later at equal specificity) still win. The cover only replaces `background-color`.

Cost: no JS on scroll beyond the existing threshold check, no animation, no extra element or layer. A sticky cell was already its own layer (T-13 and MNR-T15 hold: sticky cells and offsets unchanged).

### Transparent → cover at the threshold, glass and translucent only (Main's condition 1)

- Glass/translucent with chrome at 100%: cover = surface, so the change is invisible. Other materials and high contrast have no threshold.
- Glass/translucent with chrome below 100%: worst-case channel step `(1−a)(1−b)·max|W − D|`. With content and chrome both at 40% and a pure black or white desktop that is, per theme:

| theme | bg-window | worst channel delta (0–255) |
|---|---|---|
| void | #26282C | 78 |
| dark | #2B2D30 | 76 |
| light | #EDEEF0 | 86 |
| obsidian | #161618 | 84 |
| carbon | #262A31 | 78 |
| solarized-dark | #073642 | 89 |
| solarized-light | #EEE8D5 | 86 |
| high-contrast-dark | #000000 | 0 (forced solid) |
| high-contrast-light | #FFFFFF | 0 (forced solid) |

- These are bounds over a black or white desktop. A desktop close to the window colour, a typical case, gives a delta close to 0.
- The native vibrancy blur adds variance, so the probe's glass report measures it rather than asserting it.
- No transition was added: a background transition costs per frame while it runs.

## Alternatives rejected

- **(a) Translucent sticky cell in the surface colour.** The alpha doubles (cell over island), so the cell looks darker, and scrolled text shows through.
- **(b) `background-attachment: fixed` or a shared backdrop.** It changes where a paint is anchored, not its alpha, and does not hide content under the cell. `fixed` also forces repaint on scroll in WebKit.
- **(c) Clip the scrolled cells under the pinned lane, so pins can stay transparent.**
  - The only fully correct answer under glass.
  - CSS alone would need a scroll-driven `clip-path` per non-pinned cell. That is style or paint work every scroll frame (violates T-13), and scroll-driven animations are missing from older WKWebView.
  - Lanes, meaning separate pinned and scrolled tables or grids, need a DOM rewrite of the table. That breaks the one-native-table structure, the a11y row model (`aria-rowcount`/`aria-rowindex` over two tables) and the row-height sync.
  - Recorded as the only path to exactness on glass with chrome below 100%. Owner's call.
- **(d) A solid colour equal to the composite only when the floor is 100%.** That is today's `bg-island`, which is already exact on opaque. It fails in-page, which the cover fixes, and fails glass more than the cover does.

## Audit: what the table paints, and every opaque-plane background

DataTable tokens:
- `--ov-fg`, `--ov-fg-muted`, `--ov-border-subtle`, `--ov-border-raised` and `--ov-border-disabled`;
- `--ov-hover-row` and `--ov-hover-toolbar` (8-digit overlays);
- `--ov-selection-active` and `--ov-selection-inactive` (opaque in all nine themes);
- `--ov-accent`, `--ov-fg-over-accent`, `--ov-icon-disabled` and `--ov-focus-ring`;
- `--ov-surface-sheet-raised` (dragged header) and, before this change, `--ov-bg-island` (header, pins, check box).

The ordinary cell is transparent.

Static read (`grep -rnE "background[a-z-]*:.*var\(--ov-bg-(window|island|dialog|popup)\)"` over `ui-next`, `packages/kit/src`, `../kubernetes/ui`). Planes with a material surface are window, island, dialog and popup. `bg-inline`, `bg-editor` and `bg-feedback` have no surface fill and are out of the class.

### Fixed: sticky parts that content passes under (the reported class)

| file | rule | was | now |
|---|---|---|---|
| kit `DataTable.module.css` | `.head`, `.head/.cell[data-ov-pin]` | bg-island | content cover; clear at rest on glass and translucent only (above) |
| kit `Matrix.module.css` | `.corner`, `.rowHeader` (sticky) | bg-island | content cover |
| kit `Matrix.module.css` | `.root[data-ov-windowed]` fill and 2 px frame | bg-island | none / transparent frame (it is the surface's own box) |
| kit `LogView.module.css` | `.header` (sticky) | bg-island | content cover |
| kit `TimelineList.module.css` | `.day, .probe` (sticky day header) | bg-island | content cover |
| ui-next `panel/ports/PortsBody.module.css` | `.head`, `.cell[data-column='resource']` (sticky) | bg-island | content cover |
| kubernetes `rbac/workloadEvidence.module.css` | `.table thead th` (sticky, in a popup) | bg-popup | sheet-raised cover |
| kubernetes `kinds/data/data.module.css` | `.changes` (sticky bar) | bg-popup | sheet-raised cover |

### Fixed: a plane standing in for the surface it sits on (same defect, not sticky)

| file | rule | now |
|---|---|---|
| kit `InspectorPanel.module.css` | `.root` (inside ui-next `.inspector`, which paints `--ov-surface-content`) | no fill |
| kit `DataTable`, `Checkbox`, `PagedPicker`, `ValuePicker` | the check or option mark box, off and disabled | content cover |
| kit `SegmentedControl` | disabled option | content cover |
| kit `Timeline` `.now > svg`, `TimeAxis` `.outside`, `KindTile` `.badge` (fill and ring) | knockouts over a line or a glyph | content cover |
| kit `Tree`, `ObjectTree` `[data-ov-surface='bordered']`, `CodeEditor/Editor` `.lane`, `GraphCanvas/GraphControls` `.surface` | boxes on the island | content cover |
| kit `RailItem` `.count` | knockout on the rail (chrome) | chrome cover |
| kit `GraphCanvas/FlowCard` `.item`, `.art`, `.verdict`, `.status > svg`, `.waiting`; `WaitingView` `.marker` | cards and knockouts that hide edges under them | sheet-raised cover |
| kit `CodeEditor/Presentation` `.details`, `GraphCanvas` `.bundle`, `GraphKey` `.root`, `TimeAxis/HandleLabel` `.root`; ui-next `SlotOverlay` `.pill/.panel`, `FindBar` `.bar`, `stripDrag` `.zone::after`, `TabStrip` tab ghost | floating raised surfaces over text, edges and chart lines | sheet-raised cover, so they stay opaque as before |
| ui-next `page/FilterDock.module.css` | `.dock` | content cover |
| kubernetes `kinds/data/data.module.css` `.card` | bordered card | content cover |
| kubernetes `rbac/Permissions.module.css` `.domain:empty, .message` | the Matrix perimeter stand-in | no fill (Matrix no longer paints one) |

### Remaining, with reasons (each carries a `stylelint-disable-next-line ... -- reason` where the rule sees it)

- kit `Meter.module.css` `.text` (bg-window plus a bg-island layer): the opaque stack the accent text pair is audited on (`contrastPairs.ts`). A translucent ground voids the audit.
- ui-next `settings/themes/CustomizeThemes` `.swatch`, `settings/view/ThemePicker` `.swatches`, `.window`: specimens of a theme's plane, shown as defined.
- ui-next `settings/view/SettingRow` `.listEntry > textarea`: a field fill, kept equal to FormControl's (`--_bg: var(--ov-bg-island)`, `control.module.css:8`). Fields move together, not one by one: open question 2.
- `*.examples.module.css` stages (ChangeList, DataView, DiffView, GraphCanvas, HistoryList, ListFilterBar): the root surface of their example. The config allows them by file.
- Not seen by the rule:
  - a plane routed through a private property (`--_bg`/`--_border` in FormControl, NumberInput; `--_fill` in PluginIcon). Built-in stylelint rules cannot follow `var()` indirection.
  - borders in a plane colour (`Meter`, `SearchField`, `GraphControls` button borders): edges, not fills.
  - kubernetes CSS: the plugin has no kit stylelint config.
- kubernetes `kinds/data/data.module.css` `.code, .dump` (bg-editor) and kit or ui-next `bg-editor` and `bg-feedback` paints: no surface fill exists for those planes.

## Prevention

`packages/kit/stylelint.config.mjs`: `declaration-property-value-disallowed-list` refuses `var(--ov-<plane>)` in `background`, `background-color` and `background-image`. The plane list comes from `SURFACE_FILLS` colours, so it moves with the manifest. Its message names the primitive:
`var(--ov-bg-island) in background-color ignores the window's material and opacity: paint var(--ov-surface-<role>) on a surface, or var(--ov-surface-<role>-cover) on a sticky part that content passes under.`

- Other refused values keep the stock text.
- Example stages are allowed by file; a root surface that must stay opaque uses a disable comment with its reason.
- The generated sheet may `color-mix` only a cover, from its surface's RGB at its share.

## Files changed

- kit tokens and theme: `tokens/render.ts`, `tokens/render.test.ts`, `src/theme/renderThemeRule.ts`. `tokens/manifest.ts` and `tokens/themes.ts` are unchanged: the cover derives from `SURFACE_FILLS` as declared.
- kit lint: `stylelint.config.mjs`, `scripts/stylelint.test.ts`.
- kit table: `src/components/DataTable/DataTable.module.css`, `DataTable.tsx` (approved hunk: `SCROLLED_AXES`, bit-mask state), `DataTable.test.tsx`, `DataTable.parity.test.tsx`.
- kit CSS: `Matrix.module.css` (+ test), `InspectorPanel.module.css` (+ test), `LogView`, `TimelineList`, `Timeline`, `TimeAxis`, `HandleLabel`, `Checkbox`, `PagedPicker`, `ValuePicker`, `SegmentedControl`, `KindTile`, `Tree`, `ObjectTree`, `CodeEditor/Editor`, `CodeEditor/Presentation`, `GraphCanvas/{FlowCard,GraphCanvas,GraphControls,GraphKey,WaitingView}`, `RailItem`, `Meter` (disable comment only).
- ui-next: `page/FilterDock`, `plugins/host/SlotOverlay`, `shell/panel/ports/PortsBody`, `shell/panel/terminal/find/FindBar`, `shell/stripDrag`, `shell/tabs/TabStrip`, `shell/settings/view/{SettingRow,ThemePicker}`, `shell/settings/themes/CustomizeThemes` (the last three: disable comments).
- probe: `packages/kit/probes/theme-surface-probe.mjs`, `scripts/ci/probe-units/theme-surface.mjs`, `scripts/ci/probe-units.manifest.json`.
- kubernetes: `ui/src/rbac/workloadEvidence.module.css`, `ui/src/rbac/Permissions.module.css`, `ui/src/kinds/data/data.module.css`.

## Tests added or changed

- `render.test.ts`:
  - every theme block declares `surface-<role>-cover`, solid by default and mixed in an `@supports` block;
  - `--_cover-at-rest` is transparent on glass and translucent only, `initial` under the solid overrides;
  - new test "composites each cover onto the plane under its surface" (exact declarations and the in-page `--_cover-backdrop`).
- `stylelint.test.ts`:
  - the accept fixture uses `--ov-surface-content`;
  - a new describe with negative controls covers three ways to paint the island, each plane, the host tree, exact message text, accepted surface, cover, `bg-inline` and border, example stages allowed and Tree still refused, the stock message kept for other values, and the generated cover's `color-mix` allowed while an arbitrary mix is refused.
- `DataTable.test.tsx`: "names the axes it is scrolled on…" (`block`, `inline block`, `inline`, none).
- `DataTable.parity.test.tsx`:
  - new describe for the sticky cells: the cover at rest through `--_cover-at-rest`, and on the five scrolled selectors;
  - the check-mark fill moves to the cover.
- `Matrix.test.tsx` and `InspectorPanel.test.tsx`: fill assertions updated.
- Probe `theme-surface-probe.mjs`:
  - `one-surface` asserts pinned cell, pinned header and header = ordinary cell (±1 per channel) in nine themes;
  - (table-probe reads `color(srgb …)` as `rgb()` channels)
  - settings covered: opaque at content 100 and 40; in-page at content 100 and 40 with chrome 100 and 40; marked content scrolled under them;
  - the region is scrolled by its scroll position and read at once, with no `data-ov-scrolled` (opaque and in-page first frame);
  - `glass` asserts the header is clear at rest (painted in high contrast), then sets the attribute;
  - `glass` reports the worst delta per theme and asserts exactness only at chrome 100;
  - control `opaque-sticky` (the old `bg-island` paint) must trip `one-surface`;
  - with `ASSERTION_OFF=one-surface` the same fault must pass, so the control prints NOT DETECTED and exits 1.

## Orchestrator must run

- `pnpm --filter @omniviewdev/kit run generate`: `src/generated/tokens.css`, `tokenNames.ts` (new names). `themePalettes.ts` is unchanged in shape.
- `pnpm --filter @omniviewdev/kit run api:update`, if `TokenName` is in `api/kit.api.md`.
- `pnpm --filter @omniviewdev/kit run verify` (generate:check, tsc, lint:css: expect 0 findings after the fixes above, tests, build, API).
- `pnpm test`, `pnpm lint`, `task check:ui-typecheck`.
- `node packages/kit/probes/theme-surface-probe.mjs`, then `NEGATIVE_CONTROL=opaque-sticky node …` (detected, exit 0), then `NEGATIVE_CONTROL=opaque-sticky ASSERTION_OFF=one-surface node …` (NOT DETECTED, exit 1). Set the unit `seconds` from the first run.
- Kit, table, log and shell probes with `FONT_DELAY_MS=40`:
  - the table probe's header plane, sticky header and mark fill still expect the island colour: the cover equals it on the default material;
  - the Matrix windowed frame is transparent, not island.
- Screenshots (both engines, Void and Light):
  - DataTable at rest, scrolled down, scrolled sideways, selected row on a pinned cell, hover on a pinned cell, dragged header;
  - each at content opacity 100 and 40 on translucent material with chrome 100 and 40;
  - Matrix windowed, LogView header, Ports panel, graph cards over edges, Inspector panel at content 40.
- Kubernetes plugin: `ui/` build and tests. Its tokens come from the host kit, so it needs a host with the new tokens.

## Backend catalog

None.

## Open questions for the owner

1. Glass or translucent with chrome below 100%: accept the bounded step at the threshold, or fund lanes (alternative c) for exactness?
2. Field fills (`--_bg: var(--ov-bg-island)` in FormControl, NumberInput, SettingRow textarea) stay opaque on translucent windows. Should they move to the content cover?
3. A table inside a sheet or a popup would need that surface's cover. The kit has no surface-context attribute yet, and DataTable assumes content.

## Dev tools

`theme-surface-probe.mjs` (extended, above).

## Probe runs (2026-12-21)

`FONT_DELAY_MS=40`, both engines, default viewports. `uptime` load averages 19 to 28 on a shared machine.

- `theme-surface-probe.mjs`: passes (5.2 s; load 20.41 25.19 24.71 before, 19.12 24.77 24.57 after). The control is `detected` (exit 0, 3.1 s); with `ASSERTION_OFF=one-surface` it is `NOT DETECTED` (exit 1). Worst glass delta per theme: 76 to 90, 0 in the high contrast themes.
  - It crashed before its first assertion, on `main` too: the opaque check passed a theme without `border-control`, and did not select the renderer's runtime path.
- `table-probe.mjs`: exit 1 (231 s; load 9.12 20.64 23.13 before, 27.53 26.80 25.25 after). The result is the same as on `main`, value for value: 37360 measurements, 1724 deviations (1148 not explained), 20 page failures (15 times 404 `/missing/plugin-icon.svg`, 5 times `ResizeObserver loop completed with undelivered notifications`). This branch adds and removes none.
