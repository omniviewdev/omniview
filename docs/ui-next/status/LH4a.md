# LH4a: kit `InspectorPanel`

Goal: the kit part the quick view of a plugin's page is drawn with: a right-hand panel with a header (title, icon, meta line, status, Close), a key-value body (rows of text or lists of short text), a notice, and footer actions (one primary, an optional menu trigger). Data-only props. It is the first of three host slices (LH4a the part, LH4b the shell's right region, LH4c `inspector.show` on a custom page); the shell and the contract are not touched here.

- Worktree: `~/Repos/omniviewdev/worktrees/lh4a-inspector-panel`
- Branch: `landing/lh4a-inspector-panel` (from `origin/main` `f20cab13c`)
- Plan: `~/Notes/omniview/landing-held-plan.md`, section 3 (LH4) and 4.4 (LH4a). Mock: `core.js` `AWS.drawer('inspect')` and `overlayHeader`, `core.css` `.sheet`.

## Log

- 2026-11-30: worktree made, `pnpm install --frozen-lockfile` and `task packages` run (load average 31 at the start of the install, 80 at the first build; other agents share the machine).
