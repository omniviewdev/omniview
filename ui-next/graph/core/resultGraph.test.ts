import { graphLenses, readEnvelope, type Envelope } from '@omniviewdev/runtime/api';
import { describe, expect, it, vi } from 'vitest';
import { createGraphDouble } from '../../testing/graphDouble';
import {
  answerRows,
  edge,
  neighbourhood,
  settle,
  wireEdge,
  wireNode,
  WIRE_INSTANT,
} from '../testing';
import {
  drawnTarget,
  expansionLane,
  mergeResult,
  projectResult,
  resultGraph,
  typeKeysOf,
} from './resultGraph';
import { defaultToGraph, graphAvailable, rowFor, targetOf } from './resultSelection';

const first = wireNode('widgets', 'one');
const second = wireNode('widgets', 'one', 'region=south');
const root = wireNode('gadgets', 'hub');
const distant = wireNode('gadgets', 'separate');
const unresolved = wireNode('widgets', 'end', '', false);
const id = (node: typeof first) => node.resource.addressKey;
const widgets = (count: number) =>
  Array.from({ length: count }, (_, i) => wireNode('widgets', String(i)));
const answer = (
  nodes: readonly unknown[],
  edges: readonly unknown[],
  rows: ReadonlyArray<readonly unknown[]> = [],
): Envelope => {
  const result = answerRows([['result', 'any']], rows, { graph: { nodes, edges } });
  return readEnvelope(result.envelope)!;
};

const around = ({ resource, unresolved }: typeof first, depth = 0) => ({
  resource,
  unresolved,
  state: 'live' as const,
  depth,
});
const kindName = (type: string) => type;

