import { parseInstant } from '@omniviewdev/kit';
import type { GraphChangeKind, GraphEdge, GraphNeighbourhood, GraphNode, GraphOrigin, GraphResource, GraphSense, GraphTruncation, GraphVia } from '@omniviewdev/runtime/models';

// What a page that shows the graph as it is now does with the changes the host tells it, so that it does not read the graph again for each of them: it applies what they say to the neighbourhood it holds. Pure: the same read and changes give the same answer, and a
// read that the changes leave as it is stays the same object, so that nothing drawn of it is made again.
//
// WHAT IS APPLIED. A resource that came is a node, once a relationship says where it stands; one that went is no node, and neither is any relationship of it; a relationship that came or went is an edge. A resource that no relationship reaches is not in a neighbourhood, so a change of
// it says nothing the graph draws. A change is of a resource of the walk's own steps: a resource that would stand farther from the centre than the walk goes is left out, as the host's walk leaves it out. A resource that a relationship that went was the only path to is no
// longer in the graph, as it would not be in a read of it.
//
// WHEN IT IS NOT APPLIED. Whatever the changes say that the neighbourhood cannot be made from: a reset (the host says that what the page holds may be stale), a page the host cut, the centre gone, and more resources than a neighbourhood holds. The page then reads the graph again,
// and the host cuts it as it always did.
//
// WHAT WAS READ ALREADY. A change that is not after the instant the read is complete up to (`after`) is in the read: it is not applied again. Without the instant every change is applied, and an applied change that the read holds is no change: a resource that is in the graph
// does not come again, and a relationship that is in it does not either.

/** A change of a resource, as the host tells it in a delta and in a page of changes. */
export type NodeChange = { readonly kind: GraphChangeKind; readonly at: string; readonly resource: GraphResource };

/** A change of a relationship. `source` and `target` read in the sense of the relationship, as an edge does. */
export type EdgeChange = {
  readonly kind: GraphChangeKind;
  readonly at: string;
  readonly source: GraphResource;
  readonly target: GraphResource;
  readonly type: string;
  readonly label: string;
  readonly sense?: GraphSense | undefined;
  readonly origin?: GraphOrigin | undefined;
  readonly via?: GraphVia | undefined;
};

/** What a delta of the host's watch and a page of the host's changes have in common. */
export type Changes = {
  readonly nodes: readonly NodeChange[];
  readonly edges: readonly EdgeChange[];
  readonly truncation: GraphTruncation;
  /** The instant the changes are complete up to, when the host says one. */
  readonly settled?: string | undefined;
  /** Set on a delta that says the watcher's picture may be stale: it holds no changes. */
  readonly reset?: unknown;
  /** The cursor of the page after a page of changes, empty on the last: a page that has one holds only some of the changes. */
  readonly next?: string | undefined;
};

export type Applied =
  | { readonly kind: 'applied'; readonly read: GraphNeighbourhood }
  /** The changes cannot be applied: the graph is read again. */
  | { readonly kind: 'again' };

export type ApplyOptions = {
  /** The instant the read is complete up to: what happened at or before it is in the read. */
  readonly after: bigint | undefined;
  /** How far the walk goes from the centre, in each direction. */
  readonly steps: number;
  /** The most resources a neighbourhood holds. */
  readonly most: number;
};

type Link = { readonly source: string; readonly target: string; readonly edge: GraphEdge };

/** Whether a change at `at` is after what a read is complete up to (`after`), so that the read does not hold it. Without the instant every change is. */
const isUnseen = (at: string, after: bigint | undefined): boolean => {
  const instant = parseInstant(at);
  return after === undefined || instant === undefined || instant > after;
};

/** Whether a page of changes holds more than the read does: a change after the instant the read is complete up to, or what says that the page cannot be trusted (a reset, a cut, more pages). */
export function holdsChange(page: Changes, after: bigint | undefined): boolean {
  return page.reset !== undefined || page.truncation.truncated || (page.next ?? '') !== '' || page.nodes.some(({ at }) => isUnseen(at, after)) || page.edges.some(({ at }) => isUnseen(at, after));
}

const AGAIN: Applied = { kind: 'again' };

/** A stub stands for a resource that the host does not tell of: it has no address key of its own, so its place in the read names it. */
const keyOf = (node: GraphNode, index: number): string => (node.stub === undefined || node.stub === null ? node.resource.addressKey : `stub\u0000${String(index)}`);

/** Whether a link is the one a change names: the same ends, the same relationship, the same label. */
const names = (link: Link, change: EdgeChange): boolean => link.source === change.source.addressKey && link.target === change.target.addressKey && link.edge.type === change.type && link.edge.label === change.label;

/**
 * Applies `changes`, in order, to `read`. The answer is the read with the changes made, or the read itself when they change nothing it holds, or `again` when the read has to be made.
 */
