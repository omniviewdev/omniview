import { render, screen, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import type { GraphRect } from './engine';
import { buildRows, describeRow } from './describe';
import { FLOW_KINDS, SAMPLE_NOUNS, graphScenarios, networkGraph, trustGraph } from './exampleGraphs';
import { GraphCanvas } from './GraphCanvas';
import { GraphList } from './GraphList';
import { layoutGraph, type GraphLayout } from './layout';
import { buildModel } from './model';
import { buildScene } from './scene';
import { shapeGraph } from './shape';
import type { CanvasEdge, GraphFlowDirection, GraphGroup, CanvasNode } from './types';
import { wordsFor } from './words';

const node = (id: string, rest: Partial<CanvasNode> = {}): CanvasNode => ({ id, kind: 'host', label: id, step: 1, state: 'present', ...rest });
const edge = (from: string, to: string): CanvasEdge => ({ id: `${from}>${to}`, from, to, role: 'flow', state: 'present' });
const flow = (nodes: readonly CanvasNode[], edges: readonly CanvasEdge[], groups: readonly GraphGroup[] = [], direction: GraphFlowDirection = 'right'): GraphLayout =>
  layoutGraph(buildModel(nodes, edges, undefined, false), 'flow', 2, undefined, { direction, groups });
const at = (layout: GraphLayout, id: string) => {
  const placed = layout.byId.get(id);
  if (placed === undefined) {
    throw new Error(`${id} is not placed`);
  }

  return placed;
};

const frame = (layout: GraphLayout, id: string): GraphRect => {
  const group = layout.groups?.find((each) => each.id === id);
  if (group === undefined) {
    throw new Error(`${id} has no frame`);
  }

  return group.box;
};

const within_ = (inner: GraphRect, outer: GraphRect) => inner.x0 >= outer.x0 && inner.y0 >= outer.y0 && inner.x1 <= outer.x1 && inner.y1 <= outer.y1;
const apart = (a: GraphRect, b: GraphRect) => a.x1 <= b.x0 || b.x1 <= a.x0 || a.y1 <= b.y0 || b.y1 <= a.y0;

describe.each(['right', 'down'] as const)('flow list, direction %s', (direction) => {
  for (const [name, makeGraph] of Object.entries(graphScenarios)) {
    it(`${name} lists every input node and every connection exactly once from each end`, () => {
      const { nodes, edges, groups } = makeGraph();
      const model = buildModel(nodes, edges, undefined, false);
      const layout = layoutGraph(model, 'flow', 2, undefined, { direction, groups });
      const rows = buildRows(model, layout, FLOW_KINDS);
      expect(rows.map(({ node }) => node.id).sort()).toEqual(nodes.map(({ id }) => id).sort());

      // Compare with the original input, not the normalized model. Keep parallel links and duplicates distinct.
      const expected = edges.flatMap(({ id, from, to }) => [`${id} out ${from} ${to}`, `${id} in ${to} ${from}`]);
      const listed = rows.flatMap(({ node, connections }) => connections.map(({ edge, direction: sense, other }) => `${edge.id} ${sense} ${node.id} ${other.id}`));
      expect(listed.sort()).toEqual(expected.sort());
    });
  }

  it.each(['release', 'dependencies', 'networkPath'] as const)('%s draws the shaped graph and lists every original node and both ends of each original line', (name) => {
    const graph = graphScenarios[name]();
    const shaped = shapeGraph(graph);
    const props = { ...graph, state: 'ready', label: name, kinds: FLOW_KINDS, nouns: SAMPLE_NOUNS, layout: 'flow', direction, onSelect: () => undefined, onSelectEdge: () => undefined } as const;
    const { container, rerender } = render(<GraphCanvas {...props} />);
    const idsOf = (selector: string) => Array.from(container.querySelectorAll(selector), (element) => element.getAttribute('data-ov-id')).sort();
    expect(idsOf('svg g[data-ov-id][data-ov-hue]')).toEqual(shaped.nodes.map(({ id }) => id).sort());
    expect(idsOf('svg g[data-ov-id]:not([data-ov-hue])')).toEqual(shaped.edges.map(({ id }) => id).sort());

    rerender(<GraphCanvas {...props} view="list" />);
    expect(idsOf('tbody tr')).toEqual(graph.nodes.map(({ id }) => id).sort());
    const listed = Array.from(container.querySelectorAll('tbody tr li button'), (button) => {
      const link = button.closest('li')!;
      const row = button.closest('tr')!;
      return [link.getAttribute('data-ov-edge'), link.getAttribute('data-ov-direction'), row.getAttribute('data-ov-id')].join(' ');
    });
    const expected = graph.edges.flatMap(({ id, from, to }) => [`${id} out ${from}`, `${id} in ${to}`]);
    expect(listed.sort()).toEqual(expected.sort());
  });
});

describe('a flow', () => {
  it('gives the same places for the same graph, whatever order its nodes and connections come in', () => {
    const { nodes, edges, groups } = networkGraph();
    const first = flow(nodes, edges, groups, 'down');
    const again = flow([...nodes].reverse(), [...edges].reverse(), groups, 'down');
    expect(again.nodes).toEqual(first.nodes);
    expect(again.edges).toEqual(first.edges);
    expect(again.groups).toEqual(first.groups);
  });

  it('keeps the places it has given: the trust map, pinned', () => {
    const { nodes, edges } = trustGraph();
    expect(flow(nodes, edges).nodes.map((placed) => `${placed.id} ${String(placed.x)},${String(placed.y)}`)).toMatchInlineSnapshot(`
      [
        "id-balancer-controller 62.7,20",
        "id-cart-service 62.7,108",
        "id-cert-manager 62.7,196",
        "id-dns-sync 62.7,284",
        "id-checkout-api 62.7,372",
        "id-metrics-agent 62.7,460",
        "id-orders-api 62.7,548",
        "id-search-indexer 62.7,636",
        "id-payments-worker 62.7,724",
        "id-volume-driver 62.7,812",
        "role-balancer-controller 276.6,90",
        "role-cart-service 276.6,164",
        "role-cert-manager 276.6,238",
        "role-dns-sync 276.6,312",
        "role-checkout-api 276.6,386",
        "role-metrics-agent 276.6,460",
        "role-orders-api 276.6,534",
        "role-search-indexer 276.6,608",
        "role-payments-worker 276.6,682",
        "role-volume-driver 276.6,756",
        "svc-balancer 477.3,108",
        "svc-sessions 477.3,196",
        "svc-names 477.3,284",
        "svc-metrics 477.3,372",
        "svc-assets 477.3,460",
        "svc-orders 477.3,548",
        "svc-events 477.3,636",
        "svc-volumes 477.3,724",
      ]
    `);
  });

  it('puts a node a rank after the nodes it is connected from, in the direction of the flow', () => {
    const nodes = ['a', 'b', 'c', 'd'].map((id) => node(id));
    const edges = [edge('a', 'b'), edge('b', 'c'), edge('d', 'c')];
    const right = flow(nodes, edges);
    expect(at(right, 'a').x).toBeLessThan(at(right, 'b').x);
    expect(at(right, 'b').x).toBeLessThan(at(right, 'c').x);
    expect(at(right, 'd').x).toBe(at(right, 'a').x);
    const down = flow(nodes, edges, [], 'down');
    expect(at(down, 'a').y).toBeLessThan(at(down, 'b').y);
    expect(at(down, 'b').y).toBeLessThan(at(down, 'c').y);
  });

  it('holds the tier a node gives, and ends a cycle with every node placed', () => {
    const given = flow([node('a'), node('b', { tier: 0 })], [edge('a', 'b')]);
    expect(at(given, 'b').x).toBe(at(given, 'a').x);
    const cycle = flow([node('a'), node('b'), node('c')], [edge('a', 'b'), edge('b', 'c'), edge('c', 'a')]);
    expect(new Set(['a', 'b', 'c'].map((id) => at(cycle, id).x)).size).toBe(3);
  });

  it('keeps the members of a group together in every rank, the groups in their order, and their frames apart', () => {
    const groups: GraphGroup[] = [
      { id: 'one', label: 'one' },
      { id: 'two', label: 'two' },
    ];
    const nodes = [node('hub'), node('x1', { groupId: 'one' }), node('x2', { groupId: 'two' }), node('y1', { groupId: 'one' }), node('y2', { groupId: 'two' }), node('z1', { groupId: 'one' })];
    // Connections that pull the second group's members above the first's: the order of the groups holds.
    const edges = [edge('hub', 'x2'), edge('hub', 'x1'), edge('x2', 'y1'), edge('x1', 'y2'), edge('x1', 'z1')];
    const layout = flow(nodes, edges, groups);
    for (const [one, two] of [['x1', 'x2'], ['y1', 'y2'], ['z1', 'y2']] as const) {
      expect(at(layout, one).y, `${one} before ${two}`).toBeLessThan(at(layout, two).y);
    }

    expect(apart(frame(layout, 'one'), frame(layout, 'two'))).toBe(true);
  });

  it('keeps sibling groups in their order in every rank they share, even where a later one would fit before an earlier one', () => {
    const groups: GraphGroup[] = [{ id: 'a', label: 'A' }, { id: 'b', label: 'B' }, { id: 'c', label: 'C' }];
    const nodes = [node('a0', { groupId: 'a', tier: 0 }), node('b0', { groupId: 'b', tier: 0 }), node('b1', { groupId: 'b', tier: 1 }), node('c1', { groupId: 'c', tier: 1 })];
    const layout = flow(nodes, [edge('b0', 'b1')], groups, 'down');
    expect(frame(layout, 'a').x1).toBeLessThanOrEqual(frame(layout, 'b').x0);
    expect(frame(layout, 'b').x1).toBeLessThanOrEqual(frame(layout, 'c').x0);
  });

  it('draws each frame round its members and the frames inside it, and names each node\'s groups, outermost first', () => {
    const { nodes, edges, groups } = networkGraph();
    const layout = flow(nodes, edges, groups, 'down');
    for (const each of nodes) {
      if (each.groupId !== undefined) {
        expect(within_(at(layout, each.id).box, frame(layout, each.groupId)), each.id).toBe(true);
      }
    }

    for (const group of groups) {
      if (group.parentId !== undefined) {
        expect(within_(frame(layout, group.id), frame(layout, group.parentId)), group.id).toBe(true);
      }
    }

    expect(apart(frame(layout, 'zone-1a'), frame(layout, 'zone-1b'))).toBe(true);
    expect(layout.groups?.map((group) => group.id)).toEqual(['net', 'zone-1a', 'public-1a', 'private-1a', 'data-1a', 'zone-1b', 'public-1b', 'private-1b', 'data-1b']);
    expect(layout.groupPaths?.get('nat-1a')).toEqual(['prod-main', 'zone-1a', 'prod-public-1a']);
    expect(layout.groupPaths?.has('internet')).toBe(false);
  });

  it('is drawn by the scene with its frames, outer before inner, and leaves a graph about a centre without any', () => {
    const { nodes, edges, groups } = networkGraph();
    const model = buildModel(nodes, edges, undefined, false);
    const scene = buildScene(model, layoutGraph(model, 'flow', 2, undefined, { direction: 'down', groups }), FLOW_KINDS, new Map(), () => '');
    expect(scene.groups?.[0]).toMatchObject({ id: 'net', label: 'prod-main', sublabel: '10.0.0.0/16', depth: 0 });
    expect(scene.groups?.find((group) => group.id === 'public-1a')).toMatchObject({ depth: 2, hue: 'green' });
    expect(scene.centreId).toBeUndefined();
    const centred = buildModel(nodes, edges, 'internet');
    expect(buildScene(centred, layoutGraph(centred, 'rings', 2), FLOW_KINDS, new Map(), () => '').groups).toBeUndefined();
  });

  it('says each node\'s groups in its row, its description and a Group column of the list, which a graph without groups does not have', () => {
    const { nodes, edges, groups } = networkGraph();
    const model = buildModel(nodes, edges, undefined, false);
    const rows = buildRows(model, layoutGraph(model, 'flow', 2, undefined, { direction: 'down', groups }), FLOW_KINDS);
    const nat = rows.find((row) => row.node.id === 'nat-1a');
    expect(nat?.group).toBe('prod-main / zone-1a / prod-public-1a');
    expect(nat === undefined ? '' : describeRow(nat, wordsFor(SAMPLE_NOUNS), false)).toMatch(/^Address translator nat-gw-1a, in prod-main \/ zone-1a \/ prod-public-1a\. /);
    const { unmount } = render(<GraphList label="Network" rows={rows} kinds={FLOW_KINDS} nouns={SAMPLE_NOUNS} onSelect={() => undefined} />);
    expect(screen.getByRole('columnheader', { name: 'Group' })).not.toBeNull();
    const row = screen.getByRole('button', { name: /nat-gw-1a/ }).closest('tr');
    expect(row === null ? null : within(row).getByText('prod-main / zone-1a / prod-public-1a')).not.toBeNull();
    unmount();

    const trust = trustGraph();
    const plain = buildModel(trust.nodes, trust.edges, undefined, false);
    render(<GraphList label="Trust" rows={buildRows(plain, layoutGraph(plain, 'flow', 2, undefined, { direction: 'right', groups: [] }), FLOW_KINDS)} kinds={FLOW_KINDS} nouns={SAMPLE_NOUNS} onSelect={() => undefined} />);
    expect(screen.queryByRole('columnheader', { name: 'Group' })).toBeNull();
  });
});
