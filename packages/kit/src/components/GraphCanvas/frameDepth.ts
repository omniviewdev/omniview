import { truncateMiddle } from './geometry';
import type { CanvasNode, GraphGroup } from './types';

type Frame = {
  readonly group: GraphGroup;
  parent: Frame | undefined;
  /** For a deeper frame only, the second level that takes its members. */
  inner: Frame | undefined;
  depth: number;
  name?: string;
};

/** Both callers pass the same cycle-free, id-ordered forest from orderedGroups. Index each parent link once, without materializing paths. */
function indexFrames(groups: readonly GraphGroup[]): Map<string, Frame> {
  const frames = new Map<string, Frame>();
  for (const group of groups) {
    frames.set(group.id, { group, parent: undefined, inner: undefined, depth: 0 });
  }

  const pending: Frame[] = [];
  for (const frame of frames.values()) {
    let parent: Frame | undefined = frame;
    while (parent?.depth === 0) {
      pending.push(parent);
      parent = parent.group.parentId === undefined ? undefined : frames.get(parent.group.parentId);
    }

    while (pending.length > 0) {
      const child = pending.pop()!;
      child.parent = parent;
      child.depth = (parent?.depth ?? 0) + 1;
      child.inner = parent?.depth === 2 ? parent : parent?.inner;
      parent = child;
    }
  }

  return frames;
}

/** Retain the outer frames and the actual leaf, even for a row at every level of a very deep chain. The drawing already labels the root separately. */
function breadcrumb(frame: Frame, view: 'graph' | 'list'): string {
  const tail = view === 'graph' ? 2 : 6;
  const labels: string[] = [];
  let part: Frame | undefined = frame;
  while (part !== undefined && (view === 'list' || part.parent !== undefined)) {
    labels.push(part.group.label);
    part = part.parent;
    if (labels.length === tail && part?.inner !== undefined) {
      labels.push('…');
      part = part.inner;
    }
  }

  return labels.reverse().join(' / ');
}

/** Resolve only the original groups named by list members and summaries, not every possible prefix. */
export function frameNames(groups: readonly GraphGroup[]): (id: string) => string | undefined {
  const frames = indexFrames(groups);
  return (id) => {
    const frame = frames.get(id);
    if (frame === undefined) {
      return undefined;
    }

    frame.name ??= breadcrumb(frame, 'list');
    return frame.name;
  };
}

type Projection = { readonly nodes: readonly CanvasNode[]; readonly groups: readonly GraphGroup[] };

/** Fold only the drawing, after docking, stacking and collapse have used original membership. */
export function compactFrames(
  nodes: readonly CanvasNode[],
  groups: readonly GraphGroup[],
): Projection {
  if (!groups.some((group) => group.parentId !== undefined)) {
    return { nodes, groups };
  }

  const frames = indexFrames(groups);
  if (!groups.some((group) => frames.get(group.id)!.inner !== undefined)) {
    return { nodes, groups };
  }

  let projected: CanvasNode[] | undefined;
  const occupied = new Set<Frame>();
  for (let i = 0; i < nodes.length; i += 1) {
    const node = nodes[i]!;
    const leaf = node.groupId === undefined ? undefined : frames.get(node.groupId);
    if (leaf?.inner === undefined) {
      continue;
    }

    projected ??= nodes.slice();
    projected[i] = { ...node, groupId: leaf.inner.group.id };
    for (let at = leaf; at !== leaf.inner && !occupied.has(at); at = at.parent!) {
      occupied.add(at);
    }
  }

  // Label one real path, never sibling names joined as ancestors. Prefer the deepest path, then the lowest id. Count other occupied groups once each.
  const folds = new Map<Frame, { count: number; leaf: Frame }>();
  for (const frame of frames.values()) {
    if (frame.inner === undefined || !occupied.has(frame)) {
      continue;
    }

    const fold = folds.get(frame.inner);
    if (fold === undefined) {
      folds.set(frame.inner, { count: 1, leaf: frame });
    } else {
      fold.count += 1;
      if (frame.depth > fold.leaf.depth) {
        fold.leaf = frame;
      }
    }
  }

  const visible: GraphGroup[] = [];
  for (const frame of frames.values()) {
    if (frame.inner !== undefined) {
      continue;
    }

    const fold = folds.get(frame);
    if (fold === undefined) {
      visible.push(frame.group);
    } else {
      const others = fold.count - (fold.leaf.depth - frame.depth);
      const label = breadcrumb(fold.leaf, 'graph') + (others === 0 ? '' : ` +${String(others)}`);
      visible.push({ ...frame.group, label: truncateMiddle(label, 96) });
    }
  }

  return { nodes: projected ?? nodes, groups: visible };
}
