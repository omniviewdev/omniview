---
'@omniviewdev/runtime': minor
---

Breaking: `useResources`, and the types `UseResourcesOptions` and `AcquiredResourcePage`, are removed from `@omniviewdev/runtime/ui/v2`, and the entry that a contribution's view is given has no `useResources` any more. Nothing is kept under the old name. A plugin page or a contribution reads a collection or one object with `useBinding({ source: 'resources', plugin, connection, type, scope, representation, updates })` or `useBinding({ source: 'object', plugin, subject })`, and reads `state` (`DataState`) where it read the flags of `useResources` (`isSyncing`, `isSynced`, `isLive`, `sourceError`); `listSourceStateOf` and `detailStateOf` map it to the page contract. `docs/views/MIGRATING.md` ("`useResources` is gone from the plugin entry") has the table.

A contribution that names it fails to build against the new types. The main entry (`@omniviewdev/runtime`) keeps `useResources` for the old app, with its signature, reading through the same binding store.

The owner chose a straight removal under the same major. The surface gate (`packages/omniviewdev-runtime/scripts/surface.ts`) records it in `approvedRemovals`, and the `host/ui-runtime@2` snapshot moves to revision 13.
