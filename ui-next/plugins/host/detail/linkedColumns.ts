import type { ListPageViewV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import type { DrawnRows } from '../../../page/drawnRows';
import type { LinkedColumns } from '../../../page/linkedColumns';
import type { WindowGraph } from '../relationships/graphHost';

/**
 * The linked columns of a list whose rows the page vouches for with a record, in a window that reads the graph. They, their cells and their reads are made in one module (`rowReads.tsx`) that comes with the first such list: the entry of
 * the window holds this alone.
 */
export function useLinkedColumns<TRow>(
  window: WindowGraph | undefined,
  pluginID: string,
  readIn: string | undefined,
  recordOf: ListPageViewV1<TRow>['record'],
  rows: readonly TRow[] | undefined,
  drawn: DrawnRows<TRow>,
): LinkedColumns<TRow> | undefined {
  // A page may give a new function on every render: what follows the list reads the latest.
  const latest = useRef(recordOf);
  useLayoutEffect(() => {
    latest.current = recordOf;
  });
  const listed =
    window !== undefined && recordOf !== undefined && rows !== undefined && rows.length > 0;
  const [held, setHeld] = useState<{
    readonly readIn: string | undefined;
    readonly columns: LinkedColumns<TRow>;
  }>();
  useEffect(() => {
    if (!listed) {
      return undefined;
    }

    let live = true;
    let stop: (() => void) | undefined;
    void import('./rowReads').then(({ followLinked }) => {
      if (live) {
        stop = followLinked(window, pluginID, latest, rows[0], drawn, (columns) => {
          setHeld({ readIn, columns });
        });
      }
    });
    return () => {
      live = false;
      stop?.();
    };
    // Which rows there are changes nothing here: one of them says what the list lists.
    // oxlint-disable-next-line react/exhaustive-deps
  }, [listed, window, pluginID, readIn]);
  return listed && held?.readIn === readIn ? held?.columns : undefined;
}
