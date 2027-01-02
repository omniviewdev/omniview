import type { ComponentType } from 'react';
import type {
  ChipTone,
  DataTableColumn,
  DataTableSort,
  FacetVisual,
  IconName,
  KindTileTone,
  LinkTarget,
  MenuItem,
  PageHeaderCommands,
} from '@omniviewdev/kit';

// What a list page is, and what feeds it. Plain data and one function per question, so a plugin states its page as a value and the host draws
// it (slice 1a plan 2.4: the shape of the mock's definition record). The page is a pure function of `(definition, source)`: the source is a
// prop, never a hook the definition calls, so the page reads no data layer and knows no plugin.

/** Display label shared by a filter field and its fixed choices. */
export type ListFilterLabel = {
  readonly label: string;
  readonly visual?: FacetVisual | undefined;
  /** Additional plain text, separate from the label. */
  readonly description?: string | undefined;
};

/** An owner-declared filter. Scalar readers return undefined for unreported values and null for unknown coverage. */
export type ListFilterField<TRow> = ListFilterLabel & {
  readonly id: string;
  /** Alternate names for finding this field in the picker. */
  readonly aliases?: readonly string[];
} & (
    | {
        readonly kind: 'choice';
        readonly options: ReadonlyArray<ListFilterLabel & { readonly value: string }>;
        readonly read: (row: TRow) => string | undefined | null;
      }
    | {
        readonly kind: 'string';
        readonly suggest: 'observed';
        readonly read: (row: TRow) => string | undefined | null;
      }
    | {
        readonly kind: 'keyed';
        /** Lazily enumerate known opaque keys. Use `complete: false` for a partial set and null for unknown coverage. The host may close the iterator early. */
        readonly keys: (
          row: TRow,
        ) => { readonly names: Iterable<string>; readonly complete: boolean } | null;
        /** Undefined means absent, null means unknown, and true means present without a value. */
        readonly read: (row: TRow, key: string) => string | true | undefined | null;
        /** Static owner policy: hide this key, allow presence checks, or allow presence and value checks. */
        readonly keyMode: (key: string) => 'hidden' | 'presence' | 'values';
      }
  );

/** Owner-declared fields in display order and recommended pins. */
export type ListFilterCatalog<TRow> = {
  readonly fields: ReadonlyArray<ListFilterField<TRow>>;
  readonly primary?: string;
  readonly pinned?: readonly string[];
};

/** One menu point an owner gives contributors, and the facts it gives for it: the point's local ID and its declared fields (strings, numbers and lists of strings). The SDK's `menuOutlet(point, facts)` builds it and checks the point's exact fields before its type is erased here. */
export type MenuOutlet = {
  readonly point: string;
  readonly context: Readonly<Record<string, unknown>>;
};

/** The group a row is listed under (`ListPageDefinition.groups`). Rows with the same `id` share a heading, which says the `label` and `detail` of the first of them. */
export type ListRowGroupV1 = {
  readonly id: string;
  readonly label: string;
  readonly detail?: string | undefined;
  /** Makes the heading's name a link. */
  readonly to?: LinkTarget | undefined;
};

/** What the page's card is given (`ListPageDefinition.cards.Card`). */
export type ListCardPropsV1<TRow> = {
  readonly row: TRow;
  /** Hand it to `ResourceCard.menu`, so that the row's menu opens on the card. Absent: the rows have no menu. */
  readonly menu?: { readonly id: string; readonly key: string } | undefined;
};

/**
 * Where the page of a row's object is, in the words of a link to it (`Link`'s `to`: `page` and `params`, which a link may leave out), so that a list builds the link of a row and `rowDetail` with ONE function and the two cannot disagree. `params` name the object as the detail page's `identity` does (its name and
 * the facets it lists) and nothing else: the page opens in the connection the list is read in, so a parameter that names a connection, and one the page does not address an object by, would be overridden or dropped, and a row whose `rowDetail` names one has no tab item (the console says which parameter).
 * `key` is the key the detail page gives its object (its view's `extensionScopeKey`), which is not a list's row key where the page names its objects by an identity of its own (a uid); absent, it is `getRowKey(row)`.
 */
export type RowDetail = {
  readonly page: string;
  readonly params?: Readonly<Record<string, string>> | undefined;
  readonly key?: string | undefined;
};

