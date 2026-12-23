---
'@omniviewdev/runtime': minor
'@omniviewdev/vite-plugin': minor
---

A plugin project needs no peer exception and no output-directory line.

`@omniviewdev/base-ui` and `react-router` are optional peers of the runtime: a plugin of the new shell loads neither. **A plugin of the previous shell that relied on its package manager to add them must now list them itself.**

`omniviewBundleV1()` writes into `OMNIVIEW_BUILD_OUTPUT_DIRECTORY` for every build, with or without `src/extension.ts`, and refuses a project that names another output directory than `dist` under it. Remove `outDir: process.env.OMNIVIEW_BUILD_OUTPUT_DIRECTORY || 'dist'` from your config (keeping it does no harm).
