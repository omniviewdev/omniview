import { describe, expect, it } from 'vitest';
import { groupingOf } from './grouping';
import type { GraphLens } from './lenses';
import type { ReadNode } from './read';
import { hueOf, sceneOf, type SceneEdge, type SceneNode } from './scene';

const lens = (options: Partial<GraphLens>): GraphLens => ({
  id: 'test',
  label: 'Test',
  spine: ['flow'],
  groupBy: [],
  lanes: false,
  direction: 'right',
  fold: { dock: false, stackAt: 4 },
  relations: 'all',
  ...options,
});

function node(
  id: string,
  {
    plugin = 'acme',
    connection = 'east',
    type = 'item',
    name = id,
    scope = [],
    depth = 0,
    attributes = {},
  }: {
    plugin?: string;
    connection?: string;
    type?: string;
    name?: string;
    scope?: readonly { dimension: string; value: string }[];
    depth?: number;
    attributes?: Readonly<Record<string, unknown>>;
  } = {},
): SceneNode & ReadNode {
  return {
    id,
    depth,
    attributes,
    state: 'live',
    unobserved: false,
    unresolved: false,
    resource: {
      addressKey: id,
      pluginID: plugin,
      route: { connection },
      reference: { address: { provider: plugin, authority: connection, type, scope, id: name } },
    },
  };
}

const edge = (source: string, target: string, type = 'runs_on'): SceneEdge => ({
  id: JSON.stringify([source, target]),
  source,
  target,
  edge: { source: 0, target: 1, type, from: '', to: '' },
});
const project = (
  options: Partial<GraphLens>,
  nodes: readonly SceneNode[],
  edges: readonly SceneEdge[] = [],
) => groupingOf(lens(options), nodes, edges, (type) => type.toUpperCase(), hueOf);

