import type {
  BarChartSeries,
  Cell,
  DataTableAlign,
  FindingCell,
  DonutPart,
  IconName,
  KindTileTone,
  LineChartHeight,
  LineChartSeries,
  LineChartThreshold,
  LinkTarget,
  PageHeaderCommands,
  PageHeaderFact,
  PageHeaderState,
  PageOperation,
  StackBarPart,
  StatusCell,
  MeterStripItem,
  StatItem,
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
  readonly tile: {
    readonly icon: IconName;
    readonly tone?: KindTileTone | undefined;
    readonly type?: string | undefined;
  };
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
  | {
      readonly kind: 'not-found';
      readonly title?: string | undefined;
      readonly message?: string | undefined;
    }
  | { readonly kind: 'denied'; readonly traceId?: string; readonly message?: string | undefined }
  /** `retry` and `reread` are as those of a list (`ListSourceState`). */
  | {
      readonly kind: 'failed';
      readonly traceId?: string;
      readonly message?: string | undefined;
      readonly retry?: (() => void) | undefined;
      readonly reread?: (() => void) | undefined;
    };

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
  readonly action?:
    | {
        readonly label: string;
        readonly icon?: IconName | undefined;
        readonly onSelect: () => void;
      }
    | undefined;
  /** The order in its column, lowest first; sections of one priority keep the order they were given in. Default 50. */
  readonly priority?: number | undefined;
  /** Ids of the checks whose findings of this object the section already says ("acme/widget.stopped"): the page's Findings section leaves them out while this section is on screen. Only checks of the page's own plugin count. */
  readonly covers?: readonly string[] | undefined;
};

/**
 * What the host draws of the sections that hold cells (`kv`, `list`, `table`), and what it does with the rest. Every member of a row, a column and a cell is read as DATA, from the object's own enumerable properties: a getter is never run, a member that
 * is not enumerable is not there, and a cell is read once, when the host first meets the object (a cell that is changed afterwards is not drawn again; give another object). A text is plain, and a LENGTH is never a reason to refuse it: the host clips
 * a text over the limit of its member to the limit, ending it with the mark `…` in its last place (and a `keepEnd` column keeps the tail behind the mark), so an author does not truncate. The limits are 512 units for the `text` of a `text` or `ref` cell, for a
 * `tip` and for a list row's `detail`, and 128 for a `label`, a status or finding word, a tag's `text` and `value`, a `reason` and a bar's part label; a cell with more than 64 tags is drawn with its first 63 and a tag that says `N more`. An empty optional text
 * is left out (an empty tag `value` is no value). What is refused, with its code in the log and nothing else, is a wrong shape (a node or a number where a text is, a member a kind does not have, a kind that is not the vocabulary's, a unit or a role
 * that is not one) and a cell that costs more than the host's copy allows (8,192 values). A view is drawn to limits, and a section over them shows its first rows and a fixed "N more not shown" line: at most 64 sections in a view, 128 pairs in a
 * `kv` section, 200 rows in a `list`, 500 rows and 24 columns in a `table`, and 10,000 cells in all.
 */
export type DetailKvRow = {
  /** Names the row among the others, stably. Default: the label. */
  readonly id?: string | undefined;
  /** At most 128 units of plain text. */
  readonly label: string;
  readonly cell: Cell;
  /** Spans every column of a many-column section. */
  readonly wide?: boolean | undefined;
};

/** Name and value pairs (design 12 KV1): the object's identity facts. */
export type DetailKvSection = DetailSectionBase & {
  readonly kind: 'kv';
  readonly placement?: DetailPlacement | undefined;
  readonly rows: readonly DetailKvRow[];
  /** Pairs per row, 1 (default) to 3. */
  readonly columns?: 1 | 2 | 3 | undefined;
  readonly labelWidth?: 96 | 130 | 160 | undefined;
};

/**
 * One column of a small table: what it is called and a cell for each row. The host builds the kit's column: the first column names the row and keeps its words whole, a column with a `width` is fixed at it (in px), and
 * the others share what is left (the `width` of the first column, or of a column that shares what is left, is not read). `align` is the cells' alignment in any column. `cell` must be a function of the row alone, as a data column's is, and is
 * called once for each row (and `keepEnd` once for each row whose cell is a `text` cell the host admitted); the cell it returns is checked by the host before it is drawn, and a refused one is the dash. A function that throws is that cell's dash
 * and never the section's. The host cannot interrupt a function that is slow: `cell` and `keepEnd` must be cheap and pure, a function of the row alone. The columns of a section keep their identity while they are the same columns (build them
 * once, not in the render): the host builds the kit's columns from them, and a new array is a new table.
 */
