# Migrate placements

This page lists every name that moved when placements got one catalogue, one error boundary, and one way for a page to name its records. Each entry says what to change in a plugin or in the host.

## List pages: `record` and `typeTarget`

`ListPageViewV1` names the record behind a row once. The host derives the selection identity and the delete target from it.

**Before:**

```ts
return {
  // ...
  actionRecord: (row) => hostRecordOf(row),
  actionTypeTarget: typeTargetOf(kind),
  selectionIdentity: (row) => identityOf(row),
  deleteTarget: (row) => deleteTargetOf(row),
};
```

**After:**

```ts
return {
  // ...
  record: (row) => hostRecordOf(row),
  typeTarget: typeTargetOf(kind),
  delete: true,
};
```

| Before | After |
| --- | --- |
| `actionRecord(row)` | `record(row)` |
| `actionTypeTarget` | `typeTarget` |
| `selectionIdentity(row)` | removed: the host takes the record's reference when it has an incarnation, else the record's key |
| `deleteTarget(row)` | removed: `delete: true`, or `delete: (row) => boolean` to say per row whether it may be deleted |

The host builds the delete target from `record(row)`: the reference and its source revision, the name from the reference's address, and the noun of the page as the kind. A row whose `record` returns nothing is not deletable. Only `true` or a function opts in: a page that sets `delete` to `false`, or to any other value, offers no Delete.

A record without an incarnation selects its row by the record's key, which the host holds as an `opaque:` identity. When the page gives another object under the same key (a replacement at the same address), the selection follows it, because nothing tells the two apart. Delete still refuses such a row: it needs a reference with an incarnation to pin what it deletes.

A list of rows that are not resources has no `record`, so it can no longer supply its own string identity, as `selectionIdentity` let it. The selection follows the row itself: a row object that the page gives anew is another row, and a row that is a string is its text.

## Detail pages: `record`

`DetailPageViewV1.actionRecord` is now `record`. `deleteTarget` and `deleteGeneration` keep their names. When a view has both `record` and `deleteTarget`, both must name the same resource.

## Error boundaries: `PlacementBoundary`

`ContributionBoundary`, `SectionBoundary`, the summary boundary of a list page, and the boundary role of `ExtensionView` are one component, `PlacementBoundary` (`ui-next/page/PlacementBoundary.tsx`). It takes the `placement` it guards, a `fallback`, an optional `resetKey`, and an optional `onError`. A boundary given `onError` reports through it and nothing else; without it the boundary writes one line that starts with `[placements]`. `ExtensionView` stays the owner of the extension view's lifecycle and wraps its body in a `PlacementBoundary` whose `onError` writes to `extensionDiagnostics.ts`.

| Before | After |
| --- | --- |
| `<ContributionBoundary name=...>` | `<PlacementBoundary placement=...>` |
| `SectionBoundary` | `PlacementBoundary` |
| the error handling of the `ExtensionView` class | `PlacementBoundary` with `onError` |

## Placement names, caps, and surfaces

The four placements, their kinds, caps, and load policy are in `packages/omniviewdev-runtime/src/ui/extensions/placements.v1.json`. `node scripts/gen-placements.mjs` writes `placements.ts` next to it and `backend/pkg/plugin/extplace/placements_gen.go`; `--check` fails when either is stale. Read a cap from `PLACEMENTS[placement].caps` in TypeScript, or from the `Caps` of the `Entry` that `extplace.Lookup(placement)` returns in Go.

Each entry also says what its placement takes: the action kinds an offer there may carry (`actions`), whether an offer may ask for the owner's declared read (`read`), and whether an outlet there has a scope key (`scoped`). A check of what a placement takes asks the table, never the placement's name: `placementTakes(placement, 'command')` or `isPlacementOf('menu', placement)` in TypeScript, `Entry.Takes(extplace.ActionCommand)` in Go. A placement added to the JSON must give all three, or the generator refuses it.

| Before | After |
| --- | --- |
| `SURFACE_LIMIT`, `SOURCE_LIMIT`, `EDGE_WINDOW` in `extensionAuthority.ts` | `PLACEMENTS[placement].caps.surface`, `.contributor`, `.edgeWindow` |
| `commandMenuKind` in `extension_command.go` | `extplace.KindMenu` and `extplace.Lookup` |
| `entry.Kind == extplace.KindMenu` in `extensionCommandPlacement` | `entry.Takes(extplace.ActionCommand)` |
| a placement name compared by hand to say what it takes: `'context-menu'` for a command or an information item, `'sidebar'` for no read and no scope key, `'detail-tab'` for a read | `placementTakes(placement, action)`, `isPlacementOf(kind, placement)`, `PLACEMENTS[placement].read` and `.scoped` |
| a union or list of placement names written by hand | `Placement`, `PlacementOf<kind>`, `PLACEMENTS_BY_KIND`, `isPlacementOf` from `placements.ts` |

