import { useLayoutEffect, type RefObject } from 'react';
import type { RowKeys } from './useNestView';

// The arrows move between the controls of a table's rows: along a row, to the same place in the next one, and to the ends of a row. The table holds whatever its cells draw (a plugin's link, a button), so this works on the elements of the
// body, as the roving group does on the elements it holds.

const CONTROL = 'a[href],button,input,select,textarea,[tabindex]';
/** Focuses a row or a control of a nested table without moving the view sideways: a row is as wide as the table, and a browser brings its start into view. */
export function focusAcross(region: Element, element: HTMLElement): void {
  const left = region.scrollLeft;
  element.focus();
  if (element.tagName === 'TR') {
    region.scrollLeft = left;
  }
}

/** The mounted row in a place among the rows, or null. */
export const rowAt = (region: Element, index: number): HTMLTableRowElement | null =>
  region.querySelector<HTMLTableRowElement>(
    `:scope > table > tbody > tr[data-ov-index="${index}"]`,
  );

/** Scrolls the region no further than brings the row in a place into view, mounted or not. */
export function bringIntoView(region: Element, index: number, rowHeight: number): void {
  const top = index * rowHeight;
  const head = region.querySelector('thead')?.getBoundingClientRect().height ?? 0;
  const bottom = top + rowHeight + head - region.clientHeight;
  if (top < region.scrollTop) {
    region.scrollTop = top;
  } else if (bottom > region.scrollTop) {
    region.scrollTop = bottom;
  }
}

export const controlsOf = (row: Element | null): HTMLElement[] =>
  row === null ? [] : [...row.querySelectorAll<HTMLElement>(CONTROL)];

export function useRowArrows(
  regionRef: RefObject<HTMLElement | null>,
  keys: () => RowKeys | undefined,
): void {
  useLayoutEffect(() => {
    const region = regionRef.current!;
    const onKey = (event: KeyboardEvent) => {
      const target = event.target as HTMLElement;
      const chord =
        event.defaultPrevented || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey;
      // The region holds the focus while the focused row is not mounted, and where a page gave it to the list.
      if (target === region) {
        // Shift with Tab leaves as it always does.
        if (!chord) {
          keys()?.onRegionKey(event);
        }

        return;
      }

      // A row that is focused itself has keys of its own.
      if (target.tagName === 'TR' && target.hasAttribute('data-ov-index')) {
        if (!chord) {
          keys()?.onKey(event, target as HTMLTableRowElement);
        }

        return;
      }

      const cell = target.closest('tbody td');
      const own = controlsOf(cell?.parentElement ?? null);
      const at = own.indexOf(target);
      // A chord is not the table's, nor is an arrow in a field.
      if (at < 0 || chord || target.matches('textarea,select,input:not([type=checkbox])')) {
        return;
      }

      let next: HTMLElement | undefined;
      if (event.key === 'ArrowUp' || event.key === 'ArrowDown') {
        // The same place in the next row, counted by cell: rows need not hold the same controls.
        const row = cell!.parentElement!;
        const beside = (from: Element) =>
          event.key === 'ArrowUp' ? from.previousElementSibling : from.nextElementSibling;
        let to = beside(row);
        // A row with no control, a heading of a part, is passed over; a row of a nested table takes the focus itself.
        while (to !== null && !to.hasAttribute('data-ov-nest') && controlsOf(to).length === 0) {
          to = beside(to);
        }

        const heading = [row, to].some((one) => one?.hasAttribute('data-ov-heading'));
        if (heading) {
          // A heading is one cell: a box goes to the box of the next row, and any other control to the row itself.
          const box = target.hasAttribute('data-ov-select')
            ? to?.querySelector<HTMLElement>('[data-ov-select]')
            : undefined;
          to = box ?? to;
        }

        const there = heading ? [] : controlsOf(to);
        const same = there.filter(
          (control) =>
            control.closest('td')!.cellIndex === (cell as HTMLTableCellElement).cellIndex,
        );
        next =
          same[own.filter((control) => control.closest('td') === cell).indexOf(target)] ??
          same.at(-1) ??
          there[0] ??
          (to as HTMLElement | null) ??
          undefined;
      } else {
        const to = { ArrowLeft: at - 1, ArrowRight: at + 1, Home: 0, End: own.length - 1 }[
          event.key
        ];
        if (to === undefined) {
          return;
        }

        next = own[to];
        // Left on a control of a nested row, and on the first of a flat one, is the row.
        if (
          event.key === 'ArrowLeft' &&
          (at === 0 || cell!.parentElement!.hasAttribute('data-ov-nest'))
        ) {
          next = cell!.parentElement!;
        }
      }

      // A key that moves nothing is left to what stands around the table (Up at the first row may go to a search field). It is kept where it would open a menu: in a row an arrow moves, and a menu opens with Enter or Space.
      const still = next === undefined || next === target;
      if (
        still &&
        !(
          (event.key === 'ArrowUp' || event.key === 'ArrowDown') &&
          target.hasAttribute('aria-haspopup')
        )
      ) {
        return;
      }

      event.preventDefault();
      event.stopPropagation();
      if (next !== undefined) {
        focusAcross(region, next);
      }
    };

    region.addEventListener('keydown', onKey);
    return () => {
      region.removeEventListener('keydown', onKey);
    };
  }, [regionRef, keys]);
}
