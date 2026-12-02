# `PagedPicker`

A button that opens a dialog to choose some of the rows of a catalog that is too big to hold: the picker asks the catalog for a page at a time, with a text, filters and states, and what it reports is a value that stays small, not a list of every id (LOGS-MS 3.3 and 4.4; owner decisions D3 (the limit, 20 streams by default and up to 100), D5 and D5a (a selection is rules plus pins, and what the rules match beyond the limit waits), D7 (a picker for what does not fit the chips) and D7a (changes apply on Apply or on close)). It has no word of what the rows are: the consumer says them (`label`, `dimensions`, `states`, the text of the button).

The part owns its button (like `ValuePicker`) and mounts the dialog only while it is open. The dialog is in the top layer (the Popover API; an engine without it draws a fixed box), is placed against the button with the menus' placement and holds to the room the button leaves (the list is what shrinks). It is placed again when the window changes size and when a scroll moves the button; it stays open and its draft is kept. Its draft starts from `selection` at each opening; nothing is reported until the dialog closes.

## The calls

- **`loadPage(request, signal)`** is asked for `{ text, where, states, cursor }` and answers `{ rows, next, total?, matching?, facets? }`. The first page (no `cursor`) is the one that carries the counts: `total` (the whole catalog: the picker keeps it with the other counts and shows no number of it, since the consumer's trigger and footer say "N of M" from the summary it has), `matching` (what the query matches: the size of the set for the rows, "Select all N matching" and the sentence a screen reader is told) and, for each dimension, its first values with their counts (`facets`, `more: true` when it has more values than listed). `next` is the cursor of the following page, undefined at the end. A request is aborted when a newer one replaces it and when the dialog closes (the reader's dispose): the catalog must stop work on the signal, and an answer for an aborted request is never read.
- **`loadFacetValues({ key, text, cursor }, signal)`** pages the values of one dimension when its first values are not all of them ("More values"), with a text to narrow them.
- **`revision`** is a number the consumer raises when the catalog changed under an open dialog. The reader asks again for every page that the rows in view are in, from the page that holds the first visible row to the page that holds the last (a view that spans two pages reads both, one after the other, and shows the answer whole), keeps the rows it has before them and drops the pages after them, which it asks for again when the list scrolls on. The rows stay while the answer is on its way. A page that was on its way when the catalog changed is asked for again when the answer lands, and a change that comes while the first page is on its way is read again after it. The pointer over the list defers the read until it leaves, and the first visible row stays where it was.

## What the list holds