## Tab context

`TabContext` has two new optional members, `resourceType` and `resourceKey`. The host sets them from the `typeTarget` of a list page and from the `record` of a detail page. A tab saved before this change has neither.

## Contract checks and test helpers: `@omniviewdev/runtime/ui/testing`

The check that the host makes of a bundle's exports (`admit`), the list-filter check it needs, and the guard that a surface carries no sentence (the prose helpers) are runtime source now. A plugin's tests import them from `@omniviewdev/runtime/ui/testing`. The host reads what else it needs (`openable`, `readTarget`, `currentOf`, `leafOf`, `isVisualKey`, `visualRefOf`, `PALETTE_LIMITS`) from the files in `packages/omniviewdev-runtime/src/ui/contract/` by their source path, as it reads the runtime's other internals: no entry of the package carries them. `ContractError` and `admitOrThrow` stay in the host.

The prose helpers have the names and signatures of the copy a plugin kept in its own `ui/src/contract/prose.ts`. The file moved from `ui-next/testing/prose.ts` to `packages/omniviewdev-runtime/src/ui/contract/prose.ts`, unchanged, and a plugin's tests import it from `@omniviewdev/runtime/ui/testing`: the plugin's copy is deleted, and `hack/vendor-host.sh` copies no prose helper any more.

