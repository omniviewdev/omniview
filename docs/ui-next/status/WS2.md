# Status: WS2 (the rail's order, hide and overflow, selection and geometry)

- Worktree: `~/Repos/omniviewdev/worktrees/ws2-rail-order`, branch `feat/ws2-rail-order`, PR #1009, base `origin/main` 8ad919661 (rebased over #1008 and #1010).
- Goal: (1) the rail's order is the host's: kept by the Go side, deterministic, a new plugin after the others, an update or reinstall keeps its place; the window reads it and says what the person did; (2) drag to reorder, Alt and the arrows, a menu per entry, hide into an overflow menu that also takes the entries that do not fit; (3) the open entry keeps the accent whatever has the focus, hover is not the open place; (4) the whole cell is the target and the paint, equal room either side of a 24 px glyph.

## Decisions

- **Where the order lives.** `backend/pkg/plugin/rail` (pure rules + a store over `plugin_rail.json` in the state root, written whole then renamed); `PluginManager.GetRailLayout`, `MoveRailEntry(id, before)` and `SetRailEntryHidden`; the event `plugin/rail_changed`. Nothing is placed before `Initialize` has listed every plugin, so the first order never depends on which plugin finished loading first. A plugin that goes away keeps its place (up to 64 gone ones, earliest forgotten first), so an update, which takes the record out until the plugin has started (`loader.go`), does not move it. The audit gateway allows the read and the event and denies the two writes. A place that could not be written stays in the order in memory and is written by the next call.
- **How the window uses it.** `plugins/host/railLayout.ts` (framework-free store, injected client): the person's change is shown at once and sent to the host one at a time; the host's answer to the last change stays, and a read that was not shown because a change was on its way is asked again when the change is answered. `PluginStore.arrange(order)` stamps each entry's `place`, so the rail, the panel's tools, the palette's providers and Home all follow one order (`rail.ts`, `compareRail`: places first, then the order the plugin declares for the ones the host has not placed). A plugin that did not load is listed in its place (`listedOf`), no longer at the end.
- **`RailV1.order` is kept** (a published member of the contract) and is now the fallback for a plugin the host has not placed.
- **Kit.** `useSortable` / `sortableItem` / `sortableStep` (`components/Sortable`: pointer drag with a marker in the top layer, one measure at the start, one write per frame, click swallowed after a drag, Escape cancels; Alt and the arrows) and `RailItem` (`components/RailItem`); `Icon` gains the 24 px size. API report updated.
- **The sortable moves along the whole order.** A container that draws only the first of a list (the rail, with the rest in the overflow menu) gives the whole list as `order`: a key, or a drop past the last cell drawn, then moves along it (`dropBeyond`), so Alt and Down on the last cell moves the entry past the first one of the menu, as the menu's Move down does. The drop is worked out at the release from the pointer's own coordinates (a browser need not run a frame between a move and the release), and a press that the caller turned off is cancelled.
- **The rail keeps what it holds.** An open menu is dismissed when the entries it was made from change (`menuRevision`, the kit's `useMenu` revision), so a Move up made for an old order is not made for the new. The focus of a cell that goes away (the column shrank, the entry was taken off the rail, the host moved it out) goes to the overflow button, else to the cell that stands for the rail; a focus that was not on a cell is left alone.
- **A load is not an entry object.** The store gives a plugin another entry when the host's rail puts it elsewhere (`arrange`) or its icon changes. `sameLoad(now, held)` (the contribution and the generation) is what the draft flag of a hidden tab, the origin of a resource shell and a confirmed connection action compare, so a move of the rail does not clear a draft or end a shell's menu. Not changed: code that keeps the entry object in a memo key or tests `includes(entry)` (a toast's Retry, a list command or a delete in progress) refuses the action when the owner was moved between the moment it was made and the moment it runs; it does not retire anything.
- **Geometry and selection differ from the mock on purpose**: the probe (`rail-probe.mjs`) holds the new numbers and keeps the mock for what did not change (the track, the tab stop, the tip, the resting and hover colours, the radius).

## Checks (2026-12-08)

- Kit `verify` (generate:check, tsc, stylelint, tests, build, API report): 212 files, 5138 tests, pass.
- `vitest run ui-next/shell ui-next/plugins`: 455 files, 12263 tests, pass.
- `tsc` (app, test, kit), `eslint ui-next packages/kit --report-unused-disable-directives`, `lint:ui-policy`, `lint:css`, the React Compiler guard: pass.
- Go: `go test ./backend/pkg/plugin/rail/` (no `-short`) pass; `golangci-lint` v2.15.0 on the lines of the patch (the recipe of `status/N24-L2.md`): 0 issues.
- `rail-probe.mjs` with `FONT_DELAY_MS=40`, WebKit and Chromium, 1440 x 900 and 1280 x 800: no failures, geometry worst 0 (load average 25 at the start).
- Each new test was shown to fail against the code it is for: the old release and disable handling of the sortable, no `order`, no focus repair, no menu revision, entry identity in the three owner checks, no stale re-read in `railLayout.ts`, a placement dropped after a failed write.

## Real host

`OMNIVIEW_UI=next task build:server`, `HOME=/tmp/ws2/home`, `OMNIVIEW_CHANNEL=feature-ui-next`, port 34377, eight plugins: six of the fixture builder (`ui-next/plugins/fixture/build.mjs`, each with its own `assets/icon.svg` and `icon_url`), one with a process of its own (connections), one with no bundle (it does not load). Driven in Chromium (the whole flow) and WebKit (the same flow, a subset kept) by Playwright; the order the host keeps (`GetRailLayout`) is read at each step and is in `evidence/ws2-rail-order/real-host/steps.json`. Install, update and uninstall are the host's own bound calls (`InstallPluginFromPath`, `UninstallPlugin`).

- A drag of the last entry before the fourth drops once and the host keeps it; Move up from the menu works; Hide from the menu puts the entry in the overflow menu (unchecked in "Show on rail") and the button is the last cell.
- After a reload of the page, and after the host was stopped and started again over the same state root, the order, the hidden entry and the open entry are as they were.
- An update of the open plugin (0.0.1 to 0.0.2) leaves it in its place and still open; an uninstall takes its cell away and the host keeps its place, and the install brings it back there, not at the end; a plugin that was off the rail comes back off the rail.
- The open entry keeps the accent with the focus in the page; the entry under the pointer has a neutral fill.
- In a short window (1280 x 340) the entries that do not fit are in the overflow menu; the focus that was on the last cell is on the overflow button when the window shrinks; Alt and Down on the last cell moves it past the first entry of the menu and the focus is on the overflow button.
- Seen, not from this change: the plugin with no bundle answers its `assets/entry.js` with 400 (a console error), as in WS1.

## CodeRabbit (rule 16)

Ten comments, eleven findings, all handled in the PR: the placement that could not be written (kept in memory, `store.go`); the examples' a11y matrix rows for `RailItem` and `Sortable` (rendered, with axe, and each control must forward the sortable attribute); the release before the queued frame and the press turned off (`sortable.ts`); the entries of the overflow menu as neighbours (`order`, for the keys and the drop); the stale read after a pending change (`railLayout.ts`); the menu of an entry made for an old order (`menuRevision`); the focus of a cell that goes away; the resource shell's origin and the draft flag of a hidden tab across a move of the rail (`sameLoad`).

## Not done / not verified

- The native window (WKWebView) was not run: the real-host run is the browser server mode, in Chromium and in WebKit.
- No wkperf numbers: the change adds no work to a render that has no rail change (the column is counted once and when it changes size; a drag reads the layout once).
- The full root `pnpm test` was last run before the rebase over #1010 and #1008 (646 files, 15075 tests); after it, the shell, plugins and kit suites above were run, and CI runs the rest. `shell-probe` and `strip-probe` were not run in this pass (their failures before the rebase were all window-chrome parity, none on the rail).

## Dev tools

Scratch scripts, not kept (under `/tmp/ws2`): one builds the plugins with the fixture builder (extra entries added to `PLUGINS`, an `assets/icon.svg` and `icon_url` for each, `tar -czf` archives of a plugin at 0.0.2 and 0.0.1 with `COPYFILE_DISABLE=1`); one drives the page with Playwright (mouse drag, right click, `Alt+ArrowDown`, `setViewportSize`) and calls the host's bound methods with `POST /wails/runtime` (`methodName` of `backend/pkg/plugin.ServiceWrapper`).
