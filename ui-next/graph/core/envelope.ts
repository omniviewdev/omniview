import { instantOf } from '@omniviewdev/kit';
import { isRecord, isStrings } from './wire';

// The envelope a statement answers, read into what the page draws. The host passes it on as it has it, and the seam (`backend/pkg/graphhistory`: "What a statement answers") says what it holds: columns, rows of cells that say their own type, the
// graph of the resources and relationships the rows name, and the meta, which says how far to trust the answer and which instant it is as of. A part that is not what the seam says makes the whole answer unreadable (`undefined`): the page says
// so, and never draws what it could not read as an empty table. A member it does not know is ignored, as the seam says a reader does.

export const ENVELOPE_VERSION = 1;

/**
 * A time of a state that the history noticed only after a gap in what it observed: the state began (or ended) some time after `after`, the start of the gap, and no later than `by`, the instant the history noticed it. Both are microseconds
 * since the epoch.
 */
export type Bound = { readonly end: 'began' | 'ended'; readonly after: string; readonly by: string };

/**
 * A resource the statement's graph holds. `recorded`: the history holds a state of it at the instant of the statement; a resource that only a relationship names is not. `bounds`: the times of that state that are only bounds, none when it
 * was seen to begin, and to end, as it happened.
 */
export type EnvelopeNode = {
  readonly kind: string;
  readonly scope: string;
  readonly name: string;
  readonly recorded: boolean;
  readonly bounds: readonly Bound[];
};

/** A relationship of the statement's graph in the sense it was stored in: it reads from `from` to `to` unless `inverse`. `label` is the declared label, none when empty. `bounds` are as a resource's are. */
export type EnvelopeEdge = {
  readonly type: string;
  readonly label: string;
  readonly inverse: boolean;
  readonly from: EnvelopeEnd;
  readonly to: EnvelopeEnd;
  readonly bounds: readonly Bound[];
};

/** The resource at an end of a relationship: only what names it. */
export type EnvelopeEnd = { readonly kind: string; readonly scope: string; readonly name: string };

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
  | { readonly tag: 'path'; readonly nodes: readonly EnvelopeNode[]; readonly hops: number }
  /** A cell of a tag this version does not know: it is said so, not drawn as empty. */
  | { readonly tag: 'unknown' };

/** The type a column says its cells have. `label` is the one the page reads: a null cell of it is a label the resource does not carry. */
export type Column = { readonly name: string; readonly type: string };

/** What the meta says of how far to trust the answer, and when it is as of. */
export type Meta = {
  /** The instant the answer is as of, as microseconds since the epoch: when `live`, the time of the statement. Empty when the meta gave none. */
  readonly asOf: string;
  readonly live: boolean;
  /** Nothing was cut and nothing was left out for want of an observation. */
  readonly complete: boolean;
  /** The bounds that cut the answer, by name: `depth`, `nodes`, `edges`, `fan_out`, `rows`, `scan` and whatever the history adds. */
  readonly cut: readonly string[];
  /** The statement's own `LIMIT` held rows back: not a bound of the history. */
  readonly limitReached: boolean;
  /** Part of what the statement reads was not observed for some of the time it reads. */
  readonly partial: boolean;
  readonly unobserved: ReadonlyArray<{ readonly kind: string; readonly scope: string }>;
  readonly unobservedTotal: number;
  /** The bound on the rows of the answer that the history applied. */
  readonly maxRows: number | undefined;
  /** Some instant in a cell of a row is only a bound: a cell that is a bare instant cannot carry the mark that a resource and a relationship do, so the answer says it as a whole. */
  readonly boundedInstants: boolean;
};

export type Envelope = {
  readonly columns: readonly Column[];
  readonly rows: ReadonlyArray<readonly Cell[]>;
  readonly meta: Meta;
  /** How many rows hold a resource or a relationship (in a cell, a list, a map or a path) that has a time that is only a bound. */
  readonly boundedRows: number;
};

