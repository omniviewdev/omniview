# Status: CV1 (kit parts for the container views: NavList, Meter, Timeline)

**State: in review; the review's findings (P1-1, P2-1 to P2-6, five P3s) fixed.**

- Goal: v1 of the richer container views, kit side. Three parts that the Containers tab of the Kubernetes plugin is built from, with no word of the plugin in them: `NavList` (a vertical list that switches one panel), `Meter` (a quantity against a scale, with marks and an open end), `Timeline` (rows of spans, a cadence and marks on one axis). The plugin PR follows once this one has merged and the plugin has re-vendored the host.
- Worktree: `~/Repos/omniviewdev/worktrees/container-views-kit`
- Branch: `feat/container-views`, cut from `origin/main` `c86be681e`.
- PR: <https://github.com/omniviewdev/omniview/pull/1022> (ready for review). CodeRabbit was rate-limited on it (its one comment is the notice), so no automated review ran; the review of the PR is the lead's, in `local://kit-review.md`, and its findings are fixed in the second pair of commits (red test, then fix).
- Owns: `packages/kit/src/components/NavList/`, `Meter/`, `Timeline/`, their lines in `packages/kit/src/index.ts`, `src/generated/examples.ts` and `api/kit.api.md` (generated), and their guidance in `packages/kit-docs/content/` (the docs build fails for a public part with none).

## Progress

