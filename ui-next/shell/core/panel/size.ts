// What a key on a splitter asks, for either axis (ch16 S102; the sidebar's separator, status/ux-sidebar.md). Pure: the panel's height and the sidebar's width are each one size within
// limits, and the keys move it the same way.

const STEP = 16;
const STEP_LARGE = 64;

export type SizeLimits = { readonly min: number; readonly max: number };

/** What a key does to a splitter: a new size, or the reset to the default. */
export type SizeKey = { readonly size: number } | { readonly reset: true };

/**
 * What a key on a splitter asks: the arrow toward which the region grows (`grow`) adds 16 px and the opposite one (`shrink`) takes 16 away, 64 with Shift; Page Up and Page Down move 64 the same
 * ways. Home goes to the minimum and End to the maximum, Enter resets. No key collapses a region, and a limit is where a key stops. `undefined` for a key that is not the splitter's.
 */
export function sizeKey(current: number, { min, max }: SizeLimits, key: string, shift: boolean, grow: string, shrink: string): SizeKey | undefined {
  const to = (size: number): SizeKey => ({ size: Math.min(max, Math.max(min, size)) });
  switch (key) {
    case grow:
      return to(current + (shift ? STEP_LARGE : STEP));
    case shrink:
      return to(current - (shift ? STEP_LARGE : STEP));
    case 'PageUp':
      return shift ? undefined : to(current + STEP_LARGE);
    case 'PageDown':
      return shift ? undefined : to(current - STEP_LARGE);
    case 'Home':
      return shift ? undefined : to(min);
    case 'End':
      return shift ? undefined : to(max);
    case 'Enter':
      return shift ? undefined : { reset: true };
    default:
      return undefined;
  }
}
