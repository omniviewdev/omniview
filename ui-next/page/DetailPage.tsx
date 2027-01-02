import {
  CellView,
  BarChart,
  Button,
  DataTable,
  Donut,
  EmptyBody,
  ErrorBody,
  KeyValue,
  LineChart,
  ListRows,
  LoadingRegion,
  PageHeader,
  SectionCard,
  SectionGrid,
  SegmentedControl,
  Stack,
  StackBar,
  MeterStrip,
  StatStrip,
  TabPanel,
  Tabs,
  TagList,
  Text,
  type ChartAnnotations,
  type ChartInspection,
  type DataTableProps,
  type FormAction,
  type LineChartProps,
  type LineChartView,
  type PageHeaderCommands,
  type PageHeaderProps,
  type PageOperation,
  type TabsProps,
  usePendingVisible,
  ViewFrame,
  type BarChartProps,
} from '@omniviewdev/kit';
import {
  createContext,
  Suspense,
  use,
  useCallback,
  useContext,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import { StagedPageContext } from '../shell/tabs/settle';
import { Beside } from './PagePanel';
import { CoveredChecks } from './coveredChecks';
import { readEvents } from './detailEvents';
import { useKeptView } from './useKeptView';
import { LateSections } from './lateSections';
import { FailureTrace } from './FailureTrace';
import { GraphTab } from './GraphTab';
import { failureAction, SignInContext, useReadAfterLogin } from './signIn';
import styles from './DetailPage.module.css';
import type {
  DetailChartSection,
  DetailPageDefinition,
  DetailSection,
  DetailSource,
  DetailTabContent,
  DetailView,
} from '@omniviewdev/runtime/ui/pages/v1';
import type { RouteParams } from './detailIdentity';
import { useDetailLayout, type ArrangedItem, type DetailLayoutBinding } from './columnLayout';
import {
  deriveDetailModel,
  LOADING_STATE,
  overviewColumns,
  type DetailBody,
  type GraphAsk,
} from './detailView';
import { CELL_LIMITS } from '../../packages/omniviewdev-runtime/src/ui/contract/cell';
import { clipText, COLUMN_ROOM, ONE_LINE_ROWS, TAGS_STATE, UNSHOWN_TAGS } from './sectionClip';
import { limitSections, own, SECTION_LIMITS, type Cut } from './sectionLimits';
import { keepDetailTab, keptDetailTab } from './kept';
import type { PageMemory } from './memory';
import { PlacementBoundary } from './PlacementBoundary';
import { refreshReason } from './refresh';
import { keyValueRows, listRows, tableColumns, ofTheHost } from './sectionCells';
import { useRefreshFeedback } from './useRefreshFeedback';
import { useScrollMemory } from './useScrollMemory';

/** The host can add admitted choices to one detail strip. The owner keeps its own selection and panel. */
export type OwnerDetailStrip = Pick<
  TabsProps,
  'id' | 'label' | 'tabs' | 'selected' | 'onSelect'
> & {
  readonly overview: Extract<DetailTabContent, { kind: 'overview' }> | undefined;
  readonly fill: boolean;
  /** The name of the frame's scroll region (not the tablist's). */
  readonly region: string;
  /** The page header, as the frame's fixed chrome above the strip: the renderer draws it in the frame it builds. */
  readonly header: ReactNode;
  readonly panel: (afterMainSections?: ReactNode) => ReactNode;
  /** How many times the person has pressed Refresh on this page: what the page draws beside the source is read again with each. */
  readonly refreshes: number;
  /** The page has one tab and takes no other: no strip is drawn. */
  readonly bare: boolean;
};

export type DetailPageProps = {
  /** Host-only: no other plugin's tab can stand on this page (an overview is of no object), so with one tab of its own it draws no strip. */
  readonly lone?: boolean | undefined;
  readonly definition: DetailPageDefinition;
  /** The route's parameters: the object's identity. The page reads the name from them, as the definition says. */
  readonly params: RouteParams;
  readonly source: DetailSource;
  /** The owner's selected subtab, in the current in-window history entry. Never persist page data. */
  readonly memory?: PageMemory | undefined;
  /** Host-only drawing and error handling, not members of the plugin's detail definition. */
  readonly renderStrip?: ((strip: OwnerDetailStrip) => ReactNode) | undefined;
  /** Host-only, as `renderStrip` is: what the header's overflow menu is extended with when it opens, after the owner's own items. */
  readonly extendMenu?: PageHeaderProps['extendMenu'];
  readonly guardedCommands?: Omit<PageHeaderCommands, 'utility'> | undefined;
  /** Host-only: where the person's order and hiding of this page's tabs and sections are kept (`columnLayout/`): its owner's view of the window's store and the scope the page is filed under. Absent: the page draws what its owner declares. */
  readonly layout?: DetailLayoutBinding | undefined;
  /** Retires open command menus when the host withdraws or replaces the displayed action target. */
  readonly menuRevision?: PageHeaderProps['menuRevision'];
  /** Host-only: what to say when an item chosen in an open command menu was no longer offered, so nothing was done. */
  readonly onMenuNotice?: ((title: string) => void) | undefined;
  /** Host-only return action after a confirmed deletion is observed. */
  readonly notFoundAction?: FormAction | undefined;
  /**
   * Host-only: the host's own Relationships section, drawn in the Overview after the plugin's sections and before what contributors add. The page reads no data layer and knows no plugin, so it is given the section, in a boundary of its own, and draws it
   * where the Overview says; a plugin that gives no extension generation has the section all the same. Absent: the page draws none.
   */
  readonly relationships?: ReactNode;
  /** Host-only: sections the host draws itself, of a kind no view holds, in the Overview after the view's sections and before Relationships. */
  readonly hostSections?: ReactNode;
  /** Host progress follows the plugin's native operation and the detail's own read feedback. */
  readonly operationFallback?: PageOperation | undefined;
  /** Host-only: draws in place of a chart that says it needs a source (`DetailChartSection.needsSource`). Absent: such a chart is drawn as given. */
  readonly gap?: Gap | undefined;
  /** Host-only: the person pressed Refresh, once the read it asks for has begun. A read that the page asks for by itself is none. */
  readonly onRefresh?: (() => void) | undefined;
  /** Host-only: draws the graph of the page's object for a tab of kind `graph`. Absent: such a tab says that it cannot be drawn. */
  readonly graph?: ((asked: GraphAsk) => ReactNode) | undefined;
};

/** The bars of a detail body that is loading: it has no table, so the region draws lines where the content will be, under the header and the tabs, which are already there. */
const SKELETON_LINES = 8;

type InitialFit = DataTableProps<unknown>['initialFit'];
type SectionProps = {
  readonly section: DetailSection;
  readonly cut: Cut | undefined;
  readonly initialFit: InitialFit;
};

/** The table of a table section. The kit's columns are built once for the columns the plugin gave: a table keeps the identity of its columns across renders. */
/** The rows of a table of a view that stand before the rest are asked for: a long list would put what comes after its card out of sight. */
const FIRST_ROWS = 20;

function SectionTable({
  section,
  initialFit,
}: {
  readonly section: Extract<DetailSection, { readonly kind: 'table' }>;
  readonly initialFit: InitialFit;
}) {
  const given: readonly unknown[] = section.columns;
  const columns = useMemo(() => tableColumns(given), [given]);
  const [all, setAll] = useState(false);
  // Only the tables of a view say what room their columns keep.
  const long =
    section.rows.length > FIRST_ROWS &&
    typeof given[0] === 'object' &&
    given[0] !== null &&
    COLUMN_ROOM.has(given[0]);
  const folded = long && !all;
  const rows = useMemo(
    () => (folded ? section.rows.slice(0, FIRST_ROWS) : section.rows),
    [folded, section.rows],
  );
  const card = useRef<HTMLDivElement>(null);
  useEffect(() => {
    // A row's index counts the header and starts at 1.
    const first = all
      ? card.current?.querySelector<HTMLElement>(`tr[aria-rowindex="${String(FIRST_ROWS + 2)}"]`)
      : null;
    if (first) {
      first.tabIndex = -1;
      first.focus();
    }
  }, [all]);
  const table = (
    <DataTable
      label={section.title}
      initialFit={initialFit}
      rows={rows}
      getRowKey={section.getRowKey}
      columns={columns}
      lines={section.lines}
      groupStart={section.groupStart}
      rowsAreImmutable
    />
  );
  // The button goes when it is pressed: the keyboard goes on at the first of the rows it brought.
  const more = section.rows.length - FIRST_ROWS;
  return !long ? (
    table
  ) : (
    <div ref={card}>
      {table}
      {folded ? (
        <div className={styles.more}>
          <Button
            variant="ghost"
            size="row"
            onClick={() => {
              setAll(true);
            }}
          >{`Show ${String(more)} more ${more === 1 ? 'row' : 'rows'}`}</Button>
        </div>
      ) : null}
    </div>
  );
}

const CHART_VIEWS = [
  { value: 'chart', label: 'Chart' },
  { value: 'table', label: 'Table' },
] as const;

/** The time inspected on the charts of an Overview: one for all of them, `null` for none. */
const NO_TIME: ChartInspection = { timeMs: null, onChange: () => undefined };
const InspectedTimeContext = createContext(NO_TIME);

/** A chart that shows the time inspected on any of them. It alone reads the time, and only while it draws lines, so a move of the pointer draws no card and no table. */
function LinkedChart(props: LineChartProps) {
  return (
    <LineChart
      {...props}
      inspection={props.view === 'table' ? NO_TIME : use(InspectedTimeContext)}
    />
  );
}

/** The same for bars, which show the bucket that holds the time. */
function LinkedBars(props: BarChartProps) {
  if (!Number.isFinite(props.bucketMs) || props.bucketMs <= 0) {
    throw new Error('bucketMs of a buckets section is not a number of milliseconds above zero');
  }

  return (
    <BarChart
      {...props}
      inspection={props.view === 'table' ? NO_TIME : use(InspectedTimeContext)}
    />
  );
}

/** The events of an Overview and the one a person chose, which every chart then draws alone. `undefined` for none. */
const EventsContext = createContext<ChartAnnotations | undefined>(undefined);

/** Holds the inspected time and the events beside the sections and not above them: they are its children, which it does not draw again, so a move of the pointer draws the charts and nothing else. */
function LinkedCharts({
  events,
  children,
}: {
  readonly events: unknown;
  readonly children: ReactNode;
}) {
  const [timeMs, onChange] = useState<number | null>(null);
  const time = useMemo(() => ({ timeMs, onChange }), [timeMs]);
  const items = useMemo(() => readEvents(events), [events]);
  const [selectedId, onSelect] = useState<string | null>(null);
  // An event that is gone is let go, so that it is not chosen when it is there again.
  if (selectedId !== null && !items.some(({ id }) => id === selectedId)) {
    onSelect(null);
  }

  const shared = useMemo(
    () => (items.length === 0 ? undefined : { items, selectedId, onSelect }),
    [items, selectedId],
  );
  return (
    <InspectedTimeContext value={time}>
      <EventsContext value={shared}>{children}</EventsContext>
    </InspectedTimeContext>
  );
}

/** The host's way in for a chart that needs a source and has no reading: it is given the section and the card as it is drawn, and draws in the card's place. `waited`: the card stood at its chart's height while readings were on their way. */
type Gap = (section: DetailChartSection, drawn: ReactNode, waited: boolean) => ReactNode;
const GapContext = createContext<Gap | undefined>(undefined);

/** A chart or a buckets section, with the switch between its drawing and the same readings as a table. The page owns the switch, so every plugin's chart has it; the choice is the section's own and lasts while the Overview is open. */
function ChartSection({
  section,
  cut,
  actions,
}: {
  readonly section: Extract<DetailSection, { readonly kind: 'chart' | 'buckets' }>;
  readonly cut: Cut | undefined;
  readonly actions: ReactNode;
}) {
  const [view, setView] = useState<LineChartView>('chart');
  const gap = use(GapContext);
  // Kept from the first draw: the way in is loaded after the card, and would not know what stood there.
  const [waited] = useState(section.kind === 'chart' && section.loading === true);
  const annotations = use(EventsContext);
  const { range, format, max, thresholds, height } = section;
  const shared = {
    label: section.label ?? section.title,
    view,
    range,
    format,
    max,
    thresholds,
    height,
    annotations,
  };
  const refused =
    cut?.spent === true
      ? 'Not drawn: the charts above it hold as many readings as a page draws.'
      : cut?.unstackable === undefined
        ? undefined
        : `Not drawn: it stacks ${String(cut.unstackable)} series, and a chart holds ${String(SECTION_LIMITS.series)}.`;
  if (refused !== undefined) {
    return (
      <SectionCard
        title={section.title}
        count={section.count}
        actions={actions}
        pad
        data-detail-section={section.id}
      >
        <Text tone="muted">{refused}</Text>
      </SectionCard>
    );
  }

  const drawn = (
    <SectionCard
      title={section.title}
      count={section.count}
      actions={
        <>
          {actions}
          <SegmentedControl
            label={`${section.title} view`}
            options={CHART_VIEWS}
            value={view}
            onValueChange={setView}
          />
        </>
      }
      pad
      data-detail-section={section.id}
    >
      {section.kind === 'buckets' ? (
        <LinkedBars {...shared} series={section.series} bucketMs={section.bucketMs} />
      ) : (
        <LinkedChart {...shared} series={section.series} min={section.min} />
      )}
      <More cut={cut} />
    </SectionCard>
  );
  // The card as it is drawn stands while the host's way in is loaded.
  return gap !== undefined &&
    section.kind === 'chart' &&
    (section.needsSource === 'metrics' || section.loading === true) &&
    !section.series.some(({ points }) => points.some(({ value }) => value !== null)) ? (
    <Suspense fallback={drawn}>{gap(section, drawn, waited)}</Suspense>
  ) : (
    drawn
  );
}

/** The fixed lines of a section the limits cut: what it left out, and no more. */
function More({ cut }: { readonly cut: Cut | undefined }) {
  return cut === undefined ? null : (
    <div className={styles.more}>
      {cut.hiddenRows === 0 ? null : (
        <Text tone="muted" variant="caption">{`${String(cut.hiddenRows)} more not shown`}</Text>
      )}
      {cut.hiddenColumns === 0 ? null : (
        <Text
          tone="muted"
          variant="caption"
        >{`${String(cut.hiddenColumns)} more columns not shown`}</Text>
      )}
      {cut.hiddenSeries === undefined ? null : (
        <Text
          tone="muted"
          variant="caption"
        >{`${String(cut.hiddenSeries)} more series not shown`}</Text>
      )}
      {cut.earlier === true ? (
        <Text tone="muted" variant="caption">
          Earlier readings not shown
        </Text>
      ) : null}
    </div>
  );
}

/** The tags of a section; for a host's own list, what stands in their place where it has none, and what it left out under them. */
function Tags({
  section,
}: {
  readonly section: Extract<DetailSection, { readonly kind: 'tags' }>;
}) {
  const { items } = section;
  const held = typeof items === 'object' && items !== null;
  const state = held ? TAGS_STATE.get(items) : undefined;
  if (state !== undefined) {
    return (
      <div className={styles.tagLine} role="group" aria-label={section.title}>
        {ofTheHost(state) ?? <CellView cell={state} />}
      </div>
    );
  }

  const unshown = held ? UNSHOWN_TAGS.get(items) : undefined;
  return (
    <>
      <TagList label={section.title} items={items} visible={section.visible} />
      {unshown === undefined ? null : (
        <Text tone="muted" variant="caption">{`${String(unshown)} more not shown`}</Text>
      )}
    </>
  );
}

/** One section of the Overview, in the kit's section card. A kind the page does not know draws nothing (`overviewColumns` has already left it out). `cut` is what the limits cut of it. */
function SectionView({ section, cut, initialFit }: SectionProps) {
  const { action } = section;
  const actions =
    action === undefined ? undefined : (
      <Button variant="ghost" size="row" icon={action.icon} onClick={action.onSelect}>
        {action.label}
      </Button>
    );
  const { count } = section;
  switch (section.kind) {
    case 'kv': {
      const list = (
        <KeyValue
          rows={keyValueRows(section.rows)}
          columns={section.columns}
          labelWidth={section.labelWidth}
        />
      );
      const standing =
        typeof section.rows[0] === 'object' &&
        section.rows[0] !== null &&
        ONE_LINE_ROWS.has(section.rows[0]);

      return (
        <SectionCard
          title={section.title}
          count={count}
          actions={actions}
          pad
          data-detail-section={section.id}
        >
          {standing ? <div className={styles.standing}>{list}</div> : list}
          <More cut={cut} />
        </SectionCard>
      );
    }

    case 'table':
      return (
        <SectionCard
          title={section.title}
          count={count}
          actions={actions}
          data-detail-section={section.id}
        >
          <SectionTable section={section} initialFit={initialFit} />
          <More cut={cut} />
        </SectionCard>
      );
    case 'tags':
      return (
        <SectionCard
          title={section.title}
          count={count}
          actions={actions}
          pad
          data-detail-section={section.id}
        >
          <Tags section={section} />
        </SectionCard>
      );
    case 'list':
      return (
        <SectionCard
          title={section.title}
          count={count}
          meta={
            typeof section.meta === 'string' ? clipText(section.meta, CELL_LIMITS.word) : undefined
          }
          actions={actions}
          data-detail-section={section.id}
        >
          <ListRows label={section.title} rows={listRows(section.rows)} />
          <More cut={cut} />
        </SectionCard>
      );
    case 'stats':
      return (
        <SectionCard
          title={section.title}
          count={count}
          actions={actions}
          pad
          data-detail-section={section.id}
        >
          <StatStrip label={section.title} items={section.items} columns={section.columns} />
        </SectionCard>
      );
    case 'meters':
      return (
        <SectionCard
          title={section.title}
          count={count}
          actions={actions}
          pad
          data-detail-section={section.id}
        >
          <MeterStrip label={section.title} items={section.items} />
        </SectionCard>
      );
    case 'bar':
      return (
        <SectionCard
          title={section.title}
          count={count}
          actions={actions}
          pad
          data-detail-section={section.id}
        >
          <StackBar
            label={section.label ?? section.title}
            parts={section.parts}
            max={section.max}
            legend={section.legend ?? 'row'}
          />
        </SectionCard>
      );
    case 'chart':
    case 'buckets':
      return <ChartSection section={section} cut={cut} actions={actions} />;
    case 'donut':
      return (
        <SectionCard
          title={section.title}
          count={count}
          actions={actions}
          pad
          data-detail-section={section.id}
        >
          <Donut
            label={section.label ?? section.title}
            parts={section.parts}
            center={section.center}
            centerNote={section.centerNote}
            legend={section.legend ?? 'column'}
          />
        </SectionCard>
      );
  }

  // A section kind of a later contract never gets here: `overviewColumns` leaves it out.
  return null;
}

/**
 * A section of the Overview in a boundary of its own (S2): what one section's data or cells do while they draw is that section's failure, said in its card (`<title> failed to display.`, with the kit's failure notice and its Retry), and every other
 * section and the header stay. A section the plugin gives anew is another try: a failure belongs to the data that caused it. Overviews and detail pages share it.
 */
function Section({ section, cut, initialFit }: SectionProps) {
  // The plugin's own words for the section, when they are text: the fallback is drawn when the section is NOT what its type says, so it reads nothing else of it.
  const id = typeof section.id === 'string' && section.id.trim() !== '' ? section.id : undefined;
  const title =
    typeof section.title === 'string' && section.title.trim() !== '' ? section.title : undefined;
  return (
    <PlacementBoundary
      placement={`section ${id ?? 'with no id'}`}
      resetKey={section}
      fallback={(retry) => (
        <SectionCard title={title ?? 'Section'} pad data-detail-section={id}>
          <ErrorBody title={`${title ?? 'This section'} failed to display.`} onRetry={retry} />
        </SectionCard>
      )}
    >
      <SectionView section={section} cut={cut} initialFit={initialFit} />
    </PlacementBoundary>
  );
}

/** A key for each section of a column: its id, and for an id the plugin gives again, one of its own. Two of one key would leave a card of old data on the page. */
function keysOf(sections: readonly DetailSection[]): readonly string[] {
  const taken = new Set<string>();
  return sections.map(({ id }) => {
    let key = id;
    for (let nth = 2; taken.has(key); nth += 1) {
      key = `${id} (${String(nth)})`;
    }

    taken.add(key);
    return key;
  });
}

type Slots = { single: InitialFit; main: InitialFit; aside: InitialFit };
type OverviewProps = {
  readonly slots: Slots | undefined;
  readonly content: Extract<DetailTabContent, { readonly kind: 'overview' }>;
  /** The host's own sections: after the main column's sections, before `afterMainSections`. */
  readonly hostSections?: ReactNode;
  /** The host's Relationships section: the last card of the page, under both columns, as it comes late and takes the height it needs. */
  readonly relationships?: ReactNode;
  readonly afterMainSections?: ReactNode;
  /** The order and hiding of the sections the person arranged, inside their columns. */
  readonly arranged?: readonly ArrangedItem[] | undefined;
};

/** The kinds that take a whole row of the main column: their columns or their axis read across. The others (facts, tags, a list, a bar, a ring) share a row with their neighbours where the width holds two. */
const WIDE: ReadonlySet<DetailSection['kind']> = new Set([
  'table',
  'stats',
  'meters',
  'chart',
  'buckets',
]);

/** The checks that sections say they have told of. A plugin's data, so only its words are taken. */
const coveredBy = (sections: readonly DetailSection[]): readonly string[] =>
  sections.flatMap(({ covers }) =>
    Array.isArray(covers) ? covers.filter((id): id is string => typeof id === 'string') : [],
  );

/**
 * The Overview (design 13 OVW1): the sections with something to say, the main column's first at the top of the panel and the aside's beside it from 992 px of page width, under it below. Nothing stands between the strip
 * and the first section: a line that came with the data would move the sections below it, and the two columns would start at different heights. A page with no aside is the main column alone.
 */
function Overview({
  content,
  hostSections,
  relationships,
  afterMainSections,
  arranged,
  slots,
}: OverviewProps) {
  // The view's sections are read once, as own data, and what the page draws is its own value of them (`limitSections`): nothing after this reads the plugin's objects.
  const given = own(content, 'sections');
  const limited = useMemo(() => limitSections(given), [given]);
  const { main, aside } = overviewColumns(limited.sections, arranged);
  const mainKeys = keysOf(main);
  const asideKeys = keysOf(aside);
  // What the sections on screen have said: a section the person put away says nothing.
  const said = coveredBy([...main, ...aside]).join('\n');
  const covered = new Set(said === '' ? [] : said.split('\n'));
  const root = useRef<HTMLDivElement>(null);
  useKeptView(root, [...mainKeys, ...asideKeys].join('\n'));
  const column = (
    <Stack gap={12}>
      <SectionGrid
        sections={main.map((section, index) => ({
          id: mainKeys[index] ?? section.id,
          span: WIDE.has(section.kind) ? 'full' : undefined,
          content: (
            <Section
              section={section}
              cut={limited.cuts.get(section)}
              initialFit={aside.length === 0 ? slots?.single : slots?.main}
            />
          ),
        }))}
      />
      <CoveredChecks value={covered}>{hostSections}</CoveredChecks>
      <div data-late="">{afterMainSections}</div>
      {aside.length === 0 ? relationships : null}
    </Stack>
  );
  if (aside.length === 0) {
    return (
      <div ref={root} className={styles.single} data-detail-part="overview">
        <LateSections>{column}</LateSections>
      </div>
    );
  }

  return (
    <LateSections>
      <div className={styles.pair} data-detail-part="overview">
        <div ref={root} className={styles.main} data-detail-part="main">
          {column}
        </div>
        <div
          className={styles.aside}
          data-detail-part="aside"
          role="group"
          aria-label="Side sections"
        >
          <Stack gap={12}>
            {aside.map((section, index) => (
              <Section
                key={asideKeys[index]}
                section={section}
                cut={limited.cuts.get(section)}
                initialFit={slots?.aside}
              />
            ))}
          </Stack>
        </div>
        <div className={styles.last}>{relationships}</div>
      </div>
    </LateSections>
  );
}

/** What the panel shows: the state's own words in the kit's state bodies, or the tab's content. */
function Body({
  body,
  reading,
  hostSections,
  relationships,
  afterMainSections,
  arranged,
  notFoundAction,
  name,
  graph,
}: {
  readonly name: string;
  readonly graph: DetailPageProps['graph'];
  readonly body: DetailBody;
  readonly reading: boolean;
  readonly hostSections?: ReactNode;
  readonly relationships?: ReactNode;
  readonly afterMainSections?: ReactNode;
  readonly arranged?: readonly ArrangedItem[] | undefined;
  readonly notFoundAction?: FormAction | undefined;
}) {
  // While loading, let CSS resolve the actual pane width, including wrapping
  // and the scrollbar. Never force layout or wait for a measurement to arrive.
  const signIn = useContext(SignInContext);
  const [slots, setSlots] = useState<Slots>();
  const sizeSlots = useCallback((node: HTMLDivElement | null) => {
    if (!node || typeof ResizeObserver === 'undefined') {
      return undefined;
    }

    const observer = new ResizeObserver(() => {
      const width = node.clientWidth;
      if (!width) {
        return;
      }

      const style = getComputedStyle(node);
      const fontFamily = style.fontFamily;
      const fontSize = Number.parseFloat(style.fontSize);
      // A table is inside the panel's two edges.
      const fit = (pixels: number): InitialFit => ({ width: pixels - 2, fontFamily, fontSize });
      setSlots({
        single: fit(width),
        main: fit(node.children[0].clientWidth),
        aside: fit(node.children[1].clientWidth),
      });
    });
    observer.observe(node);
    return () => {
      observer.disconnect();
    };
  }, []);
  if (signIn?.title !== undefined && (body.kind === 'loading' || body.kind === 'failed')) {
    return (
      <EmptyBody
        busy
        title={signIn.title}
        hint={signIn.hint}
        action={{ label: signIn.label, onSelect: signIn.onSelect }}
      />
    );
  }

  switch (body.kind) {
    case 'loading':
      return (
        <>
          <div className={styles.sizing} aria-hidden="true">
            <div className={styles.pair} ref={sizeSlots}>
              <div className={styles.main} />
              <div className={styles.aside} />
            </div>
          </div>
          <LoadingRegion label={body.label} lines={SKELETON_LINES} />
        </>
      );
    case 'not-found':
      return <EmptyBody title={body.title} hint={body.hint} action={notFoundAction} />;
    case 'denied':
      return <ErrorBody title={body.title} message={body.message} />;
    case 'failed':
      // The source reads again behind a failure that stays: its Retry says that it is working.
      return (
        <ErrorBody
          title={body.title}
          message={body.message}
          {...(signIn === undefined && body.retry !== undefined
            ? { action: { label: 'Retry', onSelect: body.retry, busy: reading } }
            : failureAction(signIn, body.retry))}
        />
      );
    case 'tab':
      if (body.content === undefined) {
        return null;
      }

      if (body.content.kind === 'graph') {
        return <GraphTab key={body.tab} content={body.content} name={name} draw={graph} />;
      }

      // The plugin's own content, as given: a fragment keeps this a plain component (a node may be a promise in React's types, which only a server component can await).
      return body.content.kind === 'overview' ? (
        <LinkedCharts key={body.tab} events={own(body.content, 'events')}>
          <Overview
            content={body.content}
            slots={slots}
            hostSections={hostSections}
            relationships={relationships}
            afterMainSections={afterMainSections}
            arranged={arranged}
          />
        </LinkedCharts>
      ) : (
        <>{body.content.content}</>
      );
  }

  return null;
}

/** What a page's hook mounts beside it for its sheets and dialogs: in a box that takes no room of its own and a boundary of its own, so that a layer that cannot be drawn is not drawn and the page stays. */
export function PageLayer({
  name,
  layer,
  ...rest
}: { readonly name: string; readonly layer: ReactNode } & Readonly<
  Record<`data-${string}`, string>
>) {
  return (
    <div {...rest} className={styles.layer}>
      <PlacementBoundary placement={name} resetKey={layer} fallback={() => null}>
        {layer}
      </PlacementBoundary>
    </div>
  );
}

/** A read that is older than this when a person comes back to its page is read again. */
const READ_STALE_MS = 60_000;

/** Reads a page that nothing keeps current again when a person comes back to it: as it is shown, and as the window is focused or seen again. */
function useReadOnReturn(readAt: number | undefined, read: () => Promise<void>): void {
  const reader = useRef(read);
  useLayoutEffect(() => {
    reader.current = read;
  });
  // One read at a time: coming back says so twice, as a window that is seen and then focused does.
  const reading = useRef(false);
  // A new time of reading is the only new fact: an answer that leaves it where it was is not asked for again and again.
  useEffect(() => {
    if (readAt === undefined) {
      return undefined;
    }

    const back = () => {
      if (
        !reading.current &&
        document.visibilityState === 'visible' &&
        Date.now() - readAt > READ_STALE_MS
      ) {
        reading.current = true;
        const done = () => {
          reading.current = false;
        };

        reader.current().then(done, done);
      }
    };

    back();
    window.addEventListener('focus', back);
    document.addEventListener('visibilitychange', back);
    return () => {
      window.removeEventListener('focus', back);
      document.removeEventListener('visibilitychange', back);
    };
  }, [readAt]);
}

/**
 * The detail page of one object (design 12 PH1 to PH3, FS1; design 13 OVW1): the page header (kind tile, the one h1, the state chip, the facts, the commands in the one order the
 * design allows, the operation slot), the in-page tabs, and the tab's panel. It is a pure function of its definition, its route's parameters and its source: it reads no data layer
 * and knows no plugin. What the person chose (the tab) is the page's own state; what the object is, and whether it is there, is the source's.
 *
 * The header and the strip are drawn from the first frame, from the route and the definition alone, in every state, so the object arriving, or not being there, moves nothing of them:
 * the identity line is always present (a progress word while the object is on its way, the kind when the plugin gives no fact), and the Refresh command is the page's. The user's own
 * Refresh is felt in the header's slot, as the list's is.
 */
/**
 * A page that showed its object keeps it: a source that fails later and has nothing of the object left to give (a server that stays silent) is drawn with what was last shown, under the same failure, and while it reads again too. `not-found`,
 * `denied` and another object end it.
 */
function useKeptObject(params: DetailPageProps['params'], source: DetailSource): DetailSource {
  const [kept, setKept] = useState<{
    readonly params: DetailPageProps['params'];
    readonly view: DetailView;
    readonly failed: DetailSource['state'] | undefined;
  }>();
  const { state, view } = source;
  const same = kept?.params === params ? kept : undefined;
  if (view !== undefined && (state.kind === 'ready' || state.kind === 'failed')) {
    if (same?.view !== view || (state.kind === 'ready' && same.failed !== undefined)) {
      setKept({ params, view, failed: state.kind === 'failed' ? state : undefined });
    }
  } else if (state.kind === 'not-found' || state.kind === 'denied') {
    if (kept !== undefined) {
      setKept(undefined);
    }
  } else if (same !== undefined && state.kind === 'failed' && same.failed === undefined) {
    setKept({ ...same, failed: state });
  }

  if (view !== undefined || same === undefined) {
    return source;
  }

  if (state.kind === 'failed') {
    return { ...source, view: same.view };
  }

  return state.kind === 'loading' && same.failed !== undefined
    ? { ...source, state: same.failed, view: same.view, refreshing: true }
    : source;
}

export function DetailPage({
  definition,
  params,
  source: given,
  memory,
  renderStrip,
  extendMenu,
  guardedCommands,
  menuRevision,
  onMenuNotice,
  notFoundAction,
  relationships,
  hostSections,
  operationFallback,
  layout,
  gap,
  graph,
  onRefresh,
  lone,
}: DetailPageProps) {
  const source = useKeptObject(params, given);
  const [chosen, setChosen] = useState(() => keptDetailTab(memory?.read()));
  const id = useId();
  const root = useRef<HTMLDivElement>(null);
  const [opened] = useState(() => memory?.read());
  const [refreshes, setRefreshes] = useState(0);
  // What the person arranged for this kind of page: the order and hiding of the owner's tabs and sections, from the first frame (the store holds it before any page is drawn).
  const { arrangement } = useDetailLayout(layout);
  // The host settles from the live source. Keep the route chrome and loading
  // timer in place until reveal: changing either before the focused list
  // leaves forces layout on removal, then again for the incoming tables.
  const staged = useContext(StagedPageContext);
  const signIn = useContext(SignInContext);
  const presented = staged && source.view !== undefined ? { ...source, view: undefined } : source;
  const model = deriveDetailModel(definition, params, presented, { tab: chosen }, arrangement);
  // The progress word waits for the pending delay, so an object that is read quickly never flashes it; the object's own state replaces it, so it has no minimum to stay.
  const loadingWord = usePendingVisible(model.loading, { minVisibleMs: 0 });
  const feedback = useRefreshFeedback({
    title: model.heading,
    refresh: source.refresh,
    failed: source.state.kind === 'failed',
  });
  const waiting = model.body.kind === 'loading';
  useReadAfterLogin(signIn, source.state, source.refresh);
  useReadOnReturn(source.readAt, async () => {
    setRefreshes((asked) => asked + 1);
    return source.refresh();
  });
  const regionLabel = `${definition.kind} content`;
  const scroll = useScrollMemory({
    root,
    memory,
    opened,
    label: regionLabel,
    settled: !waiting,
    availability: staged ? 'suspended' : undefined,
    grows: true,
  });
  const fill =
    model.body.kind === 'tab' &&
    (model.body.content?.kind === 'graph' ||
      (model.body.content?.kind === 'custom' && model.body.content.fill === true));

  // A read that failed while the object stays on screen takes no room: the header's mark says it, beside Refresh, which asks again, and nothing below moves. A sign-in alone needs a control of its own, in the header's slot.
  const { failure } = model;
  const said =
    failure === undefined
      ? undefined
      : failure.message === undefined
        ? failure.title
        : `${failure.title}: ${failure.message}`;
  const reported: PageOperation | null =
    signIn?.title !== undefined && model.shown
      ? { title: signIn.title, state: 'running', text: signIn.title }
      : signIn === undefined || failure === undefined || said === undefined
        ? null
        : {
            title: failure.title,
            state: 'failed',
            text: said,
            actions: [
              { id: 'sign-in', label: signIn.label, kind: 'retry', onSelect: signIn.onSelect },
            ],
          };

  const commands: PageHeaderCommands = {
    ...(model.shown ? (guardedCommands ?? model.commands) : undefined),
    utility: {
      id: 'refresh',
      label: `Refresh ${model.heading}`,
      icon: 'refresh',
      onSelect: () => {
        setRefreshes(refreshes + 1);
        feedback.ask();
        onRefresh?.();
      },
      disabledReason: refreshReason(feedback.felt || source.refreshing, waiting, signIn?.title),
    },
  };
  const strip = {
    id,
    label: `${definition.kind} sections`,
    tabs: model.tabs,
    selected: model.selected,
    onSelect: (tab: string) => {
      setChosen(tab);
      memory?.write(keepDetailTab(memory.read(), tab));
    },
  };

  // One tab is nothing to choose between: no strip is drawn for it, where no other can come. What says so is known before the first frame.
  const bare = lone === true && model.tabs.length === 1;
  const header = (
    <div className={styles.top} data-detail-part="header">
      <PageHeader
        title={model.heading}
        tile={
          model.visual === undefined
            ? definition.tile
            : { ...definition.tile, visual: model.visual }
        }
        state={
          model.loading && loadingWord && signIn?.title === undefined ? LOADING_STATE : model.state
        }
        facts={model.facts}
        commands={commands}
        stale={
          said === undefined
            ? undefined
            : { label: `${said.replace(/\.$/u, '')}. Refresh to try again.`, graceMs: 0 }
        }
        readAt={model.shown ? source.readAt : undefined}
        unread={model.body.kind === 'loading' ? 'loading' : model.body.kind !== 'tab'}
        menuRevision={menuRevision}
        onMenuRefused={() => onMenuNotice?.(`${model.heading} changed, so nothing was done.`)}
        extendMenu={extendMenu}
        operation={model.operation ?? feedback.operation ?? reported ?? operationFallback ?? null}
      />
      {(source.state.kind === 'failed' || source.state.kind === 'denied') &&
      !model.shown &&
      source.state.traceId !== undefined ? (
        <FailureTrace key={source.state.traceId} traceId={source.state.traceId} />
      ) : null}
    </div>
  );

  // The header and the strip are the frame's fixed chrome; the tab's panel is its one scroll region (or, for a tab that owns its scrolling, its whole body).
  return (
    <GapContext value={gap}>
      <div
        ref={root}
        className={styles.page}
        onScrollCapture={scroll.onScrollCapture}
        onPointerDownCapture={scroll.flush}
        onKeyDownCapture={scroll.flush}
      >
        <Beside
          name="detail panel"
          panel={model.panel}
          aside={
            <>
              <span className={styles.live} role="status">
                {feedback.announcement || (signIn === undefined ? said : undefined)}
              </span>
              {model.layer === undefined ? null : (
                <PageLayer name="detail layer" layer={model.layer} data-detail-layer="" />
              )}
            </>
          }
        >
          {renderStrip ? (
            renderStrip({
              ...strip,
              bare,
              header,
              fill,
              refreshes,
              region: regionLabel,
              overview:
                model.body.kind === 'tab' && model.body.content?.kind === 'overview'
                  ? model.body.content
                  : undefined,
              panel: (afterMainSections) => (
                <Body
                  body={model.body}
                  name={model.heading}
                  graph={graph}
                  reading={source.refreshing}
                  hostSections={hostSections}
                  relationships={relationships}
                  afterMainSections={afterMainSections}
                  arranged={arrangement.sections}
                  notFoundAction={notFoundAction}
                />
              ),
            })
          ) : (
            <ViewFrame
              label={regionLabel}
              header={header}
              fill={fill}
              resetKey={model.selected}
              tabs={bare ? undefined : <Tabs {...strip} />}
            >
              <TabPanel id={id} selected={model.selected} alone={bare}>
                <Body
                  body={model.body}
                  name={model.heading}
                  graph={graph}
                  reading={source.refreshing}
                  hostSections={hostSections}
                  relationships={relationships}
                  arranged={arrangement.sections}
                  notFoundAction={notFoundAction}
                />
              </TabPanel>
            </ViewFrame>
          )}
        </Beside>
      </div>
    </GapContext>
  );
}
