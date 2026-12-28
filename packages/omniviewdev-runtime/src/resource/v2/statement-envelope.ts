import type { GraphResource, GraphSense } from './graph-history';

// The envelope that the host answers a statement with, version 3, read into what a window draws. The hub writes it in its own terms (`backend/pkg/graphquery`: `Envelope`, which `ReadEnvelope` reads in Go, over the
// same golden files): the resources of the graph are the hub's, with the plugin, the route, the reference and the address key a window opens or acts on one with; a relationship reads from its `source` to its
// `target` in the sense of its type, whichever end holds it; an instant is the hub's (microseconds since the epoch, in text); a population names its connection. The cells of the rows are the history's own, and say their own type. A part that
// is not what the hub writes makes the whole answer unreadable (`undefined`): the window says so, and never draws what it could not read as an empty table. A member it does not know is ignored.

/** The version of the envelope that this parser reads, which the host says in the answer and in the envelope itself. */
export const ENVELOPE_VERSION = 3;

/**
 * A time of a state that the history noticed only after a gap in what it observed: the state began (or ended) some time after `after`, the start of the gap, and no later than `by`, the instant the history noticed it. Both are microseconds
 * since the epoch.
 */
export type Bound = {
  readonly end: 'began' | 'ended';
  readonly after: string;
  readonly by: string;
};

/**
 * A resource of the statement's graph. `resource` is what the host names it with: open it, link to it and act on it by that, as for the resource of any other read. `unresolved`: the history holds no state of it at the instant of the statement, and a
 * relationship names it. `bounds`: the times of that state that are only bounds, none when it was seen to begin, and to end, as it happened.
 */
export type EnvelopeNode = {
  readonly resource: GraphResource;
  /** The instant the state began, and the instant it ended (empty while it is current). Microseconds since the epoch. */
  readonly from: string;
  readonly to: string;
  readonly unresolved: boolean;
  readonly bounds: readonly Bound[];
};

/**
 * A relationship of the statement's graph. It reads from `source` to `target` in the sense its type has: for a relationship that reads from the owner to the owned, the owner is `source`, whichever end holds it. `sense` is the sense the history stored it in:
 * the one the words of its `label` are written in (the label is in the words of the resource that holds it, which is `target` for `inverse`). What the hub says of a relationship that keys made (`origin`, `via`), and of a node (its labels and its
 * attributes), and the cuts of the meta, are left out: a window draws none of them, and `ReadEnvelope` in Go reads them.
 */
export type EnvelopeEdge = {
  readonly type: string;
  readonly label: string;
  readonly sense: GraphSense;
  readonly source: EnvelopeNode;
  readonly target: EnvelopeNode;
  /** The instant the relationship began, and the instant it ended (empty while it is current). Microseconds since the epoch. */
  readonly from: string;
  readonly to: string;
  readonly bounds: readonly Bound[];
};

export type Cell =
  | { readonly tag: 'null' }
  | { readonly tag: 'string'; readonly text: string }
  /** `text` is decimal: a whole number above 2^53-1 comes as text, and stays text. */
  | { readonly tag: 'int'; readonly text: string }
  | { readonly tag: 'float'; readonly text: string }
  | { readonly tag: 'bool'; readonly value: boolean }
  /** `instant`: microseconds since the epoch, as the page writes an instant everywhere. */
  | { readonly tag: 'time'; readonly instant: string }
  /** A label the history records by its key alone: it is carried, and its value is not recorded. */
  | { readonly tag: 'withheld' }
  | { readonly tag: 'json'; readonly text: string }
  | { readonly tag: 'list'; readonly items: readonly Cell[] }
  | { readonly tag: 'map'; readonly entries: ReadonlyArray<readonly [string, Cell]> }
  | { readonly tag: 'node'; readonly node: EnvelopeNode }
  | { readonly tag: 'edge'; readonly edge: EnvelopeEdge }
  | {
      readonly tag: 'path';
      readonly nodes: readonly EnvelopeNode[];
      readonly edges: readonly EnvelopeEdge[];
      readonly hops: number;
    }
  /** A cell of a tag this version does not know: it is said so, not drawn as empty. */
  | { readonly tag: 'unknown' };