describe('lens grouping', () => {
  it('keeps distinct connection identities and scopes with identical printed paths, and reuses prefixes', () => {
    const left = {
      plugin: 'a/b',
      connection: 'c',
      scope: [{ dimension: 'region', value: 'north / x' }],
    };
    const right = {
      plugin: 'a',
      connection: 'b/c',
      scope: [{ dimension: 'region', value: 'north / x' }],
    };
    const split = {
      ...left,
      scope: [
        { dimension: 'region', value: 'north' },
        { dimension: 'area', value: 'x' },
      ],
    };
    const result = project({ groupBy: [{ by: 'connection' }, { by: 'scope', dimension: '' }] }, [
      node('a', left),
      node('b', right),
      node('c', split),
      node('d', left),
    ]);
    const group = (id: string) =>
      result.groups.find((frame) => frame.id === result.groupIds.get(id));
    expect(group('a')?.label).toBe('north / x');
    expect(group('c')?.label).toBe('north / x');
    expect(group('a')).toBe(group('d'));
    expect(group('a')).not.toBe(group('c'));
    expect(group('a')?.parentId).toBe(group('c')?.parentId);
    expect(group('a')?.parentId).not.toBe(group('b')?.parentId);
    expect(result.groups.find((frame) => frame.id === group('a')?.parentId)).toMatchObject({
      label: 'c',
      arrange: 'packed',
      hue: hueOf('c'),
    });
  });

  it('folds deeper keys into the inner label and leaves absent facts out of the path', () => {
    const scope = [
      { dimension: 'region', value: 'north' },
      { dimension: 'area', value: 'one' },
    ];
    const result = project(
      {
        groupBy: [
          { by: 'plugin' },
          { by: 'scope', dimension: 'area' },
          { by: 'fact', name: 'team' },
          { by: 'kind' },
        ],
      },
      [node('a', { scope, attributes: { team: 'blue' } }), node('b', { scope }), node('c')],
    );
    const parent = result.groups.find((frame) => frame.label === 'acme');
    expect(parent).toBeDefined();
    expect(
      result.groups
        .filter((frame) => frame.parentId === parent?.id)
        .map((frame) => frame.label)
        .sort(),
    ).toEqual(['ITEM', 'one / ITEM', 'one / blue / ITEM']);
    expect(result.groups.find((frame) => frame.id === result.groupIds.get('a'))?.label).toBe(
      'one / blue / ITEM',
    );
  });

  it('uses the target identity, not its label, and allows overlapping boundaries but only one frame', () => {
    const nodes = [node('b', { name: 'host' }), node('a', { name: 'host' }), node('x'), node('y')];
    const edges = [edge('x', 'b'), edge('x', 'a'), edge('x', 'a'), edge('y', 'b')];
    const relation = { by: 'relation', type: 'runs_on' } as const;
    const options = { spine: [], groupBy: [relation], boundaries: [relation] };
    const result = project(options, nodes, edges);
    expect(result).toEqual(project(options, [...nodes].reverse(), [...edges].reverse()));
    expect(result.groups.map(({ label, kind, arrange }) => [label, kind, arrange])).toEqual([
      ['host', 'placement', 'packed'],
      ['host', 'placement', 'packed'],
    ]);
    expect(result.groupIds.get('x')).not.toBe(result.groupIds.get('y'));
    expect([...result.groupIds.keys()]).toEqual(['x', 'y']);
    expect(result.boundaries.map((boundary) => boundary.memberIds)).toEqual([['x'], ['x', 'y']]);
  });

  it('keeps overlapping selections separate from target-based frames for the same relation', () => {
    const nodes = [node('a', { name: 'same' }), node('b', { name: 'same' }), node('x'), node('y')];
    const edges = [
      edge('a', 'x', 'selects'),
      edge('a', 'y', 'selects'),
      edge('a', 'x', 'selects'),
      edge('b', 'y', 'selects'),
    ];
    const options = {
      groupBy: [{ by: 'relation', type: 'selects' }],
      boundaries: [{ by: 'relation', type: 'selects', group: 'source', kind: 'network' }],
    } as const;
    const result = project(options, nodes, edges);
    expect(result).toEqual(project(options, [...nodes].reverse(), [...edges].reverse()));
    expect(result.groups.map(({ label, kind }) => [label, kind])).toEqual([
      ['x', 'placement'],
      ['y', 'placement'],
    ]);
    expect(result.boundaries.map(({ label, kind, memberIds }) => [label, kind, memberIds])).toEqual(
      [
        ['same', 'network', ['x', 'y']],
        ['same', 'network', ['y']],
      ],
    );
  });

  it('does not turn ambiguous, weak, expired or unavailable connections into selection membership', () => {
    const connection = edge('a', 'x', 'selects');
    const edges = [
      { ...connection, edge: { ...connection.edge, sense: 'symmetric' as const } },
      { ...connection, edge: { ...connection.edge, to: '100' } },
      {
        ...connection,
        edge: { ...connection.edge, via: { kind: 'k', rule: 'r', value: '', strength: 'weak' } },
      },
      edge('a', 'a', 'selects'),
      edge('missing', 'x', 'selects'),
      edge('a', 'missing', 'selects'),
      edge('unresolved', 'x', 'selects'),
      edge('a', 'unresolved', 'selects'),
    ];
    const nodes = [node('a'), node('x'), { ...node('unresolved'), unresolved: true }];
    const result = project(
      { boundaries: [{ by: 'relation', type: 'selects', group: 'source' }] },
      nodes,
      edges,
    );
    expect(result.boundaries).toEqual([]);
  });

  it('does not invent a network for an absent or incomplete scope path', () => {
    const nodes = [
      node('outside'),
      node('empty', { scope: [{ dimension: 'area', value: ' ' }] }),
      node('partial', {
        scope: [
          { dimension: 'region', value: '' },
          { dimension: 'area', value: 'edge' },
        ],
      }),
      node('inside', {
        scope: [
          { dimension: 'region', value: 'east' },
          { dimension: 'area', value: 'edge' },
        ],
      }),
    ];
    const result = project({ groupBy: [{ by: 'scope', dimension: '', kind: 'network' }] }, nodes);
    expect([...result.groupIds.keys()]).toEqual(['inside']);
    expect(result.groups).toMatchObject([{ label: 'east / edge', kind: 'network' }]);
  });

  it('projects only recorded scalars and distinguishes numbers, strings and booleans without losing zero or false', () => {
    const fact = { by: 'fact', name: 'team.code' } as const;
    const nodes = [0, '0', false, '', null, ['nested'], { secret: 'private' }].map((value, index) =>
      node(String(index), { attributes: { 'team.code': value } }),
    );
    const result = project(
      { groupBy: [fact], boundaries: [fact, fact, { by: 'fact', name: 'constructor' }] },
      nodes,
    );
    expect([...result.groupIds.keys()]).toEqual(['0', '1', '2']);
    expect(result.groupIds.get('0')).not.toBe(result.groupIds.get('1'));
    expect(result.boundaries.map(({ label }) => label).sort()).toEqual([
      'team.code=0',
      'team.code=0',
      'team.code=false',
    ]);
    expect(result.boundaries.flatMap(({ memberIds }) => memberIds).sort()).toEqual(['0', '1', '2']);
  });

  it('numbers visible depths from upstream to downstream and names each lane by its distinct kinds', () => {
    const nodes = [
      node('x', { depth: 2 }),
      node('y', { type: 'base', depth: -2 }),
      node('a'),
      node('b'),
      node('c', { type: 'box' }),
    ];
    const result = project({ lanes: true }, nodes);
    expect(result.lanes).toEqual([
      { tier: 0, label: 'BASE' },
      { tier: 1, label: 'BOX, ITEM' },
      { tier: 2, label: 'ITEM' },
    ]);
    expect(Object.fromEntries(result.tiers)).toEqual({ x: 2, y: 0, a: 1, b: 1, c: 1 });
    expect(project({ lanes: false }, nodes).tiers.size).toBe(0);
  });

  it('never derives a frame, tag or lane from a stub, missing reference, hidden target or unresolved end', () => {
    const hidden = node('private-key', {
      type: 'private-kind',
      depth: 4,
      name: 'private-name',
      attributes: { team: 'private-fact' },
    });
    const nodes: ReadNode[] = [
      node('centre'),
      { ...hidden, stub: { plugin: 'private-plugin', type: 'private-type' } },
      { ...hidden, resource: { ...hidden.resource, reference: null } },
      { ...hidden, unresolved: true },
      node('private-filtered', { type: 'private-filtered' }),
    ];
    const by = [
      { by: 'relation', type: 'runs_on' },
      { by: 'fact', name: 'team' },
    ] as const;
    const result = sceneOf(
      {
        nodes,
        edges: [1, 2, 3, 4].map((target) => ({
          source: 0,
          target,
          type: 'runs_on',
          from: '',
          to: '',
        })),
        coverage: { unobserved: [] },
        truncation: { truncated: false, causes: [] },
      },
      {
        lens: lens({ lanes: true, groupBy: by, boundaries: by }),
        hiddenKinds: new Set(['private-filtered']),
        hiddenRelationships: new Set(),
        showRemoved: true,
        kindName: (type) => type,
        words: { relationship: (type) => type, stateLabel: () => 'Unknown' },
      },
    );
    expect(result.groups).toEqual([]);
    expect(result.boundaries).toEqual([]);
    expect(result.lanes).toEqual([{ tier: 0, label: 'item' }]);
    expect(result.nodes.find(({ id }) => id === 'private-key')?.tier).toBeUndefined();
  });
});
