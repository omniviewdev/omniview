import { describe, expect, it } from 'vitest';
import { boundaryRuns } from './boundaryRuns';
import { buildRows, describeRow } from './describe';
import { FLOW_KINDS, SAMPLE_NOUNS } from './exampleGraphs';
import { frameLabels } from './frameLabels';
import { layoutGraph } from './layout';
import { buildModel } from './model';
import { flowRows, graphRows, type GraphRowsInput } from './rows';
import { DRAW_LIMIT, NODE_LIMIT, shapeGraph } from './shape';
import { boxedFamily, card, withChildren } from './steadyFixtures';
import type { CanvasEdge, CanvasNode, GraphBoundary } from './types';
import { wordsFor } from './words';

const member = (id: string, groupId?: string): CanvasNode => ({
  id,
  groupId,
  kind: 'host',
  label: id,
  step: 1,
  state: 'present',
});

it('gives a wide card more room and more of its name, on every rank alike', () => {
  const label = 'api.acme.example · blue';
  const nodes = ['owner', 'child'].map((id, step) => ({
    ...member(id),
    label,
    step,
    width: 'wide' as const,
  }));
  const edges = [
    {
      id: 'owns',
      from: 'owner',
      to: 'child',
      role: 'hierarchy' as const,
      state: 'present' as const,
    },
  ];
  const { nodes: placed } = layoutGraph(
    buildModel(nodes, edges, undefined, false),
    'flow',
    2,
    undefined,
    { direction: 'right', groups: [] },
  );
  expect(placed.map(({ box, label: drawn }) => [box.x1 - box.x0, drawn])).toEqual([
    [240, label],
    [240, label],
  ]);
  const at = new Map(placed.map(({ id, box }) => [id, box]));
  expect(at.get('child')!.x0).toBeGreaterThan(at.get('owner')!.x1);
});

describe('flow list', () => {
  it('says an identifier in the row, which the card does not draw', () => {
    const [row] = graphRows({
      layout: 'flow',
      kinds: FLOW_KINDS,
      nodes: [{ ...member('owner'), identifier: 'w-0c41' }],
      edges: [],
    });
    expect(row?.details).toEqual(['w-0c41']);
  });

  it.each([false, true])(
    'keeps the original frame paths and private reference when a deeper frame is collapsed: %s',
    (collapsed) => {
      const rows = graphRows({
        layout: 'flow',
        kinds: FLOW_KINDS,
        nodes: [member('owner', 'inner'), member('target', 'leaf')],
        edges: [{ id: 'read', from: 'owner', to: 'target', role: 'reference', state: 'present' }],
        groups: [
          { id: 'child', label: 'Child', parentId: 'inner', collapsed },
          { id: 'outer', label: 'Outer' },
          { id: 'leaf', label: 'Leaf', parentId: 'child' },
          { id: 'inner', label: 'Inner', parentId: 'outer' },
        ],
      });
      expect(rows.map(({ node }) => node.id).sort()).toEqual(['owner', 'target']);
      const owner = rows.find(({ node }) => node.id === 'owner')!;
      const target = rows.find(({ node }) => node.id === 'target')!;
      expect(owner.group).toBe('Outer / Inner');
      expect(target.node.groupId).toBe('leaf');
      expect(target.group).toBe('Outer / Inner / Child / Leaf');
      expect(target.reduction).toBe(
        collapsed ? 'Collapsed group: Outer / Inner / Child (1 member)' : undefined,
      );
      expect(owner.connections).toMatchObject([
        { edge: { id: 'read' }, direction: 'out', other: { id: 'target' } },
      ]);
      expect(target.connections).toMatchObject([
        { edge: { id: 'read' }, direction: 'in', other: { id: 'owner' } },
      ]);
    },
  );

  it('reads each original link from both ends with its own state, mark and compatible bundle count', () => {
    const link = {
      from: 'client',
      to: 'server',
      label: 'calls',
      role: 'flow',
      state: 'present',
    } as const;
    const edges: CanvasEdge[] = [
      { ...link, id: 'active-a' },
      { ...link, id: 'active-b' },
      { ...link, id: 'added', mark: 'added' },
      { ...link, id: 'changed', state: 'last-seen', mark: 'changed' },
      { ...link, id: 'gone', state: 'removed' },
      { ...link, id: 'marked', mark: 'removed' },
      { ...link, id: 'unavailable', state: 'unavailable' },
    ];
    const rows = graphRows({
      layout: 'flow',
      kinds: FLOW_KINDS,
      nodes: [member('client'), member('server')],
      edges,
    });
    expect(rows.map(({ node }) => node.id).sort()).toEqual(['client', 'server']);
    for (const { connections } of rows) {
      expect(connections.map(({ edge }) => edge)).toEqual(edges);
      expect(connections.map(({ text }) => text)).toEqual([
        expect.stringMatching(/, one of 2 merged$/i),
        expect.stringMatching(/, one of 2 merged$/i),
        expect.stringMatching(/, marked added$/i),
        expect.stringMatching(/, last seen, marked changed$/i),
        expect.stringMatching(/, removed$/i),
        expect.stringMatching(/, marked removed$/i),
        expect.stringMatching(/, not shown yet$/i),
      ]);
    }
  });
});

