# `PagedPicker`

A button that opens a dialog to choose some of the rows of a catalog that is too big to hold: the picker asks the catalog for a page at a time, with a text, filters and states, and what it reports is a value that stays small, not a list of every id (LOGS-MS 3.3 and 4.4, owner decisions D3 to D5). It has no word of what the rows are: the consumer says them (`label`, `dimensions`, `states`, the text of the button).

The part owns its button (like `ValuePicker`) and mounts the dialog only while it is open. The dialog is in the top layer (the Popover API; an engine without it draws a fixed box), is placed against the button with the menus' placement and holds to the room the button leaves (the list is what shrinks). Its draft starts from `selection` at each opening; nothing is reported until the dialog closes.

## The calls

- **`loadPage(request, signal)`** is asked for `{ text, where, states, cursor }` and answers `{ rows, next, total?, matching?, facets? }`. The first page (no `cursor`) is the one that carries the counts: `total` (the whole catalog), `matching` (what the query matches) and, for each dimension, its first values with their counts (`facets`, `more: true` when it has more values than listed). `next` is the cursor of the following page, undefined at the end. A request is aborted when a newer one replaces it and when the dialog closes: the catalog must stop work on the signal, and an answer for an aborted request is never read.
- **`loadFacetValues({ key, text, cursor }, signal)`** pages the values of one dimension when its first values are not all of them ("More values"), with a text to narrow them.
- **`revision`** is a number the consumer raises when the catalog changed under an open dialog. The reader asks again from the page that holds the row at the top of the list and keeps the rows it has before it; the pointer over the list defers it until it leaves, and the first visible row stays where it was.

## What the list holds

- **Rows are windowed**: every row is one height (24 px, or 40 px when the picker has `dimensions` to say under each label), so the window is arithmetic and no row is measured. The list mounts the rows in view and a few more, whatever the catalog holds.
- **It holds at most 2,000 rows** and says so in a row after them ("Showing 2,000 of 5,000, refine the search"). Rows are deduplicated by id across pages.
- **A failure** is said in words in the list with a Try again; a catalog with no match says "No matches". The first page's wait says "Loading…" in a row that is not an option. Neither is lost by a later query: the last facet counts stay while the next ones load.
- **Typing asks 150 ms after the last key.** The search field's count lane is a polite live region and says "N match", "N+ match" or "No match" once for each settled query, nothing while it loads.

## The selection

`PagedPickerSelection` is `{ rules, include, exclude }`, small however many rows it chooses (LOGS-MS 3.5): a row is chosen when it is not in `exclude` and is named in `include` or covered by a rule. A rule is a text and filters (`where`: a dimension key and the values it takes, `not` to leave them out; OR inside a filter, AND across them) and `defaultsOnly` for the rows the catalog marks as its defaults. The text matches a case-insensitive substring of the label, the id and the values.

- **The picker evaluates rules on the rows it has**, with that matcher, so a row says its `values` (by dimension key) and its `default`. The catalog evaluates them by its own with the same words when it resolves the selection.
- **Ticking a row** that a rule covers leaves it out (`exclude`) and ticking it again takes it back out of `exclude`; a row no rule covers is added to `include`. Pins (`include`) that a rule now covers are kept.
- **Select all N matching** adds the query (the trimmed text and the filters) as one rule, once (the same rule in another order is the same rule), and keeps `include` and `exclude`, which win. It says why it cannot while a state filter is set: a rule cannot match by state. **Select the N shown** names the rows of a state-filtered query (up to 1,000, and says why above that). **Clear** empties the selection.
- `PagedPickerResult` is `{ selection, limit? }`.

## The limit

A choice that is held to a number gives `limit` (`{ label, value, min, max }`): a number field that takes what was typed on Enter or when it is left, and puts the old value back when it is not a whole number in the bounds. `raiseLimit` (`{ label, value }`) is an action that fills the field with that value. Apply reports the number with the selection. `footer` is the consumer's own line of what the draft would do; `onDraftChange` tells the consumer the draft as it changes so that the line can be computed.

## Closing

Apply reports and closes; Cancel and Escape close without reporting (Escape in the search field clears its text first). A press outside the dialog, the focus leaving it, a press on the button, a scroll that moves the button or a resize close it **and apply, when the draft is not what it started as**: an unchanged draft is never reported. The focus returns to the button after Apply, Cancel and Escape, and stays where the reader put it after the others. `onOpenChange` tells the consumer the dialog opened or closed.

## The keyboard

The tab order is the search field, a button for each dimension, the state filter, the list, Select all, Select the N shown, Clear, the limit field, the raise action, Cancel, Apply. In the list one row is active (`aria-activedescendant`): Arrow keys, Home, End, Page Up and Page Down move it; Space and Enter tick it. ArrowDown in the search field goes to the list. A dimension's button opens its own popup (not a menu: it pages, searches and does not close on each pick): ticks, "Clear <dimension>" and, when the dimension has more values than it listed, a search field and a "More values" row.

## Examples

`PagedPicker.examples.tsx` has an example for each state: `Facets` (340 rows, a dimension with sixty values), `Loading`, `Capped` (5,000 rows), `Failed`, `Empty`, `LimitField` and `States`. `exampleCatalog.ts` is the in-memory catalog they ask: it is not part of the kit's surface.
