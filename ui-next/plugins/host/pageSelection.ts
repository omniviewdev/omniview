import type { HostRecord } from '@omniviewdev/runtime/ui/v2';
import { useCallback, useLayoutEffect, useMemo } from 'react';
import type { SubjectV1 } from '../../../packages/omniviewdev-runtime/src/resource/v2/subject';
import type { SelectedRows } from '../../page/selection';
import { PAGE_CONTEXT_LIMITS, type SelectionV1 } from '../../shell/core/context';
import type { RowReference } from './actions/pages';
import { useSelectionWriter } from './context';

// What is selected in a list, as the page context holds it (`SelectionV1`). The count is the selection's own. A row is named only where an action from the same page would target it (`referenceOf`: the displayed record of the row, read in the connection
// the page is read in, of a type the page lists), so the record never names what a bulk action would refuse. The per-tab store bounds and copies what is written here (`admitSelection`); this reads the rows only as far as that bound needs.
//
// A row's record is read once, when the row is selected: the identity a selection keeps a row by is made from it (`listRowWitness`), and `remembering` keeps the record it was made from, by row object. Naming the selected rows reads no record again, so selecting a row
// costs the page what it did before this existed. A row that is replaced by a new object is read again by the selection (to check that it is the same object), and is remembered again.

/** What a list names a row by: its reference, as an action from the page would target it, read from the record `read` gives, else the page's own. */
export type RowNamer<TRow> = (row: TRow, read?: () => HostRecord | undefined) => RowReference | undefined;

/** `recordOf`, noting the record it answered for each row object, for as long as the object is held. A row that is not an object cannot be noted. */
export function remembering<TRow>(recordOf: ((row: TRow) => HostRecord | undefined) | undefined, seen: WeakMap<WeakKey, HostRecord>): ((row: TRow) => HostRecord | undefined) | undefined {
  if (recordOf === undefined) {
    return undefined;
  }

  return (row) => {
    if (typeof row !== 'object' || row === null) {
      return recordOf(row);
    }

    // A record that cannot be read leaves no note: the row is named by nothing rather than by what it once was.
    seen.delete(row);
    const host = recordOf(row);
    if (host !== undefined) {
      seen.set(row, host);
    }

    return host;
  };
}

/** The selection of a list as the record holds it: the whole count, and the first `PAGE_CONTEXT_LIMITS.subjects` checked rows, in the list's order, that an action from the page could target. `undefined` when nothing is selected. */
export function selectionOf<TRow>(selected: SelectedRows<TRow>, named: ((row: TRow) => RowReference | undefined) | undefined): SelectionV1 | undefined {
  const { count, rows } = selected;
  if (count === 0) {
    return undefined;
  }

  const subjects: SubjectV1[] = [];
  if (named !== undefined) {
    for (const row of rows) {
      const reference = named(row);
      if (reference !== undefined) {
        subjects.push({ kind: 'resource', route: reference.route, reference: reference.reference, ...(reference.name === undefined || reference.name === '' ? {} : { label: reference.name }) });
        if (subjects.length === PAGE_CONTEXT_LIMITS.subjects) {
          break;
        }
      }
    }
  }

  return { count, subjects };
}

/** What a list tells the window about its selection, for its own tab: the function the list's table calls when the selection or its rows change. `seen` is where `remembering` notes the records. */
export function useSelectionPublisher<TRow>(referenceOf: RowNamer<TRow> | undefined, seen: WeakMap<WeakKey, HostRecord>): (selected: SelectedRows<TRow>) => void {
  const write = useSelectionWriter();
  const named = useMemo(() => referenceOf === undefined ? undefined : (row: TRow) => referenceOf(row, typeof row === 'object' && row !== null ? () => seen.get(row) : undefined), [referenceOf, seen]);
  return useCallback((selected) => {
    write(selectionOf(selected, named));
  }, [write, named]);
}

/**
 * Drawn where a list page draws no list (it is waiting for the person's column choice, or it cannot apply what the tab kept): such a page has no selection, and the table that held it is gone. It clears what the list told the window when it is drawn.
 * A page that is only hidden keeps its selection, so nothing here runs for it. A component and not a hook, as `Settled` is: its caller reads what its tab kept while it renders.
 */
export function SelectionCleared(): null {
  const write = useSelectionWriter();
  useLayoutEffect(() => {
    write(undefined);
  }, [write]);
  return null;
}
