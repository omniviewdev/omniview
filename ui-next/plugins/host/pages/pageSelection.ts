import type { HostRecord } from '@omniviewdev/runtime/ui/v2';
import { useInsertionEffect, useLayoutEffect, useMemo } from 'react';
import type { SubjectV1 } from '../../../../packages/omniviewdev-runtime/src/resource/v2/subject';
import type { SelectedRows } from '../../../page/selection';
import { PAGE_CONTEXT_LIMITS, type SelectionV1 } from '../../../shell/core/context';
import type { RowReference } from '../actions/pages';
import { useSelectionWriter } from '../context/context';

// What is selected in a list, as the page context holds it (`SelectionV1`). The count is the selection's own. A row is named only where an action from the same page would target it (`referenceOf`: the displayed record of the row, read in the connection
// the page is read in, of a type the page lists), so the record never names what a bulk action would refuse. The per-tab store bounds and copies what is written here (`admitSelection`); this reads the rows only as far as that bound needs.
//
// A row's record is read once, when the row is selected: the identity a selection keeps a row by is made from it (`listRowWitness`), and `RowRecords` keeps the record it was made from, by row object. Naming the selected rows then reads no record again, so selecting a
// row costs the page what it did before this existed. What a page's record says for a row object can change while the object does not (the selection does not look at a row again when its object is the same, and a bulk action reads the record afresh when it runs), so the
// notes are good for one ROUND: a new one begins when the page is delivered again (its hook answered), and while the rows may not be acted on, and no row is named from a note of an earlier round. The record the window holds is then what an action from the page would
// target now, and never a record that was withdrawn or replaced behind a row that did not change.

/** What a list names a row by: its reference, as an action from the page would target it, read from the record `read` gives, else the page's own. */
export type RowNamer<TRow> = (
  row: TRow,
  read?: () => HostRecord | undefined,
) => RowReference | undefined;

/** The records a list's rows were last read with, by row object, each noted in the round it was read in. */
export type RowRecords = {
  /** `recordOf`, noting what it answers for each row object. A row that is not an object cannot be noted. */
  readonly noting: <TRow>(
    recordOf: ((row: TRow) => HostRecord | undefined) | undefined,
  ) => ((row: TRow) => HostRecord | undefined) | undefined;
  /** The record of a row from this round: the one noted in it, else the page's answer now (which is noted). */
  readonly current: <TRow>(
    row: TRow,
    recordOf: (row: TRow) => HostRecord | undefined,
  ) => HostRecord | undefined;
  /** Begins a round: nothing noted before is current. */
  readonly renew: () => void;
};

export function createRowRecords(): RowRecords {
  const notes = new WeakMap<WeakKey, { readonly host: HostRecord; readonly round: number }>();
  let round = 0;
  return {
    noting: (recordOf) => {
      if (recordOf === undefined) {
        return undefined;
      }

      return (row) => {
        if (typeof row !== 'object' || row === null) {
          return recordOf(row);
        }

        // A record that cannot be read leaves no note: the row is named by nothing rather than by what it once was.
        notes.delete(row);
        const host = recordOf(row);
        if (host !== undefined) {
          notes.set(row, { host, round });
        }

        return host;
      };
    },
    current: (row, recordOf) => {
      if (typeof row !== 'object' || row === null) {
        return recordOf(row);
      }

      const note = notes.get(row);
      if (note?.round === round) {
        return note.host;
      }

      notes.delete(row);
      const host = recordOf(row);
      if (host !== undefined) {
        notes.set(row, { host, round });
      }

      return host;
    },
    renew: () => {
      round += 1;
    },
  };
}

/** The selection of a list as the record holds it: the whole count, and the first `PAGE_CONTEXT_LIMITS.subjects` checked rows, in the list's order, that an action from the page could target. `undefined` when nothing is selected. */
export function selectionOf<TRow>(
  selected: Pick<SelectedRows<TRow>, 'count' | 'rows'>,
  named: ((row: TRow) => RowReference | undefined) | undefined,
): SelectionV1 | undefined {
  const { count, rows } = selected;
  if (count === 0) {
    return undefined;
  }

  const subjects: SubjectV1[] = [];
  if (named !== undefined) {
    for (const row of rows) {
      const reference = named(row);
      if (reference !== undefined) {
        subjects.push({
          kind: 'resource',
          route: reference.route,
          reference: reference.reference,
          ...(reference.name === undefined || reference.name === ''
            ? {}
            : { label: reference.name }),
        });
        if (subjects.length === PAGE_CONTEXT_LIMITS.subjects) {
          break;
        }
      }
    }
  }

  return { count, subjects };
}

type Publisher<TRow> = {
  readonly referenceOf: RowNamer<TRow> | undefined;
  readonly records: RowRecords;
  /** The page's own answer for a row, as it is now. */
  readonly recordOf: ((row: TRow) => HostRecord | undefined) | undefined;
  /** What the page was delivered as (what its hook answered): a new one is a new round of records. */
  readonly delivery: unknown;
  /** What the selection is read in (`selectionScope`), written beside it. */
  readonly scope: string;
};

/**
 * What a list tells the window about its selection, for its own tab: the function the list's table calls when the selection or its rows change. It names rows only while they may be acted on, and only from records of the current round: the first call after the page
 * was delivered again, and every call while the rows may not be acted on, begin a round.
 */
export function useSelectionPublisher<TRow>({
  referenceOf,
  records,
  recordOf,
  delivery,
  scope,
}: Publisher<TRow>): (selected: SelectedRows<TRow>) => void {
  const write = useSelectionWriter();
  const named = useMemo(() => {
    if (referenceOf === undefined || recordOf === undefined) {
      return undefined;
    }

    return (row: TRow) =>
      referenceOf(
        row,
        typeof row === 'object' && row !== null ? () => records.current(row, recordOf) : undefined,
      );
  }, [referenceOf, records, recordOf]);
  return useMemo(() => {
    // The delivery this function has begun a round for.
    let begun: unknown = NONE;
    return (selected: SelectedRows<TRow>) => {
      if (begun !== delivery || !selected.ready) {
        begun = delivery;
        records.renew();
      }

      write(selectionOf(selected, selected.ready ? named : undefined), scope);
    };
  }, [write, named, records, delivery, scope]);
}

const NONE = Symbol('no delivery');

/**
 * Drawn where a list page draws no list (it is waiting for the person's column choice, or it cannot apply what the tab kept): such a page has no selection, and the table that held it is gone. It clears what the list told the window when it is drawn. A page that is
 * only hidden keeps its selection, so nothing here runs for it. A component and not a hook, as `Settled` is: its caller reads what its tab kept while it renders.
 */
export function SelectionCleared(): null {
  const write = useSelectionWriter();
  useLayoutEffect(() => {
    write(undefined, undefined);
  }, [write]);
  return null;
}

/**
 * Clears what the list told the window, for the fallback of a page that failed: the table that held the selection is gone. A fallback that is hidden commits without layout effects, so it is the insertion effect that asks, and the store is told after the commit,
 * as `FailedPluginPage` tells the tab store, never inside the effect.
 */
export function useSelectionClearedAfterCommit(): void {
  const write = useSelectionWriter();
  useInsertionEffect(() => {
    let live = true;
    queueMicrotask(() => {
      if (live) {
        write(undefined, undefined);
      }
    });
    return () => {
      live = false;
    };
  }, [write]);
}
