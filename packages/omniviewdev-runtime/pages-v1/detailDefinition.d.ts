import type {
  DataTableColumn,
  DonutPart,
  IconName,
  KeyValueRow,
  KindTileTone,
  LineChartHeight,
  LineChartSeries,
  LineChartThreshold,
  ListRow,
  PageHeaderCommands,
  PageHeaderFact,
  PageHeaderState,
  PageOperation,
  StackBarPart,
  StatItem,
  StatusSummaryItem,
  TagItem,
} from '@omniviewdev/kit';
import type { ExtensionRootV1 } from '@omniviewdev/runtime/ui/v2';
import type { ReactNode } from 'react';

// What a detail page is, and what feeds it. Plain data and one function per question, as in `ListPageDefinition`: the page is a pure function of
// `(definition, params, source)`, the source a prop and never a hook the definition calls, so the page reads no data layer and knows no plugin. The design is the mock's page-kit
// detail composition (page header, in-page tabs, an Overview of sections: design 12 PH1 to PH3, FS1, KV1; design 13 OVW1).

/** How a route names an object: which of its parameters are the name, and which tell two objects of one name apart. Every parameter is a string. */
export type DetailIdentity = {
  /** The parameter that holds the object's name: the page's heading, and the first part of the tab's title (`{name} · {Kind}`, design 16 TI1). */
  readonly name: string;
  /** The parameters that qualify the name, most to least preferred (a group, an owner): from them the shell builds the shortest qualifier that tells two tabs of one name apart. A parameter the route lacks is left out. */
  readonly facets?: readonly string[] | undefined;
};

/** One in-page tab. Its label is a noun in the user's words ("Overview"); the first tab of the definition opens first. */
export type DetailTab = {
  readonly id: string;
  readonly label: string;
  readonly icon?: IconName | undefined;
};

export type DetailPageDefinition = {
  /** The kind of object, spelled as the platform spells it ("Item"): the second part of the tab's title and the word of the page's states. */
  readonly kind: string;
  /** The tile of the kind, before the heading: it differs by kind (design 13 GL1). `type` is the key of the type's visual (`typeVisualKey`); the glyph and tone are its fallback. */
  readonly tile: { readonly icon: IconName; readonly tone?: KindTileTone | undefined; readonly type?: string | undefined };
  readonly identity: DetailIdentity;
  /**
   * The list the object is read from: the crumb above it in the back path, and the sidebar entry that stays selected while the object is open. `page` is one of the
   * contribution's pages and `label` the crumb's words ("Items").
   */
  readonly list?: { readonly page: string; readonly label: string } | undefined;
  /** The page's tabs, in order, at least one. The page draws the strip from this before any data is read, so nothing moves when the data arrives. */
  readonly tabs: readonly DetailTab[];
  /**
   * The local IDs of the owner's detail-tab points that the page's view places (`DetailView.tabOutlet`), stated ahead of its data. Present: a row of a list, or a terminal session, is offered an item that opens a tab of this page only for a tab of one of these points. Absent: the points the page places are not known,
   * an item for any tab point of the owner is offered, and a page that does not place it opens with no tab selected (the person is told that the view is not available).
   */
  readonly tabPoints?: readonly string[] | undefined;
};

/**
 * Where the object is, as the page words it.
 *
 * - `loading`: the object is on its way.
 * - `ready`: the view is the object.
 * - `not-found`: the object does not exist (never did, or was deleted). `message` is the plugin's detail, in the person's words. `title` (K2c-2) is the plugin's own title for the state, one line of at most
 *   120 characters, for the plugin that knows more than "not found" ("lathe-4 was deleted" over "It no longer exists in north."); without it the title is the page's, "<name> was not found".
 * - `denied`: the person may not read it.
 * - `failed`: a read failed. `retry` is given only when asking again can help; without it the page draws no Retry (a button that does nothing is a stub).
 *
 * A state other than `ready` replaces the body of the page and leaves the header and the strip where they are. A failure that comes after a view does not replace it.
 *
 * It is ONE state, for the whole page (an overview page's hook answers it too). It says nothing of any one section: a section that is loading, partial, failed or not available says so in the plugin's own words, in the section (`DetailSectionBase`).
 */
export type DetailState =
  | { readonly kind: 'loading' }
  | { readonly kind: 'ready' }
  | { readonly kind: 'not-found'; readonly title?: string | undefined; readonly message?: string | undefined }
  | { readonly kind: 'denied'; readonly message?: string | undefined }
  | { readonly kind: 'failed'; readonly message?: string | undefined; readonly retry?: (() => void) | undefined };

