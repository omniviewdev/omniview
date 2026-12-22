# ux-opacity: live opacity preview, clearer names, help sketches

Work: UX findings 2026-12. Status: edits done, no gate run (orchestrator runs them).

## Goal
1. Opacity sliders show the change while dragging, no standing cost, easy to adjust.
2. Names say which surface each setting controls; a hover help shows a sketch of that surface.

## Root cause
- `ui-next/shell/settings/view/SettingRow.tsx` `RangeControl` passed only `onCommit` to the kit `Slider` (`Slider.tsx` offers `onValueChange` during the gesture, and `onValueChange(accepted)` on cancel), so nothing painted until release.
- Opacity is CSS-only: `ApplyAppearance` (`backend/pkg/settings/appearance.go:144`) only calls `p.apply(request)` when `next.request()` changes; the four percentages are not in the native request. They reach the page only as `data-ov-*-opacity` attributes from `paint()` in `ui-next/appearance.tsx`, which `tokens.css` maps to `--_*-opacity`.
- Names: `internal/settings/appearance_next.go` labelled them "Window chrome / Content / Menus / Sheets and dialogs" with one shared sentence ("How opaque this surface is").

## Design
- `ui-next/livePreview.ts` (new): `LivePreview { supports, preview, release }` + context + `useLivePreview`.
- `ui-next/appearance.tsx`: the old `surfaces` tuple becomes a table `{ setting, preference, attribute, live }`: the ONE place that says which settings preview live (delete `live` to turn one off). `WindowAppearance` provides the sink. Inside the existing effect: `held` map (value + `released`), one rAF handle (`paintHeld`), `paintSurfaces()` is the single attribute writer used by both `paint()` and the preview, so a saved value and a preview take the same path. `attribute()` already skips equal values. Integer clamp 0..100. No React state, no re-render; the rAF is only requested on a preview and cancelled on unmount; no listener/observer/timer kept while idle.
  - Preview wins over snapshots: `paintSurfaces` reads `held` first, so a refresh mid-drag cannot fight it.
  - A preview equal to the saved value deletes the hold (this is how cancel works: the kit Slider sends `onValueChange(accepted)` on Escape/blur/lock/unmount).
  - `release(setting, saved)`: false (refused/failed/stale) deletes the hold and repaints the saved value next frame; true marks it `released`, and it is dropped when the next newer snapshot arrives (no flicker back to the old value between the commit and the host's event).
- `SettingRow`: `RangeControl` sends `onValueChange` to `live.preview` only if `live.supports(field.id)`; `choose` (the commit) then calls `live.release` with the commit outcome. Rows without a sink (any other window) behave exactly as before.
- Keyboard: unchanged contract. The kit Slider begins a gesture on the first arrow key and commits on key release, so a held key previews per step and commits once on keyup. A standalone assistive-technology adjustment previews then commits at once.
- Declaration kept host-UI side. The field is NOT added to the Go schema / `HostSetting` descriptor (that crosses `placement.go` and generated bindings, and the plugin settings wire for plugin settings): see Backend catalog.

### Alternatives rejected
- Writing attributes directly from SettingRow: second writer, would fight `paint()`.
- `preview: 'live'|'commit'` in the Go descriptor: wire/bindings change, no gain now.
- Re-reading a snapshot per step through the backend: persists and costs IPC per move.
- Clearing the hold on commit success immediately: flicker to the old value until the host event arrives.

## Cost note (for the orchestrator)
An attribute change on `:root` restyles the document. Bounded by: only declarations reading `--_chrome|content|menu|sheet-opacity` (through `--ov-surface-*` custom properties in `tokens.css`) change. Elements that use them today (`background-color: var(--ov-surface-*)` in CSS modules): chrome 11 uses, content 14, menu 6, sheet 7, sheet-raised 11 declarations (grep of `ui-next` and `packages/kit/src`), plus the table sheet-raised background (`DataTable.module.css:136`). A large table's rows do not paint from these tokens, but the custom property sits on `:root` so every element inherits it: style recalc is document-wide, paint only where a surface token is read. At most one write per frame per setting.
Measure (WebKit and Chromium): frame times during a scripted drag of each slider on a page with a large table (1440x900, 1280x800); compare with pre-change release-only; expect p95 frame within budget. Idle: after the drag, no pending rAF, no listener/observer/timer from this feature (test covers unmount; probe should count). `uptime` first (rule 27).
`settings-perf.mjs` / `settings-controls.mjs`: no natural hook added. The settings fixture does not mount `WindowAppearance` (no sink), so a drag there previews nothing; the hook belongs in a fixture that mounts the reader. Not extended.

## Names (before / after)
Keys unchanged: no migration, nothing breaks. Search by old labels no longer hits.

| Key | Before | After | Paints |
|---|---|---|---|
| `appearance.chromeOpacity` | Window chrome | Window frame opacity | `--ov-surface-chrome`: window background, top row, sheet header strips |
| `appearance.contentOpacity` | Content | Sidebar and page opacity | `--ov-surface-content`: sidebar, page, inspector, bottom panel |
| `appearance.menuOpacity` | Menus | Menu and popover opacity | `--ov-surface-menu`: menus, dropdowns, popovers |
| `appearance.sheetOpacity` | Sheets and dialogs | Dialog and sheet opacity | `--ov-surface-sheet`, `-sheet-raised`: dialogs, sheets, command palette, table overlays |
| `appearance.windowMaterial` | Window material (How see-through the window is.) | Window material (Whether the window is solid or lets the desktop show through. The four opacity settings below apply only when it is not Opaque.) | whole window |
| `appearance.reduceTransparency` | Reduce transparency (Draw solid surfaces instead of see-through ones...) | Reduce transparency (Draw every surface of the window solid, whatever its material and opacity settings say. Those choices are kept for when this is off.) | whole window |

Each of the four opacity rows has its own one-line description (the shared "How opaque this surface is" is gone). Group label "Opacity" kept (it is a region name tests and the nav use).

## Help sketch
- Defect found by the orchestrator: the hover card never opened in the Settings sheet. Cause: `packages/kit/src/components/HoverCard/controller.ts:234` makes a trigger eligible only while `doc.querySelector('dialog[open]') === null` (header comment line 17: a dialog opening closes cards). The sheet is a modal `<dialog open>`, and the host popover lives outside it (inert under a modal). By design, no kit card can open inside a dialog.
- Fix: no HoverCardHost, no `useHoverCard`. `ui-next/shell/settings/view/SurfaceHelp.tsx` (+ `.module.css`): `SurfaceSketch({ surface })` inline SVG (token fills, no raster, no inline style) and `SurfaceHelp`: an info mark (role img, Tab stop, hidden `aria-describedby` description) with a sibling panel (sketch + sentence) that CSS alone shows on `.help:hover` and `.mark:focus-visible + .panel`. Panel opens toward inline-end, block-start level with the mark, offset 48 px (past the 24 px reset slot and gaps) so it sits in the empty column right of the controls and covers nothing; below a 880 px content container it opens above the mark. Numbers at a 1280 px window: sheet `min(1280px, 100% - 48px)` = 1232 (`Sheet.module.css:38`), minus nav `min(244px,30%)` and three 5 px gutters (`Body.module.css:17`) = about 973, minus scrollbar about 960 for `.content` (`overflow-x: hidden`, line 49). Row = label 200 + 8 + control 420 = 628 + reset slot; mark ends at about 628, panel spans about 676 to 814: about 145 px clear of the clip. Zero listeners, observers, timers, hosts; works in the sheet and the window. The panel is `aria-hidden` (the description already is the accessible text). `SURFACE_OF` (`model/material.ts`) maps setting id to surface.
- The sentence is also the row's help line: `host:material` is no longer `concise` (`coreSlots.tsx`).
- Removed the `HoverCardHost` I had added to `WindowSurface.tsx` (the always-on listener risk is gone).
- Not provided: Escape-to-dismiss of the panel (WCAG 1.4.13 dismissible); the panel never takes focus and covers only the row below the mark. Flag for owner.

## Files changed
`ui-next/livePreview.ts` (new), `ui-next/appearance.tsx`, `ui-next/appearance.test.tsx`, `ui-next/shell/settings/view/{SettingRow.tsx,SettingRow.module.css,SurfaceHelp.tsx,SurfaceHelp.module.css,WindowSurface.tsx,coreSlots.tsx}`, `ui-next/shell/settings/model/{material.ts,testing.ts}`, `ui-next/shell/settings/{Appearance.test.tsx,README.md}`, `internal/settings/appearance_next.go`.

## Tests
`ui-next/appearance.test.tsx` (reader): coalesced one frame per burst through the saved-value attribute; declared set; snapshot mid-drag does not override and equal-to-saved restores; release false/true; no frame outstanding after unmount. `Appearance.test.tsx` (row): drag previews + one commit + release true; Escape previews saved value, no commit; refused save releases false; undeclared setting sends nothing; marks are Tab stops and describe themselves. Renamed labels in existing tests and the fake host.

## Orchestrator must run
- `pnpm test ui-next` (appearance + settings), `pnpm exec tsc` both projects, eslint on the new trees, `pnpm lint:css`, `pnpm --filter @omniviewdev/kit run verify` (vocabulary guard).
- `GOWORK=off GOTOOLCHAIN=local go test ./internal/settings/...` (labels changed; I found no Go test pinning the old labels or descriptions).
- No generators: no kit change, no token change, no wire change. `generate` and `api:update` not needed.
- Probes: settings-page/settings-shots (labels, new help line under material rows changes row heights: mock-reference numbers for the Appearance page may move), settings-a11y (new Tab stops: 6 marks), kit tooltip/hover probes if they exist for the settings window.
- Screenshots: Appearance page (rows with help lines + marks); hover and keyboard-focus card for each of the 5 surfaces in light and dark; the sketch in a high-contrast theme.

## Risks / open
- Panel is positioned absolutely inside the scrolling settings body with `z-index: 1`: verify it is not clipped at the bottom row and sits above the next rows in both engines. No Escape dismissal.
- A stale commit result (`stale`) releases with false and could drop a newer in-progress hold of the same setting; rare (new drag before the old commit settles).
- Reduce transparency may live on a page where `host:material` is not the policy; its mark still renders (SettingRow is generic), but its row line behaviour is unchanged.
- Owner choice: info mark after the control (the kit `Field` info glyph takes a string only); kept conservative.

## Backend catalog
- TANGENTIAL, WIRE-adjacent: a per-setting `preview: 'live' | 'commit'` field belongs in the settings descriptor (`backend/pkg/settings` Setting, `internal/settings/placement.go:230-233` rows, generated `models.ts`). Not added: it changes bindings. Interim: the `live` flag in `ui-next/appearance.tsx` `surfaces` and `SURFACE_OF` in `model/material.ts`.
- Optional: the host could publish per-setting help surfaces (`SURFACE_OF`) in the descriptor too.

## Dev tools
None added.
