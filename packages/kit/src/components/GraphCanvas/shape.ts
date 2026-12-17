import { compare } from './model';
import type { CanvasEdge, CanvasNode, GraphEdgeRole, GraphGroup, GraphReductions } from './types';

/** The original flow, before any folding. A selection names an original, not a card. */
export type ShapeInput = {
  readonly nodes: readonly CanvasNode[];
  readonly edges: readonly CanvasEdge[];
  readonly groups?: readonly GraphGroup[] | undefined;
  readonly centreId?: string | undefined;
  readonly selectedId?: string | undefined;
  readonly selectedEdgeId?: string | undefined;
  readonly protectedIds?: ReadonlySet<string> | undefined;
  /**
   * Open a stack or summary by its drawn id, a frame by its group id, or pills by their owner's id.
   * Include a stack's original ids to keep its members open across changes in their connections.
   * Node ids take precedence over matching group ids. A closed frame overrides descendant expansions.
   */
  readonly expanded?: ReadonlySet<string> | undefined;
  /** Maximum number of drawn nodes, unless the protected nodes alone exceed it. Default 250. */
  readonly budget?: number | undefined;
};

/** The drawing and its index back to the original flow. No synthetic id is a live target. */
export type ShapedGraph = {
  readonly nodes: readonly CanvasNode[];
  readonly edges: readonly CanvasEdge[];
  readonly groups: readonly GraphGroup[];
  readonly reductions: GraphReductions;
  /** Hidden original to its final drawn owner, even across several reductions. */
  readonly holder: ReadonlyMap<string, string>;
  /** Drawn owner to every original it hides, including pills. */
  readonly members: ReadonlyMap<string, readonly string[]>;
  /** Original owner to all its pills, including those beyond the first three. */
  readonly docked: ReadonlyMap<string, readonly string[]>;
  /** Original member to the stack subsumed by a drawn summary. Excludes pills; the savings count as collapsed. */
  readonly nestedStacks: ReadonlyMap<string, { readonly id: string; readonly size: number }>;
  /** Drawn edge to every original on that line, including the representative. */
  readonly bundles: ReadonlyMap<string, readonly string[]>;
  /** Original nodes outside the budget with no drawn owner. */
  readonly overflow: readonly string[];
  readonly groupForSummary: ReadonlyMap<string, string>;
};

const STACK_MIN = 4;
const DRAW_LIMIT = 250;
// Prefer a structural parent for siblings and a spine representative for bundles with mixed roles.
type PairOfBits = 0 | 1 | 2 | 3;
const roleOrder: Readonly<Record<GraphEdgeRole, PairOfBits>> = { hierarchy: 0, flow: 1, placement: 2, reference: 3 };
const stateCode: Readonly<Record<CanvasEdge['state'], PairOfBits>> = { present: 0, removed: 1, 'last-seen': 2, unavailable: 3 };
const markCode: Readonly<Record<NonNullable<CanvasEdge['mark']>, 1 | 2 | 3>> = { added: 1, removed: 2, changed: 3 };
const byId = (a: { readonly id: string }, b: { readonly id: string }): number => compare(a.id, b.id);

/** Stable sort keeps the first valid occurrence of each id. Already ordered input needs no copy. */
function ordered<T extends { readonly id: string }>(input: readonly T[], keep?: (value: T) => boolean): readonly T[] {
  if (input.every((value, i) => (keep === undefined || keep(value)) && (i === 0 || byId(input.at(i - 1)!, value) < 0))) {
    return input;
  }

  const result = (keep === undefined ? [...input] : input.filter(keep)).sort(byId);
  let n = 0;
  for (const value of result) {
    if (n === 0 || result.at(n - 1)!.id !== value.id) {
      result[n++] = value;
    }
  }

  result.length = n;
  return result;
}

/** The drawing and the list cut the same back edge in a parent cycle. Walk each link at most once. */
export function orderedGroups(groups: readonly GraphGroup[]): readonly GraphGroup[] {
  const sorted = ordered(groups);
  if (!sorted.some((group) => group.parentId !== undefined)) {
    return sorted;
  }

  const known = new Map(sorted.map((group) => [group.id, group]));
  const visitedBy = new Map<string, string>();
  let changed = false;
  for (const start of sorted) {
    let group = start;
    while (group.parentId !== undefined && !visitedBy.has(group.id)) {
      visitedBy.set(group.id, start.id);
      const parent = known.get(group.parentId);
      if (parent === undefined || visitedBy.get(parent.id) === start.id) {
        known.set(group.id, { ...group, parentId: undefined });
        changed = true;
        break;
      }

      group = parent;
    }
  }

  return changed ? sorted.map((group) => known.get(group.id)!) : sorted;
}