- **Rows are windowed**: every row is one height (24 px, or 40 px when the picker has `dimensions` to say under each label), so the window is arithmetic and no row is measured. The list mounts the rows in view and a few more, whatever the catalog holds.
- **It holds at most 2,000 rows** and says so in the status line after them ("Showing 2,000 of 5,000, refine the search"). The list of the values of a dimension holds at most 1,000 and says the same. Rows are deduplicated by id across pages.
- **The status line is outside the listbox**, which holds options and nothing else (axe's `aria-required-children`): a failure says why, in words, with a Try again; a catalog with no match says "No matches"; the wait says "Loading…"; the cap says what it is. While rows are on their way the listbox says it is busy (`aria-busy`). The last facet counts stay while the next ones load. The button of Try again goes with the failure, so the focus goes to the list first, and Escape still closes the dialog.
- **Typing asks 150 ms after the last key.** The search field's count lane is a polite live region and says "N match", "N+ match" or "No match" once for each settled query, nothing while it loads.

## The selection

`PagedPickerSelection` is `{ rules, include, exclude }`, small however many rows it chooses (LOGS-MS 3.5): a row is chosen when it is not in `exclude` and is named in `include` or covered by a rule. A rule is a text and filters (`where`: a dimension key and the values it takes, `not` to leave them out; OR inside a filter, AND across them) and `defaultsOnly` for the rows the catalog marks as its defaults. The text matches a case-insensitive substring of the label, the id and the values.

- **The picker evaluates rules on the rows it has**, with that matcher, so a row says its `values` (by dimension key) and its `default`. The catalog evaluates them by its own with the same words when it resolves the selection. The matcher is exported as `selectionMatchesRow(selection, row)`: it answers for the rows a caller holds, and for no row it is not given. It can differ from a server's for a rule the picker did not write: it trims the text of a rule, it folds case with the language's mapping of whole texts (a server may lower one character at a time, which differs for a few letters such as the dotted capital I), and it joins the label, the id and the values with a newline (a server may use another separator; typed text has no newline). Rules the picker writes are the same for both. It cannot say what a selection chooses among rows that are not loaded: for a big catalog only the catalog can count them.
- **Ticking a row** that a rule covers leaves it out (`exclude`) and ticking it again takes it back out of `exclude`; a row no rule covers is added to `include` (a pin: it means more than a rule for which sources start first, D5). A row that is named and also covered keeps its pin when it is left, with the exclusion beside it (the exclusion wins while it stands), and ticking it again finds the pin where it was; a draft that is put back as it was reports nothing.
- **A selection names at most 5,000 rows**, `include` and `exclude` together (LOGS-MS 3.4.11). A tick, or Select the N shown, that would name more than that is refused: nothing changes, and the footer says why ("Not changed: a selection names at most 5,000 rows…", a `status`). A change that names no more is always allowed. A rule names no row, so Select all matching works at the bound.
- **Select all N matching** adds the query (the trimmed text and the filters) as one rule, once (the same rule in another order is the same rule), and keeps `include` and `exclude`, which win. It says why it cannot while a state filter is set: a rule cannot match by state. **Select the N shown** names the rows of a state-filtered query (up to 1,000, and says why above that). **Clear** empties the selection.
- `PagedPickerResult` is `{ selection, limit? }`.

## The limit

A choice that is held to a number gives `limit` (`{ label, value, min, max }`): a number field that takes what was typed on Enter or when it is left, and puts the old value back when it is not a whole number in the bounds. `raiseLimit` (`{ label, value }`) is an action that fills the field with that value. Apply reports the number with the selection. `footer` is the consumer's own line of what the draft would do; `onDraftChange` tells the consumer the draft as it changes so that the line can be computed.

## The menu of a row

`rowActions(row)` gives the entries of a row's menu (the kit's `MenuItem`s: retry the source, open what it is of); a row it gives none for has no menu, and the picker with no `rowActions` has no menu at all. A right press on a row opens the menu for that row, and Shift+F10 or the menu key on the list opens it for the active row. The caller mounts a `MenuHost`, as for any menu of the kit, and it is the menu host that opens it: the rows and the list carry the host's trigger attributes (`data-ov-menu`, `data-ov-menu-key` the row's id, in the context mode), and the menu is mounted inside the dialog, so that using it is not "something else was used" to the dialog. Nothing a menu does touches the draft: a right press ticks nothing, the dialog stays open when an entry is chosen, and Escape closes the menu and not the dialog.

## Closing

D7a: changes apply on Apply or on close.

- **Apply, a press outside the dialog, the focus leaving it and a press on the button apply the draft**, when it is not what it started as; an unchanged draft is never reported. A number typed in the limit field and not yet committed is part of the draft when it is a whole number from the minimum to the maximum (a press outside closes the dialog before the field is left, so the field's own commit never comes).
- **Escape and Cancel discard the draft** and report nothing (Escape in the search field clears its text first).
- **A resize of the window and a scroll that moves the button place the dialog again.** They neither close it nor apply the draft.
- The focus returns to the button after Apply, Cancel and Escape, and stays where the reader put it after the others. The requests that are on their way are aborted whichever way it closes. `onOpenChange` tells the consumer the dialog opened or closed; a picker that is taken away while it is open says that it closed.

## The keyboard

The tab order is the search field, a button for each dimension, the state filter, the list, Select all, Select the N shown, Clear, the limit field, the raise action, Cancel, Apply. In the list one row is active (`aria-activedescendant`): Arrow keys, Home, End, Page Up and Page Down move it; Space and Enter tick it. ArrowDown in the search field goes to the list. A dimension's button opens its own popup (not a menu: it pages, searches and does not close on each pick): ticks, "Clear <dimension>" and, when the dimension has more values than it listed, a search field and a "More values" row.

## Examples

`PagedPicker.examples.tsx` has an example for each state: `Facets` (340 rows, a dimension with sixty values), `Loading`, `Capped` (5,000 rows), `Failed`, `Empty`, `LimitField` and `States`. `exampleCatalog.ts` is the in-memory catalog they ask: it is not part of the kit's surface.
