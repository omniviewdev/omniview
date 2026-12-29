import type { DataTableLayout } from '@omniviewdev/kit';
import type { ListPageViewV1 } from '@omniviewdev/runtime/ui/pages/v1';
import {
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
} from 'react';
import type { PageMemory } from '../../../page';
import type { ColumnLayoutBinding } from '../../../page/columnLayout';
import type { DrawnRows } from '../../../page/drawnRows';
import { FIRST_READ_MS } from '../../../page/columnLayout/store';
import { OFFERED_COLUMN, type LinkedColumns } from '../../../page/linkedColumns';
import type { ColumnsFollower, ContributedColumns } from './contributedColumns';
import { ExtensionAuthorityContext } from '../extensions/extensionAuthorityContext';
import type { WindowGraph } from '../relationships/graphHost';
import type { PluginEntry } from '../../loader/pluginStore';

/** Whether a layout has a ticked column of another plugin. */
const ticks = (layout: DataTableLayout | undefined): boolean =>
  layout?.order?.some(
    (id) => id.startsWith(OFFERED_COLUMN) && layout.hidden?.includes(id) !== true,
  ) === true;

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
  /** Which rows are on screen. */
  readonly drawn: DrawnRows<TRow>;
  /** The person's linked columns, which the columns of plugins stand after. */
  readonly linked: LinkedColumns<TRow> | undefined;
};

/**
 * The columns that other plugins add to a list of one type. They, their cells and their reads are made in one module (`contributedColumns.tsx`) that comes when a person has ticked one, or opens the Columns command: a list where nobody did either costs
 * no module, no call and no node. The entry of the window holds this alone. `waiting`: a ticked column, or the order it gives, is on its way, so that the list is first drawn with it.
 */
export function useContributedColumns<TRow>(list: ContributedList<TRow>) {
  const { window, pluginID, readIn, resourceType, columnLayout, linked } = list;
  const authority = useContext(ExtensionAuthorityContext);
  const active =
    authority !== null &&
    readIn !== undefined &&
    resourceType?.startsWith('type:') === true &&
    columnLayout !== undefined;
  const ticked = useSyncExternalStore(columnLayout?.store.subscribe ?? NEVER, () =>
    ticks(columnLayout?.store.snapshot(columnLayout.scope).layout),
  );
  const [asked, setAsked] = useState(false);
  // `null`: the module did not come in as long as the layout is waited for.
  const [published, setPublished] = useState<ContributedColumns<TRow> | null>();
  // Once the module is brought it stays for the list: a person who unticks the last column finds it offered still.
  const load = active && (asked || ticked || published !== undefined);

  const latest = useRef(list);
  const follower = useRef<ColumnsFollower>(undefined);
  useLayoutEffect(() => {
    latest.current = list;
    follower.current?.update();
  });
  useEffect(() => {
    if (!load) {
      return undefined;
    }

    let live = true;
    const late = setTimeout(
      setPublished,
      FIRST_READ_MS,
      (made?: ContributedColumns<TRow> | null) => made ?? null,
    );
    void import('./contributedColumns').then(
      ({ followContributed }) => {
        if (live) {
          follower.current = followContributed<TRow>(authority, latest, setPublished);
        }
      },
      (error: unknown) => {
        console.warn('[plugins] the columns of plugins could not be loaded', error);
      },
    );
    return () => {
      live = false;
      clearTimeout(late);
      follower.current?.stop();
      follower.current = undefined;
      setPublished(undefined);
    };
  }, [load, authority, window, pluginID, readIn, resourceType]);
  // What stands for the columns until their module is there: the Columns command asks it what is offered, which brings the module.
  const coming = useMemo<LinkedColumns<TRow> | undefined>(
    () =>
      active
        ? {
            follower: linked?.follower,
            columns: (layout) => linked?.columns(layout) ?? [],
            offered: () => {
              if (authority.point('host/list-column').length > 0) {
                queueMicrotask(() => {
                  setAsked(true);
                });
              }

              return linked?.offered() ?? [];
            },
            refreshing: (read) => linked?.refreshing(read) ?? read,
          }
        : linked,
    [active, authority, linked],
  );
  const { recordOf } = list;
  const columns = useMemo<LinkedColumns<TRow> | undefined>(
    () =>
      published
        ? { ...published, columns: (layout) => published.columns(layout, recordOf) }
        : coming,
    [published, coming, recordOf],
  );
  return {
    columns,
    waiting: active && ticked && (published === undefined || published?.holds(list.rows) === true),
  };
}