// Fingerprints name cards only. Matching always uses the complete structural keys, never a hash.
function fingerprint(key: string): string {
  let a = 0x811c9dc5;
  let b = 5381;
  for (let i = 0; i < key.length; i += 1) {
    const unit = key.charCodeAt(i);
    a = Math.imul(a ^ unit, 0x01000193);
    b = Math.imul(b, 33) ^ unit;
  }

  return `${(a >>> 0).toString(36)}-${(b >>> 0).toString(36)}`;
}

// Resolve even matching fingerprints in structural order, independent of the first sibling or expansion.
function structuralKeys(groups: ReadonlyMap<string, unknown>): Iterable<string> {
  if (groups.size < 2) {
    return groups.keys();
  }

  return Array.from(groups.keys()).sort(compare);
}

function cardId(base: string, reserved: Set<string>): string {
  let id = base;
  for (let suffix = 1; reserved.has(id); suffix += 1) {
    id = `${base}:${suffix}`;
  }

  reserved.add(id);
  return id;
}

type Frame = {
  readonly group: GraphGroup;
  readonly id: string;
  readonly parent: Frame | undefined;
  outer: Frame | undefined;
  card?: Item;
  blocked: boolean;
  count: number;
  visible?: boolean;
};

/** Insertion order is parent first, including when the input names a child first. */
function framesOf(groups: readonly GraphGroup[], reserved: Set<string>, expanded: ShapeInput['expanded']): Map<string, Frame> {
  const frames = new Map<string, Frame>();
  const known = new Map(groups.map((group) => [group.id, group]));
  const chain: GraphGroup[] = [];
  for (const group of groups) {
    let next: GraphGroup | undefined = group;
    while (next !== undefined && !frames.has(next.id)) {
      chain.push(next);
      next = next.parentId === undefined ? undefined : known.get(next.parentId);
    }

    let parent = next === undefined ? undefined : frames.get(next.id);
    while (chain.length > 0) {
      const current = chain.pop()!;
      const id = cardId(`summary:${JSON.stringify(current.id)}`, reserved);
      const opened = parent?.outer === undefined && (expanded?.has(id) === true || expanded?.has(current.id) === true);
      const frame: Frame = { group: current, id, parent, outer: parent?.outer, blocked: opened, count: 0 };
      if (frame.outer === undefined && !opened && current.collapsed === true) {
        frame.outer = frame;
      }

      frames.set(current.id, frame);
      parent = frame;
    }
  }

  return frames;
}

// Only these local records mutate. Each contraction points to one new owner; flatten once, after the budget cut.
type Item = {
  readonly id: string;
  readonly slot: number;
  readonly sample: CanvasNode;
  readonly frame: Frame | undefined;
  readonly summary: Frame | undefined;
  readonly links: CanvasEdge[];
  into?: Item;
  pills?: string[];
  pinned: boolean;
  opened: boolean;
  distance: number;
  size: number;
  docked: number;
  stack?: { readonly id: string; readonly size: number };
  outside?: boolean;
  hidden?: string[];
};

function item(items: Item[], id: string, sample: CanvasNode, frame: Frame | undefined, summary?: Frame): Item {
  const entry: Item = { id, slot: items.length, sample, frame, summary, links: [], pinned: false, opened: false, distance: Infinity, size: id === sample.id ? 1 : 0, docked: 0 };
  items.push(entry);
  return entry;
}

function absorb(owner: Item, child: Item): void {
  child.into = owner;
  owner.size += child.size;
  owner.docked += child.docked;
  owner.distance = Math.min(owner.distance, child.distance);
}

function drawn(original: Item): Item {
  let at = original;
  while (at.into !== undefined) {
    at = at.into;
  }

  return at;
}

