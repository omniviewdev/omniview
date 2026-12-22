# ux-opacity: live opacity preview, clearer names, help sketches

Work: UX findings 2026-12. Status: review findings fixed (see Review fixes); no full gate run.

## Goal
1. Opacity sliders show the change while dragging, no standing cost, easy to adjust.
2. Names say which surface each setting controls; a hover help shows a sketch of that surface.

## Root cause
- `ui-next/shell/settings/view/SettingRow.tsx` `RangeControl` passed only `onCommit` to the kit `Slider` (`Slider.tsx` offers `onValueChange` during the gesture, and `onValueChange(accepted)` on cancel), so nothing painted until release.
- Opacity is CSS-only: `ApplyAppearance` (`backend/pkg/settings/appearance.go:144`) only calls `p.apply(request)` when `next.request()` changes; the four percentages are not in the native request. They reach the page only as `data-ov-*-opacity` attributes from `paint()` in `ui-next/appearance.tsx`, which `tokens.css` maps to `--_*-opacity`.
- Names: `internal/settings/appearance_next.go` labelled them "Window chrome / Content / Menus / Sheets and dialogs" with one shared sentence ("How opaque this surface is").

## Design
- `ui-next/livePreview.ts`: `LivePreview { supports, preview, end, commit, release }`, the relay message and channel types, the context.
- `ui-next/appearance.tsx`: table `surfaces` (`live?` is the off switch). One map of holds per window: `{ value, state: open|sent|saved, from, gesture }`, over the saved value. One rAF handle paints and relays. No React state.
  - A hold ends only explicitly: `end` (nothing to save), `release(token, 'failed')`, or a host read after `saved` (any answer) or `sent` with unknown fate (an answer with news). A value equal to the saved one is still a hold.
  - Relay: runtime event `appearance/preview` (the Wails events every window hears; no Go change, no plugin protocol change, no settings store). Message = the sender's current hold, with a sequence number because emits are separate calls.
  - Sender loss: `pagehide` and unmount send the end; a receiver drops another window's open hold when it gets the focus (a slider cancels on blur, so none can be live then). Not covered until that focus: a sender that crashes while the receiver stays unfocused.
- Kit `Slider`: new `onCancel` (gesture ended without a commit, including release on the start value). API report changed.
- `SettingRow`: `live.commit(id)` gives the gesture's token; `disposed` and `stale` release as unknown.
- Declaration kept host-UI side, not in the Go descriptor (see Backend catalog).

### Alternatives rejected
- `BroadcastChannel`: not used anywhere in the host; runtime events already cross windows.
- Writing attributes from SettingRow: second writer.
- `preview: 'live'|'commit'` in the Go descriptor: wire/bindings change, no gain now.
- A wall-clock timeout on foreign holds.

## Cost note (for the orchestrator)
An attribute change on `:root` restyles the document. Bounded by: only declarations reading `--_chrome|content|menu|sheet-opacity` (through `--ov-surface-*` custom properties in `tokens.css`) change. Elements that use them today (`background-color: var(--ov-surface-*)` in CSS modules): chrome 11 uses, content 14, menu 6, sheet 7, sheet-raised 11 declarations (grep of `ui-next` and `packages/kit/src`), plus the table sheet-raised background (`DataTable.module.css:136`). A large table's rows do not paint from these tokens, but the custom property sits on `:root` so every element inherits it: style recalc is document-wide, paint only where a surface token is read. At most one write per frame per setting.
Measure (WebKit and Chromium): frame times during a scripted drag of each slider on a page with a large table (1440x900, 1280x800); compare with pre-change release-only; expect p95 frame within budget. Idle: after the drag, no pending rAF, no listener/observer/timer from this feature (test covers unmount; probe should count). `uptime` first (rule 27).
`settings-perf.mjs` / `settings-controls.mjs`: no natural hook added. The settings fixture does not mount `WindowAppearance` (no sink), so a drag there previews nothing; the hook belongs in a fixture that mounts the reader. Not extended.

