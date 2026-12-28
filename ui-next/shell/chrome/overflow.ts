// The overflow rule of the bars (S95): what leaves a bar when its items do not fit, and in which order. The part of the bar that yields gives way first, down to a floor; then items leave from the END of the displayed order, the lowest priority first, into one
// More control that stands after the items. The status bar's path yields to `PATH_FLOOR`; the top row's drag lane yields to its own floor and shows at most `TOP_SHOWN` items. Pure: the bar measures, this decides.

/** The least width the status bar's path keeps while items leave: the breadcrumb shrinks to this before any item goes into More. */
export const PATH_FLOOR = 160;

/**
 * What the top row's drag lane keeps while items take its width: one pixel more than its 48 px floor (`TopRow.module.css`). The lane never goes under that floor: when the tabs have used the rest it stands at it, and that is a strip that gave way, not a lane with
 * room to spare, so an item never counts on the last pixel of it.
 */
export const LANE_KEEP = 49;

/** At most this many items of the top row stand in it; the rest are in More, whatever room there is. */
export const TOP_SHOWN = 2;

/** The space between two controls of the items' group, as the group draws it (a step of the kit's spacing scale). */
export const ITEM_GAP = 4;

/**
 * How many of the items stand in the bar when `room` pixels are left for the group: all of them (at most `most`) when they fit, else the most that fit beside the More control, which then holds the rest (none at all when not even one fits). `widths` are the
 * items' widths in the order they are drawn; one that has not been measured yet counts for nothing, so that it is drawn and measured, and the bar settles before it is painted.
 */
export function fitCount(
  widths: ReadonlyArray<number | undefined>,
  room: number,
  moreWidth: number,
  most = widths.length,
): number {
  const total = widths.length;
  for (let count = Math.min(total, most); count > 0; count--) {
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
