// Which linked facts of a header's identity line show, and which fold into its `+n` menu. The header measures; this decides.

/** The least a fact that only says is cut to, in px, before a linked one folds (the `min-width` of the stylesheet). */
export const LEAST = 48;
/** The room of the `+n` button with its separator, in px. */
export const MORE = 48;

/**
 * How many of the linked facts show, from the first. The facts that only say give way first, each down to `LEAST`; then linked facts fold from the last. A line that has no width has
 * not been measured: everything shows. `plain` and `linked` are the natural widths, separators included.
 */
export function shownLinks(
  plain: readonly number[],
  linked: readonly number[],
  room: number,
): number {
  const sum = (widths: readonly number[]) => widths.reduce((total, width) => total + width, 0);
  if (room <= 0 || sum(plain) + sum(linked) <= room) {
    return linked.length;
  }

  let used = sum(plain.map((width) => Math.min(width, LEAST))) + MORE;
  let shown = 0;
  for (const width of linked) {
    used += width;
    if (used > room) {
      break;
    }

    shown += 1;
  }

  // All of them fit once the plain ones give way: there is no `+n` button to hold room for.
  return shown === linked.length - 1 && used - MORE <= room ? linked.length : shown;
}
