// The panel's size, as functions of the window's height (ch16 section G, S99 to S103). The numbers are the chapter's table: the panel is `max(240, 30% of the window)` at most 400 by
// default, never less than 120, never more than the window minus 312 (the page island keeps its room). Pure: the stylesheet reads the same expressions (`Panel.module.css`), so what
// the model says and what is drawn are one number, and the splitter's `aria-valuenow` is true.

import { sizeKey, type SizeKey, type SizeLimits } from '@omniviewdev/kit/splitter';

/** The least a panel is drawn at. */
export const MIN_HEIGHT = 120;
/** What the window keeps above the panel: the top row, the page island's minimum and the gutters (ch16 S98). */
export const ROOM_ABOVE = 312;
/** A drag that is released below two thirds of the minimum hides the panel (S101). */
export const COLLAPSE_BELOW = (MIN_HEIGHT * 2) / 3;

/** The height of a panel nobody has resized: 30% of the window, at least 240 and at most 400. Not rounded, as the stylesheet's own expression is not. */
export function defaultHeight(viewport: number): number {
  return Math.min(400, Math.max(240, viewport * 0.3));
}

/** What the panel may be drawn at in a window this high. A window too short for the minimum gets the minimum, which is what the stylesheet's `clamp()` does. */
export function limitsOf(viewport: number): SizeLimits {
  return { min: MIN_HEIGHT, max: Math.max(MIN_HEIGHT, viewport - ROOM_ABOVE) };
}

/** The height the panel is drawn at: what the user chose, else the default, within the limits of this window. */
export function resolveHeight(chosen: number | null, viewport: number): number {
  const { min, max } = limitsOf(viewport);
  return Math.min(max, Math.max(min, chosen ?? defaultHeight(viewport)));
}

/** Whether a drag released at this raw height (not yet clamped) hides the panel instead of resizing it. */
export function collapses(raw: number): boolean {
  return raw < COLLAPSE_BELOW;
}

/** What a key on the panel's splitter asks (S102, `sizeKey`): the handle is the panel's top edge, so Up grows the panel. */
export function heightKey(
  current: number,
  viewport: number,
  key: string,
  shift: boolean,
): SizeKey | undefined {
  return sizeKey(current, limitsOf(viewport), key, shift, 'ArrowUp', 'ArrowDown');
}
