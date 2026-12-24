# Stable command palette results

Workspace: `~/Repos/omniviewdev/worktrees/stable-palette-frames`, branch `feat/stable-palette-frames`, based on `ce727b248`.

The search field follows typing immediately. The palette publishes rows, selection and footer as one result frame, rather than presenting each provider's intermediate answer. Verification covers current-query settlement, stale activation, cancellation, deadlines and browser paints.

## Dev tools and verification

`ui-next/shell/probes/palette-plugins.mjs` samples browser paints through rapid edits and staggered replies. Chromium and WebKit kept the waiting results and footer byte-identical at 1440×900 and 1280×800. Both showed only the previous frame and its settled replacement. The real plugin-provider seam passed in Chromium server mode. The Kubernetes search check opened the native ClusterRole page after exact and transposed queries. Native WKWebView was not tested.

676 targeted tests, both TypeScript projects, and kit verification passed. A batch waits at most five seconds after its applicable debounce before committing available results with timeout diagnostics.
