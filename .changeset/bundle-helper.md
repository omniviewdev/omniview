---
"@omniviewdev/vite-plugin": minor
"@omniviewdev/runtime": patch
---

`omniviewBundleV1()` is the one build helper for a plugin's new-UI page. It sets the `System.register` output and the shared externals, folds the CSS into the entry inside the kit's plugin layer, compiles the extension descriptor, and fails the build where the host would refuse the bundle. `omniviewExtensionsV1()` is no longer exported.

Migration: call `omniviewBundleV1()` in your vite config in place of `omniviewExtensionsV1()`. Delete your own externals, output, sealed-import and CSS-fold rules and any bundle check. Name the libraries you compile in under `bundle`. A build packaged under another id than `plugin.yaml`'s passes it as `pluginId`.
