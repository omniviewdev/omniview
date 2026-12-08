# Status: WS2 (the rail's order, hide and overflow, selection and geometry)

- Worktree: `~/Repos/omniviewdev/worktrees/ws2-rail-order`, branch `feat/ws2-rail-order`, base `origin/main` 1e02cd214.
- Goal: (1) the rail's order is the host's: kept by the Go side, deterministic, a new plugin after the others, an update or reinstall keeps its place; the window reads it and says what the person did; (2) drag to reorder, Alt and the arrows, a menu per entry, hide into an overflow menu that also takes the entries that do not fit; (3) the open entry keeps the accent whatever has the focus, hover is not the open place; (4) the whole cell is the target and the paint, equal room either side of a 24 px glyph.

## Decisions

- **Where the order lives.** `backend/pkg/plugin/rail` (pure rules + a store over `plugin_rail.json` in the state root, written whole then renamed); `PluginManager.GetRailLayout`, `MoveRailEntry(id, before)` and `SetRailEntryHidden`; the event `plugin/rail_changed`. Nothing is placed before `Initialize` has listed every plugin, so the first order never depends on which plugin finished loading first. A plugin that goes away keeps its place (up to 64 gone ones, earliest forgotten first), so an update, which takes the record out until the plugin has started (`loader.go`), does not move it. The audit gateway allows the read and the event and denies the two writes.
- **How the window uses it.** `plugins/host/railLayout.ts` (framework-free store, injected client): the person's change is shown at once and sent one at a time; the host's answer to the last change stays. `PluginStore.arrange(order)` stamps each entry's `place`, so the rail, the panel's tools, the palette's providers and Home all follow one order (`rail.ts`, `compareRail`: places first, then the order the plugin declares for the ones the host has not placed). A plugin that did not load is listed in its place (`listedOf`), no longer at the end.
- **`RailV1.order` is kept** (a published member of the contract) and is now the fallback for a plugin the host has not placed.
- **Kit.** `useSortable` / `sortableItem` / `sortableStep` (`components/Sortable`: pointer drag with a marker in the top layer, one measure at the start, one write per frame, click swallowed after a drag, Escape cancels; Alt and the arrows) and `RailItem` (`components/RailItem`); `Icon` gains the 24 px size. API report updated.
- **Geometry and selection differ from the mock on purpose**: the probe (`rail-probe.mjs`) holds the new numbers and keeps the mock for what did not change (the track, the tab stop, the tip, the resting and hover colours, the radius).

## Not done / not verified

- The native window and a real plugin update/reinstall in a running host were not run; the order's persistence and the keep-place rule are held by Go tests (`rail`, `manager_rail_test.go`) and the window's wiring by `PluginHost.railOrder.test.tsx` and `PluginHostScreen.test.tsx`.
- The drag was exercised by unit tests (jsdom, boxes given) and not by the probe in a real engine.
- No wkperf numbers: the change adds no work to a render that has no rail change (the column is counted once and when it changes size; a drag reads the layout once).
