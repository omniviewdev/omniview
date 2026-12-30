// Which tabs of a strip show, and which are in the menu after it. The strip measures; this decides.

/** The room of the button that opens the menu, with the gap before it, in px. */
export const MORE = 56;

/** The width of a strip that shows every tab. */
export const wholeWidth = (widths: readonly number[], gap: number): number =>
  widths.reduce((total, width) => total + width, 0) + gap * Math.max(0, widths.length - 1);

/** The least a strip can have: the selected tab, and the button of the others. */
export const leastWidth = (widths: readonly number[], gap: number, selected: number): number =>
  widths.length <= 1
    ? wholeWidth(widths, gap)
    : Math.min(wholeWidth(widths, gap), (widths[selected] ?? 0) + MORE);

/** The places of the tabs that are folded. The selected one never is; the others show from the first, in their order, as far as there is room. */
export function folded(
  widths: readonly number[],
  gap: number,
  selected: number,
  room: number,
): number[] {
  if (wholeWidth(widths, gap) <= room) {
    return [];
  }

  let used = (widths[selected] ?? 0) + MORE;
  let full = false;
  const out: number[] = [];
  for (const [index, width] of widths.entries()) {
    if (index === selected) {
      continue;
    }

    used += width + gap;
    full ||= used > room;
    if (full) {
      out.push(index);
    }
  }

  return out;
}
