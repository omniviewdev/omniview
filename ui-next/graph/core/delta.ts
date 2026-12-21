import { parseInstant } from '@omniviewdev/kit';
import type { GraphChangeKind, GraphEdge, GraphNeighbourhood, GraphNode, GraphOrigin, GraphResource, GraphSense, GraphTruncation, GraphVia } from '@omniviewdev/runtime/models';

// What a page that shows the graph as it is now does with the changes the host tells it, so that it does not read the graph again for each of them. The rule: a change is applied to the neighbourhood the page holds only when the result can be shown to be what a read would give, and
// every other change is a read again. A wrong picture is the defect; an extra read is not. Pure: the same read and changes give the same answer, and a read that the changes leave as it is stays the same object, so that nothing drawn of it is made again.
//
// WHAT IS APPLIED, and only this:
//  - a change that is not after the instant the read is complete up to is in the read; one of a resource the graph does not hold, and a `modified` change of a resource it does hold, say nothing the graph draws;
//  - a relationship that went, when the read holds exactly one relationship of that identity (ends, type, label), and a resource that went and no relationship that the read holds refers to it by name that the same changes do not end: what a relationship that went was the only path to goes with it;
//  - a resource that came and the declared relationships that place it on the walk (when the walk follows no links), and a declared relationship that came between two resources the graph holds, when the read does not hold or end a relationship of that identity, and the relationships of that type that it holds carry no facts (the changes carry none).
//
// WHEN IT IS NOT APPLIED, and the graph is read again once:
//  - what the host says cannot be trusted: a reset, a cut page, a page that has more, a window that reaches before the history or does not cover a connection, the centre gone;
//  - the answer the page holds was cut (a bound of the walk, the relationships of keys, a connection walked live): what a change frees room for, or takes out of a limit, is not in the changes, so any resource or relationship that came or went reads again;
//  - the history keeps a relationship that names a resource that went (an unresolved reference), so a resource that went and is named by a relationship that stays reads again; a resource that is held only because a relationship names it and now has a state reads again;
//  - a resource that comes again after it went, or as another incarnation, in the same changes or in earlier ones (`told`): its relationships are not told; and so does a relationship that comes again after the one of its identity ended (a change of facts is one ended and one begun);
//  - a relationship that is not one a resource declares, or that is changed (`modified`), and, when the walk follows links, a resource that came, a change of a resource of another connection, a change of keys, and a relationship between two resources that a link joins: the feed omits the links that only the live index knows (a resource that comes may hold one), and the host keeps one link for each pair;
//  - a resource that is told as a relationship's far end and that the graph does not hold, when the walk goes on to it, and any resource that stays and would stand elsewhere or nearer along either sweep.
//
// THE WALK is the host's own: two sweeps from the centre that never change direction, down along the relationships as they read and up against them, each at most `steps` far. A resource stands at the nearer of its two distances, down when they are equal, and a relationship is in the
// graph when one sweep reached both of its ends. A resource that no sweep reaches is not in the graph.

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
  /** Set on a delta whose window has another page: what it holds is not all of the window. */
  readonly more?: boolean | undefined;
  /** What the page covers: a window that reaches before the history, or one that left out a connection, is missing changes. */
  readonly coverage?: { readonly partial: boolean; readonly beforeHistoryStart: boolean; readonly skipped: readonly unknown[] } | undefined;
  /** The keys that resources began or stopped to carry, which a watch tells and a read of changes does not. */
  readonly keys?: readonly unknown[] | undefined;
};

/** What the changes applied so far have ended, by address key of a resource and by identity of a relationship: what comes again after it is not what was there. */
export type Told = { readonly nodes: ReadonlySet<string>; readonly edges: ReadonlySet<string> };

export const NOTHING_TOLD: Told = { nodes: new Set(), edges: new Set() };

export type Applied =
  | { readonly kind: 'applied'; readonly read: GraphNeighbourhood; readonly told: Told }
  /** The changes cannot be applied: the graph is read again. */
  | { readonly kind: 'again' };