const input: GraphRowsInput = {
  layout: 'flow',
  kinds: {},
  nodes: [
    { id: 'a', kind: 'item', label: 'A', step: 1, state: 'present', tier: 1 },
    { id: 'b', kind: 'item', label: 'B', step: 1, state: 'present', tier: 0 },
  ],
  edges: [
    { id: 'parent', from: 'a', to: 'b', role: 'hierarchy', state: 'present' },
    { id: 'send', from: 'b', to: 'a', role: 'flow', state: 'present' },
    { id: 'retry', from: 'b', to: 'a', role: 'flow', state: 'present' },
    { id: 'loop', from: 'b', to: 'b', role: 'flow', state: 'present' },
  ],
  spine: ['hierarchy'],
};
const lanes = [
  { tier: 0, label: 'First' },
  { tier: 1, label: 'Second' },
];

it.each([false, true])(
  'reads inferred lanes for an unpinned flow, including a folded target: %s',
  (collapsed) => {
    const rows = graphRows({
      layout: 'flow',
      kinds: FLOW_KINDS,
      nodes: [member('B', 'target'), member('A')],
      edges: [{ id: 'send', from: 'A', to: 'B', role: 'flow', state: 'present' }],
      groups: [{ id: 'target', label: 'Target', collapsed }],
      lanes,
    });
    expect(rows.map(({ node, context }) => [node.id, context])).toEqual([
      ['A', 'Lane: First'],
      ['B', 'Lane: Second'],
    ]);
  },
);

it.each([false, true])(
  'keeps a docked original’s own boundary and infers its lane through the final card, closed: %s',
  (collapsed) => {
    const rows = graphRows({
      layout: 'flow',
      kinds: FLOW_KINDS,
      nodes: [member('a'), member('b', 'group'), member('note', 'group')],
      edges: [
        { id: 'send', from: 'a', to: 'b', role: 'flow', state: 'present' },
        { id: 'read', from: 'b', to: 'note', role: 'reference', state: 'present' },
      ],
      groups: [{ id: 'group', label: 'Work', collapsed }],
      lanes,
      boundaries: [{ id: 'only', kind: 'custom', label: 'Notes', memberIds: ['note'] }],
    });
    expect(rows.map(({ node, group, context }) => [node.id, group, context])).toEqual([
      ['a', undefined, 'Lane: First'],
      ['b', 'Work', 'Lane: Second'],
      ['note', 'Work', 'Lane: Second · Boundary: Notes (hidden)'],
    ]);
    const note = rows.at(-1)!;
    expect(note.reduction).toBe(
      collapsed ? 'Docked to b · Collapsed group: Work (2 members)' : 'Docked to b',
    );
    expect(describeRow(note, wordsFor(SAMPLE_NOUNS), false)).toContain(
      'Lane: Second · Boundary: Notes (hidden)',
    );
  },
);

