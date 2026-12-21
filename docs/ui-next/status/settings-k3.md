# Status: settings K3 (kit Tree part)

- Agent: K3Tree
- Worktree: `~/Repos/omniviewdev/worktrees/settings-k3`, branch `wip/settings-k3` (from `wip/settings-k2`, with K8's `createMatcher`/`Highlight` cherry-picked)

## What changed

- `packages/kit/src/components/Tree/`: `Tree` (selectable `role="tree"`, roving tabindex, WAI-ARIA keys, `*`, type-ahead, Shift+F10 through `MenuHost`, chevron slot reserved on every row, glyph slot when any node has a `visual`, detail/count/status/modified columns, `trailing` slot, `Highlight` of a `Matcher`), `window.ts` (fixed-height windower, overscan 8), examples, tests. Exported from the root entry; `TreeHandle` via the `handle` prop.
- Indentation from the K1 tokens only: a row starts at `row-inset + depth * indent-step`.
- `stylelint.config.mjs`: `gap`/`padding` accept the indentation tokens and the depth calc (test added).
- `scripts/check-dist.ts`: the `./tree` entry may import a local chunk shared with the root entry, if that chunk imports nothing external.
- `packages/kit/probes/tree-probe.mjs`: layout geometry in WebKit and Chromium (indent, gutter, row height in both densities, edge-to-edge selection, window of 10k rows, End/arrow keys). Not yet registered in `scripts/ci/probe-units*` (shared files; Main to add a unit and manifest entry).

## Checks

- Red tests first (commit 9226b9f6a), then green: `Tree.test.tsx` (31), `window.test.ts`, stylelint test.
- Perf by test: 10,100 nodes draw <= 60 rows; an arrow key draws only the two rows that gain/lose the Tab stop (negative control: a prop that changes each render makes it draw 47 rows and the test fails); a scroll draws no row that stayed.
- Probe: chromium and webkit at 1440x900 and 1280x800 pass.
- Evidence: `/tmp/settings-evidence/K3-tree-*.png` (dark and light).

## Deviations

- `visual?: VisualRef` (as `NavList`) instead of the plan's `glyph`; `status` is `{ role, label, queued }`, not `StatusTone`; `surface` replaces `density` (that name is the theme's attribute); `handle` is a ref prop.
- The 24 px hover-reveal end slot is not built: `trailing` is always visible.
- Perf budgets in ms are not asserted in unit tests (load-dependent); row counts and re-render counts are.
- WebKit reports "ResizeObserver loop" at parts-page load regardless of Tree (observer disabled to confirm); the probe ignores that message.
