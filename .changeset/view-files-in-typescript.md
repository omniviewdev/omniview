---
'@omniviewdev/runtime': minor
'@omniviewdev/vite-plugin': minor
---

A view file may be written in TypeScript: `ui/src/views/<name>.view.ts` with `defineView`, which `omniviewBundleV1()` writes out as `views/<name>.yaml`. With `CI` or `OMNIVIEW_VIEWS=check` set the build writes nothing and fails where the YAML is behind.
