// A range of rows, taken with Shift: by the pointer from the last box used to this one, by the keys from the row where Shift began. It is the rows as they are shown. Where the start can no longer be
// taken for what the person sees, Shift takes the one row in hand: rows they did not see between the two presses are not theirs.
import { useLayoutEffect, useRef, type KeyboardEvent, type RefObject } from 'react';
import type { DataTableSelection, DataTableSort } from './types';
import type { SortedRow } from './useRowModel';
import { focusAcross } from './useRowArrows';

/** Where a range starts: its row, and the rows as they were shown when the start was taken, with its place among them. */
type Start<TRow> = {
  readonly id: string;
  readonly at: number;
  readonly rows: ReadonlyArray<SortedRow<TRow>>;
};
/** A range: its start, and the row where it last ended. */
type Span<TRow> = { readonly from: Start<TRow>; readonly to: string };

export function useRowRange<TRow>(
  regionRef: RefObject<HTMLDivElement | null>,
  rows: ReadonlyArray<SortedRow<TRow>>,
  selection: DataTableSelection<TRow> | undefined,
  usable: boolean,
  sort: DataTableSort | undefined,
) {
  const span = useRef<Span<TRow> | undefined>(undefined);
  // Another sort or another choice of rows forgets the start, and so does a box that is no longer checked: what comes back later is not what the person started from.
  const shown = JSON.stringify([sort?.column, sort?.direction, selection?.view]);
  useLayoutEffect(() => {
    span.current = undefined;
  }, [shown]);
  const selected = selection?.selected;
  useLayoutEffect(() => {
    if (span.current !== undefined && selected?.has(span.current.from.id) !== true) {
      span.current = undefined;
    }
  }, [selected]);

  const startAt = (at: number): Start<TRow> => ({ id: rows[at]!.id, at, rows });
  /** The rows from one place to another, both included. A row still on its way is no row. */
  const between = (one: number, other: number) =>
    rows
      .slice(Math.min(one, other), Math.max(one, other) + 1)
      .flatMap((row) => (row.original === undefined ? [] : [row.original]));
  /**
   * Where the start of a range to the row at `end` stands now; -1 where it is not checked or not shown, or where a row is now between the two that was not between them when the start was
   * taken: the person did not take it with them, though the start may have moved with its neighbours.
   */
  const startOf = (end: number) => {
    const from = span.current?.from;
    if (from === undefined || selection?.selected.has(from.id) !== true) {
      return -1;
    }

    if (from.rows === rows) {
      return from.at;
    }

    const at = rows.findIndex((row) => row.id === from.id);
    const was = from.rows.findIndex((row) => row.id === rows[end]!.id);
    if (at < 0 || was < 0) {
      return -1;
    }

    const stood = new Set(
      from.rows.slice(Math.min(from.at, was), Math.max(from.at, was) + 1).map((row) => row.id),
    );
    const now = rows.slice(Math.min(at, end), Math.max(at, end) + 1);
    return now.every((row) => row.original === undefined || stood.has(row.id)) ? at : -1;
  };

  /** A box was used, with Shift or without. */
  const pick = (at: number, shift: boolean) => {
    const row = rows[at];
    if (!usable || selection === undefined || row?.original === undefined) {
      return;
    }

    const from = shift && selection.onRange !== undefined ? startOf(at) : -1;
    span.current = { from: startAt(at), to: row.id };
    if (from < 0) {
      selection.onToggle(row.original);
    } else {
      selection.onRange!(between(from, at), !selection.selected.has(row.id));
    }
  };

  /** Shift with an arrow grows or shrinks the range and takes the focus along; Shift with Space on a row that is itself focused takes it. */
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    const { key, target } = event;
    if (
      !event.shiftKey ||
      event.altKey ||
      event.ctrlKey ||
      event.metaKey ||
      !usable ||
      selection?.onRange === undefined ||
      !(target instanceof HTMLElement) ||
      target.matches('textarea,select,input:not([type=checkbox])')
    ) {
      return;
    }

    const element = target.closest('tr[data-ov-index]');
    if (
      element === null ||
      element.parentElement?.parentElement?.parentElement !== regionRef.current
    ) {
      return;
    }

    const at = Number(element.getAttribute('data-ov-index'));
    const own = target === element;
    // A checkbox answers Space with a click that says Shift was held; a row does not.
    if (key === ' ' && own) {
      event.preventDefault();
      pick(at, true);
      return;
    }

    const step = key === 'ArrowDown' ? 1 : key === 'ArrowUp' ? -1 : 0;
    if (step === 0) {
      return;
    }

    let next = at + step;
    while (next >= 0 && next < rows.length && rows[next]!.original === undefined) {
      next += step;
    }

    const there = element.parentElement.querySelector<HTMLElement>(
      `:scope > tr[data-ov-index="${next}"]`,
    );
    if (there === null) {
      return;
    }

    event.preventDefault();
    // The range goes on from where it began only while the focus is where it last ended.
    const began = span.current?.to === rows[at]!.id ? startOf(next) : -1;
    const from = began < 0 ? at : began;
    span.current = { from: began < 0 ? startAt(at) : span.current!.from, to: rows[next]!.id };
    if (Math.abs(next - from) < Math.abs(at - from)) {
      selection.onRange(between(at, at), false);
    } else {
      // The row in hand and the next: the rows between the start and here were taken on the way, and the row in hand may have moved since.
      selection.onRange(between(at, next), true);
    }

    focusAcross(
      regionRef.current!,
      own ? there : there.querySelector<HTMLElement>('[data-ov-select]')!,
    );
  };

  return { pick, onKeyDown };
}
