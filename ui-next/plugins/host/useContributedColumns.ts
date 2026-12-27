import type { DataTableLayout } from '@omniviewdev/kit';
import type { ListPageViewV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import type { PageMemory } from '../../page';
import type { ColumnLayoutBinding } from '../../page/columnLayout';
import { FIRST_READ_MS } from '../../page/columnLayout/store';
import { OFFERED_COLUMN, type LinkedColumns } from '../../page/linkedColumns';
import type { ColumnsFollower, ContributedColumns } from './contributedColumns';
import { ExtensionAuthorityContext } from './extensionAuthorityContext';
import type { WindowGraph } from './graphHost';
import type { PluginEntry } from './pluginStore';

/** Whether a layout has a ticked column of another plugin. */
const ticks = (layout: DataTableLayout | undefined): boolean => layout?.order?.some(id => id.startsWith(OFFERED_COLUMN) && layout.hidden?.includes(id) !== true) === true;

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
  /** The person's linked columns, which the columns of plugins stand after. */
  readonly linked: LinkedColumns<TRow> | undefined;
};

export type Contributed<TRow> = {
  /** The linked columns and those of plugins, as the list takes them. */
  readonly columns: LinkedColumns<TRow> | undefined;
  /** A ticked column is on its way: the list waits, as for the layout, so that the column is there from its first frame. */
  readonly waiting: boolean;
  /** The list is sorted by a ticked column whose values are on their way: its rows wait, so that they are drawn once. */
  readonly held: boolean;
};

/**
 * The columns that other plugins add to a list of one type. They, their cells and their reads are made in one module (`contributedColumns.tsx`) that comes when a person has ticked one, or opens the Columns command: a list where nobody did either costs
 * no module, no call and no node. The entry of the window holds this alone.
 */
export function useContributedColumns<TRow>(list: ContributedList<TRow>): Contributed<TRow> {
  const { window, pluginID, readIn, resourceType, recordOf, rows, columnLayout, choosing, linked } = list;
  const authority = useContext(ExtensionAuthorityContext);
  const active = authority !== null && readIn !== undefined && resourceType?.startsWith('type:') === true && columnLayout !== undefined;
  const ticked = useSyncExternalStore(columnLayout?.store.subscribe ?? NEVER, () => ticks(columnLayout?.store.snapshot(columnLayout.scope).layout));
  // Once the module is brought it stays for the list: a person who unticks the last column finds it offered still.
  const [brought, setBrought] = useState(false);
  if (!brought && active && ticked) {
    setBrought(true);
  }

  const latest = useRef(list);
  useLayoutEffect(() => {
    latest.current = list;
  });
  const follower = useRef<ColumnsFollower>(undefined);
  const [published, setPublished] = useState<ContributedColumns<TRow>>();
  const load = active && (brought || ticked);
  useEffect(() => {
    if (!load) {
      return undefined;
    }

    let live = true;
    void import('./contributedColumns').then(({ followContributed }) => {
      if (live) {
        follower.current = followContributed<TRow>(authority, latest, setPublished);
      }
    }, () => undefined);
    return () => {
      live = false;
      follower.current?.stop();
      follower.current = undefined;
      setPublished(undefined);
    };
  }, [load, authority, window, pluginID, readIn, resourceType]);
  // A page may give its `record` later than its rows, and a new function on every render: only that it came is followed.
  const vouches = recordOf !== undefined;
  useEffect(() => {
    follower.current?.update();
  }, [rows, vouches, linked]);
  const [over, setOver] = useState(() => !choosing && !ticked);
  if (!over && !choosing && (!ticked || published !== undefined)) {
    setOver(true);
  }

  const waiting = !over && ticked && published === undefined;
  useEffect(() => {
    if (!waiting) {
      return undefined;
    }

    const timer = setTimeout(setOver, FIRST_READ_MS, true);
    return () => {
      clearTimeout(timer);
    };
  }, [waiting]);
  // What stands for the columns until their module is there: the Columns command asks it what is offered, which brings the module.
  const coming = useMemo<LinkedColumns<TRow> | undefined>(() => (active ? {
    follower: linked?.follower,
    columns: layout => linked?.columns(layout) ?? [],
    offered: () => {
      if (authority.point('host/list-column').length > 0) {
        queueMicrotask(() => {
          setBrought(true);
        });
      }

      return linked?.offered() ?? [];
    },
    refreshing: read => linked?.refreshing(read) ?? read,
  } : linked), [active, authority, linked]);
  return { columns: published ?? coming, waiting, held: published?.holds(rows) === true };
}
