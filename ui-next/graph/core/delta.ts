import { parseInstant } from '@omniviewdev/kit';
import type { GraphChangeKind, GraphEdge, GraphNeighbourhood, GraphNode, GraphOrigin, GraphResource, GraphSense, GraphTruncation, GraphVia } from '@omniviewdev/runtime/models';

// What a page that shows the graph as it is now does with the changes the host tells it, so that it does not read the graph again for each of them: it applies what they say to the neighbourhood it holds, when that leaves the rest of the neighbourhood as it is. Pure: the same read and
// changes give the same answer, and a read that the changes leave as it is stays the same object, so that nothing drawn of it is made again.
//
// WHAT IS APPLIED. A resource that came is a node once a relationship places it on the walk from the centre; one that went is no node, and neither is any relationship of it; a relationship that came, went or changed is an edge. A change of a resource the neighbourhood does not hold says
// nothing the graph draws, and neither does a relationship whose ends are both out of it. The walk is the host's own: two sweeps from the centre that never change direction, down along the relationships as they read and up against them, each at most `steps` far. A resource stands at the
// nearer of its two distances, down when they are equal, and a relationship is in the graph when one sweep reached both of its ends. A resource that no sweep reaches is not in the graph, so what a relationship that went was the only path to goes with it, as it would not be in a read.
//
// WHEN IT IS NOT APPLIED, and the graph is read again once. Whatever the changes say that the neighbourhood cannot be made from: a reset (the host says that what the page holds may be stale), a page the host cut, the centre gone, more resources than a neighbourhood holds, a resource that
// came again after it went or as another incarnation of one the read holds, a relationship that joins the graph to a resource it does not hold when the walk goes on past the end it holds, and any change that moves a resource that stays: one that stands nearer or farther now. The graph is
// whatever the walk reaches, so a change that the walk does not leave as it was is a change of the picture, and only a read says how.
//
// WHAT WAS READ ALREADY. A change that is not after the instant the read is complete up to (`after`, and then the instants that the pages before it say they are complete up to) is in the read: it is not applied again. The host's pages follow one another, each one after the instant the
// page before it is complete up to, so a change at or before that instant is one that is told again. Without the instant every change is applied.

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

/** The distance of each resource that one sweep of the walk reaches. */
type Sweep = ReadonlyMap<string, number>;

/** A relationship that came and joins a resource the graph holds to one it does not: whether the walk goes on to the far end is known once the sweeps are. */
type Dangling = { readonly held: string; readonly fromHeld: boolean; readonly symmetric: boolean };