const TIME = /^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2})(?:\.(\d{1,9}))?Z$/u;

/** An instant of the wire (`2026-11-17T02:14:00.000000Z`, in UTC) as microseconds since the epoch, or `undefined` for text that is not one. */
export function instantOfWire(text: string): string | undefined {
  const match = TIME.exec(text);
  const millis = match?.[1] === undefined ? Number.NaN : Date.parse(`${match[1]}Z`);
  if (match === null || Number.isNaN(millis)) {
    return undefined;
  }

  return instantOf(BigInt(millis) * 1000n + BigInt((match[2] ?? '').padEnd(6, '0').slice(0, 6)));
}

function metaOf(held: unknown): Meta | undefined {
  if (!isRecord(held)) {
    return undefined;
  }

  const asOf = typeof held.as_of === 'string' ? (instantOfWire(held.as_of) ?? '') : '';
  const cut = isStrings(held.truncated) ? held.truncated : [];
  const unobserved = (Array.isArray(held.unobserved) ? held.unobserved : []).filter(isRecord).map((one) => ({ kind: typeof one.kind === 'string' ? one.kind : '', scope: typeof one.scope === 'string' ? one.scope : '' }));
  const partial = held.partial === true;
  const budgets = isRecord(held.budgets) ? held.budgets : {};
  return {
    asOf,
    live: held.live === true,
    // Never more than what the other members say: an answer that names a cut or an unobserved population is not complete, whatever `complete` says.
    complete: held.complete === true && cut.length === 0 && !partial && unobserved.length === 0,
    cut,
    limitReached: held.limit_reached === true,
    partial,
    unobserved,
    unobservedTotal: typeof held.unobserved_total === 'number' ? held.unobserved_total : unobserved.length,
    maxRows: typeof budgets.max_rows === 'number' ? budgets.max_rows : undefined,
    boundedInstants: held.bounded_instants === true,
  };
}

const endOf = (held: unknown): EnvelopeEnd | undefined => {
  if (!isRecord(held) || typeof held.kind !== 'string' || typeof held.name !== 'string') {
    return undefined;
  }

  return { kind: held.kind, scope: typeof held.scope === 'string' ? held.scope : '', name: held.name };
};

/**
 * The times of a node or an edge that the history noticed only after a gap (`valid_from_gap`, `valid_to_gap`), none when it saw them as they happened. A gap that does not qualify an instant the member gives, that is not an instant, or that starts
 * after the instant it qualifies is not what the seam says: `undefined`, and the whole answer is unreadable, as for any other part that is not.
 */
function boundsOf(held: Record<string, unknown>): Bound[] | undefined {
  const bounds: Bound[] = [];
  for (const [end, at, gap] of [['began', 'valid_from', 'valid_from_gap'], ['ended', 'valid_to', 'valid_to_gap']] as const) {
    const gapped = held[gap];
    if (gapped === undefined || gapped === null) {
      continue;
    }

    const instant = held[at];
    const by = typeof instant === 'string' ? instantOfWire(instant) : undefined;
    const after = typeof gapped === 'string' ? instantOfWire(gapped) : undefined;
    if (by === undefined || after === undefined || BigInt(after) > BigInt(by)) {
      return undefined;
    }

    bounds.push({ end, after, by });
  }

  return bounds;
}

const nodeOf = (held: unknown): EnvelopeNode | undefined => {
  const ref = isRecord(held) ? endOf(held.ref) : undefined;
  const bounds = isRecord(held) ? boundsOf(held) : undefined;
  return ref === undefined || bounds === undefined || !isRecord(held) ? undefined : { ...ref, recorded: typeof held.valid_from === 'string' && held.valid_from !== '', bounds };
};

