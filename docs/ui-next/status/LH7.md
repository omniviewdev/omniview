# LH7: a page's table beside the quick view

Goal: with the quick view's lane open, a page's data table looked broken (LK15's Connections: Status cut behind the pinned first column, the Actions column out of sight, nothing saying the table scrolls). Host and kit only, generic.

- Worktree: `~/Repos/omniviewdev/worktrees/lh7-inspector-room`, branch `fix/lh7-inspector-room`, cut from `origin/main` `8280a0d67` and rebased onto `65fb46801` (#886, backend credential code: no file in common with this change) before the final gates.
- Evidence: `~/Notes/omniview/landing-shots/2026-12-01_LK15_quick-view-for-a-cluster-that-cannot-connect-…-chromium.png`.

## The cause (reproduced on the real host, Chromium and WebKit, 1440 x 900, 1280 x 800, 1100 x 800)

Not the shell, not the lane. The page region takes the room it really has (island 776 / 616 / 436 px with the lane, 1,141 / 981 / 801 without; `Shell.module.css:48` `minmax(0, 1fr)` and `PageHost.module.css` shrink correctly), and a table of the plugin's five columns (identity 206 at its floor, then fixed 160, 130, 120 and 184 = 800 px) is given a region of 752 / 592 / 412 px.

1. `TableFit/planFit.ts:88` (`scroll = fixedTotal + Σmin > available`): the table cannot fit, so it scrolls sideways inside `DataTable.module.css:14` (`overflow: auto`). That is the kit's rule and the mock's (13 T3 to T7); no column "gives way" because all four are `fixed` by the plugin's own declaration.
2. The only cue was `DataTable.module.css:333-335`: a 1 px `--ov-border-subtle` line, drawn only after a scroll. At rest the Actions column is cut by the region's edge (1440) or out of sight (1280, 1100).
3. `pinPlan` (`planFit.ts:158`) pinned at the start only, so a keyboard focus on a trailing button scrolled the table by the whole deficit (measured: `scrollLeft` 48 at 1440, 208 at 1280) and slid Status under the identity column with that hairline as its only edge.

Measured numbers, before: region 752 / 592 / 412, table 800, Actions at x 922 (right edge 1106 past the region's 1058), no cue. The scratch page was a five-column `DataView` (identity with a second line, State, Version, Region, Open and a `...` button) in the landing variant of the connections fixture, so the sidebar and the lane had the real widths.

## The mock decides against a narrower lane

Measured in the mock (`k8s-connections.js` `preview`, Chromium): its inspector docks at `clamp(320, 36vw, …)`: 518 px at 1440, 461 at 1280 (wider than our 360), and becomes an overlay in a frame of 1,200 px or less. Its Connections table (708 px) is clipped the same way beside it ("Oper", "Re-a", "Reg"), identity pinned, a 1 px edge, no hiding and no reflow. A lane under 360 has no basis there, and would not help: 800 px needs a lane of 312 at 1440 and none at 1280. No column priority or hiding was built (the mock's "N columns hidden at this width" is a page's own `wide` set, not the table's).

## The fix (93 product lines added with their comments and 30 removed; the proof adds 165, about 1.8 times: 127 before the review round)

- **The commands that end a row stay at the end edge.** `DataTable` marks the last column when it is `fixed`, has `hideHeader` and is not sortable (`trailing`); `planFit` returns `end` (its slot) once the table scrolls and the column leaves 96 px (`PIN_RESERVE`) for the rest; when the start pins and the commands together would leave less, the commands stay and the start pins go. The cells carry `data-ov-pin="end"` and are sticky at `inset-inline-end: 0`. No public prop was added (`api/` is unchanged); `hideHeader`'s doc says it.
- **An edge line at both pinned edges** (`--ov-border-raised`, a 1 px inset line: the start group's still only after a scroll, the end group's whenever it is pinned). A shadow was tried and dropped: the popup shadow is invisible in the dark themes and blotchy per row in the light ones; no shadow token exists.
- **Scroll padding** (`--_cover-start` and `--_cover-end` on the region, only while the table scrolls): a scroll the browser makes on its own stops clear of the pinned columns instead of under them. It does not move a control that is already inside the region and under a pin (next bullet).
- **A control that takes the focus is moved clear of the pins** (`onFocus` on the region, `onMouseDownCapture` for the press). WebKit counts a control that is inside the region but under a sticky column as in view, so its scroll to a focus, and the scroll padding with it, leave the control there; Chromium did the same for a control inside the region and under the end column (measured with the handler off). The handler scrolls by the overlap, rounded up to the whole pixel WebKit scrolls by. It leaves alone the region itself (focus returning to it would subtract the start cover from the person's scroll: 84 to 0 in both engines, measured), a control inside a pinned cell, and a press. A press is a flag that `mousedown` sets (in the capture phase, so a cell that stops the event cannot hide it) and the end of that task clears: the task that also gives the control its focus. The first version asked `:focus-visible`, which a text field matches after a press (measured in both engines): a press on a text field under the end pin moved the table from 60 to 168, under the pointer. It measures with left and right, so it is for left-to-right layouts.
- **The room rule (`inspector.hasRoom()`).** One optional member of `CustomPageContextV1.inspector`, `() => boolean`: whether the window can draw the region now (the shell's `inspectorRoom`, the rule `useInspectorRoom` applies, 1,024 px). A read, not a subscription; a page asks when it builds its menu or handles a press. Paragraph at the head of `contract/v1.ts`. `show` still draws nothing and calls `onClose` in a narrower window.

## Verification

- Red first (`41dee5a0f`): planner, table and host tests failed for the right reason, then the product.
- Real host, both engines, lane open (identical numbers in Chromium and WebKit; the scratch five-column page, not committed): the Actions column is pinned with its right edge equal to the region's (1058 / 898 / 718 at 1440 / 1280 / 1100), 1440 and 1280 keep the identity pinned too, 1100 drops the start pin and keeps the commands; with the lane closed the table is as before (no pin, no overflow). Dark and light themes looked at.
- Permanent reproduction: the kit example `DataTable/CommandsInReach`: four columns (the identity pinned at the start, State 160, Group 160 with a button, Actions 96 with no header word, pinned at the end), in a figure of two parts-page cells, so a region of 430 to 460 px holds a table of 598. The probe section `commands` runs it at 1440, 1280 and 1024 wide in both engines: both pins present, the table overflows, the commands whole inside the region at the start of the scroll, the edge line, the scroll padding equal to what the pins cover (182 px and 96 px), both pins at their edges of the region again once the region is scrolled to the middle, the scroll left where it is when the region takes the focus, and a Group-column button, blurred, scrolled back to the start and focused again at each width, left clear of both pins (their edges taken after the focus). `ONLY=commands` runs the section alone (12 s).

## Mutants: 14 of 14 killed

| Mutant | Killed by |
|---|---|
| the end pin is never applied (`? last : -1` becomes `-1`) | planner "stay at the end edge…" and "keep the end edge…", table "stay at the end edge…" (3 failures) |
| the 96 px rule inverted (the commands dropped, the start group kept) | planner "keep the end edge and give up the start pins…" |
| the edge line missing (the `box-shadow` of the end cells) | probe `commands`, both engines, 1440, 1280 and 1024: "the pinned commands have no edge line" |
| the scroll padding removed | probe `commands`, both engines, all three widths: "the scroll padding is auto auto, and the pinned columns cover 182px 96px" |
| `hasRoom` wrong at 1,024 (`>` for `>=`) | host test "tells the page…" (`room: false` at 1,024), among 34 failures of the host and shell tests (jsdom's window is exactly 1,024 wide) |
| the end pin while the table fits (`scroll &&` dropped) | planner "are not pinned while the table fits…" and table "are not pinned while the table fits…" |
| a sortable column counted as commands (`!sorts` dropped) | table "are not pinned while the table fits, or when the column has a word to sort by" |
| `--_cover-end` not set | table "stay at the end edge…" (`80px`) |
| the focus handler never acts | probe `commands`: WebKit at 1440, 1280 and 1024, Chromium at 1280 and 1024 (the control inside the region, under the pin); run again on the final guard, same result |
| the start pin loses its inset (`inset-inline-start` of pin 0 removed; the attribute and `position: sticky` kept) | probe `commands`, both engines, all three widths: "a pinned column left its edge of the region when it scrolled: the identity at 189 …"; the probe as committed before the review round passed this mutant |
| the region itself no longer left alone by the handler | table test (the scroll 90 became −128) and probe `commands`, both engines, all three widths: "the scroll moved from 84 to 0 when the region took the focus"; the earlier probe passed it |
| a control of a pinned cell no longer left alone | table test (90 became 170); not the probe: Chromium scrolls a control of the pinned end cell into view itself (84 to 168), so the probe does not assert it |
| the press flag removed | table test (90 became 130) |
| the press flag never cleared | table test, the key after a press (90 where 130 is expected) |

Applied with the edit tool, one at a time or stacked and peeled off in order (the three probe mutants of the first round), and restored each time, so each failure above is the first assertion that mutant reaches. The unit mutants of the first round ran before two last proof trims (the width reset moved into the file's `afterEach`, the host page's button shortened), which change nothing a test asserts; the mutants of the review round ran against the final tests.

| Gate (once, after the last edit of the code and the rebase onto `65fb46801`) | Result |
|---|---|
| kit `verify` (generate:check, tsc, stylelint, tests, build, API report) | exit 0: 131 files, 3,219 tests; dist check passed; no report change |
| `tsc -p tsconfig.app.json`, `tsc -p tsconfig.test.json` | exit 0, exit 0 |
| root `pnpm lint` (eslint, `lint:ui-policy`, `lint:css`), then `lint:ui-policy && lint:css` alone | exit 0, exit 0 |
| root `pnpm test`, `TMPDIR` fresh, `CI` unset | exit 0: 544 files passed, 1 skipped; 12,689 tests passed, 3 skipped |
| `node scripts/ci/seam-shards.mjs check` | ok: 34 phases, 358 controls, 31 units |
| kit probe, both engines, 1440 x 900, `FONT_DELAY_MS=40` | exit 0, no failure (parity, themes, lane, applied and `commands`) |
| `OMNIVIEW_UI=next task build:server` | exit 0 |
| seam phases `connections` and `extensions`, once per engine | Chromium 29.3 s and 24.8 s, WebKit 31.9 s and 20.2 s, exit 0 |
| shell probe `ONLY=inspector`, both engines, 1440 x 900 and 1280 x 800 | exit 0, no failures |

After the review round (PR #887), on the final tree: kit `verify` exit 0 (131 files, 3,220 tests, dist check passed, no report change), `tsc -p tsconfig.app.json` and `tsc -p tsconfig.test.json` exit 0, eslint on `packages/kit/src/components/DataTable` and `packages/kit/probes/kit-probe.mjs` exit 0, and the probe section `commands` (`ONLY=commands`, both engines) clean in 3 runs of 3. Not run again after it: root `pnpm test`, the seam phases, the whole kit probe and the shell probe (the change is the kit's `onFocus` handler, its tests and the probe section).

## Review round (PR #887, CodeRabbit: three findings, all valid)

1. **The region itself** (the handler): focus returning to the region made `target` the region, and the handler subtracted the start cover from `scrollLeft` (a table scrolled to 84 went to 0, in both engines; in the table test 90 became −128). Red test first (against `5f7b4a2af`; the message of `14b7494881` names that commit by its hash before the rebase, `4afb8cc9a`), then `target === region` in the guard. A control inside a pinned cell was already left alone (`closest('[data-ov-pin]')`); it now has a test that fails without it.
2. **`:focus-visible` is not a keyboard-only guard** (the same comment): a text field matches it after a press, measured in both engines. A press on the visible start of a text field under the end pin moved the table from 60 to 168, under the pointer. The press is now the flag described above; after it, in both engines, the same press leaves the table at 60, while a script focus and a Tab into the field still move it to 168 (`/tmp/lh7/text-field.mjs`, scratch). `:focus-visible` was dropped rather than kept beside the flag: for a press the flag is enough, and nothing could show the second guard doing anything else.
3. **The probe measured the pins before the scroll**: it compared the focused control with pin edges taken before the focus scrolled the table, so a start pin that kept its attribute and lost its stickiness passed. The probe now scrolls to the middle and measures both pins again, and takes the pin edges of the focus check after the focus. Shown: with `inset-inline-start` of pin 0 removed, the probe as committed exits 0 and the new one fails in both engines at 1440, 1280 and 1024.

## The WebKit `extensions` failure (step 6b, the "alpha" link not visible)

It failed twice in the first two gate runs and passed in the third. Rerun in WebKit only, one fresh process per run, the two builds interleaved, load average 4 to 15 (other agents):

| Build | `extensions` alone | `connections`, then `extensions` |
|---|---|---|
| `origin/main` `8280a0d67` (its own worktree and server build) | 5 of 5 pass | 5 of 5 pass |
| this branch | 5 of 5 pass | 5 of 5 pass |
| this branch with the start cover applied while the table fits (the code that ran when it failed) | not run | 5 of 5 pass |

Not reproduced in 25 runs, in either build, so it is neither shown to be this change's nor shown to be older. The step is the owner's Things list, a table with no command column that does not scroll. Both failures came straight after the kit probe and `pnpm test` in one script, at a load average of 8 to 12. The cause was not isolated; recorded here only.

## Showcase

`~/Notes/omniview/landing-shots/2026-12-01_LH7_{before-1440x900-the-actions-column-is-cut-off-at-the-edge-with-no-cue, before-1280x800-the-actions-column-is-out-of-sight, after-1440x900-the-actions-column-stays-at-the-end-edge, after-1280x800-the-actions-stay-and-the-columns-pass-under-an-edge-line}-{chromium,webkit}.png` (real host, the scratch five-column page, lane open).

## Not verified, and limits

- The focus handler measures with left and right: left-to-right only. The app has no right-to-left layout and the stylesheet's parts are logical (they would flip), but in right-to-left the handler would scroll the wrong way; not tried.
- Chromium scrolls the table itself when a control of the pinned end cell takes the focus (84 to 168 in the probe: to the cell's place in the table, not to where the sticky cell is drawn); WebKit does not. The handler leaves such a control alone, as the table test shows, and the probe does not assert the scroll for it.
- A focus a script gives, after the task of a press, is corrected like a key's.
- A column of commands must say `hideHeader` (and be last, fixed, not sortable) to be pinned; the Kubernetes plugin's Actions column does (`ui/src/landing/collection.tsx:50`), so it needs no change.
- The native window, themes other than dark and light, a translucent material, and a table with a selection column and an end pin together (planner-tested only).
- The scratch five-column page is not committed: the example and the probe section are the reproduction.

## Dev tools

Scratch only, `/tmp/lh7/`: `host.mjs` (the real host with the landing variant, port 39711), `measure.mjs` (region and column geometry with the lane, per engine and width), `focus*.mjs`, `try-css.mjs` (edge styles injected into the running page), `mock-server.cjs` and `mock-measure.mjs` (the mock's inspector and table), `gates.sh`, `baseline.sh` and `flake*.sh` (the `origin/main` worktree and the interleaved WebKit runs), `probe-commands.sh`, `probe-pair.sh` (the committed probe and the edited one against one build: a mutant the old probe passes and the new one fails), `text-field.mjs` (a press on a text field under the end pin, both engines). Committed: the example `DataTable/CommandsInReach` and the probe section `commands`.

## Log

- 2026-12-01: worktree, reproduction on the real host (numbers above), the mock measured; red tests (`41dee5a0f`); planner, table, stylesheet, scroll padding, `hasRoom`; example and probe section; gates; the seam `extensions` WebKit run failed twice and passed on the third.
- 2026-12-02: the focus handler (WebKit), the example widened to two cells so both pins show, the probe asserts pins, edge line, padding and focus in both engines; nine mutants, all killed; proof trimmed to about 1.5 times the product; the `extensions` failure rerun 25 times without a repeat; rebased onto `65fb46801`; final gates; pushed.
- 2026-12-02 (review of PR #887): the handler leaves the region itself and a press alone (a flag on `mousedown` in place of `:focus-visible`), the probe measures both pins after a scroll and the region's focus; five more mutants, all killed; kit `verify`, both tsc projects, eslint and the probe section re-run.
