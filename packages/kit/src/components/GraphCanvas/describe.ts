import type { GraphLayout } from './layout';
import { hiddenOf } from './layout';
import { compare, type GraphModel } from './model';
import type { CanvasEdge, GraphKind, CanvasNode, GraphSlot } from './types';
import { lowerFirst, WORDS, type Words } from './words';

// The graph as text: one row for each node, in reading order, with what it is connected to. The list view draws these rows as a table, and a screen reader hears them one at a time as the keyboard moves between nodes, so the three
// say the same, because they are made here, once, from the same model and layout.

export type GraphConnectionRow = {
  readonly edge: CanvasEdge;
  /** `out` when the row's node is where the connection starts, `in` when it is where it ends. */
  readonly direction: 'out' | 'in';
  readonly other: CanvasNode;
  /** The connection read from this end, with the other end's kind and name. A flow list also says the strength, state, comparison mark and how many share a merged line. */
  readonly text: string;
};

export type GraphRow = {
  readonly node: CanvasNode;
  readonly centre: boolean;
  /** The kind's name, or the kind's key when the caller named no such kind. */
  readonly kind: string;
  /** The caller's `stateLabel`, else the part's words for the state and activity. */
  readonly state: string;
  /** The words of a mark of a comparison, if the node has one. */
  readonly mark: string | undefined;
  readonly hidden: number;
  /** The words of the pills that say this node has no connections on one side ("No dependants"). */
  readonly slots: readonly string[];
  /** `flow` only: the labels of the node's groups, outermost first ("prod-main / zone-1a"). */
  readonly group?: string | undefined;
  /** `flow` only: the original node's parents, lane and boundaries in words. */
  readonly context?: string | undefined;
  /** `flow` only: how the drawing represents this node, separate from the node's own state. */
  readonly reduction?: string | undefined;
  /** `flow` only: this original or the card that holds it is waiting for space in the drawing. */
  readonly waiting?: boolean | undefined;
  readonly connections: readonly GraphConnectionRow[];
};

/** The name of a node's kind in words. */
export function kindLabel(kinds: Readonly<Record<string, GraphKind>>, node: CanvasNode): string {
  return kinds[node.kind]?.label ?? node.kind;
}

/** A caller's label already says what is happening. Without it, a verdict must not hide that the node was last seen or removed. */
function stateLabel(node: CanvasNode, words: Pick<Words, 'state' | 'activity'>): string | undefined {
  if (node.stateLabel !== undefined && node.stateLabel !== '') {
    return node.stateLabel;
  }

  if (node.activity === undefined) {
    return undefined;
  }

  const activity = words.activity[node.activity];
  return node.state === 'present' ? activity : `${words.state[node.state]} · ${activity}`;
}

/** What follows a node's name in a sentence about its state, or nothing for a node that exists with no word of its own: ", removed Dec 4". */
function stateSuffix(node: CanvasNode, words: Words): string | undefined {
  const label = stateLabel(node, words);
  if (label !== undefined) {
    return lowerFirst(label);
  }

  return node.state === 'present' || node.state === 'group' ? undefined : lowerFirst(words.state[node.state]);
}

export type RowPosition = Pick<GraphRow, 'centre' | 'group' | 'context' | 'reduction' | 'waiting'> & { readonly id: string };

type FlowText = {
  readonly order: readonly RowPosition[];
  /** Original edge id to the size of its merged line. Single lines have no entry. */
  readonly bundleSizes: ReadonlyMap<string, number>;
};