/** A breadth-first tree in edge-id order chooses one shortest path through cycles, in either direction. */
function protectPaths(centre: Item, originals: ReadonlyMap<string, Item>): void {
  centre.pinned = true;
  centre.distance = 0;
  const previous = new Map<Item, Item>();
  const queue = [centre];
  for (const at of queue) {
    for (const edge of at.links) {
      const next = originals.get(edge.from === at.id ? edge.to : edge.from)!;
      if (next.distance === Infinity) {
        next.distance = at.distance + 1;
        previous.set(next, at);
        queue.push(next);
      }
    }
  }

  // Parents precede children. Shared portions of paths are protected only once.
  for (let i = queue.length - 1; i > 0; i -= 1) {
    const child = queue.at(i)!;
    if (child.pinned) {
      previous.get(child)!.pinned = true;
    }
  }
}

function dock(originals: ReadonlyMap<string, Item>): void {
  for (const leaf of originals.values()) {
    const { form } = leaf.sample;
    if (leaf.pinned || leaf.opened || (form !== undefined && form !== 'pill') || leaf.links.length === 0) {
      continue;
    }

    const from = leaf.links.at(0)!.from;
    if (from === leaf.id || !leaf.links.every((edge) => edge.from === from && edge.to === leaf.id && edge.directed !== false && (edge.role ?? 'reference') === 'reference')) {
      continue;
    }

    const owner = originals.get(from)!;
    if (owner.opened) {
      leaf.opened = true;
      continue;
    }

    (owner.pills ??= []).push(leaf.id);
    absorb(owner, leaf);
    owner.docked += 1;
  }
}

type Family = { readonly id: string; readonly neighbours: Item[] };
type Cohorts = Map<string, Item[]>;
type Connection = { readonly id: string; readonly parent: string | undefined; count: number };

/** A leaf needs a spine parent, not just a matching kind. Compare the full multiset of remaining connections. */
function siblings(originals: ReadonlyMap<string, Item>): Map<string, Cohorts> {
  const families = new Map<string, Cohorts>();
  const patterns = new Map<number, Connection>();
  const connections: Connection[] = [];
  for (const leaf of originals.values()) {
    if (leaf.into !== undefined || leaf.sample.form !== undefined || leaf.links.length === 0) {
      continue;
    }

    let parent: string | undefined;
    for (const edge of leaf.links) {
      const out = edge.from === leaf.id;
      const spine = edge.role === 'hierarchy' || edge.role === 'flow';
      if (edge.from === edge.to || (out && spine)) {
        parent = undefined;
        break;
      }

      const other = originals.get(out ? edge.to : edge.from)!;
      if (out && other.into === leaf) {
        continue;
      }

      // Three two-bit codes and three flags distinguish connections without allocating a key
      // per edge. Slots are local; only original endpoint ids enter the stable signature.
      const role = edge.role ?? 'reference';
      const mark = edge.mark === undefined ? 0 : markCode[edge.mark];
      const traits = roleOrder[role] | (stateCode[edge.state] << 2) | (mark << 4)
        | (out ? 64 : 0) | (edge.directed === false ? 128 : 0) | (edge.strength === 'weak' ? 256 : 0);
      const key = other.slot * 512 + traits;
      let pattern = patterns.get(key);
      if (pattern === undefined) {
        pattern = {
          id: `${traits}:${other.id}`,
          parent: spine && edge.directed !== false ? JSON.stringify([roleOrder[role], other.id]) : undefined,
          count: 0,
        };
        patterns.set(key, pattern);
      }

      if (pattern.count === 0) {
        connections.push(pattern);
        if (pattern.parent !== undefined && (parent === undefined || compare(pattern.parent, parent) < 0)) {
          parent = pattern.parent;
        }
      }

      pattern.count += 1;
    }

    // Sort only distinct connections. Lengths delimit arbitrary endpoint ids; counts retain multiplicity.
    if (parent !== undefined && connections.length > 1) {
      connections.sort(byId);
    }

    let signature = '';
    for (const connection of connections) {
      if (parent !== undefined) {
        signature += `${connection.count}:${connection.id.length}:${connection.id}`;
      }

      connection.count = 0;
    }

    connections.length = 0;
    if (parent === undefined) {
      continue;
    }

    const key = JSON.stringify([leaf.sample.kind, leaf.frame?.group.id, leaf.sample.tier, parent]);
    let cohorts = families.get(key);
    if (cohorts === undefined) {
      cohorts = new Map();
      families.set(key, cohorts);
    }

    const cohort = cohorts.get(signature);
    if (cohort === undefined) {
      cohorts.set(signature, [leaf]);
    } else {
      cohort.push(leaf);
    }
  }

  return families;
}

