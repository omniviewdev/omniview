# ux-toprow (UX findings 2026-12): tab sizing, Home and Plugins buttons, `/` to search

Workspace: host checkout `omniview`. 2026-12-21: review findings fixed. Run: the vitest files `keymap`, `golden`, `pageSearch`, `hostPages`, `palette` and `TopRow`, `probe-shards check`, `tsc` (app), eslint and oxlint on the touched files. No probe, build or app run.

## Goal
A. Tabs keep their width and place whatever the page's scope. B. Home and Plugins buttons in the top row. C. `/` focuses the search field of the page.

## A. Tab sizing

Root cause: `TopRow.module.css` `.tracks { flex: 1 1 0 }` and `ScopeLane.module.css` `.lane { flex: 0 1 auto; max-inline-size: min(50%, 640px) }` were siblings in the row, so the strip's budget was the row minus the lane's content, and `.item { flex: 0 1 208px }` shrank when the lane appeared.

Design: `TopRow.tsx` wraps `scope` in `<div data-shell-part="scopeTrack" class=.scope>` always drawn. `.scope { flex: 0 0 clamp(240px, 20%, 400px); justify-content: flex-end }` (256 px at 1280, 288 px at 1440). `.lane` is `max-inline-size: 100%` inside it and keeps its overflow/truncation, cue-first shrink and face min/max. Drag lane 48 px floor, 84 px safe area, icon-only tabs untouched. `TabStrip.module.css` needed no change.
Rejected: a lane overlay on the drag lane (tabs would run under it); a fixed 640 px track (takes 50% of 1280 from every page); keeping the mock's no-scope numbers (impossible: any reserved track narrows the strip).

Actions track: 144 px, its content: 4 x 30 + 3 x 4 + 12 px end inset (was 138). Search's right edge stays 46 px from the row end.

Tabs at the 96 px minimum (n tabs take 100n + 28 px with gaps and the new-tab button; 48 px drag lane; 156 px safe area and Back/Forward):
- 1280: 1280 - 156 - 144 - 256 - 48 = 676 px for the strip: 6 tabs (628); 7 need 728.
- 1440: 1440 - 156 - 144 - 288 - 48 = 804 px: 7 tabs (728); 8 need 828.
More tabs scroll. The mock's default faces (~237 px) fit whole at both sizes; its large-text faces (~271 px) are cut with an ellipsis at 1280.

## B. Home and Plugins buttons
- One shared `shell/TopRowButton.tsx` (+ css): 30 px face, 20 px glyph, tip `label` + chord of its command, `aria-keyshortcuts`, takes focus on press, `data-shell-part`. `Search.tsx` and `Gear.tsx` are now thin users; `Search.module.css` and `Gear.module.css` deleted. Gear's tip now also carries `data-ov-tip-shortcut` (as Search's did); `data-ov-tip` text unchanged.
- `PaletteBindings.windowCommands?: { items: WindowCommand[]; run(id) }` (`shell/palette/host.ts`). `palette.ts` builds it from the registered pages `home` and `plugins` (`WINDOW_PAGES`; not offered pages left out). `run` is the palette's own `run({ id })`, one path with the rows `host.home` and `host.plugins`: both show the page's own tab or open one (`openHostPage(..., 'new')`) and never replace another page's tab. Other host pages keep the smart open. A refusal is announced on the palette's live region. `TopRow` draws one `TopRowButton` per item before Search. Order: Home, Plugins, Search, Settings. Buttons are native buttons (Tab stops, A14).
- `.actions` is a flex row, `justify-content: flex-end; gap: 4px; padding-inline-end: 12px; width 144px`. The grid and the `grid-column` placement went away.
- Home reuse (changes `host.home` in the palette too): `HostPageDefinition.reuse` (new); Home sets it. `openHostPage` activates the first tab (strip order) already holding a `reuse` page that is not a singleton, else opens a new one as before. Its return type is `OpenResult | TabResult`. Before, `host.home` opened a new Home tab every time ("as the design lab's does"); owner to confirm.