export type ListPageDefinition<TRow> = {
  /** The plural name of what the page lists ("Items"): the page's one heading, the name of its table, and the word of its states and of its Refresh command. */
  readonly title: string;
  /** The footer's count: "1 Item", "89 Items". */
  readonly nouns: { readonly one: string; readonly other: string };
  /** A kind tile before the heading. Absent: the header draws the glyph and visual of the page's tab. `type` is the key of the type's visual (`typeVisualKey`); the glyph and tone are its fallback. */
  readonly tile?:
    | {
        readonly icon: IconName;
        readonly tone?: KindTileTone | undefined;
        readonly type?: string | undefined;
      }
    | undefined;
  /** The page's own commands. The Refresh command is the page's, not the definition's: it is not here. A command that acts on one of several targets gives them as its `menu` (the kit Menu's items) and its button then opens them; an overflow entry with `items` opens a submenu of its own. The `onSelect` of a target is the plugin's callback, like a command's. */
  readonly commands?: Omit<PageHeaderCommands, 'utility'> | undefined;
  readonly columns: ReadonlyArray<DataTableColumn<TRow>>;
  /**
   * The order the page opens in: a column of `columns` and a direction. A column sorts only where it declares a `sortKey` (and a `sortKind` where its keys are numbers): its header is then a button that says
   * its state in `aria-sort`, a press sorts the rows by it, ascending first, and the next press on it turns it round and back (the mock's rule: there is no third state). The header of the column named here
   * says so, and a press on it turns it round. A tie keeps the order the source gave its rows in, in either direction, and a row whose key is `undefined` is last in either. Absent, or naming a column that does
   * not sort: the rows are in the source's order, as they were before this member, and no header says it is the one in force. A plugin written before it is drawn that way, and a host that predates it
   * never reads it, which draws a list unsorted.
   */
  readonly defaultSort?: DataTableSort | undefined;
  /** Lines in a row: 1, or 2 for an identity over a second line. */
  readonly lines: 1 | 2;
  /** The tile that leads the identity cell, when it is taller than a row's text (20 px): rows are then as tall as the tile, in the placeholders and in the rows alike. Absent: the density's own row. */
  readonly rowGlyph?: 20 | undefined;
  /**
   * The rows gathered under headings, and the toolbar's switch between the two ("Flat | By cluster"). `label` names the switch, `flat` and `grouped` are its words. `by` says the group of a row from what the row holds; a row with none stands after
   * the groups. A sort orders the rows within each group and the groups by their first row. A heading is never selected or opened as a row is; its `to` makes its name a link. What the person chose is kept with the page's view. An older host ignores this member and lists the rows flat.
   */
  readonly groups?:
    | {
        readonly label: string;
        readonly flat: string;
        readonly grouped: string;
        readonly by: (row: TRow) => ListRowGroupV1 | undefined;
      }
    | undefined;
  /**
   * The rows as cards of the page's own, in a grid in place of the table, from the same filtered and sorted rows: search, filters, footer, states and row menus stay. `label` is the switch's word for the cards and `table` for the table (with `groups`
   * the table's choices are `groups.flat` and `groups.grouped`, and `table` is not said); with `first` the cards are shown until the person chooses. A card is mounted only while it is near what is seen, so a hook in it says which rows are on screen.
   * Each card is in an error boundary of its own. Rows are selected, opened by a press (`ListPageViewV1.onOpenRow`) and marked current in the table only: a card links to what it opens. An older host ignores this member and draws the table.
   */
  readonly cards?:
    | {
        readonly label: string;
        readonly table: string;
        readonly first?: true | undefined;
        /** Columns of 360 px at the least, in place of 280 px: for a card with content of its own beside its facts. */
        readonly wide?: true | undefined;
        readonly Card: ComponentType<ListCardPropsV1<TRow>>;
      }
    | undefined;
  /** The identity of a row: the source's own key, never a field a person can edit. */
  readonly getRowKey: (row: TRow) => string;
  /** Everything a person can read in the row, in lower case. The search is a substring match on it, as the design's search is. */
  readonly searchText: (row: TRow) => string;
  /**
   * The page's own items for a row's context menu (secondary click, Shift+F10 or the Menu key on a focused control of the row). The page registers ONE menu for the table and calls this when a row's menu opens, with the row's current object: nothing is made for a row before that, and
   * nothing is kept for one after it. Absent, and with no `rowOutlet`: the rows are no menu trigger and the table is drawn as it was.
   */
  readonly rowMenu?: ((row: TRow) => readonly MenuItem[]) | undefined;
  /**
   * The items of `rowMenu` that a person can add to the rows as buttons: each `id` is the id of an item `rowMenu` gives. The page says them here, without a row, so that the same buttons stand on every row; a press on a row whose menu has
   * no such item says so. An `icon` the host does not have is drawn as a neutral glyph, with the label as its tip. `destructive` draws the button as the menu draws its item. At most 32.
   */
  readonly rowActions?:
    | ReadonlyArray<{
        readonly id: string;
        readonly label: string;
        readonly icon?: string | undefined;
        readonly destructive?: boolean | undefined;
      }>
    | undefined;
  /**
   * The extension point a row's menu has, and the facts of the row for it: the point's local ID and the declared fields as strings, numbers and lists of strings. The host calls it when a row's menu opens, with the row that is already in memory (nothing is read for it), and
   * adds what contributors offer for the point after the page's own items, behind a separator. While the menu is open it is called again when the rows change, so that facts that changed under it are placed again; `undefined`: this row's menu has no point. The scope key of the
   * placement is `getRowKey(row)`. It is called of one row, too, when a person opens the list's Columns command: the point it names says which of other plugins' items can be added to the rows as buttons.
   */
  readonly rowOutlet?: ((row: TRow) => MenuOutlet | undefined) | undefined;
  /**
   * The detail page of a row's object (`RowDetail`), which is the value the row's own link to that page is given. The host calls it when a row's menu opens, for a row that has a point (`rowOutlet`), and then offers, besides the items that open a sidebar view, those that open a TAB of that page: the choice opens
   * the page in the tab the menu was opened in, in the connection the list is read in (a push, so Back returns to the list, even where another tab already shows that page), and selects the contributed tab once the page is ready and settled. The tab is selected only on a page whose view names the key `RowDetail.key`
   * (else `getRowKey(row)`) as its `extensionScopeKey`, and a page that does not place that tab for the object is not offered it when it states its tab points (`DetailPageDefinition.tabPoints`); where it opens with no tab selected, the person is told that the view is not available, and the console, once for the
   * page, names both keys when they differ. It answers the same for as long as the row has its key. Absent, `undefined` for a row: that row has no tab item, as before this member existed. A throw, a page that is not a detail page of this plugin, a parameter the page would drop or override, and a key that is not
   * text of 1 to 256 characters are the plugin's errors: the row has no tab item and the console says why, once for the definition.
   */
  readonly rowDetail?: ((row: TRow) => RowDetail | undefined) | undefined;
  /**
   * What the header's slot says when a refresh the user asked for ended well: `updated` (the default, and what every list says) draws "Updated" for a moment; `none` draws nothing, for a page whose own state is its acknowledgement. "Refreshing…" while the read runs,
   * a refresh that did not finish (with its Retry) and the polite announcement of both ends are said all the same.
   */
  readonly refreshNotice?: 'updated' | 'none' | undefined;
  /**
   * What a person calls a row, in the words the host says which row a contributed command was chosen for: the question it asks first ("From <plugin> · <label>") and the notice that tells what came of it ("<item> · <label>"). The host calls it when a row's menu opens, with the row that is already in memory, for a row
   * that has a point (`rowOutlet`), and keeps what it answers for as long as that menu lives. Text of at most 256 characters, which the host says through its own text gate (one line, no escapes, at most 80 characters, then an ellipsis). `undefined`, a throw, an answer that is not text or is longer than that, and words that
   * are nothing once cleaned are no name: the question and the notice then say no row, and never the row's key, which is an identity and not a name (a uid, the hash of a read). A throw and an answer that is not text or too long are the plugin's errors, said once in the console for the definition. Absent: no row is named, as before this member existed.
   */
  readonly rowLabel?: ((row: TRow) => string | undefined) | undefined;
};

