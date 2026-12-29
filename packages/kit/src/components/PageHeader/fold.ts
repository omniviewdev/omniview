// Which linked facts of a header's identity line show, and which fold into its `+n` menu. The header measures; this decides.

/** The least a fact that only says is cut to, in px, before a linked one folds (the `min-width` of the stylesheet). */
export const LEAST = 48;
/** The same for one with a Copy: its button stays whole beside the cut text. */
export const LEAST_WITH_COPY = 80;
/** The room of the `+n` button with its separator, in px. */
export const MORE = 48;

/**
 * How many of the linked facts show, from the first. The facts that only say give way first, each down to its least; then linked facts fold from the last. A line that has no width has
 * not been measured: everything shows. `plain` holds the least width of each fact that only says, `linked` the natural widths, separators included.
 */
export function shownLinks(
  plain: readonly number[],
  linked: readonly number[],
  room: number,
): number {
  const sum = (widths: readonly number[]) => widths.reduce((total, width) => total + width, 0);
  const least = sum(plain);
  // All of them fit, at once or once the plain ones give way: there is no `+n` button to hold room for.
  if (room <= 0 || least + sum(linked) <= room) {
    return linked.length;
  }

  let used = least + MORE;
  let shown = 0;
  for (const width of linked) {
    used += width;
    if (used > room) {
      break;
    }

    shown += 1;
  }

  return shown;
}

/** Whether the plain facts leave the `+n` button no room even at their least: they then give way past it. */
export function isTight(plain: readonly number[], room: number): boolean {
  return room > 0 && plain.reduce((total, width) => total + width, MORE) > room;
}
