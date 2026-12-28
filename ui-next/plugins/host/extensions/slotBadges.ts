// Where the slot overlay's numbered badges go (EX5b). Each place gets one small badge at the corner of its outline, and no badge covers another, covers the legend, leaves the window or leaves the pane its place is in. The window is cut into cells of one badge's size and a badge
// takes a whole cell, so two can never overlap; a place takes the free cell nearest the corner of its own outline, toward the inside of the place first (a panel's text starts at its left, so its corner is the right one), and none when its pane has no free cell. Pure: the layer measures and this decides.

export type Box = {
  readonly x: number;
  readonly y: number;
  readonly width: number;
  readonly height: number;
};
export type Spot = { readonly x: number; readonly y: number };
/** A place: the part of its element that is on screen, and the part of its pane (the sidebar, the page, the panel) that is. */
export type Place = { readonly home: Box; readonly pane: Box };

export const BADGE_HEIGHT = 16;
const GAP = 2;
const INSET = 2;
/** A place this big is a panel (an Overview, a page): its text starts at its left, so its badge goes at its right. A small place (a tab, a button, a row) has it at its left. */
const PANEL = { width: 160, height: 48 };

/** A badge as wide as the largest number needs. */
export const badgeWidth = (largest: number): number => 8 + 8 * String(largest).length;

const rings = new Map<number, ReadonlyArray<readonly [number, number]>>();

/** The cells at one distance, in cells, from a cell: those to its right and below first, a row at a time. */
function ring(distance: number): ReadonlyArray<readonly [number, number]> {
  let cells = rings.get(distance);
  if (cells === undefined) {
    const found: Array<readonly [number, number]> = [];
    for (let dy = -distance; dy <= distance; dy++) {
      for (let dx = -distance; dx <= distance; dx++) {
        if (Math.max(Math.abs(dx), Math.abs(dy)) === distance) {
          found.push([dx, dy]);
        }
      }
    }

    found.sort(
      (a, b) =>
        Number(a[0] < 0 || a[1] < 0) - Number(b[0] < 0 || b[1] < 0) || a[1] - b[1] || a[0] - b[0],
    );
    cells = found;
    rings.set(distance, cells);
  }

  return cells;
}

const clamp = (value: number, low: number, high: number): number =>
  Math.min(Math.max(value, low), high);

/** One spot for each place, in order: the top left of its badge, or none when its pane has no free cell. `avoid` is what a badge keeps out of (the legend). */
export function placeBadges(
  places: readonly Place[],
  avoid: readonly Box[],
  width: number,
): ReadonlyArray<Spot | undefined> {
  const [cellWidth, cellHeight] = [width + GAP, BADGE_HEIGHT + GAP];
  const used = new Set<number>();
  const key = (cx: number, cy: number): number => cy * 8192 + cx;
  for (const box of avoid) {
    for (let cy = Math.floor(box.y / cellHeight); cy * cellHeight < box.y + box.height; cy++) {
      for (let cx = Math.floor(box.x / cellWidth); cx * cellWidth < box.x + box.width; cx++) {
        used.add(key(cx, cy));
      }
    }
  }

  return places.map(({ home, pane }) => {
    const [firstX, lastX] = [
      Math.ceil(pane.x / cellWidth),
      Math.floor((pane.x + pane.width - width) / cellWidth),
    ];
    const [firstY, lastY] = [
      Math.ceil(pane.y / cellHeight),
      Math.floor((pane.y + pane.height - BADGE_HEIGHT) / cellHeight),
    ];
    if (lastX < firstX || lastY < firstY) {
      return undefined;
    }

    const rightHand = home.width >= PANEL.width && home.height >= PANEL.height;
    const homeX = clamp(
      rightHand
        ? Math.floor((home.x + home.width - INSET - width) / cellWidth)
        : Math.ceil((home.x + INSET) / cellWidth),
      firstX,
      lastX,
    );
    const homeY = clamp(Math.ceil((home.y + INSET) / cellHeight), firstY, lastY);
    for (let distance = 0; distance <= Math.max(lastX - firstX, lastY - firstY); distance++) {
      for (const [dx, dy] of ring(distance)) {
        const [cx, cy] = [homeX + (rightHand ? -dx : dx), homeY + dy];
        if (cx >= firstX && cx <= lastX && cy >= firstY && cy <= lastY && !used.has(key(cx, cy))) {
          used.add(key(cx, cy));
          return { x: cx * cellWidth, y: cy * cellHeight };
        }
      }
    }

    return undefined;
  });
}
