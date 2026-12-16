import { dateFromInstant, parseInstant, type Cell, type LinkedResource } from '@omniviewdev/kit';
import type { GraphHistoryEdge, GraphHistoryNeighbourhood, GraphHistoryNode, GraphHistorySkipReason } from '@omniviewdev/runtime/models';
import { resourceVisualKey, typeVisualKey, unobservedSet } from '@omniviewdev/runtime/ui/v2';
import { rankOf, relationshipName, type NotReadReason, type Reading, type RowState } from './words';

// What the Relationships section says, as data, from what the hub answered of the resource's neighbourhood: the resources related to it, grouped by relationship and by which way it reads from the resource (`Uses`, `Used by`), then by kind, each
// with how it is related; the kinds the connection could not read; and how far to trust what is listed. The views draw it with the kit's parts and the words are in `words.ts`. Pure: the same answer and names give the same model.
//
// WHAT A ROW IS. The resource at the far end of one or more relationships of the group, once. The edges of an answer read from `source` to `target` in the sense of their relationship, whichever end the history stored them on, so which way a relationship reads from
// the resource is whether it is the source (`out`) or the target (`in`); a symmetric relationship reads neither way. A resource that is owned by another of the same group is drawn under its owner: the `owns` edge says who owns, from its source, and a
// resource that is owned by none of the group stands on its own.

/** How many levels a resource is drawn under its owners: past it, the indent stops growing. */
const MOST_DEPTH = 3;

/** Which way a relationship reads, in the order the groups of one relationship stand: what reads to the resource, then what it reads to. */
const READINGS: readonly Reading[] = ['in', 'out', 'symmetric'];

/** The order the kinds that were not read stand in: the ones that will not be read, then the ones that will be, then the ones that were not observed. */
const NOT_READ_ORDER: readonly NotReadReason[] = ['refused', 'pending', 'unobserved'];

/** One resource at the far end of a relationship of the group. */
export type Row = {
  /** Names the row in its group. */
  readonly key: string;
  /** How far under an owner of the group it is drawn: zero for a row of its own. */
  readonly depth: number;
  /** The keys of the visual the window's store holds for this resource, and for its kind when it holds none of the resource's own. */
  readonly visual: { readonly visual: string; readonly type: string };
  /** Its name, as the history names it. */
  readonly name: string;
  /** Its kind, by the name its plugin gave it, and by its token when the plugin gave none. */
  readonly kind: string;
  /**
   * The resource the row opens, as a link names it: the window finds the page that shows it. Absent for one that is gone, which no page can show: one that was removed, and one whose name holds another object now (opening that name would open the other object).
   * Whether the window has a page for the rest is the window's to say: it is the plugin's, and the section knows no plugin.
   */
  readonly resource: LinkedResource | undefined;
  /** Where it is, and how it is related, in the words its plugin gave the relationship, when they say it as the group does (`sameSense`). */
  readonly detail: Cell | undefined;
  /** Since when the history has recorded the relationship (the earliest of them, when there are several). A relationship read live has none. */
  readonly since: Cell | undefined;
  /** The row says it was read live: set only when some of the answer is live and some is not, since an answer that is live throughout says it once (`Relationships.live`). */
  readonly live: boolean;
  /** What stands of the resource, besides that it is there. */
  readonly states: readonly RowState[];
  /** It is not there: its name is struck. */
  readonly removed: boolean;
};

/** The resources related to this one by one relationship, read one way. */
export type Group = {
  readonly id: string;
  readonly type: string;
  readonly reading: Reading;
  readonly label: string;
  /** How many resources, each once (a resource drawn under its owner counts). */
  readonly count: number;
  /** In the order they are drawn: a row, then the rows that are drawn under it. */
  readonly rows: readonly Row[];
};

/** A kind of the connection that can hold a relationship into this resource and that was not read, and why. */
export type NotRead = { readonly key: string; readonly name: string; readonly reason: NotReadReason };

export type Skipped = { readonly reason: GraphHistorySkipReason; readonly connections: number };