it('reads uncut names once per original, distinguishing a split outline from those hidden by the limit or a choice', () => {
  const label = 'Complete name for two widely separated members';
  const boundaries: GraphBoundary[] = [
    { id: 'z', kind: 'scope', label: 'Last', memberIds: ['a'] },
    { id: 'a', kind: 'custom', label, memberIds: ['b', 'a', 'a', 'missing'] },
    { id: 'b', kind: 'network', label: 'Links', memberIds: ['a'] },
    { id: 'c', kind: 'placement', label: 'Sites', memberIds: ['a'] },
    { id: 'a', kind: 'scope', label: 'Duplicate', memberIds: ['b'] },
  ];
  const graph: GraphRowsInput = {
    layout: 'flow',
    kinds: FLOW_KINDS,
    boundaries,
    nodes: [member('b'), member('a')],
    edges: [{ id: 'send', from: 'a', to: 'b', role: 'flow', state: 'present' }],
  };
  expect(graphRows(graph).map(({ context }) => context)).toEqual([
    `Boundaries: ${label} · 2 parts, Links, Sites, Last (hidden)`,
    `Boundary: ${label} · 2 parts`,
  ]);
  const model = buildModel(graph.nodes, graph.edges, undefined, false);
  const layout = layoutGraph(model, 'flow', 2, undefined, { direction: 'right', groups: [] });
  const decoration = {
    ...frameLabels(layout, model, []),
    ...boundaryRuns(layout, boundaries, { model, visibleIds: new Set(['z']) }),
  };
  expect(
    flowRows(graph, shapeGraph(graph), layout, decoration).map(({ context }) => context),
  ).toEqual([
    `Boundaries: ${label} (hidden), Links (hidden), Sites (hidden), Last`,
    `Boundary: ${label} (hidden)`,
  ]);
});

it.each(['unknown', 'unavailable'] as const)(
  'never recovers private frame paths or memberships from placement for a %s end',
  (state) => {
    for (const collapsed of [false, true]) {
      const groups = [
        { id: 'outer', label: 'Private outer' },
        { id: 'inner', parentId: 'outer', label: 'Private inner', collapsed },
        { id: 'sibling', parentId: 'outer', label: 'Public' },
      ];
      const nodes = [
        { ...member('end', 'inner'), state, tier: 2 },
        { ...member('peer', 'inner'), tier: 0 },
        member('source', 'sibling'),
      ];
      const edges: CanvasEdge[] = [
        { id: 'link', from: 'source', to: 'peer', state: 'present', role: 'flow' },
      ];
      const boundaries: GraphBoundary[] = [
        { id: 'mixed', kind: 'scope', label: 'Private boundary', memberIds: ['peer', 'end'] },
      ];
      const tiers = [...lanes, { tier: 2, label: 'Private tier' }];
      const graph = {
        nodes,
        edges,
        groups,
        boundaries,
        lanes: tiers,
        kinds: FLOW_KINDS,
        layout: 'flow',
      } as const;
      const rows = graphRows(graph);
      const end = rows.find(({ node }) => node.id === 'end')!;
      expect([end.group, end.context, end.reduction]).toEqual([undefined, undefined, undefined]);
      const peer = rows.find(({ node }) => node.id === 'peer')!;
      expect(peer.group).toBe('Frame / Frame');
      expect(peer.context).toContain('Lane: First · Boundary: Boundary');
      expect(rows.find(({ node }) => node.id === 'source')!.group).toBe('Frame / Public');
      const shaped = shapeGraph(graph);
      const model = buildModel(shaped.nodes, shaped.edges, undefined, false);
      const layout = layoutGraph(model, 'flow', 2, undefined, {
        direction: 'right',
        groups: shaped.groups,
        lanes: tiers,
      });
      const original = buildModel(nodes, edges, undefined, false);
      const decoration = {
        ...frameLabels(layout, original, groups, tiers, shaped),
        ...boundaryRuns(layout, boundaries, { model: original }),
      };
      const spoken = buildRows(model, layout, FLOW_KINDS, [], undefined, decoration);
      for (const row of [...rows, ...spoken]) {
        expect(describeRow(row, wordsFor(SAMPLE_NOUNS), false)).not.toContain('Private');
      }

      if (collapsed) {
        expect(peer.reduction).toContain('Collapsed group: Frame');
        expect(
          spoken.find(({ node }) => node.id === 'source')!.connections.at(0)!.other.label,
        ).toBe('Frame');
      }
    }
  },
);

