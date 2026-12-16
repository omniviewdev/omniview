import type { CanvasEdge, CanvasNode, GraphKind } from '@omniviewdev/kit';
import { hueOf, visualOf, type Envelope, type EnvelopeNode } from '@omniviewdev/runtime/api';
import type { GraphEdge, GraphNeighbourhood, GraphResource } from '@omniviewdev/runtime/models';
import { CANVAS, relationshipWord, SCHEMA, stateWords } from '../words';
import { createLane } from './lane';
import { MAX_NODES } from './model';
import { RESULT_NODES, resultEdgeId } from './resultSelection';
import { placeOf } from './results';
import { ringsOf } from './rings';
import { RINGS_MOST, ringLabelsOf } from './schema';
import type { HistoryPort } from './types';

const RESULT_EDGES = 600;
const MORE = '\u0000more';
type Node = Pick<EnvelopeNode, 'resource' | 'unresolved'>;
type Edge = Pick<GraphEdge, 'type' | 'from' | 'label' | 'sense'>;

/** The resources of one answer and its expansions. Unlike a neighbourhood a statement can name several components, so none is filtered for not reaching the centre. */
export type ResultGraph = {
  readonly centreId: string;
  readonly nodes: readonly CanvasNode[];
  readonly edges: readonly CanvasEdge[];
  readonly ringLabels: Readonly<Record<number, string>> | undefined;
  readonly byId: ReadonlyMap<string, Node>;
  readonly totalNodes: number;
  readonly totalEdges: number;
  readonly shownEdges: number;
  readonly cut: boolean;
  readonly partial: boolean;
  /** Keep identities, not rows or hidden resources, to count a second expansion without counting any overlap twice. */
  readonly hidden: ReadonlySet<string>;
  readonly edgeIds: ReadonlySet<string>;
  readonly loops: ReadonlyMap<string, number>;
};

type Drawing = {
  readonly byId: Map<string, Node>;
  readonly hidden: Set<string>;
  readonly edges: CanvasEdge[];
  readonly edgeIds: Set<string>;
  readonly loops: Map<string, number>;
};

function addNode({ byId, hidden }: Drawing, node: Node): void {
  const id = node.resource.addressKey;
  const held = byId.get(id);
  if (held === undefined && byId.size === RESULT_NODES) {
    hidden.add(id);
  } else if (held === undefined || (held.unresolved && !node.unresolved)) {
    byId.set(id, node);
  }
}

function addEdge({ edges, edgeIds, byId, loops }: Drawing, edge: Edge, from: string, to: string): void {
  const id = resultEdgeId(edge, from, to);
  if (edgeIds.has(id)) {
    return;
  }

  edgeIds.add(id);
  if (!byId.has(from) || !byId.has(to)) {
    return;
  }

  if (from === to) {
    // As on the kinds map, a loop the canvas cannot draw is counted on the node itself.
    loops.set(from, (loops.get(from) ?? 0) + 1);
  } else if (edges.length < RESULT_EDGES) {
    edges.push({ id, from, to, label: relationshipWord(edge.type), state: 'present', directed: edge.sense !== 'symmetric' });
  }
}

function scene(drawing: Drawing, centreId: string, cut: boolean, partial: boolean): ResultGraph {
  const { byId, edges, hidden, edgeIds, loops } = drawing;
  let shownEdges = edges.length;
  for (const count of loops.values()) {
    shownEdges += count;
  }

  const more = hidden.size || edgeIds.size - shownEdges;
  const positions = ringsOf(centreId, edges, byId.size + Number(more > 0), RINGS_MOST);
  const nodes: CanvasNode[] = [];
  for (const [id, { resource, unresolved }] of byId) {
    const { address } = resource.reference;
    const place = placeOf(address.scope);
    nodes.push({
      id,
      kind: address.type,
      label: address.id,
      sublabel: place === '' ? undefined : place,
      step: positions.rings.get(id) ?? positions.outer,
      state: 'present',
      stateLabel: unresolved ? stateWords.unresolved : undefined,
      dimmed: unresolved,
      visual: visualOf(resource),
      hiddenConnections: loops.get(id),
      // The canvas sends activations only for live nodes. Here the action is a walk at the answer's instant, not opening a current resource.
      live: true,
    });
  }

  if (more > 0) {
    nodes.push({ id: MORE, kind: MORE, state: 'group', label: SCHEMA.more(more), stateLabel: hidden.size > 0 ? CANVAS.nodes.plural : CANVAS.edges.plural, step: positions.outer });
  }

  return { ...drawing, centreId, nodes, ringLabels: ringLabelsOf(positions), totalNodes: byId.size + hidden.size, totalEdges: edgeIds.size, shownEdges, cut, partial };
}

