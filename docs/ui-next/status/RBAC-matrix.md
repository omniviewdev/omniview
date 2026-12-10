# Expanded matrix and inline row qualifiers

Goal: let dense relationship tables use the available width, with angled column labels and inline constraints on a row. Preserve the content-width matrix used by the Pod and Containers views.

Worktree: `~/Repos/omniviewdev/worktrees/rbac-matrix-host`, branch `wip/ui-next-rbac-matrix-kit`, from `origin/main`. Plugin integration: `~/Repos/omniviewdev/worktrees/rbac-matrix-k8s`, from `origin/feature/ui-next`.

- 2026-12-10: The first real-host RBAC proof matched kubectl for one restricted Role target and 73 aggregated ClusterRole targets. The owner requested an opt-in expanded layout and inline name restrictions after viewing the compact matrix. The plugin retains its existing SDK and finite action lane.

## Dev tools

Use the kit Matrix tests and an isolated browser-mode Go host against the local kind cluster. Verify both screen sizes in Chromium and WebKit, native table semantics, inline qualifiers, custom glyphs, and no change to compact callers. Browser-mode checks are not native WKWebView verification.

- 2026-12-10: Expanded mode fills the available width and angles column labels 30° from vertical. A generic row qualifier displays its first value inline. Additional values mount only on disclosure, as one text node. An older kit can be detected before rendering a restricted row.
- `kit verify`: all 6,001 tests passed, including the API and vocabulary guards. The container probe passed every geometry assertion in both engines at both viewports. Its only errors were the existing missing-plugin-icon fixture 404s documented in CV2 and CV3.
- Production React static rendering, 32 rows × 8 verbs, 31 measured runs after warmup: compact 0.325 ms median; expanded 0.235 ms; expanded with 5,000 collapsed qualifier values per row 0.276 ms. Last values were absent from markup. These are render costs, not interaction or paint timings.