it.each([false, true])(
  'keeps membership for originals beyond the drawing limit, protected: %s',
  (protectedNodes) => {
    const nodes = Array.from({ length: DRAW_LIMIT }, (_, i) => member(`item-${i}`));
    nodes.push({ ...member('z', 'last'), tier: 1 });
    const rows = graphRows({
      layout: 'flow',
      kinds: FLOW_KINDS,
      lanes,
      edges: [],
      nodes: protectedNodes ? nodes.map((node) => ({ ...node, activity: 'attention' })) : nodes,
      groups: [{ id: 'last', label: 'Last' }],
      boundaries: [{ id: 'tail', label: 'Tail', kind: 'custom', memberIds: ['z'] }],
    });
    expect(rows.at(-1)).toMatchObject({
      node: { id: 'z' },
      group: 'Last',
      context: protectedNodes
        ? 'Lane: Second · Boundary: Tail'
        : 'Lane: Second · Boundary: Tail (hidden)',
      reduction: protectedNodes ? undefined : 'Not drawn: graph limit',
    });
  },
);

it('keeps all originals, both ends of loops and explicit lanes when raw input exceeds the drawing limit', () => {
  const nodes = [
    ...input.nodes,
    ...Array.from({ length: NODE_LIMIT - 1 }, (_, i) =>
      member(`extra-${i}`, i === 0 ? 'first' : undefined),
    ),
  ];
  const rows = graphRows({
    ...input,
    lanes,
    nodes,
    groups: [{ id: 'first', label: 'First extra' }],
    boundaries: [{ id: 'extras', kind: 'custom', label: 'Extras', memberIds: ['extra-0'] }],
  });
  expect(rows.at(2)).toMatchObject({ group: 'First extra', context: 'Boundary: Extras' });
  expect(rows.map(({ node }) => node.id)).toEqual(nodes.map(({ id }) => id).sort());
  expect(rows.some(({ waiting }) => waiting)).toBe(false);
  expect(rows.slice(0, 2).map(({ context }) => context)).toEqual([
    'Lane: Second',
    'Parent: A · Lane: First',
  ]);
  expect(
    rows
      .slice(0, 2)
      .map(({ connections }) => connections.map(({ edge, direction }) => [edge.id, direction])),
  ).toEqual([
    [
      ['parent', 'out'],
      ['retry', 'in'],
      ['send', 'in'],
    ],
    [
      ['retry', 'out'],
      ['send', 'out'],
      ['parent', 'in'],
      ['loop', 'out'],
      ['loop', 'in'],
    ],
  ]);
});

// A live placement contains only the occupied cards. The list still gets the entire observation.
function onlyAPlaced() {
  return layoutGraph(buildModel([input.nodes.at(0)!], [], undefined, false), 'flow', 2);
}

it('keeps the waiting original, its failure and both ends of every line until it has a place', () => {
  const child = {
    ...input.nodes.at(1)!,
    activity: 'error',
    stateLabel: 'Failed to start',
  } as const;
  const observed = { ...input, nodes: [child, input.nodes.at(0)!], lanes };
  const placed = onlyAPlaced();
  const rows = flowRows(observed, shapeGraph(observed), placed);
  expect(rows.map(({ node, waiting }) => [node.id, waiting])).toEqual([
    ['a', false],
    ['b', true],
  ]);
  const waiting = rows.at(1)!;
  expect(waiting.node).toBe(child);
  expect(waiting.state).toBe('Failed to start');
  expect(waiting.context).toBe('Parent: A · Lane: First');
  expect(describeRow(waiting, wordsFor(SAMPLE_NOUNS), false)).toContain('Waiting for space.');
  expect(
    rows.map(({ connections }) => connections.map(({ edge, direction }) => [edge.id, direction])),
  ).toEqual([
    [
      ['parent', 'out'],
      ['retry', 'in'],
      ['send', 'in'],
    ],
    [
      ['retry', 'out'],
      ['send', 'out'],
      ['parent', 'in'],
      ['loop', 'out'],
      ['loop', 'in'],
    ],
  ]);
  expect(rows.at(0)!.connections.at(0)!.other).toBe(child);
  const keyboard = buildRows(
    buildModel(observed.nodes, observed.edges, undefined, false),
    placed,
    observed.kinds,
  );
  expect(keyboard.map(({ node, connections }) => [node.id, connections])).toEqual([['a', []]]);

  const settled = graphRows(observed).find(({ node }) => node.id === child.id)!;
  expect(settled.node).toBe(child);
  expect(settled.waiting).toBe(false);
});

