---
"@omniviewdev/runtime": minor
"@omniviewdev/vite-plugin": minor
"omniview": patch
---

A plugin can offer a panel for the page of a resource or of a connection that is not its own (`hostPoints.resourcePanel`, `.connectionPanel`, with `size` and `opens`); nothing draws them yet. The build now refuses a type of another plugin that an offer links to and `requires` does not ask `get` for.
