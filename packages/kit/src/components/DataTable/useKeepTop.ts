import { useLayoutEffect, useRef, type RefObject } from 'react';

type Rows = ReadonlyArray<{ readonly id: string }>;

/** By how many places the rows of a window of the list went on: what most of them did. A row that is gone, or that another value of its own put elsewhere, says nothing of the others. */
function shiftOf(were: Rows, rows: Rows, from: number, count: number): number {
  const seen = new Map(were.slice(from, from + count).map(({ id }, at) => [id, from + at]));
  const shifts = new Map<number, number>();
  rows.forEach(({ id }, now) => {
    const at = seen.get(id);
    if (at !== undefined) {
      shifts.set(now - at, (shifts.get(now - at) ?? 0) + 1);
    }
  });
  let [shift, most] = [0, 0];
  for (const [by, many] of shifts) {
    if (many > most || (many === most && Math.abs(by) < Math.abs(shift))) {
      [shift, most] = [by, many];
    }
  }

  return shift;
}

/**
 * Keeps the rows in view where they are when `token` is another than in the commit before (`DataTableProps.keepTop`): the rows that came in above them move the region on by their height. Of any other change of the rows the table says nothing.
 */
export function useKeepTop(
  regionRef: RefObject<HTMLElement | null>,
  rows: Rows | undefined,
  rowHeight: number,
  token: number | undefined,
): void {
  const before = useRef({ rows, token });
  useLayoutEffect(() => {
    const { rows: were, token: was } = before.current;
    before.current = { rows, token };
    const region = regionRef.current;
    if (
      region === null ||
      token === was ||
      rows === undefined ||
      were === undefined ||
      region.scrollTop <= 0
    ) {
      return;
    }

    const at = Math.max(0, Math.min(Math.floor(region.scrollTop / rowHeight), were.length - 1));
    const shift = shiftOf(were, rows, at, Math.max(1, Math.floor(region.clientHeight / rowHeight)));
    if (shift !== 0) {
      region.scrollTop += shift * rowHeight;
    }
  });
}
