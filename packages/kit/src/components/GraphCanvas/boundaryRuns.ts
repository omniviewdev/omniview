import { CELL, crowded, emptyGrid, put, STRIDE, type Grid } from './boxGrid';
import type { GraphPoint, GraphRect } from './engine';
import {
  BOLD_CHAR_WIDTH,
  flowDockBoxes,
  flowPillBox,
  lengthOf,
  overlaps,
  truncateMiddle,
  unite,
} from './geometry';
import { LABEL_ROW } from './flowFrames';
import type { LaneBand } from './laneBands';
import type { GraphLayout, PlacedNode } from './layout';
import { compare, type GraphModel } from './model';
import type { GraphBoundary, GraphFlowDirection } from './types';
import { WORDS } from './words';

/** Each outline has the boundary's id, a one-based part number, the tag on its border and the middle of the baseline of its text. */
export type BoundaryRun = GraphBoundary & {
  readonly part: number;
  readonly parts: number;
  readonly box: GraphRect;
  /** The room of the tag, with its padding. A tag can reach past the outline of a narrow part. The text is centred in it, so that an estimate of its width that is a little long or short spreads over both sides. */
  readonly tag: GraphRect;
  readonly labelAt: GraphPoint;
};

type Options = {
  /** Original nodes, including any folded out of the drawing. Placement alone does not establish permission to show a name. */
  readonly model?: Pick<GraphModel, 'byId'> | undefined;
  readonly direction?: GraphFlowDirection | undefined;
  /** Absent selects the first three drawable boundaries by id. An empty set hides them all. */
  readonly visibleIds?: ReadonlySet<string> | undefined;
  /** The lane headers drawn with the flow. A tag never sits on one, nor on the header strip of a frame of the layout. */
  readonly bands?: readonly LaneBand[] | undefined;
  /** The leaves docked on each card: their row hangs below it. */
  readonly docked?: ReadonlyMap<string, readonly string[]> | undefined;
};

// Three nested margins keep coincident outlines visible inside the placer's 16-unit clearance.
const MARGINS = [8, 6, 4] as const;
// A normal sibling gap is 20. A rank can also contain a wide space left by a subtree.
const JOIN_GAP = 24;
const TAG_HEIGHT = 14;
const TAG_INSET = 6;
// The tag's own room round its text.
const TAG_PAD = 3;
// A tag that only meets a card, or the strip of a frame's name, still reads as part of it.
const CLEAR = 2;

/** The list uses all public originals. The toolbar and tags use only drawn ones, but a folded
 * stub still rules out displaying a name or key derived from the whole set. Never copy a raw
 * boundary into a scene: its id is for selection, not a replacement for a missing label. */
export function boundaryChoices(
  boundaries: readonly GraphBoundary[],
  source: Pick<GraphModel, 'byId'> | GraphLayout,
  drawn?: GraphLayout,
): readonly GraphBoundary[] {
  const seen = new Set<string>();
  const choices: GraphBoundary[] = [];
  for (const boundary of boundaries) {
    const { id } = boundary;
    if (seen.has(id)) {
      continue;
    }

    seen.add(id);
    const members = new Set<string>();
    let restricted = false;
    for (const memberId of boundary.memberIds) {
      const node = source.byId.get(memberId);
      if (node === undefined) {
        continue;
      }

      if (!('state' in node)) {
        restricted = true;
      } else if (node.state === 'unknown' || node.state === 'unavailable') {
        restricted = true;
        continue;
      }

      if (drawn === undefined || drawn.byId.has(memberId)) {
        members.add(memberId);
      }
    }

    if (members.size > 0) {
      const memberIds = [...members].sort(compare);
      choices.push(
        restricted
          ? { id, memberIds, label: WORDS.boundary, kind: 'custom' }
          : {
              id,
              memberIds,
              label: boundary.label.trim() === '' ? WORDS.boundary : boundary.label,
              kind: boundary.kind,
              hue: boundary.hue,
            },
      );
    }
  }

  return choices.sort((a, b) => compare(a.id, b.id));
}

const contains = (outer: GraphRect, inner: GraphRect) =>
  outer.x0 <= inner.x0 && outer.y0 <= inner.y0 && outer.x1 >= inner.x1 && outer.y1 >= inner.y1;