/** The type a column says its cells have. `label` is the one a window reads: a null cell of it is a label the resource does not carry. */
export type Column = { readonly name: string; readonly type: string };

/** A population that was not observed: the connection that observes it, its type, and its scope. */
export type EnvelopePopulation = {
  readonly connection: string;
  readonly type: string;
  readonly scope: string;
};

/** What the meta says of how far to trust the answer, and when it is as of. */
export type Meta = {
  /** The instant the answer is as of, as microseconds since the epoch: when `live`, the time of the statement. Empty when the meta gave none. */
  readonly asOf: string;
  readonly live: boolean;
  /** Nothing was cut and nothing was left out for want of an observation. */
  readonly complete: boolean;
  /** The bounds that cut the answer, by name: `depth`, `nodes`, `edges`, `fanOut`, `rows`, `scan` and whatever the history adds. */
  readonly truncated: readonly string[];
  /** The statement's own `LIMIT` held rows back: not a bound of the history. */
  readonly limitReached: boolean;
  /** Part of what the statement reads was not observed for some of the time it reads. */
  readonly partial: boolean;
  readonly unobserved: readonly EnvelopePopulation[];
  readonly unobservedTotal: number;
  /** The bound on the rows of the answer that the history applied, none when it did not say. */
  readonly maxRows: number | undefined;
  /** Some instant in a cell of a row is only a bound: a cell that is a bare instant cannot carry the mark that a resource and a relationship do, so the answer says it as a whole. */
  readonly boundedInstants: boolean;
};

export type Envelope = {
  readonly columns: readonly Column[];
  readonly rows: ReadonlyArray<readonly Cell[]>;
  readonly nodes: readonly EnvelopeNode[];
  readonly edges: readonly EnvelopeEdge[];
  readonly meta: Meta;
  /** How many rows hold a resource or a relationship (in a cell, a list, a map or a path) that has a time that is only a bound. */
  readonly boundedRows: number;
};

const isRecord = (value: unknown): value is Readonly<Record<string, unknown>> =>
  typeof value === 'object' && value !== null && !Array.isArray(value);

const isStrings = (value: unknown): value is string[] =>
  Array.isArray(value) && value.every((item) => typeof item === 'string');

const TIME = /^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2})(?:\.(\d{1,9}))?Z$/u;

/** An instant of the history's own writing (`2026-11-17T02:14:00.000000Z`, in UTC) as microseconds since the epoch, or `undefined` for text that is not one. It is the form of a cell of a time, and of an instant that a statement says. */
export function instantOfWire(text: string): string | undefined {
  const match = TIME.exec(text);
  const millis = match?.[1] === undefined ? Number.NaN : Date.parse(`${match[1]}Z`);
  if (
    match === null ||
    Number.isNaN(millis) ||
    new Date(millis).toISOString().slice(0, 19) !== match[1]
  ) {
    return undefined;
  }

  return (BigInt(millis) * 1000n + BigInt((match[2] ?? '').padEnd(6, '0').slice(0, 6))).toString();
}

const INSTANT = /^[1-9]\d{0,18}$/u;

/** An instant of the hub: microseconds since the epoch in text, or empty for none. `undefined` for anything else. */
const instantOf = (value: unknown): string | undefined =>
  typeof value === 'string' &&
  (value === '' || (INSTANT.test(value) && BigInt(value) <= 9223372036854775807n))
    ? value
    : undefined;

const isCount = (value: unknown): value is number =>
  typeof value === 'number' && Number.isSafeInteger(value) && value >= 0;

