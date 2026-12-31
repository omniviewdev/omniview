import { describe, expect, it } from 'vitest';
import { FLOW_KINDS, graphScenarios } from './exampleGraphs';
import { graphRows } from './rows';
import {
  openedIds,
  shapeGraph,
  shapeOpened,
  type GraphOpening,
  type ShapeInput,
  type ShapedGraph,
} from './shape';
import type { CanvasEdge, CanvasNode, GraphGroup } from './types';

const node = (id: string, props: Partial<CanvasNode> = {}): CanvasNode => ({
  id,
  kind: 'host',
  label: id,
  step: 1,
  state: 'present',
  ...props,
});
const edge = (
  id: string,
  from: string,
  to: string,
  props: Partial<CanvasEdge> = {},
): CanvasEdge => ({ id, from, to, state: 'present', ...props });
const owns = (from: string, to: string): CanvasEdge =>
  edge(`${from}:${to}`, from, to, { role: 'hierarchy', label: 'owns' });
const ids = (items: ReadonlyArray<{ readonly id: string }>) => items.map(({ id }) => id).sort();
const shuffle = <T>(items: readonly T[]): T[] => [
  ...items.filter((_, index) => index % 2 === 1).reverse(),
  ...items.filter((_, index) => index % 2 === 0),
];

function onlyForm(shaped: ShapedGraph, form: 'stack' | 'summary'): CanvasNode {
  const matches = shaped.nodes.filter((node) => node.form === form);
  const [match] = matches;
  if (match === undefined || matches.length !== 1) {
    throw new Error(`Expected one ${form}, drew ${matches.length}`);
  }

  return match;
}

function expectAccounting(input: ShapeInput, shaped: ShapedGraph) {
  const drawn = new Set(shaped.nodes.map(({ id }) => id));
  expect(drawn.size).toBe(shaped.nodes.length);
  expect(shaped.edges.filter(({ from, to }) => !drawn.has(from) || !drawn.has(to))).toEqual([]);

  const hidden = input.nodes.filter(({ id }) => !drawn.has(id));
  expect([...shaped.holder.keys(), ...shaped.overflow].sort()).toEqual(ids(hidden));
  expect([...shaped.holder.values()].filter((id) => !drawn.has(id))).toEqual([]);
  const held = [...shaped.members].flatMap(([id, members]) =>
    members.map((member) => [member, id] as const),
  );
  expect(held).toHaveLength(shaped.holder.size);
  expect(new Map(held)).toEqual(shaped.holder);

  const { docked, stacked, collapsed, overBudget } = shaped.reductions;
  expect(docked + stacked + collapsed + overBudget).toBe(input.nodes.length - shaped.nodes.length);
  expect(overBudget).toBe(shaped.overflow.length);
}

function expectListParity(
  input: Pick<
    ShapeInput,
    'nodes' | 'edges' | 'groups' | 'centreId' | 'selectedId' | 'selectedEdgeId'
  >,
) {
  const rows = graphRows({ ...input, kinds: FLOW_KINDS, layout: 'flow', direction: 'down' });
  expect(rows.map(({ node }) => node.id).sort()).toEqual(ids(input.nodes));

  const expected = input.edges.flatMap(({ id, from, to }) => [
    JSON.stringify([id, 'out', from, to]),
    JSON.stringify([id, 'in', to, from]),
  ]);
  const listed = rows.flatMap(({ node, connections }) =>
    connections.map(({ edge, direction, other }) =>
      JSON.stringify([edge.id, direction, node.id, other.id]),
    ),
  );
  expect(listed.sort()).toEqual(expected.sort());
}

