import type { MouseEvent, ReactNode, Ref } from 'react';
import type { DataAttributes } from '../../shared/dataAttributes';
import type { FacetVisual } from '../FacetLabel';
import type { IconName } from '../Icon';
import type { LinkTarget } from '../Link';
import type { StatusIndicator } from '../Status/roles';
import type { TextRun } from '../TableFit/sample';

export type { TextRun } from '../TableFit/sample';

/**
 * How a column takes width (design 13 T6). `fixed` keeps the width it declares and never moves; `flex` is a text column: it clips down to
 * 72 px of text and shares what is left; `id` is the identity column, the one that names the row: it clips last, down to 160 px of text,
 * and stays in view when the table scrolls sideways.
 */
export type DataTableFit = 'fixed' | 'flex' | 'id';

/** Numbers and other comparable values align to the end (13 A1); text to the start. */
export type DataTableAlign = 'start' | 'end';

/** How a column's sort key compares: text in natural order (`item-2` before `item-10`), or numbers. */
export type DataTableSortKind = 'text' | 'number';

export type DataTableDirection = 'ascending' | 'descending';

/** The column the rows are in the order of, and which way. No sort is the order the rows were given in. */
export type DataTableSort = { readonly column: string; readonly direction: DataTableDirection };

/**
 * What the person chose for a table's columns, kept by whoever owns the table: the kit draws what it says and holds nothing of it. A
 * layout lists the columns the person has *seen*, so that a column that is new to them (a plugin added it) is not mistaken for one they
 * chose to hide or to show: it takes the default its declaration gives, and joins the person's order after the column declared before it.
 */
export type DataTableLayout = {
  /**
   * The ids of the columns the person has seen, in the order they chose. Ids that name no declared column are kept by the owner and
   * ignored here. The identity column stays first and a trailing commands column stays last, whatever this says.
   */
  readonly order?: readonly string[] | undefined;
  /** Among the ids in `order`, the ones the person hid. An id that is not in `order` is a column they have not seen: this does not apply to it. A `required` column and the identity column are never hidden. */
  readonly hidden?: readonly string[] | undefined;
  /**
   * A column's width in px, its padding included (the unit of `DataTableColumn.width`). A column without an entry takes the width the table
   * plans for it. A width is never under what the column needs: 160 px for the identity column, 72 for the others, its header, and for a
   * `fixed` column the width it declares. The handles of the table give a width of 800 px at the most, and the identity column one at which it is still pinned.
   */
  readonly widths?: Readonly<Record<string, number>> | undefined;
  /** The ids of the row buttons the person added, in their order. The table does not read it: the owner of the layout turns it into `rowButtons`. */
  readonly rowButtons?: readonly string[] | undefined;
};

