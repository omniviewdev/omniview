---
"@omniviewdev/vite-plugin": patch
---

The extension packager refuses a view or feature that imports `pluginData` from `@omniviewdev/runtime/ui/v2`, by name and at build time, as it already refuses `extensionRootOf` (a type-only import of `PluginData` goes through): the copy of the entry that the host links to a contribution leaves the name out, since a plugin's own saved data stays with the plugin's own pages.
