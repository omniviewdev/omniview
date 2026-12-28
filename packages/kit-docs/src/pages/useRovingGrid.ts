import { useRef, useState, type KeyboardEvent } from 'react';

const clamp = (value: number, min: number, max: number) => Math.min(Math.max(value, min), max);

const MOVES: Readonly<Record<string, readonly [row: number, column: number]>> = {
  ArrowLeft: [0, -1],
  ArrowRight: [0, 1],
  ArrowUp: [-1, 0],
  ArrowDown: [1, 0],
  PageUp: [-8, 0],
  PageDown: [8, 0],
};

/**
 * A grid of buttons that is one Tab stop, as the grid pattern asks: the arrows move between cells, Home and End to the ends of a row (with Ctrl, of the grid) and
 * Page Up and Page Down by eight rows. Give each cell the props `cell(row, column)` returns, and the grid's element `root` and `onKeyDown`.
 */
export function useRovingGrid<Root extends HTMLElement>(rows: number, columns: number) {
  const root = useRef<Root>(null);
  const [active, setActive] = useState({ row: 0, column: 0 });
  // The grid may have fewer rows than it had (a filter): the Tab stop stays in it.
  const row = clamp(active.row, 0, Math.max(rows - 1, 0));
  const column = clamp(active.column, 0, Math.max(columns - 1, 0));

  function focusCell(nextRow: number, nextColumn: number) {
    const next = { row: clamp(nextRow, 0, rows - 1), column: clamp(nextColumn, 0, columns - 1) };
    setActive(next);
    root.current?.querySelector<HTMLElement>(`[data-cell="${next.row}:${next.column}"]`)?.focus();
  }

  function onKeyDown(event: KeyboardEvent) {
    if (
      event.altKey ||
      event.metaKey ||
      (event.target as HTMLElement).closest('[data-cell]') === null
    )
      return;
    const move = MOVES[event.key];
    if (move) focusCell(row + move[0], column + move[1]);
    else if (event.key === 'Home') focusCell(event.ctrlKey ? 0 : row, 0);
    else if (event.key === 'End') focusCell(event.ctrlKey ? rows - 1 : row, columns - 1);
    else return;
    event.preventDefault();
  }

  const cell = (cellRow: number, cellColumn: number) => ({
    'data-cell': `${cellRow}:${cellColumn}`,
    tabIndex: cellRow === row && cellColumn === column ? 0 : -1,
    onFocus: () => setActive({ row: cellRow, column: cellColumn }),
  });

  return { root, onKeyDown, cell };
}