export type ApplyOptions = {
  /** The instant the read is complete up to: what happened at or before it is in the read. */
  readonly after: bigint | undefined;
  /** How far the walk goes from the centre, in each direction. */
  readonly steps: number;
  /** The most resources a neighbourhood holds. */
  readonly most: number;
  /** Whether the walk follows the links that keys make. */
  readonly links: boolean;
  /** What the changes applied to this read have ended already. */
  readonly told?: Told | undefined;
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

/** Whether a page cannot be applied whatever the read holds: the host says it may be stale, or it is not all of its window, or its window is missing changes. */
const untrusted = (page: Changes, read: GraphNeighbourhood): boolean =>
  page.reset !== undefined
  || page.truncation.truncated
  || (page.next ?? '') !== ''
  || page.more === true
  || page.coverage?.beforeHistoryStart === true
  || (page.coverage?.skipped.length ?? 0) > 0
  || (page.coverage?.partial === true && !read.coverage.partial);

const AGAIN: Applied = { kind: 'again' };

/** A stub stands for a resource that the host does not tell of: it has no address key of its own, so its place in the read names it. */
const keyOf = (node: GraphNode, index: number): string => (node.stub === undefined || node.stub === null ? node.resource.addressKey : `stub\u0000${String(index)}`);

/** The identity of a relationship: the same ends, the same relationship, the same label. */
const identityOf = (source: string, target: string, type: string, label: string): string => JSON.stringify([source, target, type, label]);
const identityOfLink = (link: Link): string => identityOf(link.source, link.target, link.edge.type, link.edge.label);
const identityOfChange = (change: EdgeChange): string => identityOf(change.source.addressKey, change.target.addressKey, change.type, change.label);

/** Whether a relationship is not one that a resource declared and the history recorded: keys made it, or a walk of the live connection read it. */
const isLinked = (edge: GraphEdge): boolean => (edge.origin !== undefined && edge.origin !== 'stored') || edge.via !== undefined;

/** The ends of a link that the history names, as the relationship that holds it refers to them: the end it reads to, or the other when it reads the other way. One with no sense names both. */
const namedBy = (link: Link): readonly string[] => (link.edge.sense === 'inverse' ? [link.source] : link.edge.sense === 'symmetric' ? [link.source, link.target] : [link.target]);

/** Which object a resource is: the incarnation the history names, empty when it names none. */
const incarnationOf = (resource: GraphResource): string => resource.reference.incarnation ?? '';

/** Whether two incarnations are of two objects: one that names none is of the object that is there. */
const another = (a: string, b: string): boolean => a !== '' && b !== '' && a !== b;

/** Whether what a change frees room for, or takes out of a limit, is not in the changes: the answer was cut by a bound, a connection was walked live, or, when links are followed, the relationships of keys were cut or not all known. */
function isCut(read: GraphNeighbourhood, links: boolean): boolean {
  const { truncation, coverage } = read;
  if ((truncation.truncated && (truncation.causes.length === 0 || truncation.causes.some((cause) => cause !== 'depth'))) || read.edges.some((edge) => edge.origin === 'live')) {
    return true;
  }

  return links && ((read.linkCuts?.length ?? 0) > 0 || (coverage.unread?.length ?? 0) > 0 || (coverage.indexing?.length ?? 0) > 0 || (coverage.keysLeft?.length ?? 0) > 0 || (coverage.dangling?.length ?? 0) > 0);
}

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
    cross(down ? source : target, down ? target : source);
    if (edge.sense === 'symmetric') {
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
export function applyChanges(read: GraphNeighbourhood, changes: readonly Changes[], { after, steps, most, links: following, told = NOTHING_TOLD }: ApplyOptions): Applied {
  const keys = read.nodes.map(keyOf);
  const centre = keys[0];
  const centreNode = read.nodes[0];
  if (centre === undefined || centreNode === undefined) {
    return AGAIN;
  }

  /** A resource of another connection than the centre's: the changes of its connection are not the feed of this one. */
  const far = (resource: GraphResource): boolean => resource.pluginID !== centreNode.resource.pluginID || resource.route.connection !== centreNode.resource.route.connection;
  const nodes = new Map<string, GraphNode>(read.nodes.map((node, at) => [keys[at] ?? '', node] as const));
  let links: Link[] = read.edges.flatMap((edge): Link[] => {
    const source = keys[edge.source];
    const target = keys[edge.target];
    return source === undefined || target === undefined ? [] : [{ source, target, edge }];
  });
  const initial = links;
  const held = new Set(initial.map(identityOfLink));
  // What came and has no place yet: a resource that a relationship places on the walk, in the order it came.
  const arrivals = new Map<string, GraphResource>();
  const gone = new Set(told.nodes);
  const ended = new Set(told.edges);
  const removedNodes = new Set<string>();
  const removedLinks = new Set<Link>();
  const dangling: Dangling[] = [];
  // The edges of a type that the read holds: the changes carry no facts of a relationship, and a relationship of a type that carries facts is not the one a read gives.
  const typesWithFacts = new Set(read.edges.filter((edge) => edge.attributes !== undefined).map((edge) => edge.type));
  const types = new Set(read.edges.map((edge) => edge.type));
  let upTo = after;
  let topology = false;
  let changed = false;

  for (const page of changes) {
    if (untrusted(page, read)) {
      return AGAIN;
    }

    // A page follows the one before it: what is at or before the instant that one is complete up to is in the read, or is told again.
    const floor = upTo;
    if (following && (page.keys?.length ?? 0) > 0) {
      return AGAIN;
    }

    for (const change of page.nodes) {
      if (!isUnseen(change.at, floor)) {
        continue;
      }

      const key = change.resource.addressKey;
      const now = nodes.get(key);
      if (following && far(change.resource) && change.kind !== 'modified') {
        return AGAIN;
      }

      if (change.kind === 'modified') {
        if (now?.unresolved === true) {
          // The history holds a state of it now: it is no longer a name that a relationship refers to and nothing records.
          return AGAIN;
        }

        continue;
      }

      topology = true;
      if (change.kind === 'removed') {
        arrivals.delete(key);
        // A resource that comes again after it went has the relationships it had, which no change tells: whether it was in the graph or not, only a read says where it stands.
        gone.add(key);
        if (now === undefined) {
          continue;
        }

        if (key === centre || another(incarnationOf(now.resource), incarnationOf(change.resource))) {
          return AGAIN;
        }

        removedNodes.add(key);
      } else if (gone.has(key)) {
        return AGAIN;
      } else if (now === undefined) {
        // The feed omits the links that only the live index knows: a resource that comes may hold one that a read shows and the changes do not tell.
        if (following) {
          return AGAIN;
        }

        arrivals.set(key, change.resource);
      } else if (now.unresolved || another(incarnationOf(now.resource), incarnationOf(change.resource))) {
        return AGAIN;
      }
    }

    for (const change of page.edges) {
      if (!isUnseen(change.at, floor)) {
        continue;
      }

      if (change.kind === 'modified' || (change.origin !== undefined && change.origin !== 'stored') || change.via !== undefined || (following && (far(change.source) || far(change.target)))) {
        return AGAIN;
      }

      topology = true;
      const source = change.source.addressKey;
      const target = change.target.addressKey;
      const identity = identityOfChange(change);
      const same = links.filter((link) => identityOfLink(link) === identity);
      if (change.kind === 'removed') {
        ended.add(identity);
        if (same.length > 1) {
          return AGAIN;
        }

        const [only] = same;
        if (only !== undefined) {
          links = links.filter((link) => link !== only);
          removedLinks.add(only);
          changed = true;
        }

        continue;
      }

      // A relationship that began where one of its identity stands or stood is a change of its facts, or a second relationship that differs in them: only a read says which.
      if (same.length > 0 || held.has(identity) || ended.has(identity) || !types.has(change.type) || typesWithFacts.has(change.type)) {
        return AGAIN;
      }

      if (following && links.some((link) => isLinked(link.edge) && ((link.source === source && link.target === target) || (link.source === target && link.target === source)))) {
        return AGAIN;
      }

      const known = (key: string): boolean => nodes.has(key) || arrivals.has(key);
      if (!known(source) || !known(target)) {
        // A relationship to a resource that neither the read nor the changes tell of: the walk may go on to it, and only a read says what it is, or the walk stops at the end that is held, or neither end is in the graph.
        if (known(source) || known(target)) {
          dangling.push({ held: known(source) ? source : target, fromHeld: known(source), symmetric: change.sense === 'symmetric' });
        }

        continue;
      }

      links = [...links, { source, target, edge: { source: -1, target: -1, type: change.type, label: change.label, from: change.at, to: '', sense: change.sense ?? 'forward', origin: 'stored' } }];
      changed = true;
    }

    const settled = parseInstant(page.settled ?? '');
    if (settled !== undefined && (upTo === undefined || settled > upTo)) {
      upTo = settled;
    }
  }

  if (topology && isCut(read, following)) {
    return AGAIN;
  }

  // The history keeps a relationship that names a resource that went, as a reference to a name: unless the same changes end it, a read would hold the resource again, as one that no state is held of.
  for (const key of removedNodes) {
    if (initial.some((link) => (link.source === key || link.target === key) && (isLinked(link.edge) || (namedBy(link).includes(key) && !removedLinks.has(link))))) {
      return AGAIN;
    }
  }

  for (const key of removedNodes) {
    nodes.delete(key);
    changed = true;
  }

  links = links.filter((link) => !removedNodes.has(link.source) && !removedNodes.has(link.target));
  const outcome = { nodes: gone, edges: ended };
  if (!changed && arrivals.size === 0 && dangling.length === 0) {
    return { kind: 'applied', read, told: outcome };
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

  if (dangling.some(({ held: end, fromHeld, symmetric }) => ((fromHeld || symmetric) && (down.get(end) ?? steps) < steps) || ((!fromHeld || symmetric) && (up.get(end) ?? steps) < steps))) {
    return AGAIN;
  }

  const kept: Array<readonly [string, GraphNode]> = [];
  for (const [key, node] of nodes) {
    const depth = depthOf(key);
    if (depth === undefined) {
      changed = true;
    } else if (depth !== node.depth || nearer(down.get(key), was.down.get(key)) || nearer(up.get(key), was.up.get(key))) {
      return AGAIN;
    } else {
      kept.push([key, node]);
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
    return { kind: 'applied', read, told: outcome };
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
  return { kind: 'applied', read: { ...read, nodes: kept.map(([, node]) => node), edges }, told: outcome };
}
