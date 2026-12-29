import { withoutNodes, type FlowGraph } from './exampleGraphs';
import type { CanvasEdge, CanvasNode, GraphGroup } from './types';

export const card = (id: string, fields: Partial<CanvasNode> = {}): CanvasNode => ({
  id,
  kind: 'item',
  label: id,
  step: 1,
  state: 'present',
  ...fields,
});

export const line = (from: string, to: string, fields: Partial<CanvasEdge> = {}): CanvasEdge => ({
  id: `${from}>${to}`,
  from,
  to,
  role: 'hierarchy',
  state: 'present',
  ...fields,
});

export function removeNodes(graph: FlowGraph, ...ids: string[]): FlowGraph {
  return { ...graph, ...withoutNodes(graph, ids) };
}

export function withChildren(
  graph: FlowGraph,
  parent: string,
  ...children: CanvasNode[]
): FlowGraph {
  return {
    ...graph,
    nodes: [...graph.nodes, ...children],
    edges: [...graph.edges, ...children.map(({ id }) => line(parent, id))],
  };
}

/** Remove ten original leaves and add ten fresh ones each step. Keep half in the same family and move demand for the other half to different families. */
export function* clusterBatches(initial: FlowGraph): Iterable<FlowGraph> {
  const parents = new Set<string>();
  const children = new Set<string>();
  for (const edge of initial.edges) {
    if (edge.role === 'hierarchy' || edge.role === 'flow') {
      parents.add(edge.from);
    }

    if (edge.role === 'hierarchy') {
      children.add(edge.to);
    }
  }

  const leaves = initial.nodes.filter(({ id }) => children.has(id) && !parents.has(id));
  const incident = new Map<string, CanvasEdge[]>(leaves.map(({ id }) => [id, []]));
  for (const edge of initial.edges) {
    incident.get(edge.from)?.push(edge);
    if (edge.from !== edge.to) {
      incident.get(edge.to)?.push(edge);
    }
  }

  const batchSize = 10;
  let graph = initial;
  for (let step = 0; step < 10; step += 1) {
    const offset = step * batchSize;
    const removed = leaves.slice(offset, offset + batchSize);
    const survivors = removeNodes(graph, ...removed.map(({ id }) => id));
    const nodes = [...survivors.nodes];
    const edges = [...survivors.edges];
    for (const [index, old] of removed.entries()) {
      const source =
        index < batchSize / 2 ? old : leaves.at((offset + index + 37) % leaves.length)!;
      const id = `watch-${step}-${index}`;
      nodes.push({ ...source, id, label: `${source.label} ${step}-${index}` });
      for (const edge of incident.get(source.id)!) {
        edges.push({
          ...edge,
          id: `${edge.id}/${id}`,
          from: edge.from === source.id ? id : edge.from,
          to: edge.to === source.id ? id : edge.to,
        });
      }
    }

    graph = { nodes, edges, groups: initial.groups };
    yield graph;
  }
}

/** The outer chains meet both cross sides of the middle frame at rank 1. Without them the same family can grow in either direction. */
export function boxedFamily(walls: boolean): FlowGraph {
  const room = 'room';
  const groups: GraphGroup[] = [{ id: room, label: 'Room', arrange: 'aligned' }];
  const family = ['room-1', 'room-2', 'room-3'].map((id) => card(id, { groupId: room }));
  const nodes = [card('room-0', { groupId: room }), ...family];
  const edges = family.map(({ id }) => line('room-0', id));
  if (walls) {
    for (const groupId of ['a-wall', 'z-wall']) {
      groups.push({ id: groupId, label: groupId, arrange: 'aligned' });
      for (let rank = 0; rank < 8; rank += 1) {
        const id = `${groupId}-${rank}`;
        nodes.push(card(id, { groupId }));
        if (rank > 0) {
          edges.push(line(`${groupId}-${rank - 1}`, id));
        }
      }
    }
  }

  return { nodes, edges, groups };
}
