import { dateFromInstant, parseInstant, type Cell, type LinkedResource } from '@omniviewdev/kit';
import type {
  GraphCounts,
  GraphCoverage,
  GraphEdge,
  GraphNeighbourhood,
  GraphNode,
  GraphSkipReason,
} from '@omniviewdev/runtime/models';
import { recordedName, stubNamesOf } from '@omniviewdev/runtime/api';
import { resourceVisualKey, typeVisualKey, unobservedSet } from '@omniviewdev/runtime/ui/v2';
import type { GraphWalk } from '../../../page';
import {
  rankOf,
  relationshipName,
  type IndexState,
  type NotReadReason,
  type Reading,
  type RowLinkStrength,
  type RowState,
} from './words';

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

/** The order the marks of the index stand in: what failed, then what is not all listed, then what is as of a time. */
const INDEX_ORDER: readonly IndexState[] = ['failed', 'building', 'as-of'];

/**
 * One key that joins a resource to the one the section is about: the kind of the key, the value when the host tells it (it never tells one that is stored as a hash, and it has none for a link that it joined from the index of keys of a resource it holds no text of), the rule that
 * made the link and how sure it is. A rule of a pair has the second key. `since` is when the link began, which a link that was joined from the live index does not have.
 */
export type RowLink = {
  readonly kind: string;
  readonly value: string | undefined;
  readonly rule: string;
  readonly strength: RowLinkStrength;
  readonly also: { readonly kind: string; readonly value: string | undefined } | undefined;
  readonly conflict: boolean;
  readonly since: Cell | undefined;
};

/**
 * A resource that a link reaches and the caller may not read: the visual of its plugin's kind, and the kind. It has no name, no page and no key: nothing of what it is is held here, so nothing of it can reach the page, a name a screen reader says, or a log.
 */
export type StubRow = {
  readonly key: string;
  /** The key of the visual of the plugin's kind in the window's store. */
  readonly type: string;
  readonly kind: string;
};

/**
 * What the host's index of keys says of the types whose keys it does not know as of now, in one mark for each state and no connection named: the keys are not all listed (`building`), the last list failed, or the type has no source of updates and is as of the oldest of
 * its last lists.
 */
export type IndexMark = {
  /** What is drawn of the resources is as of that list too, and not the links alone. */
  readonly resources?: true | undefined;
  readonly key: IndexState;
  readonly state: IndexState;
  /** The list is older than the host trusts it for. */
  readonly stale: boolean;
  /** When the oldest list that the mark is as of was made, as an age; absent while none has landed. */
  readonly listedAt: Cell | undefined;
};

/** One connection whose keys the section may ask to be listed again. */
export type Relistable = {
  readonly plugin: string;
  readonly connection: string;
  /** The types to list again. Absent: every one that nothing keeps current. */
  readonly types?: readonly string[];
};

