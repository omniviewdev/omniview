import type { GraphPoint, GraphRect } from './engine';
import { BOLD_CHAR_WIDTH, lengthOf, overlaps, truncateMiddle, unite } from './geometry';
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
  /** The lane headers drawn with the flow. A tag never sits on one. */
  readonly bands?: readonly LaneBand[] | undefined;
};

// Three nested margins keep coincident outlines visible inside the placer's 16-unit clearance.
const MARGINS = [8, 6, 4] as const;
// A normal sibling gap is 20. A rank can also contain a wide space left by a subtree.
const JOIN_GAP = 24;
const TAG_HEIGHT = 14;
const TAG_INSET = 6;
// The tag's own room round its text.
const TAG_PAD = 3;

/** The list uses all public originals. The toolbar and tags use only drawn ones, but a folded
 * stub still rules out displaying a name or key derived from the whole set. Never copy a raw
 * boundary into a scene: its id is for selection, not a replacement for a missing label. */
export function boundaryChoices(boundaries: readonly GraphBoundary[], source: Pick<GraphModel, 'byId'> | GraphLayout, drawn?: GraphLayout): readonly GraphBoundary[] {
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
      choices.push(restricted
        ? { id, memberIds, label: WORDS.boundary, kind: 'custom' }
        : { id, memberIds, label: boundary.label.trim() === '' ? WORDS.boundary : boundary.label, kind: boundary.kind, hue: boundary.hue });
    }
  }

  return choices.sort((a, b) => compare(a.id, b.id));
}

const contains = (outer: GraphRect, inner: GraphRect) => outer.x0 <= inner.x0 && outer.y0 <= inner.y0 && outer.x1 >= inner.x1 && outer.y1 >= inner.y1;

// The footprints of the drawing, and the tags placed so far, in a uniform grid made once for all the outlines of a call: a question about
// a rectangle reads the few cells it covers, not every card. A card is about a cell wide, so it is in a handful of them.
const CELL = 256;
const STRIDE = 1 << 20;

type Grid = {
  readonly boxes: GraphRect[];
  readonly ids: Array<string | undefined>;
  readonly cells: Map<number, number[]>;
};

const emptyGrid = (): Grid => ({ boxes: [], ids: [], cells: new Map() });

function put(grid: Grid, box: GraphRect, id?: string): void {
  const at = grid.boxes.length;
  grid.boxes.push(box);
  grid.ids.push(id);
  const lastX = Math.floor(box.x1 / CELL);
  const lastY = Math.floor(box.y1 / CELL);
  for (let cx = Math.floor(box.x0 / CELL); cx <= lastX; cx += 1) {
    for (let cy = Math.floor(box.y0 / CELL); cy <= lastY; cy += 1) {
      const cell = grid.cells.get(cx * STRIDE + cy);
      if (cell === undefined) {
        grid.cells.set(cx * STRIDE + cy, [at]);
      } else {
        cell.push(at);
      }
    }
  }
}

/** Whether a box other than the one named `except` overlaps the rectangle. */
function crowded(grid: Grid, x0: number, y0: number, x1: number, y1: number, except?: string): boolean {
  if (x0 >= x1 || y0 >= y1) {
    return false;
  }

  const lastX = Math.floor(x1 / CELL);
  const lastY = Math.floor(y1 / CELL);
  for (let cx = Math.floor(x0 / CELL); cx <= lastX; cx += 1) {
    for (let cy = Math.floor(y0 / CELL); cy <= lastY; cy += 1) {
      const cell = grid.cells.get(cx * STRIDE + cy);
      if (cell === undefined) {
        continue;
      }

      for (let i = 0; i < cell.length; i += 1) {
        const at = cell.at(i)!;
        const other = grid.boxes.at(at)!;
        if (other.x0 < x1 && x0 < other.x1 && other.y0 < y1 && y0 < other.y1 && grid.ids.at(at) !== except) {
          return true;
        }
      }
    }
  }

  return false;
}

/** How many boxes overlap `box` when it is `pad` larger on every side, each counted once however many cells it is in. */
function neighbours(grid: Grid, box: GraphRect, pad: number): number {
  const seen: number[] = [];
  const lastX = Math.floor((box.x1 + pad) / CELL);
  const lastY = Math.floor((box.y1 + pad) / CELL);
  for (let cx = Math.floor((box.x0 - pad) / CELL); cx <= lastX; cx += 1) {
    for (let cy = Math.floor((box.y0 - pad) / CELL); cy <= lastY; cy += 1) {
      const cell = grid.cells.get(cx * STRIDE + cy);
      for (let i = 0; cell !== undefined && i < cell.length; i += 1) {
        const at = cell.at(i)!;
        if (!seen.includes(at) && overlaps(grid.boxes.at(at)!, box, pad)) {
          seen.push(at);
        }
      }
    }
  }

  return seen.length;
}