export type Relationships = {
  readonly groups: readonly Group[];
  /** How many resources are related to this one, each once whatever the number of relationships. */
  readonly count: number;
  /** The bounds that cut the read, but the depth it was asked for: every count is at least what it says. Empty when no bound cut it. */
  readonly cut: readonly string[];
  /** Every relationship listed was read live, from the connection as it is now. */
  readonly live: boolean;
  /** The kinds that were not read, refused ones first. */
  readonly notRead: readonly NotRead[];
  /** More kinds were not observed than are named. */
  readonly notReadAtLeast: boolean;
  /** Some of what can be related to this resource was not observed, and no kind is named for it. */
  readonly partial: boolean;
  /** The connections the read reached for and did not read. */
  readonly skipped: readonly Skipped[];
  /** The resource the section is about no longer exists: it was removed, or another object holds its name now. */
  readonly gone: Gone | undefined;
  /** What is listed is all there is: no bound cut the read and nothing was left unread or unobserved. Only then is a count the number of resources, and not at least that. */
  readonly exact: boolean;
  /** The section has something to say: an answer that is complete and has no relationship is not drawn. */
  readonly visible: boolean;
};

/** How the resource the section is about is gone. */
export type Gone = 'removed' | 'replaced';

/** An answer about another incarnation of the resource than the one the section is for: nothing of it is drawn. */
const ELSEWHERE: Relationships = { groups: [], count: 0, cut: [], live: false, notRead: [], notReadAtLeast: false, partial: false, skipped: [], gone: undefined, exact: false, visible: false };

/** The names of a connection's kinds by their type token, as its plugin gives them. */
export type KindNames = ReadonlyMap<string, string>;

const collator = new Intl.Collator('en', { numeric: true });

/**
 * Whether the words an edge carries say its relationship as the group it is drawn in does. They are the holder's: the resource that records the relationship says them from itself to the other end (a Gadget that holds an `owns` says "owned by", from the Gadget to its
 * owner), whichever way the relationship reads, and the sense the history stored it in says which end that is. A group says it from the resource the section is about, so the words read as the group does only when that resource is the holder: the source of an edge that
 * reads forward, and the target of one that reads inverse. When the other end holds it, they read the other way round (a row under "Owns" that says "owned by"), the group's name already says the relationship from this end, and they are left out. A relationship that
 * reads both ways reads the same from either end.
 */
function sameSense(edge: GraphHistoryEdge, reading: Reading): boolean {
  return reading === 'symmetric' || (reading === 'out') === (edge.sense !== 'inverse');
}

/** What one resource at the far end of a group has collected from the edges that reach it. */
type Far = {
  readonly index: number;
  readonly labels: Set<string>;
  live: boolean;
  recorded: boolean;
  since: bigint | undefined;
};

type Collected = { readonly type: string; readonly reading: Reading; readonly far: Map<number, Far> };

/** How an edge touches the resource the answer is about, and the resource at its other end. An edge between two others, and one from the resource to itself, touch it at no end. */
function endsOf(edge: GraphHistoryEdge): { readonly reading: Reading; readonly far: number } | undefined {
  if (edge.source === edge.target) {
    return undefined;
  }

  if (edge.sense === 'symmetric') {
    return edge.source === 0 ? { reading: 'symmetric', far: edge.target } : edge.target === 0 ? { reading: 'symmetric', far: edge.source } : undefined;
  }

  return edge.source === 0 ? { reading: 'out', far: edge.target } : edge.target === 0 ? { reading: 'in', far: edge.source } : undefined;
}

const placeOf = ({ resource }: GraphHistoryNode): string => resource.reference.address.scope.map((entry) => entry.value).join(' / ');

/**
 * What stands of a resource, besides that it is there. `unchecked`: every relationship to it was read live. A walk of the connection as it is now cites the name of a resource it did not list and reads nothing of it, so that nothing of that name exists is not
 * something it checked: the name is only referenced, whatever the hub marked it with.
 */
function statesOf(node: GraphHistoryNode, unobserved: boolean, unchecked: boolean): readonly RowState[] {
  if (node.unresolved) {
    return [node.state === 'removed' && !unchecked ? 'not-found' : 'only-referenced'];
  }

  const states: RowState[] = [];
  if (node.state === 'removed') {
    states.push('removed');
  } else if (node.state === 'historical') {
    states.push('replaced');
  }

  if (unobserved) {
    states.push('last-known');
  }

  return states;
}

/** The order a person looks for a resource in: by kind, then by where it is, then by name. */
function rowOrder(nodes: readonly GraphHistoryNode[], names: KindNames): (a: number, b: number) => number {
  const keys = new Map<number, readonly [string, string, string]>();
  const keyOf = (index: number): readonly [string, string, string] => {
    let key = keys.get(index);
    if (key === undefined) {
      const node = nodes[index];
      const type = node?.resource.reference.address.type ?? '';
      key = [names.get(type) ?? type, node === undefined ? '' : placeOf(node), node?.resource.reference.address.id ?? ''];
      keys.set(index, key);
    }

    return key;
  };

  return (a, b) => {
    const [kindA, placeA, nameA] = keyOf(a);
    const [kindB, placeB, nameB] = keyOf(b);
    return collator.compare(kindA, kindB) || collator.compare(placeA, placeB) || collator.compare(nameA, nameB);
  };
}