describe('flow shaping', () => {
  it.each([{}, { form: 'card' }] as const)(
    'docks private references on a card regardless of role spelling or labels: %j',
    (owner) => {
      const input = {
        nodes: [
          node('owner', owner),
          node('settings'),
          node('token'),
          node('child'),
          node('fixed', { form: 'dot' }),
        ],
        edges: [
          edge('default-reference', 'owner', 'settings', { label: 'owns' }),
          edge('explicit-reference', 'owner', 'token', { label: 'reads', role: 'reference' }),
          edge('repeated-reference', 'owner', 'token', { label: 'reads again', role: 'reference' }),
          edge('spine', 'owner', 'child', { role: 'hierarchy', label: 'uses' }),
          edge('fixed-reference', 'owner', 'fixed'),
        ],
      };
      const shaped = shapeGraph(input);
      expect(ids(shaped.nodes)).toEqual(['child', 'fixed', 'owner']);
      expect(shaped.docked.get('owner')).toEqual(['settings', 'token']);
      expect(shaped.holder.get('settings')).toBe('owner');
      expect(shaped.nodes.find(({ id }) => id === 'fixed')?.form).toBe('dot');
      expect(shaped.reductions.docked).toBe(2);
      expectAccounting(input, shaped);
    },
  );

  it.each(['dot', 'stack', 'summary', 'pill'] as const)(
    'keeps a private target and its link visible when the owner is a %s',
    (form) => {
      const input = {
        nodes: [node('owner', { form }), node('target')],
        edges: [edge('read', 'owner', 'target', { role: 'reference' })],
      };
      const shaped = shapeGraph(input);
      expect(ids(shaped.nodes)).toEqual(['owner', 'target']);
      expect(shaped.edges).toEqual(input.edges);
      expect(shaped.docked.size).toBe(0);
      expectAccounting(input, shaped);
    },
  );

  it('keeps a private target in its nested frame even when its only owner is in the parent', () => {
    const input = {
      nodes: [
        node('owner', { groupId: 'outer' }),
        node('local', { groupId: 'outer' }),
        node('target', { groupId: 'inner' }),
      ],
      edges: [
        edge('local-read', 'owner', 'local'),
        edge('cross-read', 'owner', 'target', { role: 'reference' }),
      ],
      groups: [
        { id: 'outer', label: 'Outer' },
        { id: 'inner', parentId: 'outer', label: 'Inner', collapsed: true },
      ],
    };
    const closed = shapeGraph(input);
    const summary = onlyForm(closed, 'summary');
    expect(summary.groupId).toBe('outer');
    expect(closed.groupForSummary.get(summary.id)).toBe('inner');
    expect(closed.members.get(summary.id)).toEqual(['target']);
    expect(closed.docked.get('owner')).toEqual(['local']);
    expect(closed.edges).toMatchObject([{ id: 'cross-read', from: 'owner', to: summary.id }]);
    expectAccounting(input, closed);
    expectListParity(input);

    const open = shapeGraph({ ...input, expandedGroups: new Set(['inner']) });
    expect(ids(open.nodes)).toEqual(['owner', 'target']);
    expect(open.edges).toMatchObject([{ id: 'cross-read', from: 'owner', to: 'target' }]);
    expect(open.docked.get('owner')).toEqual(['local']);
    expectAccounting(input, open);
  });

  it('keeps an opted-out reference and its edge while docking the other leaves', () => {
    const leaves = [
      node('visible', { fold: { dock: false } }),
      node('ordinary'),
      node('enabled', { fold: { dock: true } }),
    ];
    const input = {
      nodes: [node('owner'), ...leaves],
      edges: leaves.map(({ id }) => edge(`read:${id}`, 'owner', id)),
    };
    const shaped = shapeGraph(input);
    expect(ids(shaped.nodes)).toEqual(['owner', 'visible']);
    expect(shaped.edges).toEqual([edge('read:visible', 'owner', 'visible')]);
    expect(shaped.docked.get('owner')).toEqual(['enabled', 'ordinary']);
    expectAccounting(input, shaped);
    expectListParity(input);
  });

  it('keeps a leaf with two distinct reference owners', () => {
    const input = {
      nodes: [node('reader'), node('writer'), node('shared')],
      edges: [
        edge('read', 'reader', 'shared'),
        edge('write', 'writer', 'shared', { role: 'reference' }),
      ],
    };
    const shaped = shapeGraph(input);
    expect(ids(shaped.nodes)).toEqual(['reader', 'shared', 'writer']);
    expect(shaped.edges.map(({ id }) => id).sort()).toEqual(['read', 'write']);
    expect(shaped.reductions.docked).toBe(0);
  });

  it('gives a stack the mark of its type where all have one, and never the mark of one of them', () => {
    const drawn = (types: readonly string[]) =>
      onlyForm(
        shapeGraph({
          nodes: [
            node('owner'),
            ...types.map((type, index) =>
              node(`m${String(index)}`, {
                visual: { visual: `resource:${String(index)}`, type, fallback: 'box' },
              }),
            ),
          ],
          edges: types.map((_, index) => owns('owner', `m${String(index)}`)),
        }),
        'stack',
      ).visual;
    expect(drawn(['type:a', 'type:a', 'type:a', 'type:a'])).toEqual({
      type: 'type:a',
      fallback: 'box',
    });
    expect(drawn(['type:a', 'type:b', 'type:a', 'type:a'])).toBeUndefined();
  });

  it('stacks like-connected siblings and retains the stack identity as another sibling joins', () => {
    const siblings = ['a', 'b', 'c', 'd'].map((id) => node(id, { live: true }));
    const input = {
      nodes: [
        node('owner'),
        node('other-owner'),
        node('different'),
        node('fixed', { form: 'card' }),
        ...siblings,
      ],
      edges: [
        ...siblings.map(({ id }) => owns('owner', id)),
        owns('owner', 'different'),
        owns('other-owner', 'different'),
        owns('owner', 'fixed'),
      ],
    };
    const shaped = shapeGraph(input);
    const stack = onlyForm(shaped, 'stack');
    expect(stack).toMatchObject({ kind: 'host', state: 'group' });
    expect(stack.live).not.toBe(true);
    expect(ids(shaped.nodes)).toContain('different');
    expect(shaped.nodes.find(({ id }) => id === 'fixed')?.form).toBe('card');
    expect(shaped.members.get(stack.id)).toEqual(ids(siblings));
    expect(shaped.reductions.stacked).toBe(3);
    expectAccounting(input, shaped);

    const fewer = {
      nodes: input.nodes.filter(({ id }) => id !== 'd'),
      edges: input.edges.filter(({ to }) => to !== 'd'),
    };
    expect(ids(shapeGraph(fewer).nodes)).toEqual(ids(fewer.nodes));

    const grown = {
      nodes: [...input.nodes, node('e')],
      edges: [...input.edges, owns('owner', 'e')],
    };
    const grownShape = shapeGraph(grown);
    expect(onlyForm(grownShape, 'stack').id).toBe(stack.id);
    expect(grownShape.members.get(stack.id)).toEqual(['a', 'b', 'c', 'd', 'e']);
    expect(ids(shapeGraph({ ...grown, expanded: new Set([stack.id]) }).nodes)).toEqual(
      ids(grown.nodes),
    );
  });

  it.each(['reference', 'placement', 'hierarchy', 'flow'] as const)(
    'matches parallel undirected %s links from either end',
    (role) => {
      const siblings = ['a', 'b', 'c', 'd'];
      const nodes = [node('owner'), node('peer'), ...siblings.map((id) => node(id))];
      const parents = siblings.map((id) => owns('owner', id));
      const links = siblings.flatMap((id) => [
        edge(`first:${id}`, 'peer', id, { role, directed: false }),
        edge(`second:${id}`, 'peer', id, { role, directed: false }),
      ]);
      const stack = onlyForm(shapeGraph({ nodes, edges: [...parents, ...links] }), 'stack');

      const mixed = links.map((link) =>
        link.to === 'a' ? { ...link, from: link.to, to: link.from } : link,
      );
      const shaped = shapeGraph({ nodes: shuffle(nodes), edges: shuffle([...parents, ...mixed]) });
      expect(shaped.members.get(stack.id)).toEqual(siblings);
      expect(shaped.bundles.get('first:a')).toEqual(ids(links));
      expect(shaped.edges.find(({ id }) => id === 'first:a')).toMatchObject({
        from: stack.id,
        to: 'peer',
        label: '×8',
      });

      const unequal = shapeGraph({ nodes, edges: [...parents, ...links.slice(1)] });
      expect(ids(unequal.nodes)).toEqual(ids(nodes));
    },
  );

  it('distinguishes incoming, outgoing and undirected links when matching siblings', () => {
    const siblings = ['a', 'b', 'c', 'd', 'e', 'f'];
    const nodes = [node('owner'), node('peer'), ...siblings.map((id) => node(id))];
    const edges = [
      ...siblings.map((id) => owns('owner', id)),
      edge('in-a', 'peer', 'a'),
      edge('in-b', 'peer', 'b', { directed: true }),
      edge('out-c', 'c', 'peer'),
      edge('out-d', 'd', 'peer', { directed: true }),
      edge('both-e', 'e', 'peer', { directed: false }),
      edge('both-f', 'peer', 'f', { directed: false }),
    ];
    // Combining any two pairs would reach the four-member stack threshold.
    expect(ids(shapeGraph({ nodes, edges }).nodes)).toEqual(ids(nodes));
  });

  it('keeps a compact, reorder-stable stack and every original connection across many parallel relationships', () => {
    const siblings = ['a', 'b', 'c', 'd'].map((id) => node(id));
    const nodes = [node('owner'), ...siblings];
    const edges = siblings.flatMap(({ id }) =>
      Array.from({ length: 256 }, (_, index) =>
        edge(`${id}:${index}`, 'owner', id, { role: 'hierarchy' }),
      ),
    );
    const shaped = shapeGraph({ nodes, edges });
    const stack = onlyForm(shaped, 'stack');
    // A stack id travels with every projected endpoint. It must not encode the full list of relationships.
    expect(stack.id.length).toBeLessThan(256);
    expect(shaped.members.get(stack.id)).toEqual(ids(siblings));
    expect(shaped.edges).toEqual([expect.objectContaining({ from: 'owner', to: stack.id })]);
    expect(shaped.bundles.get(shaped.edges.at(0)!.id)).toEqual(ids(edges));
    expectListParity({ nodes, edges });

    const reordered = { nodes: shuffle(nodes), edges: shuffle(edges) };
    expect(shapeGraph(reordered)).toEqual(shaped);

    const open = shapeGraph({ ...reordered, expanded: new Set([stack.id]) });
    expect(ids(open.nodes)).toEqual(ids(nodes));
    expect(open.edges.map(({ from, to, id }) => [from, to, open.bundles.get(id)])).toEqual(
      siblings.map(({ id }) => ['owner', id, ids(edges.filter(({ to }) => to === id))]),
    );
    expectAccounting(reordered, open);
  });

  it('does not stack siblings with the same degree and roles but unequal multiplicities per role', () => {
    const siblings = ['a', 'b', 'c', 'd'].map((id) => node(id));
    const nodes = [node('owner'), ...siblings];
    const edges = siblings.flatMap(({ id }) => [
      owns('owner', id),
      edge(`read:${id}`, 'owner', id, { role: 'reference' }),
      edge(`repeat:${id}`, 'owner', id, { role: id === 'd' ? 'reference' : 'hierarchy' }),
    ]);
    const shaped = shapeGraph({ nodes, edges });
    expect(ids(shaped.nodes)).toEqual(ids(nodes));
    expect(shaped.edges.map(({ to }) => to).sort()).toEqual(ids(siblings));
    expectAccounting({ nodes, edges }, shaped);
  });

  describe('of one neighbour that is not their parent', () => {
    const user = (id: string, props: Partial<CanvasNode> = {}) =>
      node(id, { fold: { stackOnNeighbour: true }, ...props });
    const uses = (from: string, to = 'object') =>
      edge(`${from}>${to}`, from, to, { role: 'reference' });
    const users = ['a', 'b', 'c', 'd'].map((id) => user(id));

    it('stacks four that ask for it, with every connection on one line, and names the stack the same whatever the order', () => {
      const input = { nodes: [node('object'), ...users], edges: users.map(({ id }) => uses(id)) };
      const shaped = shapeGraph(input);
      expect(shaped.nodes).toHaveLength(2);
      expect(shaped.members.get(onlyForm(shaped, 'stack').id)).toEqual(['a', 'b', 'c', 'd']);
      expect(shaped.edges).toHaveLength(1);
      expectAccounting(input, shaped);
      expect(
        ids(shapeGraph({ nodes: shuffle(input.nodes), edges: shuffle(input.edges) }).nodes),
      ).toEqual(ids(shaped.nodes));
    });

    it('leaves out one of another kind, one that is connected elsewhere too and ones that do not ask, and needs four without them', () => {
      const others = [user('kind', { kind: 'task' }), user('two'), node('silent')];
      const edges = [...users, ...others].map(({ id }) => uses(id));
      const shaped = shapeGraph({
        nodes: [node('object'), node('else', { fold: { dock: false } }), ...users, ...others],
        edges: [...edges, uses('two', 'else')],
      });
      expect(shaped.members.get(onlyForm(shaped, 'stack').id)).toEqual(['a', 'b', 'c', 'd']);
      expect(ids(shaped.nodes.filter(({ form }) => form !== 'stack'))).toEqual([
        'else',
        'kind',
        'object',
        'silent',
        'two',
      ]);

      const few = shapeGraph({
        nodes: [
          node('object'),
          node('else', { fold: { dock: false } }),
          ...users.slice(1),
          ...others,
        ],
        edges: [...edges, uses('two', 'else')],
      });
      expect(few.nodes.filter(({ form }) => form === 'stack')).toEqual([]);
    });

    it.each(['hierarchy', 'flow', 'placement'] as const)(
      'stacks four with a line of %s to it too, and leaves out one that is connected to itself alone',
      (role) => {
        const loops = ['l', 'm', 'n', 'o'].map((id) => user(id));
        const shaped = shapeGraph({
          nodes: [node('object'), ...users, ...loops],
          edges: [
            ...users.map(({ id }) => edge(id, id, 'object', { role })),
            ...loops.map(({ id }) => edge(id, id, id, { role })),
          ],
        });
        expect(shaped.members.get(onlyForm(shaped, 'stack').id)).toEqual(['a', 'b', 'c', 'd']);
        expect(shaped.nodes).toHaveLength(6);
      },
    );

    it('puts one with a second connection to it on the same stack, and one line for them all', () => {
      const run = users.map(({ id }) => edge(`run>${id}`, 'object', id, { role: 'placement' }));
      const shaped = shapeGraph({
        nodes: [node('object'), ...users],
        edges: [
          ...run.map((one) => ({ ...one, label: 'runs' })),
          owns('object', 'a'),
          owns('object', 'b'),
        ],
      });
      expect(shaped.members.get(onlyForm(shaped, 'stack').id)).toEqual(['a', 'b', 'c', 'd']);
      // Two of the six say "owns": neither word is true of them all.
      expect(shaped.edges.map(({ label }) => label)).toEqual(['×6']);

      const alike = shapeGraph({
        nodes: [node('object'), ...users],
        edges: run.map((one) => ({ ...one, label: 'runs' })),
      });
      expect(alike.edges.map(({ label }) => label)).toEqual(['runs ×4']);
    });

    it('keeps apart the ones before it and after it, and the ones whose connection looks different', () => {
      const after = ['e', 'f', 'g', 'h'].map((id) =>
        user(id, { fold: { stackOnNeighbour: true, dock: false } }),
      );
      const weak = ['i', 'j', 'k', 'l'].map((id) => user(id));
      const shaped = shapeGraph({
        nodes: [node('object'), ...users, ...after, ...weak],
        edges: [
          ...users.map(({ id }) => uses(id)),
          ...after.map(({ id }) => uses('object', id)),
          ...weak.map(({ id }) => edge(id, id, 'object', { strength: 'weak' })),
        ],
      });
      expect([...shaped.members.values()].map((members) => members.join('')).sort()).toEqual([
        'abcd',
        'efgh',
        'ijkl',
      ]);
    });

    it('keeps a card with a leaf of its own docked on the stack, and connections of one thing seen twice on another', () => {
      const leaf = node('leaf');
      const docked = shapeGraph({
        nodes: [node('object'), ...users, leaf],
        edges: [...users.map(({ id }) => owns('object', id)), uses('a', 'leaf')],
      });
      expect(docked.nodes).toHaveLength(2);

      const twins = ['i', 'j', 'k', 'l'].map((id) => user(id));
      const shaped = shapeGraph({
        nodes: [node('object'), ...users, ...twins],
        edges: [
          ...users.map(({ id }) => uses(id)),
          ...twins.map(({ id }) => edge(id, id, 'object', { equivalent: true })),
        ],
      });
      expect([...shaped.members.values()].map((members) => members.join('')).sort()).toEqual([
        'abcd',
        'ijkl',
      ]);
    });

    it('still docks what the neighbour refers to', () => {
      const shaped = shapeGraph({
        nodes: [node('object'), ...users],
        edges: users.map(({ id }) => uses('object', id)),
      });
      expect(shaped.reductions.docked).toBe(4);
      expect(shaped.nodes).toHaveLength(1);
    });
  });

  it.each([2, 50])('stacks siblings at %i members but not one member sooner', (stackAt) => {
    const peers = Array.from({ length: stackAt }, (_, index) =>
      node(`peer-${index}`, { fold: { stackAt } }),
    );
    const edges = peers.map(({ id }) => owns('owner', id));
    const fewer = { nodes: [node('owner'), ...peers.slice(1)], edges: edges.slice(1) };
    expect(ids(shapeGraph(fewer).nodes)).toEqual(ids(fewer.nodes));

    const input = { nodes: [node('owner'), ...peers], edges };
    const shaped = shapeGraph(input);
    const stack = onlyForm(shaped, 'stack');
    expect(shaped.members.get(stack.id)).toEqual(ids(peers));
    expect(shaped.bundles.get(shaped.edges.at(0)!.id)).toEqual(ids(edges));
    expectAccounting(input, shaped);
  });

  it('never pools siblings of different fold thresholds into one stack, even over budget', () => {
    const early = ['a', 'b', 'c'].map((id) => node(id, { fold: { stackAt: 50 } }));
    const ordinary = ['d', 'e', 'f'].map((id) => node(id));
    const input = {
      nodes: [node('owner'), ...early, ...ordinary],
      edges: [...early, ...ordinary].map(({ id }) => owns('owner', id)),
      centreId: 'owner',
      budget: 3,
    };
    const shaped = shapeGraph(input);
    const stacks = shaped.nodes.filter(({ form }) => form === 'stack');
    expect(stacks.map(({ id }) => shaped.members.get(id)).sort()).toEqual([
      ids(early),
      ids(ordinary),
    ]);
    expectAccounting(input, shaped);
    expect(
      shapeGraph({ ...input, nodes: shuffle(input.nodes), edges: shuffle(input.edges) }),
    ).toEqual(shaped);
  });

  it('counts and opens each fold threshold separately without hiding a protected sibling', () => {
    const ordinary = [
      node('a'),
      node('b'),
      node('c', { fold: { dock: false } }),
      node('d', { fold: { stackAt: 4 } }),
    ];
    const early = ['e', 'f', 'selected'].map((id) => node(id, { fold: { stackAt: 2 } }));
    const late = ['g', 'h'].map((id) => node(id, { fold: { stackAt: 50 } }));
    const siblings = [...ordinary, ...early, ...late];
    const input = {
      nodes: [node('owner'), ...siblings],
      edges: siblings.map(({ id }) => owns('owner', id)),
      centreId: 'owner',
      selectedId: 'selected',
    };
    const shaped = shapeGraph(input);
    const normalId = shaped.holder.get('a')!;
    const earlyId = shaped.holder.get('e')!;
    expect(shaped.members.get(normalId)).toEqual(ids(ordinary));
    expect(shaped.members.get(earlyId)).toEqual(['e', 'f']);
    expect(ids(shaped.nodes)).toEqual([normalId, earlyId, 'g', 'h', 'owner', 'selected'].sort());
    expectAccounting(input, shaped);

    const opened = shapeGraph({
      ...input,
      nodes: shuffle(input.nodes),
      edges: shuffle(input.edges),
      expanded: new Set([earlyId]),
    });
    expect(opened.members.get(normalId)).toEqual(ids(ordinary));
    expect(ids(opened.nodes)).toEqual([normalId, 'e', 'f', 'g', 'h', 'owner', 'selected'].sort());
    expectAccounting(input, opened);
    expectListParity(input);
  });

  it('does not dock selection, trouble or a node explicitly marked for protection', () => {
    const leaves = [
      node('ordinary'),
      node('selection'),
      node('alarm', { activity: 'error' }),
      node('warning', { activity: 'attention' }),
      node('protected'),
    ];
    const input = {
      nodes: [node('owner'), ...leaves],
      edges: leaves.map(({ id }) => edge(`ref:${id}`, 'owner', id)),
      centreId: 'owner',
      selectedId: 'selection',
      protectedIds: new Set(['protected']),
    };
    const shaped = shapeGraph(input);
    expect(ids(shaped.nodes)).toEqual(['alarm', 'owner', 'protected', 'selection', 'warning']);
    expect(shaped.docked.get('owner')).toEqual(['ordinary']);
    expectAccounting(input, shaped);
  });

  it('keeps all troubled siblings visible even when enough healthy siblings stack', () => {
    const healthy = ['a', 'b', 'c', 'd'].map((id) => node(id, { activity: 'healthy' }));
    const troubled = ['alarm-a', 'alarm-b', 'alarm-c', 'alarm-d', 'warning'].map((id) =>
      node(id, { activity: id === 'warning' ? 'attention' : 'error' }),
    );
    const siblings = [...healthy, ...troubled];
    const input = {
      nodes: [node('owner'), ...siblings],
      edges: siblings.map(({ id }) => owns('owner', id)),
    };
    const shaped = shapeGraph(input);
    expect(shaped.members.get(onlyForm(shaped, 'stack').id)).toEqual(ids(healthy));
    expect(ids(shaped.nodes)).toEqual(expect.arrayContaining(ids(troubled)));
    expectAccounting(input, shaped);
  });

  it.each([{ selectedId: 'selection' }, { selectedEdgeId: 'owner:selection' }])(
    'keeps the centre path visible through a closed group for %j',
    (selection) => {
      const input = {
        nodes: [
          node('centre'),
          ...['owner', 'selection', 'other-a', 'other-b'].map((id) =>
            node(id, { groupId: 'frame' }),
          ),
          node('alarm', { groupId: 'frame', activity: 'error' }),
        ],
        edges: [owns('centre', 'owner'), owns('owner', 'selection')],
        groups: [{ id: 'frame', label: 'Frame', collapsed: true }],
        centreId: 'centre',
      };
      const closed = shapeGraph(input);
      expect(closed.holder.has('owner')).toBe(true);

      const shaped = shapeGraph({ ...input, ...selection });
      expect(ids(shaped.nodes)).toEqual(
        expect.arrayContaining(['centre', 'owner', 'selection', 'alarm']),
      );
      expect(shaped.members.get(onlyForm(shaped, 'summary').id)).toEqual(['other-a', 'other-b']);
      expect(shaped.edges.map(({ from, to }) => [from, to])).toEqual(
        expect.arrayContaining([
          ['centre', 'owner'],
          ['owner', 'selection'],
        ]),
      );
      expectAccounting(input, shaped);
    },
  );

  it('protects the first shortest path by edge id, including a later parallel edge and the first valid selection', () => {
    const input = {
      nodes: [node('centre'), ...['a', 'b', 'target'].map((id) => node(id, { groupId: 'frame' }))],
      groups: [{ id: 'frame', label: 'Frame', collapsed: true }],
      edges: [
        edge('pick', 'missing', 'a'),
        edge('m', 'centre', 'a'),
        edge('z', 'centre', 'b'),
        edge('a', 'b', 'centre'),
        edge('0', 'a', 'target'),
        edge('y', 'b', 'target'),
        edge('pick', 'target', 'target'),
        edge('pick', 'a', 'a'),
      ],
      centreId: 'centre',
      selectedEdgeId: 'pick',
    };
    const shaped = shapeGraph(input);
    // The first hop through b wins even though a has the lower id on the last hop.
    expect([...shaped.holder.keys()]).toEqual(['a']);
    expect(shaped.edges.find(({ id }) => id === 'pick')).toMatchObject({
      from: 'target',
      to: 'target',
    });
    expectAccounting(input, shaped);
  });

  it('reconnects both directions through a closed group and restores the original endpoints when reopened', () => {
    const group = { id: 'frame', label: 'Frame', collapsed: true } satisfies GraphGroup;
    const input = {
      nodes: [
        node('before'),
        node('after'),
        node('first', { groupId: group.id, live: true }),
        node('second', { groupId: group.id, live: true }),
      ],
      edges: [
        edge('entry', 'before', 'first', { role: 'flow' }),
        edge('exit', 'second', 'after', { role: 'flow' }),
      ],
      groups: [group],
    };
    const shaped = shapeGraph(input);
    const summary = onlyForm(shaped, 'summary');
    expect(summary).toMatchObject({ kind: 'host', state: 'group' });
    expect(summary.label).toContain('Frame');
    expect(summary.live).not.toBe(true);
    expect(shaped.groupForSummary.get(summary.id)).toBe(group.id);
    expect(shaped.members.get(summary.id)).toEqual(['first', 'second']);
    expect(shaped.edges.map(({ from, to }) => [from, to])).toEqual(
      expect.arrayContaining([
        ['before', summary.id],
        [summary.id, 'after'],
      ]),
    );
    expect(shaped.reductions.collapsed).toBe(1);
    expectAccounting(input, shaped);

    const open = shapeGraph({ ...input, groups: [{ ...group, collapsed: false }] });
    expect(ids(open.nodes)).toEqual(ids(input.nodes));
    expect(open.edges.map(({ from, to }) => [from, to])).toEqual(
      expect.arrayContaining([
        ['before', 'first'],
        ['second', 'after'],
      ]),
    );
  });

  it('draws two frame levels and folds deeper labels into the inner frame in path order', () => {
    const input = {
      nodes: [
        node('a', { groupId: 'outer' }),
        node('b', { groupId: 'child' }),
        node('c', { groupId: 'leaf' }),
      ],
      edges: [owns('a', 'b'), owns('b', 'c')],
      groups: [
        { id: 'leaf', label: 'Leaf', parentId: 'child' },
        { id: 'inner', label: 'Inner', parentId: 'outer' },
        { id: 'outer', label: 'Outer' },
        { id: 'child', label: 'Child', parentId: 'inner' },
      ],
    };
    const shaped = shapeGraph(input);
    expect(shaped.groups.map(({ id, parentId, label }) => [id, parentId, label])).toEqual([
      ['inner', 'outer', 'Inner / Child / Leaf'],
      ['outer', undefined, 'Outer'],
    ]);
    expect(shaped.nodes.map(({ id, groupId }) => [id, groupId])).toEqual([
      ['a', 'outer'],
      ['b', 'inner'],
      ['c', 'inner'],
    ]);
    expectAccounting(input, shaped);
    expect(
      shapeGraph({
        nodes: shuffle(input.nodes),
        edges: shuffle(input.edges),
        groups: shuffle(input.groups),
      }),
    ).toEqual(shaped);
    expectListParity(input);

    const groups = input.groups.map((group) =>
      group.id === 'leaf' ? { ...group, label: 'Leaf'.repeat(64) } : group,
    );
    const label = shapeGraph({ ...input, groups }).groups.find(({ id }) => id === 'inner')!.label;
    expect(label).toContain('Inner');
    expect(label.length).toBeLessThanOrEqual(96);
  });

  it('flattens nested closed groups without losing a docked member or double-counting any fold', () => {
    const input = {
      nodes: [
        node('outside'),
        node('direct', { groupId: 'outer' }),
        node('deep', { groupId: 'inner' }),
        node('settings', { groupId: 'outer' }),
      ],
      edges: [
        owns('outside', 'direct'),
        owns('outside', 'deep'),
        edge('reads', 'direct', 'settings'),
      ],
      groups: [
        { id: 'inner', label: 'Inner', parentId: 'middle', collapsed: true },
        { id: 'middle', label: 'Middle', parentId: 'outer' },
        { id: 'outer', label: 'Outer', collapsed: true },
      ],
    };
    const shaped = shapeGraph(input);
    const summary = onlyForm(shaped, 'summary');
    expect(shaped.groupForSummary.get(summary.id)).toBe('outer');
    expect(shaped.members.get(summary.id)).toEqual(['deep', 'direct', 'settings']);
    expect(shaped.reductions).toEqual({
      docked: 1,
      stacked: 0,
      collapsed: 1,
      merged: 1,
      overBudget: 0,
    });
    expectAccounting(input, shaped);
    expectListParity(input);
  });

  it('merges parallel links but keeps the return link and every original adjacency in the list', () => {
    const input = {
      nodes: [node('client'), node('server')],
      edges: [
        edge('create', 'client', 'server', { role: 'flow', label: 'creates', strength: 'weak' }),
        edge('read', 'client', 'server', { role: 'flow', label: 'reads', strength: 'weak' }),
        edge('reply', 'server', 'client', { role: 'flow', label: 'replies', strength: 'weak' }),
      ],
    };
    const shaped = shapeGraph(input);
    expect(shaped.edges).toHaveLength(2);
    const forward = shaped.edges.find(({ from, to }) => from === 'client' && to === 'server');
    expect(shaped.bundles.get(forward?.id ?? '')).toEqual(['create', 'read']);
    expect(shaped.edges).toEqual(
      expect.arrayContaining([expect.objectContaining({ from: 'server', to: 'client' })]),
    );
    expect(shaped.reductions.merged).toBe(1);
    expectAccounting(input, shaped);
    expectListParity(input);
  });

  it('orders lines and members by UTF-16 id while retaining the first valid edge and its orientation within the best role', () => {
    const left = node('\u{10000}');
    const right = node('\ue000');
    const first = edge('\u{10000}', right.id, left.id, {
      directed: false,
      role: 'flow',
      label: 'first',
    });
    const weak = edge('!', left.id, right.id, {
      directed: false,
      role: 'hierarchy',
      strength: 'weak',
    });
    const shaped = shapeGraph({
      nodes: [right, left, node(left.id, { label: 'ignored' })],
      edges: [
        edge(first.id, left.id, 'missing'),
        edge('\ue000', left.id, right.id, { directed: false, role: 'flow' }),
        first,
        edge('b', left.id, right.id, { directed: false }),
        edge(first.id, left.id, right.id, { directed: false, role: 'hierarchy' }),
        weak,
        edge('a', left.id, right.id, { directed: false, role: 'placement' }),
      ],
    });
    expect(shaped.nodes).toEqual([left, right]);
    expect(shaped.edges).toEqual([weak, { ...first, label: '×4' }]);
    expect([...shaped.bundles]).toEqual([
      ['!', ['!']],
      [first.id, ['a', 'b', '\u{10000}', '\ue000']],
    ]);
  });

  it('bundles parallel links only within the same state and comparison mark', () => {
    const link = (id: string, state: CanvasEdge['state'], mark?: CanvasEdge['mark']) =>
      edge(id, 'client', 'server', { role: 'flow', state, mark });
    const input = {
      nodes: [node('client'), node('server')],
      edges: [
        link('active-a', 'present'),
        link('active-b', 'present'),
        link('added', 'present', 'added'),
        link('changed-a', 'present', 'changed'),
        link('changed-b', 'present', 'changed'),
        link('gone-a', 'removed'),
        link('gone-b', 'removed'),
        link('marked', 'present', 'removed'),
        link('seen', 'last-seen'),
        link('unavailable', 'unavailable'),
      ],
    };
    const shaped = shapeGraph(input);
    expect(
      shaped.edges.map(({ id, state, mark }) => [state, mark, shaped.bundles.get(id)]),
    ).toEqual([
      ['present', undefined, ['active-a', 'active-b']],
      ['present', 'added', ['added']],
      ['present', 'changed', ['changed-a', 'changed-b']],
      ['removed', undefined, ['gone-a', 'gone-b']],
      ['present', 'removed', ['marked']],
      ['last-seen', undefined, ['seen']],
      ['unavailable', undefined, ['unavailable']],
    ]);
    expect(shaped.reductions.merged).toBe(3);
    expect(shapeGraph({ ...input, edges: shuffle(input.edges) })).toEqual(shaped);
    expectListParity(input);
  });

  it('keeps a private equivalent pair connected by a double line instead of docking one end', () => {
    const shaped = shapeGraph({
      nodes: [node('a'), node('b')],
      edges: [edge('link', 'a', 'b', { equivalent: true })],
    });
    expect(shaped.edges).toEqual([
      expect.objectContaining({ from: 'a', to: 'b', equivalent: true }),
    ]);
  });

  it.each([
    { second: true, double: true },
    { second: false, double: false },
    { second: undefined, double: false },
  ])(
    'draws a double line across a closed frame only when every link agrees: %j',
    ({ second, double }) => {
      const shaped = shapeGraph({
        nodes: [node('outside'), node('a', { groupId: 'frame' }), node('b', { groupId: 'frame' })],
        edges: [
          edge('first', 'outside', 'a', { directed: false, equivalent: true }),
          edge('second', 'b', 'outside', { directed: false, equivalent: second }),
        ],
        groups: [{ id: 'frame', label: 'Frame', collapsed: true }],
      });
      const summary = onlyForm(shaped, 'summary');
      expect(shaped.bundles.get('first')).toEqual(['first', 'second']);
      expect(shaped.edges).toEqual([
        expect.objectContaining({ from: 'outside', to: summary.id, equivalent: double }),
      ]);
    },
  );

  it('keeps a distinct sibling out of a stack of equivalent peers', () => {
    const peers = ['a', 'b', 'c', 'd', 'other'].map((id) => node(id));
    const shaped = shapeGraph({
      nodes: [node('owner'), node('target'), ...peers],
      edges: peers.flatMap(({ id }) => [
        owns('owner', id),
        edge(id, id, 'target', { equivalent: id !== 'other' }),
      ]),
    });
    const stack = onlyForm(shaped, 'stack');
    expect(shaped.members.get(stack.id)).toEqual(['a', 'b', 'c', 'd']);
    expect(shaped.edges.find(({ from }) => from === stack.id)?.equivalent).toBe(true);
  });

  it('merges directed self-loops in flow, lists each from both ends, and still omits them in rings', () => {
    const input = {
      nodes: [node('worker')],
      edges: [
        edge('retry', 'worker', 'worker', { role: 'flow', label: 'retries' }),
        edge('resume', 'worker', 'worker', { role: 'flow', label: 'resumes' }),
      ],
      centreId: 'worker',
      kinds: FLOW_KINDS,
    };
    const shaped = shapeGraph(input);
    expect(shaped.edges).toEqual([expect.objectContaining({ from: 'worker', to: 'worker' })]);
    expect(shaped.bundles.get(shaped.edges.at(0)!.id)).toEqual(['resume', 'retry']);
    expect(shaped.reductions.merged).toBe(1);
    expectListParity(input);
    const flow = graphRows({ ...input, layout: 'flow' }).at(0)!;
    for (const connection of flow.connections) {
      expect(connection.text).toMatch(/one of 2 merged/i);
    }

    const [ring] = graphRows({ ...input, layout: 'rings' });
    expect(ring?.connections).toEqual([]);
  });

  it('uses the default draw limit for non-finite budgets', () => {
    const input = {
      nodes: Array.from({ length: 251 }, (_, index) => node(`peer-${index}`)),
      edges: [],
    };
    const baseline = shapeGraph(input);
    expect(baseline.nodes).toHaveLength(250);
    expect(baseline.reductions.overBudget).toBe(1);
    expectAccounting(input, baseline);

    for (const budget of [Number.NaN, Number.POSITIVE_INFINITY, Number.NEGATIVE_INFINITY]) {
      expect(shapeGraph({ ...input, budget }), `budget: ${budget}`).toEqual(baseline);
    }
  });

  it.each([0, 1])('respects an explicit draw budget of %i', (budget) => {
    const input = { nodes: [node('a'), node('b')], edges: [], budget };
    const shaped = shapeGraph(input);
    expect(shaped.nodes).toHaveLength(budget);
    expectAccounting(input, shaped);
  });

  it('collapses the largest healthy group first to meet a budget', () => {
    const members = (groupId: string, count: number) =>
      Array.from({ length: count }, (_, index) =>
        node(`${groupId}-${index}`, { kind: `kind-${index}`, groupId }),
      );
    const input = {
      nodes: [
        ...members('a-small', 2),
        ...members('z-large', 4),
        ...members('m-troubled', 4),
        node('alarm', { groupId: 'm-troubled', activity: 'error' }),
      ],
      edges: [],
      groups: [
        { id: 'a-small', label: 'Small' },
        { id: 'z-large', label: 'Large' },
        { id: 'm-troubled', label: 'Troubled' },
      ],
      budget: 9,
    };
    const shaped = shapeGraph(input);
    expect(shaped.groupForSummary.get(onlyForm(shaped, 'summary').id)).toBe('z-large');
    expect(shaped.reductions).toMatchObject({ collapsed: 3, overBudget: 0 });
    expectAccounting(input, shaped);
  });

  it('prices an outer frame with its descendants even when closing its child alone would meet the budget', () => {
    const input = {
      nodes: [
        node('direct', { groupId: 'outer' }),
        node('first', { groupId: 'inner' }),
        node('second', { groupId: 'inner' }),
      ],
      edges: [],
      groups: [
        { id: 'inner', label: 'Inner', parentId: 'outer' },
        { id: 'outer', label: 'Outer' },
      ],
      budget: 2,
    };
    const shaped = shapeGraph(input);
    const summary = onlyForm(shaped, 'summary');
    expect(shaped.groupForSummary.get(summary.id)).toBe('outer');
    expect(shaped.members.get(summary.id)).toEqual(['direct', 'first', 'second']);
    expect(shaped.reductions.collapsed).toBe(2);
    expectAccounting(input, shaped);
  });

  it('counts only surviving parallel links after the budget closes a frame and drops a neighbour', () => {
    const input = {
      nodes: [
        node('centre'),
        node('first', { groupId: 'frame' }),
        node('second', { groupId: 'frame' }),
        node('spare'),
      ],
      edges: [
        owns('centre', 'first'),
        owns('centre', 'second'),
        owns('first', 'second'),
        edge('reply', 'second', 'centre', { role: 'flow' }),
        edge('one', 'first', 'spare', { role: 'flow' }),
        edge('two', 'second', 'spare', { role: 'flow' }),
      ],
      centreId: 'centre',
      groups: [{ id: 'frame', label: 'Frame' }],
      budget: 2,
    };
    const shaped = shapeGraph(input);
    const summary = onlyForm(shaped, 'summary');
    expect(shaped.overflow).toEqual(['spare']);
    expect(shaped.edges.map(({ from, to, id }) => [from, to, shaped.bundles.get(id)])).toEqual([
      ['centre', summary.id, ['centre:first', 'centre:second']],
      [summary.id, 'centre', ['reply']],
    ]);
    expect(shaped.bundles.size).toBe(2);
    expect(shaped.reductions.merged).toBe(1);
    expectAccounting(input, shaped);
    expectListParity(input);
  });

  it('counts only unplaced originals as over budget after earlier reductions', () => {
    const input = {
      nodes: [
        node('centre'),
        node('selected'),
        node('alarm', { activity: 'error' }),
        node('settings'),
        node('spare-a'),
        node('spare-b'),
      ],
      edges: [owns('centre', 'selected'), edge('uses', 'centre', 'settings')],
      centreId: 'centre',
      selectedId: 'selected',
      budget: 3,
    };
    const shaped = shapeGraph(input);
    expect(ids(shaped.nodes)).toEqual(['alarm', 'centre', 'selected']);
    expect(shaped.overflow).toEqual(['spare-a', 'spare-b']);
    expect(shaped.reductions).toEqual({
      docked: 1,
      stacked: 0,
      collapsed: 0,
      merged: 0,
      overBudget: 2,
    });
    expectAccounting(input, shaped);
  });

  it('keeps over-budget nodes and their connections in the public list', () => {
    const peers = Array.from({ length: 251 }, (_, index) =>
      node(`peer-${index}`, { kind: `kind-${index}` }),
    );
    const input = {
      nodes: [node('centre'), ...peers],
      edges: peers.map(({ id }) => owns('centre', id)),
      centreId: 'centre',
    };
    const shaped = shapeGraph(input);
    expect(shaped.reductions.overBudget).toBe(2);
    expectAccounting(input, shaped);
    expectListParity(input);
  });

  it('does not give a synthetic holder the id of an original node', () => {
    const siblings = ['a', 'b', 'c', 'd'].map((id) => node(id));
    const input = {
      nodes: [
        node('owner'),
        ...siblings,
        node('inner-a', { groupId: 'frame' }),
        node('inner-b', { groupId: 'frame' }),
      ],
      edges: siblings.map(({ id }) => owns('owner', id)),
      groups: [{ id: 'frame', label: 'Frame', collapsed: true }],
    };
    const baseline = shapeGraph(input);
    const originals = [onlyForm(baseline, 'stack'), onlyForm(baseline, 'summary')].map(({ id }) =>
      node(id, { label: `Original ${id}` }),
    );
    const colliding = { ...input, nodes: [...input.nodes, ...originals] };
    const shaped = shapeGraph(colliding);
    for (const original of originals) {
      expect(shaped.nodes.filter(({ id }) => id === original.id)).toEqual([
        expect.objectContaining({ label: original.label }),
      ]);
    }

    expect(shaped.members.get(onlyForm(shaped, 'stack').id)).toEqual(ids(siblings));
    expect(shaped.members.get(onlyForm(shaped, 'summary').id)).toEqual(['inner-a', 'inner-b']);
    expectAccounting(colliding, shaped);
  });

  it('accounts for cycles in both connection and group ids regardless of input order', () => {
    const input = {
      nodes: [
        node('a', { groupId: 'one' }),
        node('b', { groupId: 'two' }),
        node('c', { groupId: 'self' }),
      ],
      edges: [owns('a', 'b'), owns('b', 'c'), owns('c', 'a')],
      groups: [
        { id: 'one', label: 'One', parentId: 'two', collapsed: true },
        { id: 'two', label: 'Two', parentId: 'one' },
        { id: 'self', label: 'Self', parentId: 'self', collapsed: true },
      ],
      centreId: 'a',
      selectedId: 'c',
    };
    const shaped = shapeGraph(input);
    expect(ids(shaped.nodes)).toEqual(expect.arrayContaining(['a', 'c']));
    expectAccounting(input, shaped);
    expect(
      shapeGraph({
        ...input,
        nodes: shuffle(input.nodes),
        edges: shuffle(input.edges),
        groups: shuffle(input.groups),
      }),
    ).toEqual(shaped);
    expectListParity(input);
  });

  for (const [name, makeGraph] of Object.entries(graphScenarios)) {
    it(`${name} stays within the draw budget and keeps original list membership and adjacency`, () => {
      const { nodes, edges, groups } = makeGraph();
      const input = { nodes, edges, groups, centreId: nodes[0]?.id, selectedId: nodes.at(-1)?.id };
      const shaped = shapeGraph(input);
      expect(shaped.nodes.length).toBeLessThanOrEqual(250);
      const protectedIds = nodes.filter(
        ({ id, activity }) =>
          id === input.centreId ||
          id === input.selectedId ||
          activity === 'error' ||
          activity === 'attention',
      );
      expect(ids(shaped.nodes)).toEqual(expect.arrayContaining(ids(protectedIds)));
      expectAccounting(input, shaped);
      expect(
        shapeGraph({
          ...input,
          nodes: shuffle(nodes),
          edges: shuffle(edges),
          groups: shuffle(groups),
        }),
      ).toEqual(shaped);
      expectListParity(input);
    });
  }
});

