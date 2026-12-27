import type { DataTableLayout } from '@omniviewdev/kit';
import type { ListPageViewV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { createElement, Fragment, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import type { PageMemory } from '../../page';
import type { ColumnLayoutBinding } from '../../page/columnLayout';
import { FIRST_READ_MS } from '../../page/columnLayout/store';
import { OFFERED_COLUMN, type LinkedColumns } from '../../page/linkedColumns';
import type { ColumnsFollower, ContributedColumns } from './contributedColumns';
import { ExtensionAuthorityContext } from './extensionAuthorityContext';
import type { WindowGraph } from './graphHost';
import type { PluginEntry } from './pluginStore';

/** The ticked columns of other plugins in a layout, as one text. */
const tickedOf = (layout: DataTableLayout | undefined): string => layout?.order?.filter(id => id.startsWith(OFFERED_COLUMN) && layout.hidden?.includes(id) !== true).join('\n') ?? '';

const NEVER = (): (() => void) => () => undefined;

export type ContributedList<TRow> = {
  readonly window: WindowGraph | undefined;
  readonly entries: readonly PluginEntry[];
  readonly pluginID: string;
  readonly readIn: string | undefined;
  readonly resourceType: string | undefined;
  readonly recordOf: ListPageViewV1<TRow>['record'];
  readonly rows: readonly TRow[] | undefined;
  readonly columnLayout: ColumnLayoutBinding | undefined;
  readonly memory: PageMemory | undefined;
  /** Whether the person's layout is still being read. */
  readonly choosing: boolean;
};

export type Contributed<TRow> = {
  readonly columns: LinkedColumns<TRow> | undefined;
  /** A ticked column's module is on its way: the list waits, as for the layout, so that the column is there from its first frame. */
  readonly waiting: boolean;
  /** The list is sorted by a ticked column whose values are on their way: its rows wait, so that they are drawn once. */
  readonly held: boolean;
};

/** Whether the list is still `wanted` to wait: until it first is not, and for no longer than the layout is waited for. `possible` says whether it ever could: a list that never waits is drawn no second time for this. */
function useFirstWait(possible: boolean, wanted: boolean, settled: boolean): boolean {
  const [over, setOver] = useState(() => !possible || (settled && !wanted));
  if (!over && settled && !wanted) {
    setOver(true);
  }

  const waits = !over && wanted;

  useEffect(() => {
    if (!waits) {
      return undefined;
    }

    const timer = setTimeout(() => {
      setOver(true);
    }, FIRST_READ_MS);
    return () => {
      clearTimeout(timer);
    };
  }, [waits]);
  return waits;
}

/**
 * The columns that other plugins add to a list of one type. They, their cells and their reads are made in one module (`contributedColumns.tsx`) that comes when a person has ticked one, or opens the Columns command: a list where nobody did either costs
 * no module, no call and no node. The entry of the window holds this alone.
 */
export function useContributedColumns<TRow>({ window, entries, pluginID, readIn, resourceType, recordOf, rows, columnLayout, memory, choosing }: ContributedList<TRow>): Contributed<TRow> {
  const authority = useContext(ExtensionAuthorityContext);
  const active = authority !== null && readIn !== undefined && resourceType?.startsWith('type:') === true && columnLayout !== undefined;
  const ticked = useSyncExternalStore(columnLayout?.store.subscribe ?? NEVER, () => tickedOf(columnLayout?.store.snapshot(columnLayout.scope).layout));
  // Once the module is brought it stays for the list: a person who unticks the last column finds it offered still.
  const [brought, setBrought] = useState(false);
  if (!brought && active && ticked !== '') {
    setBrought(true);
  }

  const load = active && (brought || ticked !== '');
  const listed = `${readIn ?? ''}\n${resourceType ?? ''}`;
  const latestRecord = useRef(recordOf);
  const latestEntries = useRef(entries);
  const latestRows = useRef(rows);
  const following = useRef<ColumnsFollower<TRow>>(undefined);
  const [published, setPublished] = useState<{ readonly listed: string; readonly columns: ContributedColumns<TRow> }>();
  useLayoutEffect(() => {
    latestRecord.current = recordOf;
    latestEntries.current = entries;
    latestRows.current = rows;
  });
  useEffect(() => {
    if (!load) {
      return undefined;
    }

    let live = true;
    void import('./contributedColumns').then((module) => {
      if (live) {
        following.current = module.followContributed<TRow>({ authority, window, pluginID, connection: readIn, resourceType, recordOf: latestRecord, entries: latestEntries }, (columns) => {
          setPublished({ listed, columns });
        });
        following.current.setRows(latestRows.current ?? []);
      }
    }, () => undefined);
    return () => {
      live = false;
      following.current?.stop();
      following.current = undefined;
    };
  }, [load, authority, window, pluginID, readIn, resourceType, listed]);
  // A page may give its `record` later than its rows, and a new function on every render: only that it came is followed.
  const vouches = recordOf !== undefined;
  useEffect(() => {
    following.current?.setRows(rows ?? []);
  }, [rows, vouches]);

  // What stands for the columns until their module is there: the Columns command asks it what is offered, which brings the module.
  const coming = useMemo<LinkedColumns<TRow> | undefined>(() => (active ? {
    follower: null,
    columns: () => [],
    offered: () => {
      if (authority.point('host/list-column').length > 0) {
        queueMicrotask(() => {
          setBrought(true);
        });
      }

      return [];
    },
    refreshing: readRows => readRows,
  } : undefined), [active, authority]);
  const columns = active && published?.listed === listed ? published.columns : undefined;
  // The list waits for a ticked column: for the module, and for the window to have read what plugins offer, so that no column joins it on screen.
  const waiting = useFirstWait(active, ticked !== '' && columns?.known !== true, !choosing);
  const [sorted] = useState(() => (memory?.read() as { readonly sort?: { readonly column?: unknown } } | null | undefined)?.sort?.column);
  const has = rows !== undefined && rows.length > 0;
  const sortsAnother = typeof sorted === 'string' && sorted.startsWith(OFFERED_COLUMN);
  const held = useFirstWait(active && sortsAnother, sortsAnother && ticked.split('\n').includes(sorted) && columns?.ready !== true, !choosing && has);
  return { columns: columns ?? coming, waiting, held };
}

/** Two sources of added columns as one: the person's linked columns, then those of plugins. */
export function bothColumns<TRow>(first: LinkedColumns<TRow> | undefined, second: LinkedColumns<TRow> | undefined): LinkedColumns<TRow> | undefined {
  if (first === undefined || second === undefined) {
    return first ?? second;
  }

  return {
    follower: createElement(Fragment, null, first.follower, second.follower),
    columns: layout => [...first.columns(layout), ...second.columns(layout)],
    offered: () => [...first.offered(), ...second.offered()],
    refreshing: rows => first.refreshing(second.refreshing(rows)),
  };
}