- 2026-12-08: design read (the lead's container views design, sections 5 to 6 and 10); worktree installed with `pnpm install --frozen-lockfile`.
- 2026-12-08: red tests committed first (`test(kit): NavList, Meter and Timeline, red`): 4 files, failing on the missing modules.
- 2026-12-08: the three parts, their CSS Modules (layer `ov.components`), examples and guidance written; the red tests green; `api:update` run (117 lines added to `kit.api.md`, nothing removed).
- 2026-12-08: kit `verify`, `task check:ui-typecheck`, eslint, `lint:ui-policy` and `lint:css` pass; probe and screenshots below.

## Decisions

- Review round (PR 1022): the `Timeline` grid lines and `now` line are laid over the lane's column out of the grid's placement (they had collapsed to the axis row); a cadence runs to the end of its axis with no cap, and a pitch under 4 px is rounded up to a whole number of cadences (`round(up, 4px, ...)`), so a dense cadence stays a line of real ticks; the axis has three to five ticks and the unit is drawn once, after the last (`unit`, and `format` returns the number only; the design's 5.3 sketch put the unit on every tick, the lead ruled once per axis); chip and value columns have widths that do not follow the rows (`metaWidth` 160 or 240, value 72 px), so stacked timelines share lanes; `Meter` has `valueWidth` (4, 10 or 18 characters, a least width) so tracks on one scale end together, a 60 px least track, and the open end fades the last 16 px of the amounts as well; `NavList` takes `id` as `Tabs` does (tab `<id>-tab-<entry>`, panel `<id>-panel`, the kit's `TabPanel` is its panel) in place of `controls` and `navListTabId`, and a state may be `queued` (the clock); gradients that run toward the end of a track follow the direction of writing; an open span meets its tail with a straight edge. Not done, on purpose: P3-4 (a NaN position still draws at 0) and P3-5 (the gap in a middle-cut name belongs to `MiddleEllipsis`).
- A geometry check for them is in the kit probe (`ONLY=container`, and in the full run): the `now` line and every grid line reach the last row, a cadence ends where its lane does, stacked timelines have equal lane edges, tracks of meters on one scale end at one x. It failed on the first commit's parts (18 lines in both engines) and passes now.

- Tab labels, owner decisions and the plugin split are the lead's design; this PR only makes the parts.
- `NavList` is a tablist, as `Tabs` is, for the same reasons: one Tab stop (the selected entry), arrows with wrap, Home and End, automatic activation. It adds type-ahead (a letter goes to the next entry that starts with it; a letter typed again cycles; a longer prefix stays on the entry that still matches; the buffer resets after one second). The accessible name of an entry is built from where it is and what it carries: `Group: Step 2: label, detail, state word, mark words`; the heading itself is hidden from assistive technology, so it is not read twice.
- `navListTabId(controls, id)` is exported (not in the design's type list): the panel a `NavList` switches needs `aria-labelledby` of the selected tab, and the id scheme is the list's.
- `Meter` is one image, named by its label, its value and the words of its parts and marks. A part that has no length draws nothing (not even its edge). The open end fades the empty track only (a CSS mask on the rail), so that the amounts and the marks stay whole. A word inside a part of a tall meter is shown while the part is at least 28 px wide (a container query on the part), because CSS cannot know a text's width.
- `Timeline` draws a cadence as ONE box with a repeating tick in its background (a gradient whose period is exactly the cadence), capped at 120 ticks; it never builds a node for a tick. The axis is 1-2-5 ticks, at most four (`ticks.ts`, `niceTicks`, computed from whole steps and one division so 0.3 is 0.3). Every row is a subgrid of the whole timeline, so labels, chips and values line up; the chip and the value column exist only when some row has one.
- Grid line names are not used: the CSS Modules transform hashes them and the build refuses a pattern without `[local]`; the lane's column is a private property (`--_plot`).
- Data parameters (`--_start`, `--_size`, `--_at`, ...) are set by `style` as `ProgressBar` sets `--_percent`; each is read with a fallback so that `no-unknown-custom-properties` stays on.

## What ran

From this worktree, on the tree of the commit that closes this file.

- `pnpm --filter @omniviewdev/kit run verify`: exit 0 (generate check, tsc, stylelint, tests, build, API report; the vocabulary guard runs inside the tests).
- `task check:ui-typecheck`: exit 0 (4 s).
- `pnpm exec eslint ui-next packages/kit --report-unused-disable-directives && pnpm lint:ui-policy && pnpm lint:css`: exit 0.
- `pnpm --filter @omniviewdev/kit run api:update`: `kit.api.md` +117 lines; `kit-examples.api.md` unchanged (the examples entry holds the registry type only).
- Kit probe, `FONT_DELAY_MS=40 node packages/kit/probes/kit-probe.mjs` from `env -i`, run on the final tree (load average 29.2 33.5 30.4 before it; 5 min 54 s) and once before the examples' frames were widened: WebKit and Chromium at 1440 x 900 and 1030 x 720. It ends with 39 failures, and the same 39 lines (hosts and ports aside) come out of `main` at `c86be681e` (6 min 4 s there): `MiddleEllipsis/*: selecting the name copies ""` in both engines at both viewports, `commands`: a pinned column left its edge of the region (WebKit, three widths), and `page errors: 404 .../missing/plugin-icon.svg` (plus a WebKit `ResizeObserver loop completed with undelivered notifications`). No failure line names NavList, Meter or Timeline.

## Screenshots

`CV1/` holds the three parts on the parts page (`/?screen=parts`, `OMNIVIEW_UI=next pnpm dev`) in the dark theme (`void`) and in the light theme (`light`), 1440 x 900.

## Not verified

- The parts have not been run in the plugin or in the real host: the plugin PR does that (rule 8). Only the parts page was run.
- A per-part geometry probe was not written for these three parts: the kit probe runs over their examples on the parts page (it reported nothing against them), and the screenshots were read by eye in Chromium only. WebKit rendering of `Timeline` (subgrid, container queries, mask) was not looked at in a screenshot.

## Dev tools

- `packages/kit/probes/kit-probe.mjs` (existing): run with `FONT_DELAY_MS=40`; it builds ui-next, serves it and walks the parts page in WebKit and Chromium at both viewports, so the new examples are measured by it.
- A throwaway Playwright script, not committed, took the screenshots of the parts page for this file (`OMNIVIEW_UI=next pnpm dev`, port 9245, `/?screen=parts`, `data-example="<Part>/<Example>"` boxes).
