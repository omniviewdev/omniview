# ux-toprow (UX findings 2026-12): tab sizing, Home and Plugins buttons, `/` to search

Workspace: host checkout `omniview`. Edit only; nothing was built, type-checked or run.

## Goal
A. Tabs keep their width and place whatever the page's scope. B. Home and Plugins buttons in the top row. C. `/` focuses the search field of the page.

## A. Tab sizing

Root cause: `TopRow.module.css` `.tracks { flex: 1 1 0 }` and `ScopeLane.module.css` `.lane { flex: 0 1 auto; max-inline-size: min(50%, 640px) }` were siblings in the row, so the strip's budget was the row minus the lane's content, and `.item { flex: 0 1 208px }` shrank when the lane appeared.

Design: `TopRow.tsx` wraps `scope` in `<div data-shell-part="scopeTrack" class=.scope>` always drawn. `.scope { flex: 0 0 clamp(280px, 26%, 420px); justify-content: flex-end }` (332.8 px at 1280, 374.4 px at 1440). `.lane` is now `max-inline-size: 100%` inside it and keeps its overflow/truncation, cue-first shrink and face min/max. Drag lane 48 px floor, 84 px safe area, icon-only tabs untouched. `TabStrip.module.css` needed no change.
Rejected: a lane overlay on the drag lane (tabs would run under it); a fixed 640 px track (takes 50% of 1280 from every page); keeping the mock's no-scope numbers (impossible: any reserved track narrows the strip).

Actions track: 138 px -> 206 px (see B), so the strip budget is the row minus 332.8 + 206 at 1280 (and 374.4 + 206 at 1440). Search's right edge stays 46 px from the row end.

## B. Home and Plugins buttons
- One shared `shell/TopRowButton.tsx` (+ css): 30 px face, 20 px glyph, tip `label` + chord of its command, `aria-keyshortcuts`, takes focus on press, `data-shell-part`. `Search.tsx` and `Gear.tsx` are now thin users; `Search.module.css` and `Gear.module.css` deleted. Gear's tip now also carries `data-ov-tip-shortcut` (as Search's did); `data-ov-tip` text unchanged.
- `PaletteBindings.windowCommands?: { items: WindowCommand[]; run(id) }` (`shell/palette/host.ts`). The host builds it in `palette.ts` from the registered pages `home` and `plugins` (not offered pages left out) and `run` is the palette's own `run({ id })` (same code path as a row: `host.home`, `host.plugins` -> `openHostPage(..., 'command')`); a refusal is announced on the palette's live region. `TopRow` draws one `TopRowButton` per item before Search. Order: Home, Plugins, Search, Settings. Buttons are native buttons (Tab stops, A14).
- `.actions` is now `display:flex; justify-content:flex-end; gap:4px; padding-inline-end:12px; width 206px` (62 px free drag room + 4x30 + 3x4 gaps + 12 inset). The grid and the `grid-column` placement went away.
- Home reuse (changes `host.home` in the palette too): `HostPageDefinition.reuse` (new); Home sets it. `openHostPage` activates the first tab (strip order) already holding a `reuse` page that is not a singleton, else opens a new one as before. Its return type is `OpenResult | TabResult`. Before, `host.home` opened a new Home tab every time ("as the design lab's does"); owner to confirm.

