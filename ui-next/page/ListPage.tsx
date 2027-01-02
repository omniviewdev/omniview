import {
  Button,
  DataView,
  ErrorBody,
  sortRows,
  Notice,
  PageHeader,
  SearchField,
  WorkspaceToolbar,
  focusEntry,
  followedMenu,
  latestMenuItems,
  resolveColumns,
  useMenu,
  usePendingVisible,
  PENDING_DELAY_MS,
  PENDING_FADE_MS,
  type CollectionFooterProps,
  type DataTableColumn,
  type DataTableLayout,
  type DataTableRowButtons,
  type DataTableSort,
  type DataViewProps,
  type DataViewState,
  type IdentityRef,
  type MenuItem,
  type MenuSource,
  type PageHeaderCommands,
  type PageHeaderProps,
} from '@omniviewdev/kit';
import {
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
  type KeyboardEvent,
  type MouseEvent,
  type ReactElement,
  type ReactNode,
  type RefObject,
  lazy,
  Suspense,
} from 'react';
import { fitsUtf8, isPlainObject } from '../shell/core/tabs/json';
import { LIMITS } from '../shell/core/tabs/types';
import type {
  ListFilterCatalog,
  ListFilterDefinition,
  ListFilterSource,
  ListPageDefinition,
  ListSource,
  ListSummaryV1,
  ListPageViewV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import {
  useColumnLayout,
  useColumnLayoutUnreadable,
  type ColumnLayoutBinding,
} from './columnLayout';
import {
  chooserColumns,
  ColumnsSeat,
  ColumnsSeatContext,
  columnsReason,
  OfferedButtonsContext,
  type ColumnsSeatState,
} from './ColumnsSeat';
import { beforeCommands, useFieldColumns } from './fieldColumns';
import { laned, laneFirst, type LinkedColumns } from './linkedColumns';
import { PlacementBoundary } from './PlacementBoundary';
import {
  ListViewContext,
  ListViewSwitch,
  listViews,
  useGroupedTable,
  type ListView,
} from './listViews';
import { pageCommands } from './pageCommands';
import { readPanel } from './panel';
import { Beside } from './PagePanel';
import { FilterDock } from './FilterDock';
import { allowedKeyMode, FilterListToolbar, type ListFilterHintFault } from './FilterListToolbar';
import { keepListView, keepSearch, keptListView, keptSearch } from './kept';
import { FailureTrace } from './FailureTrace';
import { SignInContext, useReadAfterLogin, withSignIn } from './signIn';
import styles from './ListPage.module.css';
import type { RowButtonsSeatProps } from './RowButtonsSeat';
import { createHeld, heldMenu, lasting, onlyShows } from './heldMenu';
import { pageButtons } from './pageButtons';
import type { OfferedRowButton } from './rowButtons';
import { unplaced } from './unplaced';
import { ListSummary } from './ListSummary';
import {
  filterListSummaryCoverage,
  hasSummary,
  listSummaryCoverage,
  type SummaryCoverage,
} from './summaryCoverage';
import {
  clearListFilterMemory,
  compileListFilter,
  EMPTY_LIST_FILTER,
  keepTaken,
  takenFilter,
  listFilterValueLabel,
  matchListFilter,
  prepareListFilterMemory,
  restoreListFilterMemory,
  type AppliedListFilter,
  type ListFilterMemoryChange,
} from './listFilters';
import type { PageMemory } from './memory';
import type { OfferedAction } from './offered';
import { refreshReason } from './refresh';
import { rowCopyItems } from './rowCopy';
import { rowOpenItems } from './rowOpen';
import { identityName, rowName } from './rowName';
import {
  useListSelection,
  type ListSelectionAction,
  type ListSelectionBatch,
  type ListSelectionOptions,
  type SelectedRows,
} from './selection';
import { keepSort, keptSort, sortInForce } from './sort';
import { confirmedFor, refusedWords, StandingContext } from './standing';
import { useRefreshFeedback } from './useRefreshFeedback';
import { SEARCH_DELAY_MS, useSearchDraft } from './useSearchDraft';
import { useScrollMemory } from './useScrollMemory';
import { useStaleAnnouncement } from './useStaleAnnouncement';
import { deriveListView, normalizeSearch } from './view';

type ListMenus<TRow> = {
  /** The buttons a person can add to the rows: which of them are drawn, and their order, is the list's layout (`columnLayout`). Each is an item of the row's menu. */
  readonly offeredRowButtons?: readonly OfferedRowButton[] | undefined;
  /**
   * What the host adds to a row's menu: called when the menu opens, with the row and the page's own items for it (`definition.rowMenu`), and answers the items to show, or a source of them that keeps the open menu current. Absent: a row's menu is the page's own, if it has one.
   * A page that has it has a menu on every row, whatever `rowMenu` is: a row with nothing to show opens none, and the table's own contextual menu is as it was.
   */
  readonly extendRowMenu?:
    | ((row: TRow, own: readonly MenuItem[]) => readonly MenuItem[] | MenuSource)
    | undefined;
  /**
   * Host-only: puts the text a person chose in a row's menu on the clipboard and says how that went. With it every row has a menu, which offers what each column of the row says and, from a selected row among several, their names.
   */
  readonly onCopyValue?: ((text: string) => void) | undefined;
  /** Host-only: a row's menu offers the page its name leads to in a new tab, and with `window` in a new window too. */
  readonly opensRowsIn?: 'tab' | 'window' | undefined;
  /** Host-only: what the person is told about a row menu: it was closed because the object of its row is gone or replaced, or an item chosen from it is not offered by the row as it is now. */
  readonly onRowMenuNotice?: ((title: string) => void) | undefined;
  /** Host-only: the rows' menus cannot be made whole yet (their connection is being verified after an outage): an open one stays as it was. */
  readonly rowMenusWait?: boolean | undefined;
  /** Host-only: which object a row is of, by its record, where it has one: another one under the same key is not the row a menu was opened on. */
  readonly rowIncarnation?: ((row: TRow) => string | undefined) | undefined;
  /** What the host adds to the header's overflow menu, as `PageHeader` takes it. */
  readonly extendMenu?: PageHeaderProps['extendMenu'];
  /** Host-only: changing the revision dismisses an open header menu even if the list scope is unchanged. */
  readonly menuRevision?: PageHeaderProps['menuRevision'];
  /**
   * What the page offered on its rows the last time it was ready (the selection actions): while the rows load or are read again the table keeps the selection column it will have, so no header or cell moves when they arrive.
   * The host gives it only while the rows load or are being read again, and only from what the page offered; a page that offered none draws no column.
   */
  readonly selectionHint?: readonly OfferedAction[] | undefined;
  /** Host-only: `data-*` of the table's region, for what marks a place on it (the overlay of the places plugins extend). */
  readonly tableData?: Readonly<Record<`data-${string}`, string | undefined>> | undefined;
  /** Host-only: which rows the table has mounted (`DataTableProps.onDrawnRows`). */
  readonly onDrawnRows?: ((keys: readonly string[]) => void) | undefined;
  /** The row a person activated (a click on it, or Enter on it with `rowKeys`), for a page that shows it elsewhere, such as a panel beside the list. Without `rowKeys` rows are no Tab stop, so a page that gives this has a control in the row for the keyboard. */
  readonly onRowActivate?: ((row: TRow) => void) | undefined;
  /** The rows take the focus, and Enter on one activates it (`DataTableProps.rowKeys`). */
  readonly rowKeys?: true | undefined;
  /** The key of the row that is shown beside the list (`ListPageViewV1.current`). */
  readonly current?: string | undefined;
  /** Host-only: the ready row and its key from a table focus or press. The host owns the lifetime of this evidence. */
  readonly onRowFocus?: NonNullable<DataViewProps<TRow>['table']>['onRowFocus'];
  /**
   * Host-only: told what is selected when the selection, or the rows it is read from, change, and once when the list is drawn (nothing selected). It is not told when the list goes: a page that is hidden keeps its selection, and the host clears what it holds when
   * it draws no list for the page. What it is given is valid for the call.
   */
  readonly onSelected?: ((selected: SelectedRows<TRow>) => void) | undefined;
};

type ListShellProps<TRow> = ListMenus<TRow> & {
  /** The connection that the title names: its tile stands in place of the definition's. */
  readonly identity?: IdentityRef | undefined;
  /** The tab's applied view, sort and scroll. Drafts and results are never written to it. */
  readonly memory?: PageMemory | undefined;
  /**
   * Host-only: where the person's choices of columns for this list are kept (`columnLayout/`): its owner's store and the scope the list is filed under. The table draws the layout the store holds for the scope and reports the
   * person's changes to it, and the toolbar lane keeps a seat for the Columns command in every state. Absent: the table draws the columns the definition declares, offers no way to change them, and the lane has no seat.
   */
  readonly columnLayout?: ColumnLayoutBinding | undefined;
  /** Host-only: the columns that count what each row is linked to (`linkedColumns.ts`). Absent: the list offers none. */
  readonly linked?: LinkedColumns<TRow> | undefined;
  /** The figures the hook says the rows add up to (`ListPageViewV1.summary`): drawn under the page header once the source has rows to sum up (`summaryCoverage.ts`). */
  readonly summary?: ListSummaryV1 | undefined;
  /** The commands the hook has now (`ListPageViewV1.commands`): over the definition's, member by member. */
  readonly viewCommands?: ListPageViewV1<TRow>['commands'];
  /** What the page draws between the header and the figures (`ListPageViewV1.lead`). */
  readonly pluginLead?: ReactNode;
  /** What stands beside the list, at its end (`ListPageViewV1.panel`). */
  readonly panel?: ListPageViewV1<TRow>['panel'];
  /** Host-only adapter for actions on selected rows and their optional row menu counterparts. */
  readonly selection?: ListSelectionOptions<TRow> | undefined;
  /** Keep the frame mounted even without authority. The host checks deletion against visible, ready rows, not the menu's source rows. */
  readonly withMenus?:
    | ((
        rows: readonly TRow[] | undefined,
        draw: (
          menus: ListMenus<TRow> & { readonly commands?: ListPageDefinition<TRow>['commands'] },
        ) => ReactElement,
        scope: string | undefined,
        visibleRows: readonly TRow[] | undefined,
        verifyFilter: (() => boolean) | undefined,
        /** The rows on screen that may be out of date (`rows` is then absent): their menus keep their items, and nothing is done to them. */
        held: readonly TRow[] | undefined,
      ) => ReactElement)
    | undefined;
};

/** The batch of a row that may be out of date: it names the row, and nothing comes of it. */
const unusable = <TRow,>(row: TRow, key: string): ListSelectionBatch<TRow> => ({
  rows: [row],
  rowKeys: [key],
  current: () => undefined,
  watch: () => () => undefined,
  witnessFor: () => undefined,
  capturedFor: () => undefined,
  clear: () => undefined,
});

/** Whether two identities are of different objects: one that is missing says nothing. */
const differ = (was: unknown, is: unknown) => was !== undefined && is !== undefined && was !== is;

const noSubscription = () => () => undefined;

/** The summary under the page header, when the hook answered one with something to draw and the source has rows to sum up; nothing otherwise, so the header is what it was. */
function summaryLead(
  summary: ListSummaryV1 | undefined,
  definition: Pick<ListPageDefinition<unknown>, 'title' | 'nouns'>,
  coverage: SummaryCoverage,
  loaded: number,
): ReactNode {
  return coverage === 'hidden' || !hasSummary(summary) ? undefined : (
    <ListSummary
      summary={summary}
      title={definition.title}
      nouns={definition.nouns}
      coverage={coverage}
      loaded={loaded}
    />
  );
}

/** Where the focus goes when a selection that held it ends: the toolbar's search, else the list's own region. */
function focusList(from: Element) {
  const view = from.closest('[data-ov-view]');
  if (view && !focusEntry(view)) {
    focusRows(view);
  }
}

function focusRows(view: Element | null) {
  view?.querySelector<HTMLElement>('[role="region"]')?.focus({ preventScroll: true });
}

type SelectionAuthority = {
  readonly scope: Record<string, unknown>;
  readonly ready: boolean;
  readonly verifyFilter: (() => boolean) | undefined;
};

function selectionAllowed(
  authority: SelectionAuthority | undefined,
  scope: Record<string, unknown> | undefined,
): boolean {
  return (
    authority !== undefined &&
    authority.scope === scope &&
    authority.ready &&
    authority.verifyFilter?.() !== false
  );
}

function guardBatch<TRow>(
  batch: ListSelectionBatch<TRow>,
  authority: RefObject<SelectionAuthority | undefined>,
  scope: Record<string, unknown> | undefined,
): ListSelectionBatch<TRow> {
  if (authority.current?.verifyFilter === undefined) {
    return batch;
  }

  const { current } = batch;
  return {
    ...batch,
    current: () => (selectionAllowed(authority.current, scope) ? current() : undefined),
  };
}

type SearchListProps<TRow> = ListShellProps<TRow> & {
  readonly kind?: 'list' | undefined;
  /** A stand-in for another page has no searchable collection of its own. */
  readonly searchable?: boolean;
  readonly definition: ListPageDefinition<TRow>;
  readonly source: ListSource<TRow>;
};

type FilterListProps<TRow> = ListShellProps<TRow> & {
  readonly kind: 'filter-list';
  readonly definition: ListFilterDefinition<TRow>;
  readonly source: ListFilterSource<TRow>;
  /** The host's owner/page identity, independent of the source's acquisition context. */
  readonly ownerKey?: string | undefined;
  /** What the page's route asks the list to show (`askedListFilter`): applied once for a visit, as a filter the person sees and can clear. */
  readonly asked?: string | undefined;
};

export type ListPageProps<TRow> = SearchListProps<TRow> | FilterListProps<TRow>;

const RowButtonsSeat = lazy(async () => import('./RowButtonsSeat')) as <TRow>(
  props: RowButtonsSeatProps<TRow>,
) => ReactElement | null;
const NO_ITEMS: readonly MenuItem[] = [];
const NO_SELECTED: ReadonlySet<string> = new Set();
const PENDING_SCOPE = 'pending';
const PENDING_PUBLICATION = {
  rows: [] as readonly never[],
  filtering: {
    contextKey: PENDING_SCOPE,
    received: 'none',
    enumeration: 'unknown',
    access: 'readable',
  },
} as const;
const NO_COMMIT = (): undefined => undefined;
/** One frame of a 60 Hz screen (ms). */
const FRAME_MS = 16;
const LOADING: DataViewState = { kind: 'loading' };
const NO_ROWS: readonly never[] = [];
const NO_PINS: readonly string[] = [];
type Footer = Pick<CollectionFooterProps, 'shown' | 'total' | 'status' | 'withoutCount'>;
const HIDDEN_COUNT: Footer = { shown: 0, total: { kind: 'unknown' }, withoutCount: true };
/** The seat of the Columns command at the end of the toolbar lane: it is there in every state of the list (loading, a refusal, a failure included), so the lane does not move when the list does. The command takes it (`ColumnsSeat.tsx`). */
// What ends the toolbar lane: the switch of the list's views and the Columns command, each drawn where its context offers it.
const LANE_END = (
  <>
    <ListViewSwitch />
    <ColumnsSeat />
  </>
);

/** Both list kinds share the header, table, sort, scroll, menus and selection. Only their view controls differ. */
export function ListPage<TRow>({ panel, ...props }: ListPageProps<TRow>) {
  return (
    <Beside name="list panel" panel={readPanel(panel)}>
      {props.kind === 'filter-list' ? <FilterList {...props} /> : <SearchList {...props} />}
    </Beside>
  );
}

const outOfDate = (title: string): string =>
  `${title} may be out of date. Showing the last results received. Refresh to update.`;

function SearchList<TRow>({
  definition,
  source,
  memory,
  summary,
  searchable = true,
  ...shell
}: SearchListProps<TRow>) {
  const [opened] = useState(() => memory?.read());
  const search = useSearchDraft(SEARCH_DELAY_MS, {
    initial: keptSearch(opened),
    onApply: (query) => {
      memory?.write(keepSearch(memory.read(), query));
    },
  });
  const text = normalizeSearch(search.query);
  const view = useMemo(() => deriveListView(definition, source, text), [definition, source, text]);

  const showAll = () => {
    search.clear();
  };

  const clear = (event: MouseEvent<HTMLButtonElement>) => {
    showAll();
    focusList(event.currentTarget);
  };

  // A read that failed beside its rows leaves them as the last that was read: the page says so, and nothing is done to them until a read answers.
  const old = source.state.kind === 'failed' && source.rows.length > 0;

  return (
    <ListLayout
      {...shell}
      definition={definition}
      source={source}
      memory={memory}
      opened={opened}
      rows={view.rows}
      actionRows={old ? undefined : source.rows}
      state={view.state}
      stale={old ? { label: outOfDate(definition.title) } : undefined}
      staleReply={old}
      footer={
        old && view.footer !== undefined
          ? { ...view.footer, status: { text: 'Load failed' } }
          : view.footer
      }
      lead={summaryLead(summary, definition, listSummaryCoverage(source), source.rows.length)}
      settled={source.complete && source.state.kind === 'ready'}
      appliedText={text}
      onShowAll={showAll}
      toolbar={
        searchable ? (
          <>
            <SearchField
              label={`Search ${definition.title}`}
              value={search.draft}
              onValueChange={search.change}
              onSubmit={search.flush}
            />
            {view.active ? (
              <Button variant="ghost" size="compact" icon="close" onClick={clear}>
                Clear filters
              </Button>
            ) : null}
          </>
        ) : undefined
      }
    />
  );
}

function FilterList<TRow>({
  kind: _kind,
  definition,
  source,
  ownerKey,
  memory,
  asked,
  summary,
  ...shell
}: FilterListProps<TRow>) {
  const [opened] = useState(() => memory?.read());
  const [remembered, setRemembered] = useState(opened);
  const [customPins, setCustomPins] = useState<readonly string[] | undefined>(() => {
    const kept: unknown = isPlainObject(opened) ? opened.listFilterPins : undefined;
    return Array.isArray(kept) && kept.every((id: unknown): id is string => typeof id === 'string')
      ? kept
      : undefined;
  });
  const [recoveryProblem, setRecoveryProblem] = useState<string>();
  // The footer says the rows kept are read again only for a read that has run for the pending delay, and for the minimum after: a revalidation that is quick draws nothing.
  const refreshingWord = usePendingVisible(source.refreshing);
  const { rows } = source;
  const { access, received, enumeration, contextKey } = source.filtering;
  const publication = useMemo(
    () => ({ rows, filtering: { access, received, enumeration, contextKey } }),
    [rows, access, received, enumeration, contextKey],
  );
  // In-progress resolution may publish a provisional key. Bind memory only after a reply was received.
  const replied = received === 'page' || received === 'snapshot';
  // The rows a page may act on are the readable ones. A stale reply's last rows stay on screen without actions, under the scope they were received in, until a readable reply replaces them. An empty reply is kept as well, as the empty state with the mark: a skeleton in
  // its place would be a page that nothing can be asked of while the source opens again.
  const readable = access === 'readable' && replied;
  const retained = access === 'stale' && replied;
  const scope = useMemo(
    () => (readable || retained ? JSON.stringify([ownerKey, contextKey]) : undefined),
    [readable, retained, ownerKey, contextKey],
  );
  // A person's filter is of this list in its connection, which `ownerKey` names, and another choice of what is read of it is the same list: it is held under that name. The source's key says what is read
  // now, and binds what may be done with the rows.
  const holder = scope === undefined ? undefined : (ownerKey ?? 'list');
  const [rejectedAuthority, setRejectedAuthority] = useState<{
    readonly scope: string;
    readonly reason: 'context' | 'incompatible';
  }>();
  const catalog = definition.filters;
  const pinned = useMemo(
    () =>
      customPins === undefined
        ? (catalog.pinned ?? (catalog.primary === undefined ? NO_PINS : [catalog.primary]))
        : customPins.filter(
            (id, index) =>
              customPins.indexOf(id) === index && catalog.fields.some((field) => field.id === id),
          ),
    [catalog, customPins],
  );
  // What the route asks the list to show is taken as soon as the rows have a scope to hold a filter in.
  const taken = takenFilter(remembered, asked, catalog, holder);
  if (taken !== undefined) {
    setRemembered(taken);
  }

  useLayoutEffect(() => {
    keepTaken(memory, remembered, asked);
  }, [asked, memory, remembered]);
  const restored = useMemo(
    () => (holder === undefined ? undefined : restoreListFilterMemory(remembered, catalog, holder)),
    [remembered, catalog, holder],
  );
  const authorityRefusal =
    rejectedAuthority !== undefined && rejectedAuthority.scope === scope
      ? rejectedAuthority.reason
      : undefined;
  const refusal =
    authorityRefusal ?? (restored?.kind === 'unavailable' ? restored.reason : undefined);
  const query = restored?.kind === 'ready' ? restored.query : undefined;
  const clauses = query?.clauses;
  const selectable = shell.selection !== undefined;
  const appliedFilter = useMemo(
    () => (clauses === undefined || clauses.length === 0 ? null : JSON.stringify(clauses)),
    [clauses],
  );
  const plan = useMemo(
    () => (query === undefined ? undefined : compileListFilter(definition, query)),
    [definition, query],
  );
  const pendingPlan = useMemo(() => compileListFilter(definition, EMPTY_LIST_FILTER), [definition]);
  // The toolbar keeps one seat while the list loads and across a gap in which it has no scope (a source that opens again publishes another key when it has rows), so its focus and what was typed survive; a scope that
  // changes with no gap is another list's, and takes a new seat.
  const [toolbarSeat, setToolbarSeat] = useState<{
    readonly scope: string | undefined;
    readonly n: number;
  }>({ scope: undefined, n: 0 });
  if (scope !== toolbarSeat.scope) {
    setToolbarSeat({
      scope,
      n: scope !== undefined && toolbarSeat.scope !== undefined ? toolbarSeat.n + 1 : toolbarSeat.n,
    });
  }

  const toolbarKey = toolbarSeat.n;
  // Matching revalidates the accepted plan's key policy on each publication before reading rows.
  const match = useMemo(
    () => (plan === undefined ? undefined : matchListFilter(publication, plan)),
    [publication, plan],
  );
  const [hintFault, setHintFault] = useState<ListFilterHintFault<TRow>>();
  const activeHintFault =
    hintFault?.source === publication && hintFault.plan === plan ? hintFault : undefined;
  if (hintFault !== undefined && activeHintFault === undefined) {
    setHintFault(undefined);
  }

  // A write guard can observe a revocation after the last publication's projection fault.
  const faultDetail = activeHintFault ?? match;
  const fault = faultDetail?.fault;
  const faultKey = faultDetail?.faultKey;
  const faultField =
    fault === undefined || fault === '' ? undefined : catalog.fields.find(({ id }) => id === fault);
  const faultMode =
    faultKey !== undefined && faultField?.kind === 'keyed'
      ? allowedKeyMode(faultField, faultKey)
      : undefined;
  const keyRevoked =
    activeHintFault?.authorityRevoked === true ||
    (faultKey !== undefined &&
      (faultMode === undefined ||
        (faultMode === 'presence' &&
          query?.clauses.some(
            (clause) =>
              clause.field === fault &&
              'key' in clause &&
              clause.key === faultKey &&
              clause.op === 'oneOf',
          ) === true)));
  const revokedClauses = keyRevoked
    ? query?.clauses.filter((clause) => {
        if (!('key' in clause)) {
          return false;
        }

        if (clause.field === fault && clause.key === faultKey) {
          return true;
        }

        const field = catalog.fields.find(({ id }) => id === clause.field);
        const mode = field?.kind === 'keyed' ? allowedKeyMode(field, clause.key) : undefined;
        return mode === undefined || (mode === 'presence' && clause.op === 'oneOf');
      })
    : undefined;
  const severalRevoked = (revokedClauses?.length ?? 0) > 1;
  const faultKeyLabel =
    !keyRevoked && faultKey !== undefined && faultField !== undefined
      ? listFilterValueLabel(faultField, faultKey)
      : undefined;
  const faultReason =
    fault === undefined
      ? undefined
      : fault === ''
        ? 'This list cannot apply the search. Clear the search to continue.'
        : severalRevoked
          ? 'Some applied filters are no longer available. Remove them to continue.'
          : keyRevoked
            ? 'An applied filter is no longer available. Remove it to continue.'
            : `This list cannot apply the ${faultField?.label ?? fault} filter${faultKeyLabel === undefined ? '' : ` for “${faultKeyLabel}”`}. Remove it to continue.`;

  const save = (result: ListFilterMemoryChange) => {
    if (result.kind === 'rejected') {
      return result.reason === 'limit'
        ? 'Filter limit reached. Shorten the search or remove filter values.'
        : 'This filter value cannot be applied.';
    }

    memory?.write(result.value);
    setRemembered(result.value);
    setRejectedAuthority(undefined);
    return undefined;
  };

  const verifyAuthority = (held: unknown, context: string): boolean => {
    const accepted = restoreListFilterMemory(held, catalog, context);
    if (accepted.kind === 'ready') {
      return true;
    }

    // Previously accepted operands can lose key authority. Use the in-force plan
    // to offer targeted, unnamed recovery without reading any rows.
    if (accepted.reason === 'incompatible' && plan !== undefined) {
      for (const slot of plan.clauses) {
        if (slot.key === undefined) {
          continue;
        }

        const mode = allowedKeyMode(slot.field, slot.key);
        if (mode === undefined || (mode === 'presence' && slot.op === 'oneOf')) {
          setHintFault({
            source: publication,
            plan,
            fault: slot.field.id,
            faultKey: slot.key,
            authorityRevoked: true,
          });
          return false;
        }
      }
    }

    setRejectedAuthority({ scope: scope ?? context, reason: accepted.reason });
    return false;
  };

  // Read at the point of a write to preserve sort, scroll and other members changed since mount.
  const commit =
    holder === undefined
      ? undefined
      : (next: AppliedListFilter) => {
          const current = memory === undefined ? remembered : memory.read();
          const result = prepareListFilterMemory(current, catalog, holder, next);
          if (result.kind === 'rejected' && result.reason === 'invalid') {
            verifyAuthority(current, holder);
          }

          return save(result);
        };

  const pin = (ids: readonly string[]) => {
    if (pinned.length === ids.length && pinned.every((id, index) => id === ids[index])) {
      return undefined;
    }

    const current = memory === undefined ? remembered : memory.read();
    if (holder === undefined || !verifyAuthority(current, holder)) {
      return 'Some saved filters are no longer available.';
    }

    if (memory !== undefined) {
      const value = { ...(isPlainObject(current) ? current : undefined), listFilterPins: ids };
      try {
        if (!fitsUtf8(JSON.stringify(value), LIMITS.pageStateBytes)) {
          return 'Pin changes do not fit in this page’s saved state.';
        }
      } catch {
        return 'This toolbar layout cannot be saved.';
      }

      memory.write(value);
    }

    setCustomPins(ids);
    return undefined;
  };

  let state: DataViewState;
  let footer: Footer | undefined;
  const failure = source.state.kind === 'failed' ? source.state : undefined;
  if (access === 'denied') {
    state = {
      kind: 'error',
      title: `Access to ${definition.title} denied`,
      message: failure?.message,
    };
  } else if (
    (access === 'unavailable' && source.state.kind !== 'loading') ||
    ((received === 'none' || (access === 'stale' && rows.length === 0)) && failure !== undefined)
  ) {
    // Rows that are not there leave the failure as the page's body, and a stale source with none and no failure is only loading: its rows are on their way, and a page that has some keeps them (below).
    state = { kind: 'error', message: failure?.message, onRetry: failure?.retry };
  } else if (refusal !== undefined) {
    state = {
      kind: 'error',
      title: 'Unavailable filter',
      message:
        recoveryProblem ??
        (refusal === 'context'
          ? 'Saved filters belong to a different data scope.'
          : authorityRefusal !== undefined
            ? 'Some saved filters are no longer available.'
            : 'This plugin version cannot apply the saved filters.'),
      action: {
        label: 'Clear saved filters',
        onSelect: () => {
          setRecoveryProblem(
            save(clearListFilterMemory(memory === undefined ? remembered : memory.read())),
          );
        },
      },
    };
  } else if (match === undefined || query === undefined || commit === undefined) {
    state = { kind: 'loading' };
  } else if (fault !== undefined) {
    state = {
      kind: 'error',
      title: 'Unavailable filter',
      message: recoveryProblem ?? faultReason,
      action:
        faultField === undefined
          ? undefined
          : {
              label: severalRevoked
                ? 'Remove unavailable filter keys'
                : faultKey === undefined
                  ? `Remove ${faultField.label} filter`
                  : faultKeyLabel === undefined
                    ? `Remove unavailable key from ${faultField.label}`
                    : `Remove key “${faultKeyLabel}” from ${faultField.label}`,
              onSelect: () => {
                const clauses = query.clauses.filter((clause) =>
                  revokedClauses === undefined
                    ? clause.field !== faultField.id ||
                      (faultKey !== undefined && (!('key' in clause) || clause.key !== faultKey))
                    : !revokedClauses.includes(clause),
                );
                setRecoveryProblem(commit({ ...query, clauses }));
              },
            },
    };
  } else {
    const partial = match.coverage !== 'complete';
    if (rows.length === 0) {
      state = partial
        ? { kind: 'empty', title: `No ${definition.title} loaded in the selected scope yet` }
        : { kind: 'empty' };
    } else if (match.rows.length === 0) {
      state = match.unavailable
        ? {
            kind: 'no-match',
            title: `No matches could be confirmed among loaded ${definition.title}`,
          }
        : partial
          ? { kind: 'no-match', title: `No matches among loaded ${definition.title}` }
          : { kind: 'no-match' };
    } else {
      state = { kind: 'ready' };
    }

    footer = {
      shown: match.rows.length,
      total:
        partial || match.unavailable
          ? { kind: 'unknown', loaded: rows.length }
          : { kind: 'exact', value: rows.length },
      // Rows kept beside a failure say `Load failed` (slice 1a, the states table of 1.4); the footer has no action to retry with, so Refresh is the retry, and uses the source's own when it has one.
      status: match.unavailable
        ? { text: 'Some loaded rows could not be checked against the applied filters.' }
        : failure !== undefined
          ? { text: 'Load failed' }
          : refreshingWord
            ? { text: 'Refreshing…', busy: true }
            : undefined,
    };
  }

  // What is drawn and what may be acted on differ in a stale reply: it keeps its last rows on screen, and nothing may be done to them.
  const shown =
    (readable || retained) && match !== undefined && fault === undefined && refusal === undefined
      ? match.rows
      : undefined;
  const actionRows = readable ? shown : undefined;
  // Said only while the filters narrow the list: the footer has the total.
  const resultSummary =
    shown === undefined || shown.length === rows.length
      ? undefined
      : `${String(shown.length)} of ${String(rows.length)}${match?.coverage !== 'complete' || match.unavailable ? ' loaded' : ''}`;
  // The mark is for rows that are on screen, none of them for an empty reply. With nothing to keep, or beside a failure that is the page's body, there is nothing out of date to point at: the page says so itself.
  const stale =
    access === 'stale' && shown !== undefined && state.kind !== 'error'
      ? { label: outOfDate(definition.title) }
      : undefined;
  const list = (
    <ListLayout
      {...shell}
      definition={definition}
      catalog={catalog}
      source={source}
      memory={memory}
      opened={opened}
      rows={shown ?? NO_ROWS}
      actionRows={actionRows}
      state={state}
      footer={footer}
      stale={stale}
      lead={summaryLead(summary, definition, filterListSummaryCoverage(source), source.rows.length)}
      settled={actionRows !== undefined && match?.coverage === 'complete'}
      compact
      staleReply={access === 'stale'}
      firstPage={received === 'page'}
      scope={scope}
      appliedText={plan?.text ?? ''}
      appliedFilter={appliedFilter}
      onShowAll={
        commit === undefined
          ? undefined
          : () => {
              // The toolbar holds the draft of its search: it starts again from what is applied.
              if (commit(EMPTY_LIST_FILTER) === undefined) {
                setToolbarSeat((seat) => ({ ...seat, n: seat.n + 1 }));
              }
            }
      }
      verifyFilter={
        holder === undefined ||
        actionRows === undefined ||
        (!selectable && shell.withMenus === undefined)
          ? undefined
          : () => verifyAuthority(memory === undefined ? remembered : memory.read(), holder)
      }
      refreshAvailability={
        access === 'denied'
          ? 'denied'
          : refusal !== undefined
            ? 'blocked'
            : failure?.retry !== undefined || access === 'readable' || access === 'stale'
              ? 'allowed'
              : 'unavailable'
      }
      toolbar={
        refusal !== undefined ||
        keyRevoked ||
        (scope !== undefined &&
          (query === undefined || plan === undefined || commit === undefined)) ||
        (scope === undefined && state.kind !== 'loading') ? undefined : (
          // One toolbar from the first frame: while the list loads it holds the lane with nothing to apply yet (the kit gives it its pending state from the view), and the same element, with its focus and draft, goes on when the rows arrive.
          <FilterListToolbar
            key={toolbarKey}
            contextKey={scope ?? PENDING_SCOPE}
            title={definition.title}
            catalog={catalog}
            publication={scope === undefined ? PENDING_PUBLICATION : publication}
            applied={query ?? EMPTY_LIST_FILTER}
            plan={plan ?? pendingPlan}
            faultReason={faultReason}
            pending={scope === undefined}
            summary={resultSummary}
            onActiveHintFault={setHintFault}
            commit={commit ?? NO_COMMIT}
            pinned={pinned}
            pin={pin}
            end={
              shell.columnLayout === undefined && listViews(definition) === undefined
                ? undefined
                : LANE_END
            }
          />
        )
      }
    />
  );
  return (
    <FilterDock memory={memory} opened={opened}>
      {list}
    </FilterDock>
  );
}

type CollectionProps<TRow> = ListMenus<TRow> & {
  readonly identity?: IdentityRef | undefined;
  readonly definition: ListPageDefinition<TRow>;
  readonly state: DataViewState;
  readonly rows: readonly TRow[];
  readonly actionRows?: readonly TRow[] | undefined;
  /** Every row that was read, of which `rows` are those the search and the filters leave. */
  readonly allRows?: readonly TRow[] | undefined;
  readonly scope?: string | undefined;
  /** Access to the rows is refused: what was selected of them ends. */
  readonly revoked?: boolean;
  /** Drops the search and the filters. */
  readonly onShowAll?: (() => void) | undefined;
  readonly selection?: ListSelectionOptions<TRow> | undefined;
  readonly appliedText?: string;
  readonly appliedFilter?: string | null;
  readonly ready?: boolean;
  readonly settled?: boolean;
  readonly verifyFilter?: (() => boolean) | undefined;
  readonly commands?: PageHeaderCommands | undefined;
  readonly sort?: DataTableSort | undefined;
  readonly onSortChange?: ((next: DataTableSort) => void) | undefined;
  /** The columns the table declares: the definition's, and the field columns the person's layout names (`fieldColumns.ts`). */
  readonly columns: ReadonlyArray<DataTableColumn<TRow>>;
  /** What the person chose for the table's columns, and what the table calls when they change it (`useColumnLayout`). Absent: the columns as declared. */
  readonly layout?: DataTableLayout | undefined;
  readonly onLayoutChange?: ((next: DataTableLayout) => void) | undefined;
  /** The seat of the Columns command at the end of the toolbar lane, drawn in every state. Absent: the list has no choices of columns to make. */
  readonly columnsSlot?: ReactNode;
  readonly operation?: PageHeaderProps['operation'];
  readonly toolbar?: ReactNode;
  /**
   * The rows on screen may be out of date: the header says so with the kit's indicator once that has lasted `STALE_GRACE_MS`, and the rows stay. From the first moment nothing may be done to them, and nothing the page drew for them leaves: the selection column,
   * the header's commands and the page's own row menu stay where they are, unavailable for the label, which says what to do. The selection stays, counted, until the rows are current again.
   */
  readonly stale?: PageHeaderProps['stale'];
  readonly footer?: Footer | undefined;
  readonly compact?: boolean;
  /** What stands under the page header and over the toolbar: the list's summary. Absent: the header alone. */
  readonly lead?: ReactNode;
  readonly diagnostics?: ReactNode;
  readonly shownAs?: ListView | undefined;
  readonly pluginLead?: ReactNode;
  /** What of the list the person may not read, in words. */
  readonly refused?: string | undefined;
};

/** Do not mount a plugin list hook to recover from saved state that its definition cannot apply. */
export function ListStatusPage<TRow>({
  definition,
  state,
}: Pick<CollectionProps<TRow>, 'definition' | 'state'>) {
  return (
    <ListCollection
      definition={definition}
      columns={definition.columns}
      rows={NO_ROWS}
      state={state}
    />
  );
}

type ListLayoutProps<TRow> = ListShellProps<TRow> &
  Omit<
    CollectionProps<TRow>,
    | 'allRows'
    | 'commands'
    | 'operation'
    | 'sort'
    | 'onSortChange'
    | 'ready'
    | 'settled'
    | 'columns'
    | 'layout'
    | 'onLayoutChange'
    | 'columnsSlot'
  > & {
    /** The filter catalog of a filter list: each key of its keyed fields can be a column of the table (`fieldColumns.ts`). Absent for a list with none. */
    readonly catalog?: ListFilterCatalog<TRow> | undefined;
    readonly opened: unknown;
    readonly source: ListSource<TRow>;
    readonly settled: boolean;
    readonly refreshAvailability?: 'allowed' | 'unavailable' | 'denied' | 'blocked';
    /** The reply the page draws is stale, with rows kept or none (an empty state, a skeleton, a failure): Refresh is how the person asks again, and only their own refresh under way holds it, whatever the source reports (`refreshing`, loading). */
    readonly staleReply?: boolean;
    /** The rows are the first of a snapshot that is still read: they are listed, and none can be selected yet. */
    readonly firstPage?: boolean;
  };

function ListLayout<TRow>({
  definition,
  catalog,
  source,
  memory,
  opened,
  scope,
  refreshAvailability = 'allowed',
  staleReply = false,
  firstPage = false,
  verifyFilter,
  withMenus,
  columnLayout,
  linked,
  viewCommands,
  ...given
}: ListLayoutProps<TRow>) {
  // A skeleton that has begun to show stays for its fade, so rows that come just after it do not make it blink: until then the list is one that loads, for the table, its scroll and what may be done to its rows.
  // It has begun when a frame was painted with it, one after the delay: rows that come with the end of the delay were waited for long enough, and are drawn at once.
  const skeleton = usePendingVisible(given.state.kind === 'loading', {
    delayMs: PENDING_DELAY_MS + FRAME_MS,
    minVisibleMs: PENDING_FADE_MS - FRAME_MS,
  });
  const { settled, actionRows, ...collection }: typeof given =
    skeleton && given.state.kind !== 'loading'
      ? { ...given, state: LOADING, settled: false, actionRows: undefined }
      : given;
  // The person's layout for this list's scope: the page is drawn again only when THAT scope's content changes. It decides which columns are drawn, and so which sort can be in force.
  const { layout, onLayoutChange, names } = useColumnLayout(columnLayout);
  const declared = useMemo(
    () => pageCommands(definition.commands, viewCommands),
    [definition.commands, viewCommands],
  );
  // The columns the table declares are the page's own and the field columns the layout names (built from their ids: no key is listed for them, and none is for a patch of the rows). `fields.available` is the
  // Columns chooser's way to ask which keys the rows hold: one pass over the rows when it is called, never for a render.
  const fields = useFieldColumns(definition.columns, catalog, layout, source.rows);
  const [chosenSort, setChosenSort] = useState<DataTableSort | undefined>(() =>
    keptSort(fields.columns, opened),
  );
  // What the Columns command in the toolbar lane reads (it is drawn by the lane, which is made before the columns are known): the table's columns, the person's layout, and the keys the rows could offer, asked only when the command opens.
  const unreadable = useColumnLayoutUnreadable(columnLayout);
  const columns = useMemo(
    () => laneFirst(beforeCommands(fields.columns, linked?.columns(layout) ?? [])),
    [fields.columns, linked, layout],
  );
  const listed = useMemo(
    () => chooserColumns(columns, definition.columns, catalog),
    [columns, definition.columns, catalog],
  );
  const offered = fields.available;
  // The chooser lists an offered column once, however many times it is declared or offered.
  const available = useCallback(
    () => [
      ...offered().columns.map(({ id, key, group }) => ({ id, header: key, group })),
      ...(linked?.offered() ?? []),
    ],
    [offered, linked],
  );
  const seat = useMemo<ColumnsSeatState | undefined>(
    () =>
      columnLayout === undefined
        ? undefined
        : {
            columns: listed,
            layout,
            onLayoutChange,
            available,
            names,
            reason: onLayoutChange === undefined ? columnsReason(unreadable) : undefined,
          },
    [columnLayout, listed, layout, onLayoutChange, available, names, unreadable],
  );
  const views = useMemo(() => listViews(definition), [definition]);
  const [chosenView, setChosenView] = useState(() => keptListView(opened));
  const view =
    views?.options.find((option) => option.value === chosenView)?.value ?? views?.initial ?? 'flat';
  const viewChoice = useMemo(
    () =>
      views && {
        ...views,
        value: view,
        choose: (next: ListView) => {
          setChosenView(next);
          memory?.write(keepListView(memory.read(), next));
        },
      },
    [views, view, memory],
  );
  const page = useRef<HTMLDivElement>(null);
  // Rows on screen that nothing vouches for (a stale reply's last rows): the table is there, so the list restores its scroll and records it as it does for a readable one.
  const kept = collection.stale !== undefined;
  const asks = kept || staleReply;
  const availability =
    collection.compact === true
      ? actionRows === undefined && !kept
        ? 'suspended'
        : 'readable'
      : undefined;
  const scroll = useScrollMemory({
    root: page,
    memory,
    opened,
    label: definition.title,
    settled,
    availability,
  });
  // The sort the person chose stays in the page's state and memory while its column is hidden, and is in force again when the column is shown: only a column that is drawn can be the one the rows are sorted by.
  const sort = sortInForce(resolveColumns(columns, layout), chosenSort, definition.defaultSort);
  // The list's Refresh reads the linked columns again with the rows.
  const { refresh: readRows } = source;
  const refresh = useMemo(() => linked?.refreshing(readRows) ?? readRows, [linked, readRows]);
  const signIn = useContext(SignInContext);
  useReadAfterLogin(signIn, source.state, refresh);
  const standing = useContext(StandingContext);
  const confirmed = useCallback((asked: number) => confirmedFor(standing, asked), [standing]);
  const refused = refusedWords(definition.title, standing);
  const feedback = useRefreshFeedback({
    title: definition.title,
    refresh,
    // A list that is still stale when the felt time ends was not brought up to date: it is not acknowledged as updated.
    failed:
      source.state.kind === 'failed' ||
      collection.state.kind === 'error' ||
      availability === 'suspended' ||
      asks,
    stale: asks,
    // Rows that are out of date with no failure beside them are on their way.
    reading: source.refreshing || (asks && source.state.kind !== 'failed'),
    scope: refreshAvailability === 'denied' ? null : scope,
    acknowledge: definition.refreshNotice !== 'none',
    confirmed,
  });
  const failedRefresh = feedback.operation?.state === 'failed';
  const recovery =
    collection.compact === true && collection.state.kind === 'error'
      ? collection.state.onRetry
      : undefined;
  // Keep the native button focused during handoff. A list whose reply is stale, or that was refused, can always ask again, whatever it draws (rows kept, an empty state, a skeleton, the failure): only the person's own refresh under way holds the command, so that
  // being stale or refused, and what the source reports of it (`refreshing`, loading), is never a reason against the one command that ends it. A right given back is told to nobody, and nothing here asks again by itself.
  const disabledReason =
    (asks || refreshAvailability === 'denied'
      ? refreshReason(feedback.felt, false)
      : refreshReason(
          feedback.felt || source.refreshing,
          source.state.kind === 'loading' ||
            (collection.compact === true && collection.state.kind === 'loading'),
          signIn?.title,
        )) ??
    (refreshAvailability === 'blocked' || (refreshAvailability === 'unavailable' && !failedRefresh)
      ? 'Data is unavailable'
      : undefined);
  const showFeedback =
    refreshAvailability === 'allowed' ||
    (refreshAvailability !== 'blocked' && (feedback.felt || failedRefresh));
  const staleSaid = useStaleAnnouncement(collection.stale);
  const utility: PageHeaderCommands['utility'] = {
    id: 'refresh',
    label: `Refresh ${definition.title}`,
    icon: 'refresh',
    onSelect: () => {
      if (disabledReason === undefined) {
        (recovery ?? feedback.ask)();
      }
    },
    disabledReason,
  };
  let operation = showFeedback ? feedback.operation : null;
  // Structured lists use the same authority and recovery path for both header controls.
  if (
    collection.compact === true &&
    operation?.state === 'failed' &&
    (disabledReason !== undefined || recovery !== undefined)
  ) {
    const retry = operation.actions?.[0];
    if (retry !== undefined) {
      operation = {
        ...operation,
        actions: [{ ...retry, onSelect: utility.onSelect, disabledReason }],
      };
    }
  }

  const sortBy = (next: DataTableSort) => {
    setChosenSort(next);
    memory?.write(keepSort(memory.read(), next));
  };

  // Rows that are on screen and may be out of date are still handed to what makes their menus, which keep their items; nothing is done to them.
  const held = actionRows === undefined && kept ? collection.rows : undefined;
  const menuScope = actionRows === undefined && held === undefined ? undefined : scope;
  const visibleRows =
    actionRows !== undefined && source.state.kind === 'ready' && !source.refreshing
      ? collection.rows
      : undefined;
  const draw = (
    menus?: ListMenus<TRow> & { readonly commands?: ListPageDefinition<TRow>['commands'] },
  ) => (
    <ListCollection
      {...collection}
      {...menus}
      refused={refused}
      diagnostics={
        source.state.kind === 'failed' &&
        signIn?.title === undefined &&
        source.state.traceId !== undefined ? (
          <FailureTrace
            key={source.state.traceId}
            traceId={source.state.traceId}
            message={collection.state.kind === 'error' ? undefined : source.state.message}
          />
        ) : undefined
      }
      definition={definition}
      actionRows={actionRows}
      allRows={source.rows}
      scope={scope}
      ready={visibleRows !== undefined && !firstPage}
      settled={settled}
      revoked={refreshAvailability === 'denied'}
      verifyFilter={verifyFilter}
      commands={{
        ...(actionRows === undefined
          ? kept
            ? declared
            : undefined
          : menus === undefined
            ? declared
            : menus.commands),
        utility,
      }}
      operation={operation}
      sort={sort}
      onSortChange={sortBy}
      columns={columns}
      layout={layout}
      onLayoutChange={onLayoutChange}
      shownAs={view}
      columnsSlot={columnLayout === undefined && views === undefined ? undefined : LANE_END}
    />
  );
  return (
    <ListViewContext value={viewChoice}>
      <ColumnsSeatContext.Provider value={view === 'cards' ? undefined : seat}>
        <div
          className={styles.page}
          ref={page}
          onScrollCapture={availability === 'suspended' ? undefined : scroll.onScrollCapture}
          onPointerDownCapture={scroll.flush}
          onKeyDownCapture={scroll.flush}
        >
          {withMenus === undefined
            ? draw()
            : withMenus(actionRows, draw, menuScope, visibleRows, verifyFilter, held)}
          {linked?.follower}
          {/* Always mounted so assistive technology announces refresh updates, and the stale mark that appears. */}
          <span className={styles.live} role="status">
            {showFeedback && feedback.announcement !== '' ? feedback.announcement : staleSaid}
          </span>
        </div>
      </ColumnsSeatContext.Provider>
    </ListViewContext>
  );
}

function ListCollection<TRow>({
  definition,
  rows,
  actionRows,
  allRows = rows,
  scope,
  revoked,
  onShowAll,
  selection: options,
  appliedText = '',
  appliedFilter = null,
  ready = false,
  settled = false,
  verifyFilter,
  state,
  commands,
  operation,
  stale,
  sort,
  onSortChange,
  columns,
  layout,
  onLayoutChange,
  columnsSlot,
  toolbar,
  footer,
  compact,
  lead,
  refused,
  diagnostics,
  pluginLead,
  shownAs = 'flat',
  extendRowMenu,
  offeredRowButtons,
  extendMenu,
  menuRevision,
  tableData,
  onRowActivate,
  onRowFocus,
  rowKeys,
  current,
  onSelected,
  selectionHint,
  onCopyValue,
  opensRowsIn,
  onRowMenuNotice,
  rowIncarnation,
  rowMenusWait,
  onDrawnRows,
  identity,
}: CollectionProps<TRow>) {
  const { getRowKey } = definition;
  const signIn = useContext(SignInContext);
  const menuScope = actionRows === undefined && stale === undefined ? undefined : scope;
  const hasOptions = options !== undefined && actionRows !== undefined;
  const enabled = hasOptions && options.actions.length !== 0;
  // Rows that stay on screen because they may be out of date have no authority: nothing may be done to them, and nothing drawn for them leaves, so that the page does not move when authority goes and comes back. What the person could do stays
  // where it was, unavailable for the mark's label, which says what to do; what the host and the extensions would add is made from rows that may be acted on, and these may not.
  const heldReason = actionRows === undefined ? stale?.label : undefined;
  // Why a row's menu takes nothing: the rows may be out of date, or they are current and their connection is not yet the window's again.
  const menuReason =
    heldReason ?? (rowMenusWait === true ? 'Waiting for the connection.' : undefined);
  const grouped = useGroupedTable(
    rows,
    columns,
    getRowKey,
    shownAs === 'grouped' ? definition.groups?.by : undefined,
    appliedText === '' && appliedFilter === null
      ? undefined
      : JSON.stringify([appliedText, appliedFilter]),
  );
  const owner = revoked === true ? null : options?.owner;
  const hostScope = options?.scope;
  const getRowIdentity = options?.getRowIdentity;
  const getSelectionKey = options?.getSelectionKey;
  const capture = options?.capture;
  const rowItems = options?.rowItems;
  const rowItemsRevision = options?.rowItemsRevision;
  // The row menu is asked for again, and an open one is dismissed, when its scope or what the host draws into it changes.
  const madeRevision = useMemo(
    () => (rowItemsRevision === undefined ? menuScope : { menuScope, rowItemsRevision }),
    [menuScope, rowItemsRevision],
  );
  // Rows that come back from being out of date may be read under a new name: an open menu is not dismissed for that. It is made anew of them, and closes where its row or its object is gone.
  const outage = menuReason !== undefined;
  const [followed, follow] = useState({ made: madeRevision, revision: madeRevision, outage });
  if (followed.made !== madeRevision || followed.outage !== outage) {
    follow({
      made: madeRevision,
      revision: outage || followed.outage ? followed.revision : madeRevision,
      outage,
    });
  }

  const rowMenuRevision = followed.revision;
  // A return to an earlier query or readable scope must not revive a row action captured there.
  const selectionScope = useMemo(
    () => (hasOptions ? { scope, hostScope, text: appliedText, filter: appliedFilter } : undefined),
    [hasOptions, scope, hostScope, appliedText, appliedFilter],
  );
  const selectionRows = useMemo(
    () => (hasOptions ? { rows, all: allRows, rowsKey: Symbol() } : undefined),
    [hasOptions, rows, allRows],
  );
  const view = useMemo(
    () => JSON.stringify([hostScope, appliedText, appliedFilter]),
    [hostScope, appliedText, appliedFilter],
  );
  const read = useMemo(() => JSON.stringify([hostScope]), [hostScope]);
  const live = useMemo(
    () =>
      selectionRows === undefined || selectionScope === undefined
        ? undefined
        : {
            ...selectionRows,
            scope: selectionScope,
            text: selectionScope.text,
            filter: selectionScope.filter,
            owner: options?.owner,
            view,
            read,
            enabled,
            ready,
            settled: ready && settled,
            getRowKey,
            getRowIdentity,
            getSelectionKey,
            capture,
          },
    [
      selectionRows,
      selectionScope,
      options?.owner,
      view,
      read,
      enabled,
      ready,
      settled,
      getRowKey,
      getRowIdentity,
      getSelectionKey,
      capture,
    ],
  );
  const selected = useListSelection(live, verifyFilter, owner);
  // What is selected keeps its bar while the rows are read again.
  const drawn =
    options !== undefined &&
    options.actions.length !== 0 &&
    (hasOptions || heldReason !== undefined || selected.count > 0);
  const { count: selectedCount, checkedRows } = selected;
  // The host is told after the commit that the selection or its rows changed in: what it holds is the selection the person sees, and whether its rows may be acted on (`ready`, as the menus' rows are). The rows are read lazily, from where the selection knows them.
  useLayoutEffect(() => {
    onSelected?.({ count: selectedCount, ready, rows: checkedRows() });
  }, [onSelected, selectedCount, ready, checkedRows]);

  const authority = useRef<SelectionAuthority | undefined>(undefined);
  useLayoutEffect(() => {
    authority.current =
      selectionScope === undefined ? undefined : { scope: selectionScope, ready, verifyFilter };
    return () => {
      authority.current = undefined;
    };
  }, [selectionScope, ready, verifyFilter]);
  const canSelect = () => selectionAllowed(authority.current, selectionScope);
  const takeBatch = () => {
    if (!canSelect()) {
      return undefined;
    }

    const batch = selected.batch();
    return batch === undefined ? undefined : guardBatch(batch, authority, selectionScope);
  };

  const hiddenReason =
    selected.hidden === 0
      ? undefined
      : `${String(selected.hidden)} of ${String(selected.count)} not shown`;
  const selectionReason =
    heldReason ??
    (!ready
      ? 'Wait for the list to finish loading.'
      : (hiddenReason ??
        (selected.unavailable
          ? 'Some selected rows have changed. Clear selection and select them again.'
          : undefined)));
  // A long reason goes in the footer lane (ellipsised), not in a command face, so making a selection does not take height from the table.
  const overLimit = options?.actions.find(
    (action) =>
      action.disabledReason === undefined &&
      action.limit !== undefined &&
      selected.count > action.limit.max,
  );
  // The lane has one sentence, and actions have limits of their own: it names the one it is of.
  const selectionStatus =
    selected.count === 0
      ? undefined
      : (selectionReason ??
        (overLimit?.limit
          ? `${overLimit.label}: ${overLimit.limit.reason}`
          : selected.captureReason));
  // What the person calls a row: the checkbox of the row, the button of its menu and the names that are copied say it.
  const nameColumn = definition.columns.find((column) => column.fit === 'id')?.text;
  // The header's checkbox stays with the column, for rows that are on screen: rows that may not be acted on have no selection to read it from, and it reads as nothing selected.
  const noneOf = rows.length === 0 ? undefined : false;
  const allState = heldReason === undefined && drawn ? selected.all : noneOf;
  const hinted =
    !drawn && selectionHint !== undefined && selectionHint.length !== 0 && state.kind !== 'error';
  // The column is the table's: where the page shows no table (a failure) there is none to keep. While the rows load the table is drawn with its header, so the column is there.
  const selection =
    drawn && state.kind !== 'error'
      ? {
          selected: selected.checked,
          view,
          label: (row: TRow) =>
            grouped.headName(row) !== undefined
              ? `Select all in ${grouped.headName(row)!}`
              : `Select ${rowName(definition.rowLabel, row) ?? identityName(nameColumn, row) ?? definition.nouns.one}`,
          onToggle: (row: TRow) => {
            if (canSelect()) {
              selected.toggle(row);
            }
          },
          onRange: (some: readonly TRow[], checked: boolean) => {
            if (canSelect()) {
              selected.set(some, checked);
            }
          },
          all:
            allState === undefined
              ? undefined
              : {
                  state: allState,
                  label: 'Select all loaded rows',
                  onToggle: () => {
                    if (canSelect()) {
                      selected.toggleAll();
                    }
                  },
                },
          disabledReason:
            heldReason ?? (ready ? undefined : 'Wait for the list to finish loading.'),
        }
      : hinted
        ? {
            // While the rows load, are read again or may be out of date, the table keeps the selection column the page offered when it was last ready (its checkboxes do nothing), so no header or cell moves when current rows arrive.
            selected: NO_SELECTED,
            label: (row: TRow) =>
              grouped.headName(row) !== undefined
                ? `Select all in ${grouped.headName(row)!}`
                : `Select ${rowName(definition.rowLabel, row) ?? definition.nouns.one}`,
            onToggle: () => undefined,
            all:
              allState === undefined
                ? undefined
                : { state: allState, label: 'Select all loaded rows', onToggle: () => undefined },
            disabledReason: heldReason ?? 'Wait for the list to finish loading.',
          }
        : undefined;
  // What keeps an action from running, other than the page's own reasons: the plugin's say on the batch, which can change without a render of ours, so it is read through the plugin's subscription.
  const disabledOf = (action: ListSelectionAction<TRow>) =>
    selectionReason ??
    action.disabledReason ??
    (action.limit !== undefined && selected.count > action.limit.max
      ? action.limit.reason
      : capture?.action === action.id
        ? selected.captureReason
        : undefined);
  // Why each action is dimmed, as one text: a `blocked` or `refuses` answer can change without a render of ours.
  const dimmed = useSyncExternalStore(options?.subscribe ?? noSubscription, () =>
    options === undefined || selected.count === 0
      ? '[]'
      : JSON.stringify(
          options.actions.map(
            (action) =>
              disabledOf(action) ??
              (action.blocked !== undefined &&
              selected.hasBlocked(action.id, action.blocked.includes)
                ? action.blocked.reason
                : action.refuses?.(selected.checkedRows())) ??
              null,
          ),
        ),
  );
  const reasons = JSON.parse(dimmed) as ReadonlyArray<string | null>;
  const selectionFooter = !drawn
    ? undefined
    : {
        count: selected.count,
        onClear: (event: MouseEvent<HTMLButtonElement>) => {
          focusList(event.currentTarget);
          selected.clear();
        },
        onFocusLost: focusList,
        actions:
          selected.count === 0
            ? undefined
            : options.actions.map((action, index) => ({
                id: action.id,
                label: action.label,
                icon: action.icon,
                tone: action.tone,
                busy: action.busy,
                disabledReason: reasons[index] ?? undefined,
                onSelect: () => {
                  const batch = takeBatch();
                  if (batch !== undefined) {
                    action.onSelect(batch);
                  }
                },
              })),
      };
  // The seat of the Columns command is in the lane whatever the list shows: where the compact lane has no bar of its own (a refusal, a failure, a list that has no scope yet), the seat has a lane to itself.
  const toolbarContent =
    compact === true ? (
      (toolbar ??
      (columnsSlot === undefined ? undefined : (
        <WorkspaceToolbar label={`${definition.title} columns`} end={columnsSlot}>
          {null}
        </WorkspaceToolbar>
      )))
    ) : toolbar === undefined ? undefined : (
      <WorkspaceToolbar label={`Search and filter ${definition.title}`} end={columnsSlot}>
        {toolbar}
      </WorkspaceToolbar>
    );

  // `rowLabel` is asked of rows that are drawn only where their checkboxes ask it already; a page without them asks it when a menu opens.
  const rowMenuLabel = (row: TRow) => {
    const name =
      grouped.headName(row) ??
      (drawn ? rowName(definition.rowLabel, row) : undefined) ??
      identityName(nameColumn, row);
    return name === undefined ? 'Row actions' : `Actions for ${name}`;
  };

  /** The names to copy from the menu of one of several selected rows. */
  const selectedNames = (key: string) => {
    if (actionRows === undefined || selected.checked.size < 2 || !selected.checked.has(key)) {
      return undefined;
    }

    return actionRows
      .filter((row) => selected.checked.has(getRowKey(row)))
      .map(
        (row) =>
          identityName(nameColumn, row) ??
          rowName(definition.rowLabel, row) ??
          definition.nouns.one,
      );
  };

  // Which object a row is, whatever version of it: the page's own proof where it gives one, else the key alone says it.
  const objectOf = useCallback(
    (row: TRow) => {
      const identity = getRowIdentity?.(row);
      return identity === row ? undefined : identity;
    },
    [getRowIdentity],
  );
  // Whether another object stands under the row's key, as the two records say; a row with no record says nothing of it.
  const madeAgain = useCallback(
    (was: string | undefined, row: TRow) => {
      const is = was === undefined ? undefined : rowIncarnation?.(row);
      return is !== undefined && is !== was;
    },
    [rowIncarnation],
  );
  const opening = useRef<
    | {
        /** The version of the object the menu says the items of. */
        row: TRow;
        readonly key: string;
        readonly object: unknown;
        /** The object the row's record named when its rows went out of date; absent until then. */
        incarnation: string | undefined;
        /** The menu holds what the host or a filter list made of this list's readable rows, so it goes when they do. */
        readonly bound: boolean;
        readonly selectionScope: Record<string, unknown> | undefined;
        readonly dismiss: () => void;
        /** Says what a newer version of the row's object allows of the page's own items. */
        readonly redraw: (row: TRow) => void;
      }
    | undefined
  >(undefined);
  // Copying reads what is on screen, so rows that nothing may be done to offer it too.
  const copying = (row: TRow, key: string, trigger: Element) =>
    onCopyValue === undefined
      ? NO_ITEMS
      : rowCopyItems(trigger, selectedNames(key), onCopyValue, (id) => {
          const text = columns.find((column) => column.id === id)?.text?.(row);
          return typeof text === 'string' ? text : text?.map((run) => run.text).join('\n');
        }).map(onlyShows);

  const opened = (trigger: Element) =>
    opensRowsIn === undefined
      ? NO_ITEMS
      : rowOpenItems(trigger, opensRowsIn === 'window').map(onlyShows);

  const [holds] = useState(createHeld);
  // What an item chosen later acts on: the list and its items as they are then. Told before the open menu is checked against the rows, so that one made again is what is checked.
  const latest = useRef<{
    readonly rows: readonly TRow[] | undefined;
    readonly itemsOf: typeof itemsOf;
    readonly menuFor: (key: string, trigger: Element) => readonly MenuItem[] | MenuSource | null;
  }>(undefined);
  /** What opens a row, the page's own, Copy's and the host's items of a row that may be acted on; nothing where the host may not be asked now. */
  const itemsOf = (row: TRow, key: string, trigger: Element) => {
    // The host's items of a row that may be out of date are made to be shown, of a batch that nothing comes of.
    if (heldReason !== undefined) {
      const shown = rowItems?.(row, unusable(row, key)) ?? NO_ITEMS;
      return {
        items: [
          ...opened(trigger),
          ...ownItems(definition, row),
          ...copying(row, key, trigger),
          ...shown,
        ],
        hosted: false,
      };
    }

    const rowAction =
      ready && rowItems !== undefined && (actionRows === rows || rows.includes(row))
        ? rowItems
        : undefined;
    if (rowAction === undefined ? verifyFilter?.() === false : !canSelect()) {
      return undefined;
    }

    const added = rowAction?.(row, guardBatch(selected.rowBatch(row), authority, selectionScope));
    const own = ownItems(definition, row);
    const open = opened(trigger);
    const copy = copying(row, key, trigger);
    const items =
      open.length === 0 && copy.length === 0 && (added === undefined || added.length === 0)
        ? own
        : [...open, ...own, ...copy, ...(added ?? NO_ITEMS)];
    return { items, hosted: added !== undefined && added.length !== 0 };
  };

  const menuFor = (key: string, trigger: Element): readonly MenuItem[] | MenuSource | null => {
    const row = (heldReason === undefined ? actionRows : rows)?.find(
      (candidate) => getRowKey(candidate) === key,
    );
    if (row === undefined) {
      return null;
    }

    const made = itemsOf(row, key, trigger);
    if (made === undefined) {
      return null;
    }

    // The items of the row `of`, which act on the row as it is when one is chosen.
    const bind = (those: readonly MenuItem[], of: TRow) =>
      latestMenuItems(
        those,
        () => {
          const now = latest.current?.rows?.find((candidate) => getRowKey(candidate) === key);
          return now === of || now === undefined
            ? undefined
            : (latest.current?.itemsOf(now, key, trigger)?.items ?? NO_ITEMS);
        },
        () =>
          onRowMenuNotice?.(
            `${rowName(definition.rowLabel, row) ?? identityName(nameColumn, row) ?? definition.nouns.one} changed, so nothing was done.`,
          ),
        unplaced,
      );
    const items = bind(made.items, row);
    const actionScope = made.hosted ? selectionScope : undefined;
    const extended = extendRowMenu === undefined ? items : extendRowMenu(row, items);
    const menu = 'subscribe' in extended ? lasting(extended, holds) : extended;
    const bound = compact === true || actionScope !== undefined;
    if (!bound && onRowMenuNotice === undefined) {
      return menu;
    }

    return followedMenu(
      menu,
      ({ restate, dismiss }) => {
        // Its record is read only for a row that may be out of date: it is what tells another object under the key once the rows are current.
        const target = {
          row,
          key,
          object: objectOf(row),
          incarnation: heldReason === undefined ? undefined : rowIncarnation?.(row),
          bound,
          selectionScope: actionScope,
          dismiss,
          redraw: (now: TRow) => {
            restate(bind(ownItems(definition, now), now));
          },
        };
        opening.current = target;
        return () => {
          if (opening.current === target) {
            opening.current = undefined;
          }
        };
      },
      unplaced,
    );
  };

  useLayoutEffect(() => {
    latest.current = { rows: actionRows, itemsOf, menuFor };
    // What dims an open menu is told at once. That the rows are current again is told after every layout effect of the commit (below): what a menu is made of is held above this list too, and is published there.
    if (menuReason !== undefined) {
      holds.publish(menuReason);
    }
  });
  useEffect(() => {
    if (menuReason === undefined) {
      holds.publish(undefined);
    }
  });

  // Check identity only while a menu is open. An immutable row can survive a watch patch or sort by reference.
  useLayoutEffect(() => {
    const target = opening.current;
    if (target === undefined) {
      return;
    }

    if (actionRows === undefined) {
      // A menu of rows that are kept stays, with what acts unavailable (`heldMenu`).
      if (heldReason !== undefined) {
        // Read once. (Not `??=`: the compiler leaves a component with one as it is.)
        const incarnation = target.incarnation ?? rowIncarnation?.(target.row);
        target.incarnation = incarnation;
      } else if (target.bound) {
        target.dismiss();
      }

      return;
    }

    // A newer version of the object keeps the menu: its items act on the row as it is when they are chosen.
    const now = actionRows.includes(target.row)
      ? target.row
      : actionRows.find((row) => getRowKey(row) === target.key);
    // While rows come back from being out of date a list may not name its identities yet: then only two that differ say that the object is another.
    if (
      now === undefined ||
      (holds.now() === undefined
        ? objectOf(now) !== target.object
        : differ(target.object, objectOf(now))) ||
      madeAgain(target.incarnation, now)
    ) {
      onRowMenuNotice?.(
        `${rowName(definition.rowLabel, target.row) ?? identityName(nameColumn, target.row) ?? definition.nouns.one} is no longer in the list`,
      );
      target.dismiss();
    } else if (holds.now() !== undefined) {
      // The rows are current again, of the same object: the menu is about to be made anew of them.
      return;
    } else if (
      target.selectionScope !== undefined &&
      (!ready ||
        rowItems === undefined ||
        target.selectionScope !== selectionScope ||
        (actionRows !== rows && !rows.some((row) => getRowKey(row) === target.key)))
    ) {
      target.dismiss();
    } else if (now !== target.row) {
      target.row = now;
      target.redraw(now);
    }
  }, [
    actionRows,
    heldReason,
    holds,
    definition,
    getRowKey,
    nameColumn,
    objectOf,
    madeAgain,
    onRowMenuNotice,
    ready,
    rowIncarnation,
    rowItems,
    rows,
    selectionScope,
  ]);
  useLayoutEffect(() => () => opening.current?.dismiss(), []);

  const menuOf = (key: string | undefined, trigger: Element) => {
    const row =
      key === undefined
        ? undefined
        : (heldReason === undefined ? actionRows : rows)?.find(
            (candidate) => getRowKey(candidate) === key,
          );
    const menu = row === undefined ? null : menuFor(key!, trigger);
    if (menu === null || (!('subscribe' in menu) && menu.length === 0)) {
      return null;
    }

    // The menu is of the object it was opened on. One that was made again or is gone when the rows are current again has none.
    const object = objectOf(row!);
    return heldMenu(menu, holds, () => {
      const now = latest.current?.rows?.find((candidate) => getRowKey(candidate) === key);
      if (now === undefined || differ(object, objectOf(now))) {
        onRowMenuNotice?.(
          `${rowName(definition.rowLabel, row!) ?? identityName(nameColumn, row!) ?? definition.nouns.one} is no longer in the list`,
        );
        return null;
      }

      const next = latest.current!.menuFor(key!, trigger);
      return next === null || ('subscribe' in next ? next.items : next).length === 0 ? null : next;
    });
  };

  const rowMenu = useMenu(menuOf, rowMenuRevision);

  // Nothing of the buttons is loaded or made for a list whose person added none.
  const hostButtons = options?.rowButtons;
  const offered = useMemo(
    () => [
      ...pageButtons(definition.rowActions),
      ...(offeredRowButtons ?? []),
      ...(hostButtons ?? []),
    ],
    [definition.rowActions, offeredRowButtons, hostButtons],
  );
  const chosen =
    offered.length === 0 || layout?.rowButtons === undefined || layout.rowButtons.length === 0
      ? undefined
      : layout.rowButtons;
  const [rowButtons, setRowButtons] = useState<DataTableRowButtons<TRow>>();

  // With Copy, or a page to open, there is a menu whatever the rows may be used for, so that its column stays.
  const menuId =
    onCopyValue !== undefined ||
    opensRowsIn !== undefined ||
    (heldReason === undefined
      ? actionRows !== undefined &&
        (definition.rowMenu !== undefined ||
          extendRowMenu !== undefined ||
          (ready && rowItems !== undefined))
      : definition.rowMenu !== undefined || extendRowMenu !== undefined || rowItems !== undefined)
      ? rowMenu
      : undefined;
  const Card = shownAs === 'cards' ? definition.cards?.Card : undefined;
  const renderCard = useCallback(
    (row: TRow) =>
      Card === undefined ? null : (
        <PlacementBoundary
          placement="list card"
          resetKey={row}
          fallback={() => <ErrorBody title="This card failed to display." />}
        >
          <Card
            row={row}
            menu={menuId === undefined ? undefined : { id: menuId, key: getRowKey(row) }}
          />
        </PlacementBoundary>
      ),
    [Card, menuId, getRowKey],
  );
  const cardRows = useMemo(
    () => (Card === undefined ? NO_ROWS : sortRows(rows, columns, sort)),
    [Card, rows, columns, sort],
  );
  const body:
    | Pick<Extract<DataViewProps<TRow>, { readonly cards?: undefined }>, 'table'>
    | Pick<Extract<DataViewProps<TRow>, { readonly table?: undefined }>, 'cards'> =
    Card === undefined
      ? {
          table: {
            ...tableData,
            rows: grouped.rows,
            nest: grouped.nest,
            getRowKey: grouped.getRowKey,
            columns: grouped.columns,
            layout: laned(layout, columns[0]?.id),
            onLayoutChange,
            onDrawnRows,
            lines: definition.lines,
            rowGlyph: definition.rowGlyph,
            sort,
            onSortChange,
            rowsAreImmutable: true,
            onRowActivate:
              onRowActivate === undefined
                ? undefined
                : (row, event) => {
                    // A press that ends a selection of text is no press on the row. Enter (`detail` 0) is one, whatever is selected.
                    const text = event.detail === 0 ? null : window.getSelection();
                    if (
                      text === null ||
                      text.isCollapsed ||
                      !event.currentTarget.contains(text.anchorNode)
                    ) {
                      onRowActivate(row);
                    }
                  },
            rowKeys,
            current,
            onRowFocus:
              onRowFocus === undefined
                ? undefined
                : (row, key) => {
                    const of =
                      row === undefined || grouped.headName(row) !== undefined ? undefined : row;
                    onRowFocus(ready ? of : undefined, ready && of !== undefined ? key : undefined);
                  },
            selection,
            rowMenu: menuId,
            rowMenuLabel,
            rowButtons: chosen === undefined ? undefined : rowButtons,
          },
        }
      : {
          cards: {
            getKey: getRowKey,
            items: cardRows,
            renderCard,
            nearOnly: true,
            size: definition.cards?.wide === true ? 'wide' : undefined,
            onDrawnItems: onDrawnRows,
          },
        };

  const headerMenuRevision =
    menuRevision === undefined ? menuScope : JSON.stringify([menuScope, menuRevision]);
  const header = (
    <PageHeader
      title={definition.title}
      tile={definition.tile}
      identity={identity}
      commands={commands}
      extendMenu={actionRows === undefined ? undefined : extendMenu}
      menuRevision={headerMenuRevision}
      onMenuRefused={() => onRowMenuNotice?.(`${definition.title} changed, so nothing was done.`)}
      operation={operation}
      stale={stale}
    />
  );
  // Escape ends the selection where nothing nearer took the key: a menu, a dialog and a search with text to clear do.
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    const { key, target } = event;
    if (
      key === 'Escape' &&
      !event.defaultPrevented &&
      selected.count !== 0 &&
      target instanceof Node &&
      event.currentTarget.contains(target)
    ) {
      event.preventDefault();
      selected.clear();
    }
  };

  return (
    <div className={styles.keys} onKeyDown={onKeyDown}>
      <OfferedButtonsContext.Provider value={offered}>
        <DataView<TRow>
          label={definition.title}
          header={
            <div className={styles.lead}>
              {header}
              {diagnostics}
              <PlacementBoundary placement="list lead" resetKey={pluginLead} fallback={() => null}>
                {pluginLead}
              </PlacementBoundary>
              {refused === undefined ? null : (
                <Notice tone="warning" live="status">
                  {refused}
                </Notice>
              )}
              {lead}
            </div>
          }
          toolbar={toolbarContent}
          toolbarLayout={compact ? 'compact' : undefined}
          {...body}
          footer={{
            ...(footer ?? HIDDEN_COUNT),
            noun: definition.nouns.one,
            plural: definition.nouns.other,
            selection: selectionFooter,
            // Rows that are there stay while the login is not done, and say so quietly. Beside a refused one they are read again only after a sign-in.
            status:
              signIn?.title !== undefined && state.kind === 'ready'
                ? { text: signIn.title, busy: true }
                : signIn !== undefined && stale !== undefined
                  ? {
                      text: 'Load failed',
                      action: { label: signIn.label, onSelect: signIn.onSelect },
                    }
                  : (footer?.status ??
                    (selectionStatus === undefined
                      ? undefined
                      : {
                          text: selectionStatus,
                          // One press drops the search and the filters that keep selected rows out of sight.
                          action:
                            selectionStatus !== hiddenReason ||
                            (appliedText === '' && appliedFilter === null) ||
                            onShowAll === undefined
                              ? undefined
                              : {
                                  label: 'Show',
                                  onSelect: (event: MouseEvent<HTMLElement>) => {
                                    // The command leaves with the sentence. The rows that it brings back take the focus, so that the next key is theirs: an Escape in the search would be the search's.
                                    focusRows(event.currentTarget.closest('[data-ov-view]'));
                                    onShowAll();
                                  },
                                },
                        })),
          }}
          hideFooter={footer === undefined}
          state={withSignIn(state, signIn)}
        />
        {chosen === undefined ? null : (
          <Suspense fallback={null}>
            <RowButtonsSeat
              offered={offered}
              chosen={chosen}
              menuOf={menuOf}
              menuRevision={rowMenuRevision}
              getRowKey={getRowKey}
              heldReason={menuReason}
              publish={setRowButtons}
              rowName={(row: TRow) =>
                rowName(definition.rowLabel, row) ??
                identityName(nameColumn, row) ??
                definition.nouns.one
              }
            />
          </Suspense>
        )}
      </OfferedButtonsContext.Provider>
    </div>
  );
}