it.each([false, true])(
  'expands a waiting stack and its private links, including inside a summary: %s',
  (collapsed) => {
    const parent = input.nodes.at(0)!;
    const children = ['one', 'two', 'three', 'four'].map((id) => ({
      ...parent,
      id,
      label: id,
      groupId: 'family',
    }));
    const note = { ...parent, id: 'note', label: 'Note', groupId: 'family' };
    const observed: GraphRowsInput = {
      ...input,
      nodes: [note, ...children, parent],
      groups: [{ id: 'family', label: 'Family', collapsed }],
      edges: [
        ...children.map(
          ({ id }) =>
            ({
              id: `to-${id}`,
              from: parent.id,
              to: id,
              role: 'hierarchy',
              state: 'present',
            }) as const,
        ),
        { id: 'read', from: 'one', to: note.id, role: 'reference', state: 'present' },
      ],
    };
    const shaped = shapeGraph(observed);
    const rows = flowRows(observed, shaped, onlyAPlaced());
    expect(rows.map(({ node }) => node.id)).toEqual(['a', 'four', 'one', 'note', 'three', 'two']);
    expect(rows.filter(({ waiting }) => waiting).map(({ node }) => node.id)).toEqual([
      'four',
      'one',
      'note',
      'three',
      'two',
    ]);
    const reduction = collapsed ? 'Stack of 4 · Collapsed group: Family (5 members)' : 'Stack of 4';
    expect(rows.at(2)!.reduction).toBe(reduction);
    const docked = rows.at(3)!;
    expect(docked.node).toBe(note);
    expect(docked.reduction).toBe(`Docked to one · ${reduction}`);
    expect(docked.connections).toMatchObject([
      { edge: { id: 'read' }, direction: 'in', other: { id: 'one' } },
    ]);
    expect(rows.at(0)!.connections.map(({ other }) => other.id)).toEqual([
      'four',
      'one',
      'three',
      'two',
    ]);

    // Falling back to the list bypasses placement, but still expands the same families.
    const listOnly = flowRows(observed, shaped, undefined);
    expect(listOnly.map(({ node }) => node.id).sort()).toEqual(
      observed.nodes.map(({ id }) => id).sort(),
    );
    expect(listOnly.some(({ waiting }) => waiting)).toBe(false);
  },
);

it('distinguishes the drawing limit from waiting for a place', () => {
  const shaped = shapeGraph({ ...input, selectedId: 'a', budget: 1 });
  const rows = flowRows(input, shaped, onlyAPlaced());
  expect(rows.at(1)).toMatchObject({
    node: { id: 'b' },
    waiting: false,
    reduction: 'Not drawn: graph limit',
  });
});

it('reads the chosen spine when tiers only break ties', () => {
  expect(graphRows(input).map(({ node }) => node.id)).toEqual(['a', 'b']);
  expect(graphRows({ ...input, spine: ['flow'] }).map(({ node }) => node.id)).toEqual(['b', 'a']);
});

it('reads feasible lanes without a spine, keeping each end of the loop and both merged connections', () => {
  const rows = graphRows({ ...input, spine: [], lanes });
  expect(rows.map(({ node, context }) => [node.id, context])).toEqual([
    ['b', 'Parent: A · Lane: First'],
    ['a', 'Lane: Second'],
  ]);
  expect(
    rows.map(({ connections }) => connections.map(({ edge, direction }) => [edge.id, direction])),
  ).toEqual([
    [
      ['loop', 'out'],
      ['loop', 'in'],
      ['retry', 'out'],
      ['send', 'out'],
      ['parent', 'in'],
    ],
    [
      ['parent', 'out'],
      ['retry', 'in'],
      ['send', 'in'],
    ],
  ]);
  expect(
    rows.map(({ connections }) =>
      connections.filter(({ text }) => text.includes('one of 2 merged')).map(({ edge }) => edge.id),
    ),
  ).toEqual([
    ['retry', 'send'],
    ['retry', 'send'],
  ]);
});

