import { useLayoutEffect, type RefObject } from 'react';
import { controlsOf } from '../DataTable/useRowArrows';
import { applyStop } from '../RovingGroup/roving';

// What the body of a matrix holds is one Tab stop, and the arrows move in it: along a row, to the same column in the rows above and below, and with Home and End to the ends of a row. Forty columns of marks would else be hundreds of stops
// before whatever stands after the matrix. Like the keys of a table's rows it works on the elements that the cells drew, writes `tabindex` and nothing else, and React is told of none of it. The rows of a matrix stand in one body for each
// group, and the first of a group has the name of the group before its cells, so a column is counted without the names.

/** The rows of the matrix itself, and not those of a table that opened inside a cell. */
const rowsOf = (table: HTMLTableElement) => [...table.tBodies].flatMap((body) => [...body.rows]);
const rowOf = (table: HTMLTableElement, control: Element) =>
  rowsOf(table).find((row) => row.contains(control)) ?? null;

/** The controls that the cells of a row show. The details of a mark open inside its cell, and what they hold is theirs. */
const controlsIn = (row: Element | null) =>
  controlsOf(row).filter((control) => {
    const panel = control.closest('[popover], [role="dialog"]');
    return panel === null || !row!.contains(panel);
  });

/** The column of a control. A name, of a row or of a group, stands before the first one. */
function columnOf(row: HTMLTableRowElement, control: Element): number {
  const cells = [...row.cells];
  const cell = cells.find((item) => item.contains(control))!;
  return cell.tagName === 'TH' ? -1 : cells.filter((item) => item.tagName === 'TD').indexOf(cell);
}

/** A face that is wider than its cell scrolls with the arrows itself, until it stands at its end. */
function scrollsItself(target: HTMLElement, key: string): boolean {
  if (target.dataset.ovPart !== 'window-face') {
    return false;
  }

  const room = target.scrollWidth - target.clientWidth;
  return key === 'ArrowRight'
    ? target.scrollLeft < room - 1
    : key === 'ArrowLeft' && target.scrollLeft > 0;
}

export function useMatrixKeys(tableRef: RefObject<HTMLTableElement | null>, shown: boolean): void {
  useLayoutEffect(() => {
    const table = tableRef.current;
    if (!shown || table === null) {
      return undefined;
    }

    // The control that last had the focus is the stop, and the first one while it is out of the window.
    let stop: HTMLElement | null = null;
    // What has the focus, a control or something in its open details, and its row.
    let held: { readonly at: HTMLElement; readonly row: HTMLTableRowElement } | undefined;
    // Up and Down keep to one column, also past a row that has nothing in it.
    let column: number | undefined;
    const settle = () => {
      const controls = rowsOf(table).flatMap(controlsIn);
      applyStop(controls, stop === null ? 0 : Math.max(0, controls.indexOf(stop)));
      if (held === undefined || held.at.isConnected) {
        return;
      }

      // What had the focus went, often with its row out of the window. The matrix itself takes it, so that its keys go on and Tab goes on from here. Details that closed by themselves say where it goes, and are done with.
      const gone = held.at === stop || !held.row.isConnected;
      held = undefined;
      const { activeElement, body } = table.ownerDocument;
      if (gone && (activeElement === null || activeElement === body)) {
        table.parentElement!.focus({ preventScroll: true });
      }
    };

    const onFocus = (event: FocusEvent) => {
      const target = event.target as HTMLElement;
      const row = rowOf(table, target);
      held = row === null ? undefined : { at: target, row };
      if (!controlsIn(row).includes(target)) {
        return;
      }

      if (target !== stop) {
        stop = target;
        settle();
      }

      // The browser brings it into view, and does not know that the pinned names cover the start of the view.
      const cell = target.closest('td');
      const names = cell?.parentElement?.querySelector(':scope > [data-ov-part="row-header"]');
      if (cell !== null && names) {
        const hidden = names.getBoundingClientRect().right - cell.getBoundingClientRect().left;
        if (hidden > 0) {
          table.parentElement!.scrollLeft -= hidden;
        }
      }
    };

    /** The control nearest to the column in the next row that has any. */
    const beside = (
      row: HTMLTableRowElement,
      step: number,
      wanted: number,
    ): HTMLElement | undefined => {
      const rows = rowsOf(table);
      for (let at = rows.indexOf(row) + step; at >= 0 && at < rows.length; at += step) {
        const beyond = rows[at]!;
        const away = (control: HTMLElement) => Math.abs(columnOf(beyond, control) - wanted);
        const [first, ...others] = controlsIn(beyond);
        if (first !== undefined) {
          return others.reduce(
            (best, control) => (away(control) < away(best) ? control : best),
            first,
          );
        }
      }

      return undefined;
    };

    const onKey = (event: KeyboardEvent) => {
      const target = event.target as HTMLElement;
      const row = rowOf(table, target);
      const own = controlsIn(row);
      const at = own.indexOf(target);
      if (
        row === null ||
        at < 0 ||
        event.defaultPrevented ||
        event.altKey ||
        event.ctrlKey ||
        event.metaKey ||
        event.shiftKey ||
        scrollsItself(target, event.key)
      ) {
        return;
      }

      const vertical = event.key === 'ArrowUp' || event.key === 'ArrowDown';
      if (!vertical) {
        column = undefined;
      }

      const along: Readonly<Record<string, HTMLElement | undefined>> = {
        ArrowLeft: own[at - 1],
        ArrowRight: own[at + 1],
        Home: own[0],
        End: own.at(-1),
      };
      const next = vertical
        ? beside(row, event.key === 'ArrowUp' ? -1 : 1, column ?? columnOf(row, target))
        : along[event.key];
      // A key that moves nothing is left to the matrix, which scrolls by it.
      if (next === undefined || next === target) {
        return;
      }

      if (vertical) {
        column ??= columnOf(row, target);
      }

      event.preventDefault();
      event.stopPropagation();
      next.focus();
    };

    // Chromium says this too of what is about to be taken out, and it still stands there then. Whether it was left is known after the change.
    const onLeave = (event: FocusEvent) => {
      const left = event.target as HTMLElement;
      queueMicrotask(() => {
        if (held?.at === left && left.isConnected && table.ownerDocument.activeElement !== left) {
          held = undefined;
        }
      });
    };

    const forget = () => {
      column = undefined;
    };

    settle();
    const observer = new MutationObserver(settle);
    observer.observe(table, { childList: true, subtree: true });
    table.addEventListener('focusin', onFocus);
    table.addEventListener('focusout', onLeave);
    table.addEventListener('keydown', onKey);
    table.addEventListener('pointerdown', forget);
    return () => {
      observer.disconnect();
      table.removeEventListener('focusin', onFocus);
      table.removeEventListener('focusout', onLeave);
      table.removeEventListener('keydown', onKey);
      table.removeEventListener('pointerdown', forget);
    };
  }, [tableRef, shown]);
}