| Before | After |
| --- | --- |
| `admit`, `Admission`, `openable`, `CONTRIBUTION_EXPORT_V1` from `ui-next/plugins/contract/admit.ts` | the same names from `@omniviewdev/runtime/ui/testing` (a plugin's tests) or `packages/omniviewdev-runtime/src/ui/contract/admit.ts` (the host) |
| `admitOrThrow` | stays in `ui-next/plugins/contract/admit.ts`, over the runtime's `admit` |
| `readTarget`, `leafOf`, `currentOf` from `ui-next/plugins/contract/sidebarTargets.ts` | `packages/omniviewdev-runtime/src/ui/contract/sidebarTargets.ts` |
| `isVisualKey`, `visualRefOf` from `ui-next/plugins/contract/visualRef.ts` | `packages/omniviewdev-runtime/src/ui/contract/visualRef.ts` |
| `PALETTE_LIMITS` from `ui-next/plugins/contract/paletteRows.ts` | `packages/omniviewdev-runtime/src/ui/contract/paletteLimits.ts` |
| `isListFilterCatalog` from `ui-next/page/listFilters.ts` and `ui-next/page/index.ts` | removed from the host; `admit` calls it (`packages/omniviewdev-runtime/src/ui/contract/listFilterCatalog.ts`) |
| `expectNoProse`, `proseOf`, `tipProse`, `watchTips`, `wordsOf`, `MAX_WORDS`, `MAX_NOTICE_WORDS`, `MAX_TIP_WORDS` and their types from `ui-next/testing/prose.ts` | the same names from `@omniviewdev/runtime/ui/testing` |

`wordyLabels(contribution, { names })`, of the same entry, gives the static labels, titles and tips of a contribution that are too long, each with its place. A plugin's test expects none:

```ts
expect(wordyLabels(contributionV1)).toEqual([]);
```

Shorten what it finds. When the text is a name (a kind's), list it in `names`. A green result covers **static text only**: what a hook or a component makes is not read, and the pages that show it are tested with `expectNoProse`.

`@omniviewdev/runtime/ui/testing` imports the root of the kit (for the glyph and status checks), and the kit's root imports React: loading `ui/testing` loads React, though no file of the entry reads React, the router, the query client or the host. The kit has an ES module and no CommonJS file, so the entry is a module only: it has no `require` condition and no `.cjs`, and the kit is a required peer of the runtime. The kit builds before the runtime (`task packages` does so), because the runtime's declarations and checks read the kit's built types. `pnpm --filter @omniviewdev/runtime run api:update` writes the entry's report, `api/testing.api.md`.

## Documentation

`docs/ui-next/decisions.md`, rows R10 and A29, named `@omniviewdev/runtime/ui/v1`. The curated entry is `@omniviewdev/runtime/ui/v2`; the loader still refuses a bundle that imports `ui/v1`.

## Layout store

Every arrangement a person makes of a kind of resource is one host-owned document, the settings category `layout` (`internal/settings/layout.go`), kept by one store for the window (`ui-next/plugins/host/layout/`, over `ui-next/shell/settings/hostDocument.ts`). It replaces the interim column store of host #1121 to #1128 and Kubernetes #396, which kept each plugin's choices in the key `host.table-layout.v1` of its saved data and the host's own tables' in the `columns` slot of the main window's saved state.

| You used | Now use |
| --- | --- |
| The key `host.table-layout.v1` of a plugin's saved data, and `LAYOUT_KEY` | `layout.document`, filed `<plugin id>/<scope>` (`lists`) |
| The `columns` slot of the main window in `windows.json`, `COLUMNS_SLOT`, `columnsSlot`, `slotBackend` | `layout.document`, filed `host:tables/<scope>` |
| `productionColumnLayouts`, `activateColumnLayouts` (one store for each plugin, started when the plugin's interface came up) | `createWindowLayouts`: one store for the window, started by `PluginHostScreen` with the window |
| `createColumnLayouts({ backend: (owner) => … })`, `layouts.activate(plugin)` | `createColumnLayouts({ backend })`, `layouts.activate()`; `layouts.of(owner)` is the owner's view of the one store |
| `LayoutBackend = Pick<PluginData, 'subscribe' \| 'getSnapshot' \| 'swap'>` | the page package's own `LayoutBackend` (`LayoutSnapshot`, `LayoutSwap`): it imports nothing from the runtime's `pluginData` |

`ColumnLayoutStore`, `ColumnLayoutBinding`, `useColumnLayout`, `useHostColumns`, `ColumnLayoutsContext`, `layoutScope`, `ColumnLayoutsHostV1` and `CustomPageContextV1.columns` keep their members. The same document holds the tabs and sections of detail pages (`details`) and the order of the bars' items (`chrome`); a later phase adds members by id with no version change.

### What it costs

`SettingsService.GetSnapshot` of the host scope is 38,958 B with the default document and 301,048 B with a full 256 KiB document. The app entry grows by 4,728 B, 1,608 B gzip. Both were measured on main 4f3aaf529 against this change.

Every column choice is a commit of the host's settings, so `settings/changed` names the categories a commit wrote to (`{ kind: 'host', categories: ['layout'] }`), and a reader of the host's settings asks the host again only for the categories it reads: for example the Plugins page and the registry cache for `developer`, the extension switches for `extensions`, the terminal for `terminal`, the layout store for `layout`, and Settings for the categories it draws a setting of. A change of a plugin's settings, or of a connection's, names none. A commit to a category this change does not know, such as a later `keymap`, reaches only the readers of that category.

### Choices people already made

Not carried over. Nothing moves the choices of the interim stores into the layout document: it starts empty, and a person arranges their lists again.

Nothing reads the places those stores wrote to. They stay on disk until someone deletes them by hand (`<state root>` is the host's state directory):

- `<state root>/plugins/<plugin id>/data/host.table-layout.v1.json`, one file for each plugin whose lists a person arranged: the key `host.table-layout.v1` of the plugin's saved data;
- the `columns` slot of the main window in `<state root>/windows.json` (`states.main.columns`): the host's own tables' choices. The rest of the file belongs to the window service and stays;
- where there is one, `<state root>/plugins/kubernetes/data/table.v1.json`: the key `table.v1` of the Kubernetes plugin's saved data, the connections table's own saved columns.

### Breaking: what is dropped

- Every column choice made since Dec 14 in the interim stores (host #1121 to #1128, Kubernetes #396), as above.
- The Kubernetes connections table's own saved columns, `table.v1`, are not read (placements plan Q24: people choose its columns again). Kubernetes #396, merged after the plan, carried them into the interim store, and that carry-over is dropped with the store.

### Until the Kubernetes change lands

Reset all does not stick for the Kubernetes landing table until the Kubernetes plugin's own column store is deleted in its paired change: the table keeps the choices of that store, which a reset of the layout document does not touch.

## U1: host points and the item kind

`utilizationV1` and the protocol `visuals/utilization@1` are removed from `@omniviewdev/runtime/ui/extensions/v1`, the decoder, the packager and the host. Nothing implemented the protocol, and a protocol the host publishes is now one that its catalogue defines (`placements.v1.json`, the protocols of the points the host declares): an offer names it by ID and carries no definition. Nothing stands in for the old name: there is no alias and no dual read, and a manifest that names `visuals/utilization@1` is refused as a protocol under a reserved owner.

| Before | After |
| --- | --- |
| `definePoint(owner, id, utilizationV1, { placement: 'overview-section', … })` | A protocol of the owner's own: `defineProtocol('<owner>/<name>@1', { kind: 'section', fields: { used: 'number', capacity: 'number' }, schema: { label: 'string', value: 'string' } })`, and the point built from it. The offers to the point are built from the same protocol |
| An offer built against `visuals/utilization@1` at another plugin's section point | An offer of the protocol of that point's owner, as for any other section point |

The replacement for what a utilization gauge was is a `ratio` cell, which does not exist yet: it arrives with the cell vocabulary of the composable views plan (V4) and is drawn by contributed columns (U4).

## Keymap

Breaking: action shortcuts accepted before this change are not carried over. The `omniview.action-shortcuts.v1` key of `localStorage` is no longer read or written, and nothing migrates it. Accept them again on the Keyboard page, or from the palette row that suggests one.

The chords of the window are one keymap now: `ui-next/shell/core/keymap/` over the defaults in `internal/keymap/schemes/omniview.json` (the file the native menu embeds and the window imports), and what a person chose, kept in the `keymap` settings category (`keymap.bindings`, one versioned document). The window reads and writes it through the client of a host document that the layout store uses too (`ui-next/shell/settings/hostDocument.ts`), which follows the commits that wrote to `keymap` and no others; the native menu shows them on the items it has, for those commits and no others. The Keyboard page (`ui-next/plugins/host/actions/KeyboardSettings.tsx`) replaces the Action Shortcuts page. A host command takes any chord that no overlapping binding holds and that is not one the browser, the operating system or text editing owns (`isOwnersChord` in `ui-next/shell/core/chords.ts`); an action keeps the rule it had.

| Before | After |
| --- | --- |
| `chordOf`, `panelChordOf`, `paneChordOf` from `ui-next/shell/core/chords.ts` | `physicalChord` there, and `keymap.route(name, event)` from `ui-next/shell/core/keymap`; the hooks and the router call it |
| `formatChord`, `tabChordText`, `toggleChordText`, `maximizeChordText`, `closeChordText`, `settingsChordText`, `slotsChordText`, `accessibleViewChordText`, `WEB_SETTINGS_CHORD`, `WEB_TOGGLE_CHORD`, `CLOSE_WINDOW_CHORD`, and `ui-next/shell/palette/chords.ts`, `ui-next/shell/settings/chords.ts` | `chordGlyphs(chord, platform)` from `ui-next/shell/core/keymap/glyphs.ts`, over `keymap.chordOf(command)` |
| `ACTION_SHORTCUTS_PAGE_ID`, `ACTION_SHORTCUTS_SETTINGS_TARGET` | `KEYMAP_PAGE_ID` (`keymap`), `KEYMAP_SETTINGS_TARGET` |
| the palette command `host.settings.actionShortcuts` | `host.settings.keymap`, titled Keyboard |
| `ActionShortcutSettingsContext`, `ActionShortcutSettings.tsx`, `actionShortcutSettingsProvider.tsx` | `KeyboardSettings.tsx`, drawn by `ui-next/shell/settings/view/Page.tsx` for the page `keymap` the host's settings declare, in the Settings sheet and the Settings window alike (no context, no provider) |
| `createActionChordBindings`, `useActionChordBindings`, `ACTION_CHORD_STORAGE_KEY` | `createKeymapBindings` from `ui-next/shell/chords/bindings.ts` and `keymapBindingsOf` from `ui-next/shell/chords/windowBindings.ts` (each window installs its store as its keymap once, with `useInstalledKeymap`: `PluginHost` and the Settings window; everything else reads it); the store is the settings service, not `localStorage` |
| the file-private `keydown` listeners of the tab, panel, palette, settings, slots and region hooks | `registerChordRoute` in `ui-next/shell/chords/router.ts`: four listeners for the window, one per phase |

A command is bindable by a person once its id is in a route's list (`ROUTES` in `ui-next/shell/core/keymap/keymap.ts`) or has no route, in which case the `actions` route runs it through the palette. A key a terminal or an editor owns (`panel/terminal/keys.ts`, `CodeEditor/runChord.ts`) and the keys of the consent dialog are not part of the keymap.

## U2: the command of an item

The status bar and the top bar take the `command` action as well as `info`. An item that carries a command exports it under its id and the word `Command`, beside its `watch` (`sweep` and `sweepCommand`), and a manifest where an offer has the id `<id>Command` of an item that carries a command is refused, in the packager, the window and Go alike, naming both offers. Nothing existing changes for a plugin: items could carry `info` only.

| Before | After |
| --- | --- |
| `actions: ["info"]` of `status-bar` and `top-bar` in `placements.v1.json` | `["info", "command"]`; the command is typed `ItemCommandV1<typeof offer>` |
| the exports of an offer: its id, in `featureExports`, `viewExports` and the packager's `Role.names` | `offerExports(offer)` of `wire.ts` (`commandExportOf` names the command's); the packager's `Role.exports` lists `{ name, offer }` |
| `loadExtensionFeature(authority, demand, signal)` | `loadExtensionFeature(authority, demand, name, signal)`: `name` is the export wanted, one of the offer's own |
| `declaration.kind === 'menu' && declaration.action.kind === 'command'` | `commandActionOf(declaration)`: a menu item's command, or an item's |
| `commandKey` inside `contributedMenu` | `commandKey(binding, chosenFor)` of `extensionCommand.ts`: one key for a menu and for a bar |
| `createItemController({ authority, facts, layouts, hostItems })` | the same and `command`, the run every surface has (`commandActs`); `BarEntry` has `busy` |
| `ResolveExtensionCommand` refusing every point of the host | it resolves a point the host declares against the catalogue and `extplace.HostGeneration` (the build of the catalogue, generated beside `HOST_GENERATION`) |

## U2: the view of an item

The status bar and the top bar take the `openView` action as well as `info` and `command`: an item may open a view of its own plugin in the sidebar the window has mounted, for the connection of the tab on screen, and is a mark where there is nowhere to open it. The view is a local view offer bound to the sidebar point the action names, checked as a menu item's is, except that the point is another plugin's (the item's target is the host's). The item has no second export, and nothing existing changes for a plugin: items could carry `info` or `command` only.

| Before | After |
| --- | --- |
| `actions: ["info", "command"]` of `status-bar` and `top-bar` in `placements.v1.json` | `["info", "openView", "command"]` |
| the destination check of `manifest()` in `wire.ts`: a menu offer's `openView` names a local view offer bound to the exact point | the same check, for a menu offer and for an item offer, read from the action either carries |
| `menuDestination(menu, candidates, placement)`: a `menu` binding, the owner of its point | `menuDestination(menu, candidates, placement, owner?)`: a menu or an item binding; the owner is the menu's own unless it is told, which an item of a bar, whose owner is the host, is (the plugin whose sidebar is mounted) |
| `createItemController({ authority, facts, layouts, hostItems, command })` | the same and `navigation` (`ChromeNavigation`: `current` and `subscribe`); `BarEntry.press` is `press` for an item that opens a view only while the navigation can open it |
| `startChrome({ authority, layouts, hostItems, now })` | the same and `navigated(changed)`, which `useChromeBindings` calls when `ChromeSources.navigation` is another |

## U2: the host's own items

The host's own items of the bars (the profiling build's indicator and a registry theme preview) are items of the bars as the ones plugins offer are. A component of the window that has the state says the item with `useHostBarItem` (`ui-next/plugins/host/placements/hostItems.tsx`), inside `ChromeItemsProvider`, and the shell is given no node for them. They are not offers of the authority: they are not on the Extensions page, and no switch or cap of extensions takes them from a bar. Both ask for the end of the bar's order (`OFFER_ORDER.max`), where they have always stood; a person's arrangement may move or hide them. Nothing changes for a plugin.

| Before | After |
| --- | --- |
| the prop of `Shell`, `PluginHost` and `PluginHostScreen` that carried a node of the host's own items, and `items` of `StatusBar`: a node the entry gave the shell to draw after the path | none: `chrome` draws every item of a bar, and an item of the host's own is said with `useHostBarItem` |
| `wkperfStatusItem()`: the profiling build's indicator, drawn as a node of the shell | `wkperfBarItem()`: the same build's component, which says `host/profiling`; the item is one glyph (the first capture's, else the profiler's, and the stopped mark when the host launched with no recorder), the recorder's health as the tone and the programs attached as the text; `labelOf` of `perf/status.ts` is gone, the tip is `stateOf` |
| `RegistryThemePreviewStatus` of `shell/plugins-page/ThemeRegistryPreview.tsx`: a kit button drawn in the bar | `RegistryThemePreviewItem` of `ui-next/registryThemePreviewItem.tsx`: `host/theme-preview`, the brush, the words End theme preview and the tip Restore your saved theme; a press ends the preview |
| the popover of a host item: always narrow | `HostPress` of a popover has an optional `width` (`BarEntry.width`, `ChromeEntry.width`), narrow where it says nothing; the profiling item's detail is wide |