describe('the statement graph', () => {
  it('offers every graph, preferring the drawing only for a relationship and up to 300 distinct resources', () => {
    expect(graphAvailable(answer([], [], [[{ string: 'one' }]]))).toBe(false);
    expect(graphAvailable(answer([first], []))).toBe(true);
    expect(defaultToGraph(answer([first], []))).toBe(false);
    const nodes = widgets(300);
    expect(defaultToGraph(answer([...nodes, nodes[10]], [wireEdge(0, 1)]))).toBe(true);
    expect(defaultToGraph(answer([...nodes, first], [wireEdge(0, 1)]))).toBe(false);
  });

  it('uses address identity, keeps every component, and distinguishes a dimmed reference from an unknown resource', () => {
    const graph = resultGraph(
      answer(
        [first, second, root, distant, unresolved, first],
        [
          wireEdge(2, 0),
          wireEdge(2, 5),
          wireEdge(2, 1),
          wireEdge(0, 4),
          wireEdge(2, 4, { sense: 'symmetric' }),
        ],
      ),
    );
    expect(graph.centreId).toBe(id(root));
    expect(graph.nodes).toHaveLength(5);
    expect(graph.edges).toHaveLength(5);
    expect(
      graph.edges.find((line) => line.from === id(root) && line.to === id(unresolved))?.directed,
    ).toBe(false);
    expect(graph.nodes.find((node) => node.id === id(first))).toMatchObject({
      step: 1,
      label: 'one',
      sublabel: 'checkout',
      visual: { type: 'type:acme/widgets' },
    });
    expect(graph.nodes.find((node) => node.id === id(second))).toMatchObject({
      step: 1,
      sublabel: 'south',
    });
    expect(graph.nodes.find((node) => node.id === id(distant))?.step).toBe(2);
    expect(graph.nodes.find((node) => node.id === id(unresolved))).toMatchObject({
      state: 'present',
      dimmed: true,
      stateLabel: 'Only referenced',
    });
    expect(graph.nodes.find((node) => node.id === id(root))?.step).toBe(0);
  });

  it('keeps parallel relationships apart, reads in the hub direction, and exposes a loop the canvas cannot draw', () => {
    const graph = resultGraph(
      answer(
        [first, second],
        [wireEdge(0, 1), wireEdge(0, 1, { sense: 'inverse', label: 'owned by' }), wireEdge(0, 0)],
      ),
    );
    expect(graph.edges.map((line) => [line.from, line.label, line.to])).toEqual([
      [id(first), 'owns', id(second)],
      [id(first), 'owns', id(second)],
    ]);
    expect(graph.nodes.find((node) => node.id === id(first))?.hiddenConnections).toBe(1);
  });

  it('keeps indistinguishable facts separate within one answer and walk, without counting a repeated walk twice', () => {
    const data = answer(
      [first, second],
      [wireEdge(0, 1), wireEdge(0, 1), wireEdge(1, 1)],
      [[{ edge: 1 }], [{ edge: 0 }], [{ edge: 2 }]],
    );
    const graph = resultGraph(data);
    expect(graph.edges).toHaveLength(2);
    expect(rowFor(data, { kind: 'edge', id: graph.edges[1].id })).toBe('0');
    expect(rowFor(data, { kind: 'edge', id: graph.edges[0].id })).toBe('1');
    // The row of a loop is the relationship. Rings draw a loop as a count on its resource, and only `drawnTarget` says so there.
    const loop = targetOf(data, data.rows[2]);
    expect(loop).toMatchObject({ kind: 'edge' });
    expect(rowFor(data, loop!)).toBe('2');
    expect(drawnTarget(graph, loop, 'flow')).toEqual(loop);
    expect(drawnTarget(graph, loop, 'rings')).toEqual({ kind: 'node', id: id(second) });

    const extra = neighbourhood(
      [around(first), around(second, 1)],
      [edge(0, 1, 'uses'), edge(0, 1, 'uses')],
    );
    const merged = mergeResult(graph, extra);
    expect(merged.edges).toHaveLength(4);
    expect(mergeResult(merged, extra).edges).toEqual(merged.edges);
  });

  it('keeps disconnected resources, cycles, parallel facts and the exact row of a loop in Structure', () => {
    const data = answer(
      [first, root, distant, unresolved],
      [
        wireEdge(0, 1, { type: 'uses' }),
        wireEdge(0, 1, { type: 'uses' }),
        wireEdge(1, 0, { type: 'uses' }),
        wireEdge(1, 1),
        wireEdge(1, 3),
      ],
      [[{ edge: 1 }], [{ edge: 0 }], [{ edge: 3 }]],
    );
    const graph = resultGraph(data);
    const flow = projectResult(graph, { kindName, lens: graphLenses.dependencies });
    expect(flow.nodes.map((node) => node.id)).toEqual(
      [first, root, distant, unresolved].map(id).sort(),
    );
    expect(flow.nodes.every((node) => node.step === 0)).toBe(true);
    expect(flow.nodes.find((node) => node.id === id(unresolved))?.stateLabel).toBe(
      'Only referenced',
    );
    const references = flow.edges.filter((line) => line.role === 'reference');
    expect(references).toHaveLength(3);
    expect(references).toContainEqual(expect.objectContaining({ from: id(root), to: id(first) }));
    expect(
      references
        .filter((line) => line.from === id(first))
        .map((line) => rowFor(data, { kind: 'edge', id: line.id }))
        .sort(),
    ).toEqual(['0', '1']);
    const loop = {
      kind: 'edge',
      id: flow.edges.find((line) => line.from === line.to)!.id,
    } as const;
    expect(rowFor(data, loop)).toBe('2');
    expect(drawnTarget(graph, loop, 'flow')).toEqual(loop);
    expect(drawnTarget(graph, loop, 'rings')).toEqual({ kind: 'node', id: id(root) });
  });

  it('names the type of every resource an answer has once, in a stable order, and none for a resource that only a relationship names', () => {
    const graph = resultGraph(
      answer([root, first, second, unresolved, distant], [wireEdge(0, 1), wireEdge(1, 3)]),
    );
    expect(typeKeysOf(graph)).toEqual(['type:acme/gadgets', 'type:acme/widgets']);
    expect(typeKeysOf(resultGraph(answer([unresolved], [])))).toEqual([]);
  });

  it('draws no lane for a statement, whose resources have no signed distance from a centre, and still draws the flow lines', () => {
    const graph = resultGraph(
      answer(
        [first, root, distant],
        [wireEdge(0, 1, { type: 'uses' }), wireEdge(1, 2, { type: 'uses' })],
      ),
    );
    const traffic = projectResult(graph, { kindName, lens: graphLenses.traffic });
    // Every resource is at depth 0, so a lane for each depth would be one lane that says nothing.
    expect(traffic.lanes).toEqual([]);
    expect(traffic.nodes.some((node) => node.tier !== undefined)).toBe(false);
    expect(traffic.nodes).toHaveLength(3);
    expect(traffic.spine).toEqual(graphLenses.traffic.spine);
  });

  it('groups by the recorded placement end even when the lens draws the line in reverse', () => {
    const data = answer(
      [first, root, distant],
      [wireEdge(0, 1, { type: 'runs_on', sense: 'inverse' }), wireEdge(2, 1)],
      [[{ edge: 0 }]],
    );
    const graph = resultGraph(data);
    const placed = projectResult(graph, { kindName, lens: graphLenses.placement });
    expect(placed.edges).toMatchObject([{ from: id(root), to: id(first), role: 'placement' }]);
    expect(rowFor(data, { kind: 'edge', id: placed.edges.at(0)!.id })).toBe('0');
    const group = placed.nodes.find((node) => node.id === id(first))?.groupId;
    expect(placed.groups.find((frame) => frame.id === group)?.label).toBe('hub');
    expect(
      projectResult(graph, { kindName, lens: graphLenses.placement, groupBy: [] }).groups,
    ).toEqual([]);
    expect(graph.edges[0]).toMatchObject({ from: id(first), to: id(root) });
  });

  it('keeps the busiest resource even beyond the cutoff and gives the omitted resources one group, not dangling lines', () => {
    const nodes = widgets(512);
    const graph = resultGraph(
      answer(
        nodes,
        Array.from({ length: 511 }, (_, index) => wireEdge(511, index)),
      ),
    );
    expect(graph.centreId).toBe(id(nodes[511]));
    expect(graph.totalNodes).toBe(512);
    expect(graph.totalEdges).toBe(511);
    expect(graph.byId.size).toBe(300);
    expect(graph.nodes.filter((node) => node.state === 'group')).toMatchObject([{ label: '+212' }]);
    expect(drawnTarget(graph, { kind: 'node', id: id(nodes[510]) })).toEqual({
      kind: 'node',
      id: graph.nodes.at(-1)?.id,
    });
    expect(graph.edges).toHaveLength(299);
    expect(graph.edges.every((line) => graph.byId.has(line.from) && graph.byId.has(line.to))).toBe(
      true,
    );
  });

  it('groups edge overflow alone and keeps both limits when an expansion crosses the resource limit too', () => {
    const nodes = widgets(300);
    const edges = Array.from({ length: 612 }, (_, index) =>
      wireEdge(Math.floor(index / 30), 30 + (index % 30)),
    );
    const data = answer(nodes, edges, [[{ edge: 600 }]]);
    const graph = resultGraph(data);
    expect(drawnTarget(graph, targetOf(data, data.rows[0]))).toEqual({
      kind: 'node',
      id: graph.nodes.at(-1)?.id,
    });
    expect(graph.totalEdges).toBe(612);
    expect(graph.edges).toHaveLength(600);
    expect(graph.nodes.filter((node) => node.state === 'group')).toMatchObject([{ label: '+12' }]);
    const next = mergeResult(
      graph,
      neighbourhood([around(nodes[0]), around(first, 1)], [edge(0, 1)]),
    );
    expect(next.totalNodes).toBe(301);
    expect(next.totalEdges).toBe(613);
    expect(next.nodes.filter((node) => node.state === 'group')).toMatchObject([{ label: '+1' }]);
    expect(next.edges).toHaveLength(600);
    const flow = projectResult(next, { kindName, groupBy: [{ by: 'kind' }] });
    expect(flow.nodes.filter((node) => node.state === 'group')).toMatchObject([
      { label: '+1', id: drawnTarget(next, targetOf(data, data.rows.at(0)!), 'flow')?.id },
    ]);
    expect(flow.nodes.some((node) => node.id === id(first))).toBe(false);
    expect(flow.edges).toHaveLength(600);
  });

  it('merges only visible ends, upgrades an unresolved node and never moves the centre to a newly busier one', () => {
    const graph = resultGraph(answer([first, root, unresolved], [wireEdge(1, 0), wireEdge(1, 2)]));
    const extra = neighbourhood(
      [
        around(first),
        around(root, -1),
        around({ ...unresolved, unresolved: false }, 1),
        around(second, 1),
        { ...around(distant, 1), stub: { plugin: 'acme', type: 'gadgets' } },
      ],
      [edge(1, 0, 'owns', ''), edge(0, 2), edge(0, 3), edge(0, 4)],
      { partial: true },
      ['nodes'],
    );
    const next = mergeResult(graph, extra);
    expect(next.centreId).toBe(id(root));
    expect(next.totalNodes).toBe(4);
    expect(next.totalEdges).toBe(4);
    expect(next.nodes.find((node) => node.id === id(unresolved))?.dimmed).toBe(false);
    expect(next.byId.has(id(distant))).toBe(false);
    expect(next.partial).toBe(true);
    expect(next.cut).toBe(true);
    const flow = projectResult(next, { kindName, lens: graphLenses.dependencies });
    expect(flow.nodes.map((node) => node.id)).toEqual(
      [first, root, unresolved, second].map(id).sort(),
    );
    expect(flow.edges).toHaveLength(4);
    expect(mergeResult(next, extra).nodes).toEqual(next.nodes);
    expect(graph.nodes.find((node) => node.id === id(unresolved))?.dimmed).toBe(true);
  });
});

