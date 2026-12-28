import type { GraphPoint, GraphRect, GraphSceneGroup } from './engine';
import { FRAME_GAP, FRAME_PAD, LABEL_ROW, sceneGroup } from './flowFrames';
import { overlaps, unite } from './geometry';
import type { FlowOptions, GraphLayout } from './layout';
import { orderedGroups } from './shape';
import type { GraphGroup } from './types';

export function flowAxes(down: boolean) {
  return down
    ? ({ main: 'y', cross: 'x', start: 'y0', end: 'y1', low: 'x0', high: 'x1' } as const)
    : ({ main: 'x', cross: 'y', start: 'x0', end: 'x1', low: 'y0', high: 'y1' } as const);
}

export type Axes = {
  readonly main: 'x' | 'y';
  readonly cross: 'x' | 'y';
  readonly start: 'x0' | 'y0';
  readonly end: 'x1' | 'y1';
  readonly low: 'x0' | 'y0';
  readonly high: 'x1' | 'y1';
};

// Index physical rows, not logical ranks. A rank can wrap, and changing one edge can give
// two neighbours different ranks without changing either footprint.
type Row = { readonly main: number; readonly boxes: GraphRect[] };

export type Frame = {
  readonly group: GraphGroup | undefined;
  readonly children: Frame[];
  parent?: Frame;
  depth: number;
  box: GraphRect | undefined;
  pinned: boolean;
  path?: readonly string[];
  readonly rows: Row[];
  reach: number;
};

function frameOf(group?: GraphGroup): Frame {
  return { group, children: [], depth: -1, box: undefined, pinned: false, rows: [], reach: 0 };
}

/** A summary sits in the closed frame's parent. Its top-left corner becomes the origin
 * for reopening, including when this session started with the frame closed. */
export function steadyFrames(options: FlowOptions, previous: GraphLayout) {
  const root = frameOf();
  const frames = new Map<string, Frame>();
  for (const group of orderedGroups(options.groups)) {
    frames.set(group.id, frameOf(group));
  }

  const prior = new Map(previous.groups?.map((group) => [group.id, group.box]));
  for (const frame of frames.values()) {
    const { id, parentId } = frame.group!;
    frame.box = prior.get(id);
    frame.pinned = frame.group!.collapsed === true;
    frame.parent = parentId === undefined ? root : frames.get(parentId)!;
    frame.parent.children.push(frame);
  }

  for (const node of previous.nodes) {
    const opened = node.summaryOf === undefined ? undefined : frames.get(node.summaryOf);
    if (opened !== undefined) {
      opened.box ??= node.box;
      opened.pinned = true;
    }
  }

  const ordered: Frame[] = [];
  const pending = [...root.children].reverse();
  while (pending.length > 0) {
    const frame = pending.pop()!;
    ordered.push(frame);
    frame.depth = frame.parent!.depth + 1;
    for (let i = frame.children.length - 1; i >= 0; i -= 1) {
      pending.push(frame.children[i]!);
    }
  }

  return { root, frames, prior, ordered };
}

export function framePath(frame: Frame): readonly string[] {
  if (frame.path === undefined) {
    const labels: string[] = [];
    for (let next: Frame | undefined = frame; next?.group !== undefined; next = next.parent) {
      labels.push(next.group.label);
    }

    frame.path = labels.reverse();
  }

  return frame.path;
}

export function drawFrames(ordered: readonly Frame[]): GraphSceneGroup[] {
  const result: GraphSceneGroup[] = [];
  for (const { group, depth, box } of ordered) {
    if (box !== undefined) {
      result.push(sceneGroup(group!, depth, box));
    }
  }

  return result;
}

function rowAt(rows: readonly Row[], main: number): number {
  let first = 0;
  let end = rows.length;
  while (first < end) {
    const mid = (first + end) >>> 1;
    if (rows[mid]!.main < main) {
      first = mid + 1;
    } else {
      end = mid;
    }
  }

  return first;
}

function boxAt(boxes: readonly GraphRect[], cross: number, axis: Axes): number {
  let first = 0;
  let end = boxes.length;
  while (first < end) {
    const mid = (first + end) >>> 1;
    if (boxes[mid]![axis.high] <= cross) {
      first = mid + 1;
    } else {
      end = mid;
    }
  }

  return first;
}

export function occupy(frame: Frame, axis: Axes, at: GraphPoint, box: GraphRect): void {
  const main = at[axis.main];
  const i = rowAt(frame.rows, main);
  let row = frame.rows[i];
  if (row?.main !== main) {
    row = { main, boxes: [] };
    frame.rows.splice(i, 0, row);
  }

  const { boxes } = row;
  boxes.splice(boxAt(boxes, box[axis.low], axis), 0, box);
  const reach = main - box[axis.start];
  if (reach > frame.reach) {
    frame.reach = reach;
  }
}

/** Only immediate children matter. A child rectangle already excludes all its descendants. */
export function obstruction(
  frame: Frame,
  axis: Axes,
  box: GraphRect,
  gap: number,
  except?: Frame,
): GraphRect | undefined {
  // Fractional text estimates put exact contacts a few ulps either side of the gap.
  const pad = gap - 1e-7;
  const reach = frame.reach + pad;
  for (let i = rowAt(frame.rows, box[axis.start] - reach); i < frame.rows.length; i += 1) {
    const { main, boxes } = frame.rows[i]!;
    if (main > box[axis.end] + reach) {
      break;
    }

    for (let j = boxAt(boxes, box[axis.low] - pad, axis); j < boxes.length; j += 1) {
      const other = boxes[j]!;
      if (other[axis.low] >= box[axis.high] + pad) {
        break;
      }

      if (overlaps(box, other, pad)) {
        return other;
      }
    }
  }

  for (const child of frame.children) {
    if (
      child !== except &&
      child.box !== undefined &&
      overlaps(box, child.box, Math.min(pad, FRAME_GAP - 1e-7))
    ) {
      return child.box;
    }
  }

  return undefined;
}

export function outside(box: GraphRect, levels: number): GraphRect {
  const pad = levels * FRAME_PAD;
  return {
    x0: box.x0 - pad,
    y0: box.y0 - pad - levels * LABEL_ROW,
    x1: box.x1 + pad,
    y1: box.y1 + pad,
  };
}

/** Test every changed rectangle against the parent's direct members and other children
 * before committing any growth. A rejected addition must not leave a larger empty frame. */
export function enclose(frame: Frame, axis: Axes, box: GraphRect): boolean {
  let changes: Array<{ frame: Frame; box: GraphRect }> | undefined;
  let inner = box;
  for (let next: Frame | undefined = frame; next?.parent !== undefined; next = next.parent) {
    const required = outside(inner, 1);
    const old = next.box;
    if (old !== undefined) {
      const leading = old.x0 <= required.x0 + 1e-7 && old.y0 <= required.y0 + 1e-7;
      if (leading && old.x1 >= required.x1 - 1e-7 && old.y1 >= required.y1 - 1e-7) {
        break;
      }

      if (next.pinned && !leading) {
        return false;
      }
    }

    inner = unite(old, required);
    if (obstruction(next.parent, axis, inner, FRAME_GAP, next) !== undefined) {
      return false;
    }

    (changes ??= []).push({ frame: next, box: inner });
  }

  if (changes !== undefined) {
    for (const change of changes) {
      change.frame.box = change.box;
    }
  }

  return true;
}
