---
"@omniviewdev/vite-plugin": patch
---

The extension packager refuses a view or feature that imports `callAction` from `@omniviewdev/runtime/ui/v1`, by name and at build time, as it already refuses `extensionRootOf` and `pluginData` (a type-only import of `CallActionOptions` goes through): the copy of the entry that the host links to a contribution leaves the name out, since running an action of the backend stays with the plugin's own pages.
