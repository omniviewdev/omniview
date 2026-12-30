// The rectangles of the image editor, in image pixels. No DOM here.

export type Rect = {
  readonly x: number;
  readonly y: number;
  readonly width: number;
  readonly height: number;
};
export type Size = { readonly width: number; readonly height: number };

/** The rectangle between two corners, in any order, held inside the image. Empty (zero area) when the corners meet. */
export function between(ax: number, ay: number, bx: number, by: number, bounds: Size): Rect {
  const left = clamp(Math.min(ax, bx), 0, bounds.width);
  const right = clamp(Math.max(ax, bx), 0, bounds.width);
  const top = clamp(Math.min(ay, by), 0, bounds.height);
  const bottom = clamp(Math.max(ay, by), 0, bounds.height);
  return {
    x: Math.round(left),
    y: Math.round(top),
    width: Math.round(right) - Math.round(left),
    height: Math.round(bottom) - Math.round(top),
  };
}

export function clamp(value: number, low: number, high: number): number {
  return Math.min(high, Math.max(low, value));
}

/** A rectangle with its numbers made whole and moved inside the image; its size is cut to fit. */
export function within(rect: Rect, bounds: Size): Rect {
  const x = clamp(Math.round(rect.x), 0, bounds.width);
  const y = clamp(Math.round(rect.y), 0, bounds.height);
  return {
    x,
    y,
    width: clamp(Math.round(rect.width), 0, bounds.width - x),
    height: clamp(Math.round(rect.height), 0, bounds.height - y),
  };
}

export function empty(rect: Rect): boolean {
  return rect.width < 1 || rect.height < 1;
}

/** Where a pointer is on the image: `box` is the drawn element's rectangle on screen. */
export function toImage(
  clientX: number,
  clientY: number,
  box: {
    readonly left: number;
    readonly top: number;
    readonly width: number;
    readonly height: number;
  },
  size: Size,
): { readonly x: number; readonly y: number } {
  const scale = box.width === 0 ? 1 : size.width / box.width;
  const scaleY = box.height === 0 ? 1 : size.height / box.height;
  return {
    x: clamp((clientX - box.left) * scale, 0, size.width),
    y: clamp((clientY - box.top) * scaleY, 0, size.height),
  };
}
