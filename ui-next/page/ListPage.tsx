import { Button, DataView, PageHeader, SearchField, Text, WorkspaceToolbar, useMenu, type DataTableSort, type MenuItem, type MenuSource, type PageHeaderCommands, type PageHeaderProps } from '@omniviewdev/kit';
import { useCallback, useMemo, useRef, useState, useSyncExternalStore, type MouseEvent } from 'react';
import type { ResourceDeleteTargetV1 } from '../plugins/contract/v1';
import { cleanText } from '../shell/core/fields/text';
import type { ListPageDefinition, ListSource } from './definition';
import { keepFilter, keepSearch, keptFilter, keptSearch } from './kept';
import styles from './ListPage.module.css';
import type { PageMemory } from './memory';
import { refreshReason } from './refresh';
import { keepSort, keptSort, sortInForce } from './sort';
import { useRefreshFeedback } from './useRefreshFeedback';
import { SEARCH_DELAY_MS, useSearchDraft } from './useSearchDraft';
import { useScrollMemory } from './useScrollMemory';
import { deriveListView, normalizeSearch } from './view';

type ListDelete<TRow> = {
  readonly target: (row: TRow) => ResourceDeleteTargetV1 | undefined;
  readonly identity: (reference: ResourceDeleteTargetV1['reference']) => string;
  readonly requested: (key: string) => boolean;
  readonly subscribe: (listener: () => void) => () => void;
  readonly maxTargets: number;
  readonly ask: (targets: readonly ResourceDeleteTargetV1[], accepted: (keys: ReadonlySet<string>) => void, rowKeys: readonly string[]) => void;
};

export type ListPageProps<TRow> = {
  readonly definition: ListPageDefinition<TRow>;
  readonly source: ListSource<TRow>;
  /**
   * Where the page keeps what the person chose in it, for the host to give back when the page is drawn again (`PageMemory`): the sort, the search they applied, the quick filter, and where the table is
   * scrolled (H7). Absent: they live as long as the page is mounted. The page writes each when the person chooses it, and reads them once, when it opens.
   */
  readonly memory?: PageMemory | undefined;
  /**
   * What the host adds to a row's menu: called when the menu opens, with the row and the page's own items for it (`definition.rowMenu`), and answers the items to show, or a source of them that keeps the open menu current. Absent: a row's menu is the page's own, if it has one.
   * A page that has it has a menu on every row, whatever `rowMenu` is: a row with nothing to show opens none, and the table's own contextual menu is as it was.
   */
  readonly extendRowMenu?: ((row: TRow, own: readonly MenuItem[]) => readonly MenuItem[] | MenuSource) | undefined;
  /** What the host adds to the header's overflow menu, as `PageHeader` takes it. */
  readonly extendMenu?: PageHeaderProps['extendMenu'];
  /** Host-only: `data-*` of the table's region, for what marks a place on it (the overlay of the places plugins extend). */
  readonly tableData?: Readonly<Record<`data-${string}`, string | undefined>> | undefined;
  /** Host-only deletion actions for a list that publishes exact targets. */
  readonly deletion?: ListDelete<TRow> | undefined;
};

const NO_ITEMS: readonly MenuItem[] = [];

const NO_SELECTION: ReadonlyMap<string, string | undefined> = new Map();
const NO_SELECTED_KEYS: ReadonlySet<string> = new Set();
const noSubscription = () => () => undefined;

/** Only a receipt for the current selection changes the bulk action; row menus read receipts when opened. */
function useSelectionRequested<TRow>(selected: ReadonlyMap<string, string | undefined>, deletion: ListDelete<TRow> | undefined): boolean {
  return useSyncExternalStore(selected.size === 0 ? noSubscription : deletion?.subscribe ?? noSubscription, () => {
    for (const identity of selected.values()) {
      if (identity !== undefined && deletion?.requested(identity) === true) {
        return true;
      }
    }

    return false;
  });
}

