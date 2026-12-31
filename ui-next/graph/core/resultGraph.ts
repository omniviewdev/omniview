import type { CanvasEdge, CanvasNode, GraphKind } from '@omniviewdev/kit';
import {
  calledOf,
  hueOf,
  projectGraph,
  visualOf,
  type Envelope,
  type EnvelopeNode,
  type GraphProjection,
  type GraphProjectionEdge,
  type GraphProjectionOptions,
  type SceneNode,
} from '@omniviewdev/runtime/api';
import type {
  GraphEdge,
  GraphNeighbourhood,
  GraphNode,
  GraphResource,
} from '@omniviewdev/runtime/models';
import { typeVisualKey, type VisualKey } from '@omniviewdev/runtime/ui/v2';
import { CANVAS, relationshipWord, RESULT_GRAPH, SCENE_WORDS, SCHEMA, stateWords } from '../words';
import { createLane } from './lane';
import { MAX_NODES } from './model';
import { RESULT_NODES, resultEdgeId, resultEdgeIds } from './resultSelection';
import { placeOf } from './results';
import { ringsOf } from './rings';
import { RINGS_MOST, ringLabelsOf } from './schema';
import type { HistoryPort, Selection } from './types';

const RESULT_EDGES = 600;
const MORE = '\u0000more';
type Node = Pick<EnvelopeNode, 'resource' | 'unresolved'> & Pick<GraphNode, 'attributes'>;
type Edge = Pick<GraphEdge, 'type' | 'from' | 'to' | 'label' | 'sense' | 'via'>;