function stack(items: Item[], id: string, leaves: readonly Item[]): Item {
  const first = leaves.at(0)!;
  const card = item(items, id, first.sample, first.frame);
  for (const leaf of leaves) {
    absorb(card, leaf);
  }

  card.stack = { id, size: card.size - card.docked };
  return card;
}

function stackSiblings(items: Item[], grouped: ReadonlyMap<string, Cohorts>, reserved: Set<string>, expanded: ShapeInput['expanded']): Family[] {
  const families: Family[] = [];
  for (const key of structuralKeys(grouped)) {
    const cohorts = grouped.get(key)!;
    const name = fingerprint(key);
    const family: Family = { id: cardId(`siblings:${name}`, reserved), neighbours: [] };
    families.push(family);
    for (const signature of structuralKeys(cohorts)) {
      const cohort = cohorts.get(signature)!;
      const id = cardId(`stack:${name}:${fingerprint(signature)}`, reserved);
      if (expanded !== undefined && cohort.at(0)!.frame?.outer === undefined && (expanded.has(id) || expanded.has(family.id))) {
        for (const leaf of cohort) {
          leaf.opened = true;
        }

        continue;
      }

      if (cohort.length >= STACK_MIN) {
        const healthy = cohort.filter((leaf) => !leaf.pinned && !leaf.opened);
        if (healthy.length >= 2) {
          family.neighbours.push(stack(items, id, healthy));
          continue;
        }
      }

      for (const leaf of cohort) {
        if (!leaf.pinned && !leaf.opened) {
          family.neighbours.push(leaf);
        }
      }
    }
  }

  return families;
}

/** Only protection, not remembered expansion, can pull a member out of the outermost closed frame. */
function collapse(items: Item[]): void {
  for (const child of items) {
    const target = child.frame?.outer;
    if (target === undefined || child.into !== undefined || child.pinned) {
      continue;
    }

    target.card ??= item(items, target.id, child.sample, target.parent, target);

    absorb(target.card, child);
  }
}

type Bundle = { edge: CanvasEdge; from: Item; to: Item; readonly ids: string[] };

function merge(lines: Map<number, Bundle>, width: number, edge: CanvasEdge, from: Item, to: Item): void {
  if (from.outside === true || to.outside === true || (from === to && edge.from !== edge.to)) {
    return;
  }

  // Pair final slots without serializing endpoint ids. Negative keys are unordered pairs;
  // the representative below retains its own orientation.
  const key = edge.directed === false
    ? -1 - (Math.min(from.slot, to.slot) * width + Math.max(from.slot, to.slot))
    : from.slot * width + to.slot;
  const bundle = lines.get(key);
  if (bundle === undefined) {
    lines.set(key, { edge, from, to, ids: [edge.id] });
    return;
  }

  // Originals arrive in id order, so the first edge wins ties within a role.
  bundle.ids.push(edge.id);
  if (roleOrder[edge.role ?? 'reference'] < roleOrder[bundle.edge.role ?? 'reference']) {
    bundle.edge = edge;
    bundle.from = from;
    bundle.to = to;
  }
}

/** Price each frame in drawn places after explicit folds, not after hypothetical child folds. */
function budgetFrames(items: Item[], frames: ReadonlyMap<string, Frame>, excess: number): number {
  if (frames.size === 0) {
    return excess;
  }

  for (const child of items) {
    if (child.into === undefined && child.frame !== undefined) {
      child.frame.count += 1;
      child.frame.blocked ||= child.pinned || child.opened;
    }
  }

  const order = [...frames.values()];
  for (let i = order.length - 1; i >= 0; i -= 1) {
    const frame = order.at(i)!;
    if (frame.parent !== undefined) {
      frame.parent.blocked ||= frame.blocked;
      frame.parent.count += frame.count;
    }
  }

  // A healthy parent always saves at least as much as any child. The outermost eligible frames
  // are disjoint, so one sort suffices even for deeply nested frames with identical members.
  const candidates = order.filter((frame) => !frame.blocked && frame.count > 1 && frame.parent?.blocked !== false);
  if (candidates.length === 0) {
    return excess;
  }

  candidates.sort((a, b) => b.count - a.count || byId(a.group, b.group));
  for (const frame of candidates) {
    frame.outer = frame;
    excess -= frame.count - 1;
    if (excess <= 0) {
      break;
    }
  }

  for (const frame of order) {
    frame.outer = frame.parent?.outer ?? frame.outer;
  }

  collapse(items);
  return excess;
}

