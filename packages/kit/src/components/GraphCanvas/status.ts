import { worstStatusRole, type StatusRole } from '../Status/roles';
import type { GraphModel } from './model';
import type { ShapedGraph } from './shape';
import type { CanvasEdge, CanvasNode, GraphEdgeRole } from './types';

type Rollup = {
  readonly role?: StatusRole;
  readonly affected: number;
  readonly moving?: number;
  readonly observed: number;
  readonly total: number;
};
type Failures = { readonly role: StatusRole; readonly count: number };
type EdgeStatus = NonNullable<CanvasEdge['status']>;

/** One observation, shared by the scene and its text alternative. A bundle can share its id with an original. */
export type GraphStatus = {
  readonly rollups: ReadonlyMap<string, Rollup>;
  readonly failures: ReadonlyMap<string, Failures>;
  readonly edges: ReadonlyMap<string, EdgeStatus>;
  readonly originalEdges: ReadonlyMap<string, EdgeStatus>;
  readonly stackLeaves: ReadonlySet<string> | undefined;
};

const DEFAULT_SPINE: readonly GraphEdgeRole[] = ['hierarchy', 'flow'];

export function nodeStatus(node: Pick<CanvasNode, 'state' | 'status'>): CanvasNode['status'] {
  return node.state === 'present' ? node.status : undefined;
}

export function edgeStatus(
  edge: CanvasEdge,
  byId: ReadonlyMap<string, CanvasNode>,
): CanvasEdge['status'] {
  return edge.status !== undefined &&
    edge.state === 'present' &&
    byId.get(edge.from)?.state === 'present' &&
    byId.get(edge.to)?.state === 'present'
    ? edge.status
    : undefined;
}

/** Stacks count siblings, not their leaves. Summaries include both. The ownership index is already in id order. */
export function stackLeaves(shaped: ShapedGraph | undefined): ReadonlySet<string> | undefined {
  if (shaped === undefined || shaped.docked.size === 0 || shaped.reductions.stacked === 0) {
    return undefined;
  }

  const leaves = new Set<string>();
  for (const ids of shaped.docked.values()) {
    for (const id of ids) {
      leaves.add(id);
    }
  }

  return leaves;
}

function worse(previous: StatusRole | undefined, role: StatusRole): StatusRole {
  return previous === undefined || previous === role ? role : worstStatusRole([previous, role])!;
}

function rollupsOf(
  model: GraphModel,
  shaped: ShapedGraph,
  leaves: ReadonlySet<string> | undefined,
): ReadonlyMap<string, Rollup> {
  const rollups = new Map<string, Rollup>();
  for (const [id, members] of shaped.members) {
    // A real card with docked leaves is not a summary.
    if (model.byId.has(id)) {
      continue;
    }

    const stack = !shaped.groupForSummary.has(id);
    let total = 0;
    let affected = 0;
    let moving = 0;
    let observed = 0;
    let judged = 0;
    let worded = false;
    let role: StatusRole | undefined;
    for (const member of members) {
      if (stack && leaves?.has(member)) {
        continue;
      }

      total += 1;
      const node = model.byId.get(member)!;
      // Seen now, with or without a verdict of its own.
      if (node.state === 'present') {
        observed += 1;
      }

      const status = nodeStatus(node);
      worded ||= status !== undefined;
      const known = status?.role;
      if (known !== undefined) {
        judged += 1;
        role = worse(role, known);
        // A member that runs, waits, is stopped or only informs is no fault: only a problem is counted, as the failures below a card are.
        if (known === 'attention' || known === 'error') {
          affected += 1;
        } else if (known === 'progress') {
          moving += 1;
        }
      }
    }

    // Work under way and a problem are true of the fold when one member has them. Any other role is said of it only when each member has a verdict.
    const said =
      role === 'progress' || role === 'attention' || role === 'error' || judged === total
        ? role
        : undefined;
    // With no status at all, as with live status off, the fold has nothing to say of its members. Nor has it where some have no verdict and the others no problem: "0 of 5" would vouch for them all.
    if (worded && (said !== undefined || observed < total)) {
      rollups.set(
        id,
        said === undefined
          ? { affected, observed, total }
          : {
              role: said,
              affected,
              ...(said === 'progress' ? { moving } : undefined),
              observed,
              total,
            },
      );
    }
  }

  return rollups;
}

function bundleStatuses(
  model: GraphModel,
  shaped: ShapedGraph | undefined,
  originals: ReadonlyMap<string, EdgeStatus>,
): ReadonlyMap<string, EdgeStatus> {
  if (originals.size === 0 || shaped === undefined || shaped.bundles.size === model.edges.length) {
    return originals;
  }

  const edges = new Map<string, EdgeStatus>();
  for (const [id, members] of shaped.bundles) {
    let worst: EdgeStatus | undefined;
    for (const member of members) {
      const status = originals.get(member);
      if (status === undefined) {
        continue;
      }

      if (worse(worst?.role, status.role) === status.role) {
        worst = status;
      }
    }

    if (worst !== undefined) {
      edges.set(id, worst);
    }
  }

  return edges;
}