/** Rank an oversized answer before applying the bound so a hub listed last never disappears. A tie keeps the statement's order. */
export function resultGraph({ nodes, edges }: Envelope): ResultGraph {
  const degree = new Map<string, number>();
  for (const { source, target } of edges) {
    const from = source.resource.addressKey;
    const to = target.resource.addressKey;
    if (from !== to) {
      degree.set(from, (degree.get(from) ?? 0) + 1);
      degree.set(to, (degree.get(to) ?? 0) + 1);
    }
  }

  const drawing: Drawing = { byId: new Map(), hidden: new Set(), edges: [], edgeIds: new Set(), loops: new Map() };
  const ordered = nodes.length > RESULT_NODES && degree.size > 0 ? [...nodes].sort((a, b) => (degree.get(b.resource.addressKey) ?? 0) - (degree.get(a.resource.addressKey) ?? 0)) : nodes;
  let centreId = '';
  let busiest = -1;
  for (const node of ordered) {
    addNode(drawing, node);
    const count = degree.get(node.resource.addressKey) ?? 0;
    if (count > busiest) {
      centreId = node.resource.addressKey;
      busiest = count;
    }
  }

  for (const edge of edges) {
    addEdge(drawing, edge, edge.source.resource.addressKey, edge.target.resource.addressKey);
  }

  return scene(drawing, centreId, false, false);
}

/** A walk uses its own node positions. Translate them before merging, and keep the centre and the visible resources the person was looking at. */
export function mergeResult(graph: ResultGraph, read: GraphNeighbourhood): ResultGraph {
  const drawing: Drawing = { byId: new Map(graph.byId), hidden: new Set(graph.hidden), edges: [...graph.edges], edgeIds: new Set(graph.edgeIds), loops: new Map(graph.loops) };
  for (const node of read.nodes) {
    if (node.stub === undefined) {
      addNode(drawing, node);
    }
  }

  for (const edge of read.edges) {
    const source = read.nodes[edge.source];
    const target = read.nodes[edge.target];
    if (source !== undefined && source.stub === undefined && target !== undefined && target.stub === undefined) {
      addEdge(drawing, edge, source.resource.addressKey, target.resource.addressKey);
    }
  }

  return scene(drawing, graph.centreId, graph.cut || read.truncation.truncated, graph.partial || read.coverage.partial);
}

export function resultKinds(graph: ResultGraph, kindName: (type: string) => string): Readonly<Record<string, GraphKind>> {
  const kinds: Record<string, GraphKind> = Object.create(null) as Record<string, GraphKind>;
  for (const node of graph.nodes) {
    kinds[node.kind] ??= node.state === 'group' ? { label: node.stateLabel ?? '', hue: 'gray', glyph: 'boxes' } : { label: kindName(node.kind), hue: hueOf(node.kind), glyph: 'box' };
  }

  return kinds;
}

/** A one-shot read, even for an answer to a statement run at Now. Never follow the page's changing clock. */
export function expansionLane(read: HistoryPort['neighbourhood'], at: string) {
  return createLane(({ pluginID, route, reference }: GraphResource) => read({ target: { pluginID, route, reference }, at, up: 1, down: 1, maxNodes: MAX_NODES }));
}