const said = new WeakSet<Record<string, unknown>>();

/**
 * The page's own items for a row are the plugin's code, called when a menu opens: one that throws, or answers what is not a list, is no items of its own (what the host adds still shows) and is said once for the page's definition. It lives outside the component, which the React Compiler would
 * not compile around a `try`.
 */
function ownItems<TRow>(definition: ListPageDefinition<TRow>, row: TRow): readonly MenuItem[] {
  try {
    const items: unknown = definition.rowMenu?.(row);
    if (items === undefined) {
      return NO_ITEMS;
    }

    if (Array.isArray(items)) {
      // The host's items have keys of the host's own, and a page chooses the ids of its items. Every page item is keyed by its place in the page's list, under one prefix the host's
      // keys do not have, so that it can equal no host key and no other item of the page. The page's callbacks are handed no id, so nothing of the key goes back to the page.
      return (items as readonly MenuItem[]).map((item, index) => ({
        ...item,
        id: `page:${String(index)}:${item.id}`,
      }));
    }

    throw new TypeError('rowMenu answered something that is not a list of menu items');
  } catch (error) {
    if (!said.has(definition)) {
      said.add(definition);
      console.error(
        `[page] ${definition.title}: its rowMenu failed, so its rows have no menu items of their own`,
        error,
      );
    }

    return NO_ITEMS;
  }
}
