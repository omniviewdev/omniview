import { PendingValue } from '@omniviewdev/kit';
import type { ListPageViewV1 } from '@omniviewdev/runtime/ui/pages/v1';
import {
  createElement,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
} from 'react';
import type { ColumnLayoutBinding } from '../../../page/columnLayout';
import type { DrawnRows } from '../../../page/drawnRows';
import { MARKS_COLUMN, MARKS_WIDTH, type LinkedColumns } from '../../../page/linkedColumns';
import type { MarksFollower } from './rowMarks';

export type MarkedList<TRow> = {
  readonly pluginID: string;
  readonly readIn: string | undefined;
  readonly resourceType: string | undefined;
  readonly recordOf: ListPageViewV1<TRow>['record'];
  readonly columnLayout: ColumnLayoutBinding | undefined;
  readonly drawn: DrawnRows<TRow>;
  /** The person's linked columns, which the lane is told with. */
  readonly linked: LinkedColumns<TRow> | undefined;
};

/**
 * The lane, without its cells. Its header draws nothing and keeps the column's name. It is not `hideHeader`: a last fixed column without a word is taken for the row's commands, and would be given the menu button of the rows.
 */
export const LANE = {
  id: MARKS_COLUMN,
  header: 'Problems',
  head: createElement('span'),
  group: 'Marks',
  fit: 'fixed',
  width: MARKS_WIDTH,
  defaultHidden: true,
} as const;

const NEVER = (): (() => void) => () => undefined;

/**
 * The lane of marks of a list, with its linked columns. The reads and cells are one module (`rowMarks.tsx`) that comes when the person has ticked the lane or opens the Columns command: a list where nobody did either makes no call. A ticked lane
 * has its place and width from the first drawing, before that module is there.
 */
export function useRowMarks<TRow>(list: MarkedList<TRow>): LinkedColumns<TRow> | undefined {
  const { pluginID, readIn, resourceType, recordOf, columnLayout, drawn, linked } = list;
  const active =
    readIn !== undefined &&
    recordOf !== undefined &&
    resourceType?.startsWith('type:') === true &&
    columnLayout !== undefined;
  const ticked = useSyncExternalStore(columnLayout?.store.subscribe ?? NEVER, () => {
    const layout = columnLayout?.store.snapshot(columnLayout.scope).layout;
    return (
      layout?.order?.includes(MARKS_COLUMN) === true &&
      layout.hidden?.includes(MARKS_COLUMN) !== true
    );
  });
  const [asked, setAsked] = useState(false);
  const [follower, setFollower] = useState<{
    readonly of: string;
    readonly follower: MarksFollower<TRow>;
  }>();
  const load = active && (ticked || asked);
  const of = `${pluginID}\n${readIn ?? ''}\n${resourceType ?? ''}`;

  const latest = useRef(list);
  useLayoutEffect(() => {
    latest.current = list;
  });
  useEffect(() => {
    if (!load) {
      return undefined;
    }

    let stop: (() => void) | undefined;
    let live = true;
    void import('./rowMarks').then(
      ({ followMarks }) => {
        if (live) {
          // A new holder each time what the module answered last changes: the columns are others then.
          const made: MarksFollower<TRow> = followMarks<TRow>(latest, () => {
            setFollower({ of, follower: made });
          });
          stop = made.stop;
          setFollower({ of, follower: made });
        }
      },
      (error: unknown) => {
        console.warn('[plugins] the marks of rows could not be loaded', error);
      },
    );
    return () => {
      live = false;
      stop?.();
      setFollower(undefined);
    };
  }, [load, of]);

  return useMemo(() => {
    const here = follower?.of === of ? follower.follower : undefined;
    if (!active) {
      return linked;
    }

    const coming = { ...LANE, cell: () => createElement(PendingValue) };
    return {
      follower: linked?.follower,
      columns: (layout) => [
        ...(linked?.columns(layout) ?? []),
        ...(here === undefined ? (ticked ? [coming] : []) : here.columns(ticked, drawn)),
      ],
      offered: () => {
        queueMicrotask(() => {
          setAsked(true);
        });
        return [...(linked?.offered() ?? []), ...(here?.offered() ?? [])];
      },
      refreshing: (readRows) => {
        const read = linked?.refreshing(readRows) ?? readRows;
        return async () => {
          here?.refresh();
          await read();
        };
      },
    };
  }, [active, ticked, follower, of, linked, drawn]);
}