/** One resource at the far end of a relationship of the group. */
export type Row = {
  /** The node in this answer, shared by all groups that name it. Never used as an identity across answers. */
  readonly nodeIndex: number;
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
  /** How keys join it to the resource: one entry for each key, none for a resource that only a relationship that was declared reaches. */
  readonly links: readonly RowLink[];
  /** Only evidence ties it to the resource: every way it is reached is a weak link. */
  readonly probable: boolean;
  /** What stands of the resource, besides that it is there. */
  readonly states: readonly RowState[];
  /** It is not there: its name is struck. */
  readonly removed: boolean;
  /**
   * The row offers the resource's own actions: what ties it to the resource names one object. That is a sure key link, or a declared relationship whose reference names one incarnation, and no key link of it is in conflict.
   * Never for a resource that is gone, or one that only evidence ties to it.
   */
  readonly acts: boolean;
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
export type NotRead = {
  readonly key: string;
  readonly name: string;
  readonly reason: NotReadReason;
};

export type Skipped = { readonly reason: GraphSkipReason; readonly connections: number };

/** How many resources of a kind of the page's own connection are listed for a relationship that a resource declares: what the host's own count of the kind compares with. */
export type ShownKind = { readonly type: string; readonly count: number };

export type Relationships = {
  readonly groups: readonly Group[];
  /** How many resources are related to this one, each once whatever the number of relationships. */
  readonly count: number;
  /** The bounds that cut the read, but the depth it was asked for: every count is at least what it says. Empty when no bound cut it. */
  readonly cut: readonly string[];
  /** What is listed of each kind that the host counts (see `leftOutOf`). A link that a key makes is in no count, so a resource that only such a link ties here is left out. */
  readonly shown: readonly ShownKind[];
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
  /** What the links reach that the caller may not read: one row for each stub the hub returns (one for each rule and kind of key that reaches it, not one for each resource behind it), by its plugin's kind and nothing of what it is. */
  readonly stubs: readonly StubRow[];
  /** What the index of keys says of the types whose keys are not known as of now, failed first. */
  readonly indexing: readonly IndexMark[];
  /** The connections whose keys the section may ask to be listed again: the ones that have types with no source of updates. */
  readonly relistable: readonly Relistable[];
  /** How many references matched no resource the caller may read: counted, never named. */
  readonly unmatched: number;
  /** The resource the section is about no longer exists: it was removed, or another object holds its name now. */
  readonly gone: Gone | undefined;
  /** What is listed is all there is: no bound cut the read, nothing was left unread or unobserved, and the index of keys knows every type it was asked of. Only then is a count the number of resources, and not at least that. */
  readonly exact: boolean;
  /** The section has something to say: an answer that is complete and has no relationship is not drawn. */
  readonly visible: boolean;
};

/** How the resource the section is about is gone. */
export type Gone = 'removed' | 'replaced';

/** The names of a connection's kinds by their type token, as its plugin gives them. */
export type KindNames = ReadonlyMap<string, string>;

/** The names of the kinds of the other plugins the answer reaches, by plugin, as each gives them in its own catalog. */
export type OtherKindNames = ReadonlyMap<string, KindNames>;

/** The key of a connection's catalog in `OtherKindNames`. */
export const catalogKey = (plugin: string, connection: string): string =>
  JSON.stringify([plugin, connection]);

/** What a kind is called: by the catalog of the resource's own plugin and connection. A stub has no connection. */
export type KindOf = (plugin: string, connection: string | undefined, type: string) => string;

const NO_OTHER_NAMES: OtherKindNames = new Map();

const collator = new Intl.Collator('en', { numeric: true });

/**
 * Whether the words an edge carries say its relationship as the group it is drawn in does. They are the holder's: the resource that records the relationship says them from itself to the other end (a Gadget that holds an `owns` says "owned by", from the Gadget to its
 * owner), whichever way the relationship reads, and the sense the history stored it in says which end that is. A group says it from the resource the section is about, so the words read as the group does only when that resource is the holder: the source of an edge that
 * reads forward, and the target of one that reads inverse. When the other end holds it, they read the other way round (a row under "Owns" that says "owned by"), the group's name already says the relationship from this end, and they are left out. A relationship that
 * reads both ways reads the same from either end.
 */
function sameSense(edge: GraphEdge, reading: Reading): boolean {
  return reading === 'symmetric' || (reading === 'out') === (edge.sense !== 'inverse');
}

/** What one resource at the far end of a group has collected from the edges that reach it. */
type Far = {
  readonly index: number;
  readonly labels: Set<string>;
  readonly links: Map<string, RowLink & { sinceAt: bigint | undefined }>;
  live: boolean;
  recorded: boolean;
  /** A relationship that was declared reaches it, whatever keys may join it as well. */
  declared: boolean;
  since: bigint | undefined;
};

type Collected = {
  readonly type: string;
  readonly reading: Reading;
  readonly far: Map<number, Far>;
};

/** How an edge touches the resource the answer is about, and the resource at its other end. An edge between two others, and one from the resource to itself, touch it at no end. */
function endsOf(edge: GraphEdge): { readonly reading: Reading; readonly far: number } | undefined {
  if (edge.source === edge.target) {
    return undefined;
  }

  if (edge.sense === 'symmetric') {
    return edge.source === 0
      ? { reading: 'symmetric', far: edge.target }
      : edge.target === 0
        ? { reading: 'symmetric', far: edge.source }
        : undefined;
  }

  return edge.source === 0
    ? { reading: 'out', far: edge.target }
    : edge.target === 0
      ? { reading: 'in', far: edge.source }
      : undefined;
}

const placeOf = ({ resource }: GraphNode): string =>
  resource.reference.address.scope.map((entry) => entry.value).join(' / ');

/**
 * What stands of a resource, besides that it is there. `unchecked`: every relationship to it was read live. A walk of the connection as it is now cites the name of a resource it did not list and reads nothing of it, so that nothing of that name exists is not
 * something it checked: the name is only referenced, whatever the hub marked it with.
 */
function statesOf(node: GraphNode, unobserved: boolean, unchecked: boolean): readonly RowState[] {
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
function rowOrder(
  nodes: readonly GraphNode[],
  kindOf: KindOf,
  called: Called,
): (a: number, b: number) => number {
  const keys = new Map<number, readonly [string, string, string]>();
  const keyOf = (index: number): readonly [string, string, string] => {
    let key = keys.get(index);
    if (key === undefined) {
      const node = nodes[index];
      const type = node?.resource.reference.address.type ?? '';
      key = [
        kindOf(node?.resource.pluginID ?? '', node?.resource.route.connection, type),
        node === undefined ? '' : placeOf(node),
        node === undefined ? '' : (called.get(idOf(node)) ?? node.resource.reference.address.id),
      ];
      keys.set(index, key);
    }

    return key;
  };

  return (a, b) => {
    const [kindA, placeA, nameA] = keyOf(a);
    const [kindB, placeB, nameB] = keyOf(b);
    return (
      collator.compare(kindA, kindB) ||
      collator.compare(placeA, placeB) ||
      collator.compare(nameA, nameB)
    );
  };
}

/**
 * The rows of a group in the order they are drawn: the resources owned by none of the group in their order, each followed by the ones it owns, and theirs under them. A resource with two owners in the group is drawn under the first of them in the
 * order of rows. Resources that own one another in a ring are each a row of their own.
 */
function arrange(
  far: ReadonlyMap<number, Far>,
  owners: ReadonlyMap<number, ReadonlySet<number>>,
  order: (a: number, b: number) => number,
): ReadonlyArray<{ readonly index: number; readonly depth: number }> {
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
function collect(
  edges: readonly GraphEdge[],
  nodes: readonly GraphNode[],
): {
  readonly groups: ReadonlyMap<string, Collected>;
  readonly owners: ReadonlyMap<number, ReadonlySet<number>>;
  readonly stubs: ReadonlyMap<number, { readonly plugin: string; readonly type: string }>;
} {
  const groups = new Map<string, Collected>();
  const owners = new Map<number, Set<number>>();
  const stubs = new Map<number, { readonly plugin: string; readonly type: string }>();
  for (const edge of edges) {
    if (
      edge.type === 'owns' &&
      edge.source !== edge.target &&
      nodes[edge.source] !== undefined &&
      nodes[edge.target] !== undefined
    ) {
      owners.set(edge.target, (owners.get(edge.target) ?? new Set<number>()).add(edge.source));
    }

    const ends = endsOf(edge);
    const reached = ends === undefined ? undefined : nodes[ends.far];
    if (ends === undefined || reached === undefined) {
      continue;
    }

    // A node that stands for a resource the caller may not read (`stub`) has no reference to name, place or order it by, and no page to open: it is no row of a group, and nothing of it is read but its plugin and its kind.
    if (reached.stub !== undefined) {
      stubs.set(ends.far, { plugin: reached.stub.plugin, type: reached.stub.type });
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
      held = {
        index: ends.far,
        labels: new Set(),
        links: new Map(),
        live: false,
        recorded: false,
        declared: false,
        since: undefined,
      };
      group.far.set(ends.far, held);
    }

    if (edge.origin === 'keys' && edge.via !== undefined) {
      const { via } = edge;
      const linkId = JSON.stringify([via.kind, via.rule, via.with?.kind ?? '']);
      const began = parseInstant(edge.from);
      const known = held.links.get(linkId);
      if (known === undefined) {
        held.links.set(linkId, {
          kind: via.kind,
          value: via.value === '' ? undefined : via.value,
          rule: via.rule,
          strength: via.strength === 'weak' ? 'weak' : 'strong',
          also:
            via.with === undefined
              ? undefined
              : { kind: via.with.kind, value: via.with.value === '' ? undefined : via.with.value },
          conflict: edge.conflict === true,
          since: undefined,
          sinceAt: began,
        });
      } else if (began !== undefined && (known.sinceAt === undefined || began < known.sinceAt)) {
        known.sinceAt = began;
      }
    } else {
      held.declared = true;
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

  return { groups, owners, stubs };
}

/**
 * The stubs of an answer as rows: one for each stub the hub returned, which is one for each resource a rule links it from and each kind of key that does, and not one for each resource that stands behind it. A row is named as the runtime names a stub
 * (`stubNamesOf`: what can be seen of it, never its place in the read), so that the same stub in a later answer is the same row. By kind, then plugin, then that name.
 */
function stubRowsOf(
  stubs: ReadonlyMap<number, { readonly plugin: string; readonly type: string }>,
  names: ReadonlyMap<number, string>,
  kindOf: KindOf,
): readonly StubRow[] {
  return [...stubs]
    .map(([index, { plugin, type }]): StubRow => ({
      key: names.get(index) ?? `stub\u0000${String(index)}`,
      type: typeVisualKey(plugin, type),
      kind: kindOf(plugin, undefined, type),
    }))
    .sort(
      (a, b) =>
        collator.compare(a.kind, b.kind) ||
        collator.compare(a.type, b.type) ||
        collator.compare(a.key, b.key),
    );
}

type Indexing = NonNullable<GraphCoverage['indexing']>[number];

/** A type that nothing keeps current and that the host has listed: what it holds is as of that list, also while another is under way. One whose last list failed or left some out is not. */
const isListed = ({ polled, state, listedAt }: Indexing): boolean =>
  polled === true && listedAt !== undefined && (state === 'indexed' || state === 'listing');

/**
 * The coverage without the types that nothing keeps current and that were listed whole: the history claims nothing of the time after a list, and calls them not observed. What it holds of them is as of the list, which is said once
 * (`listed`), so they are neither unread nor last known. A population names no connection: a type that several connections have is listed when it is in each.
 */
export function trustedOf(coverage: GraphCoverage): {
  readonly coverage: GraphCoverage;
  readonly listed: boolean;
} {
  const { indexing = [], indexingTotal = 0, unobserved } = coverage;
  if (unobserved.length === 0 || indexingTotal > indexing.length) {
    return { coverage, listed: false };
  }

  const left = unobserved.filter(({ type }) => {
    const entries = indexing.filter((entry) => entry.type === type);
    return entries.length === 0 || !entries.every(isListed);
  });
  if (left.length === unobserved.length) {
    return { coverage, listed: false };
  }

  const unobservedTotal = coverage.unobservedTotal - (unobserved.length - left.length);
  return {
    listed: true,
    coverage: {
      ...coverage,
      unobserved: left,
      unobservedTotal,
      partial:
        unobservedTotal > 0 || coverage.skipped.length > 0 || (coverage.unread?.length ?? 0) > 0,
    },
  };
}

/** A node of an answer as one object of one connection. The route and the incarnation keep two apart that share an address, and therefore a visual. */
export const idOf = ({ resource }: GraphNode): string =>
  JSON.stringify([
    resource.pluginID,
    resource.route.connection,
    resource.addressKey,
    resource.reference.incarnation,
  ]);

/** What the resources are called, by `idOf`: the ones whose plugin says it (`NAME_FACT`). */
export type Called = ReadonlyMap<string, string>;
export const NO_CALLED: Called = new Map();

export const calledIn = (nodes: readonly GraphNode[]): Called =>
  new Map(
    nodes.flatMap((node) => {
      const name =
        node.stub === undefined && !node.unresolved ? recordedName(node.attributes) : undefined;
      return name === undefined ? [] : [[idOf(node), name] as const];
    }),
  );

/**
 * What the index of keys says of the types whose keys it does not know as of now, one mark for each state and no connection or type named: the keys are not all listed (no list landed, one is under way, or resources were left out for want of room), the last list failed, or
 * the type has no source of updates and is as of the oldest of its last lists. A connection that has such a type may be asked to list again.
 */
function indexingOf(
  coverage: GraphCoverage,
  listed: boolean,
): {
  readonly marks: readonly IndexMark[];
  readonly relistable: readonly Relistable[];
  readonly attention: boolean;
} {
  const states = new Map<IndexState, { stale: boolean; oldest: bigint | undefined }>();
  const polled = new Map<string, Relistable>();
  // The answer lists at most so many entries: when it says there were more, the ones left out may be cold or failed, so the types it lists are not all of them.
  if ((coverage.indexingTotal ?? 0) > (coverage.indexing?.length ?? 0)) {
    states.set('building', { stale: false, oldest: undefined });
  }

  for (const entry of coverage.indexing ?? []) {
    const state: IndexState =
      entry.state === 'failed'
        ? 'failed'
        : entry.state === 'cold' || entry.state === 'listing' || (entry.dropped ?? 0) > 0
          ? 'building'
          : 'as-of';
    const one = states.get(state) ?? { stale: false, oldest: undefined };
    one.stale ||= entry.stale === true;
    const listedAt = parseInstant(entry.listedAt ?? '');
    if (listedAt !== undefined && (one.oldest === undefined || listedAt < one.oldest)) {
      one.oldest = listedAt;
    }

    states.set(state, one);
    // The links of a type that is listed again are not all known, and its resources stand as the last list has them.
    if (listed && state !== 'as-of' && isListed(entry)) {
      const held = states.get('as-of') ?? { stale: false, oldest: undefined };
      if (listedAt !== undefined && (held.oldest === undefined || listedAt < held.oldest)) {
        held.oldest = listedAt;
      }

      states.set('as-of', held);
    }

    if (entry.polled === true) {
      polled.set(JSON.stringify([entry.plugin, entry.connection]), {
        plugin: entry.plugin,
        connection: entry.connection,
      });
    }
  }

  const marks = INDEX_ORDER.filter((state) => states.has(state)).map((state): IndexMark => {
    const { stale, oldest } = states.get(state)!;
    return {
      key: state,
      state,
      ...(listed && state === 'as-of' ? { resources: true } : {}),
      stale,
      listedAt:
        oldest === undefined
          ? undefined
          : { kind: 'age', at: dateFromInstant(oldest.toString()).getTime() },
    };
  });
  const relistable = [...polled.values()].sort(
    (a, b) => collator.compare(a.plugin, b.plugin) || collator.compare(a.connection, b.connection),
  );
  return {
    marks,
    relistable,
    attention: marks.some((mark) => mark.state !== 'as-of' || mark.stale),
  };
}

/**
 * The types of a connection that nothing keeps current and that an answer is made of: the object's own, those of the resources it holds, and those that it says could hold more of what was asked. An answer that does not list every type of the index
 * leaves the types it does not know of to the host, which lists none that is kept current.
 */
export function polledTypesOf(
  answer: GraphNeighbourhood | undefined,
  { plugin, connection, type }: Relistable & { readonly type: string },
): readonly string[] {
  if (answer === undefined) {
    return [type];
  }

  const { indexing = [], indexingTotal = 0, unobserved, unread = [] } = answer.coverage;
  const known = new Map(
    indexing
      .filter((entry) => entry.plugin === plugin && entry.connection === connection)
      .map((entry) => [entry.type, entry.polled === true]),
  );
  const isCut = indexingTotal > indexing.length;
  const reached = new Set([
    type,
    ...answer.nodes.flatMap(({ stub, resource }) =>
      stub === undefined && resource.pluginID === plugin && resource.route.connection === connection
        ? [resource.reference.address.type]
        : [],
    ),
    // These name no connection: one that is of another is not among the types of this.
    ...[...unobserved, ...unread].map((entry) => entry.type),
  ]);
  return [...reached].filter((one) => known.get(one) ?? isCut);
}

/** What a row says after the name: the id, where a name stands in its place, and where the resource is. */
const secondOf = (node: GraphNode, called: Called): string => {
  const { id } = node.resource.reference.address;
  return [(called.get(idOf(node)) ?? id) === id ? '' : id, placeOf(node)]
    .filter((part) => part !== '')
    .join(' · ');
};

/** What the kinds of an answer are called. */
export function kindNamesOf(
  { nodes }: Pick<GraphNeighbourhood, 'nodes'>,
  names: KindNames,
  others: OtherKindNames,
): KindOf {
  const root: GraphNode | undefined = nodes[0];
  // `names` are the catalog of the page's own plugin and connection. A resource of another connection, of the same plugin or not, is named by the catalog of ITS connection when the window read it, and by its token when it has none: never by another connection's. A stub
  // has no connection: it is named by a catalog of a connection of its plugin that this answer holds (the page's own, for its plugin), and by its token when none says it.
  const home = root?.resource.pluginID;
  const homeConnection = root?.resource.route.connection;
  const held = new Set(
    nodes.flatMap(({ resource, stub }) =>
      stub === undefined ? [catalogKey(resource.pluginID, resource.route.connection)] : [],
    ),
  );
  return (plugin, connection, type) => {
    if (plugin === home && (connection === undefined || connection === homeConnection)) {
      return names.get(type) ?? type;
    }

    if (connection !== undefined) {
      return others.get(catalogKey(plugin, connection))?.get(type) ?? type;
    }

    for (const [key, catalog] of [...others].sort(([a], [b]) => collator.compare(a, b))) {
      const [from] = JSON.parse(key) as [string, string];
      const name = from === plugin && held.has(key) ? catalog.get(type) : undefined;
      if (name !== undefined) {
        return name;
      }
    }

    return type;
  };
}

/** What a row says of its resource, whatever relates it to another. */
function rowBaseOf(
  node: GraphNode,
  kindOf: KindOf,
  called: Called,
  unobserved: boolean,
  unchecked: boolean,
) {
  const { address, incarnation } = node.resource.reference;
  const removed = node.state === 'removed' && !unchecked;
  return {
    visual: {
      visual: resourceVisualKey(node.resource.addressKey),
      type: typeVisualKey(address.provider, address.type),
    },
    name: called.get(idOf(node)) ?? address.id,
    kind: kindOf(node.resource.pluginID, node.resource.route.connection, address.type),
    // A link names a resource by what tells it apart and by no authority: the host issues a new one at each start, and nothing a link opens reads with one.
    resource:
      removed || node.state === 'historical'
        ? undefined
        : {
            plugin: node.resource.pluginID,
            connection: node.resource.route.connection,
            reference: {
              address: {
                provider: address.provider,
                type: address.type,
                scope: address.scope,
                id: address.id,
              },
              ...(incarnation === undefined ? {} : { incarnation }),
            },
          },
    states: statesOf(node, unobserved, unchecked),
    removed,
  };
}

/**
 * A row for each resource of an answer of any number of steps, by its place in the answer: what it is and what stands of it. How it is related is what the graph draws, so a row says nothing of it and offers no actions. A stub has none.
 */
export function nodeRowsOf(
  answer: GraphNeighbourhood,
  kindOf: KindOf,
  called: Called,
): ReadonlyArray<Row | undefined> {
  const missing = unobservedSet(answer.coverage.unobserved);
  const recorded = new Set(
    answer.edges.flatMap(({ origin, source, target }) =>
      origin === 'live' ? [] : [source, target],
    ),
  );
  return answer.nodes.map((node, index): Row | undefined => {
    if (node.stub !== undefined) {
      return undefined;
    }

    const place = secondOf(node, called);
    return {
      ...rowBaseOf(
        node,
        kindOf,
        called,
        missing.holds(node.resource.reference.address),
        node.unresolved && !recorded.has(index),
      ),
      nodeIndex: index,
      key: String(index),
      depth: 0,
      detail: place === '' ? undefined : { kind: 'text', text: place },
      since: undefined,
      live: false,
      links: [],
      probable: false,
      acts: false,
    };
  });
}

/** What the hub's answer says of the neighbourhood of a resource, as the section draws it. A kind is said by the name its plugin gave it, and by its token when the plugin gave none. */
export function relationshipsOf(
  answer: GraphNeighbourhood,
  names: KindNames,
  others: OtherKindNames = NO_OTHER_NAMES,
  called: Called = NO_CALLED,
): Relationships {
  const { nodes, truncation } = answer;
  const { coverage, listed: isAsOf } = trustedOf(answer.coverage);
  const root: GraphNode | undefined = nodes[0];
  const gone: Gone | undefined =
    root?.state === 'removed' ? 'removed' : root?.state === 'historical' ? 'replaced' : undefined;
  const home = root?.resource.pluginID;
  const homeConnection = root?.resource.route.connection;
  const kindOf = kindNamesOf(answer, names, others);
  const kindName = (type: string): string => names.get(type) ?? type;
  const missing = unobservedSet(coverage.unobserved);
  const order = rowOrder(nodes, kindOf, called);
  const { groups: collected, owners, stubs: stubbed } = collect(answer.edges, nodes);
  const { marks: indexing, relistable, attention } = indexingOf(coverage, isAsOf);
  const everyLive =
    collected.size > 0 &&
    [...collected.values()].every(({ far }) => [...far.values()].every((held) => !held.recorded));
  const related = new Set<string>();
  const listed = new Map<string, Set<string>>();
  const groups = [...collected.entries()]
    .map(([id, { type, reading, far }]): Group => {
      const rows = arrange(far, owners, order).map(({ index, depth }): Row => {
        const held = far.get(index)!;
        const node = nodes[index];
        const { address, incarnation } = node.resource.reference;
        const detail = [secondOf(node, called), ...[...held.labels].sort(collator.compare)]
          .filter((part) => part !== '')
          .join(' · ');
        related.add(node.resource.addressKey);
        if (
          held.declared &&
          node.resource.pluginID === home &&
          node.resource.route.connection === homeConnection
        ) {
          const ofKind = listed.get(address.type) ?? new Set();
          listed.set(address.type, ofKind.add(node.resource.addressKey));
        }

        const unchecked = node.unresolved && !held.recorded;
        const base = rowBaseOf(node, kindOf, called, missing.holds(address), unchecked);
        const links = [...held.links.values()]
          .map(({ sinceAt, ...one }): RowLink => ({
            ...one,
            since:
              sinceAt === undefined
                ? undefined
                : { kind: 'age', at: dateFromInstant(sinceAt.toString()).getTime() },
          }))
          .sort((a, b) => collator.compare(a.kind, b.kind) || collator.compare(a.rule, b.rule));
        return {
          ...base,
          nodeIndex: index,
          key: `${id}\u0000${node.resource.addressKey}\u0000${incarnation ?? ''}`,
          depth: Math.min(depth, MOST_DEPTH),
          detail: detail === '' ? undefined : { kind: 'text', text: detail },
          since:
            held.since === undefined
              ? undefined
              : { kind: 'age', at: dateFromInstant(held.since.toString()).getTime() },
          live: held.live && !everyLive,
          links,
          probable:
            !held.declared && links.length > 0 && links.every((one) => one.strength === 'weak'),
          acts:
            !base.removed &&
            node.state !== 'historical' &&
            links.every((one) => !one.conflict) &&
            (links.some((one) => one.strength === 'strong') ||
              (held.declared && incarnation !== undefined)),
        };
      });
      return {
        id,
        type,
        reading,
        label: relationshipName(type, reading),
        count: rows.length,
        rows,
      };
    })
    .sort(
      (a, b) =>
        rankOf(a.type) - rankOf(b.type) ||
        collator.compare(a.type, b.type) ||
        READINGS.indexOf(a.reading) - READINGS.indexOf(b.reading),
    );

  const unread = coverage.unread ?? [];
  const named = new Set(unread.map(({ type }) => type));
  const notRead = [
    ...unread.map(({ type, reason }): NotRead => ({
      key: `${reason}\u0000${type}`,
      name: kindName(type),
      reason,
    })),
    ...[...new Set(coverage.unobserved.map(({ type }) => type))]
      .filter((type) => !named.has(type))
      .map((type): NotRead => ({
        key: `unobserved\u0000${type}`,
        name: kindName(type),
        reason: 'unobserved',
      })),
  ].sort(
    (a, b) =>
      NOT_READ_ORDER.indexOf(a.reason) - NOT_READ_ORDER.indexOf(b.reason) ||
      collator.compare(a.name, b.name),
  );

  const reasons = new Map<GraphSkipReason, number>();
  for (const { reason } of coverage.skipped) {
    reasons.set(reason, (reasons.get(reason) ?? 0) + 1);
  }

  const cut = truncation.truncated ? truncation.causes.filter((cause) => cause !== 'depth') : [];
  const skipped = [...reasons].map(([reason, connections]): Skipped => ({ reason, connections }));
  const partial = coverage.partial && notRead.length === 0;
  const stubs = stubRowsOf(stubbed, stubNamesOf(nodes, answer.edges), kindOf);
  const unmatched = (coverage.dangling ?? []).reduce((sum, { count }) => sum + count, 0);
  return {
    groups,
    count: related.size,
    cut,
    shown: [...listed].map(([type, { size }]): ShownKind => ({ type, count: size })),
    live: everyLive,
    notRead,
    notReadAtLeast: coverage.unobservedTotal > coverage.unobserved.length,
    partial,
    skipped,
    stubs,
    indexing,
    relistable,
    unmatched,
    gone,
    // A type whose keys are not all listed, or whose list is older than the host trusts, may have links that are not listed, and what stands behind a stub is not counted: the counts are at least what is shown.
    exact:
      cut.length === 0 &&
      notRead.length === 0 &&
      skipped.length === 0 &&
      !partial &&
      !attention &&
      stubs.length === 0,
    visible:
      groups.length > 0 ||
      stubs.length > 0 ||
      notRead.length > 0 ||
      cut.length > 0 ||
      skipped.length > 0 ||
      partial ||
      gone !== undefined ||
      attention ||
      unmatched > 0,
  };
}

/** A kind that a cut answer does not list whole: how many there are by the host's count, and how many are listed. */
export type LeftOut = {
  readonly type: string;
  readonly name: string;
  readonly total: number;
  readonly atLeast: boolean;
  readonly shown: number;
};

/**
 * What a cut answer leaves out, by the host's count of the first step: each kind of which it counts more than are listed, the largest gap first. Undefined when that is not known: the host counted nothing, or no kind explains
 * the cut (links that keys make are in no count).
 */
export function leftOutOf(
  shown: readonly ShownKind[],
  counts: GraphCounts | undefined,
  names: KindNames,
  walk?: Pick<GraphWalk, 'up' | 'down'>,
): readonly LeftOut[] | undefined {
  if (counts?.total === undefined) {
    return undefined;
  }

  // The count is divided by relationship, direction and type, and each resource is in one part: the parts of a type add up to its resources.
  const totals = new Map<string, { total: number; atLeast: boolean }>();
  for (const { type, count, direction } of counts.byRelationship) {
    // The host counts both ways, whatever was walked: what was not asked for is not left out.
    if (walk?.[direction] === 0) {
      continue;
    }

    const held = totals.get(type);
    totals.set(type, {
      total: (held?.total ?? 0) + count.n,
      atLeast: held?.atLeast === true || count.atLeast,
    });
  }

  const listed = new Map(shown.map(({ type, count }) => [type, count]));
  const out = [...totals]
    .map(([type, { total, atLeast }]): LeftOut => ({
      type,
      name: names.get(type) ?? type,
      total,
      atLeast,
      shown: listed.get(type) ?? 0,
    }))
    .filter((kind) => kind.total > kind.shown)
    .sort((a, b) => b.total - b.shown - (a.total - a.shown) || collator.compare(a.name, b.name));
  return out.length === 0 ? undefined : out;
}
