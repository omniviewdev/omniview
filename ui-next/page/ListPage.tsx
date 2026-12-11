import { Button, DataView, PageHeader, SearchField, WorkspaceToolbar, useMenu, usePendingVisible, type CollectionFooterProps, type DataTableColumn, type DataTableSort, type DataViewProps, type DataViewState, type MenuItem, type MenuSource, type PageHeaderCommands, type PageHeaderProps } from '@omniviewdev/kit';
import { useCallback, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type MouseEvent, type ReactElement, type ReactNode, type RefObject } from 'react';
import { cleanText } from '../shell/core/fields/text';
import { fitsUtf8, isPlainObject } from '../shell/core/tabs/json';
import { LIMITS } from '../shell/core/tabs/types';
import type { ListFilterDefinition, ListFilterSource, ListPageDefinition, ListSource } from './definition';
import { allowedKeyMode, FilterListToolbar, type ListFilterHintFault } from './FilterListToolbar';
import { keepFilter, keepSearch, keptFilter, keptSearch } from './kept';
import styles from './ListPage.module.css';
import { clearListFilterMemory, compileListFilter, EMPTY_LIST_FILTER, listFilterValueLabel, matchListFilter, prepareListFilterMemory, restoreListFilterMemory, type AppliedListFilter, type ListFilterMemoryChange } from './listFilters';
import type { PageMemory } from './memory';
import type { OfferedAction } from './offered';
import { snapshotTime, useListProviderSnapshot, type ListProviderAccess, type SnapshotRow } from './providerSnapshot';
import { refreshReason } from './refresh';
import { useListSelection, type ListSelectionAction, type ListSelectionBatch, type ListSelectionOptions } from './selection';
import { keepSort, keptSort, sortInForce } from './sort';
import { useRefreshFeedback } from './useRefreshFeedback';
import { SEARCH_DELAY_MS, useSearchDraft } from './useSearchDraft';
import { useScrollMemory } from './useScrollMemory';
import { useStaleAnnouncement } from './useStaleAnnouncement';
import { deriveListView, normalizeSearch } from './view';
import { withheldItems } from './withheld';

type ListMenus<TRow> = {
  /**
   * What the host adds to a row's menu: called when the menu opens, with the row and the page's own items for it (`definition.rowMenu`), and answers the items to show, or a source of them that keeps the open menu current. Absent: a row's menu is the page's own, if it has one.
   * A page that has it has a menu on every row, whatever `rowMenu` is: a row with nothing to show opens none, and the table's own contextual menu is as it was.
   */
  readonly extendRowMenu?: ((row: TRow, own: readonly MenuItem[]) => readonly MenuItem[] | MenuSource) | undefined;
  /** What the host adds to the header's overflow menu, as `PageHeader` takes it. */
  readonly extendMenu?: PageHeaderProps['extendMenu'];
  /**
   * What the page offered on its rows the last time it was ready (the selection actions): while the rows load or are read again the table keeps the selection column it will have, so no header or cell moves when they arrive.
   * The host gives it only while the rows load or are being read again, and only from what the page offered; a page that offered none draws no column.
   */
  readonly selectionHint?: readonly OfferedAction[] | undefined;
  /** Host-only: `data-*` of the table's region, for what marks a place on it (the overlay of the places plugins extend). */
  readonly tableData?: Readonly<Record<`data-${string}`, string | undefined>> | undefined;
  /** Host-only: the row a person activated (a click on it), for a page that shows it elsewhere, such as a detail beside the list. Rows are no Tab stop, so a page that gives this has a control in the row for the keyboard. */
  readonly onRowActivate?: ((row: TRow) => void) | undefined;
};

type ListShellProps<TRow> = ListMenus<TRow> & {
  /** The tab's applied view, sort and scroll. Drafts and results are never written to it. */
  readonly memory?: PageMemory | undefined;
  /** Host-only adapter for actions on selected rows and their optional row menu counterparts. */
  readonly selection?: ListSelectionOptions<TRow> | undefined;
  /** Keep the frame mounted even without authority. The host checks deletion against visible, ready rows, not the menu's source rows. */
  readonly withMenus?: ((
    rows: readonly TRow[] | undefined,
    draw: (menus: ListMenus<TRow> & { readonly commands?: ListPageDefinition<TRow>['commands'] }) => ReactElement,
    scope: string | undefined,
    visibleRows: readonly TRow[] | undefined,
    verifyFilter: (() => boolean) | undefined,
  ) => ReactElement) | undefined;
};

function rowName<TRow>(rowLabel: ListPageDefinition<TRow>['rowLabel'], row: TRow): string | undefined {
  try {
    const label = rowLabel?.(row);
    return typeof label === 'string' && label.length <= 256 ? cleanText(label, 80) || undefined : undefined;
  } catch {
    return undefined;
  }
}

function identityName<TRow>(text: ListPageDefinition<TRow>['columns'][number]['text'], row: TRow): string | undefined {
  try {
    const label = text?.(row);
    return cleanText(typeof label === 'string' ? label : label?.[0]?.text, 80) || undefined;
  } catch {
    return undefined;
  }
}

const noSubscription = () => () => undefined;

/** Where the focus goes when a selection that held it ends: the toolbar's search, else the list's own region. */
function focusList(from: Element) {
  const view = from.closest('[data-ov-view]');
  (view?.querySelector<HTMLElement>('[data-ov-block="toolbar"] input[type="search"]') ?? view?.querySelector<HTMLElement>('[role="region"]'))?.focus({ preventScroll: true });
}

type SelectionAuthority = {
  readonly scope: Record<string, unknown>;
  readonly ready: boolean;
  readonly verifyFilter: (() => boolean) | undefined;
};

function selectionAllowed(authority: SelectionAuthority | undefined, scope: Record<string, unknown> | undefined): boolean {
  return authority !== undefined && authority.scope === scope && authority.ready && authority.verifyFilter?.() !== false;
}

function guardBatch<TRow>(batch: ListSelectionBatch<TRow>, authority: RefObject<SelectionAuthority | undefined>, scope: Record<string, unknown> | undefined): ListSelectionBatch<TRow> {
  if (authority.current?.verifyFilter === undefined) {
    return batch;
  }

  const { current } = batch;
  return { ...batch, current: () => selectionAllowed(authority.current, scope) ? current() : undefined };
}