export type DetailTableColumn<TRow> = {
  readonly id: string;
  /** One noun or short noun phrase: also the column's accessible name. */
  readonly header: string;
  readonly width?: number | undefined;
  readonly align?: DataTableAlign | undefined;
  /**
   * How many trailing characters of a long `text` cell stay whole when it is cut in the middle: the part that tells siblings apart (an image's tag, the end of a path). Without it the end of the text gives way. A `text` cell of a
   * column that says it is drawn in the column's own way, not as `CellView`'s one clipped line; its tip and its code face are the cell's.
   */
  readonly keepEnd?: ((row: TRow) => number) | undefined;
  readonly cell: (row: TRow) => Cell;
};

/**
 * A small table: a bounded first set of what the object holds (its parts, its conditions), with cell columns. It is drawn in the main column only: a table in the narrow
 * aside would scroll sideways, so what is listed there is a `list`.
 */
export type DetailTableSection<TRow> = DetailSectionBase & {
  readonly kind: 'table';
  readonly placement?: 'main' | undefined;
  readonly columns: ReadonlyArray<DetailTableColumn<TRow>>;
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

/**
 * One row of a list section: a title over a muted detail line and a trailing value. The title and the trailing value are cells; a title that names another thing is a `ref` cell. With `to` the whole row is one link, and its
 * title then has no link of its own. A row that is a button is the plugin's own code and is not a row of this section.
 */
export type DetailListRow = {
  readonly id: string;
  /** The tile of what the row is (a kind of thing), before the title of a row that has no `lead`. A host that does not know the member draws the row without it. */
  readonly tile?: Pick<DetailPageDefinition['tile'], 'icon' | 'tone'> | undefined;
  /** A state before the title: the glyph and word of a `status`, or of a `finding`. A cell of another kind is refused. */
  readonly lead?: StatusCell | FindingCell | undefined;
  readonly title: Cell;
  /** A second, muted line, at most 512 units of plain text. */
  readonly detail?: string | undefined;
  /** The trailing muted value (an age, a count). */
  readonly meta?: Cell | undefined;
  /** The destination of the whole row, resolved by the plugin and checked as a cell's `to` is. A row with a destination is one link: the title and the trailing value are drawn without a link of their own. */
  readonly to?: LinkTarget | undefined;
  /** The plain-text tooltip of the whole row. */
  readonly tip?: string | undefined;
  /**
   * The long words behind the row (a condition's message, what a failure said), at most 32768 units of plain text, their line breaks kept. The row stays its lines: choosing it opens a card beside it with the row's state, title and time and these words
   * whole, to select or to copy. A row with a destination (`to`) goes there and has no card. A host that does not know the member draws the row without it.
   */
  readonly note?: string | undefined;
  /** The thing the row names is gone: its title is struck and dimmed. */
  readonly removed?: boolean | undefined;
};

/** Rows of a title over a muted detail line and a trailing value: what happened lately, what uses the object. */
export type DetailListSection = DetailSectionBase & {
  readonly kind: 'list';
  /** A short muted fragment after the heading's count ("2 not OK"): what a person must not miss among many rows. At most 128 units. */
  readonly meta?: string | undefined;
  readonly placement?: DetailPlacement | undefined;
  readonly rows: readonly DetailListRow[];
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
 * How much of what is bounded is in use, for the object (CPU against its limit, a quota against what is left), drawn with the kit's `MeterStrip`, whose `label` is the section's title. A value that has not been read is absent, never a zero,
 * and the item keeps its shape while it is read, when there is none and when it is old, so nothing under it moves.
 */
export type DetailMetersSection = DetailSectionBase & {
  readonly kind: 'meters';
  readonly placement?: DetailPlacement | undefined;
  readonly items: readonly MeterStripItem[];
};

/**
 * Values over time, with their key (the mock's `H.line`): egress, utilization against an alarm, desired against in service. Drawn with the kit's `LineChart`, an image named by `label` and each series' latest, lowest and highest
 * value. The page adds the switch to the same readings as a table, and one inspected time that every chart of the Overview shares. A series' points are the runtime's prepared metric points as they are (a range result's `points`): a `null` is a gap, drawn as one and never as a zero.
 * The page draws the first 24 series and the latest 10,000 points of each, and says what it left out; the charts of one view share 250,000 points, and one with none left says that it is not drawn.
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
  /**
   * The chart has nothing to draw because of a source of this kind: the connection has none to read its history from, or the one it has refused or did not answer. Say it only once the answer is in: not while reading, and not of a failure
   * that is not the source's. Give the chart with the series, the thresholds and the height it has when drawn, with no points. While it has no reading the host draws over it, at its height, the way to add a source, or the state of the source that fails; where no installed plugin can fill it, or a
   * source reads well, the chart is as given. A host that does not know the member draws the chart as given.
   */
  readonly needsSource?: 'metrics' | undefined;
  /**
   * The chart's readings are on their way. Give it with the series, the thresholds and the height it has when drawn, with no points: the host shows its loading placeholder in the plot's place, at that height. A host that does not know the
   * member draws the chart as given.
   */
  readonly loading?: boolean | undefined;
};

/**
 * Amounts per bucket of time, with their key: restarts each 15 minutes, failed requests by class, deployments each day. Drawn with the kit's `BarChart`, as a `chart` section is with its `LineChart`: the same switch to a table, and the same
 * inspected time, at which it shows the bucket that holds the moment. The buckets come made: the page adds nothing up over time. Use `chart` for a level or a rate that is sampled.
 */
export type DetailBucketsSection = DetailSectionBase & {
  readonly kind: 'buckets';
  readonly placement?: DetailPlacement | undefined;
  /** What the chart counts over which span ("Restarts, last 3 hours"): the start of its accessible name. Default: the section's title. */
  readonly label?: string | undefined;
  /** How long a bucket is, in milliseconds: more than zero, and the same for all of them. */
  readonly bucketMs: number;
  /**
   * One series, or the parts of one amount, stacked in this order from the bottom. A point's `timeMs` is the start of its bucket and its `value` the amount, zero or more; `null` is a bucket that was not recorded, drawn as such and never as a zero.
   * At most 24: a stack without some of its parts would say less than the amount, so one with more is not drawn and its card says why. The points are bounded as those of a `chart` section, and every part is cut at the same time.
   */
  readonly series: readonly BarChartSeries[];
  /** The span of the time axis in epoch milliseconds: the window the page asked for, so that buckets missing at its ends show as missing. Default: the first bucket to the end of the last. */
  readonly range?: { readonly startMs: number; readonly endMs: number } | undefined;
  /** An amount in words with its unit ("3 restarts"). Default: the number, grouped. */
  readonly format?: ((value: number) => string) | undefined;
  /** The top of the value axis, which starts at zero. Default: a round number at or above the tallest stack. */
  readonly max?: number | undefined;
  /** Dashed lines across the plot, with their words: a budget, a target. */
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
export type DetailSection =
  | DetailKvSection
  | DetailTableSection<any>
  | DetailTagsSection
  | DetailListSection
  | DetailStatsSection
  | DetailMetersSection
  | DetailBarSection
  | DetailChartSection
  | DetailBucketsSection
  | DetailDonutSection;

/**
 * Something that happened to the object, at a moment or over a span: a release, a container that ended, a maintenance window. Each chart of the Overview draws the ones in its time, as a dashed line or a band with its words under the plot, so a
 * reading can be seen beside what came before it. It says when, and never why.
 */
export type DetailEvent = {
  /** Tells it apart, and keeps it chosen through a refresh: unique among the events of the Overview. */
  readonly id: string;
  /** What happened, short and without its time, which the chart puts first ("Release orders:42"). At most 128 characters are shown. */
  readonly label: string;
  /** When it happened, or began, in epoch milliseconds. */
  readonly startMs: number;
  /** When a span ended, at or after its start. Left out, not `null`: a moment. */
  readonly endMs?: number | undefined;
  /** Default: `info`. */
  readonly tone?: 'info' | 'warning' | 'error' | undefined;
};

/** The pure SDK outlet builders check a point's exact context before erasing its type at this ordinary page boundary. */
export type DetailOutlet = {
  readonly point: string;
  readonly context: Readonly<Record<string, unknown>>;
};

/**
 * What a tab shows. The Overview is typed data the page lays out; a graph is the host's own drawing of the page's object; any other tab is the plugin's own content, drawn as given. `kind: 'overview'` here is the typed content of a TAB, which any tab of a detail page or of an overview page may hold: it is neither the kind of an overview PAGE (`OverviewPageV1`) nor the id of a tab
 * a plugin happens to call "overview" (`DetailTab.id`).
 */
export type DetailTabContent =
  | {
      readonly kind: 'overview';
      /** The first section is the first thing under the strip: no line comes before it, so nothing moves it when the data arrives. */
      readonly sections: readonly DetailSection[];
      /**
       * What happened to the object, in any order, on every chart of this Overview. A chart draws the latest 12 in its time, by when they ended, and says when it left some out. One with no id, no label or no valid time is left out, as is a
       * second one of an id, and the others are drawn. The page reads the first 10,000. Give the list with the sections, since its labels take a line under each chart; keep it between renders while it is the same, and give a new one when it changes. A host that does not know the member draws the charts without them,
       * so say nothing here alone.
       */
      readonly events?: readonly DetailEvent[] | undefined;
      /** The host draws admitted sections after this Overview's owner sections, in its main column. */
      readonly outlets?: readonly DetailOutlet[] | undefined;
    }
  | {
      readonly kind: 'custom';
      readonly content: ReactNode;
      /** Fill the remaining page height. The content owns its own scrolling. */
      readonly fill?: boolean | undefined;
    }
  | {
      /**
       * The graph of the page's own object, which the host reads and draws: the object, what the relationships that plugins declare and the keys that surely link it reach from it, and the relationships between those. The page says how far and nothing of what is there. It fills the page's height,
       * is kept current, is read again with the page's Refresh, and says itself what is loading, refused, failed or not all shown. The object is the one the page's hook reports (`DetailPageViewV1.resourceReference`). A page that reports none, and the page of a scope (`OverviewPageV1`), say in the tab that there is
       * no graph to draw. A host that does not know the kind draws an empty tab, so offer it only where the plugin's `min_ide_version` has it.
       */
      readonly kind: 'graph';
      /** How many steps to follow against the relationships, to what owns or uses the object: a whole number from 0 to 5, held to that range. Default: 1. */
      readonly up?: number | undefined;
      /** How many steps to follow along the relationships, to what the object owns, exposes or uses: a whole number from 0 to 5, held to that range. Default: 1. A walk goes one way: `down` never turns up again at what it reached. */
      readonly down?: number | undefined;
      /** The relationships to follow, by the names they are declared with (`owns`, `uses`, `<plugin>.<name>`), at most 64. Absent or empty: all of them. */
      readonly relationships?: readonly string[] | undefined;
      /** The plugin's own content at the end of the graph, or under it where the page is narrow. It is drawn in every state of the graph, in a boundary of its own. */
      readonly beside?: ReactNode;
      /** What to say when the object is related to nothing. The host says it only when it read everything it was asked for. Default: the host's own words. */
      readonly empty?: { readonly title: string; readonly hint?: string | undefined } | undefined;
    };

/** The object, as the page draws it: the header, the counts of the tabs, and what each tab shows. A function of the object alone. */
export type DetailView = {
  /**
   * What a person calls the object, once it is read, where the route names it by an id that they do not know it by (a DNS zone's domain): the page's heading, the tab's title and the last crumb say it in place of the name of the route, at most 256
   * characters of one line. The route's name then tells two tabs of one name apart, so say it among the `facts` too. Absent: the name of the route. Until the object is read the route's name stands. A host that does not know the member keeps it.
   */
  readonly name?: string | undefined;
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
  /**
   * The sheets and dialogs the page's sections open, mounted once for the page, whichever tab is shown. A surface in the top layer takes no room, so nothing of the page moves for it. The page holds it in a boundary of its own: a
   * layer that cannot be drawn is not drawn, and the page and its sections stay.
   */
  readonly layer?: ReactNode;
  /**
   * What stands beside the whole page, at its end, whichever tab is shown: the form or the quick view of one thing of the page (the kit's `InspectorPanel`). Beside the header and the tabs where the pane is wide (960 px), over their end where it is not.
   * The panel fills the height of the page and scrolls by itself. The page names it, holds it in a boundary of its own, gives it the focus when it opens (a field with `autoFocus` keeps it), and gives the focus back to where it was once a panel that held it
   * is gone. `onClose` is what its own Close does: the page calls it for an Escape pressed inside the panel that nothing in it took. A host that does not know the member draws none.
   */
  readonly panel?:
    | {
        readonly label: string;
        readonly content: ReactNode;
        readonly onClose?: (() => void) | undefined;
      }
    | undefined;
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
  /**
   * When what is drawn was read, in epoch milliseconds, where nothing keeps it current: the oldest such read of the page. The header says how long ago, and the page asks `refresh` again when a person comes back to it and that is more than
   * a minute. Left out while everything drawn is kept current.
   */
  readonly readAt?: number | undefined;
  /** A refresh runs on a view that stays on screen, whoever asked for it. */
  readonly refreshing: boolean;
  /**
   * The user's Refresh. Resolves when the read is over and never rejects: a failure is the source's `state`. The page does not trust it to: a refresh that rejects, throws, or has not answered in `REFRESH_LIMIT_MS` (`useRefreshFeedback.ts`, 30 s) is said in the header's slot, "Refresh did not finish", with a Retry,
   * and Refresh is available again; its error goes to the log. An overview's refresh is the aggregate of the plugin's reads, so one read that hangs is enough.
   */
  readonly refresh: () => Promise<void>;
};
