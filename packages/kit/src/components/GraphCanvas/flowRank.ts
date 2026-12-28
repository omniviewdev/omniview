import type { FlowOptions } from './layout';
import { compare, type GraphModel } from './model';
import type { CanvasEdge, GraphEdgeRole } from './types';

/** One forest across all frames. The roots and each sibling list are in packing order. */
export type FlowRanks = {
  readonly rank: ReadonlyMap<string, number>;
  readonly parent: ReadonlyMap<string, string>;
  readonly children: ReadonlyMap<string, readonly string[]>;
  readonly roots: readonly string[];
  /** Original edge ids, including spine loops, which cannot impose a rank constraint. */
  readonly reversed: ReadonlySet<string>;
  /** In edge-id order, oriented for ranking only, without loops. */
  readonly spineEdges: readonly CanvasEdge[];
  /** Nodes whose requested lane would violate the rank constraints. */
  readonly conflicts: readonly string[];
};

const DEFAULT_SPINE: readonly GraphEdgeRole[] = ['hierarchy', 'flow'];
const SWEEPS = 4;

/** Only these working records change. Successors follow the oriented spine; children follow the chosen parent. */
type Member = {
  readonly id: string;
  readonly tier: number | undefined;
  readonly hint: number;
  readonly successors: Member[];
  parent?: Member;
  children?: Member[];
  cursor: number;
  finish: number;
  rank: number;
  ceiling: number;
  leaves: number;
  across: number;
  sum: number;
  count: number;
};

/** Walk in node-id order, then outgoing edge-id order (the model's order). A chain needs no call stack. */
function finishOrder(
  model: GraphModel,
  members: ReadonlyMap<string, Member>,
  spine: readonly GraphEdgeRole[],
): Member[] {
  const path: Member[] = [];
  const finished: Member[] = [];
  for (const root of members.values()) {
    if (root.cursor !== -1) {
      continue;
    }

    root.cursor = 0;
    path.push(root);
    for (let top = path[path.length - 1]; top !== undefined; top = path[path.length - 1]) {
      const edge = model.outgoing.get(top.id)?.[top.cursor];
      if (edge === undefined) {
        top.finish = finished.length;
        finished.push(top);
        path.pop();
        continue;
      }

      top.cursor += 1;
      if (spine.includes(edge.role ?? 'reference')) {
        const next = members.get(edge.to)!;
        if (next.cursor === -1) {
          next.cursor = 0;
          path.push(next);
        }
      }
    }
  }

  return finished;
}

type FixedForest = Pick<FlowRanks, 'rank' | 'parent'>;

/** Reverse finish order is topological after reversing back edges. Earlier feasible pins take precedence.
 * In a live drawing only newcomers need a rank. Propagate from each survivor's actual rank,
 * even when removing an incoming line made it a root or adding one crossed its existing band. */
function assignRanks(finished: readonly Member[], pinned: boolean, fixed?: FixedForest): void {
  if (pinned) {
    // Even an extreme pin must leave an exact integer rank for every successor on the longest path.
    for (const member of finished) {
      for (const next of member.successors) {
        member.ceiling = Math.min(member.ceiling, next.ceiling - 1);
      }
    }
  }

  for (let i = finished.length - 1; i >= 0; i -= 1) {
    const member = finished[i]!;
    const tier = member.tier;
    const held = fixed?.rank.get(member.id);
    if (held !== undefined) {
      member.rank = held;
    } else if (
      pinned &&
      tier !== undefined &&
      Number.isInteger(tier) &&
      tier > member.rank &&
      tier <= member.ceiling
    ) {
      member.rank = tier;
    }

    // A previous leaf could already occupy the last representable tier.
    const after = Math.min(member.rank + 1, Number.MAX_SAFE_INTEGER);
    for (const next of member.successors) {
      next.rank = Math.max(next.rank, after);
      const parent = next.parent;
      const preferred = fixed?.parent.get(next.id);
      if (
        parent === undefined ||
        (parent.id !== preferred &&
          (member.id === preferred ||
            member.rank < parent.rank ||
            (member.rank === parent.rank && compare(member.id, parent.id) < 0)))
      ) {
        next.parent = member;
      }
    }
  }
}

const byCentre = (a: Member, b: Member): number =>
  a.across - b.across || a.hint - b.hint || compare(a.id, b.id);

