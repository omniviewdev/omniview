# TP1: tooltip placement keeps off the pointer path

Goal: tooltips in the bottom workbench (the Logs tool's vertical toolbar: Follow, Pause, Wrap lines, timestamps, Copy, Clear, Export) opened below their trigger, where the pointer travels to reach the next control, so moving down the column was blocked by the tip of the one before it. Make placement account for the direction the items run and the area of the window, so the same class of fault is fixed in every view, not just this toolbar.

Worktree: `~/Repos/omniviewdev/worktrees/fix-tooltip-placement`
Branch: `fix/tooltip-placement` (from `origin/main` 312c98cc1)

## Design

Three layers, all in the kit's one tooltip host, so every view inherits them:

1. `place(anchor, size, viewport, preferred?)` (`packages/kit/src/components/TooltipHost/placement.ts`): the asked side first, then its mirror, then the default order (below, above, right, left), then the existing no-room fallback. A side tip is centred on the trigger on the cross axis, so it never stands in front of the items above or below it.
2. `tip(text, { side })` emits `data-ov-tip-side` (`tip.ts`); the host reads it off the trigger or the nearest group that names one, so a column names its side once on the container (`controller.ts` `preferredSide`).
3. Derivation: a trigger inside `role="toolbar" aria-orientation="vertical"` takes the horizontal side away from the window edge it stands against (right in the left half, left in the right half) without the view asking. The Logs toolbar is fixed by this alone: `RovingGroup kind="column" role="toolbar"` already says `aria-orientation="vertical"`.

Shell: the rail (`ui-next/shell/Rail.tsx`) names `data-ov-tip-side="right"` once on each of its two groups (a plain `role="group"`, which may not carry `aria-orientation` without breaking axe).

## Mock errata

Design 12 (the tooltip host) names one static order: "Below, then above, then right, then left". The mock (`core.js place()`) has no notion of the direction a set of controls runs; in a vertical toolbar that order puts every tip in the pointer's path down the column. This row deviates for vertical toolbars and for views that name a side; the default order for everything else is untouched. Needs the lead's ruling for the errata pass (row N10).

## Log

- 2026-12-19: red tests committed (`241c5f25f`): placement preferred side, `tip` side option, host tests for derivation, inheritance, mirror-first fallback, invalid names. Fix committed (`d8f4ac5ef`). Kit verify green (generate:check, tsc, stylelint, 140+ tests, build, API report; `TipSide` exported to close the forgotten-export warning). PR #1385 opened; all rule-17 local checks green (see Exit test).
- 2026-12-19: CodeRabbit reviewed: 1 comment (minor, functional correctness) — a horizontal toolbar nested in a vertical one took the outer column's side. Fixed: `preferredSide` resolves the nearest `[role="toolbar"]` and reads its own `aria-orientation`; regression test added (suite 114/114 green). Comment answered, thread resolved. Next: CI answers; lead merges.

## Dev tools

- `pnpm --filter @omniviewdev/kit exec vitest run src/components/TooltipHost` — the host's own tests, green without a dist rebuild (source-level), faster than `verify`.
- API report order trap: `api:update` reads the built `dist/types`; after any source change rebuild (`run build`) before `run api:update`, or verify fails on a stale signature comparison.

## Backend catalog

Nothing: the fault and its fix are all in the shipped UI.

## Exit test

Run 2026-12-19, worktree, machine load 8.4 to 18.4 (shared with other agents; rule 27):

- Kit `verify`: green (generate:check, tsc, stylelint, tests, build, API report).
- `pnpm test ui-next`: 663 files, 16,010 tests, green. Root `pnpm test`: 815 files, 17,951 passed, 7 skipped, green.
- `tsc` both projects plus the kit's; `eslint` both trees (needs `NODE_OPTIONS=--max-old-space-size=8192` at this machine load: it OOM'd at the default heap once, unrelated to the change), `lint:ui-policy`, `lint:css`: green.
- Tooltip probe, both engines, both viewports, `FONT_DELAY_MS=40`: green — "the tooltip meets the budget and the behaviour in both engines" (report `/tmp/tp1-tooltip-probe.json`).
- Real surface (`OMNIVIEW_UI=next task build:server`, server mode at `:34115`, throwaway HOME): the parts page mounts the new `ColumnToolbar`; hovering its first button sets `data-placement="right"` on the window's tooltip host, and the tip clears both buttons below it — the derivation is live in the shipped bundle.

Not verified: the Logs toolbar with cluster data (the fresh channel root auto-synced no plugins, so no Pods page; the toolbar's own code path is the probed one), the rail on the live shell (no rail renders on the plugin screen), and the seam check (no scenario touched; rule 39 keeps it off PRs anyway).