describe('what an opened card would fold now', () => {
  const leaves = Array.from({ length: 6 }, (_, i) =>
    node(`leaf-${i}`, { groupId: 'outer', step: 2 }),
  );
  // Over the drawing limit by far in the subframe, with cards too unlike to stack: the budget folds that frame, and would fold the outer one too if the failing card were not in it.
  const many = Array.from({ length: 260 }, (_, i) =>
    node(`card-${i}`, { kind: `kind-${i}`, groupId: 'sub', step: 2 }),
  );
  const root = node('root', { kind: 'application', groupId: 'outer', step: 0 });
  const input: ShapeInput = {
    nodes: [
      root,
      ...leaves,
      node('bad', { kind: 'store', groupId: 'outer', activity: 'error' }),
      ...many,
    ],
    edges: [...leaves, ...many].map(({ id }) => owns('root', id)),
    groups: [
      { id: 'outer', label: 'Outer' },
      { id: 'sub', label: 'Sub', parentId: 'outer' },
    ],
  };

  const reopened = (
    base: ShapeInput,
    stackId: string,
    members: readonly string[],
    more: ReadonlyArray<[string, GraphOpening]> = [],
  ) => {
    const openings = new Map<string, GraphOpening>([
      [stackId, { members, docked: false }],
      ...more,
    ]);
    return shapeOpened({ ...base, openings, expanded: openedIds(openings) });
  };

  it.each([
    ['', undefined],
    [', with one of its members selected', 'leaf-0'],
  ])('reports the stack and not the frame round it above the drawing limit%s', (_, selectedId) => {
    const stackId = onlyForm(shapeGraph(input), 'stack').id;
    const shaped = reopened({ ...input, selectedId }, stackId, ids(leaves));
    expect([...shaped.refold!.get(stackId)!].sort()).toEqual(ids(leaves));
  });

  it('counts a member whose own docked set is open too', () => {
    const five = leaves.slice(0, 5);
    const base: ShapeInput = {
      nodes: [root, ...five, node('key', { kind: 'settings', groupId: 'outer' })],
      edges: [
        ...five.map(({ id }) => owns('root', id)),
        edge('reads', 'leaf-0', 'key', { role: 'reference' }),
      ],
      groups: [{ id: 'outer', label: 'Outer' }],
    };
    const stackId = onlyForm(shapeGraph(base), 'stack').id;
    const shaped = reopened(
      base,
      stackId,
      [...ids(five), 'key'],
      [['leaf-0', { members: ['key'], docked: true }]],
    );
    expect([...shaped.refold!.get(stackId)!].sort()).toEqual(ids(five));
    expect(shaped.refold!.get('leaf-0')).toEqual(['key']);
  });

  it('shapes once, however many cards are open', () => {
    let reads = 0;
    const counted = node('counted');
    Object.defineProperty(counted, 'activity', {
      enumerable: true,
      get: () => {
        reads += 1;
        return undefined;
      },
    });
    const parents = Array.from({ length: 20 }, (_, i) =>
      node(`parent-${i}`, { kind: 'application' }),
    );
    const children = parents.flatMap((parent) =>
      Array.from({ length: 4 }, (_, i) => node(`${parent.id}-${i}`)),
    );
    const base: ShapeInput = {
      nodes: [counted, ...parents, ...children],
      edges: parents.flatMap((parent) =>
        [0, 1, 2, 3].map((i) => owns(parent.id, `${parent.id}-${i}`)),
      ),
    };
    const stacks = shapeGraph(base).nodes.filter(({ form }) => form === 'stack');
    expect(stacks).toHaveLength(20);
    const once = reads;
    reads = 0;
    const openings = new Map<string, GraphOpening>(
      stacks.map(({ id }) => [id, { members: shapeGraph(base).members.get(id)!, docked: false }]),
    );
    reads = 0;
    const shaped = shapeOpened({ ...base, openings, expanded: openedIds(openings) });
    expect(reads).toBe(once);
    expect(shaped.refold!.size).toBe(20);
  });
});

