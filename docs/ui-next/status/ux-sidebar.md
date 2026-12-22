# UX findings 2026-12: resizable and collapsible sidebar

Goal: the sidebar gets a separator in its gutter (drag, keys, double-click reset, Escape cancel, persisted width) and a collapsed mode (a 40 px column of top-level nodes with hover/keyboard flyouts), on one axis-agnostic splitter shared with the bottom panel.

State: independent-review findings fixed (2026-12-21, section below). Ran: the kit's Menu tests (91), the Sidebar, splitter and Tree tests (73), the kit build, both tsc projects (no error in these files), eslint on the touched files, oxlint. Not run: the full suites, API report, probes, any real surface.

## Root cause

- No splitter: `ui-next/shell/Shell.module.css` `.frame[data-sidebar] { --_sidebar: 244px }` fixed the track; `Sidebar.tsx` had no handle and no state.
- No collapsed mode: `Sidebar.tsx` rendered only header plus `Tree`.
- The only resize primitive, `panel/splitter.ts`, was vertical-only and bound to `PanelStore` (`limitsOf`, `heightKey`, `store.resize`), so a second user would have meant a second implementation.
- The rail (`Rail.tsx`, `railMenus.ts`) has no hover menus: it uses the kit `useMenu` in `dropdown` and `context` modes only. No hover-flyout code existed to share.

## Research: collapsed navigation in desktop IDEs and apps

Sources: VS Code `layoutActions.ts` (Toggle Primary Side Bar, Cmd/Ctrl+B) and docs `custom-layout`; JetBrains New UI guide; GitLab issues 378544, 390773, 429811; Linear changelog "Collapsible sidebar"; Floating UI `safePolygon`; React Aria "pointer-friendly submenu" (2026); Xcode docs (Cmd+0). Items marked [INFERENCE] come from memory, not a source read this session.

| Product | Collapsed width | What shows | Open flyout | Delays | Safe triangle | Keyboard | Toggle placement | Default shortcut |
|---|---|---|---|---|---|---|---|---|
| VS Code | activity bar 48 px; side bar fully hidden | one icon per view container | click switches the side bar; no hover flyout | none | n/a | F6 regions, arrows in the bar | View menu, activity bar context menu, title-bar layout button | Cmd/Ctrl+B (primary), Cmd/Ctrl+Alt+B (secondary) |
| JetBrains New UI | tool-window stripe about 40 px [INFERENCE] | one monochrome icon per tool window | click opens the tool window; tooltip on hover | tooltip only | n/a | Alt/Cmd+digit per window | stripe, View > Appearance | Cmd+Shift+F12 hide all; Cmd+1 Project. Cmd+B is Go to Declaration |
| Xcode | navigator hidden, no stripe | nothing | n/a | n/a | n/a | Cmd+1..9 pick a navigator | toolbar button at the window's leading edge | Cmd+0 |
| Linear | fully hidden; hover at the left edge peeks [INFERENCE] | peek overlay of the whole sidebar | hover the edge | short delay [INFERENCE] | n/a | `[` toggles | sidebar border, command menu | `[` |
| Notion | fully hidden; hover at the top-left peeks | overlay of the whole sidebar | hover | short delay | n/a | Cmd+\ | button in the header | Cmd+\ |
| GitLab (super sidebar) | fully hidden with a hover peek (issue 390773); the older nav had a 48 px icon column with hover flyouts [INFERENCE] | icons, then flyouts listing the section's pages | hover, with a delay; click navigates | about 100 to 250 ms [INFERENCE] | yes (flyout must survive the diagonal) | Tab to the icons; Enter | toggle at the top of the sidebar ("Keep sidebar visible") | none by default [INFERENCE] |
| Lens / OpenLens | sidebar collapsible to icons [INFERENCE] | icon per section | hover tooltip; click expands [INFERENCE] | n/a | n/a | n/a | toggle at the sidebar's bottom [INFERENCE] | none [INFERENCE] |

