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

### Choices people already made

Moved once, in Go, and never read from the old places again. `MigrateLayout` is a migration of the `layout` category. The settings service runs it at startup, before any window reads, and only while `layout.document` holds no document. It reads `<state root>/plugins/<id>/data/host.table-layout.v1.json` of every plugin directory and the `columns` slot of the main window in `<state root>/windows.json`, files every list under `<owner>/<scope>` (the plugin id, or `host:tables`), and writes the new document, so after the first start the category holds a document whether or not anything was moved. It deletes nothing: the old key and the slot stay, unread. No TypeScript reads either. If the owner prefers to drop the choices made since Dec 14 instead of moving them, remove `MigrateLayout` from the `Migrations` map in `main.go` (and delete `internal/settings/layout_move.go`) and say so here: every column choice made on a build from `main` would reset.

### Breaking: what is dropped

- The Kubernetes connections table's own saved columns, `table.v1`, are not read. The plan decides this (placements plan Q24: people choose its columns again); Kubernetes #396, merged after the plan, carried `table.v1` into the host store, and that carry-over is deleted. A person whose choice #396 already carried keeps it: it is in the host store, and moves with the rest.
- A document of another version is not converted.
- A column or scope the document's rules refuse is dropped, as the store drops it when it reads: more than 512 columns in a list, an id over 256 characters, a scope over 1,100 characters, a repeated id, a width that is not a positive whole number (a width over 8,192 is cut to it).
- The moved document is at most 256 KiB: a list that does not fit is dropped, the last key first.