/** The resources of one answer and its expansions. Unlike a neighbourhood a statement can name several components, so none is filtered for not reaching the centre. */
export type ResultGraph = {
  readonly centreId: string;
  readonly nodes: readonly CanvasNode[];
  readonly edges: readonly CanvasEdge[];
  readonly ringLabels: Readonly<Record<number, string>> | undefined;
  readonly byId: ReadonlyMap<string, Node>;
  readonly totalNodes: number;
  readonly totalEdges: number;
  /** Bounded facts in statement order, before rings turn self-connections into counts or a lens turns an arrow around. */
  readonly connections: readonly GraphProjectionEdge[];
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
  readonly connections: GraphProjectionEdge[];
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

function addEdge(drawing: Drawing, edge: Edge, from: string, to: string, id: string): void {
  const { edges, edgeIds, byId, loops, connections } = drawing;
  if (edgeIds.has(id)) {
    return;
  }

  edgeIds.add(id);
  if (connections.length === RESULT_EDGES || !byId.has(from) || !byId.has(to)) {
    return;
  }

  connections.push({ id, source: from, target: to, edge });
  if (from === to) {
    // Rings count a loop on its node. The structured list can show the original relationship.
    loops.set(from, (loops.get(from) ?? 0) + 1);
  } else {
    edges.push({
      id,
      from,
      to,
      label: relationshipWord(edge.type),
      state: 'present',
      directed: edge.sense !== 'symmetric',
    });
  }
}

function scene(
  drawing: Drawing,
  centreId: string,
  cut: boolean,
  partial: boolean,
  previous?: ResultGraph,
): ResultGraph {
  const { byId, edges, hidden, edgeIds, loops, connections } = drawing;
  const more = hidden.size || edgeIds.size - connections.length;
  const positions = ringsOf(centreId, edges, byId.size + Number(more > 0), RINGS_MOST);
  const labels = ringLabelsOf(positions);
  let mixed: Record<number, string> | undefined;
  // The kit retains a place only on the same ring. A shortcut or a new component can mix distances on a ring, which then says its number, not a distance.
  const stepOf = (prior: CanvasNode | undefined, step: number): number => {
    if (prior === undefined || prior.step === step) {
      return step;
    }

    mixed ??= { ...labels };
    mixed[prior.step] = RESULT_GRAPH.ring(prior.step);
    return prior.step;
  };

  const nodes: CanvasNode[] = [];
  for (const [id, { resource, unresolved, attributes }] of byId) {
    // The map grows by appending resources; only its synthetic group ever yields a place.
    const before = previous?.nodes[nodes.length];
    const prior = before?.id === id ? before : undefined;
    const step = stepOf(prior, positions.rings.get(id) ?? positions.outer);
    const hiddenConnections = loops.get(id);
    if (prior?.dimmed === unresolved && prior.hiddenConnections === hiddenConnections) {
      nodes.push(prior);
      continue;
    }

    const { address } = resource.reference;
    const called = calledOf({ resource, attributes });
    const place = placeOf(address.scope);
    nodes.push({
      id,
      kind: address.type,
      label: called.name,
      ...(called.id === undefined ? {} : { identifier: called.id }),
      sublabel: place === '' ? undefined : place,
      step,
      state: 'present',
      stateLabel: unresolved ? stateWords.unresolved : undefined,
      dimmed: unresolved,
      visual: visualOf(resource),
      hiddenConnections,
      // The canvas sends activations only for live nodes. Here the action is a walk at the answer's instant, not opening a current resource.
      live: true,
    });
  }

  if (more > 0) {
    const last = previous?.nodes.at(-1);
    const step = stepOf(last?.state === 'group' ? last : undefined, positions.outer);
    nodes.push({
      id: MORE,
      kind: MORE,
      state: 'group',
      label: SCHEMA.more(more),
      stateLabel: hidden.size > 0 ? CANVAS.nodes.plural : CANVAS.edges.plural,
      step,
      hiddenConnections: more,
    });
  }

  return {
    ...drawing,
    centreId,
    nodes,
    ringLabels: mixed ?? labels,
    totalNodes: byId.size + hidden.size,
    totalEdges: edgeIds.size,
    cut,
    partial,
  };
}

/** Rank an oversized answer before applying the bound so a hub listed last never disappears. A tie keeps the statement's order. */
export function resultGraph(envelope: Envelope): ResultGraph {
  const { nodes, edges } = envelope;
  const degree = new Map<string, number>();
  for (const { source, target } of edges) {
    const from = source.resource.addressKey;
    const to = target.resource.addressKey;
    if (from !== to) {
      degree.set(from, (degree.get(from) ?? 0) + 1);
      degree.set(to, (degree.get(to) ?? 0) + 1);
    }
  }

  const drawing: Drawing = {
    byId: new Map(),
    hidden: new Set(),
    edges: [],
    edgeIds: new Set(),
    loops: new Map(),
    connections: [],
  };
  const ordered =
    nodes.length > RESULT_NODES && degree.size > 0
      ? [...nodes].sort(
          (a, b) =>
            (degree.get(b.resource.addressKey) ?? 0) - (degree.get(a.resource.addressKey) ?? 0),
        )
      : nodes;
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

  for (const [edge, id] of resultEdgeIds(envelope)) {
    addEdge(drawing, edge, edge.source.resource.addressKey, edge.target.resource.addressKey, id);
  }

  return scene(drawing, centreId, false, envelope.meta.partial);
}

/** A walk uses its own node positions. Translate them before merging, and keep the centre and the visible resources the person was looking at. */
export function mergeResult(graph: ResultGraph, read: GraphNeighbourhood): ResultGraph {
  const drawing: Drawing = {
    byId: new Map(graph.byId),
    hidden: new Set(graph.hidden),
    edges: [...graph.edges],
    edgeIds: new Set(graph.edgeIds),
    loops: new Map(graph.loops),
    connections: [...graph.connections],
  };
  for (const node of read.nodes) {
    if (node.stub === undefined) {
      addNode(drawing, node);
    }
  }

  const seen = new Map<string, number>();
  for (const edge of read.edges) {
    const source = read.nodes[edge.source];
    const target = read.nodes[edge.target];
    if (
      source !== undefined &&
      source.stub === undefined &&
      target !== undefined &&
      target.stub === undefined
    ) {
      const from = source.resource.addressKey;
      const to = target.resource.addressKey;
      addEdge(drawing, edge, from, to, resultEdgeId(edge, from, to, seen));
    }
  }

  return scene(
    drawing,
    graph.centreId,
    graph.cut || read.truncation.truncated,
    graph.partial || read.coverage.partial,
    graph,
  );
}

/** The selection stays precise in the table, even when the picture has room only for its group. */
export function drawnTarget(
  graph: ResultGraph,
  selection: Selection,
  layout: 'rings' | 'flow' = 'rings',
): Selection {
  if (selection === undefined) {
    return undefined;
  }

  if (selection.kind === 'node') {
    return graph.hidden.has(selection.id) ? { kind: 'node', id: MORE } : selection;
  }

  if (graph.totalEdges === graph.edges.length) {
    return selection;
  }

  const line = graph.connections.find(({ id }) => id === selection.id);
  if (line === undefined) {
    return { kind: 'node', id: MORE };
  }

  return layout === 'rings' && line.source === line.target
    ? { kind: 'node', id: line.source }
    : selection;
}

const groupKind = (node: CanvasNode): GraphKind => ({
  label: node.stateLabel ?? '',
  hue: 'gray',
  glyph: 'boxes',
});

/** A statement has no root or signed depths. Project every bounded component, not a walk from the busiest node chosen for rings. */
export function projectResult(
  graph: ResultGraph,
  options: Omit<GraphProjectionOptions, 'words' | 'layout'>,
): GraphProjection {
  const nodes = Array.from(graph.byId, ([id, { resource, unresolved, attributes }]): SceneNode => ({
    id,
    resource,
    unresolved,
    depth: 0,
    state: 'live',
    unobserved: false,
    ...(unresolved || attributes === undefined ? {} : { attributes }),
  }));
  // Every resource is at depth 0, so lanes by depth would be one lane that says nothing: the lens draws its lines, frames and boundaries, but no lanes.
  const lens = options.lens?.lanes === true ? { ...options.lens, lanes: false } : options.lens;
  const flow = projectGraph(nodes, graph.connections, {
    ...options,
    ...(lens === undefined ? {} : { lens }),
    layout: 'flow',
    words: SCENE_WORDS,
  });
  const more = graph.nodes.at(-1);
  if (more?.state !== 'group') {
    return flow;
  }

  // The limit marker is not a resource and must not join any frame, lane or stack.
  return {
    ...flow,
    nodes: [...flow.nodes, { ...more, step: 0 }],
    kinds: { ...flow.kinds, [MORE]: groupKind(more) },
  };
}

/** The types whose packs a drawing of the answer reads: those of the resources it names, once each, in a stable order. A resource that only a relationship names has no type to read. */
export function typeKeysOf(graph: ResultGraph): readonly VisualKey[] {
  const keys = new Set<VisualKey>();
  for (const { resource, unresolved } of graph.byId.values()) {
    if (!unresolved) {
      const { provider, type } = resource.reference.address;
      keys.add(typeVisualKey(provider, type));
    }
  }

  return [...keys].sort();
}

export function resultKinds(
  graph: ResultGraph,
  kindName: (type: string) => string,
): Readonly<Record<string, GraphKind>> {
  const kinds: Record<string, GraphKind> = Object.create(null) as Record<string, GraphKind>;
  for (const node of graph.nodes) {
    kinds[node.kind] ??=
      node.state === 'group'
        ? groupKind(node)
        : { label: kindName(node.kind), hue: hueOf(node.kind), glyph: 'box' };
  }

  return kinds;
}

/** A one-shot read, even for an answer to a statement run at Now. Never follow the page's changing clock. */
export function expansionLane(read: HistoryPort['neighbourhood'], at: string) {
  return createLane(({ pluginID, route, reference }: GraphResource) =>
    read({ target: { pluginID, route, reference }, at, up: 1, down: 1, maxNodes: MAX_NODES }),
  );
}
