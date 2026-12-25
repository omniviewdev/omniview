import { useLayoutEffect, type RefObject } from 'react';

// The arrows move between the controls of a table's rows: along a row, to the same place in the next one, and to the ends of a row. The table holds whatever its cells draw (a plugin's link, a button), so this works on the elements of the
// body, as the roving group does on the elements it holds.

const CONTROLS = ':scope > table > tbody > tr > td :is(a[href], button, input, select, textarea, [tabindex]):not(:disabled, [hidden])';

export function useRowArrows(regionRef: RefObject<HTMLElement | null>): void {
  useLayoutEffect(() => {
    const region = regionRef.current!;
    const all = () => [...region.querySelectorAll<HTMLElement>(CONTROLS)];
    const onKey = (event: KeyboardEvent) => {
      const target = event.target as HTMLElement;
      const cell = target.closest('td');
      // A chord is not the table's, nor is an arrow in a field.
      if (event.defaultPrevented || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey || cell === null || target.matches('textarea, select, input:not([type="checkbox"])')) {
        return;
      }

      const controls = all();
      const inRow = (row: Element | null) => controls.filter((control) => control.closest('tr') === row);
      const own = inRow(cell.parentElement);
      const at = own.indexOf(target);
      if (at < 0) {
        return;
      }

      let next: HTMLElement | undefined;
      if (event.key === 'ArrowUp' || event.key === 'ArrowDown') {
        // The same place in the next row, counted by cell: rows need not hold the same controls.
        const there = inRow(event.key === 'ArrowUp' ? cell.parentElement!.previousElementSibling : cell.parentElement!.nextElementSibling);
        const same = there.filter((control) => control.closest('td')!.cellIndex === cell.cellIndex);
        next = same[own.filter((control) => control.closest('td') === cell).indexOf(target)] ?? same.at(-1) ?? there[0];
      } else {
        const to = { ArrowLeft: at - 1, ArrowRight: at + 1, Home: 0, End: own.length - 1 }[event.key];
        if (to === undefined) {
          return;
        }

        next = own[to];
      }

      // The key is the table's even at an end, and no menu that opens on an arrow hears it: that opens with Enter or Space.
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