function withoutAccepted(
  before: ReadonlyMap<string, string | undefined>,
  accepted: ReadonlySet<string>,
): ReadonlyMap<string, string | undefined> {
  let next: Map<string, string | undefined> | undefined;
  for (const [key, identity] of before) {
    if (identity !== undefined && accepted.has(identity)) {
      (next ??= new Map(before)).delete(key);
    }
  }

  return next === undefined ? before : next.size === 0 ? NO_SELECTION : next;
}

function targetFor<TRow>(deletion: ListDelete<TRow>, row: TRow): ResourceDeleteTargetV1 | undefined {
  try {
    return deletion.target(row);
  } catch {
    return undefined;
  }
}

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

/** Resolve the whole selection or none. Hidden, unavailable and replaced rows never enter an approved batch. */
function deletionTargets<TRow>(
  rows: readonly TRow[],
  getRowKey: (row: TRow) => string,
  selection: ReadonlyMap<string, string | undefined>,
  deletion: ListDelete<TRow>,
): { readonly targets: readonly ResourceDeleteTargetV1[]; readonly rowKeys: readonly string[] } | undefined {
  const targets: ResourceDeleteTargetV1[] = [];
  const rowKeys: string[] = [];
  for (const row of rows) {
    const key = getRowKey(row);
    if (!selection.has(key)) {
      continue;
    }

    const target = targetFor(deletion, row);
    if (target === undefined) {
      return undefined;
    }

    const identity = deletion.identity(target.reference);
    if (selection.get(key) !== identity) {
      return undefined;
    }

    targets.push(target);
    rowKeys.push(key);
    if (targets.length === selection.size) {
      return { targets, rowKeys };
    }
  }

  return undefined;
}

/**
 * The list page of a collection (slice 1a plan 1.1, 3.1): the page header with its Refresh command and its operation slot, the quick
 * filters, the toolbar with the search, the table, and the footer's count, in one pane (`DataView`). It is a pure function of its
 * definition, its source and what the person chose: it reads no data layer and knows no plugin. What the person typed (the search, the
 * chosen filter) and the sort they chose are the page's own state; what is listed, and whether it is all of it, is the source's.
 *
 * The sort is the table's work and the page's choice (K3a): the page holds the sort in force, which is what the person chose, else the
 * definition's `defaultSort`, and only ever a column that declares a sort key; the table sorts the rows by it (stably: a tie keeps the
 * source's order), says it in the header (`aria-sort`) and turns a column round on its second press. With no sort in force the rows are
 * the source's, in its order, and a list whose columns declare no key has no sort button at all.
 *
 * The search is applied 500 ms after the last key, at once on Enter or when it is cleared. A filter chosen twice is cleared. One Clear
 * filters command, in the toolbar, drops both (not the sort). The user's own Refresh is felt: the header's slot says "Refreshing…" and then "Updated".
 *
 * What the person chose is kept for the host to give back (H7, `kept.ts`): the sort, the applied search, the chosen filter and where the table is scrolled (`useScrollMemory`) are written as they change and read
 * once, as the page opens, so a page that is drawn again (Back, Forward, a reload, a page the keep-alive cap let go) is as it was left. Nothing is written when the page opens or while it is left alone.
 *
 * A row's context menu is ONE registration for the table (`useMenu`), made whether or not the page has a menu: the table marks its rows as triggers only when the definition has a `rowMenu` or the host an `extendRowMenu`, so a page that has neither draws every row as it did, and a row
 * that has one is a trigger by attributes, with no handler and no state of its own. The resolver runs when a menu opens: it finds the row of the key the table gives it, among the source's rows as they are then, and makes the items for that row alone.
 */
