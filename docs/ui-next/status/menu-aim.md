# Nested menu pointer navigation

Worktree: `~/Repos/omniviewdev/worktrees/menu-aim`, branch `wip/menu-aim`. Keep parent navigation responsive while preserving diagonal travel to a child.

- 2026-12-20: Traced delayed sibling focus to the shared kit controller. Limited grace to movement toward the open panel and matched the expanded arrow to its side.
- 2026-12-20: Menu and PageHeader tests passed (277), as did kit verification (7,755 tests), targeted ESLint and both builds. Checked return, vertical switching, left/right placement and shadows on the built parts page.
- 2026-12-20: Verified the Kubernetes plugin at 676d4d68 in an isolated Go browser host on kind-kind, using the Grafana pod in observability. Both engines passed diagonal travel, vertical switching and 12 direct returns from Forward port to Service account RBAC permissions. The first port and parent row aligned at y=93. Native WKWebView not tested.

## Dev tools

Playwright via the kit probe server, WebKit and Chromium, TerminalTargets at 1440×900 and 1000×900 (forced flip). Load before checks: 18.20 21.80 19.20.

The Pods parity helper opened the live plugin at 1440×900. Capture listeners timed pointermove to focusin, not paint, with performance.now(). Maximum observed: Chromium 0.3 ms, WebKit 1 ms (whole-millisecond clock). Load before live checks: 34.33 32.70 26.41.