type LegacyListProps<TRow> = ListShellProps<TRow> & {
  readonly kind?: 'list' | undefined;
  readonly definition: ListPageDefinition<TRow>;
  readonly source: ListSource<TRow>;
};

export type LegacyFilterScope = {
  readonly getSnapshot: () => string | undefined;
  readonly subscribe: (notify: () => void) => () => void;
  readonly bind: (scope: string) => void;
};

const NO_LEGACY_SCOPE = { getSnapshot: () => undefined, subscribe: () => () => undefined };

type FilterListProps<TRow> = ListShellProps<TRow> & {
  readonly kind: 'filter-list';
  readonly definition: ListFilterDefinition<TRow>;
  readonly source: ListFilterSource<TRow>;
  /** Host execution of the independently admitted provider facet. */
  readonly provider?: ListProviderAccess | undefined;
  /** The host's owner/page identity, independent of the source's acquisition context. */
  readonly ownerKey?: string | undefined;
  /** Host-only: retain the legacy scope through tab remounts without serializing a migration. */
  readonly legacyFilterScope?: ((kept: unknown) => LegacyFilterScope | undefined) | undefined;
};

export type ListPageProps<TRow> = LegacyListProps<TRow> | FilterListProps<TRow>;

const NO_ITEMS: readonly MenuItem[] = [];
const NO_SELECTED: ReadonlySet<string> = new Set();
const PENDING_SCOPE = 'pending';
const PENDING_PUBLICATION = { rows: [] as readonly never[], filtering: { contextKey: PENDING_SCOPE, received: 'none', enumeration: 'unknown', access: 'readable' } } as const;
const NO_COMMIT = (): undefined => undefined;
const NO_ROWS: readonly never[] = [];
const NO_PINS: readonly string[] = [];
type Footer = Pick<CollectionFooterProps, 'shown' | 'total' | 'status' | 'withoutCount'>;
const HIDDEN_COUNT: Footer = { shown: 0, total: { kind: 'unknown' }, withoutCount: true };
const snapshotRowKey = (row: SnapshotRow) => row.key;
type SnapshotTable = NonNullable<DataViewProps<SnapshotRow>['table']>;
type SnapshotSelection = { readonly contextKey: string; readonly values: readonly string[] } | 'retired';

function snapshotColumns(qualifier: string, label: string): ReadonlyArray<DataTableColumn<SnapshotRow>> {
  return [
    { id: 'name', header: 'Name', fit: 'id', width: 160, text: row => row.name, cell: row => row.name },
    { id: 'qualifier', header: qualifier, fit: 'flex', width: 120, text: row => row.qualifier, cell: row => row.qualifier },
    { id: 'value', header: label, fit: 'fixed', width: 128, text: row => row.value, cell: row => row.value },
  ];
}

/** Both list kinds share the header, table, sort, scroll, menus and selection. Only their view controls differ. */
export function ListPage<TRow>(props: ListPageProps<TRow>) {
  return props.kind === 'filter-list' ? <FilterList {...props} /> : <LegacyList {...props} />;
}

function LegacyList<TRow>({ definition, source, memory, ...shell }: LegacyListProps<TRow>) {
  const [opened] = useState(() => memory?.read());
  const search = useSearchDraft(SEARCH_DELAY_MS, {
    initial: keptSearch(opened),
    onApply: (query) => {
      memory?.write(keepSearch(memory.read(), query));
    },
  });
  const [chosen, setChosen] = useState<string | null>(() => keptFilter(opened, definition.quickFilters?.filters));
  const text = normalizeSearch(search.query);
  const view = useMemo(() => deriveListView(definition, source, { text, filter: chosen }), [definition, source, text, chosen]);

  const clear = (event: MouseEvent<HTMLButtonElement>) => {
    const toolbar = event.currentTarget.closest('[role="group"]');
    search.clear();
    if (chosen !== null) {
      setChosen(null);
      memory?.write(keepFilter(memory.read(), null));
    }

    toolbar?.querySelector<HTMLInputElement>('input[type="search"]')?.focus();
  };

  return (
    <ListLayout
      {...shell}
      definition={definition}
      source={source}
      memory={memory}
      opened={opened}
      rows={view.rows}
      actionRows={source.rows}
      state={view.state}
      footer={view.footer}
      settled={source.complete && source.state.kind === 'ready'}
      appliedText={text}
      appliedFilter={chosen}
      quickFilters={view.quickFilters === undefined ? undefined : {
        ...view.quickFilters,
        selected: chosen,
        onSelect: (id) => {
          const next = id === chosen ? null : id;
          if (next !== chosen) {
            setChosen(next);
            memory?.write(keepFilter(memory.read(), next));
          }
        },
      }}
      toolbar={
        <>
          <SearchField label={`Search ${definition.title}`} value={search.draft} onValueChange={search.change} onSubmit={search.flush} />
          {view.active ? (
            <Button variant="ghost" size="compact" icon="close" onClick={clear}>
              Clear filters
            </Button>
          ) : null}
        </>
      }
    />
  );
}

