// A range of rows, taken with Shift: by the pointer from the last box used to this one, by the keys from the row where Shift began. It is the rows as they are shown. Where the start can no longer be
// taken for what the person sees, Shift takes the one row in hand: rows they did not see between the two presses are not theirs.
import { useLayoutEffect, useRef, type KeyboardEvent, type RefObject } from 'react';
import type { DataTableSelection, DataTableSort } from './types';
import type { SortedRow } from './useRowModel';
import type { RowKeys } from './useNestView';
import { rowsBelow, type Below } from './rowsBelow';
import { focusAcross, rowAt } from './useRowArrows';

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
  below: Below<TRow> | undefined,
  nest: RefObject<RowKeys | undefined>,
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

  const selectable = selection?.selectable;
  // Rows no range holds: a heading, and a row that cannot be ticked. A table that has neither is not asked.
  const leavesOut = below !== undefined || selectable !== undefined;
  const isOut = (row: TRow) => below?.heading(row) !== undefined || selectable?.(row) === false;

  const startAt = (at: number): Start<TRow> => ({ id: rows[at]!.id, at, rows });
  /** The rows from one place to another, both included. A row still on its way is no row. */
  const between = (one: number, other: number): readonly TRow[] => {
    const some = rows
      .slice(Math.min(one, other), Math.max(one, other) + 1)
      .filter((row) => row.original !== undefined && !(leavesOut && isOut(row.original)));
    // A row that stands under two headings of the range is one row.
    return below === undefined
      ? some.map((row) => row.original)
      : [...new Map(some.map((row) => [row.id, row.original])).values()];
  };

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

    if (below?.heading(row.original) !== undefined) {
      const held = rowsBelow(row.original, row.id, below);
      if (selection.onRange !== undefined && held.size > 0) {
        span.current = undefined;
        selection.onRange(
          [...held.values()],
          ![...held.keys()].every((key) => selection.selected.has(key)),
        );
      }

      return;
    }

    if (selectable?.(row.original) === false) {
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

  /** A press on the row at `at` with Shift (`range`) or Command, while the row at `from` (-1: none) was the chosen one: the rows they choose together are ticked. */
  const several = (at: number, from: number, range: boolean) => {
    const row = rows[at];
    if (!usable || selection === undefined || row === undefined || isOut(row.original)) {
      return;
    }

    const began = range ? startOf(at) : -1;
    const start =
      began >= 0 ? began : from >= 0 && from !== at && !isOut(rows[from]!.original) ? from : -1;
    if (selection.onRange === undefined || start < 0 || (!range && selection.selected.size > 0)) {
      pick(at, false);
      return;
    }

    span.current = {
      from: began >= 0 ? span.current!.from : startAt(range ? start : at),
      to: row.id,
    };
    selection.onRange(range ? between(start, at) : [rows[start]!.original, row.original], true);
  };

  /** Space ticks the row: a focused row of a flat table, and any where the table chose it. Shift with an arrow grows or shrinks the range and takes the focus along; Shift with Space on a row that is itself focused takes it. */
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    const { key, target } = event;
    const ticks =
      key === ' ' &&
      !event.shiftKey &&
      (selection?.keys === 'space' ||
        (nest.current === undefined && (target as Element).tagName === 'TR'));
    if (
      selection === undefined ||
      event.altKey ||
      event.ctrlKey ||
      event.metaKey ||
      (!ticks && (!event.shiftKey || !usable || selection.onRange === undefined)) ||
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
    if (ticks) {
      // A link has no use for Space; a button and a box have their own.
      if (own || target.matches('a[href]')) {
        event.preventDefault();
        if (!event.repeat) {
          pick(at, false);
        }
      }

      return;
    }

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
    while (
      next >= 0 &&
      next < rows.length &&
      (rows[next]!.original === undefined || (leavesOut && isOut(rows[next]!.original)))
    ) {
      next += step;
    }

    const there = rowAt(regionRef.current!, next);
    // Rows that were left out may reach past the window: a nested table brings the next one in.
    if (there === null && (!leavesOut || rows[next] === undefined || nest.current === undefined)) {
      return;
    }

    event.preventDefault();
    // The range goes on from where it began only while the focus is where it last ended.
    const began = span.current?.to === rows[at]!.id ? startOf(next) : -1;
    const from = began < 0 ? (leavesOut && isOut(rows[at]!.original) ? next : at) : began;
    span.current = { from: began < 0 ? startAt(from) : span.current!.from, to: rows[next]!.id };
    if (began >= 0 && Math.abs(next - from) < Math.abs(at - from)) {
      // A row that stands in the range a second time stays in it.
      const kept =
        below !== undefined &&
        rows
          .slice(Math.min(from, next), Math.max(from, next) + 1)
          .some((row) => row.id === rows[at]!.id);
      if (!kept) {
        selection.onRange!(between(at, at), false);
      }
    } else {
      // The row in hand and the next: the rows between the start and here were taken on the way, and the row in hand may have moved since.
      selection.onRange!(between(at, next), true);
    }

    if (there === null) {
      nest.current!.focusRow(next);
      return;
    }

    focusAcross(
      regionRef.current!,
      own ? there : there.querySelector<HTMLElement>('[data-ov-select]')!,
    );
  };

  return { pick, several, onKeyDown };
}