/** One column of a table of `TRow`. A list of columns keeps its identity across renders: build it once, or memoize it. */
export type DataTableColumn<TRow> = {
  /** Names the column in the sort state; unique in the table. */
  readonly id: string;
  /** One noun or short noun phrase (13 H1). It is also the accessible name of the column. */
  readonly header: string;
  /**
   * The header names the column for assistive technology and draws nothing: a column of commands (an inspect button, a row menu's
   * trigger) has no word to show, and a word cut by a narrow column is worse than none. A column that can be sorted always shows its word:
   * its button is the header, so this has no effect there. The last column, when it is `fixed` and has no word, is the row's commands: while the
   * table scrolls sideways it stays at the end edge, so the buttons of a row stay in reach when the page is narrowed (by a quick view beside it).
   */
  readonly hideHeader?: boolean | undefined;
  /**
   * What the header draws in place of its word: a time axis (`AxisHead`). The word stays the column's name, and the column cannot be sorted.
   * A `LaneCell` in such a column takes the column's drawn width. With `fit: 'flex'` and a `width` the column takes that much and its share of the room.
   * Keep the element the same while nothing about it changes, as the list of columns is.
   */
  readonly head?: ReactNode;
  /**
   * Whose the column is, where it is another's than the page's: that owner's mark before the word of the header, in a box of 16 px from the start, so that an image that arrives or fails moves nothing. A `fixed` column with a
   * mark is as wide as the wider of its `width` and its header, which is measured before the table is first painted. Decoration: `note` says the name.
   */
  readonly mark?: Exclude<FacetVisual, StatusIndicator> | undefined;
  /** What the header does not say of the column (whose it is): the tip of the header cell is the word and this, and so is its name for assistive technology ("Pool, from Acme"). */
  readonly note?: string | undefined;
  readonly fit: DataTableFit;
  /** The person cannot hide this column. The identity column (the first with `fit: 'id'`) and the trailing commands column are required without saying so. */
  readonly required?: boolean | undefined;
  /** The column is not drawn until the person shows it. It applies to a column they have not seen yet (see `DataTableLayout.order`): once they have, what they chose holds. */
  readonly defaultHidden?: true | undefined;
  /** `false`: the table takes no width of the person's for this column, whatever the layout holds, and draws no handle on its header. Spare room goes to another column while there is one. */
  readonly resizable?: false | undefined;
  /** The column is not drawn while the table is too narrow for all its columns at their declared and least widths. The person's choice of columns is kept. */
  readonly givesWay?: true | undefined;
  /** The width of a `fixed` column's cell in px, its padding included (a ready count 59, a status 157): what it takes at least. One of words, which stands at the start of its cell and does not sort as a number, takes more while there is room, first for the longest of its `text` (without one, of its `sortKey`). */
  readonly width?: number | undefined;
  readonly align?: DataTableAlign | undefined;
  /** A `flex` or `id` column: what sits before the text beyond the cell inset (a tile and its gap), in px. */
  readonly lead?: number | undefined;
  /** A `flex` or `id` column: what sits after the text beyond the cell inset (a trailing chip), in px. */
  readonly trail?: number | undefined;
  /**
   * A start the column's names share (`omniview-metrics-`): in a cell that draws a name with `MiddleEllipsis`, `ResourceRef` or a part made of
   * them, the stem is quiet and the first to give way, whole, to `…`, for all names of the column together. With `text` that is decided before it is painted by the widest name of all the rows, summed from its characters (in the kit's UI face; elsewhere estimated, so that it may give way a little early), and a scroll changes nothing; a mark beside the name is read from the drawn cells (the widest of them), or said as `lead` or `trail`; where it differs from row to row, `text` gives the name as one run with its row's own as `extra`, which counts beside `lead` and `trail`, so that no name is judged with another row's mark. Without `text`, by the names in view.
   */
  readonly stem?: string | undefined;
  /** What the cell shows for a row. It must be a function of the row alone: a cell renders again only when its row changes. */
  readonly cell: (row: TRow) => ReactNode;
  /**
   * Whether the row's cell in this column is the one shown elsewhere, in a panel beside the table: it has the fill of a selected row and `aria-current`.
   * Nothing else changes: it selects no row, takes no focus and no key, and the controls in the cell stay what they are. Like `cell` it is a function of the row:
   * when what is chosen changes, give the table a new list of columns, and the rows in view render again.
   */
  readonly chosen?: ((row: TRow) => boolean) | undefined;
  /** The value the column sorts by. A column without one cannot be sorted. A missing value (`undefined`) is last in either direction. */
  readonly sortKey?: ((row: TRow) => string | number | undefined) | undefined;
  readonly sortKind?: DataTableSortKind | undefined;
  /** The text the cell shows, for the sampled measurement of the width a column of words needs. Without it that is the text it sorts by, and without either, for a `flex` or `id` column, the words of a cell that is a string or a `CellView`, in a list of up to 1,000 rows without headings. */
  readonly text?: ((row: TRow) => string | readonly TextRun[]) | undefined;
  /** A `flex` or `id` column whose text is cut in the middle: how many trailing characters stay whole (the part that tells siblings apart). */
  readonly keepEnd?: ((row: TRow) => number) | undefined;
};

