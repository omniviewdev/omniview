---
'@omniviewdev/runtime': minor
---

Breaking: `useResources`, and the types `UseResourcesOptions` and `AcquiredResourcePage`, are removed from `@omniviewdev/runtime/ui/v2`, and the entry that a contribution's view is given has no `useResources` any more. Nothing is kept under the old name. A plugin page or a contribution reads a collection or one object with `useBinding({ source: 'resources', plugin, connection, type, scope, representation, updates })` or `useBinding({ source: 'object', plugin, subject })`, and reads `state` (`DataState`) where it read the flags of `useResources` (`isSyncing`, `isSynced`, `isLive`, `sourceError`); `listSourceStateOf` and `detailStateOf` map it to the page contract. `docs/views/MIGRATING.md` ("`useResources` is gone from the plugin entry") has the table.

The first host release after v0.36.0 does not serve the name. A plugin bundle that reads `useResources` from `@omniviewdev/runtime/ui/v2` is refused before any of it runs, and the plugin's page says that it was built for another version of the app and to update it (the log says which name, and that `useBinding` replaces it). A contribution that names it fails to build against the new types. The main entry (`@omniviewdev/runtime`) keeps `useResources` for the old app, with its signature, reading through the same binding store.

The surface snapshot `host/ui-runtime@2` moves to revision 12: the removal drops `useResources`, `UseResourcesOptions` and `AcquiredResourcePage` with their members from its items.