function metaOf(held: unknown): Meta | undefined {
  if (!isRecord(held)) {
    return undefined;
  }

  const asOf = instantOf(held.asOf);
  const populations = allOf(held.unobserved, (one) =>
    isRecord(one) &&
    typeof one.connection === 'string' &&
    one.connection !== '' &&
    typeof one.type === 'string' &&
    one.type !== '' &&
    typeof one.scope === 'string'
      ? { connection: one.connection, type: one.type, scope: one.scope }
      : undefined,
  );
  if (
    asOf === undefined ||
    populations === undefined ||
    !isStrings(held.truncated) ||
    !isCount(held.unobservedTotal) ||
    held.unobservedTotal < populations.length ||
    !isCount(held.maxRows)
  ) {
    return undefined;
  }

  if (
    typeof held.partial !== 'boolean' ||
    typeof held.live !== 'boolean' ||
    typeof held.complete !== 'boolean' ||
    typeof held.limitReached !== 'boolean' ||
    typeof held.boundedInstants !== 'boolean'
  ) {
    return undefined;
  }

  if (
    !Array.isArray(held.cuts) ||
    !held.cuts.every(
      (cut) =>
        isRecord(cut) &&
        typeof cut.op === 'string' &&
        isStrings(cut.causes) &&
        (cut.effect === 'bound' || cut.effect === 'incomplete'),
    )
  ) {
    return undefined;
  }

  const { partial } = held;
  return {
    asOf,
    live: held.live,
    // Never more than what the other members say: an answer that names a cut or an unobserved population is not complete, whatever `complete` says.
    complete:
      held.complete &&
      held.truncated.length === 0 &&
      held.cuts.length === 0 &&
      !partial &&
      held.unobservedTotal === 0,
    truncated: held.truncated,
    limitReached: held.limitReached,
    partial,
    unobserved: populations,
    unobservedTotal: held.unobservedTotal,
    maxRows: held.maxRows > 0 ? held.maxRows : undefined,
    boundedInstants: held.boundedInstants,
  };
}

/**
 * The times of a node or an edge that the history noticed only after a gap (`fromGap`, `toGap`), none when it saw them as they happened. A gap that does not qualify an instant the member gives, or that starts after the instant it qualifies, is not what
 * the hub writes: `undefined`, and the whole answer is unreadable, as for any other part that is not.
 */
function boundsOf(held: Readonly<Record<string, unknown>>): Bound[] | undefined {
  const bounds: Bound[] = [];
  for (const [end, at, gap] of [
    ['began', 'from', 'fromGap'],
    ['ended', 'to', 'toGap'],
  ] as const) {
    const after = instantOf(held[gap]);
    const by = instantOf(held[at]);
    if (
      after === undefined ||
      by === undefined ||
      (after !== '' && (by === '' || BigInt(after) > BigInt(by)))
    ) {
      return undefined;
    }

    if (after !== '') {
      bounds.push({ end, after, by });
    }
  }

  return bounds;
}

/** The resource the host names, as the hub writes it: the plugin, the route, the reference of the resource (its address and, when the history recorded one, its incarnation) and the key of the address. */
function resourceOf(held: unknown): GraphResource | undefined {
  if (
    !isRecord(held) ||
    typeof held.pluginID !== 'string' ||
    typeof held.addressKey !== 'string' ||
    !isRecord(held.route) ||
    typeof held.route.connection !== 'string' ||
    !isRecord(held.reference) ||
    !isRecord(held.reference.address)
  ) {
    return undefined;
  }

  if (
    held.pluginID === '' ||
    held.route.connection === '' ||
    held.addressKey === '' ||
    (held.reference.incarnation !== undefined && typeof held.reference.incarnation !== 'string')
  ) {
    return undefined;
  }

  const { address } = held.reference;
  const scope = allOf(address.scope, (entry) =>
    isRecord(entry) && typeof entry.dimension === 'string' && typeof entry.value === 'string'
      ? { dimension: entry.dimension, value: entry.value }
      : undefined,
  );
  if (
    typeof address.provider !== 'string' ||
    address.provider === '' ||
    typeof address.authority !== 'string' ||
    address.authority === '' ||
    typeof address.type !== 'string' ||
    address.type === '' ||
    typeof address.id !== 'string' ||
    address.id === '' ||
    scope === undefined
  ) {
    return undefined;
  }

  const { incarnation } = held.reference;
  return {
    pluginID: held.pluginID,
    route: { connection: held.route.connection },
    reference: {
      address: {
        provider: address.provider,
        authority: address.authority,
        type: address.type,
        scope,
        id: address.id,
      },
      ...(typeof incarnation === 'string' ? { incarnation } : {}),
    },
    addressKey: held.addressKey,
  };
}

