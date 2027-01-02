import { describe, expect, it } from 'vitest';
import type { GraphTypeHint } from '../visuals/types';
import { graphVisuals } from './hints.fixtures';
import { graphHintAttributes, graphLenses, sceneOf, type SceneOptions } from './index';
import type { ReadEdge, ReadNeighbourhood, ReadNode } from './read';

// What a resource leads to and the host does not have. It is drawn on two grounds that the host tells, and on nothing less.

const RECORD = 'dns.records';
const BALANCER = 'lb.balancers';
const node = (type: string, id: string, depth: number, over: Partial<ReadNode> = {}): ReadNode => ({
  resource: {
    pluginID: 'acme',
    route: { connection: 'prod' },
    reference: { address: { provider: 'acme', authority: 'a', type, scope: [], id } },
    addressKey: `${type}/${id}`,
  },
  depth,
  state: 'live',
  unresolved: false,
  ...over,
});
const record = (id: string, name: string | undefined, over: Partial<ReadNode> = {}) =>
  node(RECORD, id, 1, {
    unanswered: ['exposes'],
    attributes: name === undefined ? {} : { targetName: name },
    ...over,
  });
const edge = (type: string, source: number, target: number): ReadEdge => ({
  type,
  source,
  target,
  from: '1000',
  to: '',
  sense: 'forward',
});
const ZONE = node('dns.zones', 'example.test', 0);
const LISTED = [{ plugin: 'acme', connection: 'prod', types: [RECORD, BALANCER] }];
function read(
  records: readonly ReadNode[],
  over: Partial<ReadNeighbourhood> = {},
): ReadNeighbourhood {
  return {
    nodes: [ZONE, ...records],
    edges: records.map((_, index) => edge('owns', 0, index + 1)),
    coverage: { unobserved: [], listed: LISTED },
    truncation: { truncated: false, causes: [] },
    ...over,
  };
}

const missing = {
  fact: 'targetName',
  label: 'Load balancer',
  relations: ['exposes'],
  types: [BALANCER],
};
const packs = (...types: ReadonlyArray<Partial<GraphTypeHint>>) =>
  graphVisuals([
    [
      { provider: 'acme', type: RECORD },
      { types: types.map((one) => ({ target: { provider: 'acme', type: RECORD }, ...one })) },
    ],
  ]);
const options: SceneOptions = {
  hiddenKinds: new Set(),
  hiddenRelationships: new Set(),
  showRemoved: true,
  kindName: (type) => type,
  words: {
    relationship: (type) => type,
    stateLabel: (state) => state,
    missing: { label: 'Not found', detail: 'Nothing here has this name.' },
  },
  layout: 'flow',
  missing: true,
  graphVisuals: packs({ missing }),
};
const drawn = (answer: ReadNeighbourhood, over: Partial<SceneOptions> = {}) => {
  const scene = sceneOf(answer, { ...options, ...over });
  const cards = scene.nodes.filter(({ id }) => scene.missing.has(id));
  expect(cards).toHaveLength(scene.missing.size);
  return { scene, cards, lines: scene.edges.filter(({ to }) => scene.missing.has(to)) };
};
const GONE = read([record('www', 'gone-lb.example')]);