// Local counters only. A folded card takes the union of its members' descendants, never a new route between them.
type Counter = { bits: number; own: number; count: number; error: boolean };
type Vertex = Counter & {
  readonly parents: Vertex[];
  readonly outgoing: CanvasEdge[];
  readonly holder: Counter | undefined;
  failure: StatusRole | undefined;
  root: boolean;
  via?: CanvasEdge;
  cursor: number;
  component?: Vertex;
};

/** One shortest strong path per failure. Roots in node-id order and links in edge-id order break ties through joins and cycles. */
function inkPaths(vertices: ReadonlyMap<string, Vertex>, edges: Map<string, EdgeStatus>): void {
  const queue: Vertex[] = [];
  for (const vertex of vertices.values()) {
    if (vertex.root) {
      queue.push(vertex);
    }
  }

  for (const vertex of queue) {
    for (const edge of vertex.outgoing) {
      const next = vertices.get(edge.to)!;
      if (next.via === undefined) {
        next.via = edge;
        queue.push(next);
      }
    }
  }

  // Shared paths carry the worst failure below. A rootless component never entered the queue.
  for (let i = queue.length - 1; i >= 0; i -= 1) {
    const { via, failure } = queue.at(i)!;
    if (via !== undefined && failure !== undefined) {
      const parent = vertices.get(via.from)!;
      parent.failure = worse(parent.failure, failure);
      edges.set(via.id, { role: worse(edges.get(via.id)?.role, failure) });
    }
  }
}

/** Iterative Kosaraju, walking parents first. Each cycle shares one mask; the result visits children before parents. */
function componentOrder(vertices: ReadonlyMap<string, Vertex>): Vertex[] {
  const path: Vertex[] = [];
  const finished: Vertex[] = [];
  for (const start of vertices.values()) {
    if (start.cursor !== -1) {
      continue;
    }

    start.cursor = 0;
    path.push(start);
    for (let at = path.at(-1); at !== undefined; at = path.at(-1)) {
      const parent = at.parents[at.cursor++];
      if (parent === undefined) {
        finished.push(at);
        path.pop();
      } else if (parent.cursor === -1) {
        parent.cursor = 0;
        path.push(parent);
      }
    }
  }

  const order: Vertex[] = [];
  for (let i = finished.length - 1; i >= 0; i -= 1) {
    const start = finished.at(i)!;
    if (start.component !== undefined) {
      continue;
    }

    start.component = start;
    path.push(start);
    for (let at = path.pop(); at !== undefined; at = path.pop()) {
      order.push(at);
      for (const edge of at.outgoing) {
        const next = vertices.get(edge.to)!;
        if (next.component === undefined) {
          next.component = start;
          path.push(next);
        }
      }
    }
  }

  return order;
}

function countBelow(counter: Counter, bits: number, errors: number): void {
  const below = bits & ~counter.own;
  counter.own = 0;
  counter.error ||= (below & errors) !== 0;
  // Population count of a single 32-bit word, independent of how many paths reached it.
  const pairs = below - ((below >>> 1) & 0x55555555);
  const nibbles = (pairs & 0x33333333) + ((pairs >>> 2) & 0x33333333);
  counter.count += Math.imul((nibbles + (nibbles >>> 4)) & 0x0f0f0f0f, 0x01010101) >>> 24;
}

function countFailures(
  order: readonly Vertex[],
  sources: readonly Vertex[],
  holders: ReadonlyMap<string, Counter>,
): void {
  // A tree has no shared descendants. Carry counts directly, even on a long chain of failures.
  if (
    holders.size === 0 &&
    order.every((node) => node.parents.length <= 1 && node.component === node)
  ) {
    for (const node of order) {
      const parent = node.parents[0];
      if (parent !== undefined) {
        parent.count += node.count + Number(node.failure !== undefined);
        parent.error ||= node.error || node.failure === 'error';
      }
    }

    return;
  }

  // A bit names one original, not one edge. Reuse the same word per component for each batch,
  // so even a graph of diamonds and cycles needs linear space, not a set of descendants per node.
  for (let start = 0; start < sources.length; start += 32) {
    let errors = 0;
    const end = Math.min(start + 32, sources.length);
    for (let i = start; i < end; i += 1) {
      const source = sources.at(i)!;
      const bit = 1 << (i - start);
      source.own = bit;
      source.component!.bits |= bit;
      if (source.holder !== undefined) {
        source.holder.own |= bit;
      }

      if (source.failure === 'error') {
        errors |= bit;
      }
    }

    for (const node of order) {
      const bits = node.component!.bits;
      if (bits !== 0) {
        for (const parent of node.parents) {
          parent.component!.bits |= bits;
        }

        if (node.holder !== undefined) {
          node.holder.bits |= bits;
        }

        countBelow(node, bits, errors);
      }
    }

    for (const holder of holders.values()) {
      countBelow(holder, holder.bits, errors);
      holder.bits = 0;
    }

    if (end < sources.length) {
      for (const node of order) {
        node.bits = 0;
      }
    }
  }
}

