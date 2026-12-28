import type { GraphRect } from './engine';

// Boxes in a uniform grid: a question about a rectangle reads the few cells it covers, not every box. A card is about a cell wide, so it is in a handful of them.
export const CELL = 256;
export const STRIDE = 1 << 20;

export type Grid = {
  readonly boxes: GraphRect[];
  readonly ids: Array<string | undefined>;
  readonly cells: Map<number, number[]>;
};

export const emptyGrid = (): Grid => ({ boxes: [], ids: [], cells: new Map() });

export function put(grid: Grid, box: GraphRect, id?: string): void {
  const at = grid.boxes.length;
  grid.boxes.push(box);
  grid.ids.push(id);
  const lastX = Math.floor(box.x1 / CELL);
  const lastY = Math.floor(box.y1 / CELL);
  for (let cx = Math.floor(box.x0 / CELL); cx <= lastX; cx += 1) {
    for (let cy = Math.floor(box.y0 / CELL); cy <= lastY; cy += 1) {
      const cell = grid.cells.get(cx * STRIDE + cy);
      if (cell === undefined) {
        grid.cells.set(cx * STRIDE + cy, [at]);
      } else {
        cell.push(at);
      }
    }
  }
}

/** Whether a box overlaps the rectangle, other than the one named `except` when there is one. */
export function crowded(
  grid: Grid,
  x0: number,
  y0: number,
  x1: number,
  y1: number,
  except?: string,
): boolean {
  if (x0 >= x1 || y0 >= y1) {
    return false;
  }

  const lastX = Math.floor(x1 / CELL);
  const lastY = Math.floor(y1 / CELL);
  for (let cx = Math.floor(x0 / CELL); cx <= lastX; cx += 1) {
    for (let cy = Math.floor(y0 / CELL); cy <= lastY; cy += 1) {
      const cell = grid.cells.get(cx * STRIDE + cy);
      if (cell === undefined) {
        continue;
      }

      for (const at of cell) {
        const other = grid.boxes[at]!;
        if (
          other.x0 < x1 &&
          x0 < other.x1 &&
          other.y0 < y1 &&
          y0 < other.y1 &&
          (except === undefined || grid.ids[at] !== except)
        ) {
          return true;
        }
      }
    }
  }

  return false;
}
