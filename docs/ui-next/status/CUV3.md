# CUV3 · The Credentials page after the owner's second review: marks, titles, an action lane and a form that reads as one

Worktree `~/Repos/omniviewdev/worktrees/cred-polish-visual`, cut from `origin/main` `7909713d7`. Two pull requests, stacked, one commit each: **PR 1** (`feat/credentials-page-visual-polish`) is the kit's half and the page's list-filter validator; **PR 2** (`feat/credentials-page-visual-polish-host`, based on PR 1) is the page. This file is PR 1's; PR 2 brings it up to date.

The owner's review named five things: the Plugin column and the Plugin filter are plain text (no plugin icons), the detail's action buttons touch each other, the New credential plugin picker is a bare select, the form draws raw ids (the type `core.aws-credentials/v1`, field labels `access_key_id`, the word "secret" under a label), and a plugin can have several kinds of credential for one service. The page has what the host sends today (no backend change); a richer type catalog is studied apart. Owner decision: plugin marks and kit glyphs now; brand logos for a short reviewed list come later, in a PR of their own.

## PR 1: what changes

| Part | What | Why |
| --- | --- | --- |
| `FacetLabel`, `FacetVisual`, `ListFilterBar` summary | a facet's identity may carry `image` (a path on the window's own origin): drawn in place of the glyph, the glyph stands in when it cannot be drawn; `sameVisual` compares it | the Plugin filter's options and chips can show the plugin's own icon, the mark the rail draws |
| `ui-next/page/listFilters.ts` | no change to what the validator admits: a plugin's filter catalog carries no `image` (its tests and the contract's admission test say so: an image of the plugin's own icon route, of another plugin's or of any path of the window is refused) | the host draws a plugin's mark by the rail's own rule; an image that a plugin named would be drawn as a plugin's mark, its own or another's. The Credentials page is a host page: it never passes through the validator and carries its images itself |
| `InspectorPanel.lead` | the owner's own mark in the 20 px place of the icon, decoration, winning over `icon` and `visual` | the detail's header carries the plugin's mark (`PluginIcon`) |
| `Field.mark` | `{ icon, label, detail? }`: a glyph after the label (a `Badge`, not a Tab stop) that names what the field holds (a lock for a secret); the control is described by it | the secret marker is a glyph, not a word under the label |
| `RichSelect` (new part) | a single choice whose options carry a `visual`, a label and, if the owner says, a second line and a reason they cannot be chosen; the face of a `Select`, the keys of a select (typing the start of an option's label goes to it: closed it chooses, open it moves), one Tab stop in every engine (`tabindex` 0, as `Button` has it: WebKit leaves a button that names none out of the Tab order), the value picker's popup in one-choice mode (top layer, ticked chosen row) | the plugin picker and the type picker of the New credential form |
| `ValuePicker` popup, `OptionRow` | one-choice mode finished (it was declared and unused): the chosen value, the row the list opens on, the tick; an option's `visual` before its label | the popup `RichSelect` is made of |

Run red before the code (rule 5): `FacetLabel` image, `Field.mark` (4 of 5), and the summary chip that follows a changed image (green with the `sameVisual` comparison, red without it: `v=1` stayed on screen); after the review, the refusal of an image in a plugin's filter (red at the head that admitted it, green once the validator was as `main`'s), an option whose value is the empty string, the arrow of a locked select, the Tab stop attribute and the typeahead (red in the unit tests; in the form probe's `richselect` section red in WebKit and in Chromium on the kit built before: WebKit's Tab skipped the next select, both engines ignored typing), and, from the second round of CodeRabbit, the focus a lock takes with the list it closes and the words typed before an arrow, Home or End (red in the unit tests). Written with the code and never run red: `InspectorPanel.lead` and the first 12 tests of `RichSelect` (every example under axe).

## What ran

`uptime` before the runs: load average 4.9 to 12 on a shared machine.