describe('something that a resource names and the host does not have', () => {
  it('is one card with the name, the kind in the words of the pack and that it is not found, after the resource, with its line', () => {
    const line = { tone: 'orange', label: 'Weighted' } as const;
    const { scene, cards, lines } = drawn(GONE, { graphVisuals: packs({ missing, line }) });
    expect(cards).toEqual([
      expect.objectContaining({
        label: 'gone-lb.example',
        status: { role: 'attention', label: 'Not found' },
        identifier: 'Nothing here has this name.',
        live: false,
        step: 2,
      }),
    ]);
    expect(scene.kinds[cards[0]!.kind]?.label).toBe('Load balancer');
    expect(lines).toEqual([
      expect.objectContaining({
        from: `${RECORD}/www`,
        label: 'exposes',
        tone: 'orange',
        meaning: 'Weighted',
      }),
    ]);
  });

  it('is in no count, no filter and among no resources', () => {
    const { scene } = drawn(GONE);
    const without = sceneOf(GONE, { ...options, missing: false });
    expect(scene.shown).toEqual(without.shown);
    expect(scene.read).toEqual(without.read);
    expect(scene.kindFacets).toEqual(without.kindFacets);
    expect(scene.relationshipFacets).toEqual(without.relationshipFacets);
    expect([...scene.byId.keys()]).toEqual([...without.byId.keys()]);
    expect(scene.edgeById).toEqual(without.edgeById);
  });

  it('is one card for all that name it, and one each for another name', () => {
    const { cards, lines } = drawn(
      read([record('www', 'a.example'), record('api', 'a.example'), record('old', 'b.example')]),
    );
    expect(cards.map(({ label }) => label).sort()).toEqual(['a.example', 'b.example']);
    expect(lines).toHaveLength(3);
  });

  it('is of the first matching entry whose fact names something, and no later one makes good for it', () => {
    const other = { ...missing, fact: 'other', label: 'Bucket' };
    const kinds = (...hints: ReadonlyArray<Partial<GraphTypeHint>>) => {
      const { scene, cards } = drawn(GONE, { graphVisuals: packs(...hints) });
      return cards.map(({ kind }) => scene.kinds[kind]?.label);
    };
    expect(kinds({ missing: other }, { missing })).toEqual(['Load balancer']);
    expect(kinds({ missing: { ...missing, types: ['x.unknown'] } }, { missing })).toEqual([]);
    expect(
      kinds({ when: [{ field: 'targetName', op: 'eq', value: 'x' }], missing: other }, { missing }),
    ).toEqual(['Load balancer']);
  });

  it('asks for the fact that names it', () => {
    expect(graphHintAttributes(graphLenses.ownership, false, GONE, options.graphVisuals)).toContain(
      'targetName',
    );
  });

  const reached = (type: string, end: Partial<ReadNode> = {}): ReadNeighbourhood => {
    const base = read([record('www', 'gone-lb.example')]);
    return {
      ...base,
      nodes: [...base.nodes, node(type, 'there', 2, end)],
      edges: [...base.edges, edge('exposes', 1, 2)],
    };
  };
  it.each<[string, ReadNeighbourhood, Partial<SceneOptions>?]>([
    [
      'the host did not say that the reference is unanswered',
      read([record('www', 'x', { unanswered: [] })]),
    ],
    ['another relationship is unanswered', read([record('www', 'x', { unanswered: ['uses'] })])],
    ['no type is said to be known whole', { ...GONE, coverage: { unobserved: [] } }],
    [
      'one of the types is not known whole',
      GONE,
      { graphVisuals: packs({ missing: { ...missing, types: [BALANCER, 'lb.classic'] } }) },
    ],
    [
      'the types are known whole of another connection',
      { ...GONE, coverage: { unobserved: [], listed: [{ ...LISTED[0]!, connection: 'test' }] } },
    ],
    [
      'the types are known whole of another plugin',
      { ...GONE, coverage: { unobserved: [], listed: [{ ...LISTED[0]!, plugin: 'other' }] } },
    ],
    ['a line reaches a resource of one of the types', reached(BALANCER)],
    [
      'a line reaches something that may not be read',
      reached(BALANCER, {
        resource: { pluginID: 'acme', route: { connection: '' }, addressKey: '' },
        stub: { plugin: 'acme', type: BALANCER },
      }),
    ],
    ['a bound cut the answer', { ...GONE, truncation: { truncated: true, causes: ['nodes'] } }],
    ['the resource has no such fact', read([record('www', undefined)])],
    ['the fact names nothing', read([record('www', ' \u200B ')])],
    ['the resource is gone', read([record('www', 'x', { state: 'removed' })])],
    ['nothing is recorded of the resource', read([record('www', 'x', { unresolved: true })])],
    ['the caller does not ask for it', GONE, { missing: false }],
    [
      'the caller has no words for it',
      GONE,
      { words: { ...options.words, missing: undefined } as never },
    ],
    ['it is a comparison', GONE, { marks: { nodes: new Map(), edges: new Map() } }],
    ['the picture is rings', GONE, { layout: 'rings' }],
    ['the person turned the relationship off', GONE, { hiddenRelationships: new Set(['exposes']) }],
    ['the person turned the kind of the resource off', GONE, { hiddenKinds: new Set([RECORD]) }],
    [
      'the lens draws no such line',
      GONE,
      { lens: { ...graphLenses.ownership, relations: ['owns'] } },
    ],
  ])('is not drawn where %s', (_, answer, over) => {
    const { scene, cards, lines } = drawn(answer, over);
    expect(cards).toEqual([]);
    expect(lines).toEqual([]);
    expect(scene.nodes.some(({ status }) => status?.label === 'Not found')).toBe(false);
  });

  it('is drawn where only the depth cut the answer, and beside a line to something of another type', () => {
    expect(
      drawn({ ...GONE, truncation: { truncated: true, causes: ['depth'] } }).cards,
    ).toHaveLength(1);
    expect(drawn(reached('x.other')).cards).toHaveLength(1);
  });
});