/** The leading selection column: one checkbox a row, named for its row. The caller owns what is selected. */
export type DataTableSelection<TRow> = {
  /** The keys (`getRowKey`) of the selected rows. */
  readonly selected: ReadonlySet<string>;
  /** A row's checkbox was used. */
  readonly onToggle: (row: TRow) => void;
  /**
   * Shift took a range of the rows as they are shown, or Command the chosen row and the one pressed: all of them are now `selected`, or none. With the pointer it runs from the last box used to the one now used, and takes what that box would
   * take; with the keys (Shift and an arrow) it grows and shrinks from the row where Shift began. Without it, Shift changes nothing.
   * The box of a heading (`DataTableNest.heading`) tells the rows below it here, each once: a heading has no box without it. A heading is never one of the rows.
   */
  readonly onRange?: ((rows: readonly TRow[], selected: boolean) => void) | undefined;
  /**
   * What chooses and groups the rows (a search, a filter, a scope), as one comparable text: another one forgets where a range started, as another sort does. Shift then takes the one row, which
   * becomes the start. So does a start that is no longer checked or is not shown, and a range that would now hold a row that was not between its two ends when the start was taken.
   */
  readonly view?: string | undefined;
  /** Whether a row can be ticked. One that cannot has no box (its place is kept), and Shift, a heading's box and the keys leave it out. Absent: every row can. Keep one function. */
  readonly selectable?: ((row: TRow) => boolean) | undefined;
  /**
   * When a row draws its box. `near` (default): under the pointer, with the focus in its row, and on every row once anything is selected; always on a screen without a pointer. `always`: at rest too. Its place
   * is kept, it is always there for the keyboard and assistive technology, and a press beside it in its cell ticks too. The header's box comes with the first of them.
   */
  readonly boxes?: 'always' | 'near' | undefined;
  /** `space`: Space ticks the focused row (a row of a nested table, or the row of a focused link), and on a heading what is below it. Enter goes on activating. Absent: in a nested table Space does what Enter does. */
  readonly keys?: 'space' | undefined;
  /** `row`: once anything is selected, a press anywhere on a row ticks it, and `onRowActivate` hears Enter only. A control in the row keeps its press, and a heading folds. */
  readonly press?: 'row' | undefined;
  /** The accessible name of a row's checkbox: "Select" and the row's name. A heading's box is named by it too. */
  readonly label: (row: TRow) => string;
  /** The checkbox of the header, when the table has a select-all. Without it the header cell stays empty (no invented select-all). */
  readonly all?:
    | { readonly state: boolean | 'mixed'; readonly label: string; readonly onToggle: () => void }
    | undefined;
  /**
   * Why the checkboxes cannot be used now (the rows may be out of date). The column and every checkbox stay where they are, so that nothing moves when selecting goes and comes back: each is `aria-disabled` and still a Tab stop, with the reason as its description and its tip, and a press
   * or Space changes nothing and does not call `onToggle`. A blank reason is no reason. Print the same reason where the user reads the page (design 14 P2).
   */
  readonly disabledReason?: string | undefined;
};

/** A button every row ends in, beside the menu's. */
export type DataTableRowButton = {
  /** Told back to `onPress`; unique among the table's buttons. */
  readonly id: string;
  /** What it does, in a word or two: its tooltip, and with the row's name its accessible name. */
  readonly label: string;
  /** Absent: a neutral glyph, and the label says which it is. */
  readonly icon?: IconName | undefined;
  /** It cannot be undone: the glyph takes the error colour under the pointer and the focus. */
  readonly destructive?: true | undefined;
  /** Why no row can use it now. It keeps its place, is `aria-disabled` and says this; a press is not told. */
  readonly disabled?: string | undefined;
};

/**
 * The buttons of a table's rows, the same ones in the same places on every row: nothing is asked of a row to draw them, so a row that cannot use one is told when it is pressed, and the owner says why at the button.
 * The object and its parts keep their identity across renders: a new one renders every row in view.
 */
export type DataTableRowButtons<TRow> = {
  readonly items: readonly DataTableRowButton[];
  /** What a row is called: "Logs for web-1". */
  readonly rowName: (row: TRow) => string;
  /** A press of `id` on `row`, with the button, which a menu can open at. */
  readonly onPress: (row: TRow, id: string, button: HTMLElement) => void;
};

/** A name field in the place of a heading's name. The caller owns the text. */
export type DataTableHeadingField = {
  /** What is typed: the accessible name of the field. */
  readonly label: string;
  readonly value: string;
  readonly onChange: (value: string) => void;
  /** Why the name is refused. It stands below the field, over the next row, and is read out. */
  readonly error?: string | undefined;
  /** Enter, Tab, or a press elsewhere, in the table or out of it. The two latter do not ask again for a text that was confirmed. The field stays until the caller takes it away. */
  readonly onConfirm: () => void;
  /** Escape. */
  readonly onCancel: () => void;
};

