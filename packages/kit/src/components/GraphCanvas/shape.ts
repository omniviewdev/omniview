// The loops read a keyed element, not `.at()`: in a first call the builtin costs about twice as much, in a pass over 14,000 connections.
import { sameTone } from './lineTone';
import { compactFrames } from './frameDepth';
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
   * Open a stack by its drawn id or pills by their owner's id.
   * Include a stack's original ids to keep its members open across changes in their connections.
   */
  readonly expanded?: ReadonlySet<string> | undefined;
  /** Open frames by group id, never by a summary's drawn id. A closed ancestor overrides descendant expansions. */
  readonly expandedGroups?: ReadonlySet<string> | undefined;
  /** Maximum number of drawn nodes, unless the protected nodes alone exceed it. Omitted or non-finite budgets use 250. */
  readonly budget?: number | undefined;
};

/** A stack or docked set the person opened: the originals that came out. A docked set's card is their owner. */
export type GraphOpening = { readonly members: readonly string[]; readonly docked: boolean };

/** The canvas's own input: what the person opened, by the card it opened from. `expanded` holds their ids. */
export type OpenedInput = ShapeInput & {
  readonly openings?: ReadonlyMap<string, GraphOpening> | undefined;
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

/** For each opening, the originals that would fold if it were closed now, without docked rows of a stack. The selection and verdicts are not applied: they change without a new shape. */
export type OpenedShape = ShapedGraph & {
  readonly refold?: ReadonlyMap<string, readonly string[]> | undefined;
};

/** An opened budget card: what closing it would fold is known only once the budget has said which cards are drawn. */
type Reopened = {
  readonly id: string;
  readonly leaves: readonly Item[];
  readonly alone: readonly Item[];
  readonly largest: number;
  /** The places its own stacks save, and the places it then takes: a stack is one. */
  readonly saved: number;
  readonly units: number;
};
type Refold = {
  readonly openings: ReadonlyMap<string, GraphOpening>;
  readonly members: Map<string, string[]>;
  readonly families: Reopened[];
};

const DEFAULT_STACK_AT = 4;
export const DRAW_LIMIT = 250;
export const NODE_LIMIT = 4096;
export const EDGE_LIMIT = 16384;

/** Check raw size before shaping, then the protected survivors before layout. */
export function isOverloaded(
  input: Pick<ShapeInput, 'nodes' | 'edges'>,
  shaped?: ShapedGraph,
): boolean {
  return (
    input.nodes.length > NODE_LIMIT ||
    input.edges.length > EDGE_LIMIT ||
    (shaped !== undefined && shaped.nodes.length > DRAW_LIMIT)
  );
}

// Prefer a structural parent for siblings and a spine representative for bundles with mixed roles.
type PairOfBits = 0 | 1 | 2 | 3;
const roleOrder: Readonly<Record<GraphEdgeRole, PairOfBits>> = {
  hierarchy: 0,
  flow: 1,
  placement: 2,
  reference: 3,
};
const stateCode: Readonly<Record<CanvasEdge['state'], PairOfBits>> = {
  present: 0,
  removed: 1,
  'last-seen': 2,
  unavailable: 3,
};
const markCode: Readonly<Record<NonNullable<CanvasEdge['mark']>, 1 | 2 | 3>> = {
  added: 1,
  removed: 2,
  changed: 3,
};
const byId = (a: { readonly id: string }, b: { readonly id: string }): number =>
  compare(a.id, b.id);

// The low two bits of a link give the role, the next byte its appearance and
// direction relative to this end, and the bit above them whether the connection
// is an equivalent pair. Equivalence is not part of a connection's appearance:
// connections that differ only in it still merge. The remaining bits identify
// the opposite node.
const CONNECTION_CODES = 256;
const LINK_CODES = 8 * CONNECTION_CODES;
const OUTGOING = 16 << 2;
const UNDIRECTED = 32 << 2;
const EQUIVALENT = CONNECTION_CODES << 2;
function connectionCode(edge: CanvasEdge): number {
  const mark = edge.mark === undefined ? 0 : markCode[edge.mark];
  return (
    stateCode[edge.state] |
    (mark << 2) |
    (edge.directed === false ? 32 : 0) |
    (edge.strength === 'weak' ? 64 : 0) |
    (edge.dimmed === true ? 128 : 0)
  );
}

function otherSlot(link: number): number {
  return Math.floor(link / LINK_CODES);
}

function inIdOrder(input: ReadonlyArray<{ readonly id: string }>): boolean {
  let previous: string | undefined;
  for (const value of input) {
    if (previous !== undefined && value.id <= previous) {
      return false;
    }

    previous = value.id;
  }

  return true;
}

/** The stable sort keeps the first node or group of each id. */
function ordered<T extends { readonly id: string }>(input: readonly T[]): readonly T[] {
  if (inIdOrder(input)) {
    return input;
  }

  const result = input.slice().sort(byId);
  let previous: string | undefined;
  let n = 0;
  for (const entry of result) {
    if (entry.id !== previous) {
      previous = entry.id;
      result[n++] = entry;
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

// Only input ids with these prefixes can conflict with a generated card.
function reserve(id: string, reserved: Set<string>): void {
  if (id.startsWith('stack:') || id.startsWith('siblings:') || id.startsWith('summary:')) {
    reserved.add(id);
  }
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
  readonly slot: number;
  readonly parent: Frame | undefined;
  outer: Frame | undefined;
  card?: Item;
  blocked: boolean;
  count: number;
  visible?: boolean;
};

/** Insertion order is parent first, including when the input names a child first. */
function framesOf(
  groups: readonly GraphGroup[],
  reserved: Set<string>,
  expandedGroups: ShapeInput['expandedGroups'],
): Map<string, Frame> {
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
      reserve(current.id, reserved);
      const opened = parent?.outer === undefined && expandedGroups?.has(current.id) === true;
      const frame: Frame = {
        group: current,
        slot: frames.size,
        parent,
        outer: parent?.outer,
        blocked: opened,
        count: 0,
      };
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
  // [start, end) in the flat adjacency. Keep the original degree for budget ties.
  start: number;
  end: number;
  degree: number;
  parent: number;
  quotedId?: string;
  into?: Item;
  /** For a card that stacks on its one neighbour: which way its connections go and how they look, each once. Their number and roles are left out. */
  side?: string;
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

const NO_PARENT = -1;
const NOT_LEAF = -2;

function item(
  items: Item[],
  id: string,
  sample: CanvasNode,
  frame: Frame | undefined,
  summary?: Frame,
): Item {
  const entry: Item = {
    id,
    slot: items.length,
    sample,
    frame,
    summary,
    start: 0,
    end: 0,
    degree: 0,
    parent: NO_PARENT,
    pinned: false,
    opened: false,
    distance: Infinity,
    size: id === sample.id ? 1 : 0,
    docked: 0,
  };
  items.push(entry);
  return entry;
}

function absorb(owner: Item, child: Item): void {
  child.into = owner;
  owner.size += child.size;
  owner.docked += child.docked;
  owner.distance = child.distance < owner.distance ? child.distance : owner.distance;
}

function drawn(original: Item): Item {
  let at = original;
  while (at.into !== undefined) {
    at = at.into;
  }

  return at;
}

type EdgeIndex = {
  readonly edges: readonly CanvasEdge[];
  readonly sorted: boolean;
  readonly ends: readonly Item[];
  readonly links: Uint32Array;
  readonly styles: Uint8Array;
};

/** Resolve each endpoint once in input order. Keep the paired ends independent
 * of the adjacency spans that sibling matching will compact and reorder. */
function indexEdges(
  input: ShapeInput,
  items: readonly Item[],
  originals: ReadonlyMap<string, Item>,
  reserved: Set<string>,
): EdgeIndex {
  const sorted = inIdOrder(input.edges);
  const seen = sorted ? undefined : new Set<string>();
  const ends = new Array<Item>(2 * input.edges.length);
  let kept: CanvasEdge[] | undefined;
  let count = 0;
  for (const edge of input.edges) {
    const from = originals.get(edge.from);
    const to = originals.get(edge.to);
    // Only valid ends claim an id. An unchanged set size means a duplicate.
    if (from === undefined || to === undefined || seen?.add(edge.id).size === count) {
      kept ??= input.edges.slice(0, count);
      continue;
    }

    kept?.push(edge);
    reserve(edge.id, reserved);
    ends[2 * count] = from;
    ends[2 * count + 1] = to;
    count += 1;
    from.degree += 1;
    if (from !== to) {
      to.degree += 1;
    }

    if (edge.id === input.selectedEdgeId) {
      from.pinned = true;
      to.pinned = true;
    }
  }

  let length = 0;
  for (const entry of items) {
    entry.start = length;
    entry.end = length;
    length += entry.degree;
  }

  const centre = input.centreId === undefined ? undefined : originals.get(input.centreId);
  const pathIds =
    centre !== undefined && !sorted && items.some((entry) => entry !== centre && entry.pinned)
      ? new Array<string>(length)
      : undefined;
  const edges = kept ?? input.edges;
  const links = new Uint32Array(length);
  const styles = new Uint8Array(edges.length);
  for (let i = 0; i < edges.length; i += 1) {
    const edge = edges[i]!;
    const from = ends[2 * i]!;
    const to = ends[2 * i + 1]!;
    const style = connectionCode(edge);
    styles[i] = style;
    const role = roleOrder[edge.role ?? 'reference'];
    const traits = role | (style << 2) | (edge.equivalent === true ? EQUIVALENT : 0);
    const directed = (traits & UNDIRECTED) === 0;
    if (pathIds !== undefined) {
      pathIds[from.end] = edge.id;
      pathIds[to.end] = edge.id;
    }

    links[from.end++] = to.slot * LINK_CODES + traits + (directed ? OUTGOING : 0);
    if (from === to) {
      from.parent = NOT_LEAF;
      continue;
    }

    links[to.end++] = from.slot * LINK_CODES + traits;
    // Only a directed spine distinguishes a parent from a potential leaf.
    if (directed && (role === roleOrder.hierarchy || role === roleOrder.flow)) {
      from.parent = NOT_LEAF;
      const parent = to.parent;
      if (parent !== NOT_LEAF) {
        const next = from.slot * 2 + role;
        if (
          parent === NO_PARENT ||
          role < (parent & 1) ||
          (next !== parent &&
            role === (parent & 1) &&
            parentId(items, next) < parentId(items, parent))
        ) {
          to.parent = next;
        }
      }
    }
  }

  if (centre !== undefined) {
    protectPaths(centre, items, links, pathIds);
  }

  return { edges, sorted, ends, links, styles };
}

/** A breadth-first tree in edge-id order chooses one shortest path through cycles, in either direction. */
function protectPaths(
  centre: Item,
  items: readonly Item[],
  links: Uint32Array,
  pathIds: readonly string[] | undefined,
): void {
  centre.pinned = true;
  centre.distance = 0;
  const previous: Item[] = [];
  const queue = [centre];
  // Only the order of newly discovered children matters. A parallel edge may
  // lower a child's first arrival id without changing its parent or distance.
  const arrival: string[] = [];
  const children: Item[] = [];
  const byArrival = (a: Item, b: Item) => compare(arrival[a.slot]!, arrival[b.slot]!);
  for (const at of queue) {
    for (let i = at.start; i < at.end; i += 1) {
      const next = items[otherSlot(links[i]!)]!;
      if (next.distance === Infinity) {
        next.distance = at.distance + 1;
        previous[next.slot] = at;
        if (pathIds === undefined) {
          queue.push(next);
        } else {
          arrival[next.slot] = pathIds[i]!;
          children.push(next);
        }
      } else if (pathIds !== undefined && previous[next.slot] === at) {
        const id = pathIds[i]!;
        if (id < arrival[next.slot]!) {
          arrival[next.slot] = id;
        }
      }
    }

    if (children.length > 0) {
      if (children.length > 1) {
        children.sort(byArrival);
      }

      for (const child of children) {
        queue.push(child);
      }

      children.length = 0;
    }
  }

  // Parents precede children. Shared portions of paths are protected only once.
  for (let i = queue.length - 1; i > 0; i -= 1) {
    const child = queue[i]!;
    if (child.pinned) {
      previous[child.slot]!.pinned = true;
    }
  }
}

/** Returns the opened cards that would have leaves docked were they not open. */
function dock(
  items: readonly Item[],
  links: Uint32Array,
  refold: Refold | undefined,
): ReadonlySet<Item> {
  const reopenable = new Set<Item>();
  for (const leaf of items) {
    const { fold, form } = leaf.sample;
    if (
      leaf.parent !== NO_PARENT ||
      fold?.dock === false ||
      (form !== undefined && form !== 'pill') ||
      leaf.degree === 0
    ) {
      continue;
    }

    const from = otherSlot(links[leaf.start]!);
    let i = leaf.start;
    while (i < leaf.end) {
      const link = links[i]!;
      if (
        (link & (OUTGOING | UNDIRECTED | EQUIVALENT | 3)) !== roleOrder.reference ||
        otherSlot(link) !== from
      ) {
        break;
      }

      i += 1;
    }

    const owner = items[from]!;
    // Only a card has a row to show its docked leaves.
    if (
      i !== leaf.end ||
      owner.frame !== leaf.frame ||
      (owner.sample.form !== undefined && owner.sample.form !== 'card')
    ) {
      continue;
    }

    if (owner.opened) {
      reopenable.add(owner);
      if (refold?.openings.get(owner.id)?.docked === true) {
        const leaves = refold.members.get(owner.id);
        if (leaves === undefined) {
          refold.members.set(owner.id, [leaf.id]);
        } else {
          leaves.push(leaf.id);
        }
      }

      leaf.opened = true;
      continue;
    }

    if (leaf.pinned || leaf.opened) {
      continue;
    }

    (owner.pills ??= []).push(leaf.id);
    absorb(owner, leaf);
    owner.docked += 1;
  }

  return reopenable;
}

/** Gives a card that asks for it the one node it is connected to in the place of a parent, so that it stacks with the others there, also when it has a parent or its line leads the ranks to that node. A docked leaf has its place already. */
function adopt(items: readonly Item[], links: Uint32Array): void {
  for (const leaf of items) {
    if (
      leaf.sample.fold?.stackOnNeighbour !== true ||
      leaf.into !== undefined ||
      leaf.degree === 0
    ) {
      continue;
    }

    let neighbour: number | undefined;
    let isEquivalent = true;
    const ways = new Set<number>();
    for (let i = leaf.start; i < leaf.end; i += 1) {
      const link = links[i]!;
      const other = otherSlot(link);
      if (items[other]!.into === leaf) {
        // Docked on this card: it goes where the card goes.
        continue;
      }

      neighbour ??= other;
      if (other !== neighbour) {
        neighbour = undefined;
        break;
      }

      isEquivalent &&= (link & EQUIVALENT) !== 0;
      ways.add(Math.floor((link % EQUIVALENT) / 4));
    }

    // A loop on one card is a connection to no other.
    if (neighbour !== undefined && neighbour !== leaf.slot) {
      leaf.parent = neighbour * 2 + roleOrder.flow;
      leaf.side = [...ways].sort((a, b) => a - b).join() + (isEquivalent ? '=' : '');
    }
  }
}

/** A stack's opening folds the cohort it names, as large as it now is, whatever is open in it. A member with leaves of its own set open has other links and sits in another cohort: the opening's list finds it. */
function reportStacks(
  refold: Refold,
  leaves: readonly Item[],
  family: Span,
  name: string,
  cohorts: ReadonlyMap<string, Span>,
  reopenable: ReadonlySet<Item>,
): void {
  const prefix = `stack:${name}:`;
  for (const [id, { members, docked }] of refold.openings) {
    if (docked || !id.startsWith(prefix)) {
      continue;
    }

    const named = cohorts.get(id);
    const listed = new Set(members);
    const found: Item[] = [];
    for (let i = family.start; i < family.end; i += 1) {
      const leaf = leaves[i]!;
      if (
        (named !== undefined && i >= named.start && i < named.end) ||
        (reopenable.has(leaf) && listed.has(leaf.id))
      ) {
        found.push(leaf);
      }
    }

    if (found.length > 0 && found.length >= stackAtOf(found[0]!)) {
      refold.members.set(
        id,
        found.map((leaf) => leaf.id),
      );
    }
  }
}

// The parent token is twice its slot plus the spine role. Preserve the original
// JSON ordering (including escaped ids) when several parents have the same role.
function parentId(items: readonly Item[], parent: number): string {
  const entry = items[Math.floor(parent / 2)]!;
  entry.quotedId ??= JSON.stringify(entry.id);
  return entry.quotedId;
}

function stackAtOf(leaf: Item): number {
  const stackAt = leaf.sample.fold?.stackAt;
  return stackAt === undefined || Number.isNaN(stackAt) ? DEFAULT_STACK_AT : stackAt;
}

// Keep default stack ids stable: only a different threshold joins the key.
function familyKey(items: readonly Item[], leaf: Item): string {
  const parent = `[${leaf.parent & 1},${parentId(items, leaf.parent)}]`;
  const stackAt = stackAtOf(leaf);
  const structure = [leaf.sample.kind, leaf.frame?.group.id, leaf.sample.tier, parent];
  if (stackAt !== DEFAULT_STACK_AT) {
    structure.push(stackAt);
  }

  return JSON.stringify(structure);
}

function tierOf(leaf: Item): number {
  const tier = leaf.sample.tier;
  return tier !== undefined && Number.isFinite(tier) ? tier : Infinity;
}

function byFamily(a: Item, b: Item): number {
  if (a.parent !== b.parent) {
    return a.parent - b.parent;
  }

  if (a.frame !== b.frame) {
    return (a.frame?.slot ?? -1) - (b.frame?.slot ?? -1);
  }

  if (a.sample.kind !== b.sample.kind) {
    return compare(a.sample.kind, b.sample.kind);
  }

  if (a.sample.tier !== b.sample.tier) {
    const tier = tierOf(a) - tierOf(b);
    if (tier) {
      return tier;
    }
  }

  // Different thresholds must not pool siblings, even under budget pressure.
  const stackAt = stackAtOf(a);
  const other = stackAtOf(b);
  return stackAt === other ? 0 : stackAt < other ? -1 : 1;
}

function byLinks(a: Item, b: Item, links: Uint32Array): number {
  if (a.side !== undefined || b.side !== undefined) {
    return compare(a.side ?? '', b.side ?? '');
  }

  const difference = a.end - a.start - (b.end - b.start);
  if (difference !== 0) {
    return difference;
  }

  for (let i = a.start, j = b.start; i < a.end; i += 1, j += 1) {
    if (links[i] !== links[j]) {
      return links[i]! - links[j]!;
    }
  }

  return 0;
}

// Insertion sort avoids creating a typed-array view for each short leaf span.
// Bound its quadratic case; long spans use the native numeric sort.
function sortLinks(links: Uint32Array, start: number, end: number): void {
  for (let i = start + 1; i < end; i += 1) {
    const link = links[i]!;
    let previous = links[i - 1]!;
    if (previous <= link) {
      continue;
    }

    if (end - start > 16) {
      links.subarray(start, end).sort();
      return;
    }

    let j = i;
    do {
      links[j] = previous;
      j -= 1;
      if (j === start) {
        break;
      }

      previous = links[j - 1]!;
    } while (previous > link);

    links[j] = link;
  }
}

/** Compare complete multisets, never hashes. Stable sorting keeps the original
 * node order within each equal run. Only leaf spans can still be needed. */
function siblings(items: readonly Item[], links: Uint32Array): Item[] {
  const leaves: Item[] = [];
  for (const leaf of items) {
    if (leaf.parent < 0 || leaf.sample.form !== undefined) {
      continue;
    }

    if (leaf.pills !== undefined) {
      let end = leaf.start;
      for (let i = leaf.start; i < leaf.end; i += 1) {
        const link = links[i]!;
        if ((link & OUTGOING) === 0 || items[otherSlot(link)]!.into !== leaf) {
          links[end++] = link;
        }
      }

      leaf.end = end;
    }

    sortLinks(links, leaf.start, leaf.end);
    leaves.push(leaf);
  }

  return leaves.sort((a, b) => byFamily(a, b) || byLinks(a, b, links));
}

/** Reconstruct the stable, slot-independent name only when a card needs one.
 * Numeric order groups duplicates; the name orders distinct ids lexically. */
function signature(items: readonly Item[], leaf: Item, links: Uint32Array): string {
  if (leaf.side !== undefined) {
    return `side:${leaf.side}`;
  }

  const parts: Array<{ id: string; count: number }> = [];
  for (let i = leaf.start; i < leaf.end;) {
    const link = links[i]!;
    const start = i++;
    while (i < leaf.end && links[i] === link) {
      i += 1;
    }

    parts.push({ id: `${link % LINK_CODES}:${items[otherSlot(link)]!.id}`, count: i - start });
  }

  let key = '';
  for (const part of parts.sort(byId)) {
    key += `${part.count}:${part.id.length}:${part.id}`;
  }

  return key;
}

type Span = { readonly start: number; readonly end: number };
type Family = Span & { id?: string };
type Cohort = Span & { readonly id: string; readonly stackable: boolean };
type Siblings = {
  readonly leaves: readonly Item[];
  readonly families: readonly Family[];
  readonly links: Uint32Array;
};

function stack(items: Item[], id: string, leaves: readonly Item[], first: Item): void {
  const card = item(items, id, first.sample, first.frame);
  for (const leaf of leaves) {
    // A budget fold uses the first original of each existing stack to name its owner.
    absorb(card, leaf.into ?? leaf);
  }

  card.stack = { id, size: card.size - card.docked };
}

function canStack(leaves: readonly Item[], start: number, end: number, stackAt: number): boolean {
  if (end - start >= stackAt) {
    let healthy = 0;
    for (let i = start; i < end; i += 1) {
      const leaf = leaves[i]!;
      if (!leaf.pinned && !leaf.opened && ++healthy === 2) {
        return true;
      }
    }
  }

  return false;
}

function open(leaves: readonly Item[], span: Span): void {
  for (let i = span.start; i < span.end; i += 1) {
    leaves[i]!.opened = true;
  }
}

function stackSiblings(
  items: Item[],
  links: Uint32Array,
  reserved: Set<string>,
  expanded: ShapeInput['expanded'],
  limit: number,
  refold: Refold | undefined,
  reopenable: ReadonlySet<Item>,
): Siblings {
  const leaves = siblings(items, links);
  const families: Family[] = [];
  const named: Array<{ key: string; name: string; family: Family; cohorts: Cohort[] | undefined }> =
    [];
  // A previous card can be open even after its cohort shrinks below the threshold.
  const openStacks = new Set<string>();
  let openFamilies = false;
  if (expanded !== undefined) {
    for (const id of expanded) {
      if (reserved.has(id)) {
        continue;
      }

      if (id.startsWith('siblings:')) {
        openFamilies = true;
      } else if (id.startsWith('stack:')) {
        openStacks.add(id.slice(6, id.indexOf(':', 6)));
      }
    }
  }

  for (let start = 0, end = 0; start < leaves.length; start = end) {
    const first = leaves[start]!;
    end = start + 1;
    while (end < leaves.length && byFamily(first, leaves[end]!) === 0) {
      end += 1;
    }

    const check = first.frame?.outer === undefined && (openFamilies || openStacks.size > 0);
    const mayFold = items.length > limit && end - start > 1;
    const stackAt = stackAtOf(first);
    if (!check && !mayFold && end - start < stackAt) {
      continue;
    }

    const family: Family = { start, end };
    if (mayFold) {
      families.push(family);
    }

    let key = check ? familyKey(items, first) : undefined;
    const name = key === undefined ? undefined : fingerprint(key);
    const checkStack = name !== undefined && openStacks.has(name);
    let cohorts: Cohort[] | undefined;
    for (let i = family.start; i < end && (checkStack || end - i >= stackAt);) {
      const leaf = leaves[i]!;
      let next = i + 1;
      while (next < end && byLinks(leaf, leaves[next]!, links) === 0) {
        next += 1;
      }

      const stackable = canStack(leaves, i, next, stackAt);
      if (stackable || checkStack) {
        (cohorts ??= []).push({
          id: signature(items, leaf, links),
          start: i,
          end: next,
          stackable,
        });
      }

      i = next;
    }

    if (cohorts !== undefined || (check && openFamilies)) {
      key ??= familyKey(items, first);
      named.push({ key, name: name ?? fingerprint(key), family, cohorts });
    }
  }

  // Preserve structural order for collision suffixes and the first sample of a closed frame.
  const healthy: Item[] = [];
  for (const { family, name, cohorts } of named.sort((a, b) => compare(a.key, b.key))) {
    family.id = cardId(`siblings:${name}`, reserved);
    if (leaves[family.start]!.frame?.outer === undefined && expanded?.has(family.id)) {
      open(leaves, family);
      if (refold?.openings.has(family.id) === true) {
        refold.families.push(reopened(family.id, leaves, family, links));
      }

      continue;
    }

    if (cohorts === undefined) {
      continue;
    }

    const drawnIds = refold === undefined ? undefined : new Map<string, Span>();
    for (const cohort of cohorts.sort(byId)) {
      const id = cardId(`stack:${name}:${fingerprint(cohort.id)}`, reserved);
      drawnIds?.set(id, cohort);
      if (leaves[cohort.start]!.frame?.outer === undefined && expanded?.has(id)) {
        open(leaves, cohort);
      } else if (cohort.stackable) {
        for (let i = cohort.start; i < cohort.end; i += 1) {
          const leaf = leaves[i]!;
          if (!leaf.pinned && !leaf.opened) {
            healthy.push(leaf);
          }
        }

        stack(items, id, healthy, healthy[0]!);
        healthy.length = 0;
      }
    }

    if (refold !== undefined && leaves[family.start]!.frame?.outer === undefined) {
      reportStacks(refold, leaves, family, name, drawnIds!, reopenable);
    }
  }

  return { leaves, families, links };
}

/** The family as closing its card would leave it: the cohorts that stack on their own, and all that the budget could put on one card. */
function reopened(id: string, leaves: readonly Item[], family: Span, links: Uint32Array): Reopened {
  const alone: Item[] = [];
  let largest = 0;
  let saved = 0;
  for (let i = family.start, next = i; i < family.end; i = next) {
    next = i + 1;
    while (next < family.end && byLinks(leaves[i]!, leaves[next]!, links) === 0) {
      next += 1;
    }

    const healthy = leaves.slice(i, next).filter((leaf) => !leaf.pinned);
    if (next - i >= stackAtOf(leaves[i]!) && healthy.length > 1) {
      for (const leaf of healthy) {
        alone.push(leaf);
      }

      largest = Math.max(largest, healthy.length);
      saved += healthy.length - 1;
    }
  }

  const healthy = leaves.slice(family.start, family.end).filter((leaf) => !leaf.pinned);
  return { id, leaves: healthy, alone, largest, saved, units: healthy.length - saved };
}

/** Only protection, not remembered expansion, can pull a member out of the outermost closed frame. */
function collapse(items: Item[], reserved: Set<string>): void {
  for (const child of items) {
    const target = child.frame?.outer;
    if (target === undefined || child.into !== undefined || child.pinned) {
      continue;
    }

    target.card ??= item(
      items,
      cardId(`summary:${JSON.stringify(target.group.id)}`, reserved),
      child.sample,
      target.parent,
      target,
    );

    absorb(target.card, child);
  }
}

/** The words of a line that stands for several connections. Their own word is left out where they do not all have the same: it would say of each what is true of one. */
export function mergedLabel(label: string | undefined, count: number): string {
  return `${label ? `${label} ` : ''}×${String(count)}`;
}

type Bundle = {
  edge: CanvasEdge;
  /** The word of every connection in it, if they share one. */ label: string | undefined;
  from: Item;
  to: Item;
  equivalent: boolean;
  /** Two of them have not the same tone and meaning. */ mixed: boolean;
  readonly ids: string[];
};

function merge(
  lines: Map<number, Bundle>,
  width: number,
  edge: CanvasEdge,
  style: number,
  from: Item,
  to: Item,
): void {
  if (from.outside === true || to.outside === true || (from === to && edge.from !== edge.to)) {
    return;
  }

  // Canonicalize only undirected pairs. The representative keeps its own orientation.
  // Multiply rather than shift: a pair with its style can exceed 32 bits.
  const pair =
    edge.directed === false && from.slot > to.slot
      ? to.slot * width + from.slot
      : from.slot * width + to.slot;
  const key = pair * CONNECTION_CODES + style;
  const bundle = lines.get(key);
  if (bundle === undefined) {
    lines.set(key, {
      edge,
      label: edge.label,
      from,
      to,
      equivalent: edge.equivalent === true,
      mixed: false,
      ids: [edge.id],
    });
    return;
  }

  bundle.ids.push(edge.id);
  if (edge.label !== bundle.label) {
    bundle.label = undefined;
  }

  bundle.equivalent &&= edge.equivalent === true;
  bundle.mixed ||= !sameTone(edge, bundle.edge);
  const role = roleOrder[edge.role ?? 'reference'];
  const best = roleOrder[bundle.edge.role ?? 'reference'];
  if (role < best || (role === best && edge.id < bundle.edge.id)) {
    bundle.edge = edge;
    bundle.from = from;
    bundle.to = to;
  }
}

/** Price each frame in drawn places after explicit folds, not after hypothetical child folds. */
function budgetFrames(
  items: Item[],
  frames: ReadonlyMap<string, Frame>,
  reserved: Set<string>,
  excess: number,
): number {
  if (frames.size === 0) {
    return excess;
  }

  const order = [...frames.values()];
  for (let i = order.length - 1; i >= 0; i -= 1) {
    const frame = order[i]!;
    if (frame.parent !== undefined) {
      frame.parent.blocked ||= frame.blocked;
      frame.parent.count += frame.count;
    }
  }

  // A healthy parent always saves at least as much as any child. The outermost eligible frames
  // are disjoint, so one sort suffices even for deeply nested frames with identical members.
  const candidates = order.filter(
    (frame) => !frame.blocked && frame.count > 1 && frame.parent?.blocked !== false,
  );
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

  collapse(items, reserved);
  return excess;
}

// Only the sample's step and tier can differ within a family. Break such ties
// in the original structural order, without serializing uniform neighbours.
function budgetSample(items: readonly Item[], leaves: readonly Item[], links: Uint32Array): Item {
  let first = leaves[0]!;
  if (
    leaves.every(
      ({ sample }) =>
        Object.is(sample.step, first.sample.step) && Object.is(sample.tier, first.sample.tier),
    )
  ) {
    return first;
  }

  let key = signature(items, first, links);
  for (let i = 1; i < leaves.length; i += 1) {
    const leaf = leaves[i]!;
    const next = signature(items, leaf, links);
    if (next < key) {
      first = leaf;
      key = next;
    }
  }

  return first;
}

type Candidate = { readonly id: string; readonly units: number; readonly largest: number };

/** The order in which the budget folds families. */
const byWorth = (a: Candidate, b: Candidate): number =>
  b.largest - a.largest || b.units - a.units || byId(a, b);

/** Relax matching side connections only within the same kind, tier, frame, spine parent and fold threshold. */
function budgetStacks(
  items: Item[],
  grouped: Siblings,
  reserved: Set<string>,
  excess: number,
  refold: Refold | undefined,
): number {
  const candidates = [];
  for (const family of grouped.families) {
    const leaves: Item[] = [];
    let largest = 0;
    for (let i = family.start; i < family.end; i += 1) {
      const leaf = grouped.leaves[i]!;
      const owner = leaf.into ?? leaf;
      if (
        leaf.pinned ||
        leaf.opened ||
        owner.summary !== undefined ||
        owner.into !== undefined ||
        owner.sample !== leaf.sample
      ) {
        continue;
      }

      leaves.push(leaf);
      largest = Math.max(largest, owner.stack?.size ?? 0);
    }

    if (leaves.length > 1) {
      const id =
        family.id ?? cardId(`siblings:${fingerprint(familyKey(items, leaves[0]!))}`, reserved);
      candidates.push({ id, leaves, units: leaves.length, largest });
    }
  }

  candidates.sort(byWorth);
  // An opened family's turn comes where it would were its card closed: after the families worth more, with its own stacks already made.
  for (const family of refold?.families ?? []) {
    let over = excess - family.saved;
    for (const candidate of candidates) {
      if (byWorth(candidate, family) >= 0) {
        break;
      }

      over -= candidate.units - 1;
    }

    if (over > 0 && family.units > 1) {
      refold!.members.set(
        family.id,
        family.leaves.map((leaf) => leaf.id),
      );
    }
  }

  for (const { id, leaves } of candidates) {
    // The enlarged card represents the whole family. Its id must open every absorbed cohort.
    stack(items, id, leaves, budgetSample(items, leaves, grouped.links));
    excess -= leaves.length - 1;
    if (excess <= 0) {
      break;
    }
  }

  return excess;
}

function budget(
  items: Item[],
  frames: ReadonlyMap<string, Frame>,
  grouped: Siblings,
  reserved: Set<string>,
  limit: number,
  refold: Refold | undefined,
): void {
  let excess = -limit;
  for (const child of items) {
    if (child.into !== undefined) {
      continue;
    }

    excess += 1;
    if (child.frame !== undefined) {
      child.frame.count += 1;
      child.frame.blocked ||= child.pinned || child.opened;
    }
  }

  if (excess <= 0) {
    return;
  }

  excess = budgetFrames(items, frames, reserved, excess);
  if (excess > 0) {
    excess = budgetStacks(items, grouped, reserved, excess, refold);
  }

  if (excess > 0) {
    // Retain open cards, nearby context and high-coverage owners. Never evict a protected original.
    const available = items.filter((child) => child.into === undefined && !child.pinned);
    available.sort(
      (a, b) =>
        Number(b.opened) - Number(a.opened) ||
        a.distance - b.distance ||
        b.size - a.size ||
        b.degree - a.degree ||
        byId(a, b),
    );
    for (let i = Math.max(0, available.length - excess); i < available.length; i += 1) {
      available[i]!.outside = true;
    }
  }
}

function cardNode(card: Item, originals: ReadonlyMap<string, Item>): CanvasNode {
  const group = card.summary?.group;
  let step = card.sample.step;
  let tier = card.sample.tier;
  let activity: CanvasNode['activity'];
  // A stack draws the mark of its type, never one member's own.
  let type = group === undefined ? card.sample.visual?.type : undefined;
  for (const id of card.hidden!) {
    const member = originals.get(id)!.sample;
    type = member.visual?.type === type ? type : undefined;
    if (group !== undefined) {
      step = member.step < step ? member.step : step;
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
    id: card.id,
    kind: card.sample.kind,
    state: 'group',
    live: false,
    step,
    tier,
    activity,
    groupId: card.frame?.group.id,
    ...(type === undefined
      ? undefined
      : { visual: { type, fallback: card.sample.visual?.fallback } }),
    ...(card.sample.width === undefined ? undefined : { width: card.sample.width }),
    form: group === undefined ? 'stack' : 'summary',
    label: group?.label ?? count,
    sublabel: group === undefined ? undefined : count,
  };
}

function project(
  items: readonly Item[],
  originals: ReadonlyMap<string, Item>,
  frames: ReadonlyMap<string, Frame>,
  index: EdgeIndex,
  nodes: readonly CanvasNode[],
  groups: readonly GraphGroup[],
): ShapedGraph {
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

    // Once nesting is recorded, each endpoint can go straight to its final owner.
    if (owner !== original) {
      original.into = owner;
    }
  }

  const reductions = {
    docked: 0,
    stacked: 0,
    collapsed: 0,
    merged: 0,
    overBudget: overflow.length,
  };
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

  // Only surviving representatives and each line's members need canonical order.
  const { edges, ends, styles, sorted } = index;
  const lines = new Map<number, Bundle>();
  for (let i = 0; i < edges.length; i += 1) {
    const from = ends[2 * i]!;
    const to = ends[2 * i + 1]!;
    merge(lines, items.length, edges[i]!, styles[i]!, from.into ?? from, to.into ?? to);
  }

  const bundles = new Map<string, string[]>();
  let projected = edges;
  if (sorted && lines.size === edges.length && holder.size === 0) {
    for (const line of lines.values()) {
      bundles.set(line.edge.id, line.ids);
    }
  } else {
    projected = [...lines.values()]
      .sort((a, b) => byId(a.edge, b.edge))
      .map(({ edge, label: word, from, to, equivalent, mixed, ids }) => {
        if (!sorted && ids.length > 1) {
          ids.sort();
        }

        bundles.set(edge.id, ids);
        if (ids.length === 1) {
          return edge.from === from.id && edge.to === to.id
            ? edge
            : { ...edge, from: from.id, to: to.id };
        }

        reductions.merged += ids.length - 1;
        const label = mergedLabel(word, ids.length);
        const merged = {
          ...edge,
          from: from.id,
          to: to.id,
          label,
          ...(mixed ? { tone: undefined, meaning: undefined } : undefined),
        };
        // A line is double only when every connection on it is.
        return equivalent || edge.equivalent !== true ? merged : { ...merged, equivalent };
      });
  }

  // Limit only the drawing. Folding, summary identities and the original list use the full hierarchy.
  const visibleGroups =
    shown === nodes || !groups.some((group) => !frames.get(group.id)!.visible)
      ? groups
      : groups.filter((group) => frames.get(group.id)!.visible);
  return {
    ...compactFrames(shown, visibleGroups),
    edges: projected,
    reductions,
    holder,
    members,
    docked,
    nestedStacks,
    bundles,
    overflow,
    groupForSummary,
  };
}

/** What shaping is told to keep open. */
export function openedIds(openings: ReadonlyMap<string, GraphOpening>): ReadonlySet<string> {
  const ids = new Set<string>();
  for (const [id, { members }] of openings) {
    ids.add(id);
    for (const member of members) {
      ids.add(member);
    }
  }

  return ids;
}

/** The openings left once `id` is closed. A docked set opened on a member would keep that member out of its stack, so closing a stack closes those too. */
export function closeOpening(
  openings: ReadonlyMap<string, GraphOpening>,
  id: string,
): ReadonlyMap<string, GraphOpening> | undefined {
  const closed = openings.get(id);
  const next = new Map(openings);
  next.delete(id);
  if (closed?.docked === false) {
    for (const member of closed.members) {
      next.delete(member);
    }
  }

  return next.size === 0 ? undefined : next;
}

/** Shape a flow without changing its input. The list uses the original objects and the returned ownership index. */
export function shapeOpened(input: OpenedInput): OpenedShape {
  const refold: Refold | undefined =
    input.openings === undefined
      ? undefined
      : { openings: input.openings, members: new Map(), families: [] };
  const shaped = fold(input, refold);
  return refold === undefined ? shaped : { ...shaped, refold: refold.members };
}

/** `shapeOpened` as a plugin has it: nothing is open by a card. */
export function shapeGraph(input: ShapeInput): ShapedGraph {
  return shapeOpened(input);
}

function fold(input: ShapeInput, refold: Refold | undefined): ShapedGraph {
  const nodes = ordered(input.nodes);
  const groups = orderedGroups(input.groups ?? []);
  const reserved = new Set<string>();
  const frames = framesOf(groups, reserved, input.expandedGroups);
  const originals = new Map<string, Item>();
  const items: Item[] = [];
  for (const node of nodes) {
    const entry = item(
      items,
      node.id,
      node,
      node.groupId === undefined ? undefined : frames.get(node.groupId),
    );
    entry.pinned =
      node.id === input.selectedId ||
      node.activity === 'error' ||
      node.activity === 'attention' ||
      input.protectedIds?.has(node.id) === true;
    entry.opened = entry.frame?.outer === undefined && input.expanded?.has(node.id) === true;
    originals.set(node.id, entry);
    reserve(node.id, reserved);
  }

  const index = indexEdges(input, items, originals, reserved);
  const reopenable = dock(items, index.links, refold);
  adopt(items, index.links);
  const requested = input.budget;
  const limit =
    requested !== undefined && Number.isFinite(requested)
      ? Math.max(0, Math.floor(requested))
      : DRAW_LIMIT;
  const grouped = stackSiblings(
    items,
    index.links,
    reserved,
    input.expanded,
    limit,
    refold,
    reopenable,
  );
  if (groups.some((group) => group.collapsed === true)) {
    collapse(items, reserved);
  }

  if (nodes.length > limit) {
    budget(items, frames, grouped, reserved, limit, refold);
  }

  // A family the budget has no need of still stacks what stacks on its own.
  for (const family of refold?.families ?? []) {
    if (!refold!.members.has(family.id)) {
      refold!.members.set(
        family.id,
        family.alone.map((leaf) => leaf.id),
      );
    }
  }

  return project(items, originals, frames, index, nodes, groups);
}
