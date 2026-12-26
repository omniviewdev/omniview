// A range of rows, taken with Shift: by the pointer from the last box used to this one, by the keys from the row where Shift began. It is the rows as they are shown.
import { useRef, type KeyboardEvent, type RefObject } from 'react';
import type { DataTableSelection } from './types';
import type { SortedRow } from './useRowModel';
import { focusAcross } from './useRowArrows';

/** Where a range starts and ends, by row key: rows may move, sort and leave between two presses. */
type Span = { readonly from: string; readonly to: string };

export function useRowRange<TRow>(
  regionRef: RefObject<HTMLDivElement | null>,
  rows: ReadonlyArray<SortedRow<TRow>>,
  selection: DataTableSelection<TRow> | undefined,
  usable: boolean,
) {
  const span = useRef<Span | undefined>(undefined);
  /** The rows from one place to another, both included. A row still on its way is no row. */
  const between = (one: number, other: number) => rows.slice(Math.min(one, other), Math.max(one, other) + 1)
    .flatMap((row) => (row.original === undefined ? [] : [row.original]));
  const startOf = () => (selection === undefined || selection.selected.size === 0 ? -1 : rows.findIndex((row) => row.id === span.current?.from));

  /** A box was used, with Shift or without. */
  const pick = (at: number, shift: boolean) => {
    const row = rows[at];
    if (!usable || selection === undefined || row?.original === undefined) {
      return;
    }

    const from = shift && selection.onRange !== undefined ? startOf() : -1;
    span.current = { from: row.id, to: row.id };
    if (from < 0) {
      selection.onToggle(row.original);
    } else {
      selection.onRange!(between(from, at), !selection.selected.has(row.id));
    }
  };

  /** Shift with an arrow grows or shrinks the range and takes the focus along; Shift with Space on a row that is itself focused takes it. */
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    const { key, target } = event;
    if (!event.shiftKey || event.altKey || event.ctrlKey || event.metaKey || !usable || selection?.onRange === undefined || !(target instanceof HTMLElement) ||
        target.matches('textarea,select,input:not([type=checkbox])')) {
      return;
    }

    const element = target.closest('tr[data-ov-index]');
    if (element === null || element.parentElement?.parentElement?.parentElement !== regionRef.current) {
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

    const there = element.parentElement.querySelector<HTMLElement>(`:scope > tr[data-ov-index="${next}"]`);
    if (there === null) {
      return;
    }

    event.preventDefault();
    // The range goes on from where it began only while the focus is where it last ended.
    const began = span.current?.to === rows[at]!.id ? startOf() : -1;
    const from = began < 0 ? at : began;
    span.current = { from: rows[from]!.id, to: rows[next]!.id };
    if (Math.abs(next - from) < Math.abs(at - from)) {
      selection.onRange(between(at, at), false);
    } else {
      selection.onRange(between(from, next), true);
    }

    focusAcross(regionRef.current!, own ? there : there.querySelector<HTMLElement>('[data-ov-select]')!);
  };

  return { pick, onKeyDown };
}