function failuresOf(
  model: GraphModel,
  shaped: ShapedGraph | undefined,
  spine: readonly GraphEdgeRole[],
  ink: boolean,
  edges: Map<string, EdgeStatus>,
): ReadonlyMap<string, Failures> {
  const vertices = new Map<string, Vertex>();
  const holders = new Map<string, Counter>();
  const outside =
    shaped !== undefined && shaped.overflow.length > 0 ? new Set(shaped.overflow) : undefined;
  for (const node of model.nodes) {
    if (node.state !== 'present' || outside?.has(node.id)) {
      continue;
    }

    const id = shaped?.holder.get(node.id);
    let holder: Counter | undefined;
    if (id !== undefined && !model.byId.has(id)) {
      holder = holders.get(id);
      if (holder === undefined) {
        holder = { bits: 0, own: 0, count: 0, error: false };
        holders.set(id, holder);
      }
    }

    const role = node.status?.role;
    vertices.set(node.id, {
      parents: [],
      outgoing: [],
      holder,
      failure: role === 'attention' || role === 'error' ? role : undefined,
      root: true,
      cursor: -1,
      bits: 0,
      own: 0,
      count: 0,
      error: false,
    });
  }

  for (const edge of model.edges) {
    if (
      edge.from === edge.to ||
      edge.directed === false ||
      !spine.includes(edge.role ?? 'reference')
    ) {
      continue;
    }

    const child = vertices.get(edge.to);
    if (child !== undefined) {
      // Cutting a weak, stale or hidden link must not manufacture a nearer root for a partial path.
      child.root = false;
      const parent = vertices.get(edge.from);
      if (parent !== undefined && edge.strength !== 'weak' && edge.state === 'present') {
        parent.outgoing.push(edge);
        child.parents.push(parent);
      }
    }
  }

  const sources: Vertex[] = [];
  for (const node of vertices.values()) {
    if (node.failure !== undefined && node.parents.length > 0) {
      sources.push(node);
    }
  }

  const failures = new Map<string, Failures>();
  if (sources.length > 0) {
    countFailures(componentOrder(vertices), sources, holders);
    for (const counters of [vertices, holders]) {
      for (const [id, counter] of counters) {
        if (counter.count > 0) {
          failures.set(id, { role: counter.error ? 'error' : 'attention', count: counter.count });
        }
      }
    }

    if (ink) {
      inkPaths(vertices, edges);
    }
  }

  return failures;
}

/** Project current originals through an unchanged fold. Neither a status word nor a failure chooses graph structure. */
export function graphStatus(
  originals: GraphModel,
  shaped?: ShapedGraph,
  spine: readonly GraphEdgeRole[] = DEFAULT_SPINE,
  ink = false,
): GraphStatus | undefined {
  let hasNode = false;
  let hasFailure = false;
  for (const node of originals.nodes) {
    const status = nodeStatus(node);
    if (status !== undefined) {
      hasNode = true;
      if (status.role === 'error' || status.role === 'attention') {
        hasFailure = true;
        break;
      }
    }
  }

  let facts: Map<string, EdgeStatus> | undefined;
  for (const edge of originals.edges) {
    const status = edgeStatus(edge, originals.byId);
    if (status !== undefined) {
      (facts ??= new Map()).set(edge.id, status);
    }
  }

  if (!hasNode && facts === undefined) {
    return undefined;
  }

  const originalEdges = facts ?? new Map<string, EdgeStatus>();
  const leaves = stackLeaves(shaped);
  const rollups =
    hasNode && shaped !== undefined && shaped.members.size > 0
      ? rollupsOf(originals, shaped, leaves)
      : new Map<string, Rollup>();

  const failures =
    hasFailure && originals.edges.length > 0 && spine.length > 0
      ? failuresOf(originals, shaped, spine, ink, originalEdges)
      : new Map<string, Failures>();
  return {
    rollups,
    failures,
    originalEdges,
    edges: bundleStatuses(originals, shaped, originalEdges),
    stackLeaves: leaves,
  };
}