/**
 * The rows of a group in the order they are drawn: the resources owned by none of the group in their order, each followed by the ones it owns, and theirs under them. A resource with two owners in the group is drawn under the first of them in the
 * order of rows. Resources that own one another in a ring are each a row of their own.
 */
function arrange(far: ReadonlyMap<number, Far>, owners: ReadonlyMap<number, ReadonlySet<number>>, order: (a: number, b: number) => number): ReadonlyArray<{ readonly index: number; readonly depth: number }> {
  const ownerOf = new Map<number, number>();
  for (const [owned, held] of owners) {
    const [first] = [...held].filter((owner) => far.has(owner)).sort(order);
    if (first !== undefined && far.has(owned)) {
      ownerOf.set(owned, first);
    }
  }

  // A resource that reaches itself by following its owners is in a ring: it stands on its own, so the rows are still a forest.
  const rings = new Set<number>();
  for (const start of ownerOf.keys()) {
    const seen = new Set<number>([start]);
    for (let at = ownerOf.get(start); at !== undefined; at = ownerOf.get(at)) {
      if (at === start) {
        rings.add(start);
        break;
      }

      if (seen.has(at)) {
        break;
      }

      seen.add(at);
    }
  }

  const children = new Map<number, number[]>();
  const tops: number[] = [];
  for (const index of far.keys()) {
    const owner = ownerOf.get(index);
    if (owner === undefined || rings.has(index)) {
      tops.push(index);
    } else {
      children.set(owner, [...(children.get(owner) ?? []), index]);
    }
  }

  const arranged: Array<{ readonly index: number; readonly depth: number }> = [];
  const place = (index: number, depth: number): void => {
    arranged.push({ index, depth });
    for (const child of (children.get(index) ?? []).sort(order)) {
      place(child, depth + 1);
    }
  };

  for (const top of tops.sort(order)) {
    place(top, 0);
  }

  return arranged;
}

/** What the edges of an answer say of the resources at their far ends, by relationship and by which way it reads, and who owns whom among the resources of the answer. */
function collect(edges: readonly GraphHistoryEdge[], nodes: readonly GraphHistoryNode[]): { readonly groups: ReadonlyMap<string, Collected>; readonly owners: ReadonlyMap<number, ReadonlySet<number>> } {
  const groups = new Map<string, Collected>();
  const owners = new Map<number, Set<number>>();
  for (const edge of edges) {
    if (edge.type === 'owns' && edge.source !== edge.target && nodes[edge.source] !== undefined && nodes[edge.target] !== undefined) {
      owners.set(edge.target, (owners.get(edge.target) ?? new Set<number>()).add(edge.source));
    }

    const ends = endsOf(edge);
    // A node that stands for a resource the caller may not read (`stub`) has no reference to name, place or order it by, and no page to open: it is no row. Rows for a stub are G5b's.
    if (ends === undefined || nodes[ends.far] === undefined || nodes[ends.far].stub !== undefined) {
      continue;
    }

    const id = JSON.stringify([edge.type, ends.reading]);
    let group = groups.get(id);
    if (group === undefined) {
      group = { type: edge.type, reading: ends.reading, far: new Map() };
      groups.set(id, group);
    }

    let held = group.far.get(ends.far);
    if (held === undefined) {
      held = { index: ends.far, labels: new Set(), live: false, recorded: false, since: undefined };
      group.far.set(ends.far, held);
    }

    if (edge.label !== '' && sameSense(edge, ends.reading)) {
      held.labels.add(edge.label);
    }

    if (edge.origin === 'live') {
      held.live = true;
      continue;
    }

    held.recorded = true;
    const from = parseInstant(edge.from);
    if (from !== undefined && (held.since === undefined || from < held.since)) {
      held.since = from;
    }
  }

  return { groups, owners };
}

