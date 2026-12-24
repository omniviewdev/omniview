# Palette resource kind and activation

Workspace: `~/Repos/omniviewdev/worktrees/palette-kind-priority`, branch `feat/palette-kind-priority`, based on `cb850349f`.

Keep the activated resource highlighted until dismissal. Distinguish kinds with their own glyph and label, preserve connection and scope, and rank equally strong name matches using the active page and plugin-owned preferences. The host must not contain domain-specific priorities. Verify with ranked judgments and real browser interaction across two list pages.

Real browser-server proof (Chromium, local cluster, [companion plugin PR](https://github.com/omniviewdev/omniview-plugin-kubernetes/pull/380)): the same partial name ranked the Pod first on Pods, a ConfigMap first on ConfigMaps, and the Deployment first on Overview. The full ConfigMap name still won on Pods. Enter opened the native Pod detail page; the active descendant, selection, and first two rows’ paint stayed unchanged through dismissal. Palette fixture probes also passed in WebKit. Native WKWebView was not exercised.

## Dev tools

`BenchmarkBroadNavigationKind` compares broad search across 100,000 documents. Baseline and kind-aware runs scored 20 candidates with 13 allocations; median query time rose from 58.0 to 79.3 microseconds on the development machine. Go relevance tests compare bounded top-K with exhaustive results. The palette browser probes exercise delayed dispatch and responsive context columns.
