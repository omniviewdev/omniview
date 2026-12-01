# LH7: a page's table beside the quick view

Goal: with the quick view's lane open, a page's data table looked broken (LK15's Connections: Status cut behind the pinned first column, the Actions column out of sight, nothing saying the table scrolls). Host and kit only, generic.

- Worktree: `~/Repos/omniviewdev/worktrees/lh7-inspector-room`, branch `fix/lh7-inspector-room`, cut from `origin/main` `8280a0d67`. Not pushed.
- Evidence: `~/Notes/omniview/landing-shots/2026-12-01_LK15_quick-view-for-a-cluster-that-cannot-connect-…-chromium.png`.

## The cause (reproduced on the real host, Chromium and WebKit, 1440 x 900, 1280 x 800, 1100 x 800)

Not the shell, not the lane. The page region takes the room it really has (island 776 / 616 / 436 px with the lane, 1,141 / 981 / 801 without; `Shell.module.css:48` `minmax(0, 1fr)` and `PageHost.module.css` shrink correctly), and a table of the plugin's five columns (identity 206 at its floor, then fixed 160, 130, 120 and 184 = 800 px) is given a region of 752 / 592 / 412 px.

1. `TableFit/planFit.ts:88` (`scroll = fixedTotal + Σmin > available`): the table cannot fit, so it scrolls sideways inside `DataTable.module.css:14` (`overflow: auto`). That is the kit's rule and the mock's (13 T3 to T7); no column "gives way" because all four are `fixed` by the plugin's own declaration.
2. The only cue was `DataTable.module.css:333-335`: a 1 px `--ov-border-subtle` line, drawn only after a scroll. At rest the Actions column is cut by the region's edge (1440) or out of sight (1280, 1100).
3. `pinPlan` (`planFit.ts:158`) pinned at the start only, so a keyboard focus on a trailing button scrolled the table by the whole deficit (measured: `scrollLeft` 48 at 1440, 208 at 1280) and slid Status under the identity column with that hairline as its only edge.

Measured numbers, before: region 752 / 592 / 412, table 800, Actions at x 922 (right edge 1106 past the region's 1058), no cue. The scratch page was a five-column `DataView` (identity with a second line, State, Version, Region, Open and a `...` button) in the landing variant of the connections fixture, so the sidebar and the lane had the real widths.

## The mock decides against a narrower lane

Measured in the mock (`k8s-connections.js` `preview`, Chromium): its inspector docks at `clamp(320, 36vw, …)`: 518 px at 1440, 461 at 1280 (wider than our 360), and becomes an overlay in a frame of 1,200 px or less. Its Connections table (708 px) is clipped the same way beside it ("Oper", "Re-a", "Reg"), identity pinned, a 1 px edge, no hiding and no reflow. A lane under 360 has no basis there, and would not help: 800 px needs a lane of 312 at 1440 and none at 1280. No column priority or hiding was built (the mock's "N columns hidden at this width" is a page's own `wide` set, not the table's).

## The fix (68 product lines added, with comments)

- **The commands that end a row stay at the end edge.** `DataTable` marks the last column when it is `fixed`, has `hideHeader` and is not sortable (`trailing`); `planFit` returns `end` (its slot) once the table scrolls and the column leaves 96 px (`PIN_RESERVE`) for the rest; when the start pins and the commands together would leave less, the commands stay and the start pins go. The cells carry `data-ov-pin="end"` and are sticky at `inset-inline-end: 0`. No public prop was added (`api/` is unchanged); `hideHeader`'s doc says it.
- **An edge line at both pinned edges** (`--ov-border-raised`, a 1 px inset line: the start group's still only after a scroll, the end group's whenever it is pinned). A shadow was tried and dropped: the popup shadow is invisible in the dark themes and blotchy per row in the light ones; no shadow token exists.
- **Scroll padding** (`--_cover-start` and `--_cover-end` on the region, only while the table scrolls): the browser scrolls a focused control clear of the pinned columns instead of leaving it under them.
- **The room rule (`inspector.hasRoom()`).** One optional member of `CustomPageContextV1.inspector`, `() => boolean`: whether the window can draw the region now (the shell's `inspectorRoom`, the rule `useInspectorRoom` applies, 1,024 px). A read, not a subscription; a page asks when it builds its menu or handles a press. Paragraph at the head of `contract/v1.ts`. `show` still draws nothing and calls `onClose` in a narrower window.

## Verification

- Red first (`c8df5328a5`): planner, table and host tests failed for the right reason, then the product.
- Real host, both engines, with the lane open (identical numbers in Chromium and WebKit): the Actions column is pinned with its right edge equal to the region's (1058 / 898 / 718), 1440 and 1280 keep the identity pinned too, 1100 drops the start pin and keeps the commands; with the lane closed the table is as before (no pin, no overflow). A control that a focus would leave under the end column (a button inserted in the Region cell) is scrolled clear at 1280 by Chromium and by WebKit (once something in the table had the focus); at 1440 it was not under the column. Dark and light themes looked at.
- Kit probe, both engines, 1440 x 900, `FONT_DELAY_MS=40`: parity, themes, lane and applied sections pass; the new section `commands` (example `DataTable/CommandsInReach`, 1440, 1280, 1024 wide) passes the geometry in both engines and the focus in Chromium.

| Gate (once, after the last edit of the product) | Result |
|---|---|
| kit `verify` (generate:check, tsc, stylelint, tests, build, API report) | exit 0: 131 files, 3,220 tests; no report change |
| `tsc -p tsconfig.app.json`, `tsc -p tsconfig.test.json` | exit 0, exit 0 |
| root `pnpm lint` (eslint, `lint:ui-policy`, `lint:css`) | exit 0 |
| root `pnpm test`, `TMPDIR` fresh, `CI` unset | exit 0: 544 files passed, 1 skipped; 12,689 tests passed, 3 skipped |
| `node scripts/ci/seam-shards.mjs check` | exit 0 |
| `OMNIVIEW_UI=next task build:server` after the last edit | exit 0 |
| seam phases `connections` and `extensions`, once per engine | Chromium 28.9 s and 19.4 s, WebKit 30.1 s and 19.1 s, exit 0 |

The WebKit run of `extensions` failed twice before that with `getByRole('link', { name: 'alpha' })` not visible at the step "6b. THE SWITCHES" (the owner's Things list, a table with no command column, so none of this change runs there) and passed in the third run; the cause was not isolated. The kit probe's last edit (the Chromium-only focus assertion) was checked for syntax and lint, and the probe was not run again after it.

## Showcase

`~/Notes/omniview/landing-shots/2026-12-01_LH7_{before-1440x900-the-actions-column-is-cut-off-at-the-edge-with-no-cue, before-1280x800-the-actions-column-is-out-of-sight, after-1440x900-the-actions-column-stays-at-the-end-edge, after-1280x800-the-actions-stay-and-the-columns-pass-under-an-edge-line}-{chromium,webkit}.png` (real host, the scratch five-column page, lane open).

## Not verified, and limits

- **WebKit and a control already inside the region but under the pinned commands:** on a freshly loaded page WebKit moved the focus to a control beyond the region's edge at 1440 wide without scrolling the region (it did at 1280 and 1024); a control that is inside the region but covered is not moved by WebKit's focus scroll even with the scroll padding (measured once at 1280). A `focusin` handler would cover both engines; not built. The probe asserts the focus in Chromium only.
- A column of commands must say `hideHeader` (and be last, fixed, not sortable) to be pinned; the Kubernetes plugin's Actions column does (`ui/src/landing/collection.tsx:50`), so it needs no change.
- The native window, other themes than dark and light, right-to-left, a translucent material, a table with a selection column and an end pin together (planner-tested only), and mutants of the planner rule (none run).
- The scratch page is not committed (it has no assertion): the lead can rebuild it from the numbers above.

## Dev tools

Scratch only, `/tmp/lh7/`: `host.mjs` (the real host with the landing variant, port 39711), `measure.mjs` (region and column geometry with the lane, per engine and width), `focus*.mjs`, `try-css.mjs` (edge styles injected into the running page), `mock-server.cjs` and `mock-measure.mjs` (the mock's inspector and table), `gates.sh`. Committed: the example `DataTable/CommandsInReach` and the probe section `commands`.

## Log

- 2026-12-01: worktree, reproduction on the real host (numbers above), the mock measured; red tests (`c8df5328a5`); planner, table, stylesheet, scroll padding, `hasRoom`; example and probe section; gates; the seam `extensions` WebKit run failed twice and passed on the third.
