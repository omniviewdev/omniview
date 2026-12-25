import { useLayoutEffect, type RefObject } from 'react';

// The arrows move between the controls of a table's rows: along a row, to the same place in the next one, and to the ends of a row. The table holds whatever its cells draw (a plugin's link, a button), so this works on the elements of the
// body, as the roving group does on the elements it holds.

const CONTROL = 'a[href],button,input,select,textarea,[tabindex]';
export const controlsOf = (row: Element | null): HTMLElement[] => (row === null ? [] : [...row.querySelectorAll<HTMLElement>(CONTROL)]);

export function useRowArrows(regionRef: RefObject<HTMLElement | null>): void {
  useLayoutEffect(() => {
    const region = regionRef.current!;
    const onKey = (event: KeyboardEvent) => {
      const target = event.target as HTMLElement;
      const cell = target.closest('tbody td');
      const own = controlsOf(cell?.parentElement ?? null);
      const at = own.indexOf(target);
      // A chord is not the table's, nor is an arrow in a field.
      if (at < 0 || event.defaultPrevented || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey || target.matches('textarea,select,input:not([type=checkbox])')) {
        return;
      }

      let next: HTMLElement | undefined;
      if (event.key === 'ArrowUp' || event.key === 'ArrowDown') {
        // The same place in the next row, counted by cell: rows need not hold the same controls.
        const row = cell!.parentElement!;
        const beside = (from: Element) => (event.key === 'ArrowUp' ? from.previousElementSibling : from.nextElementSibling);
        let to = beside(row);
        // A row with no control, a heading of a part, is passed over.
        while (to !== null && controlsOf(to).length === 0) {
          to = beside(to);
        }

        const there = controlsOf(to);
        const same = there.filter((control) => control.closest('td')!.cellIndex === (cell as HTMLTableCellElement).cellIndex);
        next = same[own.filter((control) => control.closest('td') === cell).indexOf(target)] ?? same.at(-1) ?? there[0];
      } else {
        const to = { ArrowLeft: at - 1, ArrowRight: at + 1, Home: 0, End: own.length - 1 }[event.key];
        if (to === undefined) {
          return;
        }

        next = own[to];
      }

      // A key that moves nothing is left to what stands around the table (Up at the first row may go to a search field). It is kept where it would open a menu: in a row an arrow moves, and a menu opens with Enter or Space.
      const still = next === undefined || next === target;
      if (still && !((event.key === 'ArrowUp' || event.key === 'ArrowDown') && target.hasAttribute('aria-haspopup'))) {
        return;
      }

      event.preventDefault();
      event.stopPropagation();
      next?.focus();
    };

    region.addEventListener('keydown', onKey);
    return () => {
      region.removeEventListener('keydown', onKey);
    };
  }, [regionRef]);
}
