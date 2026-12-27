# VIS-12 and VIS-19: comparison and dashboard controls

Worktree `../worktrees/vis-01`, staging `wip/vis-gallery-next`, review `docs/vis-comparison-controls`. Reuse Matrix and WorkspaceToolbar without changing the public contract. Keep data preparation and permission decisions outside Kit.

- 2026-12-20: Started from `7793e7b00`. Reviewed the private comparison and toolbar consumers. VIS-11 needs a separate Kit candidate with a consumer; it does not belong in this examples-only change.
- 2026-12-20: `a92285ec46` failed both new cases. `83ee61727a` passed scoped tests and ESLint, Kit verify with four workers (8,286 tests, API checks) and 1,005 typed example bundles. Chromium and WebKit at 352, 812, 1280 and 1440 verified inspection, clearing, board switches, search, time, connection and reset. Synthetic Storybook only, not native or production data. Load 89.05, 88.27, 84.00; no timing claims.
