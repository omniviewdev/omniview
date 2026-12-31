import { lineTone } from './lineTone';
import type { BoundaryRun } from './boundaryRuns';
import { restrictedMember, type FrameLabels } from './frameLabels';
import type { GraphLayout } from './layout';
import { hiddenOf } from './layout';
import { compare, type GraphModel } from './model';
import { edgeStatus, nodeStatus, type GraphStatus } from './status';
import type { CanvasEdge, GraphBoundary, GraphKind, CanvasNode, GraphSlot } from './types';
import {
  chipLabel,
  findingsLabel,
  lowerFirst,
  nodeStatusLabel,
  statusFailuresLabel,
  statusRoleLabel,
  statusRollupDescription,
  unsaidReason,
  WORDS,
  type Words,
} from './words';

// The graph as text: one row for each node, in reading order, with what it is connected to. The list view draws these rows as a table, and a screen reader hears them one at a time as the keyboard moves between nodes, so the three
// say the same, because they are made here, once, from the same model and layout.

export type GraphConnectionRow = {
  readonly edge: CanvasEdge;
  /** `out` when the row's node is where the connection starts, `in` when it is where it ends. */
  readonly direction: 'out' | 'in';
  readonly other: CanvasNode;
  /** The connection read from this end, with the other end's kind and name. A flow also says its status and how many connections share its line. */
  readonly text: string;
};