/** How many boxes overlap `box` when it is `pad` larger on every side, each counted once however many cells it is in. */
function neighbours(grid: Grid, box: GraphRect, pad: number): number {
  const seen: number[] = [];
  const lastX = Math.floor((box.x1 + pad) / CELL);
  const lastY = Math.floor((box.y1 + pad) / CELL);
  for (let cx = Math.floor((box.x0 - pad) / CELL); cx <= lastX; cx += 1) {
    for (let cy = Math.floor((box.y0 - pad) / CELL); cy <= lastY; cy += 1) {
      const cell = grid.cells.get(cx * STRIDE + cy);
      for (let i = 0; cell !== undefined && i < cell.length; i += 1) {
        const at = cell[i]!;
        if (!seen.includes(at) && overlaps(grid.boxes[at]!, box, pad)) {
          seen.push(at);
        }
      }
    }
  }

  return seen.length;
}

/** An outline is clear but for the cards it holds, so a join can only meet a card in what it adds: the four strips of the new outline beyond the old one. */
function clearToJoin(cards: Grid, outline: GraphRect, joined: GraphRect, joining: string): boolean {
  return !(
    crowded(cards, joined.x0, joined.y0, joined.x1, outline.y0, joining) ||
    crowded(cards, joined.x0, outline.y1, joined.x1, joined.y1, joining) ||
    crowded(cards, joined.x0, outline.y0, outline.x0, outline.y1, joining) ||
    crowded(cards, outline.x1, outline.y0, joined.x1, outline.y1, joining)
  );
}

type Part = {
  readonly box: GraphRect;
  readonly margin: number;
  readonly memberIds: readonly string[];
};

function split(
  layout: GraphLayout,
  cards: Grid,
  ids: readonly string[],
  down: boolean,
  margin: number,
): Part[] {
  const main = down ? 'y' : 'x';
  const low = down ? 'x0' : 'y0';
  const high = down ? 'x1' : 'y1';
  const rank = layout.flow!.rank;
  const members = ids.map((id) => layout.byId.get(id)!);
  members.sort(
    (a, b) =>
      rank.get(a.id)! - rank.get(b.id)! ||
      a[main] - b[main] ||
      a.box[low] - b.box[low] ||
      compare(a.id, b.id),
  );

  const parts: Part[] = [];
  const groups = layout.groups ?? [];
  let last: PlacedNode | undefined;
  let lastFrame: string | undefined;
  let outline: GraphRect | undefined;
  let inset = margin;
  let memberIds: string[] = [];
  for (const member of members) {
    const { box, id } = member;
    // Outer frames precede inner ones. Compare the actual drawn frames, not their possibly
    // identical labels or a deeper group already folded into the innermost drawn frame.
    let frame: string | undefined;
    for (let i = groups.length - 1; i >= 0; i -= 1) {
      const group = groups[i]!;
      if (contains(group.box, box)) {
        frame = group.id;
        break;
      }
    }

    const padded = {
      x0: box.x0 - margin,
      y0: box.y0 - margin,
      x1: box.x1 + margin,
      y1: box.y1 + margin,
    };
    // Wrapped rows in one logical band have different main coordinates. Packed bands can
    // share a coordinate, so the physical row alone is not a substitute for the rank.
    const adjacent =
      last !== undefined &&
      frame === lastFrame &&
      rank.get(id) === rank.get(last.id) &&
      member[main] === last[main] &&
      box[low] - last.box[high] <= JOIN_GAP;
    const joined = adjacent && outline !== undefined ? unite(outline, padded) : undefined;
    if (joined !== undefined && clearToJoin(cards, outline!, joined, id)) {
      outline = joined;
    } else {
      if (outline !== undefined) {
        parts.push({ box: outline, margin: inset, memberIds });
        memberIds = [];
      }

      inset = crowded(cards, padded.x0, padded.y0, padded.x1, padded.y1, id) ? 0 : margin;
      outline = inset === 0 ? box : padded;
    }

    memberIds.push(id);
    last = member;
    lastFrame = frame;
  }

  if (outline !== undefined) {
    parts.push({ box: outline, margin: inset, memberIds });
  }

  return parts;
}

/** What a tag keeps off: above all the cards, the lane headers and the strips of the frames' names; then the counts and docked rows of the cards; then the lines and the borders of the frames. */
type Obstacles = {
  readonly hard: Grid;
  readonly soft: Grid;
  readonly lines: Lines;
  readonly frames: readonly GraphRect[];
};

/** A line or border along one axis: where it is on the other, and what it spans on its own. */
type Stroke = { readonly at: number; readonly from: number; readonly to: number };
/** The upright strokes in order of `x`, the flat ones in order of `y`: a tag is small, and a shared grid's cells hold far more lines than it can meet. */
type Lines = { readonly upright: Stroke[]; readonly flat: Stroke[] };

