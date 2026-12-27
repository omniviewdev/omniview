# Stable command palette results

Workspace: `~/Repos/omniviewdev/worktrees/stable-palette-frames`, branch `feat/stable-palette-frames`, based on `ce727b248`.

The search field follows typing immediately. The palette first published rows, selection and footer as one frame once every provider had answered; a slow provider then held back a command that was in memory, and Enter after a typed word did nothing until it had answered. Since then the list shows what is in memory at each key and adds what is searched below it, never above and never moving a row (`ui-next/shell/core/palette/README.md`).

## Dev tools and verification

`ui-next/shell/probes/palette-plugins.mjs` samples browser paints through rapid edits and staggered replies, and fails when a shown row moves or the active row changes while sources answer. The real plugin-provider seam passed in Chromium server mode. The Kubernetes search check opened the native ClusterRole page after exact and transposed queries. Native WKWebView was not tested.

676 targeted tests, both TypeScript projects, and kit verification passed. A batch waits at most five seconds after its applicable debounce before committing available results with timeout diagnostics.