/** Where a section sits: the object's own content in the main column, usage and metadata in the aside (design 13 OVW1). The aside stacks under the main column in a narrow page. */
export type DetailPlacement = 'main' | 'aside';

/**
 * What every section has. A section that has nothing to say is not drawn: never an empty heading, never a placeholder (design 13 OVW1).
 *
 * No fake zeros: a section states loading, partial, failed or not available, in its own words, in its rows and cells, its `count` and its `action` (a Retry on the section); a plugin never draws a zero, a dash or `None` for a read that has not answered or has failed (the kit's `MissingValue` is the dash of a value that does not
 * apply). The page cannot know what a read is, so it cannot enforce this; what it does is contain a section that cannot be drawn: it says `<title> failed to display.` with a Retry in its own card, and the page and the other sections stay (`PlacementBoundary`).
 */
export type DetailSectionBase = {
  /** Names the section in its column and keys it. */
  readonly id: string;
  /** The heading, a noun of at most three words ("Details"). */
  readonly title: string;
  /** A muted count after the heading ("3"). */
  readonly count?: number | undefined;
  /** One command at the end of the heading ("View all"). The plugin's callback hears of it. */
  readonly action?: { readonly label: string; readonly icon?: IconName | undefined; readonly onSelect: () => void } | undefined;
  /** The order in its column, lowest first; sections of one priority keep the order they were given in. Default 50. */
  readonly priority?: number | undefined;
};

/** Name and value pairs (design 12 KV1): the object's identity facts. */
export type DetailKvSection = DetailSectionBase & {
  readonly kind: 'kv';
  readonly placement?: DetailPlacement | undefined;
  readonly rows: readonly KeyValueRow[];
  /** Pairs per row, 1 (default) to 3. */
  readonly columns?: 1 | 2 | 3 | undefined;
  readonly labelWidth?: 96 | 130 | 160 | undefined;
};

/**
 * A small table: a bounded first set of what the object holds (its parts, its conditions), with the kit's columns. It is drawn in the main column only: a table in the narrow
 * aside would scroll sideways, so what is listed there is a `list`.
 */
export type DetailTableSection<TRow> = DetailSectionBase & {
  readonly kind: 'table';
  readonly placement?: 'main' | undefined;
  readonly columns: ReadonlyArray<DataTableColumn<TRow>>;
  readonly rows: readonly TRow[];
  readonly getRowKey: (row: TRow) => string;
  /** Lines in a row: 1 (default), or 2 for an identity over a second line. */
  readonly lines?: 1 | 2 | undefined;
  /** Whether a row is the first of a group of rows that belong together (the mounts of one volume): a rule is drawn above each group but the first. A table with groups is not sortable: a sort scatters them. */
  readonly groupStart?: ((row: TRow) => boolean) | undefined;
};

/** Chips of a key and a value, labels and annotations as one anatomy: open, a bounded first set and "Show all N" for the rest (design 13 OVW1). */
export type DetailTagsSection = DetailSectionBase & {
  readonly kind: 'tags';
  readonly placement?: DetailPlacement | undefined;
  readonly items: readonly TagItem[];
  /** How many show before "Show all N". Default 6. */
  readonly visible?: number | undefined;
};

/** Rows of a title over a muted detail line and a trailing value: what happened lately, what uses the object. */
export type DetailListSection = DetailSectionBase & {
  readonly kind: 'list';
  readonly placement?: DetailPlacement | undefined;
  readonly rows: readonly ListRow[];
};

/**
 * The figures that sum the object up, in a row (design 12 section 14, the mock's `H.kpiStrip`): each a label over a value, with its unit, a note and a trend, drawn with the kit's `StatStrip`, whose `label` is the section's title.
 * A value that has not been read is absent, never a zero: the kit draws the dash of a missing value for it.
 */
export type DetailStatsSection = DetailSectionBase & {
  readonly kind: 'stats';
  readonly placement?: DetailPlacement | undefined;
  readonly items: readonly StatItem[];
  /** The columns, 2 to 6, which step down when the column is narrow. Default: as many as fit at 140 px each. */
  readonly columns?: 2 | 3 | 4 | 5 | 6 | undefined;
};

/**
 * Values over time, with their key (the mock's `H.line`): egress, utilization against an alarm, desired against in service. Drawn with the kit's `LineChart`, an image named by `label` and each series' latest, lowest and highest
 * value, with a tip over each instant. A series' points are the runtime's prepared metric points as they are (a range result's `points`): a `null` is a gap, drawn as one and never as a zero.
 */