## C. `/`
- Marker: `data-ov-search` on the input of kit `SearchField` (already there). Kit `focusSearch(root)` (`shared/entry.ts`) is generalised: it matches `input[data-ov-search]`, skips fields inside a nested dialog/menu/popover of the root (via `tryFocus`), focuses and selects. Exported from the kit (new public API). Popups, sheet and `ListFilter*` already call it; they now match only `SearchField` inputs (the only other `type="search"` input is the `ValuePicker` combobox, which has its own focus code).
- Key: `/` with no Ctrl, Alt or Meta, outside a composition, is a fixed key (Shift allowed: several layouts type `/` as Shift+7) (`isPageSearchKey` in `keymap.ts`; no scheme row, not rebindable, not in Keyboard settings: `/` is not on the SDK's host-reserved list). The router lets it through its "nothing binds this key" check, the `regions` route handles it in `useRegionKeys.ts`. On a page with a field the host wins (regions runs before a plugin action's route and prevents the default); with none the key is left to the page and to a plugin action bound to `/`. The router already leaves an unmodified key to text entries, terminals, editors, menus, popovers, dialogs and the palette/Settings (`widgetKeys` / modal), so no new guard exists. A found field gets `preventDefault` (so the slash is not typed into it); none found: nothing moves and the key is left alone.
- `tabs/pageFocus.ts`: `focusPageSearch(from)` (nearest enclosing bottom panel or right region with a field, then the shown page layer of a visible keep-alive slot; never the frame) and `hasPageSearch()`.
- Palette: `host.page.search` "Search this page" is listed with its shortcut when the page on screen has a field (not listed otherwise, so the palette's rows for pages without one are as before); it runs one task later so the palette's focus restore does not undo it. It is left out of `commands()`, so Keyboard settings never lists it.
- Left alone: `Home.tsx` type-ahead (`typeIntoField`, a different feature: typing on a connection row), `ExtensionsPage` (file not in the tree under that name). `LogView.tsx:179` and `DataView/applied.tsx:43` still query `input[type="search"]` themselves; they could use `focusSearch`, not done (no behaviour reason).

### Hint
- The field that `/` focuses shows a `/` keycap at its trailing end while it is empty and not focused, and carries `aria-keyshortcuts`. Pages need no code.
- Kit: `SearchShortcutProvider` (`keys`, `root`) around a surface; `SearchField` draws the hint when it is the field `focusSearch(root)` would focus (`searchTarget`, `shared/entry.ts`).
- Shell: `PageHost.tsx` wraps the shown page layer and the empty window's page. The bottom panel and the right region show no hint: there `/` reaches their field only while the focus is inside them.
- Focus in the bottom panel or the right region: the page's field keeps its hint, although `/` then goes to that region's own field.
- Seam: `PAGE_SEARCH_KEY` (`keymap.ts`) is read by `isPageSearchKey`, `usePageSearchKeys` (`chords/useKeymap.ts`) and the palette row (`plugins/host/palette.ts`). A rebindable key changes together: that hook (to `useCommandChord(<command>)?.keys`; a command with no chord draws no hint), `isPageSearchKey` and its uses in `chords/router.ts` and `useRegionKeys.ts`, and the palette row.

## Files
`shell/TopRow.tsx`, `TopRow.module.css`, `ScopeLane.module.css`, `TopRowButton.tsx` (+css, new), `palette/Search.tsx`, `palette/host.ts`, `settings/Gear.tsx`, `core/keymap/keymap.ts`, `core/keymap/golden.test.ts`, `useRegionKeys.ts`, `tabs/pageFocus.ts`, `plugins/host/palette.ts`, `plugins/host/hostPages.ts`, `plugins/host/homePage.tsx`, `shell/probes/strip-probe.mjs`, `shell/probes/shell-probe.mjs` (138 -> 144, face truncation check), `shell/README.md`, `packages/kit/src/shared/entry.ts`, `shared/index.ts`, `scripts/ci/probe-units/strip.mjs`, `scripts/ci/probe-units.manifest.json`. Deleted: `palette/Search.module.css`, `settings/Gear.module.css`.

## Tests
- `TopRow.test.tsx`: parts and order with the track; scope track has the same element and attributes with and without faces; Home/Plugins/Search/Settings order, names, tips, glyphs, run calls; no commands, no buttons.
- `tabs/pageSearch.test.tsx` (new): `/` focuses and selects the field, from nothing focused too; typing `/` in a text input and in the search field inserts it; no field: focus unchanged, event not prevented.
- `plugins/host/hostPages.test.ts`: `reuse` shows the open tab; `windowCommands` names and runs Home/Plugins.
- `golden.test.ts`: `/` stays in the key grid and answers nothing from the keymap in any modifier set (it is a fixed key, not a row).
- kit `shared/entry.test.tsx` (new): `focusSearch` focus+select, no field moves nothing, nested dialog field skipped.
- Probe: `strip-probe.mjs` phase `lane` asserts tab, strip, plus, drag lane, scope track and actions rects identical between `case=tabs` (scope faces) and `case=bare`, for 1, 5, 12, 30 tabs; negative control `NEGATIVE_CONTROL=lane-content` (track sized to its content, injected CSS) expects `tabs-lane-invariant`; `ASSERTION_OFF=tabs-lane-invariant` lets it pass (rule 28). The parity phase and the crowded-scope assertion changed (below).

## Orchestrator must run
- Generators: kit `api:update` (new `focusSearch` export in `api/kit.api.md`). `generate` not needed.
- Unit: `pnpm test ui-next`, kit `verify`, both tsc projects, eslint, `lint:css`. Check the palette tests that list commands in a DOM-less world (the new row is absent there by design).
- Probes (`FONT_DELAY_MS=40`, both engines, both viewports): `strip-probe` (new phase `lane`, then `NEGATIVE_CONTROL=lane-content` and `ASSERTION_OFF=tabs-lane-invariant NEGATIVE_CONTROL=lane-content`, which must be NOT detected), `shell-probe`, `palette-probe`/`palette-targets` (search position), `settings-*` probes (gear), baseline probe (Home/Plugins glyphs share a baseline? not an inline part).
- Screenshots: top row at 1280x800 and 1440x900 with 1 and 30 tabs, on a page with the lane and one without; the four buttons at rest, hover, focus-visible; tips.

## Probe references that change (re-measure the mock, `mock-strip-measure.mjs`)
`strip-probe.mjs` `parity`: the shell's strip+lane budget is smaller than the mock's by `taken = track + 6` (6 = 144 - 138): 262 px at 1280, 294 px at 1440. Where the mock's drag lane is at least `taken + 48`, the reading compares whole within 1 px with the lane shortened by `taken`. Elsewhere the rules judge it (lane >= 48, no overlap, plus in view, every tab `clamp(96, available / n, 208)` wide within 1 px, gaps taken out of `available`) and a note asks to re-measure the mock with the track (`mock-strip-measure.mjs`).
`strip-probe.mjs` crowded scope (`case=long`, 30 tabs): `track[2] == clamp(240, 20% of width, 400)` (256 at 1280, 288 at 1440) and `scope == track`.
`shell-probe.mjs` parity: scope ends at `viewport.width - 144`. While the mock's faces fit the track every face comparison stands and no value may be cut. Past the track the faces must fit it and be cut with an ellipsis, and only then `x`/`w` of the two faces and their labels are not compared.
Tab 'full' frame (1 tab, `targets.mjs`) is unaffected: one tab does not reach the track.

## Backend catalog
TANGENTIAL: reserve `/` for the host in the plugin SDK (`plugin-sdk@v0.58.0/pkg/action/chord.go:88`, `reservedHostChord`). Until then `/` is a fixed key of the shell (`isPageSearchKey`, `core/keymap/keymap.ts`), not a scheme row; a row fails the Go and `keymap.test.ts` reserved-chord tests.

## Open questions for the owner
1. `host.home` (palette too) now shows an open Home tab instead of opening another (the Home button needs it; the design lab opens a new tab each time).
2. OPEN: scope track size (tabs at the 96 px minimum at 1280 / 1440):
   - `clamp(200px, 15%, 420px)`: 7 / 8 tabs; faces cut at both sizes (200 / 216 px).
   - `clamp(240px, 20%, 400px)` (in the code): 6 / 7 tabs; default faces whole, large-text faces cut at 1280.
   - `clamp(280px, 26%, 420px)`: 5 / 6 tabs; faces whole at both sizes.
   8 tabs at 1280 leave 104 px for scope, less than two faces' minimum (136 px text, 168 px pickers).
3. `/` is fixed: it cannot be rebound. The Search this page row appears in the palette only when the page has a search field. Should the SDK reserve `/` (Backend catalog)?

## Probes (2026-12-21)

`FONT_DELAY_MS=40`, WebKit and Chromium, clean environment. `rail-probe` passes (load average 14.7 before, 17.1 after). `shell-probe` and `strip-probe` are red only on faults that `main` has (next section). `probe-shards check` passes.

Controls of `strip-probe`: `lane-content` detected (load 16.5), not detected with `ASSERTION_OFF=tabs-lane-invariant` (15.9); `slot-width` (21.2) and `slot-undeclared` (20.3) detected. `shell-probe`: `inspector-overlay` (24 to 28) and `inspector-unfocused` detected.

Faults of this change that the probes found, both fixed:
- The Home button's `data-shell-part="home"` was the name of the empty window's home. The buttons are now `homeButton` and `pluginsButton`.
- The sidebar title took the header's free width. It is now as wide as its words.

A first run of the three probes timed out waiting for `[data-shell-part="window"]`. The cause is not known: later builds of the same commit rendered and no run reproduced it.

## Probe failures that main already has

`strip-probe`: 12 failures (load 24.5 before, 27.6 after). Each is in the nightly run 50780317077 of `main` (e70a0a877), shard 13, which has these and one `ResizeObserver loop` error.
- `counts`, 8: a tab switch and a second tab switch are 2 commits, wanted 3.
- `keep-alive`, 4: the list's scroll offset was 4000 and is 1755 (1440 x 900) or 1855 (1280 x 800). The probe reads it before a search that shortens the list.

`shell-probe`: 142 failures (load 26.2 before, 24.5 after), the same lines as on a build of the base sources (`6bef87fe7`: 142).
- `parity`, 108: sidebar, sidebar header and tree x, island and page x and w are 5 px off (the 45 px rail track, #1013); `dot1` and `dot3` are not drawn.
- `theme`, 28: the muted text of obsidian, carbon and both solarized themes is not the mock's colour.
- `variants`, 2: the island at 960 x 640 is 656 px, wanted 661.
- `inspector.narrow`, 4: at 1,024 px the page is 355 px, wanted 360 or more.

Proposal, not applied: `/tmp/ux-shell-probe-main-fixes.patch`. It updates these references, and changes the product in one place (`INSPECTOR_MIN_WINDOW` 1024 to 1029, with its tests and documents). With it, both probes had no failures.
