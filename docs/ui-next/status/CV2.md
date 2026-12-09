# Status: CV2 (container views v2, host PR: kit parts SensitiveValue, Matrix, LevelMeter, PathTree; the runtime's one-shot action call)

**State: in progress (kit side: parts being written, red tests first).**

- Goal: v2 of the richer container views, host side. Kit (`packages/kit`): four parts that the Kubernetes plugin's second PR is built from, with no word of the plugin in them: `SensitiveValue` (a stored value the page does not hold until it is asked for), `Matrix` (rows and columns are things, each cell is one mark), `LevelMeter` (a level on a short scale), `PathTree` (absolute paths as a tree with guides and two slots per row). Runtime (`packages/omniviewdev-runtime`): B-34, a one-shot, uncached `Action` call in `ui/v1` (nothing in the QueryClient, no notification, no activity lane).
- Owner decisions that bind this PR: reveal has no dialog (the press is the consent); a credential-looking inline value is masked by default (the plugin's rule, this PR gives it the part); no explanatory UI (no legends, no helper text; the part's states are glyphs and words in tips and names); visuals over text and tables.
- Worktree: `~/Repos/omniviewdev/worktrees/container-views-kit-v2`
- Branch: `feat/container-views-v2`, cut from `origin/main` `5b120ea9c` (includes #1022: NavList, Meter, Timeline).
- PR: not opened yet. It opens when the runtime agent reports its half done (one ready PR against `main`, not merged by the author).
- Owns (kit agent): `packages/kit/src/components/{SensitiveValue,Matrix,LevelMeter,PathTree}/`, their lines in `src/index.ts`, `src/generated/examples.ts` and `api/kit.api.md` (generated), their guidance in `packages/kit-docs/content/`, the `container` section of `packages/kit/probes/kit-probe.mjs`, and this file. The runtime agent owns `packages/omniviewdev-runtime/**` and sends its lines to this file through the kit agent.

## Progress

- 2026-12-08: design read (the lead's container views design, sections 6 to 10); mock read (`H.sensitiveValue`, `H.matrix`, `H.meter` in `core.js`, K21 of chapter 17); worktree installed with `pnpm install --frozen-lockfile`.
