import { sizeKey, type SizeKey, type SizeLimits } from '@omniviewdev/kit/splitter';

// The sidebar's width, as functions of the window's width. The sidebar is 244 px by default (ch16 R6), never less than 180, never more than 480 or 40% of the
// window, whichever is less; a drag released below two thirds of the minimum collapses it to its 40 px column of icons. Pure: the stylesheet reads the same expressions
// (`Sidebar.module.css`), so the separator's `aria-valuenow` is what is drawn.

/** The width of a sidebar nobody has resized. */
export const SIDEBAR_DEFAULT = 244;
/** The least an expanded sidebar is drawn at. */
export const SIDEBAR_MIN = 180;
/** The most it is drawn at, in a window wide enough. */
export const SIDEBAR_MAX = 480;
/** The share of the window it may take at most. */
export const SIDEBAR_SHARE = 0.4;
/** The width of the collapsed sidebar: one column of icons, as wide as the rail's. */
export const SIDEBAR_COLLAPSED = 40;
/** A drag released below two thirds of the minimum collapses the sidebar, as one below two thirds of the panel's minimum hides the panel. */
export const SIDEBAR_COLLAPSE_BELOW = (SIDEBAR_MIN * 2) / 3;

/** What the sidebar may be drawn at in a window this wide. */
export function sidebarLimits(viewport: number): SizeLimits {
  return {
    min: SIDEBAR_MIN,
    max: Math.max(SIDEBAR_MIN, Math.min(SIDEBAR_MAX, Math.floor(viewport * SIDEBAR_SHARE))),
  };
}

/** The width the expanded sidebar is drawn at: what the user chose, else the default and the room of a scroll bar that always stands (`lane`), within the limits of this window. */
export function resolveWidth(chosen: number | null, viewport: number, lane = 0): number {
  const { min, max } = sidebarLimits(viewport);
  return Math.min(max, Math.max(min, chosen ?? SIDEBAR_DEFAULT + lane));
}

/** Whether a drag released at this raw width (not yet clamped) collapses the sidebar instead of resizing it. */
export function sidebarCollapses(raw: number): boolean {
  return raw < SIDEBAR_COLLAPSE_BELOW;
}

/** What a key on the sidebar's separator asks (`sizeKey`): the separator is the sidebar's inline end, so the right arrow grows it. */
export function widthKey(
  current: number,
  viewport: number,
  key: string,
  shift: boolean,
): SizeKey | undefined {
  return sizeKey(current, sidebarLimits(viewport), key, shift, 'ArrowRight', 'ArrowLeft');
}