export type GraphRow = {
  readonly node: CanvasNode;
  readonly centre: boolean;
  /** The kind's name, or the kind's key when the caller named no such kind. */
  readonly kind: string;
  /** The caller's `stateLabel`, else the part's words for state and activity, with any current flow status. */
  readonly state: string;
  /** The caller's `reason`, when the state does not already say it. */
  readonly reason?: string | undefined;
  /** The words of a mark of a comparison, if the node has one. */
  readonly mark: string | undefined;
  readonly hidden: number;
  /** The words of the pills that say this node has no connections on one side ("No dependants"). */
  readonly slots: readonly string[];
  /** `flow` only: the labels of the node's groups, outermost first ("prod-main / zone-1a"). */
  readonly group?: string | undefined;
  /** `flow` only: the original node's parents, lane, boundaries and any failures below it in words. */
  readonly context?: string | undefined;
  /** `flow` only: full chip text and notes, then the count and highest severity of findings. */
  readonly details?: readonly string[];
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
function stateLabel(
  node: CanvasNode,
  words: Pick<Words, 'state' | 'activity'>,
): string | undefined {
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

  return node.state === 'present' || node.state === 'group'
    ? undefined
    : lowerFirst(words.state[node.state]);
}

const NO_DETAILS: readonly string[] = [];

type DetailSource = {
  readonly state: CanvasNode['state'];
  readonly chips?: CanvasNode['chips'];
  readonly findings?: CanvasNode['findings'];
};

/** Live detail belongs to a present original, never to a stale node or the card holding its members. */
export function nodeDetails({ state, chips, findings }: DetailSource): readonly string[] {
  if (state !== 'present') {
    return NO_DETAILS;
  }

  const badge = findings !== undefined && findings.count > 0 ? findings : undefined;
  if (chips === undefined || chips.length === 0) {
    return badge === undefined ? NO_DETAILS : [findingsLabel(badge)];
  }

  const details = chips.map(chipLabel);
  if (badge !== undefined) {
    details.push(findingsLabel(badge));
  }

  return details;
}

export type RowPosition = Pick<GraphRow, 'centre' | 'reduction' | 'waiting'> & {
  readonly id: string;
};

type RowLabels = Pick<FrameLabels, 'byId'> & {
  readonly choices: readonly GraphBoundary[];
  /** No drawing at all is different from a drawing with every outline hidden. */
  readonly runs: readonly BoundaryRun[] | undefined;
};

export type RowDecoration = RowLabels & Pick<FrameLabels, 'summaries' | 'summaryPaths'>;

type FlowText = RowLabels & {
  readonly order: readonly RowPosition[];
  /** Original edge id to the size of its merged line. Single lines have no entry. */
  readonly bundleSizes: ReadonlyMap<string, number>;
};

/** Choices are already safe and in id order. Read the full name once, not one shortened tag per run. */
function boundaryNames({ choices, runs }: RowLabels): Map<string, string[]> {
  const parts = new Map<string, number>();
  for (const run of runs ?? []) {
    parts.set(run.id, run.parts);
  }

  const names = new Map<string, string[]>();
  for (const choice of choices) {
    const count = parts.get(choice.id);
    const label =
      count !== undefined
        ? WORDS.boundaryTag(choice.label, count)
        : runs === undefined
          ? choice.label
          : WORDS.hiddenBoundary(choice.label);
    for (const id of choice.memberIds) {
      const labels = names.get(id);
      if (labels === undefined) {
        names.set(id, [label]);
      } else {
        labels.push(label);
      }
    }
  }

  return names;
}

function contextOf(
  model: GraphModel | undefined,
  node: CanvasNode,
  lane: string | undefined,
  boundaries: readonly string[] | undefined,
): string | undefined {
  if (restrictedMember(node)) {
    return undefined;
  }

  // Only the expanded list has the original hierarchy. A drawn summary is not a parent.
  let parents: Set<CanvasNode> | undefined;
  if (model !== undefined) {
    for (const edge of model.incoming.get(node.id) ?? []) {
      if (edge.role === 'hierarchy' && edge.directed !== false && edge.from !== node.id) {
        const parent = model.byId.get(edge.from)!;
        if (!restrictedMember(parent)) {
          parents ??= new Set();
          parents.add(parent);
        }
      }
    }
  }

  if (parents === undefined && lane === undefined && boundaries === undefined) {
    return undefined;
  }

  const parts: string[] = [];
  if (parents !== undefined) {
    parts.push(WORDS.listParents(Array.from(parents, (parent) => parent.label)));
  }

  if (lane !== undefined) {
    parts.push(WORDS.listLane(lane));
  }

  if (boundaries !== undefined) {
    parts.push(WORDS.listBoundaries(boundaries));
  }

  return parts.join(' · ');
}

/** A summary's original label can contain restricted metadata. Replace it for both the spoken row and every incoming or outgoing reference. */
function spokenNodes(model: GraphModel, decoration: RowDecoration | undefined): GraphModel['byId'] {
  let nodes: Map<string, CanvasNode> | undefined;
  if (decoration !== undefined) {
    for (const [id, { label, activity }] of decoration.summaries) {
      const node = model.byId.get(id)!;
      if (node.label !== label || node.activity !== activity) {
        nodes ??= new Map(model.byId);
        nodes.set(id, { ...node, label, activity });
      }
    }
  }

  return nodes ?? model.byId;
}

/** One row for each node, in reading order. Each node's connections are by the reading order of the other end, those that start at the node before those that end at it, then by id. */
export function buildRows(
  model: GraphModel,
  layout: GraphLayout | undefined,
  kinds: Readonly<Record<string, GraphKind>>,
  slots: readonly GraphSlot[] = [],
  flow?: FlowText,
  decoration?: RowDecoration,
  status?: GraphStatus,
): GraphRow[] {
  // An oversized graph has no layout. The model already has a stable reading order for rings.
  const order: ReadonlyArray<Partial<RowPosition> & { readonly id: string }> =
    flow?.order ?? layout?.nodes ?? model.nodes;
  const position = new Map<string, number>();
  for (const [index, node] of order.entries()) {
    position.set(node.id, index);
  }

  const isFlow = flow !== undefined || layout?.groups !== undefined;
  // Keyboard connections need a placed destination. The expanded list includes waiting originals at both ends.
  const placedOnly = flow === undefined && order.length < model.nodes.length;
  const nodes = spokenNodes(model, decoration);
  const details = flow ?? decoration;
  const boundaries =
    details === undefined || details.choices.length === 0 ? undefined : boundaryNames(details);
  // A missing safe breadcrumb is intentional. Never fill it from a folded or unredacted layout path.
  const paths =
    details === undefined && layout?.groupPaths !== undefined && !model.nodes.some(restrictedMember)
      ? layout.groupPaths
      : undefined;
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
    const node = nodes.get(placed.id);
    if (node === undefined) {
      continue;
    }

    const connections: GraphConnectionRow[] = [];
    for (const [edges, direction] of [
      [model.outgoing.get(node.id) ?? [], 'out'],
      [model.incoming.get(node.id) ?? [], 'in'],
    ] as const) {
      for (const edge of edges) {
        const other = nodes.get(direction === 'out' ? edge.to : edge.from);
        if (other !== undefined && (!placedOnly || position.has(other.id))) {
          const weak = edge.strength === 'weak';
          let text = WORDS.connection(
            edge.label,
            direction,
            `${kindLabel(kinds, other)} ${other.label}`,
            edge.directed !== false,
            weak,
          );
          const tone = lineTone(edge);
          if (tone !== undefined) {
            text += `, ${tone.meaning}`;
          }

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

            const fact =
              flow === undefined
                ? status?.edges.get(edge.id)
                : status === undefined
                  ? edgeStatus(edge, model.byId)
                  : status.originalEdges.get(edge.id);
            if (fact !== undefined) {
              text += `, ${lowerFirst(statusRoleLabel(fact.role))}`;
            }
          }

          connections.push({ edge, direction, other, text });
        }
      }
    }

    connections.sort(
      (a, b) =>
        (position.get(a.other.id) ?? 0) - (position.get(b.other.id) ?? 0) ||
        (a.direction === b.direction ? 0 : a.direction === 'out' ? -1 : 1) ||
        compare(a.edge.id, b.edge.id),
    );
    const labels = details?.byId.get(node.id);
    const state = stateLabel(node, WORDS);
    const fact = isFlow ? nodeStatus(node) : undefined;
    const label = fact === undefined ? undefined : nodeStatusLabel(fact);
    const failures = status?.failures.get(node.id);
    const rollup = status?.rollups.get(node.id);
    const failureText =
      failures === undefined
        ? undefined
        : `${statusFailuresLabel(failures.count)} (${statusRoleLabel(failures.role)})`;
    const own =
      details === undefined
        ? undefined
        : contextOf(
            flow === undefined ? undefined : model,
            node,
            labels?.lane,
            boundaries?.get(node.id),
          );
    const context =
      failureText === undefined || own === undefined
        ? (failureText ?? own)
        : `${own} · ${failureText}`;
    const reduction = rollup === undefined ? placed.reduction : statusRollupDescription(rollup);
    const said = isFlow ? nodeDetails(node) : NO_DETAILS;
    const facts = node.identifier === undefined ? said : [node.identifier, ...said];
    const words =
      label === undefined || label === ''
        ? (state ?? WORDS.state[node.state])
        : state === undefined || state === label || state === fact?.label
          ? label
          : `${state} · ${label}`;
    const reason = unsaidReason(
      node.reason,
      words,
      node.stateLabel,
      label,
      fact?.label,
      ...words.split(' · '),
    );
    rows.push({
      node,
      centre: placed.centre ?? node === model.centre,
      kind: kindLabel(kinds, node),
      state: words,
      ...(reason === undefined ? undefined : { reason }),
      mark: node.mark === undefined ? undefined : WORDS.mark[node.mark],
      hidden: hiddenOf(node),
      slots: notes.get(node.id) ?? [],
      group: labels?.frame ?? paths?.get(node.id)?.join(' / '),
      ...(details === undefined && context === undefined && reduction === undefined
        ? undefined
        : { context, reduction, waiting: placed.waiting }),
      ...(facts.length > 0 ? { details: facts } : undefined),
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
    head.push(words.inFrame(row.group));
  }

  if (row.centre) {
    head.push(words.centre);
  }

  const state = stateLabel(node, words);
  if (row.state !== (state ?? words.state[node.state])) {
    head.push(row.state);
  } else if (state !== undefined || (node.state !== 'present' && node.state !== 'group')) {
    head.push(lowerFirst(row.state));
  }

  if (row.mark !== undefined) {
    head.push(lowerFirst(row.mark));
  }

  const sentences = [head.join(', ')];
  if (row.reason !== undefined) {
    sentences.push(row.reason);
  }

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

  if (row.details !== undefined) {
    sentences.push(...row.details);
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

  return sentences
    .map((sentence) => (/[.!?]$/.test(sentence) ? sentence : `${sentence}.`))
    .join(' ');
}

/** What a screen reader hears when the keyboard reaches a connection: it read from the node the keyboard came from ("Owns Release …-7f5b9c6d4"), and that it is selected. */
export function describeConnection(
  connection: GraphConnectionRow,
  words: Words,
  selected: boolean,
): string {
  return (selected ? [connection.text, words.selected] : [connection.text])
    .map((sentence) => (/[.!?]$/.test(sentence) ? sentence : `${sentence}.`))
    .join(' ');
}
