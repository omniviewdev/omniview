# LH6 · The data view's lane, applied filters, a strip with no chip pressed, an empty line with an action

Goal: four gaps the Kubernetes landing exposed in the kit (its notes `LK5-k8s.md` and `LK1-k8s.md`: a toolbar that stacks in four rows, no row for applied filters, "All" pressed while a folder narrows the list, no action in the empty line). Kit only, generic. Worktree `~/Repos/omniviewdev/worktrees/lh6-dataview-filters`, branch `landing/lh6-dataview-filters`, cut from `origin/main` `39dc305ad`. Not pushed.

## What was built (the API as built)

1. **Toolbar lane** (`DataView.module.css`, no prop). A toolbar with an end group (`WorkspaceToolbar`'s `end`: a view switch, the columns) takes what the strip leaves of its line, or the whole line under the strip when its controls do not fit beside it; its controls flow from the start, the end group sits at the end, the search is 280 px at most, and the lane wraps only when the pane is too narrow (the end group first). A lane that holds a search alone, with at most a command (every consumer so far), is as it was: 280 px, so the field does not move when "Clear filters" appears. In the real shell pane (1093, 933 and 677 px at 1440, 1280 and 1024 windows): beside the strip at 1440 and 1280, under it at 1024, one line at all three, both engines.
2. **`applied?: DataViewApplied`** = `{ items: { id, label, onRemove }[]; onClear?; clearLabel? }` (`DataView/applied.tsx`, type exported). A line under the strip and the toolbar: removable `Chip`s (`Remove <label>`) in a roving group named "Applied filters" (one Tab stop), then a ghost "Clear filters" (`filter-x`) when `onClear` is given. No items, no row. **Focus**: pressing Remove or Clear hands the focus, once the control is gone, to the Remove of the chip that took its place, else the one before it, else the toolbar's search (else its first control), never the document; focus that was elsewhere, or went elsewhere meanwhile, stays (a WebKit pointer press does not focus a button). Chip's doc says what a caller of `onRemove` owes; the fix is in the row, which knows the neighbours.
3. **`QuickFilters.narrowed?: boolean`**: All is not pressed either, so with no filter selected no chip is; a selected filter stays pressed; absent, nothing changes. (`DataView.quickFilters` forwards it.) `selected: string | null` keeps its meaning (null is All): a third value there would have been a silent change for a caller whose field may be undefined.
4. **`DataViewState` `{ kind: 'empty'; hint?; action?: FormAction }`**, also `EmptyBody`'s `action`: one `Button` (glyph, reason, busy as in `FormActions`) under the hint, in table and cards. Not on `no-match` (the toolbar owns Clear filters, plan E9).

Examples on `/?screen=parts`: `DataView/ToolbarLane`, `AppliedFilters` (also shows no chip pressed), `EmptyWithAction` (all three take more cells, as `InspectorPanel` does), `QuickFilters/NarrowedElsewhere`. API report refreshed by `refresh`: `DataViewApplied`, `applied`, `empty.action`, `EmptyBody.action`, `narrowed`.

## Existing consumers

Harness (`/tmp/lh6/shots.mjs`, pngjs compare): each example alone at a fixed place and width (the parts page's grid moves with every example added, and a figure at a fraction of a pixel paints another edge), 1440x900, 1280x800 and 1024x768, WebKit and Chromium. Two runs of the base build are equal (420 of 420). Base against this branch: **420 of 420 equal** (DataView, QuickFilters, Chip, WorkspaceToolbar, EmptyState, SearchField, PageHeader, CollectionFooter) and 24 new. At 900 px wide, DataView: 26 of 28 equal; `SwitchingViews`, the one lane with an end group, differs in both engines, as intended (its switch now shares the search's line). The real list page in the shell (`ui-next/page/probes/fixture.html`: list, searched list with "Clear filters", no-match, empty, error, loading, ready; 3 sizes; both engines): **42 of 42 equal** in the first full run and 41 of 42 in the last, where Chromium at 1024 (searched list) differs by 28 pixels of one level at the corner of the page header's Refresh button (code this branch does not touch); that shot is equal in three re-runs (base, branch, branch), so it was noise. The Extensions page was not shot (no fixture mounts it); its toolbar is the unchanged search lane and its tests pass.

## Tests, mutants, gates

- Tests: DataView +265, QuickFilters +38 (red on `origin/main`'s product code: 27 fail, in commit 1). The kit probe checks the lane at 1440, 1280, 1024, 800 and 520 wide and the focus after a keyboard remove and after Clear, in both engines; with the old cap put back by an injected style the lane check fails 12 times in each engine, clean it passes. axe: 0 violations on the new and changed examples, both engines.
- Mutants (scratch copy of `packages/kit`, one exact-string change at a time): **37 applied, 37 killed**. The first pass left one alive (the hand-off repeated): the React Compiler memoizes a test component, so a `rerender` with equal props never rendered the view again; the tests now change a prop (the strip's choice).
- Gates after the last edit: kit `refresh` and `verify` (131 files, 3,210 tests); `tsc` app and test projects; root `pnpm lint` (0 errors, the 8 baseline warnings, none in the new trees) with `lint:ui-policy` and `lint:css`; root `pnpm test` on a cold cache, `CI` unset (542 files, 12,644 passed, 3 skipped); kit probe, both engines and viewports, `FONT_DELAY_MS=40`; shell probe, both engines, `FONT_DELAY_MS=40`; page probe chrome stage; `react-compiler.test.mjs` (13). Load average 11 to 25 (`uptime`).

## Dev tools

Throwaway, in `/tmp/lh6` (not committed): `shots.mjs` and `compare.mjs` (before and after), `mutants.mjs` (scratch copy `/tmp/lh6/mut`), `lane.mjs` and `lane-control.mjs`, `axe.mjs`, `showcase.mjs`, and a scratch shell fixture (untracked `ui-next/page/probes/lane-scratch.*`, built with `build-lane.mjs`, deleted).

## Not verified

The native window, Windows; the plugin on the new API (not adopted here); a lane with a search and a choice but no end group still wraps at 280 px (by design: no consumer has one; give it an end group); the Pods cluster check and the seam; CI.

## Log

- 2026-11-30 worktree cut; evidence read (LK5 shot, notes, the mock's Connections page); baseline screenshots of every consumer (462, then the isolated-figure harness, 420).
- 2026-11-30 red tests (5922dded2), then the four items, examples, probe sections and API report (8090ea917); gates, mutants, showcase shots in `~/Notes/omniview/landing-shots/` (`2026-11-30_LH6_*`).