export function applyChanges(read: GraphNeighbourhood, changes: readonly Changes[], { after, steps, most }: ApplyOptions): Applied {
  const keys = read.nodes.map(keyOf);
  const centre = keys[0];
  if (centre === undefined) {
    return AGAIN;
  }

  const nodes = new Map<string, GraphNode>(read.nodes.map((node, at) => [keys[at] ?? '', node] as const));
  let links: Link[] = read.edges.flatMap((edge): Link[] => {
    const source = keys[edge.source];
    const target = keys[edge.target];
    return source === undefined || target === undefined ? [] : [{ source, target, edge }];
  });
  // What came and has no place yet: a resource that a relationship will say where it stands, in the order it came.
  const arrivals = new Map<string, GraphResource>();
  let changed = false;
  for (const page of changes) {
    if (page.reset !== undefined || page.truncation.truncated || (page.next ?? '') !== '') {
      return AGAIN;
    }

    for (const change of page.nodes) {
      if (!isUnseen(change.at, after)) {
        continue;
      }

      const key = change.resource.addressKey;
      const held = nodes.get(key);
      if (change.kind === 'removed') {
        arrivals.delete(key);
        if (held === undefined) {
          continue;
        }

        if (key === centre) {
          return AGAIN;
        }

        nodes.delete(key);
        links = links.filter((link) => link.source !== key && link.target !== key);
        changed = true;
      } else if (held === undefined) {
        if (change.kind === 'added') {
          arrivals.set(key, change.resource);
        }
      } else if (held.unresolved) {
        // The history holds a state of it now: it is no longer a name that a relationship refers to and nothing records.
        nodes.set(key, { ...held, unresolved: false });
        changed = true;
      }
    }

    for (const change of page.edges) {
      if (!isUnseen(change.at, after)) {
        continue;
      }

      const source = change.source.addressKey;
      const target = change.target.addressKey;
      if (change.kind === 'removed') {
        const before = links.length;
        links = links.filter((link) => !names(link, change));
        changed ||= links.length !== before;
        continue;
      }

      // A relationship that came again, or one the read holds, is the one it is: a change of it replaces it, and an added one that is held is no change.
      const held = links.find((link) => names(link, change));
      if (held !== undefined && change.kind === 'added') {
        continue;
      }

      links = links.filter((link) => link !== held);
      for (const [key, resource] of [[source, change.source], [target, change.target]] as const) {
        if (!nodes.has(key) && !arrivals.has(key)) {
          arrivals.set(key, resource);
        }
      }

      links.push({ source, target, edge: { source: -1, target: -1, type: change.type, label: change.label, from: change.at, to: '', sense: change.sense ?? 'forward', origin: change.origin ?? 'stored', ...(change.via === undefined ? {} : { via: change.via }) } });
      changed = true;
    }
  }

  // Where what came stands: a resource that a relationship reaches from a resource whose place is known is one step farther, on the side the relationship reads to (down) or from (up). One that no relationship places, or that stands past the walk, is not in the graph.
  const depths = new Map<string, number>([...nodes].map(([key, node]) => [key, node.depth] as const));
  const placed: string[] = [];
  for (let progressed = true; progressed;) {
    progressed = false;
    for (const { source, target, edge } of links) {
      const from = depths.get(source);
      const to = depths.get(target);
      const symmetric = edge.sense === 'symmetric';
      let key: string | undefined;
      let depth: number | undefined;
      if (from !== undefined && to === undefined && arrivals.has(target) && (from >= 0 || symmetric)) {
        key = target;
        depth = from >= 0 ? from + 1 : from - 1;
      } else if (to !== undefined && from === undefined && arrivals.has(source) && (to <= 0 || symmetric)) {
        key = source;
        depth = to <= 0 ? to - 1 : to + 1;
      }

      if (key !== undefined && depth !== undefined && Math.abs(depth) <= steps) {
        depths.set(key, depth);
        placed.push(key);
        progressed = true;
      }
    }
  }

  for (const key of placed) {
    const resource = arrivals.get(key);
    const depth = depths.get(key);
    if (resource !== undefined && depth !== undefined) {
      nodes.set(key, { resource, depth, state: 'live', unresolved: false });
      changed = true;
    }
  }

  if (!changed) {
    return { kind: 'applied', read };
  }

  // What the relationships reach from the centre is the graph: a resource that the changes left with no path to it is not in it.
  links = links.filter((link) => nodes.has(link.source) && nodes.has(link.target));
  const adjacent = new Map<string, string[]>();
  for (const { source, target } of links) {
    adjacent.set(source, [...(adjacent.get(source) ?? []), target]);
    adjacent.set(target, [...(adjacent.get(target) ?? []), source]);
  }

  const reached = new Set<string>();
  const queue = [centre];
  while (queue.length > 0) {
    const next = queue.pop();
    if (next !== undefined && !reached.has(next)) {
      reached.add(next);
      queue.push(...(adjacent.get(next) ?? []));
    }
  }

  const kept = [...nodes].filter(([key]) => reached.has(key));
  if (kept.length > most) {
    return AGAIN;
  }

  const index = new Map(kept.map(([key], at) => [key, at] as const));
  const edges = links.flatMap(({ source, target, edge }): GraphEdge[] => {
    const from = index.get(source);
    const to = index.get(target);
    return from === undefined || to === undefined ? [] : [{ ...edge, source: from, target: to }];
  });
  return { kind: 'applied', read: { ...read, nodes: kept.map(([, node]) => node), edges } };
}
