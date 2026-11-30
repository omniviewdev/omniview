# LH4b: the shell's right region

Goal: when a page registers an inspector, the shell draws a fixed-width region at the right of the page island, beside the page (the page narrows, nothing overlays it), holding the content the registration gives (LH4c passes a kit `InspectorPanel`). It is the second of three host slices (LH4a the kit part, merged as #875; LH4c `inspector.show` on a custom page). No contract change, no plugin word.

- Worktree: `~/Repos/omniviewdev/worktrees/lh4b-shell-inspector`
- Branch: `landing/lh4b-shell-inspector` (from `origin/main` `9b47c3d18`, the LH4a merge). Not pushed.
- Plan: `~/Notes/omniview/landing-held-plan.md`, sections 3 (LH4) and 4.4 (LH4b).

## Log

- 2026-11-30: worktree made; `pnpm install --frozen-lockfile` and `task packages` run (load average 10 to 14).
- 2026-11-30: red step. The type (`ShellRegistration.inspector`, `ShellInspector`), nine unit tests (`Inspector.test.tsx`: 10 cases), the fixture case `?case=inspector`, and the probe section `inspector` with two controls (`inspector-checks.mjs`, run by `shell-probe.mjs`). All 10 unit tests fail with "no `complementary` region"; the section fails with "no region is drawn within 5 s" in Chromium at both viewports.