- `pnpm --filter @omniviewdev/kit run refresh`, then `verify` (generate:check, tsc, stylelint, tests, build, API report), after the rebase on `main`: rc 0, 244 files and 5,993 tests. `api/kit.api.md`, `src/index.ts` and `src/generated/examples.ts` are regenerated and committed. `pnpm --filter @omniviewdev/kit-docs build`: ok.
- `tsc -p tsconfig.app.json` and `tsconfig.test.json`, `eslint` on `ui-next/page` and `ui-next/plugins/contract`, `lint:ui-policy`: ok. `vitest` on `ui-next/page`, `ui-next/plugins/contract` and `ui-next/shell/credentials-page` (45 files, 1,336 tests): pass.
- The kit probe, `node packages/kit/probes/kit-probe.mjs` from a clean environment with `FONT_DELAY_MS=40`, `VIEWPORTS=1440x900,1280x800`, both engines: red, as on `main`: 44 failures, against 41 on an earlier `main` (`51da70bc7`). In WebKit at 1440 x 900 the failures are exactly those of a run on `main` itself (`a10374ad9`, same environment): the `MiddleEllipsis` copy checks, the pinned column of `commands`, the busy loader's timing, the 404 of an example's image with a `ResizeObserver` message, and `lane at 1024`, which `main`'s own `QuickFilters` change brought. The comparison is in the pull request's description.
- The form probe (`node packages/kit/probes/form-probe.mjs`), every section, WebKit and Chromium at 1440 x 900 and 1280 x 800: 2,762 checks, 0 failures, with the `richselect` section (a plain Tab reaches the next select; typing the start of an option's label chooses it closed and moves to it open). Its three controls (`rich-tab-stop`, `rich-closed-typing`, `rich-open-typing`, unit `form-controls`) print `detected`, and `NOT DETECTED` with `ASSERTION_OFF=says`.
- Screenshots of the new examples on the parts page, WebKit and Chromium, 1440 x 900 (throwaway script, see Dev tools), in `CUV3-assets/after-kit/`: no page error.

## Screenshots

`CUV3-assets/after-kit/<part>-<example>-<engine>-1440x900.png`: `RichSelect-WithChoice`, `-Kinds`, `-OptionUnavailable`, `-Invalid`, `-Locked`, and the open lists `RichSelect-WithChoice-open`, `-Kinds-open`, `-OptionUnavailable-open`; `Field-WithMark` (the lock beside the label); `InspectorPanel-WithLead`.

`CUV3-assets/before/`: the page before PR 2, from its own probe on the unchanged tree (`filled`, `entry-plugin`, `entry-form`, `entry-replace`, each `-webkit-1440x900.png`). PR 2 adds `CUV3-assets/after/` beside them.

## Not verified

The root `pnpm test` and `pnpm lint` were not run whole (CI runs them); the new parts are tested in jsdom and drawn in the parts page, not yet in the Credentials page (PR 2).

## Dev tools

- A throwaway Playwright script (not committed) rendered the new examples on the parts page (`/?screen=parts&part=<Part>`) through `packages/kit/probes/serve.mjs` and `probe-lib.mjs` and took the screenshots above.

## Log

- 2026-12-09: worktree made, packages built, the page's probe run on the unchanged tree for the "before" shots.
- 2026-12-09: the kit half written and green locally; committed and saved on `wip/credentials-page-visual-polish`.
- 2026-12-09: kit probe run, screenshots taken, PR 1 opened. PR 2 (the page) follows on `feat/credentials-page-visual-polish-host`.
- 2026-12-09: the review asked that a plugin's filter catalog carry no image (the validator is as `main`'s again, with tests) and that `RichSelect` be a Tab stop in WebKit with typeahead, closed and open (unit tests, and the form probe's `richselect` section with three controls). `main` had moved six commits; the branch conflicted with it in `InspectorPanel` (`main` added `stateMark`, this adds `lead`: both kept) and in the kit docs' guidance for it, which is why the checks did not start on the push: rebased, regenerated, and every check above run again.
- 2026-12-09: CodeRabbit's second round on this branch had two valid findings on the select's new code, both fixed red before green: a lock that closes the list the focus is in leaves the focus on the document (the select takes it back, a focus the person had put elsewhere stays), and the words typed before an arrow, Home or End were still taken for words by a Space, which then chose nothing.
