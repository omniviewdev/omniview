import type { GraphPoint, GraphRect } from './engine';
import { CHAR_WIDTH, truncateMiddle, unite } from './geometry';
import type { GraphLayout } from './layout';
import type { GraphFlowDirection, GraphLane } from './types';

export type LaneBand = GraphLane & {
  readonly box: GraphRect;
  /** Centre of the header, above a column or to the left of a row. */
  readonly labelAt: GraphPoint;
};

// The strip of headers is as thick for every lane and every name. Naming a lane, or renaming it, never changes the drawing.
const HEADER_HEIGHT = 24;
const HEADER_WIDTH = 96;
const HEADER_PADDING = 16;

/** The words of each tier. A tier named twice keeps the last name. */
export function laneNames(lanes: readonly GraphLane[]): Map<number, string> {
  const names = new Map<number, string>();
  for (const lane of lanes) {
    names.set(lane.tier, lane.label);
  }

  return names;
}

/** Match occupied rank envelopes after wrapping and rail widening, not ordinal positions in the lane list. Reserve one common header strip outside the content. */
export function laneBands(layout: GraphLayout, lanes: readonly GraphLane[], direction: GraphFlowDirection): readonly LaneBand[] {
  if (layout.flow === undefined || lanes.length === 0) {
    return [];
  }

  const names = laneNames(lanes);
  const { x0, y0, x1, y1 } = layout.content;
  const down = direction === 'down';
  const header = down ? HEADER_WIDTH : HEADER_HEIGHT;
  const result: LaneBand[] = [];
  for (const { rank, start, end } of layout.flow.bands) {
    const name = names.get(rank);
    if (name === undefined) {
      continue;
    }

    const middle = (start + end) / 2;
    const label = truncateMiddle(name, down ? Math.floor((header - HEADER_PADDING) / CHAR_WIDTH) : Math.max(6, Math.floor((end - start) / CHAR_WIDTH)));
    const box = down ? { x0: x0 - header, y0: start, x1, y1: end } : { x0: start, y0: y0 - header, x1: end, y1 };
    const labelAt = down ? { x: x0 - header / 2, y: middle } : { x: middle, y: y0 - header / 2 };
    result.push({ tier: rank, label, box, labelAt });
  }

  return result;
}

/** The headers lie beyond the drawing. Keep the drawing as the baseline and widen its bounds, so that a fit shows them. */
export function withLaneBands(layout: GraphLayout, lanes: readonly GraphLane[] | undefined, direction: GraphFlowDirection): GraphLayout {
  if (lanes === undefined || lanes.length === 0) {
    return layout;
  }

  const first = laneBands(layout, lanes, direction).at(0);
  return first === undefined ? layout : { ...layout, bounds: unite(layout.bounds, first.box) };
}