it('pins an independent root after a flow child only when lanes are on', () => {
  const flow: GraphRowsInput = {
    ...input,
    spine: ['flow'],
    nodes: [
      ...input.nodes,
      { id: 'c', kind: 'item', label: 'C', step: 1, state: 'present', tier: 2 },
    ],
  };
  expect(graphRows(flow).map(({ node }) => node.id)).toEqual(['b', 'c', 'a']);
  const rows = graphRows({ ...flow, lanes: [...lanes, { tier: 2, label: 'Third' }] });
  expect(rows.map(({ node, context }) => [node.id, context])).toEqual([
    ['b', 'Parent: A · Lane: First'],
    ['a', 'Lane: Second'],
    ['c', 'Lane: Third'],
  ]);
});

it('follows the hierarchy when lane pins conflict, retaining the requested lane context', () => {
  const rows = graphRows({ ...input, lanes });
  expect(rows.map(({ node, context }) => [node.id, context])).toEqual([
    ['a', 'Lane: Second'],
    ['b', 'Parent: A · Lane: First'],
  ]);
  expect(
    rows.map(({ connections }) => connections.map(({ edge, direction }) => [edge.id, direction])),
  ).toEqual([
    [
      ['parent', 'out'],
      ['retry', 'in'],
      ['send', 'in'],
    ],
    [
      ['retry', 'out'],
      ['send', 'out'],
      ['parent', 'in'],
      ['loop', 'out'],
      ['loop', 'in'],
    ],
  ]);
});

it('reads packed frames in the order of the canvas pane when given its aspect', () => {
  const ids = ['a', 'b', 'c', 'd'];
  const input: GraphRowsInput = {
    layout: 'flow',
    kinds: FLOW_KINDS,
    nodes: ids.map((id) => member(id, `frame-${id}`)),
    edges: [],
    groups: ids.map((id) => ({ id: `frame-${id}`, label: id })),
  };
  const order = (aspect?: number) => graphRows({ ...input, aspect }).map(({ node }) => node.id);
  expect(order()).toEqual(['a', 'c', 'b', 'd']);
  expect(order(400 / 800)).toEqual(['a', 'b', 'c', 'd']);
});

it('reads packed frames in the order of a canvas whose cards dock leaves, which need room under them', () => {
  const ids = ['a', 'b', 'c', 'd'];
  const input: GraphRowsInput = {
    layout: 'flow',
    kinds: FLOW_KINDS,
    nodes: ids.flatMap((id) => [member(id, `frame-${id}`), member(`${id}-key`, `frame-${id}`)]),
    // A leaf that is only read by its card docks on it and is no node of the drawing.
    edges: ids.map((id) => ({
      id: `${id}-reads`,
      from: id,
      to: `${id}-key`,
      role: 'reference',
      state: 'present',
    })),
    groups: ids.map((id) => ({ id: `frame-${id}`, label: id })),
    aspect: 4,
  };
  expect(graphRows(input).map(({ node }) => node.id)).toEqual([
    'a',
    'a-key',
    'b',
    'b-key',
    'c',
    'c-key',
    'd',
    'd-key',
  ]);
});

it.each([false, true])(
  'rejects an unsupported layout before choosing rings, with the graph over the drawing limit: %s',
  (overloaded) => {
    const nodes = [
      member('a'),
      member('b'),
      ...(overloaded ? Array.from({ length: NODE_LIMIT }, (_, i) => member(`extra-${i}`)) : []),
    ];
    // @ts-expect-error A prebuilt caller can pass a layout outside the current type.
    expect(() => graphRows({ layout: 'layers', kinds: FLOW_KINDS, nodes, edges: [] })).toThrow(
      TypeError,
    );
    expect(graphRows({ kinds: FLOW_KINDS, nodes, edges: [] })).toHaveLength(nodes.length);
  },
);

