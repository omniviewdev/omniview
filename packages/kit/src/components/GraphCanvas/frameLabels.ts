import type { GraphSceneGroup } from './engine';
import { frameNames } from './frameDepth';
import { laneNames } from './laneBands';
import type { GraphLayout } from './layout';
import type { GraphModel } from './model';
import { orderedGroups, type ShapedGraph } from './shape';
import type { CanvasNode, GraphBoundaryKind, GraphGroup, GraphLane } from './types';
import { WORDS } from './words';

type SummaryLabel = {
  readonly label: string;
  readonly count: number;
  readonly activity: CanvasNode['activity'];
};

export type FrameLabel = GraphSceneGroup &
  SummaryLabel & { readonly kind: GraphBoundaryKind; readonly collapsed: boolean };

type RowLabels = { readonly frame: string | undefined; readonly lane: string | undefined };

export type FrameLabels = {
  readonly groups: readonly FrameLabel[];
  /** Short names for controls, including deeper groups but not unnamed singletons. */
  readonly names: ReadonlyMap<string, string>;
  /** Safe original breadcrumb of each summary, keyed by its drawing id. */
  readonly summaryPaths: ReadonlyMap<string, string>;
  /** A summary can survive without a drawn frame. Its count excludes protected members still drawn separately. */
  readonly summaries: ReadonlyMap<string, SummaryLabel>;
  /** Original ids, including folded members. Restricted members disclose no row metadata. */
  readonly byId: ReadonlyMap<string, RowLabels>;
};

const severity: Readonly<Record<NonNullable<CanvasNode['activity']>, number>> = {
  healthy: 1,
  progress: 2,
  attention: 3,
  error: 4,
};

// Scratch totals only. Neither the layout nor the caller's group tree stores observation data.
type Total = { count: number; activity: CanvasNode['activity']; restricted: boolean };
type Frame = Total & { readonly group: GraphGroup; children: number };

function worst(a: CanvasNode['activity'], b: CanvasNode['activity']): CanvasNode['activity'] {
  return a === undefined || (b !== undefined && severity[b] > severity[a]) ? b : a;
}

export function restrictedMember(node: CanvasNode): boolean {
  return node.state === 'unknown' || node.state === 'unavailable';
}

function include(total: Total, node: CanvasNode): void {
  total.count += 1;
  if (restrictedMember(node)) {
    total.restricted = true;
  } else {
    total.activity = worst(total.activity, node.activity);
  }
}

/** Charge the original id once, never its stack, dock or summary as well. Process each parent link once, inside out, even in a deep chain. */
function totalsOf(
  model: Pick<GraphModel, 'nodes'>,
  groups: readonly GraphGroup[],
): Map<string, Frame> {
  const frames = new Map<string, Frame>();
  for (const group of groups) {
    frames.set(group.id, { group, children: 0, count: 0, activity: undefined, restricted: false });
  }

  for (const group of groups) {
    if (group.parentId !== undefined) {
      frames.get(group.parentId)!.children += 1;
    }
  }

  for (const node of model.nodes) {
    const frame = node.groupId === undefined ? undefined : frames.get(node.groupId);
    if (frame !== undefined) {
      include(frame, node);
    }
  }

  const ready: Frame[] = [];
  for (const frame of frames.values()) {
    if (frame.children === 0) {
      ready.push(frame);
    }
  }

  for (const frame of ready) {
    if (frame.group.parentId === undefined) {
      continue;
    }

    const parent = frames.get(frame.group.parentId)!;
    parent.count += frame.count;
    parent.activity = worst(parent.activity, frame.activity);
    parent.restricted ||= frame.restricted;
    parent.children -= 1;
    if (parent.children === 0) {
      ready.push(parent);
    }
  }

  return frames;
}

/** Use the original (unshaped) model and groups. The layout supplies geometry and the already folded, fitted names only. A list above the drawing limit has no layout. */
export function frameLabels(
  layout: GraphLayout | undefined,
  model: Pick<GraphModel, 'nodes' | 'byId'>,
  groups: readonly GraphGroup[],
  lanes: readonly GraphLane[] = [],
  shaped?: Pick<ShapedGraph, 'groupForSummary' | 'members' | 'holder'>,
): FrameLabels {
  const drawn: FrameLabel[] = [];
  const names = new Map<string, string>();
  const summaryPaths = new Map<string, string>();
  const summaries = new Map<string, SummaryLabel>();
  const byId = new Map<string, RowLabels>();
  const result = { groups: drawn, names, summaryPaths, summaries, byId };
  if (groups.length === 0 && lanes.length === 0) {
    return result;
  }

  const ordered = orderedGroups(groups);
  const frames = totalsOf(model, ordered);
  // Redact before building breadcrumbs: a public child can have a parent whose name is not safe to repeat.
  let safe: GraphGroup[] | undefined;
  for (const [index, group] of ordered.entries()) {
    const { restricted, count } = frames.get(group.id)!;
    const unnamed = group.label.trim() === '';
    const label = restricted || unnamed ? WORDS.frame : group.label;
    if (!unnamed || count !== 1) {
      names.set(group.id, label);
    }

    if (label !== group.label) {
      safe ??= ordered.slice();
      safe[index] = { ...group, label };
    }
  }

  const name = frameNames(safe ?? ordered);
  for (const placed of layout?.groups ?? []) {
    const frame = frames.get(placed.id);
    if (frame === undefined || placed.depth >= 2 || !names.has(placed.id)) {
      continue;
    }

    const { group, count, activity, restricted } = frame;
    drawn.push({
      ...placed,
      kind: group.kind ?? 'custom',
      collapsed: group.collapsed ?? false,
      count,
      activity,
      label: restricted || placed.label.trim() === '' ? WORDS.frame : placed.label,
      sublabel: restricted ? undefined : placed.sublabel,
    });
  }

  if (shaped !== undefined) {
    for (const [id, groupId] of shaped.groupForSummary) {
      const frame = frames.get(groupId)!;
      const total: Total = { count: 0, activity: undefined, restricted: frame.restricted };
      for (const member of shaped.members.get(id)!) {
        include(total, model.byId.get(member)!);
      }

      const label = total.restricted ? WORDS.frame : (names.get(groupId) ?? WORDS.frame);
      summaries.set(id, { label, count: total.count, activity: total.activity });
      summaryPaths.set(id, name(groupId)!);
    }
  }

  const tiers = laneNames(lanes);
  const ranks = tiers.size === 0 ? undefined : layout?.flow?.rank;
  for (const node of model.nodes) {
    if (restrictedMember(node)) {
      continue;
    }

    const id =
      node.groupId === undefined || names.has(node.groupId)
        ? node.groupId
        : frames.get(node.groupId)?.group.parentId;
    const frame = id === undefined ? undefined : name(id);
    // Keep a requested tier even on a conflict. Otherwise read the rank of the final card, including through nested folds.
    const tier = node.tier ?? ranks?.get(shaped?.holder.get(node.id) ?? node.id);
    const lane = tier === undefined ? undefined : tiers.get(tier);
    if (frame !== undefined || lane !== undefined) {
      byId.set(node.id, { frame, lane });
    }
  }

  return result;
}