/** What a heading draws, in this order: its box, the chevron, the picture, the name, the number, the text, and at the end the commands and the row's menu. */
export type DataTableHeading = {
  readonly name: string;
  /** A glyph or a tile of 20 px at most. */
  readonly picture?: ReactNode;
  /** The name is a link there. A press on the rest of the heading folds it. */
  readonly to?: LinkTarget | undefined;
  /** The name is a button that does this. Ignored with `to`. With neither the name is text, and folds the heading as the rest of it does. */
  readonly onOpen?: ((event: MouseEvent<HTMLButtonElement>) => void) | undefined;
  readonly count?: number | undefined;
  /** The number with what it counts ("3 connections"): said by assistive technology in place of the bare number. */
  readonly countLabel?: string | undefined;
  /** What stands after the number: words, or small parts of one line. It gives way first, cut with an ellipsis. */
  readonly text?: ReactNode;
  /** Buttons of the row's height at the end, before the menu's (`rowMenuLabel`), which every heading draws. */
  readonly commands?: ReactNode;
  /**
   * A field in the place of the name. It takes the focus when it comes, with its text selected, and gives it to the heading when it goes. While it is there its row stays mounted wherever the table is scrolled, and a press
   * elsewhere in the table confirms and does nothing else. A heading that is not in the window draws no field: bring it into view first (`DataTableHandle.reveal`).
   */
  readonly field?: DataTableHeadingField | undefined;
};

/**
 * A table whose rows have rows under them: an outline of levels, one column set. The identity column (the first with `fit: 'id'`, else the
 * first) draws the chevron, the indent and the guides; a cell still gets its row alone, and a column with nothing to say for a level
 * draws nothing. The table is a `treegrid`: rows take the focus, Up and Down move between them, Right opens a row and then goes to its
 * first child, Left closes it and then goes to its parent, Enter does what a click does (on a table with no `onRowActivate`, it opens).
 * Home and End go to the first and last row. Tab goes from a row through its own controls and then leaves the table; Left on a control
 * returns to the row. While the focused row is scrolled or sorted out of sight the region holds the focus, and the arrows go on from the row.
 *
 * - `getRowKey` is unique in the whole tree. Two rows that share a key under different parents are both drawn, but they open, close and
 *   are selected together. A row whose key is that of a row above it (data that holds itself) does not open.
 * - `open` may hold keys no row has: they are ignored and kept. A row that turns into a leaf draws as one, and opens again if it gets children.
 * - Selecting a row selects that row alone, never the rows under it.
 * - A sort orders each set of siblings on its own, with the same key; a level whose rows have no value keeps the order it was given.
 * - The indent stops growing at the ninth level; `aria-level` stays true.
 *
 * Cost: a change of `rows` or `open` walks the rows that are shown once. A sort key is read for the rows of a group only when the group is
 * opened or its array of children is a new one, so keep an unchanged array (with `rowsAreImmutable`; without it, every new `rows` sorts
 * every open group again). Keep `children` one function: a new one walks the shown rows again.
 */
export type DataTableNest<TRow> = {
  /** The rows under a row: `'loading'` while they are on their way, `undefined` (or none) for a leaf. */
  readonly children: (row: TRow) => readonly TRow[] | 'loading' | undefined;
  /** The keys of the open rows. */
  readonly open: ReadonlySet<string>;
  readonly onOpenChange: (open: ReadonlySet<string>) => void;
  /**
   * Which rows are headings, and what each draws: one cell over all columns in place of a cell for each. `undefined` for any other row. A press on a heading, and Enter, open or close it; it is never activated or selected.
   * With a selection that has `onRange` it has a box for all the rows below it, shown or not: ticked, not ticked or mixed, and mixed goes to all.
   * No column's `cell` is asked for a heading, but `text` and `sortKey` are, as for every row: answer no text and `undefined`, and headings keep the order they are given in. `rowButtons` are not drawn on one.
   * Keep one function while nothing it says changes: a new one draws the headings in view again.
   */
  readonly heading?: ((row: TRow) => DataTableHeading | undefined) | undefined;
};

/** Moves the table from outside. */
export type DataTableHandle = {
  /**
   * Scrolls the row with this key into view, the table and what it stands in, no further than it must; with `focus` the row takes the focus (in a flat table its first control). Answers whether the row is in view.
   * False for a row that is not shown (it is in a closed row, or not there: open what holds it, and ask again once that is drawn) and for one that no scroll brings in view (the table is hidden); it then takes no focus.
   * Of a row that stands in two places the first is meant. What a page lays over the region that scrolls it (a sticky header) is not known here: give that region a `scroll-padding`, or the row may stop under it.
   */
  readonly reveal: (id: string, options?: { readonly focus?: boolean | undefined }) => boolean;
};