/** What the hub's answer says of the neighbourhood of a resource, as the section draws it. A kind is said by the name its plugin gave it, and by its token when the plugin gave none. */
export function relationshipsOf(answer: GraphHistoryNeighbourhood, names: KindNames, wanted?: string): Relationships {
  const { nodes, coverage, truncation } = answer;
  const root: GraphHistoryNode | undefined = nodes[0];
  // The hub finds the resource by its address: after it was deleted and made again, the answer can be about the one that came after it, and what that one is related to is not what this one was.
  const found = root?.resource.reference.incarnation ?? '';
  if (wanted !== undefined && wanted !== '' && found !== '' && found !== wanted) {
    return ELSEWHERE;
  }

  const gone: Gone | undefined = root?.state === 'removed' ? 'removed' : root?.state === 'historical' ? 'replaced' : undefined;
  const kindName = (type: string): string => names.get(type) ?? type;
  const missing = unobservedSet(coverage.unobserved);
  const order = rowOrder(nodes, names);
  const { groups: collected, owners } = collect(answer.edges, nodes);
  const everyLive = collected.size > 0 && [...collected.values()].every(({ far }) => [...far.values()].every((held) => !held.recorded));
  const related = new Set<string>();
  const groups = [...collected.entries()]
    .map(([id, { type, reading, far }]): Group => {
      const rows = arrange(far, owners, order).map(({ index, depth }): Row => {
        const held = far.get(index)!;
        const node = nodes[index];
        const { address, incarnation } = node.resource.reference;
        const detail = [placeOf(node), ...[...held.labels].sort(collator.compare)].filter((part) => part !== '').join(' · ');
        related.add(node.resource.addressKey);
        const unchecked = node.unresolved && !held.recorded;
        const removed = node.state === 'removed' && !unchecked;
        return {
          key: `${id}\u0000${node.resource.addressKey}\u0000${incarnation ?? ''}`,
          depth: Math.min(depth, MOST_DEPTH),
          visual: { visual: resourceVisualKey(node.resource.addressKey), type: typeVisualKey(address.provider, address.type) },
          name: address.id,
          kind: kindName(address.type),
          // A link names a resource by what tells it apart and by no authority: the host issues a new one at each start, and nothing a link opens reads with one.
          resource: removed || node.state === 'historical'
            ? undefined
            : { plugin: node.resource.pluginID, connection: node.resource.route.connection, reference: { address: { provider: address.provider, type: address.type, scope: address.scope, id: address.id }, ...(incarnation === undefined ? {} : { incarnation }) } },
          detail: detail === '' ? undefined : { kind: 'text', text: detail },
          since: held.since === undefined ? undefined : { kind: 'age', at: dateFromInstant(held.since.toString()).getTime() },
          live: held.live && !everyLive,
          states: statesOf(node, missing.holds(address), unchecked),
          removed,
        };
      });
      return { id, type, reading, label: relationshipName(type, reading), count: rows.length, rows };
    })
    .sort((a, b) => rankOf(a.type) - rankOf(b.type) || collator.compare(a.type, b.type) || READINGS.indexOf(a.reading) - READINGS.indexOf(b.reading));

  const unread = coverage.unread ?? [];
  const named = new Set(unread.map(({ type }) => type));
  const notRead = [
    ...unread.map(({ type, reason }): NotRead => ({ key: `${reason}\u0000${type}`, name: kindName(type), reason })),
    ...[...new Set(coverage.unobserved.map(({ type }) => type))].filter((type) => !named.has(type)).map((type): NotRead => ({ key: `unobserved\u0000${type}`, name: kindName(type), reason: 'unobserved' })),
  ].sort((a, b) => NOT_READ_ORDER.indexOf(a.reason) - NOT_READ_ORDER.indexOf(b.reason) || collator.compare(a.name, b.name));

  const reasons = new Map<GraphHistorySkipReason, number>();
  for (const { reason } of coverage.skipped) {
    reasons.set(reason, (reasons.get(reason) ?? 0) + 1);
  }

  const cut = truncation.truncated ? truncation.causes.filter((cause) => cause !== 'depth') : [];
  const skipped = [...reasons].map(([reason, connections]): Skipped => ({ reason, connections }));
  const partial = coverage.partial && notRead.length === 0;
  return {
    groups,
    count: related.size,
    cut,
    live: everyLive,
    notRead,
    notReadAtLeast: coverage.unobservedTotal > coverage.unobserved.length,
    partial,
    skipped,
    gone,
    exact: cut.length === 0 && notRead.length === 0 && skipped.length === 0 && !partial,
    visible: groups.length > 0 || notRead.length > 0 || cut.length > 0 || skipped.length > 0 || partial || gone !== undefined,
  };
}