/** Whether a change at `at` is after `floor`, so that the read does not hold it. Without the instant every change is. */
const isUnseen = (at: string, floor: bigint | undefined): boolean => {
  const instant = parseInstant(at);
  return floor === undefined || instant === undefined || instant > floor;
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

/** Which object a resource is: the incarnation the history names, empty when it names none. */
const incarnationOf = (resource: GraphResource): string => resource.reference.incarnation ?? '';

/** Whether two incarnations are of two objects: one that names none is of the object that is there. */
const another = (a: string, b: string): boolean => a !== '' && b !== '' && a !== b;

/** One sweep of the walk: a level at a time from the centre, along each relationship in one direction only, at most `steps` levels. Down goes from the end a relationship reads from to the end it reads to, up the other way; one with no sense is crossed from either end by both. */
function sweep(links: readonly Link[], centre: string, steps: number, down: boolean): Sweep {
  const adjacent = new Map<string, string[]>();
  const cross = (from: string, to: string): void => {
    const held = adjacent.get(from);
    if (held === undefined) {
      adjacent.set(from, [to]);
    } else {
      held.push(to);
    }
  };

  for (const { source, target, edge } of links) {
    const symmetric = edge.sense === 'symmetric';
    cross(down ? source : target, down ? target : source);
    if (symmetric) {
      cross(down ? target : source, down ? source : target);
    }
  }

  const reached = new Map<string, number>([[centre, 0]]);
  let front = [centre];
  for (let step = 1; step <= steps && front.length > 0; step += 1) {
    const next: string[] = [];
    for (const key of front) {
      for (const far of adjacent.get(key) ?? []) {
        if (!reached.has(far)) {
          reached.set(far, step);
          next.push(far);
        }
      }
    }

    front = next;
  }

  return reached;
}

/** Whether a resource stands nearer along a sweep than it did, or on it when it was not: what it reaches may be what the read does not hold. */
const nearer = (now: number | undefined, was: number | undefined): boolean => now !== undefined && (was === undefined || now < was);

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
  const initial = links;
  // What came and has no place yet: a resource that a relationship places on the walk, in the order it came. What went, so that one that comes after it is not taken for the one that was there.
  const arrivals = new Map<string, GraphResource>();
  const gone = new Set<string>();
  const dangling: Dangling[] = [];
  let upTo = after;
  let changed = false;

  for (const page of changes) {
    if (page.reset !== undefined || page.truncation.truncated || (page.next ?? '') !== '') {
      return AGAIN;
    }

    // A page follows the one before it: what is at or before the instant that one is complete up to is in the read, or is told again.
    const floor = upTo;
    for (const change of page.nodes) {
      if (!isUnseen(change.at, floor)) {
        continue;
      }

      const key = change.resource.addressKey;
      const held = nodes.get(key);
      if (change.kind === 'removed') {
        arrivals.delete(key);
        // A resource that comes again after it went has the relationships it had, which no change tells: whether it was in the graph or not, only a read says where it stands.
        gone.add(key);
        if (held === undefined) {
          continue;
        }

        if (key === centre || another(incarnationOf(held.resource), incarnationOf(change.resource))) {
          return AGAIN;
        }

        nodes.delete(key);
        links = links.filter((link) => link.source !== key && link.target !== key);
        changed = true;
      } else if (held === undefined) {
        if (change.kind === 'added') {
          if (gone.has(key)) {
            return AGAIN;
          }

          arrivals.set(key, change.resource);
        }
      } else if (change.kind === 'added' && another(incarnationOf(held.resource), incarnationOf(change.resource))) {
        return AGAIN;
      } else if (held.unresolved) {
        // The history holds a state of it now: it is no longer a name that a relationship refers to and nothing records.
        nodes.set(key, { ...held, unresolved: false });
        changed = true;
      }
    }

    for (const change of page.edges) {
      if (!isUnseen(change.at, floor)) {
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

      const known = (key: string): boolean => nodes.has(key) || arrivals.has(key);
      if (!known(source) || !known(target)) {
        // A relationship to a resource that neither the read nor the changes tell of: the walk may go on to it, and only a read says what it is, or the walk stops at the end that is held, or neither end is in the graph.
        if (known(source) || known(target)) {
          dangling.push({ held: known(source) ? source : target, fromHeld: known(source), symmetric: change.sense === 'symmetric' });
        }

        continue;
      }

      links = [...links.filter((link) => link !== held), { source, target, edge: { source: -1, target: -1, type: change.type, label: change.label, from: change.at, to: '', sense: change.sense ?? 'forward', origin: change.origin ?? 'stored', ...(change.via === undefined ? {} : { via: change.via }) } }];
      changed = true;
    }

    const settled = parseInstant(page.settled ?? '');
    if (settled !== undefined && (upTo === undefined || settled > upTo)) {
      upTo = settled;
    }
  }

  if (!changed && arrivals.size === 0 && dangling.length === 0) {
    return { kind: 'applied', read };
  }

  // The graph is what the walk from the centre reaches. What stays must stand where it stood, and what came stands where the walk puts it. A resource that stands nearer along a sweep than it did may reach what the read does not hold: the read holds the relationships among what it
  // holds, and no more.
  const was = { down: sweep(initial, centre, steps, true), up: sweep(initial, centre, steps, false) };
  links = links.filter((link) => (nodes.has(link.source) || arrivals.has(link.source)) && (nodes.has(link.target) || arrivals.has(link.target)));
  const down = sweep(links, centre, steps, true);
  const up = sweep(links, centre, steps, false);
  const depthOf = (key: string): number | undefined => {
    const below = down.get(key);
    const above = up.get(key);
    return above !== undefined && (below === undefined || above < below) ? -above : below;
  };

  if (dangling.some(({ held, fromHeld, symmetric }) => ((fromHeld || symmetric) && (down.get(held) ?? steps) < steps) || ((!fromHeld || symmetric) && (up.get(held) ?? steps) < steps))) {
    return AGAIN;
  }

  const kept: Array<readonly [string, GraphNode]> = [];
  for (const [key, held] of nodes) {
    const depth = depthOf(key);
    if (depth === undefined) {
      changed = true;
    } else if (depth !== held.depth || nearer(down.get(key), was.down.get(key)) || nearer(up.get(key), was.up.get(key))) {
      return AGAIN;
    } else {
      kept.push([key, held]);
    }
  }

  for (const [key, resource] of arrivals) {
    const depth = depthOf(key);
    if (depth !== undefined) {
      kept.push([key, { resource, depth, state: 'live', unresolved: false }]);
      changed = true;
    }
  }

  if (!changed) {
    return { kind: 'applied', read };
  }

  if (kept.length > most) {
    return AGAIN;
  }

  const index = new Map(kept.map(([key], at) => [key, at] as const));
  const edges = links.flatMap(({ source, target, edge }): GraphEdge[] => {
    const from = index.get(source);
    const to = index.get(target);
    // One sweep reached both ends, or the host would not have told the relationship.
    const walked = (sweeps: Sweep): boolean => sweeps.has(source) && sweeps.has(target);
    return from === undefined || to === undefined || !(walked(down) || walked(up)) ? [] : [{ ...edge, source: from, target: to }];
  });
  return { kind: 'applied', read: { ...read, nodes: kept.map(([, node]) => node), edges } };
}