describe('closing a card the budget made', () => {
  type Case = { readonly input: ShapeInput; readonly id: string; readonly opening: GraphOpening };

  const open = ({ input, id, opening }: Case) => {
    const openings = new Map([[id, opening]]);
    return shapeOpened({ ...input, openings, expanded: openedIds(openings) });
  };

  // What the canvas offers, and what closing really does: the same members, or nothing where fewer than two would fold.
  const offered = (at: Case) => {
    const failing = new Set(
      at.input.nodes.filter(({ activity }) => activity === 'error').map(({ id }) => id),
    );
    const members = (open(at).refold!.get(at.id) ?? []).filter((id) => !failing.has(id));
    return members.length > 1 ? [...members].sort() : [];
  };

  const closed = ({ input, opening }: Case) => {
    const shaped = shapeGraph(input);
    const members = opening.members.filter(
      (id) =>
        shaped.holder.has(id) &&
        !id.startsWith('key-') &&
        input.nodes.some((node) => node.id === id),
    );
    return members.length > 1 ? members.sort() : [];
  };

  const families = (
    counts: readonly number[],
    budget: number,
    failing: ReadonlySet<string> = new Set(),
  ): ShapeInput => {
    const parents = counts.map((_, i) => node(`parent-${i}`, { kind: 'application' }));
    const children = counts.flatMap((count, i) =>
      Array.from({ length: count }, (__, k) =>
        node(`parent-${i}-${k}`, failing.has(`parent-${i}-${k}`) ? { activity: 'error' } : {}),
      ),
    );
    return {
      budget,
      nodes: [...parents, ...children],
      edges: children.map(({ id }) => owns(id.slice(0, id.lastIndexOf('-')), id)),
    };
  };

  /** Opens the first card the budget made of a family, then changes the input under it. */
  const budgetCard = (
    before: ShapeInput,
    after: (members: readonly string[]) => ShapeInput,
  ): Case | undefined => {
    const shaped = shapeGraph(before);
    const id = shaped.nodes.find((node) => node.id.startsWith('siblings:'))?.id;
    if (id === undefined) {
      return undefined;
    }

    const members = shaped.members.get(id)!;
    return { input: after(members), id, opening: { members, docked: false } };
  };

  const without = (input: ShapeInput, gone: ReadonlySet<string>): ShapeInput => ({
    ...input,
    nodes: input.nodes.filter(({ id }) => !gone.has(id)),
    edges: input.edges.filter(({ to }) => !gone.has(to)),
  });

  it('offers nothing when the budget no longer needs a family too small to stack', () => {
    const at = budgetCard(families([3, 3, 3], 10), (members) =>
      without(families([3, 3, 3], 10), new Set(members.slice(2))),
    )!;
    expect(closed(at)).toEqual([]);
    expect(offered(at)).toEqual([]);
  });

  it('offers the members that stack on their own once the input is within the limit', () => {
    // Five alike, and three that each have another side connection: only the budget puts them on one card.
    const base = families([8], 3);
    const sinks = ['x', 'y', 'z'].map((id) => node(id, { kind: 'store' }));
    const side = (from: string, to: string) =>
      edge(`${from}~${to}`, from, to, { role: 'reference' });
    const input: ShapeInput = {
      ...base,
      nodes: [...base.nodes, ...sinks],
      edges: [
        ...base.edges,
        side('parent-0-5', 'x'),
        side('parent-0-6', 'y'),
        side('parent-0-7', 'z'),
        side('x', 'y'),
        side('y', 'z'),
        side('z', 'x'),
      ],
    };
    const at = budgetCard(input, () => ({ ...input, budget: input.nodes.length }))!;
    expect(at.opening.members).toHaveLength(8);
    expect(closed(at)).toHaveLength(5);
    expect(offered(at)).toEqual(closed(at));
  });

  it('offers what closing does, over random families, budgets, failures and departures', () => {
    let seed = 1;
    const random = (below: number) => {
      seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0;
      return Math.floor((seed / 0x100000000) * below);
    };

    const sinks = ['x', 'y'].map((id) => node(id, { kind: 'store' }));
    const side = (from: string, to: string) =>
      edge(`${from}~${to}`, from, to, { role: 'reference' });
    const wrong: string[] = [];
    let compared = 0;
    for (let run = 0; run < 3000; run += 1) {
      const counts = Array.from({ length: 1 + random(4) }, () => 2 + random(9));
      const all = counts.flatMap((count, i) =>
        Array.from({ length: count }, (_, k) => `parent-${i}-${k}`),
      );
      const failing = new Set(all.filter(() => random(12) === 0));
      const sided = all
        .filter(() => random(8) === 0)
        .map((id) => side(id, random(2) === 0 ? 'x' : 'y'));
      const keyed = all.filter(() => random(12) === 99);
      const framed = new Set(counts.flatMap((_, i) => (random(3) === 99 ? [String(i)] : [])));
      const plain = families(counts, 3, failing);
      const whole: ShapeInput = {
        ...plain,
        groups: [...framed].map((i) => ({ id: `frame-${i}`, label: `Frame ${i}` })),
        nodes: [
          ...plain.nodes,
          ...sinks,
          ...keyed.map((id) => node(`key-${id}`, { kind: 'settings' })),
        ].map((item) => {
          const family = /(?:parent-)(\d+)/u.exec(item.id)?.[1];
          return family !== undefined && framed.has(family)
            ? { ...item, groupId: `frame-${family}` }
            : item;
        }),
        edges: [
          ...plain.edges,
          side('x', 'y'),
          side('y', 'x'),
          ...sided,
          ...keyed.map((id) => side(id, `key-${id}`)),
        ],
      };
      const before = {
        ...whole,
        budget: Math.max(3, whole.nodes.length - 1 - random(whole.nodes.length - 2)),
      };
      const at = budgetCard(before, (members) => {
        const gone = new Set(members.filter(() => random(3) === 0));
        return { ...without(before, gone), budget: before.budget + random(9) - 4 };
      });
      // A budget too small even for the folded cards evicts some at the end, an opened family's card among them: that is no fold to offer.
      if (at === undefined || shapeGraph(at.input).overflow.length > 0) {
        continue;
      }

      compared += 1;
      const [says, does] = [offered(at), closed(at)];
      if (says.join() !== does.join()) {
        wrong.push(`run ${run}: offered ${says.join()} but closing folds ${does.join()}`);
      }
    }

    expect(compared).toBeGreaterThan(300);
    expect(wrong).toEqual([]);
  });
});