/** Relax matching side connections only within the same kind, tier, frame and spine parent. */
function budgetStacks(items: Item[], families: readonly Family[], excess: number): number {
  const candidates = [];
  for (const family of families) {
    if (family.neighbours.length < 2) {
      continue;
    }

    const leaves = family.neighbours.filter((leaf) => leaf.into === undefined);
    if (leaves.length < 2) {
      continue;
    }

    let largest = 0;
    for (const leaf of leaves) {
      largest = Math.max(largest, leaf.stack?.size ?? 0);
    }

    candidates.push({ id: family.id, leaves, largest });
  }

  candidates.sort((a, b) => b.largest - a.largest || b.leaves.length - a.leaves.length || byId(a, b));
  for (const { id, leaves } of candidates) {
    // The enlarged card represents the whole family. Its id must open every absorbed cohort.
    stack(items, id, leaves);
    excess -= leaves.length - 1;
    if (excess <= 0) {
      break;
    }
  }

  return excess;
}

function budget(items: Item[], frames: ReadonlyMap<string, Frame>, families: readonly Family[], limit: number): void {
  let excess = -limit;
  for (const child of items) {
    if (child.into === undefined) {
      excess += 1;
    }
  }

  if (excess <= 0) {
    return;
  }

  excess = budgetFrames(items, frames, excess);
  if (excess > 0) {
    excess = budgetStacks(items, families, excess);
  }

  if (excess > 0) {
    // Retain open cards, nearby context and high-coverage owners. Never evict a protected original.
    const available = items.filter((child) => child.into === undefined && !child.pinned);
    available.sort((a, b) => Number(b.opened) - Number(a.opened) || a.distance - b.distance || b.size - a.size || b.links.length - a.links.length || byId(a, b));
    for (let i = Math.max(0, available.length - excess); i < available.length; i += 1) {
      available.at(i)!.outside = true;
    }
  }
}

function cardNode(card: Item, originals: ReadonlyMap<string, Item>): CanvasNode {
  const group = card.summary?.group;
  let step = card.sample.step;
  let tier = card.sample.tier;
  let activity: CanvasNode['activity'];
  for (const id of card.hidden!) {
    const member = originals.get(id)!.sample;
    if (group !== undefined) {
      step = Math.min(step, member.step);
      if (member.tier !== undefined && (tier === undefined || member.tier < tier)) {
        tier = member.tier;
      }
    }

    // Attention and error are always drawn separately, never buried in a roll-up.
    if (activity === undefined || member.activity === 'progress') {
      activity = member.activity;
    }
  }

  const size = card.stack?.size ?? card.size;
  const count = `${size} ${size === 1 ? 'member' : 'members'}`;
  return {
    id: card.id, kind: card.sample.kind, state: 'group', live: false, step, tier, activity, groupId: card.frame?.group.id,
    form: group === undefined ? 'stack' : 'summary', label: group?.label ?? count, sublabel: group === undefined ? undefined : count,
  };
}