const edgeOf = (held: unknown): EnvelopeEdge | undefined => {
  if (!isRecord(held) || typeof held.type !== 'string') {
    return undefined;
  }

  const from = endOf(held.src_ref);
  const to = endOf(held.dst_ref);
  const bounds = boundsOf(held);
  return from === undefined || to === undefined || bounds === undefined ? undefined : { type: held.type, label: typeof held.label === 'string' ? held.label : '', inverse: held.inverse === true, from, to, bounds };
};

/** The members of a list that all read, or `undefined` when one does not. */
function allOf<Item>(held: unknown, read: (member: unknown) => Item | undefined): Item[] | undefined {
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
const intText = (value: unknown): string | undefined => (typeof value === 'number' && Number.isInteger(value) ? String(value) : typeof value === 'string' && /^-?\d+$/u.test(value) ? value : undefined);

/**
 * One cell: null, or an object with one member whose name says the type. A position in the nodes or the edges of the graph that the graph does not have, a value that is not of the type its tag says, or a cell that is not one member make the cell
 * unreadable (`undefined`); a tag this version does not know is `unknown`, which the page says.
 */
function cellOf(held: unknown, nodes: readonly EnvelopeNode[], edges: readonly EnvelopeEdge[]): Cell | undefined {
  if (held === null) {
    return NULL;
  }

  if (!isRecord(held)) {
    return undefined;
  }

  const members = Object.entries(held);
  const [tag, value] = members[0] ?? ['', undefined];
  if (members.length !== 1) {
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
      return typeof value === 'number' || typeof value === 'string' ? { tag, text: String(value) } : undefined;
    case 'bool':
      return typeof value === 'boolean' ? { tag, value } : undefined;
    case 'time': {
      const instant = typeof value === 'string' ? instantOfWire(value) : undefined;
      return instant === undefined ? undefined : { tag, instant };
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
      const node = typeof value === 'number' ? nodes[value] : undefined;
      return node === undefined ? undefined : { tag, node };
    }

    case 'edge': {
      const edge = typeof value === 'number' ? edges[value] : undefined;
      return edge === undefined ? undefined : { tag, edge };
    }

    case 'path': {
      const path = isRecord(value) ? value : undefined;
      const on = allOf(path?.nodes, (member) => (typeof member === 'number' ? nodes[member] : undefined));
      return on === undefined || !Array.isArray(path?.edges) ? undefined : { tag, nodes: on, hops: path.edges.length };
    }

    default:
      return UNKNOWN;
  }
}

/** How many of the resources and relationships a cell holds (itself, the members of a list or a map, the resources of a path) have a time that is only a bound. */
export function boundsIn(cell: Cell): number {
  switch (cell.tag) {
    case 'node':
      return cell.node.bounds.length > 0 ? 1 : 0;
    case 'edge':
      return cell.edge.bounds.length > 0 ? 1 : 0;
    case 'path':
      return cell.nodes.filter((node) => node.bounds.length > 0).length;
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

/** The envelope the host passed on, as the page draws it, or `undefined` when it is not what the seam describes. */
export function readEnvelope(held: unknown): Envelope | undefined {
  if (!isRecord(held) || !isRecord(held.graph)) {
    return undefined;
  }

  const columns = allOf(held.columns, (column) => (isRecord(column) && typeof column.name === 'string' && typeof column.type === 'string' ? { name: column.name, type: column.type } : undefined));
  const nodes = allOf(held.graph.nodes, nodeOf);
  const edges = allOf(held.graph.edges, edgeOf);
  const meta = metaOf(held.meta);
  if (columns === undefined || nodes === undefined || edges === undefined || meta === undefined) {
    return undefined;
  }

  const rows = allOf(held.rows, (row) => (Array.isArray(row) && row.length === columns.length ? allOf(row, (cell) => cellOf(cell, nodes, edges)) : undefined));
  return rows === undefined ? undefined : { columns, rows, meta, boundedRows: rows.filter((row) => row.some((cell) => boundsIn(cell) > 0)).length };
}