export type DataTableProps<TRow> = {
  /** Names the scroll region: the table's own name ("Items"). */
  readonly label: string;
  /** The previous content's measured slot and UI font (CSS pixels). A first-render hint only; the table checks its own box and font before paint. */
  readonly initialFit?:
    | { readonly width: number; readonly fontFamily: string; readonly fontSize: number }
    | undefined;
  readonly rows: readonly TRow[];
  /** Rows with rows under them: `rows` are then the roots. Without it the table is flat. */
  readonly nest?: DataTableNest<TRow> | undefined;
  /** The identity of a row: stable across updates, never a field a person edits. */
  readonly getRowKey: (row: TRow) => string;
  /** The columns the table declares, those the person hid included: `layout` chooses which are drawn, so showing or hiding one does not change this list, and a hidden column still sorts when `sort` names it. */
  readonly columns: ReadonlyArray<DataTableColumn<TRow>>;
  /**
   * The person's choice of columns: which are shown, in what order and how wide. A change of what is shown renders each row in view once; a change of widths alone, or a new object that makes
   * the same choice, renders none. Without it the table draws every column that is not `defaultHidden`, in the order declared, at the widths it plans.
   */
  readonly layout?: DataTableLayout | undefined;
  /**
   * Called with the whole next layout when the person changes it through a control of the table: the width of a column, by dragging the end edge of its header or with the keys of the
   * handle that stands there (Left and Right, Shift for more; Enter, Home or a double click fit the column to its content and drop the width), and the place of a column, by dragging its header
   * to another place between the identity column and the trailing commands (a header has no key to move it, the chooser is the keyboard's way). Either way the layout told holds the whole `order` and `hidden` as the column
   * chooser writes them: a width is never a place, and one told with no order would make its column the first the person has seen. A drag tells the owner once, when the pointer is let go, and Escape ends it
   * with nothing told. The owner applies the layout it is told in the same event, to the `layout` it
   * gives back (state, or a store that notifies at once): the table draws the dragged width until the commit that follows and then draws the layout, so a layout that is kept for later or
   * refused shows the table as it was. A table without it draws no such control, and `layout` is only read.
   */
  readonly onLayoutChange?: ((next: DataTableLayout) => void) | undefined;
  /** Two-line rows (an identity with a line under it) are 40 px; one-line rows 24 px. Compact density takes 2 px off each. */
  readonly lines?: 1 | 2 | undefined;
  /**
   * The size in px of the tile that leads the identity cell, when it is taller than a row's text: rows are then as tall as the tile and the cell padding (28 px for the mock's 20 px tile at the default density), and the table's probe, its placeholders and its windowed rows all read that one height. Absent: rows are the density's own height (24 px), whatever a column's `lead` is.
   */
  readonly rowGlyph?: 20 | undefined;
  /** The sort in force. Sortable columns show a button in their header when `onSortChange` is given. */
  readonly sort?: DataTableSort | undefined;
  readonly onSortChange?: ((sort: DataTableSort) => void) | undefined;
  readonly selection?: DataTableSelection<TRow> | undefined;
  /**
   * Opens a row: Enter on it, or a double click. A press alone chooses the row and opens nothing: the table does that itself, and the arrows move the choice. Controls inside the row keep their own clicks.
   * Without it a row opens as its name does (the first link or button of the identity cell). To show something beside the table for the chosen row, use `onRowFocus`.
   */
  readonly onRowActivate?: ((row: TRow, event: MouseEvent<HTMLElement>) => void) | undefined;
  /**
   * Reports the row and its existing key when a control takes focus or a mouse press lands in the row.
   * A focus or press elsewhere in the table reports `undefined` for both, except when a dialog restores focus to the region
   * that held a pressed row which is still mounted and unchanged. Leaving the table does not report.
   * The row is then the chosen one. This does not open or tick it and adds no Tab stops. In a nested table `parent` is the row that holds it there, which tells the two places of a row under two headings apart.
   */
  readonly onRowFocus?:
    | ((row: TRow | undefined, key: string | undefined, parent?: TRow) => void)
    | undefined;
  /**
   * The caller never changes a row object after giving it: a changed row is a new object and an unchanged row keeps its identity, and sort
   * keys are pure. Then a sparse update costs near-linear sorting work instead of a full sort (about 10 times fewer comparisons).
   */
  readonly rowsAreImmutable?: boolean | undefined;
  /** The height at which the region starts to scroll, in px. Without it the region fills what its parent gives it (a data view's body). */
  readonly maxHeight?: number | undefined;
  /**
   * The id `useMenu` returned for the owning view. Each row becomes a context trigger (secondary click, Shift+F10, the Menu key) keyed by
   * `getRowKey(row)`: the table marks rows and registers nothing, so the view's one resolver builds the items when a menu opens and returns
   * none for a key that no longer names a row.
   */
  readonly rowMenu?: string | undefined;
  /**
   * With `rowMenu`: what the resolver is given for a row, in place of its `getRowKey`. In a nested table `parent` is the row that holds it there: a row under two headings then says which of the two its menu was opened in.
   */
  readonly rowMenuKey?: ((row: TRow, parent: TRow | undefined) => string) | undefined;
  /**
   * With `rowMenu`: each row ends in a button that opens the row's menu, named by what this says of the row ("Actions for web-1"). It is a Tab stop of every row, and its column
   * stays at the end edge while the table scrolls sideways. `parent` is that of `rowMenuKey`.
   */
  readonly rowMenuLabel?: ((row: TRow, parent: TRow | undefined) => string) | undefined;
  /**
   * With `rowMenuLabel`: when a row draws its button and its `rowButtons`. `near` (default): under the pointer, with the focus in its row, while the row is chosen and while its menu is open; always on a heading
   * and on a screen without a pointer. The place is kept, and the buttons are always there for the keyboard and assistive technology. `always`: in every row.
   */
  readonly rowMenuShown?: 'always' | 'near' | undefined;
  /** With `rowMenuLabel`: buttons before the menu's, in the same column, which takes its width from how many there are and never from a row. */
  readonly rowButtons?: DataTableRowButtons<TRow> | undefined;
  /**
   * The rows are on their way and there are none to show yet: the header stays as it will be (the columns, the sort, the selection column), and the body draws static placeholder rows as tall as real rows, so nothing around the table moves when the rows arrive.
   * The placeholders appear 250 ms after they mount (at once under reduced motion), so a fast read never flashes them. Ignored while `rows` holds rows: a refresh keeps the rows it has. A `DataView` sets it while its state is `loading`.
   */
  readonly pending?: boolean | undefined;
  /** How many placeholder rows a pending table draws, so that it is as high as the table that replaces it. Default 8. */
  readonly pendingRows?: number | undefined;
  /**
   * The key (`getRowKey`) of the row that is shown elsewhere, in a panel beside the table: the whole row has the quiet fill of a selected row, `aria-current` and `aria-selected`. It needs no selection column and checks nothing; in a table that has one, a bar at the row's start tells
   * it from a checked row. A new one is also the chosen row. Tab enters the table at that row while it is mounted, and naming a row scrolls nothing. For one cell of a row use `DataTableColumn.chosen`.
   */
  readonly current?: string | undefined;
  /**
   * Whether a row is the first of a group of rows that belong together (the mounts of one volume): each group after the first draws a rule above its first row, inside the row's own height, so the rows stay one
   * line. Groups are read in the order the rows are given: a table that is sorted has none, and the rule is not drawn.
   */
  readonly groupStart?: ((row: TRow) => boolean) | undefined;
  /**
   * In a flat table: whether a row only names the ones below it. It is not chosen or opened, and Tab and the arrows go over it. What it says is what its cells draw. A nested table has headings of its own (`DataTableNest.heading`).
   * Keep one function.
   */
  readonly isSection?: ((row: TRow) => boolean) | undefined;
  /**
   * Told the keys (`getRowKey`) of the rows that are mounted, in the order they are drawn: after the first commit that draws rows, and after each commit that draws other rows or the same ones in another order. A commit that leaves
   * them as they are (a patch of a row, a selection, a width, a scroll inside the window already mounted) says nothing. The rows mounted are those in view and a few on each side. What reads a value for the rows on screen asks by these.
   * A table that goes says an empty list.
   * Keep one function: it is told of changes, not of itself.
   */
  readonly onDrawnRows?: ((keys: readonly string[]) => void) | undefined;
  /**
   * Of a flat table: another value than in the commit before says that many rows came in at once among those that are drawn. The row at the top of the region then stays where it is, and the others make room above it. At the very start of the table nothing is held: the first rows are what a person sees there.
   */
  readonly keepTop?: number | undefined;
  /** Receives the handle that moves the table from outside. */
  readonly handle?: Ref<DataTableHandle> | undefined;
} & DataAttributes;