function project(items: readonly Item[], originals: ReadonlyMap<string, Item>, frames: ReadonlyMap<string, Frame>, lines: ReadonlyMap<number, Bundle>, nodes: readonly CanvasNode[], edges: readonly CanvasEdge[], groups: readonly GraphGroup[]): ShapedGraph {
  const holder = new Map<string, string>();
  const members = new Map<string, string[]>();
  const docked = new Map<string, string[]>();
  const nestedStacks = new Map<string, NonNullable<Item['stack']>>();
  const groupForSummary = new Map<string, string>();
  const overflow: string[] = [];
  for (const original of originals.values()) {
    if (original.pills !== undefined) {
      docked.set(original.id, original.pills);
    }

    const owner = drawn(original);
    if (owner.outside) {
      overflow.push(original.id);
    } else if (owner !== original) {
      holder.set(original.id, owner.id);
      (owner.hidden ??= []).push(original.id);
      if (owner.summary !== undefined && original.into?.stack !== undefined) {
        nestedStacks.set(original.id, original.into.stack);
      }
    }
  }

  const reductions = { docked: 0, stacked: 0, collapsed: 0, merged: 0, overBudget: overflow.length };
  let shown = nodes;
  if (holder.size > 0 || overflow.length > 0) {
    const visible = items.filter((entry) => entry.into === undefined && !entry.outside).sort(byId);
    shown = visible.map((entry) => {
      for (let frame = entry.frame; frame !== undefined && !frame.visible; frame = frame.parent) {
        frame.visible = true;
      }

      if (entry.hidden !== undefined) {
        members.set(entry.id, entry.hidden);
      }

      if (entry.summary !== undefined) {
        groupForSummary.set(entry.id, entry.summary.group.id);
        reductions.collapsed += entry.size - 1 - entry.docked;
      } else if (entry.stack !== undefined) {
        reductions.stacked += entry.stack.size - 1;
      }

      reductions.docked += entry.docked;
      return entry.id === entry.sample.id ? entry.sample : cardNode(entry, originals);
    });
  }

  const bundles = new Map<string, string[]>();
  let projected = edges;
  if (lines.size === edges.length && holder.size === 0) {
    for (const line of lines.values()) {
      bundles.set(line.edge.id, line.ids);
    }
  } else {
    projected = [...lines.values()].sort((a, b) => byId(a.edge, b.edge)).map(({ edge, from, to, ids }) => {
      bundles.set(edge.id, ids);
      if (ids.length === 1) {
        return edge.from === from.id && edge.to === to.id ? edge : { ...edge, from: from.id, to: to.id };
      }

      reductions.merged += ids.length - 1;
      const label = `${edge.label ? `${edge.label} ` : ''}×${ids.length}`;
      return { ...edge, from: from.id, to: to.id, label };
    });
  }

  return {
    nodes: shown,
    edges: projected,
    groups: shown === nodes || !groups.some((group) => !frames.get(group.id)!.visible) ? groups : groups.filter((group) => frames.get(group.id)!.visible),
    reductions, holder, members, docked, nestedStacks, bundles, overflow, groupForSummary,
  };
}

/** Shape a flow without changing its input. The list uses the original objects and the returned ownership index. */
export function shapeGraph(input: ShapeInput): ShapedGraph {
  const nodes = ordered(input.nodes);
  const groups = orderedGroups(input.groups ?? []);
  const reserved = new Set(nodes.map((node) => node.id));
  let openFrames: Set<string> | undefined;
  if (groups.length > 0 && input.expanded !== undefined) {
    for (const id of input.expanded) {
      if (!reserved.has(id)) {
        (openFrames ??= new Set()).add(id);
      }
    }
  }

  const edges = ordered(input.edges, (edge) => reserved.has(edge.from) && reserved.has(edge.to));
  for (const edge of edges) {
    reserved.add(edge.id);
  }

  for (const group of groups) {
    reserved.add(group.id);
  }

  const frames = framesOf(groups, reserved, openFrames);
  const originals = new Map<string, Item>();
  const items: Item[] = [];
  for (const node of nodes) {
    const entry = item(items, node.id, node, node.groupId === undefined ? undefined : frames.get(node.groupId));
    entry.pinned = node.id === input.selectedId || node.activity === 'error' || node.activity === 'attention' || input.protectedIds?.has(node.id) === true;
    entry.opened = entry.frame?.outer === undefined && input.expanded?.has(node.id) === true;
    originals.set(node.id, entry);
  }

  for (const edge of edges) {
    const from = originals.get(edge.from)!;
    const to = originals.get(edge.to)!;
    from.links.push(edge);
    if (from !== to) {
      to.links.push(edge);
    }

    if (edge.id === input.selectedEdgeId) {
      from.pinned = true;
      to.pinned = true;
    }
  }

  const centre = input.centreId === undefined ? undefined : originals.get(input.centreId);
  if (centre !== undefined) {
    protectPaths(centre, originals);
  }

  dock(originals);
  const families = stackSiblings(items, siblings(originals), reserved, input.expanded);
  collapse(items);
  budget(items, frames, families, Math.max(0, Math.floor(input.budget ?? DRAW_LIMIT)));

  // The budget depends only on nodes. Bundle surviving edges once, at their final endpoints.
  const lines = new Map<number, Bundle>();
  for (const edge of edges) {
    merge(lines, items.length, edge, drawn(originals.get(edge.from)!), drawn(originals.get(edge.to)!));
  }

  return project(items, originals, frames, lines, nodes, edges, groups);
}