it('names the boundaries of an original that waits for room, though its set has no outline over it', () => {
  // A boxed family: two cards of another kind than their siblings arrive where the frame has no room, so nothing folds, and
  // the drawing has a layout that does not cover its shaped nodes.
  const base = boxedFamily(true);
  const drawn = (graph: typeof base, seed?: ReturnType<typeof layoutGraph>) => {
    const shaped = shapeGraph({ nodes: graph.nodes, edges: graph.edges, groups: graph.groups });
    const model = buildModel(shaped.nodes, shaped.edges, undefined, false);
    return {
      graph,
      shaped,
      layout: layoutGraph(model, 'flow', 0, seed, {
        direction: 'right',
        groups: shaped.groups,
        bundles: shaped.bundles,
        spareSlots: 0,
      }),
    };
  };

  const initial = drawn(base);
  const arrivals = ['queued-a', 'queued-b'].map((id) =>
    card(id, { groupId: 'room', kind: 'extra' }),
  );
  const next = drawn(withChildren(base, 'room-0', ...arrivals), initial.layout);
  expect([...(next.layout.steady?.waiting.values() ?? [])].flat()).toEqual([
    'queued-a',
    'queued-b',
  ]);
  expect(next.shaped.members.size).toBe(0);

  const boundaries: GraphBoundary[] = [
    { id: 'q', kind: 'custom', label: 'Queue', memberIds: ['room-1', 'queued-a'] },
  ];
  const rows = flowRows(
    {
      layout: 'flow',
      kinds: FLOW_KINDS,
      nodes: next.graph.nodes,
      edges: next.graph.edges,
      groups: next.graph.groups,
      boundaries,
    },
    next.shaped,
    next.layout,
  );
  const context = (id: string) => rows.find(({ node }) => node.id === id)?.context;
  expect(context('room-1')).toBe('Parent: room-0 · Boundary: Queue');
  expect(rows.find(({ node }) => node.id === 'queued-a')).toMatchObject({
    waiting: true,
    context: 'Parent: room-0 · Boundary: Queue',
  });
  expect(context('queued-b')).toBe('Parent: room-0');
});

describe('the reason in rows', () => {
  it('is in the row and its spoken sentences, apart from the sublabel', () => {
    const nodes: CanvasNode[] = [
      { ...member('store'), activity: 'error', sublabel: 'shop', reason: 'Cannot reach replica' },
    ];
    const row = graphRows({ layout: 'flow', kinds: FLOW_KINDS, nodes, edges: [] }).at(0)!;
    expect(row.reason).toBe('Cannot reach replica');
    expect(describeRow(row, wordsFor(SAMPLE_NOUNS), false)).toMatch(
      /error\. Cannot reach replica\./i,
    );
    expect(describeRow(row, wordsFor(SAMPLE_NOUNS), false)).not.toContain('shop');
  });

  it('says once a status that the state already says', () => {
    const nodes: CanvasNode[] = [
      {
        ...member('gone'),
        stateLabel: 'Not found',
        status: { role: 'attention', label: 'Not found' },
      },
    ];
    const [row] = graphRows({ layout: 'flow', kinds: FLOW_KINDS, nodes, edges: [] });
    expect(row?.state).toBe('Not found (Needs attention)');
  });

  it('is not repeated where the state or status already says the whole of it', () => {
    const nodes: CanvasNode[] = [
      {
        ...member('known'),
        stateLabel: 'Last known · 3/3 ready',
        reason: 'Last known · 3/3 ready',
      },
      {
        ...member('live'),
        status: { role: 'error', label: 'Crash · loop' },
        reason: 'Crash · loop',
      },
      { ...member('echo'), activity: 'healthy', reason: 'Healthy' },
    ];
    for (const row of graphRows({ layout: 'flow', kinds: FLOW_KINDS, nodes, edges: [] })) {
      expect(row.reason, row.node.id).toBeUndefined();
    }
  });
});