export type DetailChartSection = DetailSectionBase & {
  readonly kind: 'chart';
  readonly placement?: DetailPlacement | undefined;
  /** What the chart shows over which span ("Egress, last 24 hours"): the start of its accessible name. Default: the section's title. */
  readonly label?: string | undefined;
  /** The series, each with its id, label, tone and points; `area` for the one the chart is about, `dashed` for a second reading of the same quantity. */
  readonly series: readonly LineChartSeries[];
  /** The span of the time axis in epoch milliseconds: the window the page asked for, so that samples missing at its ends show as missing. Default: the first instant to the last. */
  readonly range?: { readonly startMs: number; readonly endMs: number } | undefined;
  /** A value in words with its unit ("3.4 MB/s"): the ticks, the tips and the name. Default: the number, grouped. */
  readonly format?: ((value: number) => string) | undefined;
  /** The ends of the value axis. Default: from zero to a round number at or above the highest value. */
  readonly min?: number | undefined;
  readonly max?: number | undefined;
  /** Dashed lines across the plot, with their words: an alarm, a budget, an objective. */
  readonly thresholds?: readonly LineChartThreshold[] | undefined;
  /** Of the plot: 120, 160 (the default) or 200 px. */
  readonly height?: LineChartHeight | undefined;
};

/**
 * The parts of a whole in a ring, with a figure in its middle and its key (the mock's `H.donut` and `H.legend`): members by health, access by policy. Drawn with the kit's `Donut`, an image named by `label`, its middle and each part's
 * words, figure and share; the key repeats each part as text, so no part is told by its colour alone.
 */
export type DetailDonutSection = DetailSectionBase & {
  readonly kind: 'donut';
  readonly placement?: DetailPlacement | undefined;
  /** What the ring divides ("Targets by health"): the start of its accessible name. Default: the section's title. */
  readonly label?: string | undefined;
  /** The parts, clockwise from the top. A part of zero has no arc and keeps its item of the key. */
  readonly parts: readonly DonutPart[];
  /** The figure in the middle ("18/22"), and a muted word under it ("healthy"). */
  readonly center?: string | undefined;
  readonly centerNote?: string | undefined;
  /** The key: beside the ring (`column`, the default) or under it (`row`). */
  readonly legend?: 'column' | 'row' | undefined;
};

/**
 * The parts of a whole in one bar, with its key under it (the mock's `H.stackbar` and `H.legend`): placement by zone, capacity by kind. Drawn with the kit's `StackBar`, an image named by `label` and each part's words, figure
 * and share; the key repeats each part as text, so no part is told by its colour alone.
 */
export type DetailBarSection = DetailSectionBase & {
  readonly kind: 'bar';
  readonly placement?: DetailPlacement | undefined;
  /** What the bar divides ("Placement by zone"): the start of its accessible name. Default: the section's title. */
  readonly label?: string | undefined;
  /** The parts, in the order they are drawn. A part of zero has no segment and keeps its item of the key. */
  readonly parts: readonly StackBarPart[];
  /** The value of a full track. Default: the total of the parts, so that the bar is their proportions. */
  readonly max?: number | undefined;
  /** The key: on lines that wrap (`row`, the default) or one part a row with its figure at the end (`column`). */
  readonly legend?: 'row' | 'column' | undefined;
};

/**
 * A section of the Overview. A table's rows are of one type the plugin knows and the page does not, so a section of any row type is held under the one erased type here, as a
 * contribution's pages are (`PageV1`): each section is typed with its rows where the plugin writes it (`satisfies DetailTableSection<Row>`).
 */
export type DetailSection = DetailKvSection | DetailTableSection<any> | DetailTagsSection | DetailListSection | DetailStatsSection | DetailBarSection | DetailChartSection | DetailDonutSection;

/** The pure SDK outlet builders check a point's exact context before erasing its type at this ordinary page boundary. */
export type DetailOutlet = { readonly point: string; readonly context: Readonly<Record<string, unknown>> };

/**
 * What a tab shows. The Overview is typed data the page lays out; any other tab is the plugin's own content, drawn as given. `kind: 'overview'` here is the typed content of a TAB, which any tab of a detail page or of an overview page may hold: it is neither the kind of an overview PAGE (`OverviewPageV1`) nor the id of a tab
 * a plugin happens to call "overview" (`DetailTab.id`).
 */