## C. `/`
- Marker: `data-ov-search` on the input of kit `SearchField` (already there). Kit `focusSearch(root)` (`shared/entry.ts`) is generalised: it matches `input[data-ov-search]`, skips fields inside a nested dialog/menu/popover of the root (via `tryFocus`), focuses and selects. Exported from the kit (new public API). Popups, sheet and `ListFilter*` already call it; they now match only `SearchField` inputs (the only other `type="search"` input is the `ValuePicker` combobox, which has its own focus code).
- Key: an unmodified `/` is a fixed key (`isPageSearchKey` in `keymap.ts`; no scheme row, not rebindable, not in Keyboard settings: `/` is not on the SDK's host-reserved list). The router lets it through its "nothing binds this key" check, the `regions` route handles it in `useRegionKeys.ts`. On a page with a field the host wins (regions runs before a plugin action's route and prevents the default); with none the key is left to the page and to a plugin action bound to `/`. The router already leaves an unmodified key to text entries, terminals, editors, menus, popovers, dialogs and the palette/Settings (`widgetKeys` / modal), so no new guard exists. A found field gets `preventDefault` (so the slash is not typed into it); none found: nothing moves and the key is left alone.
- `tabs/pageFocus.ts`: `focusPageSearch(from)` (nearest enclosing bottom panel or right region with a field, then the shown page layer of a visible keep-alive slot; never the frame) and `hasPageSearch()`.
- Palette: `host.page.search` "Search this page" is listed with its shortcut when the page on screen has a field (not listed otherwise, so the palette's rows for pages without one are as before); it runs one task later so the palette's focus restore does not undo it.
- Left alone: `Home.tsx` type-ahead (`typeIntoField`, a different feature: typing on a connection row), `ExtensionsPage` (file not in the tree under that name). `LogView.tsx:179` and `DataView/applied.tsx:43` still query `input[type="search"]` themselves; they could use `focusSearch`, not done (no behaviour reason).

## Files
`shell/TopRow.tsx`, `TopRow.module.css`, `ScopeLane.module.css`, `TopRowButton.tsx` (+css, new), `palette/Search.tsx`, `palette/host.ts`, `settings/Gear.tsx`, `core/keymap/keymap.ts`, `core/keymap/golden.test.ts`, `useRegionKeys.ts`, `tabs/pageFocus.ts`, `plugins/host/palette.ts`, `plugins/host/hostPages.ts`, `plugins/host/homePage.tsx`, `shell/probes/strip-probe.mjs`, `shell/probes/shell-probe.mjs` (138 -> 206), `shell/README.md`, `packages/kit/src/shared/entry.ts`, `shared/index.ts`, `internal/keymap/schemes/omniview.json`. Deleted: `palette/Search.module.css`, `settings/Gear.module.css`.

## Tests
- `TopRow.test.tsx`: parts and order with the track; scope track has the same element and attributes with and without faces; Home/Plugins/Search/Settings order, names, tips, glyphs, run calls; no commands, no buttons.
- `tabs/pageSearch.test.tsx` (new): `/` focuses and selects the field, from nothing focused too; typing `/` in a text input and in the search field inserts it; no field: focus unchanged, event not prevented.
- `plugins/host/hostPages.test.ts`: `reuse` shows the open tab; `windowCommands` names and runs Home/Plugins.
- `golden.test.ts`: `/` stays in the key grid and answers nothing from the keymap in any modifier set (it is a fixed key, not a row).
- kit `shared/entry.test.tsx` (new): `focusSearch` focus+select, no field moves nothing, nested dialog field skipped.
- Probe: `strip-probe.mjs` phase `lane` asserts tab, strip, plus, drag lane, scope track and actions rects identical between `case=tabs` (scope faces) and `case=bare`, for 1, 5, 12, 30 tabs; negative control `NEGATIVE_CONTROL=lane-content` (track sized to its content, injected CSS) expects `tabs-lane-invariant`; `ASSERTION_OFF=tabs-lane-invariant` lets it pass (rule 28). The parity phase and the crowded-scope assertion changed (below).

## Orchestrator must run
- Generators: kit `api:update` (new `focusSearch` export in `api/kit.api.md`). `generate` not needed.
- Go: `internal/keymap` tests (new row/title/folder) and whatever regenerates the native menu data if any.
- Unit: `pnpm test ui-next`, kit `verify`, both tsc projects, eslint, `lint:css`, the Go keymap tests. Check the palette tests that list commands in a DOM-less world (the new row is absent there by design).
- Probes (`FONT_DELAY_MS=40`, both engines, both viewports): `strip-probe` (new phase `lane`, then `NEGATIVE_CONTROL=lane-content` and `ASSERTION_OFF=tabs-lane-invariant NEGATIVE_CONTROL=lane-content`, which must be NOT detected), `shell-probe`, `palette-probe`/`palette-targets` (search position), `settings-*` probes (gear), baseline probe (Home/Plugins glyphs share a baseline? not an inline part).
- Screenshots: top row at 1280x800 and 1440x900 with 1 and 30 tabs, on a page with the lane and one without; the four buttons at rest, hover, focus-visible; tips.

## Probe references that change (re-measure the mock, `mock-strip-measure.mjs`)
`strip-probe.mjs` `parity`: the mock has neither the track nor the two extra tools, so the shell's strip+lane budget is smaller than the mock's by `taken = track + 68` (68 = 206 - 138): 400.8 px at 1280, 442.4 px at 1440. For each of 1, 2, 5, 6, 8, 12, 30 tabs where the mock's own drag lane is wider than `taken + 48`, the strip, scroller, plus, tabs, first/active, scroll and plusInView still compare whole within 1 px and the lane compares as `mock.lane.w - taken`. Where it is not (expected at 1280 for 5 tabs and up, and at 1440 for 8 tabs and up; [INFERENCE], not measured), the reading is held to the rules (lane >= 48, no overlap, plus in view) and a note `the mock's drag lane is ... re-measure the mock with the track` is written. Re-measure those readings with the mock given a 332.8/374.4 px track and 68 px more actions, then drop the skip.
`strip-probe.mjs` crowded scope (`case=long`, 30 tabs): the assertion `scope[2] == min(640, 50% of width)` is now `track[2] == clamp(280, 26% of width, 420)` and `scope == track`; numbers 332.8 (1280) and 374.4 (1440).
`shell-probe.mjs:76`: scope ends at `viewport.width - 206` (was 138); its `lane` target compares y and h only, unchanged.
Tab 'full' frame (1 tab, `targets.mjs`) is unaffected: one tab does not reach the track.

## Backend catalog
TANGENTIAL: reserve `/` for the host in the plugin SDK (`plugin-sdk@v0.58.0/pkg/action/chord.go:88`, `reservedHostChord`). Until then `/` is a fixed key of the shell (`isPageSearchKey`, `core/keymap/keymap.ts`), not a scheme row; a row fails the Go and `keymap.test.ts` reserved-chord tests.

## Open questions for the owner
1. `host.home` (palette too) now shows an open Home tab instead of opening another (the Home button needs it; the design lab opens a new tab each time).
2. Track size `clamp(280px, 26%, 420px)` is my choice: it holds two faces (~285 px) at 1280 with a little truncation; wider windows give 420 at most. Change the one line in `TopRow.module.css` (and the probe's clamp) to move it.
3. `/` is in the `global` context and one key; a person can rebind it in Keyboard settings. The row for Search this page appears in the palette only when the page has a search field.
