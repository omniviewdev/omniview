import type { GraphPoint, GraphRect, GraphSize } from './engine';
import type { GraphViewport } from './types';

// Pan and zoom as plain functions of a viewport: a point of the graph at (wx, wy) is drawn at (x + k * wx, y + k * wy) pixels from the top-left of the drawing. Nothing here reads the DOM.

export const MIN_SCALE = 0.05;
export const MAX_SCALE = 4;
/** What a fit leaves free round the graph, in pixels. */
export const FIT_PADDING = 24;
/** A fit does not magnify a small graph past this: its text would grow, and a graph of three nodes is not a poster. */
export const FIT_MAX_SCALE = 1.25;

export const clampScale = (k: number): number => Math.min(MAX_SCALE, Math.max(MIN_SCALE, k));

export function sameViewport(a: GraphViewport | undefined, b: GraphViewport | undefined): boolean {
  return a === b || (a?.x === b?.x && a?.y === b?.y && a?.k === b?.k);
}

export function toWorld(viewport: GraphViewport, screen: GraphPoint): GraphPoint {
  return { x: (screen.x - viewport.x) / viewport.k, y: (screen.y - viewport.y) / viewport.k };
}

export function toScreen(viewport: GraphViewport, world: GraphPoint): GraphPoint {
  return { x: viewport.x + viewport.k * world.x, y: viewport.y + viewport.k * world.y };
}

/** The viewport that shows `bounds` whole in a box of `size`, centred, with `padding` pixels free round it. An empty box, or bounds with no area, give the identity placed at the middle. */
export function fitViewport(bounds: GraphRect, size: GraphSize, padding = FIT_PADDING, maxScale = FIT_MAX_SCALE): GraphViewport {
  const width = bounds.x1 - bounds.x0;
  const height = bounds.y1 - bounds.y0;
  const free = { width: Math.max(1, size.width - 2 * padding), height: Math.max(1, size.height - 2 * padding) };
  const k = clampScale(Math.min(maxScale, width > 0 ? free.width / width : maxScale, height > 0 ? free.height / height : maxScale));
  const cx = (bounds.x0 + bounds.x1) / 2;
  const cy = (bounds.y0 + bounds.y1) / 2;
  return { x: size.width / 2 - k * cx, y: size.height / 2 - k * cy, k };
}

/** Zooms by `factor` about a point of the drawing (in pixels from its top-left), which stays where it is. The scale stays between its limits. */
export function zoomAt(viewport: GraphViewport, factor: number, about: GraphPoint): GraphViewport {
  const k = clampScale(viewport.k * factor);
  const ratio = k / viewport.k;
  return { x: about.x - (about.x - viewport.x) * ratio, y: about.y - (about.y - viewport.y) * ratio, k };
}

export function panBy(viewport: GraphViewport, dx: number, dy: number): GraphViewport {
  return { x: viewport.x + dx, y: viewport.y + dy, k: viewport.k };
}

/**
 * The scale factor of a wheel turn: the formula of d3-zoom, so that a notched wheel, a smooth trackpad and a pinch (which a browser sends as a wheel with the control key down, at ten times the delta) all feel alike:
 * `2` to the power of the turn, where a line is 0.05 of a pixel's worth and a page is a whole one.
 */
export function wheelFactor(deltaY: number, deltaMode: number, ctrlKey: boolean): number {
  const unit = deltaMode === 1 ? 0.05 : deltaMode === 0 ? 0.002 : 1;
  return 2 ** (-deltaY * unit * (ctrlKey ? 10 : 1));
}

/** The viewport moved the least that brings `box` (a box of the graph) inside the drawing with `margin` pixels to spare; a box too large for it is centred. Unchanged when it is already inside. */
export function revealBox(viewport: GraphViewport, size: GraphSize, box: GraphRect, margin: number): GraphViewport {
  const left = viewport.x + viewport.k * box.x0;
  const right = viewport.x + viewport.k * box.x1;
  const top = viewport.y + viewport.k * box.y0;
  const bottom = viewport.y + viewport.k * box.y1;
  const shift = (low: number, high: number, extent: number): number => {
    if (high - low > extent - 2 * margin) {
      return extent / 2 - (low + high) / 2;
    }

    if (low < margin) {
      return margin - low;
    }

    return high > extent - margin ? extent - margin - high : 0;
  };

  const dx = shift(left, right, size.width);
  const dy = shift(top, bottom, size.height);
  return dx === 0 && dy === 0 ? viewport : panBy(viewport, dx, dy);
}