export type DetailTabContent =
  | {
    readonly kind: 'overview';
    /** The one line that leads the first screen ("Running · 2/2 ready · up to date": design 12 FS1). */
    readonly summary?: readonly StatusSummaryItem[] | undefined;
    readonly sections: readonly DetailSection[];
    /** The host draws admitted sections after this Overview's owner sections, in its main column. */
    readonly outlets?: readonly DetailOutlet[] | undefined;
  }
  | {
    readonly kind: 'custom';
    readonly content: ReactNode;
    /** Fill the remaining page height. The content owns its own scrolling. */
    readonly fill?: boolean | undefined;
  };

/** The object, as the page draws it: the header, the counts of the tabs, and what each tab shows. A function of the object alone. */
export type DetailView = {
  /** The key of the authorized object's own visual (`resourceVisualKey(record.addressKey)`). Absent: the type's visual, else the definition's tile. */
  readonly visual?: string | undefined;
  /** Only on a ready, authorized object: stable across updates, new when a same-named object replaces it. */
  readonly extensionScopeKey?: string | undefined;
  /** Optional native read witness from the same authorized record. Never a view Body prop. */
  readonly extensionRoot?: ExtensionRootV1 | undefined;
  /** One place on this object's detail strip, independent of the selected owner tab. */
  readonly tabOutlet?: DetailOutlet | undefined;
  /** One place in this object's page header: its overflow menu, where the host adds admitted items after the owner's own, behind a separator, and draws the menu for them alone when the owner has no item of its own. */
  readonly headerMenuOutlet?: DetailOutlet | undefined;
  /** The lifecycle state, first in the identity line: the platform's word and its role. */
  readonly state?: PageHeaderState | undefined;
  /** At most four facts after the state (an id, a group, an age). With neither a state nor a fact the kind is the one fact, so the identity line is always there and nothing moves when the object arrives. */
  readonly facts?: readonly PageHeaderFact[] | undefined;
  /** The page's own commands in the one order the design allows (primary, at most two secondary, danger, the overflow menu); the page owns Refresh. A command's `onSelect` is the plugin's callback. A command that acts on one of several targets gives them as its `menu` (the kit Menu's items): its button then opens them, and the `onSelect` of a target is the plugin's callback too; an overflow entry with `items` opens a submenu of its own. */
  readonly commands?: Omit<PageHeaderCommands, 'utility'> | undefined;
  /** The header's operation slot, for an operation of the plugin's own (a restart). Absent: the slot shows the page's own acknowledgements, the Refresh feedback and a failed read. */
  readonly operation?: PageOperation | undefined;
  /** The count after a tab's label, by tab id. */
  readonly counts?: Readonly<Record<string, number>> | undefined;
  /**
   * Tabs this object offers besides the definition's, drawn after them in the order given: for a tab that exists only for some objects, or only where the window has what it shows (a plugin's history tab is offered only in a window that keeps history, and for a kind it records). The page draws them while the object is shown, so the strip of the
   * definition is there from the first frame and nothing of it moves. Each needs its content in `tabs`: one with no content, one whose id is a definition tab's or an earlier extra tab's, and one that has no label, is not drawn. An extra tab is selected, and restored with the tab, as any is; a tab left selected that the object does not offer (yet, or any more)
   * is not selected, and the first tab is. A host that predates the member never reads it and draws the definition's strip, so a plugin that offers a tab here never has it drawn with nothing behind it.
   */
  readonly extraTabs?: readonly DetailTab[] | undefined;
  /** What each tab shows, by tab id. A tab of the definition that is not here shows nothing. */
  readonly tabs: Readonly<Record<string, DetailTabContent>>;
};

/** What the page lists and what it can ask of it. The page reads it and never writes back. */
export type DetailSource = {
  readonly state: DetailState;
  /** The object: present once `state` is `ready`, and kept while a refresh runs and after a failure that follows it. */
  readonly view: DetailView | undefined;
  /** A refresh runs on a view that stays on screen, whoever asked for it. */
  readonly refreshing: boolean;
  /**
   * The user's Refresh. Resolves when the read is over and never rejects: a failure is the source's `state`. The page does not trust it to: a refresh that rejects, throws, or has not answered in `REFRESH_LIMIT_MS` (`useRefreshFeedback.ts`, 30 s) is said in the header's slot, "Refresh did not finish", with a Retry,
   * and Refresh is available again; its error goes to the log. An overview's refresh is the aggregate of the plugin's reads, so one read that hangs is enough.
   */
  readonly refresh: () => Promise<void>;
};