/** One row for each node, in reading order. Each node's connections are by the reading order of the other end, those that start at the node before those that end at it, then by id. */
export function buildRows(model: GraphModel, layout: GraphLayout | undefined, kinds: Readonly<Record<string, GraphKind>>, slots: readonly GraphSlot[] = [], flow?: FlowText): GraphRow[] {
  // An oversized graph has no layout. The model already has a stable reading order for rings.
  const order: ReadonlyArray<Partial<RowPosition> & { readonly id: string }> = flow?.order ?? layout?.nodes ?? model.nodes;
  const position = new Map<string, number>();
  for (const [index, node] of order.entries()) {
    position.set(node.id, index);
  }

  const isFlow = flow !== undefined || layout?.groups !== undefined;
  // Keyboard connections need a placed destination. The expanded list includes waiting originals at both ends.
  const placedOnly = flow === undefined && order.length < model.nodes.length;
  const notes = new Map<string, string[]>();
  for (const slot of slots) {
    const labels = notes.get(slot.nodeId);
    if (labels === undefined) {
      notes.set(slot.nodeId, [slot.label]);
    } else {
      labels.push(slot.label);
    }
  }

  const rows: GraphRow[] = [];
  for (const placed of order) {
    const node = model.byId.get(placed.id);
    if (node === undefined) {
      continue;
    }

    const connections: GraphConnectionRow[] = [];
    for (const [edges, direction] of [[model.outgoing.get(node.id) ?? [], 'out'], [model.incoming.get(node.id) ?? [], 'in']] as const) {
      for (const edge of edges) {
        const other = model.byId.get(direction === 'out' ? edge.to : edge.from);
        if (other !== undefined && (!placedOnly || position.has(other.id))) {
          const weak = edge.strength === 'weak';
          let text = WORDS.connection(edge.label, direction, `${kindLabel(kinds, other)} ${other.label}`, edge.directed !== false, weak);
          if (isFlow) {
            if (!weak && flow !== undefined) {
              text += ', strong';
            }

            if (edge.state !== 'present') {
              text += `, ${lowerFirst(WORDS.state[edge.state])}`;
            }

            if (edge.mark !== undefined) {
              text += `, marked ${lowerFirst(WORDS.mark[edge.mark])}`;
            }

            const count = flow?.bundleSizes.get(edge.id);
            if (count !== undefined) {
              text += `, one of ${String(count)} merged`;
            }
          }

          connections.push({ edge, direction, other, text });
        }
      }
    }

    connections.sort((a, b) => (position.get(a.other.id) ?? 0) - (position.get(b.other.id) ?? 0) || (a.direction === b.direction ? 0 : a.direction === 'out' ? -1 : 1) || compare(a.edge.id, b.edge.id));
    rows.push({
      node,
      centre: placed.centre ?? node === model.centre,
      kind: kindLabel(kinds, node),
      state: stateLabel(node, WORDS) ?? WORDS.state[node.state],
      mark: node.mark === undefined ? undefined : WORDS.mark[node.mark],
      hidden: hiddenOf(node),
      slots: notes.get(node.id) ?? [],
      group: placed.group ?? layout?.groupPaths?.get(node.id)?.join(' / '),
      ...(flow === undefined ? undefined : { context: placed.context, reduction: placed.reduction, waiting: placed.waiting }),
      connections,
    });
  }

  return rows;
}

/**
 * What a screen reader hears when the keyboard reaches a node, as sentences: the kind and name, that it is the centre, its state if it has one, its mark; that a removed node has nothing to open; each connection with the state of the
 * node at its other end; how many connections are left out; and that it is selected. "Application checkout-api, centre. Owns Release …-7f5b9c6d4. Uses Settings checkout-api-config, last seen Dec 2, 18:12. Selected."
 */
export function describeRow(row: GraphRow, words: Words, selected: boolean): string {
  const { node } = row;
  const head = [`${row.kind} ${node.label}`];
  if (row.group !== undefined) {
    head.push(`in ${row.group}`);
  }

  if (row.centre) {
    head.push(words.centre);
  }

  const own = stateSuffix(node, words);
  if (own !== undefined) {
    head.push(own);
  }

  if (row.mark !== undefined) {
    head.push(lowerFirst(row.mark));
  }

  const sentences = [head.join(', ')];
  if (row.waiting) {
    sentences.push(words.listWaiting);
  }

  if (row.reduction !== undefined) {
    sentences.push(row.reduction);
  }

  if (row.context !== undefined) {
    sentences.push(row.context);
  }

  if (node.state === 'removed') {
    sentences.push(words.noLive(row.kind));
  }

  for (const connection of row.connections) {
    const theirs = stateSuffix(connection.other, words);
    sentences.push(theirs === undefined ? connection.text : `${connection.text}, ${theirs}`);
  }

  sentences.push(...row.slots);

  if (row.hidden > 0) {
    sentences.push(words.more(row.hidden));
  }

  if (selected) {
    sentences.push(words.selected);
  }

  return sentences.map((sentence) => (/[.!?]$/.test(sentence) ? sentence : `${sentence}.`)).join(' ');
}

/** What a screen reader hears when the keyboard reaches a connection: it read from the node the keyboard came from ("Owns Release …-7f5b9c6d4"), and that it is selected. */
export function describeConnection(connection: GraphConnectionRow, words: Words, selected: boolean): string {
  return (selected ? [connection.text, words.selected] : [connection.text]).map((sentence) => (/[.!?]$/.test(sentence) ? sentence : `${sentence}.`)).join(' ');
}
