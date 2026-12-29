---
kind: removed
area: sdk
title: omniviewExternals()
audience: plugin-author
breaking: true
action: Use `omniviewBundleV1()`, and remove `@omniviewdev/providers` from your dependencies. MIGRATING.md has the steps.
instead: `omniviewBundleV1()`
---

`omniviewExternals()` has been removed from `@omniviewdev/vite-plugin`. The `@omniviewdev/providers` package has been removed too; Omniview provides what it contained.