function stroke(lines: Lines, a: GraphPoint, b: GraphPoint): void {
  if (a.x === b.x) {
    lines.upright.push({ at: a.x, from: Math.min(a.y, b.y), to: Math.max(a.y, b.y) });
  } else {
    lines.flat.push({ at: a.y, from: Math.min(a.x, b.x), to: Math.max(a.x, b.x) });
  }
}

/** The first stroke past `at`. */
function past(strokes: readonly Stroke[], at: number): number {
  let low = 0;
  let high = strokes.length;
  while (low < high) {
    const middle = (low + high) >> 1;
    if (strokes[middle]!.at <= at) {
      low = middle + 1;
    } else {
      high = middle;
    }
  }

  return low;
}

/** Whether a stroke lies inside `low`..`high` of its axis and reaches into `from`..`to`. */
function struck(
  strokes: readonly Stroke[],
  low: number,
  high: number,
  from: number,
  to: number,
): boolean {
  for (let i = past(strokes, low); i < strokes.length && strokes[i]!.at < high; i += 1) {
    const each = strokes[i]!;
    if (each.from < to && each.to > from) {
      return true;
    }
  }

  return false;
}

function obstacles(layout: GraphLayout, { bands = [], docked }: Options): Obstacles {
  const hard = emptyGrid();
  const soft = emptyGrid();
  for (const { id, box, hidden } of layout.nodes) {
    put(hard, box, id);
    const leaves = docked?.get(id)?.length ?? 0;
    for (const dock of flowDockBoxes(box, leaves)) {
      put(soft, dock, id);
    }

    if (hidden > 0) {
      put(soft, flowPillBox(box, hidden, leaves > 0), id);
    }
  }

  for (const { heading } of bands) {
    put(hard, heading, '');
  }

  const lines: Lines = { upright: [], flat: [] };
  const frames: GraphRect[] = [];
  for (const { box } of layout.groups ?? []) {
    put(hard, { x0: box.x0, y0: box.y0, x1: box.x1, y1: box.y0 + LABEL_ROW }, '');
    frames.push(box);
    const { x0, y0, x1, y1 } = box;
    stroke(lines, { x: x0, y: y0 }, { x: x1, y: y0 });
    stroke(lines, { x: x0, y: y1 }, { x: x1, y: y1 });
    stroke(lines, { x: x0, y: y0 }, { x: x0, y: y1 });
    stroke(lines, { x: x1, y: y0 }, { x: x1, y: y1 });
  }

  for (const {
    route: { path },
  } of layout.edges) {
    // A flow's lines run along the axes.
    if (path.kind !== 'curve') {
      for (let i = 1; i < path.points.length; i += 1) {
        stroke(lines, path.points[i - 1]!, path.points[i]!);
      }
    }
  }

  lines.upright.sort((a, b) => a.at - b.at);
  lines.flat.sort((a, b) => a.at - b.at);
  return { hard, soft, lines, frames };
}

/** A tag moved along its border still has this much of itself over its outline. */
const HOLD = 24;

/** Offers the places beside each upright line or frame border that crosses one of the two borders where a tag still holds the outline, until one is taken. */
function elsewhere(
  box: GraphRect,
  width: number,
  upper: number,
  lower: number,
  { upright }: Lines,
  offer: (x0: number, y0: number) => boolean,
): void {
  const from = box.x0 + HOLD - width;
  const to = box.x1 - HOLD;
  for (const y0 of [upper, lower]) {
    let tried: number | undefined;
    for (
      let i = past(upright, from - CLEAR - 1);
      i < upright.length && upright[i]!.at <= to + width + CLEAR;
      i += 1
    ) {
      const line = upright[i]!;
      // Legs one above another share a place.
      if (line.at === tried || line.from >= y0 + TAG_HEIGHT + CLEAR || line.to <= y0 - CLEAR) {
        continue;
      }

      tried = line.at;
      for (const x0 of [line.at + CLEAR, line.at - CLEAR - width]) {
        if (x0 >= from && x0 <= to && offer(x0, y0)) {
          return;
        }
      }
    }
  }
}

/**
 * Try both ends of both horizontal borders. Keep the part count even when the name has
 * to shorten. In a crowded corner prefer sharing room with a tag to covering a count or a
 * docked row, and that to covering a card or a header. Of places equal in that, take one clear
 * of lines and frame borders: when no end is, also beside each upright line or border that
 * crosses a border of the outline, and under a frame that ends where the lower tag would be.
 */
