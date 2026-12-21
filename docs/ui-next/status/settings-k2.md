# Status: settings K2 (tree model in the kit)

- Agent: K2TreeModel
- Worktree: `~/Repos/omniviewdev/worktrees/settings-k2`, branch `wip/settings-k2` (from `wip/settings-k1-tokens`)

## What changed

- `ui-next/shell/core/tree.ts` and its test moved to `packages/kit/src/tree/` and ship as `@omniviewdev/kit/tree` (new package entry, DOM-free like `./theme`; `check-dist` fails if it imports anything).
- Added `flatten` (single pass, reuses an `out` array; `visibleRows` is `flatten` into a new array), `allGroupIds`, `filterTree`, `typeahead`.
- Importers `Shell.tsx`, `Sidebar.tsx`, `Tree.tsx`, `Tree.test.tsx`, `settings/view/Nav.tsx` import from `@omniviewdev/kit/tree`; no re-export left in the shell.
- API report `packages/kit/api/kit-tree.api.md`, config `api-extractor.tree.json`.

## Checks

- Unit tests first (red: `allGroupIds is not a function`), then green: 48 in `packages/kit/src/tree/tree.test.ts`.
- `tree.bench.ts` (`pnpm bench packages/kit/src/tree/tree.bench.ts --run`): 10,000 nodes, all open: `flatten` mean 0.11 ms (budget 8 ms); `filterTree` 0.04 ms.