/** Estimate cross-axis positions before packing: one unit per leaf, each parent centred over its span. */
function spread(siblings: readonly Member[], start: number): void {
  let cursor = start;
  for (const member of siblings) {
    member.across = cursor + member.leaves / 2;
    cursor += member.leaves;
  }
}

/** Alternate predecessor and successor barycentres. Each subtree votes as a block, never as separate ranks. */
function sweep(finished: readonly Member[], roots: Member[]): void {
  for (const member of finished) {
    if (member.children === undefined) {
      member.leaves = 1;
    }

    if (member.parent !== undefined) {
      member.parent.leaves += member.leaves;
    }
  }

  for (let pass = 0; pass < SWEEPS; pass += 1) {
    spread(roots, 0);
    for (let i = finished.length - 1; i >= 0; i -= 1) {
      const member = finished[i]!;
      member.sum = 0;
      member.count = 0;
      if (member.children !== undefined) {
        spread(member.children, member.across - member.leaves / 2);
      }
    }

    const forward = pass % 2 === 0;
    for (const from of finished) {
      for (const to of from.successors) {
        if (to.parent !== from) {
          const target = forward ? to : from;
          target.sum += forward ? from.across : to.across;
          target.count += 1;
        }
      }
    }

    // Children finish before their parent. Carry totals, not averages, so each extra edge weighs the same.
    for (const member of finished) {
      if (member.count > 0) {
        member.across = member.sum / member.count;
        if (member.parent !== undefined) {
          member.parent.sum += member.sum;
          member.parent.count += member.count;
        }
      }

      if (member.children !== undefined && member.children.length > 1) {
        member.children.sort(byCentre);
      }
    }

    roots.sort(byCentre);
  }
}

export function rankFlow(model: GraphModel, options: FlowOptions, fixed?: FixedForest): FlowRanks {
  const spine = options.spine ?? DEFAULT_SPINE;
  const pinned = (options.lanes?.length ?? 0) > 0;
  const members = new Map<string, Member>();
  let hasHints = false;
  for (const id of [...model.byId.keys()].sort(compare)) {
    const tier = model.byId.get(id)!.tier;
    const hint = !pinned && tier !== undefined && Number.isSafeInteger(tier) && tier > 0 ? tier : 0;
    hasHints ||= hint > 0;
    members.set(id, {
      id,
      tier,
      hint,
      successors: [],
      cursor: -1,
      finish: -1,
      rank: 0,
      ceiling: Number.MAX_SAFE_INTEGER,
      leaves: 0,
      across: 0,
      sum: 0,
      count: 0,
    });
  }

  const finished = finishOrder(model, members, spine);
  const spineEdges: CanvasEdge[] = [];
  const reversed = new Set<string>();
  for (const edge of model.edges) {
    if (!spine.includes(edge.role ?? 'reference')) {
      continue;
    }

    const from = members.get(edge.from)!;
    const to = members.get(edge.to)!;
    // Only a back edge points to a later finish. Keep both ids of a reciprocal pair.
    if (from.finish > to.finish) {
      from.successors.push(to);
      spineEdges.push(edge);
    } else {
      reversed.add(edge.id);
      if (from !== to) {
        to.successors.push(from);
        spineEdges.push({ ...edge, from: to.id, to: from.id });
      }
    }
  }

  assignRanks(finished, pinned, fixed);
  const rank = new Map<string, number>();
  const parent = new Map<string, string>();
  const children = new Map<string, string[]>();
  const roots: Member[] = [];
  const conflicts: string[] = [];
  for (const member of members.values()) {
    rank.set(member.id, member.rank);
    if (pinned && member.tier !== undefined && member.tier !== member.rank) {
      conflicts.push(member.id);
    }

    if (member.parent === undefined) {
      roots.push(member);
    } else {
      parent.set(member.id, member.parent.id);
      (member.parent.children ??= []).push(member);
    }
  }

  // Before the first sweep all centres coincide, so only tier hints can change the initial id order.
  if (fixed === undefined && hasHints) {
    roots.sort(byCentre);
    for (const member of finished) {
      member.children?.sort(byCentre);
    }
  }

  if (fixed === undefined && spineEdges.length > parent.size) {
    sweep(finished, roots);
  }

  for (const member of members.values()) {
    if (member.children !== undefined) {
      children.set(
        member.id,
        member.children.map((child) => child.id),
      );
    }
  }

  return {
    rank,
    parent,
    children,
    roots: roots.map((root) => root.id),
    reversed,
    spineEdges,
    conflicts,
  };
}