export function ListPage<TRow>({ definition, source, memory, extendRowMenu, extendMenu, tableData, deletion }: ListPageProps<TRow>) {
  // What the host held when the page was drawn: the sort, the search, the filter and the position it was left with. Read once.
  const [opened] = useState(() => memory?.read());
  const search = useSearchDraft(SEARCH_DELAY_MS, {
    initial: keptSearch(opened),
    onApply: (query) => {
      memory?.write(keepSearch(memory.read(), query));
    },
  });
  const [chosen, setChosen] = useState<string | null>(() => keptFilter(opened, definition.quickFilters?.filters));
  const [chosenSort, setChosenSort] = useState<DataTableSort | undefined>(() => keptSort(definition.columns, opened));
  // The value held for a selected row is its observed identity, never just the table's row key.
  const [selected, setSelected] = useState(NO_SELECTION);
  const selectedKeys = useMemo(() => selected.size === 0 ? NO_SELECTED_KEYS : new Set(selected.keys()), [selected]);
  const clearAccepted = useCallback((accepted: ReadonlySet<string>) => {
    setSelected(before => withoutAccepted(before, accepted));
  }, []);
  const page = useRef<HTMLDivElement>(null);
  const scroll = useScrollMemory({ root: page, memory, opened, label: definition.title, settled: source.complete && source.state.kind === 'ready' });
  const sort = sortInForce(definition.columns, chosenSort, definition.defaultSort);
  const failed = source.state.kind === 'failed';
  const feedback = useRefreshFeedback({ title: definition.title, refresh: source.refresh, failed });
  const selectionRequested = useSelectionRequested(selected, deletion);
  const view = deriveListView(definition, source, { text: normalizeSearch(search.query), filter: chosen });
  const { rows } = source;
  const deleteReady = source.state.kind === 'ready' && !source.refreshing;
  const targets = deletion !== undefined && deleteReady && !selectionRequested && selected.size > 0 && selected.size <= deletion.maxTargets
    ? deletionTargets(view.rows, definition.getRowKey, selected, deletion)
    : undefined;
  const deleteReason = deletion === undefined || targets !== undefined ? undefined
    : selected.size === 0 ? 'Select resources to delete.'
      : selected.size > deletion.maxTargets ? `Select at most ${deletion.maxTargets} resources to delete.`
        : !deleteReady ? 'Wait for the resource list to finish loading.'
          : 'Some selected resources are hidden, changed, or unavailable for deletion.';
  const identityText = deletion === undefined ? undefined : definition.columns.find(column => column.fit === 'id')?.text;
  const selection = deletion === undefined ? undefined : {
    selected: selectedKeys,
    label: (row: TRow) => `Select ${rowName(definition.rowLabel, row) ?? identityName(identityText, row) ?? definition.nouns.one}`,
    onToggle: (row: TRow) => {
      const key = definition.getRowKey(row);
      const target = targetFor(deletion, row);
      const identity = target === undefined ? undefined : deletion.identity(target.reference);
      setSelected(before => {
        const next = new Map(before);
        if (next.has(key)) {
          next.delete(key);
        } else {
          next.set(key, identity);
        }

        return next.size === 0 ? NO_SELECTION : next;
      });
    },
  };
  const rowMenu = useMenu((key) => {
    if (key === undefined) {
      return null;
    }

    const row = rows.find(candidate => definition.getRowKey(candidate) === key);
    if (row === undefined) {
      return null;
    }

    const own = ownItems(definition, row);
    if (deletion !== undefined) {
      const target = deleteReady ? targetFor(deletion, row) : undefined;
      const disabled = target === undefined ? 'This resource is unavailable for deletion.'
        : deletion.requested(deletion.identity(target.reference)) ? 'Deletion has already been requested.' : undefined;
      const action: MenuItem = {
        kind: 'action', id: '@host/delete', label: 'Delete', icon: 'trash', destructive: true, disabled,
        onSelect: () => {
          if (target !== undefined) {
            deletion.ask([target], clearAccepted, [key]);
          }
        },
      };
      const items = [...own, action];
      return extendRowMenu === undefined ? items : extendRowMenu(row, items);
    }

    return extendRowMenu === undefined ? own : extendRowMenu(row, own);
  });

  const commands: PageHeaderCommands = {
    ...definition.commands,
    utility: {
      id: 'refresh',
      label: `Refresh ${definition.title}`,
      icon: 'refresh',
      onSelect: feedback.ask,
      disabledReason: refreshReason(feedback.felt || source.refreshing, source.state.kind === 'loading'),
    },
  };

  const clear = (event: MouseEvent<HTMLButtonElement>) => {
    // The command is about to go: the focus goes back to the search it clears, as the mock's does, not to the page.
    const toolbar = event.currentTarget.closest('[role="group"]');
    search.clear();
    if (chosen !== null) {
      setChosen(null);
      memory?.write(keepFilter(memory.read(), null));
    }

    toolbar?.querySelector<HTMLInputElement>('input[type="search"]')?.focus();
  };

  // The person pressed a header: the table says which sort that makes (it turns a column round, or sorts another ascending); the page holds it and writes it down for the host to give back.
  const sortBy = (next: DataTableSort) => {
    setChosenSort(next);
    memory?.write(keepSort(memory.read(), next));
  };

  // The wrapper takes no room (`display: contents`): it is the element that hears the table's scrolling and the presses that may take the page away, and where the table is looked for to put it back.
  return (
    <div className={styles.page} ref={page} onScrollCapture={scroll.onScrollCapture} onPointerDownCapture={scroll.flush} onKeyDownCapture={scroll.flush}>
      <DataView<TRow>
        label={definition.title}
        header={<PageHeader title={definition.title} tile={definition.tile} commands={commands} extendMenu={extendMenu} operation={feedback.operation} />}
        quickFilters={
          view.quickFilters === undefined
            ? undefined
            : {
              label: view.quickFilters.label,
              total: view.quickFilters.total,
              filters: view.quickFilters.filters,
              selected: chosen,
              onSelect: (id) => {
                const next = id === null || id === chosen ? null : id;
                if (next !== chosen) {
                  setChosen(next);
                  memory?.write(keepFilter(memory.read(), next));
                }
              },
            }
        }
        toolbar={
          <WorkspaceToolbar
            label={`Search and filter ${definition.title}`}
            end={deletion === undefined ? undefined : (
              <>
                {selected.size === 0 ? null : (
                  <>
                    <Text tone="muted">{selected.size} selected</Text>
                    <Button variant="ghost" size="compact" onClick={(event) => {
                      event.currentTarget.closest('[role="group"]')?.querySelector<HTMLInputElement>('input[type="search"]')?.focus();
                      setSelected(NO_SELECTION);
                    }}>Clear selection</Button>
                  </>
                )}
                {selected.size > deletion.maxTargets ? <Text tone="muted">{deleteReason}</Text> : null}
                <Button
                  tone="danger"
                  icon="trash"
                  size="compact"
                  disabledReason={deleteReason}
                  onClick={() => {
                    if (targets !== undefined) {
                      deletion.ask(targets.targets, clearAccepted, targets.rowKeys);
                    }
                  }}
                >Delete selected</Button>
              </>
            )}
          >
            <SearchField label={`Search ${definition.title}`} value={search.draft} onValueChange={search.change} onSubmit={search.flush} />
            {view.active ? (
              <Button variant="ghost" size="compact" icon="close" onClick={clear}>
                Clear filters
              </Button>
            ) : null}
          </WorkspaceToolbar>
        }
        table={{
          ...tableData,
          rows: view.rows,
          getRowKey: definition.getRowKey,
          columns: definition.columns,
          lines: definition.lines,
          sort,
          onSortChange: sortBy,
          rowsAreImmutable: true,
          selection,
          rowMenu: definition.rowMenu === undefined && extendRowMenu === undefined && deletion === undefined ? undefined : rowMenu,
        }}
        footer={{ shown: view.footer.shown, total: view.footer.total, noun: definition.nouns.one, plural: definition.nouns.other }}
        state={view.state}
      />
      {/* Always in the page, empty at rest: a live region that appears together with its text is not announced. */}
      <span className={styles.live} role="status">
        {feedback.announcement}
      </span>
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