function nodeOf(held: unknown): EnvelopeNode | undefined {
  if (!isRecord(held)) {
    return undefined;
  }

  if (
    !isRecord(held.labels) ||
    !Object.values(held.labels).every((value) => typeof value === 'string') ||
    !isStrings(held.withheldLabels) ||
    (held.attributes !== null && !isRecord(held.attributes))
  ) {
    return undefined;
  }

  const resource = resourceOf(held.resource);
  const bounds = boundsOf(held);
  const [from, to] = [instantOf(held.from), instantOf(held.to)];
  if (
    resource === undefined ||
    bounds === undefined ||
    from === undefined ||
    to === undefined ||
    typeof held.unresolved !== 'boolean'
  ) {
    return undefined;
  }

  return { resource, from, to, unresolved: held.unresolved, bounds };
}

const SENSES: readonly GraphSense[] = ['forward', 'inverse', 'symmetric'];

function edgeOf(held: unknown, nodes: readonly EnvelopeNode[]): EnvelopeEdge | undefined {
  if (
    !isRecord(held) ||
    typeof held.type !== 'string' ||
    held.type === '' ||
    typeof held.label !== 'string' ||
    !isCount(held.source) ||
    !isCount(held.target)
  ) {
    return undefined;
  }

  if (
    held.origin === 'keys'
      ? !isRecord(held.via)
      : held.origin !== 'stored' || held.via !== undefined
  ) {
    return undefined;
  }

  const [source, target] = [nodes[held.source], nodes[held.target]];
  const [from, to] = [instantOf(held.from), instantOf(held.to)];
  const bounds = boundsOf(held);
  const sense = SENSES.find((one) => one === held.sense);
  if (
    source === undefined ||
    target === undefined ||
    from === undefined ||
    to === undefined ||
    bounds === undefined ||
    sense === undefined
  ) {
    return undefined;
  }

  return { type: held.type, label: held.label, sense, source, target, from, to, bounds };
}

/** The members of a list that all read, or `undefined` when one does not. */
function allOf<Item>(
  held: unknown,
  read: (member: unknown) => Item | undefined,
): Item[] | undefined {
  if (!Array.isArray(held)) {
    return undefined;
  }

  const items: Item[] = [];
  for (const member of held) {
    const item = read(member);
    if (item === undefined) {
      return undefined;
    }

    items.push(item);
  }

  return items;
}

const NULL: Cell = Object.freeze({ tag: 'null' });
const WITHHELD: Cell = Object.freeze({ tag: 'withheld' });
const UNKNOWN: Cell = Object.freeze({ tag: 'unknown' });

/** The whole-number text of an `int`: a number that is whole, or the decimal text of one that is above 2^53-1. */
const intText = (value: unknown): string | undefined =>
  typeof value === 'number' && Number.isSafeInteger(value)
    ? String(value)
    : typeof value === 'string' && /^-?(?:0|[1-9]\d*)$/u.test(value)
      ? value
      : undefined;

const FLOAT = /^-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[Ee][+-]?\d+)?$/u;

/**
 * One cell: null, or an object with one member whose name says the type. A position in the nodes or the edges of the graph that the graph does not have, a value that is not of the type its tag says, or a cell that is not one member make the cell
 * unreadable (`undefined`); a tag this version does not know is `unknown`, which the window says.
 */
