---
"@omniviewdev/vite-plugin": patch
---

`omniviewBundleV1()` compiles in the extension contract when a `#` subpath import of yours names it, instead of refusing it. The refusal of a file left beside the bundle now says how to inline it.
