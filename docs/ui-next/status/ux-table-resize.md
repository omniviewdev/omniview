# ux-table-resize (UX findings 2026-12): columns fill the table after a resize; double click fits the column to its content

Worktree: `/Users/joshuapare/Repos/omniviewdev/workspaces/<workspace>/omniview` (branch from origin/main). Edit only. The agent ran no build, test, type check or lint.

## Goal

1. After any resize, a table that does not scroll keeps its columns at the full width of the container. Before this change, the first drag of the Name column left an empty area at the end.
2. A double click on a separator fits the column that ends at the separator to its content. Enter and Home on the handle do the same. Before this change, it did nothing for a column that had never been dragged.
3. The handle's hit area and the separator line are in one place, so it is clear which column a separator acts on.

## Research: how desktop-class tables resize

| Table | (a) A column dragged narrower than the fill | (b) Which column takes the slack | (c) Double click on a separator |
|---|---|---|---|
| AG Grid | Resizing a flex column removes its flex and gives it a fixed width ([column sizing](https://www.ag-grid.com/javascript-data-grid/column-sizing/); behavioural test "manually resizing a flex col disables its flex", `testing/behavioural/src/columns/column-flex.test.ts`). | The remaining flex columns share the space in proportion to `flex`. If none remain, the grid leaves the gap. `sizeColumnsToFit` is a separate API call. | Auto-sizes the column at whose edge the pointer is (`suppressAutoSize` turns it off). Only rendered cells are measured. It is idempotent. |
| TanStack Table | `columnResizeMode` is `onChange` (live) or `onEnd` ([guide](https://tanstack.com/table/latest/docs/framework/react/guide/column-resizing)). | No fill policy: `getTotalSize()` is the sum of the columns, and the app decides how to use it. | No built-in behavior. The examples bind `resetSize()` to a double click, which returns to the default size, not to the content size. |
| Finder / AppKit `NSTableView` | The column takes the width given. | `columnAutoresizingStyle`: the default last-column style gives slack to the last column ([Apple](https://developer.apple.com/documentation/appkit/nstableview/columnautoresizingstyle-swift.enum)). Finder's list view fills the window. | `sizeToFitWidthOfColumn` fits the column whose divider was double-clicked to its widest content ([Apple](https://developer.apple.com/documentation/appkit/nstableviewdelegate/tableview(_:sizetofitwidthofcolumn:))). Control-click gives "Right Size This Column" ([TidBITS](https://tidbits.com/2026/01/29/make-finder-window-columns-resize-to-fit-filenames)). It is idempotent. |
| Excel | The column takes the width given. | None: the sheet does not end. | A double click on the boundary at the right of a column header runs AutoFit for that column. It is idempotent. |
| VS Code tables (keybindings, `Table` widget on `SplitView`) | A sash moves the edge between two columns: the column to its right gives or takes the width. | The neighbour, so the sum is constant. | No content fit. |
| Linear / Notion | Linear uses fixed columns and a flexible title. Notion uses fixed widths. | Linear: the title. Notion: none; the empty space stays at the end. | No content fit. |

Conventions adopted:

- (b): the flexible columns take the slack first. If none is left, the last column takes it, as in Finder.
- (c): fit to content, without a toggle. No researched table toggles back to the default on a second double click.

## Root cause

### 1. Slack after the first drag

- `packages/kit/src/components/TableFit/planFit.ts:615-620` (before this change) counts a column with `user: true` with the fixed columns, so it is not in `flex`.
- During a drag, `resize.ts:50-52` (`planWith`) gives the dragged column `user: true`. After the commit, `fitColumns.ts:63-66` does the same for the stored width.
- In the reported list pages, Name is the only flexible column. All other columns are `fit: 'fixed'`, for example Namespace in `kubernetes/ui/src/kinds/list.tsx:65` and `discovered/page.tsx:91-96`. After Name gets `user: true`, `flex` is empty.
- `planFit.ts:639-645` (before this change) gives the extra width only when `stretch && flexNatural > 0`. With `flexNatural === 0`, nothing takes it. The rounding at `:662` adds the remaining pixels only to `flex`, so `total` is the sum of the naturals, which is less than `available`.
- The drag paints that plan, and the commit draws it again. The table ends short of the container on the first frame of the drag and stays that way after the release.

### 2. A double click did nothing

- `resize.ts:436-441` (before this change): `fit()` only dropped a stored width, and only when `Object.hasOwn(layout.widths, id)`.
- A column that was never dragged has no stored width, so `fit()` did nothing.
- `DataTable.resize.test.tsx:1075` pinned this no-op.
- Even when it ran, it did not size to content. It handed the column back to the planner, which gives a fixed column its declared width.
- Handle ownership was already correct: a handle sizes the column whose end edge it is at. The user saw nothing happen because of the no-op, not because the wrong column was chosen.

## Design

### Fill (`planFit.ts`)

- When the table fits, `stretch` is on, and no flexible column is left, `absorber()` picks one column to take `available - naturalTotal`:
  - first choice: the last column that the person did not size and that is neither `trailing` (the row's commands) nor `utility` (selection);
  - if the person sized every such column: the last of the sized ones.
- Rounding gives the spare pixels to the columns that took the room (`sharing`), so the total is always the rounded available width.
- Stored widths do not change, because the layout is not touched.
- The pin set does not change. The leading pins are summed over columns before the identity, and the absorber is after it in practice. `widthLimits` runs the same planner, so the pin hold (G-C10) is computed over the filled plan.
- The drag and the commit both run `planFit`, so the same plan is drawn and nothing jumps at the release.
- Per-frame cost is unchanged: one plan and the `<col>` writes. `table.style.width` is not written while the table fits, because the total does not change.

### Fit to content (`resize.ts`)

- Trigger: a double click, Enter or Home on a handle (one `fit` path).
- `contentWidth()` measures the mounted cells of the column:
  - It walks the `tr[data-ov-index]` rows.
  - For each cell, it measures the text nodes with one `Range`, plus `svg`, `img`, `input`, `canvas` and `span:empty` boxes.
  - The cell needs the distance from its start edge to the end of the content, plus the end inset (`CELL_INSET`, or `EDGE_INSET` for the last column). For a cell with `data-ov-align="end"`, the distance is measured from the end edge to the start of the content, plus the start inset.
  - All reads happen in one pass with no write between them, once per gesture.
- The result is held to `widthLimits` (the floor, which already holds the header width, `MAX_WIDTH` and the pin hold) and committed once as the person's width.
- If the stored width already equals the result, nothing is committed, so the fit is idempotent.
- Live region: `<Header> column fitted to its content, <N> pixels`.
- `RESIZE_HINT` / `aria-description`: `Left and Right adjust width by 8 pixels. Shift changes by 32 pixels. Enter, Home or a double click fits the column to its content.`
- `widthsWith` no longer accepts `undefined`, because no caller drops a width now.

### Hit geometry (no CSS change)

- `DataTable.module.css` `.resize`: the handle is 6 px wide, from 7 px to 1 px inside the end edge of the column it sizes, at full header height.
- The visible line (`::after`, inset 2 px) is 2 px wide, 5 to 3 px inside the edge.
- The hit area is centred on the line (both centres are 4 px inside the edge), and both are inside the owning column. A separator therefore always acts on the column on its left (inline start).

## Alternatives rejected

- **Stretch the user-sized columns as flexible.** Dragging the only text column narrower would then do nothing visible.
- **A trailing filler column.** It needs a new `<col>` and a cell in every row: more DOM and more row renders. That works against G-C3 and G-C7.
- **Give the slack to the commands column.** That widens a button column whose content is aligned to the end.
- **Fit from the planner's `natural` only.** Fixed columns (Namespace) have no `text` and no sample. A column that already has a user width is not sampled either.
- **Measure the cells with `scrollWidth`.** It is never smaller than the current width, so a fit could not make a column narrower.
- **Centre the hit area on the cell boundary.** Half of it would lie under the next sticky header, which paints later at the same z-index, so the pointer would hit the next header there.
- **Toggle back to the default on a second double click.** None of the researched tables does it.

## Files changed

- `packages/kit/src/components/TableFit/planFit.ts`: `absorber`, the fill branch, `wholePixels(sharing)`, and the header comment.
- `packages/kit/src/components/DataTable/resize.ts`:
  - added `contentWidth` and `LEAF`;
  - `fit` now fits to content and is idempotent;
  - new `RESIZE_HINT` and live-region text;
  - `widthsWith` and `change` take a number only.
- `packages/kit/src/components/DataTable/DataTable.resize.test.tsx`: tests listed below.
- `packages/kit/src/components/DataTable/DataTable.layout.test.tsx`: one expectation that pinned the old gap, "are never under the floor…". The last sized column (Note) now takes the rest.
- `packages/kit/src/components/TableFit/planFit.test.ts`: three tests added.
- `docs/ui-next/baseline/columns/COLUMNS-CAMPAIGN.md`: a design note.
- `TableHeader.tsx` and `useResize.ts` are unchanged. The handle reads `RESIZE_HINT`.

## Tests

### `planFit.test.ts` (added)

- The one flexible column, once sized: the last column the person did not size takes the rest. The commands keep their width, the pins stay the same, and the total equals the available width.
- Every column sized: the last sized column takes the rest, in whole pixels (container width 1000.4 gives a total of 1000).
- With `stretch: false`, the gap stays. A sized width that is too wide still scrolls.

### `DataTable.resize.test.tsx`

Added:

- "a table whose identity is its only text column":
  - First drag narrower: during the drag and after the commit, the sum of the widths is 1117 (the container), the Note column takes 300, no width stays written by hand, and the pins do not change.
  - Drag wider than 900: the table scrolls, `table.style.width` equals the sum, `data-ov-drag-overflow` is set, there is one change, and the first pin is kept.
- A fit on a column that was never resized (double click): one change to `LONG_FIT` (213 px), one commit, no row rendered, pins unchanged. A second double click and Enter change nothing.
- A fit stops at the floor that holds the header (Owner: 139).

Changed:

- The Enter/Home/double-click test now expects the content width instead of the dropped width.
- The "keys and a fit" test: `count` becomes 72 instead of being dropped.
- Hint text and live-region text updated.

Removed: the test that pinned the no-op ("have nothing to fit…").

New test setup: a file-wide stub of `Range.prototype.getBoundingClientRect` (7 px a character, restored after each test), because jsdom does not lay out.

## Orchestrator must verify

- `pnpm --filter @omniviewdev/kit run verify`. This runs tests, tsc, lint, the API report and the vocabulary guard.
- Run `pnpm --filter @omniviewdev/kit run api:update` if the report changes. `RESIZE_HINT` is not exported from `src/index.ts` as far as the agent saw, so no change is expected.
- No `generate` is needed (no token changes).
- Root `pnpm test ui-next`: `ListPage.columns` and the `PluginHost` custom-column tests use `DataTable`. An expectation that pinned a gap after a sized column would now fail.
- Run the kit probe and the table probe with `FONT_DELAY_MS=40`. A table probe that drags the identity column of the Pods list should now show the table filling the region. Any reference number for the total width after a drag changes.
- Visual checks in both engines, 1440x900:
  1. Pods list, drag Name narrower: no empty area at the end; Age (the last non-commands column) widens.
  2. Double click on the separator right of Namespace: Namespace fits its longest visible namespace (never under 124).
  3. Double click on Name: Name fits its longest visible name.
  4. Hover a separator: the line and the col-resize cursor are 4 px inside the edge.
- Performance: one `contentWidth` pass per fit gesture. Check a trace of a double click on a 28-row window: one layout, no forced layout per row.

## Backend catalog

None.

## Open questions for the owner

1. Slack owner when no flexible column is left. This change uses Finder's rule: the last column the person did not size, which in Pods is Age (fixed). The alternative is a trailing filler column (empty space drawn as table background), which costs DOM per row.
2. Fit scope. Only the rendered rows are measured (AG Grid and Excel-on-screen behaviour). Rows outside the window are not measured. In a long list, a fit can therefore be narrower than the longest name in the list.
3. The edge case where every column is sized and the dragged column is the last one: it takes the slack back, so dragging it narrower does not show.

## Independent review fixes (2026-12-21)

The sections above describe the first version; where they differ, this one holds.

- Fit measure (`contentWidth`, `extent` in `resize.ts`): walks each mounted cell. Containers count as wide as their content; what a clipped text or a scrolling empty box hides is added to what follows it; 1 px boxes are skipped; `[data-ov-part="meter"]` counts its track's `min-width` plus its value; an end-aligned cell needs content width plus both insets. The planner's `natural` sample is not used: it is absent for a sized column and does not know trailing parts.
- A fit with nothing measured changes nothing.
- Delete or Backspace on a handle drops that column's width. The column chooser has "Reset column widths" (new `ChooserPanel` prop `widthReset`).
- `resizable: false` sets `FitInput.locked`; the absorber takes a locked column only when every candidate is locked (the last).
- A key, fit or drag that would leave the filling column drawn as it is stores nothing; keys and fit say "fills the table at N pixels". This answers open question 3.

Checks run: kit vitest files `DataTable.resize`, `DataTable.layout`, `resize`, `planFit`, `ColumnChooser`; kit `lint:css`; eslint on the changed files.
Not run: `api:update`, full kit `verify`, probes, a real engine. So the fit measure is verified only against stubbed rects.

Limits: padding of a chip that stands inside a cell is not counted (as before). Fluid content other than `Meter` (a chart at 100 %) is measured at its current width.