/** A list with structured local filters. */
// `Omit` of nothing computes the members, so the contract index lists those of the definition under this name too.
export type ListFilterDefinition<TRow> = Omit<ListPageDefinition<TRow>, never> & {
  readonly filters: ListFilterCatalog<TRow>;
};

/** Where the source is, as the page words it. */
export type ListSourceState =
  /** The connection or the first rows are on their way. */
  | { readonly kind: 'loading' }
  /** Nothing is wrong: the rows are what there is, and `complete` says whether it is all of it. */
  | { readonly kind: 'ready' }
  /**
   * A read failed. With no rows the failure is the page's body; beside rows they stay and the page keeps listing them. `retry` is
   * given only when asking again can help; without it the page draws no Retry (a button that does nothing is a stub). It is a
   * person's press. `reread` is what the host calls by itself, once the login is done and the connection is up: it reads, and never starts a
   * connection. Absent: `retry`, else the source's `refresh`. A source whose `retry` may start the connection gives it. An older host ignores it.
   */
  | {
      readonly kind: 'failed';
      readonly traceId?: string;
      readonly message?: string | undefined;
      readonly retry?: (() => void) | undefined;
      readonly reread?: (() => void) | undefined;
    };

/** What the page lists, and what it can ask of it. The page reads it and never writes back. */
export type ListSource<TRow> = {
  readonly state: ListSourceState;
  /**
   * The rows to list, in the source's own order: the order a list with no sort in force is drawn in, and the order a tie keeps when the person sorts a column (the page does not sort: the kit's table does, by the
   * keys the columns declare). A source that has a natural order of its own puts the rows in it, and says it in the definition's `defaultSort` too, so that the header of that column says so.
   * A row is never changed in place: a changed row is a new object and an unchanged one keeps its identity (the table does a sparse update in near-linear work on that promise).
   */
  readonly rows: readonly TRow[];
  /** The whole set is here. Until it is, the count says how many are loaded and not how many there are (decision A10). */
  readonly complete: boolean;
  /** A refresh runs on rows that stay on screen, whoever asked for it. */
  readonly refreshing: boolean;
  /**
   * The user's Refresh. Resolves when the read is over and never rejects: a failure is the source's `state`. The page does not trust it to: a refresh that rejects, throws, or has not answered in `REFRESH_LIMIT_MS` (`useRefreshFeedback.ts`, 30 s) is said in the header's slot, "Refresh did not finish", with a Retry,
   * and Refresh is available again; its error goes to the log.
   */
  readonly refresh: () => Promise<void>;
};