function cellOf(
  held: unknown,
  nodes: readonly EnvelopeNode[],
  edges: readonly EnvelopeEdge[],
): Cell | undefined {
  if (held === null) {
    return NULL;
  }

  if (!isRecord(held)) {
    return undefined;
  }

  const members = Object.entries(held);
  const [tag, value] = members[0] ?? ['', undefined];
  if (members.length !== 1 || tag === '') {
    return undefined;
  }

  switch (tag) {
    case 'string':
      return typeof value === 'string' ? { tag, text: value } : undefined;
    case 'int': {
      const text = intText(value);
      return text === undefined ? undefined : { tag, text };
    }

    case 'float':
      return (typeof value === 'number' || (typeof value === 'string' && FLOAT.test(value))) &&
        Number.isFinite(Number(value))
        ? { tag, text: String(value) }
        : undefined;
    case 'bool':
      return typeof value === 'boolean' ? { tag, value } : undefined;
    case 'time': {
      const instant =
        typeof value === 'string' && /\.\d{6}Z$/u.test(value) ? instantOfWire(value) : undefined;
      return instant === undefined || BigInt(instant) <= 0n ? undefined : { tag, instant };
    }

    case 'withheld':
      return value === true ? WITHHELD : undefined;
    case 'json':
      return { tag, text: JSON.stringify(value) ?? 'null' };
    case 'list': {
      const items = allOf(value, (member) => cellOf(member, nodes, edges));
      return items === undefined ? undefined : { tag, items };
    }

    case 'map': {
      if (!isRecord(value)) {
        return undefined;
      }

      const entries: Array<readonly [string, Cell]> = [];
      for (const [key, member] of Object.entries(value)) {
        const cell = cellOf(member, nodes, edges);
        if (cell === undefined) {
          return undefined;
        }

        entries.push([key, cell]);
      }

      return { tag, entries };
    }

    case 'node': {
      const node = isCount(value) ? nodes[value] : undefined;
      return node === undefined ? undefined : { tag, node };
    }

    case 'edge': {
      const edge = isCount(value) ? edges[value] : undefined;
      return edge === undefined ? undefined : { tag, edge };
    }

    case 'path': {
      if (!isRecord(value) || !Array.isArray(value.edges)) {
        return undefined;
      }

      const on = allOf(value.nodes, (member) => (isCount(member) ? nodes[member] : undefined));
      if (on === undefined || on.length !== value.edges.length + 1) {
        return undefined;
      }

      const across: EnvelopeEdge[] = [];
      for (let i = 0; i < value.edges.length; i++) {
        const position: unknown = value.edges[i];
        const edge = isCount(position) ? edges[position] : undefined;
        if (edge === undefined) {
          return undefined;
        }

        const forward = edge.source === on[i] && edge.target === on[i + 1];
        const reverse = edge.target === on[i] && edge.source === on[i + 1];
        if (!forward && !reverse) {
          return undefined;
        }

        across.push(edge);
      }

      return { tag, nodes: on, edges: across, hops: across.length };
    }

    default:
      return UNKNOWN;
  }
}

/** How many of the resources and relationships a cell holds (itself or in a list, map or path) have a time that is only a bound. */
export function boundsIn(cell: Cell): number {
  switch (cell.tag) {
    case 'node':
      return cell.node.bounds.length > 0 ? 1 : 0;
    case 'edge':
      return cell.edge.bounds.length > 0 ? 1 : 0;
    case 'path':
      return (
        cell.nodes.reduce((sum, node) => sum + Number(node.bounds.length > 0), 0) +
        cell.edges.reduce((sum, edge) => sum + Number(edge.bounds.length > 0), 0)
      );
    case 'list':
      return cell.items.reduce((sum, item) => sum + boundsIn(item), 0);
    case 'map':
      return cell.entries.reduce((sum, [, member]) => sum + boundsIn(member), 0);
    case 'null':
    case 'string':
    case 'int':
    case 'float':
    case 'bool':
    case 'time':
    case 'withheld':
    case 'json':
    case 'unknown':
      return 0;
  }
}

/** The envelope the host passed on, as a window draws it, or `undefined` when it is not what the hub writes. */
export function readEnvelope(held: unknown): Envelope | undefined {
  if (!isRecord(held) || held.version !== ENVELOPE_VERSION || !isRecord(held.graph)) {
    return undefined;
  }

  const columns = allOf(held.columns, (column) =>
    isRecord(column) && typeof column.name === 'string' && typeof column.type === 'string'
      ? { name: column.name, type: column.type }
      : undefined,
  );
  const nodes = allOf(held.graph.nodes, nodeOf);
  const edges =
    nodes === undefined ? undefined : allOf(held.graph.edges, (edge) => edgeOf(edge, nodes));
  const meta = metaOf(held.meta);
  if (columns === undefined || nodes === undefined || edges === undefined || meta === undefined) {
    return undefined;
  }

  const rows = allOf(held.rows, (row) =>
    Array.isArray(row) && row.length === columns.length
      ? allOf(row, (cell) => cellOf(cell, nodes, edges))
      : undefined,
  );
  return rows === undefined
    ? undefined
    : {
        columns,
        rows,
        nodes,
        edges,
        meta,
        boundedRows: rows.filter((row) => row.some((cell) => boundsIn(cell) > 0)).length,
      };
}