What we took:
- Collapsed width 40 px: the rail's column, so the two columns line up and `RailItem` draws both.
- Content: one icon per top-level node, with the node's own `VisualRef` through `ResourceGlyph` (kit rule). Groups are flyout menu buttons. Leaves navigate on click. The node holding the page gets the accent bar.
- Opening: hover after 250 ms (the kit's submenu delay `HOVER_DELAY`), or a click, Enter, Space or ArrowRight with the focus on the first item. While one flyout is open, moving to another trigger switches at once. Closing: 300 ms after the pointer leaves trigger and menu (`FLYOUT_CLOSE_DELAY`). A flyout opened by click or key never closes on pointer leave. A trigger whose menu just closed under the pointer does not reopen until the pointer leaves it.
- Safe triangle: the triangle from the last point on the open trigger to the flyout's near edge, the same `approaching` test the kit's submenus use. Inside it, a crossed trigger waits 250 ms; reaching the menu cancels the wait.
- Keyboard (WAI-ARIA menu button): the column is a `RovingGroup` (Up/Down). Enter, Space and ArrowRight open. ArrowLeft and Escape close and return focus to the trigger. Tab closes.
- Toggle: in the expanded header (end) and at the top of the collapsed column, with the shortcut in its tip when one is bound. Command `host.sidebar.toggle`, reachable from the button and the palette. It has **no default chord** (see the owner question): the wanted default is Mod+B (VS Code; JetBrains' Cmd+B is Go to Declaration), but every host default must be inside the SDK's host-reserved list, and Mod+B is not. The command id, the route in `core/keymap/keymap.ts` and the handler in `panel/usePanelChords.ts` stay, so a scheme row is the only later step.

## Design

1. One splitter, `ui-next/shell/splitter.ts` (moved from `panel/splitter.ts`, which is deleted). It takes `axis: 'x' | 'y'`, `grow: 1 | -1`, `target()` and a `SplitterModel { measure, collapses?, collapsedSize?, commit, key, reset }`. It knows no store.
   - Per frame the splitter does: one write of the target's own `inlineSize` or `blockSize`, from one rAF, with no reads.
   - Limits are read at pointer-down; the release re-measures.
   - `data-resizing="x|y"` goes on the shell window only.
   - One commit on release. Escape and pointer-cancel restore.
   - `collapsedSize` snaps the drag to the collapsed column below the line. `data-collapsing` is set once per crossing.
   - The panel uses `panelSplitterModel` in `panel/useSplitter.ts`; the sidebar uses `sidebarSplitterModel` and `useSidebarSplitter` in `useSidebarSplitter.ts`.
2. What the drag writes:
   - The frame's sidebar track becomes `auto` (`--_sidebar: auto`). The sidebar's own `inline-size` is the track, and the drag writes `inline-size` on the `<nav>`.
   - Rejected: writing `--_sidebar` on the frame. That is a custom property, inherited, so it restyles every descendant of the frame, including the page island and its table, each frame.
   - Rejected: an inline `grid-template-columns` on the frame. It duplicates every other track's value in script.
   - The `auto` track is safe because column 4 is `minmax(0, 1fr)` and takes all free space, so auto tracks are never stretched.
3. Model and persistence: `PanelState.sidebar: { width: number | null, collapsed: boolean }`, stored in the panel store and therefore saved by the existing session path.
   - Operations: `resizeSidebar`, `toggleSidebar`, `resetSidebar`, `fitSidebar`.
   - `PersistedPanel.sidebar` is written only when it is not the default, so a window that never touched it saves exactly what it saved before. `PANEL_VERSION` is unchanged (additive optional field).
   - `restorePanel` repairs a damaged value to the default and reports it.
   - Scope: one width per window, not per plugin.
   - Without panel bindings the sidebar is drawn at the default width, with no separator and no toggle.
4. Limits (`core/panel/sidebar.ts`): default 244, min 180, max `min(480, floor(40% of window))`. A release below 120 (2/3 of min, the panel's rule) collapses; collapsed is 40 px. The stylesheet clamps with the same expressions (`clamp(180px, var(--_size, 244px), max(180px, min(480px, 40vw)))`). `fitSidebar(innerWidth)` re-clamps on load and on window resize, as `fitHeight` does.
5. Keys: `sizeKey` (`core/panel/size.ts`) is shared by `heightKey` and `widthKey`.
   - Expanded: arrows ±16 (Shift ±64), PageUp/PageDown ±64, Home min, End max, Enter reset. No key collapses.
   - Collapsed separator: ArrowRight expands at the old width, End at the maximum, Enter at the default.
6. Flyout: the kit Menu gets a third trigger mode, `flyout` (`menuTrigger(id, key, 'flyout')`).
   - For `flyout`, `menuTrigger` also returns `onPointerOver`, `onPointerMove` and `onPointerLeave`, which `RailItem` takes as typed props and passes to its button. It adds no document listener and does no layout read per move.
   - The flyout is placed `beside` its trigger (a new `placeMenu` kind: the branch logic with a gap instead of an overlap).
   - `RailItem` gains `visual?: VisualRef` (drawn by `ResourceGlyph` at 20 px), so the collapsed column reuses the rail's item.
   - Items (`sidebarMenus.ts`): each run of entries is a radio group whose value is `current` (checked marks the current page), with exact counts. Nested groups become submenus.
7. Focus: the toggle or the chord collapses or expands while focus is inside; the removed control's focus moves to the new form's toggle. From the palette, the palette restores focus itself: to the page when the toggle removed the opener (as VS Code does). F6 reaches the collapsed sidebar on the node holding the page (`data-shell-focus`), else the first node.

## Files changed

- Kit: `Menu/menuTrigger.ts`, `Menu/controller.ts`, `Menu/MenuPanel.tsx`, `Menu/MenuHost.tsx`, `Menu/index.ts`, `Menu/placement.ts`, `RailItem/RailItem.tsx`, `RailItem/RailItem.examples.tsx` (new example `CollapsedNavigation`), `Icon/glyphs.ts` (`panel-left`), `Icon/Icon.examples.tsx`.
- Shell:
  - New: `splitter.ts`, `useSidebarSplitter.ts`, `sidebarMenus.ts`, `core/panel/size.ts`, `core/panel/sidebar.ts`.
  - Changed: `Sidebar.tsx`, `Sidebar.module.css`, `Shell.tsx`, `Shell.module.css`, `panel/useSplitter.ts`, `panel/usePanelChords.ts`, `core/panel/{height,arrange,store,state,types,persist,index}.ts`, `core/keymap/keymap.ts` (route table plus a comment path), `README.md` (one path).
  - Deleted: `panel/splitter.ts`, `panel/splitter.test.ts`.
- Host: `plugins/host/palette.ts` (Toggle sidebar, Reset sidebar width).
- Keymap scheme: no change (the sidebar toggle has no scheme row; see the owner question).
- Kubernetes plugin: no change. `ShellTreeNode` already has a required `icon` and an optional `visual` on groups and entries.

## Tests

- `ui-next/shell/splitter.test.ts`: every case of the old `panel/splitter.test.ts`, kept on the y axis. New x-axis cases: one write per frame, `data-resizing="x"`, the 180/480 clamp, snap to 40 with `data-collapsing`, drag out of the column, release below the line staying collapsed, and the key model expanded and collapsed.
- `ui-next/shell/core/panel/sidebar.test.ts`: limits, store operations, no-op not notifying, NaN refused, fit, persistence round trip, default not written, damaged value repaired.
- `ui-next/shell/Sidebar.test.tsx`: separator semantics, keys, double-click; collapse/expand with focus kept; leaf navigates; flyout open with ArrowRight, checked current, count, Escape returns focus, choose navigates; persisted collapsed state restored.
- `packages/kit/src/components/Menu/Menu.flyout.test.tsx`: aria, keys, hover delay, close delay, safe triangle, click pins, no reopen under the pointer, touch ignored.
- `packages/kit/src/components/Menu/placement.test.ts`: the `beside` placement, both sides.
- `packages/kit/src/components/Icon/glyphs.test.ts`: `SIDEBAR_GLYPHS`.

## Orchestrator must run

- Generators: `pnpm --filter @omniviewdev/kit run generate` (new example registers) and `pnpm --filter @omniviewdev/kit run api:update`. The API changes are `MenuTriggerMode` with `flyout`, `MenuFlyoutTriggerAttributes`, the `menuTrigger` flyout overload, `RailItemProps.visual` with its three pointer handler props and `IconName` with `panel-left`.
- Checks: kit `verify`; `pnpm test`; both tsc projects; `pnpm lint` (watch for React Compiler "Compilation Skipped" in `Sidebar.tsx`); `GOWORK=off go test ./internal/keymap/... ./internal/bootstrap/...` (scheme JSON).
- Probes, both engines, `FONT_DELAY_MS=40`:
  - `shell-probe.mjs`: the sidebar rect must stay 244 wide at both viewports (the track is now `auto`). The gutter now holds the separator. Region F6 order is unchanged.
  - `rail-probe.mjs`: `RailItem` without `visual` is unchanged and must pass as is.
  - `strip-probe.mjs`: no MUST_NOT_MOVE change expected; the header now has a 28 px toggle at its end, so recheck the header title rect if a probe measures it.
  - Pods cluster check (rule 30: the sidebar changed).
- Screenshots: expanded header with toggle; separator hover and focus; mid-drag; collapsed column (current marked); flyout open beside a group (both themes); collapsed in a 1280x800 window.

## Measurement plan (fluidity)

- Per frame the splitter writes one `inline-size` on the `<nav>`. The page island then relayouts every frame; that cost is the risk.
- What runs per frame during a sidebar drag, from the code (not profiled):
  - Splitter: one `inline-size` write. No state, no React render.
  - Layout of the page island. Then one ResizeObserver callback per table (`DataTable/useMeasure.ts`), which sets the width.
  - One React commit of the `DataTable` component when its width changed. `planFit` runs once (samples and inputs are memoised). The commit writes `--_table-width`, `--_pin-0..4`, `data-ov-fits` and each `<col>`'s `--_width`.
  - No row or header component renders: the `body` and `header` elements are memoised on nothing that depends on the width. They do render in a frame where the set of pinned columns changes, and the body when the mounted row window changes.
  - So no kit change is made: the re-plan is already at most once a frame. If the measurement is over budget, the kit change is in `DataTable.tsx`/`useMeasure.ts`: while an ancestor `[data-shell-part="window"]` has `data-resizing`, keep the last width and read it once when the attribute goes.
- Measure: open the Pods list with 1000+ rows (seam fixture or kind cluster), record a 2 s horizontal sidebar drag (sweep 180 to 480) in Chromium (Performance panel) and in WebKit (Web Inspector Timelines, native WKWebView build). Report p50/p95 frame time, style/layout time per frame, React commits per frame (Profiler), and ResizeObserver callbacks per frame. Budget: p95 below 16.7 ms on the reference Mac. Record `uptime` (rule 27).
- If it is over budget: add `contain: layout paint` to the island, or defer the re-plan as above. Neither is done, because both need the measurement first.

## Review findings (2026-12-21)

1. A flyout the pointer opened gives focus back to where it was (`Session.origin`) when it closes or switches with focus in the panel.
2. A click on its trigger claims it and moves focus into the panel.
3. A handled menu key claims it.
4. Escape closes it from anywhere: a window capture listener, held only while a flyout menu is open (the shell's region route listens on the document before the menu host does).
5. Collapsed, the open flyout's group and the groups inside it (its submenus) are reported open; closed, none. Expanding, the tree reports its own set again. The flyout is a kit `MenuSource`, so counts arrive while it is open. Intent: `MenuEntry.onIntent` (new kit API, needs `api:update`) for flyout rows, `useToldIntent` (from `Tree.tsx`) for the column's leaves.
6. The pressed separator carries `data-dragging`; the window's `data-resizing` draws only the cursor (`Sidebar.css.test.ts`).
7. The comment no longer claims the palette keeps focus.
8. `splitter.ts` header corrected; per-frame cost under "Measurement plan".

The kit tests for 1 to 4 were seen failing before the fix. The new Sidebar and CSS tests (5, 6) were not run before the fix.

## Vertical room (expanded mode)

The header is 41 px and the tree rows are the kit Tree's. Both follow ch16 R6 and ch12 SB1 as the shell README cites them. Unchanged, no cause found. The header now also holds the 28 px toggle, which fits in 41 px with no height change.

## Backend catalog

- TANGENTIAL, `plugin-sdk@v0.58.0/pkg/action/chord.go:88` `reservedHostChord` (case `chordControl, chordMeta`, line 101) and its mirror `ui-next/shell/core/chords.ts` `hostPhysicalChord`: add Mod+B (Control+B and Meta+B) to the host-reserved chords. Then add one row to `internal/keymap/schemes/omniview.json` (title `Toggle sidebar`, folder `host.sidebar`) and the golden rows. Interim: no default chord; button and palette only.

## Open questions for the owner

- OPEN: the requested key binding for the sidebar toggle is not delivered. The plugin SDK's host-reserved chord list (`plugin-sdk@v0.58.0/pkg/action/chord.go:88`) has no free suitable chord: Mod+1..9 and Control+Alt+1..9 are the tab jumps, Mod+0 is zoom reset, Mod+Shift+E is `host.extensions.slots`, and the rest are system or editing keys (redo, Hide Others, window cycling). The keymap model cannot hold a titled command without a chord (`internal/keymap/schemes.go:225` `checkCommands`, `internal/keymap/keymap.go:77`), so the command is not on the Keyboard page and cannot be bound there. Options: (1) add Mod+B to the SDK reserved list (an SDK release, then one scheme row); (2) allow unbound titled root commands in the keymap model.
- If Mod+B becomes a host chord (option 1), Control+B (tmux prefix) on Linux and Windows no longer reaches the integrated terminal, as in VS Code. Confirm that trade.
- Collapsed column: node `status` badges and the plugin `accent` tint are not drawn (RailItem with `visual` draws the glyph only). Flyout entries cannot carry modifier-click dispositions (they navigate the plain way, like a tree keyboard choice) and show no approximate counts. Confirm, or ask for kit additions.
- The pane sash (`panel/panes/sash.ts`) is a ratio splitter with its own gesture code; it was not merged into `splitter.ts` (different model: shares, not a size). Candidate follow-up if one primitive is wanted there too.
