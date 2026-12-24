export const GAP = 4;
export const MARGIN = 4;
const OVERLAP = 4;

type Side = 'top' | 'bottom' | 'left' | 'right';
type Box = Pick<DOMRectReadOnly, 'left' | 'top' | 'right' | 'bottom'>;
type Size = Pick<DOMRectReadOnly, 'width' | 'height'>;

export type MenuPosition =
  | { readonly kind: 'point'; readonly x: number; readonly y: number }
  | { readonly kind: 'trigger'; readonly rect: Box; readonly align: 'start' | 'end' }
  | { readonly kind: 'branch'; readonly panel: Box; readonly rowTop: number; readonly lead: number; readonly side: Side | undefined }
  /** A flyout: beside its trigger (`panel` is the trigger's box), a gap away, its first item level with the trigger's top. */
  | { readonly kind: 'beside'; readonly panel: Box; readonly rowTop: number; readonly lead: number; readonly side: Side | undefined };

export type MenuPlacement = {
  readonly side: Side;
  readonly left: number;
  readonly top: number;
  readonly maxHeight: number | undefined;
  readonly maxWidth: number;
};

const clamp = (value: number, min: number, max: number): number => Math.max(min, Math.min(value, max));

/** Keep the menu inside the viewport. Flip before clipping, then give any remaining height to the scrolling body. */
export function placeMenu(position: MenuPosition, size: Size, viewport: Size, rtl: boolean): MenuPlacement {
  const rightEdge = Math.max(MARGIN, viewport.width - MARGIN);
  const bottomEdge = Math.max(MARGIN, viewport.height - MARGIN);
  const maxWidth = rightEdge - MARGIN;
  const width = Math.min(Math.ceil(size.width), maxWidth);
  const naturalHeight = Math.ceil(size.height);
  let height: number;
  let side: Side;
  let left: number;
  let top: number;

  if (position.kind === 'branch' || position.kind === 'beside') {
    // A submenu overlaps its parent panel; a flyout keeps a gap from its trigger.
    const inset = position.kind === 'branch' ? OVERLAP : -GAP;
    const rightStart = position.panel.right - inset;
    const leftEnd = position.panel.left + inset;
    const right = rightEdge - rightStart;
    const leftRoom = leftEnd - MARGIN;
    const preferRight = position.side === 'right' || (position.side !== 'left' && !rtl);
    const toRight = preferRight ? width <= right || right >= leftRoom : !(width <= leftRoom || leftRoom >= right);
    side = toRight ? 'right' : 'left';
    left = toRight ? rightStart : leftEnd - width;
    top = position.rowTop - position.lead;
    height = Math.min(naturalHeight, bottomEdge - MARGIN);
  } else {
    let belowStart: number;
    let aboveEnd: number;
    if (position.kind === 'point') {
      const x = clamp(position.x, MARGIN, rightEdge);
      belowStart = clamp(position.y, MARGIN, bottomEdge);
      aboveEnd = belowStart;
      const rightRoom = rightEdge - x;
      const leftRoom = x - MARGIN;
      const toRight = rtl ? !(width <= leftRoom || leftRoom >= rightRoom) : width <= rightRoom || rightRoom >= leftRoom;
      left = toRight ? x : x - width;
    } else {
      const { rect } = position;
      belowStart = clamp(rect.bottom + GAP, MARGIN, bottomEdge);
      aboveEnd = clamp(rect.top - GAP, MARGIN, bottomEdge);
      left = (position.align === 'end') !== rtl ? rect.right - width : rect.left;
    }

    const below = bottomEdge - belowStart;
    const above = aboveEnd - MARGIN;
    if (position.kind === 'trigger' && position.align === 'start' && Math.max(below, above) < Math.min(naturalHeight, (bottomEdge - MARGIN) / 2)) {
      // A keyboard context target may cover most of the window. Place inside its visible part instead.
      const { rect } = position;
      const y = (clamp(rect.top, MARGIN, bottomEdge) + clamp(rect.bottom, MARGIN, bottomEdge)) / 2;
      return placeMenu({ kind: 'point', x: rtl ? rect.right : rect.left, y }, size, viewport, rtl);
    }

    side = naturalHeight <= below || (naturalHeight > above && below >= above) ? 'bottom' : 'top';
    height = Math.min(naturalHeight, side === 'bottom' ? below : above);
    top = side === 'bottom' ? belowStart : aboveEnd - height;
  }

  return {
    side,
    left: Math.round(clamp(left, MARGIN, rightEdge - width)),
    top: Math.round(clamp(top, MARGIN, bottomEdge - height)),
    maxHeight: height < naturalHeight ? height : undefined,
    maxWidth,
  };
}

/** A menu that is on screen stays where it is while its rows change, so that no row moves from under the pointer: what no longer fits below its top scrolls. */
export function keepMenu({ side, left, top }: MenuPlacement, size: Size, viewport: Size): MenuPlacement {
  const rightEdge = Math.max(MARGIN, viewport.width - MARGIN);
  const maxWidth = rightEdge - MARGIN;
  const height = Math.max(MARGIN, viewport.height - MARGIN) - top;
  return {
    side,
    left: Math.max(MARGIN, Math.min(left, rightEdge - Math.min(Math.ceil(size.width), maxWidth))),
    top,
    maxHeight: height < Math.ceil(size.height) ? height : undefined,
    maxWidth,
  };
}