describe('an expansion', () => {
  it('reads one hop at the instant of a live answer, using the resource of its node, and drops a late answer after Reset', async () => {
    const host = createGraphDouble();
    const resource = {
      ...root.resource,
      route: { connection: 'south' },
      reference: { ...root.resource.reference, incarnation: 'current' },
    };
    const lane = expansionLane(host.reads.neighbourhood, WIRE_INSTANT);
    const done = vi.fn();
    lane.start(resource.addressKey, resource, done);
    expect(host.calls.neighbourhood.map((call) => call.request)).toEqual([
      {
        target: {
          pluginID: resource.pluginID,
          reference: resource.reference,
          route: resource.route,
        },
        at: WIRE_INSTANT,
        up: 1,
        down: 1,
        maxNodes: 250,
      },
    ]);
    lane.stop();
    expect(host.calls.neighbourhood[0]?.cancelled()).toBe(true);
    host.calls.neighbourhood[0]?.resolve(neighbourhood([around(first)]));
    await settle();
    expect(done).not.toHaveBeenCalled();
  });
});

describe('one selection in both views', () => {
  it('selects the path that crossed the picked parallel edge, even when nested in a map and list', () => {
    const data = answer(
      [first, second],
      [wireEdge(0, 1), wireEdge(0, 1, { label: 'contains' })],
      [
        [{ path: { nodes: [0, 1], edges: [1] } }],
        [{ map: { ways: { list: [{ path: { nodes: [1, 0], edges: [0] } }] } } }],
      ],
    );
    const graph = resultGraph(data);
    expect(rowFor(data, { kind: 'edge', id: graph.edges[0].id })).toBe('1');
    expect(rowFor(data, { kind: 'edge', id: graph.edges[1].id })).toBe('0');
  });

  it('finds the selected node or edge in nested cells and preserves the chosen duplicate row', () => {
    const data = answer(
      [first, second, root],
      [wireEdge(0, 1)],
      [
        [{ string: 'scalar' }],
        [{ map: { chosen: { list: [{ edge: 0 }] } } }],
        [{ path: { nodes: [0, 1], edges: [0] } }],
        [{ node: 2 }],
        [{ node: 2 }],
      ],
    );
    const graph = resultGraph(data);
    expect(targetOf(data, data.rows[0])).toBeUndefined();
    expect(targetOf(data, data.rows[1])).toEqual({ kind: 'edge', id: graph.edges[0]?.id });
    expect(targetOf(data, data.rows[2])).toEqual({ kind: 'node', id: id(first) });
    expect(rowFor(data, { kind: 'edge', id: graph.edges[0].id })).toBe('1');
    expect(rowFor(data, { kind: 'node', id: id(second) })).toBe('1');
    expect(rowFor(data, { kind: 'node', id: id(root) }, '4')).toBe('4');
    expect(rowFor(data, { kind: 'node', id: id(distant) })).toBeUndefined();
  });
});
