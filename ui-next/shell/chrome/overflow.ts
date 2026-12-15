// The status bar's overflow rule (S95): what leaves the bar when its items do not fit, and in which order. The path gives way first, down to a floor; then items leave from the END of the displayed order, the lowest priority first, into one More control that
// stands after the items. Pure: the bar measures, this decides.

/** The least width the path keeps while items leave: the breadcrumb shrinks to this before any item goes into More. */
export const PATH_FLOOR = 160;

/** The space between two controls of the items' group, as the group draws it (a step of the kit's spacing scale). */
export const ITEM_GAP = 4;

/**
 * How many of the items stand in the bar when `room` pixels are left for the group: all of them when they fit, else the most that fit beside the More control, which then holds the rest (none at all when not even one fits). `widths` are the items' widths
 * in the order they are drawn; one that has not been measured yet counts for nothing, so that it is drawn and measured, and the bar settles before it is painted.
 */
export function fitCount(widths: ReadonlyArray<number | undefined>, room: number, moreWidth: number): number {
  const total = widths.length;
  for (let count = total; count > 0; count--) {
    let used = 0;
    for (let at = 0; at < count; at++) {
      used += (at === 0 ? 0 : ITEM_GAP) + (widths[at] ?? 0);
    }

    if (count < total) {
      used += ITEM_GAP + moreWidth;
    }

    if (used <= room) {
      return count;
    }
  }

  return 0;
}