function FilterList<TRow>({ kind: _kind, definition, source, ownerKey, legacyFilterScope, memory, provider, ...shell }: FilterListProps<TRow>) {
  const [opened] = useState(() => memory?.read());
  const [remembered, setRemembered] = useState(opened);
  const [customPins, setCustomPins] = useState<readonly string[] | undefined>(() => {
    const kept: unknown = isPlainObject(opened) ? opened.listFilterPins : undefined;
    return Array.isArray(kept) && kept.every((id: unknown): id is string => typeof id === 'string') ? kept : undefined;
  });
  const [recoveryProblem, setRecoveryProblem] = useState<string>();
  // The footer says the rows kept are read again only for a read that has run for the pending delay, and for the minimum after: a revalidation that is quick draws nothing.
  const refreshingWord = usePendingVisible(source.refreshing);
  const [localLegacyScope, setLocalLegacyScope] = useState<string>();
  const { rows } = source;
  const { access, received, enumeration, contextKey } = source.filtering;
  const publication = useMemo(() => ({ rows, filtering: { access, received, enumeration, contextKey } }), [rows, access, received, enumeration, contextKey]);
  // In-progress resolution may publish a provisional key. Bind memory only after a reply was received.
  const replied = received === 'page' || received === 'snapshot';
  // The rows a page may act on are the readable ones. A stale reply's last rows stay on screen without actions, under the scope they were received in, until a readable reply replaces them. An empty reply is kept as well, as the empty state with the mark: a skeleton in
  // its place would be a page that nothing can be asked of while the source opens again.
  const readable = access === 'readable' && replied;
  const retained = access === 'stale' && replied;
  const scope = useMemo(() => readable || retained ? JSON.stringify([ownerKey, contextKey]) : undefined, [readable, retained, ownerKey, contextKey]);
  const [rejectedAuthority, setRejectedAuthority] = useState<{ readonly scope: string; readonly reason: 'context' | 'incompatible' }>();
  const catalog = definition.filters;
  const pinned = useMemo(() => customPins === undefined
    ? catalog.pinned ?? (catalog.primary === undefined ? NO_PINS : [catalog.primary])
    : customPins.filter((id, index) => customPins.indexOf(id) === index && catalog.fields.some((field) => field.id === id)),
  [catalog, customPins]);
  const restored = useMemo(() => scope === undefined ? undefined : restoreListFilterMemory(remembered, catalog, scope), [remembered, catalog, scope]);
  const legacy = restored?.kind === 'ready' && restored.legacy === true;
  const binding = useMemo(() => legacy ? legacyFilterScope?.(remembered) : undefined, [legacy, legacyFilterScope, remembered]);
  const heldLegacyScope = useSyncExternalStore(binding?.subscribe ?? NO_LEGACY_SCOPE.subscribe, binding?.getSnapshot ?? NO_LEGACY_SCOPE.getSnapshot);
  // Only a committed readable view may claim legacy criteria that no previous visit bound.
  useLayoutEffect(() => {
    if (binding !== undefined && readable && scope !== undefined && heldLegacyScope === undefined) {
      binding.bind(scope);
    }
  }, [binding, readable, scope, heldLegacyScope]);
  // A standalone page without a tab store only needs a render-derived binding for its own lifetime.
  if (legacy && binding === undefined && localLegacyScope === undefined && readable && scope !== undefined) {
    setLocalLegacyScope(scope);
  }

  const legacyScope = binding === undefined ? localLegacyScope : heldLegacyScope;
  const authorityRefusal = rejectedAuthority !== undefined && rejectedAuthority.scope === scope ? rejectedAuthority.reason : undefined;
  const refusal = authorityRefusal ?? (restored?.kind === 'unavailable' ? restored.reason
    : legacy && legacyScope !== undefined && legacyScope !== scope ? 'context' : undefined);
  const query = restored?.kind === 'ready' && (!legacy || legacyScope === scope) ? restored.query : undefined;
  const clauses = query?.clauses;
  const facet = catalog.fields.find(field => field.kind === 'provider-choice');
  const adapter = facet !== undefined && provider?.field === facet.id ? provider : undefined;
  const available = adapter !== undefined && 'reader' in adapter ? adapter : undefined;
  const providerScope = available?.contextKey;
  const [openedPicker, setOpenedPicker] = useState<string>();
  const setPickerOpen = useCallback((open: boolean) => {
    setOpenedPicker(previous => open ? providerScope : previous === providerScope ? undefined : previous);
  }, [providerScope]);
  const [snapshotSelection, setSnapshotSelection] = useState<SnapshotSelection>();
  const inSnapshot = snapshotSelection !== undefined;
  const acceptedSelection = snapshotSelection !== undefined && snapshotSelection !== 'retired' && snapshotSelection.contextKey === providerScope
    ? snapshotSelection : undefined;
  if (snapshotSelection !== undefined && snapshotSelection !== 'retired' && acceptedSelection === undefined) {
    setSnapshotSelection('retired');
  }

  const snapshotValues = acceptedSelection?.values ?? NO_ROWS;
  const localActive = query !== undefined && (normalizeSearch(query.text) !== '' || query.clauses.length !== 0);
  const snapshotBlocked = snapshotSelection === 'retired' || (inSnapshot && acceptedSelection === undefined)
    ? 'The snapshot scope changed. Return to the live list before choosing another snapshot.'
    : available === undefined ? adapter !== undefined && 'unavailable' in adapter ? adapter.unavailable : 'Snapshot scope is not available.'
      : localActive && !inSnapshot ? 'Clear live search and filters before opening a snapshot.' : undefined;
  const pickerOpen = providerScope !== undefined && openedPicker === providerScope;
  const { view: snapshot, counts, ask: askSnapshot } = useListProviderSnapshot(available, snapshotValues, snapshotBlocked === undefined && (inSnapshot || pickerOpen));
  const qualifier = available?.qualifierLabel ?? 'Scope';
  const snapshotLabel = facet?.label ?? 'Filter';
  const projection = useMemo(() => inSnapshot ? snapshotColumns(qualifier, snapshotLabel) : undefined, [inSnapshot, qualifier, snapshotLabel]);
  const selectSnapshot = (values: readonly string[]) => {
    if (values.length === 0) {
      setSnapshotSelection(undefined);
    } else if (providerScope !== undefined && snapshotBlocked === undefined) {
      setSnapshotSelection({ contextKey: providerScope, values });
    }
  };

  const retrySnapshot = () => {
    void askSnapshot(false);
  };

  const selectable = shell.selection !== undefined;
  const appliedFilter = useMemo(() => !selectable || clauses === undefined || clauses.length === 0 ? null : JSON.stringify(clauses), [selectable, clauses]);
  const plan = useMemo(() => query === undefined ? undefined : compileListFilter(definition, query), [definition, query]);
  const pendingPlan = useMemo(() => compileListFilter(definition, EMPTY_LIST_FILTER), [definition]);
  // The toolbar keeps one seat while the list loads and across a gap in which it has no scope (a source that opens again publishes another key when it has rows), so its focus and what was typed survive; a scope that
  // changes with no gap is another list's, and takes a new seat.
  const [toolbarSeat, setToolbarSeat] = useState<{ readonly scope: string | undefined; readonly n: number }>({ scope: undefined, n: 0 });
  if (scope !== toolbarSeat.scope) {
    setToolbarSeat({ scope, n: scope !== undefined && toolbarSeat.scope !== undefined ? toolbarSeat.n + 1 : toolbarSeat.n });
  }

  const toolbarKey = toolbarSeat.n;
  // Matching revalidates the accepted plan's key policy on each publication before reading rows.
  const match = useMemo(() => query === undefined || plan === undefined || inSnapshot ? undefined : matchListFilter(publication, plan), [publication, plan, query, inSnapshot]);
  const [hintFault, setHintFault] = useState<ListFilterHintFault<TRow>>();
  const activeHintFault = hintFault?.source === publication && hintFault.plan === plan ? hintFault : undefined;
  if (hintFault !== undefined && activeHintFault === undefined) {
    setHintFault(undefined);
  }

  // A write guard can observe a revocation after the last publication's projection fault.
  const faultDetail = activeHintFault ?? match;
  const fault = faultDetail?.fault;
  const faultKey = faultDetail?.faultKey;
  const faultField = fault === undefined || fault === '' ? undefined : catalog.fields.find(({ id }) => id === fault);
  const faultMode = faultKey !== undefined && faultField?.kind === 'keyed' ? allowedKeyMode(faultField, faultKey) : undefined;
  const keyRevoked = activeHintFault?.authorityRevoked === true || (faultKey !== undefined && (faultMode === undefined || (faultMode === 'presence'
    && query?.clauses.some((clause) => clause.field === fault && 'key' in clause && clause.key === faultKey && clause.op === 'oneOf') === true)));
  const revokedClauses = keyRevoked ? query?.clauses.filter((clause) => {
    if (!('key' in clause)) {
      return false;
    }

    if (clause.field === fault && clause.key === faultKey) {
      return true;
    }

    const field = catalog.fields.find(({ id }) => id === clause.field);
    const mode = field?.kind === 'keyed' ? allowedKeyMode(field, clause.key) : undefined;
    return mode === undefined || (mode === 'presence' && clause.op === 'oneOf');
  }) : undefined;
  const severalRevoked = (revokedClauses?.length ?? 0) > 1;
  const faultKeyLabel = !keyRevoked && faultKey !== undefined && faultField !== undefined ? listFilterValueLabel(faultField, faultKey) : undefined;
  const faultReason = fault === undefined ? undefined : fault === ''
    ? 'This list cannot apply the search. Clear the search to continue.'
    : severalRevoked ? 'Some applied filters are no longer available. Remove them to continue.'
      : keyRevoked ? 'An applied filter is no longer available. Remove it to continue.'
        : `This list cannot apply the ${faultField?.label ?? fault} filter${faultKeyLabel === undefined ? '' : ` for “${faultKeyLabel}”`}. Remove it to continue.`;

  const save = (result: ListFilterMemoryChange) => {
    if (result.kind === 'rejected') {
      return result.reason === 'limit' ? 'Filter limit reached. Shorten the search or remove filter values.' : 'This filter value cannot be applied.';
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
          setHintFault({ source: publication, plan, fault: slot.field.id, faultKey: slot.key, authorityRevoked: true });
          return false;
        }
      }
    }

    setRejectedAuthority({ scope: context, reason: accepted.reason });
    return false;
  };

  // Read at the point of a write to preserve sort, scroll and other members changed since mount.
  const commit = scope === undefined ? undefined : (next: AppliedListFilter) => {
    if (inSnapshot) {
      return 'Return to the live list to change its filters.';
    }

    const current = memory === undefined ? remembered : memory.read();
    const result = prepareListFilterMemory(current, catalog, scope, next);
    if (result.kind === 'rejected' && result.reason === 'invalid') {
      verifyAuthority(current, scope);
    }

    return save(result);
  };

  const pin = (ids: readonly string[]) => {
    if (pinned.length === ids.length && pinned.every((id, index) => id === ids[index])) {
      return undefined;
    }

    const current = memory === undefined ? remembered : memory.read();
    if (scope === undefined ? providerScope === undefined : !verifyAuthority(current, scope)) {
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
  if (inSnapshot) {
    if (snapshotBlocked !== undefined || snapshot?.kind === 'failed') {
      state = { kind: 'error', title: `${snapshotLabel} snapshot unavailable`, message: snapshotBlocked ?? (snapshot?.kind === 'failed' ? snapshot.message : undefined),
        onRetry: snapshotBlocked === undefined && snapshot?.kind === 'failed' && snapshot.retryable ? retrySnapshot : undefined };
    } else if (snapshot?.kind !== 'ready') {
      state = { kind: 'loading' };
    } else {
      state = snapshot.rows.length === 0 ? { kind: 'no-match', title: `No ${definition.title} match this snapshot filter` } : { kind: 'ready' };
      footer = { shown: snapshot.rows.length, total: { kind: 'exact', value: snapshot.count },
        status: snapshot.truncated ? { text: `First ${snapshot.rows.length} matches` } : undefined };
    }
  } else if (access === 'denied') {
    state = { kind: 'error', title: `Access to ${definition.title} denied`, message: failure?.message };
  } else if ((access === 'unavailable' && source.state.kind !== 'loading') || ((received === 'none' || (access === 'stale' && rows.length === 0)) && failure !== undefined)) {
    // Rows that are not there leave the failure as the page's body, and a stale source with none and no failure is only loading: its rows are on their way, and a page that has some keeps them (below).
    state = { kind: 'error', message: failure?.message, onRetry: failure?.retry };
  } else if (refusal !== undefined) {
    state = {
      kind: 'error',
      title: 'Unavailable filter',
      message: recoveryProblem ?? (refusal === 'context' ? 'Saved filters belong to a different data scope.'
        : authorityRefusal !== undefined ? 'Some saved filters are no longer available.' : 'This plugin version cannot apply the saved filters.'),
      action: { label: 'Clear saved filters', onSelect: () => {
        setRecoveryProblem(save(clearListFilterMemory(memory === undefined ? remembered : memory.read())));
      } },
    };
  } else if (match === undefined || query === undefined || commit === undefined) {
    state = { kind: 'loading' };
  } else if (fault !== undefined) {
    state = {
      kind: 'error',
      title: 'Unavailable filter',
      message: recoveryProblem ?? faultReason,
      action: faultField === undefined ? undefined : {
        label: severalRevoked ? 'Remove unavailable filter keys' : faultKey === undefined ? `Remove ${faultField.label} filter`
          : faultKeyLabel === undefined ? `Remove unavailable key from ${faultField.label}` : `Remove key “${faultKeyLabel}” from ${faultField.label}`,
        onSelect: () => {
          const clauses = query.clauses.filter((clause) => revokedClauses === undefined
            ? clause.field !== faultField.id || (faultKey !== undefined && (!('key' in clause) || clause.key !== faultKey))
            : !revokedClauses.includes(clause));
          setRecoveryProblem(commit({ ...query, clauses }));
        },
      },
    };
  } else {
    const partial = match.coverage !== 'complete';
    if (rows.length === 0) {
      state = partial ? { kind: 'empty', title: `No ${definition.title} loaded in the selected scope yet` } : { kind: 'empty' };
    } else if (match.rows.length === 0) {
      state = match.unavailable
        ? { kind: 'no-match', title: `No matches could be confirmed among loaded ${definition.title}` }
        : partial ? { kind: 'no-match', title: `No matches among loaded ${definition.title}` } : { kind: 'no-match' };
    } else {
      state = { kind: 'ready' };
    }

    footer = {
      shown: match.rows.length,
      total: partial || match.unavailable ? { kind: 'unknown', loaded: rows.length } : { kind: 'exact', value: rows.length },
      // Rows kept beside a failure say `Load failed` (slice 1a, the states table of 1.4); the footer has no action to retry with, so Refresh is the retry, and uses the source's own when it has one.
      status: match.unavailable ? { text: 'Some loaded rows could not be checked against the applied filters.' } : failure !== undefined ? { text: 'Load failed' } : refreshingWord ? { text: 'Refreshing…', busy: true } : undefined,
    };
  }

  // What is drawn and what may be acted on differ in a stale reply: it keeps its last rows on screen, and nothing may be done to them.
  const shown = (readable || retained) && match !== undefined && fault === undefined && refusal === undefined ? match.rows : undefined;
  const actionRows = readable ? shown : undefined;
  // The mark is for rows that are on screen, none of them for an empty reply. With nothing to keep, or beside a failure that is the page's body, there is nothing out of date to point at: the page says so itself.
  const stale = access === 'stale' && shown !== undefined && state.kind !== 'error'
    ? { label: `${definition.title} may be out of date. Showing the last results received. Refresh to update.` }
    : undefined;
  const localTools = scope !== undefined && query !== undefined && commit !== undefined && !keyRevoked && refusal === undefined;
  const pending = !inSnapshot && scope === undefined && state.kind === 'loading';
  const snapshotTools = facet !== undefined && (adapter !== undefined || inSnapshot);
  const toolbarVisible = pending || localTools || snapshotTools;
  const snapshotRows = snapshot?.kind === 'ready' ? snapshot.rows : NO_ROWS;
  const snapshotTable = useMemo<SnapshotTable | undefined>(() => projection === undefined ? undefined : {
    'data-ov-snapshot': '',
    rows: snapshotRows,
    getRowKey: snapshotRowKey,
    columns: projection,
    rowsAreImmutable: true,
  }, [projection, snapshotRows]);
  const snapshotRefresh = inSnapshot ? {
    // Hiding the document retires the reader even though the selection stays.
    scope: snapshot === undefined ? null : JSON.stringify([providerScope, snapshotValues]),
    run: async () => askSnapshot(true),
  } : undefined;
  const observedScope = acceptedSelection === undefined ? undefined : available?.scopeLabel;
  const snapshotStatus = inSnapshot ? (
    <div className={styles.snapshot} data-ov-part="snapshot-provenance">
      <p role="status">{snapshot?.kind === 'ready'
        ? `${snapshotLabel} snapshot · ${observedScope} · observed ${snapshotTime(snapshot.observedAt)} · Resource address order.`
        : `${snapshotLabel} snapshot${observedScope === undefined ? '' : ` · ${observedScope}`}.`} Not live. Live filters and sort do not apply.</p>
      <Button size="compact" variant="ghost" onClick={(event) => {
        event.currentTarget.closest('[data-ov-block="toolbar"]')?.querySelector<HTMLButtonElement>('[data-ov-part="add-filter"]')?.focus();
        selectSnapshot(NO_ROWS);
      }}>Return to live list</Button>
    </div>
  ) : undefined;
  return (
    <ListLayout
      {...shell}
      definition={definition}
      source={source}
      memory={memory}
      opened={opened}
      rows={shown ?? NO_ROWS}
      actionRows={actionRows}
      state={state}
      footer={footer}
      stale={stale}
      settled={actionRows !== undefined && match?.coverage === 'complete'}
      compact
      staleReply={access === 'stale'}
      scope={scope}
      appliedText={plan?.text ?? ''}
      appliedFilter={appliedFilter}
      verifyFilter={scope === undefined || actionRows === undefined || (!selectable && shell.withMenus === undefined) ? undefined
        : () => verifyAuthority(memory === undefined ? remembered : memory.read(), scope)}
      snapshotTable={snapshotTable}
      snapshotRefresh={snapshotRefresh}
      refreshAvailability={inSnapshot ? (snapshotBlocked !== undefined || (snapshot?.kind === 'failed' && !snapshot.retryable) ? 'blocked' : 'allowed')
        : access === 'denied' ? 'denied' : refusal !== undefined ? 'blocked'
          : failure?.retry !== undefined || access === 'readable' || access === 'stale' ? 'allowed' : 'unavailable'}
      toolbar={toolbarVisible || snapshotStatus !== undefined ? (
        <>
          {!toolbarVisible ? null : (
            // Keep the first-frame toolbar, draft, and focus when the live rows arrive.
            <FilterListToolbar key={toolbarKey} contextKey={scope ?? PENDING_SCOPE} title={definition.title} catalog={catalog}
              publication={scope === undefined ? PENDING_PUBLICATION : publication} applied={query ?? EMPTY_LIST_FILTER} plan={plan ?? pendingPlan}
              faultReason={faultReason} pending={pending} onActiveHintFault={setHintFault} commit={commit ?? NO_COMMIT} pinned={pinned} pin={pin}
              localEnabled={localTools && !inSnapshot}
              snapshot={facet === undefined ? undefined : { field: facet.id, selected: snapshotValues, scopeLabel: available?.scopeLabel,
                blocked: snapshotBlocked, view: snapshot, counts, onDemand: setPickerOpen, onSelect: selectSnapshot, retry: retrySnapshot }} />
          )}
          {snapshotStatus}
        </>
      ) : undefined}
    />
  );
}

type CollectionProps<TRow> = ListMenus<TRow> & {
  readonly definition: ListPageDefinition<TRow>;
  readonly state: DataViewState;
  readonly rows: readonly TRow[];
  readonly actionRows?: readonly TRow[] | undefined;
  readonly scope?: string | undefined;
  readonly selection?: ListSelectionOptions<TRow> | undefined;
  readonly appliedText?: string;
  readonly appliedFilter?: string | null;
  readonly ready?: boolean;
  readonly settled?: boolean;
  readonly verifyFilter?: (() => boolean) | undefined;
  readonly commands?: PageHeaderCommands | undefined;
  readonly sort?: DataTableSort | undefined;
  readonly onSortChange?: ((next: DataTableSort) => void) | undefined;
  readonly operation?: PageHeaderProps['operation'];
  readonly quickFilters?: DataViewProps<TRow>['quickFilters'];
  readonly toolbar?: ReactNode;
  /**
   * The rows on screen may be out of date: the header says so with the kit's indicator once that has lasted `STALE_GRACE_MS`, and the rows stay. From the first moment nothing may be done to them, and nothing the page drew for them leaves: the selection column,
   * the header's commands and the page's own row menu stay where they are, unavailable for the label, which says what to do. The selection is cleared, as it is for any rows that are not vouched for.
   */
  readonly stale?: PageHeaderProps['stale'];
  readonly footer?: Footer | undefined;
  readonly compact?: boolean;
  readonly snapshotTable?: SnapshotTable | undefined;
};

/** Do not mount a plugin list hook to recover from saved state that its definition cannot apply. */
export function ListStatusPage<TRow>({ definition, state }: Pick<CollectionProps<TRow>, 'definition' | 'state'>) {
  return <ListCollection definition={definition} rows={NO_ROWS} state={state} />;
}

type ListLayoutProps<TRow> = ListShellProps<TRow> &
  Omit<CollectionProps<TRow>, 'commands' | 'operation' | 'sort' | 'onSortChange' | 'ready' | 'settled'> & {
    readonly opened: unknown;
    readonly source: ListSource<TRow>;
    readonly settled: boolean;
    readonly refreshAvailability?: 'allowed' | 'unavailable' | 'denied' | 'blocked';
    /** The reply the page draws is stale, with rows kept or none (an empty state, a skeleton, a failure): Refresh is how the person asks again, and only their own refresh under way holds it, whatever the source reports (`refreshing`, loading). */
    readonly staleReply?: boolean;
    readonly snapshotRefresh?: { readonly scope: string | null; readonly run: () => Promise<void> } | undefined;
  };

function ListLayout<TRow>({ definition, source, memory, opened, settled, scope, refreshAvailability = 'allowed', staleReply = false, snapshotRefresh, verifyFilter, actionRows, withMenus, ...collection }: ListLayoutProps<TRow>) {
  const [chosenSort, setChosenSort] = useState<DataTableSort | undefined>(() => keptSort(definition.columns, opened));
  const page = useRef<HTMLDivElement>(null);
  const snapshotMode = snapshotRefresh !== undefined;
  const previousMode = useRef(snapshotMode);
  // The same region serves both row sets. Reset its offset on a mode change,
  // then let the live list restore its own saved position.
  useLayoutEffect(() => {
    if (previousMode.current === snapshotMode) {
      return;
    }

    previousMode.current = snapshotMode;
    const region = page.current?.querySelector<HTMLElement>('[data-ov-part="body"] [role="region"]');
    if (region != null) {
      region.scrollTop = 0;
      region.scrollLeft = 0;
    }
  }, [snapshotMode]);
  // Rows on screen that nothing vouches for (a stale reply's last rows): the table is there, so the list restores its scroll and records it as it does for a readable one.
  const kept = collection.stale !== undefined;
  const asks = snapshotRefresh === undefined && (kept || staleReply);
  const availability = collection.compact === true ? (actionRows === undefined && !kept ? 'suspended' : 'readable') : undefined;
  const scroll = useScrollMemory({ root: page, memory, opened, label: definition.title, settled, availability });
  const sort = sortInForce(definition.columns, chosenSort, definition.defaultSort);
  const feedback = useRefreshFeedback({
    title: definition.title, refresh: snapshotRefresh?.run ?? source.refresh,
    // A list that is still stale when the felt time ends was not brought up to date: it is not acknowledged as updated.
    failed: collection.state.kind === 'error' || (snapshotRefresh === undefined && (source.state.kind === 'failed' || availability === 'suspended' || asks)),
    scope: snapshotRefresh !== undefined ? snapshotRefresh.scope : refreshAvailability === 'denied' ? null : scope,
    acknowledge: definition.refreshNotice !== 'none',
  });
  const failedRefresh = feedback.operation?.state === 'failed';
  const recovery = collection.compact === true && collection.state.kind === 'error' ? collection.state.onRetry : undefined;
  // Keep the native button focused during handoff. A terminal denial cannot start or retry a refresh. A list whose reply is stale can always ask again, whatever it draws (rows kept, an empty state, a skeleton, the failure): only the person's own refresh under way holds
  // the command, so that being stale, and what the source reports of it (`refreshing`, loading), is never a reason against the one command that ends it.
  const disabledReason = refreshAvailability === 'denied' ? 'Access denied'
    : (asks ? refreshReason(feedback.felt, false) : refreshReason(feedback.felt || (snapshotRefresh === undefined && source.refreshing),
      (snapshotRefresh === undefined && source.state.kind === 'loading') || (collection.compact === true && collection.state.kind === 'loading')))
      ?? (refreshAvailability === 'blocked' || (refreshAvailability === 'unavailable' && !failedRefresh) ? 'Data is unavailable' : undefined);
  const showFeedback = refreshAvailability === 'allowed' || (refreshAvailability === 'unavailable' && (feedback.felt || failedRefresh));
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
  if (collection.compact === true && operation?.state === 'failed' && (disabledReason !== undefined || recovery !== undefined)) {
    const retry = operation.actions?.[0];
    if (retry !== undefined) {
      operation = { ...operation, actions: [{ ...retry, onSelect: utility.onSelect, disabledReason }] };
    }
  }

  const sortBy = (next: DataTableSort) => {
    setChosenSort(next);
    memory?.write(keepSort(memory.read(), next));
  };

  const menuScope = actionRows === undefined ? undefined : scope;
  const visibleRows = actionRows !== undefined && source.state.kind === 'ready' && !source.refreshing ? collection.rows : undefined;
  const draw = (menus?: ListMenus<TRow> & { readonly commands?: ListPageDefinition<TRow>['commands'] }) => (
    <ListCollection
      {...collection}
      {...menus}
      definition={definition}
      actionRows={actionRows}
      scope={scope}
      ready={visibleRows !== undefined}
      settled={settled}
      verifyFilter={verifyFilter}
      commands={{
        ...(actionRows === undefined ? (kept ? definition.commands : undefined) : menus === undefined ? definition.commands : menus.commands),
        utility,
      }}
      operation={operation}
      sort={sort}
      onSortChange={sortBy}
    />
  );
  return (
    <div className={styles.page} ref={page} onScrollCapture={availability === 'suspended' ? undefined : scroll.onScrollCapture} onPointerDownCapture={scroll.flush} onKeyDownCapture={scroll.flush}>
      {withMenus === undefined ? draw() : withMenus(actionRows, draw, menuScope, visibleRows, verifyFilter)}
      {/* Always mounted so assistive technology announces refresh updates, and the stale mark that appears. */}
      <span className={styles.live} role="status">
        {showFeedback && feedback.announcement !== '' ? feedback.announcement : staleSaid}
      </span>
    </div>
  );
}

function ListCollection<TRow>({
  definition, rows, actionRows, scope, selection: options, appliedText = '', appliedFilter = null, ready = false, settled = false, verifyFilter,
  state, commands, operation, stale, sort, onSortChange, quickFilters, toolbar, footer, compact, snapshotTable, extendRowMenu, extendMenu, tableData, onRowActivate, selectionHint,
}: CollectionProps<TRow>) {
  const { getRowKey } = definition;
  const menuScope = actionRows === undefined ? undefined : scope;
  const hasOptions = options !== undefined && actionRows !== undefined;
  const enabled = hasOptions && options.actions.length !== 0;
  // Rows that stay on screen because they may be out of date have no authority: nothing may be done to them, and nothing drawn for them leaves, so that the page does not move when authority goes and comes back. What the person could do stays
  // where it was, unavailable for the mark's label, which says what to do; what the host and the extensions would add is made from rows that may be acted on, and these may not.
  const heldReason = actionRows === undefined ? stale?.label : undefined;
  const drawn = options !== undefined && options.actions.length !== 0 && (hasOptions || heldReason !== undefined);
  const hostScope = options?.scope;
  const getRowIdentity = options?.getRowIdentity;
  const capture = options?.capture;
  const rowItems = options?.rowItems;
  // A return to an earlier query or readable scope must not revive a row action captured there.
  const selectionScope = useMemo(() => hasOptions ? {
    scope, hostScope, text: appliedText, filter: appliedFilter,
  } : undefined, [hasOptions, scope, hostScope, appliedText, appliedFilter]);
  const selectionRows = useMemo(() => hasOptions ? { rows, rowsKey: Symbol() } : undefined, [hasOptions, rows]);
  const live = useMemo(() => selectionRows === undefined || selectionScope === undefined ? undefined : {
    ...selectionRows, scope: selectionScope, text: selectionScope.text, filter: selectionScope.filter,
    enabled, ready, settled: ready && settled, getRowKey, getRowIdentity, capture,
  }, [selectionRows, selectionScope, enabled, ready, settled, getRowKey, getRowIdentity, capture]);
  const selected = useListSelection(live);

  const authority = useRef<SelectionAuthority | undefined>(undefined);
  useLayoutEffect(() => {
    authority.current = selectionScope === undefined ? undefined : { scope: selectionScope, ready, verifyFilter };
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

  const selectionReason = heldReason ?? (!ready ? 'Wait for the list to finish loading.'
    : selected.unavailable ? 'Some selected rows are hidden, changed, or unavailable. Clear selection or select rows again.'
      : undefined);
  // A long reason goes in the footer lane (ellipsised), not in a command face, so making a selection does not take height from the table.
  const selectionStatus = selected.count === 0 ? undefined : selectionReason ?? options?.actions.find(action =>
    action.disabledReason === undefined && action.limit !== undefined && selected.count > action.limit.max,
  )?.limit?.reason ?? selected.captureReason;
  const identityText = drawn ? definition.columns.find(column => column.fit === 'id')?.text : undefined;
  // The header's checkbox stays with the column, for rows that are on screen: held rows have no selection to read it from, and it reads as nothing selected.
  const allState = heldReason === undefined ? selected.all : rows.length === 0 ? undefined : false;
  const hinted = !drawn && selectionHint !== undefined && selectionHint.length !== 0 && state.kind !== 'error';
  // The column is the table's: where the page shows no table (a failure) there is none to keep. While the rows load the table is drawn with its header, so the column is there.
  const selection = drawn && state.kind !== 'error' ? {
    selected: selected.checked,
    label: (row: TRow) => `Select ${rowName(definition.rowLabel, row) ?? identityName(identityText, row) ?? definition.nouns.one}`,
    onToggle: (row: TRow) => {
      if (canSelect()) {
        selected.toggle(row);
      }
    },
    all: allState === undefined ? undefined : {
      state: allState,
      label: 'Select all loaded rows',
      onToggle: () => {
        if (canSelect()) {
          selected.toggleAll();
        }
      },
    },
    disabledReason: heldReason ?? (ready ? undefined : 'Wait for the list to finish loading.'),
  } : hinted ? {
    // While the rows load, the table keeps the selection column the page offered when it was last ready (its checkboxes do nothing), so no header or cell moves when the rows arrive.
    selected: NO_SELECTED,
    label: (row: TRow) => `Select ${rowName(definition.rowLabel, row) ?? definition.nouns.one}`,
    onToggle: () => undefined,
    all: undefined,
    disabledReason: 'Wait for the list to finish loading.',
  } : undefined;
  // What keeps an action from running, other than the page's own reasons: the plugin's say on the batch, which can change without a render of ours, so it is read through the plugin's subscription.
  const disabledOf = (action: ListSelectionAction<TRow>) => selectionReason ?? action.disabledReason
    ?? (action.limit !== undefined && selected.count > action.limit.max ? action.limit.reason : capture?.action === action.id ? selected.captureReason : undefined);
  const blocked = useSyncExternalStore(options?.subscribe ?? noSubscription, () => options === undefined ? '' : options.actions.map(action => (
    action.blocked !== undefined && disabledOf(action) === undefined && selected.hasBlocked(action.id, action.blocked.includes) ? '1' : '0'
  )).join(''));
  const selectionFooter = !drawn ? undefined : {
    count: selected.count,
    onClear: (event: MouseEvent<HTMLButtonElement>) => {
      focusList(event.currentTarget);
      selected.clear();
    },
    onFocusLost: focusList,
    actions: selected.count === 0 ? undefined : options.actions.map((action, index) => ({
      id: action.id,
      label: action.label,
      icon: action.icon,
      tone: action.tone,
      busy: action.busy,
      disabledReason: disabledOf(action) ?? (blocked[index] === '1' ? action.blocked?.reason : undefined),
      onSelect: () => {
        const batch = takeBatch();
        if (batch !== undefined) {
          action.onSelect(batch);
        }
      },
    })),
  };
  const toolbarContent = compact === true || toolbar === undefined ? toolbar : (
    <WorkspaceToolbar label={`Search and filter ${definition.title}`}>{toolbar}</WorkspaceToolbar>
  );

  const opening = useRef<{ readonly row: TRow; readonly selectionScope: Record<string, unknown> | undefined; readonly dismiss: () => void } | undefined>(undefined);
  // Check identity only while a menu is open. An immutable row can survive a watch patch or sort by reference.
  useLayoutEffect(() => {
    const target = opening.current;
    if (target === undefined) {
      return;
    }

    const actionUnavailable = target.selectionScope !== undefined
      && (!ready || rowItems === undefined || target.selectionScope !== selectionScope || (actionRows !== rows && !rows.includes(target.row)));
    if (!actionRows?.includes(target.row) || actionUnavailable) {
      target.dismiss();
    }
  }, [actionRows, ready, rowItems, rows, selectionScope]);
  useLayoutEffect(() => () => opening.current?.dismiss(), []);

  const rowMenu = useMenu((key) => {
    if (heldReason !== undefined) {
      const held = key === undefined ? undefined : rows.find((candidate) => getRowKey(candidate) === key);
      const items = held === undefined ? NO_ITEMS : ownItems(definition, held);
      return items.length === 0 ? null : withheldItems(items, heldReason);
    }

    const row = key === undefined ? undefined : actionRows?.find((candidate) => getRowKey(candidate) === key);
    if (key === undefined || row === undefined) {
      return null;
    }

    const rowAction = ready && rowItems !== undefined && (actionRows === rows || rows.includes(row)) ? rowItems : undefined;
    if (rowAction === undefined ? verifyFilter?.() === false : !canSelect()) {
      return null;
    }

    const added = rowAction?.(row, guardBatch(selected.rowBatch(row, key), authority, selectionScope));
    const own = ownItems(definition, row);
    const items = added === undefined || added.length === 0 ? own : [...own, ...added];
    const actionScope = items === own ? undefined : selectionScope;
    const menu = extendRowMenu === undefined ? items : extendRowMenu(row, items);
    if (!compact && actionScope === undefined) {
      return menu;
    }

    return {
      items: 'subscribe' in menu ? menu.items : menu,
      subscribe(update) {
        const target = { row, selectionScope: actionScope, dismiss: () => {
          update(null);
        } };
        opening.current = target;
        const unsubscribe = 'subscribe' in menu ? menu.subscribe(update) : undefined;
        return (selected) => {
          if (opening.current === target) {
            opening.current = undefined;
          }

          unsubscribe?.(selected);
        };
      },
    };
  }, menuScope);

  const view = {
    label: definition.title,
    header: <PageHeader title={definition.title} tile={definition.tile} commands={commands} extendMenu={actionRows === undefined ? undefined : extendMenu} menuRevision={menuScope} operation={operation} stale={stale} />,
    quickFilters,
    toolbar: toolbarContent,
    toolbarLayout: compact ? 'compact' as const : undefined,
    footer: {
      ...(footer ?? HIDDEN_COUNT), noun: definition.nouns.one, plural: definition.nouns.other, selection: selectionFooter,
      status: footer?.status ?? (selectionStatus === undefined ? undefined : { text: selectionStatus }),
    },
    hideFooter: footer === undefined,
    state,
  };
  return snapshotTable !== undefined ? <DataView<SnapshotRow> {...view} table={snapshotTable} /> : (
    <DataView<TRow> {...view} table={{
      ...tableData,
      rows,
      getRowKey,
      columns: definition.columns,
      lines: definition.lines,
      rowGlyph: definition.rowGlyph,
      sort,
      onSortChange,
      rowsAreImmutable: true,
      onRowActivate: onRowActivate === undefined ? undefined : (row) => {
        onRowActivate(row);
      },
      selection,
      rowMenu: (heldReason === undefined
        ? actionRows !== undefined && (definition.rowMenu !== undefined || extendRowMenu !== undefined || (ready && rowItems !== undefined))
        : definition.rowMenu !== undefined) ? rowMenu : undefined,
    }} />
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
      return items as readonly MenuItem[];
    }

    throw new TypeError('rowMenu answered something that is not a list of menu items');
  } catch (error) {
    if (!said.has(definition)) {
      said.add(definition);
      console.error(`[page] ${definition.title}: its rowMenu failed, so its rows have no menu items of their own`, error);
    }

    return NO_ITEMS;
  }
}