function tag(
  part: Part,
  name: string,
  parts: number,
  { hard, soft, lines, frames }: Obstacles,
  tags: Grid,
) {
  const { box, margin } = part;
  const room =
    Math.floor((box.x1 - box.x0 - 2 * (TAG_INSET + TAG_PAD)) / BOLD_CHAR_WIDTH) -
    lengthOf(WORDS.boundaryTag('', parts));
  const label = WORDS.boundaryTag(truncateMiddle(name, Math.max(6, room)), parts);
  const width = Math.ceil(lengthOf(label) * BOLD_CHAR_WIDTH) + 2 * TAG_PAD;
  const start = box.x0 + TAG_INSET;
  const end = Math.max(start, box.x1 - TAG_INSET - width);
  const upper = box.y0 + margin - TAG_HEIGHT - CLEAR;
  const lower = box.y1 - margin + CLEAR;
  let best: GraphRect | undefined;
  let least = Infinity;
  const offer = (x0: number, y0: number) => {
    const candidate = { x0, y0, x1: x0 + width, y1: y0 + TAG_HEIGHT };
    const on = (grid: Grid) => crowded(grid, x0, y0 - CLEAR, candidate.x1, candidate.y1 + CLEAR);
    // The lines only break a tie. They are read first, being the cheapest, and a place that has lost already is read no further.
    const line =
      struck(lines.upright, x0, candidate.x1, y0 - CLEAR, candidate.y1 + CLEAR) ||
      struck(lines.flat, y0 - CLEAR, candidate.y1 + CLEAR, x0, candidate.x1)
        ? 1
        : 0;
    if (line < least) {
      // Each rank outweighs all of the ranks under it: there are never as many tags as `rank`.
      const rank = tags.boxes.length + 2;
      let cost = line + 2 * (on(hard) ? rank * rank : on(soft) ? rank : 0);
      if (cost < least) {
        cost += 2 * neighbours(tags, candidate, 2);
      }

      if (cost < least) {
        least = cost;
        best = candidate;
      }
    }

    return least === 0;
  };

  if (!(offer(start, upper) || offer(end, upper) || offer(start, lower) || offer(end, lower))) {
    elsewhere(box, width, upper, lower, lines, offer);
    if (least > 0) {
      for (const frame of frames) {
        if (
          contains(frame, box) &&
          frame.y1 < lower + TAG_HEIGHT + CLEAR &&
          (offer(start, frame.y1 + CLEAR) || offer(end, frame.y1 + CLEAR))
        ) {
          break;
        }
      }
    }
  }

  put(tags, best!);
  return { label, tag: best!, labelAt: { x: (best!.x0 + best!.x1) / 2, y: best!.y1 - 4 } };
}

/** Outlines for the chosen choices, all of them tested against the final placed footprints. It reads nothing of the originals: what may be said of them is in the choices. */
export function placeBoundaries(
  layout: GraphLayout,
  choices: readonly GraphBoundary[],
  options: Omit<Options, 'model'> = {},
): readonly BoundaryRun[] {
  const down =
    options.direction === undefined ? layout.routing?.down === true : options.direction === 'down';
  const runs: BoundaryRun[] = [];
  const tags = emptyGrid();
  let cards: Grid | undefined;
  let blocked: Obstacles | undefined;
  let shown = 0;
  for (const choice of choices) {
    if (options.visibleIds !== undefined && !options.visibleIds.has(choice.id)) {
      continue;
    }

    if (cards === undefined) {
      cards = emptyGrid();
      for (const { id, box } of layout.nodes) {
        put(cards, box, id);
      }
    }

    blocked ??= obstacles(layout, options);
    const parts = split(layout, cards, choice.memberIds, down, MARGINS[shown]!);
    for (const [i, part] of parts.entries()) {
      runs.push({
        ...choice,
        memberIds: part.memberIds,
        box: part.box,
        part: i + 1,
        parts: parts.length,
        ...tag(part, choice.label, parts.length, blocked, tags),
      });
    }

    shown += 1;
    if (shown === MARGINS.length) {
      break;
    }
  }

  return runs;
}

/** Build a safe menu independently of the visible set. Only selected choices allocate outlines. */
export function boundaryRuns(
  layout: GraphLayout,
  boundaries: readonly GraphBoundary[],
  options: Options = {},
): { readonly choices: readonly GraphBoundary[]; readonly runs: readonly BoundaryRun[] } {
  if (layout.flow === undefined || boundaries.length === 0) {
    return { choices: [], runs: [] };
  }

  const choices = boundaryChoices(boundaries, options.model ?? layout, layout);
  return { choices, runs: placeBoundaries(layout, choices, options) };
}
