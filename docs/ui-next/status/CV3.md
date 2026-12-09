# Status: CV3 (container views round 2, host PR: kit counts, Matrix headers, PathTree v2, a compact filter, a section grid, the steering line for object visuals)

**State: in progress.**

- Goal: round 2 of the owner's feedback on the Containers tab, kit side. Generic parts only, no word of the plugin in them. Counts next to tab labels and in filter controls are one small box everywhere in the kit (`Count`); the Matrix's upright column names share one axis with their glyph and have room; `PathTree` is a real filesystem tree (a line for each path segment, the name first and the type after it, the facts in columns that line up, lines that open); the filter of a section sits on its heading line next to a search (`QuickFilters` `compact`, `SearchField` `size="row"`, a lane that wraps); `SectionGrid` lays sections out in as many columns as the width holds; the steering line (rule 7 of the feedback) for any visual that refers to an object.
- Worktree: `~/Repos/omniviewdev/worktrees/cv-r2-kit`
- Branch: `feat/container-views-r2`, cut from `origin/main` `51da70bc7` (includes #1028 and #1041).
- PR: not open yet.
- Owns: `packages/kit/src/components/{Count,SectionGrid}/` (new), the parts named above, their lines in `src/index.ts`, `src/generated/examples.ts` and `api/kit.api.md` (generated), their guidance in `packages/kit-docs/content/`, the `container` section of `packages/kit/probes/kit-probe.mjs`, the steering line in `docs/ui-next/AGENTS.md`, and this file. The plugin repository's half (the Environment, Mounts, Security, glyphs and Volumes of the tab) is another agent's.

## Progress

- 2026-12-09: feedback read (six screenshots in `/tmp/cv-r2/`), the kit read (Tabs, Chip, QuickFilters, SearchField, SectionCard, Matrix, PathTree, Menu, Popover, probe); worktree installed (`pnpm install --frozen-lockfile`, `task packages`); baseline `verify` green (230 test files, 35 s at load 7 to 10).

## Dev tools

- None yet.
