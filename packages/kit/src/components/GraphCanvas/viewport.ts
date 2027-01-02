import type { GraphPoint, GraphRect, GraphSize } from './engine';
import type { PlacedNode } from './layout';
import { previewViewport } from './levels';
import type { GraphViewport } from './types';

// Pan and zoom as plain functions of a viewport: a point of the graph at (wx, wy) is drawn at (x + k * wx, y + k * wy) pixels from the top-left of the drawing. Nothing here reads the DOM.

export const MIN_SCALE = 0.05;
export const MAX_SCALE = 4;
/** What a fit leaves free round the graph, in pixels. */
export const FIT_PADDING = 16;
/** A fit does not magnify a graph past its own size: a graph of one node is drawn at the size of a node, not as a poster, and a graph of three is not a poster either. */
export const FIT_MAX_SCALE = 1;
/** A fit of a graph that draws its labels does not shrink it past this, the scale below which the labels of the nodes are no longer drawn: a graph too large for its box at this scale is centred and cut at the edges (the person pans, or zooms out) rather than drawn with its nodes unnamed. The words of the connections need a little more (`EDGE_LABEL_MIN_SCALE`), and a graph that fits between the two is drawn whole without them. */
export const FIT_MIN_SCALE = 0.5;

export const clampScale = (k: number): number => Math.min(MAX_SCALE, Math.max(MIN_SCALE, k));

export function sameViewport(a: GraphViewport | undefined, b: GraphViewport | undefined): boolean {
  return a === b || (a?.x === b?.x && a?.y === b?.y && a?.k === b?.k);
}

/** One absolute transform, in screen pixels, for both settled and live poses. */
export function cameraTransform({ x, y, k }: GraphViewport): string {
  return `matrix(${String(k)}, 0, 0, ${String(k)}, ${String(x)}, ${String(y)})`;
}

/** Furthest point on a move from inside the screen before leaving it along this axis. */
function visibleShare(start: number, end: number, extent: number): number {
  if (end < 0) {
    return start / (start - end);
  }

  return end > extent ? (extent - start) / (end - start) : 1;
}

/** The mounted overscan can end in a gap between ranks. On a long gesture stop there with at least one
 * previously visible node still in view, not with an empty screen. Settlement always uses the raw pose. */
export function flowPreview(
  from: GraphViewport,
  live: GraphViewport,
  size: GraphSize,
  nodes: readonly PlacedNode[],
): GraphViewport {
  const at = previewViewport(from, live, size);
  if (at === live) {
    return live;
  }

  const { width, height } = size;
  let share: number | undefined;
  for (const { box, x, y } of nodes) {
    if (
      at.x + at.k * box.x1 > 0 &&
      at.x + at.k * box.x0 < width &&
      at.y + at.k * box.y1 > 0 &&
      at.y + at.k * box.y0 < height
    ) {
      return at;
    }

    const sx = from.x + from.k * x;
    const sy = from.y + from.k * y;
    if (sx >= 0 && sx <= width && sy >= 0 && sy <= height) {
      const horizontal = visibleShare(sx, at.x + at.k * x, width);
      const vertical = visibleShare(sy, at.y + at.k * y, height);
      share = Math.max(share ?? 0, Math.min(horizontal, vertical));
    }
  }

  if (share === undefined) {
    return at;
  }

  return {
    x: from.x + share * (at.x - from.x),
    y: from.y + share * (at.y - from.y),
    k: from.k + share * (at.k - from.k),
  };
}

export function toWorld(viewport: GraphViewport, screen: GraphPoint): GraphPoint {
  return { x: (screen.x - viewport.x) / viewport.k, y: (screen.y - viewport.y) / viewport.k };
}

export function toScreen(viewport: GraphViewport, world: GraphPoint): GraphPoint {
  return { x: viewport.x + viewport.k * world.x, y: viewport.y + viewport.k * world.y };
}

/** The viewport that shows `bounds` whole in a box of `size`, centred, with `padding` pixels free round it, at a scale between `minScale` and `maxScale`: bounds too large for the box at `minScale` are centred and cut at the edges. An empty box, or bounds with no area, give the identity placed at the middle. */
export function fitViewport(
  bounds: GraphRect,
  size: GraphSize,
  padding = FIT_PADDING,
  maxScale = FIT_MAX_SCALE,
  minScale = MIN_SCALE,
): GraphViewport {
  const width = bounds.x1 - bounds.x0;
  const height = bounds.y1 - bounds.y0;
  const free = {
    width: Math.max(1, size.width - 2 * padding),
    height: Math.max(1, size.height - 2 * padding),
  };
  const whole = Math.min(
    maxScale,
    width > 0 ? free.width / width : maxScale,
    height > 0 ? free.height / height : maxScale,
  );
  const k = clampScale(Math.max(minScale, whole));
  const cx = (bounds.x0 + bounds.x1) / 2;
  const cy = (bounds.y0 + bounds.y1) / 2;
  return { x: size.width / 2 - k * cx, y: size.height / 2 - k * cy, k };
}

/** The fit of what a graph draws (its nodes with their labels, and its slots; not the rings round them). `readable`: its labels are drawn, so it is not shrunk past `FIT_MIN_SCALE` and what does not fit is cut at the edges; without it (the fit tool, which says whole, and a crowded graph, which draws no labels) the whole of it is shown at any scale. */
export const fitContent = (content: GraphRect, size: GraphSize, readable: boolean): GraphViewport =>
  fitViewport(content, size, FIT_PADDING, FIT_MAX_SCALE, readable ? FIT_MIN_SCALE : MIN_SCALE);

/** The least scale at which a flow that opens to be read (`firstFit="readable"`) draws its cards: every line of a card stays above 9 px. */
export const READABLE_MIN_SCALE = 0.8;

/** The first view of a flow that opens to be read: the whole of it when it fits at `READABLE_MIN_SCALE`, else that scale with `start` (the box of its centre, else its first corner) as near the middle as the edges of the drawing allow. An axis with room for the whole of it is centred. */
export function readableStart(
  content: GraphRect,
  size: GraphSize,
  start: GraphRect | undefined,
): GraphViewport {
  const whole = fitContent(content, size, false);
  if (whole.k >= READABLE_MIN_SCALE) {
    return whole;
  }

  const k = READABLE_MIN_SCALE;
  const place = (low: number, high: number, at: number, extent: number): number => {
    const first = FIT_PADDING - k * low;
    const last = extent - FIT_PADDING - k * high;
    return last >= first
      ? extent / 2 - (k * (low + high)) / 2
      : Math.max(last, Math.min(first, extent / 2 - k * at));
  };

  const { x0, y0, x1, y1 } = content;
  return {
    x: place(x0, x1, start === undefined ? x0 : (start.x0 + start.x1) / 2, size.width),
    y: place(y0, y1, start === undefined ? y0 : (start.y0 + start.y1) / 2, size.height),
    k,
  };
}

/** Zooms by `factor` about a point of the drawing (in pixels from its top-left), which stays where it is. The scale stays between its limits. */
export function zoomAt(viewport: GraphViewport, factor: number, about: GraphPoint): GraphViewport {
  const k = clampScale(viewport.k * factor);
  const ratio = k / viewport.k;
  return {
    x: about.x - (about.x - viewport.x) * ratio,
    y: about.y - (about.y - viewport.y) * ratio,
    k,
  };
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
export function revealBox(
  viewport: GraphViewport,
  size: GraphSize,
  box: GraphRect,
  margin: number,
): GraphViewport {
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