## Names (before / after)
Keys unchanged: no migration, nothing breaks. Search by old labels no longer hits.

| Key | Before | After | Paints |
|---|---|---|---|
| `appearance.chromeOpacity` | Window chrome | Window frame opacity | `--ov-surface-chrome`: top bar, rail, status bar, gaps, title strips of Settings and reports |
| `appearance.contentOpacity` | Content | Sidebar and page opacity | `--ov-surface-content`: sidebar, page, inspector, bottom panel (they lie on the frame) |
| `appearance.menuOpacity` | Menus | Menu and picker opacity | `--ov-surface-menu`: menus, pickers, filter panel |
| `appearance.sheetOpacity` | Sheets and dialogs | Dialog and sheet opacity | `--ov-surface-sheet`, `-sheet-raised`: dialogs, sheets, popovers, hover cards, command palette, Settings window |
| `appearance.windowMaterial` | Window material (How see-through the window is.) | Window material (Whether the window is solid or lets the desktop show through. The four opacity settings below apply only when it is not Opaque.) | whole window |
| `appearance.reduceTransparency` | Reduce transparency (Draw solid surfaces instead of see-through ones...) | Reduce transparency (Draw every surface of the window solid, whatever its material and opacity settings say. Those choices are kept for when this is off.) | whole window |

Each of the four opacity rows has its own one-line description (the shared "How opaque this surface is" is gone). Group label "Opacity" kept (it is a region name tests and the nav use).

## Help sketch
- Each material setting has an info button: kit `Popover` (opens beside the button in the top layer, works in the Settings dialog, Escape closes it alone) holding the sketch. The sentence is the row's help line.
- The rows stay concise (no reserved message lane, no "Saved."); the policy's `helpLine` adds the help line only.
- No kit `HoverCard`: it cannot open while a dialog is open.

## Files changed
`ui-next/livePreview.ts`, `ui-next/appearance.tsx`, `ui-next/appearance.test.tsx`, `ui-next/shell/settings/view/{SettingRow.tsx,SettingRow.module.css,SurfaceHelp.tsx,SurfaceHelp.module.css,Sections.tsx,slots.ts,coreSlots.tsx}`, `ui-next/shell/settings/model/{material.ts,testing.ts}`, `ui-next/shell/settings/{Appearance.test.tsx,README.md}`, `internal/settings/appearance_next.go`, `packages/kit/src/components/Slider/{Slider.tsx,Slider.test.tsx}`, `packages/kit/src/components/Popover/Popover.tsx` (new `compact` width, 146 px, for the sketch), `packages/kit/api/kit.api.md`.

## Verified
`ui-next/appearance.test.tsx`, `ui-next/shell/settings` and the kit Slider tests pass (kit resolved from source by a temporary alias: the kit was not built). `go test -tags ui_next ./internal/settings/...` passes.

## Still to run
- `pnpm test ui-next` with the kit built, both tsc projects, `pnpm lint:css`, `pnpm --filter @omniviewdev/kit run verify` (the API report line was edited by hand).
- Native app: drag each slider in the Settings window and watch the main window; frame times with a large table; probes `settings-page`, `settings-a11y` (new buttons).

## Risks / open
- The relay costs one host call per frame while dragging.
- Owner choice: the info button sits after the control (the kit `Field` info glyph takes a string only).

## Backend catalog
- TANGENTIAL, WIRE-adjacent: a per-setting `preview: 'live' | 'commit'` field belongs in the settings descriptor (`backend/pkg/settings` Setting, `internal/settings/placement.go:230-233` rows, generated `models.ts`). Not added: it changes bindings. Interim: the `live` flag in `ui-next/appearance.tsx` `surfaces` and `SURFACE_OF` in `model/material.ts`.
- Optional: the host could publish per-setting help surfaces (`SURFACE_OF`) in the descriptor too.

## Dev tools
None added.
