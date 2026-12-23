---
'@omniviewdev/runtime': minor
'@omniviewdev/vite-plugin': minor
---

A build with `omniviewBundleV1()` writes `ui-facts.json` beside `assets/`: the plugin's id, the versions of the runtime, kit and vite plugin, every file under `assets/` with its digest, and the parts of the host that the build used, each with the revision it needs. The plugin packager reads it. The host never serves it.

The runtime package carries the host's contract index as `@omniviewdev/runtime/contract/*`, which the build reads.

A build now fails when it cannot say what it uses: it imports a name that the host index does not have (the host would give the plugin `undefined`), it writes `export * from` a module the host shares, its plugin id is longer than 63 bytes or holds other than lower-case letters, digits, dots, underscores and hyphens, or its runtime is older than its vite plugin and carries no index. Keep the three packages at one version.