/** An outline is clear but for the cards it holds, so a join can only meet a card in what it adds: the four strips of the new outline beyond the old one. */
function clearToJoin(cards: Grid, outline: GraphRect, joined: GraphRect, joining: string): boolean {
  return !(crowded(cards, joined.x0, joined.y0, joined.x1, outline.y0, joining)
    || crowded(cards, joined.x0, outline.y1, joined.x1, joined.y1, joining)
    || crowded(cards, joined.x0, outline.y0, outline.x0, outline.y1, joining)
    || crowded(cards, outline.x1, outline.y0, joined.x1, outline.y1, joining));
}

type Part = { readonly box: GraphRect; readonly margin: number; readonly memberIds: readonly string[] };

function split(layout: GraphLayout, cards: Grid, ids: readonly string[], down: boolean, margin: number): Part[] {
  const main = down ? 'y' : 'x';
  const low = down ? 'x0' : 'y0';
  const high = down ? 'x1' : 'y1';
  const rank = layout.flow!.rank;
  const members = ids.map((id) => layout.byId.get(id)!);
  members.sort((a, b) => rank.get(a.id)! - rank.get(b.id)! || a[main] - b[main] || a.box[low] - b.box[low] || compare(a.id, b.id));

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
      const group = groups.at(i)!;
      if (contains(group.box, box)) {
        frame = group.id;
        break;
      }
    }

    const padded = { x0: box.x0 - margin, y0: box.y0 - margin, x1: box.x1 + margin, y1: box.y1 + margin };
    // Wrapped rows in one logical band have different main coordinates. Packed bands can
    // share a coordinate, so the physical row alone is not a substitute for the rank.
    const adjacent = last !== undefined && frame === lastFrame && rank.get(id) === rank.get(last.id)
      && member[main] === last[main] && box[low] - last.box[high] <= JOIN_GAP;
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

/** Try both ends of both horizontal borders. Keep the part count even when the name has
 * to shorten. In a crowded corner prefer sharing room with a tag to covering a node, and
 * never sit on a lane header, which is nothing to share. */
function tag(part: Part, name: string, parts: number, cards: Grid, tags: Grid, headings: readonly GraphRect[]) {
  const { box, margin } = part;
  const room = Math.floor((box.x1 - box.x0 - 2 * (TAG_INSET + TAG_PAD)) / BOLD_CHAR_WIDTH) - lengthOf(WORDS.boundaryTag('', parts));
  const label = WORDS.boundaryTag(truncateMiddle(name, Math.max(6, room)), parts);
  const width = Math.ceil(lengthOf(label) * BOLD_CHAR_WIDTH) + 2 * TAG_PAD;
  const start = box.x0 + TAG_INSET;
  const end = Math.max(start, box.x1 - TAG_INSET - width);
  let best: GraphRect | undefined;
  let least = Infinity;
  for (const y0 of [box.y0 + margin - TAG_HEIGHT, box.y1 - margin]) {
    for (const x0 of [start, end]) {
      const candidate = { x0, y0, x1: x0 + width, y1: y0 + TAG_HEIGHT };
      const covered = crowded(cards, candidate.x0, candidate.y0, candidate.x1, candidate.y1) || headings.some((heading) => overlaps(heading, candidate));
      const cost = (covered ? tags.boxes.length + 1 : 0) + neighbours(tags, candidate, 2);
      if (cost < least) {
        least = cost;
        best = candidate;
        if (cost === 0) {
          break;
        }
      }
    }

    if (least === 0) {
      break;
    }
  }

  put(tags, best!);
  return { label, tag: best!, labelAt: { x: (best!.x0 + best!.x1) / 2, y: best!.y1 - 4 } };
}

const NO_HEADINGS: readonly GraphRect[] = [];

/** Build a safe menu independently of the visible set. Only selected choices allocate
 * outlines, and all of them are tested against the final placed footprints. */
export function boundaryRuns(layout: GraphLayout, boundaries: readonly GraphBoundary[], options: Options = {}): { readonly choices: readonly GraphBoundary[]; readonly runs: readonly BoundaryRun[] } {
  if (layout.flow === undefined || boundaries.length === 0) {
    return { choices: [], runs: [] };
  }

  const choices = boundaryChoices(boundaries, options.model ?? layout, layout);
  const down = options.direction === undefined ? layout.routing?.down === true : options.direction === 'down';
  const headings = options.bands === undefined ? NO_HEADINGS : options.bands.map(({ heading }) => heading);
  const runs: BoundaryRun[] = [];
  const tags = emptyGrid();
  let cards: Grid | undefined;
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

    const parts = split(layout, cards, choice.memberIds, down, MARGINS.at(shown)!);
    for (const [i, part] of parts.entries()) {
      runs.push({ ...choice, memberIds: part.memberIds, box: part.box, part: i + 1, parts: parts.length, ...tag(part, choice.label, parts.length, cards, tags, headings) });
    }

    shown += 1;
    if (shown === MARGINS.length) {
      break;
    }
  }

  return { choices, runs };
}
