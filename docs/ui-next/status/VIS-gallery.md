# VIS gallery: allocation, rollout and partial readings

Goal: make the reusable parts of VIS-02/03/04/15 available as copyable Kit examples without publishing host wrappers or adding plugin API. Worktree `../worktrees/vis-01`; staging `wip/vis-gallery`, review `docs/vis-gallery`.

- 2026-12-20: Reviewed the 23 staged slices against `5f184761f`. Kept authorization, visibility and selection in the host. Reused Heatmap, Disclosure, Meter, Legend, Readout and MissingValue. Matrix and WorkspaceToolbar are the next independent examples to consider.
- 2026-12-20: Three consumer tests failed at `6b03a00fec`. Added examples at `d88069a9c0`; bounded the wide reading and compacted the unit list at `a49d5d021f`. All 47 scoped tests, ESLint and Stylelint passed. First full run hit unrelated 5 s limits under load (57.72, 65.76, 70.68); rerun with four workers, unchanged limits. No benchmark, live data or shipping route.
- 2026-12-20: `VITEST_MAX_WORKERS=4 pnpm --filter @omniviewdev/kit run verify` passed (8,288 tests, all API reports). Generated 1,274 docs and checked 1,006 example bundles. Chromium and WebKit passed at 1280 dark, 1440 light and 352 high-contrast dark. Checked keyboard disclosure and dismissal, all 13 labels, the allocation key, the missing limit and page width. [Review branch](https://github.com/omniviewdev/omniview/pull/new/docs/vis-gallery).