/** A structured list's scoped rows and the evidence for reading and counting them. */
export type ListFilterSource<TRow> = ListSource<TRow> & {
  readonly filtering: {
    /** Opaque identity of the authorized target and catalog, stable through page-to-snapshot handoff. */
    readonly contextKey: string;
    /** What the rows are of: no reply yet, the first rows of a snapshot that is still read, or the snapshot. The rows of a `page` are listed and filtered, and none can be selected until the snapshot replaces them. */
    readonly received: 'none' | 'page' | 'snapshot';
    readonly enumeration: 'unknown' | 'partial' | 'exhausted';
    /**
     * What the rows may be used for.
     * - `readable`: the rows are the current, authorized reply. The page lists them, filters them, counts them and acts on them.
     * - `stale`: the rows are the last ones received and nothing vouches for them now (the live feed is opening again, a read failed after them). While `received` is not `none` the page keeps them on screen with the saved filters applied, and draws no counts or suggestions
     *   from them; an empty reply is kept as the empty state. Nothing may be done to them: the selection column, the header's commands and the page's own row menu stay where they are, unavailable, and any selection is cleared. Refresh is the person's to use
     *   whatever the page draws (rows, an empty state, a skeleton or a failure) and whatever `refreshing` says (a source gives `refreshing` for a readable list: a reply that is stale is not one being refreshed); only their own refresh under way holds it. The page never replaces
     *   rows with a failure: it says so with an indicator in its header once they have stayed stale for a grace (`STALE_GRACE_MS`, so that a change of page or a Refresh does not flash it), and `Load failed` in its footer when a read failed. A source that holds rows it cannot
     *   place in the context it names (they were received under another scope or authority) says `received: 'none'` and gives none. With nothing received, a failure is the page's body and anything else is loading, with no indicator, and Refresh still asks again.
     * - `denied`, `unavailable`: the rows are withheld and never read; the page shows the refusal.
     */
    readonly access: 'readable' | 'stale' | 'denied' | 'unavailable';
  };
};
